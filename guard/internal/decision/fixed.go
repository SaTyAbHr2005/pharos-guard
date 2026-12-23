package decision

import (
	"slices"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// The texts are in docs/contracts.md, section 11.
var (
	selfProtection = contracts.Message{
		What: "Pharos stopped this action.",
		Why:  "It touches the files or the program of Pharos itself, and agents must not do that.",
		Next: "If you want to change Pharos, do it yourself, outside the agent.",
	}
	degradedDeny = contracts.Message{
		What: "Pharos stopped this action.",
		Why:  "A part of Pharos is not working, so only reading is allowed right now.",
		Next: "Try again later, or ask the person who manages Pharos.",
	}
	degradedNotice = contracts.Message{
		What: "Pharos let this action through with fewer checks.",
		Why:  "A part of Pharos is not working right now.",
		Next: "If you see this again, tell the person who manages Pharos.",
	}
)

// SelfProtection is the answer to an action that touches Pharos itself. No
// policy is asked, so no policy can switch it off.
func SelfProtection(labels []string) Answer {
	message := selfProtection
	return Answer{
		Decision: "deny", ReasonCode: "self_protection", Message: &message,
		PolicyIDs: []string{}, SilentPolicyIDs: []string{}, Labels: labels,
	}
}

// RiskRule decides when a part of Pharos does not work: reading is allowed with
// a notice, and everything else is denied.
func RiskRule(effects []contracts.Effect, labels []string) Answer {
	answer := Answer{
		Decision: "deny", Approvers: []string{defaultApprover}, ReasonCode: "degraded",
		PolicyIDs: []string{}, SilentPolicyIDs: []string{}, Labels: labels,
	}
	message := degradedDeny
	reads := func(effect contracts.Effect) bool {
		return (effect.Type == "read" || effect.Type == "fetch_external") && effect.Certainty != "unknown"
	}
	if len(effects) > 0 && !slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return !reads(effect) }) {
		answer.Decision, answer.Approvers = "allow", nil
		message = degradedNotice
	}
	answer.Message = &message
	return answer
}

// Stricter returns the stricter of two answers, and the first one when they are equal.
func Stricter(first, second Answer) Answer {
	if second.strictness() > first.strictness() {
		return second
	}
	return first
}

func (a Answer) strictness() strictness {
	switch {
	case a.Decision == "allow" && a.Message == nil:
		return allowed
	case a.Decision == "allow":
		return allowedWithNotice
	case a.Decision == "transform":
		return needsCleaning
	case a.Approvers != nil:
		return needsApproval
	}
	return blocked
}
