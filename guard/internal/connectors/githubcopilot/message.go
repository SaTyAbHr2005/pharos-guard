// Package githubcopilot connects Pharos to GitHub Copilot CLI. It turns the
// messages of its hooks into actions and verdicts into its answers. It never
// decides. The facts it relies on are in docs/connectors.md, section 9.
package githubcopilot

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

// ID is the name of this connector.
const ID = "github_copilot"

var vendor = hooks.Vendor{Name: "github", Connector: ID}

// hookMessage holds the fields that Pharos uses. All others are ignored.
type hookMessage struct {
	SessionID  string         `json:"sessionId"`
	Cwd        string         `json:"cwd"`
	AgentID    string         `json:"agentId"`
	ParentID   string         `json:"parentAgentId"`
	AgentName  *string        `json:"agentName"`
	Transcript string         `json:"transcriptPath"`
	Source     *string        `json:"source"`
	Reason     *string        `json:"reason"`
	Prompt     *string        `json:"prompt"`
	ToolName   *string        `json:"toolName"`
	ToolArgs   jsontext.Value `json:"toolArgs"`
	CallID     string         `json:"toolCallId"`
	Result     jsontext.Value `json:"toolResult"`
	Error      jsontext.Value `json:"error"`
}

// The names of the events, as they are in the file with the hooks.
const (
	sessionStart = "sessionStart"
	sessionEnd   = "sessionEnd"
	prompt       = "userPromptSubmitted"
	preTool      = "preToolUse"
	postTool     = "postToolUse"
	toolFailed   = "postToolUseFailure"
	// It leads to no action. It only says to which session a sub-agent belongs.
	agentStart = "subagentStart"
)

var checkpoints = map[string]string{
	sessionStart: "agent_startup", sessionEnd: "agent_shutdown", prompt: "input",
	preTool: "pre_tool_call", postTool: "post_tool_call", toolFailed: "post_tool_call",
}

// event finds out what a message is about, because Copilot does not say it.
func (in hookMessage) event() string {
	there := func(value jsontext.Value) bool { return len(value) > 0 && value.Kind() != 'n' }
	switch {
	case in.ToolName != nil && there(in.Result):
		return postTool
	case in.ToolName != nil && there(in.Error):
		return toolFailed
	case in.ToolName != nil:
		return preTool
	case in.Prompt != nil:
		return prompt
	case in.Source != nil:
		return sessionStart
	case in.Reason != nil:
		return sessionEnd
	case in.AgentName != nil && in.Transcript != "":
		return agentStart
	}
	return ""
}

var versionText = regexp.MustCompile(`\A[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}`)

// Read turns a hook message into an action. deviceID may be empty. An error
// means that the message cannot be read, so the action must not go ahead.
func Read(data []byte, deviceID string, now time.Time) (hooks.Message, error) {
	var in hookMessage
	if err := hooks.Unmarshal(data, &in); err != nil {
		return hooks.Message{}, err
	}
	event := in.event()
	if event == "" {
		return hooks.Message{}, hooks.ErrEvent
	}
	if event == agentStart {
		return hooks.Message{Event: event}, in.keepMain()
	}
	from := hooks.Origin{Session: in.SessionID, Tool: in.CallID, Version: versionText.FindString(os.Getenv("COPILOT_CLI_BINARY_VERSION"))}
	if in.AgentID != "" {
		if in.SessionID == "" || in.ParentID == "" {
			return hooks.Message{}, hooks.ErrMissing
		}
		if event == prompt {
			return hooks.Message{Event: event}, nil // the main agent wrote it, and Pharos has seen that call
		}
		from.SubAgent = in.AgentID
		if from.Session = in.main(); from.Session == "" {
			// What it reads would count for nobody, so it may do nothing.
			return hooks.Message{}, hooks.ErrMissing
		}
	}
	action, err := vendor.NewAction(checkpoints[event], deviceID, now, from)
	if err != nil {
		return hooks.Message{}, err
	}
	switch event {
	case prompt:
		// Copilot only lists the files that a message names. The model has to read
		// them with a tool, where Pharos sees it.
		action.Content = &contracts.Content{Role: "user", Text: *in.Prompt, Mentions: []string{}}
	case preTool, postTool, toolFailed:
		if action.Tool, err = in.tool(); err != nil {
			return hooks.Message{}, err
		}
		if event != preTool {
			action.Result = in.result(event)
		}
	}
	hooks.Fit(action)
	return hooks.Message{Event: event, Action: action}, nil
}

// ownFolder is the folder of Pharos. Tests have another one.
var ownFolder = local.Folder

// keepMain remembers to which session a sub-agent belongs. Its other messages only
// name the agent that started it, and that can be a sub-agent as well. The file of
// the conversation is in a folder with the name of the main session.
func (in hookMessage) keepMain() error {
	folder, err := ownFolder()
	if err != nil {
		return err
	}
	parts := strings.FieldsFunc(in.Transcript, func(sign rune) bool { return sign == '/' || sign == '\\' })
	if len(parts) < 2 {
		return hooks.ErrMissing
	}
	return local.KeepMain(folder, in.AgentID, parts[len(parts)-2])
}

// main returns the session that a sub-agent belongs to, or nothing.
func (in hookMessage) main() string {
	if folder, err := ownFolder(); err == nil {
		if session := local.MainOf(folder, in.AgentID); session != "" {
			return session
		}
	}
	// Pharos did not see how it started. Only a main session has a folder.
	folder, err := home()
	if err != nil || !plainID.MatchString(in.ParentID) {
		return ""
	}
	if info, err := os.Stat(filepath.Join(folder, "session-state", in.ParentID)); err != nil || !info.IsDir() {
		return ""
	}
	return in.ParentID
}

var plainID = regexp.MustCompile(`\A[A-Za-z0-9-]{8,64}\z`)

var kinds = map[string]string{
	"powershell": "shell", "bash": "shell",
	"view": "file_read", "create": "file_write", "edit": "file_write", "apply_patch": "file_write",
	"grep": "file_search", "rg": "file_search", "glob": "file_search",
	"web_fetch": "web_fetch",
	// Each tool call of a sub-agent comes to Pharos by itself.
	"task": "sub_agent", "write_agent": "sub_agent",
}

// Harmless lists tools that only wait, talk to the person, keep notes for the
// agent or list names. They touch no data that Pharos protects.
var Harmless = []string{
	"ask_user", "fetch_copilot_cli_documentation", "list_agents", "list_bash", "list_powershell", "read_agent",
	"read_bash", "read_powershell", "skill", "sql", "stop_bash", "stop_powershell", "update_todo",
}

func (in hookMessage) tool() (*contracts.Tool, error) {
	name := *in.ToolName
	if err := hooks.CheckName(name); err != nil {
		return nil, err
	}
	tool := &contracts.Tool{
		Kind: cmp.Or(kinds[name], "other"), Name: name, VendorCallID: hooks.Optional(in.CallID),
		Input: in.ToolArgs, Cwd: hooks.Optional(in.Cwd),
	}
	if strings.Contains(name, "-") {
		// Nobody can say where the name of the server ends, or who set it up.
		server := "unknown:"
		tool.Kind, tool.MCPServer = "mcp_tool", &server
	}
	var patch string
	if name == "apply_patch" && json.Unmarshal(in.ToolArgs, &patch) == nil {
		input, err := json.Marshal(map[string]string{"command": patch})
		if err != nil {
			return nil, hooks.ErrMissing
		}
		tool.Input = input
	}
	if tool.Input.Kind() != '{' {
		return nil, hooks.ErrMissing
	}
	return tool, nil
}

var exitCode = regexp.MustCompile(`<shellId: [^\n<>]{1,200} completed with exit code (-?[0-9]{1,10})>\s*\z`)

func (in hookMessage) result(event string) *contracts.Result {
	is := func(failed bool) *bool { return &failed }
	if event == toolFailed {
		if value := hooks.Repair(in.Error); len(value) > 0 {
			return &contracts.Result{IsError: is(true), Value: value}
		}
		return nil
	}
	var found struct {
		Text *string `json:"textResultForLlm"`
	}
	if json.Unmarshal(in.Result, &found, jsontext.AllowInvalidUTF8(true)) != nil || found.Text == nil {
		return nil // the edge then expects the worst
	}
	value, err := json.Marshal(*found.Text, jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return nil
	}
	result := contracts.Result{IsError: is(false), Value: value}
	if kinds[*in.ToolName] == "shell" {
		result.IsError = nil // it still runs, or nobody knows
		if code := exitCode.FindStringSubmatch(*found.Text); code != nil {
			result.IsError = is(code[1] != "0")
		}
	}
	return &result
}
