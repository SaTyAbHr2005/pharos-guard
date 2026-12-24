package claudecode

import (
	"regexp"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// Abilities is what Claude Code lets Pharos do. Each one was seen in a real
// session (docs/connectors.md, section 3). The last three depend on how the
// connector was installed.
var Abilities = contracts.AbilitySet{
	SeesPrompt: "yes", CanBlockPrompt: "yes", CanBlockToolCall: "yes", CanRewriteToolCall: "yes",
	CanAskUser: "yes", SeesToolResult: "yes", CanRewriteToolResult: "yes",
	CoversAllTools: "unknown", StrictOnFailure: "unknown", UserCannotDisable: "unknown",
}

// SettingsPatterns are the files that can switch the hooks off, add other ones or
// give an MCP server a trusted name. They are in the fixed spelling of paths.
var SettingsPatterns = []string{
	"**/.claude/settings.json", "**/.claude/settings.local.json", "**/.claude/plugins/**", "**/.claude.json",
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
	folders  = regexp.MustCompile(`(?i)/\.claude$|/claude-?code/managed-settings(?:\.json|\.d(?:/.*)?)$`)
	carriers = regexp.MustCompile(`(?i)/\.claude/(?:skills|agents|commands)/`)
	hooksKey = regexp.MustCompile(`(?i)\bhooks["']?\s*:`)
	names    = regexp.MustCompile(`(?i)\.claude[/\\]+settings(?:\.local)?\.json|\.claude\.json|disableAllHooks|Policies\\+ClaudeCode` +
		`|CLAUDE_CONFIG_DIR|CLAUDE_CODE_SIMPLE|CLAUDE_CODE_SAFE_MODE`)
	starts = regexp.MustCompile(`(?i)\bclaude\b`)
	flags  = regexp.MustCompile(`(?i)--(?:bare|safe-mode|settings|setting-sources|plugin-dir|plugin-url|mcp-config)\b` +
		`|\bclaude(?:\.exe|\.cmd|-code)?\s+plugin\b|\bmcp\s+(?:add|remove)`)
)

// ChangesHooks says whether a tool that writes to this place can change which
// hooks run. A skill, an agent and a command can bring hooks of their own.
func ChangesHooks(place, input string) bool {
	return folders.MatchString(place) || carriers.MatchString(place) && hooksKey.MatchString(input)
}

// HidesSettings says whether a shell command names the folder or file of the
// settings with a pattern such as .cl*.
func HidesSettings(command string) bool { return hooks.HidesName(command, ".claude", ".claude.json") }

// SwitchesOff says whether a command names the settings of the hooks, or starts
// Claude Code without them. It is for commands that nobody can fully read, so it
// rather stops too much.
func SwitchesOff(input string) bool {
	if names.MatchString(input) {
		return true
	}
	input = hooks.WithoutQuotes(input)
	return starts.MatchString(input) && flags.MatchString(input)
}
