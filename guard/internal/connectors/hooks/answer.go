package hooks

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// maxCleaned keeps an answer below the 10,000 characters that agents show.
const maxCleaned = 8000

// Reply is what a hook prints. Agents with command hooks share its form.
type Reply struct {
	Decision      string  `json:"decision,omitzero"`
	Reason        string  `json:"reason,omitzero"`
	SystemMessage string  `json:"systemMessage,omitzero"`
	Specific      *Detail `json:"hookSpecificOutput,omitzero"`
}

// Detail is the part for one event.
type Detail struct {
	Event          string         `json:"hookEventName"`
	Permission     string         `json:"permissionDecision,omitzero"`
	Reason         string         `json:"permissionDecisionReason,omitzero"`
	UpdatedInput   jsontext.Value `json:"updatedInput,omitzero"`
	SuppressPrompt bool           `json:"suppressOriginalPrompt,omitzero"`
}

// Note is for the agent.
func Note(verdict contracts.Verdict) string {
	if verdict.AgentNote != nil {
		return *verdict.AgentNote
	}
	return "Pharos stopped this action."
}

// Sentence is for the person.
func Sentence(message *contracts.Message) string {
	if message == nil {
		return ""
	}
	return strings.Join([]string{message.What, message.Why, message.Next}, " ")
}

// Cleaned returns a message without its secrets.
func Cleaned(transform *contracts.Transform) (string, bool) {
	if transform == nil || transform.Target != "content" {
		return "", false
	}
	var content contracts.Content
	if json.Unmarshal(transform.Value, &content) != nil || content.Text == "" || utf8.RuneCountInString(content.Text) > maxCleaned {
		return "", false
	}
	return content.Text, true
}

// Print returns the reply as JSON, or nothing when it says nothing.
func (r Reply) Print() ([]byte, error) {
	if r == (Reply{}) {
		return nil, nil
	}
	return json.Marshal(r)
}

// BlockPrompt stops a message of the person and offers the cleaned version.
func BlockPrompt(verdict contracts.Verdict) Reply {
	reply := Reply{Decision: "block", Reason: Sentence(verdict.Message)}
	if text, ok := Cleaned(verdict.Transform); ok {
		reply.Reason += "\n\nCleaned version:\n" + text
	}
	return reply
}
