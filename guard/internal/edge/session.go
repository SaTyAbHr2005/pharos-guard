package edge

import (
	"context"
	"encoding/json/v2"
	"slices"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/analyse"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/store"
)

// mentionTime is how long the edge looks at the files that a message names. A
// disk that does not answer must not hold up the person.
const mentionTime = time.Second

// session records that a session started or ended. There is nothing to stop.
func (e *Edge) session(ctx context.Context, action contracts.Action, kind string) (contracts.Verdict, error) {
	start := time.Now()
	e.turn.Lock()
	defer e.turn.Unlock()
	known, sure, guessed, err := e.labels(ctx, action)
	degraded := err != nil
	event, _, err := e.event(action, kind, nil)
	if err != nil {
		return contracts.Verdict{}, err
	}
	event.Labels = union(known, guessed)
	if err := e.record(ctx, event, sure, store.Kept{Unchecked: without(known, sure)}); err != nil {
		degraded = true
	}
	answer := decision.Answer{Decision: "allow", ReasonCode: "policy", Labels: event.Labels}
	if kind == "session_started" {
		answer.Message = e.saw(action.Agent)
	}
	return newVerdict(action, answer, nil, nil, nil, degraded, start)
}

// prompt answers a message of the person before the agent sees it.
func (e *Edge) prompt(ctx context.Context, now *rules, action contracts.Action) (contracts.Verdict, error) {
	start := time.Now()
	text, err := json.Marshal(action.Content.Text)
	if err != nil {
		return contracts.Verdict{}, err
	}
	findings, err := leaks.InJSON("/content/text", text)
	checked := err == nil
	if err != nil {
		e.log.Error("the secret detector failed", "action_id", action.ActionID, "error", err)
	}
	seen := Seen{Complete: true}
	if !slices.Contains(decision.LabelsOf(findings), "secret") { // otherwise it stops here anyway
		seen = e.ask(ctx, now, action, []Part{partFrom("/content/text", "text", action.Content.Text)})
	}
	effects, named, own := mentioned(now.analyser, e.own, action.Content.Mentions, start)

	e.turn.Lock()
	defer e.turn.Unlock()
	effects = e.withMarks(now, "", contracts.Tool{Kind: "file_read"}, effects)
	named = union(named, readLabels(effects))
	known, sure, guessed, err := e.labels(ctx, action)
	degraded, stopped := err != nil || !checked || !seen.Complete || e.standing.Load().lost, e.isStopped(ctx, action)
	all := union(union(known, guessed), named)
	ask := func(findings []contracts.Finding) decision.Answer {
		findings = slices.Concat(findings, seen.Findings)
		if own {
			return decision.SelfProtection(union(all, decision.LabelsOf(findings)))
		}
		if stopped {
			return decision.Stopped(union(all, decision.LabelsOf(findings)))
		}
		answer := now.engine.Decide(decision.Question{
			UserID: e.who.Load().UserID, Groups: e.who.Load().Groups, Connector: action.Agent.Connector, AgentProduct: action.Agent.Product, Labels: all,
			FindingCategories: decision.Categories(findings), Degraded: degraded, Prompt: &decision.Prompt{Labels: decision.LabelsOf(findings)},
		})
		if degraded {
			answer = decision.Stricter(answer, decision.PromptRiskRule(checked, answer.Labels))
		}
		return answer
	}
	answer, enforcement := ask(findings), "enforced"
	e.reportPolicyError(action, answer)
	var transform *contracts.Transform
	if answer.Decision == "transform" {
		// No agent lets Pharos change what a person wrote, so the message stops
		// and the person gets the cleaned version.
		answer.Decision, enforcement = "deny", "downgraded"
		if transform, err = cleanedContent(*action.Content); err != nil {
			return contracts.Verdict{}, err
		}
		if transform == nil || ask(nil).Decision != "allow" {
			transform, answer.Approvers = nil, []string{"security"} // cleaning does not help
		}
	}
	var basis *contracts.Basis
	if !own && !stopped && checked { // a message that nobody could check is stopped, whatever the policies say
		basis = &contracts.Basis{Labels: all, Degraded: degraded}
		if len(findings) > 0 && leaks.Redact(action.Content.Text) != action.Content.Text {
			count := int64(len(findings))
			basis.Removable = &count
		}
	}
	findings = append(findings, seen.Findings...)
	verdict, err := newVerdict(action, answer, effects, findings, transform, degraded, start)
	if err != nil {
		return contracts.Verdict{}, err
	}
	event, cleaned, err := e.event(action, "prompt_submitted", text)
	if err != nil {
		return contracts.Verdict{}, err
	}
	var labels []string
	if verdict.Decision != "deny" {
		labels = union(decision.LabelsOf(findings), named)
	}
	event.Effects, event.Findings, event.Labels = verdict.Effects, findings, verdict.Labels
	event.LabelsAdded, event.Basis = without(labels, known), basis
	if verdict.Decision != "deny" {
		e.remember(action, union(event.Labels, labels))
		e.reads(now, action, nil, labels, false)
	}
	event.Verdict, event.Enforcement = eventVerdict(verdict, now), &enforcement
	if err := e.record(ctx, event, union(sure, labels), store.Kept{Unchecked: without(known, sure), Evidence: e.evidence("message", cleaned)}); err != nil {
		answer = decision.Stricter(answer, decision.PromptRiskRule(checked, answer.Labels))
		return newVerdict(action, answer, effects, findings, transform, true, start)
	}
	return verdict, nil
}

// cleanedContent returns the message without its secrets, or nothing when that
// changes nothing.
func cleanedContent(content contracts.Content) (*contracts.Transform, error) {
	cleaned := leaks.Redact(content.Text)
	if cleaned == content.Text {
		return nil, nil
	}
	content.Text, content.Mentions = cleaned, list(content.Mentions)
	value, err := json.Marshal(content)
	if err != nil {
		return nil, err
	}
	return &contracts.Transform{Target: "content", Value: value, Changes: []string{"Secrets were replaced with [SECRET]."}}, nil
}

// mentioned returns what the agent reads because a message names files, the
// labels that this brings, and whether one of the files belongs to Pharos.
func mentioned(analyser *analyse.Analyser, own protection, mentions []string, start time.Time) (effects []contracts.Effect, labels []string, touched bool) {
	for _, path := range mentions {
		input, err := json.Marshal(map[string]string{"file_path": path})
		if err != nil || time.Since(start) > mentionTime {
			labels = union(labels, []string{"untrusted_content"}) // nobody looked at it
			continue
		}
		tool := contracts.Tool{Kind: "file_read", Name: "mention", Input: input}
		found := analyser.Effects(tool)
		touched = touched || own.touched(tool, found)
		labels = union(labels, readLabels(found))
		for _, effect := range found {
			if hidesOrigin(effect) {
				labels = union(labels, []string{"untrusted_content"}) // such as a resource of an MCP server
			} else {
				effects = append(effects, effect)
			}
		}
	}
	return effects, labels, touched
}
