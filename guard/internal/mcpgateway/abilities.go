// Package mcpgateway stands between an agent and its MCP servers. The agent
// talks to it like to a server, and it talks to the real servers. Each call goes
// to the edge first, and each answer as well. It never decides. The facts it
// relies on and its design are in docs/connectors.md, section 5.
package mcpgateway

import (
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

// ID is the name of this connector.
const ID = "mcp_gateway"

// Abilities is what the gateway can do. It never sees the tools that an agent
// has by itself, and the person can start the agent without it.
var Abilities = contracts.AbilitySet{
	SeesPrompt: "no", CanBlockPrompt: "no", CanBlockToolCall: "yes", CanRewriteToolCall: "yes",
	CanAskUser: "no", SeesToolResult: "yes", CanRewriteToolResult: "yes",
	CoversAllTools: "no", StrictOnFailure: "yes", UserCannotDisable: "no",
}

// Check says whether a server is set up behind the gateway, and what it can do.
func Check(string) (scope string, abilities contracts.AbilitySet) {
	folder, err := local.Folder()
	if err != nil {
		return "", Abilities
	}
	config, err := ReadConfig(folder)
	if err != nil || len(config.Servers) == 0 {
		return "", Abilities
	}
	return "user", Abilities
}
