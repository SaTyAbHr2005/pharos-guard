// Package control speaks to the server of the company: enrolment, event batches,
// orders, evidence and policy bundles (docs/contracts.md, section 14).
package control

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/envelope"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const (
	callTime  = 30 * time.Second
	maxAnswer = 24 << 20
	tokenTime = time.Minute
	// Smaller differences are no reason to be refused.
	clockError = 10 * time.Second

	approvalTime = 2 * time.Second // the agent and the person wait for it
	evidenceTime = 10 * time.Second
	maxPage      = 500 // characters of the address of a request
)

var (
	// ErrRefused means that the server will never take this batch.
	ErrRefused = errors.New("the server refuses this batch")
	// ErrUnknown means that the server does not know this device any more.
	ErrUnknown = errors.New("the server does not know this device any more")
	// ErrNoBundle means that nobody has published policies yet.
	ErrNoBundle = errors.New("the server has no policies yet")
)

// Client calls the server for one device.
type Client struct {
	server local.Server
	web    *http.Client
	offset time.Duration // how far the clock of the server is ahead
	found  time.Duration // the same, from the last answer
}

// New returns a client.
func New(server local.Server) *Client { return &Client{server: server, web: plainClient()} }

// Trust replaces the signing keys, after a new bundle has named others.
func (c *Client) Trust(keys []string) { c.server.SigningKeys = keys }

// Answer is what the server says about a batch.
type Answer struct {
	Accepted      int      `json:"accepted"`
	BundleVersion int64    `json:"bundle_version"`
	Groups        []string `json:"groups"`

	// Orders are the checked ones, or nil. The caller has to look whether they are
	// newer than the last ones. OrdersProblem says why some were refused. The server
	// has the events all the same.
	Orders        *local.Orders `json:"-"`
	OrdersProblem error         `json:"-"`
}

// Send gives events to the server. Without an error, it has all of them.
func (c *Client) Send(ctx context.Context, events []contracts.Event) (Answer, error) {
	if events == nil {
		events = []contracts.Event{}
	}
	payload, err := json.Marshal(struct {
		TenantID string            `json:"tenant_id"`
		DeviceID string            `json:"device_id"`
		Events   []contracts.Event `json:"events"`
	}{c.server.TenantID, c.server.DeviceID, events})
	if err != nil {
		return Answer{}, err
	}
	body, err := envelope.Seal(envelope.EventBatch, c.name(), payload, c.server.Key)
	if err != nil {
		return Answer{}, err
	}
	data, err := c.call(ctx, http.MethodPost, "/api/v1/event-batches", body)
	if err != nil {
		return Answer{}, err
	}
	var found struct {
		Answer
		Signed jsontext.Value `json:"orders"`
	}
	if err := json.Unmarshal(data, &found); err != nil || found.Accepted != len(events) || found.BundleVersion < 0 || found.Groups == nil {
		return Answer{}, errors.New("the answer of the server cannot be read")
	}
	if found.Signed != nil && found.Signed.Kind() != 'n' { // an older server sends none
		found.Orders, found.OrdersProblem = c.server.CheckOrders(found.Signed)
	}
	return found.Answer, nil
}

// Evidence is the full content behind one event, without passwords and keys.
type Evidence struct {
	Kind string `json:"kind"` // input, answer or message
	Text string `json:"text"`
	Cut  bool   `json:"cut"`
}

// SendEvidence answers one request for evidence. Nil means that this device has
// nothing. ErrRefused means that the server will never take it.
func (c *Client) SendEvidence(ctx context.Context, evidenceID string, held *Evidence) error {
	if !strings.HasPrefix(evidenceID, "evd_") || !ids.Valid(evidenceID) {
		return errors.New("this is not the ID of evidence")
	}
	body, err := []byte(`{"held":false}`), error(nil)
	if held != nil {
		if body, err = json.Marshal(struct {
			Held bool `json:"held"`
			Evidence
		}{true, *held}); err != nil {
			return errors.New("the evidence cannot be written as JSON")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, evidenceTime)
	defer cancel()
	_, err = c.call(ctx, http.MethodPost, "/api/v1/evidence/"+evidenceID, body)
	if status := (*statusError)(nil); errors.As(err, &status) {
		switch status.code {
		case http.StatusCreated, http.StatusAccepted, http.StatusNoContent:
			return nil
		case http.StatusNotFound, http.StatusConflict, http.StatusGone:
			return fmt.Errorf("%w: %w", ErrRefused, err)
		}
	}
	return err
}

// Bundle downloads the newest bundle. Nothing in it is checked here.
func (c *Client) Bundle(ctx context.Context) ([]byte, error) {
	data, err := c.call(ctx, http.MethodGet, "/api/v1/bundles/latest", nil)
	if status := (*statusError)(nil); errors.As(err, &status) && status.code == http.StatusNotFound {
		return nil, ErrNoBundle
	}
	return data, err
}

// approvalAnswer is what the envelope with an answer says about itself.
const approvalAnswer = "application/vnd.pharos.approval-answer+json"

// ApprovalRequest is what POST /approvals takes.
type ApprovalRequest struct {
	Approval contracts.Approval `json:"approval"`
	Context  ApprovalContext    `json:"context"`
}

// ApprovalContext helps a person to decide. It holds no input and no file.
type ApprovalContext struct {
	Agent   string               `json:"agent"`
	Tool    *contracts.EventTool `json:"tool"`
	Effects []contracts.Effect   `json:"effects"`
	Labels  []string             `json:"labels"`
	Message *contracts.Message   `json:"message"`
}

// ApprovalAnswer is what the server says about a request.
type ApprovalAnswer struct {
	ApprovalID string   `json:"approval_id"`
	Status     string   `json:"status"` // pending, used or rejected
	Approvers  []string `json:"approvers"`
	URL        string   `json:"url"`
	ExpiresAt  string   `json:"expires_at"`
}

// RequestApproval asks for the approval of one exact action. The answer "used"
// means that somebody approved it, and that this call has used the approval up.
// With an error, nobody may believe that the action is approved.
func (c *Client) RequestApproval(ctx context.Context, request ApprovalRequest) (ApprovalAnswer, error) {
	ctx, cancel := context.WithTimeout(ctx, approvalTime)
	defer cancel()
	if _, err := contracts.Encode(request.Approval); err != nil {
		return ApprovalAnswer{}, err
	}
	body, err := json.Marshal(request)
	if err != nil {
		return ApprovalAnswer{}, errors.New("the request cannot be written as JSON")
	}
	data, err := c.call(ctx, http.MethodPost, "/api/v1/approvals", body)
	if err != nil {
		return ApprovalAnswer{}, err
	}
	// The agent could put a server of its own in the place of the real one. So only
	// what the server signed counts, and only for this request.
	keys, err := envelope.Keys(c.server.SigningKeys)
	if err != nil {
		return ApprovalAnswer{}, err
	}
	payload, err := envelope.Open(approvalAnswer, data, keys)
	if err != nil {
		return ApprovalAnswer{}, err
	}
	var answer struct {
		ApprovalAnswer
		RequestID  string `json:"request_id"`
		ActionHash string `json:"action_hash"`
		DeviceID   string `json:"device_id"`
	}
	if err := json.Unmarshal(payload, &answer); err != nil || !answer.valid() {
		return ApprovalAnswer{}, errors.New("the answer of the server cannot be read")
	}
	if answer.RequestID != request.Approval.ApprovalID || answer.ActionHash != request.Approval.ActionHash || answer.DeviceID != c.server.DeviceID {
		return ApprovalAnswer{}, errors.New("the answer of the server is about something else")
	}
	return answer.ApprovalAnswer, nil
}

// valid is strict, because the agent and the person get to see the answer.
func (a ApprovalAnswer) valid() bool {
	at, err := time.Parse(timeFormat, a.ExpiresAt)
	names := slices.Sorted(slices.Values(a.Approvers))
	return strings.HasPrefix(a.ApprovalID, "apr_") && ids.Valid(a.ApprovalID) &&
		slices.Contains([]string{"pending", "used", "rejected"}, a.Status) &&
		err == nil && at.Format(timeFormat) == a.ExpiresAt && isPage(a.URL) &&
		len(names) > 0 && len(names) <= 50 && len(slices.Compact(names)) == len(a.Approvers) &&
		(len(a.Approvers) == 1 || !slices.Contains(a.Approvers, "self")) &&
		!slices.ContainsFunc(a.Approvers, func(name string) bool {
			return name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 256 ||
				strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) })
		})
}

// isPage says whether a person can be sent to this address.
func isPage(text string) bool {
	if len(text) > maxPage || strings.ContainsFunc(text, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return false // everything else has to be written as %..
	}
	address, err := url.Parse(text)
	return err == nil && address.Host != "" && address.User == nil && isSafe(address)
}

func (c *Client) name() string { return c.server.TenantID + "/" + c.server.DeviceID }

// token makes a short-lived JWT, signed with the key of the device. With it, the
// server knows who is calling before it reads the rest.
func (c *Client) token(now time.Time) (string, error) {
	made := now.Add(c.offset).Unix()
	claims, err := json.Marshal(struct {
		Issuer   string `json:"iss"`
		Audience string `json:"aud"`
		Made     int64  `json:"iat"`
		Ends     int64  `json:"exp"`
	}{c.name(), "pharos-api", made, made + int64(tokenTime.Seconds())})
	if err != nil {
		return "", err
	}
	text := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"EdDSA","typ":"JWT"}`)) + "." + base64.RawURLEncoding.EncodeToString(claims)
	return text + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(c.server.Key, []byte(text))), nil
}

func (c *Client) try(ctx context.Context, method, path string, body []byte) (data []byte, unauthorized bool, err error) {
	token, err := c.token(time.Now())
	if err != nil {
		return nil, false, err
	}
	data, header, err := call(ctx, c.web, method, c.server.Address+path, token, body)
	if at, wrong := http.ParseTime(header.Get("Date")); wrong == nil {
		c.found = time.Until(at)
	}
	status := (*statusError)(nil)
	return data, errors.As(err, &status) && status.code == http.StatusUnauthorized, err
}

type statusError struct{ code int }

func (e *statusError) Error() string { return fmt.Sprintf("the server answered %d", e.code) }

func (c *Client) call(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	data, unauthorized, err := c.try(ctx, method, path, body)
	before := c.offset
	if c.offset = c.found; unauthorized && (c.offset-before).Abs() > clockError {
		// The clock of this machine is wrong. Now the token fits the server.
		data, _, err = c.try(ctx, method, path, body)
	}
	status := (*statusError)(nil)
	if !errors.As(err, &status) {
		return data, err
	}
	switch status.code {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return nil, fmt.Errorf("%w: %w", ErrRefused, err)
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, fmt.Errorf("%w: %w", ErrUnknown, err)
	}
	return nil, err
}

// call sends one request. An error never holds an address or a part of the body.
func call(ctx context.Context, web *http.Client, method, address, token string, body []byte) ([]byte, http.Header, error) {
	ctx, cancel := context.WithTimeout(ctx, callTime)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return nil, nil, errors.New("the address of the server is wrong")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := web.Do(request)
	if err != nil {
		if wrong := (*url.Error)(nil); errors.As(err, &wrong) && errors.Is(wrong.Err, errNotSafe) {
			return nil, nil, errNotSafe
		}
		return nil, nil, errors.New("the server does not answer")
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxAnswer+1))
	if err != nil || len(data) > maxAnswer {
		return nil, response.Header, errors.New("the answer of the server cannot be read")
	}
	if response.StatusCode != http.StatusOK {
		return nil, response.Header, &statusError{response.StatusCode}
	}
	return data, response.Header, nil
}

var errNotSafe = errors.New("the address needs https. Only a server on this machine can use http")

// CheckAddress returns the address without a slash at its end.
func CheckAddress(text string) (string, error) {
	address, err := url.Parse(text)
	if err != nil || address.Host == "" || address.User != nil || address.Fragment != "" || address.RawQuery != "" {
		return "", errors.New("this is not a plain web address")
	}
	if !isSafe(address) {
		return "", errNotSafe
	}
	return strings.TrimRight(text, "/"), nil
}

func isSafe(address *url.URL) bool {
	host := address.Hostname()
	ip := net.ParseIP(host)
	return address.Scheme == "https" || address.Scheme == "http" && (host == "localhost" || ip != nil && ip.IsLoopback())
}

// plainClient follows no redirect and opens only safe addresses.
func plainClient() *http.Client {
	return &http.Client{
		Transport: roundTrip(func(request *http.Request) (*http.Response, error) {
			if !isSafe(request.URL) {
				return nil, errNotSafe
			}
			return http.DefaultTransport.RoundTrip(request)
		}),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (r roundTrip) RoundTrip(request *http.Request) (*http.Response, error) { return r(request) }
