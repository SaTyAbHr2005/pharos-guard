// Package claudecode connects Pharos to Claude Code. It turns the messages of
// its hooks into actions and verdicts into its answers. It never decides. The
// facts it relies on are in docs/connectors.md, section 3.
package claudecode

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

// ID is the name of this connector.
const ID = "claude_code"

// MaxMessage is the most that a hook reads. A picture in a result can be large.
const MaxMessage = 32 << 20

const (
	timeFormat  = "2006-01-02T15:04:05.000Z"
	maxAction   = 1 << 20
	maxMentions = 1000
	maxName     = 256
	maxHead     = 64 << 10 // the start of a conversation file
)

// Errors never repeat the message.
var (
	errNotJSON = errors.New("the message is not the JSON that was expected")
	errMissing = errors.New("the message lacks a field that Pharos needs")
	errEvent   = errors.New("Pharos does not know this event")
)

// Message is one hook message. Without an action there is nothing to decide.
type Message struct {
	Event  string
	Action *contracts.Action
}

// hookMessage holds the fields that Pharos uses. All others are ignored.
type hookMessage struct {
	SessionID      string         `json:"session_id"`
	PromptID       string         `json:"prompt_id"`
	TranscriptPath string         `json:"transcript_path"`
	Cwd            string         `json:"cwd"`
	Event          string         `json:"hook_event_name"`
	AgentID        string         `json:"agent_id"`
	Source         string         `json:"source"`
	Prompt         *string        `json:"prompt"`
	ToolName       string         `json:"tool_name"`
	ToolInput      jsontext.Value `json:"tool_input"`
	ToolUseID      string         `json:"tool_use_id"`
	ToolResponse   jsontext.Value `json:"tool_response"`
	Error          *string        `json:"error"`
	DurationMS     *float64       `json:"duration_ms"`
	MCPServer      *mcpServer     `json:"mcp_server"`
}

type mcpServer struct {
	Name   string `json:"name"`
	Source string `json:"source"`
}

// Read turns a hook message into an action. deviceID may be empty. An error
// means that the message cannot be read, so the action must not go ahead.
func Read(data []byte, deviceID string, now time.Time) (Message, error) {
	var in hookMessage
	if len(data) > MaxMessage || json.Unmarshal(data, &in, jsontext.AllowInvalidUTF8(true)) != nil {
		return Message{}, errNotJSON
	}
	if in.SessionID == "" {
		return Message{}, errMissing
	}
	for _, name := range []string{in.SessionID, in.AgentID, in.ToolName, in.ToolUseID} {
		if len(name) > maxName {
			return Message{}, errMissing
		}
	}
	out := Message{Event: in.Event}
	action := contracts.Action{
		SchemaVersion: contracts.Version, OccurredAt: now.UTC().Format(timeFormat), TenantID: ids.LocalTenant,
		Session: contracts.Session{VendorSessionID: &in.SessionID, SubAgentID: optional(in.AgentID)},
		Actor: contracts.Actor{
			UserID: ids.LocalUser, DeviceID: deviceID, Groups: []string{}, IdentitySource: "os_user",
		},
		Agent: contracts.Agent{Vendor: "anthropic", Product: ID, Version: optional(version(os.Getenv("AI_AGENT"))), Connector: ID},
	}
	var err error
	switch in.Event {
	case "SessionStart":
		if in.Source == "compact" {
			return out, nil // the same session goes on
		}
		action.Checkpoint = "agent_startup"
	case "SessionEnd":
		action.Checkpoint = "agent_shutdown"
	case "UserPromptSubmit":
		action.Checkpoint = "input"
		if in.Prompt == nil {
			return Message{}, errMissing
		}
		action.Content = &contracts.Content{Role: "user", Text: *in.Prompt, Mentions: mentions(*in.Prompt, in.Cwd)}
	case "PreToolUse", "PreSkillShellCommand":
		action.Checkpoint = "pre_tool_call"
		action.Tool, err = in.tool()
	case "PostToolUse", "PostToolUseFailure":
		action.Checkpoint = "post_tool_call"
		action.Tool, err = in.tool()
		action.Result = in.result()
	default:
		return Message{}, errEvent
	}
	if err != nil {
		return Message{}, err
	}
	if err := in.identify(&action); err != nil {
		return Message{}, err
	}
	if action.Result != nil {
		// Without its result, the edge expects the worst.
		if size, err := json.Marshal(action, jsontext.AllowInvalidUTF8(true)); err != nil || len(size) > maxAction {
			action.Result = nil
		}
	}
	out.Action = &action
	return out, nil
}

// identify sets the IDs. The same vendor ID always gives the same Pharos ID, so
// both messages about one tool call belong together.
func (in hookMessage) identify(action *contracts.Action) error {
	var err error
	if action.Session.ID, err = ids.From("ses", ID, in.SessionID); err != nil {
		return err
	}
	switch {
	case in.ToolUseID != "":
		action.ActionID, err = ids.From("act", ID, in.SessionID, "tool", in.ToolUseID)
	case in.Event == "UserPromptSubmit" && in.PromptID != "":
		action.ActionID, err = ids.From("act", ID, in.SessionID, "prompt", in.PromptID)
	default:
		action.ActionID, err = ids.New("act")
	}
	if err != nil {
		return err
	}
	// A copy of a conversation gets a new session ID, and at first nothing says
	// where it came from. A parent that Pharos never saw makes the edge careful.
	origin := ""
	if in.Source == "fork" {
		origin = "the unknown origin of " + in.SessionID
	} else if in.Event != "SessionStart" {
		origin = originOf(in.TranscriptPath)
	}
	if origin != "" && origin != in.SessionID {
		parent, err := ids.From("ses", ID, origin)
		if err != nil {
			return err
		}
		action.Session.ParentSessionID = &parent
	}
	return nil
}

// originOf reads the session that a copied conversation came from. Claude Code
// notes it at the start of its conversation file, shortly after the first message.
func originOf(path string) string {
	// Looking at a network path would contact its server.
	if path == "" || strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//") {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	head, err := io.ReadAll(io.LimitReader(file, maxHead))
	if err != nil {
		return ""
	}
	for line := range bytes.Lines(head) {
		var note struct {
			Type     string `json:"type"`
			Sessions []struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			} `json:"sessions"`
		}
		if json.Unmarshal(line, &note) != nil || note.Type != "derived-from" {
			continue
		}
		for _, session := range note.Sessions {
			if session.Type == "claude_code_session" && session.ID != "" {
				return session.ID
			}
		}
	}
	return ""
}

var kinds = map[string]string{
	"Bash": "shell", "PowerShell": "shell", "Read": "file_read", "Glob": "file_search", "Grep": "file_search",
	"Write": "file_write", "Edit": "file_write", "NotebookEdit": "file_write", "WebFetch": "web_fetch", "WebSearch": "web_search",
	// These start other work, and each tool call in it comes to Pharos by itself.
	"Agent": "sub_agent", "Task": "sub_agent", "Workflow": "sub_agent", "REPL": "sub_agent", "SendMessage": "sub_agent", "CronCreate": "sub_agent",
}

// Harmless lists tools that only talk to the person, keep notes for the agent
// or load instructions. They touch no data that Pharos protects.
var Harmless = []string{
	"AskUserQuestion", "CronDelete", "CronList", "EndConversation", "EnterPlanMode", "EnterWorktree", "ExitPlanMode",
	"ListAgents", "ListConnectors", "ListMcpResourcesTool", "ListPlugins", "ListSkills", "LSP", "PushNotification", "ReadNotifications",
	"ReportFindings", "ScheduleWakeup", "SearchMcpRegistry", "SearchPlugins", "SearchSkills", "SendUserFile", "Skill", "SubagentHandback",
	"SuggestConnectors", "SuggestPluginInstall", "SuggestSkills", "TaskCreate", "TaskGet", "TaskList", "TaskOutput", "TaskStop", "TaskUpdate",
	"TodoWrite", "ToolSearch", "WaitForMcpServers",
}

func (in hookMessage) tool() (*contracts.Tool, error) {
	if in.ToolName == "" || in.ToolInput.Kind() != '{' {
		return nil, errMissing
	}
	tool := &contracts.Tool{
		Kind: cmp.Or(kinds[in.ToolName], "other"), Name: in.ToolName, VendorCallID: optional(in.ToolUseID),
		Input: in.ToolInput, Cwd: optional(in.Cwd),
	}
	if name, found := strings.CutPrefix(in.ToolName, "mcp__"); found {
		var server string
		server, tool.Name = splitMCP(name, in.MCPServer)
		tool.Kind, tool.MCPServer = "mcp_tool", &server
	}
	if in.ToolName == "Monitor" {
		// It runs a command in Bash, or it opens a connection, which stays "other".
		var watch struct {
			Command *string `json:"command"`
		}
		if json.Unmarshal(in.ToolInput, &watch) == nil && watch.Command != nil {
			tool.Kind = "shell"
		}
	}
	return tool, nil
}

var notInName = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// splitMCP returns the server and the tool. Anybody can give a server the name
// of a trusted one, for example in a downloaded project. So the name stands
// alone only when the person or the company set the server up. Otherwise the
// source comes first, and the settings for the trusted server do not fit it.
func splitMCP(name string, server *mcpServer) (string, string) {
	first, rest, found := strings.Cut(name, "__")
	if !found {
		first, rest = "", name
	}
	if server == nil || server.Name == "" {
		return "unknown:" + first, rest
	}
	if tool, fits := strings.CutPrefix(name, notInName.ReplaceAllString(server.Name, "_")+"__"); fits {
		rest = tool // the name of the server can hold two underscores itself
	}
	switch server.Source {
	case "user", "local", "managed", "enterprise", "claudeai":
		return server.Name, rest
	case "plugin":
		if strings.HasPrefix(server.Name, "plugin:") {
			return server.Name, rest
		}
	}
	return cmp.Or(server.Source, "unknown") + ":" + server.Name, rest
}

func (in hookMessage) result() *contracts.Result {
	failed := in.Event == "PostToolUseFailure"
	result := contracts.Result{IsError: &failed, Value: in.ToolResponse}
	if in.DurationMS != nil && *in.DurationMS >= 0 && *in.DurationMS < 1<<53 {
		duration := int64(*in.DurationMS)
		result.DurationMS = &duration
	}
	if failed {
		if in.Error == nil {
			return nil
		}
		value, err := json.Marshal(*in.Error, jsontext.AllowInvalidUTF8(true))
		if err != nil {
			return nil
		}
		result.Value = value
	}
	if len(result.Value) == 0 {
		return nil
	}
	// A picture says nothing to a search for text, and it can be very large.
	var read struct {
		Type string `json:"type"`
		File struct {
			Base64 string `json:"base64"`
		} `json:"file"`
	}
	if in.ToolName == "Read" && json.Unmarshal(result.Value, &read) == nil && read.File.Base64 != "" {
		value, err := json.Marshal(map[string]string{"type": read.Type})
		if err != nil {
			return nil
		}
		result.Value = value
	}
	if !result.Value.IsValid() {
		// Half a character at the place where an output was cut. The result is
		// only searched, so a replacement does no harm.
		var value any
		if json.Unmarshal(result.Value, &value, jsontext.AllowInvalidUTF8(true)) != nil {
			return nil
		}
		repaired, err := json.Marshal(value, jsontext.AllowInvalidUTF8(true))
		if err != nil {
			return nil
		}
		result.Value = repaired
	}
	return &result
}

var (
	mention  = regexp.MustCompile(`(?:^|[^A-Za-z0-9._%+-])@(?:"([^"\n]+)"|([^\s\p{Z}"]+))`)
	lines    = regexp.MustCompile(`#L?[0-9]+(?:-L?[0-9]+)?$`)
	resource = regexp.MustCompile(`^[^/\\:]{2,}:`) // server:address, a resource of an MCP server
	absolute = regexp.MustCompile(`^(?:[A-Za-z]:|[/\\~])`)
)

// mentions returns the files that a message names with @. Claude Code adds their
// content without a tool call. A name that is no file does no harm.
func mentions(prompt, cwd string) []string {
	found := []string{}
	add := func(path string) {
		if path == "" || len(found) == maxMentions {
			return
		}
		if !resource.MatchString(path) && !absolute.MatchString(path) && cwd != "" {
			path = cwd + "/" + path
		}
		if len(path) <= 8192 && !slices.Contains(found, path) {
			found = append(found, path)
		}
	}
	for _, match := range mention.FindAllStringSubmatch(prompt, -1) {
		if match[1] != "" {
			add(match[1])
			continue
		}
		path := lines.ReplaceAllString(match[2], "")
		add(path)
		add(lines.ReplaceAllString(strings.TrimRight(path, ".,;:!?)]}>'`"), "")) // the end of a sentence
	}
	return found
}

var versions = regexp.MustCompile(`\Aclaude-code_([0-9]{1,5})-([0-9]{1,5})-([0-9]{1,5})(?:_|\z)`)

// version reads the version from the environment that Claude Code gives a hook.
func version(environment string) string {
	if match := versions.FindStringSubmatch(environment); match != nil {
		return strings.Join(match[1:], ".")
	}
	return ""
}

func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}
