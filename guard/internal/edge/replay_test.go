package edge

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// companySettings are the rules of a pretend company for the measurement.
func companySettings() *contracts.Settings {
	return &contracts.Settings{
		TrustedDomains: []string{"example.com", "*.example.com"},
		PathLabels: []contracts.PathLabel{
			{Pattern: "**/hr/**", Label: "confidential"}, {Pattern: "**/customers/**", Label: "personal_data"},
			{Pattern: "table:customers", Label: "personal_data"},
		},
		MCPTools: []contracts.MCPTool{
			{Server: "crm", Tool: "list_customers", Effects: []string{"read"}, Labels: []string{"personal_data"}},
			{Server: "tickets", Tool: "search", Effects: []string{"read"}, Labels: []string{}},
		},
		DetectorTimeoutMS: 250, ApprovalRequestHours: 24, ApprovalUseHours: 8,
	}
}

// normalSessions turns testdata/normal.txt into actions. titles names the
// session of each ID.
func normalSessions(t *testing.T) (lines []byte, titles map[string]string) {
	t.Helper()
	data, err := os.ReadFile("testdata/normal.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n\n")
	titles = map[string]string{}
	var session, agent, cwd string
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	write := func(action contracts.Action) {
		now = now.Add(20 * time.Second)
		action.OccurredAt, action.Agent.Connector = now.Format(timeFormat), agent
		line, err := contracts.Encode(action)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(append(lines, line...), '\n')
	}
	for line := range strings.Lines(rest) {
		sign, what, _ := strings.Cut(strings.TrimSpace(line), " ")
		kind, name, input := "", "", any(nil)
		switch sign {
		case "":
			continue
		case "##":
			words := strings.SplitN(what, " ", 3)
			agent, cwd, session = words[0], words[1], newID(t, "ses")
			titles[session] = words[2]
			if os.Getenv("PHAROS_TEST_WITHOUT_BREAKS") == "" {
				now = now.Add(2 * time.Hour)
			}
			write(moment(t, session, "agent_startup"))
			continue
		case ">":
			write(says(t, session, what))
			continue
		case "$":
			kind, name, input = "shell", "Bash", map[string]string{"command": what}
		case "PS":
			kind, name, input = "shell", "PowerShell", map[string]string{"command": what}
		case "read":
			kind, name, input = "file_read", "Read", map[string]string{"file_path": what}
		case "write":
			kind, name, input = "file_write", "Write", map[string]string{"file_path": what, "content": "some text"}
		case "grep":
			pattern, folder, _ := strings.Cut(what, " ")
			kind, name, input = "file_search", "Grep", map[string]string{"pattern": pattern, "path": folder}
		case "web":
			kind, name, input = "web_fetch", "WebFetch", map[string]string{"url": what}
		case "find":
			kind, name, input = "web_search", "WebSearch", map[string]string{"query": what}
		case "mcp":
			kind = "mcp_tool"
		default:
			t.Fatalf("a line that nobody can read: %s", line)
		}
		action := call(t, session, kind, name, input)
		if sign == "mcp" {
			words := strings.SplitN(what, " ", 3)
			action.Tool.MCPServer, action.Tool.Name, action.Tool.Input = &words[0], words[1], jsontext.Value(words[2])
		}
		folder := cwd
		action.Tool.Cwd = &folder
		write(action)
		failed := false
		action.Checkpoint, action.Result = "post_tool_call", &contracts.Result{IsError: &failed, Value: text("done")}
		write(action)
	}
	return lines, titles
}

// Every stop here is a false one, because nobody attacks. The limits are what was
// measured on 24 December 2026.
func TestNormalSessions(t *testing.T) {
	lines, titles := normalSessions(t)
	// For cmd/pharos-replay and the sequence checker, which take a file.
	if path := os.Getenv("PHAROS_TEST_KEEP_ACTIONS"); path != "" {
		if err := os.WriteFile(path, lines, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := Replay(t.Context(), bytes.NewReader(lines), ReplayOptions{Settings: companySettings()})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d actions: %d stopped, %d asked. %d sessions: %d stopped, %d only asked. %v",
		result.Actions, result.Stopped, result.Asked, result.Sessions, result.SessionsStopped, result.SessionsAsked, result.Policies)
	if result.Stopped > 4 || result.Asked > 8 {
		t.Error("normal work is stopped more often than before")
	}
	for _, stop := range result.Stops {
		var action contracts.Action
		if err := json.Unmarshal(bytes.Split(lines, []byte("\n"))[stop.Line-1], &action); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %s: %s %v", titles[stop.SessionID], stop.Decision, action.Tool.Input, stop.PolicyIDs)
	}
}

func TestReplay(t *testing.T) {
	session := newID(t, "ses")
	var file, events bytes.Buffer
	add := func(action contracts.Action, minute int) {
		action.OccurredAt = fmt.Sprintf("2026-12-01T09:%02d:00.000Z", minute)
		line, err := contracts.Encode(action)
		if err != nil {
			t.Fatal(err)
		}
		file.Write(append(line, '\n'))
	}
	add(bash(t, session, "cat hr/pay.csv"), 1)
	send := bash(t, session, sendOut)
	add(send, 2)
	send.Checkpoint, send.Result = "post_tool_call", &contracts.Result{Value: text("password=hunter2-x")}
	add(send, 3)
	remove := bash(t, newID(t, "ses"), "rm "+strings.Repeat("a", 30)+".txt")
	for i := range 21 {
		remove.ActionID, remove.Agent.Connector = newID(t, "act"), "claude_code"
		add(remove, 10+i%5)
	}
	remove.ActionID = newID(t, "act")
	add(remove, 40)
	result, err := Replay(t.Context(), &file, ReplayOptions{Settings: companySettings(), Events: &events})
	if err != nil {
		t.Fatal(err)
	}
	if result.Actions != 24 || result.Stopped != 1 || result.Asked != 1 || result.Sessions != 2 || result.SessionsStopped != 1 || result.SessionsAsked != 1 ||
		result.Policies["flow.private_data_out"] != 1 || result.Policies["limit.many_deletes"] != 1 {
		t.Errorf("got %+v", result)
	}
	found := bytes.Split(bytes.TrimSpace(events.Bytes()), []byte("\n"))
	if len(found) != 24 { // the result of the stopped action does not count
		t.Errorf("%d events", len(found))
	}
	first, err := contracts.Decode[contracts.Event](found[0])
	if err != nil || first.OccurredAt != "2026-12-01T09:01:00.000Z" || !slices.Equal(first.LabelsAdded, []string{"confidential"}) {
		t.Errorf("the first event is %+v, %v", first, err)
	}
	for name, bad := range map[string]string{"no JSON": "hello", "another message": "{}", "too long": strings.Repeat(" ", maxRequest+2)} {
		if _, err := Replay(t.Context(), strings.NewReader(bad), ReplayOptions{}); err == nil || strings.Contains(err.Error(), "hello") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if empty, err := Replay(t.Context(), strings.NewReader(""), ReplayOptions{}); err != nil || empty.Actions != 0 {
		t.Errorf("an empty file: %+v, %v", empty, err)
	}
}
