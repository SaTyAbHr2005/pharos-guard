package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInstallGrok(t *testing.T) {
	m := newMachine(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GROK_HOME", "")
	path := filepath.Join(m.home, ".grok", "hooks", "pharos.json")
	if out := m.output(t, 0, "install", "grok_build"); !strings.Contains(out, path) || !strings.Contains(out, "a folder that you have not trusted") {
		t.Error(out)
	}
	if out := m.output(t, 0, "install", "grok_build"); !strings.Contains(out, "Nothing was changed") {
		t.Error(out)
	}
	if out := m.output(t, 2, "install", "grok_build", "--scope", "managed"); !strings.Contains(out, "only be installed for one person") {
		t.Error(out)
	}
	m.run(t, io.Discard)
	if out := m.output(t, 0, "status"); !strings.Contains(out, "grok_build: partly protected, installed for user") {
		t.Error(out)
	}
	m.output(t, 0, "uninstall", "grok_build")
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file is still there: %v", err)
	}
}

// Grok Build starts the hooks of Claude Code too. Its message gets its own answer.
func TestGrokThroughTheHookOfAnotherAgent(t *testing.T) {
	m := newMachine(t)
	m.run(t, io.Discard)
	message := messageOf(t, "grokbuild", "pre_read", map[string]any{"timestamp": time.Now().UTC().Format(time.RFC3339Nano)})
	if code, out, _ := m.hookOf(t, "claude_code", message); code != 0 || !strings.Contains(out, `"deny"`) {
		t.Errorf("without the variable of Grok Build: exit code %d, %s", code, out)
	}
	t.Setenv("GROK_HOOK_EVENT", "pre_tool_use")
	for _, hook := range []string{"claude_code", "grok_build"} {
		if code, out, _ := m.hookOf(t, hook, message); code != 0 || out != "" {
			t.Errorf("%s: exit code %d, %s", hook, code, out)
		}
	}
	if out := m.output(t, 0, "events", "--json"); strings.Count(out, `"connector":"grok_build"`) != 1 {
		t.Errorf("the events are\n%s", out)
	}
	// A message of Claude Code stays one, also in a shell that Grok Build started.
	if code, out, _ := m.hookOf(t, "claude_code", messageOf(t, "claudecode", "pre_bash", nil)); code != 0 || strings.Contains(out, `"deny"`) {
		t.Errorf("exit code %d, %s", code, out)
	}
	if out := m.output(t, 0, "events", "--json"); strings.Count(out, `"connector":"grok_build"`) != 1 {
		t.Errorf("the events are\n%s", out)
	}
}
