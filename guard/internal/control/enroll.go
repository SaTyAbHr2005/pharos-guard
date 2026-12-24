package control

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/envelope"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const (
	signInTime = 5 * time.Minute
	timeFormat = "2006-01-02T15:04:05.000Z"
	donePage   = "<!doctype html><meta charset=utf-8><title>Pharos</title><p>Pharos has the answer. You can close this page and go back to the window where you started."
)

// Enrolled is the answer to a new device.
type Enrolled struct {
	Server         local.Server
	FingerprintKey []byte
}

// Enroll lets the person sign in with show, which opens an address in the
// browser, and registers this device. A key from an earlier enrolment is used
// again, so that the device stays the same.
func Enroll(ctx context.Context, address, company string, key ed25519.PrivateKey, show func(address string) error) (Enrolled, error) {
	web := plainClient()
	var login struct {
		Issuer   string `json:"issuer"`
		ClientID string `json:"client_id"`
	}
	if err := get(ctx, web, address+"/api/v1/companies/"+company+"/sign-in", &login); err != nil {
		if status := (*statusError)(nil); errors.As(err, &status) && status.code == http.StatusNotFound {
			return Enrolled{}, errors.New("the server does not know this company")
		}
		return Enrolled{}, err
	}
	token, err := signIn(ctx, web, login.Issuer, login.ClientID, show)
	if err != nil {
		return Enrolled{}, err
	}
	if key == nil {
		if _, key, err = ed25519.GenerateKey(rand.Reader); err != nil {
			return Enrolled{}, err
		}
	}
	payload, err := json.Marshal(struct {
		TenantID    string `json:"tenant_id"`
		PublicKey   string `json:"public_key"`
		RequestedAt string `json:"requested_at"`
	}{company, base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)), time.Now().UTC().Format(timeFormat)})
	if err != nil {
		return Enrolled{}, err
	}
	body, err := envelope.Seal(envelope.Enrollment, "", payload, key)
	if err != nil {
		return Enrolled{}, err
	}
	data, _, err := call(ctx, web, http.MethodPost, address+"/api/v1/devices/enroll", token, body)
	if status := (*statusError)(nil); errors.As(err, &status) {
		switch status.code {
		case http.StatusBadRequest:
			return Enrolled{}, errors.New("the server refused the enrolment. Is the clock of this computer right?")
		case http.StatusConflict:
			return Enrolled{}, ErrUnknown
		case http.StatusForbidden:
			return Enrolled{}, errors.New("you signed in at another company")
		}
	}
	if err != nil {
		return Enrolled{}, err
	}
	var answer struct {
		TenantID       string   `json:"tenant_id"`
		UserID         string   `json:"user_id"`
		DeviceID       string   `json:"device_id"`
		Groups         []string `json:"groups"`
		SigningKeys    []string `json:"signing_keys"`
		FingerprintKey []byte   `json:"fingerprint_key"`
	}
	if err := json.Unmarshal(data, &answer); err != nil || answer.TenantID != company {
		return Enrolled{}, errors.New("the answer of the server cannot be read")
	}
	return Enrolled{
		local.Server{
			Address: address, TenantID: answer.TenantID, UserID: answer.UserID, DeviceID: answer.DeviceID,
			Groups: answer.Groups, SigningKeys: answer.SigningKeys, Key: key,
		},
		answer.FingerprintKey,
	}, nil
}

func get(ctx context.Context, web *http.Client, address string, into any) error {
	data, _, err := call(ctx, web, http.MethodGet, address, "", nil)
	if err != nil {
		return err
	}
	if json.Unmarshal(data, into) != nil {
		return errors.New("the answer of the server cannot be read")
	}
	return nil
}

// signIn gets an access token with the browser: OpenID Connect with a code, PKCE
// and an address on this machine (RFC 8252).
func signIn(ctx context.Context, web *http.Client, issuer, client string, show func(address string) error) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, signInTime)
	defer cancel()
	if _, err := CheckAddress(issuer); err != nil {
		return "", errors.New("the address of the login service is not safe")
	}
	var about struct {
		Issuer    string `json:"issuer"`
		Authorize string `json:"authorization_endpoint"`
		Token     string `json:"token_endpoint"`
		NamesSelf bool   `json:"authorization_response_iss_parameter_supported"`
	}
	if err := get(ctx, web, strings.TrimRight(issuer, "/")+"/.well-known/openid-configuration", &about); err != nil {
		return "", errors.New("the login service of the company does not answer")
	}
	if about.Issuer != issuer {
		return "", errors.New("the login service has another name")
	}
	for _, address := range []string{about.Authorize, about.Token} {
		if _, err := CheckAddress(address); err != nil {
			return "", errors.New("the address of the login service is not safe")
		}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", errors.New("no port is free for the answer of the browser")
	}
	config := oauth2.Config{
		ClientID: client, RedirectURL: "http://" + listener.Addr().String() + "/callback", Scopes: []string{"openid", "profile", "email"},
		Endpoint: oauth2.Endpoint{AuthURL: about.Authorize, TokenURL: about.Token, AuthStyle: oauth2.AuthStyleInParams},
	}
	state, verifier := rand.Text(), oauth2.GenerateVerifier()
	answers := make(chan string)
	back := &http.Server{
		Handler:           callback(ctx, listener.Addr().String(), state, issuer, about.NamesSelf, answers),
		ReadHeaderTimeout: 5 * time.Second, ErrorLog: log.New(io.Discard, "", 0),
	}
	go func() { _ = back.Serve(listener) }()
	defer stop(back)
	if err := show(config.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))); err != nil {
		return "", err
	}
	select {
	case code := <-answers:
		if code == "" {
			return "", errors.New("the sign-in was refused")
		}
		token, err := config.Exchange(context.WithValue(ctx, oauth2.HTTPClient, web), code, oauth2.VerifierOption(verifier))
		if err != nil { // its text can hold the answer of the login service
			return "", errors.New("the login service did not give a token")
		}
		return token.AccessToken, nil
	case <-ctx.Done():
		return "", errors.New("nobody signed in in time")
	}
}

// callback waits for the browser to come back. An answer that does not belong to
// this sign-in is ignored, because any web page can open this address.
func callback(ctx context.Context, address, state, issuer string, namesSelf bool, answers chan<- string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		same := subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(state)) == 1
		if r.Host != address || r.Method != http.MethodGet || r.URL.Path != "/callback" || !same ||
			namesSelf && query.Get("iss") != issuer {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		_, _ = io.WriteString(w, donePage)
		select {
		case answers <- query.Get("code"):
		case <-ctx.Done():
		}
	})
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
