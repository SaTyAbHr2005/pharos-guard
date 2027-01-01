package cursor

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

// MinimumVersion is the newest version on the day when the vendor's page was
// read. The page does not say which older ones behave in the same way.
const MinimumVersion = "3.36.0"

const ending = " hook " + ID

// Layout is how Cursor calls Pharos.
var Layout = hooks.Layout{
	Flat: true,
	Events: []hooks.Event{
		{Name: "sessionStart", Timeout: 10},
		{Name: prompt, Timeout: 10, Blocks: true},
		{Name: preTool, Timeout: 10, Blocks: true},
		{Name: postTool, Timeout: 10},
		{Name: toolFailed, Timeout: 10},
		{Name: agentStart, Timeout: 10, Blocks: true},
		{Name: sessionEnd, Timeout: 10},
	},
	Hook: func(program string) hooks.Handler {
		return hooks.Handler{Command: hooks.CommandLine(program, ending, runtime.GOOS)}
	},
	Program: func(hook hooks.Handler) string { return hooks.ProgramIn(hook.Command, ending) },
}

// UserSettings returns the hooks file of the current person.
func UserSettings() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".cursor", "hooks.json"), err
}

// managedFolder is where an administrator puts hooks for everybody.
var managedFolder = map[string]string{
	"windows": `C:\ProgramData\Cursor`,
	"darwin":  "/Library/Application Support/Cursor",
	"linux":   "/etc/cursor",
}[runtime.GOOS]

// ManagedFile returns the hooks file for everybody on this machine.
func ManagedFile() string { return filepath.Join(managedFolder, "hooks.json") }

// Abilities is what Cursor lets Pharos do, as the vendor's page says (F-25 in
// docs/connectors.md).
var Abilities = contracts.AbilitySet{
	SeesPrompt: "yes", CanBlockPrompt: "yes", CanBlockToolCall: "yes", CanRewriteToolCall: "yes",
	CanAskUser: "no", SeesToolResult: "yes", CanRewriteToolResult: "no",
	CoversAllTools: "no", StrictOnFailure: "unknown", UserCannotDisable: "unknown",
}

// Check says for whom the connector is installed on this machine, "managed",
// "user" or nobody, and what it can do there.
func Check(string) (scope string, abilities contracts.AbilitySet) {
	abilities = Abilities
	if program, all := Layout.Installed(ManagedFile()); all && hooks.IsPharos(program) && local.OnlyAdminsChange(managedFolder) == nil {
		return "managed", abilities
	}
	if path, err := UserSettings(); err == nil {
		if program, all := Layout.Installed(path); all && hooks.IsPharos(program) {
			abilities.UserCannotDisable = "no"
			return "user", abilities
		}
	}
	return "", abilities
}

// SettingsPatterns are the files that can switch the hooks off or add other
// ones. They are in the fixed spelling of paths.
var SettingsPatterns = []string{
	"**/.cursor/hooks.json", "**/.cursor/hooks/**", "**/.cursor/managed/**", "**/.cursor/mcp.json", "**/.cursor/plugins/**",
}

// SettingsFiles returns the files that Pharos itself writes into.
func SettingsFiles() []string {
	files := []string{ManagedFile()}
	if path, err := UserSettings(); err == nil {
		files = append(files, path)
	}
	return files
}

var (
	folders = regexp.MustCompile(`(?i)/\.cursor$|^c:/programdata/cursor$|^/etc/cursor$|^/library/application support/cursor$`)
	names   = regexp.MustCompile(`(?i)\.cursor[/\\]+(?:hooks|managed|plugins|mcp\.json)\b|programdata[/\\]+cursor\b|[/\\]etc[/\\]+cursor\b`)
)

// ChangesHooks says whether a tool that writes to this place can change which
// hooks run.
func ChangesHooks(place, _ string) bool { return folders.MatchString(place) }

// HidesSettings says whether a shell command names the folder of the settings
// with a pattern such as .cur*.
func HidesSettings(command string) bool { return hooks.HidesName(command, ".cursor") }

// SwitchesOff says whether a command names the settings of the hooks. It is for
// commands that nobody can fully read, so it rather stops too much.
func SwitchesOff(input string) bool { return names.MatchString(input) }
