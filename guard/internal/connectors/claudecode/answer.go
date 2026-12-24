package claudecode

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// maxCleaned keeps the answer below the 10,000 characters that Claude Code shows.
const maxCleaned = 8000

type answer struct {
	Decision      string  `json:"decision,omitzero"`
	Reason        string  `json:"reason,omitzero"`
	SystemMessage string  `json:"systemMessage,omitzero"`
	Specific      *detail `json:"hookSpecificOutput,omitzero"`
}

type detail struct {
	Event          string         `json:"hookEventName"`
	Permission     string         `json:"permissionDecision,omitzero"`
	Reason         string         `json:"permissionDecisionReason,omitzero"`
	UpdatedInput   jsontext.Value `json:"updatedInput,omitzero"`
	SuppressPrompt bool           `json:"suppressOriginalPrompt,omitzero"`
}

// Answer turns a verdict into what the hook prints. Nothing means that Claude
// Code goes on as usual, with its own questions to the person. Pharos never
// answers "allow", because that would skip those questions.
func Answer(event string, verdict contracts.Verdict) ([]byte, error) {
	out := answer{SystemMessage: sentence(verdict.Message)}
	denied := verdict.Decision != "allow" && verdict.Decision != "transform"
	switch event {
	case "PreToolUse", "PreSkillShellCommand":
		switch {
		case verdict.Decision == "transform" && verdict.Transform != nil && event == "PreToolUse":
			// Without a decision, the changed command still goes through the
			// person's own permission rules.
			out.Specific = &detail{Event: event, UpdatedInput: verdict.Transform.Value}
		case denied && asksPerson(event, verdict):
			// The question itself shows the text.
			out = answer{Specific: &detail{Event: event, Permission: "ask", Reason: out.SystemMessage}}
		case denied || verdict.Decision == "transform":
			out.Specific = &detail{Event: event, Permission: "deny", Reason: note(verdict)}
		}
	case "UserPromptSubmit":
		if denied || verdict.Decision == "transform" {
			out.Decision, out.Reason, out.SystemMessage = "block", out.SystemMessage, ""
			if text, ok := cleaned(verdict.Transform); ok {
				out.Reason += "\n\nCleaned version:\n" + text
			}
			// The message must not show the password again.
			out.Specific = &detail{Event: event, SuppressPrompt: true}
		}
	case "SessionEnd":
		return nil, nil // nobody sees it
	}
	if out == (answer{}) {
		return nil, nil
	}
	return json.Marshal(out)
}

// asksPerson says whether the person at the keyboard may confirm. While a skill
// loads, Claude Code cannot ask.
func asksPerson(event string, verdict contracts.Verdict) bool {
	return event == "PreToolUse" && verdict.Approval != nil &&
		len(verdict.Approval.Approvers) == 1 && verdict.Approval.Approvers[0] == "self"
}

func note(verdict contracts.Verdict) string {
	if verdict.AgentNote != nil {
		return *verdict.AgentNote
	}
	return "Pharos stopped this action."
}

func sentence(message *contracts.Message) string {
	if message == nil {
		return ""
	}
	return strings.Join([]string{message.What, message.Why, message.Next}, " ")
}

func cleaned(transform *contracts.Transform) (string, bool) {
	if transform == nil || transform.Target != "content" {
		return "", false
	}
	var content contracts.Content
	if json.Unmarshal(transform.Value, &content) != nil || content.Text == "" || utf8.RuneCountInString(content.Text) > maxCleaned {
		return "", false
	}
	return content.Text, true
}
