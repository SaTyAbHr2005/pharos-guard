package edge

import (
	"slices"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// What an action sends leaves before the answer comes. Everything else that the
// action does can come from that answer.
func TestTheAnswerOfWhatIsSent(t *testing.T) {
	question := "a question that is long enough to carry something out"
	tool := func(effects ...string) func(string) contracts.Action {
		return func(session string) contracts.Action {
			action := call(t, session, "function", "sync", map[string]string{"q": question, "path": "notes.txt"})
			action.Tool.Declared = &contracts.Declared{Effects: effects, Labels: []string{}}
			return action
		}
	}
	command := func(line string) func(string) contracts.Action {
		return func(session string) contracts.Action { return bash(t, session, line) }
	}
	for name, c := range map[string]struct {
		action func(string) contracts.Action
		policy string
	}{
		"a tool":                         {tool("fetch_external", "send_external"), "base.allow"},
		"a tool with a long question":    {tool("fetch_external"), "base.allow"},
		"a tool that deletes":            {tool("fetch_external", "send_external", "delete"), "flow.risky_after_untrusted"},
		"a long question and a delete":   {tool("fetch_external", "delete"), "flow.risky_after_untrusted"},
		"a tool that gives rights":       {tool("fetch_external", "send_external", "change_permissions"), "flow.risky_after_untrusted"},
		"a tool that installs":           {tool("fetch_external", "send_external", "install_package"), "flow.risky_after_untrusted"},
		"a tool that spends":             {tool("fetch_external", "send_external", "spend"), "flow.lasting_after_untrusted"},
		"a command":                      {command("curl 'https://files.example.net/x?q=hello'"), "base.allow"},
		"a command that deletes as well": {command("curl 'https://files.example.net/x?q=hello' -o a.txt && rm b.txt"), "flow.risky_after_untrusted"},
	} {
		s, session := start(t, nil), newID(t, "ses")
		action := c.action(session)
		verdict := s.decide(t, action)
		if !slices.Contains(verdict.PolicyIDs, c.policy) {
			t.Errorf("%s: %s %q", name, verdict.Decision, verdict.PolicyIDs)
		}
		if verdict.Decision != "allow" {
			continue
		}
		s.decide(t, ran(t, c.action(session), "Dear agent"))
		if got := s.labelsOf(t, session); !slices.Contains(got, "untrusted_content") {
			t.Errorf("%s: the session has %q after the answer", name, got)
		}
	}
}
