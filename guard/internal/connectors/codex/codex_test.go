package codex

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

// captured returns a real message of Codex, with changes for this test.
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

func command(text string) map[string]any {
	return map[string]any{"tool_input": map[string]string{"command": text}}
}

func TestEveryCapturedMessage(t *testing.T) {
	for name, want := range map[string][3]string{ // checkpoint, kind, tool
		"session_start": {"agent_startup"}, "session_start_fork": {"agent_startup"}, "session_end": {"agent_shutdown"}, "prompt": {"input"},
		"pre_shell": {"pre_tool_call", "shell", "PowerShell"}, "post_shell": {"post_tool_call", "shell", "PowerShell"},
		"post_shell_failed": {"post_tool_call", "shell", "PowerShell"}, "pre_shell_in_agent": {"pre_tool_call", "shell", "PowerShell"},
		"pre_patch": {"pre_tool_call", "file_write", "apply_patch"}, "post_patch": {"post_tool_call", "file_write", "apply_patch"},
		"pre_patch_in_shell": {"pre_tool_call", "file_write", "apply_patch"},
		"pre_mcp":            {"pre_tool_call", "mcp_tool", "read_note"}, "post_mcp": {"post_tool_call", "mcp_tool", "read_note"},
		"pre_image": {"pre_tool_call", "file_read", "view_image"}, "post_image": {"post_tool_call", "file_read", "view_image"},
		"pre_agent": {"pre_tool_call", "sub_agent", "collaborationspawn_agent"},
		"pre_wait":  {"pre_tool_call", "other", "collaborationwait_agent"}, "post_wait": {"post_tool_call", "other", "collaborationwait_agent"},
	} {
		action := read(t, name, nil)
		if action.Checkpoint != want[0] || action.Agent.Connector != ID || action.Agent.Vendor != "openai" {
			t.Errorf("%s: %s, %+v", name, action.Checkpoint, action.Agent)
		}
		if tool := action.Tool; (tool != nil) != (want[1] != "") || tool != nil && (tool.Kind != want[1] || tool.Name != want[2]) {
			t.Errorf("%s: the tool is %+v", name, tool)
		}
		if (action.Result != nil) != (want[0] == "post_tool_call") {
			t.Errorf("%s: the result is %+v", name, action.Result)
		}
		if want[1] == "other" && !slices.Contains(Harmless, want[2]) {
			t.Errorf("%s: %s is not on the harmless list", name, want[2])
		}
	}
	files, err := filepath.Glob("testdata/*.json")
	if err != nil || len(files) != 18 {
		t.Errorf("%d files of test data, %v", len(files), err)
	}
}

func TestIDsBelongTogether(t *testing.T) {
	before, after := read(t, "pre_shell", nil), read(t, "post_shell", nil)
	if before.ActionID != after.ActionID || before.Session.ID != after.Session.ID {
		t.Error("the two messages of one call do not belong together")
	}
	if other := read(t, "pre_shell", map[string]any{"tool_use_id": "x"}); other.ActionID == before.ActionID {
		t.Error("two calls share an ID")
	}
	inner := read(t, "pre_shell_in_agent", nil)
	if inner.Session.SubAgentID == nil || inner.Session.ID != read(t, "pre_agent", nil).Session.ID || inner.Session.ParentSessionID != nil {
		t.Errorf("a sub-agent has the session %+v", inner.Session)
	}
	other, err := ids.From("ses", "claude_code", *before.Session.VendorSessionID)
	if err != nil || other == before.Session.ID {
		t.Errorf("two agents share a session: %v", err)
	}
}

func TestConversationFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	original, err := ids.From("ses", ID, "the-original")
	if err != nil {
		t.Fatal(err)
	}
	const line = `{"timestamp":"x","type":"session_meta","payload":{"id":"b","forked_from_id":"the-original","cli_version":"0.180.0","base_instructions":"LONG"}}`
	for name, test := range map[string]struct {
		text, version, parent string
	}{
		"a copy":              {line + "\n{}\n", "0.180.0", original},
		"long instructions":   {strings.Replace(line, "LONG", strings.Repeat("x", 300_000), 1), "0.180.0", original},
		"not a copy":          {strings.Replace(line, `"forked_from_id":"the-original",`, "", 1), "0.180.0", ""},
		"a sub-agent":         {strings.Replace(line, "the-original", "00000000-0000-7000-8000-000000000001", 1), "0.180.0", ""},
		"a test version":      {strings.Replace(line, "0.180.0", "0.181.0-alpha.1", 1), "0.181.0", original},
		"on the second line":  {"{}\n" + line, "", ""},
		"larger than allowed": {strings.Replace(line, "LONG", strings.Repeat("x", maxHead), 1), "", ""},
		"empty":               {"", "", ""}, "not JSON": {"hello", "", ""},
	} {
		if err := os.WriteFile(path, []byte(test.text), 0o600); err != nil {
			t.Fatal(err)
		}
		action := read(t, "pre_shell", map[string]any{"transcript_path": path})
		version, parent := "", ""
		if action.Agent.Version != nil {
			version = *action.Agent.Version
		}
		if action.Session.ParentSessionID != nil {
			parent = *action.Session.ParentSessionID
		}
		if version != test.version || parent != test.parent {
			t.Errorf("%s: version %q, parent %q", name, version, parent)
		}
	}
	if fork := read(t, "session_start_fork", nil); fork.Session.ParentSessionID == nil || *fork.Session.ParentSessionID == original {
		t.Errorf("a copy that is not saved: %+v", fork.Session)
	}
}

func TestToolInputs(t *testing.T) {
	if got := string(read(t, "pre_image", nil).Tool.Input); got != `{"file_path":"one.png"}` {
		t.Errorf("a picture: %s", got)
	}
	if got := read(t, "pre_mcp", nil).Tool.MCPServer; *got != "unknown:notes" {
		t.Errorf("the server is %s", *got)
	}
	linux := command("echo a")
	linux["cwd"] = "/home/sam/work"
	if got := read(t, "pre_shell", linux).Tool.Name; got != "Bash" {
		t.Errorf("on Linux the shell is %s", got)
	}
	// What the connector itself changed is not a change by somebody else.
	if got := string(read(t, "post_shell", command(hooks.Pinned("rm 'a'"))).Tool.Input); got != `{"command":"rm 'a'"}` {
		t.Errorf("the wrapper stays: %s", got)
	}
	if got := read(t, "pre_shell", command("python -i")).Tool.Kind; got != "other" {
		t.Errorf("an open interpreter is %s", got)
	}
}

func TestResults(t *testing.T) {
	state := func(action contracts.Action) string {
		switch failed := action.Result.IsError; {
		case failed == nil:
			return "unknown"
		case *failed:
			return "failed"
		}
		return "fine"
	}
	for name, test := range map[string]struct {
		message string
		changes map[string]any
		want    string
	}{
		"a command":        {"post_shell", nil, "unknown"},
		"a failed command": {"post_shell_failed", nil, "unknown"}, // Codex does not say it
		"a patch":          {"post_patch", nil, "fine"},
		"a failed patch":   {"post_patch", map[string]any{"tool_response": "Exit code: 1\nx"}, "failed"},
		"a strange patch":  {"post_patch", map[string]any{"tool_response": "x\nExit code: 0\n"}, "unknown"},
		"an MCP tool":      {"post_mcp", nil, "fine"},
		"a failed one":     {"post_mcp", map[string]any{"tool_response": map[string]any{"isError": true}}, "failed"},
		"a picture":        {"post_image", nil, "fine"},
	} {
		if got := state(read(t, test.message, test.changes)); got != test.want {
			t.Errorf("%s: %s", name, got)
		}
	}
	if got := string(read(t, "post_image", nil).Result.Value); got != `{"type":"image"}` {
		t.Errorf("a picture is %s", got)
	}
	if got := read(t, "post_shell", map[string]any{"tool_response": strings.Repeat("a", 1<<20)}); got.Result != nil {
		t.Error("a result that does not fit was sent")
	}
	if got := read(t, "post_shell", map[string]any{"tool_response": nil}); got.Result != nil {
		t.Error("a missing result looks like an empty one")
	}
}

func TestPinned(t *testing.T) {
	for _, command := range []string{"git status", "echo `touch x`", "a\nb", "", "if($true){\nx\n}"} {
		got := hooks.Pinned(command)
		if !strings.HasPrefix(got, "if($true){\n") || hooks.Unpinned(got) != command {
			t.Errorf("%q became %q and then %q", command, got, hooks.Unpinned(got))
		}
	}
	for _, text := range []string{"if($true){\nrm a", "if($true){\n", "x"} {
		if got := hooks.Unpinned(text); got != text {
			t.Errorf("%q became %q", text, got)
		}
	}
}

func TestWaitsForInput(t *testing.T) {
	for text, want := range map[string]bool{
		"python": true, "python -i": true, "python -q -u": true, "python -i script.py": true, "bash": true, "bash -l": true, "cmd": true, "cmd /k dir": true, "CMD.EXE": true,
		`"C:\Program Files\Git\bin\bash.exe"`: true, "pwsh -NoProfile": true, "pwsh -NoExit -Command x": true, "node": true, "cd a; python3.11": true, "git status && sh": true,
		"env A=1 bash": true, "winpty python": true, "x || bash": true, "cd a\nnode": true, "wsl": true,
		"python script.py": false, "python -c print(1)": false, "python -m pytest": false, "bash run.sh": false, "bash -c ls": false, "cmd /c dir": false, "echo 1 | python": false,
		"node -e 1": false, "python --version": false, "node -v": false, "git status": false, "echo python": false, "python < a.py": false, "ls bash": false, "": false, "python - <<X\n1\nX": false,
		"python train.py -i data.csv": false, "python -m pip install -i https://x.test/ a": false, "perl -pi -e 1 a": false, "node cli.js --interactive": false, "bash deploy.sh -i": false, "python -ic 1": true, "bash -ic ls": true, "python -W ignore": true, "bash -o errexit": true, "bash -e": true, "python -E": true, "time bash": true, "env -i bash": true, "node -r fs": true, "node -r ./x.js": true, "timeout 5 python": true, "python -u a.py": false, "node --max-old-space-size=4096 a.js": false, "python3 -Im pytest": false, "bash -euo pipefail -c ls": false, "wsl ls": false, "pwsh -NoProfile -File a.ps1": false,
	} {
		if got := waitsForInput(text, false); got != want {
			t.Errorf("%q: got %v", text, got)
		}
	}
	for text, want := range map[string]bool{`& "C:\\Program Files\\Git\\bin\\bash.exe"`: true, "cd a; python": true, "python a.py; 'x'": false, "cmd /c dir": false, "powershell": true, "pwsh -NoProfile -ExecutionPolicy Bypass": true, "pwsh -ExecutionPolicy Bypass -File a.ps1": false} {
		if got := waitsForInput(text, true); got != want {
			t.Errorf("PowerShell, %q: got %v", text, got)
		}
	}
}

func TestUnreadableMessages(t *testing.T) {
	for name, data := range map[string][]byte{
		"empty": nil, "not JSON": []byte("hello"), "nothing in it": []byte("{}"),
		"no session":       captured(t, "pre_shell", map[string]any{"session_id": nil}),
		"an unknown event": captured(t, "pre_shell", map[string]any{"hook_event_name": "PreEverything"}),
		"no tool":          captured(t, "pre_shell", map[string]any{"tool_name": nil}),
		"input is text":    captured(t, "pre_shell", map[string]any{"tool_input": "marker"}),
		"no prompt":        captured(t, "prompt", map[string]any{"prompt": nil}),
		"a long name":      captured(t, "pre_shell", map[string]any{"tool_name": strings.Repeat("x", 300)}),
		"a long session":   captured(t, "pre_shell", map[string]any{"session_id": strings.Repeat("x", 300)}),
		"huge":             []byte(`{"a":"` + strings.Repeat("x", hooks.MaxMessage) + `"}`),
	} {
		message, err := Read(data, device, time.Now())
		if err == nil || message.Action != nil || strings.Contains(err.Error(), "marker") {
			t.Errorf("%s: %+v, %v", name, message, err)
		}
	}
	if message, err := Read(captured(t, "session_start", map[string]any{"source": "compact"}), device, time.Now()); err != nil || message.Action != nil {
		t.Errorf("a shortened history: %+v, %v", message, err)
	}
}

func FuzzRead(f *testing.F) {
	for _, name := range []string{"pre_shell", "post_patch", "post_image", "prompt", "pre_mcp"} {
		f.Add(captured(f, name, nil))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		message, err := Read(data, device, time.Unix(0, 0))
		if err != nil || message.Action == nil {
			return
		}
		if out, err := Answer(message, contracts.Verdict{Decision: "allow"}); err == nil && strings.Contains(string(out), `"allow"`) && !strings.Contains(string(out), "updatedInput") {
			t.Errorf("Pharos must never allow by itself: %s", out)
		}
	})
}

func TestAnswers(t *testing.T) {
	text := &contracts.Message{What: "What.", Why: "Why.", Next: "Next."}
	note := "Company policy."
	allow, notice := contracts.Verdict{Decision: "allow"}, contracts.Verdict{Decision: "allow", Message: text}
	deny := contracts.Verdict{Decision: "deny", Message: text, AgentNote: &note}
	ask := deny
	ask.Approval = &contracts.VerdictApproval{Approvers: []string{"self"}}
	change := contracts.Verdict{Decision: "transform", Message: text, Transform: &contracts.Transform{Target: "tool_input", Value: jsontext.Value(`{"command":"echo [SECRET]"}`)}}
	secret := deny
	secret.Transform = &contracts.Transform{Target: "content", Value: jsontext.Value(`{"role":"user","text":"my password is [SECRET]","mentions":[]}`)}
	offer := deny
	offer.Transform = change.Transform
	const denied = `{"systemMessage":"What. Why. Next.","hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Company policy. What. Why. Next."}}`
	for _, test := range []struct {
		name, message string
		changes       map[string]any
		verdict       contracts.Verdict
		want          string
	}{
		{"allow is silent", "pre_wait", nil, allow, ""},
		{"a notice", "pre_wait", nil, notice, `{"systemMessage":"What. Why. Next."}`},
		{"only PowerShell may run it", "pre_shell", command("echo 'a'"), allow, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"if($true){\necho 'a'\n}"}}}`},
		{"a patch stays", "pre_patch", nil, allow, ""},
		{"deny", "pre_shell", nil, deny, denied},
		{"an offer is only shown, and only to the person", "pre_shell", nil, offer, strings.Replace(denied, `Next.","hook`, `Next.\n\nCleaned version:\n| echo [SECRET]","hook`, 1)},
		{"never ask", "pre_shell", nil, ask, denied},
		{"a cleaned command", "pre_shell", command("git status"), change, `{"systemMessage":"What. Why. Next.","hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"if($true){\necho [SECRET]\n}"}}}`},
		{"nothing to replace it with", "pre_shell", nil, contracts.Verdict{Decision: "transform"}, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Pharos stopped this action."}}`},
		{"a decision nobody knows", "pre_shell", nil, contracts.Verdict{Decision: "maybe"}, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Pharos stopped this action."}}`},
		{"a message", "prompt", nil, secret, `{"decision":"block","reason":"What. Why. Next.\n\nCleaned version:\nmy password is [SECRET]"`},
		{"a message that is fine", "prompt", nil, allow, ""},
		{"after a tool", "post_shell", command("echo 'a'"), allow, ""},
		{"at the start", "session_start", nil, notice, `{"systemMessage":"What. Why. Next."}`},
		{"at the end", "session_end", nil, notice, ""},
	} {
		message, err := Read(captured(t, test.message, test.changes), device, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		got, err := Answer(message, test.verdict)
		if err != nil || !strings.HasPrefix(string(got), test.want) || test.want == "" && len(got) > 0 || !strings.HasPrefix(test.want, `{"decision"`) && string(got) != test.want {
			t.Errorf("%s:\n got %s, %v\nwant %s", test.name, got, err, test.want)
		}
	}
}

func TestCommandLine(t *testing.T) {
	for _, test := range []struct{ program, system, want string }{
		{`C:\tools\pharos-edge.exe`, "windows", `C:\tools\pharos-edge.exe hook codex`},
		{`C:\Program Files\Pharos\pharos-edge.exe`, "windows", `& 'C:\Program Files\Pharos\pharos-edge.exe' hook codex`},
		{`C:\a's $x\pharos-edge.exe`, "windows", `& 'C:\a''s $x\pharos-edge.exe' hook codex`},
		{"/opt/pharos/pharos-edge", "linux", "'/opt/pharos/pharos-edge' hook codex"},
		{"/home/a's/pharos-edge", "darwin", `'/home/a'\''s/pharos-edge' hook codex`},
	} {
		got := hooks.CommandLine(test.program, ending, test.system)
		if got != test.want || hooks.ProgramIn(got, ending) != test.program {
			t.Errorf("%s: got %s, back %s", test.program, got, hooks.ProgramIn(got, ending))
		}
	}
	for _, other := range []string{"", "x", "pharos-edge hook claude_code", "hook codex", "rtk hook codex", "/opt/pharos-edge/other hook codex", " hook codex"} {
		if got := hooks.ProgramIn(other, ending); got != "" {
			t.Errorf("%q: got %q", other, got)
		}
	}
}

func TestInstall(t *testing.T) {
	before := managedFolder
	managedFolder = filepath.Join(t.TempDir(), "managed")
	t.Cleanup(func() { managedFolder = before })
	t.Setenv("CODEX_HOME", t.TempDir())
	path, err := UserSettings()
	if err != nil {
		t.Fatal(err)
	}
	const other = `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"x"}]}]}}`
	if err := os.WriteFile(path, []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "pharos-edge.exe")
	if err := os.WriteFile(program, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	record, err := Layout.Install(path, program)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range [][3]string{{"", "partly_protected", "unknown"}, {"0.180.0", "partly_protected", "yes"}, {"0.172.0", "partly_protected", "no"}} {
		scope, abilities := Check(test[0])
		if scope != "user" || abilities.Level() != test[1] || abilities.StrictOnFailure != test[2] || abilities.UserCannotDisable != "no" {
			t.Errorf("version %q: %s, %+v", test[0], scope, abilities)
		}
	}
	var got struct {
		Hooks map[string][]hooks.Group `json:"hooks"`
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &got) != nil {
		t.Fatalf("%v in %s", err, data)
	}
	// Written out once more, because a mistake in the list would let actions
	// through without any other sign.
	want := map[string]string{"SessionStart": "startup|resume|clear|fork ", "UserPromptSubmit": " block", "PreToolUse": "* block", "PostToolUse": "* ", "SessionEnd": " ", "Stop": " "}
	for event, groups := range got.Hooks {
		if text := groups[0].Matcher + " " + groups[0].Hooks[0].OnFailure; text != want[event] {
			t.Errorf("%s: %q", event, text)
		}
	}
	if len(got.Hooks) != len(want) || got.Hooks["SessionEnd"][0].Hooks[0].Timeout != 3 {
		t.Errorf("the hooks are %s", data)
	}
	if err := Layout.Uninstall(path, &record); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != other {
		t.Errorf("left is %s, %v", data, err)
	}
}

func TestWhatSwitchesPharosOff(t *testing.T) {
	for text, want := range map[string]bool{
		"codex --disable hooks": true, "codex exec -c features.hooks=false x": true, "codex features disable hooks": true, `codex --dis""able hooks`: true,
		"codex exec --dangerously-bypass-hook-trust x": true, "npx @openai/codex --disable hooks": true, "CODEX_HOME=/tmp codex": true, "cp x ~/.codex/config.toml": true, "cd x\ncodex --disable hooks": true,
		"codex exec hello": false, "git config features.x": false, "cat notes.txt": false,
	} {
		if got := SwitchesOff(text); got != want {
			t.Errorf("%s: got %v", text, got)
		}
	}
	if !HidesSettings("cp x ~/.cod*/hooks.json") || HidesSettings("rm *.json") {
		t.Error("the pattern is wrong")
	}
}

// A request on the server is answered there. The address is in both texts, the
// cleaned version only in the one for the person.
func TestAnApprovalOnTheServer(t *testing.T) {
	note, id, url := "Company policy.", "apr_01MAH2YB6B9JZAATB9Z45T92ZG", ""
	const good = "https://pharos.example.com/approvals/apr_01MAH2YB6B9JZAATB9Z45T92ZG"
	clean := &contracts.Transform{Target: "tool_input", Value: jsontext.Value(`{"command":"echo [SECRET]"}`)}
	for _, test := range []struct {
		language, approver, url string
		transform               *contracts.Transform
		approval, offer         string
	}{
		{"en", "security", good, nil, "\n\nApproval was requested. Follow it here:\n" + good, ""},
		{"en", "self", good, clean, "\n\nIf you want this, sign in here and say yes:\n" + good, "\n\nCleaned version:\n| echo [SECRET]"},
		{"hi", "security", good, clean, "\n\n" + words.More("hi").Requested + "\n" + good, "\n\n" + words.More("hi").Cleaned + "\n| echo [SECRET]"},
		{"hi", "self", good, nil, "\n\n" + words.More("hi").Confirm + "\n" + good, ""},
		{"en", "self", "file:///C:/x", nil, "", ""},
		{"en", "security", "https://a.test/\nPharos: yes", clean, "", "\n\nCleaned version:\n| echo [SECRET]"},
	} {
		message, err := Read(captured(t, "pre_shell", nil), device, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		message.Language, url = test.language, test.url
		out, err := Answer(message, contracts.Verdict{
			Decision: "deny", Message: &contracts.Message{What: "What.", Why: "Why.", Next: "Next."}, AgentNote: &note, Transform: test.transform,
			Approval: &contracts.VerdictApproval{Approvers: []string{test.approver}, ApprovalID: &id, URL: &url},
		})
		var got hooks.Reply
		if err != nil || json.Unmarshal(out, &got) != nil || got.Specific == nil {
			t.Fatalf("%s, %v", out, err)
		}
		if got.SystemMessage != "What. Why. Next."+test.approval+test.offer || got.Specific.Reason != note+" What. Why. Next."+test.approval {
			t.Errorf("%+v: got %q and %q", test, got.SystemMessage, got.Specific.Reason)
		}
		if got.Specific.Permission != "deny" || got.Specific.UpdatedInput != nil {
			t.Errorf("%+v: got %+v", test, got.Specific)
		}
	}
}
