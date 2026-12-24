package claudecode

import (
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

const strictVersion = "2.1.295" // the first one that knows onFailure

// Check says for whom the connector is installed on this machine, "managed",
// "user" or nobody, and what it can do there. oldest is the oldest version of
// Claude Code that was seen lately, or nothing.
func Check(oldest string) (scope string, abilities contracts.AbilitySet) {
	abilities = Abilities
	if program, all := Layout.Installed(ManagedFile()); all && hooks.IsPharos(program) {
		// Not "yes" before it was tried on a machine (F-12 in docs/connectors.md).
		scope, abilities.UserCannotDisable = "managed", "unknown"
	} else if path, err := UserSettings(); err == nil {
		if program, all := Layout.Installed(path); all && hooks.IsPharos(program) {
			scope, abilities.UserCannotDisable = "user", "no"
		}
	}
	if scope != "" && oldest != "" {
		since := func(first string) string {
			if hooks.Older(oldest, first) {
				return "no"
			}
			return "yes"
		}
		abilities.StrictOnFailure, abilities.CoversAllTools = since(strictVersion), since(MinimumVersion)
	}
	return scope, abilities
}
