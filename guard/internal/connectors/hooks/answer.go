package hooks

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/words"
)

// maxCleaned keeps an answer below the 10,000 characters that agents show.
const maxCleaned = 8000

const maxAddress = 500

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

// Offer returns what stands below the message about a stopped tool call: the
// cleaned version, when there is one. It is only for the person. The agent wrote
// this text, so one with signs that could hide or move something is left out.
func Offer(language string, verdict contracts.Verdict, tool *contracts.Tool) string {
	if verdict.Transform == nil || verdict.Transform.Target != "tool_input" {
		return ""
	}
	value := verdict.Transform.Value.Clone()
	if value.Compact() != nil {
		return ""
	}
	text := string(value)
	if tool != nil && tool.Kind == "shell" {
		var input struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(value, &input) != nil || input.Command == "" {
			return ""
		}
		text = strings.ReplaceAll(input.Command, "\r\n", "\n")
	}
	if utf8.RuneCountInString(text) > maxCleaned || gap.MatchString(text) || strings.ContainsFunc(text, func(r rune) bool {
		return r != '\n' && r != '\t' && unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
	}) {
		return ""
	}
	// The person has to see where the text of the agent starts and ends.
	return below(words.More(language).Cleaned, "| "+strings.ReplaceAll(text, "\n", "\n| "))
}

// gap is a hole that pushes the message of Pharos out of sight.
var gap = regexp.MustCompile(`\n(\s*\n){3}`)

func below(title, text string) string {
	return "\n\n" + title + "\n" + text
}

// Approval returns what stands below the message when the action waits for a yes
// on the server: the address of the request. It comes before an Offer.
func Approval(language string, verdict contracts.Verdict) string {
	approval := verdict.Approval
	if verdict.Decision != "deny" || approval == nil || approval.ApprovalID == nil || approval.URL == nil ||
		len(*approval.URL) > maxAddress || !address.MatchString(*approval.URL) {
		return ""
	}
	title := words.More(language).Requested
	if slices.Equal(approval.Approvers, []string{"self"}) {
		title = words.More(language).Confirm
	}
	return below(title, *approval.URL)
}

// address is a plain web address: no name or password before the host, and only the
// signs of RFC 3986. So nothing in it is hidden, and no other letter looks like one of
// them. The Python kit has the same rule.
var address = regexp.MustCompile(`^[Hh][Tt][Tt][Pp][Ss]?://([A-Za-z0-9._-]+|\[[0-9A-Fa-f:.]+\])(:[0-9]{1,5})?([/?#][A-Za-z0-9._~:/?#@!$&'()*+,;=%\[\]-]*)?$`)

// Print returns the reply as JSON, or nothing when it says nothing.
func (r Reply) Print() ([]byte, error) {
	if r == (Reply{}) {
		return nil, nil
	}
	return json.Marshal(r)
}

// BlockPrompt stops a message of the person and offers the cleaned version.
func BlockPrompt(language string, verdict contracts.Verdict) Reply {
	reply := Reply{Decision: "block", Reason: Sentence(verdict.Message)}
	if text, ok := Cleaned(verdict.Transform); ok {
		reply.Reason += below(words.More(language).Cleaned, text)
	}
	return reply
}
