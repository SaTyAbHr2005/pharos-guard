// Package claudecode connects Pharos to Claude Code. It turns the messages of
// its hooks into actions and verdicts into its answers. It never decides. The
// facts it relies on are in docs/connectors.md, section 3.
package claudecode

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// ID is the name of this connector.
const ID = "claude_code"

const (
	maxMentions = 1000
	maxHead     = 64 << 10 // the start of a conversation file
)

var vendor = hooks.Vendor{Name: "anthropic", Connector: ID}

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

// checkpoints says what each event means.
var checkpoints = map[string]string{
	"SessionStart": "agent_startup", "SessionEnd": "agent_shutdown", "UserPromptSubmit": "input",
	"PreToolUse": "pre_tool_call", "PreSkillShellCommand": "pre_tool_call",
	"PostToolUse": "post_tool_call", "PostToolUseFailure": "post_tool_call",
}

// Read turns a hook message into an action. deviceID may be empty. An error
// means that the message cannot be read, so the action must not go ahead.
func Read(data []byte, deviceID string, now time.Time) (hooks.Message, error) {
	var in hookMessage
	if err := hooks.Unmarshal(data, &in); err != nil {
		return hooks.Message{}, err
	}
	checkpoint, known := checkpoints[in.Event]
	if !known {
		return hooks.Message{}, hooks.ErrEvent
	}
	if in.Event == "SessionStart" && in.Source == "compact" && in.SessionID != "" {
		return hooks.Message{Event: in.Event}, nil // the same session goes on
	}
	from := hooks.Origin{
		Session: in.SessionID, SubAgent: in.AgentID, Tool: in.ToolUseID, Turn: in.PromptID, Version: version(os.Getenv("AI_AGENT")),
	}
	// A copy of a conversation gets a new session ID, and at first nothing says
	// where it came from. A parent that Pharos never saw makes the edge careful.
	if in.Source == "fork" {
		from.Parent = "the unknown origin of " + in.SessionID
	} else if in.Event != "SessionStart" {
		from.Parent = originOf(in.TranscriptPath)
	}
	action, err := vendor.NewAction(checkpoint, deviceID, now, from)
	if err != nil {
		return hooks.Message{}, err
	}
	switch checkpoint {
	case "input":
		if in.Prompt == nil {
			return hooks.Message{}, hooks.ErrMissing
		}
		action.Content = &contracts.Content{Role: "user", Text: *in.Prompt, Mentions: mentions(*in.Prompt, in.Cwd)}
	case "pre_tool_call", "post_tool_call":
		if action.Tool, err = in.tool(); err != nil {
			return hooks.Message{}, err
		}
		if checkpoint == "post_tool_call" {
			action.Result = in.result()
		}
	}
	hooks.Fit(action)
	return hooks.Message{Event: in.Event, Action: action}, nil
}

// originOf reads the session that a copied conversation came from. Claude Code
// notes it at the start of its conversation file, shortly after the first message.
func originOf(path string) string {
	for line := range bytes.Lines(hooks.Head(path, maxHead)) {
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
	if err := hooks.CheckName(in.ToolName); err != nil {
		return nil, err
	}
	if in.ToolInput.Kind() != '{' {
		return nil, hooks.ErrMissing
	}
	tool := &contracts.Tool{
		Kind: cmp.Or(Kind(in.ToolName, in.ToolInput), "other"), Name: in.ToolName, VendorCallID: hooks.Optional(in.ToolUseID),
		Input: in.ToolInput, Cwd: hooks.Optional(in.Cwd),
	}
	if name, found := strings.CutPrefix(in.ToolName, "mcp__"); found {
		var server string
		server, tool.Name = splitMCP(name, in.MCPServer)
		tool.Kind, tool.MCPServer = "mcp_tool", &server
	}
	return tool, nil
}

// Kind returns the kind of a tool of Claude Code, or "" when nobody knows what it does.
func Kind(name string, input jsontext.Value) string {
	if name == "Monitor" {
		// It runs a command in Bash, or it opens a connection.
		var watch struct {
			Command *string `json:"command"`
		}
		if json.Unmarshal(input, &watch) == nil && watch.Command != nil {
			return "shell"
		}
	}
	return kinds[name]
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
	if result.Value = hooks.Repair(result.Value); result.Value == nil {
		return nil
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
