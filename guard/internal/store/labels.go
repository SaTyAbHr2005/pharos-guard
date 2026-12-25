package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

const maxBelow = 10_000

// A label is stored as one bit, so that adding one can never remove another.
// Never change this order: the bits are on people's disks. It is also the
// sorted order, so labelNames returns sorted lists.
var knownLabels = []string{"confidential", "personal_data", "secret", "untrusted_content"}

// uncheckedShift moves the bit of a label that a session has only because
// something was not checked. Such a label counts for the session, and it does
// not stick to the files that the session writes. On the disk it has a column of
// its own.
const (
	uncheckedShift = 4
	sureBits       = 1<<uncheckedShift - 1
)

func labelBits(labels []string) (int64, error) {
	var bits int64
	for _, label := range labels {
		at := slices.Index(knownLabels, label)
		if at < 0 {
			return 0, errors.New("store: unknown label")
		}
		bits |= 1 << at
	}
	return bits, nil
}

// allNames returns the labels with and without a check.
func allNames(bits int64) []string { return labelNames(bits | bits>>uncheckedShift) }

// labelNames returns only the labels that are sure.
func labelNames(bits int64) []string {
	names := make([]string, 0, len(knownLabels))
	for at, label := range knownLabels {
		if bits&(1<<at) != 0 {
			names = append(names, label)
		}
	}
	return names
}

// Labels returns the labels of a session. A session that is seen for the first
// time starts with the labels of its parent.
func (s *Store) Labels(ctx context.Context, session contracts.Session) ([]string, error) {
	parent, err := parentOf(session)
	if err != nil {
		return nil, err
	}
	// Most sessions are known, and reading does not wait for a writer.
	bits, _, complete, err := s.lookUp(ctx, s.reader, session.ID, parent)
	if err != nil {
		return nil, err
	}
	if complete {
		return allNames(bits), nil
	}
	if s.writer == nil {
		return nil, errReadOnly
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // does nothing after a commit
	if bits, err = s.addLabels(ctx, tx, session, 0); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("store: the session cannot be stored: %w", err)
	}
	return allNames(bits), nil
}

// ChildLabels returns the labels of every session that has this one as its
// parent, at any depth. With too many sessions it returns the labels it found
// and an error.
func (s *Store) ChildLabels(ctx context.Context, sessionID string) ([]string, error) {
	if !validID(sessionID, "ses_") {
		return nil, errors.New("store: the session ID is not valid")
	}
	bits, err := s.below(ctx, s.reader, sessionID)
	return allNames(bits), err
}

// SureLabels returns the labels of a session and of those below it, without the
// ones that it has only because something was not checked.
func (s *Store) SureLabels(ctx context.Context, sessionID string) ([]string, error) {
	own, _, _, err := s.lookUp(ctx, s.reader, sessionID, "")
	if err != nil {
		return nil, err
	}
	below, err := s.below(ctx, s.reader, sessionID)
	return labelNames(own | below), err
}

func (s *Store) below(ctx context.Context, from querier, sessionID string) (int64, error) {
	// UNION drops rows that were already found, so sessions in a circle end.
	// CROSS JOIN and the named index keep this fast. Without them SQLite reads
	// all sessions again for each one that it found.
	const query = `
WITH RECURSIVE below (session_id, labels) AS (
	SELECT session_id, labels | (unchecked << 4) FROM sessions INDEXED BY sessions_by_parent
	WHERE tenant_id = ?1 AND parent_session_id = ?2
	UNION
	SELECT child.session_id, child.labels | (child.unchecked << 4) FROM below
	CROSS JOIN sessions AS child INDEXED BY sessions_by_parent
	ON child.tenant_id = ?1 AND child.parent_session_id = below.session_id
	LIMIT ?3
)
SELECT count(*), coalesce(max(labels & 1) | max(labels & 2) | max(labels & 4) | max(labels & 8)
	| max(labels & 16) | max(labels & 32) | max(labels & 64) | max(labels & 128), 0) FROM below`
	var count, bits int64
	if err := from.QueryRowContext(ctx, query, s.tenant, sessionID, maxBelow+1).Scan(&count, &bits); err != nil {
		return 0, fmt.Errorf("store: the sessions below cannot be read: %w", err)
	}
	if count > maxBelow {
		return bits, fmt.Errorf("store: more than %d sessions below this one", maxBelow)
	}
	return bits, nil
}

// parentOf checks the IDs and returns the parent, or nothing. A session that
// names itself has no parent.
func parentOf(session contracts.Session) (string, error) {
	if !validID(session.ID, "ses_") {
		return "", errors.New("store: the session ID is not valid")
	}
	if session.ParentSessionID == nil || *session.ParentSessionID == session.ID {
		return "", nil
	}
	if !validID(*session.ParentSessionID, "ses_") {
		return "", errors.New("store: the ID of the parent session is not valid")
	}
	return *session.ParentSessionID, nil
}

// OriginKnown says whether Pharos has seen the parent that this session named,
// and the parents above it. It is false for a copy of a conversation that nobody
// can trace back yet, and for the sub-agents of such a copy.
func (s *Store) OriginKnown(ctx context.Context, sessionID string) (bool, error) {
	const query = `
WITH RECURSIVE line (session_id) AS (
	SELECT ?2
	UNION
	SELECT one.parent_session_id FROM line JOIN sessions AS one ON one.tenant_id = ?1 AND one.session_id = line.session_id
	WHERE one.parent_session_id IS NOT NULL
	LIMIT ?3
)
SELECT NOT EXISTS (SELECT 1 FROM line WHERE session_id <> ?2
	AND NOT EXISTS (SELECT 1 FROM sessions WHERE tenant_id = ?1 AND session_id = line.session_id))`
	var known bool
	if err := s.reader.QueryRowContext(ctx, query, s.tenant, sessionID, maxBelow).Scan(&known); err != nil {
		return false, fmt.Errorf("store: the parent of a session cannot be read: %w", err)
	}
	return known, nil
}

// family is a session, the ones above it, and everything below the first of them.
const family = `
WITH RECURSIVE line (session_id) AS (
	SELECT ?2
	UNION
	SELECT one.parent_session_id FROM line JOIN sessions AS one ON one.tenant_id = ?1 AND one.session_id = line.session_id
	WHERE one.parent_session_id IS NOT NULL
	LIMIT ?3
), family (session_id) AS (
	SELECT session_id FROM line
	UNION
	SELECT child.session_id FROM family CROSS JOIN sessions AS child INDEXED BY sessions_by_parent
	ON child.tenant_id = ?1 AND child.parent_session_id = family.session_id
	LIMIT ?3
)`

// SuspectOrders remembers that a session got a text that seems to give orders to
// the agent. The session must be stored already.
func (s *Store) SuspectOrders(ctx context.Context, sessionID string) error {
	if s.writer == nil {
		return errReadOnly
	}
	if _, err := s.writer.ExecContext(ctx, "UPDATE sessions SET orders = 1 WHERE tenant_id = ? AND session_id = ?", s.tenant, sessionID); err != nil {
		return fmt.Errorf("store: the session cannot be stored: %w", err)
	}
	return nil
}

// OrdersSuspected says whether this session, or one that belongs to it, got such
// a text.
func (s *Store) OrdersSuspected(ctx context.Context, sessionID string) (bool, error) {
	var found bool
	err := s.reader.QueryRowContext(ctx, family+`
SELECT EXISTS (SELECT 1 FROM family JOIN sessions AS one ON one.tenant_id = ?1 AND one.session_id = family.session_id WHERE one.orders = 1)`,
		s.tenant, sessionID, maxBelow+1).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("store: the session cannot be read: %w", err)
	}
	return found, nil
}

// Known says whether this session was seen before.
func (s *Store) Known(ctx context.Context, sessionID string) (bool, error) {
	var known bool
	err := s.reader.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sessions WHERE tenant_id = ? AND session_id = ?)", s.tenant, sessionID).Scan(&known)
	if err != nil {
		return false, fmt.Errorf("store: the session cannot be read: %w", err)
	}
	return known, nil
}

// lookUp reads a session. It is complete when it is stored and no parent has
// to be added to it. old is the parent that it had until now.
func (s *Store) lookUp(ctx context.Context, from querier, id, parent string) (bits int64, old string, complete bool, err error) {
	var stored sql.NullString
	err = from.QueryRowContext(ctx, "SELECT labels | (unchecked << 4), parent_session_id FROM sessions WHERE tenant_id = ? AND session_id = ?", s.tenant, id).
		Scan(&bits, &stored)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, fmt.Errorf("store: the session cannot be read: %w", err)
	}
	return bits, stored.String, parent == "" || stored.String == parent, nil
}

// addLabels makes the session if needed, adds labels and returns all of them.
// A session takes the labels of every parent it names, once. It can name
// another one later, when its origin was not known before.
func (s *Store) addLabels(ctx context.Context, tx *sql.Tx, session contracts.Session, added int64) (int64, error) {
	parent, err := parentOf(session)
	if err != nil {
		return 0, err
	}
	bits, old, complete, err := s.lookUp(ctx, tx, session.ID, parent)
	if err != nil {
		return 0, err
	}
	if complete && bits|added == bits {
		return bits, nil
	}
	bits |= added
	if !complete && old != "" {
		// The old parent must not forget what it learned from this session.
		if _, err := tx.ExecContext(ctx, "UPDATE sessions SET labels = labels | ?, unchecked = unchecked | ? WHERE tenant_id = ? AND session_id = ?",
			bits&sureBits, bits>>uncheckedShift, s.tenant, old); err != nil {
			return 0, fmt.Errorf("store: the parent session cannot be stored: %w", err)
		}
		// When the old parent is stopped, this session still belongs to it.
		if _, err := tx.ExecContext(ctx, "INSERT INTO former_parents (tenant_id, session_id, parent_session_id) VALUES (?, ?, ?) ON CONFLICT DO NOTHING",
			s.tenant, session.ID, old); err != nil {
			return 0, fmt.Errorf("store: the old parent session cannot be stored: %w", err)
		}
	}
	if !complete && parent != "" {
		inherited, _, _, err := s.lookUp(ctx, tx, parent, "")
		if err != nil {
			return 0, err
		}
		// What another sub-agent has read counts for the parent at once, so it
		// also counts for the next sub-agent.
		below, err := s.below(ctx, tx, parent)
		if err != nil {
			return 0, err
		}
		bits |= inherited | below
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO sessions (tenant_id, session_id, parent_session_id, labels, unchecked) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (tenant_id, session_id) DO UPDATE SET
	labels = labels | excluded.labels,
	unchecked = unchecked | excluded.unchecked,
	parent_session_id = coalesce(excluded.parent_session_id, parent_session_id)`,
		s.tenant, session.ID, sql.NullString{String: parent, Valid: parent != ""}, bits&sureBits, bits>>uncheckedShift)
	if err != nil {
		return 0, fmt.Errorf("store: the session cannot be stored: %w", err)
	}
	return bits, nil
}
