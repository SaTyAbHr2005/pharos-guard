package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

func withEvidence(t testing.TB, s *Store, at time.Time, content string, hours int) string {
	t.Helper()
	event := decided(t, session(t), "deny")
	event.OccurredAt = at.UTC().Format(timeFormat)
	if _, _, err := s.RecordWith(t.Context(), event, nil, Kept{Evidence: &Evidence{Kind: "input", Text: content, Hours: hours}}); err != nil {
		t.Fatal(err)
	}
	return event.EventID
}

func (s *Store) has(t testing.TB, event string, now time.Time) bool {
	t.Helper()
	found, err := s.Evidence(t.Context(), event, now)
	if err != nil {
		t.Fatal(err)
	}
	return found != nil
}

// sizes returns what the store counts and what is there.
func sizes(t testing.TB, s *Store) (counted, real int64) {
	t.Helper()
	if err := s.reader.QueryRow("SELECT evidence_bytes, (SELECT coalesce(sum(size), 0) FROM evidence) FROM state WHERE tenant_id = ?", s.tenant).Scan(&counted, &real); err != nil {
		t.Fatal(err)
	}
	return counted, real
}

func TestEvidenceIsEncryptedAndBound(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	s, now := open(t, options(path)), time.Now()
	first, second := withEvidence(t, s, now, "a plain sentence", 1), withEvidence(t, s, now, "another one", 1)
	for _, name := range []string{path, path + "-wal"} {
		if data, err := os.ReadFile(name); err == nil && bytes.Contains(data, []byte("plain sentence")) {
			t.Errorf("%s holds the content", filepath.Base(name))
		}
	}
	if found, err := s.Evidence(t.Context(), first, now); err != nil || found == nil || found.Text != "a plain sentence" || found.Kind != "input" || found.Cut {
		t.Errorf("got %+v, %v", found, err)
	}
	if s.has(t, newID(t, "evt"), now) || s.has(t, first, now.Add(time.Hour+time.Second)) {
		t.Error("something is there that should not be")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	change(t, path, "UPDATE evidence SET content = (SELECT content FROM evidence WHERE event_id = ?) WHERE event_id = ?", first, second)
	s = open(t, options(path))
	if _, err := s.Evidence(t.Context(), second, now); !errors.Is(err, ErrDamaged) {
		t.Errorf("the content of another event: %v", err)
	}
}

func TestEvidenceHasLimits(t *testing.T) {
	s, now := fresh(t), time.Now()
	long := withEvidence(t, s, now, "x"+strings.Repeat("ü", maxEvidence), 1)
	found, err := s.Evidence(t.Context(), long, now)
	if err != nil || !found.Cut || len(found.Text) != maxEvidence-1 || !strings.HasSuffix(found.Text, "ü") {
		t.Errorf("%d bytes, %v", len(found.Text), err)
	}
	s.maxEvidence = 10_000
	var all []string
	for range 30 {
		all = append(all, withEvidence(t, s, now, strings.Repeat("a", 900), 1))
	}
	if s.has(t, long, now) || s.has(t, all[0], now) || !s.has(t, all[29], now) || !s.has(t, all[25], now) {
		t.Error("not the oldest went first")
	}
	if counted, real := sizes(t, s); counted != real || real > 10_000 || real < 8000 {
		t.Errorf("counted %d, there are %d", counted, real)
	}
	if s := fresh(t); s.maxEvidence != 64<<20 {
		t.Errorf("the limit is %d", s.maxEvidence)
	}
}

func TestEvidenceEnds(t *testing.T) {
	s, now := fresh(t), time.Now()
	clean := func(at time.Time, hours int, want ...string) {
		t.Helper()
		if err := s.CleanEvidence(t.Context(), at, hours); err != nil {
			t.Fatal(err)
		}
		var left []string
		rows, err := s.reader.Query("SELECT event_id FROM evidence ORDER BY number")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			left = append(left, id)
		}
		if !slices.Equal(left, want) {
			t.Errorf("%v are left, want %v", left, want)
		}
		if counted, real := sizes(t, s); counted != real {
			t.Errorf("counted %d, there are %d", counted, real)
		}
	}
	short, long := withEvidence(t, s, now, "a", 1), withEvidence(t, s, now, "b", 72)
	future := withEvidence(t, s, now.Add(48*time.Hour), "c", 1)
	clean(now.Add(47*time.Hour+30*time.Minute), 72, long, future)
	clean(now.Add(47*time.Hour+30*time.Minute), 24, future) // the company wants less now
	clean(now, 72)                                          // the clock was wrong
	short = withEvidence(t, s, now, "a", 1)
	clean(now, 1, short)
	clean(now, 0)
}

func TestEvidenceOfAnotherDeviceOrPerson(t *testing.T) {
	with := options(filepath.Join(t.TempDir(), "edge.db"))
	with.From, with.UserID = "ten_local", newID(t, "usr")
	now := time.Now()
	for name, next := range map[string]func(){
		"another person":  func() { with.UserID = newID(t, "usr") },
		"another device":  func() { with.DeviceID = newID(t, "dev") },
		"another company": func() { with.TenantID = newID(t, "ten") },
	} {
		s := open(t, with)
		event := decided(t, session(t), "deny")
		event.TenantID, event.Actor.DeviceID = with.TenantID, with.DeviceID
		event.OccurredAt = now.UTC().Format(timeFormat) // evidence of a fixed day is gone some day
		if _, _, err := s.RecordWith(t.Context(), event, nil, Kept{Evidence: &Evidence{Kind: "input", Text: "a", Hours: 72}}); err != nil {
			t.Fatal(err)
		}
		if err := s.SetOrdersAt(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s = open(t, with)
		if at, err := s.OrdersAt(t.Context()); !s.has(t, event.EventID, now) || err != nil || at.UnixMilli() != now.UnixMilli() {
			t.Errorf("%s: the same one lost it, %v, %v", name, at, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		next()
		s = open(t, with)
		at, err := s.OrdersAt(t.Context())
		// Under a new device ID, the same person must not get rid of a stop.
		if counted, real := sizes(t, s); counted != 0 || real != 0 || err != nil || at.IsZero() == (name == "another device") {
			t.Errorf("%s: %d and %d bytes, orders at %v, %v", name, counted, real, at, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSessionsAbove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	s := open(t, options(path))
	first, other := session(t), session(t)
	middle := childOf(t, first)
	last := childOf(t, middle)
	for _, one := range []contracts.Session{first, other, middle, last} {
		record(t, s, decided(t, one, "allow"))
	}
	last.ParentSessionID = &other.ID // it names another one now
	record(t, s, decided(t, last, "allow"))
	want := []string{"", first.ID, other.ID, middle.ID, last.ID}
	slices.Sort(want)
	check := func(name string, got []string, err error) {
		t.Helper()
		if slices.Sort(got); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: got %q, %v, want %q", name, got, err, want)
		}
	}
	got, err := s.Above(t.Context(), last.ID, "")
	check("the store", got, err)
	got, err = AboveIn(t.Context(), path, s.tenant, last.ID, "")
	check("while it is open", got, err)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	got, err = AboveIn(t.Context(), path, s.tenant, last.ID, "")
	check("after it was closed", got, err)
	if got, err := AboveIn(t.Context(), path+"x", s.tenant, "a", "b"); err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("no database: %q, %v", got, err)
	}
	if _, err := os.Stat(path + "x"); err == nil {
		t.Error("a database was made")
	}
}

// One from before the evidence.
func TestDatabaseOfVersionFour(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	s, in := open(t, options(path)), session(t)
	first := record(t, s, decided(t, in, "deny"), "secret")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	change(t, path, withoutFifth+"PRAGMA user_version = 4")
	s = open(t, options(path))
	wantLabels(t, s, in, "secret")
	if got := events(t, s, 5); len(got) != 1 || got[0].EventID != first.EventID {
		t.Errorf("got %d events", len(got))
	}
	if now := time.Now(); !s.has(t, withEvidence(t, s, now, "a", 1), now) {
		t.Error("evidence cannot be kept")
	}
}
