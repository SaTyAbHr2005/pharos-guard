package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"io"
	mathrand "math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/cloud/cloudtest"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/envelope"
)

const (
	loadRate     = 260 // requests a second
	loadSessions = 2000
	loadGoal     = 300 * time.Millisecond
	detectorWait = 60 * time.Millisecond
)

// chat is one conversation that grows with each request.
type chat struct {
	lock     sync.Mutex
	name     string
	messages []any
}

var loadWords = strings.Fields("the report of this week is ready and the team in the town has read it before the meeting about the new library plan with numbers from last year")

func sentences(size int) string {
	var text strings.Builder
	for text.Len() < size {
		text.WriteString(loadWords[mathrand.IntN(len(loadWords))])
		text.WriteByte(' ')
	}
	return text.String()
}

func turn(role string, blocks ...any) any { return fields{"role": role, "content": blocks} }

// grow adds what a model and a person say in one round.
func (c *chat) grow(size int) {
	id := rand.Text()
	c.messages = append(c.messages,
		turn("assistant", fields{"type": "text", "text": sentences(size / 4)}, fields{"type": "tool_use", "id": id, "tool_name": "Bash", "input": fields{"command": "cat notes.txt"}}),
		turn("user", fields{"type": "tool_result", "tool_use_id": id, "tool_name": "Bash", "is_error": false, "content": sentences(size / 2)}),
		turn("assistant", fields{"type": "text", "text": sentences(size / 8)}),
		turn("user", fields{"type": "text", "text": sentences(size / 8)}))
}

func (c *chat) request(id string) []byte {
	kind, messages := "prompt", c.messages
	if mathrand.IntN(4) == 0 {
		kind, messages = "tool_call", []any{turn("assistant", fields{"type": "tool_use", "id": rand.Text(), "tool_name": "Bash", "tool_info": fields{"type": "client"}, "input": fields{"command": "python report.py --week 12"}})}
	}
	return vendorBody(id, kind, func(body fields) {
		body["session_id"], body["messages"] = c.name, messages
		body["actor"] = fields{"type": "user", "id": "person-" + c.name, "email_address": c.name + "@example.com", "groups": nil}
	})
}

// loadService is the real program with a real PostgreSQL and pretend detectors.
type loadService struct {
	owner *pgx.Conn
	log   *safeBuffer
	place string
	asked atomic.Int64
}

func startLoad(t *testing.T, file []byte, keys string, tools ...contracts.MCPTool) *loadService {
	t.Helper()
	owner, address := cloudtest.Open(t)
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	policies, err := decision.BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(public)
	payload, err := contracts.Encode(contracts.Bundle{
		SchemaVersion: contracts.Version, TenantID: company, BundleVersion: 1, CreatedAt: "2026-12-28T10:00:00.000Z", SigningKeys: []string{key}, Policies: policies,
		Settings: contracts.Settings{
			TrustedDomains: []string{"example.com"}, PathLabels: []contracts.PathLabel{{Pattern: "**/hr/**", Label: "confidential"}}, MCPTools: append([]contracts.MCPTool{}, tools...),
			DetectorTimeoutMS: 250, ApprovalRequestHours: 24, ApprovalUseHours: 8,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := envelope.Seal(envelope.Bundle, "", payload, private)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(t.Context(), `INSERT INTO bundles VALUES ($1, 1, $2)`, company, string(sealed)); err != nil {
		t.Fatal(err)
	}
	found := &loadService{owner: owner, log: &safeBuffer{}}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		found.asked.Add(1)
		time.Sleep(detectorWait)
		_, _ = io.WriteString(w, `{"findings":[],"effects":[],"complete":true}`)
	}))
	t.Cleanup(api.Close)

	path := filepath.Join(t.TempDir(), "vendors.json")
	if err := os.WriteFile(path, file, 0o600); err != nil {
		t.Fatal(err)
	}
	all := vendorSettings(path)
	all["PHAROS_API_URL"], all["PHAROS_VENDOR_DATABASE_URL"], all["PHAROS_SIGNING_KEYS"], all["PHAROS_VENDOR_MEMORY_MB"] = api.URL, address, key, "512"
	all["PHAROS_DECISION_ADDRESS"], all["PHAROS_VENDOR_ADDRESS"] = freeAddress(t), freeAddress(t)
	if keys != "" {
		all["PHAROS_ENTRA_URL"] = keys
	}
	ctx, stop := context.WithCancel(context.Background())
	log, done := found.log, make(chan error, 1)
	go func() { done <- run(ctx, func(name string) string { return all[name] }, log) }()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	place := "http://" + all["PHAROS_VENDOR_ADDRESS"]
	found.place = place
	for range 100 {
		if response, err := http.Get(place + "/health/live"); err == nil {
			_ = response.Body.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return found
}

// TestLoad measures the goal of D-009 on this machine: signed requests over HTTP, a real
// PostgreSQL, and detectors that need 60 ms.
func TestLoad(t *testing.T) {
	if os.Getenv("PHAROS_LOAD") == "" {
		t.Skip("PHAROS_LOAD is not set")
	}
	length := 30 * time.Second
	if text := os.Getenv("PHAROS_LOAD_SECONDS"); text != "" {
		seconds, err := strconv.Atoi(text)
		if err != nil {
			t.Fatal(err)
		}
		length = time.Duration(seconds) * time.Second
	}
	service := startLoad(t, vendorJSON(nil), "")
	owner, log, place := service.owner, service.log, service.place
	chats := make([]*chat, loadSessions)
	var work sync.WaitGroup
	for part := range 8 {
		work.Go(func() {
			for i := part; i < loadSessions; i += 8 {
				one := &chat{name: fmt.Sprintf("chat-%d", i)}
				for size, want := 0, 5_000+i*195_000/loadSessions; size < want; size += 4000 {
					one.grow(4000)
				}
				chats[i] = one
			}
		})
	}
	work.Wait()
	mathrand.Shuffle(len(chats), func(i, j int) { chats[i], chats[j] = chats[j], chats[i] })

	web := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 1000}}
	var lock sync.Mutex
	var times, first, later []time.Duration // all, those of a new conversation, and the others
	var sent int64
	answers := map[string]int{}
	send := func(number int) {
		one := chats[number%len(chats)]
		one.lock.Lock() // a conversation has one request at a time
		defer one.lock.Unlock()
		id := fmt.Sprintf("load-%d", number)
		body := one.request(id)
		request, err := http.NewRequest("POST", place+vendorPath+company, bytes.NewReader(body))
		if err != nil {
			t.Error(err)
			return
		}
		request.Header = signed(id, time.Now(), body, signing)
		began := time.Now()
		response, err := web.Do(request)
		result := "no answer"
		if err == nil {
			data, _ := io.ReadAll(response.Body)
			_ = response.Body.Close()
			var found struct {
				Action string `json:"action"`
			}
			_ = json.Unmarshal(data, &found)
			result = fmt.Sprint(response.StatusCode, " ", found.Action)
		}
		took := time.Since(began)
		one.grow(2000)
		lock.Lock()
		defer lock.Unlock()
		times, sent = append(times, took), sent+int64(len(body))
		if number < len(chats) {
			first = append(first, took)
		} else {
			later = append(later, took)
		}
		answers[result]++
	}
	// The next request starts at its time, also when others are still open.
	began := time.Now()
	count := int(length.Seconds() * loadRate)
	for number := range count {
		if wait := time.Until(began.Add(time.Duration(number) * time.Second / loadRate)); wait > 0 {
			time.Sleep(wait)
		}
		work.Go(func() { send(number) })
	}
	started := time.Since(began)
	work.Wait()
	rank := func(times []time.Duration, part float64) time.Duration {
		slices.Sort(times)
		return times[min(int(part*float64(len(times))), len(times)-1)].Round(100 * time.Microsecond)
	}
	at := func(part float64) time.Duration { return rank(times, part) }
	for name, some := range map[string][]time.Duration{"the first request of a conversation": first, "later requests": later} {
		if len(some) > 0 {
			t.Logf("%s, %d: p50 %s, p95 %s, p99 %s", name, len(some), rank(some, .5), rank(some, .95), rank(some, .99))
		}
	}
	t.Logf("%d requests in %.1f s (%.0f a second), %.0f KB each: p50 %s, p95 %s, p99 %s, longest %s. Answers: %v. Questions to the detectors: %d",
		len(times), started.Seconds(), float64(len(times))/started.Seconds(), float64(sent)/float64(len(times))/1000, at(.5), at(.95), at(.99), at(1), answers, service.asked.Load())
	for result, number := range answers {
		if !strings.HasPrefix(result, "200 ") {
			t.Errorf("%d times %s", number, result)
		}
	}
	if at(.95) >= loadGoal {
		t.Errorf("the goal of %s was missed", loadGoal)
	}
	if text := log.String(); strings.Contains(text, "level=ERROR") || strings.Contains(text, "level=WARN") {
		t.Errorf("the log has problems, the first ones: %s", text[:min(len(text), 2000)])
	}
	var events, gaps int
	if err := owner.QueryRow(context.Background(), `SELECT count(*), count(*) FILTER (WHERE number <> place) FROM (
			SELECT (event->>'device_sequence')::bigint AS number, row_number() OVER (PARTITION BY event->'actor'->>'device_id' ORDER BY id) AS place FROM vendor_events) AS all_events`).
		Scan(&events, &gaps); err != nil || events == 0 || gaps > 0 {
		t.Errorf("%d events, %d with a wrong number, %v", events, gaps, err)
	}
}

// TestStudioLoad measures the goal of M24: 99% of the answers in less than 700 ms.
func TestStudioLoad(t *testing.T) {
	if os.Getenv("PHAROS_LOAD") == "" {
		t.Skip("PHAROS_LOAD is not set")
	}
	seconds := 30
	if text := os.Getenv("PHAROS_LOAD_SECONDS"); text != "" {
		seconds, _ = strconv.Atoi(text)
	}
	microsoft := newEntra(t)
	data, _ := json.Marshal(fields{company: fields{"copilot_studio": studioJSON()}})
	service := startLoad(t, data, microsoft.URL, contracts.MCPTool{Server: "copilot:env/agent", Tool: "Find [find]", Effects: []string{"read"}, Labels: []string{}})
	token := "Bearer " + microsoft.token(audience)
	type talk struct {
		lock            sync.Mutex
		user            string
		history, output []any
	}
	talks := make([]*talk, loadSessions)
	for i := range talks {
		talks[i] = &talk{user: fmt.Sprintf("%08d-0000-4000-8000-000000000000", i)}
	}
	add := func(one *talk) {
		say := func(role string) any {
			return fields{"id": rand.Text(), "role": role, "content": sentences(800), "timestamp": "2026-12-29T10:00:00Z"}
		}
		one.history = append(one.history, say("user"), say("assistant"))
		one.output = append(one.output, fields{"toolId": "find", "toolName": "Find", "timestamp": rand.Text(), "outputs": []any{fields{"name": "text", "value": sentences(2000)}}})
	}
	web := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 1000}}
	var lock sync.Mutex
	var times []time.Duration
	var sent int64
	answers := map[string]int{}
	began, count := time.Now(), seconds*loadRate
	var work sync.WaitGroup
	for number := range count {
		if wait := time.Until(began.Add(time.Duration(number) * time.Second / loadRate)); wait > 0 {
			time.Sleep(wait)
		}
		work.Go(func() {
			one := talks[number%len(talks)]
			one.lock.Lock()
			defer one.lock.Unlock()
			add(one)
			body, _ := json.Marshal(fields{
				"plannerContext": fields{"userMessage": "x", "chatHistory": one.history[max(0, len(one.history)-20):], "previousToolOutputs": one.output[max(0, len(one.output)-10):]},
				"toolDefinition": fields{"id": "find", "type": "x", "name": "Find", "description": "x"}, "inputValues": fields{"query": sentences(100)},
				"conversationMetadata": fields{"agent": fields{"id": "agent", "tenantId": entraTenant, "environmentId": "env", "isPublished": true}, "user": fields{"id": one.user, "tenantId": entraTenant}, "conversationId": "c"},
			})
			request, err := http.NewRequest("POST", service.place+studioPath+company+"/analyze-tool-execution", bytes.NewReader(body))
			if err != nil {
				t.Error(err)
				return
			}
			request.Header.Set("Authorization", token)
			start := time.Now()
			response, err := web.Do(request)
			result := "no answer"
			if err == nil {
				data, _ := io.ReadAll(response.Body)
				_ = response.Body.Close()
				result = fmt.Sprint(response.StatusCode, " ", string(data[:min(len(data), 40)]))
			}
			took := time.Since(start)
			lock.Lock()
			defer lock.Unlock()
			times, sent = append(times, took), sent+int64(len(body))
			answers[result]++
		})
	}
	work.Wait()
	slices.Sort(times)
	at := func(part float64) time.Duration {
		return times[min(int(part*float64(len(times))), len(times)-1)].Round(100 * time.Microsecond)
	}
	late := 0
	for _, one := range times {
		if one >= time.Second {
			late++
		}
	}
	t.Logf("%d requests in %d s, %.0f KB each: p50 %s, p95 %s, p99 %s, longest %s, %d after one second. Answers: %v. Questions to the detectors: %d",
		len(times), seconds, float64(sent)/float64(len(times))/1000, at(.5), at(.95), at(.99), at(1), late, answers, service.asked.Load())
	if at(.99) >= 700*time.Millisecond || late > 0 || len(answers) != 1 {
		t.Error("the goal was missed")
	}
}
