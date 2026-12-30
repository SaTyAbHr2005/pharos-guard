package cloud

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/control"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
)

const (
	maxWanted  = 20 // calls of one request that somebody can approve
	maxSummary = 500
	maxShown   = 160 // characters of one target in the summary
	maxPage    = 500 // characters of the address of a request
)

// reply is what the server said about one call. Without an ID nobody can approve it.
type reply struct {
	control.ApprovalAnswer
	asked string // the ID that the request had
	used  bool   // everything in the request was approved, and this has used it up
	// refused means that the server does not take the request, such as one with the same
	// call twice. The agent can cause that, so it must not loosen anything.
	refused bool
}

// needsOthers says whether an action needs the yes of somebody.
func needsOthers(answer decision.Answer, verdict contracts.EventVerdict) bool {
	return answer.Approvers != nil && verdict.ReasonCode == "approval_unavailable"
}

// covers says whether a used approval is enough for what is decided now.
func (r *reply) covers(answer decision.Answer, effects []contracts.Effect) bool {
	if answer.Decision != "deny" || answer.Approvers == nil || answer.ReasonCode == "degraded" || len(readPlaces(effects)) > 0 {
		return false
	}
	return !slices.ContainsFunc(answer.Approvers, func(name string) bool {
		// A named group is stricter than the person at the keyboard.
		return name != "self" && !slices.Contains(r.Approvers, name)
	})
}

// approved keeps the policies that asked for the approval.
func approved(answer decision.Answer) decision.Answer {
	answer.Decision, answer.ReasonCode, answer.Approvers, answer.Message = "allow", "approved", nil, nil
	return answer
}

// seekApprovals asks for all of them at once. Nothing is locked while it waits. The
// server uses all approvals or none. After an error nobody can approve.
func (a *asking) seekApprovals(ctx context.Context, wants []*unit) map[*unit]*reply {
	replies := map[*unit]*reply{}
	for _, one := range wants {
		replies[one] = &reply{}
	}
	var requests []control.ApprovalRequest
	for _, one := range wants {
		request, err := a.requestFor(one)
		if err != nil {
			a.log.Info("nobody can approve an action", "company", a.tenant, "action_id", one.action, "reason", err)
			return replies
		}
		requests = append(requests, request)
	}
	limited, cancel := context.WithTimeout(ctx, a.within(a.connector.Pace.Approve, a.connector.Pace.ApproveBy))
	defer cancel()
	answers, err := a.server.Approve(limited, a.tenant, a.who.DeviceID, requests)
	if err == nil && (len(answers) != len(wants) || slices.ContainsFunc(answers, func(one control.ApprovalAnswer) bool { return !usable(one) })) {
		err = errors.New("the answer cannot be read")
	}
	if err != nil {
		a.log.Warn("the server did not answer a request for an approval", "company", a.tenant, "error", err)
		for _, one := range replies {
			one.refused = errors.Is(err, errRefused)
		}
		return replies
	}
	all := !slices.ContainsFunc(answers, func(one control.ApprovalAnswer) bool { return one.Status != "used" })
	for i, one := range wants {
		*replies[one] = reply{ApprovalAnswer: answers[i], asked: requests[i].Approval.ApprovalID, used: all}
	}
	return replies
}

func (a *asking) requestFor(one *unit) (control.ApprovalRequest, error) {
	if err := canApprove(*one.tool, one.event.Effects); err != nil {
		return control.ApprovalRequest{}, err
	}
	action := contracts.Action{TenantID: a.tenant, Actor: a.actor(), Agent: a.agent(), Tool: one.tool}
	hash, err := contracts.ActionHash(action, nil)
	if err != nil {
		return control.ApprovalRequest{}, err
	}
	id, err := ids.New("apr")
	if err != nil {
		return control.ApprovalRequest{}, err
	}
	at := a.clock().UTC()
	request := control.ApprovalRequest{
		Approval: contracts.Approval{
			SchemaVersion: contracts.Version, ApprovalID: id, Status: "pending", TenantID: a.tenant, RequestedBy: a.who.UserID,
			SessionID: a.session, ActionID: one.action, ActionHash: hash, Summary: summary(one.event.Effects),
			PolicyIDs: one.verdict.PolicyIDs, Approvers: one.answer.Approvers, Decisions: []contracts.ApprovalDecision{},
			// The server sets both times itself.
			RequestedAt: at.Format(timeFormat), ExpiresAt: at.Add(time.Duration(max(a.now.settings.ApprovalRequestHours, 1)) * time.Hour).Format(timeFormat),
		},
		Context: control.ApprovalContext{
			Agent: action.Agent.Product, Tool: one.event.Tool, Effects: one.event.Effects, Labels: one.event.Labels, Message: one.answer.Message,
		},
	}
	_, err = contracts.Encode(request.Approval)
	return request, err
}

// readPlaces returns the paths that the effects read or run.
func readPlaces(effects []contracts.Effect) []string {
	var places []string
	for _, effect := range effects {
		if (effect.Type == "read" || effect.Type == "execute") && effect.Target.Kind == "path" {
			places = append(places, effect.Target.Value)
		}
	}
	return places
}

var (
	errFile = errors.New("it uses a file, and nobody can see from here what is in it")

	fileEnding = regexp.MustCompile(`\.([A-Za-z][A-Za-z0-9]{0,4}|7z)$`)
	// These look like the name of a file and are none.
	noFile = regexp.MustCompile(`(?i)^(application|audio|font|image|multipart|text|video)/|\.(ai|app|at|ch|co|com|de|dev|edu|eu|example|fr|gov|in|info|io|net|nl|org|test|uk|us)$`)
)

// canApprove refuses an action that uses a file. An approval holds the hash of each
// one, so that nobody changes it afterwards, and here no file can be read.
func canApprove(tool contracts.Tool, effects []contracts.Effect) error {
	if len(readPlaces(effects)) > 0 {
		return errFile
	}
	changed := map[string]bool{}
	for _, effect := range effects {
		if effect.Target.Kind == "path" {
			changed[effect.Target.Value] = true
			if !startsAnywhere.MatchString(effect.Target.Value) {
				return errFile // nobody knows in which folder that is
			}
		}
	}
	uses := false
	switch tool.Kind {
	case "file_write":
	case "shell":
		uses = slices.ContainsFunc(effects, hidesOrigin) // it can run any file
		for _, word := range strings.FieldsFunc(readable(tool.Input), func(r rune) bool { return strings.ContainsRune(" \t\r\n\"'`=;|&<>(),@", r) }) {
			// Each other word with a slash or an ending can be a file that a program reads.
			isPlace := strings.ContainsAny(word, `/\`) && !strings.Contains(word, "://") && len(word) > 2
			uses = uses || namesFile(word) || isPlace && !changed[path.Clean(word)]
		}
	default:
		_ = eachString(tool.Input, func(text string) { uses = uses || namesFile(text) })
	}
	if uses {
		return errFile
	}
	return nil
}

// namesFile says whether a text seems to be the name of a file without its whole path.
func namesFile(text string) bool {
	if len(text) > maxPathText || strings.ContainsAny(text, "\r\n") || relative(text) == "" || noFile.MatchString(text) {
		return false
	}
	return fileEnding.MatchString(text) || strings.ContainsAny(text, `/\`) && !strings.ContainsAny(text, " \t")
}

// usable is strict, because the person gets to see the answer.
func usable(answer control.ApprovalAnswer) bool {
	at, err := time.Parse(timeFormat, answer.ExpiresAt)
	return err == nil && at.Format(timeFormat) == answer.ExpiresAt && strings.HasPrefix(answer.ApprovalID, "apr_") && ids.Valid(answer.ApprovalID) &&
		slices.Contains([]string{"pending", "approved", "used", "rejected"}, answer.Status) && isPage(answer.URL) &&
		len(answer.Approvers) > 0 && len(answer.Approvers) <= 50
}

// isPage says whether a person can be sent to this address.
func isPage(text string) bool {
	if len(text) > maxPage-150 || strings.ContainsFunc(text, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return false
	}
	address, err := url.Parse(text)
	if err != nil || address.Host == "" || address.User != nil {
		return false
	}
	host := address.Hostname()
	return address.Scheme == "https" || address.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1")
}

// approvalUpdated returns the event for a new request and for a used approval.
func (a *asking) approvalUpdated(reply *reply) ([]byte, error) {
	if reply == nil || !reply.used && (reply.Status != "pending" || reply.ApprovalID != reply.asked) {
		return nil, nil
	}
	details, err := json.Marshal(struct {
		ID     string `json:"approval_id"`
		Status string `json:"status"`
	}{reply.ApprovalID, reply.Status})
	if err != nil {
		return nil, err
	}
	id, err := ids.New("evt")
	if err != nil {
		return nil, err
	}
	return contracts.Encode(contracts.Event{
		SchemaVersion: contracts.Version, EventID: id, EventType: "approval_updated", OccurredAt: a.clock().UTC().Format(timeFormat),
		DeviceSequence: 1, TenantID: a.tenant, Actor: a.actor(),
		Effects: []contracts.Effect{}, Findings: []contracts.Finding{}, Labels: []string{}, LabelsAdded: []string{}, Details: details,
	})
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
		if utf8.RuneCountInString(next) > room {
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
