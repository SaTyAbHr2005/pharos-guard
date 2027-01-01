package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Cursor starts the hooks of Claude Code too, and takes silence for a failure.
func TestCursorThroughTheHookOfAnotherAgent(t *testing.T) {
	m := newMachine(t)
	t.Setenv("PATH", t.TempDir())
	m.run(t, io.Discard)
	read := messageOf(t, "cursor", "pre_shell", map[string]any{"tool_name": "Read", "tool_input": map[string]string{"file_path": "notes.txt"}})
	count := func() int {
		return strings.Count(m.output(t, 0, "events", "--json"), `"connector":"cursor"`)
	}
	quiet := func(hook string, message []byte) {
		t.Helper()
		if code, out, _ := m.hookOf(t, hook, message); code != 0 || out != "{}" {
			t.Errorf("%s: exit code %d, %q", hook, code, out)
		}
	}
	quiet("claude_code", read)
	if count() != 1 {
		t.Errorf("%d events", count())
	}
	quiet("cursor", messageOf(t, "cursor", "agent_start", nil))

	// With both hooks, both answer, and it counts once.
	if out := m.output(t, 0, "install", "cursor"); !strings.Contains(out, "never tried in the app itself") {
		t.Error(out)
	}
	both := messageOf(t, "cursor", "pre_shell", map[string]any{"tool_use_id": "another", "tool_name": "Read", "tool_input": map[string]string{"file_path": "notes.txt"}})
	quiet("claude_code", both)
	quiet("cursor", both)
	if count() != 2 {
		t.Errorf("%d events", count())
	}
	if out := m.output(t, 0, "status"); !strings.Contains(out, "cursor: partly protected, installed for user") {
		t.Error(out)
	}
	m.output(t, 0, "uninstall", "cursor")
	if _, err := os.Stat(filepath.Join(m.home, ".cursor", "hooks.json")); !os.IsNotExist(err) {
		t.Errorf("the file is still there: %v", err)
	}
}
