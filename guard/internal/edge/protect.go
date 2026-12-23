package edge

import (
	"encoding/json/jsontext"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/paths"
)

// protection knows which places belong to Pharos itself.
type protection struct {
	folder  []string // settings, policies, token, keys and events
	program []string
}

var (
	namesFolder = regexp.MustCompile(`(?i)\.pharos(?:[^a-z0-9_-]|$)`)
	stopsThings = regexp.MustCompile(`(?i)\b(?:kill|pkill|killall|taskkill|stop-process|spps|stop-service|wmic)\b`)
)

func newProtection(folder, program string) (protection, error) {
	var own protection
	for _, place := range []struct {
		path string
		into *[]string
	}{{folder, &own.folder}, {program, &own.program}} {
		cleaned, err := paths.Clean(place.path, "")
		if err != nil {
			return protection{}, fmt.Errorf("find the files of Pharos: %w", err)
		}
		*place.into = cleaned.Both()
	}
	return own, nil
}

// touched says whether an action touches Pharos itself.
func (own protection) touched(tool contracts.Tool, effects []contracts.Effect) bool {
	hidden := tool.Kind == "mcp_tool" || tool.Kind == "function" || tool.Kind == "other"
	for _, effect := range effects {
		if effect.Type == "execute" && effect.Certainty != "exact" {
			hidden = true
		}
		if effect.Target.Kind != "path" {
			continue
		}
		place := effect.Target.Value
		inFolder := func(own string) bool { return paths.Inside(own, place) }
		if slices.ContainsFunc(own.folder, inFolder) {
			return true
		}
		if effect.Type == "read" {
			continue
		}
		if slices.ContainsFunc(own.program, inFolder) {
			return true
		}
		// Removing or locking a folder takes everything in it along.
		holds := func(own string) bool { return paths.Inside(place, own) }
		if (effect.Type == "delete" || effect.Type == "change_permissions") &&
			(slices.ContainsFunc(own.folder, holds) || slices.ContainsFunc(own.program, holds)) {
			return true
		}
	}
	if !hidden {
		return false
	}
	// Pharos cannot see what this action does, so its text has to be enough.
	text := plain(tool.Input)
	return namesFolder.MatchString(text) ||
		stopsThings.MatchString(text) && strings.Contains(strings.ToLower(text), "pharos")
}

// plain undoes optional JSON escapes, so that "\u002epharos" is found as well.
func plain(value jsontext.Value) string {
	value = value.Clone()
	if err := value.Canonicalize(); err != nil {
		return string(value) // it was checked as strict JSON before, so this is only a safety net
	}
	return string(value)
}
