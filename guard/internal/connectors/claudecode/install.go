package claudecode

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
)

// MinimumVersion is the first version with every hook that Pharos needs.
const MinimumVersion = "2.1.332"

// Layout is how Claude Code calls Pharos.
var Layout = hooks.Layout{
	Events: []hooks.Event{
		{Name: "SessionStart", Matcher: "startup|resume|clear|fork", Timeout: 10},
		{Name: "UserPromptSubmit", Timeout: 10, Blocks: true},
		{Name: "PreToolUse", Matcher: "*", Timeout: 10, Blocks: true},
		{Name: "PreSkillShellCommand", Matcher: "Bash|PowerShell", Timeout: 10, Blocks: true},
		{Name: "PostToolUse", Matcher: "*", Timeout: 10},
		{Name: "PostToolUseFailure", Matcher: "*", Timeout: 10},
		{Name: "SessionEnd"}, // its own limit of 1.5 seconds is enough
	},
	Hook: func(program string) hooks.Handler {
		return hooks.Handler{Command: program, Args: []string{"hook", ID}}
	},
	Program: func(hook hooks.Handler) string {
		if !slices.Equal(hook.Args, []string{"hook", ID}) {
			return ""
		}
		return hook.Command
	},
}

// UserSettings returns the settings file of the current person.
func UserSettings() (string, error) {
	if folder := os.Getenv("CLAUDE_CONFIG_DIR"); folder != "" {
		return filepath.Join(folder, "settings.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "settings.json"), nil
}

// managedFolder is where an administrator puts settings for everybody.
var managedFolder = map[string]string{
	"windows": `C:\Program Files\ClaudeCode`,
	"darwin":  "/Library/Application Support/ClaudeCode",
	"linux":   "/etc/claude-code",
}[runtime.GOOS]

// ManagedFile returns the file that a company uses. It is one of Pharos alone,
// so the settings of other teams stay as they are.
func ManagedFile() string {
	return filepath.Join(managedFolder, "managed-settings.d", "pharos.json")
}

// Managed returns the settings for a whole company.
func Managed(program string) ([]byte, error) {
	groups := map[string][]hooks.Group{}
	for _, event := range Layout.Events {
		groups[event.Name] = []hooks.Group{Layout.Group(event, program)}
	}
	return json.Marshal(struct {
		// Hooks run at the same time, and another one could change a command
		// after Pharos has checked it.
		OnlyManaged bool   `json:"allowManagedHooksOnly"`
		Minimum     string `json:"requiredMinimumVersion"`
		// Files that a message names with @ then come through the Read tool,
		// where Pharos sees them.
		Env   map[string]string        `json:"env"`
		Hooks map[string][]hooks.Group `json:"hooks"`
	}{true, MinimumVersion, map[string]string{"CLAUDE_CODE_DISABLE_FILE_MENTIONS": "1"}, groups},
		jsontext.WithIndent("  "), json.Deterministic(true))
}

// InstallManaged writes the file for a whole company. It needs admin rights.
func InstallManaged(program string) error {
	path := ManagedFile()
	before, exists, err := hooks.ReadSettings(path)
	if err != nil {
		return err
	}
	after, err := Managed(program)
	if err != nil {
		return err
	}
	if bytes.Equal(before, after) {
		return hooks.ErrInstalled
	}
	if !exists {
		for _, folder := range []string{managedFolder, filepath.Dir(path)} {
			if err := hooks.MakePublicFolder(folder); err != nil {
				return err
			}
		}
	}
	return hooks.Replace(path, before, after, 0o644)
}

// UninstallManaged removes that file again.
func UninstallManaged() error {
	err := os.Remove(ManagedFile())
	if errors.Is(err, fs.ErrNotExist) {
		return hooks.ErrNotInstalled
	}
	return err
}
