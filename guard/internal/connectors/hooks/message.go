package hooks

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

const (
	// MaxMessage is the most that a hook reads. A picture in a result can be large.
	MaxMessage = 32 << 20
	timeFormat = "2006-01-02T15:04:05.000Z"
	maxAction  = 1 << 20
	maxName    = 256
)

// Errors never repeat the message.
var (
	ErrNotJSON = errors.New("the message is not the JSON that was expected")
	ErrMissing = errors.New("the message lacks a field that Pharos needs")
	ErrEvent   = errors.New("Pharos does not know this event")
)

// Message is one hook message. Without an action there is nothing to decide.
type Message struct {
	Event  string
	Action *contracts.Action
	// Language is the one of the person. The vendor does not send it.
	Language string
}

// Vendor names the agent that a message comes from.
type Vendor struct{ Name, Connector string }

// Origin is what a hook message says about its place.
type Origin struct {
	Session, SubAgent, Tool string // the vendor's IDs
	Turn                    string // names a message of the person
	Parent                  string // the session that this one was copied from, or any text that nobody has seen
	Version                 string
}

// Unmarshal reads a hook message. Half a character, where an output was cut, is
// no reason to refuse it.
func Unmarshal(data []byte, into any) error {
	if len(data) > MaxMessage || json.Unmarshal(data, into, jsontext.AllowInvalidUTF8(true)) != nil {
		return ErrNotJSON
	}
	return nil
}

// NewAction makes the parts that every action has. The same vendor ID always
// gives the same Pharos ID, so both messages about one tool call belong together.
func (v Vendor) NewAction(checkpoint, deviceID string, now time.Time, from Origin) (*contracts.Action, error) {
	if from.Session == "" {
		return nil, ErrMissing
	}
	for _, name := range []string{from.Session, from.SubAgent, from.Tool, from.Turn} {
		if len(name) > maxName {
			return nil, ErrMissing
		}
	}
	action := &contracts.Action{
		SchemaVersion: contracts.Version, Checkpoint: checkpoint, OccurredAt: now.UTC().Format(timeFormat), TenantID: ids.LocalTenant,
		Session: contracts.Session{VendorSessionID: &from.Session, SubAgentID: Optional(from.SubAgent)},
		Actor: contracts.Actor{
			UserID: ids.LocalUser, DeviceID: deviceID, Groups: []string{}, IdentitySource: "os_user",
		},
		Agent: contracts.Agent{Vendor: v.Name, Product: v.Connector, Version: Optional(from.Version), Connector: v.Connector},
	}
	var err error
	if action.Session.ID, err = ids.From("ses", v.Connector, from.Session); err != nil {
		return nil, err
	}
	switch {
	case from.Tool != "":
		action.ActionID, err = ids.From("act", v.Connector, from.Session, "tool", from.Tool)
	case checkpoint == "input" && from.Turn != "":
		action.ActionID, err = ids.From("act", v.Connector, from.Session, "prompt", from.Turn)
	default:
		action.ActionID, err = ids.New("act")
	}
	if err != nil {
		return nil, err
	}
	if from.Parent != "" && from.Parent != from.Session {
		parent, err := ids.From("ses", v.Connector, from.Parent)
		if err != nil {
			return nil, err
		}
		action.Session.ParentSessionID = &parent
	}
	return action, nil
}

// CheckName refuses a tool name that no message can hold.
func CheckName(name string) error {
	if name == "" || len(name) > maxName {
		return ErrMissing
	}
	return nil
}

// Fit drops a result that is too large. Without it, the edge expects the worst.
func Fit(action *contracts.Action) {
	if action.Result == nil {
		return
	}
	if size, err := json.Marshal(action, jsontext.AllowInvalidUTF8(true)); err != nil || len(size) > maxAction {
		action.Result = nil
	}
}

// Repair replaces half characters. A result is only searched, so that does no
// harm. It returns nothing when the value cannot be read.
func Repair(value jsontext.Value) jsontext.Value {
	if len(value) == 0 || value.IsValid() {
		return value
	}
	var read any
	if json.Unmarshal(value, &read, jsontext.AllowInvalidUTF8(true)) != nil {
		return nil
	}
	repaired, err := json.Marshal(read, jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return nil
	}
	return repaired
}

// Head returns the start of a conversation file, or nothing.
func Head(path string, limit int64) []byte {
	// Looking at a network path would contact its server.
	if path == "" || strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//") {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	head, err := io.ReadAll(io.LimitReader(file, limit))
	if err != nil {
		return nil
	}
	return head
}

// Optional turns no text into null.
func Optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}
