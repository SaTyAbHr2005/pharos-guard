package cloud

import (
	"bytes"
	"encoding/json/jsontext"
	"fmt"
	"maps"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/words"
)

const (
	maxEvents = 50 // of one request
	maxTarget = 8192
)

// outcome is what was decided about a request.
type outcome struct {
	units   []*unit // those that are new
	stopped *unit   // the first one that may not go through
	added   []string
	recent  []counted
	passed  []passage
	calls   []openCall
	before  state
	replies map[*unit]*reply
}

// settle decides about every unit with what the session has touched. It has no side
// effect besides the units, so it can run again. wants are the calls that somebody has
// to approve first. It is empty when the replies are complete, and when an approval
// would not help.
func (a *asking) settle(st state, replies map[*unit]*reply) (*outcome, []*unit) {
	done := &outcome{before: st, passed: st.passed, calls: st.calls, replies: replies}
	from := a.from
	if a.frame.Kind == "prompt" {
		// Another request of this session can have let more through by now.
		from = max(from, passedParts(a.chain, st.passed))
		done.passed = addPassed(st.passed, a.chain)
	}
	if a.frame.Kind == "step" {
		done.passed = a.known
	}
	stopped := isStopped(st.stops, a.session, a.who.UserID, a.agent())
	if stopped && a.again {
		from = 0
	}
	recent, now := st.recent, a.clock()
	var wants []*unit
	var reached []string // labels of what the model has already, whatever the answer is
	hopeless := false
	for _, one := range a.units {
		if one.index < from {
			continue
		}
		done.units = append(done.units, one)
		known := union(st.labels, done.added)
		var labels []string
		switch one.kind {
		case ran:
			labels = readLabels(one.effects)
			if hasUnknownOrigin(*one.tool, one.effects) {
				labels = union(labels, []string{"untrusted_content"})
			}
		case message:
			labels = a.message(one, st, known, stopped)
		case result:
			labels = a.result(one, st, known, stopped)
		case call:
			reply := replies[one]
			var wanted bool
			labels, wanted = a.call(one, st, known, lately(recent, now), stopped, reply)
			if wanted && reply == nil {
				wants = append(wants, one)
			} else if one.verdict.Decision == "deny" {
				hopeless = true
			}
			if one.verdict.Decision != "deny" {
				recent = addRecent(recent, decision.Count(one.all), now)
			}
		}
		if a.reached(one) {
			one.adds = labels
			done.added, reached = union(done.added, labels), union(reached, labels)
		}
		if one.kind != ran && one.verdict.Decision == "deny" {
			if done.stopped == nil {
				done.stopped = one
			}
			if one.kind != call {
				hopeless = true // nothing runs, so nobody has to approve a call
			}
			continue // the agent never gets it, so it changes nothing for the rest
		}
		one.adds = labels
		done.added = union(done.added, labels)
	}
	if len(wants) > 0 && (hopeless || a.tooMany || len(wants) > maxWanted) {
		// Then none of them runs, so nobody is asked. That is like at the edge when its
		// server is away: an empty reply for each.
		filled := map[*unit]*reply{}
		maps.Copy(filled, replies)
		for _, one := range wants {
			filled[one] = &reply{}
		}
		return a.settle(st, filled)
	}
	if (st.unwritable || a.tooMany) && done.stopped == nil {
		if at := slices.IndexFunc(done.units, func(one *unit) bool { return one.kind != ran }); at >= 0 {
			done.stopped = done.units[at]
			a.record(done.stopped, decision.PromptRiskRule(false, nil), true)
			done.stopped.event.Basis = nil // no policy decided this
		}
	}
	if done.stopped != nil {
		done.added, done.passed, recent = reached, st.passed, st.recent
	} else if a.frame.Kind == "step" {
		done.calls = a.openCalls(done.units, st.calls)
	}
	done.recent = recent
	a.finish(done, st)
	return done, wants
}

// reached says whether the model had this before Pharos was asked. A no comes too late for
// it, so its labels stay with the session.
func (a *asking) reached(one *unit) bool {
	return a.frame.Kind == "step" && (one.kind == message || one.kind == result)
}

// openCalls takes away the calls that have their answer now, and adds the new one.
func (a *asking) openCalls(units []*unit, before []openCall) []openCall {
	calls := slices.Clone(before)
	for _, one := range units {
		switch one.kind {
		case result:
			calls = slices.DeleteFunc(calls, func(other openCall) bool { return other.action == one.action })
		case call:
			calls = append(calls, openCall{toolOf(one), one.action})
		}
	}
	return calls[max(0, len(calls)-maxCallsOpen):]
}

// finish puts into the events what only the whole request decides.
func (a *asking) finish(done *outcome, st state) {
	known := st.labels
	for _, one := range done.units {
		if one.kind == ran || one.event.EventID == "" {
			known = union(known, one.adds)
			continue
		}
		if done.stopped != nil && !a.reached(one) {
			// Nothing of a request goes through when one part does not. So it adds no labels.
			one.event.LabelsAdded = []string{}
			if one.kind == call {
				one.event.Outcome = &contracts.Outcome{Status: "not_run"}
			}
			continue
		}
		one.event.LabelsAdded = without(one.adds, known)
		known = union(known, one.adds)
	}
}

// change turns the outcome into rows.
func (o *outcome) change(a *asking) (change, error) {
	next := change{labels: union(o.before.labels, o.added), recent: o.recent, passed: o.passed, calls: o.calls}
	var units []*unit
	for _, one := range o.units {
		if one.kind != ran {
			units = append(units, one)
		}
	}
	if left := len(units) - maxEvents; left > 0 {
		units = units[left:]
		if o.stopped != nil && !slices.Contains(units, o.stopped) {
			units[0] = o.stopped // the person is told about this one
		}
	}
	for _, one := range units {
		data, err := contracts.Encode(one.event)
		if err != nil && len(one.event.Effects) > 0 {
			// Long targets are a way to be too large. An action must not hide like that.
			one.event.Effects = shortened(one.event.Effects)
			data, err = contracts.Encode(one.event)
		}
		data = storable(data)
		if err != nil {
			a.log.Error("an event breaks the contract", "company", a.tenant, "error", err)
			return change{}, errEvent
		}
		next.events = append(next.events, data)
	}
	for _, one := range units {
		data, err := a.approvalUpdated(o.replies[one])
		if err != nil {
			return change{}, errEvent
		}
		if data != nil {
			next.events = append(next.events, data)
		}
	}
	return next, nil
}

const (
	shortTarget = 512 // letters
	fewEffects  = 200
)

// shortened makes effects fit into an event. What was cut says so. Those with labels
// come first, because they matter the most.
func shortened(effects []contracts.Effect) []contracts.Effect {
	kept := slices.Clone(effects)
	slices.SortStableFunc(kept, func(one, other contracts.Effect) int {
		return min(len(other.Target.Labels), 1) - min(len(one.Target.Labels), 1)
	})
	kept = kept[:min(len(kept), fewEffects)]
	for i := range kept {
		if len(effects) > fewEffects {
			kept[i].Certainty = "partial"
		}
		if value := []rune(kept[i].Target.Value); len(value) > shortTarget {
			kept[i].Target.Value, kept[i].Certainty = string(value[:shortTarget]), "partial"
		}
	}
	return kept
}

// storable replaces the zero character, which a JSON column of PostgreSQL refuses.
func storable(data []byte) []byte {
	if !bytes.Contains(data, []byte(`\u0000`)) {
		return data
	}
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		if bytes.HasPrefix(data[i:], []byte(`\u0000`)) {
			copy(data[i:], `\ufffd`)
		}
		i++ // what follows a backslash belongs to it
	}
	return data
}

// ask gives a question to the policies. In a long conversation most questions are the
// same, because no text is in them.
func (a *asking) ask(question decision.Question) decision.Answer {
	of := []string{"message"}
	if question.Result != nil {
		of = append([]string{"answer", question.Tool.Kind, question.Tool.Name, "", "-"}, question.Result.Labels...)
		if question.Tool.MCPServer != nil {
			of[3], of[4] = *question.Tool.MCPServer, "+"
		}
	} else {
		of = append(of, question.Prompt.Labels...)
	}
	name := fmt.Sprintf("%q %q %q %t", of, question.Labels, question.FindingCategories, question.Degraded)
	answer, known := a.asked[name]
	if !known {
		answer = a.now.engine.Decide(question)
		a.asked[name] = answer
	}
	return answer
}

// question is what every question to the policies has in common.
func (a *asking) question(labels []string, findings []contracts.Finding, degraded bool) decision.Question {
	return decision.Question{
		UserID: a.who.UserID, Groups: a.who.Groups, Connector: a.connector.ID, AgentProduct: a.agent().Product,
		Labels: labels, FindingCategories: decision.Categories(findings), Degraded: degraded,
	}
}

// message answers a message of the person before the agent sees it.
func (a *asking) message(one *unit, st state, known []string, stopped bool) []string {
	degraded := st.degraded || !one.checked || !one.seen.Complete
	all := union(known, one.labels)
	ask := func(findings []contracts.Finding) decision.Answer {
		findings = slices.Concat(findings, one.seen.Findings)
		if stopped {
			return decision.Stopped(union(all, decision.LabelsOf(findings)))
		}
		question := a.question(all, findings, degraded)
		question.Prompt = &decision.Prompt{Labels: decision.LabelsOf(findings)}
		answer := a.ask(question)
		if degraded {
			answer = decision.Stricter(answer, decision.PromptRiskRule(one.checked, answer.Labels))
		}
		return answer
	}
	answer, enforcement := ask(one.findings), "enforced"
	if answer.Decision == "transform" {
		// Nothing can be changed here, so the message stops.
		answer.Decision, enforcement = "deny", "downgraded"
		if one.cleans == nil || ask(nil).Decision != "allow" {
			answer.Approvers = []string{"security"} // cleaning does not help
		}
	}
	var basis *contracts.Basis
	if !stopped && one.checked { // a message that nobody could check is stopped, whatever the policies say
		basis = &contracts.Basis{Labels: all, Recent: map[string]int64{}, Asked: []bool{}, Degraded: degraded, Removable: one.cleans}
	}
	findings := slices.Concat(one.findings, one.seen.Findings)
	labels := union(decision.LabelsOf(findings), one.labels)
	if a.record(one, answer, degraded); one.old && one.verdict.Decision == "allow" {
		return labels
	}
	one.event = a.event(one, "prompt_submitted", "input")
	one.event.Effects, one.event.Findings, one.event.Labels = redacted(one.effects), list(findings), list(answer.Labels)
	one.event.Basis, one.event.Verdict, one.event.Enforcement = basis, &one.verdict, &enforcement
	return labels
}

// result answers the answer of a tool before the agent gets it.
func (a *asking) result(one *unit, st state, known []string, stopped bool) []string {
	degraded := st.degraded || !one.seen.Complete
	labels := union(one.labels, readLabels(one.effects))
	if !one.seen.Complete {
		// The secrets were looked for here. Only the server knows the rest.
		labels = union(labels, []string{"personal_data"})
	}
	counted := union(known, labels)
	findings := slices.Concat(one.findings, one.seen.Findings)
	ask := func(own []contracts.Finding) decision.Answer {
		found := slices.Concat(own, one.seen.Findings)
		question := a.question(counted, found, degraded)
		question.Tool, question.Result = eventTool(*one.tool), &decision.Result{Labels: decision.LabelsOf(found)}
		return a.ask(question)
	}
	enforcement := "enforced"
	var answer decision.Answer
	var basis *contracts.Basis
	switch {
	case stopped:
		answer = decision.Stopped(nil)
	case !one.checked:
		answer = decision.UncheckedResult(nil)
	default:
		basis = &contracts.Basis{Labels: counted, Recent: map[string]int64{}, Asked: []bool{}, Degraded: degraded, Removable: one.cleans}
		if answer = ask(one.findings); answer.Decision == "transform" {
			if one.cleans == nil || ask(nil).Decision != "allow" {
				answer = decision.UncheckedResult(nil) // cleaning does not help
			} else {
				answer.Decision, enforcement = "deny", "downgraded"
			}
		}
	}
	all := union(labels, decision.LabelsOf(findings))
	answer.Labels = union(counted, decision.LabelsOf(findings))
	if a.record(one, answer, degraded); one.old && one.verdict.Decision == "allow" {
		return all
	}
	one.event = a.event(one, "action_finished", "post_tool_call")
	one.event.Effects, one.event.Findings, one.event.Labels = redacted(one.effects), list(findings), answer.Labels
	one.event.Basis, one.event.Outcome = basis, &contracts.Outcome{Status: "unknown"}
	if one.failed != nil {
		if one.event.Outcome.Status = "succeeded"; *one.failed {
			one.event.Outcome.Status = "failed"
		}
	}
	// An answer that went through needs a verdict only for the silent policies.
	if one.verdict.Decision != "allow" || len(one.verdict.SilentPolicyIDs) > 0 {
		one.event.Verdict, one.event.Enforcement = &one.verdict, &enforcement
	}
	return all
}

// call answers a tool that wants to run. wanted says that somebody could approve it.
func (a *asking) call(one *unit, st state, known []string, recent map[string]int64, stopped bool, reply *reply) (labels []string, wanted bool) {
	effects := one.all
	seen := slices.Concat(one.seen.Findings, a.warning(st, effects, reply))
	degraded := st.degraded || !one.checked || !one.seen.Complete
	answer, transformed, mustClean := a.askAboutCall(one, seen, known, recent, degraded, stopped)
	enforcement := "enforced"
	if transformed {
		answer.Decision, answer.Approvers, enforcement = "deny", nil, "downgraded"
	}
	findings := slices.Concat(one.findings, seen)
	a.record(one, answer, degraded)
	// The risk rule cannot be approved away, and nobody approves a version of the
	// action that still has to be cleaned.
	possible := !degraded && !mustClean
	wanted = needsOthers(answer, one.verdict) && possible
	var approvalID *string
	one.link = ""
	if reply != nil && reply.ApprovalID != "" && (reply.used || needsOthers(answer, one.verdict)) {
		approvalID = &reply.ApprovalID
		waits := false
		switch {
		case reply.used && possible && reply.covers(answer, effects):
			answer = approved(answer)
		case reply.Status == "rejected":
			answer = decision.Rejected(answer)
		case !reply.used:
			waits = true
		}
		a.record(one, answer, degraded)
		if waits {
			one.verdict.ReasonCode, one.link = answer.ReasonCode, reply.URL
		}
	}
	labels = union(decision.LabelsOf(findings), readLabels(effects))
	if hasUnknownOrigin(*one.tool, effects) {
		labels = union(labels, []string{"untrusted_content"})
	}
	if answer.ReasonCode == "approved" && slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return effect.Certainty == "unknown" }) {
		// It can have touched all of that, and nobody will know.
		labels = []string{"confidential", "personal_data", "secret", "untrusted_content"}
	}
	one.event = a.event(one, "action_decided", "pre_tool_call")
	one.event.Effects, one.event.Findings, one.event.Labels = redacted(effects), list(findings), list(answer.Labels)
	one.verdict.ApprovalID = approvalID
	one.event.Verdict, one.event.Enforcement = &one.verdict, &enforcement
	if !stopped && one.sameEffects { // the policies were asked, and the event can say what
		one.event.Basis = &contracts.Basis{Labels: known, Recent: recent, Asked: []bool{}, Degraded: degraded, Removable: one.cleans}
	}
	return labels, wanted
}

// askAboutCall asks the policies, and a second time about a cleaned version when one of
// them wants that. mustClean says that the answer is about the cleaned version.
func (a *asking) askAboutCall(one *unit, seen []contracts.Finding, known []string, recent map[string]int64, degraded, stopped bool) (_ decision.Answer, transformed, mustClean bool) {
	ask := func(effects []contracts.Effect, own []contracts.Finding) decision.Answer {
		findings := slices.Concat(own, seen)
		question := a.question(union(known, decision.LabelsOf(findings)), findings, degraded)
		if stopped {
			return decision.Stopped(question.Labels)
		}
		question.Recent, question.Tool, question.Effects = recent, eventTool(*one.tool), effects
		answer := a.now.engine.Decide(question)
		if degraded {
			answer = decision.Stricter(answer, decision.RiskRule(effects, answer.Labels))
		}
		return answer
	}
	first := ask(one.all, one.findings)
	if first.Decision != "transform" {
		return first, false, false
	}
	refused := first
	refused.Decision, refused.Approvers = "deny", []string{"security"}
	if !one.cleaned {
		return refused, false, false // the private part is not in the input
	}
	switch second := ask(one.cleanedEffects, nil); second.Decision {
	case "deny":
		return second, false, true
	case "transform":
		return refused, false, false
	}
	return first, true, false
}

// cleanedInput returns the input without secrets, or nothing when that is not possible.
func cleanedInput(input jsontext.Value) jsontext.Value {
	cleaned, err := leaks.RedactJSON(input)
	if err != nil || bytes.Equal(cleaned, input) {
		return nil
	}
	if left, err := leaks.InJSON(inputField, cleaned); err != nil || len(left) > 0 {
		return nil
	}
	return cleaned
}

func sameEffect(first, second contracts.Effect) bool {
	return first.Type == second.Type && first.Certainty == second.Certainty && first.Target.Kind == second.Target.Kind &&
		first.Target.Value == second.Target.Value && slices.Equal(union(first.Target.Labels, nil), union(second.Target.Labels, nil))
}

// record makes the verdict of a unit. Nobody can be asked in the app, so what needs a
// yes is denied unless the approval page has one.
func (a *asking) record(one *unit, answer decision.Answer, degraded bool) {
	id := one.verdict.VerdictID
	if id == "" {
		id, _ = ids.New("ver")
	}
	one.answer = answer
	one.verdict = contracts.EventVerdict{
		VerdictID: id, Decision: answer.Decision, ReasonCode: answer.ReasonCode,
		PolicyIDs: list(answer.PolicyIDs), SilentPolicyIDs: list(answer.SilentPolicyIDs), Degraded: degraded,
		BundleVersion: a.now.version, DecisionMS: float64(time.Since(a.start).Microseconds()) / 1000,
	}
	if answer.Approvers != nil && answer.ReasonCode != "degraded" {
		one.verdict.ReasonCode = "approval_unavailable"
	}
	if answer.ReasonCode == "policy_error" {
		a.log.Error("a policy failed while running", "company", a.tenant, "policy_ids", answer.PolicyIDs)
	}
}

// event fills what every event about a unit has in common.
func (a *asking) event(one *unit, kind, checkpoint string) contracts.Event {
	id, _ := ids.New("evt")
	if one.content == nil { // an old one that does not go through
		one.content = a.describe(one.shown)
	}
	session, agent := a.eventSession(), a.agent()
	made := contracts.Event{
		SchemaVersion: contracts.Version, EventID: id, EventType: kind, OccurredAt: a.clock().UTC().Format(timeFormat),
		DeviceSequence: 1, // the database gives the real one
		TenantID:       a.tenant, Session: &session, Actor: a.actor(), Agent: &agent, Checkpoint: &checkpoint, ActionID: &one.action,
		Content: one.content, Details: jsontext.Value("null"),
	}
	if one.tool != nil {
		made.Tool = eventTool(*one.tool)
		made.Tool.Name = leaks.Redact(made.Tool.Name)
		if made.Tool.MCPServer != nil {
			server := leaks.Redact(*made.Tool.MCPServer)
			made.Tool.MCPServer = &server
		}
	}
	return made
}

func (a *asking) eventSession() contracts.Session {
	session := contracts.Session{ID: a.session}
	if a.frame.SessionID != "" {
		name := leaks.Redact(tidy(a.frame.SessionID))
		session.VendorSessionID = &name
	}
	return session
}

func eventTool(tool contracts.Tool) *contracts.EventTool {
	return &contracts.EventTool{Kind: tool.Kind, Name: tool.Name, MCPServer: tool.MCPServer}
}

// redacted returns a copy without secrets. A path or an address can hold one.
func redacted(effects []contracts.Effect) []contracts.Effect {
	copies := make([]contracts.Effect, len(effects))
	for i, effect := range effects {
		value := leaks.RedactAnyCase(effect.Target.Value)
		if utf8.RuneCountInString(value) > maxTarget {
			value = string([]rune(value)[:maxTarget])
		}
		effect.Target.Value, effect.Target.Labels = value, list(effect.Target.Labels)
		copies[i] = effect
	}
	return copies
}

const maxReason = 500

// reason is what the person reads. Its end says how to go on, and nothing cuts that.
func (a *asking) reason(one *unit) string {
	var found []string
	if one.kind != result { // there the findings are about the answer
		found = decision.Categories(slices.Concat(one.findings, one.seen.Findings))
	}
	parts := []string{}
	if text := words.Final(words.English, one.answer.Message, one.verdict.ReasonCode == "approval_unavailable", found); text != nil {
		parts = append(parts, text.What, text.Why, text.Next)
	}
	end := a.connector.HowToGoOn(a.frame.Product)
	if one.link != "" {
		end = "Approval: " + one.link + " " + end
	}
	room := maxReason - utf8.RuneCountInString(end)
	text := ""
	for _, part := range parts { // a sentence that does not fit is left out as a whole
		if room -= utf8.RuneCountInString(part) + 1; room < 0 {
			break
		}
		text += part + " "
	}
	return text + end
}
