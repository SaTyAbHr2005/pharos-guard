package decision

import (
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
