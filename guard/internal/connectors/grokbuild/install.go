package grokbuild

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// MinimumVersion is the only version that was tested.
const MinimumVersion = "1.0.122"

const fileName = "pharos.json"

var arguments = []string{"hook", ID}

// Layout is how Grok Build calls Pharos. With arguments of their own, it starts
// the program directly, without a shell.
var Layout = hooks.Layout{
	Events: []hooks.Event{
		{Name: "SessionStart", Timeout: 10},
		{Name: prompt, Timeout: 10, Blocks: true},
		{Name: preTool, Timeout: 10, Blocks: true},
		{Name: postTool, Timeout: 10},
		{Name: toolFailed, Timeout: 10},
		{Name: agentStart, Timeout: 10},
		{Name: "SessionEnd", Timeout: 3},
	},
	Hook: func(program string) hooks.Handler { return hooks.Handler{Command: program, Args: arguments} },
	Program: func(hook hooks.Handler) string {
		name := hook.Command[strings.LastIndexAny(hook.Command, `/\`)+1:]
		if !slices.Equal(hook.Args, arguments) || !strings.HasPrefix(strings.ToLower(name), "pharos-edge") {
			return ""
		}
		return hook.Command
	},
}

// UserSettings returns the file with the hooks of Pharos for the current person.
func UserSettings() (string, error) {
	folder, err := home()
	return filepath.Join(folder, "hooks", fileName), err
}

// Abilities is what Grok Build lets Pharos do. Each one was seen in a session
// with the real program (docs/connectors.md, section 9).
var Abilities = contracts.AbilitySet{
	SeesPrompt: "yes", CanBlockPrompt: "yes", CanBlockToolCall: "yes", CanRewriteToolCall: "yes",
	CanAskUser: "yes", SeesToolResult: "yes", CanRewriteToolResult: "yes",
	// In a folder that the person does not trust, no hook runs.
	CoversAllTools: "no", StrictOnFailure: "unknown", UserCannotDisable: "no",
}

const maxDisabled = 1 << 20

// Check says for whom the connector is installed on this machine, "user" or
// nobody, and what it can do there. oldest is the oldest version that was seen
// lately, or nothing.
func Check(oldest string) (scope string, abilities contracts.AbilitySet) {
	abilities = Abilities
	folder, err := home()
	if err != nil {
		return "", abilities
	}
	program, all := Layout.Installed(filepath.Join(folder, "hooks", fileName))
	if !all || !hooks.IsPharos(program) {
		return "", abilities
	}
	// Somebody can switch single hooks off in the program itself.
	if off := hooks.Head(filepath.Join(folder, "disabled-hooks"), maxDisabled); strings.Contains(string(off), strings.TrimSuffix(fileName, ".json")) {
		return "", abilities
	}
	if oldest != "" {
		abilities.StrictOnFailure = "yes"
		if hooks.Older(oldest, MinimumVersion) {
			abilities.StrictOnFailure = "no"
		}
	}
	return "user", abilities
}

// decides are the files in the folder of Grok Build that say which hooks run.
var decides = []string{
	"hooks/**", "hooks-paths", "disabled-hooks", "config.toml", "managed_config.toml", "requirements.toml", "trusted_folders.toml",
	"team_hooks.json", "plugins/**", "installed-plugins/**", "sessions/**/summary.json",
}

// SettingsPatterns are the files that can switch the hooks off or add other
// ones. They are in the fixed spelling of paths.
var SettingsPatterns = func() []string {
	patterns := []string{"/etc/grok/**"}
	for _, name := range decides {
		patterns = append(patterns, "**/.grok/"+name)
	}
	return patterns
}()

// SettingsFiles returns the files of the current person that decide about the
// hooks. "/**" means everything below a folder.
func SettingsFiles() []string {
	folder, err := home() // GROK_HOME can lead to any folder
	if err != nil {
		return nil
	}
	var files []string
	for _, name := range decides {
		if !strings.Contains(strings.TrimSuffix(name, "/**"), "*") {
			files = append(files, filepath.Join(folder, name))
		}
	}
	return files
}

var (
	folders  = regexp.MustCompile(`(?i)/\.grok(?:/hooks|/sessions(?:/[^/]*){0,2})?$|^/etc/grok$`)
	carriers = regexp.MustCompile(`(?i)/\.grok/agents/`)
	hooksKey = regexp.MustCompile(`(?i)\bhooks["']?\s*:`)
	names    = regexp.MustCompile(`(?i)\.grok[/\\]+(?:hooks\b|hooks-paths|disabled-hooks|config\.toml|managed_config|requirements\.toml|trusted_folders|team_hooks|plugins\b|installed-plugins)` +
		`|[/\\]etc[/\\]+grok\b|allow_?managed_?hooks_?only|\bGROK_(?:HOME|CONFIG(?:_PATH)?|MANAGED_CONFIG\w*|FOLDER_TRUST|CLAUDE_HOOKS_ENABLED|DEPLOYMENT_\w+)\b`)
	starts = regexp.MustCompile(`(?i)\bgrok\b`)
	flags  = regexp.MustCompile(`(?i)--(?:trust|config|plugin-dir|agents?|agent-profile)\b|\bgrok(?:\.exe|\.cmd)?\s+plugins?\b|\bmcp\s+(?:add|remove)`)
)

// ChangesHooks says whether a tool that writes to this place can change which
// hooks run. An agent can bring hooks of its own.
func ChangesHooks(place, input string) bool {
	return folders.MatchString(place) || carriers.MatchString(place) && hooksKey.MatchString(input)
}

// HidesSettings says whether a shell command names the folder of the settings
// with a pattern such as .gr*.
func HidesSettings(command string) bool { return hooks.HidesName(command, ".grok") }

// SwitchesOff says whether a command names the settings of the hooks, or starts
// Grok Build without them. It is for commands that nobody can fully read, so it
// rather stops too much.
func SwitchesOff(input string) bool {
	if names.MatchString(input) {
		return true
	}
	input = hooks.WithoutQuotes(input)
	return starts.MatchString(input) && flags.MatchString(input)
}
