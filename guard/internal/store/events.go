package store

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

const (
	maxRead = 1000
	// EventTime is how long a computer without a server keeps its events.
	EventTime  = 30 * 24 * time.Hour
	maxTooOld  = 5000 // events that go away in one step, so that no decision waits long
	timeFormat = "2006-01-02T15:04:05.000Z"
)

// buffer is what the state table counts for this device.
type buffer struct{ last, waiting, bytes, dropped int64 }

// Record adds labels to the event's session and stores the event, both or
// neither. It gives the event its number. When it returns without an error, the
// event survives a crash.
func (s *Store) Record(ctx context.Context, event contracts.Event, labels []string) (contracts.Event, error) {
	stored, _, err := s.RecordWith(ctx, event, labels, Kept{})
	return stored, err
}

// RecordWith also stores marks and evidence and counts effects, together with the event. It
// returns how many older marks had to go before their time.
func (s *Store) RecordWith(ctx context.Context, event contracts.Event, labels []string, kept Kept) (contracts.Event, int, error) {
	now := timeOf(event)
	var changed map[string]mark
	event, err := s.write(ctx, event, labels, kept.Unchecked, func(tx *sql.Tx) (err error) {
		if event.Session != nil {
			if err := s.addEffects(ctx, tx, event.Session.ID, kept.Effects, now); err != nil {
				return err
			}
		}
		if err := s.keepEvidence(ctx, tx, event.EventID, kept.Evidence, now); err != nil {
			return err
		}
		changed, err = s.addMarks(ctx, tx, kept.Marks, now)
		return err
	})
	if err != nil {
		return contracts.Event{}, 0, err
	}
	lost, err := s.remember(ctx, changed, now)
	if err != nil {
		lost++ // the event is stored. Only the old marks take too much room
	}
	return event, lost, nil
}

func (s *Store) write(ctx context.Context, event contracts.Event, labels, unchecked []string, also func(*sql.Tx) error) (contracts.Event, error) {
	added, err := labelBits(labels)
	if err != nil {
		return contracts.Event{}, err
	}
	unsure, err := labelBits(unchecked)
	if err != nil {
		return contracts.Event{}, err
	}
	added |= unsure << uncheckedShift
	if event.TenantID != s.tenant || event.Actor.DeviceID != s.device {
		return contracts.Event{}, errors.New("store: the event belongs to another tenant or device")
	}
	if event.Session == nil && added != 0 {
		return contracts.Event{}, errors.New("store: labels need a session")
	}
	if s.writer == nil {
		return contracts.Event{}, errReadOnly
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return contracts.Event{}, fmt.Errorf("store: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // does nothing after a commit

	var b buffer
	err = tx.QueryRowContext(ctx, "SELECT last_sequence, waiting, waiting_bytes, dropped FROM state WHERE tenant_id = ?", s.tenant).
		Scan(&b.last, &b.waiting, &b.bytes, &b.dropped)
	if err != nil {
		return contracts.Event{}, fmt.Errorf("store: the event counters cannot be read: %w", err)
	}
	if event.Session != nil {
		if _, err := s.addLabels(ctx, tx, *event.Session, added); err != nil {
			return contracts.Event{}, err
		}
	}
	if err := also(tx); err != nil {
		return contracts.Event{}, err
	}
	event, err = s.insert(ctx, tx, event, &b)
	if err != nil {
		return contracts.Event{}, err
	}
	if b.waiting > s.maxEvents || b.bytes > s.maxBytes {
		if err := s.makeRoom(ctx, tx, event, &b); err != nil {
			return contracts.Event{}, err
		}
	}
	_, err = tx.ExecContext(ctx, "UPDATE state SET last_sequence = ?, waiting = ?, waiting_bytes = ?, dropped = ? WHERE tenant_id = ?",
		b.last, b.waiting, b.bytes, b.dropped, s.tenant)
	if err != nil {
		return contracts.Event{}, fmt.Errorf("store: the event counters cannot be stored: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return contracts.Event{}, fmt.Errorf("store: the event cannot be stored: %w", err)
	}
	return event, nil
}

// insert gives the event the next number, checks it and stores it encrypted.
func (s *Store) insert(ctx context.Context, tx *sql.Tx, event contracts.Event, b *buffer) (contracts.Event, error) {
	event.DeviceSequence = b.last + 1
	event.ReceivedAt = nil
	data, err := contracts.Encode(event)
	if err != nil {
		return contracts.Event{}, fmt.Errorf("store: %w", err)
	}
	sealed := s.seal(data, event.DeviceSequence, event.EventID)
	_, err = tx.ExecContext(ctx,
		"INSERT INTO events (tenant_id, device_sequence, event_id, droppable, size, ciphertext) VALUES (?, ?, ?, ?, ?, ?)",
		s.tenant, event.DeviceSequence, event.EventID, droppable(event), len(sealed), sealed)
	if err != nil {
		return contracts.Event{}, fmt.Errorf("store: the event cannot be stored: %w", err)
	}
	b.last++
	b.waiting++
	b.bytes += int64(len(sealed))
	return event, nil
}

// droppable says whether a full buffer may lose this event.
func droppable(event contracts.Event) bool {
	if event.Verdict != nil {
		return event.Verdict.Decision == "allow"
	}
	return event.EventType != "edge_health" && event.EventType != "connector_changed" && event.EventType != "approval_updated"
}

// makeRoom drops the oldest events that may be lost and records how many. It
// waits until a block of them can go, because the record about it takes one
// place itself and stays. Without a block the buffer grows to twice its limit.
func (s *Store) makeRoom(ctx context.Context, tx *sql.Tx, newest contracts.Event, b *buffer) error {
	var count, size, last int64
	isBlock := func() bool { return count >= 2 && (count > s.maxEvents/100 || size >= s.maxBytes/100) }

	rows, err := tx.QueryContext(ctx,
		"SELECT device_sequence, size FROM events WHERE tenant_id = ? AND droppable = 1 AND device_sequence < ? ORDER BY device_sequence",
		s.tenant, newest.DeviceSequence)
	if err != nil {
		return fmt.Errorf("store: the oldest events cannot be found: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for (!isBlock() || b.waiting-count >= s.maxEvents || b.bytes-size > s.maxBytes) && rows.Next() {
		var next int64
		if err := rows.Scan(&last, &next); err != nil {
			return fmt.Errorf("store: the oldest events cannot be read: %w", err)
		}
		count++
		size += next
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("store: the oldest events cannot be read: %w", err)
	}

	tooFull := func() bool { return b.waiting > 2*s.maxEvents || b.bytes > 2*s.maxBytes }
	if isBlock() || tooFull() && count >= 2 {
		result, err := tx.ExecContext(ctx,
			"DELETE FROM events WHERE tenant_id = ? AND droppable = 1 AND device_sequence <= ?", s.tenant, last)
		if err != nil {
			return fmt.Errorf("store: the oldest events cannot be dropped: %w", err)
		}
		if gone, err := result.RowsAffected(); err != nil || gone != count {
			return errors.New("store: the dropped events cannot be counted")
		}
		b.waiting -= count
		b.bytes -= size
		b.dropped += count
		if err := s.insertBufferFull(ctx, tx, newest.SchemaVersion, count, b); err != nil {
			return err
		}
	}
	if tooFull() {
		return errors.New("store: the event buffer is full")
	}
	return nil
}

// insertBufferFull stores the event that says how many events were lost.
func (s *Store) insertBufferFull(ctx context.Context, tx *sql.Tx, version string, dropped int64, b *buffer) error {
	id, err := ids.New("evt")
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	_, err = s.insert(ctx, tx, contracts.Event{
		SchemaVersion: version,
		EventID:       id,
		EventType:     "edge_health",
		OccurredAt:    time.Now().UTC().Format(timeFormat),
		TenantID:      s.tenant,
		Actor:         s.actor,
		Details:       jsontext.Value(fmt.Sprintf(`{"kind":"buffer_full","events_dropped":%d}`, dropped)),
	}, b)
	return err
}

// Events returns the newest events first.
func (s *Store) Events(ctx context.Context, limit int) ([]contracts.Event, error) {
	if limit < 1 || limit > maxRead {
		return nil, fmt.Errorf("store: the limit must be from 1 to %d", maxRead)
	}
	return s.read(ctx, "SELECT device_sequence, event_id, ciphertext FROM events WHERE tenant_id = ? ORDER BY device_sequence DESC LIMIT ?", s.tenant, limit)
}

// Unsent returns the oldest events, together at most about size bytes, but
// always one when there is one.
func (s *Store) Unsent(ctx context.Context, limit int, size int64) ([]contracts.Event, error) {
	if limit < 1 || limit > maxRead {
		return nil, fmt.Errorf("store: the limit must be from 1 to %d", maxRead)
	}
	return s.read(ctx, `SELECT device_sequence, event_id, ciphertext FROM (
	SELECT device_sequence, event_id, ciphertext, sum(size) OVER (ORDER BY device_sequence) - size AS before
	FROM (SELECT device_sequence, event_id, ciphertext, size FROM events WHERE tenant_id = ? ORDER BY device_sequence LIMIT ?)
) WHERE before < ? ORDER BY device_sequence`, s.tenant, limit, size)
}

func (s *Store) read(ctx context.Context, query string, values ...any) ([]contracts.Event, error) {
	rows, err := s.reader.QueryContext(ctx, query, values...)
	if err != nil {
		return nil, fmt.Errorf("store: the events cannot be read: %w", err)
	}
	defer func() { _ = rows.Close() }()
	events := []contracts.Event{}
	for rows.Next() {
		var sequence int64
		var id string
		var sealed []byte
		if err := rows.Scan(&sequence, &id, &sealed); err != nil {
			return nil, fmt.Errorf("store: the events cannot be read: %w", err)
		}
		data, err := s.unseal(sealed, sequence, id)
		if err != nil {
			return nil, fmt.Errorf("store: event %d was changed or belongs to another place", sequence)
		}
		event, err := contracts.Decode[contracts.Event](data)
		if err != nil {
			return nil, fmt.Errorf("store: event %d cannot be read", sequence)
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: the events cannot be read: %w", err)
	}
	return events, nil
}

// Forget deletes events that the server has, by their numbers. With lost they
// count as dropped, because the server never takes them.
func (s *Store) Forget(ctx context.Context, first, last int64, lost bool) error {
	if s.writer == nil {
		return errReadOnly
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // does nothing after a commit
	const which = " FROM events WHERE tenant_id = ? AND device_sequence BETWEEN ? AND ?"
	var count, size, dropped int64
	if err := tx.QueryRowContext(ctx, "SELECT count(*), coalesce(sum(size), 0)"+which, s.tenant, first, last).Scan(&count, &size); err != nil {
		return fmt.Errorf("store: the sent events cannot be counted: %w", err)
	}
	if lost {
		dropped = count
	}
	if _, err := tx.ExecContext(ctx, "DELETE"+which, s.tenant, first, last); err != nil {
		return fmt.Errorf("store: the sent events cannot be deleted: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		"UPDATE state SET waiting = waiting - ?, waiting_bytes = waiting_bytes - ?, dropped = dropped + ? WHERE tenant_id = ?",
		count, size, dropped, s.tenant); err != nil {
		return fmt.Errorf("store: the event counters cannot be stored: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: the sent events cannot be deleted: %w", err)
	}
	return nil
}

// ForgetOld deletes the events of a computer without a server that are older than
// EventTime. The clock of this computer counts, at the moment when it made the ID
// of the event, right before it stored it. One call deletes only some of them.
// An enrolled device keeps every event until the server has it. There this only
// deletes what is left from the time before it enrolled, because nobody gets that.
func (s *Store) ForgetOld(ctx context.Context, now time.Time) error {
	if s.writer == nil {
		return errReadOnly
	}
	tenant := s.tenant
	if s.actor.UserID != ids.LocalUser {
		tenant = ids.LocalTenant
	}
	old, err := ids.First("evt", now.Add(-EventTime))
	if err != nil {
		return fmt.Errorf("store: old events cannot be found: %w", err)
	}
	future, err := ids.First("evt", now.Add(clockError))
	if err != nil {
		return fmt.Errorf("store: old events cannot be found: %w", err)
	}
	const newestOld = "SELECT max(device_sequence) FROM events WHERE tenant_id = ?1 AND event_id < ?2"
	var newest sql.NullInt64
	if err := s.reader.QueryRowContext(ctx, newestOld, tenant, old).Scan(&newest); err != nil {
		return fmt.Errorf("store: old events cannot be found: %w", err)
	}
	if !newest.Valid {
		return nil
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // does nothing after a commit
	// An event from the future was made while the clock was wrong. It is old when
	// one that came after it is old.
	const which = ` FROM events WHERE tenant_id = ?1 AND device_sequence IN (
	SELECT device_sequence FROM events WHERE tenant_id = ?1 AND (event_id < ?2 OR event_id >= ?3 AND device_sequence < ?4)
	ORDER BY device_sequence LIMIT ?5)`
	values := []any{tenant, old, future, newest.Int64, maxTooOld}
	var count, size int64
	err = tx.QueryRowContext(ctx, "SELECT count(*), coalesce(sum(size), 0)"+which, values...).Scan(&count, &size)
	if err == nil {
		_, err = tx.ExecContext(ctx, "DELETE"+which, values...)
	}
	if err == nil {
		_, err = tx.ExecContext(ctx, "UPDATE state SET waiting = waiting - ?, waiting_bytes = waiting_bytes - ? WHERE tenant_id = ?", count, size, tenant)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return fmt.Errorf("store: old events cannot be deleted: %w", err)
	}
	return nil
}

func (s *Store) seal(data []byte, sequence int64, id string) []byte {
	return s.sealer.Seal(nil, nil, data, s.place(sequence, id))
}

func (s *Store) unseal(sealed []byte, sequence int64, id string) ([]byte, error) {
	return s.sealer.Open(nil, nil, sealed, s.place(sequence, id))
}

// place names the one row where a ciphertext is valid. The tenant and device
// IDs are checked and hold no line break, so two places never look the same.
func (s *Store) place(sequence int64, id string) []byte {
	return fmt.Appendf(nil, "%d\n%s\n%s\n%d\n%s", sealVersion, s.tenant, s.device, sequence, id)
}
