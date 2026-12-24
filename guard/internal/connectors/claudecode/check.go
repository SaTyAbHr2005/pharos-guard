package claudecode

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

const strictVersion = "2.1.295" // the first one that knows onFailure

// Check says for whom the connector is installed on this machine, "managed",
// "user" or nobody, and what it can do there. oldest is the oldest version of
// Claude Code that was seen lately, or nothing.
func Check(oldest string) (scope string, abilities contracts.AbilitySet) {
	abilities = Abilities
	if program, all := Installed(ManagedFile()); all && isPharos(program) {
		// Not "yes" before it was tried on a machine (F-12 in docs/connectors.md).
		scope, abilities.UserCannotDisable = "managed", "unknown"
	} else if path, err := UserSettings(); err == nil {
		if program, all := Installed(path); all && isPharos(program) {
			scope, abilities.UserCannotDisable = "user", "no"
		}
	}
	if scope != "" && oldest != "" {
		since := func(first string) string {
			if Older(oldest, first) {
				return "no"
			}
			return "yes"
		}
		abilities.StrictOnFailure, abilities.CoversAllTools = since(strictVersion), since(MinimumVersion)
	}
	return scope, abilities
}

// isPharos notices hooks that start nothing, or something else.
func isPharos(program string) bool {
	// Looking at a network path would contact its server.
	if !filepath.IsAbs(program) || strings.HasPrefix(program, `\\`) || strings.HasPrefix(program, "//") {
		return false
	}
	info, err := os.Stat(program)
	return err == nil && info.Mode().IsRegular() && strings.HasPrefix(strings.ToLower(filepath.Base(program)), "pharos-edge")
}

// Older compares two versions such as 2.1.332.
func Older(version, than string) bool {
	return slices.Compare(numbers(version), numbers(than)) < 0
}

func numbers(version string) []int {
	var all []int
	for part := range strings.SplitSeq(version, ".") {
		number, _ := strconv.Atoi(part) // versions only come from a pattern of digits
		all = append(all, number)
	}
	return all
}
