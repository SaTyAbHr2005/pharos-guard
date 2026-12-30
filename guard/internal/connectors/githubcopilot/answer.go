package githubcopilot

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// reply is what a hook prints. It is always one JSON text: anything next to a
// decision makes Copilot drop the decision and run the tool.
type reply struct {
	Permission string         `json:"permissionDecision,omitzero"`
	Reason     string         `json:"permissionDecisionReason,omitzero"`
	Args       jsontext.Value `json:"modifiedArgs,omitzero"`
	Decision   string         `json:"decision,omitzero"`
	Why        string         `json:"reason,omitzero"`
	Type       string         `json:"type,omitzero"`
	Message    string         `json:"message,omitzero"`
}

// Answer turns a verdict into what the hook prints. Nothing means that Copilot
// goes on as usual, with its own question to the person.
func Answer(message hooks.Message, verdict contracts.Verdict) ([]byte, error) {
	said := hooks.Sentence(verdict.Message)
	changed := verdict.Decision == "transform" && verdict.Transform != nil && verdict.Transform.Target == "tool_input"
	var out reply
	switch {
	case message.Event == prompt && verdict.Decision != "allow":
		blocked := hooks.BlockPrompt(message.Language, verdict)
		// Without a text, Copilot could take it for no answer.
		out = reply{Decision: "block", Why: blocked.Reason}
		if out.Why == "" {
			out.Why = hooks.Note(verdict)
		}
	case message.Event == preTool && changed:
		// Without a decision, the changed call still goes through Copilot's own question.
		out = reply{Args: verdict.Transform.Value}
		if message.Action.Tool.Name == "apply_patch" {
			return nil, hooks.ErrMissing // its input is no object, so it cannot be changed
		}
	case message.Event == preTool && verdict.Decision != "allow" && asksPerson(verdict) && said != "":
		out = reply{Permission: "ask", Reason: said}
	case message.Event == preTool && verdict.Decision != "allow":
		// The person sees the reason too. So does the agent, and the cleaned version is
		// not for it.
		out = reply{Permission: "deny", Reason: hooks.Note(verdict)}
		if said != "" {
			out.Reason += " " + said
		}
		out.Reason += hooks.Approval(message.Language, verdict)
	case message.Event == sessionEnd || said == "":
		return nil, nil
	default:
		out = reply{Type: "progress", Message: said}
	}
	return json.Marshal(out)
}

// Unread is what the hook prints, together with an exit code, when it could not
// check a message at all. The code stops a tool but no message of the person.
var Unread = func() []byte {
	const why = "Pharos could not read this, so it stopped it."
	text, err := json.Marshal(reply{Permission: "deny", Reason: why, Decision: "block", Why: why})
	if err != nil {
		panic(err) // it is a fixed text
	}
	return text
}()

// asksPerson says whether the person at the keyboard may confirm. A request on
// the server is answered there: a yes here would run the action without it.
func asksPerson(verdict contracts.Verdict) bool {
	return verdict.Approval != nil && verdict.Approval.ApprovalID == nil &&
		len(verdict.Approval.Approvers) == 1 && verdict.Approval.Approvers[0] == "self"
}

// ExitCode returns the code that the hook ends with after this answer. A no has
// a code that stops the tool even when the text gets lost.
func ExitCode(answer []byte) int {
	var out reply
	if json.Unmarshal(answer, &out) == nil && out.Permission == "deny" {
		return 2
	}
	return 0
}
