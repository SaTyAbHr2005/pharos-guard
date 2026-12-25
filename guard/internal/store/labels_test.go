package store

import (
	"slices"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

func TestLabelsAreOnlyAdded(t *testing.T) {
	s := fresh(t)
	in := session(t)
	wantLabels(t, s, in)
	steps := []struct{ add, want []string }{
		{[]string{"secret"}, []string{"secret"}},
		{nil, []string{"secret"}},
		{[]string{"untrusted_content", "confidential", "confidential"}, []string{"confidential", "secret", "untrusted_content"}},
		{[]string{"secret"}, []string{"confidential", "secret", "untrusted_content"}},
		{[]string{"personal_data"}, []string{"confidential", "personal_data", "secret", "untrusted_content"}},
	}
	for _, step := range steps {
		record(t, s, decided(t, in, "allow"), step.add...)
		wantLabels(t, s, in, step.want...)
	}
	wantLabels(t, s, session(t)) // another session has none
}

func TestParents(t *testing.T) {
	t.Run("a child starts with the labels of its parent", func(t *testing.T) {
		s := fresh(t)
		parent := session(t)
		child := childOf(t, parent)
		record(t, s, decided(t, parent, "allow"), "secret")
		wantLabels(t, s, child, "secret")
		record(t, s, decided(t, parent, "allow"), "confidential")
		wantLabels(t, s, child, "secret") // later labels do not flow down
		record(t, s, decided(t, childOf(t, child), "allow"))
		wantLabels(t, s, parent, "confidential", "secret")
	})
	t.Run("an event makes a child too", func(t *testing.T) {
		s := fresh(t)
		parent := session(t)
		child := childOf(t, parent)
		record(t, s, decided(t, parent, "allow"), "secret")
		record(t, s, decided(t, child, "allow"), "personal_data")
		wantLabels(t, s, child, "personal_data", "secret")
	})
	t.Run("an unknown parent gives nothing but is stored", func(t *testing.T) {
		s := fresh(t)
		parent := session(t)
		child := childOf(t, parent)
		wantLabels(t, s, child)
		record(t, s, decided(t, parent, "allow"), "secret")
		wantLabels(t, s, child)
		record(t, s, decided(t, child, "allow"), "confidential")
		wantBelow(t, s, parent, "confidential")
	})
	t.Run("another parent adds its labels and the old one forgets nothing", func(t *testing.T) {
		s := fresh(t)
		first, second := session(t), session(t)
		record(t, s, decided(t, first, "allow"))
		record(t, s, decided(t, second, "allow"), "secret")
		child := childOf(t, first)
		record(t, s, decided(t, child, "allow"), "confidential")
		child.ParentSessionID = &second.ID
		wantLabels(t, s, child, "confidential", "secret")
		wantBelow(t, s, second, "confidential", "secret")
		wantLabels(t, s, first, "confidential")
	})
	t.Run("an origin that nobody has seen", func(t *testing.T) {
		s := fresh(t)
		origin, unseen := session(t), session(t)
		copied := childOf(t, unseen)
		known := func(want bool, when string) {
			t.Helper()
			if got, err := s.OriginKnown(t.Context(), copied.ID); err != nil || got != want {
				t.Errorf("%s: known is %v, %v", when, got, err)
			}
		}
		known(true, "before the first message")
		wantLabels(t, s, copied)
		known(false, "with an unseen parent")
		copied.ParentSessionID = nil // most messages do not name it again
		record(t, s, decided(t, copied, "allow"))
		known(false, "later")
		record(t, s, decided(t, origin, "allow"), "secret")
		copied.ParentSessionID = &origin.ID
		wantLabels(t, s, copied, "secret")
		known(true, "with the real origin")
	})
	t.Run("a parent that is named later counts", func(t *testing.T) {
		s := fresh(t)
		parent := session(t)
		record(t, s, decided(t, parent, "allow"), "secret")
		child := session(t)
		record(t, s, decided(t, child, "allow"), "confidential")
		child.ParentSessionID = &parent.ID
		wantLabels(t, s, child, "confidential", "secret")
		wantBelow(t, s, parent, "confidential", "secret")
	})
	t.Run("its own parent", func(t *testing.T) {
		s := fresh(t)
		in := session(t)
		in.ParentSessionID = &in.ID
		wantLabels(t, s, in)
		record(t, s, decided(t, in, "allow"), "secret")
		wantLabels(t, s, in, "secret")
		wantBelow(t, s, in)
	})
	t.Run("a circle ends", func(t *testing.T) {
		s := fresh(t)
		a, b, c := session(t), session(t), session(t)
		a.ParentSessionID, b.ParentSessionID, c.ParentSessionID = &c.ID, &a.ID, &b.ID
		record(t, s, decided(t, a, "allow"), "secret")
		record(t, s, decided(t, b, "allow"), "personal_data")
		record(t, s, decided(t, c, "allow"), "confidential")
		wantLabels(t, s, a, "secret")
		wantLabels(t, s, c, "confidential", "personal_data", "secret")
		for _, start := range []contracts.Session{a, b, c} {
			wantBelow(t, s, start, "confidential", "personal_data", "secret")
		}
	})
}

func wantBelow(t *testing.T, s *Store, of contracts.Session, want ...string) {
	t.Helper()
	got, err := s.ChildLabels(t.Context(), of.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || !slices.Equal(got, want) {
		t.Errorf("labels below are %#v, want %v", got, want)
	}
}

func TestChildLabelsLimit(t *testing.T) {
	s := fresh(t)
	top := session(t)
	wantBelow(t, s, top)
	// A chain, so that this also tests the depth.
	chain := func(count int, from contracts.Session, labels int) contracts.Session {
		tx, err := s.writer.Begin()
		if err != nil {
			t.Fatal(err)
		}
		for range count {
			next := childOf(t, from)
			if _, err := tx.Exec("INSERT INTO sessions (tenant_id, session_id, parent_session_id, labels) VALUES (?, ?, ?, ?)", testTenant, next.ID, from.ID, labels); err != nil {
				t.Fatal(err)
			}
			from = next
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		return from
	}
	last := chain(maxBelow-1, top, 0)
	last = chain(1, last, 4)
	start := time.Now()
	wantBelow(t, s, top, "secret")
	if took := time.Since(start); took > 3*time.Second { // about 50 ms with the right index
		t.Errorf("%d sessions took %v", maxBelow, took)
	}
	chain(1, last, 1)
	below, err := s.ChildLabels(t.Context(), top.ID)
	wantError(t, err, "more than 10000")
	if !slices.Contains(below, "secret") {
		t.Errorf("the labels that were found are missing: %v", below)
	}
}

func TestSessionRefused(t *testing.T) {
	s := fresh(t)
	wrong := []string{"", "x", "ses_", testDevice, "ses_01MAH2YB1Q5B81W74ME4CZFSH0'", "ses_01MAH2YB1Q5B81W74ME4CZFSH0\n"}
	for _, id := range wrong {
		_, err := s.Labels(t.Context(), contracts.Session{ID: id})
		wantError(t, err, "not valid")
		_, err = s.ChildLabels(t.Context(), id)
		wantError(t, err, "not valid")
		in := session(t)
		in.ParentSessionID = &id
		_, err = s.Labels(t.Context(), in)
		wantError(t, err, "not valid")
		_, err = s.Record(t.Context(), decided(t, in, "allow"), nil)
		wantError(t, err, "not valid")
	}
	var count int
	if err := s.reader.QueryRow("SELECT count(*) FROM sessions").Scan(&count); err != nil || count != 0 {
		t.Errorf("%d sessions after refused calls (%v)", count, err)
	}
	wantHealth(t, s, Health{})
}
