package entra

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	tenant = "11111111-1111-1111-1111-111111111111"
	other  = "99999999-9999-9999-9999-999999999999"
	app    = "22222222-2222-2222-2222-222222222222"
	us     = "https://pharos.example.com"
)

type fields = map[string]any

// service is a pretend key service. Its keys are made for the test.
type service struct {
	*httptest.Server
	key   *rsa.PrivateKey
	name  atomic.Value // of the key
	asked atomic.Int64
	away  atomic.Bool
}

func start(t *testing.T) (*service, *Checker) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s := &service{key: key}
	s.name.Store("one")
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.asked.Add(1)
		if s.away.Load() || r.URL.Path != "/"+tenant+"/discovery/v2.0/keys" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(s.keys("https://login.microsoftonline.com/{tenantid}/v2.0"))
	}))
	t.Cleanup(s.Close)
	c, err := New(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	return s, c
}

func encode(data []byte) string { return base64.RawURLEncoding.EncodeToString(data) }

func (s *service) keys(issuer string) []byte {
	data, _ := json.Marshal(fields{"keys": []any{fields{
		"kty": "RSA", "use": "sig", "kid": s.name.Load(), "issuer": issuer, "n": encode(s.key.N.Bytes()), "e": encode(big.NewInt(int64(s.key.E)).Bytes()),
	}}})
	return data
}

func (s *service) token(change func(head, body fields)) string {
	now := time.Now().Unix()
	head := fields{"typ": "JWT", "alg": "RS256", "kid": s.name.Load()}
	body := fields{"iss": Address + "/" + tenant + "/v2.0", "tid": tenant, "aud": us, "azp": app, "ver": "2.0", "nbf": now - 60, "exp": now + 3600, "oid": other, "sub": other}
	if change != nil {
		change(head, body)
	}
	first, _ := json.Marshal(head)
	second, _ := json.Marshal(body)
	signed := encode(first) + "." + encode(second)
	sum := sha256.Sum256([]byte(signed))
	signature, _ := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, sum[:])
	return signed + "." + encode(signature)
}

var rules = Rules{Tenant: tenant, Audiences: []string{us}, Apps: []string{app}}

func TestTokens(t *testing.T) {
	s, c := start(t)
	good := s.token(nil)
	if err := c.Check(t.Context(), good, rules); err != nil {
		t.Fatal(err)
	}
	old := func(_, b fields) {
		b["iss"], b["ver"], b["appid"] = "https://sts.windows.net/"+tenant+"/", "1.0", strings.ToUpper(app)
		delete(b, "azp")
	}
	if err := c.Check(t.Context(), s.token(old), rules); err != nil {
		t.Errorf("version 1.0: %v", err)
	}
	if err := c.Check(t.Context(), s.token(func(_, b fields) { b["idtyp"] = "app" }), rules); err != nil {
		t.Errorf("idtyp: %v", err)
	}
	set := func(name string, value any) string { return s.token(func(_, b fields) { b[name] = value }) }
	head := func(name string, value any) string { return s.token(func(h, _ fields) { h[name] = value }) }
	parts := strings.Split(good, ".")
	now := time.Now().Unix()
	for name, one := range map[string]struct {
		token string
		want  error
	}{
		"nothing": {"", errForm}, "two parts": {parts[0] + "." + parts[1], errForm}, "no JSON": {"a.b.c", errForm}, "too long": {good + strings.Repeat("a", maxToken), errForm},
		"no signature": {parts[0] + "." + parts[1] + ".", errKey}, "another body": {parts[0] + "." + strings.Split(set("exp", now+99999), ".")[1] + "." + parts[2], errKey},
		"alg none": {head("alg", "none"), errForm}, "alg HS256": {head("alg", "HS256"), errForm}, "crit": {head("crit", []string{"x"}), errForm}, "no kid": {head("kid", ""), errForm},
		"another key":    {head("kid", "two"), errKey},
		"another tenant": {set("tid", other), errIssuer}, "another issuer": {set("iss", Address+"/"+other+"/v2.0"), errIssuer}, "no issuer": {set("iss", ""), errIssuer},
		"another service": {set("aud", "https://graph.microsoft.com"), errAudience}, "a longer address": {set("aud", us+"/"), errAudience},
		"another app": {set("azp", other), errApp}, "no app": {set("azp", ""), errApp}, "two apps": {set("appid", app), errApp},
		"a user": {set("scp", "access"), errUser}, "a user by its type": {set("idtyp", "user"), errUser},
		"old": {set("exp", now-600), errTime}, "without an end": {set("exp", 0), errTime}, "too new": {set("nbf", now+600), errTime},
	} {
		if err := c.Check(t.Context(), one.token, rules); err != one.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The same name twice could be read in two ways.
	twice := encode([]byte(`{"alg":"RS256","kid":"one","kid":"one"}`)) + "." + parts[1] + "." + parts[2]
	if err := c.Check(t.Context(), twice, rules); err != errForm {
		t.Error(err)
	}
}

func TestKeysChange(t *testing.T) {
	s, c := start(t)
	now := time.Now()
	c.clock = func() time.Time { return now }
	if err := c.Know(t.Context(), []string{tenant}); err != nil {
		t.Fatal(err)
	}
	s.name.Store("two")
	if err := c.Check(t.Context(), s.token(nil), rules); err != errKey {
		t.Errorf("it asked again at once: %v", err)
	}
	now = now.Add(againTime)
	if err := c.Check(t.Context(), s.token(nil), rules); err != nil {
		t.Errorf("the new key: %v", err)
	}
	// Strangers with unknown keys do not make it ask all the time.
	asked := s.asked.Load()
	for range 50 {
		_ = c.Check(t.Context(), s.token(func(h, _ fields) { h["kid"] = "x" }), rules)
	}
	if s.asked.Load() != asked {
		t.Errorf("it asked %d times", s.asked.Load()-asked)
	}
	// While the vendor is away, a known key goes on.
	s.away.Store(true)
	now = now.Add(24 * time.Hour)
	if err := c.Check(t.Context(), s.token(func(_, b fields) { b["exp"], b["nbf"] = now.Unix()+60, now.Unix() }), rules); err != nil {
		t.Errorf("an old key: %v", err)
	}
}

func TestNobodyCanSay(t *testing.T) {
	s, c := start(t)
	s.away.Store(true)
	if err := c.Know(t.Context(), []string{tenant}); err != ErrAway {
		t.Error(err)
	}
	if err := c.Check(t.Context(), s.token(nil), rules); err != ErrAway {
		t.Error(err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.Check(ended, s.token(nil), rules); err != ErrAway {
		t.Error(err)
	}
}

func TestKeysForSomebodyElse(t *testing.T) {
	s, _ := start(t)
	if _, err := readKeys(s.keys(Address+"/"+other+"/v2.0"), tenant); err != ErrAway {
		t.Error("a key of another tenant counts")
	}
	if keys, err := readKeys(s.keys(Address+"/"+tenant+"/v2.0"), tenant); err != nil || len(keys) != 1 {
		t.Error(err)
	}
	for _, data := range []string{``, `{}`, `{"keys":[{"kty":"RSA","use":"sig","kid":"a","n":"AQAB","e":"AQAB"}]}`} {
		if _, err := readKeys([]byte(data), tenant); err != ErrAway {
			t.Error(data)
		}
	}
}

func TestAddress(t *testing.T) {
	for _, address := range []string{"https://login.example.com", "http://login.example.com", "http://10.0.0.1", "http://localhost.example.com", "http://127.0.0.1/x", "ftp://127.0.0.1"} {
		if _, err := New(address); err == nil {
			t.Error(address)
		}
	}
	if c, err := New(""); err != nil || c.address != Address {
		t.Error(err)
	}
}
