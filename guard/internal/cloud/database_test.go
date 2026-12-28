package cloud

import (
	"context"
	"crypto/ed25519"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	vendor "github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/claudeenterprise"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

func mustTime(t testing.TB, text string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func realCore(t testing.TB, database *Database, tenant string) (setup, *Core) {
	t.Helper()
	log, last := &lockedBuffer{}, 0
	server := &pretendServer{}
	core := newCore(connector, database, server, keyTexts([]ed25519.PublicKey{publicKey}), fingerprintKey, slog.New(slog.NewTextHandler(log, nil)))
	return setup{Core: core, server: server, tenant: tenant, log: log, last: &last}, core
}

func stored(t *testing.T, owner *pgx.Conn) []contracts.Event {
	t.Helper()
	rows, err := owner.Query(t.Context(), `SELECT event FROM vendor_events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	all, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		t.Fatal(err)
	}
	var events []contracts.Event
	for _, data := range all {
		one, err := contracts.Decode[contracts.Event](data)
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, one)
	}
	return events
}

func TestRealDatabase(t *testing.T) {
	owner, database, tenant, _ := realDatabase(t)
	s, _ := realCore(t, database, tenant)
	find, mail, drop := crm("c1", "find", `{}`), crm("c2", "mail", `{}`), crm("c3", "drop", `{}`)
	key := says("x " + secret + " \x00")
	for i, step := range []struct {
		kind  string
		parts []vendor.Part
		allow bool
	}{
		{"prompt", []vendor.Part{says("hello")}, true}, {"prompt", []vendor.Part{says("hello"), key}, false}, {"prompt", []vendor.Part{says("hello"), key}, false},
		{"tool_call", []vendor.Part{uses(drop), uses(drop)}, true}, {"tool_call", []vendor.Part{uses(find)}, true}, {"tool_call", []vendor.Part{uses(mail)}, false},
		{"prompt", []vendor.Part{says("hello"), uses(find), gets(find, "Sam")}, true},
	} {
		if got := s.send(t, step.kind, step.parts...); got.Allow != step.allow {
			t.Errorf("%d: %+v", i, got)
		}
	}
	events := stored(t, owner)
	if len(events) != 8 {
		t.Fatalf("%d events", len(events))
	}
	for i, one := range events {
		if one.DeviceSequence != int64(i+1) || one.TenantID != tenant || one.Actor.UserID != events[0].Actor.UserID {
			t.Errorf("%d: %+v", i, one)
		}
	}
	var labels []string
	var recent, passed string
	if err := owner.QueryRow(t.Context(), `SELECT labels, recent::text, passed::text FROM vendor_sessions`).Scan(&labels, &recent, &passed); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(labels, []string{"personal_data"}) || strings.Count(recent, "delete") != 2 || strings.Count(passed, ",") != 3 {
		t.Error(labels, recent, passed)
	}
	// A repeated request, also at another copy of the program.
	again := s.frame("prompt", says("hello"))
	other, _ := realCore(t, database, tenant)
	if _, err := s.Decide(t.Context(), tenant, again); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Decide(t.Context(), tenant, again); !errors.Is(err, ErrRepeated) {
		t.Errorf("%v", err)
	}
	if other.Repeated(t.Context(), tenant, "new") || !s.Repeated(t.Context(), tenant, "new") {
		t.Error("the ID of a request that nobody could read is not kept")
	}
	// A database refuses the zero character in JSON.
	zero := says("a\x00b")
	zero.Kind, zero.FileName = "file", "x\x00/hr/\x00.txt"
	if got := s.send(t, "file", zero); !got.Allow {
		t.Errorf("%+v", got)
	}
	// Stops, and a warning about orders.
	if err := database.SuspectOrders(t.Context(), tenant, events[0].Session.ID); err != nil {
		t.Fatal(err)
	}
	if got := s.send(t, "tool_call", uses(drop)); !got.Allow { // nobody can approve, so it is only written down
		t.Errorf("%+v", got)
	}
	if all := stored(t, owner); len(all[len(all)-1].Findings) != 1 {
		t.Error("the warning is not in the event")
	}
	if _, err := owner.Exec(t.Context(), `INSERT INTO stops (tenant_id, stop_id, kind, session_id) VALUES ($1, 'x', 'session', $2)`, tenant, events[0].Session.ID); err != nil {
		t.Fatal(err)
	}
	if got := s.send(t, "prompt", says("a")); got.Allow {
		t.Error("a stopped session goes on")
	}
	if text := s.log.text(); strings.Contains(text, "ERROR") {
		t.Error(text)
	}
}

// Another company sees nothing, also when a query forgets to name the company.
func TestRowRules(t *testing.T) {
	_, database, tenant, _ := realDatabase(t)
	s, _ := realCore(t, database, tenant)
	s.send(t, "prompt", says("hello"))
	count := func(company string) (count int) {
		err := database.inCompany(t.Context(), company, func(tx pgx.Tx) error {
			return tx.QueryRow(t.Context(), `SELECT count(*) FROM vendor_sessions`).Scan(&count)
		})
		if err != nil {
			t.Fatal(err)
		}
		return count
	}
	if count(tenant) != 1 || count(newID("ten")) != 0 {
		t.Error("the row rules do not work")
	}
	// The company of a batch does not stay on the connection.
	for range 2 * maxConnections {
		var left *string
		if err := database.pool.QueryRow(t.Context(), `SELECT nullif(current_setting('pharos.tenant_id', true), '')`).Scan(&left); err != nil || left != nil {
			t.Fatalf("a connection still has a company: %v", err)
		}
	}
	if err := database.inCompany(t.Context(), tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `SELECT event FROM vendor_events`)
		return err
	}); err == nil || strings.Contains(err.Error(), "vendor_events") {
		t.Errorf("events can be read, or the error quotes the query: %v", err)
	}
}

func TestManyAtTheSameTime(t *testing.T) {
	owner, database, tenant, address := realDatabase(t)
	second, err := Open(address, vendor.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(second.Close)
	one, _ := realCore(t, database, tenant)
	two, _ := realCore(t, second, tenant)
	drop := crm("c", "drop", `{}`)
	var work sync.WaitGroup
	var allowed, denied, repeated atomic.Int64
	for i := range 40 {
		frame := one.frame("tool_call", uses(drop))
		frame.RequestID = fmt.Sprint("same-", i)
		for _, core := range []*Core{one.Core, two.Core} { // both copies get the same request
			work.Go(func() {
				switch got, err := core.Decide(context.WithoutCancel(t.Context()), tenant, frame); {
				case errors.Is(err, ErrRepeated):
					repeated.Add(1)
				case err != nil:
					t.Error(err)
				case got.Allow:
					allowed.Add(1)
				default:
					denied.Add(1)
				}
			})
		}
	}
	work.Wait()
	// Only five deletes are allowed in ten minutes, whoever counts them.
	if allowed.Load() != 5 || denied.Load() != 35 || repeated.Load() != 40 {
		t.Errorf("allowed %d, denied %d, repeated %d", allowed.Load(), denied.Load(), repeated.Load())
	}
	events := stored(t, owner)
	for i, event := range events {
		if event.DeviceSequence != int64(i+1) {
			t.Fatalf("a gap at %d: %d", i+1, event.DeviceSequence)
		}
	}
	if len(events) != 40 {
		t.Errorf("%d events", len(events))
	}
}

func TestLostConnections(t *testing.T) {
	owner, database, tenant, _ := realDatabase(t)
	s, _ := realCore(t, database, tenant)
	s.send(t, "prompt", says("hello"))
	// The connection breaks in the middle of a decision. The next try has to store it once.
	tries := 0
	name := key{tenant: tenant, request: "cut", session: newID("ses"), product: "x", vendorUser: "ann"}
	who, _, err := database.Look(t.Context(), name, person{})
	if err != nil {
		t.Fatal(err)
	}
	name.who = who
	err = database.Settle(t.Context(), name, func(state) (change, error) {
		if tries++; tries == 1 {
			if _, err := owner.Exec(context.Background(), `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid()
				AND state = 'idle in transaction'`); err != nil {
				t.Error(err)
			}
		}
		return change{labels: []string{"secret"}}, nil
	})
	if err != nil || tries != 2 {
		t.Errorf("%v after %d tries", err, tries)
	}
	// While all commits wait for the disk, a request can still be read.
	var held []*pgxpool.Conn
	for range database.pool.Config().MaxConns {
		one, err := database.pool.Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, one)
	}
	if _, _, err := database.Look(t.Context(), key{tenant: tenant, request: "look", session: newID("ses"), vendorUser: "ann"}, person{}); err != nil {
		t.Error(err)
	}
	for _, one := range held {
		one.Release()
	}
	// The database holds the lock of a session for too long: the answer does not wait.
	tx, err := owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `SELECT * FROM vendor_sessions FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	if got := s.send(t, "tool_call", uses(crm("c1", "drop", `{}`))); got.Allow || time.Since(began) > settleTime+2*time.Second {
		t.Errorf("%+v after %s", got, time.Since(began))
	}
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := s.send(t, "tool_call", uses(crm("c1", "drop", `{}`))); !got.Allow {
		t.Errorf("%+v", got)
	}
}

func TestCountersInTheDatabase(t *testing.T) {
	owner, database, tenant, _ := realDatabase(t)
	known := func(server, tool string) bool { return tool == "known" }
	tools := func(names ...string) toolCounts {
		all := toolCounts{}
		for _, name := range names {
			all.add("s", name, 1)
		}
		return all
	}
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	for _, step := range []struct {
		day string
		one tally
	}{
		{"2026-12-27", tally{requests: 9, denied: 9, refused: 9, tools: tools("a")}},
		{"2026-12-28", tally{requests: 2, denied: 1, lastAt: at, lastMS: 12.5, tools: tools("a", "known")}},
		{"2026-12-28", tally{requests: 3, unknownTypes: 1, tools: tools()}},
	} {
		if err := database.AddTally(t.Context(), tenant, step.day, step.one, known); err != nil {
			t.Fatal(err)
		}
	}
	var got struct {
		requests, denied, refused, unknown int64
		ms                                 float32
		at                                 time.Time
		tools                              string
	}
	if err := owner.QueryRow(t.Context(), `SELECT requests, denied, refused, unknown_types, last_verdict_ms, last_request_at, tools_unknown::text FROM vendor_connections`).
		Scan(&got.requests, &got.denied, &got.refused, &got.unknown, &got.ms, &got.at, &got.tools); err != nil {
		t.Fatal(err)
	}
	if got.requests != 5 || got.denied != 1 || got.refused != 0 || got.unknown != 1 || got.ms != 12.5 || !got.at.Equal(at) || got.tools != `{"s": {"a": 2}}` {
		t.Errorf("%+v", got)
	}
	many := toolCounts{}
	for i := range 80 {
		many.add(fmt.Sprint("server", i%7), fmt.Sprint("tool", i), int64(i))
	}
	if kept := many.join(toolCounts{}, known); kept.size() != maxTools || kept["server2"]["tool79"] != 79 {
		data, _ := json.Marshal(kept)
		t.Errorf("%s", data)
	}
}
