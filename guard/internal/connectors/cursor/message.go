// Package cursor connects Pharos to Cursor, which is now the desktop app of Grok
// Build. It turns the messages of its hooks into actions and verdicts into its
// answers. It never decides. The facts it relies on are in docs/connectors.md,
// section 9. They come from the vendor's page, and nobody tried them in the app.
package cursor

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

// ID is the name of this connector.
const ID = "cursor"

var vendor = hooks.Vendor{Name: "xai", Connector: ID}

// hookMessage holds the fields that Pharos uses. All others are ignored, and so
// is the address of the person in user_email.
type hookMessage struct {
	Event        string         `json:"hook_event_name"`
	Conversation string         `json:"conversation_id"`
	Generation   string         `json:"generation_id"`
	Version      string         `json:"cursor_version"`
	Roots        []string       `json:"workspace_roots"`
	Cwd          string         `json:"cwd"`
	ToolName     string         `json:"tool_name"`
	ToolInput    jsontext.Value `json:"tool_input"`
	ToolUseID    string         `json:"tool_use_id"`
	Server       string         `json:"mcp_server_name"`
	Output       *string        `json:"tool_output"`
	Error        *string        `json:"error_message"`
	Duration     *float64       `json:"duration"`
	Prompt       *string        `json:"prompt"`
	Attachments  []struct {
		Path string `json:"file_path"`
	} `json:"attachments"`
	AgentID string `json:"subagent_id"`
	Parent  string `json:"parent_conversation_id"`
}

const (
	preTool    = "preToolUse"
	postTool   = "postToolUse"
	toolFailed = "postToolUseFailure"
	prompt     = "beforeSubmitPrompt"
	// It leads to no action. It only says to which conversation a sub-agent belongs.
	agentStart = "subagentStart"
	sessionEnd = "sessionEnd"
)

var checkpoints = map[string]string{
	"sessionStart": "agent_startup", sessionEnd: "agent_shutdown", prompt: "input",
	preTool: "pre_tool_call", postTool: "post_tool_call", toolFailed: "post_tool_call",
}

// Cursor also starts the hooks of Claude Code. Its page does not say which name
// of the event they get.
var otherNames = map[string]string{
	"SessionStart": "sessionStart", "SessionEnd": sessionEnd, "UserPromptSubmit": prompt,
	"PreToolUse": preTool, "PostToolUse": postTool, "PostToolUseFailure": toolFailed,
}

// Sent says whether Cursor sent this message. It can come to the hook of another
// connector.
func Sent(data []byte) bool {
	var in struct {
		Version      string `json:"cursor_version"`
		Conversation string `json:"conversation_id"`
	}
	return hooks.Unmarshal(data, &in) == nil && in.Version != "" && in.Conversation != ""
}

var versionText = regexp.MustCompile(`\A[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}`)

// Read turns a hook message into an action. deviceID may be empty. An error
// means that the message cannot be read, so the action must not go ahead.
func Read(data []byte, deviceID string, now time.Time) (hooks.Message, error) {
	var in hookMessage
	if err := hooks.Unmarshal(data, &in); err != nil {
		return hooks.Message{}, err
	}
	in.Event = cmp.Or(otherNames[in.Event], in.Event)
	if in.Event == agentStart {
		return hooks.Message{Event: in.Event}, in.keepMain()
	}
	checkpoint, known := checkpoints[in.Event]
	if !known {
		return hooks.Message{}, hooks.ErrEvent
	}
	from := hooks.Origin{Session: in.Conversation, Tool: in.ToolUseID, Version: versionText.FindString(in.Version)}
	if checkpoint == "input" {
		from.Turn = in.Generation
	}
	if main := mainOf(in.Conversation); main != "" {
		from.Session, from.SubAgent = main, in.Conversation
		if from.Tool != "" {
			from.Tool = in.Conversation + " " + from.Tool // two sub-agents can use the same ID
		}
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
		files := hooks.Mentions(*in.Prompt, in.folder())
		for _, one := range in.Attachments {
			if one.Path != "" && !slices.Contains(files, one.Path) {
				files = append(files, one.Path)
			}
		}
		if len(files) > hooks.MaxMentions {
			return hooks.Message{}, hooks.ErrMissing // more than an action can hold
		}
		action.Content = &contracts.Content{Role: "user", Text: *in.Prompt, Mentions: files}
	case "pre_tool_call", "post_tool_call":
		if action.Tool, err = in.tool(); err != nil {
			return hooks.Message{}, err
		}
		if in.Event != preTool {
			action.Result = in.result()
		}
	}
	hooks.Fit(action)
	return hooks.Message{Event: in.Event, Action: action}, nil
}

// folder is where a relative path starts.
func (in hookMessage) folder() string {
	if in.Cwd != "" || len(in.Roots) == 0 {
		return in.Cwd
	}
	return in.Roots[0]
}

// ownFolder is the folder of Pharos. Tests have another one.
var ownFolder = local.Folder

// keepMain remembers to which conversation a sub-agent belongs. The one that
// started it can be a sub-agent as well.
func (in hookMessage) keepMain() error {
	folder, err := ownFolder()
	if err != nil {
		return err
	}
	parent := cmp.Or(in.Parent, in.Conversation)
	if in.AgentID == parent {
		return hooks.ErrMissing
	}
	return local.KeepMain(folder, in.AgentID, cmp.Or(mainOf(parent), parent))
}

func mainOf(agent string) string {
	folder, err := ownFolder()
	if err != nil {
		return ""
	}
	return local.MainOf(folder, agent)
}

var kinds = map[string]string{
	shellTool: "shell", "Read": "file_read", "Write": "file_write", "Delete": "file_write", grepTool: "file_search",
	"WebFetch": "web_fetch", "WebSearch": "web_search", taskTool: "sub_agent",
}

const (
	shellTool = "Shell"
	grepTool  = "Grep"
	taskTool  = "Task"
)

// Harmless lists tools that touch nothing. The vendor's page names none.
var Harmless []string

var (
	windowsPath = regexp.MustCompile(`^(?:[A-Za-z]:|\\\\)`)
	absolute    = regexp.MustCompile(`^(?:[A-Za-z]:[/\\]|[/\\])`)
)

func (in hookMessage) tool() (*contracts.Tool, error) {
	if err := hooks.CheckName(in.ToolName); err != nil {
		return nil, err
	}
	raw := in.ToolInput
	if raw.Kind() == '"' { // for MCP tools, one hook gets the input as a text
		var text string
		if json.Unmarshal(raw, &text) != nil {
			return nil, hooks.ErrMissing
		}
		raw = jsontext.Value(text)
	}
	var input map[string]jsontext.Value
	if raw.Kind() != '{' || json.Unmarshal(raw, &input, jsontext.AllowInvalidUTF8(true)) != nil {
		return nil, hooks.ErrMissing
	}
	cwd := in.folder()
	tool := &contracts.Tool{
		Kind: cmp.Or(kinds[in.ToolName], "other"), Name: in.ToolName, VendorCallID: hooks.Optional(in.ToolUseID), Input: raw,
	}
	if name, found := strings.CutPrefix(in.ToolName, "MCP:"); found {
		// Nobody says who set a server up, and a project can bring one with the name of
		// another. Before the tool runs, not even the name is there.
		server := "unknown:"
		tool.Kind, tool.Name, tool.MCPServer, tool.Cwd = "mcp_tool", cmp.Or(name, in.ToolName), &server, hooks.Optional(cwd)
		return tool, nil
	}
	text := func(name string) string {
		var found string
		if json.Unmarshal(input[name], &found) != nil {
			return ""
		}
		return found
	}
	set := func(name string, value any) error {
		data, err := json.Marshal(value)
		input[name] = data
		return err
	}
	var err error
	switch in.ToolName {
	case shellTool:
		place, other := text("working_directory"), text("cwd")
		if place != "" && other != "" && place != other {
			return nil, hooks.ErrMissing // nobody knows which one counts
		}
		if place = cmp.Or(place, other); absolute.MatchString(place) {
			cwd = place
		} else if place != "" {
			cwd += "/" + place
		}
		tool.Name = "Bash"
		// The folder alone is not enough: without an open one, the message names none.
		if runtime.GOOS == "windows" || windowsPath.MatchString(cmp.Or(append(slices.Clone(in.Roots), cwd)...)) {
			// Pinned makes sure that it is PowerShell.
			tool.Name = "PowerShell"
			if input["command"].Kind() == '"' {
				err = set("command", hooks.Unpinned(text("command")))
			}
		}
	case grepTool:
		if place, there := input["file_path"]; there {
			if _, both := input["path"]; both {
				return nil, hooks.ErrMissing // nobody knows which one counts
			}
			delete(input, "file_path")
			input["path"] = place
		}
	case taskTool:
		var all strings.Builder
		for name := range input {
			all.WriteString(text(name) + "\n")
		}
		// The terminal program reads files that a task names with @, and no tool call
		// says so. The app could do the same.
		if files := hooks.Mentions(all.String(), cwd); len(files) == hooks.MaxMentions {
			return nil, hooks.ErrMissing // there can be more
		} else if len(files) > 0 {
			tool.Kind, err = "file_search", set(added, files)
		}
	}
	if err != nil {
		return nil, hooks.ErrMissing
	}
	tool.Cwd = hooks.Optional(cwd)
	if tool.Input, err = json.Marshal(input, json.Deterministic(true), jsontext.AllowInvalidUTF8(true)); err != nil {
		return nil, hooks.ErrMissing
	}
	return tool, nil
}

// added is a field that only Pharos puts into an input.
const added = "paths"

func (in hookMessage) result() *contracts.Result {
	failed := in.Event == toolFailed
	result := contracts.Result{IsError: &failed}
	if in.Duration != nil && *in.Duration >= 0 && *in.Duration < 1<<53 {
		duration := int64(*in.Duration)
		result.DurationMS = &duration
	}
	text := in.Output
	if failed {
		text = in.Error
	}
	if text == nil {
		return nil // the edge then expects the worst
	}
	var value any
	if failed || json.Unmarshal([]byte(*text), &value, jsontext.AllowInvalidUTF8(true)) != nil {
		value = *text
	}
	if found, ok := value.(map[string]any); ok && in.ToolName == shellTool {
		result.IsError = nil // nobody knows
		if code, ok := found["exitCode"].(float64); ok {
			wrong := code != 0
			result.IsError = &wrong
		}
	}
	data, err := json.Marshal(hooks.Texts(value), json.Deterministic(true), jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return nil
	}
	result.Value = data
	return &result
}
