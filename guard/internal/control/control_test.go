package control

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/envelope"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

func client(t *testing.T, address string) (*Client, ed25519.PublicKey) {
	t.Helper()
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return New(local.Server{Address: address, TenantID: "ten_x", DeviceID: "dev_y", Key: key}), public
}

func TestAddresses(t *testing.T) {
	for address, want := range map[string]string{
		"https://pharos.example.com":       "https://pharos.example.com",
		"https://pharos.example.com/base/": "https://pharos.example.com/base",
		"http://127.0.0.1:47615":           "http://127.0.0.1:47615",
		"http://[::1]:1":                   "http://[::1]:1",
		"http://pharos.example.com":        "",
		"http://127.0.0.1.example.com":     "",
		"https://user:pw@example.com":      "",
		"https://example.com?x=1":          "",
		"https://example.com#x":            "",
		"file:///etc/passwd":               "",
		"pharos.example.com":               "",
		"":                                 "",
	} {
		if got, err := CheckAddress(address); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v", address, got, err)
		}
	}
}

// Neither the events nor the token may go anywhere else.
func TestRedirectsAreNotFollowed(t *testing.T) {
	reached := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer other.Close()
	for _, status := range []int{301, 302, 307, 308} {
		server := httptest.NewServer(http.RedirectHandler(other.URL, status))
		c, _ := client(t, server.URL)
		if _, err := c.Send(t.Context(), nil); err == nil {
			t.Errorf("%d: sent", status)
		}
		if _, err := c.Bundle(t.Context()); err == nil {
			t.Errorf("%d: downloaded", status)
		}
		server.Close()
	}
	if reached {
		t.Error("the other server was asked")
	}
}

func TestAnswers(t *testing.T) {
	var status int
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	c, _ := client(t, server.URL)
	for _, test := range []struct {
		status int
		body   string
		want   error // nil here means any other error
	}{
		{400, "", ErrRefused}, {413, "", ErrRefused}, {422, "", ErrRefused},
		{401, "", ErrUnknown}, {403, "", ErrUnknown},
		{200, `{"accepted":0,"bundle_version":0,"groups":[]}`, nil}, // it was sent one event
		{200, "<html>", nil}, {200, "", nil}, {204, "", nil}, {404, "", nil}, {500, "secret text", nil},
	} {
		status, body = test.status, test.body
		_, err := c.Send(t.Context(), make([]contracts.Event, 1))
		if err == nil || test.want != nil && !errors.Is(err, test.want) || test.want == nil && (errors.Is(err, ErrRefused) || errors.Is(err, ErrUnknown)) {
			t.Errorf("%d %q: %v", test.status, test.body, err)
		}
		if err != nil && (strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), server.URL)) {
			t.Errorf("the error says too much: %v", err)
		}
	}
	if status = 404; true {
		if _, err := c.Bundle(t.Context()); !errors.Is(err, ErrNoBundle) {
			t.Errorf("got %v", err)
		}
	}
}

func TestAnswersToARequestForAnApproval(t *testing.T) {
	const id = "apr_01MAH2YB6B9JZAATB9Z45T92ZG"
	var body []byte
	var wait time.Duration
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-time.After(wait):
		case <-r.Context().Done():
		}
		_, _ = w.Write(body)
	}))
	defer server.Close()
	c, _ := client(t, server.URL)
	public, signs, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	_, stranger, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	c.server.SigningKeys = []string{base64.StdEncoding.EncodeToString(public)}
	request := ApprovalRequest{Approval: contracts.Approval{
		SchemaVersion: contracts.Version, ApprovalID: id, Status: "pending", TenantID: "ten_local", RequestedBy: "usr_local",
		SessionID: "ses_01MAH2YB1Q5B81W74ME4CZFSH0", ActionID: "act_01MAH2YB2WMTB8V4HKF3WM3TB9", ActionHash: "sha256:" + strings.Repeat("0", 64),
		Summary: "Read a.", PolicyIDs: []string{}, Approvers: []string{"security"}, Decisions: []contracts.ApprovalDecision{},
		RequestedAt: "2026-12-23T09:15:30.300Z", ExpiresAt: "2026-12-24T09:15:30.300Z",
	}}
	for name, test := range map[string]struct {
		field string
		value any
		want  bool
	}{
		"good":                   {"status", "pending", true},
		"used":                   {"status", "used", true},
		"rejected":               {"status", "rejected", true},
		"two groups":             {"approvers", []string{"security", "legal"}, true},
		"a page on this machine": {"url", "http://127.0.0.1:47618/approvals/" + id, true},
		"approved":               {"status", "approved", false},
		"no status":              {"status", nil, false},
		"another ID":             {"approval_id", "act_01MAH2YB2WMTB8V4HKF3WM3TB9", false},
		"no ID":                  {"approval_id", "", false},
		"a local ID":             {"approval_id", "ten_local", false},
		"no groups":              {"approvers", []string{}, false},
		"twice the same group":   {"approvers", []string{"a", "a"}, false},
		"self and a group":       {"approvers", []string{"self", "a"}, false},
		"a hidden sign":          {"approvers", []string{"secu\u200brity"}, false},
		"no page":                {"url", "", false},
		"http":                   {"url", "http://pharos.example.com/a", false},
		"another scheme":         {"url", "javascript:alert(1)", false},
		"a login in the page":    {"url", "https://good.example.com@evil.example.net/a", false},
		"a line break":           {"url", "https://pharos.example.com/a\nb", false},
		"a turned text":          {"url", "https://pharos.example.com/\u202ea", false},
		"a long page":            {"url", "https://pharos.example.com/" + strings.Repeat("a", 480), false},
		"no time":                {"expires_at", "tomorrow", false},
		"an old answer":          {"request_id", "apr_01MAH2YB6B9JZAATB9Z45T92ZZ", false},
		"another action":         {"action_hash", "sha256:" + strings.Repeat("1", 64), false},
		"another device":         {"device_id", "dev_z", false},
		"another server":         {"stranger", true, false},
		"no signature":           {"unsigned", true, false},
		"a bundle":               {"bundle", true, false},
	} {
		answer := map[string]any{"approval_id": id, "status": "pending", "approvers": []string{"security"}, "url": "https://pharos.example.com/approvals/" + id, "expires_at": "2026-12-24T09:15:30.300Z",
			"request_id": id, "action_hash": request.Approval.ActionHash, "device_id": "dev_y"}
		answer[test.field] = test.value
		body, _ = json.Marshal(answer)
		key, kind := signs, approvalAnswer
		if test.field == "stranger" {
			key = stranger
		}
		if test.field == "bundle" {
			kind = "application/vnd.pharos.bundle+json"
		}
		if test.field != "unsigned" {
			if body, err = envelope.Seal(kind, "", body, key); err != nil {
				t.Fatal(err)
			}
		}
		got, err := c.RequestApproval(t.Context(), request)
		if (err == nil) != test.want || err != nil && got.Status != "" {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	wait = 30 * time.Second
	began := time.Now()
	if _, err := c.RequestApproval(t.Context(), request); err == nil || time.Since(began) > 10*time.Second {
		t.Errorf("a slow server: %v after %v", err, time.Since(began))
	}
	request.Approval.Summary = ""
	if _, err := c.RequestApproval(t.Context(), request); err == nil {
		t.Error("a wrong request was sent")
	}
}

// The clock of a laptop can be wrong by hours.
func TestTokenFitsTheClockOfTheServer(t *testing.T) {
	ahead, asked := 3*time.Hour, 0
	var token string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		token = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.Header().Set("Date", time.Now().Add(ahead).UTC().Format(http.TimeFormat))
		if asked == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"accepted":0,"bundle_version":0,"groups":[]}`))
	}))
	defer server.Close()
	c, public := client(t, server.URL)
	if _, err := c.Send(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if asked != 2 {
		t.Errorf("the server was asked %d times", asked)
	}
	parts := strings.Split(token, ".")
	signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if !ed25519.Verify(public, []byte(parts[0]+"."+parts[1]), signature) {
		t.Error("the signature is wrong")
	}
	data, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Issuer string `json:"iss"`
		Made   int64  `json:"iat"`
		Ends   int64  `json:"exp"`
	}
	if err := json.Unmarshal(data, &claims); err != nil {
		t.Fatal(err)
	}
	off := time.Until(time.Unix(claims.Made, 0)) - ahead
	if claims.Issuer != "ten_x/dev_y" || claims.Ends-claims.Made != 60 || off.Abs() > 5*time.Second {
		t.Errorf("got %+v, off by %v", claims, off)
	}
}

// Any web page can open the address that waits for the browser.
func TestCallbackTakesOnlyItsOwnAnswer(t *testing.T) {
	const right = "/callback?code=c&state=right&iss=https%3A%2F%2Flogin.example.com"
	for target, taken := range map[string]bool{
		right: true,
		"/callback?error=access_denied&state=right&iss=https%3A%2F%2Flogin.example.com": true,
		"/callback?code=c&state=wrong&iss=https%3A%2F%2Flogin.example.com":              false,
		"/callback?code=c&iss=https%3A%2F%2Flogin.example.com":                          false,
		"/callback?code=c&state=right&iss=https%3A%2F%2Fevil.example.com":               false,
		"/callback?code=c&state=right":                                                  false,
		"/other?code=c&state=right&iss=https%3A%2F%2Flogin.example.com":                 false,
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		answers := make(chan string, 1)
		handler := callback(ctx, "127.0.0.1:5", "right", "https://login.example.com", true, answers)
		for _, request := range []*http.Request{
			httptest.NewRequest("POST", target, nil), httptest.NewRequest("GET", target, nil),
		} {
			request.Host = "127.0.0.1:5"
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if (recorder.Code == http.StatusOK) != (taken && request.Method == "GET") {
				t.Errorf("%s %s: %d", request.Method, target, recorder.Code)
			}
		}
		if got := len(answers) == 1; got != taken {
			t.Errorf("%s: taken %v", target, got)
		}
		cancel()
	}
	request := httptest.NewRequest("GET", right, nil)
	request.Host = "evil.example.com"
	recorder := httptest.NewRecorder()
	callback(t.Context(), "127.0.0.1:5", "right", "https://login.example.com", true, nil).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotFound {
		t.Error("another host was taken")
	}
}

func TestLoginServicesThatAreNotTaken(t *testing.T) {
	var about map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _ = json.MarshalWrite(w, about) }))
	defer server.Close()
	never := func(string) error { t.Error("the browser was opened"); return errors.New("no") }
	good := map[string]any{"issuer": server.URL, "authorization_endpoint": server.URL + "/a", "token_endpoint": server.URL + "/t"}
	for name, change := range map[string]map[string]any{
		"another name":          {"issuer": "https://evil.example.com"},
		"a program":             {"authorization_endpoint": "file:///c:/windows/system32/calc.exe"},
		"without https":         {"authorization_endpoint": "http://login.example.com"},
		"a token without https": {"token_endpoint": "http://login.example.com"},
	} {
		about = map[string]any{}
		for _, from := range []map[string]any{good, change} {
			for key, value := range from {
				about[key] = value
			}
		}
		if _, err := signIn(t.Context(), plainClient(), server.URL, "pharos", never); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	if _, err := signIn(t.Context(), plainClient(), "http://login.example.com", "pharos", never); err == nil {
		t.Error("an issuer without https was taken")
	}
	about = good
	opened := ""
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_, err := signIn(ctx, plainClient(), server.URL, "pharos", func(page string) error { opened = page; return nil })
	page, _ := url.Parse(opened)
	query := page.Query()
	if err == nil || query.Get("code_challenge_method") != "S256" || len(query.Get("state")) < 20 || !strings.HasPrefix(query.Get("redirect_uri"), "http://127.0.0.1:") {
		t.Errorf("got %s, %v", opened, err)
	}
}

// The page tells the person to go back, also when they refused.
func TestTheBrowserGetsTheWholePage(t *testing.T) {
	var address string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.MarshalWrite(w, map[string]any{"issuer": address, "authorization_endpoint": address + "/a", "token_endpoint": address + "/t"})
	}))
	defer server.Close()
	address = server.URL
	for range 20 {
		pages := make(chan string, 1)
		_, err := signIn(t.Context(), plainClient(), address, "pharos", func(page string) error {
			asked, err := url.Parse(page)
			if err != nil {
				return err
			}
			query := asked.Query()
			back := query.Get("redirect_uri") + "?" + url.Values{"error": {"access_denied"}, "state": {query.Get("state")}, "iss": {address}}.Encode()
			go func() {
				response, err := http.Get(back)
				if err != nil {
					pages <- err.Error()
					return
				}
				defer response.Body.Close()
				data, err := io.ReadAll(response.Body)
				if err != nil {
					data = []byte(err.Error())
				}
				pages <- string(data)
			}()
			return nil
		})
		if page := <-pages; err == nil || page != donePage {
			t.Fatalf("got %q, %v", page, err)
		}
	}
}
