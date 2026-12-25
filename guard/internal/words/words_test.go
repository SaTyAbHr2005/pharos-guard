package words

import (
	"encoding/json/v2"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

func english(t testing.TB) []byte {
	t.Helper()
	data, err := files.ReadFile("en.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// second is a small made-up language: every text has a tilde in front.
func second(t testing.TB, change func(*file)) []byte {
	t.Helper()
	var one file
	if err := json.Unmarshal(english(t), &one); err != nil {
		t.Fatal(err)
	}
	one.Language, one.Name, one.Reviewed = "xx", "Test", false
	for _, part := range []map[string]entry{one.Policies, one.Fixed} {
		for key, text := range part {
			text.What, text.Why, text.Next = "~"+text.What, "~"+text.Why, "~"+text.Next
			if text.Alone != nil {
				alone := "~" + *text.Alone
				text.Alone = &alone
			}
			part[key] = text
		}
	}
	for key, text := range one.Found {
		one.Found[key] = "~" + text
	}
	one.More = Others{"~" + one.More.Cleaned, "~" + one.More.Requested, "~" + one.More.Confirm}
	if change != nil {
		change(&one)
	}
	data, err := json.Marshal(one)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func both(t testing.TB) *all {
	t.Helper()
	a, err := load(map[string][]byte{"en.json": english(t), "xx.json": second(t, nil)})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func embedded(t testing.TB) *all {
	t.Helper()
	a, err := ready()
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestFinal(t *testing.T) {
	t.Parallel()
	a := both(t)
	text := a.entries[English]
	send, unreadable := text["flow.private_data_out"], text["base.unreadable"]
	company := contracts.Message{What: "Stop.", Why: "Rule 7 of the example company.", Next: "Ask the help desk."}
	nearly := send.message()
	nearly.Next = "Call the help desk."
	old := contracts.Message{
		What: "This version of Codex is too old for Pharos.", Why: text["old_agent"].Why, Next: "Update Codex to 1.2.3 or later.",
	}
	mixed := old
	mixed.Next = "Update Another to 1.2.3 or later."
	odd := contracts.Message{
		What: "This version of {version} is too old for Pharos.", Why: old.Why, Next: "Update {version} to 1.2.3 or later.",
	}
	const key, personal = "Pharos found a password or key in it.", "Pharos found personal data in it."
	for name, test := range map[string]struct {
		language       string
		message        contracts.Message
		alone          bool
		found          []string
		what, why, nxt string
	}{
		"English stays":              {"en", send.message(), false, nil, send.What, send.Why, send.Next},
		"another language":           {"xx", send.message(), false, nil, "~" + send.What, "~" + send.Why, "~" + send.Next},
		"an unknown language":        {"nobody", send.message(), true, nil, send.What, send.Why, *send.Alone},
		"no language":                {"", send.message(), false, nil, send.What, send.Why, send.Next},
		"nobody can approve":         {"en", send.message(), true, nil, send.What, send.Why, *send.Alone},
		"nobody can approve, there":  {"xx", send.message(), true, nil, "~" + send.What, "~" + send.Why, "~" + *send.Alone},
		"nothing else to do":         {"en", text["policy_error"].message(), true, nil, text["policy_error"].What, text["policy_error"].Why, text["policy_error"].Next},
		"something was found":        {"en", unreadable.message(), false, []string{"hidden_code"}, unreadable.What, unreadable.Why + " It holds code that is hidden or encoded.", unreadable.Next},
		"found, there":               {"xx", unreadable.message(), false, []string{"hidden_code"}, "~" + unreadable.What, "~" + unreadable.Why + " ~It holds code that is hidden or encoded.", "~" + unreadable.Next},
		"the order is fixed":         {"en", send.message(), false, []string{"hidden_code", "secret", "personal_data"}, send.What, send.Why + " " + key, send.Next},
		"an unknown category":        {"en", send.message(), false, []string{"new_thing"}, send.What, send.Why, send.Next},
		"no room":                    {"en", text["flow.lasting_after_untrusted"].message(), false, []string{"secret"}, text["flow.lasting_after_untrusted"].What, text["flow.lasting_after_untrusted"].Why, text["flow.lasting_after_untrusted"].Next},
		"it says so already":         {"en", text["prompt.no_secrets"].message(), false, []string{"secret"}, text["prompt.no_secrets"].What, text["prompt.no_secrets"].Why, text["prompt.no_secrets"].Next},
		"it does not say the other":  {"en", text["prompt.no_secrets"].message(), false, []string{"personal_data", "secret"}, text["prompt.no_secrets"].What, text["prompt.no_secrets"].Why + " " + personal, text["prompt.no_secrets"].Next},
		"the answer of a tool":       {"en", text["result.no_secrets"].message(), false, []string{"secret", "personal_data"}, text["result.no_secrets"].What, text["result.no_secrets"].Why, text["result.no_secrets"].Next},
		"a notice":                   {"en", text["degraded_notice"].message(), false, []string{"secret"}, text["degraded_notice"].What, text["degraded_notice"].Why, text["degraded_notice"].Next},
		"a text of a company":        {"xx", company, true, []string{"secret"}, company.What, company.Why, company.Next},
		"a company changed one part": {"xx", nearly, true, []string{"secret"}, nearly.What, nearly.Why, nearly.Next},
		"names in the text":          {"xx", old, false, []string{"secret"}, "~" + old.What, "~" + old.Why, "~" + old.Next},
		"two names for one place":    {"xx", mixed, false, nil, mixed.What, mixed.Why, mixed.Next},
		"a name that is a place":     {"xx", odd, false, nil, "~" + odd.What, "~" + odd.Why, "~" + odd.Next},
	} {
		got, want := a.final(test.language, test.message, test.alone, test.found), contracts.Message{What: test.what, Why: test.why, Next: test.nxt}
		if got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	if Final("en", nil, true, []string{"secret"}) != nil {
		t.Error("a verdict without a message got one")
	}
	before := send.message()
	if Final("en", &before, true, []string{"secret"}); before != send.message() {
		t.Error("the message of the caller was changed")
	}
}

func TestLoadRefuses(t *testing.T) {
	t.Parallel()
	change := func(key string, change func(*entry)) func(*file) {
		return func(f *file) {
			part := f.Policies
			if _, found := part[key]; !found {
				part = f.Fixed
			}
			text := part[key]
			change(&text)
			part[key] = text
		}
	}
	empty := " "
	for name, test := range map[string]struct {
		change func(*file)
		want   string
	}{
		"a missing policy":        {func(f *file) { delete(f.Policies, "base.unreadable") }, "base.unreadable is missing"},
		"no policies":             {func(f *file) { f.Policies = nil }, "is missing"},
		"a new text":              {func(f *file) { f.Fixed["new"] = f.Fixed["policy_error"] }, "new is not in the English file"},
		"a missing category":      {func(f *file) { delete(f.Found, "secret") }, "secret is missing"},
		"an empty next":           {change("policy_error", func(e *entry) { e.Next = "" }), "next is empty"},
		"an empty alone":          {change("limit.many_deletes", func(e *entry) { e.Alone = &empty }), "alone is empty"},
		"no alone":                {change("limit.many_deletes", func(e *entry) { e.Alone = nil }), "alone must be there"},
		"a new alone":             {change("policy_error", func(e *entry) { e.Alone = &e.Next }), "alone must be there"},
		"a long what":             {change("policy_error", func(e *entry) { e.What = strings.Repeat("क", maxWhat+1) }), "what has more than 160"},
		"a long why":              {change("policy_error", func(e *entry) { e.Why = strings.Repeat("क", maxWhy+1) }), "why has more than 170"},
		"a long next":             {change("policy_error", func(e *entry) { e.Next = strings.Repeat("क", maxNext+1) }), "next has more than 168"},
		"a lost place":            {change("old_agent", func(e *entry) { e.Next = "Update {agent}." }), "other places"},
		"a translated place":      {change("old_agent", func(e *entry) { e.What = "{x} is too old." }), "other places"},
		"a damaged place":         {change("old_agent", func(e *entry) { e.What += "{agent" }), "other places"},
		"an empty other text":     {func(f *file) { f.More.Cleaned = "" }, "cleaned is empty"},
		"no name":                 {func(f *file) { f.Name = "" }, "the language or its name"},
		"another language inside": {func(f *file) { f.Language = "yy" }, "the language or its name"},
		"twice the same key":      {func(f *file) { f.Fixed["base.unreadable"] = f.Fixed["policy_error"] }, "is there twice"},
		"two texts for one":       {change("unreadable_action", func(e *entry) { e.Why = "Other." }), "must be the same here"},
	} {
		_, err := load(map[string][]byte{"en.json": english(t), "xx.json": second(t, test.change)})
		if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), "xx.json") {
			t.Errorf("%s: got %v, want %q", name, err, test.want)
		}
	}
	// As long as allowed, in letters that need 3 bytes.
	if _, err := load(map[string][]byte{"en.json": english(t), "xx.json": second(t, change("policy_error", func(e *entry) {
		e.What, e.Why, e.Next = strings.Repeat("क", maxWhat), strings.Repeat("क", maxWhy), strings.Repeat("क", maxNext)
	}))}); err != nil {
		t.Errorf("the longest text: %v", err)
	}
	text := string(second(t, nil))
	for name, changed := range map[string]string{
		"an unknown field": strings.Replace(text, `"name"`, `"extra":1,"name"`, 1),
		"twice a field":    strings.Replace(text, `"name"`, `"name":"a","name"`, 1),
		"more at the end":  text + "{}",
		"nothing":          "",
	} {
		if _, err := load(map[string][]byte{"en.json": english(t), "xx.json": []byte(changed)}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := load(map[string][]byte{"xx.json": second(t, nil)}); err == nil {
		t.Error("it works without English")
	}
}

func TestLanguages(t *testing.T) {
	t.Parallel()
	known := Languages()
	if !slices.Contains(known, English) {
		t.Fatalf("got %q", known)
	}
	for _, language := range known {
		if err := Check(language); err != nil {
			t.Error(err)
		}
		if more := More(language); more.Cleaned == "" {
			t.Errorf("%s: %+v", language, more)
		}
	}
	for _, language := range []string{"", "EN", "hunter"} {
		if err := Check(language); err == nil || !strings.Contains(err.Error(), strings.Join(known, ", ")) || strings.Contains(err.Error(), "hunter") {
			t.Errorf("%q: got %v", language, err)
		}
	}
	if More("nobody") != More(English) {
		t.Error("an unknown language is not English")
	}
}

// The 500 characters of the contract, in every language and in every form.
func TestEveryTextFits(t *testing.T) {
	t.Parallel()
	a := embedded(t)
	for _, language := range a.languages() {
		for key, text := range a.entries[English] {
			for _, alone := range []bool{false, true} {
				for _, category := range append([]string{""}, order...) {
					got := a.final(language, text.message(), alone, []string{category})
					all := strings.Join([]string{got.What, got.Why, got.Next}, " ")
					if got.Next == "" || utf8.RuneCountInString(all) > 500 {
						t.Errorf("%s, %s, %q: %d characters", language, key, category, utf8.RuneCountInString(all))
					}
				}
			}
		}
	}
}

func TestEveryCategoryHasASentence(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../../contracts/schemas/finding.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties struct {
			Category struct {
				Enum []string `json:"enum"`
			} `json:"category"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	want := slices.Sorted(slices.Values(schema.Properties.Category.Enum))
	if len(want) == 0 || !slices.Equal(want, slices.Sorted(slices.Values(order))) {
		t.Errorf("the order has %q, the schema %q", order, want)
	}
	a := embedded(t)
	for _, language := range a.languages() {
		if got := slices.Sorted(maps.Keys(a.files[language].Found)); !slices.Equal(got, want) {
			t.Errorf("%s has %q, want %q", language, got, want)
		}
	}
}

func TestSpecialTextsExist(t *testing.T) {
	t.Parallel()
	entries := embedded(t).entries[English]
	for _, key := range slices.AppendSeq(slices.Clone(plain), maps.Keys(said)) {
		if _, found := entries[key]; !found {
			t.Errorf("there is no text %s", key)
		}
	}
	for key, category := range said {
		if !slices.Contains(order, category) {
			t.Errorf("%s: there is no category %s", key, category)
		}
	}
}

var note = regexp.MustCompile(`(?m)^@(\w+)\("((?:[^"\\]|\\.)*)"\)`)

// The notes of the policies are what the engine says, so the English file has to
// hold exactly the same.
func TestPoliciesSayTheSame(t *testing.T) {
	t.Parallel()
	paths, err := filepath.Glob("../../../policies/builtin/*.cedar")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no policies: %v", err)
	}
	texts, seen := embedded(t).files[English].Policies, 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		notes := map[string]string{}
		for _, found := range note.FindAllStringSubmatch(string(data), -1) {
			notes[found[1]] = found[2]
		}
		id := strings.TrimSuffix(filepath.Base(path), ".cedar")
		text, found := texts[id]
		if found != (notes["what"] != "") {
			t.Errorf("%s: only one of the policy and the English file has a text", id)
			continue
		}
		if !found {
			continue
		}
		seen++
		if want := (contracts.Message{What: notes["what"], Why: notes["why"], Next: notes["next"]}); text.message() != want {
			t.Errorf("%s: the file says %q, the policy %q", id, text.message(), want)
		}
		if asks := notes["on_deny"] == "ask_approval"; asks != (text.Alone != nil) {
			t.Errorf("%s: it asks for approval: %t, it has alone: %t", id, asks, text.Alone != nil)
		}
	}
	if seen != len(texts) {
		t.Errorf("the English file has %d policies, and %d of them exist", len(texts), seen)
	}
}
