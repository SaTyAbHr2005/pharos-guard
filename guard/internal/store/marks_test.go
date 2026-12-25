package store

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

func keep(t testing.TB, s *Store, in contracts.Session, at time.Time, kept Kept) int {
	t.Helper()
	event := decided(t, in, "allow")
	event.OccurredAt = at.UTC().Format(timeFormat)
	_, lost, err := s.RecordWith(t.Context(), event, nil, kept)
	if err != nil {
		t.Fatal(err)
	}
	return lost
}

func TestMarks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	s, now := open(t, options(path)), time.Now()
	keep(t, s, session(t), now, Kept{Marks: []Mark{
		{"C:/out/copy.csv", []string{"confidential"}}, {"C:/out/copy.csv", []string{"secret"}},
		{"/home/sam/out", []string{"personal_data"}}, {"//server/share/x", []string{"untrusted_content"}},
	}})
	check := func(s *Store, at time.Time, when string, want map[string][]string) {
		t.Helper()
		for place, labels := range want {
			if got := s.LabelsAt(place, at); !slices.Equal(got, labels) {
				t.Errorf("%s: %s has %q, want %q", when, place, got, labels)
			}
		}
	}
	all := map[string][]string{
		"C:/out/copy.csv": {"confidential", "secret"}, "C:/out/copy.csv/x": {"confidential", "secret"}, "C:/out/copy.csv2": {}, "C:/out": {}, "C:/": {}, "": {},
		"/home/sam/out": {"personal_data"}, "/home/sam/out/a/b": {"personal_data"}, "/home/sam": {}, "/": {},
		"//server/share/x/y": {"untrusted_content"}, "//server/share": {}, "//server": {},
	}
	check(s, now, "at once", all)
	for folder, want := range map[string]int{"C:/": 1, "C:/out": 1, "C:/ou": 0, "/": 1 + 1, "/home": 1, "C:/out/copy.csv": 0} {
		// The path of another machine starts with / as well, and that only adds labels.
		if got := s.MarksBelow(folder, now); len(got) != want {
			t.Errorf("below %s are %v", folder, got)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{path, path + "-wal"} {
		if data, err := os.ReadFile(name); err == nil && (bytes.Contains(data, []byte("copy.csv")) || bytes.Contains(data, []byte("home/sam"))) {
			t.Errorf("%s holds a path", name)
		}
	}
	s = open(t, options(path))
	check(s, now, "after a restart", all)
	check(s, now.Add(markTime+time.Minute), "after the end", map[string][]string{"C:/out/copy.csv": {}, "/home/sam/out": {}})
	if got := s.MarksBelow("C:/out", now.Add(markTime+time.Minute)); len(got) > 0 {
		t.Errorf("old marks are still there: %v", got)
	}
	// An old mark that comes again does not bring its old labels back.
	keep(t, s, session(t), now.Add(markTime+time.Minute), Kept{Marks: []Mark{{"C:/out/copy.csv", []string{"personal_data"}}}})
	check(s, now.Add(markTime+2*time.Minute), "marked again", map[string][]string{"C:/out/copy.csv": {"personal_data"}})
}

func TestMarksThatAreRefused(t *testing.T) {
	s := fresh(t)
	for name, one := range map[string]Mark{
		"an unknown label": {"C:/a", []string{"funny"}}, "no path": {"", []string{"secret"}},
		"no label": {"C:/a", nil}, "a huge path": {strings.Repeat("a", maxMarkPath+1), []string{"secret"}},
	} {
		if _, _, err := s.RecordWith(t.Context(), decided(t, session(t), "allow"), nil, Kept{Marks: []Mark{one}}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	wantHealth(t, s, Health{}) // the event is not stored either
}

func TestTooManyMarks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	s, now, lost := open(t, options(path)), time.Now(), 0
	for part := range 11 {
		var many []Mark
		for i := range 1000 {
			many = append(many, Mark{fmt.Sprintf("C:/out/%d/%d", part, i), []string{"secret"}})
		}
		lost += keep(t, s, session(t), now.Add(time.Duration(part)*48*time.Hour), Kept{Marks: many})
	}
	later := now.Add(12 * 48 * time.Hour)
	if len(s.LabelsAt("C:/out/10/5", later)) == 0 || lost < 1000 {
		t.Errorf("the newest mark is gone, or nothing was counted: %d", lost)
	}
	if got := len(s.MarksBelow("C:/", later)); got > maxMarks || got < maxMarks/2 {
		t.Errorf("%d marks", got)
	}
	if len(s.LabelsAt("C:/out/0/5", now)) > 0 {
		t.Error("the oldest mark is still there")
	}
}

func TestRecentEffects(t *testing.T) {
	s, now := fresh(t), time.Now()
	parent := session(t)
	child := childOf(t, parent)
	keep(t, s, parent, now, Kept{Effects: map[string]int64{"delete": 3, "write": 1}})
	keep(t, s, child, now.Add(time.Minute), Kept{Effects: map[string]int64{"delete": 2}})
	want := func(of contracts.Session, at time.Time, deletes int64) {
		t.Helper()
		got, err := s.RecentEffects(t.Context(), of.ID, at)
		if err != nil || got["delete"] != deletes {
			t.Errorf("got %v, %v, want %d", got, err, deletes)
		}
	}
	want(parent, now.Add(2*time.Minute), 5)             // work given to a sub-agent counts
	want(child, now.Add(2*time.Minute), 5)              // and starting one gives no new limit
	want(childOf(t, parent), now.Add(2*time.Minute), 0) // not seen yet
	other := childOf(t, parent)
	keep(t, s, childOf(t, other), now.Add(time.Minute), Kept{Effects: map[string]int64{"write": 1}})
	wantLabels(t, s, other)
	want(other, now.Add(2*time.Minute), 5)
	want(session(t), now, 0)
	want(parent, now.Add(RecentTime+time.Second), 2)
	want(parent, now.Add(2*RecentTime), 0)
	keep(t, s, parent, now.Add(3*RecentTime), Kept{Effects: map[string]int64{"delete": 1}})
	var rows int
	if err := s.reader.QueryRow("SELECT count(*) FROM effects").Scan(&rows); err != nil || rows != 1 {
		t.Errorf("%d old counts, %v", rows, err)
	}
}

// withoutFifth takes back what version 5 added.
const withoutFifth = ` DROP TABLE evidence; DROP TABLE former_parents; ALTER TABLE state DROP COLUMN user_id;
	ALTER TABLE state DROP COLUMN orders_at; ALTER TABLE state DROP COLUMN evidence_bytes; `

// A database from before the marks keeps its events and labels.
func TestOlderDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	s, in := open(t, options(path)), session(t)
	first := record(t, s, decided(t, in, "deny"), "secret")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	change(t, path, "DROP TABLE marks; DROP TABLE effects; ALTER TABLE sessions DROP COLUMN unchecked; ALTER TABLE sessions DROP COLUMN orders;"+withoutFifth+"PRAGMA user_version = 1")
	reading := options(path)
	reading.ReadOnly = true
	_, err := Open(t.Context(), reading)
	wantError(t, err, "older version")
	s = open(t, options(path))
	wantLabels(t, s, in, "secret")
	events, err := s.Events(t.Context(), 5)
	if err != nil || len(events) != 1 || events[0].EventID != first.EventID {
		t.Errorf("got %v, %v", events, err)
	}
	keep(t, s, in, time.Now(), Kept{Marks: []Mark{{"C:/a", []string{"secret"}}}, Effects: map[string]int64{"delete": 1}})

	// One from before the unchecked labels.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	change(t, path, "ALTER TABLE sessions DROP COLUMN unchecked; ALTER TABLE sessions DROP COLUMN orders;"+withoutFifth+"PRAGMA user_version = 2")
	s = open(t, options(path))
	wantLabels(t, s, in, "secret")
	if got := s.LabelsAt("C:/a", time.Now()); !slices.Equal(got, []string{"secret"}) {
		t.Errorf("the mark is gone: %q", got)
	}
	keep(t, s, in, time.Now(), Kept{Unchecked: []string{"personal_data"}})
}

// A label without a check counts everywhere, and it never looks like a sure one.
func TestUncheckedLabels(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	s, parent := open(t, options(path)), session(t)
	child := childOf(t, parent)
	keep(t, s, parent, time.Now(), Kept{})
	keep(t, s, child, time.Now(), Kept{Unchecked: []string{"personal_data"}})
	next := childOf(t, parent)
	wantLabels(t, s, next, "personal_data") // it starts with what the others have
	sure := func(of contracts.Session, want ...string) {
		t.Helper()
		if got, err := s.SureLabels(t.Context(), of.ID); err != nil || !slices.Equal(got, want) {
			t.Errorf("got %q, %v, want %q", got, err, want)
		}
	}
	for _, one := range []contracts.Session{parent, child, next, session(t)} {
		sure(one)
	}
	wantBelow(t, s, parent, "personal_data")

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	enrolled := options(path)
	enrolled.TenantID, enrolled.DeviceID, enrolled.From = newID(t, "ten"), newID(t, "dev"), testTenant
	s = open(t, enrolled)
	wantLabels(t, s, child, "personal_data")
	sure(child)
}

// A computer that enrols keeps what it knows.
func TestMarksAfterEnrolment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	s := open(t, options(path))
	keep(t, s, session(t), time.Now(), Kept{Marks: []Mark{{"C:/a", []string{"secret"}}}})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	next := options(path)
	next.TenantID, next.DeviceID, next.From = newID(t, "ten"), newID(t, "dev"), testTenant
	if got := open(t, next).LabelsAt("C:/a", time.Now()); !slices.Equal(got, []string{"secret"}) {
		t.Errorf("got %q", got)
	}
}

func TestLaterSubAgents(t *testing.T) {
	s := fresh(t)
	parent := session(t)
	record(t, s, decided(t, parent, "allow"))
	first, next := childOf(t, parent), childOf(t, parent)
	record(t, s, decided(t, first, "allow"), "secret")
	wantLabels(t, s, next, "secret") // the parent can tell it what the first one found

	unseen := session(t)
	copied := childOf(t, unseen)
	record(t, s, decided(t, copied, "allow"))
	below := childOf(t, copied)
	record(t, s, decided(t, below, "allow"))
	if known, err := s.OriginKnown(t.Context(), below.ID); err != nil || known {
		t.Errorf("a sub-agent of a copy with an unknown origin counts as known: %v, %v", known, err)
	}
	if known, err := s.OriginKnown(t.Context(), next.ID); err != nil || !known {
		t.Errorf("a normal sub-agent does not count as known: %v, %v", known, err)
	}
}

func TestSuspectedOrders(t *testing.T) {
	s := open(t, options(filepath.Join(t.TempDir(), "edge.db")))
	parent := session(t)
	child, stranger := childOf(t, parent), session(t)
	for _, one := range []contracts.Session{parent, child, stranger} {
		wantLabels(t, s, one)
	}
	want := func(of contracts.Session, suspected bool) {
		t.Helper()
		if got, err := s.OrdersSuspected(t.Context(), of.ID); err != nil || got != suspected {
			t.Errorf("got %v, %v, want %v", got, err, suspected)
		}
	}
	want(child, false)
	if err := s.SuspectOrders(t.Context(), child.ID); err != nil {
		t.Fatal(err)
	}
	want(child, true)
	want(parent, true)
	want(stranger, false)
	wantLabels(t, s, parent) // it is no label
}
