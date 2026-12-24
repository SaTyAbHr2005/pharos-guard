package claudecode

import (
	"regexp"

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

var (
	// SettingsFiles matches the files that can switch the hooks off, and the
	// folders that hold them, in the fixed spelling of paths.
	SettingsFiles = regexp.MustCompile(`(?i)/\.claude(?:/settings(?:\.local)?\.json)?$|/claude-?code/managed-settings(?:\.json|\.d(?:/.*)?)$`)
	// Switches matches text that starts Claude Code without the hooks, changes
	// its settings or gives a new MCP server a trusted name.
	Switches = regexp.MustCompile(`(?i)\.claude[/\\]+settings(?:\.local)?\.json|disableAllHooks|CLAUDE_CONFIG_DIR|CLAUDE_CODE_SIMPLE|CLAUDE_CODE_SAFE_MODE|Policies\\+ClaudeCode` +
		`|\bclaude(?:\.exe|\.cmd)?["']?\s(?:[^|;&\n]*\s)?(?:--bare|--safe-mode|--settings|--setting-sources|plugin|mcp\s+(?:add|remove))\b`)
)
