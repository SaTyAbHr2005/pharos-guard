package mcpgateway

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

const (
	signInTime = 5 * time.Minute
	donePage   = "<!doctype html><meta charset=utf-8><title>Pharos</title><p>Pharos has the answer. You can close this page and go back to the window where you started."
)

// SignIn lets the person sign in to a web server with the browser and keeps the
// login. It returns false when the server asks for none.
func SignIn(ctx context.Context, folder, name string, server Server, browser func(address string) error) (signedIn bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, signInTime)
	defer cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return false, errors.New("no port is free for the answer of the browser")
	}
	answers := make(chan *auth.AuthorizationResult)
	back := &http.Server{
		Handler: callback(ctx, listener.Addr().String(), answers), ReadHeaderTimeout: 5 * time.Second, ErrorLog: log.New(io.Discard, "", 0),
	}
	go func() { _ = back.Serve(listener) }()
	defer stop(back)

	client := plainClient(isHere(server.URL))
	client.CheckRedirect = nil // the SDK then follows one only on the same server
	redirect := "http://" + listener.Addr().String() + "/callback"
	var failed error // the SDK tries again by itself, but the person is asked only once
	config := &auth.AuthorizationCodeHandlerConfig{
		RedirectURL: redirect, RequestRefreshToken: true, Client: client,
		AuthorizationCodeFetcher: func(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			if failed != nil && !signedIn {
				return nil, failed
			}
			failed = errors.New("the sign-in did not succeed")
			// The server chose this address, so it must not start a program.
			if err := checkURL(args.URL, isHere(server.URL)); err != nil {
				return nil, errors.New("the server sent an address for the sign-in that is not safe")
			}
			if err := browser(args.URL); err != nil {
				return nil, err
			}
			select {
			case answer := <-answers:
				if answer.Code == "" {
					failed = errors.New("the sign-in was refused")
					return nil, failed
				}
				return answer, nil
			case <-ctx.Done():
				return nil, errors.New("nobody signed in in time")
			}
		},
		NewTokenSource: func(ctx context.Context, config *oauth2.Config, token *oauth2.Token) (oauth2.TokenSource, error) {
			signedIn = true
			return oauth2.StaticTokenSource(token), saveBrowserLogin(folder, name, server.URL, browserLogin{
				ClientID: config.ClientID, ClientSecret: config.ClientSecret, TokenURL: config.Endpoint.TokenURL, Style: int(config.Endpoint.AuthStyle),
				Access: token.AccessToken, Refresh: token.RefreshToken, Expiry: token.Expiry,
			})
		},
	}
	if server.ClientID != "" {
		config.PreregisteredClient = &oauthex.ClientCredentials{ClientID: server.ClientID}
	} else {
		config.DynamicClientRegistrationConfig = &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName: "Pharos", RedirectURIs: []string{redirect}, TokenEndpointAuthMethod: "none",
			GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"},
		}}
	}
	handler, err := auth.NewAuthorizationCodeHandler(config)
	if err != nil {
		return false, err
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "pharos-gateway", Version: "0"}, &mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{}}).
		Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL, OAuthHandler: handler, DisableStandaloneSSE: true, HTTPClient: client}, nil)
	if err != nil {
		return false, err
	}
	return signedIn, session.Close()
}

// stop ends the server after the browser has the whole page. A browser can also
// hold a connection open without asking anything, so it does not wait for long.
func stop(server *http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if server.Shutdown(ctx) != nil {
		_ = server.Close()
	}
}

// callback waits for the browser to come back. The SDK checks that the answer
// belongs to this sign-in.
func callback(ctx context.Context, address string, answers chan<- *auth.AuthorizationResult) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != address || r.Method != http.MethodGet || r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		query := r.URL.Query()
		if cmp.Or(query.Get("code"), query.Get("error")) == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		_, _ = io.WriteString(w, donePage)
		select {
		case answers <- &auth.AuthorizationResult{Code: query.Get("code"), State: query.Get("state"), Iss: query.Get("iss")}:
		case <-ctx.Done():
		}
	})
}
