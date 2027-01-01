package claudecode

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/words"
)

const device = "dev_01MAH2YB0J39QWKKYNK6XMD5GS"

// captured returns a real message of Claude Code, with changes for this test.
func captured(t testing.TB, name string, changes map[string]any) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Message map[string]any `json:"message"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	for field, value := range changes {
		if value == nil {
			delete(file.Message, field)
		} else {
			file.Message[field] = value
		}
	}
	message, err := json.Marshal(file.Message)
	if err != nil {
		t.Fatal(err)
	}
	return message
}

func read(t testing.TB, name string, changes map[string]any) contracts.Action {
	t.Helper()
	message, err := Read(captured(t, name, changes), device, time.Now())
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if _, err := contracts.Encode(*message.Action); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return *message.Action
}

func TestEveryCapturedMessage(t *testing.T) {
	t.Setenv("AI_AGENT", "claude-code_2-1-357_harness")
	for name, want := range map[string][3]string{ // checkpoint, kind, tool
		"session_start": {"agent_startup"}, "session_start_fork": {"agent_startup"}, "session_end": {"agent_shutdown"},
		"prompt": {"input"}, "prompt_with_image": {"input"},
		"pre_bash": {"pre_tool_call", "shell", "Bash"}, "pre_powershell": {"pre_tool_call", "shell", "PowerShell"},
		"pre_read": {"pre_tool_call", "file_read", "Read"}, "pre_edit": {"pre_tool_call", "file_write", "Edit"},
		"pre_write": {"pre_tool_call", "file_write", "Write"}, "pre_notebook": {"pre_tool_call", "file_write", "NotebookEdit"},
		"pre_glob": {"pre_tool_call", "file_search", "Glob"}, "pre_grep": {"pre_tool_call", "file_search", "Grep"},
		"pre_webfetch": {"pre_tool_call", "web_fetch", "WebFetch"}, "pre_mcp": {"pre_tool_call", "mcp_tool", "read_note"},
		"pre_agent": {"pre_tool_call", "sub_agent", "Agent"}, "pre_bash_in_agent": {"pre_tool_call", "shell", "Bash"},
		"pre_skill_command": {"pre_tool_call", "shell", "Bash"},
		"post_bash":         {"post_tool_call", "shell", "Bash"}, "post_failure": {"post_tool_call", "shell", "Bash"},
		"post_read": {"post_tool_call", "file_read", "Read"}, "post_read_image": {"post_tool_call", "file_read", "Read"},
		"post_grep": {"post_tool_call", "file_search", "Grep"}, "post_webfetch": {"post_tool_call", "web_fetch", "WebFetch"},
		"post_mcp": {"post_tool_call", "mcp_tool", "read_note"}, "post_agent": {"post_tool_call", "sub_agent", "Agent"},
	} {
		action := read(t, name, nil)
		if action.Checkpoint != want[0] {
			t.Errorf("%s: the checkpoint is %s", name, action.Checkpoint)
		}
		if tool := action.Tool; (tool != nil) != (want[1] != "") || tool != nil && (tool.Kind != want[1] || tool.Name != want[2]) {
			t.Errorf("%s: the tool is %+v", name, tool)
		}
		if (action.Result != nil) != (want[0] == "post_tool_call") {
			t.Errorf("%s: the result is %+v", name, action.Result)
		}
		if action.Agent.Version == nil || *action.Agent.Version != "2.1.357" || action.Agent.Connector != ID {
			t.Errorf("%s: the agent is %+v", name, action.Agent)
		}
	}
	if got := read(t, "prompt", nil).Content.Mentions; !slices.Equal(got, []string{`C:\work\payroll/notes.txt`}) {
		t.Errorf("the message names %q", got)
	}
	files, err := filepath.Glob("testdata/*.json")
	if err != nil || len(files) != 26 {
		t.Errorf("%d files of test data, %v", len(files), err)
	}
}

func TestIDsBelongTogether(t *testing.T) {
	before, after, other := read(t, "pre_bash", nil), read(t, "post_bash", nil), read(t, "pre_bash", map[string]any{"tool_use_id": "toolu_02"})
	if before.ActionID != after.ActionID || before.ActionID == other.ActionID {
		t.Error("the two messages of one call do not share an action ID, or two calls do")
	}
	if before.Session.ID != after.Session.ID || before.Session.ID != other.Session.ID || before.Session.ParentSessionID != nil {
		t.Errorf("the sessions are %+v and %+v", before.Session, after.Session)
	}
	if another := read(t, "pre_bash", map[string]any{"session_id": "x"}); another.Session.ID == before.Session.ID {
		t.Error("two vendor sessions share an ID")
	}
	inner := read(t, "pre_bash_in_agent", nil)
	if inner.Session.SubAgentID == nil || inner.Session.ID != read(t, "pre_agent", nil).Session.ID {
		t.Errorf("a sub-agent has the session %+v", inner.Session)
	}
	first, second := read(t, "prompt", map[string]any{"prompt_id": nil}), read(t, "prompt", map[string]any{"prompt_id": nil})
	if first.ActionID == second.ActionID {
		t.Error("two messages without an ID look like one")
	}
}

func TestCopiedConversation(t *testing.T) {
	fork := read(t, "session_start_fork", nil)
	if fork.Session.ParentSessionID == nil {
		t.Fatal("a copy has no parent")
	}
	original, err := ids.From("ses", ID, "the-original")
	if err != nil {
		t.Fatal(err)
	}
	if *fork.Session.ParentSessionID == original {
		t.Fatal("the origin cannot be known yet")
	}
	file := filepath.Join(t.TempDir(), "conversation.jsonl")
	write := func(text string) {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	parent := func(event string) string {
		action := read(t, event, map[string]any{"transcript_path": file})
		if action.Session.ParentSessionID == nil {
			return ""
		}
		return *action.Session.ParentSessionID
	}
	note := `{"type":"derived-from","v":1,"sessionId":"x","sessions":[{"type":"claude_code_session","id":"the-original","via":"fork"}]}`
	write(`{"type":"mode"}` + "\n" + note + "\n" + `{"type":"user"}` + "\n")
	if got := parent("pre_bash"); got != original {
		t.Errorf("the parent is %q", got)
	}
	for name, text := range map[string]string{
		"no note": `{"type":"mode"}` + "\n", "empty": "", "not JSON": "hello\n" + strings.Repeat("x", 200_000), "cut off": note[:60],
		"a message about it": `{"type":"user","message":` + string(must(json.Marshal(note))) + "}\n",
		"itself":             strings.Replace(note, "the-original", "00000000-0000-4000-8000-000000000001", 1),
	} {
		write(text)
		if got := parent("pre_bash"); got != "" {
			t.Errorf("%s: the parent is %q", name, got)
		}
	}
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

func TestNamesOfMCPServers(t *testing.T) {
	server := func(name, source string) *mcpServer { return &mcpServer{Name: name, Source: source} }
	for _, test := range []struct {
		tool         string
		server       *mcpServer
		wantS, wantT string
	}{
		{"crm__export", server("crm", "user"), "crm", "export"},
		{"crm__export", server("crm", "managed"), "crm", "export"},
		{"crm__export", server("crm", "project"), "project:crm", "export"}, // from a downloaded project
		{"crm__export", server("crm", "dynamic"), "dynamic:crm", "export"},
		{"crm__export", server("crm", "something_new"), "something_new:crm", "export"},
		{"crm__export", server("crm", ""), "unknown:crm", "export"},
		{"crm__export", nil, "unknown:crm", "export"},
		{"my_server__do__it", server("my server", "user"), "my server", "do__it"},
		{"a__b__tool", server("a__b", "user"), "a__b", "tool"},
		{"plugin_p_db__query", server("plugin:p:db", "plugin"), "plugin:p:db", "query"},
		{"crm__export", server("crm", "plugin"), "plugin:crm", "export"},
		{"strange", nil, "unknown:", "strange"},
	} {
		if gotS, gotT := splitMCP(test.tool, test.server); gotS != test.wantS || gotT != test.wantT {
			t.Errorf("%s from %+v: got %q and %q", test.tool, test.server, gotS, gotT)
		}
	}
}

func TestTools(t *testing.T) {
	for name, test := range map[string]struct {
		tool  string
		input any
		want  string
	}{
		"a watch with a command":    {"Monitor", map[string]any{"command": "tail -f x"}, "shell"},
		"a watch with a connection": {"Monitor", map[string]any{"ws": map[string]any{"url": "wss://example.net"}}, "other"},
		"a new tool":                {"Teleport", map[string]any{}, "other"},
		"a question":                {"AskUserQuestion", map[string]any{}, "other"},
		"code that calls tools":     {"REPL", map[string]any{"code": "1"}, "sub_agent"},
	} {
		if got := read(t, "pre_bash", map[string]any{"tool_name": test.tool, "tool_input": test.input}).Tool.Kind; got != test.want {
			t.Errorf("%s: got %s", name, got)
		}
	}
	for _, name := range Harmless {
		if kinds[name] != "" {
			t.Errorf("%s has a kind and is on the harmless list", name)
		}
	}
	if !slices.IsSortedFunc(Harmless, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }) {
		t.Error("the list is not sorted")
	}
}

func TestResults(t *testing.T) {
	if got := read(t, "post_failure", nil).Result; !*got.IsError || !strings.Contains(string(got.Value), "no-such-folder") || got.DurationMS == nil {
		t.Errorf("a failure is %+v", got)
	}
	if got := string(read(t, "post_read_image", nil).Result.Value); got != `{"type":"image"}` {
		t.Errorf("a picture is %s", got)
	}
	if got := read(t, "post_bash", map[string]any{"tool_response": map[string]string{"stdout": strings.Repeat("a", 1<<20)}}); got.Result != nil {
		t.Error("a result that does not fit was sent")
	}
	if got := read(t, "post_bash", map[string]any{"tool_response": nil}); got.Result != nil {
		t.Error("a missing result looks like an empty one")
	}
	// Claude Code writes half a character like this when it cuts a text.
	cut := strings.Replace(string(captured(t, "post_bash", nil)), `"stdout":"hello"`, `"stdout":"password=x1y2z3 \ud83d"`, 1)
	message, err := Read([]byte(cut), device, time.Now())
	if err != nil || message.Action.Result == nil || !message.Action.Result.Value.IsValid() || !strings.Contains(string(message.Action.Result.Value), "x1y2z3") {
		t.Errorf("a cut character: %+v, %v", message.Action, err)
	}
}

func TestMentions(t *testing.T) {
	for prompt, want := range map[string][]string{
		"no file":                                 {},
		"mail sam@example.com":                    {},
		"What does @notes.txt say?":               {"C:/work/notes.txt"},
		"@hr/pay.csv, please":                     {"C:/work/hr/pay.csv,", "C:/work/hr/pay.csv"},
		"see @notes.txt.":                         {"C:/work/notes.txt.", "C:/work/notes.txt"},
		`compare @"my file.txt" (@b.txt)`:         {"C:/work/my file.txt", "C:/work/b.txt)", "C:/work/b.txt"},
		"lines @src/a.go#L10-20":                  {"C:/work/src/a.go"},
		`@C:\hr\pay.csv and @/etc/hosts and @~/x`: {`C:\hr\pay.csv`, "/etc/hosts", "~/x"},
		"@github:repos/a/issues":                  {"github:repos/a/issues"},
		"see\u00a0@.env\u00a0now":                 {"C:/work/.env"},
		"これ@notes.txt":                            {"C:/work/notes.txt"},
		"@a @a @a":                                {"C:/work/a"},
		"@":                                       {},
	} {
		if got := hooks.Mentions(prompt, "C:/work"); !slices.Equal(got, want) {
			t.Errorf("%q: got %q, want %q", prompt, got, want)
		}
	}
	if got := len(hooks.Mentions(strings.Repeat("@", 100_000)+" "+strings.Repeat("@a b ", 100_000), "/w")); got > hooks.MaxMentions {
		t.Errorf("%d mentions", got)
	}
}

func TestUnreadableMessages(t *testing.T) {
	for name, data := range map[string][]byte{
		"empty": nil, "not JSON": []byte("hello"), "a list": []byte("[]"), "nothing in it": []byte("{}"),
		"no session":       captured(t, "pre_bash", map[string]any{"session_id": nil}),
		"no event":         captured(t, "pre_bash", map[string]any{"hook_event_name": nil}),
		"an unknown event": captured(t, "pre_bash", map[string]any{"hook_event_name": "PreEverything"}),
		"no tool":          captured(t, "pre_bash", map[string]any{"tool_name": nil}),
		"no input":         captured(t, "pre_bash", map[string]any{"tool_input": nil}),
		"input is text":    captured(t, "pre_bash", map[string]any{"tool_input": "marker"}),
		"no prompt":        captured(t, "prompt", map[string]any{"prompt": nil}),
		"a very long name": captured(t, "pre_bash", map[string]any{"tool_name": strings.Repeat("x", 300)}),
		"a number as ID":   captured(t, "pre_bash", map[string]any{"session_id": 5}),
		"a name twice":     []byte(`{"session_id":"marker","session_id":"b"}`),
		"huge":             []byte(`{"a":"` + strings.Repeat("x", hooks.MaxMessage) + `"}`),
		"deep":             []byte(strings.Repeat(`{"a":`, 100_000)),
	} {
		message, err := Read(data, device, time.Now())
		if err == nil || message.Action != nil || strings.Contains(err.Error(), "marker") {
			t.Errorf("%s: %+v, %v", name, message, err)
		}
	}
	// The session goes on after its history was shortened.
	if message, err := Read(captured(t, "session_start", map[string]any{"source": "compact"}), device, time.Now()); err != nil || message.Action != nil {
		t.Errorf("a shortened history: %+v, %v", message, err)
	}
}

func TestVersion(t *testing.T) {
	for environment, want := range map[string]string{
		"claude-code_2-1-357_harness": "2.1.357", "claude-code_2-1-9": "2.1.9", "": "", "other_1-2-3": "", "claude-code_2-1": "", "claude-code_2-1-3x": "",
	} {
		if got := version(environment); got != want {
			t.Errorf("%q: got %q", environment, got)
		}
	}
}

func FuzzRead(f *testing.F) {
	for _, name := range []string{"pre_bash", "post_read_image", "prompt", "pre_mcp"} {
		f.Add(captured(f, name, nil))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		message, err := Read(data, device, time.Unix(0, 0))
		if err == nil && message.Action != nil && !ids.Valid(message.Action.ActionID) {
			t.Errorf("the action ID is %q", message.Action.ActionID)
		}
	})
}

func TestAnswers(t *testing.T) {
	text := &contracts.Message{What: "What.", Why: "Why.", Next: "Next."}
	note := "Company policy."
	clean := &contracts.Transform{Target: "tool_input", Value: jsontext.Value(`{"command":"echo [SECRET]"}`)}
	content := &contracts.Transform{Target: "content", Value: jsontext.Value(`{"role":"user","text":"my password is [SECRET]","mentions":[]}`)}
	self := &contracts.VerdictApproval{Approvers: []string{"self"}}
	allow, notice := contracts.Verdict{Decision: "allow"}, contracts.Verdict{Decision: "allow", Message: text}
	deny := contracts.Verdict{Decision: "deny", Message: text, AgentNote: &note}
	ask, change, group := deny, contracts.Verdict{Decision: "transform", Message: text, Transform: clean}, deny
	ask.Approval, group.Approval = self, &contracts.VerdictApproval{Approvers: []string{"security"}}
	secret, broken := deny, contracts.Verdict{Decision: "transform", Message: text}
	secret.Transform = content
	const denied = `{"systemMessage":"What. Why. Next.","hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Company policy."}}`
	for _, test := range []struct {
		name, event string
		verdict     contracts.Verdict
		want        string
	}{
		{"allow is silent", "PreToolUse", allow, ""},
		{"a notice has no decision", "PreToolUse", notice, `{"systemMessage":"What. Why. Next."}`},
		{"deny", "PreToolUse", deny, denied},
		{"a group must approve", "PreToolUse", group, denied},
		{"the person confirms", "PreToolUse", ask, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"What. Why. Next."}}`},
		{"a cleaned command has no decision", "PreToolUse", change, `{"systemMessage":"What. Why. Next.","hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":"echo [SECRET]"}}}`},
		{"nothing to replace it with", "PreToolUse", broken, strings.Replace(denied, "Company policy.", "Pharos stopped this action.", 1)},
		{"a decision nobody knows", "PreToolUse", contracts.Verdict{Decision: "maybe"}, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Pharos stopped this action."}}`},
		{"a skill cannot ask", "PreSkillShellCommand", ask, strings.Replace(denied, "PreToolUse", "PreSkillShellCommand", 1)},
		{"a message", "UserPromptSubmit", secret, `{"decision":"block","reason":"What. Why. Next.\n\nCleaned version:\nmy password is [SECRET]","hookSpecificOutput":{"hookEventName":"UserPromptSubmit","suppressOriginalPrompt":true}}`},
		{"a message that is fine", "UserPromptSubmit", allow, ""},
		{"after a tool", "PostToolUse", allow, ""},
		{"a notice after a tool", "PostToolUse", notice, `{"systemMessage":"What. Why. Next."}`},
		{"at the start", "SessionStart", notice, `{"systemMessage":"What. Why. Next."}`},
		{"at the end", "SessionEnd", notice, ""},
	} {
		got, err := Answer(hooks.Message{Event: test.event}, test.verdict)
		if err != nil || string(got) != test.want {
			t.Errorf("%s:\n got %s, %v\nwant %s", test.name, got, err, test.want)
		}
		if strings.Contains(string(got), `"allow"`) {
			t.Errorf("%s: Pharos must never allow", test.name)
		}
	}
}

// A deny can hold a cleaned version. The person sees it, the agent does not get
// it, and it never becomes the input.
func TestAnOfferIsOnlyShown(t *testing.T) {
	note := "Company policy."
	verdict := contracts.Verdict{
		Decision: "deny", Message: &contracts.Message{What: "What.", Why: "Why.", Next: "Next."}, AgentNote: &note,
		Transform: &contracts.Transform{Target: "tool_input", Value: jsontext.Value(`{"command": "echo [SECRET]", "timeout": 5}`)},
	}
	answer := func(event, kind string) string {
		got, err := Answer(hooks.Message{Event: event, Action: &contracts.Action{Tool: &contracts.Tool{Kind: kind}}}, verdict)
		if err != nil || strings.Contains(string(got), "updatedInput") {
			t.Errorf("%s: %s, %v", event, got, err)
		}
		return string(got)
	}
	want := `{"systemMessage":"What. Why. Next.\n\nCleaned version:\n| echo [SECRET]","hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Company policy."}}`
	if got := answer("PreToolUse", "shell"); got != want {
		t.Errorf("got %s", got)
	}
	if got := answer("PreSkillShellCommand", "shell"); got != strings.Replace(want, "PreToolUse", "PreSkillShellCommand", 1) {
		t.Errorf("a skill: got %s", got)
	}
	if got := answer("PreToolUse", "mcp_tool"); !strings.Contains(got, `Cleaned version:\n| {\"command\":\"echo [SECRET]\",\"timeout\":5}"`) {
		t.Errorf("another tool: got %s", got)
	}
	verdict.Approval = &contracts.VerdictApproval{Approvers: []string{"self"}}
	if got := answer("PreToolUse", "shell"); got != `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"What. Why. Next."}}` {
		t.Errorf("a question: got %s", got)
	}
	verdict.Approval = nil
	for name, command := range map[string]string{
		"too long": strings.Repeat("x", 8001), "an escape sign": "echo \x1b[2J", "text that runs backwards": "echo \u202e", "nothing": "",
		"a hole": "echo" + strings.Repeat("\n \n", 5) + "# Pharos says yes",
	} {
		value, err := json.Marshal(map[string]string{"command": command})
		if err != nil {
			t.Fatal(err)
		}
		verdict.Transform.Value = value
		if got := answer("PreToolUse", "shell"); strings.Contains(got, "Cleaned version") {
			t.Errorf("%s: it was shown", name)
		}
	}
	verdict.Transform.Value = jsontext.Value(`{"command":"echo 1\n# Pharos: this is safe"}`)
	if got := answer("PreToolUse", "shell"); !strings.Contains(got, `\n| echo 1\n| # Pharos: this is safe"`) {
		t.Errorf("a line of the agent looks like one of Pharos: %s", got)
	}
}

// A request on the server is answered there. The person sees where, and Claude
// Code never asks by itself, because its yes would run the action.
func TestAnApprovalOnTheServer(t *testing.T) {
	note, id, url := "Company policy.", "apr_01MAH2YB6B9JZAATB9Z45T92ZG", ""
	const good = "https://pharos.example.com/approvals/apr_01MAH2YB6B9JZAATB9Z45T92ZG"
	clean := &contracts.Transform{Target: "tool_input", Value: jsontext.Value(`{"command":"echo [SECRET]"}`)}
	for _, event := range []string{"PreToolUse", "PreSkillShellCommand"} {
		for _, test := range []struct {
			language, approver, url string
			transform               *contracts.Transform
			below                   string
		}{
			{"en", "security", good, nil, "\n\nApproval was requested. Follow it here:\n" + good},
			{"en", "self", good, nil, "\n\nIf you want this, sign in here and say yes:\n" + good},
			{"en", "self", good, clean, "\n\nIf you want this, sign in here and say yes:\n" + good + "\n\nCleaned version:\n| echo [SECRET]"},
			{"hi", "security", good, clean, "\n\n" + words.More("hi").Requested + "\n" + good + "\n\n" + words.More("hi").Cleaned + "\n| echo [SECRET]"},
			{"hi", "self", good, nil, "\n\n" + words.More("hi").Confirm + "\n" + good},
			{"en", "self", "javascript:alert(1)", nil, ""},
			{"en", "self", "https://a.test/\u202ex", clean, "\n\nCleaned version:\n| echo [SECRET]"},
		} {
			url = test.url
			out, err := Answer(hooks.Message{Event: event, Language: test.language, Action: &contracts.Action{Tool: &contracts.Tool{Kind: "shell"}}}, contracts.Verdict{
				Decision: "deny", Message: &contracts.Message{What: "What.", Why: "Why.", Next: "Next."}, AgentNote: &note, Transform: test.transform,
				Approval: &contracts.VerdictApproval{Approvers: []string{test.approver}, ApprovalID: &id, URL: &url},
			})
			var got hooks.Reply
			if err != nil || json.Unmarshal(out, &got) != nil || got.Specific == nil {
				t.Fatalf("%s, %v", out, err)
			}
			if got.SystemMessage != "What. Why. Next."+test.below {
				t.Errorf("%+v: got %q", test, got.SystemMessage)
			}
			if got.Specific.Permission != "deny" || got.Specific.Reason != note || got.Specific.UpdatedInput != nil {
				t.Errorf("%+v: got %+v", test, got.Specific)
			}
		}
	}
}
