package main

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/entra"
)

const (
	entraTenant = "11111111-1111-1111-1111-111111111111"
	entraApp    = "22222222-2222-2222-2222-222222222222"
	audience    = "https://pharos.example.com"
)

// pretendEntra gives keys and tokens that are made for this test.
type pretendEntra struct {
	*httptest.Server
	key *rsa.PrivateKey
}

func newEntra(t testing.TB) *pretendEntra {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	data, _ := json.Marshal(fields{"keys": []any{fields{
		"kty": "RSA", "use": "sig", "kid": "one", "issuer": entra.Address + "/{tenantid}/v2.0", "n": encode(key.N.Bytes()), "e": encode(big.NewInt(int64(key.E)).Bytes()),
	}}})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) }))
	t.Cleanup(server.Close)
	return &pretendEntra{server, key}
}

func (p *pretendEntra) token(audience string) string {
	encode, now := base64.RawURLEncoding.EncodeToString, time.Now().Unix()
	head, _ := json.Marshal(fields{"typ": "JWT", "alg": "RS256", "kid": "one"})
	body, _ := json.Marshal(fields{"iss": entra.Address + "/" + entraTenant + "/v2.0", "tid": entraTenant, "aud": audience, "azp": entraApp, "nbf": now, "exp": now + 3600})
	text := encode(head) + "." + encode(body)
	sum := sha256.Sum256([]byte(text))
	signature, _ := rsa.SignPKCS1v15(rand.Reader, p.key, crypto.SHA256, sum[:])
	return text + "." + encode(signature)
}

func studioJSON() fields {
	return fields{"tenant": entraTenant, "audiences": []string{audience}, "apps": []string{entraApp}}
}

func newStudio(t *testing.T) (*vendors, *pretendEntra, *safeBuffer) {
	t.Helper()
	data, _ := json.Marshal(fields{company: fields{"copilot_studio": studioJSON()}})
	v, log := newListener(t, data)
	service := newEntra(t)
	tokens, err := entra.New(service.URL)
	if err != nil {
		t.Fatal(err)
	}
	v.tokens = tokens
	return v, service, log
}

func studioBody(t testing.TB, old, new string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "internal", "connectors", "copilotstudio", "testdata", "from-docs-request.json"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "tenant-guid", entraTenant)
	if old != "" && !strings.Contains(text, old) {
		t.Fatalf("%s is not there", old)
	}
	return []byte(strings.Replace(text, old, new, 1))
}

func TestStudioChecks(t *testing.T) {
	v, service, log := newStudio(t)
	good := "Bearer " + service.token(audience)
	const analyze = "/analyze-tool-execution?api-version=2099-01-01"
	for _, one := range []struct {
		name, method, path, token string
		body                      []byte
		early                     bool
		want                      int
		says                      string
	}{
		{"another company", "POST", "ten_01MAH2YAY8G7WRS80YJJNESXWM" + analyze, good, nil, true, 404, `"errorCode":404`},
		{"another path", "POST", company + "/other", good, nil, true, 404, ""},
		{"GET", "GET", company + analyze, good, nil, true, 404, ""},
		{"no token", "POST", company + analyze, "", nil, true, 401, ""},
		{"no bearer", "POST", company + analyze, "Basic abc", nil, true, 401, ""},
		{"a token for another service", "POST", company + analyze, "Bearer " + service.token("https://graph.microsoft.com"), nil, true, 401, `"httpStatus":401`},
		{"validate without a token", "POST", company + "/validate", "", nil, true, 401, ""},
		{"validate without policies", "POST", company + "/validate", good, nil, false, 503, ""},
		{"without policies", "POST", company + analyze, good, studioBody(t, "", ""), false, 503, ""},
		// From here on, everything that is wrong is a block and no error.
		{"nobody can read it", "POST", company + analyze, good, []byte(`{"plannerContext":` + privateText), false, 200, `"blockAction":true,"reasonCode":4`},
		{"too deep", "POST", company + analyze, good, studioBody(t, `"hacker@evil.com"`, strings.Repeat("[", 10_001)+strings.Repeat("]", 10_001)), false, 200, `"blockAction":true`},
		{"another tenant of the agent", "POST", company + analyze, good, studioBody(t, entraTenant, "99999999-9999-9999-9999-999999999999"), false, 200, "another company"},
		{"too large", "POST", company + analyze, good, bytes.Repeat([]byte(" "), 16<<20+1), false, 200, "too large"},
	} {
		var body io.Reader = bytes.NewReader(one.body)
		if one.early {
			body = neverRead{t}
		}
		asked := httptest.NewRequestWithContext(t.Context(), one.method, studioPath+one.path, body)
		if asked.ContentLength = int64(len(one.body)); one.early {
			asked.ContentLength = 100
		}
		if one.token != "" {
			asked.Header.Set("Authorization", one.token)
		}
		recorder := httptest.NewRecorder()
		v.ServeHTTP(recorder, asked)
		if text := recorder.Body.String(); recorder.Code != one.want || !strings.Contains(text, one.says) || strings.Contains(text, privateText) || recorder.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %s", one.name, recorder.Code, text)
		}
	}
	twice := httptest.NewRequestWithContext(t.Context(), "POST", studioPath+company+analyze, neverRead{t})
	twice.Header["Authorization"] = []string{good, good}
	recorder := httptest.NewRecorder()
	if v.ServeHTTP(recorder, twice); recorder.Code != 401 {
		t.Errorf("two tokens: %d", recorder.Code)
	}
	text := log.String()
	if !strings.Contains(text, "it is for another service") || strings.Contains(text, service.token(audience)[:40]) {
		t.Error(text)
	}
	// The other vendor has nothing to say for this company.
	recorder = httptest.NewRecorder()
	if v.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), "POST", vendorPath+company, neverRead{t})); recorder.Code != 404 {
		t.Errorf("the path of the other vendor: %d", recorder.Code)
	}
}

// slowly gives one letter and then nothing for a long time.
type slowly struct {
	sent bool
	stop <-chan struct{}
}

func (s *slowly) Read(data []byte) (int, error) {
	if !s.sent {
		s.sent = true
		return copy(data, "{"), nil
	}
	<-s.stop
	return 0, io.ErrUnexpectedEOF
}

func TestAnAnswerInTime(t *testing.T) {
	v, service, _ := newStudio(t)
	server := httptest.NewUnstartedServer(v)
	server.Config = v.server("")
	server.Start()
	defer server.Close()
	ask := func(body io.Reader, length int64) (string, time.Duration) {
		request, err := http.NewRequestWithContext(t.Context(), "POST", server.URL+studioPath+company+"/analyze-tool-execution", body)
		if err != nil {
			t.Fatal(err)
		}
		request.ContentLength = length
		request.Header.Set("Authorization", "Bearer "+service.token(audience))
		began := time.Now()
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, _ := io.ReadAll(response.Body)
		return string(data), time.Since(began)
	}
	stop := make(chan struct{})
	defer close(stop)
	if text, took := ask(&slowly{stop: stop}, 5000); !strings.Contains(text, `"blockAction":true`) || took > time.Second {
		t.Errorf("a slow body: %s after %s", text, took)
	}
	if text, took := ask(bytes.NewReader(make([]byte, 40<<20)), 40<<20); !strings.Contains(text, "too large") || took > time.Second {
		t.Errorf("a very large body: %s after %s", text, took)
	}
	if text, _ := ask(strings.NewReader("{}"), 2); !strings.Contains(text, `"blockAction":true`) {
		t.Errorf("after it: %s", text)
	}
}

// slowWriter is a vendor that takes its time to read the answer.
type slowWriter struct{ *httptest.ResponseRecorder }

func (s slowWriter) Write(data []byte) (int, error) {
	time.Sleep(lateAfter - blockAfter + 50*time.Millisecond)
	return s.ResponseRecorder.Write(data)
}

func TestLateAnswers(t *testing.T) {
	v, service, log := newStudio(t)
	ask := func(w http.ResponseWriter, body io.Reader) {
		asked := httptest.NewRequestWithContext(t.Context(), "POST", studioPath+company+"/analyze-tool-execution", body)
		asked.Header.Set("Authorization", "Bearer "+service.token(audience))
		asked.ContentLength = 2
		v.ServeHTTP(w, asked)
	}
	ask(httptest.NewRecorder(), strings.NewReader("{}"))
	if strings.Contains(log.String(), "too late") {
		t.Error("an answer in time counts as late")
	}
	stop := make(chan struct{})
	time.AfterFunc(blockAfter, func() { close(stop) })
	ask(slowWriter{httptest.NewRecorder()}, &slowly{stop: stop})
	if !strings.Contains(log.String(), "an answer came too late") {
		t.Error("nobody counted it")
	}
}

func TestStudioInTheVendorFile(t *testing.T) {
	change := func(name string, value any) fields {
		one := studioJSON()
		one[name] = value
		return one
	}
	read := func(one any) (map[string]vendorAccess, error) {
		data, _ := json.Marshal(fields{company: fields{"copilot_studio": one}})
		return readVendors(data)
	}
	if found, err := read(studioJSON()); err != nil || found[company].studio.Tenant != entraTenant {
		t.Error(err)
	}
	for _, one := range []fields{
		change("tenant", ""), change("tenant", "common"), change("tenant", strings.ToUpper("aaaaaaaa-1111-1111-1111-111111111111")), change("audiences", []string{}), change("audiences", []string{""}),
		change("audiences", []string{"a", "b", "c", "d"}), change("apps", []string{}), change("apps", []string{"*"}), change("secret", "x"),
	} {
		if _, err := read(one); err == nil {
			t.Errorf("%v", one)
		}
	}
}
