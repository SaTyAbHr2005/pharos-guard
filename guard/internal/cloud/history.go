package cloud

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	vendor "github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/claudeenterprise"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

const maxHistory = 1000 // messages of one request

// ErrHistory means that a request with history does not have the right form.
var ErrHistory = errors.New("the history does not have the right form")

// Conversation is a part of the history of one session.
type Conversation struct {
	TenantID string `json:"tenant_id"`
	Session  struct {
		ID      string `json:"id"`
		Surface string `json:"surface"`
	} `json:"session"`
	Person struct {
		UserID   string   `json:"user_id"`
		DeviceID string   `json:"device_id"`
		Groups   []string `json:"groups"`
	} `json:"person"`
	Messages []vendor.HistoryMessage `json:"-"`
}

// History turns what already happened into events. Nobody could stop anything, so there
// is no verdict (D-080). The same messages always give the same IDs.
func (c *Core) History(ctx context.Context, from Conversation) ([]jsontext.Value, error) {
	if !strings.HasPrefix(from.TenantID, "ten_") || !strings.HasPrefix(from.Person.UserID, "usr_") || !strings.HasPrefix(from.Person.DeviceID, "dev_") ||
		!ids.Valid(from.TenantID) || !ids.Valid(from.Person.UserID) || !ids.Valid(from.Person.DeviceID) || from.Session.ID == "" || len(from.Messages) > maxHistory {
		return nil, ErrHistory
	}
	now, err := c.rules(ctx, from.TenantID)
	if err != nil {
		return nil, err
	}
	a := c.newAsking(from.TenantID, vendor.Frame{}, now)
	a.who = person{from.Person.UserID, from.Person.DeviceID, groupsOf(from.Person.Groups)}
	a.frame.SessionID, a.frame.Product = from.Session.ID, productOf(from.Session.Surface)
	// The vendor's documents do not say if this is the ID of a live request (F-19).
	if a.session, err = ids.From("ses", from.TenantID, c.connector.ID, "history", from.Session.ID); err != nil {
		return nil, err
	}

	answered := map[string]bool{} // the calls with an answer in here
	for _, one := range from.Messages {
		for _, part := range one.Parts {
			if part.Kind == "tool_result" && part.Tool != nil && part.Tool.VendorCallID != nil {
				answered[*part.Tool.VendorCallID] = true
			}
		}
	}
	found, known := []jsontext.Value{}, []string{}
	for _, one := range from.Messages {
		at, err := time.Parse(time.RFC3339Nano, one.CreatedAt)
		if err != nil || one.ID == "" || at.Year() < 2000 || at.Year() > 2099 {
			return nil, ErrHistory
		}
		for _, unit := range conversation(one.Parts, 0) {
			if unit.kind == ran && unit.tool.VendorCallID != nil && answered[*unit.tool.VendorCallID] {
				continue // its answer has the event
			}
			event, labels := a.past(unit, known)
			known = union(known, labels)
			event.OccurredAt = at.UTC().Format(timeFormat)
			if event.EventID, err = pastID("evt", at, from.TenantID, c.connector.ID, from.Session.ID, one.ID, strconv.Itoa(unit.index)); err != nil {
				return nil, err
			}
			if unit.action == "" { // the vendor gave this part no ID
				if unit.action, err = ids.From("act", event.EventID); err != nil {
					return nil, err
				}
			}
			for i := range event.Findings {
				if event.Findings[i].FindingID, err = pastID("fnd", at, event.EventID, strconv.Itoa(i)); err != nil {
					return nil, err
				}
			}
			data, err := withoutSequence(event)
			if err != nil {
				return nil, err
			}
			found = append(found, data)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return found, nil
}

// past makes the event of one thing that happened.
func (a *asking) past(one *unit, known []string) (contracts.Event, []string) {
	if one.tool != nil {
		one.tool = named(*one.tool)
		one.action = a.actionID(one.tool.VendorCallID)
	}
	kind, checkpoint := "prompt_submitted", "input"
	if one.tool != nil {
		kind, checkpoint = "action_finished", "post_tool_call"
	}
	outcome := &contracts.Outcome{Status: "unknown"}
	if one.kind == ran {
		one.kind = call // nobody has its answer, so what it got is all there is
	}
	a.check(one)
	effects, labels := one.effects, union(one.labels, decision.LabelsOf(one.findings))
	if one.tool != nil {
		effects = a.ranEffects(*one.tool)
		labels = union(labels, readLabels(effects))
		if hasUnknownOrigin(*one.tool, effects) {
			labels = union(labels, []string{"untrusted_content"})
		}
		if one.failed != nil {
			if outcome.Status = "succeeded"; *one.failed {
				outcome.Status = "failed"
			}
		}
	}
	event := a.event(one, kind, checkpoint)
	event.Imported = true
	event.Effects, event.Findings, event.Labels, event.LabelsAdded = redacted(effects), list(one.findings), union(known, labels), without(labels, known)
	if one.tool != nil {
		event.Outcome = outcome
	}
	return event, labels
}

// pastID joins the time of a message with a hash of what it is about.
func pastID(prefix string, at time.Time, parts ...string) (string, error) {
	const timePart = 10 // letters of a ULID
	first, err := ids.First(prefix, at)
	if err != nil {
		return "", err
	}
	hash, err := ids.From(prefix, parts...)
	if err != nil {
		return "", err
	}
	cut := len(prefix) + 1 + timePart
	return first[:cut] + hash[cut:], nil
}

// withoutSequence checks an event and takes the number away that the server gives.
func withoutSequence(event contracts.Event) (jsontext.Value, error) {
	data, err := contracts.Encode(event)
	if err != nil {
		return nil, errEvent
	}
	var fields map[string]jsontext.Value
	if json.Unmarshal(data, &fields) != nil {
		return nil, errEvent
	}
	delete(fields, "device_sequence")
	return json.Marshal(fields, json.Deterministic(true))
}

// productOf turns the name of an app into the form of agent.product.
func productOf(surface string) string {
	name := strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '_'
	}, surface)
	if name = strings.Trim(name[:min(len(name), 64)], "_"); name == "" {
		return "unknown"
	}
	return name
}

// ReadConversation reads the body of a request with history.
func ReadConversation(body []byte) (Conversation, error) {
	var in struct {
		Conversation
		Messages jsontext.Value `json:"messages"`
	}
	if json.Unmarshal(body, &in) != nil || in.Messages.Kind() != '[' {
		return Conversation{}, ErrHistory
	}
	messages, err := vendor.ReadHistory(in.Messages)
	if err != nil || slices.ContainsFunc(messages, func(one vendor.HistoryMessage) bool { return len(one.Parts) > 10_000 }) {
		return Conversation{}, ErrHistory
	}
	in.Conversation.Messages = messages
	return in.Conversation, nil
}
