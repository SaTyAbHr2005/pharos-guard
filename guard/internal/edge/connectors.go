package edge

import (
	"context"
	"encoding/json/v2"
	"maps"
	"slices"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/claudecode"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

const (
	watchTime   = 30 * time.Second
	versionTime = 24 * time.Hour
	maxVersions = 20
	maxHistory  = 1000
	unsure      = "unsure" // no level has this name
)

type change struct {
	Connector string `json:"connector"`
	Change    string `json:"change"`
	Level     string `json:"protection_level"`
}

// saw remembers the version of an agent, and returns a notice when it is older
// than Pharos needs.
func (e *Edge) saw(agent contracts.Agent) *contracts.Message {
	known, found := connectors[agent.Connector]
	if !found || agent.Version == nil {
		return nil
	}
	seen := e.versions[agent.Connector]
	if seen == nil {
		seen = map[string]time.Time{}
		e.versions[agent.Connector] = seen
	}
	maps.DeleteFunc(seen, func(_ string, at time.Time) bool { return time.Since(at) > versionTime })
	if len(seen) < maxVersions {
		seen[*agent.Version] = time.Now()
	}
	if !claudecode.Older(*agent.Version, known.minimum) {
		return nil
	}
	// The text is in docs/contracts.md, section 11.
	return &contracts.Message{
		What: "This version of " + known.name + " is too old for Pharos.",
		Why:  "Some of its actions do not reach Pharos, so they are not checked.",
		Next: "Update " + known.name + " to " + known.minimum + " or later.",
	}
}

// connectorStatus looks at every connector that is installed.
func (e *Edge) connectorStatus() []ConnectorStatus {
	e.turn.Lock()
	oldest := map[string]*string{}
	for id, seen := range e.versions {
		for version, at := range seen {
			if time.Since(at) <= versionTime && (oldest[id] == nil || claudecode.Older(version, *oldest[id])) {
				oldest[id] = &version
			}
		}
	}
	e.turn.Unlock()
	found := []ConnectorStatus{}
	for _, id := range slices.Sorted(maps.Keys(connectors)) {
		version := ""
		if oldest[id] != nil {
			version = *oldest[id]
		}
		if scope, abilities := connectors[id].check(version); scope != "" {
			found = append(found, ConnectorStatus{id, scope, abilities.Level(), oldest[id]})
		}
	}
	return found
}

// watchConnectors records when a connector is installed, removed or changed.
// Somebody who takes the hooks out does not tell Pharos.
func (e *Edge) watchConnectors(ctx context.Context) {
	ticker := time.NewTicker(watchTime)
	defer ticker.Stop()
	for {
		if err := e.noteConnectors(ctx); err != nil && ctx.Err() == nil {
			e.log.Error("a change of a connector cannot be recorded", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// noteConnectors is only used by one goroutine at a time.
func (e *Edge) noteConnectors(ctx context.Context) error {
	if e.levels == nil {
		levels, err := e.lastLevels(ctx)
		if err != nil {
			return err
		}
		e.levels = levels
	}
	now := map[string]string{}
	for _, status := range e.connectorStatus() {
		now[status.Connector] = status.ProtectionLevel
	}
	for _, id := range slices.Sorted(maps.Keys(connectors)) {
		before, was := e.levels[id]
		level, is := now[id]
		var what change
		switch {
		case is && !was:
			what = change{id, "installed", level}
		case was && !is && before == unsure:
			delete(e.levels, id)
			continue
		case was && !is:
			what = change{id, "removed", "monitor_only"}
		case is && before != level:
			what = change{id, "level_changed", level}
		default:
			continue
		}
		if err := e.recordChange(ctx, what); err != nil {
			return err
		}
		e.log.Info("a connector changed", "connector", id, "change", what.Change, "protection_level", what.Level)
		if e.levels[id] = level; !is {
			delete(e.levels, id)
		}
	}
	return nil
}

func (e *Edge) recordChange(ctx context.Context, what change) error {
	id, err := ids.New("evt")
	if err != nil {
		return err
	}
	details, err := json.Marshal(what)
	if err != nil {
		return err
	}
	_, err = e.store.Record(ctx, contracts.Event{
		SchemaVersion: contracts.Version, EventID: id, EventType: "connector_changed",
		OccurredAt: time.Now().UTC().Format(timeFormat), TenantID: ids.LocalTenant,
		Actor: contracts.Actor{
			UserID: ids.LocalUser, DeviceID: e.files.DeviceID, Groups: []string{}, IdentitySource: "os_user",
		},
		Effects: []contracts.Effect{}, Findings: []contracts.Finding{}, Labels: []string{}, LabelsAdded: []string{},
		Details: details,
	}, nil)
	return err
}

// lastLevels reads from the stored events what was recorded last. When older
// events are gone and none is about a connector, its level is unsure.
func (e *Edge) lastLevels(ctx context.Context) (map[string]string, error) {
	events, err := e.store.Events(ctx, maxHistory)
	if err != nil {
		return nil, err
	}
	health, err := e.store.Health(ctx)
	if err != nil {
		return nil, err
	}
	levels := map[string]string{}
	decided := map[string]bool{}
	for _, event := range events { // the newest first
		var what change
		if event.EventType != "connector_changed" || json.Unmarshal(event.Details, &what) != nil || decided[what.Connector] {
			continue
		}
		decided[what.Connector] = true
		if what.Change != "removed" {
			levels[what.Connector] = what.Level
		}
	}
	for id := range connectors {
		if !decided[id] && health.LastSequence > int64(len(events)) {
			levels[id] = unsure
		}
	}
	return levels, nil
}
