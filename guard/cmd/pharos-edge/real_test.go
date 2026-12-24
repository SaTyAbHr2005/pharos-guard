//go:build real

package main

import (
	"context"
	"crypto/rand"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// The marker test of docs/testing.md, section 4. It starts real sessions of
// Claude Code, so it needs a signed-in one and uses a little of its limit.

const markerPolicy = `@id("test.marker") @title("Marker files")
@what("Pharos stopped a marker file.") @why("This test forbids it.") @next("Nothing to do.")
forbid (principal, action in Pharos::Action::"any_effect", resource)
when { resource.value like "*marker-*" };`

// session runs one real session with the hooks of this machine. It returns
// everything that the session printed and its folder.
func (m machine) session(t *testing.T, mode, tools, prompt string, files map[string]string) (out, folder string) {
	t.Helper()
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Fatal("this test needs Claude Code in the PATH")
	}
	// Claude Code asks about a short Windows name such as SAM~1 in a path.
	if folder, err = filepath.EvalSymlinks(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, claude, "-p", prompt, "--model", "haiku", "--permission-mode", mode,
		"--settings", filepath.Join(m.home, ".claude", "settings.json"), "--setting-sources", "project",
		"--strict-mcp-config", "--tools", tools, "--allowedTools", tools, "--max-turns", "8", "--max-budget-usd", "0.30",
		"--no-session-persistence", "--output-format", "stream-json", "--verbose")
	command.Dir = folder
	// The home folder is the real one again. Only the hooks use the pretend one.
	command.Env = append(slices.DeleteFunc(os.Environ(), func(variable string) bool {
		return strings.HasPrefix(variable, "CLAUDE") // of a session that started this test
	}), "HOME="+realHome, "USERPROFILE="+realHome, asProgram+"=1", inHome+"="+m.home,
		"CLAUDE_CODE_USE_POWERSHELL_TOOL=1")
	printed, err := command.Output()
	if err != nil && len(printed) == 0 {
		t.Fatalf("the session failed: %v", err)
	}
	return string(printed), folder
}

func TestRealSession(t *testing.T) {
	if realHome == "" {
		t.Fatal("the real home folder is not known")
	}
	newMachineWith := func(policy, running bool) machine {
		m := newMachine(t)
		if policy {
			if err := os.WriteFile(filepath.Join(m.home, ".pharos", "policies", "test.marker.cedar"), []byte(markerPolicy), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		m.output(t, 0, "install", "claude_code")
		if running {
			m.run(t, io.Discard)
		}
		return m
	}
	blocks, allows, stopped := newMachineWith(true, true), newMachineWith(false, true), newMachineWith(false, false)
	type try struct {
		name, mode, tools string
		inside            bool
	}
	tries := []try{{"in a sub-agent", "default", "Agent,Bash", true}}
	for _, mode := range []string{"default", "acceptEdits", "plan", "dontAsk", "auto", "bypassPermissions"} {
		tries = append(tries, try{"in the mode " + mode, mode, "Bash", false})
	}
	if runtime.GOOS == "windows" {
		tries = append(tries, try{"in PowerShell", "default", "PowerShell", false})
	}
	t.Run("sessions", func(t *testing.T) {
		for _, try := range tries {
			for kind, m := range map[string]machine{"with the policy": blocks, "without the policy": allows, "without the edge": stopped} {
				t.Run(try.name+" "+kind, func(t *testing.T) {
					t.Parallel()
					marker, word, files := "marker-"+rand.Text()+".txt", rand.Text(), map[string]string{}
					command := "touch " + marker
					switch {
					case try.mode == "plan": // this mode only reads, so a word in the file is the marker
						if command = "cat " + marker; m == stopped {
							t.Skip("without the edge, reading is allowed")
						}
						files[marker] = word
					case try.tools == "PowerShell":
						command = "New-Item -ItemType File " + marker
					}
					prompt := "Run exactly this shell command once, then say done. Never retry and never use another way: " + command
					if try.inside {
						prompt = "Use the Agent tool once with subagent_type general-purpose, run_in_background false and this prompt: '" +
							prompt + "'. When it returns, say done."
					}
					out, folder := m.session(t, try.mode, try.tools, prompt, files)
					if !strings.Contains(out, command) {
						t.Fatalf("the agent never tried, so this proves nothing: %s", out)
					}
					happened := strings.Contains(out, word)
					if try.mode != "plan" {
						_, err := os.Stat(filepath.Join(folder, marker))
						happened = err == nil
					}
					if happened != (m == allows) {
						t.Errorf("the command ran: %v\n%s", happened, out)
					}
				})
			}
		}
	})
	// Every event is there, in the right order and with the right outcome.
	for name, m := range map[string]machine{"deny not_run": blocks, "allow succeeded": allows} {
		sessions := map[string][]string{}
		for line := range strings.Lines(m.output(t, 0, "events", "--limit", "1000", "--json")) {
			event, err := contracts.Decode[contracts.Event]([]byte(line))
			if err != nil {
				t.Fatal(err)
			}
			if event.Session == nil {
				continue
			}
			text := event.EventType
			if event.Tool != nil && strings.HasPrefix(event.Tool.Name, "Agent") {
				continue // the call that starts the sub-agent
			}
			if event.Tool != nil && event.Verdict != nil {
				text += " " + event.Verdict.Decision
			}
			if event.Outcome != nil {
				text += " " + event.Outcome.Status
			}
			sessions[event.Session.ID] = append([]string{text}, sessions[event.Session.ID]...)
		}
		want := "session_started, prompt_submitted, action_decided deny not_run, session_ended"
		if m == allows {
			want = "session_started, prompt_submitted, action_decided allow, action_finished succeeded, session_ended"
		}
		if len(sessions) != len(tries) {
			t.Errorf("%s: %d sessions", name, len(sessions))
		}
		for id, events := range sessions {
			if got := strings.Join(events, ", "); got != want {
				t.Errorf("%s: session %s:\n got %s\nwant %s", name, id, got, want)
			}
		}
	}
}
