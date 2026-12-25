// Package detect asks the detectors of the server what is in a piece of content
// (docs/contracts.md, section 14, POST /detect).
package detect

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const (
	maxAnswer = 1 << 20
	tokenTime = time.Minute
	// Smaller differences are no reason to be refused.
	clockError = 10 * time.Second
	// Used when the settings give no useful time.
	defaultTime = 250 * time.Millisecond
	longestTime = 2 * time.Second
	ordersTime  = 12 * time.Second // the server stops after 10
)

// ErrNoAnswer means that nobody knows what is in the content.
var ErrNoAnswer = errors.New("the detectors did not answer in time")

// Client asks the server for one device. Many goroutines can use it.
type Client struct {
	server local.Server
	web    *http.Client
	offset atomic.Int64 // how far the clock of the server is ahead, in nanoseconds
}

// New returns a client for an enrolled device.
func New(server local.Server) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 8 // a new connection would use up most of the time
	return &Client{server: server, web: &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Look sends the parts and waits at most timeout, which is detector_timeout_ms of
// the policy bundle. An error always comes with an empty answer, in which Complete
// is false. It never holds a part of the content, so it can be logged.
func (c *Client) Look(ctx context.Context, timeout time.Duration, parts []contracts.DetectPart) (contracts.DetectAnswer, error) {
	if timeout <= 0 {
		timeout = defaultTime
	}
	return c.look(ctx, "/api/v1/detect", min(timeout, longestTime), parts)
}

// Orders asks if the parts seem to give orders to an agent. That takes seconds,
// so nobody should wait for it.
func (c *Client) Orders(ctx context.Context, parts []contracts.DetectPart) (contracts.DetectAnswer, error) {
	return c.look(ctx, "/api/v1/detect/orders", ordersTime, parts)
}

func (c *Client) look(ctx context.Context, path string, timeout time.Duration, parts []contracts.DetectPart) (contracts.DetectAnswer, error) {
	if len(parts) == 0 {
		return contracts.DetectAnswer{Complete: true}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// Encode also refuses too many parts and a message that is too large.
	body, err := contracts.Encode(contracts.DetectRequest{SchemaVersion: contracts.Version, Parts: parts})
	if err != nil {
		return contracts.DetectAnswer{}, err
	}
	data, err := c.ask(ctx, path, body)
	if err != nil {
		return contracts.DetectAnswer{}, err
	}
	answer, err := contracts.Decode[contracts.DetectAnswer](data)
	if err != nil {
		return contracts.DetectAnswer{}, err
	}
	if !fits(answer.Findings, parts) {
		return contracts.DetectAnswer{}, errors.New("the detectors answered about something else")
	}
	return answer, nil
}

// fits says whether every place is really in one of the parts, because the caller
// may cut the text there.
func fits(findings []contracts.Finding, parts []contracts.DetectPart) bool {
	lengths := map[string]int64{}
	for _, part := range parts {
		// Only the first part of a field is its whole text.
		if _, known := lengths[part.Field]; !known {
			lengths[part.Field] = int64(utf8.RuneCountInString(part.Text))
		}
	}
	for _, one := range findings {
		if one.Location == nil {
			continue
		}
		length, known := lengths[one.Location.Field]
		if !known || one.Location.Start > length || one.Location.Length > length-one.Location.Start {
			return false
		}
	}
	return true
}

func (c *Client) ask(ctx context.Context, path string, body []byte) ([]byte, error) {
	before := c.offset.Load()
	data, status, clock, err := c.try(ctx, path, body, time.Duration(before))
	if status == http.StatusUnauthorized && (clock-time.Duration(before)).Abs() > clockError {
		// The clock of this machine is wrong. Now the token fits the server.
		c.offset.Store(int64(clock))
		data, status, _, err = c.try(ctx, path, body, clock)
	}
	if err == nil && status != http.StatusOK {
		err = fmt.Errorf("the detectors answered %d", status)
	}
	return data, err
}

// try sends one request. clock is how far the clock of the server is ahead.
func (c *Client) try(ctx context.Context, path string, body []byte, offset time.Duration) (data []byte, status int, clock time.Duration, err error) {
	token, err := c.token(time.Now().Add(offset))
	if err != nil {
		return nil, 0, 0, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.server.Address+path, bytes.NewReader(body))
	if err != nil || !isSafe(request.URL) {
		return nil, 0, 0, errors.New("the address of the server is wrong")
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := c.web.Do(request)
	if err != nil {
		return nil, 0, 0, ErrNoAnswer // the text of err holds the address
	}
	defer response.Body.Close()
	if at, wrong := http.ParseTime(response.Header.Get("Date")); wrong == nil {
		clock = time.Until(at)
	}
	data, err = io.ReadAll(io.LimitReader(response.Body, maxAnswer+1))
	if err != nil {
		return nil, 0, 0, ErrNoAnswer
	}
	if len(data) > maxAnswer {
		return nil, 0, 0, errors.New("the answer of the detectors is too large")
	}
	return data, response.StatusCode, clock, nil
}

// token makes a short-lived JWT, signed with the key of the device.
func (c *Client) token(now time.Time) (string, error) {
	claims, err := json.Marshal(struct {
		Issuer   string `json:"iss"`
		Audience string `json:"aud"`
		Made     int64  `json:"iat"`
		Ends     int64  `json:"exp"`
	}{c.server.TenantID + "/" + c.server.DeviceID, "pharos-api", now.Unix(), now.Add(tokenTime).Unix()})
	if err != nil {
		return "", err
	}
	if len(c.server.Key) != ed25519.PrivateKeySize {
		return "", errors.New("this device has no key for the server")
	}
	text := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"EdDSA","typ":"JWT"}`)) + "." + base64.RawURLEncoding.EncodeToString(claims)
	return text + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(c.server.Key, []byte(text))), nil
}

// isSafe allows plain http only to this machine.
func isSafe(address *url.URL) bool {
	host := strings.ToLower(address.Hostname())
	ip := net.ParseIP(host)
	return address.Scheme == "https" || address.Scheme == "http" && (host == "localhost" || ip != nil && ip.IsLoopback())
}
