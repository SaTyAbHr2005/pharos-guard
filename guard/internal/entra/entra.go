// Package entra checks the access tokens that Microsoft Entra gives to an app. The facts
// are in docs/connectors.md, section 8.
package entra

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// Address is where the keys are.
	Address = "https://login.microsoftonline.com"
	// oldIssuer is in tokens of version 1.0.
	oldIssuer = "https://sts.windows.net/"

	leeway    = 5 * time.Minute
	freshTime = 12 * time.Hour   // the vendor says that once in 24 hours is a good time to look
	againTime = 30 * time.Second // a stranger can name keys that do not exist, and must not make us ask all the time
	askTime   = 5 * time.Second
	waitTime  = 300 * time.Millisecond // of a request that needs a key
	maxKeys   = 1 << 20
	maxToken  = 16 << 10
)

// Errors never hold a part of a token.
var (
	// ErrAway means that nobody can say if a token is right.
	ErrAway = errors.New("the keys of the vendor cannot be read")

	errForm     = errors.New("it is no token of the right form")
	errKey      = errors.New("no key of this company has signed it")
	errIssuer   = errors.New("another issuer or tenant")
	errAudience = errors.New("it is for another service")
	errApp      = errors.New("it belongs to another app")
	errUser     = errors.New("it belongs to a user and not to an app")
	errTime     = errors.New("it is too old or too new")
)

// ByVendor says whether the vendor has made this token for the company, only not for this
// use. Then the reason helps an admin. Everything else can come from any stranger.
func ByVendor(err error) bool {
	return err == errAudience || err == errApp || err == errUser || err == errTime
}

// Rules says which tokens a company accepts.
type Rules struct {
	Tenant    string   // a GUID in small letters
	Audiences []string // who the token is for
	Apps      []string // who may ask, GUIDs in small letters
}

var guid = regexp.MustCompile(`\A[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\z`)

// IsGUID says whether a text is a GUID in small letters.
func IsGUID(text string) bool { return guid.MatchString(text) }

// Checker keeps the keys of every tenant.
type Checker struct {
	address string
	web     *http.Client
	clock   func() time.Time
	lock    sync.Mutex
	tenants map[string]*tenantKeys
}

type tenantKeys struct {
	keys    map[string]*rsa.PublicKey
	readAt  time.Time     // of the keys
	askedAt time.Time     // the last try
	asking  chan struct{} // closed when the try that runs is over, or nil
}

// New returns a checker. Another address than the one of Microsoft can only be on this
// machine. That is for tests.
func New(address string) (*Checker, error) {
	if address == "" {
		address = Address
	}
	if address != Address {
		place, err := url.Parse(address)
		if err != nil || place.Scheme != "http" || place.User != nil || place.Path != "" || place.RawQuery != "" {
			return nil, errors.New("another address for the keys can only be on this machine")
		}
		if ip := net.ParseIP(place.Hostname()); ip == nil || !ip.IsLoopback() {
			return nil, errors.New("another address for the keys can only be on this machine")
		}
	}
	return &Checker{
		address: address, clock: time.Now, tenants: map[string]*tenantKeys{},
		web: &http.Client{Timeout: askTime, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

type claims struct {
	Issuer   string  `json:"iss"`
	Tenant   string  `json:"tid"`
	Audience string  `json:"aud"`
	App      string  `json:"azp"`
	OldApp   string  `json:"appid"`
	Kind     string  `json:"idtyp"`
	Scope    string  `json:"scp"`
	Expires  float64 `json:"exp"`
	Begins   float64 `json:"nbf"`
}

// Check says why a token is refused. Only ErrAway means that it could be right.
func (c *Checker) Check(ctx context.Context, token string, rules Rules) error {
	parts := strings.Split(token, ".")
	if len(token) > maxToken || len(parts) != 3 {
		return errForm
	}
	var head struct {
		Algorithm string   `json:"alg"`
		Key       string   `json:"kid"`
		Critical  []string `json:"crit"`
	}
	var said claims
	signature, err := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	if err != nil || !read(parts[0], &head) || !read(parts[1], &said) || len(head.Critical) > 0 {
		return errForm
	}
	// The algorithm is fixed. The token has no say in it.
	if head.Algorithm != "RS256" || head.Key == "" {
		return errForm
	}
	// What is cheap comes first, so that a token for somebody else costs no question.
	if said.Tenant != rules.Tenant || said.Issuer != Address+"/"+rules.Tenant+"/v2.0" && said.Issuer != oldIssuer+rules.Tenant+"/" {
		return errIssuer
	}
	key, err := c.key(ctx, rules.Tenant, head.Key)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], signature) != nil {
		return errKey
	}
	now, seconds := c.clock(), func(at float64) time.Time { return time.Unix(int64(min(max(at, 0), 1<<40)), 0) }
	switch {
	case said.Expires <= 0 || !now.Before(seconds(said.Expires).Add(leeway)) || now.Before(seconds(said.Begins).Add(-leeway)):
		return errTime
	case !slices.Contains(rules.Audiences, said.Audience):
		return errAudience
	case said.Scope != "" || said.Kind != "" && said.Kind != "app":
		return errUser
	case (said.App == "") == (said.OldApp == "") || !slices.Contains(rules.Apps, strings.ToLower(said.App+said.OldApp)):
		return errApp
	}
	return nil
}

func read(part string, into any) bool {
	data, err := base64.RawURLEncoding.Strict().DecodeString(part)
	return err == nil && json.Unmarshal(data, into) == nil // a name that is there twice is an error
}

// Know reads the keys of these tenants, so that the first request does not wait.
func (c *Checker) Know(ctx context.Context, tenants []string) error {
	var problem error
	for _, tenant := range tenants {
		done := c.ask(tenant, true)
		if done == nil {
			continue
		}
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
		c.lock.Lock()
		if len(c.tenants[tenant].keys) == 0 {
			problem = ErrAway
		}
		c.lock.Unlock()
	}
	return problem
}

// key returns a key by its name. An old key still counts while the vendor is away.
func (c *Checker) key(ctx context.Context, tenant, name string) (*rsa.PublicKey, error) {
	find := func() (*rsa.PublicKey, bool, int) {
		c.lock.Lock()
		defer c.lock.Unlock()
		one := c.tenants[tenant]
		if one == nil {
			return nil, false, 0
		}
		return one.keys[name], c.clock().Sub(one.readAt) < freshTime, len(one.keys)
	}
	key, fresh, _ := find()
	if key != nil {
		if !fresh {
			c.ask(tenant, false) // in the background
		}
		return key, nil
	}
	if done := c.ask(tenant, false); done != nil {
		select {
		case <-done:
		case <-time.After(waitTime):
		case <-ctx.Done():
		}
	}
	key, _, count := find()
	if key != nil {
		return key, nil
	}
	if count == 0 {
		return nil, ErrAway
	}
	return nil, errKey
}

// ask starts one question for each tenant at a time, and not again right after the last
// one. It returns when that is over, or nil.
func (c *Checker) ask(tenant string, now bool) <-chan struct{} {
	c.lock.Lock()
	defer c.lock.Unlock()
	one := c.tenants[tenant]
	if one == nil {
		one = &tenantKeys{}
		c.tenants[tenant] = one
	}
	if one.asking != nil {
		return one.asking
	}
	if !now && c.clock().Sub(one.askedAt) < againTime {
		return nil
	}
	done := make(chan struct{})
	one.askedAt, one.asking = c.clock(), done
	go func() {
		keys, err := c.download(tenant)
		c.lock.Lock()
		defer c.lock.Unlock()
		if err == nil {
			one.keys, one.readAt = keys, c.clock()
		}
		one.asking = nil
		close(done)
	}()
	return done
}

func (c *Checker) download(tenant string) (map[string]*rsa.PublicKey, error) {
	ctx, cancel := context.WithTimeout(context.Background(), askTime)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.address+"/"+tenant+"/discovery/v2.0/keys", nil)
	if err != nil {
		return nil, ErrAway
	}
	response, err := c.web.Do(request)
	if err != nil {
		return nil, ErrAway
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxKeys+1))
	if err != nil || len(data) > maxKeys || response.StatusCode != http.StatusOK {
		return nil, ErrAway
	}
	return readKeys(data, tenant)
}

// readKeys leaves out what is no key for this tenant.
func readKeys(data []byte, tenant string) (map[string]*rsa.PublicKey, error) {
	var found struct {
		Keys []struct {
			Kind     string `json:"kty"`
			Use      string `json:"use"`
			Name     string `json:"kid"`
			Modulus  string `json:"n"`
			Exponent string `json:"e"`
			Issuer   string `json:"issuer"`
		} `json:"keys"`
	}
	if json.Unmarshal(data, &found) != nil {
		return nil, ErrAway
	}
	keys := map[string]*rsa.PublicKey{}
	for _, one := range found.Keys {
		n, wrong := base64.RawURLEncoding.DecodeString(one.Modulus)
		e, also := base64.RawURLEncoding.DecodeString(one.Exponent)
		if one.Kind != "RSA" || one.Use != "sig" || one.Name == "" || wrong != nil || also != nil || len(n) < 256 || len(e) == 0 || len(e) > 4 {
			continue
		}
		// A key can be for one other tenant only.
		if strings.ReplaceAll(one.Issuer, "{tenantid}", tenant) != Address+"/"+tenant+"/v2.0" {
			continue
		}
		keys[one.Name] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	if len(keys) == 0 {
		return nil, ErrAway
	}
	return keys, nil
}
