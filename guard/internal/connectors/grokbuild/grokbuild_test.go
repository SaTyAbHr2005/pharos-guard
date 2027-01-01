package grokbuild

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

const (
	device  = "dev_01MAH2YB0J39QWKKYNK6XMD5GS"
	mainID  = "00000000-0000-4000-8000-000000000001"
	agentID = "00000000-0000-4000-8000-000000000002"
	deepID  = "00000000-0000-4000-8000-000000000003"
)

// No test may touch the real folders of Pharos and of Grok Build.
func TestMain(m *testing.M) {
	folder, err := os.MkdirTemp("", "pharos-test")
	if err == nil {
		err = os.Setenv("GROK_HOME", filepath.Join(folder, "grok"))
	}
	if err != nil {
		panic(err)
	}
	ownFolder = func() (string, error) { return filepath.Join(folder, ".pharos"), nil }
	code := m.Run()
	_ = os.RemoveAll(folder)
	os.Exit(code)
}

func pharosIn(t *testing.T, folder string) {
	t.Helper()
	before := ownFolder
	ownFolder = func() (string, error) { return folder, nil }
	t.Cleanup(func() { ownFolder = before })
}

var now = time.Date(2027, 1, 1, 5, 30, 0, 0, time.UTC)

// captured returns a real message with some fields changed. nil takes one away.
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
		if file.Message[field] = value; value == nil {
			delete(file.Message, field)
		}
	}
	if data, err = json.Marshal(file.Message); err != nil {
		t.Fatal(err)
	}
	return data
}

func read(t *testing.T, name string, changes map[string]any) hooks.Message {
	t.Helper()
	message, err := Read(captured(t, name, changes), device, now)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if message.Action != nil {
		if _, err := contracts.Encode(*message.Action); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return message
}

func input(value map[string]any) map[string]any { return map[string]any{"tool_input": value} }

func TestReadEveryCapturedMessage(t *testing.T) {
	pharosIn(t, filepath.Join(t.TempDir(), ".pharos"))
	t.Setenv("GROK_HOME", t.TempDir())
	if err := os.WriteFile(filepath.Join(os.Getenv("GROK_HOME"), ".metadata_version"), []byte("1.0.122"), 0o600); err != nil {
		t.Fatal(err)
	}
	read(t, "agent_start", nil)
	want := map[string]struct{ checkpoint, kind, name string }{
		"session_start": {"agent_startup", "", ""}, "session_start_again": {"agent_startup", "", ""}, "session_end": {"agent_shutdown", "", ""},
		"prompt": {"input", "", ""}, "agent_start": {}, "prompt_in_agent": {}, "session_end_in_agent": {},
		"pre_shell": {"pre_tool_call", "shell", "PowerShell"}, "post_shell": {"post_tool_call", "shell", "PowerShell"},
		"post_shell_background": {"post_tool_call", "shell", "PowerShell"},
		"pre_shell_in_agent":    {"pre_tool_call", "shell", "PowerShell"}, "post_shell_in_agent": {"post_tool_call", "shell", "PowerShell"},
		"pre_monitor": {"pre_tool_call", "shell", "PowerShell"}, "post_monitor": {"post_tool_call", "shell", "PowerShell"},
		"pre_read": {"pre_tool_call", "file_read", readFile}, "post_read": {"post_tool_call", "file_read", readFile},
		"pre_grep": {"pre_tool_call", "file_search", "grep"}, "post_grep": {"post_tool_call", "file_search", "grep"},
		"pre_list": {"pre_tool_call", "file_search", listDir}, "post_list": {"post_tool_call", "file_search", listDir},
		"pre_write": {"pre_tool_call", "file_write", "write"}, "post_write": {"post_tool_call", "file_write", "write"},
		"pre_edit": {"pre_tool_call", "file_write", "search_replace"}, "post_edit": {"post_tool_call", "file_write", "search_replace"},
		"pre_mcp": {"pre_tool_call", "mcp_tool", "read-it"}, "post_mcp": {"post_tool_call", "mcp_tool", "read-it"},
		"post_mcp_failed": {"post_tool_call", "mcp_tool", "fails"},
		"pre_fetch":       {"pre_tool_call", "web_fetch", "web_fetch"}, "post_fetch_failed": {"post_tool_call", "web_fetch", "web_fetch"},
		"pre_agent": {"pre_tool_call", "sub_agent", spawn},
	}
	files, err := filepath.Glob("testdata/*.json")
	if err != nil || len(files) != len(want)+1 {
		t.Fatalf("%d files, %v", len(files), err)
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		if name == "pre_write_cut" {
			continue // TestWhatCannotBeRead
		}
		message, expect := read(t, name, nil), want[name]
		if (message.Action == nil) != (expect.checkpoint == "") {
			t.Fatalf("%s: %+v", name, message)
		}
		if message.Action == nil {
			continue
		}
		action := *message.Action
		if action.Checkpoint != expect.checkpoint || *action.Agent.Version != "1.0.122" || action.Agent.Connector != ID || action.OccurredAt != "2027-01-01T05:16:44.063Z" {
			t.Errorf("%s: %+v", name, action)
		}
		if expect.kind != "" && (action.Tool == nil || action.Tool.Kind != expect.kind || action.Tool.Name != expect.name || *action.Tool.Cwd != `C:\work\payroll`) {
			t.Errorf("%s: %+v", name, action.Tool)
		}
	}
	for name, want := range map[string]string{"pre_read": `"file_path":"notes.txt"`, "pre_list": `"path":"."`, "pre_mcp": `{"a":"b"}`, "pre_shell": `"command":"echo out-text"`} {
		if got := string(read(t, name, nil).Action.Tool.Input); !strings.Contains(got, want) {
			t.Errorf("%s: %s", name, got)
		}
	}
	if got := read(t, "pre_mcp", nil).Action.Tool; *got.MCPServer != "unknown:my-crm" {
		t.Errorf("%+v", got)
	}
}

func TestBothMessagesOfACallBelongTogether(t *testing.T) {
	before, after := read(t, "pre_shell", nil).Action, read(t, "post_shell", nil).Action
	if before.ActionID != after.ActionID || before.Session.ID != after.Session.ID || string(before.Tool.Input) != string(after.Tool.Input) {
		t.Errorf("%+v and %+v", before, after)
	}
	pinned := read(t, "post_shell", input(map[string]any{"command": hooks.Pinned("echo out-text"), "description": "d"})).Action
	if string(pinned.Tool.Input) != string(before.Tool.Input) {
		t.Errorf("the pinned command is %s", pinned.Tool.Input)
	}
}

func TestResults(t *testing.T) {
	is := func(failed bool) *bool { return &failed }
	response := func(value any) map[string]any { return map[string]any{"tool_response": value} }
	for name, c := range map[string]struct {
		file    string
		changes map[string]any
		failed  *bool
		part    string
	}{
		"a command":                 {"post_shell", nil, is(false), `"exit: 0\nout-text\n"`},
		"a command that failed":     {"post_shell", response(map[string]any{"type": "Bash", "exit_code": 3, "output_for_prompt": "x"}), is(true), `"x"`},
		"a command that still runs": {"post_shell_background", nil, nil, "moved to the background"},
		"bytes":                     {"post_grep", nil, is(false), "hello world"},
		"bytes of a command":        {"post_shell", response(map[string]any{"type": "Bash", "output": []int{104, 105}}), nil, `"output":"hi"`},
		"half a letter":             {"post_grep", response(map[string]any{"stdout": []int{104, 200}}), is(false), "h\uFFFD"},
		"other numbers":             {"post_grep", response(map[string]any{"stdout": []any{104, 1000}, "b": []any{1.5}, "c": []any{}}), is(false), `{"b":[1.5],"c":[],"stdout":[104,1000]}`},
		"a long result":             {"post_read", response("only text"), is(false), `"only text"`},
		"an MCP tool":               {"post_mcp", nil, is(false), "from the server"},
		"a failed MCP tool":         {"post_mcp_failed", nil, is(true), "Failed to call fails"},
		"a failed fetch":            {"post_fetch_failed", nil, is(true), "No such host"},
	} {
		got := read(t, c.file, c.changes).Action.Result
		if got == nil || (got.IsError == nil) != (c.failed == nil) || c.failed != nil && *got.IsError != *c.failed || !strings.Contains(string(got.Value), c.part) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := read(t, "post_read", response(nil)).Action.Result; got != nil {
		t.Errorf("%+v, but the edge should expect the worst", got)
	}
}

func TestSubAgents(t *testing.T) {
	pharosIn(t, filepath.Join(t.TempDir(), ".pharos"))
	first := read(t, "pre_shell", nil).Action
	deep := map[string]any{"session_id": deepID}
	refused := func(name string, changes map[string]any) {
		t.Helper()
		if message, err := Read(captured(t, "pre_shell_in_agent", changes), device, now); err == nil {
			t.Errorf("%s: nobody knows whose agent this is, but it may go on: %+v", name, message.Action.Session)
		}
	}
	belongs := func(name string, changes map[string]any, agent string) *contracts.Action {
		t.Helper()
		message, err := Read(captured(t, "pre_shell_in_agent", changes), device, now)
		if err != nil || message.Action.Session.ID != first.Session.ID || message.Action.Session.ParentSessionID != nil || *message.Action.Session.SubAgentID != agent {
			t.Fatalf("%s: %+v, %v, want the session %s", name, message.Action, err, first.Session.ID)
		}
		return message.Action
	}
	refused("a sub-agent that nobody saw", nil)
	read(t, "agent_start", nil)
	one := belongs("a sub-agent", nil, agentID)
	refused("a sub-agent of a sub-agent", deep)
	read(t, "agent_start", map[string]any{"session_id": agentID, "agent_id": deepID})
	two := belongs("a deep one that was seen", deep, deepID)
	if one.ActionID == two.ActionID {
		t.Error("the calls of two sub-agents have one ID")
	}
	after := read(t, "post_shell_in_agent", nil).Action
	if after.ActionID != one.ActionID {
		t.Error("both messages of a call have another ID")
	}
	// The first message counts.
	read(t, "agent_start", map[string]any{"session_id": deepID, "agent_id": agentID})
	belongs("after a trick", nil, agentID)
	for _, id := range []string{"../../x", "..", `a\b`, "x", mainID} {
		if message, err := Read(captured(t, "agent_start", map[string]any{"agent_id": id}), device, now); err == nil {
			t.Errorf("%q is remembered: %+v", id, message)
		}
	}
}

// The task of a sub-agent can name files, and it gets their content without a call.
func TestFilesInTheTaskOfASubAgent(t *testing.T) {
	for name, c := range map[string]struct {
		input map[string]any
		want  []string
	}{
		"nothing":        {map[string]any{"prompt": "go to sam@example.com"}, nil},
		"a file":         {map[string]any{"prompt": "read @hr/pay.csv now"}, []string{`C:\work\payroll/hr/pay.csv`}},
		"some lines":     {map[string]any{"prompt": "read @hr/pay.csv:10-20, please"}, []string{`C:\work\payroll/hr/pay.csv`}},
		"a hidden one":   {map[string]any{"prompt": "@!.env"}, []string{`C:\work\payroll/.env`}},
		"another folder": {map[string]any{"prompt": "@pay.csv", "cwd": "hr"}, []string{`C:\work\payroll/hr/pay.csv`}},
		"another drive":  {map[string]any{"prompt": "@pay.csv", "cwd": "D:/x"}, []string{`D:/x/pay.csv`}},
		"a full path":    {map[string]any{"prompt": `@C:\hr\pay.csv:3`}, []string{`C:\hr\pay.csv`}},
	} {
		tool := read(t, "pre_agent", input(c.input)).Action.Tool
		var got struct {
			Paths []string `json:"paths"`
		}
		if err := json.Unmarshal(tool.Input, &got); err != nil {
			t.Fatal(err)
		}
		if (tool.Kind == "file_search") != (c.want != nil) || c.want == nil && tool.Kind != "sub_agent" {
			t.Errorf("%s: %s", name, tool.Kind)
		}
		for _, path := range c.want {
			if !slices.Contains(got.Paths, path) {
				t.Errorf("%s: %q", name, got.Paths)
			}
		}
		if strings.Contains(name, "file") { // the field of Pharos does not reach Grok Build
			back, err := inputFor(*tool, &contracts.Transform{Target: "tool_input", Value: tool.Input})
			if err != nil || strings.Contains(string(back), `"paths"`) {
				t.Errorf("%s, %v", back, err)
			}
		}
	}
	if message, err := Read(captured(t, "pre_agent", input(map[string]any{"prompt": numbered(2000)})), device, now); err == nil {
		t.Errorf("more files than Pharos reads: %d", len(message.Action.Tool.Input))
	}
	for _, text := range []string{"look at @hr/pay.csv", "look at @!hr/pay.csv", "look at @hr/pay.csv:7"} {
		if got := read(t, "prompt", map[string]any{"prompt": text}).Action.Content.Mentions; !slices.Contains(got, `C:\work\payroll/hr/pay.csv`) {
			t.Errorf("%s: %q", text, got)
		}
	}
}

func numbered(count int) string {
	var text strings.Builder
	for i := range count {
		text.WriteString("@a" + strings.Repeat("b", i%50) + string(rune('a'+i%26)) + "/" + strings.Repeat("c", i/50) + " ")
	}
	return text.String()
}

func TestCopiedSession(t *testing.T) {
	folder := filepath.Join(t.TempDir(), mainID)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	parent := func(summary string, changes map[string]any) *string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, "summary.json"), []byte(summary), 0o600); err != nil {
			t.Fatal(err)
		}
		given := map[string]any{"transcript_path": filepath.Join(folder, "updates.jsonl")}
		for name, value := range changes {
			given[name] = value
		}
		return read(t, "session_start_again", given).Action.Session.ParentSessionID
	}
	original := *read(t, "session_start", map[string]any{"session_id": deepID}).Action
	if got := parent(`{"info":{"id":"`+mainID+`"},"parent_session_id":"`+deepID+`"}`, nil); got == nil || *got != original.Session.ID {
		t.Errorf("the copy belongs to %v", got)
	}
	if got := parent(`{"info":{"id":"`+mainID+`"}}`, nil); got != nil {
		t.Errorf("the same session again has the parent %s", *got)
	}
	for name, got := range map[string]*string{
		"no file":             parent("", map[string]any{"transcript_path": "C:/nowhere/updates.jsonl"}),
		"no path":             parent("", map[string]any{"transcript_path": nil}),
		"a broken file":       parent("{", nil),
		"of another session":  parent(`{"info":{"id":"x"}}`, nil),
		"a path of a network": parent("", map[string]any{"transcript_path": `\\server\x\updates.jsonl`}),
	} {
		if got == nil {
			t.Errorf("%s: nobody knows the origin, but the session counts as new", name)
		}
	}
}

func TestWhatCannotBeRead(t *testing.T) {
	for name, data := range map[string][]byte{
		"no JSON": []byte("x"), "nothing": nil, "a list": []byte("[]"), "no event": []byte(`{"session_id":"a","cwd":"C:/"}`),
		"a cut text":        captured(t, "pre_write_cut", nil),
		"maybe cut":         captured(t, "pre_write", map[string]any{"toolInputTruncated": nil}),
		"no session":        captured(t, "pre_shell", map[string]any{"session_id": nil}),
		"no name":           captured(t, "pre_shell", map[string]any{"tool_name": ""}),
		"no input":          captured(t, "pre_shell", map[string]any{"tool_input": nil}),
		"a text as input":   captured(t, "pre_shell", map[string]any{"tool_input": "echo x"}),
		"another folder":    captured(t, "pre_shell", input(map[string]any{"command": "x", "cwd": "D:/"})),
		"two files":         captured(t, "pre_read", input(map[string]any{"target_file": "a", "file_path": "b"})),
		"two folders":       captured(t, "pre_list", input(map[string]any{"target_directory": "a", "path": "b"})),
		"another MCP tool":  captured(t, "pre_mcp", input(map[string]any{"tool_name": "my-crm__other", "tool_input": map[string]any{}})),
		"no MCP input":      captured(t, "pre_mcp", input(map[string]any{"tool_name": "my-crm__read-it"})),
		"an MCP input file": captured(t, "pre_mcp", input(map[string]any{"tool_name": "my-crm__read-it", "tool_input_file": "a.json"})),
		"two names":         []byte(`{"hook_event_name":"PreToolUse","session_id":"a","toolInputTruncated":false,"tool_name":"write","tool_input":{"file_path":"a","file_path":"b"}}`),
	} {
		if message, err := Read(data, device, now); err == nil {
			t.Errorf("%s: %+v", name, message)
		}
	}
	// What has already run is never left out, also when its input was cut.
	if got := read(t, "post_write", map[string]any{"toolInputTruncated": true}); got.Action == nil {
		t.Error("nobody hears that it ran")
	}
	for _, at := range []any{nil, "yesterday", "2020-01-01T00:00:00Z"} {
		if got := read(t, "pre_shell", map[string]any{"timestamp": at}).Action.OccurredAt; got != "2027-01-01T05:30:00.000Z" {
			t.Errorf("%v: %s", at, got)
		}
	}
}

func TestSent(t *testing.T) {
	own := captured(t, "pre_shell", nil)
	if Sent(own) {
		t.Error("without the variable")
	}
	t.Setenv("GROK_HOOK_EVENT", "pre_tool_use")
	if !Sent(own) {
		t.Error("the own message")
	}
	for _, other := range []string{"", "{", `{"hook_event_name":"PreToolUse","session_id":"a","tool_input":{"hookEventName":"x","workspaceRoot":"y"}}`} {
		if Sent([]byte(other)) {
			t.Errorf("%s", other)
		}
	}
}

func TestAnswers(t *testing.T) {
	note, url, id := "It is not allowed.", "https://pharos.example.com/approvals/apr_01MAH2YB6B9JZAATB9Z45T92ZG", "apr_01MAH2YB6B9JZAATB9Z45T92ZG"
	said := &contracts.Message{What: "What.", Why: "Why.", Next: "Next."}
	allow, pinned := contracts.Verdict{Decision: "allow"}, `{\"command\":\"if($true){\\necho out-text\\n}\",\"description\":\"d\"}`
	pinned = strings.ReplaceAll(pinned, `\"`, `"`)
	pinned = strings.ReplaceAll(pinned, `\\n`, `\n`)
	change := func(value string) *contracts.Transform {
		return &contracts.Transform{Target: "tool_input", Value: []byte(value)}
	}
	self := &contracts.VerdictApproval{Approvers: []string{"self"}}
	deny := func(reason, system string) string {
		if system != "" {
			system = `"systemMessage":"` + system + `",`
		}
		return `{` + system + `"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"` + reason + `"}}`
	}
	instead := func(input string) string {
		return `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":` + input + `}}`
	}
	for name, c := range map[string]struct {
		file    string
		verdict contracts.Verdict
		want    string
	}{
		"allow a file":             {"pre_read", allow, ""},
		"allow a command":          {"pre_shell", allow, instead(pinned)},
		"a changed command":        {"pre_shell", contracts.Verdict{Decision: "transform", Transform: change(`{"command":"echo out-text","description":"d"}`)}, instead(pinned)},
		"a changed file":           {"pre_read", contracts.Verdict{Decision: "transform", Transform: change(`{"file_path":"b"}`)}, instead(`{"target_file":"b"}`)},
		"a changed folder":         {"pre_list", contracts.Verdict{Decision: "transform", Transform: change(`{"path":"b"}`)}, instead(`{"target_directory":"b"}`)},
		"a changed MCP call":       {"pre_mcp", contracts.Verdict{Decision: "transform", Transform: change(`{"a":"c"}`)}, instead(`{"tool_input":{"a":"c"},"tool_name":"my-crm__read-it"}`)},
		"deny":                     {"pre_shell", contracts.Verdict{Decision: "deny", AgentNote: &note, Message: said}, deny("It is not allowed. What. Why. Next.", "What. Why. Next.")},
		"deny without a word":      {"pre_shell", contracts.Verdict{Decision: "deny"}, deny("Pharos stopped this action.", "")},
		"a decision nobody knows":  {"pre_shell", contracts.Verdict{Decision: "new"}, deny("Pharos stopped this action.", "")},
		"a change without a value": {"pre_shell", contracts.Verdict{Decision: "transform"}, deny("Pharos stopped this action.", "")},
		"the person may confirm": {"pre_read", contracts.Verdict{Decision: "deny", Message: said, Approval: self},
			`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"What. Why. Next."}}`},
		"the person may confirm a command": {"pre_shell", contracts.Verdict{Decision: "deny", Message: said, Approval: self},
			`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"What. Why. Next.","updatedInput":` + pinned + `}}`},
		"another group decides":    {"pre_read", contracts.Verdict{Decision: "deny", Message: said, Approval: &contracts.VerdictApproval{Approvers: []string{"self", "security"}}}, deny("Pharos stopped this action. What. Why. Next.", "What. Why. Next.")},
		"a stopped message":        {"prompt", contracts.Verdict{Decision: "deny", Message: said}, `{"decision":"block","reason":"What. Why. Next."}`},
		"a message without a word": {"prompt", contracts.Verdict{Decision: "deny"}, `{"decision":"block","reason":"Pharos stopped this action."}`},
		"after a tool":             {"post_shell", allow, ""},
		"at the end":               {"session_end", contracts.Verdict{Decision: "allow", Message: said}, ""},
	} {
		got, err := Answer(read(t, c.file, nil), c.verdict)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %s, want %s, %v", name, got, c.want, err)
		}
	}
	// A request on the server is never answered here.
	waits := contracts.Verdict{Decision: "deny", Message: said, Approval: &contracts.VerdictApproval{Approvers: []string{"self"}, ApprovalID: &id, URL: &url}}
	if got, err := Answer(read(t, "pre_read", nil), waits); err != nil || !strings.Contains(string(got), url) || !strings.Contains(string(got), `"deny"`) {
		t.Errorf("%s, %v", got, err)
	}
	// Only the person sees a cleaned version.
	cleaned := contracts.Verdict{Decision: "deny", Message: said, Transform: change(`{"command":"echo [SECRET]"}`)}
	cleaned.Transform.Target = "tool_input"
	if got, err := Answer(read(t, "pre_shell", nil), contracts.Verdict{Decision: "deny", Message: said}); err != nil || strings.Contains(string(got), "SECRET") {
		t.Errorf("%s, %v", got, err)
	}
	got, err := Answer(read(t, "pre_shell", nil), cleaned)
	var reply hooks.Reply
	if err != nil || json.Unmarshal(got, &reply) != nil || strings.Contains(reply.Specific.Reason, "SECRET") || !strings.Contains(reply.SystemMessage, "[SECRET]") {
		t.Errorf("%s, %v", got, err)
	}
}

func TestInstallAndCheck(t *testing.T) {
	folder := t.TempDir()
	t.Setenv("GROK_HOME", folder)
	program := filepath.Join(t.TempDir(), "pharos-edge.exe")
	path, err := UserSettings()
	if err == nil {
		err = os.WriteFile(program, []byte("x"), 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	if scope, _ := Check(""); scope != "" {
		t.Error("it counts as installed")
	}
	record, err := Layout.Install(path, program)
	if err != nil || !record.Created {
		t.Fatalf("%+v, %v", record, err)
	}
	text, err := os.ReadFile(path)
	if err != nil || strings.Count(string(text), `"onFailure": "block"`) != 2 || strings.Count(string(text), `"args"`) != len(Layout.Events) {
		t.Errorf("%s, %v", text, err)
	}
	for oldest, strict := range map[string]string{"": "unknown", "1.0.122": "yes", "1.0.9": "no"} {
		scope, abilities := Check(oldest)
		if scope != "user" || abilities.StrictOnFailure != strict || abilities.Level() != "partly_protected" {
			t.Errorf("%q: %s, %+v", oldest, scope, abilities)
		}
	}
	off := filepath.Join(folder, "disabled-hooks")
	if err := os.WriteFile(off, []byte("global/pharos:pre_tool_use[0].hooks[0]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if scope, _ := Check(""); scope != "" {
		t.Error("hooks that the person switched off count")
	}
	if err := os.Remove(off); err != nil {
		t.Fatal(err)
	}
	if err := Layout.Uninstall(path, &record); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the file is still there: %v", err)
	}
}

func TestSettings(t *testing.T) {
	for text, want := range map[string]bool{
		`rm ~/.grok/hooks/pharos.json`: true, `echo x >> ~/.grok/disabled-hooks`: true, `set GROK_HOME=C:\x`: true, `GROK_CLAUDE_HOOKS_ENABLED=0 grok -p hi`: true,
		`gr"o"k --trust -p hi`: true, `grok plugin install x`: true, `sed -i s/a/b/ .grok\config.toml`: true, `{"allow_managed_hooks_only": true}`: true,
		`grok --agents '{}' -p hi`: true, `sudo rm -r /etc/grok`: true,
		`grok -p "fix the test"`: false, `cat notes.md`: false, `cat .grok/README.md`: false, `git log`: false, `grep -r grok .`: false,
	} {
		if SwitchesOff(text) != want {
			t.Errorf("%s: %v", text, !want)
		}
	}
	for place, want := range map[string]bool{
		"c:/home/sam/.grok": true, "c:/home/sam/.grok/hooks": true, "c:/home/sam/.grok/sessions/x/" + mainID: true, "c:/home/sam/.grok/sessions/x/" + mainID + "/plan.md": false,
		"/etc/grok": true, "c:/work/grok": false, "c:/work/.grok/rules": false,
	} {
		if ChangesHooks(place, "") != want {
			t.Errorf("%s: %v", place, !want)
		}
	}
	agent := "c:/work/.grok/agents/a.md"
	if !ChangesHooks(agent, "---\nhooks:\n  PreToolUse:") || ChangesHooks(agent, "---\nname: a\n---\nHelp.") {
		t.Error("only an agent with hooks matters")
	}
	if !HidesSettings("rm -r ~/.gr*") || HidesSettings("rm *.json") {
		t.Error("a pattern for the folder")
	}
}

func FuzzRead(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.json")
	for _, file := range files {
		f.Add(captured(f, strings.TrimSuffix(filepath.Base(file), ".json"), nil))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		message, err := Read(data, device, now)
		if err != nil || message.Action == nil {
			return
		}
		if (message.Event == preTool) != (message.Action.Checkpoint == "pre_tool_call") {
			t.Errorf("%s at %s", message.Event, message.Action.Checkpoint)
		}
		if answer, err := Answer(message, contracts.Verdict{Decision: "deny"}); message.Event == preTool && (err != nil || !strings.Contains(string(answer), `"deny"`)) {
			t.Errorf("%s, %v", answer, err)
		}
		if answer, err := Answer(message, contracts.Verdict{Decision: "allow"}); err == nil && strings.Contains(string(answer), "permissionDecision") {
			t.Errorf("Pharos grants: %s", answer)
		}
	})
}
