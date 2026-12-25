package decision

import (
	"encoding/json/v2"
	"os"
	"slices"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

func TestRiskRule(t *testing.T) {
	effect := func(kind, certainty string) contracts.Effect {
		return contracts.Effect{Type: kind, Certainty: certainty}
	}
	for name, test := range map[string]struct {
		effects []contracts.Effect
		want    string
	}{
		"read":                   {[]contracts.Effect{effect("read", "exact")}, "allow"},
		"fetch":                  {[]contracts.Effect{effect("fetch_external", "partial")}, "allow"},
		"read that is not clear": {[]contracts.Effect{effect("read", "unknown")}, "deny"},
		"read, then delete":      {[]contracts.Effect{effect("read", "exact"), effect("delete", "exact")}, "deny"},
		"write":                  {[]contracts.Effect{effect("write", "exact")}, "deny"},
		"execute":                {[]contracts.Effect{effect("execute", "exact")}, "deny"},
		"a type nobody knows":    {[]contracts.Effect{effect("dance", "exact")}, "deny"},
		"no effect at all":       {nil, "deny"},
	} {
		answer := RiskRule(test.effects, nil)
		if answer.Decision != test.want || answer.ReasonCode != "degraded" || answer.Message == nil {
			t.Errorf("%s: got %s (%s)", name, answer.Decision, answer.ReasonCode)
		}
		if possible := answer.Approvers != nil; possible != (test.want == "deny") {
			t.Errorf("%s: approval possible is %v", name, possible)
		}
	}
}

func TestStricter(t *testing.T) {
	message := &contracts.Message{}
	order := []Answer{ // from loosest to strictest
		{Decision: "allow"},
		{Decision: "allow", Message: message},
		{Decision: "transform"},
		{Decision: "deny", Approvers: []string{"security"}},
		{Decision: "deny"},
	}
	for i, first := range order {
		for j, second := range order {
			want := order[max(i, j)]
			for _, got := range []Answer{Stricter(first, second), Stricter(second, first)} {
				if got.Decision != want.Decision || !slices.Equal(got.Approvers, want.Approvers) || (got.Message == nil) != (want.Message == nil) {
					t.Errorf("%d and %d: got %+v", i, j, got)
				}
			}
		}
	}
}

// The engine says these texts, and the English file is where they are translated
// from. A text that differs would stay English for everybody.
func TestFixedTextsAreInTheFile(t *testing.T) {
	data, err := os.ReadFile("../words/en.json")
	if err != nil {
		t.Fatal(err)
	}
	type entry struct {
		contracts.Message
		Alone string `json:"alone"`
	}
	var file struct {
		Fixed map[string]entry `json:"fixed"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	asks := []string{"no_matching_policy", "unreadable_action"}
	for key, message := range map[string]contracts.Message{
		"policy_error": policyError, "no_matching_policy": *noMatch.message, "unreadable_action": unreadable,
		"self_protection": selfProtection, "degraded_deny": degradedDeny, "degraded_notice": degradedNotice,
		"not_running_deny": notRunningDeny, "not_running_notice": notRunningNotice, "secret_in_message": secretInMessage,
		"secret_in_result": secretInResult, "unchecked_result": uncheckedResult, "approval_rejected": rejected, "stopped": stopped,
	} {
		if file.Fixed[key].Message != message {
			t.Errorf("%s: the file says %q, the engine %q", key, file.Fixed[key].Message, message)
		}
		if (file.Fixed[key].Alone != "") != slices.Contains(asks, key) {
			t.Errorf("%s: alone is %q", key, file.Fixed[key].Alone)
		}
	}
}
