// Package edge turns an action into a verdict and records it. It joins the
// analyser, the detectors, the session labels and the policies.
package edge

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/analyse"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/claudecode"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/codex"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/cursor"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/githubcopilot"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/grokbuild"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/detect"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/mcpgateway"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/store"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/words"
)

const (
	timeFormat     = "2006-01-02T15:04:05.000Z"
	maxTargetValue = 8192
	agentNote      = "Company policy stopped this action. Do not try another way. Tell the user what happened."
)

// ErrCheckpoint means that this version does not handle the checkpoint yet.
var ErrCheckpoint = errors.New("this checkpoint is not supported yet")

// Edge answers actions on one machine.
type Edge struct {
	files   *local.Files
	rules   atomic.Pointer[rules]
	who     atomic.Pointer[contracts.Actor]
	store   *store.Store
	own     protection
	log     *slog.Logger
	started time.Time

	// The last contact with the server, on an enrolled device.
	contact atomic.Pointer[contact]
	// The last orders of the server. It changes only with the turn, except for the problem.
	standing atomic.Pointer[standing]
	worked   atomic.Int64 // when an agent did something last, in Unix seconds
	// The server with the signing keys of the newest bundle. Nil before the first new one.
	trusted atomic.Pointer[local.Server]
	// The detectors of the server. Nil without them.
	detectors detectors
	clock     func() time.Time

	// One action at a time, so that no decision misses a label that another
	// action is adding.
	turn sync.Mutex
	// Labels that could not be stored. They count until a later event stores them.
	missed map[string][]string
	// The commands that were checked and may run, by action ID.
	checked map[string]string
	// When each version of an agent was last seen, by connector and version.
	versions map[string]map[string]time.Time
	// When each connector sent its last message.
	seen map[string]time.Time
	// The level of each installed connector, as the last event about it said.
	levels map[string]string
	// Agents that a command starts just now.
	starting []starting
	answered answered
	orders   orders
	talks    map[string]*talk // by session
}

const maxChecked = 10_000

// rules are the policies and settings that count now. A new bundle replaces all
// of them in one step, and an action keeps the ones that it started with.
type rules struct {
	engine   *decision.Engine
	analyser *analyse.Analyser
	policies []contracts.Policy
	version  int64              // of the bundle, 0 without one
	files    contracts.Settings // with only the label rules for files
	places   places             // the other label rules
}

func (e *Edge) makeRules(policies []contracts.Policy, settings contracts.Settings, version int64) (*rules, error) {
	engine, err := decision.New(policies)
	if err != nil {
		return nil, err
	}
	settings, others := splitRules(settings)
	return &rules{engine, analyse.New(settings, e.own.Own), policies, version, settings, others}, nil
}

// connector is what the edge needs to know about one connector.
type connector struct {
	abilities contracts.AbilitySet
	harmless  []string // tools that touch nothing that Pharos protects
	// The settings that call Pharos: single files, patterns for more of them, and
	// what else can switch the connector off.
	files        func() []string
	patterns     []string
	changesHooks func(path, input string) bool
	switchesOff  func(input string) bool
	hidesPlace   func(command string) bool
	name         string // of the agent, for people
	minimum      string // the first version of the agent that Pharos fully supports
	// check says for whom the connector is installed, and what it can do there.
	check func(oldest string) (scope string, abilities contracts.AbilitySet)
	// It asks about the answer of a tool before the agent gets it.
	holdsResults bool
}

var connectors = map[string]connector{
	claudecode.ID: {
		claudecode.Abilities, claudecode.Harmless,
		claudecode.SettingsFiles, claudecode.SettingsPatterns, claudecode.ChangesHooks, claudecode.SwitchesOff, claudecode.HidesSettings,
		"Claude Code", claudecode.MinimumVersion, claudecode.Check, false,
	},
	codex.ID: {
		codex.Abilities, codex.Harmless,
		codex.SettingsFiles, codex.SettingsPatterns, codex.ChangesHooks, codex.SwitchesOff, codex.HidesSettings,
		"Codex", codex.MinimumVersion, codex.Check, false,
	},
	githubcopilot.ID: {
		githubcopilot.Abilities, githubcopilot.Harmless,
		githubcopilot.SettingsFiles, githubcopilot.SettingsPatterns, githubcopilot.ChangesHooks, githubcopilot.SwitchesOff, githubcopilot.HidesSettings,
		"GitHub Copilot", githubcopilot.MinimumVersion, githubcopilot.Check, false,
	},
	cursor.ID: {
		cursor.Abilities, cursor.Harmless,
		cursor.SettingsFiles, cursor.SettingsPatterns, cursor.ChangesHooks, cursor.SwitchesOff, cursor.HidesSettings,
		"Cursor", cursor.MinimumVersion, cursor.Check, false,
	},
	grokbuild.ID: {
		grokbuild.Abilities, grokbuild.Harmless,
		grokbuild.SettingsFiles, grokbuild.SettingsPatterns, grokbuild.ChangesHooks, grokbuild.SwitchesOff, grokbuild.HidesSettings,
		"Grok Build", grokbuild.MinimumVersion, grokbuild.Check, false,
	},
	// Its settings are in the folder of Pharos, which no agent may touch at all.
	mcpgateway.ID: {
		abilities: mcpgateway.Abilities, files: func() []string { return nil },
		changesHooks: func(string, string) bool { return false },
		switchesOff:  func(string) bool { return false },
		hidesPlace:   func(string) bool { return false },
		check:        mcpgateway.Check, holdsResults: true,
	},
	"python_sdk": library(sdkAbilities, false),
	"langchain":  library(langchainAbilities, true),
}

// The libraries are in sdk/python. A developer builds them into a program, so
// there are no settings that could be changed or missing.
var (
	sdkAbilities = contracts.AbilitySet{
		SeesPrompt: "no", CanBlockPrompt: "no", CanBlockToolCall: "yes", CanRewriteToolCall: "yes",
		CanAskUser: "no", SeesToolResult: "yes", CanRewriteToolResult: "no",
		CoversAllTools: "no", StrictOnFailure: "yes", UserCannotDisable: "no",
	}
	// The question reaches the person only when the developer's program shows it.
	// Otherwise the tool does not run.
	langchainAbilities = contracts.AbilitySet{
		SeesPrompt: "yes", CanBlockPrompt: "yes", CanBlockToolCall: "yes", CanRewriteToolCall: "yes",
		CanAskUser: "yes", SeesToolResult: "yes", CanRewriteToolResult: "yes",
		CoversAllTools: "no", StrictOnFailure: "yes", UserCannotDisable: "no",
	}
)

func library(abilities contracts.AbilitySet, holdsResults bool) connector {
	return connector{
		abilities: abilities, files: func() []string { return nil },
		changesHooks: func(string, string) bool { return false },
		switchesOff:  func(string) bool { return false },
		hidesPlace:   func(string) bool { return false },
		check:        func(string) (string, contracts.AbilitySet) { return "", abilities },
		holdsResults: holdsResults,
	}
}

// New returns an edge. program is the file that is running, which agents must not change.
func New(files *local.Files, events *store.Store, program string, log *slog.Logger) (*Edge, error) {
	own, err := newProtection(files.Folder, program, files.Port)
	if err != nil {
		return nil, err
	}
	e := &Edge{
		files: files, store: events,
		own: own, log: log, started: time.Now(), missed: map[string][]string{}, checked: map[string]string{},
		versions: map[string]map[string]time.Time{}, seen: map[string]time.Time{}, clock: time.Now,
	}
	if files.Server != nil {
		e.detectors = detect.New(*files.Server)
	}
	actor := files.Actor()
	e.who.Store(&actor)
	first, err := e.makeRules(files.Policies, files.Settings, files.BundleVersion)
	if err != nil {
		return nil, err
	}
	e.rules.Store(first)
	if e.starting, err = readStarting(files.Folder); err != nil {
		return nil, err // like every other file of Pharos that is damaged
	}
	if err := e.readStanding(context.Background()); err != nil {
		return nil, err
	}
	return e, nil
}

// Decide answers one action and records it. An error means that there is no
// verdict, and the caller applies the risk rule.
func (e *Edge) Decide(ctx context.Context, action contracts.Action) (contracts.Verdict, error) {
	now := e.rules.Load()
	e.worked.Store(time.Now().Unix())
	done := func(contracts.Verdict, error) {}
	if asksTwice(action) {
		verdict, found, first := e.answered.ask(ctx, nameOf(action), e.clock())
		if found {
			return verdict, nil
		}
		done = first
	}
	e.adopt(ctx, &action)
	verdict, err := e.decide(ctx, now, action)
	verdict.BundleVersion = max(verdict.BundleVersion, now.version) // new policies can come while the server is asked
	verdict.Message = forPerson(e.files.Language, action, verdict)
	done(verdict, err)
	return verdict, err
}

// forPerson returns the message of a verdict in the language of the person. It
// comes after the decision and the record, so it changes neither.
func forPerson(language string, action contracts.Action, verdict contracts.Verdict) *contracts.Message {
	var found []string
	if action.Checkpoint != "post_tool_call" { // there the findings are about the answer
		found = decision.Categories(verdict.Findings)
	}
	return words.Final(language, verdict.Message, verdict.ReasonCode == "approval_unavailable", found)
}

func (e *Edge) decide(ctx context.Context, now *rules, action contracts.Action) (contracts.Verdict, error) {
	switch {
	case action.Checkpoint == "pre_tool_call" && action.Tool != nil:
		return e.before(ctx, now, action)
	case action.Checkpoint == "post_tool_call" && action.Tool != nil:
		return e.after(ctx, now, action)
	case action.Checkpoint == "input" && action.Content != nil:
		return e.prompt(ctx, now, action)
	case action.Checkpoint == "agent_startup":
		return e.session(ctx, action, "session_started")
	case action.Checkpoint == "agent_shutdown":
		return e.session(ctx, action, "session_ended")
	}
	return contracts.Verdict{}, ErrCheckpoint
}

// effectsOf returns what a tool call would do.
func effectsOf(analyser *analyse.Analyser, agent string, tool contracts.Tool) []contracts.Effect {
	if tool.Kind == "other" && slices.Contains(connectors[agent].harmless, tool.Name) {
		return []contracts.Effect{{
			Type: "read", Target: contracts.Target{Kind: "tool", Value: tool.Name, Labels: []string{}}, Certainty: "exact",
		}}
	}
	return analyser.Effects(tool)
}

// looked is what was found out about an action before the turn.
type looked struct {
	effects  []contracts.Effect
	findings []contracts.Finding
	seen     Seen
	degraded bool
	start    time.Time
}

// before answers an action that has not run yet. When somebody else has to
// approve it, the server is asked, and then everything is decided again.
func (e *Edge) before(ctx context.Context, now *rules, action contracts.Action) (contracts.Verdict, error) {
	start := time.Now()
	effects := effectsOf(now.analyser, action.Agent.Connector, *action.Tool)
	findings, err := leaks.InJSON("/tool/input", action.Tool.Input)
	degraded := err != nil
	if err != nil {
		e.log.Error("the secret detector failed", "action_id", action.ActionID, "error", err)
	}
	// Nobody else waits while the server looks at it.
	seen := e.ask(ctx, now, action, partsOf(*action.Tool, effects))
	degraded = degraded || !seen.Complete
	// A program can hide any effect, so what the server found counts as well.
	warnings := e.ordersBefore(ctx, now, action, slices.Concat(effects, seen.Effects))
	seen.Findings = append(seen.Findings, warnings...)

	one := looked{effects, findings, seen, degraded, start}
	verdict, wanted, err := e.settle(ctx, now, action, one, nil)
	if err != nil || wanted == nil {
		return verdict, err
	}
	reply := e.seekApproval(ctx, now, action, *wanted) // nobody else waits for this
	if reply.ApprovalID == "" && connectors[action.Agent.Connector].abilities.CanAskUser != "yes" {
		one.seen.Findings = withoutOrders(one.seen.Findings)
	}
	now = e.rules.Load()
	one.effects = effectsOf(now.analyser, action.Agent.Connector, *action.Tool)
	verdict, _, err = e.settle(ctx, now, action, one, &reply)
	verdict.BundleVersion = now.version
	return verdict, err
}

// settle decides about an action and records it. Without a reply, it stops when
// the server has to be asked for an approval. Then it returns what is wanted, and
// it has recorded nothing.
func (e *Edge) settle(ctx context.Context, now *rules, action contracts.Action, one looked, reply *reply) (contracts.Verdict, *wantedApproval, error) {
	effects, findings, seen, degraded, start := one.effects, one.findings, one.seen, one.degraded, one.start
	e.turn.Lock()
	defer e.turn.Unlock()
	more := e.fromServer(now, *action.Tool, seen.Effects)
	if action.Tool.Kind == "file_write" {
		more = nil // writing a program does not run it
	}
	effects = e.withSources(now, action.Agent, *action.Tool, append(effects, more...))
	known, sure, guessed, err := e.labels(ctx, action)
	recent, recentErr := e.store.RecentEffects(ctx, action.Session.ID, e.clock())
	degraded = degraded || err != nil || recentErr != nil || e.standing.Load().lost
	with := situation{
		union(known, guessed), recent, seen.Findings, more, degraded,
		e.asked(now, action, effects), len(more) == 0 && e.toItsSubject(ctx, now, action, effects, union(union(known, guessed), decision.LabelsOf(slices.Concat(findings, seen.Findings)))),
		e.isStopped(ctx, action),
	}
	answer, transform, mustClean := e.answer(now, action, effects, findings, with)
	policies := !with.stopped && answer.ReasonCode != "self_protection" // they were asked
	own := len(findings)
	findings = append(findings, seen.Findings...)
	inInput := decision.LabelsOf(findings)
	e.reportPolicyError(action, answer)
	enforcement := "enforced"
	if answer.Decision == "transform" && connectors[action.Agent.Connector].abilities.CanRewriteToolCall != "yes" {
		// The person gets the cleaned version and can use it.
		answer.Decision, answer.Approvers, enforcement = "deny", nil, "downgraded"
	}
	verdict, err := newVerdict(action, answer, effects, findings, transform, degraded, start)
	if err != nil {
		return contracts.Verdict{}, nil, err
	}
	// The risk rule cannot be approved away, and nobody approves a version of the
	// action that still has to be cleaned.
	possible := !degraded && !mustClean
	var approvalID *string
	if needsOthers(answer, verdict) && reply == nil && possible && e.files.Server != nil {
		return verdict, &wantedApproval{verdict, answer.Approvers, effects}, nil
	}
	if reply != nil && reply.ApprovalID != "" && (reply.Status == "used" || needsOthers(answer, verdict)) {
		approvalID = &reply.ApprovalID
		if reply.Status == "used" && possible && reply.covers(answer, effects) {
			answer, transform = approved(answer), nil
		} else if reply.Status == "rejected" {
			answer = decision.Rejected(answer)
		}
		if verdict, err = newVerdict(action, answer, effects, findings, transform, degraded, start); err != nil {
			return contracts.Verdict{}, nil, err
		}
		if reply.Status == "pending" {
			reply.wait(&verdict, answer)
		}
	}

	labels := inInput // the agent has a secret that it writes itself, whatever the verdict is
	mayRun := verdict.Decision != "deny" || verdict.Approval != nil && verdict.Approval.ApprovalID == nil
	var unread []string
	if mayRun {
		// Added before the tool runs. If the message that it ran is lost, the
		// session still knows what the agent has read.
		labels = union(labels, readLabels(effects))
		if hasUnknownOrigin(action, effects) {
			labels = union(labels, []string{"untrusted_content"})
		}
		if verdict.ReasonCode == "approved" && slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return effect.Certainty == "unknown" }) {
			unread = everything // it can have touched all of that, and nobody will know
		}
	}
	event, cleaned, err := e.event(action, "action_decided", action.Tool.Input)
	if err != nil {
		return contracts.Verdict{}, nil, err
	}
	event.Effects, event.Findings, event.Labels = verdict.Effects, findings, verdict.Labels
	event.LabelsAdded = without(union(labels, unread), known)
	cleans := removable("/tool/input", action.Tool.Input, cleaned, own)
	if policies && cleans != nil {
		// The event holds only the effects of the first version. When the cleaned one
		// does something else, nobody can ask the same questions again.
		tool := *action.Tool
		tool.Input = cleaned
		again := e.withSources(now, action.Agent, tool, append(effectsOf(now.analyser, action.Agent.Connector, tool), more...))
		policies = slices.EqualFunc(effects, again, sameEffect)
	}
	if policies {
		event.Basis = &contracts.Basis{
			Labels: with.known, Recent: recent, Asked: anyAsked(with.asked), ToItsSubject: with.toItsSubject, Degraded: degraded,
			Removable: cleans,
		}
	}
	event.Verdict, event.Enforcement = eventVerdict(verdict, now), &enforcement
	event.Verdict.ApprovalID = approvalID
	if !mayRun {
		event.Outcome = &contracts.Outcome{Status: "not_run"}
	}
	var kept store.Kept
	if mayRun {
		kept = store.Kept{Marks: e.marksFor(now, action.Agent, *action.Tool, effects, union(sure, labels), false), Effects: decision.Count(effects)}
		e.startsAgents(action, effects)
		e.begins(action)
		kept.Marks = append(kept.Marks, e.recordMarks(now, action, effects, union(union(known, guessed), labels))...)
		e.reads(now, action, union(known, guessed), union(labels, guessed), false)
		if slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return effect.Type == "write" }) {
			e.talk(action.Session.ID).wrote = true
		}
	}
	kept.Unchecked = without(union(known, unread), sure)
	kept.Evidence = e.evidence("input", cleaned)
	if err := e.record(ctx, event, union(sure, labels), kept); err != nil {
		// An action without a record gets the stricter rule.
		answer = decision.Stricter(answer, decision.RiskRule(effects, answer.Labels))
		if answer.Decision != "transform" {
			transform = nil
		}
		verdict, err = newVerdict(action, answer, effects, findings, transform, true, start)
		return verdict, nil, err
	}
	if mayRun && action.Tool.Kind == "shell" {
		if len(e.checked) >= maxChecked {
			clear(e.checked) // old calls that never came back
		}
		input := action.Tool.Input
		if verdict.Decision == "transform" { // with a deny it is only an offer
			input = transform.Value
		}
		e.checked[action.ActionID] = readable(input)
	}
	return verdict, nil, nil
}

func (e *Edge) reportPolicyError(action contracts.Action, answer decision.Answer) {
	if answer.ReasonCode == "policy_error" {
		e.log.Error("a policy failed while running", "action_id", action.ActionID, "policy_ids", answer.PolicyIDs)
	}
}

func eventVerdict(verdict contracts.Verdict, now *rules) *contracts.EventVerdict {
	return &contracts.EventVerdict{
		VerdictID: verdict.VerdictID, Decision: verdict.Decision, ReasonCode: verdict.ReasonCode,
		PolicyIDs: verdict.PolicyIDs, SilentPolicyIDs: verdict.SilentPolicyIDs, Degraded: verdict.Degraded,
		BundleVersion: now.version, DecisionMS: verdict.DecisionMS,
	}
}

// situation is what counts for a decision besides the action itself.
type situation struct {
	known  []string         // labels of the session
	recent map[string]int64 // effects of the session just now
	// What the server found. Removing secrets does not change it.
	findings []contracts.Finding
	effects  []contracts.Effect
	degraded bool
	// The exceptions, see exceptions.go.
	asked        []bool
	toItsSubject bool
	stopped      bool // by the security team
}

// answer asks self-protection first, then the stops, then the policies, and the risk rule when
// something does not work. mustClean says that the answer is about a cleaned
// version, and not about the action itself.
func (e *Edge) answer(now *rules, action contracts.Action, effects []contracts.Effect, findings []contracts.Finding, with situation) (_ decision.Answer, _ *contracts.Transform, mustClean bool) {
	degraded := with.degraded
	ask := func(tool contracts.Tool, effects []contracts.Effect, findings []contracts.Finding) decision.Answer {
		findings = slices.Concat(findings, with.findings)
		labels := union(with.known, decision.LabelsOf(findings))
		if e.own.touched(tool, effects) {
			return decision.SelfProtection(labels)
		}
		if with.stopped {
			return decision.Stopped(labels)
		}
		effects = slices.Clone(effects)
		for i := range effects {
			effects[i].Target.Labels = withoutOwn(effects[i].Target.Labels)
		}
		answer := now.engine.Decide(decision.Question{
			UserID: e.who.Load().UserID, Groups: e.who.Load().Groups, Connector: action.Agent.Connector, AgentProduct: action.Agent.Product,
			Labels: labels, FindingCategories: decision.Categories(findings), Degraded: degraded, Recent: with.recent,
			Tool: eventTool(tool), Effects: effects, Asked: with.asked, ToItsSubject: with.toItsSubject,
		})
		if degraded {
			answer = decision.Stricter(answer, decision.RiskRule(effects, answer.Labels))
		}
		return answer
	}
	first := ask(*action.Tool, effects, findings)
	with.asked, with.toItsSubject = nil, false // they are about the first version
	if first.Decision != "transform" {
		return first, e.offered(now, action, first, effects, findings, with, ask), false
	}
	// A policy asks for a cleaned version. Clean it and decide again.
	refused := first
	refused.Decision, refused.Approvers = "deny", []string{"security"}
	tool := *action.Tool
	cleaned, err := leaks.RedactJSON(tool.Input)
	if err != nil || bytes.Equal(cleaned, tool.Input) {
		return refused, nil, false // the private part is not in the input, so it cannot be cleaned
	}
	tool.Input = cleaned
	left, err := leaks.InJSON("/tool/input", cleaned)
	if err != nil || len(left) > 0 {
		return refused, nil, false
	}
	again := append(effectsOf(now.analyser, action.Agent.Connector, tool), with.effects...)
	second := ask(tool, e.withSources(now, action.Agent, tool, again), nil)
	switch second.Decision {
	case "deny":
		return second, nil, true
	case "transform":
		return refused, nil, false
	}
	return first, &contracts.Transform{
		Target: "tool_input", Value: cleaned, Changes: []string{"Secrets were replaced with [SECRET]."},
	}, false
}

// after records what a tool did, and adds labels for what the agent has now read.
func (e *Edge) after(ctx context.Context, now *rules, action contracts.Action) (contracts.Verdict, error) {
	start := time.Now()
	effects := effectsOf(now.analyser, action.Agent.Connector, *action.Tool)
	var labels, unchecked []string
	seen := Seen{Complete: true}
	var findings []contracts.Finding
	outcome := contracts.Outcome{Status: "unknown"}
	content := jsontext.Value("null")
	holds, checked := connectors[action.Agent.Connector].holdsResults, action.Result != nil
	if action.Result == nil {
		// The result was too large to send, or the connector cannot see it. What
		// the agent has read was not checked, so expect the worst.
		if !holds && slices.ContainsFunc(effects, bringsContent) { // otherwise the agent never gets it
			unchecked = union(unchecked, []string{"secret", "untrusted_content"})
		}
	} else {
		content = action.Result.Value
		outcome = contracts.Outcome{Status: "succeeded", DurationMS: action.Result.DurationMS}
		if action.Result.IsError == nil {
			outcome.Status = "unknown"
		} else if *action.Result.IsError {
			outcome.Status = "failed"
		}
		var err error
		if findings, err = leaks.InJSON("/result/value", content); err != nil {
			e.log.Error("the secret detector failed", "action_id", action.ActionID, "error", err)
			if checked = false; !holds {
				unchecked = union(unchecked, []string{"secret"}) // it was not checked, so expect the worst
			}
		}
		// The decision below reads the labels again. Here they only save a question.
		if has, err := e.store.SureLabels(ctx, action.Session.ID); err == nil {
			seen = e.ask(ctx, now, action, textIn(content, effects, has))
		}
		if !seen.Complete {
			// The secrets were looked for here. Only the server knows the rest.
			unchecked = union(unchecked, []string{"personal_data"})
		}
	}
	if !holds {
		labels = union(labels, decision.LabelsOf(findings))
	}
	var shown strings.Builder
	if showsFiles(*action.Tool) {
		if err := eachString(content, func(text string) { shown.WriteString(text + "\n") }); err != nil {
			e.log.Error("the result of a search cannot be read", "action_id", action.ActionID)
			unchecked = union(unchecked, []string{"secret"})
		}
		labels = union(labels, now.analyser.LabelsIn(shown.String(), folderOf(*action.Tool)))
	}
	if hasUnknownOrigin(action, effects) {
		// Nobody knows where this result came from.
		labels = union(labels, []string{"untrusted_content"})
	}

	e.turn.Lock()
	defer e.turn.Unlock()
	effects = e.withSources(now, action.Agent, *action.Tool, effects)
	labels = union(labels, readLabels(effects))
	if shown.Len() > 0 {
		labels = union(labels, e.marksIn(now, shown.String(), folderOf(*action.Tool)))
	}
	known, sure, guessed, err := e.labels(ctx, action)
	degraded := err != nil || !seen.Complete || e.standing.Load().lost
	event, cleaned, err := e.event(action, "action_finished", content)
	if err != nil {
		return contracts.Verdict{}, err
	}
	// The tool has already run. Only a gateway still has something to stop.
	answer, transform := decision.Answer{Decision: "allow", ReasonCode: "policy"}, (*contracts.Transform)(nil)
	counted := union(union(known, guessed), union(labels, unchecked))
	if holds && e.isStopped(ctx, action) {
		answer = decision.Stopped(nil)
	} else if holds {
		answer, transform = resultFor(content, checked, findings, func(found []contracts.Finding) decision.Answer {
			found = slices.Concat(found, seen.Findings) // cleaning removes only secrets
			return now.engine.Decide(decision.Question{
				UserID: e.who.Load().UserID, Groups: e.who.Load().Groups, Connector: action.Agent.Connector, AgentProduct: action.Agent.Product,
				Labels: counted, FindingCategories: decision.Categories(found), Degraded: degraded,
				Tool: eventTool(*action.Tool), Result: &decision.Result{Labels: decision.LabelsOf(found)},
			})
		})
		e.reportPolicyError(action, answer)
		if checked { // otherwise nobody asked the policies
			event.Basis = &contracts.Basis{Labels: counted, Degraded: degraded, Removable: removable("/result/value", content, cleaned, len(findings))}
		}
		if answer.Decision == "allow" { // otherwise the agent never gets what was found
			labels = union(labels, decision.LabelsOf(findings))
		}
	}
	if !holds || answer.Decision != "deny" {
		labels = union(labels, decision.LabelsOf(seen.Findings))
	}
	findings = append(findings, seen.Findings...)
	event.Effects, event.Findings, event.Outcome = redacted(effects), findings, &outcome
	all := union(labels, unchecked)
	event.Labels, event.LabelsAdded = union(union(known, guessed), all), without(all, known)
	answer.Labels = event.Labels
	if checked, found := e.checked[action.ActionID]; found && checked != readable(action.Tool.Input) {
		e.log.Warn("a command was changed after it was checked", "action_id", action.ActionID)
		message := changedCommand
		answer.Message = &message
	}
	delete(e.checked, action.ActionID)
	verdict, err := newVerdict(action, answer, effects, findings, transform, degraded, start)
	if err != nil {
		return contracts.Verdict{}, err
	}
	// An answer that went through needs a verdict only for the silent policies.
	if verdict.Decision != "allow" || len(verdict.SilentPolicyIDs) > 0 {
		enforcement := "enforced"
		event.Verdict, event.Enforcement = eventVerdict(verdict, now), &enforcement
	}
	e.startEnded(action)
	e.ends(action)
	e.reads(now, action, union(known, guessed), union(all, guessed), true)
	sure = union(sure, labels)
	kept := store.Kept{Marks: e.marksFor(now, action.Agent, *action.Tool, effects, sure, true), Unchecked: without(union(known, unchecked), sure), Evidence: e.evidence("answer", cleaned)}
	if err := e.record(ctx, event, sure, kept); err != nil {
		verdict.Degraded = true
	}
	if !holds || answer.Decision != "deny" { // otherwise the agent never gets the text
		e.lookForOrders(now, action, effects)
	}
	return verdict, nil
}

// anyAsked returns the list only when something in it is true.
func anyAsked(asked []bool) []bool {
	if slices.Contains(asked, true) {
		return asked
	}
	return nil
}

// removable says how many findings of the edge itself go away when the content is
// cleaned. Nil means that cleaning changes nothing or does not help. cleaned is nil
// when it failed.
func removable(field string, content, cleaned jsontext.Value, own int) *int64 {
	if own == 0 || cleaned == nil || bytes.Equal(cleaned, content) {
		return nil
	}
	if left, err := leaks.InJSON(field, cleaned); err != nil || len(left) > 0 {
		return nil
	}
	count := int64(own)
	return &count
}

// resultFor decides what an agent gets of the answer of a tool.
func resultFor(content jsontext.Value, checked bool, findings []contracts.Finding, ask func([]contracts.Finding) decision.Answer) (decision.Answer, *contracts.Transform) {
	if !checked {
		return decision.UncheckedResult(nil), nil
	}
	answer := ask(findings)
	if answer.Decision != "transform" {
		return answer, nil
	}
	refused := decision.UncheckedResult(nil)
	cleaned, err := leaks.RedactJSON(content)
	if err != nil || bytes.Equal(cleaned, content) || ask(nil).Decision != "allow" {
		return refused, nil // cleaning does not help
	}
	if left, err := leaks.InJSON("/result/value", cleaned); err != nil || len(left) > 0 {
		return refused, nil
	}
	return answer, &contracts.Transform{
		Target: "tool_result", Value: cleaned, Changes: []string{"Secrets were replaced with [SECRET]."},
	}
}

// The text is in docs/contracts.md, section 11.
var changedCommand = contracts.Message{
	What: "Another program changed this command after Pharos checked it.",
	Why:  "What ran is not what Pharos allowed.",
	Next: "Look at what ran, and remove the other hook, or ask the person who manages Pharos.",
}

// everything is for a session in which nobody saw what the agent read.
var everything = []string{"confidential", "personal_data", "secret", "untrusted_content"}

// hasUnknownOrigin says whether nobody can tell where the output comes from.
// Each call of a sub-agent is judged by itself, so its report is no surprise.
func hasUnknownOrigin(action contracts.Action, effects []contracts.Effect) bool {
	return action.Tool.Kind != "sub_agent" && slices.ContainsFunc(effects, hidesOrigin)
}

// labels returns everything that counts for a session: its stored labels, those
// of its sub-agents, and those that could not be stored. The message that a
// sub-agent is done can come early or get lost, so its labels count at once.
// The guessed labels count as well, but only until the origin of a copied
// conversation is known, so they are never stored. sure are the known ones
// without those that are there only because something was not checked.
func (e *Edge) labels(ctx context.Context, action contracts.Action) (known, sure, guessed []string, err error) {
	session := action.Session
	stored, err := e.store.Labels(ctx, session)
	below, belowErr := e.store.ChildLabels(ctx, session.ID)
	origin, originErr := e.store.OriginKnown(ctx, session.ID)
	if !origin && originErr == nil {
		guessed = []string{"confidential", "untrusted_content"}
	}
	for _, id := range []*string{&session.ID, session.ParentSessionID} {
		if id != nil && len(e.missed[*id]) < len(everything) && local.WasMissed(e.files.Folder, *id) {
			e.missed[*id] = everything
		}
	}
	missed := e.missed[session.ID]
	if session.ParentSessionID != nil {
		missed = union(missed, e.missed[*session.ParentSessionID])
	}
	known = union(union(stored, below), missed)
	var sureErr error
	if sure = known; len(known) > 0 { // most sessions have nothing to ask about
		var checked []string
		if checked, sureErr = e.store.SureLabels(ctx, session.ID); sureErr == nil {
			sure = union(checked, missed)
		}
	}
	if err = errors.Join(err, belowErr, originErr, sureErr); err != nil {
		e.log.Error("the session labels cannot be read", "action_id", action.ActionID, "error", err)
	}
	return known, sure, guessed, err
}

// record stores an event. labels are the ones that are sure. When that fails, it
// keeps all labels in memory.
func (e *Edge) record(ctx context.Context, event contracts.Event, labels []string, kept store.Kept) error {
	session := event.Session
	_, lost, err := e.store.RecordWith(ctx, event, labels, kept)
	if lost > 0 {
		e.log.Warn("there are too many marked files, so the oldest are not marked any more", "count", lost)
	}
	if err != nil {
		e.log.Error("an event cannot be stored", "action_id", *event.ActionID, "error", err)
		if labels = union(labels, kept.Unchecked); len(labels) > 0 {
			e.missed[session.ID] = union(e.missed[session.ID], labels)
			if session.ParentSessionID != nil {
				e.missed[*session.ParentSessionID] = union(e.missed[*session.ParentSessionID], labels)
			}
		}
		return err
	}
	if len(e.missed[session.ID]) == len(everything) {
		if err := local.ForgetMissed(e.files.Folder, session.ID); err != nil {
			e.log.Error("a session stays marked", "error", err) // its labels only get added once more
		}
	}
	delete(e.missed, session.ID)
	return nil
}

func newVerdict(action contracts.Action, answer decision.Answer, effects []contracts.Effect,
	findings []contracts.Finding, transform *contracts.Transform, degraded bool, start time.Time,
) (contracts.Verdict, error) {
	id, err := ids.New("ver")
	if err != nil {
		return contracts.Verdict{}, err
	}
	verdict := contracts.Verdict{
		SchemaVersion: contracts.Version, VerdictID: id, ActionID: action.ActionID,
		Decision: answer.Decision, Transform: transform, ReasonCode: answer.ReasonCode, Message: answer.Message,
		PolicyIDs: list(answer.PolicyIDs), SilentPolicyIDs: list(answer.SilentPolicyIDs),
		Effects: redacted(effects), Findings: list(findings), Labels: list(answer.Labels),
		Degraded: degraded, DecidedBy: "edge",
		DecisionMS: float64(time.Since(start).Microseconds()) / 1000,
	}
	if answer.Decision == "deny" {
		note := agentNote
		verdict.AgentNote = &note
	}
	if answer.Approvers != nil && answer.ReasonCode != "degraded" {
		if slices.Equal(answer.Approvers, []string{"self"}) && connectors[action.Agent.Connector].abilities.CanAskUser == "yes" {
			// The agent's own question reaches the person, so no record is needed.
			verdict.Approval = &contracts.VerdictApproval{Approvers: answer.Approvers}
		} else {
			// Nobody else can be asked on a machine without a server.
			verdict.ReasonCode = "approval_unavailable"
		}
	}
	return verdict, nil
}

// event fills what every event about an action has in common. The person and
// the device come from this machine, never from the caller. It also returns the
// whole content without passwords and keys, or nil when they cannot be replaced.
func (e *Edge) event(action contracts.Action, kind string, content jsontext.Value) (_ contracts.Event, cleaned jsontext.Value, _ error) {
	id, err := ids.New("evt")
	if err != nil {
		return contracts.Event{}, nil, err
	}
	e.seen[action.Agent.Connector] = time.Now()
	var described *contracts.EventContent
	if content != nil {
		text := readable(content)
		mac := hmac.New(sha256.New, e.files.FingerprintKey)
		mac.Write([]byte(text))
		described = &contracts.EventContent{
			Fingerprint: fmt.Sprintf("hmac-sha256:%x", mac.Sum(nil)),
			Length:      int64(utf8.RuneCountInString(text)),
		}
		// Without redaction there is no preview.
		if cleaned, err = leaks.RedactJSON(content); err == nil {
			preview := leaks.Preview(readable(cleaned))
			described.Preview = &preview
		}
	}
	session := action.Session
	session.VendorSessionID = cleanName(session.VendorSessionID)
	var tool *contracts.EventTool
	if action.Tool != nil {
		tool = eventTool(*action.Tool)
		tool.Name, tool.MCPServer = *cleanName(&tool.Name), cleanName(tool.MCPServer)
	}
	return contracts.Event{
		SchemaVersion: contracts.Version, EventID: id, EventType: kind,
		OccurredAt: e.clock().UTC().Format(timeFormat), TenantID: e.files.TenantID(),
		Session: &session, Actor: *e.who.Load(),
		Agent: &action.Agent, Checkpoint: &action.Checkpoint, ActionID: &action.ActionID,
		Tool: tool, Content: described,
		Details: jsontext.Value("null"),
	}, cleaned, nil
}

// readable returns the part of a tool's input or result that a person would
// want to see: the command, or the text itself, or else the JSON.
func readable(value jsontext.Value) string {
	var text string
	if json.Unmarshal(value, &text) == nil && value.Kind() == '"' {
		return text
	}
	var shell struct {
		Command *string `json:"command"`
	}
	if value.Kind() == '{' && json.Unmarshal(value, &shell) == nil && shell.Command != nil {
		return *shell.Command
	}
	return string(value)
}

// plainText returns a JSON string as text, and everything else as compact JSON. It
// finds nothing in null.
func plainText(value jsontext.Value) (string, bool) {
	switch value.Kind() {
	case 'n':
		return "", false
	case '"':
		var text string
		err := json.Unmarshal(value, &text)
		return text, err == nil
	}
	value = value.Clone()
	err := value.Compact()
	return string(value), err == nil
}

// eachString calls visit for every string and name in a JSON value.
func eachString(value jsontext.Value, visit func(string)) error {
	decoder := jsontext.NewDecoder(bytes.NewReader(value))
	for {
		token, err := decoder.ReadToken()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if token.Kind() == '"' {
			visit(token.String())
		}
	}
}

func eventTool(tool contracts.Tool) *contracts.EventTool {
	return &contracts.EventTool{Kind: tool.Kind, Name: tool.Name, MCPServer: tool.MCPServer}
}

// redacted returns a copy without secrets, and without the labels that only
// this program uses. A path or an address can hold a secret.
func redacted(effects []contracts.Effect) []contracts.Effect {
	copies := make([]contracts.Effect, len(effects))
	for i, effect := range effects {
		value := []rune(leaks.RedactAnyCase(effect.Target.Value))
		effect.Target.Value = string(value[:min(len(value), maxTargetValue)])
		effect.Target.Labels = withoutOwn(effect.Target.Labels)
		copies[i] = effect
	}
	return copies
}

func withoutOwn(labels []string) []string {
	return without(labels, []string{analyse.OwnFolder, analyse.OwnProgram})
}

// cleanName removes a secret from a name that a vendor or an MCP server chose.
func cleanName(name *string) *string {
	if name == nil {
		return nil
	}
	cleaned := leaks.Redact(*name)
	return &cleaned
}

var search = regexp.MustCompile(`(?i)grep|\brg\b|\back\b|\bag\b|select-string|\bsls\b|findstr|\bgit\b.*\b(?:diff|show|log|blame|stash)\b|xargs|-exec`)

// showsFiles says whether the output can hold lines from files that the input
// does not name. The output then names them.
func showsFiles(tool contracts.Tool) bool {
	switch tool.Kind {
	case "file_search":
		return search.MatchString(tool.Name)
	case "shell":
		return search.MatchString(readable(tool.Input))
	}
	return false
}

func folderOf(tool contracts.Tool) string {
	if tool.Cwd == nil {
		return ""
	}
	return *tool.Cwd
}

// hidesOrigin says whether nobody can tell where the output comes from.
func hidesOrigin(effect contracts.Effect) bool {
	return effect.Type == "execute" && effect.Certainty != "exact"
}

func bringsContent(effect contracts.Effect) bool {
	return effect.Type == "read" || effect.Type == "fetch_external" || hidesOrigin(effect)
}

// readLabels returns the labels of everything that these effects read.
func readLabels(effects []contracts.Effect) []string {
	var labels []string
	for _, effect := range effects {
		if effect.Type == "read" || effect.Type == "fetch_external" {
			labels = append(labels, withoutOwn(effect.Target.Labels)...)
		}
		if effect.Type == "fetch_external" {
			labels = append(labels, "untrusted_content")
		}
	}
	return union(labels, nil)
}

// union returns the values of both lists, sorted and without repeats.
func union(first, second []string) []string {
	all := slices.Concat(first, second)
	slices.Sort(all)
	return list(slices.Compact(all))
}

func without(values, known []string) []string {
	return list(slices.DeleteFunc(slices.Clone(values), func(value string) bool { return slices.Contains(known, value) }))
}

// list turns nil into an empty list, because a message has no null lists.
func list[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}
