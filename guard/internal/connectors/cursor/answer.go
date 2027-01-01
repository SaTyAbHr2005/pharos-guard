package cursor

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// reply is what a hook prints. It is always one JSON object, because no text at
// all counts as a failure.
type reply struct {
	Continue   *bool          `json:"continue,omitzero"`
	Permission string         `json:"permission,omitzero"`
	ForPerson  string         `json:"user_message,omitzero"`
	ForAgent   string         `json:"agent_message,omitzero"`
	Input      jsontext.Value `json:"updated_input,omitzero"`
}

// Quiet is the answer that says nothing. Pharos never answers "allow", because
// nobody knows if that skips the app's own question to the person.
var Quiet = []byte("{}")

// Unread is what the hook prints, together with an exit code, when it could not
// check a message at all.
var Unread = func() []byte {
	const why = "Pharos could not read this, so it stopped it."
	no := false
	text, err := json.Marshal(reply{Continue: &no, Permission: "deny", ForPerson: why, ForAgent: why})
	if err != nil {
		panic(err) // it is a fixed text
	}
	return text
}()

// Answer turns a verdict into what the hook prints. The hook before a tool cannot
// ask the person, so everything that needs a question is a plain no.
func Answer(message hooks.Message, verdict contracts.Verdict) ([]byte, error) {
	said := hooks.Sentence(verdict.Message)
	switch message.Event {
	case preTool:
		if verdict.Decision != "allow" && (verdict.Decision != "transform" || verdict.Transform == nil) {
			approval := hooks.Approval(message.Language, verdict)
			return json.Marshal(reply{
				Permission: "deny",
				ForAgent:   strings.TrimSpace(hooks.Note(verdict)+" "+said) + approval,
				// Only the person sees a cleaned version.
				ForPerson: said + approval + hooks.Offer(message.Language, verdict, message.Action.Tool),
			})
		}
		input, err := inputFor(*message.Action.Tool, verdict.Transform)
		if err != nil {
			return nil, err
		}
		// The page promises to show this text only with a no. It does no harm here.
		return json.Marshal(reply{ForPerson: said, Input: input})
	case prompt:
		goesOn := verdict.Decision == "allow"
		out := reply{Continue: &goesOn, ForPerson: said}
		if !goesOn {
			if out.ForPerson = hooks.BlockPrompt(message.Language, verdict).Reason; out.ForPerson == "" {
				out.ForPerson = hooks.Note(verdict)
			}
		}
		return json.Marshal(out)
	}
	return Quiet, nil
}

// inputFor returns the input that Cursor has to use instead, or nothing.
func inputFor(tool contracts.Tool, transform *contracts.Transform) (jsontext.Value, error) {
	value, powershell := tool.Input, tool.Kind == "shell" && tool.Name == "PowerShell"
	if transform != nil {
		value = transform.Value
	} else if !powershell {
		return nil, nil
	}
	var input map[string]jsontext.Value
	if err := json.Unmarshal(value, &input, jsontext.AllowInvalidUTF8(true)); err != nil {
		return nil, err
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
	case tool.Name == grepTool:
		if place, there := input["path"]; there {
			delete(input, "path")
			input["file_path"] = place
		}
	case tool.Name == taskTool:
		delete(input, added)
	}
	return json.Marshal(input, json.Deterministic(true), jsontext.AllowInvalidUTF8(true))
}
