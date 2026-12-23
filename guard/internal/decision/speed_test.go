package decision

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// Rules that a company could have. Each has a number, so that all are different.
var companyRules = []string{
	`forbid (principal, action == Pharos::Action::"send_external", resource) when { resource.value == "site%d.example.net" };`,
	`forbid (principal, action in Pharos::Action::"any_effect", resource) when { resource.value like "C:/company/team%d/*" };`,
	`forbid (principal, action in Pharos::Action::"any_effect", resource) when { context has mcp_server && context.mcp_server == "server%d" };`,
	`forbid (principal, action, resource) when { context.labels.contains("personal_data") } unless { principal in Pharos::Group::"team%d" };`,
}

// companyPolicies returns the built-in policies and as many others as needed.
func companyPolicies(b *testing.B, count int) []contracts.Policy {
	policies, err := BuiltIn()
	if err != nil {
		b.Fatal(err)
	}
	for i := len(policies); i < count; i++ {
		rule := fmt.Sprintf(companyRules[i%len(companyRules)], i)
		policies = append(policies, policy(fmt.Sprintf("company.rule_%d", i), message, rule))
	}
	return policies
}

// longCommand is one action that reads and writes files and then sends something.
func longCommand(effects int) Question {
	server := "mail"
	question := askWith([]string{"confidential"}, effect("send_external"))
	question.Tool.MCPServer = &server
	question.Groups = []string{"finance"}
	for i := 1; i < effects; i++ {
		next := effect([]string{"read", "write"}[i%2])
		next.Target.Value = fmt.Sprintf("C:/company/notes/%d.txt", i)
		question.Effects = append(question.Effects, next)
	}
	return question
}

func BenchmarkDecide(b *testing.B) {
	for _, count := range []int{10, 100, 1000} {
		for _, effects := range []int{1, 10} {
			b.Run(fmt.Sprintf("policies=%d/effects=%d", count, effects), func(b *testing.B) {
				made := engine(b, companyPolicies(b, count)...)
				question := longCommand(effects)
				measure(b, 200, func() { made.Decide(question) })
			})
		}
	}
}

// A silent policy that matches costs one more answer, so many of them are slow.
func BenchmarkSilent(b *testing.B) {
	for _, count := range []int{1, 10} {
		b.Run(fmt.Sprintf("policies=1000/effects=10/silent=%d", count), func(b *testing.B) {
			policies := companyPolicies(b, 1000)
			for i := range count {
				policies = append(policies, silent(policy(fmt.Sprintf("silent.rule_%d", i), message, forbidAll)))
			}
			made := engine(b, policies...)
			question := longCommand(10)
			measure(b, 200, func() { made.Decide(question) })
		})
	}
}

func BenchmarkLoad(b *testing.B) {
	for _, count := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("policies=%d", count), func(b *testing.B) {
			policies := companyPolicies(b, count)
			measure(b, 5, func() { engine(b, policies...) })
		})
	}
}

// measure reports percentiles, because an average hides the slow answers.
func measure(b *testing.B, warmUp int, work func()) {
	for range warmUp {
		work()
	}
	var times []time.Duration
	for b.Loop() {
		start := b.Elapsed() // more precise than time.Now on Windows
		work()
		times = append(times, b.Elapsed()-start)
	}
	slices.Sort(times)
	for _, percent := range []int{50, 95, 99} {
		b.ReportMetric(times[(len(times)-1)*percent/100].Seconds()*1000, fmt.Sprintf("p%d-ms", percent))
	}
}
