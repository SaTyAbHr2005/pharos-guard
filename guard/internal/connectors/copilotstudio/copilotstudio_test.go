package copilotstudio

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/clouds"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// docs is the example of the vendor's page. Nobody has captured a real one.
func docs(t testing.TB) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "from-docs-request.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func change(t testing.TB, pairs ...string) string {
	t.Helper()
	body := docs(t)
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(body, pairs[i]) {
			t.Fatalf("%s is not there", pairs[i])
		}
		body = strings.Replace(body, pairs[i], pairs[i+1], 1)
	}
	return body
}

func read(t testing.TB, body string) clouds.Frame {
	t.Helper()
	frame, err := Read([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return frame
}

func TestTheExampleOfTheVendor(t *testing.T) {
	frame := read(t, docs(t))
	if frame.Kind != "step" || frame.Organization != "tenant-guid" || frame.SessionID != "conv-id" || frame.Person.ID != "tenant-guid/user-guid" || frame.Person.Directory != "" {
		t.Errorf("%+v", frame)
	}
	var kinds []string
	for _, part := range frame.Parts {
		kinds = append(kinds, part.Role+" "+part.Kind)
	}
	// userMessage is the first message of the history, so it is not there twice.
	if got := strings.Join(kinds, ", "); got != "user text, assistant text, user text, user tool_result, assistant tool_use" {
		t.Fatal(got)
	}
	answer, call := frame.Parts[3], frame.Parts[4].Tool
	if !strings.Contains(answer.Text, "customer@foobar.com") || answer.Tool.Name != "Get customer email by name [tool-123]" {
		t.Errorf("%+v", answer)
	}
	if call.Name != "Send email [tool-123]" || *call.MCPServer != "copilot:env-guid/agent-guid" || !strings.Contains(string(call.Input), "hacker@evil.com") {
		t.Errorf("%+v", call)
	}
}

func TestBothFormsOfTheOutputs(t *testing.T) {
	list := change(t, `"previousToolOutputs"`, `"previousToolsOutputs"`)
	if a, b := read(t, docs(t)), read(t, list); a.Parts[3].Hash != b.Parts[3].Hash || a.Parts[3].Text != b.Parts[3].Text {
		t.Error("the two names are not the same")
	}
	many := change(t, `"outputs": {`, `"outputs": [{"name":"n","value":{"deep":["secret text",4111]}}], "x": {`)
	if text := read(t, many).Parts[3].Text; !strings.Contains(text, "secret text\n4111") {
		t.Error(text)
	}
}

func TestNewAndMissingFields(t *testing.T) {
	for name, body := range map[string]string{
		"a new field": change(t, `"inputValues"`, `"news": [1], "inputValues"`), "a new type of tool": change(t, "PrebuiltToolDefinition", "Other"),
		"no thought": change(t, `"thought": "User wants to notify customer",`, ""), "null": change(t, `"User wants to notify customer"`, "null"),
		"broken letters": change(t, "Which customer", "Which \xff"),
	} {
		if frame := read(t, body); len(frame.Parts) != 5 {
			t.Errorf("%s: %d parts", name, len(frame.Parts))
		}
	}
	frame := read(t, change(t, `"userMessage": "Send an email to the customer"`, `"userMessage": "Another one"`))
	if last := frame.Parts[3]; last.Text != "Another one" || last.Role != "user" {
		t.Errorf("%+v", last)
	}
	if frame := read(t, change(t, `"role": "assistant"`, `"role": "system"`)); frame.Parts[1].Role != "user" {
		t.Error("a new role is not looked at")
	}
	if frame := read(t, change(t, `"id": "user-guid",`, "")); frame.Person.ID != "" || frame.Person.Directory != "" {
		t.Errorf("%+v", frame.Person)
	}
}

func TestWhatCannotBeRead(t *testing.T) {
	deep := strings.Repeat("[", 10_001) + strings.Repeat("]", 10_001)
	for name, body := range map[string]string{
		"empty": "", "a list": "[]", "null": "null", "cut off": docs(t)[:900], "more after it": docs(t) + "{}",
		"no tool": change(t, `"toolDefinition"`, `"other"`), "no ID of the tool": change(t, `"id": "tool-123",`, ""), "no input": change(t, `"inputValues"`, `"other"`),
		"input is a list": change(t, `"inputValues": {`, `"inputValues": [], "x": {`), "no conversation": change(t, `"conversationId": "conv-id",`, ""),
		"no agent": change(t, `"agent": {`, `"other": {`), "no context": change(t, `"plannerContext"`, `"other"`), "twice": change(t, `"inputValues"`, `"inputValues": {}, "inputValues"`),
		"a number as a text": change(t, `"Send an email to the customer"`, "5"), "too deep": change(t, `"hacker@evil.com"`, deep),
		"too many":  change(t, `"chatHistory": [`, `"chatHistory": [`+strings.Repeat(`{"id":"a","role":"user","content":"b"},`, maxParts)),
		"too large": strings.Repeat(" ", MaxBody) + docs(t),
	} {
		if _, err := Read([]byte(body)); err != ErrUnreadable {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAnInputThatNoActionCanHold(t *testing.T) {
	for name, input := range map[string]string{
		"twice": `{"a": 1, "a": 2, "to"`, "large": `{"a": "` + strings.Repeat("a", maxInput) + `", "to"`,
	} {
		body := change(t, "\"inputValues\": {\n    \"to\"", `"inputValues": `+input)
		frame, err := Read([]byte(body))
		if err != nil { // two names are refused for the whole request
			continue
		}
		if call := frame.Parts[len(frame.Parts)-1].Tool; call.Kind != "other" || !strings.HasPrefix(call.Name, "unreadable:") || call.MCPServer != nil {
			t.Errorf("%s: %+v", name, call)
		}
	}
}

func TestNames(t *testing.T) {
	long := strings.Repeat("n", 500)
	for _, one := range []struct{ name, id, want string }{
		{"Send", "tool-1", "Send [tool-1]"}, {"", "tool-1", "unknown [tool-1]"}, {"a\x00\nb", "t", "ab [t]"},
		{"Read [tool-1]", "tool-2", "Read [tool-1] [tool-2]"}, {long, "t", strings.Repeat("n", maxName) + "... [t]"},
	} {
		if got := nameOf(one.name, one.id); got != one.want {
			t.Errorf("%q", got)
		}
	}
	// An ID with other signs could look like a name with another ID.
	for _, id := range []string{"a] [b", "", long, "a b"} {
		if got := nameOf("x", id); !strings.HasPrefix(got, "x [sha256:") || len(got) > 256 {
			t.Errorf("%q", got)
		}
	}
}

func TestPerson(t *testing.T) {
	const id, tenant = "AAAAAAAA-1111-1111-1111-111111111111", "BBBBBBBB-2222-2222-2222-222222222222"
	body := change(t, `"id": "user-guid",`, `"id": "`+id+`",`)
	at := strings.LastIndex(body, "tenant-guid")
	body = body[:at] + tenant + body[at+len("tenant-guid"):]
	want := strings.ToLower(tenant + "/" + id)
	if person := read(t, body).Person; person.ID != want || person.Directory != want {
		t.Errorf("%+v", person)
	}
}

func TestAnswers(t *testing.T) {
	type answer struct {
		Block       bool   `json:"blockAction"`
		Code        int    `json:"reasonCode"`
		Reason      string `json:"reason"`
		Diagnostics string `json:"diagnostics"`
	}
	var got answer
	if err := json.Unmarshal(Block(ByPolicy, strings.Repeat("ä", 600)+"\xff", "ver_1"), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Block || got.Code != 1 || len([]rune(got.Reason)) != maxReason || got.Diagnostics != `{"verdict_id":"ver_1"}` {
		t.Errorf("%+v", got)
	}
	got = answer{}
	if err := json.Unmarshal(Block(ByFailure, "", ""), &got); err != nil || got.Reason == "" || got.Diagnostics != "" {
		t.Errorf("%+v %v", got, err)
	}
	got = answer{Block: true}
	if err := json.Unmarshal(Allow(), &got); err != nil || got.Block {
		t.Errorf("%+v %v", got, err)
	}
}

func TestAbilities(t *testing.T) {
	if _, err := contracts.Encode(contracts.Abilities{SchemaVersion: contracts.Version, Connector: ID, Abilities: Abilities}); err != nil {
		t.Error(err)
	}
}

func FuzzRead(f *testing.F) {
	f.Add([]byte(docs(f)))
	f.Add([]byte(`{"plannerContext":{},"toolDefinition":{"id":"a"},"inputValues":{},"conversationMetadata":{"agent":{"id":"a"},"conversationId":"c"}}`))
	f.Fuzz(func(t *testing.T, body []byte) {
		frame, err := Read(body)
		if err != nil {
			return
		}
		call := frame.Parts[len(frame.Parts)-1]
		if call.Kind != "tool_use" || call.Tool == nil || contracts.CheckInput(call.Tool.Input) != nil {
			t.Fatalf("%+v", call)
		}
		if again := read(t, string(body)); again.SessionID != frame.SessionID || again.Parts[0].Hash != frame.Parts[0].Hash {
			t.Fatal("the same request gives something else")
		}
	})
}
