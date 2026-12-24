package detect

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const (
	command = "/tool/input/command"
	nothing = `{"findings":[],"effects":[],"complete":true}`
)

func client(t *testing.T, address string) (*Client, ed25519.PublicKey) {
	t.Helper()
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return New(local.Server{Address: address, TenantID: "ten_x", DeviceID: "dev_y", Key: key}), public
}

func python(text string) []contracts.DetectPart {
	return []contracts.DetectPart{{Field: command, Kind: "python", Text: text}}
}

func finding(place string) string {
	return `{"finding_id":"fnd_01MAH2YB56AWYFHD07AETKF7TB","detector":"code","detector_version":"0.1.0","category":"hidden_code",` +
		`"severity":"high","confidence":1,"location":` + place + `,"note":"A note"}`
}

func answering(t *testing.T, status int, body string) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	c, _ := client(t, server.URL)
	return c
}

func isEmpty(answer contracts.DetectAnswer) bool {
	return answer.Findings == nil && answer.Effects == nil && !answer.Complete
}

func TestLookSendsTheContract(t *testing.T) {
	var public ed25519.PublicKey
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		cut := strings.LastIndex(token, ".")
		signature, err := base64.RawURLEncoding.DecodeString(token[cut+1:])
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/detect" || err != nil || !ed25519.Verify(public, []byte(token[:cut]), signature) {
			t.Errorf("%s %s, signature: %v", r.Method, r.URL.Path, err)
		}
		body, _ := io.ReadAll(r.Body)
		asked, err := contracts.Decode[contracts.DetectRequest](body)
		if err != nil || len(asked.Parts) != 1 || asked.Parts[0] != python("print('é')")[0] {
			t.Errorf("got %s, %v", body, err)
		}
		_, _ = w.Write([]byte(`{"findings":[` + finding(`{"field":"`+command+`","start":7,"length":3}`) + `],"effects":[{"type":"read",` +
			`"target":{"kind":"path","value":"a.txt","labels":[]},"certainty":"exact"}],"complete":true,"from_the_future":1}`))
	}))
	defer server.Close()
	var c *Client
	c, public = client(t, server.URL)
	answer, err := c.Look(t.Context(), time.Second, python("print('é')"))
	if err != nil || !answer.Complete || len(answer.Findings) != 1 || len(answer.Effects) != 1 {
		t.Fatalf("%+v, %v", answer, err)
	}
}

func TestBadAnswers(t *testing.T) {
	const secret = "hunter2"
	for name, c := range map[string]struct {
		status int
		body   string
	}{
		"error page":       {500, nothing},
		"too many":         {429, nothing},
		"created":          {201, nothing},
		"empty":            {200, ""},
		"not json":         {200, secret},
		"cut off":          {200, `{"findings":[],"effects":[],"compl`},
		"two answers":      {200, nothing + nothing},
		"no complete":      {200, `{"findings":[],"effects":[]}`},
		"complete is text": {200, `{"findings":[],"effects":[],"complete":"` + secret + `"}`},
		"name twice":       {200, `{"findings":[],"effects":[],"complete":false,"complete":true}`},
		"unknown effect":   {200, `{"findings":[],"effects":[{"type":"` + secret + `","target":{"kind":"path","value":"a","labels":[]},"certainty":"exact"}],"complete":true}`},
		"other field":      {200, `{"findings":[` + finding(`{"field":"/content/text","start":0,"length":1}`) + `],"effects":[],"complete":true}`},
		"past the end":     {200, `{"findings":[` + finding(`{"field":"`+command+`","start":3,"length":2}`) + `],"effects":[],"complete":true}`},
		"very far":         {200, `{"findings":[` + finding(`{"field":"`+command+`","start":1,"length":9007199254740991}`) + `],"effects":[],"complete":true}`},
		"too large":        {200, strings.Repeat(" ", maxAnswer) + nothing},
		"too deep":         {200, strings.Repeat("[", 100)},
	} {
		answer, err := answering(t, c.status, c.body).Look(t.Context(), time.Second, python("1234"))
		if err == nil || !isEmpty(answer) || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "127.0.0.1") {
			t.Errorf("%s: %+v, %v", name, answer, err)
		}
	}
}

func TestPlacesAreInTheFirstPartOfAField(t *testing.T) {
	parts := append(python("12"), contracts.DetectPart{Field: command, Kind: "python", Text: "123456"})
	for place, good := range map[string]bool{
		`{"field":"` + command + `","start":0,"length":2}`: true,
		`{"field":"` + command + `","start":0,"length":3}`: false,
		`null`: true,
	} {
		_, err := answering(t, 200, `{"findings":[`+finding(place)+`],"effects":[],"complete":true}`).Look(t.Context(), time.Second, parts)
		if (err == nil) != good {
			t.Errorf("%s: %v", place, err)
		}
	}
}

func TestNotComplete(t *testing.T) {
	answer, err := answering(t, 200, strings.Replace(nothing, "true", "false", 1)).Look(t.Context(), time.Second, python("1"))
	if err != nil || answer.Complete {
		t.Errorf("%+v, %v", answer, err)
	}
}

func TestSlowServer(t *testing.T) {
	stop := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(200) // the head comes at once, the rest never
		w.(http.Flusher).Flush()
		<-stop
	}))
	defer server.Close()
	defer close(stop)
	c, _ := client(t, server.URL)
	start := time.Now()
	answer, err := c.Look(t.Context(), 50*time.Millisecond, python("1"))
	if !errors.Is(err, ErrNoAnswer) || !isEmpty(answer) || time.Since(start) > time.Second {
		t.Errorf("%+v, %v after %v", answer, err, time.Since(start))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if answer, err := c.Look(ctx, time.Second, python("1")); !errors.Is(err, ErrNoAnswer) || !isEmpty(answer) {
		t.Errorf("a caller that went away: %+v, %v", answer, err)
	}
}

func TestNothingIsSentThatBreaksALimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("something was sent") }))
	defer server.Close()
	c, _ := client(t, server.URL)
	var many []contracts.DetectPart
	for range 51 {
		many = append(many, python("1")...)
	}
	for name, parts := range map[string][]contracts.DetectPart{
		"too many": many, "too large": python(strings.Repeat("a", 1<<20)), "kind": {{Field: command, Kind: "ruby"}},
		"field": {{Field: "x", Kind: "text"}}, "broken text": python("\xff"),
	} {
		if answer, err := c.Look(t.Context(), time.Second, parts); err == nil || !isEmpty(answer) {
			t.Errorf("%s: %+v, %v", name, answer, err)
		}
	}
	if answer, err := c.Look(t.Context(), 0, nil); err != nil || !answer.Complete {
		t.Errorf("nothing to look at: %+v, %v", answer, err)
	}
	for _, address := range []string{"http://pharos.example.com", "ftp://127.0.0.1", "::"} {
		c, _ := client(t, address)
		if _, err := c.Look(t.Context(), time.Second, python("1")); err == nil {
			t.Errorf("%s was used", address)
		}
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the other server was asked") }))
	defer other.Close()
	for _, status := range []int{301, 302, 307, 308} {
		server := httptest.NewServer(http.RedirectHandler(other.URL, status))
		c, _ := client(t, server.URL)
		if _, err := c.Look(t.Context(), time.Second, python("1")); err == nil {
			t.Errorf("%d was followed", status)
		}
		server.Close()
	}
}

func TestWrongClock(t *testing.T) {
	ahead, asked := 3*time.Hour, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		now := time.Now().Add(ahead)
		w.Header().Set("Date", now.UTC().Format(http.TimeFormat))
		data, _ := base64.RawURLEncoding.DecodeString(strings.Split(r.Header.Get("Authorization"), ".")[1])
		var claims struct {
			Ends int64 `json:"exp"`
		}
		if json.Unmarshal(data, &claims) != nil || claims.Ends < now.Unix() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(nothing))
	}))
	defer server.Close()
	c, _ := client(t, server.URL)
	for range 2 {
		if answer, err := c.Look(t.Context(), 2*time.Second, python("1")); err != nil || !answer.Complete {
			t.Fatalf("%+v, %v", answer, err)
		}
	}
	if asked != 3 {
		t.Errorf("asked %d times, want 3", asked)
	}
}
