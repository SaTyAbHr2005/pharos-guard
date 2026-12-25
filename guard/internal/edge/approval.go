package edge

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/control"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
)

const (
	pendingNote = "Company policy stopped this action until somebody approves it. Do not try another way. Tell the user. " +
		"Only when the user says that it was approved, run exactly the same action again."

	timeAfter  = 300 * time.Millisecond // for the second decision, when an approval was used
	maxSummary = 500
	maxShown   = 160 // characters of one target in the summary
)

// wantedApproval is an action that somebody else has to approve.
type wantedApproval struct {
	verdict   contracts.Verdict
	approvers []string
	effects   []contracts.Effect // with everything that a verdict leaves out
}

// reply is what the server said about it. Without an ID there was no answer. The
// edge keeps it only for this one decision (docs/contracts.md, section 9).
type reply struct {
	control.ApprovalAnswer
	same  bool     // the hash was still the same after the answer
	reads []string // the paths that this hash is about
}

// needsOthers says whether an action needs the yes of somebody whom the agent
// cannot ask itself. newVerdict has looked at that.
func needsOthers(answer decision.Answer, verdict contracts.Verdict) bool {
	return answer.Approvers != nil && verdict.ReasonCode == "approval_unavailable"
}

// covers says whether a used approval is enough for what is decided now.
func (r reply) covers(answer decision.Answer, effects []contracts.Effect) bool {
	if answer.Decision != "deny" || answer.Approvers == nil || answer.ReasonCode == "degraded" {
		return false // it needs no approval, or nobody can give one
	}
	return r.same && slices.Equal(r.reads, readPlaces(effects)) && !slices.ContainsFunc(answer.Approvers, func(name string) bool {
		// A named group is stricter than the person at the keyboard.
		return name != "self" && !slices.Contains(r.Approvers, name)
	})
}

// approved keeps the policies that asked for the approval.
func approved(answer decision.Answer) decision.Answer {
	answer.Decision, answer.ReasonCode, answer.Approvers, answer.Message = "allow", "approved", nil, nil
	return answer
}

// wait puts the open request into a verdict.
func (r reply) wait(verdict *contracts.Verdict, answer decision.Answer) {
	note := pendingNote
	verdict.ReasonCode, verdict.AgentNote = answer.ReasonCode, &note
	verdict.Approval = &contracts.VerdictApproval{Approvers: r.Approvers, ApprovalID: &r.ApprovalID, URL: &r.URL, ExpiresAt: &r.ExpiresAt}
}

// seekApproval asks the server. The caller does not hold the turn.
func (e *Edge) seekApproval(ctx context.Context, now *rules, action contracts.Action, want wantedApproval) reply {
	// Who asks is what this machine knows, and never what the caller says.
	action.TenantID, action.Actor = e.files.TenantID(), *e.who.Load()
	found := reply{reads: readPlaces(want.effects)}
	hash, err := e.hashOf(ctx, action, want.effects)
	if err != nil {
		e.log.Info("nobody can approve this action", "action_id", action.ActionID, "reason", err)
		return reply{}
	}
	id, err := ids.New("apr")
	if err != nil {
		e.log.Error("a request has no ID", "action_id", action.ActionID, "error", err)
		return reply{}
	}
	tool, at := eventTool(*action.Tool), time.Now().UTC()
	tool.Name, tool.MCPServer = *cleanName(&tool.Name), cleanName(tool.MCPServer)
	request := control.ApprovalRequest{
		Approval: contracts.Approval{
			SchemaVersion: contracts.Version, ApprovalID: id, Status: "pending", TenantID: action.TenantID, RequestedBy: action.Actor.UserID,
			SessionID: action.Session.ID, ActionID: action.ActionID, ActionHash: hash, Summary: summary(want.effects),
			PolicyIDs: want.verdict.PolicyIDs, Approvers: want.approvers, Decisions: []contracts.ApprovalDecision{},
			// The server sets both times itself.
			RequestedAt: at.Format(timeFormat), ExpiresAt: at.Add(time.Duration(max(now.files.ApprovalRequestHours, 1)) * time.Hour).Format(timeFormat),
		},
		Context: control.ApprovalContext{
			Agent: action.Agent.Product, Tool: tool, Effects: want.verdict.Effects, Labels: want.verdict.Labels, Message: want.verdict.Message,
		},
	}
	// An answer that comes too late to be used would waste an approval.
	limited, cancel := ctx, context.CancelFunc(func() {})
	if end, ok := ctx.Deadline(); ok {
		limited, cancel = context.WithDeadline(ctx, end.Add(-hashTime-timeAfter))
	}
	defer cancel()
	// A client belongs to one goroutine.
	server := *e.files.Server
	if newer := e.trusted.Load(); newer != nil {
		server = *newer
	}
	found.ApprovalAnswer, err = control.New(server).RequestApproval(limited, request)
	if err != nil {
		e.log.Warn("the server did not answer a request for an approval", "action_id", action.ActionID, "error", err)
		return reply{}
	}
	if found.Status == "used" {
		again, err := e.hashOf(ctx, action, want.effects)
		if found.same = err == nil && again == hash; !found.same {
			e.log.Warn("an action changed while it was approved, so the approval is lost", "action_id", action.ActionID, "approval_id", found.ApprovalID)
		}
	}
	if found.Status == "used" || found.Status == "pending" && found.ApprovalID == id {
		if _, err := e.note(ctx, "approval_updated", approvalUpdate{found.ApprovalID, found.Status}); err != nil {
			e.log.Error("a change of an approval cannot be recorded", "action_id", action.ActionID, "error", err)
		}
	}
	return found
}

type approvalUpdate struct {
	ID     string `json:"approval_id"`
	Status string `json:"status"`
}

// hashOf ties an approval to the action and to what is in its files now.
func (e *Edge) hashOf(ctx context.Context, action contracts.Action, effects []contracts.Effect) (string, error) {
	files, err := e.filesOf(ctx, *action.Tool, effects)
	if err != nil {
		return "", err
	}
	return contracts.ActionHash(action, files)
}

// wordings say what each effect does, the most important one first.
var wordings = []struct{ effect, words string }{
	{"send_external", "Send data to "}, {"spend", "Spend money with "}, {"delete", "Delete "},
	{"change_permissions", "Change who may use "}, {"change_persistence", "Change what starts by itself: "},
	{"install_package", "Install "}, {"write", "Change "}, {"read", "Read "}, {"fetch_external", "Get data from "}, {"execute", "Run "},
}

// summary describes an action in a few plain sentences. It never holds the input.
func summary(effects []contracts.Effect) string {
	var all []string
	if slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return effect.Certainty == "unknown" }) {
		all = append(all, "Pharos could not read this action completely.")
	}
	for _, one := range wordings {
		for _, effect := range effects {
			if effect.Type != one.effect {
				continue
			}
			target := shown(effect.Target.Value)
			if target == "" {
				if effect.Type == "execute" {
					continue // the first sentence says it
				}
				target = "a place that is not known"
			}
			if line := one.words + target + "."; !slices.Contains(all, line) {
				all = append(all, line)
			}
		}
	}
	const more = " And more."
	text := ""
	for i, line := range all {
		next := strings.TrimSpace(text + " " + line)
		room := maxSummary
		if i+1 < len(all) {
			room -= len(more)
		}
		if len([]rune(next)) > room {
			return text + more
		}
		text = next
	}
	if text == "" {
		return "Run something that Pharos cannot describe."
	}
	return text
}

// shown makes a target safe to show. A sign that nobody sees goes first, because
// it could hide a secret from the detector.
func shown(value string) string {
	value = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, value)
	letters := []rune(leaks.RedactAnyCase(value))
	if len(letters) <= maxShown {
		return string(letters)
	}
	// Both ends stay, because the end of a host or a file says the most.
	return string(letters[:maxShown/2]) + "..." + string(letters[len(letters)-maxShown/2:])
}
