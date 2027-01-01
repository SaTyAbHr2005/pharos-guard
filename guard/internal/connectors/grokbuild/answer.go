package grokbuild

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// Answer turns a verdict into what the hook prints. Nothing means that Grok Build
// goes on as usual, with its own question to the person.
func Answer(message hooks.Message, verdict contracts.Verdict) ([]byte, error) {
	out := hooks.Reply{SystemMessage: hooks.Sentence(verdict.Message)}
	switch message.Event {
	case preTool:
		changes := verdict.Decision == "transform" && verdict.Transform != nil && verdict.Transform.Target == "tool_input"
		asks := verdict.Decision != "allow" && !changes && asksPerson(verdict) && out.SystemMessage != ""
		if verdict.Decision != "allow" && !changes && !asks {
			// Without a terminal, only the agent hears the reason. It can pass it on.
			approval := hooks.Approval(message.Language, verdict)
			reason := strings.TrimSpace(hooks.Note(verdict)+" "+out.SystemMessage) + approval
			out.SystemMessage += approval + hooks.Offer(message.Language, verdict, message.Action.Tool) // only for the person
			out.Specific = &hooks.Detail{Event: message.Event, Permission: "deny", Reason: reason}
			break
		}
		input, err := inputFor(*message.Action.Tool, verdict.Transform)
		if err != nil {
			return nil, err
		}
		if asks {
			out = hooks.Reply{Specific: &hooks.Detail{Event: message.Event, Permission: "ask", Reason: out.SystemMessage, UpdatedInput: input}}
		} else if input != nil {
			// Without a decision, the changed call still goes through the question of
			// Grok Build.
			out.Specific = &hooks.Detail{Event: message.Event, UpdatedInput: input}
		}
	case prompt:
		if verdict.Decision != "allow" {
			out = hooks.BlockPrompt(message.Language, verdict)
			if out.Reason == "" {
				out.Reason = hooks.Note(verdict)
			}
		}
	case "SessionEnd":
		return nil, nil // nobody sees it
	}
	return out.Print()
}

// asksPerson says whether the person at the keyboard may confirm. A request on
// the server is answered there: a yes here would run the action without it.
func asksPerson(verdict contracts.Verdict) bool {
	return verdict.Approval != nil && verdict.Approval.ApprovalID == nil &&
		len(verdict.Approval.Approvers) == 1 && verdict.Approval.Approvers[0] == "self"
}

// inputFor returns the input that Grok Build has to use instead, or nothing. It
// undoes what tool did with the names.
func inputFor(tool contracts.Tool, transform *contracts.Transform) (jsontext.Value, error) {
	value, powershell := tool.Input, tool.Kind == "shell" && tool.Name == "PowerShell"
	if transform != nil {
		value = transform.Value
	} else if !powershell {
		return nil, nil
	}
	if tool.Kind == "mcp_tool" {
		name := strings.TrimPrefix(*tool.MCPServer, "unknown:") + "__" + tool.Name
		return json.Marshal(map[string]any{"tool_name": name, "tool_input": value}, json.Deterministic(true))
	}
	var input map[string]jsontext.Value
	if err := json.Unmarshal(value, &input, jsontext.AllowInvalidUTF8(true)); err != nil {
		return nil, err
	}
	rename := func(from, to string) {
		if value, there := input[from]; there {
			delete(input, from)
			input[to] = value
		}
	}
	switch {
	case powershell:
		var command string
		if err := json.Unmarshal(input["command"], &command); err != nil {
			return nil, err
		}
		pinned, err := json.Marshal(hooks.Pinned(command))
		if err != nil {
			return nil, err
		}
		input["command"] = pinned
	case tool.Name == readFile:
		rename("file_path", "target_file")
	case tool.Name == listDir:
		rename("path", "target_directory")
	case tool.Name == spawn:
		delete(input, added)
	}
	return json.Marshal(input, json.Deterministic(true), jsontext.AllowInvalidUTF8(true))
}
