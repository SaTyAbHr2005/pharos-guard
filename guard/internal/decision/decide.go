package decision

import (
	"maps"
	"slices"

	"github.com/cedar-policy/cedar-go"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

const (
	defaultApprover = "security"
	maxPolicyIDs    = 1000 // the most that a verdict may list
)

// strictness orders what a policy can ask for, from loosest to strictest.
type strictness int

const (
	allowed strictness = iota
	allowedWithNotice
	needsCleaning
	needsApproval
	blocked
)

// Question is everything that a decision depends on. It has Tool and Effects,
// Tool and Result, or Prompt.
type Question struct {
	UserID            string
	Groups            []string
	Connector         string
	AgentProduct      string
	Labels            []string // what the session has touched so far
	FindingCategories []string
	Degraded          bool
	Recent            map[string]int64 // effects of the session just now, without this action
	Tool              *contracts.EventTool
	Effects           []contracts.Effect
	Prompt            *Prompt
	Result            *Result
	// Asked says for each effect if the person asked for exactly this. Nil means no.
	Asked []bool
	// ToItsSubject says that private data only goes back to the one it is about.
	ToItsSubject bool
}

// orders is the category of a text that seems to give orders to an agent.
const orders = "injected_instructions"

// Prompt is a person's message. Its text never reaches a policy.
type Prompt struct {
	Labels []string
}

// Result is the answer of a tool. Its text never reaches a policy.
type Result struct {
	Labels []string // what was found in it
}

// Answer is what the policies say. With the decision "transform", the caller
// cleans the content and asks again.
type Answer struct {
	Decision   string   // allow, transform or deny
	Approvers  []string // nil when approval is not possible
	ReasonCode string
	Message    *contracts.Message
	PolicyIDs  []string
	// Policies in silent mode that would have changed the answer.
	SilentPolicyIDs []string
	Labels          []string // every label that counted
}

// Answers that do not come from a policy. The texts are in docs/contracts.md.
var (
	noMatch = rule{strictness: needsApproval, approver: defaultApprover, message: &contracts.Message{
		What: "Pharos stopped this action.",
		Why:  "No company policy allows it.",
		Next: "Ask for approval, or ask the person who manages Pharos for a policy that allows it.",
	}}
	policyError = contracts.Message{
		What: "Pharos stopped this action.",
		Why:  "A company policy is broken, so Pharos cannot tell if this is allowed.",
		Next: "Ask the person who manages Pharos to fix the policy, then try again.",
	}
	unreadable = contracts.Message{
		What: "Pharos stopped this action.",
		Why:  "It could not work out what the action would do.",
		Next: "Ask the agent to do it in simpler steps, or ask for approval.",
	}
)

// Decide answers one question. It never fails: when something is wrong, the
// answer is a deny.
func (e *Engine) Decide(q Question) Answer {
	requests, labels, ok := e.requests(q)
	if !ok {
		message := unreadable
		return Answer{
			Decision: "deny", Approvers: []string{defaultApprover}, ReasonCode: "unreadable_action",
			Message: &message, PolicyIDs: []string{}, SilentPolicyIDs: []string{}, Labels: labels,
		}
	}
	answer := e.ask(requests, e.enforce)
	answer.SilentPolicyIDs = e.trySilent(requests, answer)
	answer.Labels = labels
	return answer
}

// trySilent tries each silent policy alone, on top of the enforced ones, and
// returns those that would have changed the answer. Another wording is no change.
func (e *Engine) trySilent(requests []request, answer Answer) []string {
	var changed []string
	for _, policy := range e.silent {
		alone := policyList{policy}
		if !slices.ContainsFunc(requests, func(r request) bool {
			_, details := cedar.Authorize(alone, r.entities, r.Request)
			return len(details.Reasons)+len(details.Errors) > 0
		}) {
			continue // it says nothing about this action
		}
		other := e.ask(requests, slices.Concat(e.enforce, alone))
		if other.Decision != answer.Decision || !slices.Equal(other.Approvers, answer.Approvers) ||
			(other.Message == nil) != (answer.Message == nil) {
			changed = append(changed, string(policy.id))
		}
	}
	return unique(changed)
}

// Count returns how many effects of each type there are.
func Count(effects []contracts.Effect) map[string]int64 {
	counts := map[string]int64{}
	for _, effect := range effects {
		counts[effect.Type]++
	}
	return counts
}

// recent counts this action as well. Every type is there, so that a policy can
// ask about it without a check.
func (e *Engine) recent(q Question) cedar.Record {
	own, all := Count(q.Effects), cedar.RecordMap{}
	for uid, action := range e.actions {
		if action.Parents.Contains(anyEffect) {
			kind := string(uid.ID)
			all[cedar.String(kind)] = cedar.Long(max(q.Recent[kind], 0) + own[kind])
		}
	}
	return cedar.NewRecord(all)
}

// LabelsOf returns the labels that findings bring.
func LabelsOf(findings []contracts.Finding) []string {
	var labels []string
	for _, finding := range findings {
		switch finding.Category {
		case "secret", "personal_data":
			labels = append(labels, finding.Category)
		case "confidential_data":
			labels = append(labels, "confidential")
		}
	}
	return unique(labels)
}

// Categories returns what the policies can ask about. A finding of low severity
// is only for the record, because a policy cannot see how severe one is.
func Categories(findings []contracts.Finding) []string {
	var names []string
	for _, finding := range findings {
		if finding.Severity != "low" {
			names = append(names, finding.Category)
		}
	}
	return unique(names)
}

// request is one question for Cedar, with the entities it is about.
type request struct {
	cedar.Request
	entities cedar.EntityMap
}

const (
	userType   = cedar.EntityType("Pharos::User")
	groupType  = cedar.EntityType("Pharos::Group")
	targetType = cedar.EntityType("Pharos::Target")
	actionType = cedar.EntityType("Pharos::Action")
)

var anyEffect = cedar.NewEntityUID(actionType, "any_effect")

// requests turns a question into one Cedar request for each effect. It returns
// false when a value is not in the contract. No policy would match such a value,
// so a rule that should stop the action would stay silent.
func (e *Engine) requests(q Question) ([]request, []string, bool) {
	labels := slices.Clone(q.Labels)
	effects := q.Effects
	isEffect := q.Prompt == nil && q.Result == nil
	ok := isEffect == (len(effects) > 0) && (q.Prompt == nil) == (q.Tool != nil)
	switch {
	case q.Prompt != nil && q.Result != nil:
		ok = false
	case q.Prompt != nil:
		labels = append(labels, q.Prompt.Labels...)
		effects = []contracts.Effect{{
			Type: "submit_prompt", Target: contracts.Target{Kind: "prompt", Labels: q.Prompt.Labels},
		}}
	case q.Result != nil && q.Tool != nil:
		labels = append(labels, q.Result.Labels...)
		name := q.Tool.Name
		if q.Tool.MCPServer != nil {
			name = *q.Tool.MCPServer + "/" + name
		}
		effects = []contracts.Effect{{
			Type: "receive_result", Target: contracts.Target{Kind: "tool", Value: name, Labels: q.Result.Labels},
		}}
	}
	for _, effect := range effects {
		// The labels of everything this action itself reads count as well.
		// Otherwise one command could read a private file and send it away.
		if effect.Type == "read" || effect.Type == "fetch_external" {
			labels = append(labels, effect.Target.Labels...)
		}
		if isEffect {
			action := e.actions[cedar.NewEntityUID(actionType, cedar.String(effect.Type))]
			ok = ok && action.Parents.Contains(anyEffect) &&
				slices.Contains([]string{"exact", "partial", "unknown"}, effect.Certainty)
		}
		ok = ok && !slices.ContainsFunc(effect.Target.Labels, unknownLabel)
	}
	ok = ok && !slices.ContainsFunc(labels, unknownLabel)
	// A verdict may list known labels only, also when it is a deny.
	labels = slices.DeleteFunc(labels, unknownLabel)
	slices.Sort(labels)
	labels = append([]string{}, slices.Compact(labels)...)
	if !ok {
		return nil, labels, false
	}

	var groups []cedar.EntityUID
	for _, group := range q.Groups {
		groups = append(groups, cedar.NewEntityUID(groupType, cedar.String(group)))
	}
	user := cedar.Entity{
		UID:     cedar.NewEntityUID(userType, cedar.String(q.UserID)),
		Parents: cedar.NewEntityUIDSet(groups...),
	}
	// A model said this, and it can be wrong or tricked. It has a place of its own,
	// so that only policies that ask somebody can use it (D-007, see load).
	sure := slices.DeleteFunc(slices.Clone(q.FindingCategories), func(category string) bool { return category == orders })
	context := cedar.RecordMap{
		"labels":             stringSet(labels),
		"finding_categories": stringSet(sure),
		"orders_suspected":   cedar.Boolean(len(sure) < len(q.FindingCategories)),
		"degraded":           cedar.Boolean(q.Degraded),
		"connector":          cedar.String(q.Connector),
		"agent_product":      cedar.String(q.AgentProduct),
	}
	if q.Tool != nil {
		context["tool_kind"] = cedar.String(q.Tool.Kind)
		context["tool_name"] = cedar.String(q.Tool.Name)
		if q.Tool.MCPServer != nil {
			context["mcp_server"] = cedar.String(*q.Tool.MCPServer)
		}
	}
	if isEffect {
		context["recent"] = e.recent(q)
	}
	var requests []request
	for i, effect := range effects {
		target := cedar.Entity{
			UID: cedar.NewEntityUID(targetType, cedar.String(effect.Target.Value)),
			Attributes: cedar.NewRecord(cedar.RecordMap{
				"kind":   cedar.String(effect.Target.Kind),
				"value":  cedar.String(effect.Target.Value),
				"labels": stringSet(effect.Target.Labels),
			}),
		}
		// Each effect has its own entities, because two effects can have the same
		// target with different labels.
		entities := maps.Clone(e.actions)
		entities[user.UID], entities[target.UID] = user, target
		about := maps.Clone(context)
		if isEffect {
			about["certainty"] = cedar.String(effect.Certainty)
			about["asked_by_person"] = cedar.Boolean(i < len(q.Asked) && q.Asked[i])
			about["to_its_subject"] = cedar.Boolean(q.ToItsSubject)
		}
		requests = append(requests, request{cedar.Request{
			Principal: user.UID,
			Action:    cedar.NewEntityUID(actionType, cedar.String(effect.Type)),
			Resource:  target.UID,
			Context:   cedar.NewRecord(about),
		}, entities})
	}
	return requests, labels, true
}

func unknownLabel(label string) bool {
	return !slices.Contains([]string{"confidential", "personal_data", "secret", "untrusted_content"}, label)
}

func stringSet(values []string) cedar.Set {
	var set []cedar.Value
	for _, value := range values {
		set = append(set, cedar.String(value))
	}
	return cedar.NewSet(set...)
}

// ask puts every request to Cedar and combines the results.
func (e *Engine) ask(requests []request, policies policyList) Answer {
	var results []rule
	var failed []string
	for _, request := range requests {
		verdict, details := cedar.Authorize(policies, request.entities, request.Request)
		// Cedar skips a policy that fails and carries on, so a broken forbid would
		// let the action through. Look at the errors before anything else.
		for _, problem := range details.Errors {
			failed = append(failed, string(problem.PolicyID))
		}
		if verdict == cedar.Deny && len(details.Reasons) == 0 {
			results = append(results, noMatch)
		}
		for _, reason := range details.Reasons {
			results = append(results, e.rules[reason.PolicyID])
		}
	}
	if len(failed) > 0 {
		message := policyError
		return Answer{Decision: "deny", ReasonCode: "policy_error", Message: &message, PolicyIDs: unique(failed)}
	}
	return combine(results)
}

// combine keeps the strictest results. The message comes from the policy with
// the lowest ID, so the answer does not depend on any order.
func combine(results []rule) Answer {
	strictest := allowed
	for _, result := range results {
		strictest = max(strictest, result.strictness)
	}
	var approvers, ids []string
	first := noMatch
	for _, result := range results {
		if result.strictness != strictest {
			continue
		}
		if result.approver != "" {
			approvers = append(approvers, result.approver)
		}
		if result.id != "" {
			ids = append(ids, result.id)
			if first.id == "" || result.id < first.id {
				first = result
			}
		}
	}
	// Start with a deny. Only a policy that was found can loosen it.
	answer := Answer{Decision: "deny", ReasonCode: "policy", PolicyIDs: unique(ids)}
	if first.message != nil {
		message := *first.message
		answer.Message = &message
	}
	switch {
	case first.id == "":
		answer.ReasonCode = "no_matching_policy"
	case strictest < needsCleaning:
		answer.Decision = "allow"
	case strictest == needsCleaning:
		answer.Decision = "transform"
	}
	if strictest == needsApproval {
		answer.Approvers = unique(approvers)
		if len(answer.Approvers) > 1 {
			// A named group is stricter than the person at the keyboard.
			answer.Approvers = slices.DeleteFunc(answer.Approvers, func(name string) bool { return name == "self" })
		}
	}
	return answer
}

func unique(ids []string) []string {
	slices.Sort(ids)
	ids = slices.Compact(ids)
	return append([]string{}, ids[:min(len(ids), maxPolicyIDs)]...)
}
