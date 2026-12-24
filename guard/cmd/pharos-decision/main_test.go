package main

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
)

const token = "a-test-token-with-more-than-32-letters"

func ask(t *testing.T, method, path, login string, body []byte) (int, string) {
	t.Helper()
	request := httptest.NewRequest(method, path, bytes.NewReader(body))
	if login != "" {
		request.Header.Set("Authorization", login)
	}
	recorder := httptest.NewRecorder()
	handler(token, slog.New(slog.NewTextHandler(io.Discard, nil))).ServeHTTP(recorder, request)
	return recorder.Code, recorder.Body.String()
}

func bundle(t *testing.T, change func(*contracts.Bundle)) []byte {
	t.Helper()
	data, err := os.ReadFile("../../../contracts/examples/bundle/valid-small.json")
	if err != nil {
		t.Fatal(err)
	}
	found, err := contracts.Decode[contracts.Bundle](data)
	if err != nil {
		t.Fatal(err)
	}
	if found.Policies, err = decision.BuiltIn(); err != nil {
		t.Fatal(err)
	}
	change(&found)
	if data, err = json.Marshal(found); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestCheckBundle(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*contracts.Bundle)
		want   string
	}{
		"the built-in policies": {func(*contracts.Bundle) {}, `{"problems":[],"policies":[{"id":"base.allow","title":"Allow what no other policy stops","what":null,"why":null,"next":null},{"id":"base.unreadable","title":"Unreadable actions need approval","what":"Pharos stopped this action.",`},
		"a broken policy":       {func(b *contracts.Bundle) { b.Policies[0].Cedar = "permit (" }, `policy \"base.allow\"`},
		"a wrong number":        {func(b *contracts.Bundle) { b.BundleVersion = 0 }, "bundle_version"},
		"the same tool twice": {func(b *contracts.Bundle) {
			tool := contracts.MCPTool{Server: "crm", Tool: "x", Effects: []string{"read"}, Labels: []string{}}
			b.Settings.MCPTools = []contracts.MCPTool{tool, tool}
		}, "already listed"},
		"the same ID twice": {func(b *contracts.Bundle) { b.Policies = append(b.Policies, b.Policies[0]) }, "same ID"},
	} {
		code, text := ask(t, "POST", "/v1/bundles/check", "Bearer "+token, bundle(t, test.change))
		if code != http.StatusOK || !strings.Contains(text, test.want) {
			t.Errorf("%s: %d %s", name, code, text)
		}
	}
}

func TestNobodyElseMayAsk(t *testing.T) {
	for _, login := range []string{"", "Bearer ", "Bearer wrong", token} {
		if code, _ := ask(t, "POST", "/v1/bundles/check", login, nil); code != http.StatusUnauthorized {
			t.Errorf("%q: %d", login, code)
		}
	}
	if code, text := ask(t, "GET", "/health/live", "", nil); code != http.StatusOK || text != `{"status":"ok"}` {
		t.Errorf("health: %d %s", code, text)
	}
	if code, _ := ask(t, "POST", "/v1/bundles/check", "Bearer "+token, make([]byte, maxBundle+1)); code != http.StatusRequestEntityTooLarge {
		t.Errorf("too large: %d", code)
	}
	if err := run(t.Context(), func(string) string { return "short" }, io.Discard); err == nil {
		t.Error("a short token was accepted")
	}
}
