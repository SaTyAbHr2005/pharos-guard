// Package again decides a recorded question once more, with other policies. It is
// for the server, which tests a change of a policy on past events. It is pure, like
// the engine, and it does the same as the edge did (guard/internal/edge).
package again

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
)

const maxTarget = 8192 // characters of a target in an event

// Kind says what can be done with an event.
type Kind int

const (
	NoQuestion Kind = iota // nobody asked, such as for the answer of a tool that a hook reports
	Asked                  // it can be decided again
	Fixed                  // no policy can change it
	Unknown                // nobody can say what the policies were asked
)

// These connectors ask about the answer of a tool before the agent gets it. A
// test compares them with the edge.
var holdsResults = []string{"mcp_gateway", "langchain"}

// HoldsResults says whether a connector asks about the answer of a tool.
func HoldsResults(connector string) bool { return slices.Contains(holdsResults, connector) }

// KindOf says what can be done with an event.
func KindOf(event contracts.Event) Kind {
	decided := event.EventType == "action_decided"
	if !decided && event.EventType != "prompt_submitted" && event.EventType != "action_finished" {
		return NoQuestion
	}
	if event.Basis != nil {
		if changed(event) {
			return Unknown
		}
		return Asked
	}
	if verdict := event.Verdict; verdict != nil {
		// Without a check, a message and an answer are held back whatever the policies say.
		unchecked := !decided && verdict.Decision == "deny" && verdict.ReasonCode == "degraded"
		if verdict.ReasonCode == "self_protection" || slices.Equal(verdict.PolicyIDs, []string{decision.StopID}) || unchecked {
			return Fixed
		}
	} else if event.EventType == "action_finished" && event.Agent != nil && !HoldsResults(event.Agent.Connector) {
		return NoQuestion
	}
	return Unknown
}

// changed says whether the event names something in another way than the question
// did. The edge takes a password out of a target or a name before it records it, and
// cuts a long one. A policy can be about exactly that part, and an action with a
// cleaned target does something else. So this counts as unknown, and not as a guess.
func changed(event contracts.Event) bool {
	other := func(text string) bool {
		return strings.Contains(text, "[SECRET") || utf8.RuneCountInString(text) >= maxTarget
	}
	if event.EventType == "action_decided" && slices.ContainsFunc(event.Effects, func(effect contracts.Effect) bool { return other(effect.Target.Value) }) {
		return true
	}
	return event.Tool != nil && (other(event.Tool.Name) || event.Tool.MCPServer != nil && other(*event.Tool.MCPServer))
}

// Answer is what would have happened.
type Answer struct {
	Outcome   string   `json:"outcome"` // allow, clean, ask_person, ask_others or block
	Approvers []string `json:"approvers"`
	PolicyIDs []string `json:"policy_ids"`
}

// ErrEvent means that the event does not follow the contract. It says no more,
// because an event can hold private data.
var ErrEvent = errors.New("the event does not have the right form")

// Decide answers the question of an event that KindOf calls Asked.
func Decide(engine *decision.Engine, event contracts.Event) (Answer, error) {
	if !usable(event) {
		return Answer{}, ErrEvent
	}
	basis, findings := event.Basis, event.Findings
	ask := func(findings []contracts.Finding, first bool) decision.Answer {
		found := decision.LabelsOf(findings)
		question := decision.Question{
			UserID: event.Actor.UserID, Groups: event.Actor.Groups, Connector: event.Agent.Connector, AgentProduct: event.Agent.Product,
			Labels: basis.Labels, FindingCategories: decision.Categories(findings), Degraded: basis.Degraded,
		}
		switch event.EventType {
		case "prompt_submitted":
			question.Prompt = &decision.Prompt{Labels: found}
		case "action_finished":
			question.Tool, question.Result = event.Tool, &decision.Result{Labels: found}
		default:
			question.Labels = slices.Concat(basis.Labels, found)
			question.Tool, question.Effects, question.Recent = event.Tool, event.Effects, basis.Recent
			if first { // the exceptions are about the version that the agent wrote
				question.Asked, question.ToItsSubject = basis.Asked, basis.ToItsSubject
			}
		}
		answer := engine.Decide(question)
		if basis.Degraded {
			switch event.EventType {
			case "prompt_submitted":
				answer = decision.Stricter(answer, decision.PromptRiskRule(true, answer.Labels))
			case "action_decided":
				answer = decision.Stricter(answer, decision.RiskRule(event.Effects, answer.Labels))
			}
		}
		return answer
	}
	first := ask(findings, true)
	if first.ReasonCode == "unreadable_action" && (event.EventType != "action_decided" || len(event.Effects) > 0) {
		return Answer{}, ErrEvent // a label or an effect that does not exist
	}
	if first.Decision != "transform" {
		return outcome(first), nil
	}
	// A policy asks for a cleaned version. Decide again about that one.
	if basis.Removable != nil {
		switch second := ask(findings[*basis.Removable:], false); {
		case second.Decision == "allow":
			return Answer{"clean", []string{}, first.PolicyIDs}, nil
		case second.Decision == "deny" && event.EventType == "action_decided":
			return outcome(second), nil
		}
	}
	// It cannot be cleaned, or that does not help.
	if event.EventType == "action_finished" {
		return outcome(decision.UncheckedResult(nil)), nil
	}
	first.Decision, first.Approvers = "deny", []string{"security"}
	return outcome(first), nil
}

// usable says whether all parts that Decide needs are there and fit together. The
// engine itself looks at the labels and the effects.
func usable(event contracts.Event) bool {
	basis := event.Basis
	if basis == nil || event.Agent == nil || (event.EventType != "prompt_submitted") != (event.Tool != nil) {
		return false
	}
	for _, count := range basis.Recent {
		if count < 0 {
			return false
		}
	}
	removable := basis.Removable == nil || *basis.Removable >= 0 && *basis.Removable <= int64(len(event.Findings))
	return removable && (len(basis.Asked) == 0 || len(basis.Asked) == len(event.Effects))
}

func outcome(answer decision.Answer) Answer {
	found := Answer{Outcome: "block", Approvers: []string{}, PolicyIDs: append([]string{}, answer.PolicyIDs...)}
	switch {
	case answer.Decision == "allow":
		found.Outcome = "allow"
	case answer.Approvers == nil || answer.ReasonCode == "degraded": // nobody can approve the risk rule
	case slices.Equal(answer.Approvers, []string{"self"}):
		found.Outcome, found.Approvers = "ask_person", answer.Approvers
	default:
		found.Outcome, found.Approvers = "ask_others", answer.Approvers
	}
	return found
}
