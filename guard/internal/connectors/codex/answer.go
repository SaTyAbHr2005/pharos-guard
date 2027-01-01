package codex

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// Answer turns a verdict into what the hook prints. Nothing means that Codex
// goes on as usual. It has no way to ask the person from a hook, so everything
// that needs a question is a plain no.
func Answer(message hooks.Message, verdict contracts.Verdict) ([]byte, error) {
	out := hooks.Reply{SystemMessage: hooks.Sentence(verdict.Message)}
	denied := verdict.Decision != "allow" && (verdict.Decision != "transform" || verdict.Transform == nil)
	switch message.Event {
	case "PreToolUse":
		if denied {
			// Not every kind of session shows the text for the person, so the agent
			// gets it as well and can pass it on.
			reason := hooks.Note(verdict)
			if out.SystemMessage != "" {
				reason += " " + out.SystemMessage
			}
			// The agent may read the address of the request as well. Only a person who
			// signs in can open it, and Pharos takes no yes from a device.
			approval := hooks.Approval(message.Language, verdict)
			reason += approval
			out.SystemMessage += approval
			out.SystemMessage += hooks.Offer(message.Language, verdict, message.Action.Tool) // only for the person
			out.Specific = &hooks.Detail{Event: message.Event, Permission: "deny", Reason: reason}
			break
		}
		input, err := changed(*message.Action.Tool, verdict.Transform)
		if err != nil {
			return nil, err
		}
		if input != nil {
			// Codex takes a changed input only together with "allow". That is no
			// permission: its own question to the person still comes, with the
			// changed command (docs/connectors.md, section 4).
			out.Specific = &hooks.Detail{Event: message.Event, Permission: "allow", UpdatedInput: input}
		}
	case "UserPromptSubmit":
		if verdict.Decision != "allow" {
			out = hooks.BlockPrompt(message.Language, verdict)
		}
	case "SessionEnd":
		return nil, nil // nobody sees it
	}
	return out.Print()
}

// changed returns the input that Codex has to use instead, or nothing.
func changed(tool contracts.Tool, transform *contracts.Transform) (jsontext.Value, error) {
	input := tool.Input
	if transform != nil {
		input = transform.Value
	}
	if tool.Kind != "shell" || tool.Name != "PowerShell" {
		if transform == nil {
			return nil, nil
		}
		return input, nil
	}
	var given struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(input, &given); err != nil {
		return nil, err
	}
	command := hooks.Pinned(given.Command)
	if command == given.Command && transform == nil {
		return nil, nil
	}
	return json.Marshal(map[string]string{"command": command})
}
