package cursor

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

const (
	device  = "dev_01MAH2YB0J39QWKKYNK6XMD5GS"
	agentID = "00000000-0000-4000-8000-000000000002"
	deepID  = "00000000-0000-4000-8000-000000000003"
)

// No test may touch the real folder of Pharos.
func TestMain(m *testing.M) {
	folder, err := os.MkdirTemp("", "pharos-test")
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

// recorded returns a message with some fields changed. nil takes one away. They
// were recorded from a program that imitates Cursor, and not from Cursor.
func recorded(t testing.TB, name string, changes map[string]any) []byte {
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
	message, err := Read(recorded(t, name, changes), device, now)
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

// before is a tool call before it runs.
func before(tool string, input any) map[string]any {
	return map[string]any{"tool_name": tool, "tool_input": input}
}

func TestReadEveryRecordedMessage(t *testing.T) {
	pharosIn(t, filepath.Join(t.TempDir(), ".pharos"))
	read(t, "agent_start", nil)
	want := map[string]struct{ checkpoint, kind, name string }{
		"session_start": {"agent_startup", "", ""}, "session_end": {"agent_shutdown", "", ""}, "prompt": {"input", "", ""}, "agent_start": {},
		"pre_shell": {"pre_tool_call", "shell", "PowerShell"}, "post_shell": {"post_tool_call", "shell", "PowerShell"},
		"pre_shell_in_agent": {"pre_tool_call", "shell", "PowerShell"}, "post_shell_in_agent": {"post_tool_call", "shell", "PowerShell"},
		"post_read": {"post_tool_call", "file_read", "Read"}, "post_write": {"post_tool_call", "file_write", "Write"},
		"post_grep": {"post_tool_call", "file_search", "Grep"}, "post_mcp": {"post_tool_call", "mcp_tool", "read-it"},
	}
	files, err := filepath.Glob("testdata/*.json")
	if err != nil || len(files) != len(want) {
		t.Fatalf("%d files, %v", len(files), err)
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		message, expect := read(t, name, nil), want[name]
		if (message.Action == nil) != (expect.checkpoint == "") {
			t.Fatalf("%s: %+v", name, message)
		}
		if message.Action == nil {
			continue
		}
		action := *message.Action
		if action.Checkpoint != expect.checkpoint || action.Agent.Connector != ID || *action.Agent.Version != "1.0.0" {
			t.Errorf("%s: %+v", name, action)
		}
		if expect.kind != "" && (action.Tool.Kind != expect.kind || action.Tool.Name != expect.name || *action.Tool.Cwd != `C:\work\payroll`) {
			t.Errorf("%s: %+v", name, action.Tool)
		}
		if expect.checkpoint == "post_tool_call" && action.Result == nil {
			t.Errorf("%s: there is no result", name)
		}
	}
	if got := string(read(t, "post_grep", nil).Action.Result.Value); !strings.Contains(got, "hello") {
		t.Errorf("the bytes are no text: %s", got)
	}
	// The names of Claude Code for the events mean the same.
	if got := read(t, "pre_shell", map[string]any{"hook_event_name": "PreToolUse"}); got.Event != preTool {
		t.Errorf("%+v", got)
	}
}

func TestTools(t *testing.T) {
	for name, c := range map[string]struct {
		tool  string
		input any
		kind  string
		parts []string
		cwd   string
	}{
		"a command":                   {"Shell", map[string]any{"command": "npm install", "working_directory": "D:\\x"}, "shell", []string{`"command":"npm install"`}, `D:\x`},
		"a folder below":              {"Shell", map[string]any{"command": "x", "cwd": "hr"}, "shell", nil, `C:\work\payroll/hr`},
		"a pinned command":            {"Shell", map[string]any{"command": hooks.Pinned("x")}, "shell", []string{`"command":"x"`}, `C:\work\payroll`},
		"a file":                      {"Read", map[string]any{"file_path": "a"}, "file_read", []string{`"file_path":"a"`}, `C:\work\payroll`},
		"a search":                    {"Grep", map[string]any{"pattern": "x", "file_path": "hr"}, "file_search", []string{`"path":"hr"`}, `C:\work\payroll`},
		"deleting":                    {"Delete", map[string]any{"file_path": "a"}, "file_write", []string{`"file_path":"a"`}, `C:\work\payroll`},
		"a sub-agent":                 {"Task", map[string]any{"description": "look", "prompt": "go"}, "sub_agent", nil, `C:\work\payroll`},
		"a sub-agent that gets files": {"Task", map[string]any{"prompt": "see @hr/pay.csv"}, "file_search", []string{`"paths":["C:\\work\\payroll/hr/pay.csv"]`}, `C:\work\payroll`},
		"an MCP tool":                 {"MCP:read-it", map[string]any{"a": "b"}, "mcp_tool", []string{`{"a":"b"}`}, `C:\work\payroll`},
		"an MCP tool with a text":     {"MCP:read-it", `{"a":"b"}`, "mcp_tool", []string{`{"a":"b"}`}, `C:\work\payroll`},
		"something new":               {"Teleport", map[string]any{}, "other", nil, `C:\work\payroll`},
	} {
		tool := read(t, "pre_shell", before(c.tool, c.input)).Action.Tool
		if tool.Kind != c.kind || *tool.Cwd != c.cwd {
			t.Errorf("%s: %s in %s", name, tool.Kind, *tool.Cwd)
		}
		for _, part := range c.parts {
			if !strings.Contains(string(tool.Input), part) {
				t.Errorf("%s: %s", name, tool.Input)
			}
		}
		if c.kind == "mcp_tool" && *tool.MCPServer != "unknown:" {
			t.Errorf("%s: the server is %s", name, *tool.MCPServer)
		}
	}
	linux := before("Shell", map[string]any{"command": "ls"})
	linux["workspace_roots"], linux["cwd"] = []string{"/home/sam/x"}, "/home/sam/x"
	if got := read(t, "pre_shell", linux).Action.Tool.Name; (got == "Bash") == (runtime.GOOS == "windows") {
		t.Errorf("the shell is %s", got)
	}
	// Without an open folder, nothing in the message says that this is Windows.
	nowhere := before("Shell", map[string]any{"command": `echo hi \; rm x`, "working_directory": "/tmp"})
	nowhere["workspace_roots"], nowhere["cwd"] = []string{}, ""
	if got := read(t, "pre_shell", nowhere).Action.Tool.Name; (got == "PowerShell") != (runtime.GOOS == "windows") {
		t.Errorf("without a folder, the shell is %s", got)
	}
}

func TestMessagesOfThePerson(t *testing.T) {
	message := read(t, "prompt", map[string]any{
		"prompt": "compare @a.csv", "user_email": "sam@example.com",
		"attachments": []any{map[string]any{"type": "file", "file_path": `C:\work\payroll\hr\pay.csv`}, map[string]any{"type": "rule"}},
	})
	if got := message.Action.Content.Mentions; !slices.Equal(got, []string{`C:\work\payroll/a.csv`, `C:\work\payroll\hr\pay.csv`}) {
		t.Errorf("%q", got)
	}
	data, err := json.Marshal(message.Action)
	if err != nil || strings.Contains(string(data), "sam@example.com") {
		t.Errorf("the address of the person is kept: %s, %v", data, err)
	}
}

func TestSubAgents(t *testing.T) {
	pharosIn(t, filepath.Join(t.TempDir(), ".pharos"))
	first := read(t, "pre_shell", nil).Action
	read(t, "agent_start", nil)
	read(t, "agent_start", map[string]any{"subagent_id": deepID, "parent_conversation_id": agentID})
	one := read(t, "pre_shell_in_agent", nil).Action
	two := read(t, "pre_shell_in_agent", map[string]any{"conversation_id": deepID}).Action
	for name, action := range map[string]*contracts.Action{agentID: one, deepID: two} {
		if action.Session.ID != first.Session.ID || *action.Session.SubAgentID != name {
			t.Errorf("%s: %+v", name, action.Session)
		}
	}
	if one.ActionID == two.ActionID || read(t, "post_shell_in_agent", nil).Action.ActionID != one.ActionID {
		t.Error("the IDs of the calls are wrong")
	}
	for _, id := range []string{"../x", "", "00000000-0000-4000-8000-000000000001"} {
		if _, err := Read(recorded(t, "agent_start", map[string]any{"subagent_id": id}), device, now); err == nil {
			t.Errorf("%q is remembered", id)
		}
	}
}

func TestResults(t *testing.T) {
	for name, c := range map[string]struct {
		changes map[string]any
		failed  string
		value   string
	}{
		"as on the page":  {map[string]any{"tool_output": `{"exitCode":0,"stdout":"All tests passed"}`}, "false", `{"exitCode":0,"stdout":"All tests passed"}`},
		"a failed one":    {map[string]any{"tool_output": `{"exitCode":1,"stdout":""}`}, "true", `{"exitCode":1,"stdout":""}`},
		"a text":          {map[string]any{"tool_output": "plain"}, "false", `"plain"`},
		"a failed tool":   {map[string]any{"hook_event_name": toolFailed, "tool_output": nil, "error_message": "timed out"}, "true", `"timed out"`},
		"nothing at all":  {map[string]any{"tool_output": nil}, "", ""},
		"without a code":  {map[string]any{"tool_output": `{"stdout":"x"}`}, "unknown", `{"stdout":"x"}`},
		"a broken answer": {map[string]any{"tool_output": `{"stdout":`}, "false", `"{\"stdout\":"`},
	} {
		got := read(t, "post_shell", c.changes).Action.Result
		state := ""
		if got != nil {
			if state = "unknown"; got.IsError != nil {
				state = map[bool]string{true: "true", false: "false"}[*got.IsError]
			}
		}
		if state != c.failed || got != nil && string(got.Value) != c.value {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestWhatCannotBeRead(t *testing.T) {
	many := strings.Repeat("@a ", 1) + numbered(1100)
	for name, data := range map[string][]byte{
		"no JSON": []byte("x"), "nothing": nil, "no event": []byte(`{"conversation_id":"a"}`),
		"no conversation":  recorded(t, "pre_shell", map[string]any{"conversation_id": nil}),
		"no name":          recorded(t, "pre_shell", map[string]any{"tool_name": nil}),
		"no input":         recorded(t, "pre_shell", map[string]any{"tool_input": nil}),
		"a text as input":  recorded(t, "pre_shell", map[string]any{"tool_input": "echo x"}),
		"two folders":      recorded(t, "pre_shell", before("Shell", map[string]any{"command": "x", "working_directory": "C:/a", "cwd": "C:/b"})),
		"two places":       recorded(t, "pre_shell", before("Grep", map[string]any{"path": "a", "file_path": "b"})),
		"no message":       recorded(t, "prompt", map[string]any{"prompt": nil}),
		"very many files":  recorded(t, "pre_shell", before("Task", map[string]any{"prompt": many})),
		"two event fields": []byte(`{"hook_event_name":"preToolUse","hook_event_name":"stop"}`),
	} {
		if message, err := Read(data, device, now); err == nil {
			t.Errorf("%s: %+v", name, message)
		}
	}
}

func numbered(count int) string {
	var text strings.Builder
	for i := range count {
		text.WriteString("@f" + strings.Repeat("b", i%40) + "/" + strings.Repeat("c", i/40) + " ")
	}
	return text.String()
}

func TestSent(t *testing.T) {
	if !Sent(recorded(t, "pre_shell", nil)) {
		t.Error("the own message")
	}
	for _, other := range []string{"", "{", `{"hook_event_name":"PreToolUse","session_id":"a","tool_input":{"cursor_version":"1","conversation_id":"x"}}`} {
		if Sent([]byte(other)) {
			t.Errorf("%s", other)
		}
	}
}

func TestAnswers(t *testing.T) {
	note := "It is not allowed."
	said := &contracts.Message{What: "What.", Why: "Why.", Next: "Next."}
	allow := contracts.Verdict{Decision: "allow"}
	change := func(value string) contracts.Verdict {
		return contracts.Verdict{Decision: "transform", Transform: &contracts.Transform{Target: "tool_input", Value: []byte(value)}}
	}
	pinned := `{"updated_input":{"command":"if($true){\necho x > a.txt\n}","cwd":""}}`
	stopped := `{"permission":"deny","agent_message":"Pharos stopped this action."}`
	file, search, task := before("Read", map[string]any{"file_path": "a"}), before("Grep", map[string]any{"pattern": "x"}), before("Task", map[string]any{"prompt": "@a"})
	for name, c := range map[string]struct {
		file    string
		changes map[string]any
		verdict contracts.Verdict
		want    string
	}{
		"allow a file":             {"pre_shell", file, allow, "{}"},
		"allow with a notice":      {"pre_shell", file, contracts.Verdict{Decision: "allow", Message: said}, `{"user_message":"What. Why. Next."}`},
		"allow a command":          {"pre_shell", nil, allow, pinned},
		"a changed command":        {"pre_shell", nil, change(`{"command":"echo x > a.txt","cwd":""}`), pinned},
		"a changed search":         {"pre_shell", search, change(`{"pattern":"y","path":"hr"}`), `{"updated_input":{"file_path":"hr","pattern":"y"}}`},
		"a changed task":           {"pre_shell", task, change(`{"prompt":"b","paths":["a"]}`), `{"updated_input":{"prompt":"b"}}`},
		"deny":                     {"pre_shell", nil, contracts.Verdict{Decision: "deny", AgentNote: &note, Message: said}, `{"permission":"deny","user_message":"What. Why. Next.","agent_message":"It is not allowed. What. Why. Next."}`},
		"deny without a word":      {"pre_shell", nil, contracts.Verdict{Decision: "deny"}, stopped},
		"a decision nobody knows":  {"pre_shell", nil, contracts.Verdict{Decision: "new"}, stopped},
		"a change without a value": {"pre_shell", nil, contracts.Verdict{Decision: "transform"}, stopped},
		"a message":                {"prompt", nil, allow, `{"continue":true}`},
		"a stopped message":        {"prompt", nil, contracts.Verdict{Decision: "deny", Message: said}, `{"continue":false,"user_message":"What. Why. Next."}`},
		"a message without a word": {"prompt", nil, contracts.Verdict{Decision: "deny"}, `{"continue":false,"user_message":"Pharos stopped this action."}`},
		"after a tool":             {"post_shell", nil, allow, "{}"},
		"at the end":               {"session_end", nil, allow, "{}"},
	} {
		got, err := Answer(read(t, c.file, c.changes), c.verdict)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %s, want %s, %v", name, got, c.want, err)
		}
	}
	cleaned := contracts.Verdict{Decision: "deny", Message: said, Transform: change(`{"command":"echo [SECRET]"}`).Transform}
	got, err := Answer(read(t, "pre_shell", nil), cleaned)
	var out reply
	if err != nil || json.Unmarshal(got, &out) != nil || strings.Contains(out.ForAgent, "SECRET") || !strings.Contains(out.ForPerson, "[SECRET]") {
		t.Errorf("%s, %v", got, err)
	}
	if !strings.Contains(string(Unread), `"continue":false,"permission":"deny"`) {
		t.Errorf("%s", Unread)
	}
}

// The file can hold hooks of the person. They stay as they are.
func TestInstallNextToOtherHooks(t *testing.T) {
	program := filepath.Join(t.TempDir(), "my tools", "pharos-edge.exe")
	for name, text := range map[string]string{
		"no file":     "",
		"other hooks": "{\n  \"version\": 1,\n  \"hooks\": {\n    \"preToolUse\": [\n      { \"command\": \"./mine.sh\", \"matcher\": \"Shell\" }\n    ],\n    \"stop\": [{\"command\": \"x\"}]\n  }\n}\n",
		"one line":    `{"version":1,"hooks":{}}`,
	} {
		path := filepath.Join(t.TempDir(), "hooks.json")
		if text != "" {
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		record, err := Layout.Install(path, program)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := Layout.Install(path, program); err != hooks.ErrInstalled {
			t.Errorf("%s, a second time: %v", name, err)
		}
		if found, all := Layout.Installed(path); !all || found != program {
			t.Errorf("%s: %q, %v", name, found, all)
		}
		now, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var file struct {
			Version int                         `json:"version"`
			Hooks   map[string][]map[string]any `json:"hooks"`
		}
		if err := json.Unmarshal(now, &file); err != nil || file.Version != 1 {
			t.Errorf("%s: %s, %v", name, now, err)
		}
		for event, list := range file.Hooks {
			for _, one := range list {
				if _, group := one["hooks"]; group {
					t.Errorf("%s: Cursor refuses a file with groups: %s", name, event)
				}
			}
		}
		if own := file.Hooks[preTool][len(file.Hooks[preTool])-1]; own["failClosed"] != true {
			t.Errorf("%s: a failing hook lets the tool run: %v", name, own)
		}
		weaker := strings.Replace(string(now), `"failClosed": true`, `"failClosed": false`, 1)
		weaker = strings.Replace(weaker, `"failClosed":true`, `"failClosed":false`, 1)
		if err := os.WriteFile(path, []byte(weaker), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, all := Layout.Installed(path); all {
			t.Errorf("%s: a weaker hook counts", name)
		}
		// Without the record, or when somebody changed the file, only the own hooks go.
		if err := Layout.Uninstall(path, &record); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		left, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(left), "pharos") || strings.Contains(text, "mine.sh") != strings.Contains(string(left), "mine.sh") {
			t.Errorf("%s: %s, %v", name, left, err)
		}
		if err := Layout.Uninstall(path, nil); err != hooks.ErrNotInstalled {
			t.Errorf("%s, a second time: %v", name, err)
		}
		if text == "" {
			continue
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if record, err = Layout.Install(path, program); err == nil {
			err = Layout.Uninstall(path, &record)
		}
		if back, readErr := os.ReadFile(path); err != nil || readErr != nil || string(back) != text {
			t.Errorf("%s: the file is not as before: %s, %v", name, back, err)
		}
	}
}

func TestSettings(t *testing.T) {
	for text, want := range map[string]bool{
		`rm ~/.cursor/hooks.json`: true, `echo {} > .cursor\hooks.json`: true, `del C:\ProgramData\Cursor\hooks.json`: true, `sudo rm -r /etc/cursor`: true,
		`cursor .`: false, `cat .cursor/rules/a.md`: false, `git log`: false, `grep hooks.json README.md`: false,
	} {
		if SwitchesOff(text) != want {
			t.Errorf("%s: %v", text, !want)
		}
	}
	for place, want := range map[string]bool{"c:/home/sam/.cursor": true, "c:/programdata/cursor": true, "c:/work/cursor": false, "c:/work/.cursor/rules": false} {
		if ChangesHooks(place, "") != want {
			t.Errorf("%s: %v", place, !want)
		}
	}
	if !HidesSettings("rm -r ~/.curs*") || HidesSettings("rm *.json") {
		t.Error("a pattern for the folder")
	}
}

func FuzzRead(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.json")
	for _, file := range files {
		f.Add(recorded(f, strings.TrimSuffix(filepath.Base(file), ".json"), nil))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		message, err := Read(data, device, now)
		if err != nil || message.Action == nil {
			return
		}
		if answer, err := Answer(message, contracts.Verdict{Decision: "deny"}); message.Event == preTool && (err != nil || !strings.Contains(string(answer), `"deny"`)) {
			t.Errorf("%s, %v", answer, err)
		}
		if answer, err := Answer(message, contracts.Verdict{Decision: "allow"}); err == nil && (len(answer) == 0 || strings.Contains(string(answer), `"permission"`)) {
			t.Errorf("no answer, or Pharos grants: %s", answer)
		}
	})
}
