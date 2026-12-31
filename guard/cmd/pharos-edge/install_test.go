package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallCommand(t *testing.T) {
	m := newMachine(t)
	t.Setenv("PATH", t.TempDir()) // no Claude Code to ask for its version
	settings := filepath.Join(m.home, ".claude", "settings.json")
	const before = "{\n\t\"model\": \"opus\"\n}"
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	says := func(want string, args ...string) {
		t.Helper()
		if out := m.output(t, 0, args...); !strings.Contains(out, want) {
			t.Errorf("%q: %s", args, out)
		}
	}
	text := func() string {
		t.Helper()
		data, err := os.ReadFile(settings)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	says("does not ask Pharos", "uninstall", "claude_code")
	says("can only read", "install", "claude_code") // Pharos is not running
	installed := text()
	says("Nothing was changed", "install", "claude_code", "--scope", "user")
	if text() != installed {
		t.Error("the second time changed the settings")
	}
	// Somebody weakens a hook, and installing again repairs it.
	if err := os.WriteFile(settings, []byte(strings.Replace(installed, `"onFailure": "block"`, `"onFailure": "continue"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	says("now asks Pharos", "install", "claude_code")
	if text() != installed {
		t.Errorf("it was not repaired:\n%s", text())
	}
	m.run(t, io.Discard)
	says("claude_code: partly protected, installed for user", "status")
	if out := m.output(t, 0, "install", "claude_code"); strings.Contains(out, "can only read") {
		t.Errorf("Pharos is running, but: %s", out)
	}
	says("no longer asks", "uninstall", "claude_code")
	says("none installed", "status")
	if err := os.WriteFile(settings, []byte("{ // marker"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.output(t, 2, "install", "claude_code")
	if text() != "{ // marker" {
		t.Error("damaged settings were changed")
	}
	for _, args := range [][]string{{"install"}, {"install", "cursor"}, {"install", "claude_code", "--scope", "world"}, {"uninstall", "claude_code", "x"}} {
		m.output(t, 2, args...)
	}
}

func TestInstallBringsTheExactFileBack(t *testing.T) {
	m := newMachine(t)
	t.Setenv("PATH", t.TempDir())
	settings := filepath.Join(m.home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	const before = "{ \"a\":1 ,\r\n\t\"hooks\" : {\"Stop\":[]} }"
	if err := os.WriteFile(settings, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	m.output(t, 0, "install", "claude_code")
	m.output(t, 0, "uninstall", "claude_code")
	if after, err := os.ReadFile(settings); err != nil || string(after) != before {
		t.Errorf("got %q, %v", after, err)
	}
	if files, err := filepath.Glob(filepath.Join(m.home, ".pharos", "install-*")); err != nil || len(files) > 0 {
		t.Errorf("the record is still there: %v, %v", files, err)
	}
}

func TestGoRunIsNotInstalled(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "go-build1", "b001", "exe")
	program, err := os.ReadFile(os.Args[0])
	if err = errors.Join(err, os.MkdirAll(folder, 0o700), os.WriteFile(filepath.Join(folder, "pharos-edge.exe"), program, 0o700)); err != nil {
		t.Fatal(err)
	}
	m := newMachine(t)
	command := m.command(t.Context(), "install", "claude_code")
	command.Path = filepath.Join(folder, "pharos-edge.exe")
	if out, err := command.CombinedOutput(); err == nil || !strings.Contains(string(out), "build the program first") {
		t.Errorf("%v: %s", err, out)
	}
	for path, want := range map[string]bool{
		`C:\temp\go-build123\b001\exe\pharos-edge.exe`: true,
		"/tmp/go-build9/b001/exe/pharos-edge":          true,
		`C:\Program Files\Pharos\pharos-edge.exe`:      false,
		"/home/sam/go/bin/pharos-edge":                 false,
	} {
		if got := fromGoRun.MatchString(path); got != want {
			t.Errorf("%s: got %v", path, got)
		}
	}
}

// One person can have several folders with settings.
func TestInstallInTwoFolders(t *testing.T) {
	m := newMachine(t)
	t.Setenv("PATH", t.TempDir())
	const before = `{"model":"x"}`
	folders := []string{t.TempDir(), t.TempDir()}
	in := func(folder, what string) {
		t.Helper()
		command := m.command(t.Context(), what, "claude_code")
		command.Env = append(command.Env, "CLAUDE_CONFIG_DIR="+folder)
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	for _, folder := range folders {
		if err := os.WriteFile(filepath.Join(folder, "settings.json"), []byte(before), 0o600); err != nil {
			t.Fatal(err)
		}
		in(folder, "install")
	}
	for _, folder := range folders {
		in(folder, "uninstall")
		if after, err := os.ReadFile(filepath.Join(folder, "settings.json")); err != nil || string(after) != before {
			t.Errorf("got %q, %v", after, err)
		}
	}
}

func TestManagedNeedsAProtectedProgram(t *testing.T) {
	m := newMachine(t)
	t.Setenv("PATH", t.TempDir())
	command := m.command(t.Context(), "install", "claude_code", "--scope", "managed")
	out, err := command.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "only administrators can change") {
		t.Errorf("%v: %s", err, out)
	}
}

func TestInstallCopilot(t *testing.T) {
	m := newMachine(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("COPILOT_HOME", "")
	path := filepath.Join(m.home, ".copilot", "hooks", "pharos.json")
	if out := m.output(t, 0, "install", "github_copilot"); !strings.Contains(out, path) || !strings.Contains(out, "switch the hooks off") {
		t.Error(out)
	}
	if out := m.output(t, 0, "install", "github_copilot"); !strings.Contains(out, "Nothing was changed") {
		t.Error(out)
	}
	if err := os.WriteFile(path, []byte(`{"version":1,"hooks":{"preToolUse":[{"type":"command","exec":"C:\\old\\pharos-edge.exe","args":["hook","github_copilot"],"timeoutSec":60}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m.output(t, 0, "install", "github_copilot") // repairs it
	m.run(t, io.Discard)
	if out := m.output(t, 0, "status"); !strings.Contains(out, "github_copilot: partly protected, installed for user") {
		t.Error(out)
	}
	m.output(t, 0, "uninstall", "github_copilot")
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file is still there: %v", err)
	}
}

func TestInstallCodex(t *testing.T) {
	m := newMachine(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	if out := m.output(t, 0, "install", "codex"); !strings.Contains(out, "/hooks") {
		t.Errorf("the person does not hear about the last step: %s", out)
	}
	m.run(t, io.Discard)
	for _, want := range []string{"codex: partly protected, installed for user", "trust them"} {
		if out := m.output(t, 0, "status"); !strings.Contains(out, want) {
			t.Errorf("%q is not in %s", want, out)
		}
	}
	m.hookOf(t, "codex", messageOf(t, "codex", "session_start", nil))
	if out := m.output(t, 0, "status"); strings.Contains(out, "trust them") {
		t.Errorf("a message came, but: %s", out)
	}
	m.output(t, 0, "uninstall", "codex")
	if _, err := os.Stat(filepath.Join(m.home, ".codex", "hooks.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file is still there: %v", err)
	}
}
