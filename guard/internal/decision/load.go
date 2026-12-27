// Package decision turns what an action would do into one answer, using Cedar
// policies. It is pure: no network, files, clock or random values. The same
// question always gets the same answer.
package decision

import (
	"bytes"
	"cmp"
	"embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"iter"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/cedar-policy/cedar-go"
	"github.com/cedar-policy/cedar-go/x/exp/ast"
	"github.com/cedar-policy/cedar-go/x/exp/schema"
	"github.com/cedar-policy/cedar-go/x/exp/schema/resolved"
	"github.com/cedar-policy/cedar-go/x/exp/schema/validate"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// The limits of the policy bundle in contracts/schemas. Local files need them too.
const (
	maxPolicies   = 10_000
	maxPolicySize = 65_536 // characters
)

// maxBrackets keeps policies from being nested too deeply. The size limit is not
// enough: 16,000 calls inside each other took 21 seconds to load. Counting every
// opening bracket is simple and leaves no way around it.
const maxBrackets = 1000

const maxReason = 300 // characters. One Cedar error had over a million

// directionSigns change the reading direction of text. With them, a policy can
// look different from what it does.
const directionSigns = "\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069"

// Go can embed only files inside this module, so this folder is a copy of
// policies/. A test fails when the two differ.
//
//go:embed policies
var policyFiles embed.FS

// Engine answers questions with a fixed set of policies. Many requests can use
// one engine at the same time, because nothing in it changes.
type Engine struct {
	enforce policyList
	silent  policyList
	rules   map[cedar.PolicyID]rule
	actions cedar.EntityMap
}

// rule is what Pharos reads from the notes of one policy.
type rule struct {
	id         string
	title      string
	strictness strictness
	approver   string             // only with needsApproval
	message    *contracts.Message // nil for a permit without a notice
}

// policyList is sorted by ID. Cedar's own set has no fixed order.
type policyList []loaded

type loaded struct {
	id     cedar.PolicyID
	policy *cedar.Policy
	text   string
}

// All lets Cedar go through the policies.
func (l policyList) All() iter.Seq2[cedar.PolicyID, *cedar.Policy] {
	return func(yield func(cedar.PolicyID, *cedar.Policy) bool) {
		for _, item := range l {
			if !yield(item.id, item.policy) {
				return
			}
		}
	}
}

// New loads policies. One refused policy refuses the whole set, because leaving
// it out could leave a hole that nobody notices. The error can quote the policy,
// so show it to the author and never log it.
func New(policies []contracts.Policy) (*Engine, error) {
	if len(policies) > maxPolicies {
		return nil, fmt.Errorf("more than %d policies", maxPolicies)
	}
	known, err := cedarSchema()
	if err != nil {
		return nil, err
	}
	engine := &Engine{rules: map[cedar.PolicyID]rule{}, actions: cedar.EntityMap{}}
	for id, action := range known.Actions {
		engine.actions[id] = action.Entity
	}
	checker := validate.New(known)
	var problems []error
	for _, source := range slices.SortedStableFunc(slices.Values(policies), byID) {
		policy, notes, err := load(source, checker)
		id := cedar.PolicyID(source.ID)
		if _, twice := engine.rules[id]; err == nil && twice {
			err = errors.New("another policy has the same ID")
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("policy %q: %s", source.ID, shorten(err.Error())))
			continue
		}
		engine.rules[id] = notes
		if source.Mode == "silent" {
			engine.silent = append(engine.silent, loaded{id, policy, source.Cedar})
		} else {
			engine.enforce = append(engine.enforce, loaded{id, policy, source.Cedar})
		}
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	return engine, nil
}

// Words is what a policy says to people, and what it does. What, Why and Next are
// nil without a message, and Approver when nobody is asked.
type Words struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	What        *string `json:"what"`
	Why         *string `json:"why"`
	Next        *string `json:"next"`
	Result      string  `json:"result"` // allow, notice, clean, ask or block
	Approver    *string `json:"approver"`
	BuiltIn     bool    `json:"built_in"`     // the text is the one that comes with Pharos
	NamesPerson bool    `json:"names_person"` // it is about a single person
}

// Words returns the words of every policy, sorted by ID.
func (e *Engine) Words() ([]Words, error) {
	ours, err := BuiltIn()
	if err != nil {
		return nil, err
	}
	texts := map[string]string{}
	for _, policy := range ours {
		texts[policy.ID] = sameLines(policy.Cedar)
	}
	found := make([]Words, 0, len(e.rules))
	for _, item := range slices.Concat(e.enforce, e.silent) {
		rule := e.rules[item.id]
		text, known := texts[rule.id]
		one := Words{ID: rule.id, Title: rule.title, Result: rule.strictness.word(), BuiltIn: known && text == sameLines(item.text)}
		if message := rule.message; message != nil {
			one.What, one.Why, one.Next = &message.What, &message.Why, &message.Next
		}
		if rule.approver != "" {
			one.Approver = &rule.approver
		}
		if one.NamesPerson, err = namesPerson(item.policy); err != nil {
			return nil, err
		}
		found = append(found, one)
	}
	slices.SortFunc(found, func(a, b Words) int { return cmp.Compare(a.ID, b.ID) })
	return found, nil
}

// sameLines makes the line ends of Windows and Linux equal.
func sameLines(text string) string { return strings.ReplaceAll(text, "\r\n", "\n") }

func (s strictness) word() string {
	switch s {
	case allowed:
		return "allow"
	case allowedWithNotice:
		return "notice"
	case needsCleaning:
		return "clean"
	case needsApproval:
		return "ask"
	}
	return "block"
}

// namesPerson says whether a policy holds the ID of a user. In Cedar's JSON form,
// only an entity has a type and an ID that are plain texts, so no way to write it
// is missed, and a text or a comment that looks like one does not count.
func namesPerson(policy *cedar.Policy) (bool, error) {
	data, err := policy.MarshalJSON()
	if err != nil {
		return false, errors.New("a policy cannot be written as JSON")
	}
	var root any
	if err := json.Unmarshal(data, &root); err != nil {
		return false, errors.New("the JSON form of a policy cannot be read")
	}
	var find func(any) bool
	find = func(value any) bool {
		switch value := value.(type) {
		case []any:
			return slices.ContainsFunc(value, find)
		case map[string]any:
			if _, named := value["id"].(string); named && value["type"] == string(userType) {
				return true
			}
			for _, child := range value {
				if find(child) {
					return true
				}
			}
		}
		return false
	}
	return find(root), nil
}

func byID(a, b contracts.Policy) int { return cmp.Compare(a.ID, b.ID) }

func shorten(reason string) string {
	if letters := []rune(reason); len(letters) > maxReason {
		return string(letters[:maxReason]) + " ..."
	}
	return reason
}

// BuiltIn returns the policies that come with Pharos.
func BuiltIn() ([]contracts.Policy, error) {
	const folder = "policies/builtin"
	files, err := policyFiles.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	var policies []contracts.Policy
	for _, file := range files {
		text, err := policyFiles.ReadFile(folder + "/" + file.Name())
		if err != nil {
			return nil, err
		}
		id := strings.TrimSuffix(file.Name(), ".cedar")
		policies = append(policies, contracts.Policy{ID: id, Mode: "enforce", Cedar: string(text)})
	}
	return policies, nil
}

var cedarSchema = sync.OnceValues(func() (*resolved.Schema, error) {
	text, err := policyFiles.ReadFile("policies/pharos.cedarschema")
	if err != nil {
		return nil, err
	}
	var parsed schema.Schema
	if err := parsed.UnmarshalCedar(text); err != nil {
		return nil, fmt.Errorf("reading the Cedar schema: %w", err)
	}
	return parsed.Resolve()
})

func load(source contracts.Policy, checker *validate.Validator) (*cedar.Policy, rule, error) {
	if utf8.RuneCountInString(source.Cedar) > maxPolicySize {
		return nil, rule{}, fmt.Errorf("longer than %d characters", maxPolicySize)
	}
	brackets := strings.Count(source.Cedar, "(") + strings.Count(source.Cedar, "[") + strings.Count(source.Cedar, "{")
	if brackets > maxBrackets {
		return nil, rule{}, fmt.Errorf("has more than %d opening brackets", maxBrackets)
	}
	if strings.ContainsAny(source.Cedar, directionSigns) {
		return nil, rule{}, errors.New("has characters that change the reading direction")
	}
	if source.Mode != "enforce" && source.Mode != "silent" {
		return nil, rule{}, errors.New("its mode is not enforce or silent")
	}
	policies, err := cedar.NewPolicyListFromBytes("", []byte(source.Cedar))
	if err != nil {
		return nil, rule{}, fmt.Errorf("not valid Cedar: %w", err)
	}
	if len(policies) != 1 {
		return nil, rule{}, fmt.Errorf("holds %d policies instead of one", len(policies))
	}
	policy := policies[0]
	notes, err := readNotes(policy)
	if err != nil {
		return nil, rule{}, err
	}
	if notes.id != source.ID {
		return nil, rule{}, fmt.Errorf("its @id is %q", notes.id)
	}
	if err := checker.Policy(source.ID, (*ast.Policy)(policy.AST())); err != nil {
		return nil, rule{}, fmt.Errorf("does not fit the schema: %w", err)
	}
	// Written again by Cedar, every way to write the name looks the same.
	text := policy.MarshalCedar()
	if bytes.Contains(text, []byte("orders_suspected")) && (notes.strictness != needsApproval || notes.approver != "self") {
		return nil, rule{}, errors.New(`context.orders_suspected needs forbid, @on_deny("ask_approval") and @approver("self"), because a model can be wrong`)
	}
	if bytes.Contains(text, []byte(orders)) {
		return nil, rule{}, errors.New("injected_instructions is never in finding_categories. Use context.orders_suspected")
	}
	return policy, notes, nil
}

var policyIDPattern = regexp.MustCompile(`^[a-z0-9_]+(\.[a-z0-9_]+)*$`)

// The most characters that each note may have.
var noteLimits = map[cedar.AnnotationKey]int{
	"id": 128, "title": 100, "on_deny": 16, "approver": 256, "what": 160, "why": 170, "next": 168,
}

func readNotes(policy *cedar.Policy) (rule, error) {
	notes := policy.Annotations()
	forbid := policy.Effect() == cedar.Forbid
	needed := []cedar.AnnotationKey{"id", "title"}
	if hasMessage := has(notes, "what") || has(notes, "why") || has(notes, "next"); forbid || hasMessage {
		needed = append(needed, "what", "why", "next")
	}
	for _, name := range needed {
		if !has(notes, name) {
			return rule{}, fmt.Errorf("@%s is missing", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(notes)) {
		limit, known := noteLimits[name]
		if !known || !forbid && (name == "on_deny" || name == "approver") {
			return rule{}, fmt.Errorf("@%s means nothing on this policy", name)
		}
		text := string(notes[name])
		if strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > limit {
			return rule{}, fmt.Errorf("@%s must have 1 to %d characters", name, limit)
		}
	}
	found := rule{id: string(notes["id"]), title: string(notes["title"])}
	if !policyIDPattern.MatchString(found.id) {
		return rule{}, errors.New("@id may hold only small letters, digits, _ and single dots")
	}
	if has(notes, "what") {
		found.message = &contracts.Message{
			What: string(notes["what"]), Why: string(notes["why"]), Next: string(notes["next"]),
		}
	}
	switch onDeny := notes["on_deny"]; {
	case !forbid && found.message == nil:
		found.strictness = allowed
	case !forbid:
		found.strictness = allowedWithNotice
	case onDeny == "block" || !has(notes, "on_deny"):
		found.strictness = blocked
	case onDeny == "redact":
		found.strictness = needsCleaning
	case onDeny == "ask_approval":
		found.strictness = needsApproval
		found.approver = defaultApprover
		if has(notes, "approver") {
			found.approver = string(notes["approver"])
		}
	default:
		return rule{}, errors.New("@on_deny must be block, ask_approval or redact")
	}
	if has(notes, "approver") && found.strictness != needsApproval {
		return rule{}, errors.New(`@approver needs @on_deny("ask_approval")`)
	}
	return found, nil
}

func has(notes cedar.Annotations, name cedar.AnnotationKey) bool {
	_, found := notes[name]
	return found
}
