package githubcopilot

import (
	"encoding/json/v2"
	"maps"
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
)

const deepID = "00000000-0000-4000-8000-000000000003"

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

var now = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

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

// withMain makes the folder that only a main session has.
func withMain(t *testing.T) {
	t.Helper()
	t.Setenv("COPILOT_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(os.Getenv("COPILOT_HOME"), "session-state", mainID), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestReadEveryCapturedMessage(t *testing.T) {
	withMain(t)
	t.Setenv("COPILOT_CLI_BINARY_VERSION", "1.0.129-1")
	want := map[string]struct{ event, checkpoint, kind, name string }{
		"session_start": {sessionStart, "agent_startup", "", ""}, "session_end": {sessionEnd, "agent_shutdown", "", ""},
		"prompt": {prompt, "input", "", ""}, "prompt_in_agent": {prompt, "", "", ""},
		"pre_shell": {preTool, "pre_tool_call", "shell", "powershell"}, "post_shell": {postTool, "post_tool_call", "shell", "powershell"},
		"post_shell_failed": {postTool, "post_tool_call", "shell", "powershell"}, "pre_shell_in_agent": {preTool, "pre_tool_call", "shell", "powershell"},
		"pre_shell_async": {preTool, "pre_tool_call", "shell", "powershell"}, "post_shell_async": {postTool, "post_tool_call", "shell", "powershell"},
		"post_read_shell": {postTool, "post_tool_call", "other", "read_powershell"},
		"pre_view":        {preTool, "pre_tool_call", "file_read", "view"}, "post_view": {postTool, "post_tool_call", "file_read", "view"},
		"pre_create": {preTool, "pre_tool_call", "file_write", "create"}, "pre_edit": {preTool, "pre_tool_call", "file_write", "edit"},
		"pre_patch": {preTool, "pre_tool_call", "file_write", "apply_patch"}, "pre_grep": {preTool, "pre_tool_call", "file_search", "grep"},
		"pre_glob": {preTool, "pre_tool_call", "file_search", "glob"}, "pre_task": {preTool, "pre_tool_call", "sub_agent", "task"},
		"pre_mcp": {preTool, "pre_tool_call", "mcp_tool", "my-crm-read-it"}, "post_mcp": {postTool, "post_tool_call", "mcp_tool", "my-crm-read-it"},
		"agent_start": {agentStart, "", "", ""}, "agent_start_in_agent": {agentStart, "", "", ""},
		"post_mcp_failed": {toolFailed, "post_tool_call", "mcp_tool", "my-crm-fails"},
	}
	files, err := filepath.Glob("testdata/*.json")
	if err != nil || len(files) != len(want) {
		t.Fatalf("%d files, %v", len(files), err)
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		message, expect := read(t, name, nil), want[name]
		if message.Event != expect.event || (message.Action == nil) != (expect.checkpoint == "") {
			t.Fatalf("%s: %+v", name, message)
		}
		if message.Action == nil {
			continue
		}
		action := *message.Action
		if action.Checkpoint != expect.checkpoint || *action.Agent.Version != "1.0.129" || action.Agent.Connector != ID {
			t.Errorf("%s: %+v", name, action)
		}
		if expect.kind != "" && (action.Tool == nil || action.Tool.Kind != expect.kind || action.Tool.Name != expect.name || *action.Tool.Cwd != `C:\work\payroll`) {
			t.Errorf("%s: %+v", name, action.Tool)
		}
	}
	if got := read(t, "prompt", nil).Action.Content; got.Text != "Hello agent" || got.Role != "user" {
		t.Errorf("%+v", got)
	}
	if got := read(t, "pre_mcp", nil).Action.Tool; *got.MCPServer != "unknown:" {
		t.Errorf("%+v", got)
	}
	if got := string(read(t, "pre_patch", nil).Action.Tool.Input); !strings.HasPrefix(got, `{"command":"*** Begin Patch\n`) {
		t.Error(got)
	}
}

func TestBothMessagesOfACallBelongTogether(t *testing.T) {
	before, after := read(t, "pre_shell", nil).Action, read(t, "post_shell", nil).Action
	if before.ActionID != after.ActionID || before.Session.ID != after.Session.ID {
		t.Errorf("%+v and %+v", before, after)
	}
}

func TestResults(t *testing.T) {
	is := func(failed bool) *bool { return &failed }
	text := func(text string) map[string]any {
		return map[string]any{"toolResult": map[string]any{"resultType": "success", "textResultForLlm": text}}
	}
	for name, c := range map[string]struct {
		file    string
		changes map[string]any
		failed  *bool
		value   string
	}{
		"a command that worked":     {"post_shell", nil, is(false), `"\n<shellId: 0 completed with exit code 0>"`},
		"a command that failed":     {"post_shell_failed", nil, is(true), `"\n<shellId: 1 completed with exit code 3>"`},
		"a command that still runs": {"post_shell_async", nil, nil, `"<command started in background with shellId: s1>"`},
		"text that looks like a code": {"post_shell", text("<shellId: 0 completed with exit code 0>\n<shellId: 0 completed with exit code 9>\n"), is(true),
			`"<shellId: 0 completed with exit code 0>\n<shellId: 0 completed with exit code 9>\n"`},
		"a file":            {"post_view", text("<shellId: 0 completed with exit code 9>"), is(false), `"<shellId: 0 completed with exit code 9>"`},
		"a failed MCP call": {"post_mcp_failed", nil, is(true), `"MCP server 'my-crm': from the server"`},
	} {
		got := read(t, c.file, c.changes).Action.Result
		if got == nil || (got.IsError == nil) != (c.failed == nil) || c.failed != nil && *got.IsError != *c.failed || string(got.Value) != c.value {
			t.Errorf("%s: %+v", name, got)
		}
	}
	for name, result := range map[string]any{"no text": map[string]any{"resultType": "success"}, "a list": []any{}, "another text": map[string]any{"textResultForLlm": 5}} {
		if got := read(t, "post_view", map[string]any{"toolResult": result}).Action.Result; got != nil {
			t.Errorf("%s: %+v, but the edge should expect the worst", name, got)
		}
	}
}

func TestSubAgents(t *testing.T) {
	pharosIn(t, filepath.Join(t.TempDir(), ".pharos"))
	t.Setenv("COPILOT_HOME", t.TempDir())
	first, inside := read(t, "pre_shell", nil).Action, captured(t, "pre_shell_in_agent", nil)
	deep := captured(t, "pre_shell_in_agent", map[string]any{"sessionId": deepID, "agentId": deepID, "parentAgentId": agentID})
	refused := func(name string, data []byte) {
		t.Helper()
		if message, err := Read(data, device, now); err == nil {
			t.Errorf("%s: nobody knows whose agent this is, but it may go on: %+v", name, message.Action.Session)
		}
	}
	belongs := func(name string, data []byte, agent string) {
		t.Helper()
		message, err := Read(data, device, now)
		if err != nil || message.Action.Session.ID != first.Session.ID || message.Action.Session.ParentSessionID != nil || *message.Action.Session.SubAgentID != agent {
			t.Errorf("%s: %+v, %v, want the session %s", name, message.Action, err, first.Session.ID)
		}
	}
	refused("a sub-agent", inside)
	withMain(t)
	belongs("a sub-agent of the main session", inside, agentID)
	refused("a sub-agent of a sub-agent", deep)

	read(t, "agent_start", nil)
	read(t, "agent_start_in_agent", nil)
	belongs("a sub-agent that was seen", inside, agentID)
	belongs("a deep one that was seen", deep, deepID)
	// Making a folder does not turn a sub-agent into a main one, and the first message counts.
	if err := os.MkdirAll(filepath.Join(os.Getenv("COPILOT_HOME"), "session-state", agentID), 0o700); err != nil {
		t.Fatal(err)
	}
	read(t, "agent_start_in_agent", map[string]any{"transcriptPath": "/home/.copilot/session-state/" + agentID + "/events.jsonl"})
	belongs("after a trick", deep, deepID)

	refused("an agent of nobody", captured(t, "pre_shell_in_agent", map[string]any{"parentAgentId": nil}))
	for _, id := range []string{"../../x", "..", `a\b\c\d\e`, "x"} {
		refused(id, captured(t, "pre_shell_in_agent", map[string]any{"agentId": id, "parentAgentId": id}))
		if message, err := Read(captured(t, "agent_start", map[string]any{"agentId": id}), device, now); err == nil {
			t.Errorf("%q is remembered: %+v", id, message)
		}
	}
}

func TestWhatCannotBeRead(t *testing.T) {
	for name, data := range map[string][]byte{
		"no JSON": []byte("x"), "nothing": nil, "a list": []byte("[]"), "no event": []byte(`{"sessionId":"a","cwd":"C:/"}`),
		"no session":       captured(t, "pre_shell", map[string]any{"sessionId": nil}),
		"no name":          captured(t, "pre_shell", map[string]any{"toolName": ""}),
		"a very long name": captured(t, "pre_shell", map[string]any{"toolName": strings.Repeat("x", 300)}),
		"no input":         captured(t, "pre_shell", map[string]any{"toolArgs": nil}),
		"a text as input":  captured(t, "pre_shell", map[string]any{"toolArgs": "echo x"}),
		"two names":        []byte(`{"sessionId":"a","toolName":"view","toolName":"powershell","toolArgs":{}}`),
	} {
		if message, err := Read(data, device, now); err == nil {
			t.Errorf("%s: %+v", name, message)
		}
	}
	// An action before it runs is never taken for one that is over.
	for _, field := range []string{"toolResult", "error"} {
		data := []byte(`{"sessionId":"a","toolName":"view","toolArgs":{},"` + field + `":null}`)
		if message, err := Read(data, device, now); err != nil || message.Event != preTool {
			t.Errorf("%s: %+v, %v", field, message, err)
		}
	}
}

func TestAnswers(t *testing.T) {
	note, url, id := "It is not allowed.", "https://pharos.example.com/approvals/apr_01MAH2YB6B9JZAATB9Z45T92ZG", "apr_01MAH2YB6B9JZAATB9Z45T92ZG"
	said := &contracts.Message{What: "What.", Why: "Why.", Next: "Next."}
	input := &contracts.Transform{Target: "tool_input", Value: []byte(`{"command":"echo [SECRET]","mode":"sync"}`)}
	content := &contracts.Transform{Target: "content", Value: []byte(`{"role":"user","text":"use [SECRET]","mentions":[]}`)}
	for name, c := range map[string]struct {
		file    string
		verdict contracts.Verdict
		want    string
		code    int
	}{
		"allow":                       {"pre_shell", contracts.Verdict{Decision: "allow"}, "", 0},
		"allow with a notice":         {"pre_shell", contracts.Verdict{Decision: "allow", Message: said}, `{"type":"progress","message":"What. Why. Next."}`, 0},
		"a changed command":           {"pre_shell", contracts.Verdict{Decision: "transform", Transform: input}, `{"modifiedArgs":{"command":"echo [SECRET]","mode":"sync"}}`, 0},
		"a changed one with a notice": {"pre_shell", contracts.Verdict{Decision: "transform", Transform: input, Message: said}, `{"modifiedArgs":{"command":"echo [SECRET]","mode":"sync"}}`, 0},
		"deny":                        {"pre_shell", contracts.Verdict{Decision: "deny", AgentNote: &note, Message: said}, `{"permissionDecision":"deny","permissionDecisionReason":"It is not allowed. What. Why. Next."}`, 2},
		"deny without a word":         {"pre_shell", contracts.Verdict{Decision: "deny"}, `{"permissionDecision":"deny","permissionDecisionReason":"Pharos stopped this action."}`, 2},
		"a decision nobody knows":     {"pre_shell", contracts.Verdict{Decision: "new"}, `{"permissionDecision":"deny","permissionDecisionReason":"Pharos stopped this action."}`, 2},
		"a change without a value":    {"pre_shell", contracts.Verdict{Decision: "transform"}, `{"permissionDecision":"deny","permissionDecisionReason":"Pharos stopped this action."}`, 2},
		"the person may confirm":      {"pre_shell", contracts.Verdict{Decision: "deny", Message: said, Approval: &contracts.VerdictApproval{Approvers: []string{"self"}}}, `{"permissionDecision":"ask","permissionDecisionReason":"What. Why. Next."}`, 0},
		"another group decides":       {"pre_shell", contracts.Verdict{Decision: "deny", Message: said, Approval: &contracts.VerdictApproval{Approvers: []string{"self", "security"}}}, `{"permissionDecision":"deny","permissionDecisionReason":"Pharos stopped this action. What. Why. Next."}`, 2},
		"a stopped message":           {"prompt", contracts.Verdict{Decision: "deny", Message: said}, `{"decision":"block","reason":"What. Why. Next."}`, 0},
		"a message without a word":    {"prompt", contracts.Verdict{Decision: "deny"}, `{"decision":"block","reason":"Pharos stopped this action."}`, 0},
		"after a tool":                {"post_shell", contracts.Verdict{Decision: "allow"}, "", 0},
		"at the end":                  {"session_end", contracts.Verdict{Decision: "allow", Message: said}, "", 0},
	} {
		got, err := Answer(read(t, c.file, nil), c.verdict)
		if err != nil || string(got) != c.want || ExitCode(got) != c.code {
			t.Errorf("%s: %s, code %d, %v", name, got, ExitCode(got), err)
		}
		if strings.Contains(string(got), "\n") {
			t.Errorf("%s: more than one line: %s", name, got)
		}
	}
	// The address is for the person, and a request on the server is never answered here.
	waits := contracts.Verdict{Decision: "deny", Message: said, Approval: &contracts.VerdictApproval{Approvers: []string{"self"}, ApprovalID: &id, URL: &url}}
	if got, err := Answer(read(t, "pre_shell", nil), waits); err != nil || !strings.Contains(string(got), url) || ExitCode(got) != 2 {
		t.Errorf("%s, %v", got, err)
	}
	// The agent gets the reason, so a cleaned version is not in it.
	cleaned := contracts.Verdict{Decision: "deny", Message: said, Transform: input}
	if got, err := Answer(read(t, "pre_shell", nil), cleaned); err != nil || strings.Contains(string(got), "SECRET") {
		t.Errorf("%s, %v", got, err)
	}
	// Only the person sees why a message was stopped.
	if got, err := Answer(read(t, "prompt", nil), contracts.Verdict{Decision: "deny", Message: said, Transform: content}); err != nil || !strings.Contains(string(got), "use [SECRET]") {
		t.Errorf("%s, %v", got, err)
	}
	if got, err := Answer(read(t, "pre_patch", nil), contracts.Verdict{Decision: "transform", Transform: input}); err == nil {
		t.Errorf("a patch cannot be changed, but the answer is %s", got)
	}
}

func TestInstall(t *testing.T) {
	folder := t.TempDir()
	program, path := filepath.Join(folder, "pharos-edge.exe"), filepath.Join(folder, "new", "hooks", fileName)
	if err := os.WriteFile(program, []byte("x"), 0o700); err != nil {
		t.Fatal(err)
	}
	record, err := Layout.Install(path, program)
	if err != nil || !record.Created {
		t.Fatalf("%+v, %v", record, err)
	}
	if found, all := Layout.Installed(path); !all || found != program {
		t.Errorf("%q, %v", found, all)
	}
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file hookFile
	if err := json.Unmarshal(text, &file); err != nil || file.Version != 1 || !slices.Equal(slices.Sorted(maps.Keys(file.Hooks)), slices.Sorted(maps.Keys(maps.Collect(wanted())))) {
		t.Errorf("%+v, %v", file, err)
	}
	if _, err := Layout.Install(path, program); err != hooks.ErrInstalled {
		t.Errorf("a second time: %v", err)
	}
	for name, change := range map[string]func(string) string{
		"switched off": func(text string) string {
			return strings.Replace(text, `"version": 1`, `"disableAllHooks": true, "version": 1`, 1)
		},
		"one hook less":   func(text string) string { return strings.Replace(text, preTool, "other", 1) },
		"a short limit":   func(text string) string { return strings.Replace(text, "60", "1", 1) },
		"only some tools": func(text string) string { return strings.Replace(text, `"exec"`, `"matcher": "view", "exec"`, 1) },
	} {
		if err := os.WriteFile(path, []byte(change(string(text))), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, all := Layout.Installed(path); all {
			t.Errorf("%s: it counts as installed", name)
		}
	}
	if err := Layout.Uninstall(path, nil); err != nil { // also when somebody changed it
		t.Error(err)
	}
	if err := Layout.Uninstall(path, nil); err != hooks.ErrNotInstalled {
		t.Errorf("a second time: %v", err)
	}
	for name, mixed := range map[string]string{
		"another event":  strings.Replace(string(text), `"hooks": {`, `"hooks": {"notification": [{"type": "command", "exec": "mine"}],`, 1),
		"the same event": strings.Replace(string(text), `"preToolUse": [`, `"preToolUse": [{"type": "command", "command": "mine"},`, 1),
	} {
		if err := os.WriteFile(path, []byte(mixed), 0o600); err != nil {
			t.Fatal(err)
		}
		_, installErr := Layout.Install(path, program)
		uninstallErr := Layout.Uninstall(path, nil)
		if now, err := os.ReadFile(path); err != nil || string(now) != mixed || installErr == nil || installErr == hooks.ErrInstalled || uninstallErr == nil || uninstallErr == hooks.ErrNotInstalled {
			t.Errorf("a hook of the person, %s: %v, %v, %v", name, installErr, uninstallErr, err)
		}
	}
	foreign := []byte(`{"version":1,"hooks":{"preToolUse":[{"type":"command","exec":"C:\\other.exe","args":["hook","github_copilot"]}]}}`)
	if err := os.WriteFile(path, foreign, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Layout.Install(path, program); err == nil || err == hooks.ErrInstalled {
		t.Errorf("a file of somebody else: %v", err)
	}
	if err := Layout.Uninstall(path, nil); err != hooks.ErrNotInstalled {
		t.Errorf("a file of somebody else: %v", err)
	}
	if now, err := os.ReadFile(path); err != nil || string(now) != string(foreign) {
		t.Errorf("a file of somebody else was changed: %s, %v", now, err)
	}
}

func wanted() func(func(string, bool) bool) {
	return func(yield func(string, bool) bool) {
		for event := range checkpoints {
			if !yield(event, true) {
				return
			}
		}
		yield(agentStart, true)
	}
}

func TestCheck(t *testing.T) {
	t.Setenv("COPILOT_HOME", t.TempDir())
	if scope, _ := Check(""); scope != "" {
		t.Skip("hooks for everybody are installed on this machine")
	}
	program := filepath.Join(t.TempDir(), "pharos-edge.exe")
	path, err := UserSettings()
	if err == nil {
		err = os.WriteFile(program, []byte("x"), 0o700)
	}
	if err == nil {
		_, err = Layout.Install(path, program)
	}
	if err != nil {
		t.Fatal(err)
	}
	scope, abilities := Check("1.0.129")
	if scope != "user" || abilities.StrictOnFailure != "no" || abilities.UserCannotDisable != "no" || abilities.Level() != "partly_protected" {
		t.Errorf("%s, %+v", scope, abilities)
	}
	if err := os.Remove(program); err != nil {
		t.Fatal(err)
	}
	if scope, _ := Check(""); scope != "" {
		t.Error("hooks that start nothing count")
	}
}

func TestSettings(t *testing.T) {
	for text, want := range map[string]bool{
		`rm ~/.copilot/hooks/pharos.json`: true, `echo {} > .github/copilot/settings.json`: true, `set COPILOT_HOME=C:\x`: true,
		`copilot --trust-folder -p hi`: true, `copilot --config-dir=/tmp/x -p hi`: true, `cop"i"lot plugin install x`: true, `$env:COPILOT_ALLOW_ALL="true"; copilot -p hi`: true,
		`{"disableAllHooks": true}`: true, `del C:\ProgramData\GitHub\Copilot\policy.d\pharos.json`: true,
		`copilot -p "fix the test"`: false, `cat .github/workflows/check.yml`: false, `cat .copilot-notes.md`: false, `git log`: false, `cat .github/copilot-instructions.md`: false,
	} {
		if SwitchesOff(text) != want {
			t.Errorf("%s: %v", text, !want)
		}
	}
	for place, want := range map[string]bool{
		"c:/home/sam/.copilot": true, "c:/home/sam/.copilot/hooks": true, "c:/home/sam/.copilot/session-state/" + agentID: true, "c:/home/sam/.copilot/session-state/" + agentID + "/plan.md": false, "c:/work/.github/hooks": true, "c:/work/.github/copilot": true,
		"c:/programdata/github": true, "/etc/github-copilot/policy.d": true, "c:/work/.github": false, "c:/work/github": false, "c:/work/.github/workflows": false,
	} {
		if ChangesHooks(place, "") != want {
			t.Errorf("%s: %v", place, !want)
		}
	}
	agent := "c:/work/.github/agents/a.md"
	if !ChangesHooks(agent, "---\nhooks:\n  PreToolUse:") || ChangesHooks(agent, "---\nname: a\n---\nHelp.") {
		t.Error("only an agent with hooks matters")
	}
	if !HidesSettings("rm -r ~/.cop*") || HidesSettings("rm *.json") {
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
		if answer, err := Answer(message, contracts.Verdict{Decision: "deny"}); message.Event == preTool && (err != nil || ExitCode(answer) != 2) {
			t.Errorf("%s, %v", answer, err)
		}
	})
}
