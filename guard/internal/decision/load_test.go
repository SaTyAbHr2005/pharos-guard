package decision

import (
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

const root = "../../../"

func TestPolicyCopyIsCurrent(t *testing.T) {
	original := os.DirFS(root + "policies")
	copied, err := fs.Sub(policyFiles, "policies")
	if err != nil {
		t.Fatal(err)
	}
	list := func(files fs.FS) string {
		names, err := fs.Glob(files, "builtin/*")
		if err != nil || len(names) == 0 {
			t.Fatal("no policies found", err)
		}
		return strings.Join(append(names, "pharos.cedarschema"), "\n")
	}
	if list(original) != list(copied) {
		t.Fatal("policies/ and its copy hold different files")
	}
	for _, name := range strings.Split(list(original), "\n") {
		want, err := fs.ReadFile(original, name)
		if err != nil {
			t.Fatal(err)
		}
		have, err := fs.ReadFile(copied, name)
		if err != nil {
			t.Fatal(err)
		}
		if string(want) != string(have) {
			t.Errorf("%s differs from its copy", name)
		}
	}
}

// policy builds a policy for tests. The notes come before the rule.
func policy(id, notes, rule string) contracts.Policy {
	return contracts.Policy{ID: id, Mode: "enforce", Cedar: `@id("` + id + `") @title("Test") ` + notes + " " + rule}
}

// when builds a policy that stops everything for which the condition is true.
func when(condition string) contracts.Policy {
	return policy("a", message, "forbid (principal, action, resource) when { "+condition+" };")
}

func silent(p contracts.Policy) contracts.Policy {
	p.Mode = "silent"
	return p
}

const (
	message     = `@what("What.") @why("Why.") @next("Next.")`
	permitAll   = `permit (principal, action, resource);`
	forbidAll   = `forbid (principal, action, resource);`
	forbidReads = `forbid (principal, action == Pharos::Action::"read", resource);`
)

func TestRefusedPolicies(t *testing.T) {
	text := func(cedar string) contracts.Policy {
		return contracts.Policy{ID: "a", Mode: "enforce", Cedar: cedar}
	}
	cases := []struct {
		name   string
		policy contracts.Policy
		reason string
	}{
		{"no text", text(""), "holds 0 policies"},
		{"only a comment", text("// permit (principal, action, resource);"), "holds 0 policies"},
		{"two policies", text(policy("a", "", permitAll).Cedar + permitAll), "holds 2 policies"},
		{"broken text", text(`@id("a") permit (principal`), "not valid Cedar"},
		{"template", policy("a", "", `permit (principal == ?principal, action, resource);`), "not valid Cedar"},
		{"note written twice", policy("a", `@title("Again")`, permitAll), "not valid Cedar"},
		{"no id", text(`@title("T") ` + permitAll), "@id is missing"},
		{"another id", text(policy("b", "", permitAll).Cedar), `its @id is "b"`},
		{"id with capitals", policy("A", "", permitAll), "@id may hold only"},
		{"id with two dots", policy("a..b", "", permitAll), "@id may hold only"},
		{"id with a line break", contracts.Policy{ID: "a\n", Mode: "enforce", Cedar: `@id("a\n") @title("T") ` + permitAll}, "@id may hold only"},
		{"no title", text(`@id("a") ` + permitAll), "@title is missing"},
		{"empty title", text(`@id("a") @title(" ") ` + permitAll), "@title must have 1 to 100"},
		{"title without a value", text(`@id("a") @title ` + permitAll), "@title must have 1 to 100"},
		{"forbid without a message", policy("a", "", forbidAll), "@what is missing"},
		{"forbid without next", policy("a", `@what("W") @why("Y")`, forbidAll), "@next is missing"},
		{"message too long", policy("a", `@why("Y") @next("N") @what("`+strings.Repeat("é", 161)+`")`, forbidAll), "@what must have 1 to 160"},
		{"permit with half a message", policy("a", `@what("W")`, permitAll), "@why is missing"},
		{"misspelled note", policy("a", `@on_dney("ask_approval") `+message, forbidAll), "@on_dney means nothing"},
		{"on_deny on a permit", policy("a", `@on_deny("block")`, permitAll), "@on_deny means nothing"},
		{"approver on a permit", policy("a", `@approver("self")`, permitAll), "@approver means nothing"},
		{"unknown on_deny", policy("a", `@on_deny("warn") `+message, forbidAll), "@on_deny must be"},
		{"approver of a block", policy("a", `@approver("self") `+message, forbidAll), "@approver needs"},
		{"unknown mode", contracts.Policy{ID: "a", Mode: "draft", Cedar: policy("a", "", permitAll).Cedar}, "its mode is not"},
		{"misspelled attribute", policy("a", message, `forbid (principal, action, resource) when { context.lables.contains("secret") };`), "does not fit the schema"},
		{"unknown action", policy("a", message, `forbid (principal, action == Pharos::Action::"raed", resource);`), "does not fit the schema"},
		{"asks a message about its tool", policy("a", message, `forbid (principal, action, resource) when { context.tool_name == "Bash" };`), "does not fit the schema"},
		{"server may be missing", policy("a", message, `forbid (principal, action in Pharos::Action::"any_effect", resource) when { context.mcp_server == "mail" };`), "does not fit the schema"},
		{"too long", policy("a", "", permitAll+strings.Repeat(" ", maxPolicySize)), "longer than"},
		{"calls inside calls", when(strings.Repeat("ip(", 1001) + `"1"` + strings.Repeat(")", 1001)), "opening brackets"},
		{"records inside records", when(strings.Repeat("{a:", 1001) + "1" + strings.Repeat("}", 1001) + " == 1"), "opening brackets"},
		{"brackets in a comment", policy("a", "// "+strings.Repeat("[", 1001)+"\n", permitAll), "opening brackets"},
		{"reversed text in a rule", when("resource.value == \"site\u202eelpmaxe\""), "reading direction"},
		{"reversed text in a comment", policy("a", "// \u2066 note \u2069\n", permitAll), "reading direction"},
		{"null byte", when("resource.value == \"a\x00b\""), "not valid Cedar"},
		{"byte order mark", text("\ufeff" + policy("a", "", permitAll).Cedar), "not valid Cedar"},
		{"broken letters", when("resource.value == \"a\xff\""), "not valid Cedar"},
		{"error with a long text", when(`ip("` + strings.Repeat("a", 60_000) + `") == 1`), "does not fit the schema"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			engine, err := New([]contracts.Policy{policy("good", "", permitAll), test.policy})
			if engine != nil || err == nil || !strings.Contains(err.Error(), test.reason) {
				t.Errorf("want an error with %q, got: %v", test.reason, err)
			}
			if err != nil && len(err.Error()) > 1000 {
				t.Errorf("the error has %d bytes", len(err.Error()))
			}
		})
	}
	twice := []contracts.Policy{policy("a", "", permitAll), policy("a", "", permitAll)}
	if _, err := New(twice); err == nil || !strings.Contains(err.Error(), "same ID") {
		t.Error("one ID used twice was accepted:", err)
	}
	if _, err := New(make([]contracts.Policy, maxPolicies+1)); err == nil {
		t.Error("too many policies were accepted")
	}
	_, err := New([]contracts.Policy{policy("a", "", forbidAll), policy("b", "", forbidAll)})
	if err == nil || strings.Count(err.Error(), "@what is missing") != 2 {
		t.Error("not every problem was reported:", err)
	}
}

// The deepest policies that fit within the limits. Go stops the whole program
// when a function calls itself too often, and nothing can catch that.
func TestDeepPolicies(t *testing.T) {
	room := maxPolicySize - 200
	for name, condition := range map[string]string{
		"not":      strings.Repeat("!", room&^1) + "true",
		"minus":    strings.Repeat("-", room&^1) + "1 == 1",
		"plus":     strings.Repeat("0+", room/2) + "0 == 0",
		"brackets": strings.Repeat("(", 900) + "true" + strings.Repeat(")", 900),
	} {
		t.Run(name, func(t *testing.T) {
			made := engine(t, policy("allow", "", permitAll), when(condition))
			if got := made.Decide(ask(effect("read"))); got.Decision != "deny" || got.ReasonCode != "policy" {
				t.Errorf("got %+v", got)
			}
		})
	}
}

func TestNotes(t *testing.T) {
	cases := []struct {
		name, notes, rule string
		want              strictness
		approver          string
	}{
		{"permit", "", permitAll, allowed, ""},
		{"permit with a message", message, permitAll, allowedWithNotice, ""},
		{"redact", message + `@on_deny("redact")`, forbidAll, needsCleaning, ""},
		{"approval by security", message + `@on_deny("ask_approval")`, forbidAll, needsApproval, "security"},
		{"approval by self", message + `@on_deny("ask_approval") @approver("self")`, forbidAll, needsApproval, "self"},
		{"block", message + `@on_deny("block")`, forbidAll, blocked, ""},
		{"block when nothing is said", message, forbidAll, blocked, ""},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			engine, err := New([]contracts.Policy{policy("a", test.notes, test.rule)})
			if err != nil {
				t.Fatal(err)
			}
			if got := engine.rules["a"]; got.strictness != test.want || got.approver != test.approver {
				t.Errorf("got %+v", got)
			}
		})
	}
}

func TestBuiltInPoliciesLoad(t *testing.T) {
	policies, err := BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	engine, err := New(policies)
	if err != nil {
		t.Fatal(err)
	}
	if len(engine.enforce) != len(policies) || len(policies) < 6 {
		t.Errorf("%d of %d policies are enforced", len(engine.enforce), len(policies))
	}
}

// D-007: a model never blocks alone. A policy about its warning has to ask somebody.
func TestTheWarningOfAModelCanOnlyAsk(t *testing.T) {
	const (
		words = `@what("a") @why("b") @next("c") `
		scope = ` (principal, action == Pharos::Action::"delete", resource) when { `
	)
	for name, c := range map[string]struct {
		text string
		fits bool
	}{
		"asks":                    {`@on_deny("ask_approval") @approver("self") ` + words + `forbid` + scope + `context.orders_suspected };`, true},
		"blocks":                  {words + `forbid` + scope + `context.orders_suspected };`, false},
		"blocks, in brackets":     {words + `forbid` + scope + `context["orders_suspected"] };`, false},
		"blocks, in other signs":  {words + `forbid` + scope + `context["\u{6f}rders_suspected"] };`, false},
		"asks nobody who answers": {`@on_deny("ask_approval") ` + words + `forbid` + scope + `context.orders_suspected };`, false},
		"with the other name":     {`@on_deny("ask_approval") @approver("self") ` + words + `forbid` + scope + `context.finding_categories.contains("injected_instructions") };`, false},
		"cleans":                  {`@on_deny("redact") ` + words + `forbid` + scope + `context.orders_suspected };`, false},
		"allows only without one": {`permit` + scope + `!context.orders_suspected };`, false},
	} {
		_, err := New([]contracts.Policy{{ID: "x.orders", Mode: "enforce", Cedar: `@id("x.orders") @title("t") ` + c.text}})
		if (err == nil) != c.fits {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTheWarningIsNoOtherFinding(t *testing.T) {
	block := contracts.Policy{ID: "x.any", Mode: "enforce", Cedar: `@id("x.any") @title("t") @what("a") @why("b") @next("c")
forbid (principal, action == Pharos::Action::"delete", resource) when { !context.finding_categories.isEmpty() };`}
	builtIn, err := BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	engine, err := New(append(builtIn, block))
	if err != nil {
		t.Fatal(err)
	}
	ask := Question{UserID: "usr_1", Connector: "c", AgentProduct: "a", FindingCategories: []string{"injected_instructions"},
		Tool:    &contracts.EventTool{Kind: "other", Name: "t"},
		Effects: []contracts.Effect{{Type: "delete", Target: contracts.Target{Kind: "path", Value: "C:/a", Labels: []string{}}, Certainty: "exact"}}}
	if got := engine.Decide(ask); len(got.Approvers) == 0 || got.Approvers[0] != "self" {
		t.Errorf("got %+v", got)
	}
}

func TestWords(t *testing.T) {
	ours, err := BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	words := func(p contracts.Policy) Words {
		t.Helper()
		engine, err := New([]contracts.Policy{p})
		if err != nil {
			t.Fatal(err)
		}
		found, err := engine.Words()
		if err != nil || len(found) != 1 {
			t.Fatal(found, err)
		}
		return found[0]
	}
	for _, p := range ours {
		windows, changed := p, p
		windows.Cedar = strings.ReplaceAll(strings.ReplaceAll(p.Cedar, "\r\n", "\n"), "\n", "\r\n")
		changed.Cedar += " "
		if one := words(p); !one.BuiltIn || one.NamesPerson || !words(windows).BuiltIn || words(changed).BuiltIn || !words(silent(p)).BuiltIn {
			t.Errorf("%s: %+v", p.ID, one)
		}
	}
	const notice = `@what("a") @why("b") @next("c") `
	for notes, want := range map[string]string{
		"permit": "allow", notice + "permit": "notice", notice + "forbid": "block", notice + `@on_deny("redact") forbid`: "clean",
		notice + `@on_deny("ask_approval") forbid`: "ask security", notice + `@on_deny("ask_approval") @approver("finance") forbid`: "ask finance",
	} {
		one := words(policy("a", notes, "(principal, action, resource);"))
		got := one.Result
		if one.Approver != nil {
			got += " " + *one.Approver
		}
		if got != want || one.BuiltIn {
			t.Errorf("%s: got %s, %+v", notes, got, one)
		}
	}
	for rule, want := range map[string]bool{
		`forbid (principal == Pharos::User::"usr_a", action, resource);`:                                          true,
		"forbid (principal == Pharos :: User // a\n :: \"usr_a\", action, resource);":                             true,
		`forbid (principal is Pharos::User in Pharos::User::"usr_a", action, resource);`:                          true,
		`forbid (principal in Pharos::User::"usr_a", action, resource);`:                                          true,
		`forbid (principal, action, resource) when { principal == Pharos::User::"usr_a" };`:                       true,
		`forbid (principal, action, resource) when { principal in [Pharos::User::"usr_a"] };`:                     true,
		`forbid (principal, action, resource) unless { {a: [Pharos::User::"usr_a"]}.a.contains(principal) };`:     true,
		`forbid (principal, action, resource) when { if principal != Pharos::User::"" then true else false };`:    true,
		`forbid (principal, action, resource) when { principal is Pharos::User };`:                                false,
		`forbid (principal is Pharos::User in Pharos::Group::"Pharos::User::", action, resource);`:                false,
		`forbid (principal, action, resource) when { resource.value == "Pharos::User::\"usr_a\"" };`:              false,
		"forbid (principal, action, resource); // Pharos::User::\"usr_a\"":                                        false,
		`forbid (principal, action, resource) when { {type: "Pharos::User", id: "usr_a"}.id == resource.value };`: false,
	} {
		if got := words(policy("a", notice, rule)).NamesPerson; got != want {
			t.Errorf("%s: got %v", rule, got)
		}
	}
}
