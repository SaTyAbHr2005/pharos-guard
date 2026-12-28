package contracts

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const root = "../../../contracts/"

func roundTrip[T Contract](data []byte) ([]byte, error) {
	message, err := Decode[T](data)
	if err != nil {
		return nil, err
	}
	return Encode(message)
}

var kinds = map[string]func([]byte) ([]byte, error){
	"action": roundTrip[Action], "finding": roundTrip[Finding], "verdict": roundTrip[Verdict],
	"event": roundTrip[Event], "approval": roundTrip[Approval], "abilities": roundTrip[Abilities],
	"bundle": roundTrip[Bundle], "detectrequest": roundTrip[DetectRequest], "detectanswer": roundTrip[DetectAnswer],
}

func canonical(t *testing.T, data []byte) string {
	t.Helper()
	value := jsontext.Value(data).Clone()
	// Keep whole numbers exact, so that a rounded number is noticed.
	if err := value.Canonicalize(jsontext.CanonicalizeRawInts(false)); err != nil {
		t.Fatal(err)
	}
	return string(value)
}

func examples(t *testing.T, kind, pattern string) map[string][]byte {
	t.Helper()
	files, err := filepath.Glob(root + "examples/" + kind + "/" + pattern)
	if err != nil || len(files) == 0 {
		t.Fatalf("no %s examples for %s", pattern, kind)
	}
	found := map[string][]byte{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		found[filepath.Base(file)] = data
	}
	return found
}

func TestExamples(t *testing.T) {
	folders, _ := os.ReadDir(root + "examples")
	if len(folders) != len(kinds) {
		t.Errorf("%d example folders for %d messages", len(folders), len(kinds))
	}
	for kind, run := range kinds {
		for name, data := range examples(t, kind, "valid-*.json") {
			written, err := run(data)
			if err != nil {
				t.Errorf("%s/%s was refused: %v", kind, name, err)
			} else if canonical(t, written) != canonical(t, data) {
				t.Errorf("%s/%s changed:\n%s", kind, name, written)
			}
			extra := strings.Replace(string(data), "{", `{"from_the_future": {"a": 1},`, 1)
			if written, err = run([]byte(extra)); err != nil || strings.Contains(string(written), "from_the_future") {
				t.Errorf("%s/%s: an unknown field was not ignored: %v", kind, name, err)
			}
		}
		for name, data := range examples(t, kind, "invalid-*.json") {
			if _, err := run(data); err == nil {
				t.Errorf("%s/%s was accepted", kind, name)
			}
		}
	}
}

// Every field that a schema names must exist in the Go type, or it would be lost.
func TestEveryRequiredFieldIsNeeded(t *testing.T) {
	for kind, run := range kinds {
		for name, data := range examples(t, kind, "valid-*.json") {
			var fields map[string]jsontext.Value
			if err := json.Unmarshal(data, &fields); err != nil {
				t.Fatal(err)
			}
			for field, value := range fields {
				if field == "extensions" || field == "basis" || field == "imported" { // optional
					continue
				}
				delete(fields, field)
				smaller, _ := json.Marshal(fields)
				if _, err := run(smaller); err == nil {
					t.Errorf("%s/%s was accepted without %s", kind, name, field)
				}
				fields[field] = value
			}
		}
	}
}

func TestLimits(t *testing.T) {
	if err := checkJSON([]byte(strings.Repeat("[", maxDepth)+strings.Repeat("]", maxDepth)), maxDepth); err != nil {
		t.Errorf("%d levels were refused: %v", maxDepth, err)
	}
	if checkJSON([]byte(strings.Repeat("[", maxDepth+1)+strings.Repeat("]", maxDepth+1)), maxDepth) == nil {
		t.Errorf("%d levels were accepted", maxDepth+1)
	}
	if _, err := Decode[Action]([]byte(strings.Repeat(" ", maxMessageSize+1))); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Errorf("a message that is too large gave %v", err)
	}
}

func TestCheckInput(t *testing.T) {
	action := func(input string) []byte {
		data := string(examples(t, "action", "valid-shell-command.json")["valid-shell-command.json"])
		start := strings.Index(data, `"input":`) + len(`"input":`)
		return []byte(data[:start] + input + data[start+strings.Index(data[start:], "}")+1:])
	}
	deep := func(levels int) string {
		return strings.Repeat(`{"a":`, levels) + "1" + strings.Repeat("}", levels)
	}
	for input, good := range map[string]bool{
		`{}`: true, `{"a": [1, "x"]}`: true, deep(maxDepth - 2): true, deep(maxDepth - 1): false, `[]`: false, `"{}"`: false, `null`: false, ``: false,
		`{"a": 1, "a": 2}`: false, `{"a": 1e999}`: false, `{"a": "\ud800"}`: false, "{\"a\": \"\xff\"}": false, `{} {}`: false,
	} {
		if err := CheckInput([]byte(input)); (err == nil) != good {
			t.Errorf("%.20s gave %v", input, err)
		}
		if _, err := Decode[Action](action(input)); (err == nil) != good {
			t.Errorf("an action with %.20s gave %v", input, err)
		}
	}
}

func TestErrorsDoNotRepeatValues(t *testing.T) {
	data := string(examples(t, "action", "valid-shell-command.json")["valid-shell-command.json"])
	for _, old := range []string{`"pre_tool_call"`, `"act_01MAH2YB2WMTB8V4HKF3WM3TB9"`, `"shell"`, `"2026-12-23T09:15:30.120Z"`} {
		for _, bad := range []string{`"hunter2"`, `"hunter2`, `{"x": "hunter2"}`} {
			_, err := Decode[Action]([]byte(strings.Replace(data, old, bad, 1)))
			if err == nil || strings.Contains(err.Error(), "hunter2") {
				t.Errorf("%s replaced by %s gave: %v", old, bad, err)
			}
		}
	}
}

func TestEncodeRefusesBrokenMessage(t *testing.T) {
	if _, err := Encode(Finding{}); err == nil {
		t.Error("an empty finding was written")
	}
}

func TestSchemaCopyIsCurrent(t *testing.T) {
	read := func(folder string) map[string]string {
		found := map[string]string{}
		files, _ := filepath.Glob(folder + "/*.json")
		for _, file := range files {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			found[filepath.Base(file)] = string(data)
		}
		return found
	}
	if source := read(root + "schemas"); len(source) == 0 || !reflect.DeepEqual(source, read("schemas")) {
		t.Error("guard/internal/contracts/schemas differs from contracts/schemas. Copy the changed files again")
	}
}

func TestActionHash(t *testing.T) {
	data, err := os.ReadFile(root + "testvalues/action_hash.json")
	if err != nil {
		t.Fatal(err)
	}
	type testCase struct {
		Name      string            `json:"name"`
		TenantID  string            `json:"tenant_id"`
		UserID    string            `json:"user_id"`
		Product   string            `json:"agent_product"`
		Kind      string            `json:"tool_kind"`
		Tool      string            `json:"tool_name"`
		MCPServer *string           `json:"mcp_server"`
		Input     string            `json:"tool_input_json"`
		Cwd       *string           `json:"cwd"`
		Declared  *Declared         `json:"declared"`
		Files     map[string]string `json:"files"`
		Hash      *string           `json:"hash"`
	}
	var cases []testCase
	if err := json.Unmarshal(data, &cases); err != nil || len(cases) == 0 {
		t.Fatal("no shared hash values", err)
	}
	for _, c := range cases {
		action := Action{TenantID: c.TenantID, Actor: Actor{UserID: c.UserID}, Agent: Agent{Product: c.Product},
			Tool: &Tool{Kind: c.Kind, Name: c.Tool, MCPServer: c.MCPServer, Input: jsontext.Value(c.Input), Cwd: c.Cwd, Declared: c.Declared}}
		got, err := ActionHash(action, c.Files)
		if c.Hash == nil {
			if err == nil {
				t.Errorf("%s: got %s, want a refusal", c.Name, got)
			}
		} else if err != nil || got != *c.Hash {
			t.Errorf("%s: got %s, %v; want %s", c.Name, got, err, *c.Hash)
		}
	}
	if _, err := ActionHash(Action{}, nil); err == nil {
		t.Error("an action without a tool call got a hash")
	}
}
