//go:build official

// These tests ask Cedar's own command-line tool the same questions as the Go
// library and compare the answers (D-026). They need the tool:
//
//	py -3.11 scripts/get_cedar.py
//	go test -tags=official -run=Official ./internal/decision
package decision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cedar-policy/cedar-go"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

const toolVersion = "cedar-policy-cli 4.16.0"

// official runs Cedar's tool and returns whether it was content and what it said.
func official(t *testing.T, args ...string) (bool, string) {
	t.Helper()
	path := root + "guard/bin/cedar"
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("Cedar's tool is missing. Get it with: py -3.11 scripts/get_cedar.py")
	}
	limit, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(limit, path, args...).CombinedOutput()
	var failed *exec.ExitError
	if err != nil && !errors.As(err, &failed) {
		t.Fatal(err)
	}
	return err == nil, string(out)
}

func save(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOfficialVersion(t *testing.T) {
	if _, version := official(t, "--version"); strings.TrimSpace(version) != toolVersion {
		t.Errorf("the tool is %q, want %q", version, toolVersion)
	}
}

func TestOfficialToolAcceptsBuiltInPolicies(t *testing.T) {
	policies, err := BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	// Warnings count too: Cedar warns about a policy that can never match.
	ok, said := official(t, "-f", "plain", "validate", "--deny-warnings",
		"--schema", root+"policies/pharos.cedarschema", "--policies", save(t, "all.cedar", joined(policies)))
	if !ok {
		t.Error(said)
	}
}

func joined(policies []contracts.Policy) []byte {
	var text strings.Builder
	for _, p := range policies {
		text.WriteString(p.Cedar + "\n")
	}
	return []byte(text.String())
}

// The Go checker must refuse what the official tool refuses, and accept what the
// official tool accepts without a warning. A warning means that the policy is
// valid but probably a mistake, for example because it can never match. There
// the two may differ, and the log lists where they do.
func TestOfficialToolAgreesAboutPolicies(t *testing.T) {
	scopes := []string{
		`(principal, action, resource)`,
		`(principal, action in Pharos::Action::"any_effect", resource)`,
		`(principal, action == Pharos::Action::"submit_prompt", resource)`,
		`(principal, action == Pharos::Action::"receive_result", resource)`,
		`(principal is Pharos::User, action in [Pharos::Action::"read", Pharos::Action::"delete"], resource is Pharos::Target)`,
	}
	rules := []string{
		`forbid (principal, action == Pharos::Action::"raed", resource);`,
		`forbid (principal == Pharos::Admin::"x", action, resource);`,
		`forbid (principal in Pharos::Group::"hr", action, resource);`,
		`forbid (principal in Pharos::Target::"x", action, resource);`,
		`forbid (principal, action, resource in Pharos::Group::"hr");`,
		`forbid (principal, action, resource is Pharos::User);`,
		`forbid (principal, action in [], resource);`,
		`forbid (principal, action == Pharos::Action::"any_effect", resource);`,
		`forbid (principal, action, resource) when { true } unless { context.degraded };`,
		`forbid (principal, action, resource) unless { context.nothing };`,
	}
	for _, scope := range scopes {
		for _, condition := range conditions {
			rules = append(rules, "forbid "+scope+" when { "+condition+" };")
		}
	}
	schema := root + "policies/pharos.cedarschema"
	results := make(chan string, len(rules))
	t.Run("rules", func(t *testing.T) {
		for _, rule := range rules {
			t.Run(rule, func(t *testing.T) {
				t.Parallel()
				one := policy("a", message, rule)
				_, err := New([]contracts.Policy{one})
				ok, said := official(t, "-f", "plain", "validate", "--schema", schema, "--policies", save(t, "a.cedar", []byte(one.Cedar)))
				warned := strings.Contains(said, "severity: warning")
				switch {
				case ok && warned && err == nil:
					results <- "warned about, Go accepts: " + rule
				case ok && warned:
					results <- "warned about, Go refuses: " + rule
				case ok != (err == nil):
					t.Errorf("official accepts: %v, Go says: %v\n%s", ok, err, said)
				case ok:
					results <- "both accept"
				default:
					results <- "both refuse"
				}
			})
		}
	})
	close(results)
	counts := map[string]int{}
	for result := range results {
		kind, rule, warned := strings.Cut(result, ": ")
		if counts[kind]++; warned {
			t.Log(kind, rule)
		}
	}
	t.Logf("%d policies compared: %v", len(rules), counts)
	if counts["both accept"] < 50 || counts["both refuse"] < 50 {
		t.Error("the comparison needs both good and bad policies")
	}
}

// officialCase is one test for "cedar run-tests".
type officialCase struct {
	Name    string `json:"name"`
	Request struct {
		Principal string       `json:"principal"`
		Action    string       `json:"action"`
		Resource  string       `json:"resource"`
		Context   cedar.Record `json:"context"`
	} `json:"request"`
	Entities  cedar.EntityMap `json:"entities"`
	Decision  string          `json:"decision"`
	Reason    []string        `json:"reason"`
	NumErrors int             `json:"num_errors"`
}

// expect writes down what the Go library answers to one request.
func expect(name string, policies policyList, r request) officialCase {
	verdict, details := cedar.Authorize(policies, r.entities, r.Request)
	made := officialCase{Name: name, Entities: r.entities, Decision: verdict.String(), Reason: []string{}, NumErrors: len(details.Errors)}
	made.Request.Principal, made.Request.Action = r.Principal.String(), r.Action.String()
	made.Request.Resource, made.Request.Context = r.Resource.String(), r.Context
	for _, reason := range details.Reasons {
		made.Reason = append(made.Reason, string(reason.PolicyID))
	}
	return made
}

func compare(t *testing.T, policies []contracts.Policy, cases []officialCase) (bool, string) {
	t.Helper()
	data, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	return official(t, "-f", "plain", "run-tests", "--schema", root+"policies/pharos.cedarschema",
		"--policies", save(t, "p.cedar", joined(policies)), "--tests", save(t, "tests.json", data))
}

func TestOfficialToolAgreesAboutDecisions(t *testing.T) {
	policies, err := BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	extra := func(id, scope, condition string) contracts.Policy {
		return policy(id, message, "forbid "+scope+" when { "+condition+" };")
	}
	const every, effects = `(principal, action, resource)`, `(principal, action in Pharos::Action::"any_effect", resource)`
	policies = append(policies, broken("x.broken"),
		extra("x.group", every, `principal in Pharos::Group::"hr"`),
		extra("x.server", effects, `context has mcp_server && context.mcp_server == "mail"`),
		extra("x.path", every, `resource.value like "C:/work/*.txt"`),
		extra("x.id", every, `resource == Pharos::Target::"a\"b\\c"`),
		extra("x.finding", every, `context.finding_categories.containsAll(["destructive", "hidden_code"])`),
		extra("x.many", effects, `context.recent.delete > 6 && context.recent.write == 0`),
		extra("x.degraded", every, `context.degraded && context.connector != "test"`),
		extra("x.sometimes_broken", effects, `context.tool_name == "Bash" && 9223372036854775807 + 1 == 0`),
	)
	mail, quoted, strange := "mail", `a"b\c`, "a\"b\\c\né"
	questions := everyQuestion()
	for _, change := range []func(*Question){
		func(q *Question) { q.Groups = []string{"hr", "finance"} },
		func(q *Question) { q.Groups = []string{"HR", strange} },
		func(q *Question) { q.Tool = &contracts.EventTool{Kind: "mcp_tool", Name: "send", MCPServer: &mail} },
		func(q *Question) { q.Tool = &contracts.EventTool{Kind: "mcp_tool", Name: strange, MCPServer: &strange} },
		func(q *Question) { q.FindingCategories = []string{"destructive"} },
		func(q *Question) { q.FindingCategories = []string{"hidden_code", "destructive"} },
		func(q *Question) { q.Recent = map[string]int64{"delete": 6} },
		func(q *Question) { q.Recent = map[string]int64{"delete": 6, "write": 1} },
		func(q *Question) { q.Degraded = true },
		func(q *Question) { q.Degraded, q.Connector, q.UserID = true, strange, strange },
	} {
		for _, value := range []string{"C:/work/a.txt", "c:/work/a.txt", "", quoted, strange, "*", "\u202e\U0001F600"} {
			one := effect("delete")
			one.Target.Value = value
			q := ask(one)
			change(&q)
			questions = append(questions, q)
		}
	}

	all := engine(t, policies...)
	var requests []request
	for _, question := range questions {
		found, _, ok := all.requests(question)
		if !ok {
			t.Fatalf("not a real question: %+v", question)
		}
		requests = append(requests, found...)
	}

	check := func(name string, some []contracts.Policy) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			list := engine(t, some...).enforce
			var cases []officialCase
			decisions := map[string]int{}
			for i, r := range requests {
				one := expect(fmt.Sprint(i), list, r)
				cases = append(cases, one)
				decisions[one.Decision]++
			}
			_, said := compare(t, some, cases)
			if !strings.Contains(said, fmt.Sprintf("results: %d passed, 0 failed", len(cases))) {
				t.Errorf("%s", said[max(0, len(said)-3000):])
			}
			t.Logf("%d requests compared: %v", len(cases), decisions)
		})
	}
	check("all policies", policies)
	// The official tool does not notice a policy that matched only there. So each
	// policy is also compared alone, where the decision shows if it matched.
	allow := policies[0]
	if allow.ID != "base.allow" {
		t.Fatal("base.allow is not the first policy")
	}
	check(allow.ID, policies[:1])
	for _, one := range policies[1:] {
		check(one.ID, []contracts.Policy{allow, one})
	}

	// If the tool did not notice a wrong answer, the comparison would prove nothing.
	for name, change := range map[string]func(*officialCase){
		"a wrong decision is noticed": func(c *officialCase) { c.Decision = "allow" },
		"a wrong policy is noticed":   func(c *officialCase) { c.Reason = append(c.Reason, "x.group") },
		"a missed error is noticed":   func(c *officialCase) { c.NumErrors = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			found, _, _ := all.requests(ask(effect("delete")))
			one := expect(name, all.enforce, found[0])
			if one.Decision != "deny" || one.NumErrors == 0 {
				t.Fatalf("this request cannot show it: %+v", one)
			}
			if _, said := compare(t, policies, []officialCase{one}); !strings.Contains(said, "1 passed, 0 failed") {
				t.Fatal("the right answer was refused:", said)
			}
			change(&one)
			if ok, said := compare(t, policies, []officialCase{one}); ok || !strings.Contains(said, "0 passed, 1 failed") {
				t.Error("the wrong answer was accepted:", said)
			}
		})
	}
}
