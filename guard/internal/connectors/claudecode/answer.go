package claudecode

import (
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// Answer turns a verdict into what the hook prints. Nothing means that Claude
// Code goes on as usual, with its own questions to the person. Pharos never
// answers "allow", because that would skip those questions.
func Answer(message hooks.Message, verdict contracts.Verdict) ([]byte, error) {
	event := message.Event
	out := hooks.Reply{SystemMessage: hooks.Sentence(verdict.Message)}
	denied := verdict.Decision != "allow" && verdict.Decision != "transform"
	switch event {
	case "PreToolUse", "PreSkillShellCommand":
		offer := "" // for the person, never for the agent
		if message.Action != nil {
			offer = hooks.Offer(message.Language, verdict, message.Action.Tool)
		}
		switch {
		case verdict.Decision == "transform" && verdict.Transform != nil && event == "PreToolUse":
			// Without a decision, the changed command still goes through the
			// person's own permission rules.
			out.Specific = &hooks.Detail{Event: event, UpdatedInput: verdict.Transform.Value}
		case denied && asksPerson(event, verdict):
			// The question itself shows the text. It shows no cleaned version, because
			// a yes runs the first one.
			out = hooks.Reply{Specific: &hooks.Detail{Event: event, Permission: "ask", Reason: out.SystemMessage}}
		case denied || verdict.Decision == "transform":
			out.SystemMessage += hooks.Approval(message.Language, verdict) + offer
			out.Specific = &hooks.Detail{Event: event, Permission: "deny", Reason: hooks.Note(verdict)}
		}
	case "UserPromptSubmit":
		if denied || verdict.Decision == "transform" {
			out = hooks.BlockPrompt(message.Language, verdict)
			// The message must not show the password again.
			out.Specific = &hooks.Detail{Event: event, SuppressPrompt: true}
		}
	case "SessionEnd":
		return nil, nil // nobody sees it
	}
	return out.Print()
}

// asksPerson says whether the person at the keyboard may confirm. While a skill
// loads, Claude Code cannot ask. A request on the server is answered there: a yes
// here would run the action without it.
func asksPerson(event string, verdict contracts.Verdict) bool {
	return event == "PreToolUse" && verdict.Approval != nil && verdict.Approval.ApprovalID == nil &&
		len(verdict.Approval.Approvers) == 1 && verdict.Approval.Approvers[0] == "self"
}
