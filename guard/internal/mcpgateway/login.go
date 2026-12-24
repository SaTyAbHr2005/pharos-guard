package mcpgateway

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

// webLogin is the name of the login of a web server in its note.
const webLogin = "Authorization"

var (
	errLogin   = errors.New("its login is missing or no longer works. Give it a new one with: pharos-edge mcp login")
	errAddress = errors.New("its address changed since the login was made. Make a new one with: pharos-edge mcp login")
)

// kept is one login in mcp-login-<server>.json. Everything but the address is
// encrypted, and the address decides where it may go.
type kept struct {
	URL    string `json:"url,omitzero"`
	Sealed []byte `json:"sealed"`
}

func loginNote(server string) string { return "mcp-login-" + server }

func readKept(folder, server string) (map[string]kept, error) {
	data, err := local.ReadNote(folder, loginNote(server))
	if err != nil {
		return nil, err
	}
	logins := map[string]kept{}
	if data != nil && json.Unmarshal(data, &logins) != nil {
		return nil, errors.New(loginNote(server) + ".json: damaged")
	}
	return logins, nil
}

// SaveLogin keeps a login for one server. For a web server, the variable is
// empty and address is where the login may go.
func SaveLogin(folder, server, name, address string, login []byte) error {
	logins, err := readKept(folder, server)
	if err != nil {
		return err
	}
	if name == "" {
		name = webLogin
	}
	sealed, err := local.Protect(login)
	if err != nil {
		return errors.New("the login cannot be protected")
	}
	logins[name] = kept{address, sealed}
	data, err := json.Marshal(logins, json.Deterministic(true))
	if err != nil {
		return err
	}
	return local.SaveNote(folder, loginNote(server), data)
}

func openKept(folder, server, name, address string) ([]byte, error) {
	logins, err := readKept(folder, server)
	if err != nil {
		return nil, err
	}
	login, found := logins[name]
	switch {
	case !found:
		return nil, errLogin
	case login.URL != address:
		return nil, errAddress
	}
	data, err := local.Unprotect(login.Sealed)
	if err != nil {
		return nil, errLogin
	}
	return data, nil
}

// readLogin returns a login that is only a text.
func readLogin(folder, server, name, source, address string) (string, error) {
	var login string
	if from, env := strings.CutPrefix(source, "env:"); env {
		login = os.Getenv(from)
	} else {
		data, err := openKept(folder, server, name, address)
		if err != nil {
			return "", err
		}
		login = string(data)
	}
	if login == "" || strings.ContainsFunc(login, func(r rune) bool { return r < ' ' || r > '~' }) {
		return "", errLogin
	}
	return login, nil
}

// openLogin returns how to get the login of a web server, or nothing when it
// needs none.
func openLogin(folder, server string, config Server) (func(context.Context) (string, error), error) {
	switch config.Login {
	case "":
		return nil, nil
	case "browser":
		signed := &signedIn{folder: folder, server: server, address: config.URL}
		if _, err := signed.token(context.Background(), false); err != nil {
			return nil, err
		}
		return func(ctx context.Context) (string, error) { return signed.token(ctx, true) }, nil
	}
	login, err := readLogin(folder, server, webLogin, config.Login, config.URL)
	if err != nil {
		return nil, err
	}
	return func(context.Context) (string, error) { return login, nil }, nil
}

// browserLogin is what a sign-in with the browser leaves behind.
type browserLogin struct {
	ClientID     string    `json:"client_id"`
	ClientSecret string    `json:"client_secret,omitzero"`
	TokenURL     string    `json:"token_url"`
	Style        int       `json:"style"`
	Access       string    `json:"access"`
	Refresh      string    `json:"refresh,omitzero"`
	Expiry       time.Time `json:"expiry,omitzero"`
}

func (b browserLogin) valid() bool {
	return b.Access != "" && (b.Expiry.IsZero() || time.Until(b.Expiry) > time.Minute)
}

func saveBrowserLogin(folder, server, address string, login browserLogin) error {
	data, err := json.Marshal(login)
	if err != nil {
		return err
	}
	return SaveLogin(folder, server, "", address, data)
}

// signedIn renews the token of a sign-in with the browser.
type signedIn struct {
	folder, server, address string

	turn  sync.Mutex
	login browserLogin
}

func (s *signedIn) token(ctx context.Context, renew bool) (string, error) {
	s.turn.Lock()
	defer s.turn.Unlock()
	if s.login.valid() {
		return s.login.Access, nil
	}
	// Another gateway may have renewed it already, and the old one is then gone.
	data, err := openKept(s.folder, s.server, webLogin, s.address)
	if err != nil {
		return "", err
	}
	if json.Unmarshal(data, &s.login) != nil {
		return "", errLogin
	}
	if s.login.valid() || !renew {
		return s.login.Access, nil
	}
	if s.login.Refresh == "" || checkURL(s.login.TokenURL, isHere(s.address)) != nil {
		return "", errLogin
	}
	config := oauth2.Config{ClientID: s.login.ClientID, ClientSecret: s.login.ClientSecret,
		Endpoint: oauth2.Endpoint{TokenURL: s.login.TokenURL, AuthStyle: oauth2.AuthStyle(s.login.Style)}}
	token, err := config.TokenSource(context.WithValue(ctx, oauth2.HTTPClient, plainClient(isHere(s.address))), &oauth2.Token{RefreshToken: s.login.Refresh}).Token()
	if err != nil {
		return "", errLogin // its own text can hold what the server said
	}
	s.login.Access, s.login.Expiry = token.AccessToken, token.Expiry
	if token.RefreshToken != "" {
		s.login.Refresh = token.RefreshToken
	}
	if err := saveBrowserLogin(s.folder, s.server, s.address, s.login); err != nil {
		return "", fmt.Errorf("the renewed login cannot be kept: %w", err)
	}
	return s.login.Access, nil
}

// plainClient is for the addresses that a sign-in needs. The server chooses
// them, so an open line and a detour are refused.
func plainClient(here bool) *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: roundTrip(func(request *http.Request) (*http.Response, error) {
			if err := checkURL(request.URL.String(), here); err != nil {
				return nil, errors.New("a sign-in address needs https")
			}
			response, err := http.DefaultTransport.RoundTrip(request)
			if err == nil {
				response.Body = http.MaxBytesReader(nil, response.Body, 1<<20)
			}
			return response, err
		}),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (r roundTrip) RoundTrip(request *http.Request) (*http.Response, error) { return r(request) }
