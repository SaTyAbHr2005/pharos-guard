package claudecode

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
)

// inEmptyFolders keeps a test away from the real settings.
func inEmptyFolders(t *testing.T) (user string) {
	t.Helper()
	before := managedFolder
	managedFolder = filepath.Join(t.TempDir(), "managed")
	t.Cleanup(func() { managedFolder = before })
	folder := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", folder)
	return filepath.Join(folder, "settings.json")
}

func TestCheck(t *testing.T) {
	user := inEmptyFolders(t)
	program := filepath.Join(t.TempDir(), "pharos-edge.exe")
	for _, path := range []string{program, program + "2", filepath.Join(filepath.Dir(program), "other.exe")} {
		if err := os.WriteFile(path, nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	want := func(oldest, scope, level, covers, strict, fixed string) {
		t.Helper()
		got, abilities := Check(oldest)
		if got != scope || abilities.Level() != level || abilities.CoversAllTools != covers || abilities.StrictOnFailure != strict || abilities.UserCannotDisable != fixed {
			t.Errorf("with %q: %q, %s, %+v", oldest, got, abilities.Level(), abilities)
		}
	}
	want("2.1.357", "", "partly_protected", "unknown", "unknown", "unknown")
	if _, err := Layout.Install(user, program); err != nil {
		t.Fatal(err)
	}
	want("", "user", "partly_protected", "unknown", "unknown", "no")
	want("2.1.357", "user", "partly_protected", "yes", "yes", "no")
	want("2.1.331", "user", "partly_protected", "no", "yes", "no")
	want("2.1.294", "user", "partly_protected", "no", "no", "no")
	want("2.0.999", "user", "partly_protected", "no", "no", "no")
	if err := InstallManaged(program); err != nil {
		t.Fatal(err)
	}
	// Nobody has tried this one yet, so it must not say "protected".
	want("2.1.357", "managed", "partly_protected", "yes", "yes", "unknown")
	if err := InstallManaged(program); !errors.Is(err, hooks.ErrInstalled) {
		t.Errorf("a second time: %v", err)
	}
	if err := InstallManaged(program + "2"); err != nil {
		t.Errorf("another program: %v", err)
	}
	if err := UninstallManaged(); err != nil {
		t.Fatal(err)
	}
	if err := UninstallManaged(); !errors.Is(err, hooks.ErrNotInstalled) {
		t.Errorf("a second time: %v", err)
	}
	want("2.1.357", "user", "partly_protected", "yes", "yes", "no")
	// The hooks are there, but they start something else, or nothing.
	for _, wrong := range []string{filepath.Join(filepath.Dir(program), "other.exe"), program + "3", `\\server\share\pharos-edge.exe`, "pharos-edge"} {
		if err := Layout.Uninstall(user, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := Layout.Install(user, wrong); err != nil {
			t.Fatal(err)
		}
		want("2.1.357", "", "partly_protected", "unknown", "unknown", "unknown")
	}
}

func TestManagedKeepsOtherFiles(t *testing.T) {
	inEmptyFolders(t)
	other := filepath.Join(managedFolder, "managed-settings.d", "10-other.json")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(InstallManaged(program), UninstallManaged()); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(filepath.Dir(other)); err != nil || len(files) != 1 {
		t.Errorf("%d files, %v", len(files), err)
	}
}

func TestOlder(t *testing.T) {
	for _, test := range []struct {
		a, b string
		want bool
	}{
		{"2.1.331", "2.1.332", true}, {"2.1.332", "2.1.332", false}, {"2.1.1000", "2.1.332", false}, {"2.1.99", "2.1.332", true},
		{"2.0.400", "2.1.332", true}, {"3.0.0", "2.1.332", false}, {"10.0.0", "9.9.9", false},
	} {
		if got := hooks.Older(test.a, test.b); got != test.want {
			t.Errorf("%s and %s: got %v", test.a, test.b, got)
		}
	}
}

func TestHiddenNames(t *testing.T) {
	for command, want := range map[string]bool{
		"cp x ~/.cl*/settings.json": true, `del .\\?claude\\settings.json`: true, "rm .c[l]aude/settings.json": true, "cp x *laude/settings.json": true,
		"rm *": false, "rm *.json build/*.c": false, "touch notes[1].txt": false, "rm .env* .git*": false, `grep ".*" a > b`: false, "ls .claude/*": false,
	} {
		if got := HidesSettings(command); got != want {
			t.Errorf("%s: got %v", command, got)
		}
	}
}

func TestWhatSwitchesPharosOff(t *testing.T) {
	for text, want := range map[string]bool{
		"claude --safe-mode -p x": true, "claude -p x --bare": true, "CLAUDE_CODE_SIMPLE=1 claude": true, "claude.exe mcp remove crm": true,
		`claude -p "a; b" --bare`: true, "npx @anthropic-ai/claude-code --bare -p hi": true, `claude --ba""re`: true, "claude plugin install x": true,
		"cd x\nclaude --bare": true, "cp x ~/.claude.json": true,
		"claude -p 'hello'": false, "echo --bare": false, "cat notes.txt": false, "claude --version": false,
	} {
		if got := SwitchesOff(text); got != want {
			t.Errorf("%s: got %v", text, got)
		}
	}
	if SwitchesOff(strings.Repeat("claude ", 100_000)) {
		t.Error("a long text matched")
	}
	const skill = "C:/work/.claude/" + "skills/x/skill.md"
	for name, test := range map[string]struct {
		path, input string
		want        bool
	}{
		"a skill":             {skill, "---\nname: x\n---", false},
		"a skill with a hook": {skill, "---\nhooks:\n  PreToolUse:", true},
		"another file":        {"C:/work/skills/x.md", "hooks:", false},
		"the folder":          {"C:/work/.claude", "", true},
		"a skill about hooks": {skill, "How to write hooks for fishing", false},
		"hooks in JSON":       {skill, `{"hooks": {}}`, true},
	} {
		if got := ChangesHooks(test.path, test.input); got != test.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}
