package mcpgateway_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	. "github.com/SaTyAbHr2005/pharos-guard/guard/internal/mcpgateway"
)

// loginServer is a web server for MCP that is also its own login server. Its
// access tokens count up, and each one works until the next one is made.
type loginServer struct {
	*httptest.Server
	turn    sync.Mutex
	count   int
	refresh string
	expires int
	asked   []string // what came to the address for tokens
}

func newLoginServer(t *testing.T) *loginServer {
	l := &loginServer{expires: 3600}
	mcpServer := newWebServer(t, "crm").Config.Handler
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, status int, value map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		l.turn.Lock()
		now := fmt.Sprintf("Bearer access-%d", l.count)
		l.turn.Unlock()
		if l.count == 0 || r.Header.Get("Authorization") != now {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+l.URL+`/.well-known/oauth-protected-resource/mcp"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mcpServer.ServeHTTP(w, r)
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{"resource": l.URL + "/mcp", "authorization_servers": []string{l.URL}})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{
			"issuer": l.URL, "authorization_endpoint": l.URL + "/authorize", "token_endpoint": l.URL + "/token", "registration_endpoint": l.URL + "/register",
			"response_types_supported": []string{"code"}, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"},
		})
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		in["client_id"] = "client-1"
		reply(w, 201, in)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		l.turn.Lock()
		defer l.turn.Unlock()
		l.asked = append(l.asked, r.Form.Get("grant_type"))
		if r.Form.Get("grant_type") == "refresh_token" && r.Form.Get("refresh_token") != l.refresh || r.Form.Get("client_id") != "client-1" {
			reply(w, 400, map[string]any{"error": "invalid_grant"})
			return
		}
		l.count++
		l.refresh = fmt.Sprintf("refresh-%d", l.count)
		reply(w, 200, map[string]any{"access_token": fmt.Sprintf("access-%d", l.count), "token_type": "Bearer", "expires_in": l.expires, "refresh_token": l.refresh})
	})
	l.Server = httptest.NewServer(mux)
	t.Cleanup(l.Close)
	return l
}

// person is what a browser does after the person agreed.
func person(t *testing.T, change func(url.Values)) func(string) error {
	return func(address string) error {
		asked, err := url.Parse(address)
		if err != nil {
			return err
		}
		query := asked.Query()
		answer := url.Values{"code": {"code-1"}, "state": {query.Get("state")}}
		if change != nil {
			change(answer)
		}
		back := query.Get("redirect_uri") + "?" + answer.Encode()
		go func() {
			response, err := http.Get(back)
			if err != nil {
				t.Error(err)
				return
			}
			defer response.Body.Close()
			if page, err := io.ReadAll(response.Body); err != nil || !strings.HasSuffix(string(page), "where you started.") {
				t.Errorf("the browser got %q, %v", page, err)
			}
		}()
		return nil
	}
}

func TestSignInWithTheBrowser(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	web := newLoginServer(t)
	web.expires = 1 // so the gateway has to renew it at once
	server := Server{URL: web.URL + "/mcp", Login: "browser"}
	s.options.Config.Servers["crm"] = server
	if signedIn, err := SignIn(t.Context(), s.folder, "crm", server, person(t, nil)); err != nil || !signedIn {
		t.Fatalf("signed in: %v, %v", signedIn, err)
	}
	web.expires = 3600
	for range 2 { // the second session uses what the first one renewed
		client := agent(t, NewSession(s.options), modern)
		if got, failed := ask(t, client, "crm__read", nil); failed || !strings.Contains(got, "a note from crm") {
			t.Fatalf("got %s", got)
		}
	}
	if asked := strings.Join(web.asked, " "); asked != "authorization_code refresh_token" {
		t.Errorf("the login server was asked for %s", asked)
	}
}

func TestSignInThatFails(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	web := newLoginServer(t)
	server := Server{URL: web.URL + "/mcp", Login: "browser"}
	for name, change := range map[string]func(url.Values){
		"the person refuses":   func(q url.Values) { q.Del("code"); q.Set("error", "access_denied") },
		"somebody else's code": func(q url.Values) { q.Set("state", "wrong") },
	} {
		opened, answer := 0, person(t, change)
		signedIn, err := SignIn(t.Context(), s.folder, "crm", server, func(address string) error {
			opened++
			return answer(address)
		})
		if err == nil || signedIn || opened != 1 {
			t.Errorf("%s: %v, %v, the browser opened %d times", name, signedIn, err, opened)
		}
	}
	if web.count != 0 {
		t.Error("a token was made")
	}
	open := newWebServer(t, "crm")
	if signedIn, err := SignIn(t.Context(), s.folder, "crm", Server{URL: open.URL + "/mcp", Login: "browser"}, func(string) error { t.Error("the browser opened"); return nil }); err != nil || signedIn {
		t.Errorf("a server without a login: %v, %v", signedIn, err)
	}
}
