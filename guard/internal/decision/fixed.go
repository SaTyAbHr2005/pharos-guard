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

// rejected is for an action that somebody was asked about.
var rejected = contracts.Message{
	What: "Pharos stopped this action.",
	Why:  "Somebody who may decide about it said no.",
	Next: "Ask that person why, or give the agent another task. The answer is on the approval page.",
}

// Rejected is the answer when somebody who may approve the action said no.
func Rejected(answer Answer) Answer {
	message := rejected
	answer.Decision, answer.Approvers, answer.ReasonCode, answer.Message = "deny", nil, "approval_unavailable", &message
	return answer
}

// stopped is for a session or an agent that the security team has stopped.
var stopped = contracts.Message{
	What: "Pharos stopped this action.",
	Why:  "The security team has stopped this task or this agent.",
	Next: "Ask the security team. Only they can let it go on.",
}

// StopID stands in the place of a policy when the security team stopped something.
const StopID = "pharos.stop"

// Stopped is the answer to everything that a stopped session or agent does. Nobody
// can approve it.
func Stopped(labels []string) Answer {
	message := stopped
	return Answer{
		Decision: "deny", ReasonCode: "policy", Message: &message,
		PolicyIDs: []string{StopID}, SilentPolicyIDs: []string{}, Labels: labels,
	}
}

// Texts for the hook command, which decides alone when the edge does not answer.
var (
	notRunningDeny = contracts.Message{
		What: "Pharos stopped this action.",
		Why:  "Pharos is not running, so only reading is allowed right now.",
		Next: "Start it with: pharos-edge run. Or ask the person who manages Pharos.",
	}
	notRunningNotice = contracts.Message{
		What: "Pharos is not running, so nothing is checked or recorded properly.",
		Why:  "Only reading is allowed until it runs again.",
		Next: "Start it with: pharos-edge run. Or ask the person who manages Pharos.",
	}
	secretInMessage = contracts.Message{
		What: "Pharos stopped this message.",
		Why:  "It contains a password or key, and Pharos is not running.",
		Next: "Send the cleaned version, and change the password or key if it was real.",
	}
)

// Texts for the answer of a tool that a gateway has not passed on yet.
var (
	secretInResult = contracts.Message{
		What: "Pharos removed a password or key from the answer of a tool.",
		Why:  "The agent does not need it, and could pass it on.",
		Next: "If this task needs it, use it yourself, outside the agent.",
	}
	uncheckedResult = contracts.Message{
		What: "Pharos held back the answer of a tool.",
		Why:  "It could not be checked for passwords and keys. The tool has already run.",
		Next: "Ask the agent for a smaller part of the answer.",
	}
)

// UncheckedResult is for an answer of a tool that nobody could check.
func UncheckedResult(labels []string) Answer {
	message := uncheckedResult
	return Answer{
		Decision: "deny", ReasonCode: "degraded", Message: &message,
		PolicyIDs: []string{}, SilentPolicyIDs: []string{}, Labels: labels,
	}
}

// ResultRiskRule decides about the answer of a tool when the policies cannot be
// asked. A secret is always removed.
func ResultRiskRule(labels []string) Answer {
	answer := Answer{Decision: "allow", ReasonCode: "degraded", PolicyIDs: []string{}, SilentPolicyIDs: []string{}, Labels: labels}
	message := notRunningNotice
	if slices.Contains(labels, "secret") {
		answer.Decision, message = "transform", secretInResult
	}
	answer.Message = &message
	return answer
}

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

// PromptRiskRule decides about a person's message when a part of Pharos does not
// work. A message that nobody could check for passwords is stopped.
func PromptRiskRule(checked bool, labels []string) Answer {
	answer := Answer{ReasonCode: "degraded", PolicyIDs: []string{}, SilentPolicyIDs: []string{}, Labels: labels}
	message := degradedDeny
	answer.Decision = "deny"
	if checked {
		answer.Decision, message = "allow", degradedNotice
	}
	answer.Message = &message
	return answer
}

// NotRunning puts the right text on an answer that the hook command gave alone.
func NotRunning(answer Answer, secret bool) Answer {
	message := notRunningNotice
	switch {
	case answer.ReasonCode != "degraded":
		return answer // self-protection has its own text
	case secret:
		answer.Decision, answer.Approvers, message = "deny", nil, secretInMessage
	case answer.Decision == "deny":
		message = notRunningDeny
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
