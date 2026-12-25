package decision

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

func engine(t testing.TB, policies ...contracts.Policy) *Engine {
	t.Helper()
	made, err := New(policies)
	if err != nil {
		t.Fatal(err)
	}
	return made
}

func builtIn(t testing.TB, more ...contracts.Policy) *Engine {
	t.Helper()
	policies, err := BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	return engine(t, append(policies, more...)...)
}

func effect(kind string, labels ...string) contracts.Effect {
	return contracts.Effect{Type: kind, Certainty: "exact", Target: contracts.Target{Kind: "path", Value: "C:/work/a.txt", Labels: labels}}
}

func ask(effects ...contracts.Effect) Question {
	return Question{
		UserID: "usr_local", Connector: "test", AgentProduct: "test",
		Tool: &contracts.EventTool{Kind: "shell", Name: "Bash"}, Effects: effects,
	}
}

func askWith(labels []string, effects ...contracts.Effect) Question {
	q := ask(effects...)
	q.Labels = labels
	return q
}

// broken fits the schema, but fails when it runs: the number becomes too large.
func broken(id string) contracts.Policy {
	return policy(id, message, `forbid (principal, action == Pharos::Action::"delete", resource) when { 9223372036854775807 + 1 == 0 };`)
}

func approval(id, notes, action string) contracts.Policy {
	return policy(id, message+` @on_deny("ask_approval") `+notes, `forbid (principal, action == Pharos::Action::"`+action+`", resource);`)
}

func TestDecide(t *testing.T) {
	allow := policy("allow", "", permitAll)
	redact := policy("redact", message+` @on_deny("redact")`, forbidReads)
	block := policy("block", message, forbidReads)
	notice := policy("notice", message, permitAll)
	cases := []struct {
		name      string
		policies  []contracts.Policy
		question  Question
		decision  string
		approvers string
		reason    string
		ids       string
		message   bool
	}{
		{"allowed", []contracts.Policy{allow}, ask(effect("read")), "allow", "", "policy", "allow", false},
		{"notice", []contracts.Policy{allow, notice}, ask(effect("read")), "allow", "", "policy", "notice", true},
		{"no policies at all", nil, ask(effect("read")), "deny", "security", "no_matching_policy", "", true},
		{"nothing allows it", []contracts.Policy{block}, ask(effect("write")), "deny", "security", "no_matching_policy", "", true},
		{"redact", []contracts.Policy{allow, redact}, ask(effect("read")), "transform", "", "policy", "redact", true},
		{"approval is stricter than redact", []contracts.Policy{allow, redact, approval("ask", "", "read")}, ask(effect("read")), "deny", "security", "policy", "ask", true},
		{"block is stricter than approval", []contracts.Policy{allow, block, approval("ask", "", "read")}, ask(effect("read")), "deny", "", "policy", "block", true},
		{"one bad effect is enough", []contracts.Policy{allow, block}, ask(effect("write"), effect("read"), effect("write")), "deny", "", "policy", "block", true},
		{"two groups", []contracts.Policy{allow, approval("b", `@approver("hr")`, "read"), approval("a", `@approver("finance")`, "write")}, ask(effect("read"), effect("write")), "deny", "finance hr", "policy", "a b", true},
		{"a group replaces self", []contracts.Policy{allow, approval("b", `@approver("self")`, "read"), approval("a", `@approver("hr")`, "read")}, ask(effect("read")), "deny", "hr", "policy", "a b", true},
		{"only self", []contracts.Policy{allow, approval("a", `@approver("self")`, "read"), approval("b", `@approver("self")`, "read")}, ask(effect("read")), "deny", "self", "policy", "a b", true},
		{"no match and self", []contracts.Policy{approval("a", `@approver("self")`, "read")}, ask(effect("read"), effect("write")), "deny", "security", "policy", "a", true},
		{"broken policy", []contracts.Policy{allow, broken("broken")}, ask(effect("delete")), "deny", "", "policy_error", "broken", true},
		{"broken policy hides a block", []contracts.Policy{allow, block, broken("broken")}, ask(effect("read"), effect("delete")), "deny", "", "policy_error", "broken", true},
		{"broken policy about something else", []contracts.Policy{allow, broken("broken")}, ask(effect("read")), "allow", "", "policy", "allow", false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := engine(t, test.policies...).Decide(test.question)
			if got.Decision != test.decision || strings.Join(got.Approvers, " ") != test.approvers ||
				got.ReasonCode != test.reason || strings.Join(got.PolicyIDs, " ") != test.ids || (got.Message != nil) != test.message {
				t.Errorf("got %+v", got)
			}
		})
	}
}

func TestNoResultIsDenied(t *testing.T) {
	for name, results := range map[string][]rule{"nothing": nil, "a rule without an ID": {{}}} {
		if got := combine(results); got.Decision != "deny" || got.Approvers != nil {
			t.Errorf("%s: got %+v", name, got)
		}
	}
}

func TestMessageComesFromTheLowestID(t *testing.T) {
	named := func(id string) contracts.Policy {
		return policy(id, `@what("`+id+`") @why("Y") @next("N")`, forbidAll)
	}
	for _, order := range [][]string{{"a", "b", "c"}, {"c", "b", "a"}, {"b", "a", "c"}} {
		var policies []contracts.Policy
		for _, id := range order {
			policies = append(policies, named(id))
		}
		if got := engine(t, policies...).Decide(ask(effect("read"))); got.Message.What != "a" {
			t.Errorf("order %v: the message comes from %q", order, got.Message.What)
		}
	}
}

// Everything that docs/contracts.md says a policy can ask about must arrive.
func TestWhatPoliciesCanAskAbout(t *testing.T) {
	server := "mail"
	one := Question{
		UserID: "usr_1", Groups: []string{"it", "hr"}, Connector: "sdk", AgentProduct: "helper",
		Labels: []string{"confidential"}, FindingCategories: []string{"hidden_code"}, Degraded: true,
		Tool: &contracts.EventTool{Kind: "mcp_tool", Name: "send", MCPServer: &server},
		Effects: []contracts.Effect{{Type: "send_external", Certainty: "partial", Target: contracts.Target{
			Kind: "domain", Value: "files.example.net", Labels: []string{"personal_data"},
		}}},
	}
	another := ask(effect("write", "secret"))
	chat := Question{UserID: "usr_1", Groups: []string{"hr"}, Connector: "sdk", AgentProduct: "helper", Labels: []string{"confidential"}, Degraded: true, Prompt: &Prompt{Labels: []string{"secret"}}}
	result := Question{UserID: "usr_1", Groups: []string{"hr"}, Connector: "sdk", AgentProduct: "helper", Labels: []string{"confidential"}, FindingCategories: []string{"secret"}, Tool: one.Tool, Result: &Result{Labels: []string{"secret"}}}
	const receiveResult = `action == Pharos::Action::"receive_result"`
	const anyEffect, submitPrompt = `action in Pharos::Action::"any_effect"`, `action == Pharos::Action::"submit_prompt"`
	cases := []struct {
		scope, condition string
		stops, lets      Question
	}{
		{anyEffect, `principal == Pharos::User::"usr_1"`, one, another},
		{anyEffect, `principal in Pharos::Group::"it"`, one, another},
		{anyEffect, `principal in Pharos::Group::"hr"`, one, another},
		{anyEffect, `action == Pharos::Action::"send_external"`, one, another},
		{anyEffect, `true`, one, chat},
		{anyEffect, `resource == Pharos::Target::"files.example.net"`, one, another},
		{anyEffect, `resource.kind == "domain"`, one, another},
		{anyEffect, `resource.value == "files.example.net"`, one, another},
		{anyEffect, `resource.labels == ["personal_data"]`, one, another},
		{anyEffect, `context.labels == ["confidential"]`, one, another},
		{anyEffect, `context.finding_categories == ["hidden_code"]`, one, another},
		{anyEffect, `context.degraded`, one, another},
		{anyEffect, `context.connector == "sdk"`, one, another},
		{anyEffect, `context.agent_product == "helper"`, one, another},
		{anyEffect, `context.certainty == "partial"`, one, another},
		{anyEffect, `context.tool_kind == "mcp_tool"`, one, another},
		{anyEffect, `context.tool_name == "send"`, one, another},
		{anyEffect, `context has mcp_server && context.mcp_server == "mail"`, one, another},
		{submitPrompt, `true`, chat, one},
		{submitPrompt, `principal in Pharos::Group::"hr" && context.degraded && context.connector == "sdk" && context.agent_product == "helper"`, chat, one},
		{submitPrompt, `resource.kind == "prompt" && resource.value == "" && resource.labels == ["secret"]`, chat, one},
		{submitPrompt, `context.labels == ["confidential", "secret"]`, chat, one},
		{submitPrompt, `true`, chat, result},
		{anyEffect, `true`, one, result},
		{receiveResult, `true`, result, one},
		{receiveResult, `true`, result, chat},
		{receiveResult, `resource.kind == "tool" && resource.value == "mail/send" && resource.labels == ["secret"]`, result, one},
		{receiveResult, `context.labels == ["confidential", "secret"] && context.finding_categories == ["secret"] && !context.degraded`, result, one},
		{receiveResult, `context.tool_kind == "mcp_tool" && context.tool_name == "send" && context has mcp_server && context.mcp_server == "mail"`, result, one},
	}
	for _, test := range cases {
		t.Run(test.condition, func(t *testing.T) {
			made := engine(t, policy("allow", "", permitAll),
				policy("a", message, "forbid (principal, "+test.scope+", resource) when { "+test.condition+" };"))
			if got := made.Decide(test.stops); got.Decision != "deny" || got.ReasonCode != "policy" {
				t.Errorf("it did not stop what it asks about: %+v", got)
			}
			if got := made.Decide(test.lets); got.Decision != "allow" {
				t.Errorf("it stopped something else: %+v", got)
			}
		})
	}
}

func TestNonsenseIsDenied(t *testing.T) {
	made := engine(t, policy("allow", "", permitAll))
	unknown := func(change func(*Question)) Question {
		q := ask(effect("read"))
		change(&q)
		return q
	}
	cases := map[string]Question{
		"no effect":              ask(),
		"unknown effect":         ask(effect("read"), effect("teleport")),
		"the group as an effect": ask(effect("any_effect")),
		"a message as an effect": ask(effect("submit_prompt")),
		"unknown certainty":      unknown(func(q *Question) { q.Effects[0].Certainty = "Exact" }),
		"unknown session label":  unknown(func(q *Question) { q.Labels = []string{"confidental"} }),
		"unknown target label":   ask(effect("write", "Secret")),
		"no tool":                unknown(func(q *Question) { q.Tool = nil }),
		"effect and message":     unknown(func(q *Question) { q.Prompt = &Prompt{} }),
		"message with a tool":    unknown(func(q *Question) { q.Prompt, q.Effects = &Prompt{}, nil }),
		"an answer as an effect": ask(effect("receive_result")),
		"effect and answer":      unknown(func(q *Question) { q.Result = &Result{} }),
		"an answer, no tool":     {Result: &Result{}},
		"answer and message":     {Result: &Result{}, Prompt: &Prompt{}},
		"unknown answer label":   unknown(func(q *Question) { q.Result, q.Effects = &Result{Labels: []string{"x"}}, nil }),
		"unknown message label":  {Prompt: &Prompt{Labels: []string{"x"}}},
		"empty question":         {},
	}
	for name, question := range cases {
		t.Run(name, func(t *testing.T) {
			got := made.Decide(question)
			if got.Decision != "deny" || got.ReasonCode != "unreadable_action" || !slices.Equal(got.Approvers, []string{"security"}) || got.Message == nil {
				t.Errorf("got %+v", got)
			}
		})
	}
	if got := made.Decide(askWith([]string{"secret", "x"}, effect("read"))); !slices.Equal(got.Labels, []string{"secret"}) {
		t.Errorf("the answer lists an unknown label: %v", got.Labels)
	}
	if got := made.Decide(Question{Prompt: &Prompt{}}); got.Decision != "allow" {
		t.Errorf("a plain message was not allowed: %+v", got)
	}
}

func TestWhatTheActionReadsCounts(t *testing.T) {
	made := builtIn(t)
	send := effect("send_external")
	cases := []struct {
		name     string
		question Question
		decision string
		labels   string
	}{
		{"sends nothing private", ask(effect("read"), send), "allow", ""},
		{"reads and sends in one command", ask(effect("read", "confidential"), send), "deny", "confidential"},
		{"in the other order", ask(send, effect("read", "confidential")), "deny", "confidential"},
		{"fetches and deletes in one command", ask(effect("fetch_external", "untrusted_content"), effect("delete")), "deny", "untrusted_content"},
		{"only writes to a private place", ask(effect("write", "confidential"), send), "allow", ""},
		{"the session read it earlier", askWith([]string{"secret", "secret"}, send), "deny", "secret"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := made.Decide(test.question)
			if got.Decision != test.decision || strings.Join(got.Labels, " ") != test.labels {
				t.Errorf("got %+v", got)
			}
		})
	}
}

func TestSilentPolicies(t *testing.T) {
	allow := policy("allow", "", permitAll)
	cases := []struct {
		name     string
		policies []contracts.Policy
		question Question
		want     string
	}{
		{"would block", []contracts.Policy{allow, silent(policy("s", message, forbidReads))}, ask(effect("read")), "s"},
		{"would block something else", []contracts.Policy{allow, silent(policy("s", message, forbidReads))}, ask(effect("write")), ""},
		{"already blocked", []contracts.Policy{allow, policy("b", message, forbidReads), silent(policy("s", message, forbidReads))}, ask(effect("read")), ""},
		{"approval becomes a block", []contracts.Policy{allow, approval("a", "", "read"), silent(policy("s", message, forbidReads))}, ask(effect("read")), "s"},
		{"one more approver", []contracts.Policy{allow, approval("a", "", "read"), silent(approval("s", `@approver("hr")`, "read"))}, ask(effect("read")), "s"},
		{"the same approver", []contracts.Policy{allow, approval("b", "", "read"), silent(approval("a", "", "read"))}, ask(effect("read")), ""},
		{"would show a notice", []contracts.Policy{allow, silent(policy("s", message, permitAll))}, ask(effect("read")), "s"},
		{"would allow", []contracts.Policy{silent(allow)}, ask(effect("read")), "allow"},
		{"would allow one of two effects", []contracts.Policy{approval("a", `@approver("self")`, "read"), silent(policy("s", "", `permit (principal, action == Pharos::Action::"write", resource);`))}, ask(effect("read"), effect("write")), "s"},
		{"broken", []contracts.Policy{allow, silent(broken("s"))}, ask(effect("delete")), "s"},
		{"each is tried alone", []contracts.Policy{allow, silent(policy("s2", message, forbidReads)), silent(policy("s1", message, forbidAll))}, ask(effect("read")), "s1 s2"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var enforced []contracts.Policy
			for _, p := range test.policies {
				if p.Mode == "enforce" {
					enforced = append(enforced, p)
				}
			}
			got := engine(t, test.policies...).Decide(test.question)
			if strings.Join(got.SilentPolicyIDs, " ") != test.want {
				t.Errorf("silent policies: %v, want %q", got.SilentPolicyIDs, test.want)
			}
			got.SilentPolicyIDs = []string{}
			if without := engine(t, enforced...).Decide(test.question); !reflect.DeepEqual(got, without) {
				t.Errorf("a silent policy changed the answer from %+v to %+v", without, got)
			}
		})
	}
}

// everyQuestion lists each combination that the built-in policies can tell apart.
func everyQuestion() []Question {
	names := []string{"confidential", "personal_data", "secret", "untrusted_content"}
	effects := []string{"read", "fetch_external", "write", "delete", "execute", "send_external", "install_package", "change_permissions", "change_persistence", "spend"}
	var questions []Question
	for bits := range 1 << len(names) {
		labels := []string{}
		for i, name := range names {
			if bits&(1<<i) != 0 {
				labels = append(labels, name)
			}
		}
		questions = append(questions,
			Question{UserID: "usr_local", Connector: "test", AgentProduct: "test", Labels: labels, Prompt: &Prompt{}},
			Question{UserID: "usr_local", Connector: "test", AgentProduct: "test", Prompt: &Prompt{Labels: labels}},
			Question{UserID: "usr_local", Connector: "test", AgentProduct: "test", Tool: &contracts.EventTool{Kind: "mcp_tool", Name: "x"}, Result: &Result{Labels: labels}})
		for _, name := range effects {
			for _, certainty := range []string{"exact", "partial", "unknown"} {
				one := effect(name)
				one.Certainty = certainty
				questions = append(questions, askWith(labels, one), askWith(labels, effect("read"), one))
			}
		}
	}
	return questions
}

func TestSameAnswerInAnyOrder(t *testing.T) {
	policies, err := BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	policies = append(policies, approval("zz.one", `@approver("hr")`, "send_external"), approval("aa.two", `@approver("finance")`, "send_external"),
		policy("notice", message, permitAll), broken("broken"), silent(policy("quiet.one", message, forbidAll)), silent(policy("quiet.two", message, forbidReads)))
	questions := []Question{
		askWith([]string{"confidential"}, effect("send_external"), effect("read")),
		askWith([]string{"untrusted_content"}, effect("delete"), effect("write")),
		ask(effect("write"), effect("read")),
		{Prompt: &Prompt{Labels: []string{"secret"}}},
	}
	var want []Answer
	for _, question := range questions {
		want = append(want, engine(t, policies...).Decide(question))
	}
	random := rand.New(rand.NewPCG(1, 2)) // a fixed start, so a failure can be repeated
	for range 1000 {
		random.Shuffle(len(policies), func(i, j int) { policies[i], policies[j] = policies[j], policies[i] })
		made := engine(t, policies...)
		for i, question := range questions {
			effects := slices.Clone(question.Effects)
			random.Shuffle(len(effects), func(i, j int) { effects[i], effects[j] = effects[j], effects[i] })
			question.Effects = effects
			if got := made.Decide(question); !reflect.DeepEqual(got, want[i]) {
				t.Fatalf("question %d: got %+v, first answer was %+v", i, got, want[i])
			}
		}
	}
}

func TestManyQuestionsAtOnce(t *testing.T) {
	made := builtIn(t, silent(policy("quiet", message, forbidReads)))
	questions := everyQuestion()
	var want []Answer
	for _, question := range questions {
		want = append(want, made.Decide(question))
	}
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			for i, question := range questions {
				if got := made.Decide(question); !reflect.DeepEqual(got, want[i]) {
					t.Errorf("got %+v, want %+v", got, want[i])
					return
				}
			}
		})
	}
	group.Wait()
}

// How strict an answer is: allow, notice, transform, approval, block.
func strictnessOf(answer Answer) int {
	switch {
	case answer.Decision == "deny" && answer.Approvers == nil:
		return 4
	case answer.Decision == "deny":
		return 3
	case answer.Decision == "transform":
		return 2
	case answer.Message != nil:
		return 1
	}
	return 0
}

func TestOneMoreForbidNeverLoosens(t *testing.T) {
	before := builtIn(t)
	for _, onDeny := range []string{"block", "ask_approval", "redact"} {
		after := builtIn(t, policy("extra", message+` @on_deny("`+onDeny+`")`,
			`forbid (principal, action, resource) when { context.labels.contains("personal_data") };`))
		for _, question := range everyQuestion() {
			if a, b := before.Decide(question), after.Decide(question); strictnessOf(b) < strictnessOf(a) {
				t.Fatalf("%s: %+v became %+v for %+v", onDeny, a, b, question)
			}
		}
	}
}

func TestPoliciesKnowEveryEffect(t *testing.T) {
	data, err := os.ReadFile(root + "contracts/schemas/common.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var common struct {
		Defs map[string]struct {
			Enum []string `json:"enum"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(data, &common); err != nil {
		t.Fatal(err)
	}
	want := append([]string{"submit_prompt", "receive_result", "any_effect"}, common.Defs["effect_type"].Enum...)
	var have []string
	for id := range engine(t).actions {
		have = append(have, string(id.ID))
	}
	slices.Sort(want)
	slices.Sort(have)
	if len(want) != 13 || !slices.Equal(want, have) {
		t.Errorf("contract: %v\npolicies: %v", want, have)
	}
}

func TestRecentEffectsCount(t *testing.T) {
	e := builtIn(t)
	for name, c := range map[string]struct {
		recent  map[string]int64
		effects int
		want    string
	}{
		"nothing before":           {nil, 1, "allow"},
		"exactly the limit":        {map[string]int64{"delete": 19}, 1, "allow"},
		"one more":                 {map[string]int64{"delete": 20}, 1, "deny"},
		"together with this one":   {map[string]int64{"delete": 15}, 6, "deny"},
		"other effects":            {map[string]int64{"write": 500}, 1, "allow"},
		"a number that is not one": {map[string]int64{"delete": -500}, 21, "deny"},
	} {
		var effects []contracts.Effect
		for range c.effects {
			effects = append(effects, effect("delete"))
		}
		q := ask(effects...)
		q.Recent = c.recent
		got := e.Decide(q)
		if got.Decision != c.want || c.want == "deny" && !slices.Equal(got.PolicyIDs, []string{"limit.many_deletes"}) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	read := effect("read")
	q := ask(read)
	q.Recent = map[string]int64{"delete": 100}
	if got := e.Decide(q); got.Decision != "allow" {
		t.Errorf("reading after many deletes: %+v", got)
	}
}
