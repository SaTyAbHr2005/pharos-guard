// Package grokbuild connects Pharos to the terminal program of Grok Build. It
// turns the messages of its hooks into actions and verdicts into its answers. It
// never decides. The facts it relies on are in docs/connectors.md, section 9.
package grokbuild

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
const ID = "grok_build"

var vendor = hooks.Vendor{Name: "xai", Connector: ID}

// hookMessage holds the fields that Pharos uses. All others are ignored.
type hookMessage struct {
	Event      string         `json:"hook_event_name"`
	SessionID  string         `json:"session_id"`
	Time       string         `json:"timestamp"`
	Cwd        string         `json:"cwd"`
	Transcript string         `json:"transcript_path"`
	Source     string         `json:"source"`
	PromptID   string         `json:"promptId"`
	Prompt     *string        `json:"prompt"`
	AgentID    string         `json:"agent_id"`
	AgentType  string         `json:"agent_type"`
	ToolName   string         `json:"tool_name"`
	ToolInput  jsontext.Value `json:"tool_input"`
	Cut        *bool          `json:"toolInputTruncated"`
	ToolUseID  string         `json:"tool_use_id"`
	Response   jsontext.Value `json:"tool_response"`
	Error      *string        `json:"error"`
	DurationMS *float64       `json:"durationMs"`
}

const (
	preTool    = "PreToolUse"
	postTool   = "PostToolUse"
	toolFailed = "PostToolUseFailure"
	prompt     = "UserPromptSubmit"
	// It leads to no action. It only says to which session a sub-agent belongs.
	agentStart = "SubagentStart"
)

var checkpoints = map[string]string{
	"SessionStart": "agent_startup", "SessionEnd": "agent_shutdown", prompt: "input",
	preTool: "pre_tool_call", postTool: "post_tool_call", toolFailed: "post_tool_call",
}

// Sent says whether Grok Build sent this message. It also starts the hooks in the
// settings of Claude Code, and then another connector gets its message.
func Sent(data []byte) bool {
	if os.Getenv("GROK_HOOK_EVENT") == "" {
		return false
	}
	var in struct {
		Own   string `json:"hookEventName"`
		Place string `json:"workspaceRoot"`
	}
	return hooks.Unmarshal(data, &in) == nil && in.Own != "" && in.Place != ""
}

// Read turns a hook message into an action. deviceID may be empty. An error
// means that the message cannot be read, so the action must not go ahead.
func Read(data []byte, deviceID string, now time.Time) (hooks.Message, error) {
	var in hookMessage
	if err := hooks.Unmarshal(data, &in); err != nil {
		return hooks.Message{}, err
	}
	if in.Event == agentStart {
		return hooks.Message{Event: in.Event}, in.keepMain()
	}
	checkpoint, known := checkpoints[in.Event]
	if !known {
		return hooks.Message{}, hooks.ErrEvent
	}
	from := hooks.Origin{Session: in.SessionID, Tool: in.ToolUseID, Turn: in.PromptID, Version: version()}
	if in.AgentType != "" {
		if checkpoint != "pre_tool_call" && checkpoint != "post_tool_call" {
			return hooks.Message{Event: in.Event}, nil // the main agent wrote it, and Pharos has seen that call
		}
		from.SubAgent = in.SessionID
		if from.Session = mainOf(in.SessionID); from.Session == "" {
			// What it reads would count for nobody, so it may do nothing.
			return hooks.Message{}, hooks.ErrMissing
		}
		if from.Tool != "" {
			from.Tool = in.SessionID + " " + from.Tool // two sub-agents can use the same ID
		}
	} else if in.Event == "SessionStart" && in.Source == "load" {
		from.Parent = in.origin()
	}
	action, err := vendor.NewAction(checkpoint, deviceID, in.when(now), from)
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
		if in.Event == preTool && (in.Cut == nil || *in.Cut) {
			return hooks.Message{}, hooks.ErrMissing // a part of a very long input is missing
		}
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

// when returns the time of the event. Two hooks that hear about the same event
// get the same time, so the edge can see that it is one.
func (in hookMessage) when(now time.Time) time.Time {
	at, err := time.Parse(time.RFC3339Nano, in.Time)
	if err != nil || at.Sub(now).Abs() > time.Hour {
		return now
	}
	return at
}

// ownFolder is the folder of Pharos. Tests have another one.
var ownFolder = local.Folder

// keepMain remembers to which session a sub-agent belongs. Its other messages
// do not say that. The agent that started it can be a sub-agent as well.
func (in hookMessage) keepMain() error {
	folder, err := ownFolder()
	if err != nil {
		return err
	}
	if in.AgentID == in.SessionID {
		return hooks.ErrMissing
	}
	return local.KeepMain(folder, in.AgentID, cmp.Or(mainOf(in.SessionID), in.SessionID))
}

func mainOf(agent string) string {
	folder, err := ownFolder()
	if err != nil {
		return ""
	}
	return local.MainOf(folder, agent)
}

const maxSummary = 1 << 20

// origin returns the session that this one was copied from, or nothing. The copy
// has a new ID. When nobody can tell, a parent that Pharos never saw makes the
// edge careful.
func (in hookMessage) origin() string {
	var note struct {
		Info struct {
			ID string `json:"id"`
		} `json:"info"`
		Parent string `json:"parent_session_id"`
	}
	text := hooks.Head(filepath.Join(filepath.Dir(in.Transcript), "summary.json"), maxSummary)
	if in.Transcript == "" || json.Unmarshal(text, &note, jsontext.AllowInvalidUTF8(true)) != nil || note.Info.ID != in.SessionID {
		return "the unknown origin of " + in.SessionID
	}
	return note.Parent
}

// home returns the folder of Grok Build for the current person.
func home() (string, error) {
	if folder := os.Getenv("GROK_HOME"); folder != "" {
		return folder, nil
	}
	folder, err := os.UserHomeDir()
	return filepath.Join(folder, ".grok"), err
}

var versionText = regexp.MustCompile(`\A[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}`)

// version returns the version that wrote into the folder last. No message names it.
func version() string {
	folder, err := home()
	if err != nil {
		return ""
	}
	return versionText.FindString(string(hooks.Head(filepath.Join(folder, ".metadata_version"), 100)))
}

// lineRange is what can follow the name of a file: @a.txt:10-20.
var lineRange = regexp.MustCompile(`(@[^\s"]+?):[0-9]+(?:-[0-9]+)?([^\w]|$)`)

// mentions returns the files that a text names with @. Grok Build adds their
// content without a tool call, also in the task of a sub-agent.
func mentions(text, cwd string) []string {
	text = strings.ReplaceAll(text, "@!", "@") // with the sign, hidden files are meant too
	return hooks.Mentions(text+"\n"+lineRange.ReplaceAllString(text, "$1 $2"), cwd)
}

var kinds = map[string]string{
	"run_terminal_command": "shell", "monitor": "shell",
	readFile: "file_read", "write": "file_write", "search_replace": "file_write",
	"grep": "file_search", listDir: "file_search", "web_fetch": "web_fetch", "web_search": "web_search",
	// Each tool call of a sub-agent comes to Pharos by itself.
	spawn: "sub_agent",
}

const (
	spawn    = "spawn_subagent"
	readFile = "read_file"
	listDir  = "list_dir"
)

// Harmless lists tools that only wait, talk to the person, keep notes for the
// agent or list names. They touch no data that Pharos protects.
var Harmless = []string{
	"ask_user_question", "enter_plan_mode", "exit_plan_mode", "get_command_or_subagent_output",
	"kill_command_or_subagent", "scheduler_delete", "scheduler_list", "search_tool", "todo_write",
}

var windowsPath = regexp.MustCompile(`^(?:[A-Za-z]:|\\\\)`)

func (in hookMessage) tool() (*contracts.Tool, error) {
	if err := hooks.CheckName(in.ToolName); err != nil {
		return nil, err
	}
	var input map[string]jsontext.Value
	if in.ToolInput.Kind() != '{' || json.Unmarshal(in.ToolInput, &input, jsontext.AllowInvalidUTF8(true)) != nil {
		return nil, hooks.ErrMissing
	}
	tool := &contracts.Tool{
		Kind: cmp.Or(kinds[in.ToolName], "other"), Name: in.ToolName, VendorCallID: hooks.Optional(in.ToolUseID),
		Input: in.ToolInput, Cwd: hooks.Optional(in.Cwd),
	}
	if server, name, found := strings.Cut(in.ToolName, "__"); found {
		// The input names the tool again, next to what the server gets.
		var again string
		if json.Unmarshal(input["tool_name"], &again) != nil || again != in.ToolName || input["tool_input"].Kind() != '{' {
			return nil, hooks.ErrMissing
		}
		// Grok Build does not say who set a server up, and a project can bring one with
		// the name of another. So the settings for the plain name do not fit it.
		server = "unknown:" + server
		tool.Kind, tool.Name, tool.MCPServer, tool.Input = "mcp_tool", cmp.Or(name, in.ToolName), &server, input["tool_input"]
		return tool, nil
	}
	text := func(name string) string {
		var found string
		if json.Unmarshal(input[name], &found) != nil {
			return ""
		}
		return found
	}
	rename := func(from, to string) error {
		if _, both := input[to]; both {
			return hooks.ErrMissing // nobody knows which one counts
		}
		if value, there := input[from]; there {
			delete(input, from)
			input[to] = value
		}
		return nil
	}
	var err error
	switch {
	case tool.Kind == "shell":
		tool.Name = "Bash"
		if windowsPath.MatchString(in.Cwd) {
			// Pinned makes sure that it is PowerShell.
			tool.Name = "PowerShell"
			if command, err := json.Marshal(hooks.Unpinned(text("command"))); err == nil && input["command"].Kind() == '"' {
				input["command"] = command
			}
		}
		if value, there := input["cwd"]; there && value.Kind() != 'n' {
			return nil, hooks.ErrMissing // the tool had no such field when it was tested
		}
	case in.ToolName == readFile:
		err = rename("target_file", "file_path")
	case in.ToolName == listDir:
		err = rename("target_directory", "path")
	case in.ToolName == spawn:
		cwd := in.Cwd
		if other := text("cwd"); windowsPath.MatchString(other) || strings.HasPrefix(other, "/") {
			cwd = other
		} else if other != "" {
			cwd += "/" + other
		}
		found := mentions(text("prompt"), cwd)
		if len(found) == 0 {
			return tool, nil
		} else if len(found) == hooks.MaxMentions {
			return nil, hooks.ErrMissing // there can be more
		}
		// The sub-agent gets the content of these files at once.
		value, err := json.Marshal(found)
		if err != nil {
			return nil, hooks.ErrMissing
		}
		tool.Kind, input[added] = "file_search", value
	default:
		return tool, nil
	}
	if err != nil {
		return nil, err
	}
	value, err := json.Marshal(input, json.Deterministic(true), jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return nil, hooks.ErrMissing
	}
	tool.Input = value
	return tool, nil
}

// added is a field that only Pharos puts into an input.
const added = "paths"

func (in hookMessage) result() *contracts.Result {
	is := func(failed bool) *bool { return &failed }
	result := contracts.Result{IsError: is(false)}
	if in.DurationMS != nil && *in.DurationMS >= 0 && *in.DurationMS < 1<<53 {
		duration := int64(*in.DurationMS)
		result.DurationMS = &duration
	}
	var value any
	if in.Event == toolFailed {
		if in.Error == nil {
			return nil
		}
		result.IsError, value = is(true), *in.Error
	} else if len(in.Response) == 0 || json.Unmarshal(in.Response, &value, jsontext.AllowInvalidUTF8(true)) != nil {
		return nil // the edge then expects the worst
	}
	if found, ok := value.(map[string]any); ok && found["type"] != "MCP" {
		value = texts(found)
		shown, there := found["output_for_prompt"].(string)
		if there {
			value = shown // the rest says the same again
		}
		if kinds[in.ToolName] == "shell" {
			result.IsError = nil // it still runs, or nobody knows
			if code, ok := found["exit_code"].(float64); ok {
				result.IsError = is(code != 0)
			}
		}
	}
	data, err := json.Marshal(value, json.Deterministic(true), jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return nil
	}
	result.Value = data
	return &result
}

// texts turns lists of bytes into text. Grok Build writes the output of some tools
// in this way, and nobody could find a password in it.
func texts(value any) any {
	switch value := value.(type) {
	case map[string]any:
		for name, one := range value {
			value[name] = texts(one)
		}
	case []any:
		bytes := make([]byte, 0, len(value))
		for i, one := range value {
			if sign, ok := one.(float64); ok && sign >= 0 && sign <= 255 && sign == float64(byte(sign)) {
				bytes = append(bytes, byte(sign))
			}
			value[i] = texts(one)
		}
		if len(value) > 0 && len(bytes) == len(value) {
			return strings.ToValidUTF8(string(bytes), "\uFFFD")
		}
	}
	return value
}
