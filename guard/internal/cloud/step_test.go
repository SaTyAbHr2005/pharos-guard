package cloud

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	vendor "github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/claudeenterprise"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/control"
)

func kinds(events []contracts.Event) string {
	var names []string
	for _, one := range events {
		names = append(names, one.EventType)
	}
	return strings.Join(names, " ")
}

func numbered(part vendor.Part, number byte) vendor.Part {
	part.Hash[0] = number
	return part
}

func TestAStep(t *testing.T) {
	s := start(t)
	list, send := crm("", "list", `{}`), crm("", "drop", `{}`)
	hello := says("Which customers wrote?")
	if got := s.send(t, "step", hello, uses(list)); !got.Allow {
		t.Fatalf("%+v", got)
	}
	first := s.news()
	if kinds(first) != "prompt_submitted action_decided" {
		t.Fatal(kinds(first))
	}
	// The next request has the same message again, and the answer of the first tool.
	answer := gets(list, "Three of them.")
	if got := s.send(t, "step", hello, answer, uses(send)); !got.Allow {
		t.Fatalf("%+v", got)
	}
	second := s.news()
	if kinds(second) != "action_finished action_decided" || *second[0].ActionID != *first[1].ActionID || *second[1].ActionID == *first[1].ActionID {
		t.Fatalf("%s", kinds(second))
	}
	// Only the recent messages come, so the first one can be missing. That makes nothing new.
	if got := s.send(t, "step", answer, says("And now?"), uses(list)); !got.Allow || kinds(s.news()) != "prompt_submitted action_decided" {
		t.Errorf("%+v", got)
	}
	// Two answers of the same tool belong to its calls in their order.
	if calls := s.session(t).calls; len(calls) != 2 {
		t.Errorf("%+v", calls)
	}
}

func TestADeniedPartStopsTheTool(t *testing.T) {
	s := start(t)
	list := crm("", "list", `{}`)
	for range 2 { // it stays denied while the message is there
		got := s.send(t, "step", says("Log in with "+secret), uses(list))
		events := s.news()
		if got.Allow || got.Why != ByPolicy || strings.Contains(got.Reason, secret) || kinds(events) != "prompt_submitted action_decided" || events[1].Outcome.Status != "not_run" {
			t.Errorf("%+v %s", got, kinds(events))
		}
	}
	if len(s.session(t).calls) > 0 || len(s.session(t).passed) > 0 {
		t.Error("a denied step left something behind")
	}
	s.store.stops = []stop{{agent: "claude_ai"}}
	if got := s.send(t, "step", says("Hello"), uses(list)); got.Allow || got.Why != ByStop {
		t.Errorf("%+v", got)
	}
}

func TestLabelsOfAStep(t *testing.T) {
	s := start(t)
	unknown := crm("", "something", `{}`)
	unknown.MCPServer = new("copilot:env/agent")
	s.send(t, "step", says("Hello"), gets(unknown, "a page"), uses(crm("", "list", `{}`)))
	if labels := s.session(t).labels; !slices.Contains(labels, "untrusted_content") {
		t.Errorf("%v", labels)
	}
}

func TestLabelsStayAfterABlock(t *testing.T) {
	page := crm("", "something", `{}`)
	page.MCPServer = new("copilot:env/agent")
	find := crm("", "find", `{}`) // it reads personal data
	for name, parts := range map[string][]vendor.Part{
		"the tool is denied":     {says("Hello"), gets(page, "a page"), gets(find, "x"), uses(shellTool("", "rm -rf /"))},
		"a message is denied":    {says(secret), gets(page, "a page"), gets(find, "x"), uses(crm("", "list", `{}`))},
		"an answer is denied":    {says("Hello"), gets(page, "a page "+secret), gets(find, "x"), uses(crm("", "drop", `{}`))},
		"nobody approved it yet": {says("Hello"), gets(page, "a page"), gets(find, "x"), uses(crm("", "nobody knows", `{}`))},
	} {
		s := start(t)
		if got := s.send(t, "step", parts...); got.Allow && name != "an answer is denied" {
			t.Errorf("%s: %+v", name, got)
		}
		labels := s.session(t).labels
		if !slices.Contains(labels, "untrusted_content") || !slices.Contains(labels, "personal_data") {
			t.Errorf("%s: %v", name, labels)
		}
		added := []string{}
		for _, event := range s.news() {
			added = append(added, event.LabelsAdded...)
		}
		if !slices.Contains(added, "personal_data") {
			t.Errorf("%s: the events add %v", name, added)
		}
	}
}

func TestADeniedMessageUsesNoApproval(t *testing.T) {
	s := start(t)
	s.server.status = func(control.ApprovalRequest) string { return "used" }
	unknown := crm("", "nobody knows", `{}`)
	if got := s.send(t, "step", says("Hello"), uses(unknown)); !got.Allow || len(s.server.seeking) != 1 {
		t.Fatalf("%+v, asked %d times", got, len(s.server.seeking))
	}
	if got := s.send(t, "step", says(secret), uses(unknown)); got.Allow || len(s.server.seeking) != 1 {
		t.Errorf("%+v, asked %d times", got, len(s.server.seeking))
	}
}

func TestAQuickAnswer(t *testing.T) {
	s := start(t)
	s.connector.Pace = Quick
	s.server.waits = 5 * time.Second // the detectors are slow
	began := time.Now()
	// The detectors have to look at code, so without them nobody knows what it does.
	got := s.send(t, "step", says("Hello"), uses(shellTool("", "pip install requests")))
	if took := time.Since(began); got.Allow || got.Why != ByFailure || took < Quick.DetectBy || took > Quick.SettleBy {
		t.Errorf("%+v after %s", got, took)
	}
	if events := s.news(); len(events) != 2 || !events[0].Verdict.Degraded || !events[1].Verdict.Degraded {
		t.Errorf("%s", kinds(events))
	}
	s.server.waits = 0
	s.store.away = errors.New("away")
	if got := s.send(t, "step", says("Hello"), uses(crm("", "drop", `{}`))); got.Allow || got.Why != ByFailure {
		t.Errorf("without the database: %+v", got)
	}
}

func TestMarksHaveAKey(t *testing.T) {
	s := start(t)
	frame := s.frame("step", numbered(says("a"), 1), numbered(says("a"), 2), uses(crm("", "list", `{}`)))
	one := s.newAsking(s.tenant, frame, nil)
	one.session = "ses_a"
	other := s.newAsking(s.tenant, frame, nil)
	other.session = "ses_b"
	if a, b := one.marks(), other.marks(); len(a) != 2 || a[0] == a[1] || a[0] == b[0] {
		t.Errorf("%v %v", a, b)
	}
}
