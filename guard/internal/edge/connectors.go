package edge

import (
	"context"
	"encoding/json/v2"
	"maps"
	"slices"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const (
	watchTime   = 30 * time.Second
	versionTime = 24 * time.Hour
	maxVersions = 20
	levelsNote  = "levels" // the file that remembers the last known levels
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
	if !found || agent.Version == nil || known.minimum == "" {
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
	if !hooks.Older(*agent.Version, known.minimum) {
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
			if time.Since(at) <= versionTime && (oldest[id] == nil || hooks.Older(version, *oldest[id])) {
				oldest[id] = &version
			}
		}
	}
	seen := maps.Clone(e.seen)
	e.turn.Unlock()
	found := []ConnectorStatus{}
	for _, id := range slices.Sorted(maps.Keys(connectors)) {
		version := ""
		if oldest[id] != nil {
			version = *oldest[id]
		}
		if scope, abilities := connectors[id].check(version); scope != "" {
			status := ConnectorStatus{id, scope, abilities.Level(), oldest[id], nil}
			if at, was := seen[id]; was {
				text := at.UTC().Format(timeFormat)
				status.LastSeen = &text
			}
			found = append(found, status)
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
		data, err := local.ReadNote(e.files.Folder, levelsNote)
		if err != nil {
			return err
		}
		e.levels = map[string]string{}
		if data != nil && json.Unmarshal(data, &e.levels) != nil {
			e.log.Error("the last known levels of the connectors cannot be read") // they are recorded again
			e.levels = map[string]string{}
		}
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
		data, err := json.Marshal(e.levels)
		if err != nil {
			return err
		}
		if err := local.SaveNote(e.files.Folder, levelsNote, data); err != nil {
			return err
		}
	}
	return nil
}

func (e *Edge) recordChange(ctx context.Context, what change) error {
	_, err := e.note(ctx, "connector_changed", what)
	return err
}

// note records something that is not an action of an agent.
func (e *Edge) note(ctx context.Context, kind string, what any) (contracts.Event, error) {
	id, err := ids.New("evt")
	if err != nil {
		return contracts.Event{}, err
	}
	details, err := json.Marshal(what)
	if err != nil {
		return contracts.Event{}, err
	}
	return e.store.Record(ctx, contracts.Event{
		SchemaVersion: contracts.Version, EventID: id, EventType: kind,
		OccurredAt: time.Now().UTC().Format(timeFormat), TenantID: e.files.TenantID(), Actor: *e.who.Load(),
		Effects: []contracts.Effect{}, Findings: []contracts.Finding{}, Labels: []string{}, LabelsAdded: []string{},
		Details: details,
	}, nil)
}
