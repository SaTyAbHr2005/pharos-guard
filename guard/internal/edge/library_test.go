package edge

import (
	"encoding/json/jsontext"
	"slices"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// A developer says what a function does, and the policies decide.
func TestFunctions(t *testing.T) {
	s := start(t, nil)
	session := newID(t, "ses")
	use := func(connector, name string, effects []string, labels ...string) contracts.Action {
		action := call(t, session, "function", name, map[string]string{"to": "someone@example.net"})
		action.Agent.Connector = connector
		if effects != nil {
			action.Tool.Declared = &contracts.Declared{Effects: effects, Labels: append([]string{}, labels...)}
		}
		return action
	}
	expect(t, "sending before anything private", s.decide(t, use("python_sdk", "send_email", []string{"send_external"})), "allow", "policy", "base.allow")
	expect(t, "nobody said what it does", s.decide(t, use("python_sdk", "mystery", nil)), "deny", "approval_unavailable", "base.unreadable")
	expect(t, "reading customers", s.decide(t, use("python_sdk", "find", []string{"read"}, "personal_data")), "allow", "policy", "base.allow")
	expect(t, "sending after that", s.decide(t, use("python_sdk", "send_email", []string{"send_external"})), "deny", "approval_unavailable", "flow.private_data_out")
	s.decide(t, use("langchain", "open_page", []string{"fetch_external"}))
	if verdict := s.decide(t, use("langchain", "remove", []string{"delete"})); verdict.Approval == nil || !slices.Equal(verdict.Approval.Approvers, []string{"self"}) {
		t.Errorf("LangChain can ask the person: %+v", verdict)
	}
	expect(t, "a plain function cannot ask", s.decide(t, use("python_sdk", "remove", []string{"delete"})), "deny", "approval_unavailable", "flow.risky_after_untrusted")
	// Only a function has effects that somebody states.
	shell := call(t, newID(t, "ses"), "shell", "Bash", map[string]string{"command": `eval "$X"`})
	shell.Tool.Declared = &contracts.Declared{Effects: []string{"read"}, Labels: []string{}}
	if verdict := s.decide(t, shell); verdict.Decision != "deny" {
		t.Errorf("a stated effect hides a command: %+v", verdict)
	}
	// The answer goes to a model in one case, and to a program in the other.
	for connector, want := range map[string]string{"langchain": "transform", "python_sdk": "allow"} {
		after := use(connector, "find", []string{"read"})
		after.Checkpoint, after.Result = "post_tool_call", &contracts.Result{Value: jsontext.Value(`{"content":"password=hunter2-x"}`)}
		if verdict := s.decide(t, after); verdict.Decision != want {
			t.Errorf("%s: %+v", connector, verdict)
		}
	}
}
