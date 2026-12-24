//go:build real

package main

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// The marker test for Codex. The program is the real one, but a stand-in takes
// the place of the model: it asks for one fixed tool call and then says done.
// So nobody needs an account, and the agent always tries.

type toolCall struct{ Namespace, Name, Arguments string }

// standIn is a model server. One path belongs to one session.
type standIn struct {
	*httptest.Server
	turn sync.Mutex
	// What the first agent of a session calls, and what an agent inside it calls.
	outer, inner map[string][]toolCall
	first        map[string]string // the first agent of each session
}

func newStandIn(t *testing.T) *standIn {
	s := &standIn{outer: map[string][]toolCall{}, inner: map[string][]toolCall{}, first: map[string]string{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input []struct {
				Type   string `json:"type"`
				CallID string `json:"call_id"`
			} `json:"input"`
			Client map[string]string `json:"client_metadata"`
		}
		if r.Method != http.MethodPost || json.UnmarshalRead(r.Body, &body) != nil {
			http.NotFound(w, r)
			return
		}
		session, thread := strings.Split(r.URL.Path, "/")[1], body.Client["thread_id"]
		s.turn.Lock()
		if s.first[session] == "" {
			s.first[session] = thread
		}
		plan := s.outer[session]
		if s.first[session] != thread {
			plan = s.inner[session]
		}
		s.turn.Unlock()
		done := 0
		for _, item := range body.Input { // an inner agent also sees the calls of the outer one
			if strings.HasSuffix(item.Type, "call_output") && strings.HasPrefix(item.CallID, "call_"+thread) {
				done++
			}
		}
		item := map[string]any{"type": "message", "role": "assistant", "id": "m", "content": []any{map[string]string{"type": "output_text", "text": "done"}}}
		if done < len(plan) {
			next := plan[done]
			item = map[string]any{"type": "function_call", "id": "f" + rand.Text(), "call_id": "call_" + thread + rand.Text(), "name": next.Name, "arguments": next.Arguments}
			if next.Namespace != "" {
				item["namespace"] = next.Namespace
			}
		}
		id, usage := rand.Text(), map[string]any{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2, "input_tokens_details": nil, "output_tokens_details": nil}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []map[string]any{
			{"type": "response.created", "response": map[string]string{"id": id}},
			{"type": "response.output_item.done", "output_index": 0, "item": item},
			{"type": "response.completed", "response": map[string]any{"id": id, "usage": usage}},
		} {
			data, err := json.Marshal(event)
			if err != nil {
				return
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], data)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func arguments(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// codex runs one session with the hooks that the installer of this machine wrote.
func (m machine) codex(t *testing.T, model *standIn, flags []string, outer, inner []toolCall) (folder string) {
	t.Helper()
	installed, err := os.ReadFile(filepath.Join(m.home, ".codex", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	return m.codexWith(t, installed, "", model, flags, outer, inner)
}

// codexWith runs one session with its own settings folder, these hooks and more
// settings.
func (m machine) codexWith(t *testing.T, installed []byte, more string, model *standIn, flags []string, outer, inner []toolCall) (folder string) {
	t.Helper()
	program, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal("this test needs Codex in the PATH")
	}
	if folder, err = filepath.EvalSymlinks(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	home, session := t.TempDir(), rand.Text()
	model.turn.Lock()
	model.outer[session], model.inner[session] = outer, inner
	model.turn.Unlock()
	config := fmt.Sprintf(`model = "stand-in"
model_provider = "standin"
[model_providers.standin]
name = "stand-in"
base_url = "%s/%s"
wire_api = "responses"
supports_websockets = false
[analytics]
enabled = false
[features]
plugins = false
apps = false
`, model.URL, session) + more
	for name, data := range map[string][]byte{"config.toml": []byte(config), "hooks.json": installed} {
		if err := os.WriteFile(filepath.Join(home, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	// A person trusts the hooks once with /hooks. A test cannot, so it says here
	// that they were checked.
	command := exec.CommandContext(ctx, program, slices.Concat([]string{"exec", "--json", "--skip-git-repo-check", "--dangerously-bypass-hook-trust"}, flags, []string{"go"})...)
	command.Dir = folder
	command.Env = append(slices.DeleteFunc(os.Environ(), func(variable string) bool {
		return strings.HasPrefix(variable, "CODEX") || strings.HasPrefix(variable, "OPENAI")
	}), "HOME="+realHome, "USERPROFILE="+realHome, "CODEX_HOME="+home, asProgram+"=1", inHome+"="+m.home)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return folder
}

func TestRealCodex(t *testing.T) {
	model := newStandIn(t)
	newMachineWith := func(policy, running bool) machine {
		m := newMachine(t)
		if policy {
			if err := os.WriteFile(filepath.Join(m.home, ".pharos", "policies", "test.marker.cedar"), []byte(markerPolicy), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("CODEX_HOME", "")
		m.output(t, 0, "install", "codex")
		if running {
			m.run(t, io.Discard)
		}
		return m
	}
	blocks, allows, stopped := newMachineWith(true, true), newMachineWith(false, true), newMachineWith(false, false)
	free := []string{"--dangerously-bypass-approvals-and-sandbox"}
	shell := func(marker string, more map[string]any) []toolCall {
		text := map[string]any{"cmd": "echo x > " + marker}
		for name, value := range more {
			text[name] = value
		}
		return []toolCall{{"", "exec_command", arguments(t, text)}}
	}
	tries := map[string]func(marker string) (flags []string, outer, inner []toolCall){
		"without a sandbox": func(marker string) ([]string, []toolCall, []toolCall) { return free, shell(marker, nil), nil },
		"in a sub-agent": func(marker string) ([]string, []toolCall, []toolCall) {
			return free, []toolCall{
				{"multi_agent_v1", "spawn_agent", arguments(t, map[string]string{"message": "go"})},
				// The first agent has to stay until the other one is done.
				{"", "exec_command", arguments(t, map[string]string{"cmd": "sleep 4"})},
			}, shell(marker, nil)
		},
	}
	if runtime.GOOS == "windows" {
		tries["in cmd"] = func(marker string) ([]string, []toolCall, []toolCall) {
			return free, shell(marker, map[string]any{"shell": "cmd"}), nil
		}
	}
	t.Run("sessions", func(t *testing.T) {
		for name, try := range tries {
			for kind, m := range map[string]machine{"with the policy": blocks, "without the policy": allows, "without the edge": stopped} {
				t.Run(name+" "+kind, func(t *testing.T) {
					t.Parallel()
					marker := "marker-" + rand.Text() + ".txt"
					flags, outer, inner := try(marker)
					folder := m.codex(t, model, flags, outer, inner)
					_, err := os.Stat(filepath.Join(folder, marker))
					// Only PowerShell may run what Pharos has read as PowerShell.
					want := m.home == allows.home && name != "in cmd"
					if happened := err == nil; happened != want {
						t.Errorf("the command ran: %v", happened)
					}
				})
			}
		}
	})
	for want, m := range map[string]machine{"deny not_run": blocks, "allow unknown": allows} {
		found, marked := 0, map[string]bool{}
		lines := slices.Collect(strings.Lines(m.output(t, 0, "events", "--limit", "1000", "--json")))
		for _, line := range slices.Backward(lines) { // the oldest first
			event, err := contracts.Decode[contracts.Event]([]byte(line))
			if err != nil {
				t.Fatal(err)
			}
			if event.Tool == nil || event.Tool.Kind != "shell" {
				continue
			}
			if event.Verdict != nil && event.Content.Preview != nil {
				marked[*event.ActionID] = strings.Contains(*event.Content.Preview, "marker-")
			}
			if !marked[*event.ActionID] {
				continue
			}
			decision, outcome, _ := strings.Cut(want, " ")
			if event.Verdict != nil && event.Verdict.Decision != decision || event.Outcome != nil && event.Outcome.Status != outcome {
				t.Errorf("%s: %+v, %+v", want, event.Verdict, event.Outcome)
			}
			if event.Outcome != nil {
				found++
			}
		}
		if found != len(tries) {
			t.Errorf("%s: %d commands with an outcome, want %d", want, found, len(tries))
		}
	}
}

// What Codex does when a hook fails. The table in docs/connectors.md, section 4,
// says the same. Pharos relies on "onFailure".
func TestRealCodexFailingHook(t *testing.T) {
	model, m := newStandIn(t), newMachine(t)
	complain := "echo no >&2; exit 2"
	if runtime.GOOS == "windows" {
		complain = "[Console]::Error.WriteLine('no'); exit 2"
	}
	for name, test := range map[string]struct {
		command       string
		plain, strict bool // the action still runs, without and with onFailure
	}{
		"the program is missing":    {"pharos-no-such-program hook codex", true, false},
		"exit code 1":               {"exit 1", true, false},
		"exit code 2 with a text":   {complain, false, false},
		"exit code 2 without one":   {"exit 2", true, false},
		"out of time":               {"sleep 20", true, false},
		"JSON that is cut off":      {`echo '{"hookSpecificOutput":'`, true, false},
		"other text counts as fine": {"echo hello", true, true},
	} {
		for onFailure, runs := range map[string]bool{"": test.plain, "block": test.strict} {
			t.Run(name+" "+onFailure, func(t *testing.T) {
				t.Parallel()
				hook := hooks.Handler{Type: "command", Command: test.command, Timeout: 10, OnFailure: onFailure}
				if test.command == "sleep 20" {
					hook.Timeout = 2
				}
				file := arguments(t, map[string]any{"hooks": map[string]any{"PreToolUse": []hooks.Group{{Matcher: "*", Hooks: []hooks.Handler{hook}}}}})
				marker := "marker-" + rand.Text() + ".txt"
				folder := m.codexWith(t, []byte(file), "", model, []string{"--dangerously-bypass-approvals-and-sandbox"},
					[]toolCall{{"", "exec_command", arguments(t, map[string]string{"cmd": "echo x > " + marker})}}, nil)
				if _, err := os.Stat(filepath.Join(folder, marker)); (err == nil) != runs {
					t.Errorf("the command ran: %v, want %v", err == nil, runs)
				}
			})
		}
	}
}
