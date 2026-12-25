package edge

import (
	"bytes"
	"encoding/json/jsontext"
	"slices"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
)

// maxOffer is the largest cleaned input that goes along with a deny. No
// connector shows more, and a verdict that is too large would get lost.
const maxOffer = 64 << 10

// offered returns the cleaned input for the person when only a password or key
// in the input itself stopped the action. It never changes the answer. ask must
// not use the exceptions, because they were about the first version.
//
// The labels of the session all stay, also "secret". Nobody can tell if that one
// is about the same password, and another one could be hidden in the input.
func (e *Edge) offered(now *rules, action contracts.Action, first decision.Answer, effects []contracts.Effect, findings []contracts.Finding, with situation,
	ask func(contracts.Tool, []contracts.Effect, []contracts.Finding) decision.Answer,
) *contracts.Transform {
	byPolicy := first.ReasonCode == "policy" || first.ReasonCode == "no_matching_policy"
	if first.Decision != "deny" || !byPolicy || with.degraded || len(findings) == 0 {
		return nil
	}
	tool := *action.Tool
	cleaned, err := leaks.RedactJSON(tool.Input)
	if err != nil || len(cleaned) > maxOffer || bytes.Equal(cleaned, tool.Input) || !slices.Equal(namesIn(cleaned), namesIn(tool.Input)) {
		return nil // another name is another field, so it would be another action
	}
	if left, err := leaks.InJSON("/tool/input", cleaned); err != nil || len(left) > 0 {
		return nil
	}
	tool.Input = cleaned
	again := e.withSources(now, action.Agent, tool, append(effectsOf(now.analyser, action.Agent.Connector, tool), with.effects...))
	// With a secret in a path or a host, the cleaned action does something else, and
	// the labels of the real place would be missing.
	if !slices.EqualFunc(effects, again, sameEffect) || ask(tool, again, nil).Decision != "allow" {
		return nil
	}
	return &contracts.Transform{
		Target: "tool_input", Value: cleaned, Changes: []string{"Secrets were replaced with [SECRET]."},
	}
}

func sameEffect(a, b contracts.Effect) bool {
	return a.Type == b.Type && a.Certainty == b.Certainty && a.Target.Kind == b.Target.Kind && a.Target.Value == b.Target.Value &&
		slices.Equal(union(a.Target.Labels, nil), union(b.Target.Labels, nil))
}

// namesIn returns the names of all fields, in order. The value was checked as
// strict JSON before.
func namesIn(value jsontext.Value) []string {
	var names []string
	decoder := jsontext.NewDecoder(bytes.NewReader(value))
	for {
		token, err := decoder.ReadToken()
		if err != nil {
			return names
		}
		if holder, length := decoder.StackIndex(decoder.StackDepth()); token.Kind() == '"' && holder == '{' && length%2 == 1 {
			names = append(names, token.String())
		}
	}
}
