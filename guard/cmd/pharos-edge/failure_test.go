package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/envelope"
)

// These tests are the table "When something breaks" of docs/architecture.md,
// section 7, with the real program. Two rows are proven elsewhere: an edge that
// is not running in TestHookWithoutTheEdge, TestCodexHook, TestGatewayWithoutTheEdge
// and sdk/python/tests, and a full buffer in internal/store, TestBufferFull.

// office is a pretend server of a company. It listens only after open.
type office struct {
	company
	address string
	server  *http.Server

	turn    sync.Mutex
	events  []contracts.Event
	bundle  []byte
	version int64
	orders  []byte
	detect  http.HandlerFunc
	asked   int
}

func (o *office) set(change func()) {
	o.turn.Lock()
	defer o.turn.Unlock()
	change()
}

func (o *office) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/v1/detect" {
		o.set(func() { o.asked++ })
		o.detect(w, r)
		return
	}
	o.turn.Lock()
	defer o.turn.Unlock()
	if r.URL.Path == "/api/v1/bundles/latest" {
		w.Write(o.bundle)
		return
	}
	body, _ := io.ReadAll(r.Body)
	payload, err := envelope.Open(envelope.EventBatch, body, []ed25519.PublicKey{o.device})
	var batch struct {
		Events []contracts.Event `json:"events"`
	}
	if err != nil || json.Unmarshal(payload, &batch) != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	o.events = append(o.events, batch.Events...)
	answer := map[string]any{"accepted": len(batch.Events), "bundle_version": o.version, "groups": []string{}}
	if o.orders != nil {
		answer["orders"] = jsontext.Value(o.orders)
	}
	json.MarshalWrite(w, answer)
}

func (o *office) open(t *testing.T) {
	t.Helper()
	listener, err := net.Listen("tcp4", strings.TrimPrefix(o.address, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	o.server = &http.Server{Handler: o}
	go o.server.Serve(listener)
	t.Cleanup(func() { o.server.Close() })
}

// enrolled is a machine of a company whose server does not listen yet.
func enrolled(t *testing.T) (machine, *office) {
	t.Helper()
	m := newMachine(t)
	address := fmt.Sprintf("http://127.0.0.1:%d", freePort(t))
	made, err := enrollAt(m.files.Folder, address)
	if err != nil {
		t.Fatal(err)
	}
	return m, &office{company: made, address: address}
}

// eventually waits for something that happens in the background.
func eventually(t *testing.T, what string, happened func() bool) {
	t.Helper()
	for deadline := time.Now().Add(40 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if happened() {
			return
		}
	}
	t.Fatalf("%s: this did not happen", what)
}

// "Server unreachable" and "Policy bundle has a bad signature or older version".
func TestServerGoesAwayAndComesBack(t *testing.T) {
	t.Parallel()
	m, company := enrolled(t)
	var log bytes.Buffer
	edge := m.run(t, &log)
	client := &http.Client{Timeout: 10 * time.Second}
	session := newSession(t)
	decides := func(command, want string) {
		t.Helper()
		if verdict, err := m.decide(client, shell(t, session, command)); err != nil || verdict.Decision != want || verdict.Degraded {
			t.Errorf("%s: %+v, %v", command, verdict, err)
		}
	}
	decides("cat quarterly-plan.txt", "allow")
	decides(`eval "$X"`, "deny")
	eventually(t, "the status says it", func() bool {
		return strings.Contains(m.output(t, 0, "status"), "the server does not answer. Events wait here")
	})
	// What waits is encrypted.
	files, err := filepath.Glob(filepath.Join(m.files.Folder, "edge.db*"))
	if err != nil || len(files) == 0 {
		t.Fatalf("%v, %v", files, err)
	}
	for _, file := range files {
		if data, err := os.ReadFile(file); err != nil || bytes.Contains(data, []byte("quarterly-plan")) {
			t.Errorf("%s holds a command in plain text, %v", filepath.Base(file), err)
		}
	}

	// The server comes back with policies that stop everything.
	stop := []contracts.Policy{{ID: "x.stop", Mode: "enforce", Cedar: `@id("x.stop") @title("Stop") @what("a") @why("b") @next("c")
		forbid (principal, action in Pharos::Action::"any_effect", resource);`}}
	good, err := company.company.bundle(5, stop, m.files.Settings)
	if err != nil {
		t.Fatal(err)
	}
	company.bundle, company.version = good, 5
	company.open(t)
	eventually(t, "the events arrive", func() (all bool) {
		company.set(func() {
			decided := slices.DeleteFunc(slices.Clone(company.events), func(e contracts.Event) bool { return e.EventType != "action_decided" })
			all = len(decided) == 2
		})
		return all
	})
	eventually(t, "the new policies count", func() bool { return strings.Contains(m.output(t, 0, "status"), "policies number 5") })
	decides("cat notes.txt", "deny")

	// Then somebody sends weak ones: one with another signature, and one that was
	// right once.
	_, stranger, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	liar := company.company
	liar.signer = stranger
	forged, err := liar.bundle(6, m.files.Policies, m.files.Settings)
	if err != nil {
		t.Fatal(err)
	}
	old, err := company.company.bundle(4, m.files.Policies, m.files.Settings)
	if err != nil {
		t.Fatal(err)
	}
	for name, weak := range map[string][]byte{"another signature": forged, "an older number": old} {
		rejected := func() (count int) {
			company.set(func() {
				for _, event := range company.events {
					if event.EventType == "edge_health" && strings.Contains(string(event.Details), "bundle_rejected") {
						count++
					}
				}
			})
			return count
		}
		before := rejected()
		company.set(func() { company.bundle, company.version = weak, 6 })
		// A new start asks at once. Otherwise the edge waits five minutes after a refusal.
		edge.Process.Kill()
		edge.Wait()
		edge = m.run(t, &log)
		decides("cat notes.txt", "deny") // there is something to send
		eventually(t, name+" is reported", func() bool { return rejected() > before })
		if out := m.output(t, 0, "status"); !strings.Contains(out, "policies number 5") {
			t.Errorf("%s: %s", name, out)
		}
		decides("cat notes.txt", "deny")
	}
}

// "Remote detector slow or down".
func TestDetectorFails(t *testing.T) {
	t.Parallel()
	for name, detect := range map[string]http.HandlerFunc{
		"it is slow":       func(http.ResponseWriter, *http.Request) { time.Sleep(3 * time.Second) },
		"it is down":       func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) },
		"it says nonsense": func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "<html>") },
		"it did not finish": func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, `{"findings":[],"effects":[],"complete":false}`)
		},
		"it works": func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, `{"findings":[],"effects":[],"complete":true}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, company := enrolled(t)
			// The edge asks only when it has policies from the company.
			bundle, err := company.company.bundle(1, m.files.Policies, m.files.Settings)
			if err != nil {
				t.Fatal(err)
			}
			company.detect, company.bundle, company.version = detect, bundle, 1
			company.open(t)
			m.run(t, io.Discard)
			eventually(t, "the policies arrive", func() bool { return strings.Contains(m.output(t, 0, "status"), "policies number 1") })
			start := time.Now()
			// The policies allow this one, so only the missing answer can stop it.
			verdict, err := m.decide(&http.Client{Timeout: 10 * time.Second}, shell(t, newSession(t), "python report.py"))
			if err != nil {
				t.Fatal(err)
			}
			took, asked := time.Since(start), 0
			company.set(func() { asked = company.asked })
			if asked == 0 {
				t.Error("nobody asked the detectors")
			}
			if name == "it works" {
				if verdict.Decision != "allow" || verdict.Degraded {
					t.Errorf("%+v", verdict)
				}
			} else if verdict.Decision != "deny" || verdict.ReasonCode != "degraded" || !verdict.Degraded || took > 2*time.Second {
				t.Errorf("after %v: %+v", took, verdict)
			}
		})
	}
}

// "A policy fails while running".
func TestBrokenPolicyIsReported(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	policy := `@id("x.broken") @title("x") @what("a") @why("b") @next("c")
		forbid (principal, action in Pharos::Action::"any_effect", resource) when { 9223372036854775807 + 1 == 2 };`
	if err := os.WriteFile(filepath.Join(m.files.Folder, "policies", "x.broken.cedar"), []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	edge := m.run(t, &log)
	verdict, err := m.decide(&http.Client{Timeout: 10 * time.Second}, shell(t, newSession(t), "cat notes.txt"))
	if err != nil || verdict.Decision != "deny" || verdict.ReasonCode != "policy_error" || verdict.Approval != nil || !slices.Equal(verdict.PolicyIDs, []string{"x.broken"}) {
		t.Errorf("%+v, %v", verdict, err)
	}
	if out := m.output(t, 0, "events"); !strings.Contains(out, "policy_error x.broken") {
		t.Errorf("the events are\n%s", out)
	}
	edge.Process.Kill()
	edge.Wait()
	if !strings.Contains(log.String(), "a policy failed while running") || !strings.Contains(log.String(), "x.broken") {
		t.Errorf("the log says\n%s", log.String())
	}
}

// "Vendor message cannot be understood", with an edge that runs.
func TestMessagesThatNobodyUnderstands(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.run(t, io.Discard)
	for agent, files := range map[string][2]string{"claude_code": {"claudecode", "pre_bash"}, "codex": {"codex", "pre_shell"}, "github_copilot": {"githubcopilot", "pre_shell"}, "grok_build": {"grokbuild", "pre_shell"}, "cursor": {"cursor", "pre_shell"}} {
		name := func(field string) string { return field }
		if agent == "github_copilot" {
			name = func(field string) string {
				return map[string]string{"session_id": "sessionId", "tool_name": "toolName", "tool_input": "toolArgs"}[field]
			}
		}
		if agent == "cursor" {
			name = func(field string) string { return strings.Replace(field, "session_id", "conversation_id", 1) }
		}
		good := messageOf(t, files[0], files[1], nil)
		for title, message := range map[string][]byte{
			"nothing":          nil,
			"not JSON":         []byte("hello"),
			"cut off":          good[:len(good)/2],
			"a list":           []byte("[]"),
			"no session":       messageOf(t, files[0], files[1], map[string]any{name("session_id"): nil}),
			"no tool":          messageOf(t, files[0], files[1], map[string]any{name("tool_name"): nil}),
			"no input":         messageOf(t, files[0], files[1], map[string]any{name("tool_input"): nil}),
			"no command":       messageOf(t, files[0], files[1], map[string]any{name("tool_input"): map[string]any{}}),
			"a strange input":  messageOf(t, files[0], files[1], map[string]any{name("tool_input"): map[string]any{"command": 5}}),
			"an unknown event": messageOf(t, files[0], files[1], map[string]any{"hook_event_name": "PreEverything"}),
			"an unknown tool":  messageOf(t, files[0], files[1], map[string]any{name("tool_name"): "Teleport"}),
		} {
			if title == "an unknown event" && agent == "github_copilot" {
				continue // its messages do not name the event
			}
			code, out, problems := m.hookOf(t, agent, message)
			stopped := code == stopAction && out == "" && problems != "" || strings.Contains(out, `"permissionDecision":"deny"`) || strings.Contains(out, `"permission":"deny"`)
			if !stopped {
				t.Errorf("%s, %s: exit code %d, %q, %q", agent, title, code, out, problems)
			}
		}
		if code, out, _ := m.hookOf(t, agent, messageOf(t, files[0], files[1], map[string]any{"new_field": fmt.Sprint(good)[:9]})); code != 0 || strings.Contains(out, "deny") {
			t.Errorf("%s, a new field: exit code %d, %q", agent, code, out)
		}
	}
}
