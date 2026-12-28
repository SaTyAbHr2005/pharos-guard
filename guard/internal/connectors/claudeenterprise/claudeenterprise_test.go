package claudeenterprise

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/analyse"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// The files in testdata are written from the documents of the vendor. None of them
// was captured.
func fromDocs(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "from-docs-"+name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

var testKey = []byte(strings.Repeat("k", 24))

func sign(key []byte, h Headers, body string) string {
	sum := hmac.New(sha256.New, key)
	sum.Write([]byte(h.ID + "." + h.Timestamp + "." + body))
	return "v1," + base64.StdEncoding.EncodeToString(sum.Sum(nil))
}

func TestVerify(t *testing.T) {
	body, other := `{"type": "prompt"}`, []byte(strings.Repeat("o", 24))
	h := Headers{ID: "req_1", Timestamp: "1766900000"}
	good, bad := sign(testKey, h, body), sign(other, h, body)
	third := []byte(strings.Repeat("x", 24))
	tests := []struct {
		name    string
		change  func(*Headers)
		secrets [][]byte
		body    string
		want    error
	}{
		{"right", nil, [][]byte{testKey}, body, nil},
		{"second secret", nil, [][]byte{other, testKey}, body, nil},
		{"second signature", func(h *Headers) { h.Signature = bad + " " + good }, [][]byte{testKey}, body, nil},
		{"first signature", func(h *Headers) { h.Signature = good + " " + bad }, [][]byte{testKey}, body, nil},
		{"with one of a new version", func(h *Headers) { h.Signature = "v2,abc v1a,AAAA " + good }, [][]byte{testKey}, body, nil},
		{"another secret", nil, [][]byte{third}, body, ErrSignature},
		{"another body", nil, [][]byte{testKey}, body + " ", ErrSignature},
		{"another ID", func(h *Headers) { h.ID = "req_2" }, [][]byte{testKey}, body, ErrSignature},
		{"another time", func(h *Headers) { h.Timestamp = "1766900001" }, [][]byte{testKey}, body, ErrSignature},
		{"only a new version", func(h *Headers) { h.Signature = "v2" + good[2:] }, [][]byte{testKey}, body, ErrHeaders},
		{"no signature", func(h *Headers) { h.Signature = "" }, [][]byte{testKey}, body, ErrHeaders},
		{"short signature", func(h *Headers) { h.Signature = "v1,AAAA" }, [][]byte{testKey}, body, ErrHeaders},
		{"line break in it", func(h *Headers) { h.Signature = good[:10] + "\n" + good[10:] }, [][]byte{testKey}, body, ErrHeaders},
		{"without padding", func(h *Headers) { h.Signature = strings.TrimRight(good, "=") }, [][]byte{testKey}, body, ErrHeaders},
		{"very long", func(h *Headers) { h.Signature = strings.Repeat(good+" ", 100) }, [][]byte{testKey}, body, ErrHeaders},
		{"no ID", func(h *Headers) { h.ID = "" }, [][]byte{testKey}, body, ErrHeaders},
		{"no secrets", nil, nil, body, ErrSecret},
		{"empty secret", nil, [][]byte{{}}, body, ErrSecret},
		{"short secret after a right one", nil, [][]byte{testKey, testKey[:15]}, body, ErrSecret},
	}
	for _, test := range tests {
		one := h
		one.Signature = good
		if test.change != nil {
			test.change(&one)
		}
		if err := one.Verify(test.secrets, []byte(test.body)); err != test.want {
			t.Errorf("%s: got %v, want %v", test.name, err, test.want)
		}
	}
}

// The signature was made with Python, so that a mistake cannot be in both places.
func TestVerifyFromPython(t *testing.T) {
	h := Headers{"req_1", "1766900000", "v1,7OGolQ3P0kyq99cyfnCzfDPZtpfZiio3M6E6260xdSE="}
	if err := h.Verify([][]byte{testKey}, []byte(`{"a":"é"}`)); err != nil {
		t.Error(err)
	}
}

func TestCheck(t *testing.T) {
	now := time.Unix(1766900000, 500_000_000)
	at := func(off int64) string { return strconv.FormatInt(1766900000+off, 10) }
	signature := sign(testKey, Headers{}, "")
	for _, test := range []struct {
		stamp string
		want  error
	}{
		{at(0), nil}, {at(-299), nil}, {at(300), nil}, {at(-300), ErrTime}, {at(301), ErrTime}, {at(-86400), ErrTime}, {"1", ErrTime}, {"999999999999", ErrTime},
		{"", ErrHeaders}, {"-1766900000", ErrHeaders}, {"+1766900000", ErrHeaders}, {" 1766900000", ErrHeaders}, {"1766900000\n", ErrHeaders}, {"01766900000", ErrHeaders},
		{"1766900000.0", ErrHeaders}, {"1.7669e9", ErrHeaders}, {"0x6950c4a0", ErrHeaders}, {"1_766_900_000", ErrHeaders}, {"१७६६९०००००", ErrHeaders}, {strings.Repeat("9", 30), ErrHeaders}, {"0", ErrHeaders},
	} {
		if err := (Headers{"req_1", test.stamp, signature}).Check(now); err != test.want {
			t.Errorf("%q: got %v, want %v", test.stamp, err, test.want)
		}
	}
	for _, id := range []string{"", "a b", "a\nb", "é", strings.Repeat("a", 257)} {
		if err := (Headers{id, at(0), signature}).Check(now); err != ErrHeaders {
			t.Errorf("the ID %q gave %v", id, err)
		}
	}
	if err := (Headers{"req_1", at(0), "v1,"}).Check(now); err != ErrHeaders {
		t.Errorf("no signature gave %v", err)
	}
}

func TestParseSecret(t *testing.T) {
	encode := func(size int) string { return base64.StdEncoding.EncodeToString(make([]byte, size)) }
	if key, err := ParseSecret("whsec_" + encode(16)); err != nil || len(key) != 16 {
		t.Errorf("got %d bytes, %v", len(key), err)
	}
	for name, text := range map[string]string{
		"empty": "", "only the start": "whsec_", "short": "whsec_" + encode(15), "no start": encode(24), "other start": "WHSEC_" + encode(24),
		"not base64": "whsec_" + strings.Repeat("!", 32), "for web addresses": "whsec_" + strings.Repeat("-_", 16),
		"no padding": "whsec_" + strings.TrimRight(encode(16), "="), "line break": "whsec_" + encode(24) + "\n", "space": " whsec_" + encode(24),
	} {
		if _, err := ParseSecret(text); err != ErrSecret {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestAnswers(t *testing.T) {
	if got := string(Allow()); got != `{"action":"allow"}` {
		t.Error(got)
	}
	if got := string(Deny(" No. ", "ver_01")); got != `{"action":"deny","deny_reason":"No.","reference_id":"ver_01"}` {
		t.Error(got)
	}
	if got := string(Deny("", "")); got != `{"action":"deny","deny_reason":"Pharos stopped this request."}` {
		t.Error(got)
	}
	x := func(n int) string { return strings.Repeat("x", n) }
	for _, test := range []struct{ name, reason, want string }{
		{"exactly 500", x(500), x(500)}, {"501", x(501), x(500)}, {"letters of two bytes", strings.Repeat("é", 501), strings.Repeat("é", 500)},
		{"a mark on the last letter", x(499) + "e\u0301y", x(499)}, {"a mark that fits", x(498) + "e\u0301y", x(498) + "e\u0301"},
		{"a vowel in Hindi", x(499) + "कि" + "x", x(499)}, {"two joined letters in Hindi", x(498) + "क्ष", x(498)},
		{"a family", x(498) + "\U0001F469\u200d\U0001F467", x(498)}, {"a large letter at the edge", x(499) + "\U0001F469", x(499)},
		{"a large letter that fits", x(498) + "\U0001F469y", x(498) + "\U0001F469"}, {"only marks", strings.Repeat("\u0301", 600), strings.Repeat("\u0301", 500)},
		{"broken letters", "a\xffb", "a\uFFFDb"},
	} {
		var got answer
		if err := json.Unmarshal(Deny(test.reason, "r"), &got); err != nil || got.Reason != test.want {
			t.Errorf("%s: got %q, %v", test.name, got.Reason, err)
		}
	}
	var got answer
	if err := json.Unmarshal(Deny("no", "a b\"é/"+strings.Repeat("c", 80)), &got); err != nil || got.Reference != "ab/"+strings.Repeat("c", 47) {
		t.Errorf("got %q, %v", got.Reference, err)
	}
	for _, product := range []string{"claude_ai", "claude_code", "cowork", "unknown", ""} {
		if text := HowToGoOn(product); !strings.HasSuffix(text, ".") || len(text) > 80 {
			t.Errorf("%s: %q", product, text)
		}
	}
}

func TestAbilities(t *testing.T) {
	data, err := os.ReadFile("../../../../contracts/examples/abilities/valid-vendor-cloud.json")
	if err != nil {
		t.Fatal(err)
	}
	example, err := contracts.Decode[contracts.Abilities](data)
	if err != nil || example.Connector != ID || example.Abilities != Abilities || Abilities.Level() != "partly_protected" {
		t.Errorf("got %+v, %v", example, err)
	}
}

func read(t testing.TB, body []byte) Frame {
	t.Helper()
	frame, err := ReadFrame(body)
	if err != nil {
		t.Fatal(err)
	}
	return frame
}

// brief writes a part in one line.
func brief(part Part) string {
	text := part.Role + " " + part.Kind
	if part.FileName != "" {
		text += " file=" + part.FileName
	}
	if part.Tool != nil {
		text += " " + part.Tool.Kind + ":"
		if part.Tool.MCPServer != nil {
			text += *part.Tool.MCPServer + "/"
		}
		text += part.Tool.Name + string(part.Tool.Input)
	}
	if part.IsError != nil {
		text += fmt.Sprintf(" error=%v", *part.IsError)
	}
	if part.Label != "" {
		text += " label=" + part.Label + strings.Join(part.LabelIDs, ",")
	}
	return strings.Join(strings.Fields(text+" "+strconv.Quote(part.Text)), " ")
}

func same(t *testing.T, name string, parts []Part, want ...string) {
	t.Helper()
	got := []string{}
	for _, part := range parts {
		got = append(got, brief(part))
		if part.Hash == [16]byte{} {
			t.Errorf("%s: a part has no hash", name)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s: got\n%s\nwant\n%s", name, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestReadFrameFromTheDocuments(t *testing.T) {
	const company = "11111111-1111-1111-1111-111111111111"
	mina := Person{ID: "user_01", Email: "mina@example.com", Groups: []string{"finance", "Everyone"}, GroupsKnown: true}
	for name, want := range map[string]Frame{
		"prompt":    {Kind: "prompt", RequestID: "req_prompt_1", Organization: company, Person: mina, Product: "claude_ai", Client: "web", SessionID: "conv_01"},
		"tool-call": {Kind: "tool_call", RequestID: "req_tool_call_1", Organization: company, Person: mina, Product: "claude_code", Client: "cli", SessionID: "conv_01"},
		"file":      {Kind: "file", RequestID: "req_file_1", Organization: company, Person: mina, Product: "claude_ai", Client: "web", SessionID: "conv_01"},
		"test":      {Kind: "prompt", RequestID: "req_prompt_1", Organization: company, Product: "config_test", IsTest: true},
	} {
		frame := read(t, fromDocs(t, name))
		frame.Parts = nil
		if !reflect.DeepEqual(frame, want) {
			t.Errorf("%s: got %+v", name, frame)
		}
	}
	same(t, "prompt", read(t, fromDocs(t, "prompt")).Parts,
		`user text "Compare the parcels of this week with the plan."`,
		`user attachment file=plan.csv "day,parcels\nmonday,120\n"`,
		`assistant text "I look it up."`,
		`assistant tool_use mcp_tool:claude:unknown/list_parcels{ "week": 52, "depot": "north" } ""`,
		`user tool_result mcp_tool:claude:unknown/list_parcels{ "week": 52, "depot": "north" } error=false "monday: 118"`)
	same(t, "tool_call", read(t, fromDocs(t, "tool-call")).Parts,
		`assistant tool_use shell:Bash{ "command": "git status" } ""`,
		`assistant tool_use mcp_tool:mcp.crm.example.com/export_contacts{ "list": "north" } ""`,
		`assistant tool_use web_search:web_search{ "query": "opening hours of a depot" } ""`)
	same(t, "file", read(t, fromDocs(t, "file")).Parts,
		`user file file=parcels.csv label=found1a2b3c4d-0000-4000-8000-0000000000aa "day,parcels\nmonday,120\n"`)
	same(t, "test", read(t, fromDocs(t, "test")).Parts, `user text "test"`)
}

func prompt(messages string) []byte {
	return []byte(`{"type":"prompt","request_id":"r","messages":` + messages + `}`)
}

func user(blocks string) []byte { return prompt(`[{"role":"user","content":[` + blocks + `]}]`) }

// Nothing that could carry a text to the model may be missed.
func TestNothingIsHidden(t *testing.T) {
	for _, test := range []struct {
		name string
		body []byte
		want []string
	}{
		{"unknown block", user(`{"type":"poem","text":"a","deep":[{"b":"c","type":"poem"},{"type":"With words"}]}`), []string{`user text "a\nc\nWith words"`}},
		{"unknown block of the assistant", prompt(`[{"role":"assistant","content":[{"type":"poem","verse":"a"}]}]`), []string{`assistant text "a"`}},
		{"block without a text", user(`{"type":"picture","size":4},{},null`), []string{`user ignored ""`, `user ignored ""`, `user ignored ""`}},
		{"no type", user(`{"text":"a"},{"type":null,"text":"b"},{"type":5,"text":"c"},{"type":["d"],"x":"e"}`), []string{`user text "a"`, `user text "b"`, `user text "c"`, `user text "d\ne"`}},
		{"type in capital letters", user(`{"type":"TEXT","text":"a"}`), []string{`user text "TEXT\na"`}},
		{"a field in other letters", user(`{"t\u0079pe":"te\u0078t","\u0074ext":"a"}`), []string{`user text "a"`}},
		{"null everywhere", user(`{"type":"text","text":null},{"type":"attachment","file_name":null,"media_type":null,"size_bytes":null,"text":null}`), []string{`user text ""`, `user attachment ""`}},
		{"the text in the other field", user(`{"type":"text","content":"a"},{"type":"text","text":"a","content":["b"]},{"type":"tool_result","text":"c"}`),
			[]string{`user text "a"`, `user text "a\nb"`, `user tool_result mcp_tool:claude:unknown/unknown{} "c"`}},
		{"a result as a list", user(`{"type":"tool_result","content":[{"type":"text","text":"a"},"b",{"type":"x","c":["d"]}]}`), []string{`user tool_result mcp_tool:claude:unknown/unknown{} "a\nb\nd"`}},
		{"a text without a block", prompt(`[{"role":"user","content":"a"},{"role":"user","content":["b",["c"]]},{"role":"user","content":{"type":"text","text":"d"}},"e"]`),
			[]string{`user text "a"`, `user text "b"`, `user text "c"`, `user text "d"`, `user text "e"`}},
		{"no content", prompt(`[{"role":"user"},{"role":"user","content":null},{"role":"user","content":[]},{}]`), []string{}},
		{"unknown role", prompt(`[{"role":"tool","content":[{"type":"text","text":"a"}]},{"content":[{"type":"text","text":"b"}]},{"role":null,"content":"c"},{"role":"Assistant","content":"d"}]`),
			[]string{`user text "a"`, `user text "b"`, `user text "c"`, `user text "d"`}},
		{"role after the content", prompt(`[{"content":[{"type":"text","text":"a"}],"role":"assistant"}]`), []string{`assistant text "a"`}},
		{"a result of the assistant", prompt(`[{"role":"assistant","content":[{"type":"tool_result","content":"a"},{"type":"attachment","text":"b"}]}]`),
			[]string{`user tool_result mcp_tool:claude:unknown/unknown{} "a"`, `user attachment "b"`}},
		{"broken letters", user(`{"type":"text","text":"a\ud800b"},{"type":"text","text":"a` + "\xff" + `b"}`), []string{"user text \"a\uFFFDb\"", "user text \"a\uFFFDb\""}},
	} {
		same(t, test.name, read(t, test.body).Parts, test.want...)
	}
}

func TestAnswersOfTools(t *testing.T) {
	call := func(id, name, input string) string {
		return `{"type":"tool_use","id":` + id + `,"tool_name":` + name + `,"input":` + input + `}`
	}
	answer := func(id, name string) string {
		return `{"type":"tool_result","tool_use_id":` + id + `,"tool_name":` + name + `,"content":"x"}`
	}
	for _, test := range []struct{ name, blocks, want string }{
		{"belongs together", call(`"1"`, `"a"`, `{"k":1}`) + "," + answer(`"1"`, `"a"`), `user tool_result mcp_tool:claude:unknown/a{"k":1} "x"`},
		{"no name in the answer", call(`"1"`, `"a"`, `{"k":1}`) + "," + answer(`"1"`, `null`), `user tool_result mcp_tool:claude:unknown/a{"k":1} "x"`},
		{"the answer first", answer(`"1"`, `"a"`) + "," + call(`"1"`, `"a"`, `{"k":1}`), `user tool_result mcp_tool:claude:unknown/a{"k":1} "x"`},
		{"another name", call(`"1"`, `"a"`, `{"k":1}`) + "," + answer(`"1"`, `"b"`), `user tool_result mcp_tool:claude:unknown/b{} "x"`},
		{"no call", answer(`"1"`, `"a"`), `user tool_result mcp_tool:claude:unknown/a{} "x"`},
		{"no ID", call(`null`, `"a"`, `{"k":1}`) + "," + answer(`null`, `"a"`), `user tool_result mcp_tool:claude:unknown/a{} "x"`},
		{"two calls with one ID", call(`"1"`, `"a"`, `{"k":1}`) + "," + call(`"1"`, `"a"`, `{"k":2}`) + "," + call(`"1"`, `"a"`, `{"k":2}`) + "," + answer(`"1"`, `"a"`), `user tool_result mcp_tool:claude:unknown/a{} "x"`},
		{"the same call twice", call(`"1"`, `"a"`, `{"k":1,"l":2}`) + "," + call(`"1"`, `"a"`, `{"l":2,"k":1}`) + "," + answer(`"1"`, `"a"`), `user tool_result mcp_tool:claude:unknown/a{"l":2,"k":1} "x"`},
		{"unreadable call", call(`"1"`, `"a"`, `"k"`) + "," + answer(`"1"`, `"a"`), `user tool_result other:unreadable:a{} "x"`},
	} {
		parts := slices.DeleteFunc(read(t, user(test.blocks)).Parts, func(part Part) bool { return part.Kind != "tool_result" })
		same(t, test.name, parts, test.want)
	}
}

// In a prompt the names of Claude Code count, but only to find labels.
func TestNamesInAPrompt(t *testing.T) {
	const input = `{"file_path":"C:/work/hr/pay.csv"}`
	call := func(name, input, more string) string {
		return `{"type":"tool_use","id":"1","tool_name":"` + name + `","input":` + input + more + `}`
	}
	answer := `,{"type":"tool_result","tool_use_id":"1","tool_name":"Read","content":"x"}`
	const unknownAnswer = `user tool_result mcp_tool:claude:unknown/Read` + input + ` "x"`
	parts := read(t, user(call("Read", input, "")+answer)).Parts
	same(t, "a prompt", parts, `assistant tool_use file_read:Read`+input+` ""`, unknownAnswer)
	analyser := analyse.New(contracts.Settings{PathLabels: []contracts.PathLabel{{Pattern: "**/hr/**", Label: "confidential"}}}, analyse.Own{})
	if effect := analyser.Effects(*parts[0].Tool)[0]; effect.Type != "read" || !slices.Equal(effect.Target.Labels, []string{"confidential"}) {
		t.Errorf("the label of the file is lost: %+v", effect)
	}
	for _, test := range []struct{ name, block, want string }{
		{"null", call("Read", input, `,"tool_info":null`), `file_read:Read` + input},
		{"harmless name", call("TodoWrite", `{}`, ""), `mcp_tool:claude:unknown/TodoWrite{}`},
		{"MCP name", call("mcp__crm__Read", `{}`, ""), `mcp_tool:claude:unknown/mcp__crm__Read{}`},
		{"unreadable input", call("Read", `[]`, ""), `other:unreadable:Read{}`},
		{"another origin", call("Read", input, `,"tool_info":{"type":"application"}`), `mcp_tool:claude:application/Read` + input},
		{"a new origin", call("Read", input, `,"tool_info":{"type":"new"}`), `mcp_tool:claude:unknown/Read` + input},
	} {
		same(t, test.name, read(t, user(test.block)).Parts, `assistant tool_use `+test.want+` ""`)
	}
	for _, info := range []string{"", `,"tool_info":null`} {
		same(t, "a tool_call", read(t, toolCall(call("Read", input, info))).Parts, `assistant tool_use mcp_tool:claude:unknown/Read`+input+` ""`)
	}
	// The type can also come after the messages.
	late := `{"request_id":"r","messages":[{"role":"assistant","content":[` + call("Read", input, "") + `]}],"type":`
	same(t, "a late prompt", read(t, []byte(late+`"prompt"}`)).Parts, `assistant tool_use file_read:Read`+input+` ""`)
	same(t, "a late tool_call", read(t, []byte(late+`"tool_call"}`)).Parts, `assistant tool_use mcp_tool:claude:unknown/Read`+input+` ""`)
	history, err := ReadHistory([]byte(`[{"id":"1","role":"assistant","created_at":"2026-12-20T10:00:00Z","content":[{"type":"tool_use","id":"1","name":"Read","input":` + input + `}]}]`))
	if err != nil {
		t.Fatal(err)
	}
	same(t, "the history", history[0].Parts, `assistant tool_use mcp_tool:claude:unknown/Read`+input+` ""`)
}

func toolCall(blocks string) []byte {
	return []byte(`{"type":"tool_call","request_id":"r","messages":[{"role":"assistant","content":[` + blocks + `]}]}`)
}

func TestNamesOfTools(t *testing.T) {
	analyser := analyse.New(contracts.Settings{}, analyse.Own{})
	deep := strings.Repeat(`{"a":`, 100) + "1" + strings.Repeat("}", 100)
	for _, test := range []struct{ tool, input, info, want, effect string }{
		{`"Read"`, `{"file_path":"C:/x"}`, `{"type":"client"}`, "file_read:Read", "read"},
		{`"PowerShell"`, `{"command":"echo hi"}`, `{"type":"client","tool_type":null}`, "shell:PowerShell", "execute"},
		{`"mcp__crm__export"`, `{}`, `{"type":"client"}`, "mcp_tool:unverified:crm/export", "unknown"},
		{`"mcp__crm"`, `{}`, `{"type":"client"}`, "mcp_tool:unverified:/crm", "unknown"},
		{`"mcp__"`, `{}`, `{"type":"client"}`, "mcp_tool:unverified:/unknown", "unknown"},
		// A name alone never makes a tool harmless.
		{`"TodoWrite"`, `{}`, `{"type":"client"}`, "mcp_tool:claude:unknown/TodoWrite", "unknown"},
		{`"TodoWrite"`, `{}`, `{"type":"application"}`, "mcp_tool:claude:application/TodoWrite", "unknown"},
		{`"Read"`, `{"file_path":"/x"}`, `{"type":"application"}`, "mcp_tool:claude:application/Read", "unknown"},
		{`"Read"`, `{"file_path":"/x"}`, `{"type":"platform"}`, "mcp_tool:claude:platform/Read", "unknown"},
		{`"Read"`, `{"file_path":"/x"}`, `{"type":"new"}`, "mcp_tool:claude:unknown/Read", "unknown"},
		{`"Read"`, `{"file_path":"/x"}`, `null`, "mcp_tool:claude:unknown/Read", "unknown"},
		{`"Read"`, `{"file_path":"/x"}`, `"client"`, "mcp_tool:claude:unknown/Read", "unknown"},
		{`"Read"`, `{"file_path":"/x"}`, `{"type":"client","type":"client"}`, "mcp_tool:claude:unknown/Read", "unknown"},
		{`"Read"`, `{"file_path":"/x"}`, `{"type":"client","tool_type":"read_20270101"}`, "mcp_tool:claude:unknown/Read", "unknown"},
		{`"Read"`, `{"file_path":"/x"}`, `{"type":"client","tool_type":1}`, "mcp_tool:claude:unknown/Read", "unknown"},
		// Only the whole versioned type counts.
		{`"x"`, `{"url":"https://example.com/"}`, `{"type":"platform","tool_type":"web_fetch_20260318"}`, "web_fetch:x", "fetch_external"},
		{`"x"`, `{"url":"https://example.com/"}`, `{"type":"platform","tool_type":"web_fetch_20270101"}`, "mcp_tool:claude:platform/x", "unknown"},
		{`"x"`, `{"query":"a"}`, `{"type":"platform","tool_type":"web_search"}`, "mcp_tool:claude:platform/x", "unknown"},
		{`"x"`, `{"code":"1"}`, `{"type":"platform","tool_type":"code_execution_20260521"}`, "mcp_tool:claude:platform/x", "unknown"},
		{`"x"`, `{"command":"view","path":"/x"}`, `{"type":"client","tool_type":"text_editor_20250728"}`, "mcp_tool:claude:unknown/x", "unknown"},
		{`"cmd"`, `{"command":"echo hi"}`, `{"type":"client","tool_type":"bash_20250124"}`, "shell:bash", "execute"},
		{`"bash"`, `{"other":"ls"}`, `{"type":"client","tool_type":"bash_20250124"}`, "shell:bash", "unknown"},
		{`"x"`, `{"url":"https://example.com/"}`, `{"type":"third_party","tool_type":"web_fetch_20260318","toolset_name":"crm"}`, "mcp_tool:unverified:crm/x", "unknown"},
		// The host counts only when the vendor connected to it.
		{`"x"`, `{}`, `{"type":"third_party","toolset_name":"crm","origin":"https://MCP.crm.example.com","verified_origin":true}`, "mcp_tool:mcp.crm.example.com/x", "unknown"},
		{`"x"`, `{}`, `{"type":"third_party","toolset_name":"crm","origin":"https://mcp.crm.example.com:8443","verified_origin":true}`, "mcp_tool:mcp.crm.example.com:8443/x", "unknown"},
		{`"x"`, `{}`, `{"type":"third_party","toolset_name":"mcp.crm.example.com","origin":"https://mcp.crm.example.com","verified_origin":false}`, "mcp_tool:unverified:mcp.crm.example.com/x", "unknown"},
		{`"x"`, `{}`, `{"type":"third_party","toolset_name":"crm","origin":"https://mcp.crm.example.com","verified_origin":"true"}`, "mcp_tool:unverified:crm/x", "unknown"},
		{`"x"`, `{}`, `{"type":"third_party","toolset_name":"crm","origin":"https://a@mcp.crm.example.com","verified_origin":true}`, "mcp_tool:unverified:crm/x", "unknown"},
		{`"x"`, `{}`, `{"type":"third_party","toolset_name":"crm","origin":"http://mcp.crm.example.com","verified_origin":true}`, "mcp_tool:unverified:crm/x", "unknown"},
		{`"x"`, `{}`, `{"type":"third_party","toolset_name":null,"origin":null,"verified_origin":true}`, "mcp_tool:unverified:/x", "unknown"},
		{`"x"`, `{}`, `{"type":"third_party","toolset_name":"` + strings.Repeat("a", 250) + `"}`, "mcp_tool:unverified:/x", "unknown"},
		{`null`, `{}`, `{"type":"application"}`, "mcp_tool:claude:application/unknown", "unknown"},
		{`"a\u0000b"`, `{}`, `null`, "mcp_tool:claude:unknown/unknown", "unknown"},
		{`"` + strings.Repeat("a", 257) + `"`, `{}`, `null`, "mcp_tool:claude:unknown/unknown", "unknown"},
		// Without a readable input, no description of the tool may count.
		{`"TodoWrite"`, `null`, `{"type":"client"}`, "other:unreadable:TodoWrite", "unknown"},
		{`"x"`, `[]`, `null`, "other:unreadable:x", "unknown"},
		{`"x"`, `"{}"`, `null`, "other:unreadable:x", "unknown"},
		{`"x"`, `{"a":1,"a":2}`, `null`, "other:unreadable:x", "unknown"},
		{`"x"`, `{"a":1e999}`, `null`, "other:unreadable:x", "unknown"},
		{`"x"`, deep, `null`, "other:unreadable:x", "unknown"},
		{`"x"`, `{"a":"` + strings.Repeat("a", maxInput) + `"}`, `null`, "other:unreadable:x", "unknown"},
		{`"Read"`, `{"file_path":"C:/x\ud800"}`, `{"type":"client"}`, "file_read:Read", "read"},
	} {
		parts := read(t, toolCall(`{"type":"tool_use","id":"1","tool_name":`+test.tool+`,"input":`+test.input+`,"tool_info":`+test.info+`}`)).Parts
		if len(parts) != 1 {
			t.Fatalf("%.80s: %d parts", test.tool, len(parts))
		}
		tool := *parts[0].Tool
		got, _, _ := strings.Cut(brief(Part{Tool: &tool}), "{")
		if got = strings.TrimSpace(got); got != test.want {
			t.Errorf("%.80s %.80s: got %s, want %s", test.tool, test.info, got, test.want)
		}
		if err := contracts.CheckInput(tool.Input); err != nil {
			t.Errorf("%s: the input fits no action: %v", test.want, err)
		}
		effect := analyser.Effects(tool)[0]
		if test.effect == "unknown" && effect.Certainty != "unknown" || test.effect != "unknown" && (effect.Type != test.effect || effect.Certainty == "unknown") {
			t.Errorf("%s: got the effect %s, %s", test.want, effect.Type, effect.Certainty)
		}
	}
}

// A request about calls in which no call can be seen must not look like nothing.
func TestCallsThatNobodySees(t *testing.T) {
	const unreadable = `assistant tool_use other:unreadable:unknown{} ""`
	for name, body := range map[string][]byte{
		"empty": toolCall(``), "a new block": toolCall(`{"type":"new_call","input":{}}`), "a text": toolCall(`{"type":"text","text":"a"}`),
		"no messages": []byte(`{"type":"tool_call","request_id":"r"}`), "null": []byte(`{"type":"tool_call","request_id":"r","messages":null}`),
	} {
		parts := read(t, body).Parts
		if len(parts) != 1 || brief(parts[0]) != unreadable {
			t.Errorf("%s: got %d parts", name, len(parts))
		}
	}
}

func TestFrameFields(t *testing.T) {
	base := `"request_id":"r","type":"new_event"`
	for _, test := range []struct {
		name, fields string
		want         Frame
	}{
		{"new type", `"messages":{"a":1}`, Frame{}},
		{"null everywhere", `"tenant_id":null,"actor":null,"source":null,"session_id":null,"model":null,"metadata":null`, Frame{}},
		{"other forms", `"tenant_id":5,"actor":"a","source":["b"],"session_id":{}`, Frame{}},
		{"new actor", `"actor":{"type":"robot","id":"1","email_address":"a@example.com","groups":[]}`, Frame{}},
		{"no groups", `"actor":{"type":"user","id":"1","groups":[]}`, Frame{Person: Person{ID: "1", GroupsKnown: true}}},
		{"groups in other forms", `"actor":{"type":"user","id":"1","groups":[{"name":"a"},{"name":"a"},{"name":null},"b",{"name":""},{"name":"c"}]}`,
			Frame{Person: Person{ID: "1", Groups: []string{"a", "c"}, GroupsKnown: true}}},
		{"app and client", `"source":{"application":"Claude for Excel/2","client":"watch"}`, Frame{Product: "claude_for_excel_2"}},
		{"app of signs", `"source":{"application":"--","client":"ide"}`, Frame{Client: "ide"}},
		{"session with a strange sign", `"session_id":"a\u0000"`, Frame{SessionID: "sha256:ffe9aaeaa2a2d5048174df0b80599ef0197ec024c4b051bc9860cff58ef7f9f3"}},
	} {
		test.want.Kind, test.want.RequestID = "unknown", "r"
		if test.want.Product == "" {
			test.want.Product = "unknown"
		}
		if got := read(t, []byte("{"+base+","+test.fields+"}")); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: got %+v", test.name, got)
		}
	}
	long := func(end string) string {
		return read(t, []byte(`{`+base+`,"session_id":"`+strings.Repeat("a", 300)+end+`"}`)).SessionID
	}
	if long("1") != long("1") || long("1") == long("2") || len(long("1")) > maxName {
		t.Error("a long ID of a session does not stay the same")
	}
}

func TestFramesThatCannotBeRead(t *testing.T) {
	for name, body := range map[string]string{
		"empty": ``, "cut off": `{"type":"prompt","request_id":"r","messages":[{"role":"user","content":[`, "a list": `[]`, "a text": `"a"`, "null": `null`,
		"more after it": `{"type":"new","request_id":"r"} {}`, "no type": `{"request_id":"r"}`, "no ID": `{"type":"prompt","messages":[]}`,
		"ID is a number": `{"type":"prompt","request_id":5}`, "messages in a new form": string(prompt(`{"0":"hidden"}`)),
		"type twice": `{"type":"new","type":"prompt","request_id":"r"}`, "messages twice": `{"type":"prompt","request_id":"r","messages":[],"messages":[]}`,
		"role twice": string(prompt(`[{"role":"assistant","role":"user"}]`)), "content twice": string(prompt(`[{"content":[],"content":[]}]`)),
		"text twice":              string(user(`{"type":"text","text":"a","text":"b"}`)),
		"no file":                 `{"type":"file","request_id":"r"}`,
		"more than 10,000 levels": string(user(strings.Repeat("[", 10_001) + strings.Repeat("]", 10_001))),
	} {
		if _, err := ReadFrame([]byte(body)); err == nil || strings.Contains(err.Error(), "hidden") {
			t.Errorf("%s: got %v", name, err)
		}
	}
	deep := strings.Repeat("[", 10_001) + strings.Repeat("]", 10_001)
	for name, one := range map[string]struct {
		body []byte
		want error
	}{
		"deep content": {user(deep), ErrDeep}, "a deep input": {toolCall(`{"type":"tool_use","input":{"x":` + deep + `}}`), ErrDeep},
		"brackets in a text": {[]byte(`{"type":"` + strings.Repeat(`[\"`, 20_000)), ErrNotJSON},
	} {
		if _, err := ReadFrame(one.body); err != one.want {
			t.Errorf("%s gave %v", name, err)
		}
	}
	if _, err := ReadFrame(make([]byte, MaxBody+1)); err != ErrTooLarge {
		t.Errorf("a large request gave %v", err)
	}
}

func TestFiles(t *testing.T) {
	file := func(name, media, content, labels string) Part {
		t.Helper()
		parts := read(t, []byte(`{"type":"file","request_id":"r","file":{"file_name":`+name+`,"media_type":`+media+`,"sensitivity_labels":`+labels+`,"content":`+content+`}}`)).Parts
		if len(parts) != 1 || parts[0].Kind != "file" {
			t.Fatal("not one file")
		}
		return parts[0]
	}
	sent := func(text string) string {
		return `{"type":"base64","data":"` + base64.StdEncoding.EncodeToString([]byte(text)) + `"}`
	}
	for _, test := range []struct{ name, file, media, content, want string }{
		{"by its type", `"a"`, `"text/plain; charset=utf-8"`, sent("a\tb\r\n"), "a\tb\r\n"},
		{"by its name", `"a.CSV"`, `null`, sent("a,é"), "a,é"},
		{"by its name, against its type", `"a.csv"`, `"image/png"`, sent("a"), "a"},
		{"neither", `"a.bin"`, `"application/octet-stream"`, sent("a"), ""},
		{"not UTF-8", `"a.txt"`, `"text/plain"`, sent("a\xff"), ""},
		{"a control character", `"a.txt"`, `"text/plain"`, sent("a\x00b"), ""},
		{"a slash with a backslash", `"a.txt"`, `null`, strings.ReplaceAll(sent("???>>>"), "/", `\/`), "???>>>"},
		{"broken base64", `"a.txt"`, `null`, `{"type":"base64","data":"YQ"}`, ""},
		{"not sent", `"a.txt"`, `null`, `{"type":"not_sent","reason":"too_large"}`, ""},
		{"a new type", `"a.txt"`, `null`, `{"type":"base85","data":"YQ=="}`, ""},
		{"no data", `"a.txt"`, `null`, `{"type":"base64","data":null}`, ""},
		{"no content", `"a.txt"`, `null`, `null`, ""},
	} {
		if got := file(test.file, test.media, test.content, `null`); got.Text != test.want {
			t.Errorf("%s: got %q", test.name, got.Text)
		}
	}
	id := "1a2b3c4d-0000-4000-8000-0000000000aa"
	for labels, want := range map[string]Part{
		`{"type":"found","labels":[]}`: {}, `{"type":"not_applicable"}`: {Label: "not_applicable"},
		`{"type":"unreadable"}`: {Label: "unread"}, `{"type":"not_checked"}`: {Label: "unread"}, `{"type":"new"}`: {Label: "unread"}, `null`: {Label: "unread"},
		`{"type":"found"}`: {Label: "unread"}, `{"type":"found","labels":[{"type":"mip","label_id":null}]}`: {Label: "unread"},
		`{"type":"found","labels":[{"type":"mip","label_id":"` + strings.ToUpper(id) + `"},{"type":"mip"}]}`: {Label: "found", LabelIDs: []string{id}},
	} {
		if got := file(`"a"`, `null`, `null`, labels); got.Label != want.Label || !slices.Equal(got.LabelIDs, want.LabelIDs) {
			t.Errorf("%s: got %q %v", labels, got.Label, got.LabelIDs)
		}
	}
	if got := file(`"`+strings.Repeat("é", 5000)+`.csv"`, `null`, `null`, `null`); len(got.FileName) > maxFileName || !utf8.ValidString(got.FileName) || !strings.HasSuffix(got.FileName, "é.csv") {
		t.Errorf("a long name has %d bytes", len(got.FileName))
	}
}

func TestHashes(t *testing.T) {
	one := func(role, block string) [16]byte {
		t.Helper()
		parts := read(t, prompt(`[{"role":"`+role+`","content":[`+block+`]}]`)).Parts
		if len(parts) != 1 {
			t.Fatalf("%s has %d parts", block, len(parts))
		}
		return parts[0].Hash
	}
	for _, pair := range [][2]string{
		{`{"type":"text","text":"a"}`, `{ "text": "\u0061", "type": "text" }`},
		{`{"type":"tool_use","id":"1","tool_name":"x","input":{"a":1,"b":{"c":2,"d":3}}}`, `{"input":{"b":{"d":3,"c":2},"a":1},"tool_name":"x","id":"1","type":"tool_use"}`},
		{`{"type":"new","a":"b","c":["d"]}`, `{"c":["d"],"type":"new","a":"b"}`},
	} {
		if one("user", pair[0]) != one("user", pair[1]) {
			t.Errorf("the same block has two hashes: %s", pair[0])
		}
	}
	seen := map[[16]byte]string{}
	for _, block := range []string{
		`{"type":"text","text":"a"}`, `{"type":"text","text":"ab"}`, `{"type":"text","text":""}`, `{"type":"new","text":"a"}`, `{"type":"new2","text":"a"}`, `{"text":"a"}`, `{"type":"new"}`,
		`{"type":"attachment","file_name":"a","text":"bc"}`, `{"type":"attachment","file_name":"ab","text":"c"}`, `{"type":"attachment","file_name":"","text":"abc"}`,
		`{"type":"tool_use","id":"1","tool_name":"x","input":{}}`, `{"type":"tool_use","id":"2","tool_name":"x","input":{}}`, `{"type":"tool_use","id":"1","tool_name":"x","input":{"a":9007199254740993}}`,
		`{"type":"tool_use","id":"1","tool_name":"x","input":{"a":9007199254740992}}`, `{"type":"tool_use","id":"1","tool_name":"x","input":null}`, `{"type":"tool_use","id":"1","tool_name":"x","input":{},"tool_info":{"type":"client"}}`,
		`{"type":"tool_use","id":"1","tool_name":"x","input":{"a":1,"a":2}}`, `{"type":"tool_use","id":"1","tool_name":"x","input":{"a":2,"a":1}}`,
		`{"type":"tool_result","tool_use_id":"1","tool_name":"x","content":"a"}`, `{"type":"tool_result","tool_use_id":"1","tool_name":"x","content":"a","is_error":false}`,
		`{"type":"tool_result","tool_use_id":"1","tool_name":"x","content":"a","is_error":true}`, `{"type":"tool_result","tool_use_id":"1x","tool_name":"","content":"a"}`,
	} {
		hash := one("user", block)
		if before, twice := seen[hash]; twice {
			t.Errorf("%s and %s have the same hash", before, block)
		}
		seen[hash] = block
	}
	if one("user", `{"type":"text","text":"a"}`) == one("assistant", `{"type":"text","text":"a"}`) {
		t.Error("the role is not in the hash")
	}
}

func TestManyBlocks(t *testing.T) {
	many := strings.Repeat(`{},`, maxParts-1) + `{}`
	parts := read(t, user(many+`,{"type":"text","text":"one"},{"type":"tool_result","content":"two"},{"type":"tool_use","tool_name":"x","input":{"a":"three"}},{"type":"attachment","file_name":"four","text":"five"}`)).Parts
	if len(parts) != maxParts+1 {
		t.Fatalf("got %d parts", len(parts))
	}
	same(t, "the rest", parts[maxParts:], `user tool_result mcp_tool:claude:unknown/unknown{} "one\ntwo\nthree\nfour\nfive\n"`)
	if parts = read(t, toolCall(many+`,{"type":"tool_use","tool_name":"x","input":{}}`)).Parts; len(parts) != 1 || parts[0].Tool.Name != "unreadable:unknown" {
		t.Error("a call after many blocks was not seen")
	}
	if _, err := ReadHistory([]byte(`[{"id":"1","created_at":"2026-12-20T10:00:00Z","content":[` + many + `,{}]}]`)); err != ErrTooLarge {
		t.Errorf("a long history gave %v", err)
	}
}

func TestReadHistory(t *testing.T) {
	list := func(name string) []HistoryMessage {
		t.Helper()
		messages, err := ReadHistory(fromDocs(t, name))
		if err != nil {
			t.Fatal(err)
		}
		return messages
	}
	chat := list("history-chat")
	if len(chat) != 2 || chat[0].ID != "msg_1" || chat[0].Role != "user" || chat[1].Role != "assistant" || chat[0].CreatedAt != "2026-12-20T09:15:30.123Z" || chat[1].CreatedAt != "2026-12-20T09:15:40.000Z" {
		t.Fatalf("got %+v", chat)
	}
	same(t, "first message", chat[0].Parts, `user text "Look up parcel 7."`, `user attachment file=hr/pay.csv ""`)
	same(t, "second message", chat[1].Parts, `assistant tool_use mcp_tool:claude:unknown/find_parcel{ "number": 7 } ""`,
		`user tool_result mcp_tool:claude:unknown/find_parcel{ "number": 7 } "on its way"`, `assistant text "It is on its way."`)
	for _, name := range []string{"history-local", "history-remote"} {
		session := list(name)
		if len(session) != 3 || session[0].CreatedAt != "2026-12-20T08:00:00.000Z" {
			t.Fatalf("got %+v", session)
		}
		same(t, name, session[1].Parts, `assistant tool_use mcp_tool:claude:unknown/Bash{"command": "rm -r build"} ""`, `assistant tool_use other:unreadable:Write{} ""`)
		same(t, name, session[2].Parts, `user tool_result mcp_tool:claude:unknown/Bash{"command": "rm -r build"} error=true "rm: build: no such folder\nexit code 1"`,
			`user tool_result other:unreadable:Write{} error=false "done"`)
	}
	for name, text := range map[string]string{
		"not a list": `{}`, "cut off": `[`, "more after it": `[] []`, "no ID": `[{"created_at":"2026-12-20T10:00:00Z"}]`, "no time": `[{"id":"1"}]`, "a wrong time": `[{"id":"1","created_at":"today"}]`,
		"a text": `["a"]`, "twice": `[{"id":"1","id":"2","created_at":"2026-12-20T10:00:00Z"}]`, "empty": ``,
	} {
		if _, err := ReadHistory([]byte(text)); err == nil {
			t.Errorf("%s was read", name)
		}
	}
	if messages, err := ReadHistory([]byte(`[]`)); err != nil || len(messages) != 0 {
		t.Errorf("an empty list gave %v, %v", messages, err)
	}
}

// long is a conversation of about this size, with one call and answer for each message.
func long(size int) []byte {
	var text strings.Builder
	text.WriteString(`{"type":"prompt","request_id":"r","messages":[`)
	line := strings.Repeat("The parcel was seen in the depot.\\n", 60)
	for i := 0; text.Len() < size; i++ {
		if i > 0 {
			text.WriteByte(',')
		}
		fmt.Fprintf(&text, `{"role":"user","content":[{"type":"text","text":"%s"}]},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_%d","tool_name":"Read","input":{"file_path":"/work/%d.txt","limit":100}}]},`+
			`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_%d","tool_name":"Read","is_error":false,"content":"%s"}]}`, line, i, i, i, line)
	}
	text.WriteString(`]}`)
	return []byte(text.String())
}

// A request may cost at most this many times its size, all copies together.
func TestMemory(t *testing.T) {
	const size = 8 << 20
	encoded := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("day,parcels\n", size/16)))
	for _, test := range []struct {
		name string
		body []byte
		most float64
	}{
		{"a long conversation", long(size), 2.5},
		{"one text", user(`{"type":"text","text":"` + strings.Repeat("a", size) + `"}`), 1.2},
		{"one text with signs", user(`{"type":"text","text":"` + strings.Repeat(`a\n`, size/3) + `"}`), 1.2},
		{"an unknown block", user(`{"type":"new","a":"` + strings.Repeat("a", size) + `"}`), 1.2},
		{"a large input", user(`{"type":"tool_use","tool_name":"x","input":{"a":"` + strings.Repeat("a", size) + `"}}`), 0.2},
		{"tiny blocks", user(strings.Repeat(`{},`, size/3) + `{}`), 60},
		{"a file", []byte(`{"type":"file","request_id":"r","file":{"file_name":"a.csv","content":{"type":"base64","data":"` + encoded + `"}}}`), 1},
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		frame := read(t, test.body)
		runtime.ReadMemStats(&after)
		used := float64(after.TotalAlloc-before.TotalAlloc) / float64(len(test.body))
		t.Logf("%s: %.2f times", test.name, used)
		if used > test.most {
			t.Errorf("%s used %.2f times its size", test.name, used)
		}
		runtime.KeepAlive(frame)
	}
}

func BenchmarkReadFrame(b *testing.B) {
	for _, megabytes := range []int{1, 10} {
		body := long(megabytes << 20)
		b.Run(fmt.Sprintf("%dMB", megabytes), func(b *testing.B) {
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := ReadFrame(body); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func checkParts(t *testing.T, parts []Part) {
	for _, part := range parts {
		if part.Role != "user" && part.Role != "assistant" || !utf8.ValidString(part.Text) || !utf8.ValidString(part.FileName) {
			t.Errorf("a part cannot be used: %s", part.Kind)
		}
		if (part.Tool != nil) != (part.Kind == "tool_use" || part.Kind == "tool_result") {
			t.Errorf("%s has the wrong tool", part.Kind)
		}
		if part.Tool == nil {
			continue
		}
		action := map[string]any{"tool": part.Tool}
		if _, err := json.Marshal(action); err != nil || contracts.CheckInput(part.Tool.Input) != nil || part.Tool.Name == "" || len(part.Tool.Name) > maxName ||
			part.Tool.MCPServer != nil && (*part.Tool.MCPServer == "" || len(*part.Tool.MCPServer) > maxName) {
			t.Errorf("the tool of %s fits no action", part.Kind)
		}
	}
}

func FuzzReadFrame(f *testing.F) {
	for _, name := range []string{"prompt", "tool-call", "file", "test"} {
		f.Add(fromDocs(f, name))
	}
	f.Add(user(`{"type":"poem","text":"a\ud800","deep":[{"b":"c"}]},{"type":"tool_use","tool_name":"x","input":{"a":1,"a":2}},"x",{}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		before := string(data)
		frame, err := ReadFrame(data)
		if string(data) != before {
			t.Fatal("the request was changed")
		}
		if err != nil {
			return
		}
		checkParts(t, frame.Parts)
		if frame.Kind == "tool_call" && len(frame.Parts) == 0 {
			t.Error("a request without a call looks like nothing")
		}
		again, err := ReadFrame(data)
		if err != nil || len(again.Parts) != len(frame.Parts) {
			t.Fatal("the second time was different")
		}
		for i := range again.Parts {
			if again.Parts[i].Hash != frame.Parts[i].Hash {
				t.Error("the second hash was different")
			}
		}
	})
}

func FuzzReadHistory(f *testing.F) {
	for _, name := range []string{"history-chat", "history-local", "history-remote"} {
		f.Add(fromDocs(f, name))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		messages, err := ReadHistory(jsontext.Value(data))
		if err != nil {
			return
		}
		for _, message := range messages {
			checkParts(t, message.Parts)
		}
	})
}
