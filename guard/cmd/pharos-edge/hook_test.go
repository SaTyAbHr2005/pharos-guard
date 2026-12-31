package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// message returns a captured message of Claude Code with some fields changed.
func message(t testing.TB, name string, changes map[string]any) []byte {
	t.Helper()
	return messageOf(t, "claudecode", name, changes)
}

func messageOf(t testing.TB, folder, name string, changes map[string]any) []byte {
	t.Helper()
	data, err := os.ReadFile("../../internal/connectors/" + folder + "/testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Message map[string]any `json:"message"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	for field, value := range changes {
		file.Message[field] = value
	}
	if data, err = json.Marshal(file.Message); err != nil {
		t.Fatal(err)
	}
	return data
}

func command(text string) map[string]any {
	return map[string]any{"tool_input": map[string]string{"command": text}, "tool_use_id": "toolu_" + text}
}

// hook runs the command as Claude Code does and returns what it prints.
func (m machine) hook(t *testing.T, input []byte) (code int, out, problems string) {
	t.Helper()
	return m.hookOf(t, "claude_code", input)
}

func (m machine) hookOf(t *testing.T, agent string, input []byte) (code int, out, problems string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	hook := m.command(ctx, "hook", agent)
	var stdout, stderr bytes.Buffer
	hook.Stdin, hook.Stdout, hook.Stderr = bytes.NewReader(input), &stdout, &stderr
	err := hook.Run()
	if _, isExit := err.(*exec.ExitError); err != nil && !isExit {
		t.Fatal(err)
	}
	return hook.ProcessState.ExitCode(), stdout.String(), stderr.String()
}

func TestHookWithTheEdge(t *testing.T) {
	m := newMachine(t)
	m.run(t, io.Discard)
	for _, step := range []struct {
		name  string
		input []byte
		want  []string // parts of the answer. Empty means silence
	}{
		{"a session starts", message(t, "session_start", nil), nil},
		{"a message", message(t, "prompt", nil), nil},
		{"a normal command", message(t, "pre_bash", command("cat notes.txt")), nil},
		{"after it", message(t, "post_bash", command("cat notes.txt")), nil},
		{"a page from outside", message(t, "pre_webfetch", nil), nil},
		{"the person has to confirm", message(t, "pre_bash", command("rm notes.txt")), []string{`"permissionDecision":"ask"`}},
		{"Pharos itself", message(t, "pre_bash", command("cat ~/.pharos/token")), []string{`"permissionDecision":"deny"`, `"systemMessage"`}},
		{"a command nobody can read", message(t, "pre_bash", command(`eval "$X"`)), []string{`"permissionDecision":"deny"`}},
		{"a message with a password", message(t, "prompt", map[string]any{"prompt": "my password=hunter2-x"}), []string{`"decision":"block"`, "[SECRET]", `"suppressOriginalPrompt":true`}},
		{"a result that the edge refuses", message(t, "post_bash", map[string]any{"tool_response": deep(80)}), nil},
		{"an input that the edge refuses", message(t, "pre_bash", map[string]any{"tool_input": map[string]any{"command": "cat notes.txt", "x": deep(80)}}), []string{`"permissionDecision":"deny"`, "could not work out"}},
		{"the session ends", message(t, "session_end", nil), nil},
	} {
		code, out, problems := m.hook(t, step.input)
		if code != 0 || problems != "" || (out == "") != (len(step.want) == 0) {
			t.Errorf("%s: exit code %d, %q, %q", step.name, code, out, problems)
		}
		for _, part := range step.want {
			if !strings.Contains(out, part) {
				t.Errorf("%s: %s is not in %s", step.name, part, out)
			}
		}
		if strings.Contains(out, "hunter2") || strings.Contains(out, `"allow"`) {
			t.Errorf("%s: %s", step.name, out)
		}
	}
	if table := m.output(t, 0, "events"); strings.Count(table, "asked you") != 1 {
		t.Errorf("the table is\n%s", table)
	}
	var kinds []string
	for line := range strings.Lines(m.output(t, 0, "events", "--json")) {
		event, err := contracts.Decode[contracts.Event]([]byte(line))
		if err != nil {
			t.Fatal(err)
		}
		kinds = append([]string{event.EventType}, kinds...)
	}
	want := "session_started prompt_submitted action_decided action_finished action_decided action_decided action_decided action_decided prompt_submitted action_finished action_decided session_ended"
	if got := strings.Join(kinds, " "); got != want {
		t.Errorf("events:\n got %s\nwant %s", got, want)
	}
}

func deep(levels int) any {
	var value any = "x"
	for range levels {
		value = []any{value}
	}
	return value
}

func TestHookWithoutTheEdge(t *testing.T) {
	m := newMachine(t)
	for name, test := range map[string]struct {
		input []byte
		code  int
		want  string
	}{
		"read":              {message(t, "pre_bash", command("cat notes.txt")), 0, `{"systemMessage":"Pharos is not running`},
		"delete":            {message(t, "pre_bash", command("rm notes.txt")), 0, `"permissionDecision":"deny"`},
		"after a tool":      {message(t, "post_bash", nil), 0, ""},
		"not a message":     {[]byte("hello"), 2, ""},
		"nothing":           {nil, 2, ""},
		"an unknown event":  {message(t, "pre_bash", map[string]any{"hook_event_name": "PreEverything"}), 2, ""},
		"an unknown tool":   {message(t, "pre_bash", map[string]any{"tool_name": "Teleport"}), 0, `"permissionDecision":"deny"`},
		"a huge message":    {append(message(t, "pre_bash", nil), bytes.Repeat([]byte(" "), 33<<20)...), 2, ""},
		"a shorter history": {message(t, "session_start", map[string]any{"source": "compact"}), 0, ""},
	} {
		code, out, problems := m.hook(t, test.input)
		if code != test.code || !strings.Contains(out, test.want) || (out == "") != (test.want == "") || (problems != "") != (code == 2) {
			t.Errorf("%s: exit code %d, %q, %q", name, code, out, problems)
		}
	}
	// A language that does not exist does not stop a hook.
	settings := filepath.Join(m.home, ".pharos", "settings.json")
	before, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, bytes.Replace(before, []byte(`"port"`), []byte(`"language": "nobody", "port"`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, problems := m.hook(t, message(t, "pre_bash", command("cat notes.txt"))); code != 0 || !strings.Contains(out, `{"systemMessage":"Pharos is not running`) {
		t.Errorf("an unknown language: exit code %d, %q, %q", code, out, problems)
	}
	key := "AKIA" + strings.Repeat("Q7", 8)
	if code, out, problems := m.hook(t, message(t, "prompt", map[string]any{"prompt": "use " + key})); code != 0 || !strings.Contains(out, `\n\nCleaned version:\nuse [SECRET]`) || strings.Contains(out, key) {
		t.Errorf("a message with a key: exit code %d, %q, %q", code, out, problems)
	}
	// Even without its folder, nothing risky goes through.
	empty := machine{home: t.TempDir()}
	if code, out, _ := empty.hook(t, message(t, "pre_bash", command("rm notes.txt"))); code != 0 || !strings.Contains(out, `"deny"`) {
		t.Errorf("without a folder: exit code %d, %q", code, out)
	}
	if entries, err := os.ReadDir(empty.home); err != nil || len(entries) > 0 {
		t.Errorf("the hook made %d files, %v", len(entries), err)
	}
	// Reading is allowed, but only when the session can be remembered.
	if code, out, _ := empty.hook(t, message(t, "pre_bash", command("cat notes.txt"))); code != 0 || strings.Contains(out, `"deny"`) {
		t.Errorf("reading without a folder: exit code %d, %q", code, out)
	}
	if marks, err := os.ReadDir(filepath.Join(empty.home, ".pharos", "missed")); err != nil || len(marks) != 1 {
		t.Errorf("%d sessions are marked, %v", len(marks), err)
	}
	blocked := machine{home: t.TempDir()}
	if err := os.WriteFile(filepath.Join(blocked.home, ".pharos"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := blocked.hook(t, message(t, "pre_bash", command("cat notes.txt"))); code != 2 {
		t.Errorf("a session that cannot be remembered: exit code %d", code)
	}
}

// Without a policy for unknown actions, one that the edge could not read still
// does not go ahead.
func TestRefusedInputWithoutAPolicyForIt(t *testing.T) {
	m := newMachine(t)
	if err := os.Remove(filepath.Join(m.home, ".pharos", "policies", "base.unreadable.cedar")); err != nil {
		t.Fatal(err)
	}
	m.run(t, io.Discard)
	input := message(t, "pre_bash", map[string]any{"tool_input": map[string]any{"command": "cat notes.txt", "x": deep(80)}})
	if code, out, _ := m.hook(t, input); code != 2 || out != "" {
		t.Errorf("exit code %d, %q", code, out)
	}
}

// Another program on the port must not get an action through.
func TestHookWithAStrangerOnThePort(t *testing.T) {
	m := newMachine(t)
	stranger := pretendEdge(t, m.files.Port, `{"decision":"allow"}`)
	defer stranger.Close()
	if code, out, _ := m.hook(t, message(t, "pre_bash", command("rm notes.txt"))); code != 0 || !strings.Contains(out, `"deny"`) {
		t.Errorf("exit code %d, %q", code, out)
	}
}

// The same policies work for another agent, without a change.
func TestCodexHook(t *testing.T) {
	m, stopped := newMachine(t), newMachine(t)
	m.run(t, io.Discard)
	const deny, pin = `"permissionDecision":"deny"`, `"updatedInput":{"command":"if($true){`
	for _, step := range []struct {
		name    string
		message string
		changes map[string]any
		want    string // a part of the answer. Empty means silence
		offline string
	}{
		{"a session starts", "session_start", nil, "", "not running"},
		{"a message", "prompt", nil, "", "not running"},
		{"a message with a password", "prompt", map[string]any{"prompt": "my password=hunter2-x"}, "[SECRET]", "[SECRET]"},
		{"read", "pre_shell", command("git status --short"), pin, pin},
		{"read a file", "pre_shell", command("Get-Content 'a b.txt'"), pin, pin},
		{"after it", "post_shell", command("git status --short"), "", ""},
		{"a patch", "pre_patch", nil, "", deny},
		{"a patch of the hooks", "pre_patch", command("*** Begin Patch\n*** Update File: .codex/hooks.json\n@@\n+x\n*** End Patch"), deny, deny},
		{"an open interpreter", "pre_shell", command("python -i"), deny, deny},
		{"an MCP tool that nobody listed", "pre_mcp", nil, deny, deny},
		{"wait", "pre_wait", nil, "", "not running"},
		{"a page from outside", "pre_shell", command("curl.exe -s https://news.example.net/a -o page.txt"), pin, deny},
		{"then delete", "pre_shell", command("Remove-Item page.txt"), deny, deny},
		{"without the hooks", "pre_shell", command("codex exec --disable hooks hello"), deny, deny},
		{"the session ends", "session_end", nil, "", ""},
	} {
		for kind, on := range map[string]machine{"with the edge": m, "without it": stopped} {
			want := step.want
			if on.home == stopped.home {
				want = step.offline
			}
			code, out, problems := on.hookOf(t, "codex", messageOf(t, "codex", step.message, step.changes))
			if code != 0 || problems != "" || !strings.Contains(out, want) || (out == "") != (want == "") {
				t.Errorf("%s, %s: exit code %d, %q, %q", step.name, kind, code, out, problems)
			}
			if strings.Contains(out, "hunter2") || strings.Contains(out, `"ask"`) {
				t.Errorf("%s, %s: %s", step.name, kind, out)
			}
		}
	}
	if code, out, problems := m.hookOf(t, "codex", []byte("hello")); code != 2 || out != "" || problems == "" {
		t.Errorf("not a message: exit code %d, %q, %q", code, out, problems)
	}
	// Codex says the output of a command, but not if it worked.
	if table := m.output(t, 0, "events"); !strings.Contains(table, "ran: unknown") {
		t.Errorf("the table is\n%s", table)
	}
}

// Copilot blocks a message only for an answer, and not for an exit code.
func TestCopilotMessageThatCannotBeChecked(t *testing.T) {
	m := newMachine(t)
	m.run(t, io.Discard)
	large := messageOf(t, "githubcopilot", "prompt", map[string]any{"prompt": strings.Repeat("hello ", 200_000)})
	for name, input := range map[string][]byte{"too large": large, "cut off": large[:len(large)-2], "nothing": nil} {
		if code, out, _ := m.hookOf(t, "github_copilot", input); code != 2 || !strings.Contains(out, `"decision":"block"`) || !strings.Contains(out, `"permissionDecision":"deny"`) || strings.Contains(out, "hello") {
			t.Errorf("%s: exit code %d, %.300s", name, code, out)
		}
	}
	if code, out, _ := m.hookOf(t, "github_copilot", messageOf(t, "githubcopilot", "prompt", nil)); code != 0 || out != "" {
		t.Errorf("a good message: exit code %d, %s", code, out)
	}
}
