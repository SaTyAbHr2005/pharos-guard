package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
)

const (
	policyFolder = "../../../policies/builtin"
	testFolder   = "../../../policies/tests"
)

func call(args ...string) (int, string) {
	var out, problems strings.Builder
	code := run(context.Background(), args, &out, &problems)
	return code, out.String() + problems.String()
}

func TestBuiltInPolicies(t *testing.T) {
	for _, args := range [][]string{
		{"policy", "test", testFolder},
		{"policy", "test", "--policies", policyFolder, testFolder},
	} {
		code, text := call(args...)
		if code != 0 || !strings.Contains(text, "13 policies, 63 checks, 0 failed") {
			t.Errorf("%v: exit code %d\n%s", args, code, text)
		}
	}
}

// A policy that can be taken away without a failing test is not tested.
func TestEveryBuiltInPolicyMatters(t *testing.T) {
	policies, err := decision.BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	files, err := readFolder(testFolder, ".json")
	if err != nil {
		t.Fatal(err)
	}
	for _, removed := range policies {
		others := slices.DeleteFunc(slices.Clone(policies), func(p contracts.Policy) bool { return p.ID == removed.ID })
		engine, err := decision.New(others)
		if err != nil {
			t.Fatal(err)
		}
		tests, err := readTests(files[removed.ID])
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(tests, func(test policyTest) bool { return test.run(engine) != "" }) {
			t.Errorf("without %s, all its tests still pass", removed.ID)
		}
	}
}

func TestProblemsAreReported(t *testing.T) {
	const (
		allow  = `@id("a") @title("T") permit (principal, action, resource);`
		allows = `{"name": "lets", "given": {"effects": [{"type": "read", "target": {"kind": "path", "value": "x", "labels": []}, "certainty": "exact"}]}, "expect": {"decision": "allow", "policy_ids": ["a"]}}`
		denies = `{"name": "stops", "given": {}, "expect": {"decision": "deny", "approvers": ["security"], "policy_ids": []}}`
		never  = `@id("b") @title("T") @what("W") @why("Y") @next("N") forbid (principal, action, resource) when { false };`
	)
	// This policy matches only when every field of the test reaches it.
	const (
		all = `@id("b") @title("T") @what("W") @why("Y") @next("N")
			forbid (principal in Pharos::Group::"hr", action in Pharos::Action::"any_effect", resource) when {
				context.labels == ["secret"] && context.finding_categories == ["hidden_code"] && context.degraded
				&& context.connector == "sdk" && context.agent_product == "helper" && context.tool_kind == "mcp_tool"
				&& context.tool_name == "send" && context has mcp_server && context.mcp_server == "mail"
			};`
		givesAll = `{"name": "all", "given": {"labels": ["secret"], "finding_categories": ["hidden_code"], "groups": ["hr"], "degraded": true,
			"connector": "sdk", "agent_product": "helper", "tool": {"kind": "mcp_tool", "name": "send", "mcp_server": "mail"},
			"effects": [{"type": "write", "target": {"kind": "path", "value": "x", "labels": []}, "certainty": "exact"}]},
			"expect": {"decision": "deny", "policy_ids": ["b"]}}`
	)
	cases := []struct {
		name     string
		policies map[string]string
		tests    map[string]string
		code     int
		want     string
	}{
		{"good", map[string]string{"a.cedar": allow}, map[string]string{"a.json": "[" + allows + "," + denies + "]"}, 0, "1 policies, 3 checks, 0 failed"},
		{"every field counts", map[string]string{"a.cedar": allow, "b.cedar": all}, map[string]string{"a.json": "[" + allows + "," + denies + "]", "b.json": "[" + allows + "," + givesAll + "]"}, 0, "0 failed"},
		{"wrong decision", map[string]string{"a.cedar": allow}, map[string]string{"a.json": "[" + strings.Replace(allows, `"allow"`, `"deny"`, 1) + "," + allows + "]"}, 1, "want deny"},
		{"wrong approvers", map[string]string{"a.cedar": allow}, map[string]string{"a.json": "[" + allows + "," + strings.Replace(denies, "security", "hr", 1) + "]"}, 1, `approvers ["hr"]`},
		{"wrong policy", map[string]string{"a.cedar": allow}, map[string]string{"a.json": "[" + strings.Replace(allows, `["a"]`, `["b"]`, 1) + "," + denies + "]"}, 1, `policies ["b"]`},
		{"only lets through", map[string]string{"a.cedar": allow}, map[string]string{"a.json": "[" + allows + "]"}, 1, "no test stops something"},
		{"only stops", map[string]string{"a.cedar": allow}, map[string]string{"a.json": "[" + denies + "]"}, 1, "no test lets something through"},
		{"empty list", map[string]string{"a.cedar": allow}, map[string]string{"a.json": "[]"}, 1, "it has no tests"},
		{"no test file", map[string]string{"a.cedar": allow, "b.cedar": strings.Replace(allow, `"a"`, `"b"`, 1)}, map[string]string{"a.json": "[" + allows + "," + denies + "]"}, 1, "b: has the tests it needs: it has no tests"},
		{"policy that can never match", map[string]string{"a.cedar": allow, "b.cedar": never}, map[string]string{"a.json": "[" + allows + "," + denies + "]", "b.json": "[" + allows + "," + strings.Replace(allows, `"allow", "policy_ids": ["a"]`, `"deny", "policy_ids": ["b"]`, 1) + "]"}, 1, `but got allow (policy), approvers [], policies ["a"]`},
		{"test for no policy", map[string]string{"a.cedar": allow}, map[string]string{"a.json": "[" + allows + "," + denies + "]", "z.json": "[]"}, 2, "no policy with this ID"},
		{"misspelled field", map[string]string{"a.cedar": allow}, map[string]string{"a.json": strings.Replace("["+allows+"]", "given", "givne", 1)}, 2, "givne"},
		{"field written twice", map[string]string{"a.cedar": allow}, map[string]string{"a.json": `[{"name": "a", "name": "b"}]`}, 2, "a.json"},
		{"broken test file", map[string]string{"a.cedar": allow}, map[string]string{"a.json": `[{`}, 2, "a.json"},
		{"broken policy", map[string]string{"a.cedar": "permit"}, map[string]string{"a.json": "[]"}, 2, "not valid Cedar"},
		{"another file name", map[string]string{"b.cedar": allow}, map[string]string{"b.json": "[]"}, 2, `its @id is "a"`},
		{"other file with the policies", map[string]string{"a.cedar": allow, "b.ceder": allow}, map[string]string{"a.json": "[]"}, 2, "only .cedar files"},
		{"no policies", nil, map[string]string{"a.json": "[]"}, 2, "no .cedar files"},
		{"huge file", map[string]string{"a.cedar": allow + strings.Repeat(" ", maxFileSize)}, map[string]string{"a.json": "[]"}, 2, "larger than"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			write := func(files map[string]string) string {
				folder := t.TempDir()
				for name, text := range files {
					if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				return folder
			}
			code, text := call("policy", "test", "--policies", write(test.policies), write(test.tests))
			if code != test.code || !strings.Contains(text, test.want) {
				t.Errorf("exit code %d, want %d with %q\n%s", code, test.code, test.want, text)
			}
		})
	}
	for _, args := range [][]string{nil, {"policy"}, {"run", "x"}, {"status", "x"}, {"events", "x"}, {"events", "--limit", "0"}, {"policy", "test"}, {"policy", "test", "a", "b"}, {"policy", "test", "--unknown", "a"}, {"policy", "test", "no-such-folder"}} {
		if code, text := call(args...); code != 2 || text == "" {
			t.Errorf("%v: exit code %d, %q", args, code, text)
		}
	}
}
