// Package codex connects Pharos to OpenAI Codex. It turns the messages of its
// hooks into actions and verdicts into its answers. It never decides. The facts
// it relies on are in docs/connectors.md, section 4.
package codex

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"regexp"
	"strings"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// ID is the name of this connector.
const ID = "codex"

// maxHead is for the first line of a conversation file. It holds the whole
// instructions of the model, about 80 KB in version 0.180.0.
const maxHead = 1 << 20

var vendor = hooks.Vendor{Name: "openai", Connector: ID}

// hookMessage holds the fields that Pharos uses. All others are ignored.
type hookMessage struct {
	SessionID      string         `json:"session_id"`
	TurnID         string         `json:"turn_id"`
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
}

var checkpoints = map[string]string{
	"SessionStart": "agent_startup", "SessionEnd": "agent_shutdown", "UserPromptSubmit": "input",
	"PreToolUse": "pre_tool_call", "PostToolUse": "post_tool_call",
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
	from := hooks.Origin{Session: in.SessionID, SubAgent: in.AgentID, Tool: in.ToolUseID, Turn: in.TurnID}
	from.Version, from.Parent = conversation(in.TranscriptPath)
	if in.Source == "fork" && from.Parent == "" {
		// A parent that Pharos never saw makes the edge careful.
		from.Parent = "the unknown origin of " + in.SessionID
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
		// Codex does not add the content of a file that a message names. The
		// model has to read it with a tool, where Pharos sees it.
		action.Content = &contracts.Content{Role: "user", Text: *in.Prompt, Mentions: []string{}}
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

var versionText = regexp.MustCompile(`\A[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}`)

// conversation reads the version of Codex and the session that this one was
// copied from. Both are in the first line of the conversation file.
func conversation(path string) (version, origin string) {
	line, _, _ := bytes.Cut(hooks.Head(path, maxHead), []byte("\n"))
	var first struct {
		Type    string `json:"type"`
		Payload struct {
			Version string `json:"cli_version"`
			Origin  string `json:"forked_from_id"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &first) != nil || first.Type != "session_meta" {
		return "", ""
	}
	return versionText.FindString(first.Payload.Version), first.Payload.Origin
}

// Codex joins the group of a tool and its name without a sign between them. The
// group depends on the model.
const (
	agents = "collaboration"
	older  = "multi_agent_v1"
	clock  = "clock"
)

var kinds = map[string]string{
	"Bash": "shell", "apply_patch": "file_write", "view_image": "file_read",
	// Each tool call of a sub-agent comes to Pharos by itself.
	"spawn_agent": "sub_agent", agents + "spawn_agent": "sub_agent", agents + "send_message": "sub_agent", agents + "followup_task": "sub_agent",
	older + "spawn_agent": "sub_agent", older + "send_input": "sub_agent", older + "resume_agent": "sub_agent",
}

// Harmless lists tools that only wait, talk to the person, keep notes for the
// agent or list names. They touch no data that Pharos protects.
var Harmless = []string{
	agents + "interrupt_agent", agents + "list_agents", agents + "wait_agent", clock + "curr_time", clock + "sleep",
	older + "close_agent", older + "wait_agent", "create_goal", "get_goal", "update_goal",
	"list_agent_models", "list_mcp_resource_templates", "list_mcp_resources", "request_user_input", "request_user_input_async",
	"update_plan", "wait_agent",
}

var windowsPath = regexp.MustCompile(`^(?:[A-Za-z]:|\\\\)`)

func (in hookMessage) tool() (*contracts.Tool, error) {
	if err := hooks.CheckName(in.ToolName); err != nil {
		return nil, err
	}
	if in.ToolInput.Kind() != '{' {
		return nil, hooks.ErrMissing
	}
	tool := &contracts.Tool{
		Kind: cmp.Or(kinds[in.ToolName], "other"), Name: in.ToolName, VendorCallID: hooks.Optional(in.ToolUseID),
		Input: in.ToolInput, Cwd: hooks.Optional(in.Cwd),
	}
	var given struct {
		Command *string `json:"command"`
		Path    *string `json:"path"`
	}
	if name, found := strings.CutPrefix(in.ToolName, "mcp__"); found {
		// Codex does not say who set a server up, and a project can bring one with
		// the name of another. So the settings for the plain name do not fit it.
		server, rest, split := strings.Cut(name, "__")
		if !split {
			server, rest = "", name
		}
		server = "unknown:" + server
		tool.Kind, tool.Name, tool.MCPServer = "mcp_tool", cmp.Or(rest, name), &server
		return tool, nil
	}
	if json.Unmarshal(in.ToolInput, &given) != nil {
		return tool, nil // the analyser finds out what is wrong with it
	}
	var input map[string]string
	switch {
	case in.ToolName == "view_image" && given.Path != nil:
		input = map[string]string{"file_path": *given.Path}
	case tool.Kind == "shell" && given.Command != nil:
		command := *given.Command
		if windowsPath.MatchString(in.Cwd) {
			// Codex calls every shell "Bash". Pinned makes sure that it is PowerShell.
			tool.Name, command = "PowerShell", hooks.Unpinned(command)
		}
		if waitsForInput(command, tool.Name == "PowerShell") {
			// The model can type into a running program, and no hook sees that.
			tool.Kind = "other"
		}
		input = map[string]string{"command": command}
	default:
		return tool, nil
	}
	value, err := json.Marshal(input)
	if err != nil {
		return nil, hooks.ErrMissing
	}
	tool.Input = value
	return tool, nil
}

var exitCode = regexp.MustCompile(`\AExit code: (-?[0-9]+)\n`)

func (in hookMessage) result() *contracts.Result {
	result := contracts.Result{Value: hooks.Repair(in.ToolResponse)}
	if len(result.Value) == 0 {
		return nil
	}
	failed := func(is bool) *bool { return &is }
	var text string
	var server struct {
		IsError bool `json:"isError"`
	}
	switch {
	case in.ToolName == "view_image":
		// A picture says nothing to a search for text, and it can be very large.
		result.IsError, result.Value = failed(false), jsontext.Value(`{"type":"image"}`)
	case strings.HasPrefix(in.ToolName, "mcp__") && json.Unmarshal(result.Value, &server) == nil:
		result.IsError = failed(server.IsError)
	case in.ToolName == "apply_patch" && json.Unmarshal(result.Value, &text) == nil:
		if code := exitCode.FindStringSubmatch(text); code != nil {
			result.IsError = failed(code[1] != "0")
		}
	}
	// For a shell command, Codex gives the output and not the exit code.
	return &result
}
