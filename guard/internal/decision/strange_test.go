package decision

import (
	"slices"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// Conditions that are right, wrong or strange.
var conditions = []string{
	`true`, `false`, `1 == 1`, `true || 1`, `context.degraded && 1`, `if true then "a" else 1`,
	`context.degraded`, `!context.degraded`, `context.degraded == "yes"`, `context.degraded == true`,
	`context.labels`, `context.labels.contains("secret")`, `context.labels.contains(1)`, `context.lables.contains("secret")`,
	`context.labels.containsAny(["secret", "x"])`, `context.labels.containsAny(["secret", 1])`, `context.labels.containsAny([])`,
	`context.labels.containsAll(context.finding_categories)`, `context.labels.isEmpty()`, `context.labels == ["secret"]`,
	`context.labels.contains(resource.value)`, `context.labels like "secret"`, `context["labels"].contains("secret")`,
	`context.certainty == "exact"`, `context.certanty == "exact"`, `context has certainty`, `context has certainty && context.certainty == "exact"`,
	`context.mcp_server == "mail"`, `context has mcp_server`, `context has mcp_server && context.mcp_server == "mail"`,
	`context has mcp_server || context.mcp_server == "mail"`, `!(context has mcp_server) || context.mcp_server == "mail"`,
	`if context has mcp_server then context.mcp_server == "mail" else false`, `context has nothing`, `context == {}`,
	`resource.kind == "path"`, `resource.kind == 1`, `resource.size > 3`, `resource has size`, `resource.value like "C:/*"`, `resource.value like "*\**"`,
	`resource.labels.contains("secret") && context.labels.contains("secret")`, `resource == Pharos::Target::"x"`, `resource is Pharos::Target`, `resource is Pharos::User`,
	`principal in Pharos::Group::"hr"`, `principal in [Pharos::Group::"hr", Pharos::Group::"it"]`, `principal in resource`, `resource in Pharos::Group::"hr"`,
	`principal == resource`, `principal == Pharos::User::"x"`, `principal == Pharos::Admin::"x"`, `principal == Pharos::Group::"x"`, `principal is Pharos::User`, `principal is Pharos::Group`,
	`principal.name == "x"`, `principal has name`, `principal.hasTag("x")`, `principal.getTag("x") == "y"`,
	`action == Pharos::Action::"read"`, `action == Pharos::Action::"raed"`, `action in Pharos::Action::"any_effect"`, `action in [Pharos::Action::"read", Pharos::Action::"write"]`,
	`1 + 2 == 3`, `1 + "a" == 3`, `1 < "a"`, `-1 < 0`, `9223372036854775807 + 1 == 0`, `9223372036854775808 == 0`, `2 * 3 == 6`, `"a" == 1`,
	`ip("10.0.0.1").isLoopback()`, `ip(resource.value).isLoopback()`, `ip("nonsense").isLoopback()`, `decimal("1.5").lessThan(decimal("2.0"))`, `decimal("1.55555") == decimal("1.0")`,
	`datetime("2026-12-23") < datetime("2027-01-01")`, `duration("1h") < duration("1d")`,
	`{"a": 1}.a == 1`, `{"a": 1}.b == 1`, `{"a": 1} has a`, `[1, "a"].contains(1)`, `[[1]].contains([1])`, `unknownFunction(1)`, `resource.unknownMethod()`,
}

// FuzzPolicies puts strange conditions into a policy. The loader must refuse them,
// or the policy must lead to a complete answer. This searches for new problems:
//
//	go test -run=NONE -fuzz=FuzzPolicies -fuzztime=1m -fuzzminimizetime=10x ./internal/decision
func FuzzPolicies(f *testing.F) {
	for _, condition := range conditions {
		f.Add(condition)
	}
	server := "mail"
	question := ask(effect("read", "secret"), effect("send_external"))
	question.Tool.MCPServer = &server
	f.Fuzz(func(t *testing.T, condition string) {
		made, err := New([]contracts.Policy{policy("allow", "", permitAll), when(condition)})
		if err != nil {
			return
		}
		got := made.Decide(question)
		switch {
		case got.Decision == "allow" && got.ReasonCode == "policy" && slices.Equal(got.PolicyIDs, []string{"allow"}):
		case got.Decision == "deny" && got.ReasonCode == "policy" && slices.Equal(got.PolicyIDs, []string{"a"}) && got.Message != nil:
		case got.Decision == "deny" && got.ReasonCode == "policy_error" && slices.Equal(got.PolicyIDs, []string{"a"}) && got.Message != nil:
		default:
			t.Errorf("got %+v", got)
		}
	})
}
