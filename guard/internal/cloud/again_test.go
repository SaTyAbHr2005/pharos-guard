package cloud

import (
	"slices"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/again"
	vendor "github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/claudeenterprise"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
)

// sets are policies that differ in everything that a policy can ask about here.
func sets(t *testing.T) map[string][]contracts.Policy {
	t.Helper()
	ours := builtIn(t)
	one := func(id, notes, rule string) contracts.Policy {
		return contracts.Policy{ID: id, Mode: "enforce", Cedar: `@id("` + id + `") @title("x") ` + notes + ` @what("a") @why("b") @next("c") ` + rule}
	}
	with := func(more ...contracts.Policy) []contracts.Policy { return append(slices.Clone(ours), more...) }
	const effect = `forbid (principal, action in Pharos::Action::"any_effect", resource) `
	clean := one("x.clean", `@on_deny("redact")`, effect+`when { context.labels.contains("secret") };`)
	silent := one("x.silent", ``, `forbid (principal, action, resource);`)
	silent.Mode = "silent"
	return map[string][]contracts.Policy{
		"built-in":    ours,
		"clean":       with(clean, silent),
		"allows all":  {one("x.all", "", `permit (principal, action, resource);`)},
		"allows less": {one("x.reads", "", `permit (principal, action in [Pharos::Action::"read", Pharos::Action::"submit_prompt"], resource);`)},
		"broken":      with(one("x.broken", "", effect+`when { context.recent.delete + 9223372036854775807 == 2 };`)),
		"clean all":   with(one("x.any", `@on_deny("redact")`, `forbid (principal, action, resource) when { context.finding_categories.contains("secret") || context.labels.contains("personal_data") };`)),
		"groups": with(
			one("x.words", `@on_deny("ask_approval")`, `forbid (principal, action == Pharos::Action::"submit_prompt", resource) when { context.labels.contains("confidential") };`),
			one("x.answers", ``, `forbid (principal, action == Pharos::Action::"receive_result", resource == Pharos::Target::"mcp.crm.example.com/list");`),
			one("x.finance", `@on_deny("ask_approval") @approver("finance")`, `forbid (principal in Pharos::Group::"finance", action == Pharos::Action::"delete", resource);`)),
		"for a connector": with(one("x.agent", `@on_deny("ask_approval") @approver("self")`, `forbid (principal, action, resource) when { context.connector == "claude_enterprise" && context.agent_product == "claude_ai" };`)),
		"no degraded":     with(one("x.degraded", ``, `forbid (principal, action, resource) when { context.degraded };`)),
		"few deletes":     with(one("x.few", `@on_deny("ask_approval") @approver("ops")`, `forbid (principal, action == Pharos::Action::"delete", resource) when { context.recent.delete > 1 || context.recent.read > 0 };`)),
		"certain":         with(one("x.sure", ``, effect+`when { context.certainty != "exact" || context has mcp_server };`)),
	}
}

// did reads from the last decision what package again says about an event.
func did(one *unit) again.Answer {
	found := again.Answer{Outcome: "block", Approvers: []string{}, PolicyIDs: one.verdict.PolicyIDs}
	switch {
	case one.verdict.Decision == "allow":
		found.Outcome = "allow"
	case one.event.Enforcement != nil && *one.event.Enforcement == "downgraded" && one.answer.Approvers == nil:
		found.Outcome = "clean"
	case one.answer.Approvers == nil || one.answer.ReasonCode == "degraded":
	case slices.Equal(one.answer.Approvers, []string{"self"}):
		found.Outcome, found.Approvers = "ask_person", one.answer.Approvers
	default:
		found.Outcome, found.Approvers = "ask_others", one.answer.Approvers
	}
	return found
}

// A test of a change asks what other policies would have said. So a core with each set
// gets the same request, and what the first one recorded, decided again with the
// policies of the second one, has to be what the second one really did.
func TestDecidingAgainIsWhatTheCloudDoes(t *testing.T) {
	list, find, page := crm("c1", "list", `{}`), crm("c2", "find", `{}`), crm("c3", "page", `{}`)
	drop, mail := crm("c4", "drop", `{}`), crm("c5", "mail", `{"text":"hi"}`)
	compared, usual := 0, sets(t)["built-in"]
	for name, c := range map[string]struct {
		before []*contracts.Tool // that ran in this session
		kind   string
		parts  []vendor.Part
		away   bool // the detectors
		skips  bool // the event cannot say what the policies were asked
	}{
		"a message":                 {kind: "prompt", parts: []vendor.Part{says("hello")}},
		"a message with a key":      {kind: "prompt", parts: []vendor.Part{says("x " + secret)}},
		"a key after private data":  {kind: "prompt", before: []*contracts.Tool{find}, parts: []vendor.Part{says("x " + secret)}},
		"personal data in words":    {kind: "prompt", parts: []vendor.Part{says("personal_data")}},
		"no detectors":              {kind: "prompt", parts: []vendor.Part{says("hello")}, away: true},
		"a file":                    {kind: "file", parts: []vendor.Part{{Kind: "file", FileName: "hr/pay.csv", Text: "x"}}},
		"a file with a key":         {kind: "file", parts: []vendor.Part{{Kind: "file", FileName: "hr/pay.csv", Text: secret}}},
		"an answer":                 {kind: "prompt", parts: []vendor.Part{gets(list, "x")}},
		"an answer with a key":      {kind: "prompt", parts: []vendor.Part{gets(list, secret)}},
		"an answer with both":       {kind: "prompt", parts: []vendor.Part{gets(find, "personal_data "+secret)}},
		"an answer, no detectors":   {kind: "prompt", parts: []vendor.Part{gets(list, "x "+secret)}, away: true},
		"reading":                   {kind: "tool_call", parts: []vendor.Part{uses(list)}},
		"reading private data":      {kind: "tool_call", parts: []vendor.Part{uses(find)}},
		"a delete":                  {kind: "tool_call", parts: []vendor.Part{uses(drop)}},
		"a delete after outside":    {kind: "tool_call", before: []*contracts.Tool{page}, parts: []vendor.Part{uses(drop)}},
		"a delete after others":     {kind: "tool_call", before: []*contracts.Tool{drop, drop, list}, parts: []vendor.Part{uses(drop)}},
		"sending after private":     {kind: "tool_call", before: []*contracts.Tool{find}, parts: []vendor.Part{uses(mail)}},
		"sending after both":        {kind: "tool_call", before: []*contracts.Tool{find, page}, parts: []vendor.Part{uses(mail)}},
		"a tool that nobody knows":  {kind: "tool_call", parts: []vendor.Part{uses(crm("c6", "strange", `{"a":"`+secret+`"}`))}},
		"a key in the input":        {kind: "tool_call", parts: []vendor.Part{uses(crm("c7", "drop", `{"a":"`+secret+`"}`))}},
		"a key, sent":               {kind: "tool_call", before: []*contracts.Tool{find}, parts: []vendor.Part{uses(crm("c8", "mail", `{"a":"`+secret+`"}`))}},
		"a key as a name":           {kind: "tool_call", parts: []vendor.Part{uses(shellTool("c9", "touch "+secret))}, skips: true},
		"a command":                 {kind: "tool_call", parts: []vendor.Part{uses(shellTool("d1", "cat hr/pay.csv notes.txt"))}},
		"a command, no detectors":   {kind: "tool_call", parts: []vendor.Part{uses(shellTool("d2", "pip install requests # "+secret))}, away: true},
		"an install":                {kind: "tool_call", parts: []vendor.Part{uses(shellTool("d3", "pip install package_risk"))}},
		"a command nobody can read": {kind: "tool_call", parts: []vendor.Part{uses(shellTool("d4", `eval "$(cat x)"`))}},
	} {
		type done struct {
			event contracts.Event
			want  again.Answer
		}
		all, engines := map[string]done{}, map[string]*decision.Engine{}
		for set, policies := range sets(t) {
			s := start(t)
			for _, tool := range c.before {
				if got := s.send(t, "tool_call", uses(tool)); !got.Allow {
					t.Fatalf("%s: %+v", name, got)
				}
			}
			s.news()
			now, err := makeRules(policies, settings(), 2)
			if err != nil {
				t.Fatal(err)
			}
			s.company(s.tenant).now, engines[set] = now, now.engine
			s.server.away = c.away
			a := s.newAsking(s.tenant, s.frame(c.kind, c.parts...), now)
			if a.session, err = s.sessionID(s.tenant, a.frame); err != nil {
				t.Fatal(err)
			}
			if _, err := a.decide(t.Context()); err != nil {
				t.Fatal(err)
			}
			if events := s.news(); len(events) == 1 {
				all[set] = done{events[0], did(a.units[0])}
			} else {
				t.Fatalf("%s, %s: %d events", name, set, len(events))
			}
		}
		for first, one := range all {
			if kind := again.KindOf(one.event); kind != again.Asked {
				if !(kind == again.Unknown && c.skips) {
					t.Errorf("%s, %s: the kind is %d", name, first, kind)
				}
				continue
			}
			for second, other := range all {
				compared++
				got, err := again.Decide(engines[second], one.event)
				if err != nil || got.Outcome != other.want.Outcome || !slices.Equal(got.Approvers, other.want.Approvers) || !slices.Equal(got.PolicyIDs, other.want.PolicyIDs) {
					t.Errorf("%s, recorded with %q, again with %q: %+v, but it was %+v, %v", name, first, second, got, other.want, err)
				}
			}
		}
	}
	if compared < 2000 || len(usual) == 0 {
		t.Errorf("only %d comparisons", compared)
	}
}

// An answer that goes through has a verdict only for the silent policies.
func TestSilentPolicies(t *testing.T) {
	silent := contracts.Policy{ID: "x.silent", Mode: "silent", Cedar: `@id("x.silent") @title("x") @what("a") @why("b") @next("c") forbid (principal, action, resource);`}
	s := start(t, silent)
	list := crm("c1", "list", `{}`)
	s.send(t, "prompt", says("hello"), gets(list, "x"))
	s.send(t, "tool_call", uses(list))
	events := s.news()
	if len(events) != 3 {
		t.Fatal(len(events))
	}
	for _, one := range events {
		if one.Verdict == nil || one.Verdict.Decision != "allow" || !slices.Equal(one.Verdict.SilentPolicyIDs, []string{"x.silent"}) {
			t.Errorf("%s: %+v", one.EventType, one.Verdict)
		}
	}
}
