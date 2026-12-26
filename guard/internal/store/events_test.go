package store

import (
	"bufio"
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

func events(t testing.TB, s *Store, limit int) []contracts.Event {
	t.Helper()
	found, err := s.Events(t.Context(), limit)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func asJSON(t testing.TB, value any) string {
	t.Helper()
	data, err := json.Marshal(value, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRecordAndRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	s, err := Open(t.Context(), options(path))
	if err != nil {
		t.Fatal(err)
	}
	if got := events(t, s, 1); got == nil || len(got) != 0 {
		t.Errorf("a new database holds %#v", got)
	}
	var want []contracts.Event
	received := "2026-12-23T09:15:30.268Z"
	for i := range 5 {
		event := decided(t, session(t), []string{"allow", "deny", "transform"}[i%3])
		event.DeviceSequence, event.ReceivedAt = 99, &received // both are replaced
		stored := record(t, s, event)
		event.DeviceSequence, event.ReceivedAt = int64(i+1), nil
		if !reflect.DeepEqual(stored, event) {
			t.Errorf("returned %+v, want %+v", stored, event)
		}
		want = append([]contracts.Event{event}, want...)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open(t, options(path))
	want = append([]contracts.Event{record(t, s, health(t))}, want...)
	if got := events(t, s, maxRead); asJSON(t, got) != asJSON(t, want) {
		t.Errorf("read %s, want %s", asJSON(t, got), asJSON(t, want))
	}
	if got := events(t, s, 2); asJSON(t, got) != asJSON(t, want[:2]) {
		t.Errorf("the newest two are %s", asJSON(t, got))
	}
	wantHealth(t, s, Health{Waiting: 6, LastSequence: 6})
	for _, limit := range []int{-1, 0, maxRead + 1} {
		_, err := s.Events(t.Context(), limit)
		wantError(t, err, "limit")
	}
}

// A refused event changes nothing: no event, no number, no session, no label.
func TestRecordRefused(t *testing.T) {
	s := fresh(t)
	known := session(t)
	first := record(t, s, decided(t, known, "deny"))
	cases := map[string]struct {
		change func(*contracts.Event)
		labels []string
		want   string
	}{
		"same event ID":   {func(e *contracts.Event) { e.EventID = first.EventID }, []string{"secret"}, "cannot be stored"},
		"no event ID":     {func(e *contracts.Event) { e.EventID = "" }, []string{"secret"}, "event_id"},
		"other tenant":    {func(e *contracts.Event) { e.TenantID = "ten_local" }, []string{"secret"}, "another tenant"},
		"other device":    {func(e *contracts.Event) { e.Actor.DeviceID = "" }, []string{"secret"}, "device"},
		"unknown label":   {func(*contracts.Event) {}, []string{"secret", "harmless"}, "unknown label"},
		"empty label":     {func(*contracts.Event) {}, []string{"secret", ""}, "unknown label"},
		"wrong type":      {func(e *contracts.Event) { e.EventType = "hidden-value" }, []string{"secret"}, "event_type"},
		"no session":      {func(e *contracts.Event) { *e = health(t) }, []string{"secret"}, "need a session"},
		"session needed":  {func(e *contracts.Event) { e.Session = nil }, nil, "session"},
		"long preview":    {func(e *contracts.Event) { e.Content.Preview = text("hidden-value", 50) }, []string{"secret"}, "preview"},
		"broken text":     {func(e *contracts.Event) { e.Content.Preview = text("hidden-value\xff", 1) }, []string{"secret"}, "JSON"},
		"larger than 1MB": {func(e *contracts.Event) { fill(e, 200) }, []string{"secret"}, "larger"},
		"empty event":     {func(e *contracts.Event) { *e = contracts.Event{} }, nil, "another tenant"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			event := decided(t, known, "allow")
			c.change(&event)
			_, err := s.Record(t.Context(), event, c.labels)
			wantError(t, err, c.want)
			if err != nil && strings.Contains(err.Error(), "hidden-value") {
				t.Errorf("the error repeats the input: %v", err)
			}
			if event.Session != nil {
				unknown := session(t)
				event.Session = &unknown
				if _, err := s.Record(t.Context(), event, c.labels); err == nil {
					t.Error("accepted with a new session")
				}
			}
			wantLabels(t, s, known)
			wantHealth(t, s, Health{Waiting: 1, LastSequence: 1})
			var sessions int
			if err := s.reader.QueryRow("SELECT count(*) FROM sessions").Scan(&sessions); err != nil || sessions != 1 {
				t.Errorf("%d sessions (%v)", sessions, err)
			}
		})
	}
	if next := record(t, s, decided(t, known, "deny")); next.DeviceSequence != 2 {
		t.Errorf("a refused event used a number: the next one is %d", next.DeviceSequence)
	}
}

func text(part string, count int) *string {
	repeated := strings.Repeat(part, count)
	return &repeated
}

// fill gives the event many effects of about 8 KB.
func fill(event *contracts.Event, count int) {
	effect := event.Effects[0]
	effect.Target.Value = strings.Repeat("a", 8192)
	event.Effects = slices.Repeat([]contracts.Effect{effect}, count)
}

func TestNothingReadableOnDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	with := options(path)
	with.MaxEvents = 20 // so that some are dropped too
	s, err := Open(t.Context(), with)
	if err != nil {
		t.Fatal(err)
	}
	var known []string
	for i := range 40 {
		event := decided(t, session(t), []string{"allow", "allow", "deny"}[i%3])
		preview, target := fmt.Sprintf("preview-marker-%d-end", i), fmt.Sprintf("target-marker-%d.example.net", i)
		event.Content.Preview, event.Effects[0].Target.Value = &preview, target
		record(t, s, event)
		known = append(known, preview, target)
	}
	known = append(known, "marker", "files.example.net", "action_decided", "buffer_full", string(with.Key))
	search := func(when string, suffixes ...string) {
		for _, suffix := range suffixes {
			data, err := os.ReadFile(path + suffix)
			if err != nil {
				t.Fatal(err)
			}
			if len(data) == 0 {
				t.Errorf("%s: edge.db%s is empty", when, suffix)
			}
			for _, text := range known {
				if bytes.Contains(data, []byte(text)) {
					t.Errorf("%s: edge.db%s holds %q", when, suffix, text)
				}
			}
		}
	}
	search("open", "", "-wal", "-shm")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	search("closed", "")
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(data, []byte("evt_")) {
		t.Errorf("the search cannot find what is there (%v)", err)
	}
}

func TestChangedRows(t *testing.T) {
	cases := map[string]string{
		"changed byte":      "UPDATE events SET ciphertext = CAST(substr(ciphertext, 1, 40) || x'00' || substr(ciphertext, 42) AS BLOB) WHERE device_sequence = 2",
		"cut off":           "UPDATE events SET ciphertext = substr(ciphertext, 1, 100) WHERE device_sequence = 2",
		"empty":             "UPDATE events SET ciphertext = x'' WHERE device_sequence = 2",
		"other event ID":    "UPDATE events SET event_id = 'evt_01MAH2YB410W6R6RDY1D31X88R' WHERE device_sequence = 2",
		"other number":      "UPDATE events SET device_sequence = 7 WHERE device_sequence = 2",
		"swapped with next": "UPDATE events SET ciphertext = (SELECT ciphertext FROM events AS o WHERE o.device_sequence = 5 - events.device_sequence) WHERE device_sequence IN (2, 3)",
		"swapped with its event ID": `UPDATE events SET device_sequence = -device_sequence WHERE device_sequence IN (2, 3);
			UPDATE events SET device_sequence = 5 + device_sequence WHERE device_sequence < 0`,
	}
	for name, statement := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "edge.db")
			s, err := Open(t.Context(), options(path))
			if err != nil {
				t.Fatal(err)
			}
			var stored []contracts.Event
			for range 3 {
				stored = append(stored, record(t, s, decided(t, session(t), "deny")))
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			change(t, path, statement)
			s = open(t, options(path))
			_, err = s.Events(t.Context(), 10)
			wantError(t, err, "store: event ")
			for _, event := range stored {
				if err != nil && strings.Contains(err.Error(), event.EventID) {
					t.Errorf("the error names more than the number: %v", err)
				}
			}
		})
	}
}

func TestRecordAtTheSameTime(t *testing.T) {
	s := fresh(t)
	const workers, each = 20, 10
	shared := session(t)
	var group sync.WaitGroup
	for worker := range workers {
		group.Go(func() {
			for i := range each {
				label := knownLabels[(worker+i)%2]
				if _, err := s.Record(t.Context(), decided(t, shared, "deny"), []string{label}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	group.Wait()
	wantNoGaps(t, events(t, s, maxRead), workers*each)
	wantHealth(t, s, Health{Waiting: workers * each, LastSequence: workers * each})
	wantLabels(t, s, shared, "confidential", "personal_data")
}

// wantNoGaps checks that the events, newest first, have the numbers count to 1.
func wantNoGaps(t *testing.T, found []contracts.Event, count int) {
	t.Helper()
	if len(found) != count {
		t.Errorf("%d events, want %d", len(found), count)
	}
	for i, event := range found {
		if want := int64(len(found) - i); event.DeviceSequence != want {
			t.Fatalf("event number %d, want %d", event.DeviceSequence, want)
		}
	}
}

// dropped adds up what the health events say was lost.
func dropped(t *testing.T, found []contracts.Event) (total int64, healthEvents int) {
	t.Helper()
	for _, event := range found {
		if event.EventType != "edge_health" {
			continue
		}
		var details struct {
			Kind    string `json:"kind"`
			Dropped int64  `json:"events_dropped"`
		}
		if err := json.Unmarshal(event.Details, &details); err != nil {
			t.Fatal(err)
		}
		if details.Kind == "buffer_full" {
			total += details.Dropped
			healthEvents++
		}
	}
	return total, healthEvents
}

func TestBufferFull(t *testing.T) {
	const limit, count = 300, 600
	with := options(filepath.Join(t.TempDir(), "edge.db"))
	with.MaxEvents = limit
	s := open(t, with)
	in := session(t)
	kept := []string{}
	started := decided(t, in, "allow")
	*started.Checkpoint, started.EventType = "agent_startup", "session_started"
	started.ActionID, started.Tool, started.Content, started.Verdict, started.Enforcement = nil, nil, nil, nil, nil
	record(t, s, started) // no verdict, so it may go
	for i := range count {
		event := decided(t, in, "allow")
		switch {
		case i%10 == 0:
			event = decided(t, in, "deny")
			kept = append(kept, event.EventID)
		case i%50 == 1:
			event = decided(t, in, "transform")
			kept = append(kept, event.EventID)
		case i%50 == 2:
			event = health(t)
			kept = append(kept, event.EventID)
		}
		record(t, s, event)
		if got, err := s.Health(t.Context()); err != nil || got.Waiting > limit {
			t.Fatalf("after %d events: %+v, %v", i, got, err)
		}
	}
	found := events(t, s, maxRead)
	total, healthEvents := dropped(t, found)
	if healthEvents < 2 {
		t.Errorf("%d health events, want one for every block", healthEvents)
	}
	wantHealth(t, s, Health{
		Waiting: int64(len(found)), Dropped: total, LastSequence: int64(count + 1 + healthEvents),
	})
	if want := int64(count + 1 + healthEvents - len(found)); total != want {
		t.Errorf("%d events are counted as dropped, %d are gone", total, want)
	}
	var left []string
	oldestAllowed, newestAllowed := int64(1<<62), int64(0)
	for _, event := range slices.Backward(found) {
		if slices.Contains(kept, event.EventID) {
			left = append(left, event.EventID)
		} else if event.EventType == "action_decided" {
			oldestAllowed, newestAllowed = min(oldestAllowed, event.DeviceSequence), max(newestAllowed, event.DeviceSequence)
		}
		if event.EventID == started.EventID {
			t.Error("the oldest event without a verdict is still there")
		}
	}
	if !slices.Equal(left, kept) {
		t.Errorf("%d of %d events that must stay are left", len(left), len(kept))
	}
	if newestAllowed <= int64(count) || oldestAllowed < int64(count)/2 {
		t.Errorf("allowed events %d to %d are left, want the newest", oldestAllowed, newestAllowed)
	}
}

func TestBufferFullOfDenies(t *testing.T) {
	with := options(filepath.Join(t.TempDir(), "edge.db"))
	with.MaxEvents = 10
	s := open(t, with)
	in := session(t)
	for range 20 {
		record(t, s, decided(t, in, "deny"))
	}
	wantHealth(t, s, Health{Waiting: 20, LastSequence: 20})
	for _, decision := range []string{"deny", "allow"} {
		_, err := s.Record(t.Context(), decided(t, in, decision), []string{"secret"})
		wantError(t, err, "buffer is full")
	}
	wantHealth(t, s, Health{Waiting: 20, LastSequence: 20})
	wantLabels(t, s, in)
	wantNoGaps(t, events(t, s, maxRead), 20)
}

// Few events can go, but the buffer has reached twice its limit.
func TestBufferDropsTheLastOnes(t *testing.T) {
	with := options(filepath.Join(t.TempDir(), "edge.db"))
	with.MaxEvents = 1000
	s := open(t, with)
	in := session(t)
	record(t, s, decided(t, in, "allow"))
	record(t, s, decided(t, in, "allow"))
	if _, err := s.writer.Exec("UPDATE state SET waiting = 2000"); err != nil {
		t.Fatal(err)
	}
	record(t, s, decided(t, in, "deny"))
	wantHealth(t, s, Health{Waiting: 2000, Dropped: 2, LastSequence: 4})
	_, err := s.Record(t.Context(), decided(t, in, "deny"), nil)
	wantError(t, err, "buffer is full")
}

func TestBufferSize(t *testing.T) {
	s := fresh(t)
	s.maxBytes = 1 << 20
	in := session(t)
	big := func(decision string) contracts.Event {
		event := decided(t, in, decision)
		fill(&event, 12) // about 100 KB
		return event
	}
	for range 30 {
		record(t, s, big("allow"))
	}
	stored := func() (count, bytes, counted int64) {
		if err := s.reader.QueryRow("SELECT count(*), sum(length(ciphertext)), (SELECT waiting_bytes FROM state) FROM events").
			Scan(&count, &bytes, &counted); err != nil {
			t.Fatal(err)
		}
		return count, bytes, counted
	}
	count, size, counted := stored()
	if size > s.maxBytes || size < s.maxBytes/2 || size != counted {
		t.Errorf("%d bytes are stored and %d are counted, the limit is %d", size, counted, s.maxBytes)
	}
	total, healthEvents := dropped(t, events(t, s, maxRead))
	wantHealth(t, s, Health{Waiting: count, Dropped: total, LastSequence: int64(30 + healthEvents)})

	var err error
	denies := 0
	for ; err == nil && denies < 100; denies++ {
		_, err = s.Record(t.Context(), big("deny"), nil)
	}
	wantError(t, err, "buffer is full")
	if _, size, counted = stored(); size > 2*s.maxBytes || size < s.maxBytes || size != counted {
		t.Errorf("%d bytes are stored and %d are counted, the limit is %d", size, counted, 2*s.maxBytes)
	}
}

// TestHelperProcess is not a test. TestCrash starts it as another process.
func TestHelperProcess(t *testing.T) {
	path := os.Getenv("PHAROS_STORE_CRASH_TEST")
	if path == "" {
		t.Skip("only TestCrash uses it")
	}
	s, err := Open(t.Context(), options(path))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		in, label := session(t), knownLabels[i%len(knownLabels)]
		event, err := s.Record(t.Context(), decided(t, in, []string{"allow", "deny"}[i%2]), []string{label})
		if err != nil {
			t.Fatal(err)
		}
		fmt.Println(event.EventID, in.ID, label)
	}
}

func TestCrash(t *testing.T) {
	const rounds, atOnce = 100, 4
	random := rand.New(rand.NewPCG(4, 2026))
	free := make(chan struct{}, atOnce)
	var group sync.WaitGroup
	var lock sync.Mutex
	accepted, stored := 0, 0
	for round := range rounds {
		delay := time.Duration(random.Int64N(int64(60 * time.Millisecond)))
		folder := t.TempDir()
		free <- struct{}{}
		group.Go(func() {
			defer func() { <-free }()
			printed, found := crash(t, round, filepath.Join(folder, "edge.db"), delay)
			lock.Lock()
			defer lock.Unlock()
			accepted += printed
			stored += found
		})
	}
	group.Wait()
	t.Logf("%d rounds: %d events were accepted, %d were stored", rounds, accepted, stored)
}

func crash(t *testing.T, round int, path string, delay time.Duration) (printed, stored int) {
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestHelperProcess$")
	child.Env = append(os.Environ(), "PHAROS_STORE_CRASH_TEST="+path)
	output, err := child.StdoutPipe()
	if err != nil {
		t.Error(err)
		return 0, 0
	}
	if err := child.Start(); err != nil {
		t.Error(err)
		return 0, 0
	}
	lines := bufio.NewReader(output)
	first, err := lines.ReadString('\n')
	if err != nil {
		t.Errorf("round %d: the other process stored nothing: %q", round, first)
	}
	time.Sleep(delay)
	if err := child.Process.Kill(); err != nil {
		t.Errorf("round %d: %v", round, err)
	}
	rest, err := io.ReadAll(lines)
	if err != nil {
		t.Errorf("round %d: %v", round, err)
	}
	var exit *exec.ExitError
	if err := child.Wait(); !errors.As(err, &exit) {
		t.Errorf("round %d: the other process was not killed: %v", round, err)
	}
	complete := strings.Split(first+string(rest), "\n")
	complete = complete[:len(complete)-1] // a last line without an end does not count

	// Half of the rounds look first without writing, as the events command does.
	for _, readOnly := range [][]bool{{false}, {true, false}}[round%2] {
		with := options(path)
		with.ReadOnly = readOnly
		s, err := Open(t.Context(), with)
		if err != nil {
			t.Errorf("round %d: %v", round, err)
			return 0, 0
		}
		found, err := s.Events(t.Context(), maxRead)
		if err != nil {
			t.Errorf("round %d: %v", round, err)
		}
		known := map[string]bool{}
		for i, event := range found {
			known[event.EventID] = true
			if event.DeviceSequence != int64(len(found)-i) {
				t.Errorf("round %d: event %d is at place %d of %d", round, event.DeviceSequence, i, len(found))
			}
		}
		for _, line := range complete {
			var event, id, label string
			if _, err := fmt.Sscan(line, &event, &id, &label); err != nil {
				t.Errorf("round %d: line %q", round, line)
				continue
			}
			if !known[event] {
				t.Errorf("round %d: an accepted event is gone", round)
			}
			labels, err := s.Labels(t.Context(), contracts.Session{ID: id})
			if err != nil || !slices.Equal(labels, []string{label}) {
				t.Errorf("round %d: the labels are %v, want %s (%v)", round, labels, label, err)
			}
		}
		if !readOnly {
			next, err := s.Record(t.Context(), decided(t, session(t), "deny"), nil)
			if err != nil || next.DeviceSequence != int64(len(found)+1) {
				t.Errorf("round %d: the next event has number %d after %d (%v)", round, next.DeviceSequence, len(found), err)
			}
		}
		stored = len(found)
		if err := s.Close(); err != nil {
			t.Errorf("round %d: %v", round, err)
		}
	}
	return len(complete), stored
}

func FuzzRecord(f *testing.F) {
	f.Add("ses_01MAH2YB1Q5B81W74ME4CZFSH0", "ses_01MAH2YB1Q5B81W74ME4CZFSH1", "secret", "ls", "allow", []byte("null"))
	f.Add("ses_01MAH2YB1Q5B81W74ME4CZFSH0", "ses_01MAH2YB1Q5B81W74ME4CZFSH0", "personal_data", "\x00", "deny", []byte(nil))
	f.Add("ses_01MAH2YB1Q5B81W74ME4CZFSH0", "", "secret", "\xff", "transform", []byte(`{}`))
	f.Add("", "'; DROP TABLE events; --", "", strings.Repeat("a", 501), "", []byte("null"))
	s := fresh(f)
	f.Fuzz(func(t *testing.T, id, parent, label, preview, decision string, details []byte) {
		before, err := s.Health(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		event := decided(t, contracts.Session{ID: id, ParentSessionID: &parent}, decision)
		event.Content.Preview, event.Details = &preview, details
		event, err = s.Record(t.Context(), event, []string{label})
		after, healthErr := s.Health(t.Context())
		if healthErr != nil {
			t.Fatal(healthErr)
		}
		if err != nil {
			if after != before {
				t.Fatalf("a refused event changed %+v to %+v", before, after)
			}
			return
		}
		if newest := events(t, s, 1)[0]; asJSON(t, newest) != asJSON(t, event) || after.LastSequence != before.LastSequence+1 {
			t.Fatalf("stored %+v, read %+v", event, newest)
		}
		if labels, err := s.Labels(t.Context(), *event.Session); err != nil || !slices.Contains(labels, label) {
			t.Fatalf("labels %v without the new one, %v", labels, err)
		}
	})
}

// BenchmarkRecord measures one event with one new label, in a buffer that is
// empty and in one that is full, where every thousandth call drops a block.
func BenchmarkRecord(b *testing.B) {
	for _, waiting := range []int64{0, defaultMaxEvents} {
		b.Run(fmt.Sprintf("waiting=%d", waiting), func(b *testing.B) {
			s := fresh(b)
			prefill(b, s, waiting)
			next := func() contracts.Event { return decided(b, session(b), "allow") }
			for range 200 {
				record(b, s, next(), "secret")
			}
			var times []time.Duration
			for b.Loop() {
				event := next()
				start := b.Elapsed() // more precise than time.Now on Windows
				record(b, s, event, "secret")
				times = append(times, b.Elapsed()-start)
			}
			slices.Sort(times)
			for name, at := range map[string]int{"p50-ms": 50, "p95-ms": 95, "p99-ms": 99, "max-ms": 100} {
				b.ReportMetric(times[(len(times)-1)*at/100].Seconds()*1000, name)
			}
		})
	}
}

// prefill stores allowed events in one transaction, because one by one takes minutes.
func prefill(b *testing.B, s *Store, count int64) {
	tx, err := s.writer.Begin()
	if err != nil {
		b.Fatal(err)
	}
	defer tx.Rollback()
	var state buffer
	for range count {
		event := decided(b, contracts.Session{ID: "ses_01MAH2YB1Q5B81W74ME4CZFSH0"}, "allow")
		if _, err := s.insert(b.Context(), tx, event, &state); err != nil {
			b.Fatal(err)
		}
	}
	if _, err := tx.Exec("UPDATE state SET last_sequence = ?, waiting = ?, waiting_bytes = ?", state.last, state.waiting, state.bytes); err != nil {
		b.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
}

func TestWhatAFullBufferMayLose(t *testing.T) {
	decided := func(decision string) contracts.Event {
		return contracts.Event{EventType: "action_decided", Verdict: &contracts.EventVerdict{Decision: decision}}
	}
	for name, test := range map[string]struct {
		event contracts.Event
		want  bool
	}{
		"allowed":            {decided("allow"), true},
		"denied":             {decided("deny"), false},
		"cleaned":            {decided("transform"), false},
		"a tool that ended":  {contracts.Event{EventType: "action_finished"}, true},
		"an approval":        {contracts.Event{EventType: "approval_updated"}, false},
		"a connector change": {contracts.Event{EventType: "connector_changed"}, false},
		"lost events":        {contracts.Event{EventType: "edge_health"}, false},
	} {
		if got := droppable(test.event); got != test.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

// madeAt gives an event the ID that it gets at this moment.
func madeAt(t testing.TB, event contracts.Event, at time.Time) contracts.Event {
	t.Helper()
	id, err := ids.First("evt", at)
	if err != nil {
		t.Fatal(err)
	}
	own := newID(t, "evt")
	event.EventID = id[:len("evt_")+10] + own[len("evt_")+10:]
	return event
}

func numbersLeft(t testing.TB, s *Store) []int64 {
	t.Helper()
	numbers := []int64{}
	for _, event := range events(t, s, maxRead) {
		numbers = append(numbers, event.DeviceSequence)
	}
	slices.Reverse(numbers)
	var waiting, bytes, count, size int64
	if err := s.reader.QueryRow(`SELECT waiting, waiting_bytes, (SELECT count(*) FROM events WHERE tenant_id = ?1),
(SELECT coalesce(sum(size), 0) FROM events WHERE tenant_id = ?1) FROM state WHERE tenant_id = ?1`, s.tenant).Scan(&waiting, &bytes, &count, &size); err != nil {
		t.Fatal(err)
	}
	if waiting != count || bytes != size {
		t.Errorf("counted %d events with %d bytes, there are %d with %d", waiting, bytes, count, size)
	}
	return numbers
}

func TestOldEventsGo(t *testing.T) {
	s, now := fresh(t), time.Now()
	in := session(t)
	forget := func(at time.Time, want ...int64) {
		t.Helper()
		if err := s.ForgetOld(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		if got := numbersLeft(t, s); !slices.Equal(got, want) {
			t.Errorf("%v are left, want %v", got, want)
		}
	}
	forget(now)
	record(t, s, madeAt(t, decided(t, in, "deny"), now.Add(-EventTime-time.Hour)), "secret")
	record(t, s, madeAt(t, decided(t, in, "allow"), now.Add(400*24*time.Hour))) // the clock was ahead
	record(t, s, madeAt(t, health(t), now.Add(-EventTime-time.Minute)))
	record(t, s, madeAt(t, health(t), now.Add(-EventTime+time.Minute)))
	record(t, s, madeAt(t, health(t), now.Add(400*24*time.Hour))) // nobody knows yet how old it is
	record(t, s, madeAt(t, health(t), now))

	forget(now.Add(-EventTime), 1, 2, 3, 4, 5, 6) // a clock that is far behind
	forget(now, 4, 5, 6)
	forget(now, 4, 5, 6)
	wantLabels(t, s, in, "secret") // they do not depend on the event
	wantHealth(t, s, Health{Waiting: 3, Dropped: 0, LastSequence: 6})
	forget(now.Add(EventTime + time.Minute))
	if got := record(t, s, health(t)); got.DeviceSequence != 7 {
		t.Errorf("the numbers start again: %d", got.DeviceSequence)
	}
	if err := s.ForgetOld(t.Context(), time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)); err == nil {
		t.Error("a time without an ID is taken")
	}
}

func TestManyOldEventsGoInParts(t *testing.T) {
	if testing.Short() {
		t.Skip("it takes some seconds")
	}
	s, now := fresh(t), time.Now()
	change := `WITH RECURSIVE number (one) AS (SELECT 1 UNION ALL SELECT one + 1 FROM number WHERE one < ?2)
INSERT INTO events SELECT ?1, one, ?3 || printf('%016d', one), 1, 10, x'00' FROM number`
	id, err := ids.First("evt", now.Add(-2*EventTime))
	if err != nil {
		t.Fatal(err)
	}
	const many = maxTooOld + 7
	if _, err := s.writer.Exec(change, s.tenant, many, id[:len("evt_")+10]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.writer.Exec("UPDATE state SET waiting = ?1, waiting_bytes = ?1 * 10, last_sequence = ?1", many); err != nil {
		t.Fatal(err)
	}
	for _, left := range []int64{7, 0} {
		if err := s.ForgetOld(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		wantHealth(t, s, Health{Waiting: left, LastSequence: many})
	}
	numbersLeft(t, s)
}

// An event that waits for the server is never too old.
func TestEnrolledKeepsOldEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	with := options(path)
	with.UserID = newID(t, "usr")
	s, now := open(t, with), time.Now()
	record(t, s, madeAt(t, health(t), now.Add(-2*EventTime)))
	// One from the time before it enrolled. Nobody gets that any more.
	id, err := ids.First("evt", now.Add(-2*EventTime))
	if err != nil {
		t.Fatal(err)
	}
	before := options(path)
	before.TenantID = ids.LocalTenant
	open(t, before)
	if _, err := s.writer.Exec("INSERT INTO events VALUES (?, 1, ?, 1, 10, x'00')", ids.LocalTenant, id); err != nil {
		t.Fatal(err)
	}
	if err := s.ForgetOld(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	if got := numbersLeft(t, s); len(got) != 1 {
		t.Errorf("%v are left", got)
	}
	var local int
	if err := s.reader.QueryRow("SELECT count(*) FROM events WHERE tenant_id = ?", ids.LocalTenant).Scan(&local); err != nil || local != 0 {
		t.Errorf("%d events from before are left, %v", local, err)
	}
	with.UserID, with.ReadOnly = "", true
	if err := open(t, with).ForgetOld(t.Context(), now); !errors.Is(err, errReadOnly) {
		t.Errorf("got %v", err)
	}
}

func TestOldEventsGoWhileOthersCome(t *testing.T) {
	s, now := fresh(t), time.Now()
	var both sync.WaitGroup
	failed := make(chan error, 200)
	for worker := range 4 {
		var mine []contracts.Event
		for i := range 20 {
			at := now
			if (worker+i)%2 == 0 {
				at = now.Add(-2 * EventTime)
			}
			mine = append(mine, madeAt(t, health(t), at))
		}
		both.Go(func() {
			for _, event := range mine {
				_, err := s.Record(t.Context(), event, nil)
				failed <- errors.Join(err, s.ForgetOld(t.Context(), now))
			}
		})
	}
	both.Wait()
	close(failed)
	for err := range failed {
		if err != nil {
			t.Error(err)
		}
	}
	if got := numbersLeft(t, s); len(got) != 40 {
		t.Errorf("%d are left", len(got))
	}
	wantHealth(t, s, Health{Waiting: 40, LastSequence: 80})
}
