package claudecode

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	want := func(oldest, scope, level, covers, strict, fixed string) {
		t.Helper()
		got, abilities := Check(oldest)
		if got != scope || abilities.Level() != level || abilities.CoversAllTools != covers || abilities.StrictOnFailure != strict || abilities.UserCannotDisable != fixed {
			t.Errorf("with %q: %q, %s, %+v", oldest, got, abilities.Level(), abilities)
		}
	}
	want("2.1.357", "", "partly_protected", "unknown", "unknown", "unknown")
	if _, err := Install(user, program); err != nil {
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
	if err := InstallManaged(program); !errors.Is(err, ErrInstalled) {
		t.Errorf("a second time: %v", err)
	}
	if err := InstallManaged(program + "2"); err != nil {
		t.Errorf("another program: %v", err)
	}
	if err := UninstallManaged(); err != nil {
		t.Fatal(err)
	}
	if err := UninstallManaged(); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("a second time: %v", err)
	}
	want("2.1.357", "user", "partly_protected", "yes", "yes", "no")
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
		if got := Older(test.a, test.b); got != test.want {
			t.Errorf("%s and %s: got %v", test.a, test.b, got)
		}
	}
}

func TestPatterns(t *testing.T) {
	for text, want := range map[string]bool{
		"claude --safe-mode -p x": true, "claude -p x --bare": true, "CLAUDE_CODE_SIMPLE=1 claude": true, "claude.exe mcp remove crm": true,
		"claude -p 'hello'": false, "echo --bare": false, "claude --version; ls --bare": false, "cat notes.txt": false,
	} {
		if got := Switches.MatchString(text); got != want {
			t.Errorf("%s: got %v", text, got)
		}
	}
	long := strings.Repeat("claude ", 100_000)
	if Switches.MatchString(long) {
		t.Error("a long text matched")
	}
}
