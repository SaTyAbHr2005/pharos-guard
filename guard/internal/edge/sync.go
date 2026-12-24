package edge

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/control"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const (
	maxBatch     = 500
	maxBatchSize = 1 << 20
	longestPause = 5 * time.Minute
)

// These are shorter in tests.
var (
	syncTime      = 5 * time.Second // between two looks for new events
	heartbeatTime = 5 * time.Minute
	askTime       = time.Minute // a quiet device asks for new policies this often
)

// health is the content of an edge_health event.
type health struct {
	Kind    string `json:"kind"`
	Dropped int64  `json:"events_dropped"`
}

// contact is what the status command shows about the server.
type contact struct {
	last    time.Time
	problem string
}

// syncWithServer sends the events of an enrolled device and gets new policies.
// The device works the same while the server is away.
func (e *Edge) syncWithServer(ctx context.Context) {
	if e.files.Server == nil {
		return
	}
	server := &link{Edge: e, client: control.New(*e.files.Server), server: *e.files.Server}
	pause, wait := syncTime, time.Duration(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		err := server.once(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			pause, wait = syncTime, syncTime
			continue
		}
		before := contact{}
		if known := e.contact.Load(); known != nil {
			before = *known
		}
		if before.problem != err.Error() {
			e.log.Warn("the server cannot be used now", "error", err)
		}
		e.contact.Store(&contact{before.last, err.Error()})
		// Not all devices at the same moment, when the server comes back.
		wait = pause/2 + rand.N(pause/2+1)
		pause = min(2*pause, longestPause)
	}
}

// link is only used by one goroutine.
type link struct {
	*Edge
	client    *control.Client
	server    local.Server
	heartbeat time.Time
	asked     time.Time // the last answer of the server
	refused   time.Time // when a bundle was refused last
	reported  string    // why, so that it is recorded once
}

// once sends everything that waits.
func (l *link) once(ctx context.Context) error {
	for {
		if time.Since(l.heartbeat) >= heartbeatTime {
			if _, err := l.note(ctx, "edge_health", health{Kind: "heartbeat"}); err != nil {
				return err
			}
			l.heartbeat = time.Now()
		}
		events, err := l.store.Unsent(ctx, maxBatch, maxBatchSize)
		if err != nil {
			return err
		}
		if len(events) == 0 && time.Since(l.asked) < askTime {
			return nil
		}
		var answer control.Answer
		if len(events) > 0 {
			answer, err = l.send(ctx, events)
		} else {
			answer, err = l.client.Send(ctx, nil)
		}
		if err != nil {
			return err
		}
		l.asked = time.Now()
		l.contact.Store(&contact{last: l.asked})
		if err := l.follow(ctx, answer); err != nil {
			return err
		}
	}
}

// send gives events to the server and forgets them after that. When the server
// refuses a batch, one event in it is the reason. Halving finds it.
func (l *link) send(ctx context.Context, events []contracts.Event) (control.Answer, error) {
	answer, err := l.client.Send(ctx, events)
	switch {
	case err == nil:
		return answer, l.store.Forget(ctx, events[0].DeviceSequence, events[len(events)-1].DeviceSequence, false)
	case !errors.Is(err, control.ErrRefused):
		return answer, err
	case len(events) > 1:
		half := len(events) / 2
		if answer, err = l.send(ctx, events[:half]); err != nil {
			return answer, err
		}
		return l.send(ctx, events[half:])
	}
	return l.drop(ctx, events[0], err)
}

// drop gives up one event that the server never takes. First a new heartbeat
// has to get through. Otherwise the server refuses everything, for example
// because it has another version, and then nothing may be lost.
func (l *link) drop(ctx context.Context, broken contracts.Event, refusal error) (control.Answer, error) {
	probe, err := l.note(ctx, "edge_health", health{Kind: "heartbeat"})
	if err != nil {
		return control.Answer{}, err
	}
	answer, err := l.client.Send(ctx, []contracts.Event{probe})
	if err != nil {
		return answer, fmt.Errorf("the server takes no events from this version of Pharos: %w", refusal)
	}
	if err := l.store.Forget(ctx, probe.DeviceSequence, probe.DeviceSequence, false); err != nil {
		return answer, err
	}
	l.log.Error("the server never takes this event, so it is lost", "event_id", broken.EventID, "error", refusal)
	if err := l.store.Forget(ctx, broken.DeviceSequence, broken.DeviceSequence, true); err != nil {
		return answer, err
	}
	_, err = l.note(ctx, "edge_health", health{Kind: "local_error", Dropped: 1})
	return answer, err
}

// follow does what the server's answer asks for: other groups, or new policies.
func (l *link) follow(ctx context.Context, answer control.Answer) error {
	if !slices.Equal(answer.Groups, l.server.Groups) {
		l.server.Groups = answer.Groups
		if err := local.SaveServer(l.files.Folder, l.server); err != nil {
			return err
		}
		actor := *l.who.Load()
		actor.Groups = answer.Groups
		l.who.Store(&actor)
	}
	if answer.BundleVersion <= l.rules.Load().version || time.Since(l.refused) < longestPause {
		return nil
	}
	data, err := l.client.Bundle(ctx)
	if errors.Is(err, control.ErrNoBundle) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := l.useBundle(data); err != nil {
		l.refused = time.Now()
		if l.reported == err.Error() {
			return nil
		}
		// The reason can quote a policy, so it is not logged.
		l.log.Error("a policy bundle was refused. The old policies stay", "bundle_version", answer.BundleVersion)
		l.reported = err.Error()
		_, err = l.note(ctx, "edge_health", health{Kind: "bundle_rejected"})
		return err
	}
	l.reported = ""
	l.log.Info("new policies", "bundle_version", l.rules.Load().version)
	return nil
}

// useBundle checks a bundle completely, keeps it, and then switches in one step.
func (l *link) useBundle(data []byte) error {
	bundle, err := l.server.CheckBundle(data, l.rules.Load().version)
	if err != nil {
		return err
	}
	ready, err := l.makeRules(bundle.Policies, bundle.Settings, bundle.BundleVersion)
	if err != nil {
		return err
	}
	if err := local.SaveBundle(l.files.Folder, &l.server, bundle); err != nil {
		return err
	}
	l.rules.Store(ready)
	return nil
}

func (e *Edge) serverStatus() *ServerStatus {
	if e.files.Server == nil {
		return nil
	}
	status := &ServerStatus{Address: e.files.Server.Address}
	if now := e.contact.Load(); now != nil {
		if !now.last.IsZero() {
			text := now.last.UTC().Format(timeFormat)
			status.LastContact = &text
		}
		if now.problem != "" {
			status.Problem = &now.problem
		}
	}
	return status
}
