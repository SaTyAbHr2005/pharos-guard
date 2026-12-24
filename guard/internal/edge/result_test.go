package edge

import (
	"encoding/json/jsontext"
	"slices"
	"strings"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/mcpgateway"
)

// The gateway can still hold back the answer of a tool. A hook cannot.
func TestResultsForTheGateway(t *testing.T) {
	secret := jsontext.Value(`{"content":[{"type":"text","text":"my password=hunter2-x"}]}`)
	plain := jsontext.Value(`{"content":[{"type":"text","text":"hello"}]}`)
	deep := jsontext.Value(strings.Repeat("[", 100) + strings.Repeat("]", 100)) // more levels than the detector reads
	block := func(files *local.Files) {
		files.Policies = append(files.Policies, contracts.Policy{ID: "x.no", Mode: "enforce", Cedar: `@id("x.no") @title("x") @what("a") @why("b") @next("c")
forbid (principal, action == Pharos::Action::"receive_result", resource == Pharos::Target::"crm/export_contacts");`})
	}
	open := func(files *local.Files) {
		files.Policies = slices.DeleteFunc(files.Policies, func(p contracts.Policy) bool { return p.ID == "result.no_secrets" })
	}
	for name, test := range map[string]struct {
		connector string
		change    func(*local.Files)
		value     jsontext.Value
		decision  string
		policy    string
		label     bool // the session gets the label secret
	}{
		"plain":                      {mcpgateway.ID, nil, plain, "allow", "", false},
		"a secret":                   {mcpgateway.ID, nil, secret, "transform", "result.no_secrets", false},
		"a secret, without a policy": {mcpgateway.ID, open, secret, "allow", "", true},
		"a policy against it":        {mcpgateway.ID, block, plain, "deny", "x.no", false},
		"nobody saw it":              {mcpgateway.ID, nil, nil, "deny", "", false},
		"nobody can read it":         {mcpgateway.ID, nil, deep, "deny", "", false},
		"a hook, a secret":           {"codex", nil, secret, "allow", "", true},
		"a hook, nobody saw it":      {"codex", nil, nil, "allow", "", true},
	} {
		s, server := start(t, test.change), "crm"
		action := call(t, newID(t, "ses"), "mcp_tool", "export_contacts", map[string]string{})
		action.Tool.MCPServer, action.Checkpoint, action.Agent.Connector = &server, "post_tool_call", test.connector
		if test.value != nil {
			action.Result = &contracts.Result{Value: test.value}
		}
		verdict := s.decide(t, action)
		if verdict.Decision != test.decision || test.policy != "" && !slices.Contains(verdict.PolicyIDs, test.policy) {
			t.Errorf("%s: %+v", name, verdict)
		}
		if verdict.Decision == "transform" && (verdict.Transform.Target != "tool_result" || strings.Contains(string(verdict.Transform.Value), "hunter2") || !strings.Contains(string(verdict.Transform.Value), "[SECRET]")) {
			t.Errorf("%s: %s", name, verdict.Transform.Value)
		}
		labels, err := s.store.Labels(t.Context(), action.Session)
		if err != nil || slices.Contains(labels, "secret") != test.label {
			t.Errorf("%s: the labels are %v, %v", name, labels, err)
		}
		events, err := s.store.Events(t.Context(), 1)
		if err != nil || (events[0].Verdict != nil) != (test.decision != "allow") {
			t.Errorf("%s: the event is %+v, %v", name, events, err)
		}
	}
}
