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
	data, err := os.ReadFile("../../internal/connectors/claudecode/testdata/" + name + ".json")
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
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	hook := m.command(ctx, "hook", "claude_code")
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
