package store

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"
)

const (
	maxEvidence      = 256 << 10 // bytes of one content
	maxEvidenceTotal = 64 << 20
	clockError       = time.Hour
)

// ErrDamaged means that somebody changed what is kept behind an event.
var ErrDamaged = errors.New("store: the evidence was changed or belongs to another place")

// Evidence is the full content behind one event. The caller has already replaced
// passwords and keys in it.
type Evidence struct {
	Kind string `json:"kind"` // input, answer or message
	Text string `json:"text"`
	Cut  bool   `json:"cut"` // it was longer
	// Hours says how long it is kept.
	Hours int `json:"-"`
}

// keepEvidence stores the content behind an event. When there is too much of it,
// the oldest goes first.
func (s *Store) keepEvidence(ctx context.Context, tx *sql.Tx, eventID string, evidence *Evidence, now time.Time) error {
	if evidence == nil || evidence.Hours <= 0 {
		return nil
	}
	kept := *evidence
	if len(kept.Text) > maxEvidence {
		kept.Text, kept.Cut = strings.ToValidUTF8(kept.Text[:maxEvidence], ""), true
	}
	data, err := json.Marshal(kept)
	if err != nil {
		return errors.New("store: the evidence cannot be written as JSON")
	}
	sealed := s.sealer.Seal(nil, nil, data, s.evidencePlace(eventID))
	if _, err := tx.ExecContext(ctx, "INSERT INTO evidence (tenant_id, event_id, made, until, size, content) VALUES (?, ?, ?, ?, ?, ?)",
		s.tenant, eventID, now.Unix(), now.Add(time.Duration(kept.Hours)*time.Hour).Unix(), len(sealed), sealed); err != nil {
		return fmt.Errorf("store: the evidence cannot be stored: %w", err)
	}
	var total int64
	if err := tx.QueryRowContext(ctx, "UPDATE state SET evidence_bytes = evidence_bytes + ? WHERE tenant_id = ? RETURNING evidence_bytes",
		len(sealed), s.tenant).Scan(&total); err != nil {
		return fmt.Errorf("store: the evidence cannot be counted: %w", err)
	}
	if total <= s.maxEvidence {
		return nil
	}
	rows, err := tx.QueryContext(ctx, "SELECT number, size FROM evidence WHERE tenant_id = ? ORDER BY number", s.tenant)
	if err != nil {
		return fmt.Errorf("store: the oldest evidence cannot be found: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var last int64
	for total > s.maxEvidence && rows.Next() {
		var size int64
		if err := rows.Scan(&last, &size); err != nil {
			return fmt.Errorf("store: the oldest evidence cannot be read: %w", err)
		}
		total -= size
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("store: the oldest evidence cannot be read: %w", err)
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM evidence WHERE tenant_id = ? AND number <= ?", s.tenant, last)
	if err == nil {
		_, err = tx.ExecContext(ctx, "UPDATE state SET evidence_bytes = ? WHERE tenant_id = ?", total, s.tenant)
	}
	if err != nil {
		return fmt.Errorf("store: the oldest evidence cannot be deleted: %w", err)
	}
	return nil
}

// Evidence returns what is kept behind an event, or nothing.
func (s *Store) Evidence(ctx context.Context, eventID string, now time.Time) (*Evidence, error) {
	var sealed []byte
	err := s.reader.QueryRowContext(ctx, "SELECT content FROM evidence WHERE tenant_id = ? AND event_id = ? AND until > ?", s.tenant, eventID, now.Unix()).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: the evidence cannot be read: %w", err)
	}
	data, err := s.sealer.Open(nil, nil, sealed, s.evidencePlace(eventID))
	if err != nil {
		return nil, ErrDamaged
	}
	var kept Evidence
	if json.Unmarshal(data, &kept) != nil {
		return nil, ErrDamaged
	}
	return &kept, nil
}

// CleanEvidence deletes what is older than so many hours, or older than it was
// meant to be. With 0 hours it deletes everything.
func (s *Store) CleanEvidence(ctx context.Context, now time.Time, hours int) error {
	if s.writer == nil {
		return errReadOnly
	}
	// Something from the future was made while the clock was wrong. Nobody knows its age.
	const old = " FROM evidence WHERE tenant_id = ?1 AND (?2 = 0 OR until <= ?3 OR made + ?2 * 3600 <= ?3 OR made > ?4)"
	values := []any{s.tenant, hours, now.Unix(), now.Add(clockError).Unix()}
	var found bool
	if err := s.reader.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1"+old+")", values...).Scan(&found); err != nil {
		return fmt.Errorf("store: old evidence cannot be found: %w", err)
	}
	if !found {
		return nil
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // does nothing after a commit
	var size int64
	err = tx.QueryRowContext(ctx, "SELECT coalesce(sum(size), 0)"+old, values...).Scan(&size)
	if err == nil {
		_, err = tx.ExecContext(ctx, "DELETE"+old, values...)
	}
	if err == nil {
		_, err = tx.ExecContext(ctx, "UPDATE state SET evidence_bytes = evidence_bytes - ? WHERE tenant_id = ?", size, s.tenant)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return fmt.Errorf("store: old evidence cannot be deleted: %w", err)
	}
	return nil
}

func (s *Store) evidencePlace(eventID string) []byte {
	return fmt.Appendf(nil, "evidence\n%s\n%s\n%s", s.tenant, s.device, eventID)
}

// changePerson deletes the evidence of everybody who used this database before,
// and forgets the orders for them.
func (s *Store) changePerson(ctx context.Context, tx *sql.Tx) error {
	var device, user string
	if err := tx.QueryRowContext(ctx, "SELECT device_id, user_id FROM state WHERE tenant_id = ?", s.tenant).Scan(&device, &user); err != nil {
		return fmt.Errorf("store: the person cannot be read: %w", err)
	}
	if device != s.device && s.from == "" {
		return nil // verify refuses this database
	}
	same := ""
	if device == s.device && user == s.actor.UserID {
		same = s.tenant
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM evidence WHERE tenant_id <> ?", same)
	if err == nil {
		_, err = tx.ExecContext(ctx, "UPDATE state SET evidence_bytes = 0 WHERE tenant_id <> ?", same)
	}
	if err == nil && same == "" {
		_, err = tx.ExecContext(ctx, `
UPDATE state SET orders_at = CASE WHEN user_id = ?1 THEN orders_at ELSE '' END, user_id = ?1 WHERE tenant_id = ?2`, s.actor.UserID, s.tenant)
	}
	if err != nil {
		return fmt.Errorf("store: the evidence of another person cannot be deleted: %w", err)
	}
	return nil
}

// OrdersAt returns when the newest orders of the server were made, or nothing.
// The file with the orders cannot say that itself when somebody deletes it or
// puts an older one there.
func (s *Store) OrdersAt(ctx context.Context) (at time.Time, err error) {
	var text string
	if err := s.reader.QueryRowContext(ctx, "SELECT orders_at FROM state WHERE tenant_id = ?", s.tenant).Scan(&text); err != nil {
		return at, fmt.Errorf("store: the time of the orders cannot be read: %w", err)
	}
	if text == "" {
		return at, nil
	}
	if at, err = time.Parse(timeFormat, text); err != nil {
		return at, errors.New("store: the time of the orders is damaged")
	}
	return at, nil
}

// SetOrdersAt remembers that.
func (s *Store) SetOrdersAt(ctx context.Context, at time.Time) error {
	if s.writer == nil {
		return errReadOnly
	}
	if _, err := s.writer.ExecContext(ctx, "UPDATE state SET orders_at = ? WHERE tenant_id = ?", at.UTC().Format(timeFormat), s.tenant); err != nil {
		return fmt.Errorf("store: the time of the orders cannot be stored: %w", err)
	}
	return nil
}

// Above returns a session, its parent if it has one, and all that are above them.
func (s *Store) Above(ctx context.Context, sessionID, parentID string) ([]string, error) {
	return lineOf(ctx, s.reader, s.tenant, sessionID, parentID)
}

// AboveIn is Above for a program that has no key. The links between sessions are
// not encrypted. Without a database, nobody knows more than the two IDs.
func AboveIn(ctx context.Context, path, tenant, sessionID, parentID string) ([]string, error) {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return []string{sessionID, parentID}, nil
	}
	reader, err := connect(path, "ro", 1)
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()
	return lineOf(ctx, reader, tenant, sessionID, parentID)
}

// KnownIn is Known for a program that has no key.
func KnownIn(ctx context.Context, path, tenant, sessionID string) (known bool, err error) {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	reader, err := connect(path, "ro", 1)
	if err != nil {
		return false, err
	}
	defer func() { _ = reader.Close() }()
	err = reader.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sessions WHERE tenant_id = ? AND session_id = ?)", tenant, sessionID).Scan(&known)
	return known, err
}

func lineOf(ctx context.Context, from *sql.DB, tenant, sessionID, parentID string) ([]string, error) {
	const query = `
WITH RECURSIVE line (session_id) AS (
	SELECT ?2
	UNION
	SELECT ?3
	UNION
	SELECT one.parent_session_id FROM line JOIN sessions AS one ON one.tenant_id = ?1 AND one.session_id = line.session_id
	WHERE one.parent_session_id IS NOT NULL
	UNION
	SELECT one.parent_session_id FROM line JOIN former_parents AS one ON one.tenant_id = ?1 AND one.session_id = line.session_id
	LIMIT ?4
) SELECT session_id FROM line`
	rows, err := from.QueryContext(ctx, query, tenant, sessionID, parentID, maxBelow+1)
	if err != nil {
		return nil, fmt.Errorf("store: the sessions above cannot be read: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var found []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("store: the sessions above cannot be read: %w", err)
		}
		found = append(found, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: the sessions above cannot be read: %w", err)
	}
	if len(found) > maxBelow {
		return nil, fmt.Errorf("store: more than %d sessions above this one", maxBelow)
	}
	return found, nil
}
