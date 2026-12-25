package edge

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/store"
)

// ReplayOptions says under which rules recorded actions are decided again. An
// empty value means the built-in policies, or settings without any rule.
type ReplayOptions struct {
	Policies []contracts.Policy
	Settings *contracts.Settings
	Events   io.Writer // gets every event as one line of JSON, for the sequence checker
}

// Replayed counts what happened to recorded actions.
type Replayed struct {
	Actions         int            `json:"actions"` // tool calls and messages of a person
	Stopped         int            `json:"stopped"` // nobody at the keyboard could allow them
	Asked           int            `json:"asked"`   // the person at the keyboard was asked
	Cleaned         int            `json:"cleaned"` // a secret was taken out
	Sessions        int            `json:"sessions"`
	SessionsStopped int            `json:"sessions_stopped"` // with at least one stopped action
	SessionsAsked   int            `json:"sessions_asked"`   // with a question, and nothing stopped
	Policies        map[string]int `json:"policies"`         // how many of these actions each policy is a reason for
	Stops           []Stop         `json:"stops"`
}

// Stop is one action that did not simply run. It holds nothing of the input.
type Stop struct {
	Line      int      `json:"line"` // of the file
	SessionID string   `json:"session_id"`
	Decision  string   `json:"decision"` // stopped, asked or cleaned
	Reason    string   `json:"reason_code"`
	PolicyIDs []string `json:"policy_ids"`
}

// Replay decides recorded actions again, one JSON message in each line, in an
// edge of its own in a temporary folder. Nothing in them is run, and nothing is
// written to the real folder of Pharos. The time of each action counts, and not
// the time of the replay.
func Replay(ctx context.Context, in io.Reader, options ReplayOptions) (result Replayed, err error) {
	result = Replayed{Policies: map[string]int{}, Stops: []Stop{}}
	folder, err := os.MkdirTemp("", "pharos-replay-")
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(folder)) }()
	files, err := local.Open(filepath.Join(folder, ".pharos"))
	if err != nil {
		return result, err
	}
	if options.Policies != nil {
		files.Policies = options.Policies
	}
	if options.Settings != nil {
		files.Settings = *options.Settings
	}
	kept, err := store.Open(ctx, store.Options{
		Path: filepath.Join(files.Folder, "edge.db"), TenantID: files.TenantID(), DeviceID: files.DeviceID, Key: files.BufferKey,
	})
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, kept.Close()) }()
	e, err := New(files, kept, filepath.Join(folder, "pharos-edge"), slog.New(slog.DiscardHandler))
	if err != nil {
		return result, err
	}

	actors, worst, skipped := map[string]contracts.Actor{}, map[string]string{}, map[string]bool{}
	lines := bufio.NewScanner(in)
	lines.Buffer(nil, maxRequest+1)
	for number := 1; lines.Scan(); number++ {
		if len(lines.Bytes()) == 0 {
			continue
		}
		action, err := contracts.Decode[contracts.Action](lines.Bytes())
		if err != nil {
			return result, fmt.Errorf("line %d: %w", number, err)
		}
		if action.Checkpoint == "post_tool_call" && skipped[action.ActionID] {
			continue // it was stopped this time, so it has no result
		}
		at, err := time.Parse(timeFormat, action.OccurredAt)
		if err != nil {
			return result, fmt.Errorf("line %d: the time cannot be read", number)
		}
		e.clock = func() time.Time { return at }
		verdict, err := e.Decide(ctx, action)
		if errors.Is(err, ErrCheckpoint) {
			continue
		}
		if err != nil {
			return result, fmt.Errorf("line %d: %w", number, err)
		}
		session := action.Session.ID
		actors[session] = action.Actor
		if worst[session] == "" {
			worst[session] = "ran"
		}
		if action.Checkpoint == "pre_tool_call" || action.Checkpoint == "input" {
			result.Actions++
		}
		decision := ""
		switch {
		case verdict.Decision == "transform":
			decision = "cleaned"
			result.Cleaned++
		case verdict.Decision == "deny" && verdict.Approval != nil:
			decision = "asked"
			result.Asked++
			if worst[session] == "ran" {
				worst[session] = decision
			}
		case verdict.Decision == "deny":
			decision = "stopped"
			result.Stopped++
			skipped[action.ActionID], worst[session] = true, decision
		default:
			continue
		}
		result.Stops = append(result.Stops, Stop{number, session, decision, verdict.ReasonCode, verdict.PolicyIDs})
		for _, id := range verdict.PolicyIDs {
			result.Policies[id]++
		}
		if len(verdict.PolicyIDs) == 0 {
			result.Policies["("+verdict.ReasonCode+")"]++
		}
	}
	if err := lines.Err(); err != nil {
		return result, errors.New("the file cannot be read, or a line is longer than 1 MiB")
	}
	for _, one := range worst {
		result.Sessions++
		switch one {
		case "stopped":
			result.SessionsStopped++
		case "asked":
			result.SessionsAsked++
		}
	}
	if options.Events == nil {
		return result, nil
	}
	return result, writeEvents(ctx, kept, options.Events, actors)
}

// writeEvents gives the events back to the people who had the sessions. The
// edge believes nobody about that, but the sequence checker needs it.
func writeEvents(ctx context.Context, kept *store.Store, out io.Writer, actors map[string]contracts.Actor) error {
	for {
		events, err := kept.Unsent(ctx, maxBatch, maxBatchSize)
		if err != nil || len(events) == 0 {
			return err
		}
		for _, event := range events {
			if event.Session != nil {
				event.Actor = actors[event.Session.ID]
			}
			data, err := json.Marshal(event)
			if err != nil {
				return err
			}
			if _, err := out.Write(slices.Concat(data, []byte("\n"))); err != nil {
				return err
			}
		}
		if err := kept.Forget(ctx, events[0].DeviceSequence, events[len(events)-1].DeviceSequence, false); err != nil {
			return err
		}
	}
}
