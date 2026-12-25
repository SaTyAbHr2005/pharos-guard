package edge

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/store"
)

const (
	maxRequest   = 1 << 20
	decisionTime = 4 * time.Second // the hook command waits 5
	shutdownTime = 5 * time.Second
)

// serveHello proves to a caller that this is the edge. The caller does that
// before it sends its token and what the person wrote, because another program
// can take the port while the edge is stopped.
func (e *Edge) serveHello(w http.ResponseWriter, r *http.Request) {
	nonce := r.Header.Get(nonceHeader)
	if len(nonce) < 26 || len(nonce) > 64 {
		refuse(w, http.StatusBadRequest, "The nonce is missing or has the wrong length.")
		return
	}
	answer(w, http.StatusOK, "text/plain; charset=utf-8", []byte(proof(e.files.Token, nonce)))
}

const nonceHeader = "Pharos-Nonce"

func proof(token, nonce string) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte("pharos-edge hello\n" + nonce))
	return hex.EncodeToString(mac.Sum(nil))
}

// Status is the answer of GET /v1/status.
type Status struct {
	Status        string            `json:"status"`
	Mode          string            `json:"mode"`
	StartedAt     string            `json:"started_at"`
	BundleVersion int64             `json:"bundle_version"`
	PolicyIDs     []string          `json:"policy_ids"`
	Connectors    []ConnectorStatus `json:"connectors"`
	KeysProtected string            `json:"keys_protected"`
	Events        EventsStatus      `json:"events"`
	Server        *ServerStatus     `json:"server"` // nil in standalone mode
	Stops         []StopStatus      `json:"stops"`
	OrdersProblem *string           `json:"orders_problem"` // why the last orders of the server do not count
}

// StopStatus is one session or one agent that the security team stopped.
type StopStatus struct {
	StopID    string `json:"stop_id"`
	SessionID string `json:"session_id,omitzero"`
	Agent     string `json:"agent,omitzero"`
}

// ServerStatus says how the device and its server get along.
type ServerStatus struct {
	Address     string  `json:"address"`
	LastContact *string `json:"last_contact"`
	Problem     *string `json:"problem"`
}

// ConnectorStatus says how well one installed connector protects.
type ConnectorStatus struct {
	Connector       string  `json:"connector"`
	Scope           string  `json:"scope"`
	ProtectionLevel string  `json:"protection_level"`
	OldestVersion   *string `json:"oldest_version"` // of the agent, seen in the last day
	LastSeen        *string `json:"last_seen"`      // when its last message came, since the edge started
}

// EventsStatus counts the events on this machine.
type EventsStatus struct {
	Waiting      int64 `json:"waiting"`
	Dropped      int64 `json:"dropped"`
	LastSequence int64 `json:"last_sequence"`
}

// Serve answers the local API until the context ends. Then it finishes the
// requests that already started.
func (e *Edge) Serve(ctx context.Context, listener net.Listener) error {
	server := &http.Server{
		Handler:           e.Handler(listener.Addr().String()),
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    8 << 10,
		// Its messages can hold parts of a request, so they are not kept.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	watch, stop := context.WithCancel(ctx)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		var both sync.WaitGroup
		both.Go(func() { e.watchConnectors(watch) })
		both.Go(func() { e.syncWithServer(watch) })
		both.Go(func() { e.watchEvidence(watch) })
		both.Wait()
	}()
	defer func() { stop(); <-watched }() // the database closes after this
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	// The old context has ended, so the shutdown needs its own time limit.
	limited, cancel := context.WithTimeout(context.Background(), shutdownTime)
	defer cancel()
	return server.Shutdown(limited)
}

// Handler answers the local API at this address, such as 127.0.0.1:47600.
func (e *Edge) Handler(address string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/decide", e.serveDecide)
	mux.HandleFunc("GET /v1/status", e.serveStatus)
	_, port, _ := net.SplitHostPort(address)
	want := sha256.Sum256([]byte("Bearer " + e.files.Token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recover() != nil {
				// The value can hold a part of the input, so it is not logged.
				e.log.Error("a request failed in an unexpected way")
				refuse(w, http.StatusInternalServerError, "Something went wrong.")
			}
		}()
		// A web page can make a browser call a local address, but it cannot hide
		// its Origin, and a fake domain shows up in Host.
		if r.Host != "127.0.0.1:"+port && r.Host != "localhost:"+port {
			refuse(w, http.StatusForbidden, "Unexpected Host header.")
			return
		}
		if _, found := r.Header["Origin"]; found {
			refuse(w, http.StatusForbidden, "Web pages cannot use this address.")
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/hello" {
			e.serveHello(w, r)
			return
		}
		// Hashing first makes both values equally long, so the time says nothing.
		got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			refuse(w, http.StatusUnauthorized, "The token is missing or wrong.")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (e *Edge) serveDecide(w http.ResponseWriter, r *http.Request) {
	if kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || kind != "application/json" {
		refuse(w, http.StatusUnsupportedMediaType, "Send application/json.")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequest))
	if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
		refuse(w, http.StatusRequestEntityTooLarge, "The action is larger than 1 MiB.")
		return
	}
	if err != nil {
		refuse(w, http.StatusBadRequest, "The action could not be read.")
		return
	}
	action, err := contracts.Decode[contracts.Action](body)
	if err != nil {
		refuse(w, http.StatusBadRequest, "This is not a valid action: "+err.Error())
		return
	}
	// A caller that hangs up must not stop the record of its action.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), decisionTime)
	defer cancel()
	verdict, err := e.Decide(ctx, action)
	if errors.Is(err, ErrCheckpoint) {
		refuse(w, http.StatusUnprocessableEntity, "This checkpoint is not supported yet.")
		return
	}
	var data []byte
	if err == nil {
		data, err = contracts.Encode(verdict)
	}
	if err != nil {
		e.log.Error("no verdict", "action_id", action.ActionID, "error", err)
		refuse(w, http.StatusInternalServerError, "There is no verdict for this action.")
		return
	}
	e.log.Info("decided", "action_id", action.ActionID, "checkpoint", action.Checkpoint, "decision", verdict.Decision,
		"reason_code", verdict.ReasonCode, "decision_ms", verdict.DecisionMS, "bytes", len(body))
	answer(w, http.StatusOK, "application/json", data)
}

func (e *Edge) serveStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), decisionTime)
	defer cancel()
	now := e.rules.Load()
	status := Status{
		Status: "ok", Mode: "standalone", BundleVersion: now.version, Server: e.serverStatus(), StartedAt: e.started.UTC().Format(timeFormat),
		PolicyIDs: []string{}, Connectors: e.connectorStatus(), KeysProtected: e.files.KeysProtected,
	}
	for _, policy := range now.policies {
		status.PolicyIDs = append(status.PolicyIDs, policy.ID)
	}
	if status.Server != nil {
		status.Mode = "enrolled"
	}
	status.Stops = []StopStatus{}
	standing := e.standing.Load()
	if standing.orders != nil {
		for _, stop := range standing.orders.Stops {
			status.Stops = append(status.Stops, StopStatus(stop))
		}
	}
	if standing.problem != "" {
		status.OrdersProblem = &standing.problem
	}
	if standing.lost {
		status.Status = "degraded"
	}
	health, err := e.store.Health(ctx)
	if err != nil {
		e.log.Error("the events cannot be counted", "error", err)
		status.Status = "degraded"
	}
	status.Events = eventsStatus(health)
	data, err := json.Marshal(status)
	if err != nil {
		refuse(w, http.StatusInternalServerError, "The status cannot be shown.")
		return
	}
	answer(w, http.StatusOK, "application/json", data)
}

func eventsStatus(health store.Health) EventsStatus {
	return EventsStatus{Waiting: health.Waiting, Dropped: health.Dropped, LastSequence: health.LastSequence}
}

// refuse answers with a problem document (RFC 9457).
func refuse(w http.ResponseWriter, status int, title string) {
	data, err := json.Marshal(struct {
		Title  string `json:"title"`
		Status int    `json:"status"`
	}{title, status})
	if err != nil {
		data = []byte(`{"title":"Something went wrong.","status":500}`)
	}
	answer(w, status, "application/problem+json", data)
}

func answer(w http.ResponseWriter, status int, kind string, data []byte) {
	w.Header().Set("Content-Type", kind)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	w.WriteHeader(status)
	_, _ = w.Write(data) // the caller is gone when this fails, and then nobody can be told
}

// ErrRefused means that the edge runs but cannot use the message, for example
// because it is too large.
var ErrRefused = errors.New("the edge refused the message")

// Ask gets the status of a running edge.
func Ask(ctx context.Context, port int, token string) (Status, error) {
	data, err := fromEdge(ctx, port, token, http.MethodGet, "/v1/status", nil)
	if err != nil {
		return Status{}, err
	}
	var status Status
	if err := json.Unmarshal(data, &status); err != nil {
		return Status{}, errors.New("the answer cannot be read")
	}
	return status, nil
}

// Send gives an action to a running edge and returns its verdict.
func Send(ctx context.Context, port int, token string, action contracts.Action) (contracts.Verdict, error) {
	body, err := json.Marshal(action)
	if err != nil {
		return contracts.Verdict{}, errors.New("the action cannot be written as JSON")
	}
	data, err := fromEdge(ctx, port, token, http.MethodPost, "/v1/decide", body)
	if err != nil {
		return contracts.Verdict{}, err
	}
	verdict, err := contracts.Decode[contracts.Verdict](data)
	if err != nil {
		return contracts.Verdict{}, err
	}
	if verdict.ActionID != action.ActionID {
		return contracts.Verdict{}, errors.New("the verdict is about another action")
	}
	return verdict, nil
}

func fromEdge(ctx context.Context, port int, token, method, path string, body []byte) ([]byte, error) {
	dialed := false
	transport := &http.Transport{
		Proxy: nil, // the token must not leave this machine
		// Only one connection, so that the one that proved to be the edge also
		// gets the rest.
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if dialed {
				return nil, errors.New("the connection was closed")
			}
			dialed = true
			return new(net.Dialer).DialContext(ctx, network, address)
		},
	}
	defer transport.CloseIdleConnections()
	client := http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	send := func(method, path, header, value string, body []byte) (status int, data []byte, err error) {
		request, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:"+strconv.Itoa(port)+path, bytes.NewReader(body))
		if err != nil {
			return 0, nil, err
		}
		request.Header.Set(header, value)
		request.Header.Set("Content-Type", "application/json")
		response, err := client.Do(request)
		if err != nil {
			return 0, nil, errors.New("the edge does not answer")
		}
		defer response.Body.Close()
		data, err = io.ReadAll(io.LimitReader(response.Body, maxRequest))
		if err != nil {
			return 0, nil, errors.New("the answer cannot be read")
		}
		return response.StatusCode, data, nil
	}
	nonce := rand.Text()
	status, data, err := send(http.MethodGet, "/v1/hello", nonceHeader, nonce, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK || !hmac.Equal(data, []byte(proof(token, nonce))) {
		return nil, errors.New("another program, or the edge of another person, uses this port")
	}
	if status, data, err = send(method, path, "Authorization", "Bearer "+token, body); err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, ErrRefused
	}
	return data, nil
}
