package control

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/envelope"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

// Wrong orders are refused, but the events have arrived all the same.
func TestOrdersInTheAnswer(t *testing.T) {
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }))
	defer server.Close()
	c, _ := client(t, server.URL)
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	orders := func(kind string) string {
		payload, err := json.Marshal(map[string]any{
			"tenant_id": "ten_x", "device_id": "dev_y", "issued_at": "2026-12-25T18:00:00.000Z", "evidence_hours": 24, "evidence_wanted": []any{},
			"stops":           []any{map[string]any{"stop_id": "stp_01MAH2YB2WMTB8V4HKF3WM3TB9", "kind": "agent", "session_id": nil, "agent": "codex", "new": 1}},
			"something_newer": true,
		})
		if err != nil {
			t.Fatal(err)
		}
		data, err := envelope.Seal(kind, "", payload, key)
		if err != nil {
			t.Fatal(err)
		}
		return `,"orders":` + string(data)
	}
	send := func(with string) Answer {
		t.Helper()
		body = `{"accepted":0,"bundle_version":0,"groups":[]` + with + `}`
		answer, err := c.Send(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		return answer
	}
	for name, with := range map[string]string{"an older server": "", "null": `,"orders":null`} {
		if got := send(with); got.Orders != nil || got.OrdersProblem != nil {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := send(orders(local.DeviceOrders)); got.Orders != nil || got.OrdersProblem == nil {
		t.Errorf("a key that nobody trusts: %+v", got)
	}
	c.Trust([]string{base64.StdEncoding.EncodeToString(public)})
	if got := send(orders(local.DeviceOrders)); got.OrdersProblem != nil || got.Orders.Stops[0].Agent != "codex" || got.Orders.EvidenceHours != 24 {
		t.Errorf("good ones: %+v", got)
	}
	for name, with := range map[string]string{
		"another kind of message": orders(envelope.Bundle), "a list": `,"orders":[]`, "text": `,"orders":"x"`,
		"too large": `,"orders":"` + strings.Repeat("x", 2<<20) + `"`,
	} {
		if got := send(with); got.Orders != nil || got.OrdersProblem == nil {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestSendEvidence(t *testing.T) {
	const id = "evd_01MAH2YB6B9JZAATB9Z45T92ZG"
	status, got := 200, ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = r.Method + " " + r.URL.Path + " " + string(body)
		w.WriteHeader(status)
	}))
	defer server.Close()
	c, _ := client(t, server.URL)
	if err := c.SendEvidence(t.Context(), id, nil); err != nil || got != "POST /api/v1/evidence/"+id+` {"held":false}` {
		t.Errorf("%s, %v", got, err)
	}
	if err := c.SendEvidence(t.Context(), id, &Evidence{Kind: "input", Text: "a b"}); err != nil || !strings.HasSuffix(got, ` {"held":true,"kind":"input","text":"a b","cut":false}`) {
		t.Errorf("%s, %v", got, err)
	}
	for code, never := range map[int]bool{400: true, 404: true, 409: true, 410: true, 413: true, 422: true, 401: false, 429: false, 500: false} {
		status = code
		err := c.SendEvidence(t.Context(), id, &Evidence{Kind: "input", Text: "private words"})
		if err == nil || errors.Is(err, ErrRefused) != never || strings.Contains(err.Error(), "private") {
			t.Errorf("%d: %v", code, err)
		}
	}
	for _, code := range []int{201, 202, 204} {
		if status = code; c.SendEvidence(t.Context(), id, nil) != nil {
			t.Errorf("%d is an error", code)
		}
	}
	got = ""
	if err := c.SendEvidence(t.Context(), "evd_1/../../x", nil); err == nil || got != "" {
		t.Errorf("a wrong ID: %s, %v", got, err)
	}
}
