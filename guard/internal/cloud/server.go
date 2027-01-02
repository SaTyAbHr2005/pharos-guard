package cloud

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/control"
)

const (
	maxAnswer = 2 << 20
	// Used when the settings give no useful time.
	defaultTime = 250 * time.Millisecond
	longestTime = 2 * time.Second

	// It is outside of /api/v1, so that a proxy never passes it on (docs/contracts.md, section 14).
	internalPath = "/internal"
)

// errRefused means that the API is there and says no to a question.
var errRefused = errors.New("the API refused a question")

// errBusy means that the same question can have an answer later.
var errBusy = fmt.Errorf("%w for now", errRefused)

// Server asks the Control API. An error of it holds nothing private.
type Server struct {
	address, token string
	web            *http.Client
}

// NewServer returns a client with the token for vendor questions.
func NewServer(address, token string) (*Server, error) {
	place, err := url.Parse(address)
	if err != nil || place.Host == "" || place.User != nil || place.RawQuery != "" || place.Scheme != "http" && place.Scheme != "https" {
		return nil, errors.New("the address of the API is wrong")
	}
	if len(token) < 32 {
		return nil, errors.New("the token for the API needs at least 32 characters")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil                                               // the content of a company goes nowhere else
	transport.MaxIdleConns, transport.MaxIdleConnsPerHost = 256, 256    // a new connection would use up most of the time
	transport.MaxConnsPerHost, transport.ForceAttemptHTTP2 = 512, false // one slow connection must not hold up all others
	return &Server{address: place.Scheme + "://" + place.Host + trimSlash(place.Path), token: token, web: &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func trimSlash(path string) string {
	for len(path) > 0 && path[len(path)-1] == '/' {
		path = path[:len(path)-1]
	}
	return path
}

// Look asks what is in the parts and waits at most timeout.
func (s *Server) Look(ctx context.Context, tenant, device string, timeout time.Duration, parts []contracts.DetectPart) (contracts.DetectAnswer, error) {
	if timeout <= 0 {
		timeout = defaultTime
	}
	ctx, cancel := context.WithTimeout(ctx, min(timeout, longestTime))
	defer cancel()
	return s.detect(ctx, "/detect", tenant, device, parts)
}

// Orders asks if the parts seem to give orders to an agent. That can take seconds.
func (s *Server) Orders(ctx context.Context, tenant, device string, parts []contracts.DetectPart) (contracts.DetectAnswer, error) {
	return s.detect(ctx, "/detect/orders", tenant, device, parts)
}

func (s *Server) detect(ctx context.Context, path, tenant, device string, parts []contracts.DetectPart) (contracts.DetectAnswer, error) {
	data, err := s.post(ctx, path, struct {
		TenantID string                  `json:"tenant_id"`
		Caller   string                  `json:"caller"`
		Request  contracts.DetectRequest `json:"request"`
	}{tenant, device, contracts.DetectRequest{SchemaVersion: contracts.Version, Parts: parts}})
	if err != nil {
		return contracts.DetectAnswer{}, err
	}
	return contracts.Decode[contracts.DetectAnswer](data)
}

// Approve uses all approvals or asks for them.
func (s *Server) Approve(ctx context.Context, tenant, device string, requests []control.ApprovalRequest) ([]control.ApprovalAnswer, error) {
	data, err := s.post(ctx, "/approvals", struct {
		TenantID string                    `json:"tenant_id"`
		DeviceID string                    `json:"device_id"`
		Requests []control.ApprovalRequest `json:"requests"`
	}{tenant, device, requests})
	if err != nil {
		return nil, err
	}
	var found struct {
		Answers []control.ApprovalAnswer `json:"answers"`
	}
	if json.Unmarshal(data, &found) != nil {
		return nil, errors.New("the answer cannot be read")
	}
	return found.Answers, nil
}

func (s *Server) post(ctx context.Context, path string, question any) ([]byte, error) {
	body, err := json.Marshal(question)
	if err != nil {
		return nil, errors.New("the question cannot be written as JSON")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.address+internalPath+path, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("the address of the API is wrong")
	}
	request.Header.Set("Authorization", "Bearer "+s.token)
	request.Header.Set("Content-Type", "application/json")
	response, err := s.web.Do(request)
	if err != nil {
		return nil, errors.New("the API did not answer in time") // the text of err holds the address
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxAnswer+1))
	if err != nil || len(data) > maxAnswer {
		return nil, errors.New("the answer of the API is too late or too large")
	}
	switch response.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusRequestTimeout, http.StatusTooManyRequests:
		return nil, errBusy // it is about this server and not about the question
	}
	if response.StatusCode >= 400 && response.StatusCode < 500 {
		return nil, fmt.Errorf("%w with %d", errRefused, response.StatusCode)
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the API answered %d", response.StatusCode)
	}
	return data, nil
}
