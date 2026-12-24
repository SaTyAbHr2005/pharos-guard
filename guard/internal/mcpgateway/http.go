package mcpgateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const (
	agentsNote  = "mcp-agents"
	sessionTime = 30 * time.Minute
	maxCall     = 1 << 20
	tokenStart  = "pharos_mcp_"
)

var agentName = regexp.MustCompile(`\A[a-z0-9]+(?:[-_][a-z0-9]+)*\z`)

// agents is mcp-agents.json: the hash of the token of each agent.
type agents map[string]string

func readAgents(folder string) (agents, error) {
	data, err := local.ReadNote(folder, agentsNote)
	if err != nil {
		return nil, err
	}
	list := agents{}
	if data != nil && json.Unmarshal(data, &list) != nil {
		return nil, errors.New(agentsNote + ".json: damaged")
	}
	return list, nil
}

// NewToken makes a token for an agent that uses HTTP. An older one stops
// working. Only its hash is kept, so it can be shown only once.
func NewToken(folder, agent string) (string, error) {
	if len(agent) > 32 || !agentName.MatchString(agent) {
		return "", errors.New("the name of an agent needs 1 to 32 lower case letters and digits, with single - or _ between them")
	}
	token := tokenStart + rand.Text() + rand.Text()
	return token, changeAgents(folder, func(list agents) { list[agent] = hashOf(token) })
}

// RemoveToken stops the token of an agent from working.
func RemoveToken(folder, agent string) error {
	return changeAgents(folder, func(list agents) { delete(list, agent) })
}

func changeAgents(folder string, change func(agents)) error {
	list, err := readAgents(folder)
	if err != nil {
		return err
	}
	change(list)
	data, err := json.Marshal(list, json.Deterministic(true))
	if err != nil {
		return err
	}
	return local.SaveNote(folder, agentsNote, data)
}

func hashOf(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// HTTP serves agents over Streamable HTTP on this machine. Every agent token
// has a session of its own.
type HTTP struct {
	Options
	port string

	turn     sync.Mutex
	sessions map[string]*overHTTP // by the hash of the token
}

type overHTTP struct {
	*Session
	handler func(version string) http.Handler // for each protocol style
}

// NewHTTP returns a server for a listener on 127.0.0.1.
func NewHTTP(options Options, address string) *HTTP {
	_, port, _ := net.SplitHostPort(address)
	return &HTTP{Options: options, port: port, sessions: map[string]*overHTTP{}}
}

// Serve answers agents until the context ends.
func (h *HTTP) Serve(ctx context.Context, listener net.Listener) error {
	server := &http.Server{
		Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute,
		MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0), // its texts can hold parts of a request
	}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case err := <-failed:
			h.endAll()
			return err
		case <-ticker.C:
			h.endOld(time.Now())
		case <-ctx.Done():
			// Agents keep a line open to hear about new tools, so it is cut.
			err := server.Close()
			h.endAll()
			return err
		}
	}
}

func (h *HTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// A web page can make a browser call a local address, but it cannot hide its
	// Origin, and a false domain shows up in Host.
	if r.Host != "127.0.0.1:"+h.port && r.Host != "localhost:"+h.port {
		http.Error(w, "Unexpected Host header.", http.StatusForbidden)
		return
	}
	if _, found := r.Header["Origin"]; found {
		http.Error(w, "Web pages cannot use this address.", http.StatusForbidden)
		return
	}
	session, err := h.sessionFor(r.Header.Values("Authorization"))
	if err != nil {
		h.Log.Error("an agent cannot be served", "error", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	if session == nil {
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "The token is missing or wrong. Make one with: pharos-edge mcp token", http.StatusUnauthorized)
		return
	}
	if r.URL.Path != "/mcp" {
		http.NotFound(w, r)
		return
	}
	session.used()
	r = r.Clone(r.Context())
	r.Header.Del("Authorization") // nothing behind this line needs it
	session.handler(r.Header.Get("Mcp-Protocol-Version")).ServeHTTP(w, r)
}

// sessionFor returns the session of the agent with this token, or nothing. The
// list is read every time, so a token that was removed stops at once.
func (h *HTTP) sessionFor(headers []string) (*overHTTP, error) {
	if len(headers) != 1 {
		return nil, nil
	}
	token, found := strings.CutPrefix(headers[0], "Bearer ")
	list, err := readAgents(h.Folder)
	if err != nil {
		return nil, err
	}
	hash, known := hashOf(token), false
	for _, one := range list {
		known = subtle.ConstantTimeCompare([]byte(one), []byte(hash)) == 1 || known
	}
	h.turn.Lock()
	defer h.turn.Unlock()
	session := h.sessions[hash]
	if !found || !known {
		if session != nil {
			delete(h.sessions, hash)
			go session.Close()
		}
		return nil, nil
	}
	if session != nil && !session.old(time.Now()) {
		return session, nil
	}
	if session != nil {
		go session.Close()
	}
	options := h.Options
	if options.Config, err = ReadConfig(h.Folder); err != nil {
		return nil, err
	}
	made := NewSession(options)
	session = &overHTTP{made, bothStyles(made.server)}
	h.sessions[hash] = session
	return session, nil
}

// bothStyles returns the handler for a protocol version. The SDK speaks the new
// style only without sessions, and the older one needs them.
func bothStyles(server *mcp.Server) func(version string) http.Handler {
	handler := func(stateless bool) http.Handler {
		return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
			Stateless: stateless, Logger: slog.New(slog.DiscardHandler), SessionTimeout: sessionTime,
			MaxRequestBodyBytes: maxCall, PropagateRequestCancellation: true,
		})
	}
	sessions, stateless := handler(false), handler(true)
	return func(version string) http.Handler {
		if version >= newStyle { // versions are dates
			return stateless
		}
		return sessions
	}
}

// used says that the agent is still there.
func (s *Session) used() {
	s.turn.Lock()
	defer s.turn.Unlock()
	s.last = time.Now()
}

// old says whether nobody asked for anything for a long time.
func (s *Session) old(now time.Time) bool {
	s.turn.Lock()
	defer s.turn.Unlock()
	return s.running == 0 && now.Sub(s.last) > sessionTime
}

func (h *HTTP) endOld(now time.Time) {
	h.turn.Lock()
	defer h.turn.Unlock()
	for hash, session := range h.sessions {
		if session.old(now) {
			delete(h.sessions, hash)
			go session.Close()
		}
	}
}

func (h *HTTP) endAll() {
	h.turn.Lock()
	defer h.turn.Unlock()
	var all sync.WaitGroup
	for hash, session := range h.sessions {
		delete(h.sessions, hash)
		all.Go(session.Close)
	}
	all.Wait()
}
