package codex

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

// MinimumVersion is the first version that can stop an action when a hook fails.
const MinimumVersion = "0.173.0"

// Layout is how Codex calls Pharos.
var Layout = hooks.Layout{
	Events: []hooks.Event{
		{Name: "SessionStart", Matcher: "startup|resume|clear|fork", Timeout: 10},
		{Name: "UserPromptSubmit", Timeout: 10, Blocks: true},
		{Name: "PreToolUse", Matcher: "*", Timeout: 10, Blocks: true},
		{Name: "PostToolUse", Matcher: "*", Timeout: 10},
		{Name: "SessionEnd", Timeout: 3}, // the most that Codex gives
	},
	Hook: func(program string) hooks.Handler {
		return hooks.Handler{Command: hooks.CommandLine(program, ending, runtime.GOOS)}
	},
	Program: func(hook hooks.Handler) string { return hooks.ProgramIn(hook.Command, ending) },
}

const ending = " hook " + ID

// UserSettings returns the hooks file of the current person.
func UserSettings() (string, error) {
	if folder := os.Getenv("CODEX_HOME"); folder != "" {
		return filepath.Join(folder, "hooks.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codex", "hooks.json"), nil
}

// managedFolder is where an administrator puts settings for everybody.
var managedFolder = map[string]string{
	"windows": `C:\ProgramData\OpenAI\Codex`,
	"darwin":  "/etc/codex",
	"linux":   "/etc/codex",
}[runtime.GOOS]

// ManagedFile returns the hooks file for everybody on this machine.
func ManagedFile() string { return filepath.Join(managedFolder, "hooks.json") }

// Abilities is what Codex lets Pharos do. The hook has no way to ask the
// person, and some tools never reach it.
var Abilities = contracts.AbilitySet{
	SeesPrompt: "yes", CanBlockPrompt: "yes", CanBlockToolCall: "yes", CanRewriteToolCall: "yes",
	CanAskUser: "no", SeesToolResult: "yes", CanRewriteToolResult: "no",
	CoversAllTools: "no", StrictOnFailure: "unknown", UserCannotDisable: "unknown",
}

// Check says for whom the connector is installed on this machine, "managed",
// "user" or nobody, and what it can do there. oldest is the oldest version that
// was seen lately, or nothing. Until then the person may not have trusted the
// hooks yet, and Codex skips them without a word.
func Check(oldest string) (scope string, abilities contracts.AbilitySet) {
	abilities = Abilities
	if program, all := Layout.Installed(ManagedFile()); all && hooks.IsPharos(program) && local.OnlyAdminsChange(managedFolder) == nil {
		// Not "yes" before it was tried on a machine (F-13 in docs/connectors.md).
		scope = "managed"
	} else if path, err := UserSettings(); err == nil {
		if program, all := Layout.Installed(path); all && hooks.IsPharos(program) {
			scope, abilities.UserCannotDisable = "user", "no"
		}
	}
	if scope != "" && oldest != "" {
		abilities.StrictOnFailure = "yes"
		if hooks.Older(oldest, MinimumVersion) {
			abilities.StrictOnFailure = "no"
		}
	}
	return scope, abilities
}

// SettingsPatterns are the files that can switch the hooks off or add other
// ones. They are in the fixed spelling of paths.
var SettingsPatterns = []string{
	"**/.codex/hooks.json", "**/.codex/config.toml", "**/.codex/*.config.toml", "**/.codex/plugins/**",
	"**/.codex/.env", // Codex puts it into the environment of the hooks
	"**/.zshenv",     // zsh reads it before each hook, and could end there
}

// SettingsFiles returns the files that Pharos itself writes into, and those of
// the same folder that decide over them.
func SettingsFiles() []string {
	files := []string{ManagedFile(), filepath.Join(managedFolder, "requirements.toml"), filepath.Join(managedFolder, "config.toml")}
	if path, err := UserSettings(); err == nil {
		files = append(files, path, filepath.Join(filepath.Dir(path), "config.toml"), filepath.Join(filepath.Dir(path), ".env"))
	}
	return files
}

var (
	folders = regexp.MustCompile(`(?i)/\.codex$|^[a-z]:/programdata/openai(?:/codex)?$|^/etc/codex$`)
	names   = regexp.MustCompile(`(?i)\.codex[/\\]+(?:hooks\.json|\.env|[\w.-]*config\.toml)|\bCODEX_HOME\b|openai[/\\]+codex[/\\]+(?:hooks|requirements|config)\b`)
	starts  = regexp.MustCompile(`(?i)\bcodex\b`)
	flags   = regexp.MustCompile(`(?i)--dangerously-bypass-hook-trust|--disable\b|\bfeatures\b|\bhooks\s*[=.]|\bplugin\b|\bmcp\s+(?:add|remove)`)
)

// ChangesHooks says whether a tool that writes to this place can change which
// hooks run.
func ChangesHooks(place, _ string) bool { return folders.MatchString(place) }

// HidesSettings says whether a shell command names the folder of the settings
// with a pattern such as .co*.
func HidesSettings(command string) bool { return hooks.HidesName(command, ".codex") }

// SwitchesOff says whether a command names the settings of the hooks, or starts
// Codex without them. It is for commands that nobody can fully read, so it
// rather stops too much.
func SwitchesOff(input string) bool {
	if names.MatchString(input) {
		return true
	}
	input = hooks.WithoutQuotes(input)
	return starts.MatchString(input) && flags.MatchString(input)
}
