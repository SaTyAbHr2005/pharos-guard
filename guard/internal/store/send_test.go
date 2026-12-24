package store

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

func unsent(t *testing.T, s *Store, limit int, size int64) []int64 {
	t.Helper()
	found, err := s.Unsent(t.Context(), limit, size)
	if err != nil {
		t.Fatal(err)
	}
	numbers := []int64{}
	for _, event := range found {
		numbers = append(numbers, event.DeviceSequence)
	}
	return numbers
}

func TestUnsentAndForget(t *testing.T) {
	s := fresh(t)
	for range 6 {
		record(t, s, health(t))
	}
	if got := unsent(t, s, 4, 1<<20); !slices.Equal(got, []int64{1, 2, 3, 4}) {
		t.Errorf("got %v", got)
	}
	if got := unsent(t, s, 4, 1); !slices.Equal(got, []int64{1}) { // one always comes, also a large one
		t.Errorf("got %v", got)
	}
	if err := s.Forget(t.Context(), 1, 3, false); err != nil {
		t.Fatal(err)
	}
	wantHealth(t, s, Health{Waiting: 3, Dropped: 0, LastSequence: 6})
	if err := s.Forget(t.Context(), 4, 4, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Forget(t.Context(), 1, 4, true); err != nil { // they are gone already
		t.Fatal(err)
	}
	wantHealth(t, s, Health{Waiting: 2, Dropped: 1, LastSequence: 6})
	if got := unsent(t, s, 10, 1<<20); !slices.Equal(got, []int64{5, 6}) {
		t.Errorf("got %v", got)
	}
	if got := record(t, s, health(t)); got.DeviceSequence != 7 {
		t.Errorf("the numbers start again: %d", got.DeviceSequence)
	}
}

func TestEnrolledStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	standalone := options(path)
	standalone.TenantID = "ten_local"
	s := open(t, standalone)
	parent := session(t)
	child := childOf(t, parent)
	event := decided(t, child, "allow")
	event.TenantID = "ten_local"
	record(t, s, event, "secret")

	with := options(path)
	with.DeviceID, with.UserID, with.From = newID(t, "dev"), newID(t, "usr"), "ten_local"
	mine := open(t, with)
	wantLabels(t, mine, child, "secret")
	wantHealth(t, mine, Health{})
	wantHealth(t, s, Health{Waiting: 1, LastSequence: 1}) // it stays where it is

	own := func(s *Store, device string) contracts.Event {
		event := health(t)
		event.Actor.DeviceID = device
		return record(t, s, event)
	}
	own(mine, with.DeviceID)
	own(mine, with.DeviceID)
	// A label from later does not come a second time from the old sessions.
	other := session(t)
	event = decided(t, other, "allow")
	event.TenantID = "ten_local"
	record(t, s, event, "confidential")
	again := open(t, with)
	wantLabels(t, again, other)
	wantHealth(t, again, Health{Waiting: 2, LastSequence: 2})

	// The device was taken out and enrolled again.
	with.DeviceID = newID(t, "dev")
	fresh := open(t, with)
	wantHealth(t, fresh, Health{Waiting: 1, Dropped: 2, LastSequence: 1})
	if found, err := fresh.Unsent(t.Context(), 5, 1<<20); err != nil || len(found) != 1 || string(found[0].Details) != `{"kind":"buffer_full","events_dropped":2}` ||
		found[0].Actor.DeviceID != with.DeviceID || found[0].Actor.UserID != with.UserID {
		t.Errorf("the loss is recorded as %+v, %v", found, err)
	}
	wantLabels(t, fresh, child, "secret")
	if got := own(fresh, with.DeviceID); got.DeviceSequence != 2 {
		t.Errorf("got number %d", got.DeviceSequence)
	}
	// In standalone mode, another device is still a mistake.
	standalone.DeviceID = newID(t, "dev")
	_, err := Open(t.Context(), standalone)
	wantError(t, err, "another device")
}
