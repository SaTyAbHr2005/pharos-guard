package store

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

const (
	maxMarks    = 10_000
	maxMarkPath = 8192
	markTime    = 90 * 24 * time.Hour

	// RecentTime is how long the effects of a session count.
	RecentTime = 10 * time.Minute
)

// Mark is a place that holds something with a label, such as a copy of a
// private file. The path is in the fixed spelling.
type Mark struct {
	Path   string
	Labels []string
}

// Kept is what the store remembers with an event, besides the labels of the session.
type Kept struct {
	Marks   []Mark
	Effects map[string]int64 // how many of each type the action has
	// Unchecked are labels that the session gets only because something was not checked.
	Unchecked []string
}

type mark struct{ labels, until int64 }

// marks holds every mark in memory, because the paths are encrypted on the disk
// and a search in a folder needs all of them.
type marks struct {
	sync.RWMutex
	byPath map[string]mark
}

// LabelsAt returns the labels of a place and of every folder above it.
func (s *Store) LabelsAt(path string, now time.Time) []string {
	s.marks.RLock()
	defer s.marks.RUnlock()
	var bits int64
	if len(s.marks.byPath) > 0 {
		for place := path; place != ""; place = above(place) {
			if found := s.marks.byPath[place]; found.until > now.Unix() {
				bits |= found.labels
			}
		}
	}
	return labelNames(bits)
}

// HasMarks says whether there is any mark.
func (s *Store) HasMarks() bool {
	s.marks.RLock()
	defer s.marks.RUnlock()
	return len(s.marks.byPath) > 0
}

// AllLabels returns the labels of all marks together.
func (s *Store) AllLabels(now time.Time) []string {
	s.marks.RLock()
	defer s.marks.RUnlock()
	var bits int64
	for _, one := range s.marks.byPath {
		if one.until > now.Unix() {
			bits |= one.labels
		}
	}
	return labelNames(bits)
}

// MarksBelow returns the marks inside a folder, sorted by path.
func (s *Store) MarksBelow(folder string, now time.Time) []Mark {
	folder = strings.TrimSuffix(folder, "/") + "/"
	s.marks.RLock()
	defer s.marks.RUnlock()
	var found []Mark
	for path, one := range s.marks.byPath {
		if one.until > now.Unix() && strings.HasPrefix(path, folder) {
			found = append(found, Mark{path, labelNames(one.labels)})
		}
	}
	slices.SortFunc(found, func(a, b Mark) int { return strings.Compare(a.Path, b.Path) })
	return found
}

// above returns the folder that holds a place, or nothing. C:/ and / keep their slash.
func above(path string) string {
	rest := strings.TrimSuffix(path, "/")
	cut := strings.LastIndexByte(rest, '/')
	switch {
	case cut < 0 || strings.HasSuffix(rest[:cut], "/"): // C: or //server
		return ""
	case cut == 0 || rest[cut-1] == ':':
		return rest[:cut+1]
	}
	return rest[:cut]
}

func (s *Store) markName(path string) []byte {
	mac := hmac.New(sha256.New, s.markKey)
	mac.Write([]byte(path))
	return mac.Sum(nil)
}

// markPlace names the row where the path is valid. It has no company and no
// device, because the marks stay when this computer enrols.
func markPlace(name []byte) []byte { return fmt.Appendf(nil, "mark\n%x", name) }

// loadMarks reads the marks of this company into the memory.
func (s *Store) loadMarks(ctx context.Context) error {
	s.marks.byPath = map[string]mark{}
	rows, err := s.reader.QueryContext(ctx, "SELECT name, path, labels, until FROM marks WHERE tenant_id = ?", s.tenant)
	if err != nil {
		return fmt.Errorf("store: the marks cannot be read: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name, sealed []byte
		var one mark
		if err := rows.Scan(&name, &sealed, &one.labels, &one.until); err != nil {
			return fmt.Errorf("store: the marks cannot be read: %w", err)
		}
		path, err := s.sealer.Open(nil, nil, sealed, markPlace(name))
		if err != nil {
			return errors.New("store: a mark was changed")
		}
		s.marks.byPath[string(path)] = one
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("store: the marks cannot be read: %w", err)
	}
	return nil
}

// addMarks stores marks and returns what the memory must hold afterwards.
func (s *Store) addMarks(ctx context.Context, tx *sql.Tx, added []Mark, now time.Time) (map[string]mark, error) {
	changed := map[string]mark{}
	for _, one := range added {
		bits, err := labelBits(one.Labels)
		if err != nil {
			return nil, err
		}
		if one.Path == "" || len(one.Path) > maxMarkPath {
			return nil, errors.New("store: the path of a mark is not valid")
		}
		s.marks.RLock()
		old := s.marks.byPath[one.Path]
		s.marks.RUnlock()
		if known, again := changed[one.Path]; again {
			old = known
		}
		if old.until <= now.Unix() {
			old.labels = 0
		}
		next := mark{old.labels | bits, now.Add(markTime).Unix()}
		// An agent often writes one file many times. One new date a day is enough.
		if next.labels == old.labels && next.until-old.until < 24*60*60 {
			continue
		}
		name := s.markName(one.Path)
		_, err = tx.ExecContext(ctx, `
INSERT INTO marks (tenant_id, name, path, labels, until) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (tenant_id, name) DO UPDATE SET labels = excluded.labels, until = excluded.until`,
			s.tenant, name, s.sealer.Seal(nil, nil, []byte(one.Path), markPlace(name)), next.labels, next.until)
		if err != nil {
			return nil, fmt.Errorf("store: a mark cannot be stored: %w", err)
		}
		changed[one.Path] = next
	}
	return changed, nil
}

// remember puts marks that are on the disk into the memory. When there are too
// many, those that end first go away, and it returns their number.
func (s *Store) remember(ctx context.Context, changed map[string]mark, now time.Time) (int, error) {
	lost, before := s.keepInMemory(changed, now)
	if before == 0 {
		return 0, nil
	}
	if _, err := s.writer.ExecContext(ctx, "DELETE FROM marks WHERE tenant_id = ? AND until < ?", s.tenant, before); err != nil {
		return lost, fmt.Errorf("store: old marks cannot be deleted: %w", err)
	}
	return lost, nil
}

// keepInMemory also returns the time before which marks went away, or 0.
func (s *Store) keepInMemory(changed map[string]mark, now time.Time) (lost int, before int64) {
	if len(changed) == 0 {
		return 0, 0
	}
	s.marks.Lock()
	defer s.marks.Unlock()
	maps.Copy(s.marks.byPath, changed)
	if len(s.marks.byPath) <= maxMarks {
		return 0, 0
	}
	paths := slices.SortedFunc(maps.Keys(s.marks.byPath), func(a, b string) int {
		return cmp.Compare(s.marks.byPath[a].until, s.marks.byPath[b].until)
	})
	// A few more than needed, so that this does not happen with every mark.
	gone := len(paths) - maxMarks + maxMarks/100
	for _, path := range paths[:gone] {
		if s.marks.byPath[path].until > now.Unix() {
			lost++
		}
		delete(s.marks.byPath, path)
	}
	return lost, s.marks.byPath[paths[gone]].until
}

// addEffects counts what an action does in its session.
func (s *Store) addEffects(ctx context.Context, tx *sql.Tx, session string, effects map[string]int64, now time.Time) error {
	if len(effects) == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM effects WHERE tenant_id = ? AND at <= ?", s.tenant, now.Add(-RecentTime).UnixMilli()); err != nil {
		return fmt.Errorf("store: old counts cannot be deleted: %w", err)
	}
	for kind, count := range effects {
		if _, err := tx.ExecContext(ctx, "INSERT INTO effects (tenant_id, session_id, at, type, count) VALUES (?, ?, ?, ?, ?)",
			s.tenant, session, now.UnixMilli(), kind, count); err != nil {
			return fmt.Errorf("store: the effects cannot be counted: %w", err)
		}
	}
	return nil
}

// RecentEffects returns how many effects of each type a session had just now,
// together with its whole family: the sessions above it, and everything below
// the first of them. Otherwise each started agent would have a limit of its own.
func (s *Store) RecentEffects(ctx context.Context, session string, now time.Time) (map[string]int64, error) {
	rows, err := s.reader.QueryContext(ctx, `
WITH RECURSIVE line (session_id) AS (
	SELECT ?2
	UNION
	SELECT one.parent_session_id FROM line JOIN sessions AS one ON one.tenant_id = ?1 AND one.session_id = line.session_id
	WHERE one.parent_session_id IS NOT NULL
	LIMIT ?4
), family (session_id) AS (
	SELECT session_id FROM line
	UNION
	SELECT child.session_id FROM family CROSS JOIN sessions AS child INDEXED BY sessions_by_parent
	ON child.tenant_id = ?1 AND child.parent_session_id = family.session_id
	LIMIT ?4
)
SELECT '', count(*) FROM family
UNION ALL
SELECT type, sum(count) FROM effects WHERE tenant_id = ?1 AND at > ?3 AND session_id IN (SELECT session_id FROM family) GROUP BY type`,
		s.tenant, session, now.Add(-RecentTime).UnixMilli(), maxBelow+1)
	if err != nil {
		return nil, fmt.Errorf("store: the effects cannot be counted: %w", err)
	}
	defer func() { _ = rows.Close() }()
	found := map[string]int64{}
	for rows.Next() {
		var kind string
		var count int64
		if err := rows.Scan(&kind, &count); err != nil {
			return nil, fmt.Errorf("store: the effects cannot be counted: %w", err)
		}
		found[kind] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: the effects cannot be counted: %w", err)
	}
	sessions := found[""]
	delete(found, "")
	if sessions > maxBelow {
		return found, fmt.Errorf("store: more than %d sessions belong together", maxBelow)
	}
	return found, nil
}

// timeOf reads the time of an event, which was checked before.
func timeOf(event contracts.Event) time.Time {
	at, err := time.Parse(timeFormat, event.OccurredAt)
	if err != nil {
		return time.Now()
	}
	return at
}
