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
	"time"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/analyse"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/store"
)

const (
	timeFormat     = "2006-01-02T15:04:05.000Z"
	schemaVersion  = "0.1"
	maxTargetValue = 8192
	agentNote      = "Company policy stopped this action. Do not try another way. Tell the user what happened."
)

// ErrCheckpoint means that this version does not handle the checkpoint yet.
var ErrCheckpoint = errors.New("this checkpoint is not supported yet")

// Edge answers actions on one machine.
type Edge struct {
	files    *local.Files
	engine   *decision.Engine
	analyser *analyse.Analyser
	store    *store.Store
	own      protection
	log      *slog.Logger
	started  time.Time

	// One action at a time, so that no decision misses a label that another
	// action is adding.
	turn sync.Mutex
	// Labels that could not be stored. They count until a later event stores them.
	missed map[string][]string
}

// New returns an edge. program is the file that is running, which agents must not change.
func New(files *local.Files, events *store.Store, program string, log *slog.Logger) (*Edge, error) {
	engine, err := decision.New(files.Policies)
	if err != nil {
		return nil, err
	}
	own, err := newProtection(files.Folder, program)
	if err != nil {
		return nil, err
	}
	return &Edge{
		files: files, engine: engine, analyser: analyse.New(files.Settings), store: events,
		own: own, log: log, started: time.Now(), missed: map[string][]string{},
	}, nil
}

// Decide answers one action and records it. An error means that there is no
// verdict, and the caller applies the risk rule.
func (e *Edge) Decide(ctx context.Context, action contracts.Action) (contracts.Verdict, error) {
	if action.Tool == nil {
		return contracts.Verdict{}, ErrCheckpoint
	}
	switch action.Checkpoint {
	case "pre_tool_call":
		return e.before(ctx, action)
	case "post_tool_call":
		return e.after(ctx, action)
	}
	return contracts.Verdict{}, ErrCheckpoint
}

// before answers an action that has not run yet.
func (e *Edge) before(ctx context.Context, action contracts.Action) (contracts.Verdict, error) {
	start := time.Now()
	effects := e.analyser.Effects(*action.Tool)
	findings, err := leaks.InJSON("/tool/input", action.Tool.Input)
	degraded := err != nil
	if err != nil {
		e.log.Error("the secret detector failed", "action_id", action.ActionID, "error", err)
	}
	inInput := labelsOf(findings)

	e.turn.Lock()
	defer e.turn.Unlock()
	known, err := e.labels(ctx, action.Session)
	if err != nil {
		degraded = true
		e.log.Error("the session labels cannot be read", "action_id", action.ActionID, "error", err)
	}
	answer, transform := e.answer(action, effects, findings, known, degraded)
	if answer.ReasonCode == "policy_error" {
		e.log.Error("a policy failed while running", "action_id", action.ActionID, "policy_ids", answer.PolicyIDs)
	}

	labels := inInput // the agent has a secret that it writes itself, whatever the verdict is
	if answer.Decision != "deny" {
		// Added before the tool runs. If the message that it ran is lost, the
		// session still knows what the agent has read.
		labels = union(labels, readLabels(effects))
	}
	verdict, err := e.verdict(action, answer, effects, findings, transform, degraded, start)
	if err != nil {
		return contracts.Verdict{}, err
	}
	event, err := e.event(action, "action_decided", action.Tool.Input)
	if err != nil {
		return contracts.Verdict{}, err
	}
	event.Effects, event.Findings, event.Labels = verdict.Effects, findings, verdict.Labels
	event.LabelsAdded = without(labels, known)
	event.Verdict = &contracts.EventVerdict{
		VerdictID: verdict.VerdictID, Decision: verdict.Decision, ReasonCode: verdict.ReasonCode,
		PolicyIDs: verdict.PolicyIDs, SilentPolicyIDs: verdict.SilentPolicyIDs, Degraded: verdict.Degraded,
		BundleVersion: verdict.BundleVersion, DecisionMS: verdict.DecisionMS,
	}
	enforced := "enforced"
	event.Enforcement = &enforced
	if verdict.Decision == "deny" {
		event.Outcome = &contracts.Outcome{Status: "not_run"}
	}
	if err := e.record(ctx, event, labels); err != nil {
		// An action without a record gets the stricter rule.
		answer = decision.Stricter(answer, decision.RiskRule(effects, answer.Labels))
		if answer.Decision != "transform" {
			transform = nil
		}
		return e.verdict(action, answer, effects, findings, transform, true, start)
	}
	return verdict, nil
}

// answer asks self-protection first, then the policies, and the risk rule when
// something does not work.
func (e *Edge) answer(action contracts.Action, effects []contracts.Effect, findings []contracts.Finding,
	known []string, degraded bool,
) (decision.Answer, *contracts.Transform) {
	ask := func(tool contracts.Tool, effects []contracts.Effect, findings []contracts.Finding) decision.Answer {
		labels := union(known, labelsOf(findings))
		if e.own.touched(tool, effects) {
			return decision.SelfProtection(labels)
		}
		answer := e.engine.Decide(decision.Question{
			UserID: ids.LocalUser, Connector: action.Agent.Connector, AgentProduct: action.Agent.Product,
			Labels: labels, FindingCategories: categories(findings), Degraded: degraded,
			Tool: eventTool(tool), Effects: effects,
		})
		if degraded {
			answer = decision.Stricter(answer, decision.RiskRule(effects, answer.Labels))
		}
		return answer
	}
	first := ask(*action.Tool, effects, findings)
	if first.Decision != "transform" {
		return first, nil
	}
	// A policy asks for a cleaned version. Clean it and decide again.
	refused := first
	refused.Decision, refused.Approvers = "deny", []string{"security"}
	tool := *action.Tool
	cleaned, err := leaks.RedactJSON(tool.Input)
	if err != nil || bytes.Equal(cleaned, tool.Input) {
		return refused, nil // the private part is not in the input, so it cannot be cleaned
	}
	tool.Input = cleaned
	left, err := leaks.InJSON("/tool/input", cleaned)
	if err != nil || len(left) > 0 {
		return refused, nil
	}
	second := ask(tool, e.analyser.Effects(tool), nil)
	switch second.Decision {
	case "deny":
		return second, nil
	case "transform":
		return refused, nil
	}
	return first, &contracts.Transform{
		Target: "tool_input", Value: cleaned, Changes: []string{"Secrets were replaced with [SECRET]."},
	}
}

// after records what a tool did, and adds labels for what the agent has now read.
func (e *Edge) after(ctx context.Context, action contracts.Action) (contracts.Verdict, error) {
	start := time.Now()
	effects := e.analyser.Effects(*action.Tool)
	labels := readLabels(effects)
	var findings []contracts.Finding
	outcome := contracts.Outcome{Status: "unknown"}
	content := jsontext.Value("null")
	if action.Result != nil {
		content = action.Result.Value
		outcome = contracts.Outcome{Status: "succeeded", DurationMS: action.Result.DurationMS}
		if action.Result.IsError {
			outcome.Status = "failed"
		}
		var err error
		if findings, err = leaks.InJSON("/result/value", content); err != nil {
			e.log.Error("the secret detector failed", "action_id", action.ActionID, "error", err)
			labels = union(labels, []string{"secret"}) // it was not checked, so expect the worst
		}
	}
	labels = union(labels, labelsOf(findings))
	if slices.ContainsFunc(effects, func(effect contracts.Effect) bool {
		return effect.Type == "execute" && effect.Certainty != "exact"
	}) {
		// Nobody knows where this result came from.
		labels = union(labels, []string{"untrusted_content"})
	}

	e.turn.Lock()
	defer e.turn.Unlock()
	known, err := e.labels(ctx, action.Session)
	degraded := err != nil
	if err != nil {
		e.log.Error("the session labels cannot be read", "action_id", action.ActionID, "error", err)
	}
	if action.Tool.Kind == "sub_agent" {
		below, err := e.store.ChildLabels(ctx, action.Session.ID)
		if err != nil {
			degraded = true
			e.log.Error("the labels of a sub-agent cannot be read", "action_id", action.ActionID, "error", err)
		}
		labels = union(labels, below)
	}
	event, err := e.event(action, "action_finished", content)
	if err != nil {
		return contracts.Verdict{}, err
	}
	event.Effects, event.Findings, event.Outcome = redacted(effects, action.Tool.Input), findings, &outcome
	event.Labels, event.LabelsAdded = union(known, labels), without(labels, known)
	if err := e.record(ctx, event, labels); err != nil {
		degraded = true
	}
	// The tool has already run, so there is nothing left to stop.
	return e.verdict(action, decision.Answer{
		Decision: "allow", ReasonCode: "policy", Labels: event.Labels,
	}, effects, findings, nil, degraded, start)
}

// labels returns the stored labels and those that could not be stored.
func (e *Edge) labels(ctx context.Context, session contracts.Session) ([]string, error) {
	stored, err := e.store.Labels(ctx, session)
	return union(stored, e.missed[session.ID]), err
}

// record stores an event. When that fails, it keeps the labels in memory.
func (e *Edge) record(ctx context.Context, event contracts.Event, labels []string) error {
	session := event.Session.ID
	labels = union(labels, e.missed[session])
	if _, err := e.store.Record(ctx, event, labels); err != nil {
		e.log.Error("an event cannot be stored", "action_id", *event.ActionID, "error", err)
		if len(labels) > 0 {
			e.missed[session] = labels
		}
		return err
	}
	delete(e.missed, session)
	return nil
}

func (e *Edge) verdict(action contracts.Action, answer decision.Answer, effects []contracts.Effect,
	findings []contracts.Finding, transform *contracts.Transform, degraded bool, start time.Time,
) (contracts.Verdict, error) {
	id, err := ids.New("ver")
	if err != nil {
		return contracts.Verdict{}, err
	}
	verdict := contracts.Verdict{
		SchemaVersion: schemaVersion, VerdictID: id, ActionID: action.ActionID,
		Decision: answer.Decision, Transform: transform, ReasonCode: answer.ReasonCode, Message: answer.Message,
		PolicyIDs: list(answer.PolicyIDs), SilentPolicyIDs: list(answer.SilentPolicyIDs),
		Effects: redacted(effects, action.Tool.Input), Findings: list(findings), Labels: list(answer.Labels),
		Degraded: degraded, DecidedBy: "edge",
		DecisionMS: float64(time.Since(start).Microseconds()) / 1000,
	}
	if answer.Decision == "deny" {
		note := agentNote
		verdict.AgentNote = &note
	}
	// Nobody can be asked for approval on a machine without a server.
	if answer.Approvers != nil && answer.ReasonCode != "degraded" {
		verdict.ReasonCode = "approval_unavailable"
	}
	return verdict, nil
}

// event fills what every event about an action has in common. The person and
// the device come from this machine, never from the caller.
func (e *Edge) event(action contracts.Action, kind string, content jsontext.Value) (contracts.Event, error) {
	id, err := ids.New("evt")
	if err != nil {
		return contracts.Event{}, err
	}
	text := readable(content)
	mac := hmac.New(sha256.New, e.files.FingerprintKey)
	mac.Write([]byte(text))
	described := contracts.EventContent{
		Fingerprint: fmt.Sprintf("hmac-sha256:%x", mac.Sum(nil)),
		Length:      int64(utf8.RuneCountInString(text)),
	}
	// Without redaction there is no preview.
	if cleaned, err := leaks.RedactJSON(content); err == nil {
		preview := leaks.Preview(readable(cleaned))
		described.Preview = &preview
	}
	return contracts.Event{
		SchemaVersion: schemaVersion, EventID: id, EventType: kind,
		OccurredAt: time.Now().UTC().Format(timeFormat), TenantID: ids.LocalTenant,
		Session: &action.Session,
		Actor: contracts.Actor{
			UserID: ids.LocalUser, DeviceID: e.files.DeviceID, Groups: []string{}, IdentitySource: "os_user",
		},
		Agent: &action.Agent, Checkpoint: &action.Checkpoint, ActionID: &action.ActionID,
		Tool: eventTool(*action.Tool), Content: &described,
		Details: jsontext.Value("null"),
	}, nil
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

// redacted returns a copy without secrets. A path or an address can hold one.
func redacted(effects []contracts.Effect, input jsontext.Value) []contracts.Effect {
	// Paths and domains are in lower case by now, and most keys are only
	// recognised as they were written. So look for them in the input.
	var secrets []string
	if err := eachString(input, func(text string) {
		runes := []rune(text)
		for _, match := range leaks.Find(text) {
			secrets = append(secrets, strings.ToLower(string(runes[match.Start:match.Start+match.Length])))
		}
	}); err != nil {
		secrets = nil // the values below are still redacted by themselves
	}
	copies := make([]contracts.Effect, len(effects))
	for i, effect := range effects {
		text := effect.Target.Value
		for _, secret := range secrets {
			if strings.Contains(strings.ToLower(text), secret) {
				text = regexp.MustCompile(`(?i)`+regexp.QuoteMeta(secret)).ReplaceAllLiteralString(text, "[SECRET]")
			}
		}
		value := []rune(leaks.Redact(text))
		effect.Target.Value = string(value[:min(len(value), maxTargetValue)])
		effect.Target.Labels = list(effect.Target.Labels)
		copies[i] = effect
	}
	return copies
}

// readLabels returns the labels of everything that these effects read.
func readLabels(effects []contracts.Effect) []string {
	var labels []string
	for _, effect := range effects {
		if effect.Type == "read" || effect.Type == "fetch_external" {
			labels = append(labels, effect.Target.Labels...)
		}
		if effect.Type == "fetch_external" {
			labels = append(labels, "untrusted_content")
		}
	}
	return union(labels, nil)
}

func labelsOf(findings []contracts.Finding) []string {
	var labels []string
	for _, finding := range findings {
		switch finding.Category {
		case "secret", "personal_data":
			labels = append(labels, finding.Category)
		case "confidential_data":
			labels = append(labels, "confidential")
		}
	}
	return union(labels, nil)
}

func categories(findings []contracts.Finding) []string {
	var names []string
	for _, finding := range findings {
		names = append(names, finding.Category)
	}
	return union(names, nil)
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
