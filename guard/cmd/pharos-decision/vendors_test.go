package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/cloud"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/entra"
)

const (
	company     = "ten_01MAH2YAY8G7WRS80YJJNESXWN"
	ourHeader   = "X-Pharos-Key"
	privateText = "Quarterly-Lemon"
)

var signing = bytes.Repeat([]byte("k"), 32)

func vendorSecret(key []byte) string { return "whsec_" + base64.StdEncoding.EncodeToString(key) }

func vendorJSON(change func(fields)) []byte {
	one := fields{"organization": "org-1", "signing_secrets": []string{vendorSecret(signing)}, "header": fields{"name": ourHeader, "value": "open"}}
	if change != nil {
		change(one)
	}
	data, _ := json.Marshal(fields{company: fields{"claude_enterprise": one}})
	return data
}

type safeBuffer struct {
	lock sync.Mutex
	all  bytes.Buffer
}

func (b *safeBuffer) Write(data []byte) (int, error) {
	b.lock.Lock()
	defer b.lock.Unlock()
	return b.all.Write(data)
}

func (b *safeBuffer) String() string {
	b.lock.Lock()
	defer b.lock.Unlock()
	return b.all.String()
}

// vendorSettings has a database and an API that nobody serves.
func vendorSettings(file string) map[string]string {
	public, _, _ := ed25519.GenerateKey(nil)
	return map[string]string{
		"PHAROS_DECISION_TOKEN": token, "PHAROS_VENDORS_FILE": file, "PHAROS_API_URL": "http://127.0.0.1:1", "PHAROS_VENDOR_TOKEN": strings.Repeat("t", 40),
		"PHAROS_VENDOR_DATABASE_URL": "postgresql://nobody@127.0.0.1:1/test", "PHAROS_SIGNING_KEYS": base64.StdEncoding.EncodeToString(public),
		"PHAROS_VENDOR_FINGERPRINT_KEY": base64.StdEncoding.EncodeToString(make([]byte, 32)), "PHAROS_VENDOR_MEMORY_MB": "96", "PHAROS_ENTRA_URL": "http://127.0.0.1:1",
	}
}

func newListener(t *testing.T, file []byte) (*vendors, *safeBuffer) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "vendors.json")
	if err := os.WriteFile(path, file, 0o600); err != nil {
		t.Fatal(err)
	}
	log := &safeBuffer{}
	logger := slog.New(slog.NewTextHandler(log, nil))
	all := vendorSettings(path)
	var cores []*cloud.Core
	for _, connector := range []cloud.Connector{enterprise, copilotStudio} {
		core, database, err := openCore(connector, func(name string) string { return all[name] }, logger)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(database.Close)
		cores = append(cores, core)
	}
	tokens, err := entra.New(all["PHAROS_ENTRA_URL"])
	if err != nil {
		t.Fatal(err)
	}
	opened, err := openVendorFile(path, logger)
	if err != nil {
		t.Fatal(err)
	}
	v, err := newVendors(cores[0], cores[1], tokens, opened, "96", logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if text := log.String(); strings.Contains(text, privateText) || strings.Contains(text, vendorSecret(signing)) {
			t.Errorf("the log holds something private: %s", text)
		}
	})
	return v, log
}

func signed(id string, at time.Time, body, key []byte) http.Header {
	header, stamp := http.Header{}, strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + stamp + "."))
	mac.Write(body)
	header.Set("Webhook-Id", id)
	header.Set("Webhook-Timestamp", stamp)
	header.Set("Webhook-Signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	header.Set(ourHeader, "open")
	return header
}

// vendorBody follows the documents of the vendor. Nobody has captured it.
func vendorBody(id, kind string, change func(fields)) []byte {
	body := fields{
		"type": kind, "request_id": id, "tenant_id": "org-1", "session_id": "chat", "source": fields{"application": "claude-ai", "client": "web"},
		"actor":    fields{"type": "user", "id": "ann", "email_address": "ann@example.com", "groups": nil},
		"messages": []any{fields{"role": "user", "content": []any{fields{"type": "text", "text": privateText}}}},
	}
	if change != nil {
		change(body)
	}
	data, _ := json.Marshal(body, json.Deterministic(true)) // the signature is over exactly these bytes
	return data
}

// neverRead fails the test when somebody reads the body.
type neverRead struct{ t *testing.T }

func (n neverRead) Read([]byte) (int, error) {
	n.t.Error("the body was read too early")
	return 0, io.EOF
}

func TestVendorChecks(t *testing.T) {
	v, _ := newListener(t, vendorJSON(nil))
	now := time.Now()
	unknown := vendorBody("id-1", "news", nil)
	type request struct {
		path   string
		header http.Header
		body   []byte
		early  bool // it has to be refused before the body is read
		want   int
	}
	change := func(header http.Header, do func(http.Header)) http.Header {
		do(header)
		return header
	}
	good := func() http.Header { return signed("id-1", now, unknown, signing) }
	other := vendorBody("id-9", "news", func(b fields) { b["tenant_id"] = "org-2" })
	broken := []byte(`{"type":` + privateText)
	deep := []byte(`{"type":"tool_call","request_id":"id-5","messages":` + strings.Repeat("[", 10_001) + strings.Repeat("]", 10_001) + "}")
	for _, one := range []struct {
		name string
		request
	}{
		{"another company", request{"/claude-enterprise/ten_01MAH2YAY8G7WRS80YJJNESXWM", good(), unknown, true, 404}},
		{"no company", request{"/claude-enterprise/", good(), unknown, true, 404}},
		{"more path", request{"/claude-enterprise/" + company + "/x", good(), unknown, true, 404}},
		{"the inner address", request{"/v1/decide-again", good(), unknown, true, 404}},
		{"no own header", request{"", change(good(), func(h http.Header) { h.Del(ourHeader) }), unknown, true, 401}},
		{"a wrong own header", request{"", change(good(), func(h http.Header) { h.Set(ourHeader, "x") }), unknown, true, 401}},
		{"the own header twice", request{"", change(good(), func(h http.Header) { h.Add(ourHeader, "open") }), unknown, true, 401}},
		{"no signature", request{"", change(good(), func(h http.Header) { h.Del("Webhook-Signature") }), unknown, true, 401}},
		{"two IDs", request{"", change(good(), func(h http.Header) { h.Add("Webhook-Id", "x") }), unknown, true, 401}},
		{"an old one", request{"", signed("id-1", now.Add(-6*time.Minute), unknown, signing), unknown, true, 401}},
		{"one from the future", request{"", signed("id-1", now.Add(6*time.Minute), unknown, signing), unknown, true, 401}},
		{"another key", request{"", signed("id-1", now, unknown, []byte("another key for this test")), unknown, false, 401}},
		{"another body", request{"", good(), append([]byte(" "), unknown...), false, 401}},
		{"another ID in the body", request{"", signed("id-2", now, unknown, signing), unknown, false, 401}},
		{"another organization", request{"", signed("id-9", now, other, signing), other, false, 401}},
		{"a body nobody can read", request{"", signed("id-3", now, broken, signing), broken, false, 422}},
		{"the same again", request{"", signed("id-3", now, broken, signing), broken, false, 409}},
		{"too deep", request{"", signed("id-5", now, deep, signing), deep, false, 200}},
		{"too deep again", request{"", signed("id-5", now, deep, signing), deep, false, 409}},
		{"an unknown type", request{"", good(), unknown, false, 200}},
		{"a repeated request", request{"", good(), unknown, false, 409}},
		{"without policies", request{"", signed("id-4", now, vendorBody("id-4", "prompt", nil), signing), vendorBody("id-4", "prompt", nil), false, 503}},
	} {
		path := one.path
		if path == "" {
			path = vendorPath + company
		}
		var body io.Reader = bytes.NewReader(one.body)
		if one.early {
			body = neverRead{t}
		}
		asked := httptest.NewRequestWithContext(t.Context(), "POST", path, body)
		asked.Header, asked.ContentLength = one.header, int64(len(one.body))
		recorder := httptest.NewRecorder()
		v.ServeHTTP(recorder, asked)
		text := recorder.Body.String()
		if recorder.Code != one.want || strings.Contains(text, privateText) || recorder.Header().Get("Cache-Control") != "no-store" || recorder.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: %d %s", one.name, recorder.Code, text)
		}
		if one.name == "too deep" {
			if !strings.Contains(text, `"action":"deny"`) {
				t.Errorf("%s: %s", one.name, text)
			}
			continue
		}
		if one.want == 200 && text != `{"action":"allow"}` || one.want != 200 && !strings.HasSuffix(text, fmt.Sprintf(`"status":%d}`, one.want)) {
			t.Errorf("%s: %s", one.name, text)
		}
	}
	recorder := httptest.NewRecorder()
	v.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), "GET", "/health/live", nil))
	if recorder.Code != 200 || recorder.Body.String() != `{"status":"ok"}` {
		t.Errorf("health: %d", recorder.Code)
	}
	recorder = httptest.NewRecorder()
	v.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), "GET", vendorPath+company, nil))
	if recorder.Code != 404 {
		t.Errorf("GET: %d", recorder.Code)
	}
}

func TestVendorMemory(t *testing.T) {
	v, _ := newListener(t, vendorJSON(nil))
	ask := func(length int64, body io.Reader) int {
		asked := httptest.NewRequestWithContext(t.Context(), "POST", vendorPath+company, body)
		asked.Header, asked.ContentLength = signed("id", time.Now(), nil, signing), length
		recorder := httptest.NewRecorder()
		v.ServeHTTP(recorder, asked)
		return recorder.Code
	}
	if code := ask(maxVendorBody+1, neverRead{t}); code != 413 {
		t.Errorf("too large: %d", code)
	}
	if code := ask(100, strings.NewReader("short")); code != 422 {
		t.Errorf("half a body: %d", code)
	}
	if code := ask(-1, io.LimitReader(zeros{}, maxVendorBody+10)); code != 413 {
		t.Errorf("too large without a length: %d", code)
	}
	// Strangers can promise a lot. Without a signature that takes nothing away from others.
	var open sync.WaitGroup
	var writers []*io.PipeWriter
	for range 20 {
		reader, writer := io.Pipe()
		writers = append(writers, writer)
		open.Go(func() {
			if code := ask(maxVendorBody, reader); code != 422 {
				t.Errorf("a body that never came: %d", code)
			}
		})
		if _, err := writer.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	large := vendorBody("large", "news", func(b fields) { b["more"] = strings.Repeat("a", largeBody+1) })
	asked := httptest.NewRequestWithContext(t.Context(), "POST", vendorPath+company, bytes.NewReader(large))
	asked.Header = signed("large", time.Now(), large, signing)
	recorder, began := httptest.NewRecorder(), time.Now()
	if v.ServeHTTP(recorder, asked); recorder.Code != 200 || time.Since(began) > memoryWait {
		t.Errorf("a signed large body beside them: %d after %s", recorder.Code, time.Since(began))
	}
	for _, writer := range writers {
		_ = writer.Close()
	}
	open.Wait()
	// Without any memory left, the next one waits and then gives up.
	if !v.small.TryAcquire(24<<20) || !v.memory.TryAcquire(72<<20) {
		t.Fatal("memory was not given back")
	}
	began = time.Now()
	if code := ask(10, neverRead{t}); code != 503 || time.Since(began) < memoryWait {
		t.Errorf("no memory left: %d after %s", code, time.Since(began))
	}
	v.small.Release(24 << 20)
	v.memory.Release(72 << 20)
	if !v.small.TryAcquire(24<<20) || !v.memory.TryAcquire(72<<20) {
		t.Error("memory was not given back")
	}
}

// The slowest body that fits: 64 MiB of tiny blocks. It must not hold up the others.
func TestTinyBlocks(t *testing.T) {
	if os.Getenv("PHAROS_LOAD") == "" {
		t.Skip("PHAROS_LOAD is not set")
	}
	v, _ := newListener(t, vendorJSON(nil))
	v.small, v.memory = semaphore.NewWeighted(128<<20), semaphore.NewWeighted(384<<20) // as in the settings without a value
	start := `{"type":"tool_call","request_id":"%s","tenant_id":"org-1","messages":[{"role":"user","content":[`
	send := func(id string, body []byte) (int, time.Duration) {
		asked := httptest.NewRequestWithContext(t.Context(), "POST", vendorPath+company, bytes.NewReader(body))
		asked.Header, asked.ContentLength = signed(id, time.Now(), body, signing), int64(len(body))
		recorder, began := httptest.NewRecorder(), time.Now()
		v.ServeHTTP(recorder, asked)
		return recorder.Code, time.Since(began)
	}
	var before, now runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var work sync.WaitGroup
	var most atomic.Uint64
	for i := range 12 { // more than fit
		id := fmt.Sprint("tiny-", i)
		body := fmt.Appendf(make([]byte, 0, maxVendorBody), start, id)
		for len(body) < maxVendorBody-20 {
			body = append(body, "{},"...)
		}
		body = append(body, "{}]}]}"...)
		work.Go(func() {
			code, took := send(id, body)
			t.Logf("%d MiB of tiny blocks: %d after %s", len(body)>>20, code, took.Round(time.Millisecond))
		})
	}
	ended := make(chan struct{})
	go func() { work.Wait(); close(ended) }()
	var times []time.Duration
	for i := 0; ; i++ {
		select {
		case <-ended:
			slices.Sort(times)
			t.Logf("%d small requests at the same time: half of them within %s, the slowest %s. Memory grew by at most %d MiB", len(times), times[len(times)/2], times[len(times)-1], most.Load()>>20)
			if times[len(times)*95/100] > 300*time.Millisecond {
				t.Error("large bodies hold up small ones")
			}
			return
		case <-time.After(5 * time.Millisecond):
		}
		id := fmt.Sprint("small-", i)
		code, took := send(id, vendorBody(id, "news", nil))
		if times = append(times, took); code != 200 {
			t.Fatalf("a small request: %d", code)
		}
		if i%10 == 0 {
			runtime.ReadMemStats(&now)
			most.Store(max(most.Load(), now.HeapInuse-before.HeapInuse))
		}
	}
}

type zeros struct{}

func (zeros) Read(data []byte) (int, error) { return len(data), nil }

func TestVendorFile(t *testing.T) {
	v, log := newListener(t, vendorJSON(nil))
	for name, data := range map[string][]byte{
		"no JSON":           []byte(`{` + privateText),
		"nothing":           []byte(`null`),
		"a wrong name":      vendorJSON(func(one fields) { one["signing_secret"] = "x" }),
		"no secret":         vendorJSON(func(one fields) { one["signing_secrets"] = []string{} }),
		"too many":          vendorJSON(func(one fields) { one["signing_secrets"] = make([]string, 4) }),
		"a wrong secret":    vendorJSON(func(one fields) { one["signing_secrets"] = []string{privateText} }),
		"no organization":   vendorJSON(func(one fields) { one["organization"] = "" }),
		"a header":          vendorJSON(func(one fields) { one["header"] = fields{"name": "a b", "value": "x"} }),
		"no company":        []byte(`{"` + privateText + `":{}}`),
		"an unknown vendor": []byte(`{"` + company + `":{"other":{}}}`),
	} {
		if err := os.WriteFile(v.file.path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if v.file.look() != nil || len(v.file.companies()) != 1 {
			t.Errorf("%s was used", name)
		}
		lines := strings.Count(log.String(), "\n")
		if v.file.look(); strings.Count(log.String(), "\n") != lines {
			t.Errorf("%s is logged each time", name)
		}
	}
	if err := os.Remove(v.file.path); err != nil {
		t.Fatal(err)
	}
	if v.file.look() != nil || len(v.file.companies()) != 1 {
		t.Error("a file that is gone changed something")
	}
	second := []byte("a second key for this test")
	next := vendorJSON(func(one fields) {
		one["signing_secrets"], one["header"], one["organization"] = []string{vendorSecret(second), vendorSecret(signing)}, nil, nil
	})
	if err := os.WriteFile(v.file.path, next, 0o600); err != nil {
		t.Fatal(err)
	}
	if len(v.file.look()) != 1 {
		t.Fatal("the new file was not used")
	}
	for i, key := range [][]byte{second, signing} { // both count for a while
		id := fmt.Sprint("new-", i)
		body := vendorBody(id, "news", func(b fields) { b["tenant_id"] = nil })
		asked := httptest.NewRequestWithContext(t.Context(), "POST", vendorPath+company, bytes.NewReader(body))
		asked.Header = signed(id, time.Now(), body, key)
		asked.Header.Del(ourHeader)
		recorder := httptest.NewRecorder()
		if v.ServeHTTP(recorder, asked); recorder.Code != 200 {
			t.Errorf("key %d: %d", i, recorder.Code)
		}
	}
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

// The whole program: two addresses that share nothing, and an end that waits.
func TestBothListeners(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vendors.json")
	if err := os.WriteFile(path, vendorJSON(nil), 0o600); err != nil {
		t.Fatal(err)
	}
	all := vendorSettings(path)
	all["PHAROS_DECISION_ADDRESS"], all["PHAROS_VENDOR_ADDRESS"] = freeAddress(t), freeAddress(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done, log := make(chan error, 1), &safeBuffer{}
	go func() { done <- run(ctx, func(name string) string { return all[name] }, log) }()
	get := func(address, path string) int {
		for range 100 {
			response, err := http.Get("http://" + address + path)
			if err == nil {
				_ = response.Body.Close()
				return response.StatusCode
			}
			time.Sleep(50 * time.Millisecond)
		}
		return 0
	}
	inner, outer := all["PHAROS_DECISION_ADDRESS"], all["PHAROS_VENDOR_ADDRESS"]
	if get(inner, "/health/live") != 200 || get(outer, "/health/live") != 200 || get(outer, "/v1/policies/built-in") != 404 || get(inner, vendorPath+company) != 401 {
		t.Error("an address answers what it should not, or does not answer")
	}
	connection, err := net.Dial("tcp", outer)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	if _, err := fmt.Fprintf(connection, "POST %s%s HTTP/1.1\r\nHost: x\r\nX-Large: %s\r\n\r\n", vendorPath, company, strings.Repeat("a", 64<<10)); err == nil {
		if response, err := http.ReadResponse(bufio.NewReader(connection), nil); err == nil && response.StatusCode != 431 {
			t.Errorf("large headers: %d", response.StatusCode)
		}
	}
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the program does not end")
	}
}

func TestVendorSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vendors.json")
	if err := os.WriteFile(path, vendorJSON(nil), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"PHAROS_VENDORS_FILE": path + "x", "PHAROS_API_URL": "", "PHAROS_VENDOR_TOKEN": "short", "PHAROS_VENDOR_DATABASE_URL": "postgresql://%zz",
		"PHAROS_SIGNING_KEYS": "", "PHAROS_VENDOR_FINGERPRINT_KEY": "AAAA", "PHAROS_VENDOR_MEMORY_MB": "10",
	} {
		all := vendorSettings(path)
		all["PHAROS_DECISION_ADDRESS"], all["PHAROS_VENDOR_ADDRESS"], all[name] = "127.0.0.1:0", "127.0.0.1:0", value
		ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
		if err := run(ctx, func(name string) string { return all[name] }, io.Discard); err == nil || ctx.Err() != nil {
			t.Errorf("%s: the program started", name)
		} else if value != "" && strings.Contains(err.Error(), value) {
			t.Errorf("%s: the error quotes the setting", name)
		}
		stop()
	}
}

func TestHistoryNeedsTheToken(t *testing.T) {
	for _, path := range []string{"claude-enterprise", "chatgpt-logs"} {
		if code, _ := ask(t, "POST", "/v1/"+path+"/history", "", nil); code != 401 {
			t.Errorf("%s: %d", path, code)
		}
	}
	if code, _ := ask(t, "POST", "/v1/claude-enterprise/history", "Bearer "+token, []byte(`{}`)); code != 503 {
		t.Errorf("without settings: %d", code)
	}
	v, _ := newListener(t, vendorJSON(nil))
	asked := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/claude-enterprise/history", strings.NewReader(`{"tenant_id":"`+privateText+`"}`))
	asked.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	handler(token, v.core, v.studio, v.log).ServeHTTP(recorder, asked)
	if recorder.Code != 422 || strings.Contains(recorder.Body.String(), privateText) {
		t.Errorf("%d %s", recorder.Code, recorder.Body.String())
	}
}
