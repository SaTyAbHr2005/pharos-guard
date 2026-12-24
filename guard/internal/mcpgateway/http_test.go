package mcpgateway_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
	. "github.com/SaTyAbHr2005/pharos-guard/guard/internal/mcpgateway"
)

// overHTTP runs the gateway for agents over HTTP and returns its address.
func overHTTP(t *testing.T, s setup) string {
	t.Helper()
	data, err := json.Marshal(s.options.Config)
	if err != nil {
		t.Fatal(err)
	}
	if err := local.SaveNote(s.folder, "gateway", data); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = NewHTTP(s.options, listener.Addr().String()).Serve(ctx, listener)
	}()
	t.Cleanup(func() { stop(); <-done })
	return "http://" + listener.Addr().String() + "/mcp"
}

type withToken string

func (w withToken) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(w))
	return http.DefaultTransport.RoundTrip(r)
}

func agentOverHTTP(t *testing.T, address, token, version string) *mcp.ClientSession {
	t.Helper()
	client := connect(t, &mcp.StreamableClientTransport{Endpoint: address, HTTPClient: &http.Client{Transport: withToken(token)}}, version)
	t.Cleanup(func() { client.Close() })
	return client
}

func newToken(t *testing.T, folder, agent string) string {
	t.Helper()
	token, err := NewToken(folder, agent)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestAgentsOverHTTP(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	web := newWebServer(t, "crm", needsLogin("login-of-the-server"))
	s.options.Config.Servers["notes"] = s.localServer(t, "notes")
	s.options.Config.Servers["crm"] = Server{URL: web.URL + "/mcp", Login: "pharos"}
	if err := SaveLogin(s.folder, "crm", "", web.URL+"/mcp", []byte("login-of-the-server")); err != nil {
		t.Fatal(err)
	}
	address := overHTTP(t, s)
	tokens := map[string]string{modern: newToken(t, s.folder, "first"), older: newToken(t, s.folder, "second")}
	for version, token := range tokens {
		client := agentOverHTTP(t, address, token, version)
		if found := names(t, client); !slices.Contains(found, "notes__read") || !slices.Contains(found, "crm__read") {
			t.Errorf("%s: the tools are %v", version, found)
		}
		for _, name := range []string{"notes", "crm"} {
			if got, failed := ask(t, client, name+"__read", nil); failed || !strings.Contains(got, "a note from "+name) {
				t.Errorf("%s, %s: %s", version, name, got)
			}
		}
	}
	seen := web.log() + s.logOf("notes")
	for _, token := range tokens {
		if strings.Contains(seen, token) || strings.Contains(seen, "pharos_mcp_") {
			t.Error("the token of the agent reached a server")
		}
	}
	if !strings.Contains(seen, "login-of-the-server") {
		t.Error("the log of the server proves nothing")
	}
	// Each agent has a session of its own.
	sessions := map[string]bool{}
	events, err := s.store.Events(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		sessions[event.Session.ID] = true
	}
	if len(sessions) != 2 || strings.Count(s.logOf("notes"), "started") != 2 {
		t.Errorf("%d sessions", len(sessions))
	}
}

func TestWhoMayUseTheAddress(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	address := overHTTP(t, s)
	token, old := newToken(t, s.folder, "agent"), newToken(t, s.folder, "other")
	if err := RemoveToken(s.folder, "other"); err != nil {
		t.Fatal(err)
	}
	second := newToken(t, s.folder, "agent") // the first one stops
	const hello = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"x","version":"1"}}}`
	for name, test := range map[string]struct {
		change func(*http.Request)
		want   int
	}{
		"all is well":         {func(*http.Request) {}, http.StatusOK},
		"no token":            {func(r *http.Request) { r.Header.Del("Authorization") }, http.StatusUnauthorized},
		"an empty token":      {func(r *http.Request) { r.Header.Set("Authorization", "Bearer ") }, http.StatusUnauthorized},
		"a replaced token":    {func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }, http.StatusUnauthorized},
		"a removed token":     {func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+old) }, http.StatusUnauthorized},
		"the token of Pharos": {func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+s.files.Token) }, http.StatusUnauthorized},
		"two tokens":          {func(r *http.Request) { r.Header.Add("Authorization", "Bearer x") }, http.StatusUnauthorized},
		"a web page":          {func(r *http.Request) { r.Header.Set("Origin", "http://"+r.Host) }, http.StatusForbidden},
		"an empty origin":     {func(r *http.Request) { r.Header.Set("Origin", "") }, http.StatusForbidden},
		"a false domain":      {func(r *http.Request) { r.Host = "evil.example.net" }, http.StatusForbidden},
		"another port":        {func(r *http.Request) { r.Host = "localhost:1" }, http.StatusForbidden},
		"another path":        {func(r *http.Request) { r.URL.Path = "/" }, http.StatusNotFound},
		"a large body": {func(r *http.Request) {
			r.Body = io.NopCloser(strings.NewReader(strings.Repeat(" ", 2<<20) + hello))
			r.ContentLength = -1
		}, http.StatusRequestEntityTooLarge},
	} {
		request, err := http.NewRequest(http.MethodPost, address, strings.NewReader(hello))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+second)
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json, text/event-stream")
		test.change(request)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		response.Body.Close()
		if response.StatusCode != test.want {
			t.Errorf("%s: status %d, want %d", name, response.StatusCode, test.want)
		}
	}
	data, err := os.ReadFile(filepath.Join(s.folder, "mcp-agents.json"))
	if err != nil || strings.Contains(string(data), second) || strings.Contains(string(data), "other") {
		t.Errorf("the file with the agents is %s, %v", data, err)
	}
	if _, err := NewToken(s.folder, "A b"); err == nil {
		t.Error("a strange name was accepted")
	}
}

func TestSessionEnds(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	s.options.Config.Servers["notes"] = s.localServer(t, "notes")
	session := NewSession(s.options)
	if Old(session, time.Now().Add(29*time.Minute)) || !Old(session, time.Now().Add(31*time.Minute)) {
		t.Error("the time is wrong")
	}
	client := agent(t, session, modern)
	ask(t, client, "notes__read", nil)
	session.Close()
	events, err := s.store.Events(t.Context(), 10)
	if err != nil || events[0].EventType != "session_ended" {
		t.Errorf("the newest event is %+v, %v", events, err)
	}
	if got, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "notes__read"}); err == nil && !got.IsError {
		t.Errorf("a tool ran after the end: %+v", got)
	}
}

func needsLogin(want string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+want {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// A login goes to one address only.
func TestLoginsOfWebServers(t *testing.T) {
	s := newSetup(t)
	web := newWebServer(t, "crm", needsLogin("right"))
	other := newWebServer(t, "other")
	away := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/mcp", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(away.Close)
	t.Setenv("LOGIN_RIGHT", "right")
	t.Setenv("LOGIN_WRONG", "wrong")
	t.Setenv("LOGIN_BROKEN", "a\r\nHost: evil")
	if err := SaveLogin(s.folder, "moved", "", web.URL+"/mcp", []byte("right")); err != nil {
		t.Fatal(err)
	}
	works := map[string]bool{}
	for name, server := range map[string]Server{
		"right": {URL: web.URL + "/mcp", Login: "env:LOGIN_RIGHT"}, "wrong": {URL: web.URL + "/mcp", Login: "env:LOGIN_WRONG"},
		"broken": {URL: web.URL + "/mcp", Login: "env:LOGIN_BROKEN"}, "missing": {URL: web.URL + "/mcp", Login: "pharos"},
		"unset": {URL: web.URL + "/mcp", Login: "env:LOGIN_NOBODY_SET"}, "without": {URL: web.URL + "/mcp"},
		"moved": {URL: other.URL + "/mcp", Login: "pharos"}, "away": {URL: away.URL + "/mcp", Login: "env:LOGIN_RIGHT"},
	} {
		s.options.Config.Servers[name] = server
	}
	for _, tool := range names(t, agent(t, NewSession(s.options), modern)) {
		name, _, _ := strings.Cut(tool, "__")
		works[name] = true
	}
	if len(works) != 1 || !works["right"] {
		t.Errorf("tools came from %v", works)
	}
	if log := other.log(); log != "" {
		t.Errorf("a login went to another address: %s", log)
	}
}

func TestConfig(t *testing.T) {
	t.Parallel()
	folder := newSetup(t).folder
	if err := MakeConfig(folder); err != nil {
		t.Fatal(err)
	}
	if config, err := ReadConfig(folder); err != nil || len(config.Servers) != 0 {
		t.Errorf("the empty file: %+v, %v", config, err)
	}
	absolute, err := filepath.Abs("x")
	if err != nil {
		t.Fatal(err)
	}
	quoted, err := json.Marshal(absolute)
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{
		`{"servers":{"a":{"command":"npx","args":["-y","x"],"env":{"A":"b"},"logins":{"T":"pharos","U":"env:X"}},"b-c_d":{"url":"https://x.example.com/mcp","login":"browser","client_id":"x"}},"http_port":5000}`: "",
		`{"servers":{"a":{"command":` + string(quoted) + `,"cwd":` + string(quoted) + `}}}`:                                                                                                                        "",
		`{"servers":{"a":{"url":"http://127.0.0.1:9/mcp"},"b":{"url":"http://localhost/mcp"},"c":{"url":"http://[::1]:9/mcp"}}}`:                                                                                   "",
		`{"servers":{"a":{}}}`: "either a command or a url",
		`{"servers":{"a":{"command":"x","url":"https://x.test"}}}`:                  "either a command or a url",
		`{"servers":{"a__b":{"command":"x"}}}`:                                      "the name of a server",
		`{"servers":{"a_":{"command":"x"}}}`:                                        "the name of a server",
		`{"servers":{"A":{"command":"x"}}}`:                                         "the name of a server",
		`{"servers":{"a":{"command":"./x"}}}`:                                       "a plain name or a full path",
		`{"servers":{"a":{"command":"x","cwd":"y"}}}`:                               "cwd needs a full path",
		`{"servers":{"a":{"command":"\\\\host\\share\\a.exe"}}}`:                    " path",
		`{"servers":{"a":{"command":"//host/share/a"}}}`:                            " path",
		`{"servers":{"a":{"command":"x","cwd":"//host/share"}}}`:                    " path",
		`{"servers":{"a":{"command":"x","login":"pharos"}}}`:                        "only for a url",
		`{"servers":{"a":{"command":"x","logins":{"T":"browser"}}}}`:                "a login comes from",
		`{"servers":{"a":{"command":"x","logins":{"T":"abc"}}}}`:                    "a login comes from",
		`{"servers":{"a":{"command":"x","logins":{"T":""}}}}`:                       "logins has a name",
		`{"servers":{"a":{"command":"x","env":{"T":"a"},"logins":{"T":"pharos"}}}}`: "logins has a name",
		`{"servers":{"a":{"command":"x","env":{"A=B":"a"}}}}`:                       "env has a name",
		`{"servers":{"a":{"url":"http://x.example.com/mcp"}}}`:                      "url needs https",
		`{"servers":{"a":{"url":"https://me:x@x.example.com/mcp"}}}`:                "holds a password or key",
		`{"servers":{"a":{"url":"https://x.example.com/mcp#x"}}}`:                   "not a plain web address",
		`{"servers":{"a":{"url":"https://x.test","args":["x"]}}}`:                   "only for a command",
		`{"servers":{"a":{"url":"https://x.test","client_id":"x"}}}`:                "only for the login browser",
		`{"servers":{"a":{"command":"x","env":{"PASSWORD":"hunter2-x"}}}}`:          "looks like it holds a password",
		`{"servers":{"a":{"command":"x","comand":"y"}}}`:                            "there is no setting with this name",
		`{"servers":{},"http_port":80}`:                                             "http_port",
		`{"servers":`:                                                               "line 1",
	} {
		if err := local.SaveNote(folder, "gateway", []byte(text)); err != nil {
			t.Fatal(err)
		}
		_, err := ReadConfig(folder)
		if got := fmt.Sprint(err); (err == nil) != (want == "") || !strings.Contains(got, want) && want != "" || strings.Contains(got, "hunter2") {
			t.Errorf("%s: %v", text, err)
		}
	}
}

// A server on the web must not send the browser to a program on this machine.
func TestAddressesOfASignIn(t *testing.T) {
	for address, want := range map[string][2]bool{ // for a server on the web, and for one here
		"https://login.example.com/x": {true, true}, "http://127.0.0.1:9/x": {false, true}, "http://localhost/x": {false, true},
		"http://login.example.com/x": {false, false}, "file:///c:/x.exe": {false, false}, "javascript:alert(1)": {false, false}, "calc.exe": {false, false},
	} {
		if web, here := CheckURL(address, false) == nil, CheckURL(address, true) == nil; web != want[0] || here != want[1] {
			t.Errorf("%s: %v, %v", address, web, here)
		}
	}
}

func TestProgramOfAProject(t *testing.T) {
	folder := t.TempDir()
	t.Chdir(folder)
	if !InProject(filepath.Join(folder, "bin", "npx.exe")) || InProject(filepath.Join(filepath.Dir(folder), "npx.exe")) {
		t.Error("the folder of the agent is not told apart")
	}
}

func TestLoginStaysWithItsServer(t *testing.T) {
	t.Parallel()
	other := newWebServer(t, "other")
	response, err := WithLogin(t, "https://x.example.com/mcp", "right").Get(other.URL + "/mcp")
	if err == nil {
		response.Body.Close()
	}
	if err == nil || other.log() != "" {
		t.Errorf("another server got the request: %v, %s", err, other.log())
	}
}
