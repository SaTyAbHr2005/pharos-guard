package cloud

import (
	"context"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
)

const (
	tallyTime = 5 * time.Second
	maxTools  = 50 // names that nobody has described
)

// tally counts what happened since it was written last. It says nothing about a person.
type tally struct {
	requests, denied, refused, unknownTypes, late int64
	lastAt                                        time.Time
	lastMS                                        float32
	tools                                         toolCounts
}

// toolCounts is by server and tool.
type toolCounts map[string]map[string]int64

func (t toolCounts) add(server, tool string, count int64) {
	if t[server] == nil {
		t[server] = map[string]int64{}
	}
	t[server][tool] += count
}

func (t toolCounts) size() int {
	size := 0
	for _, one := range t {
		size += len(one)
	}
	return size
}

type tallies struct {
	lock sync.Mutex
	all  map[string]*tally
}

func (t *tallies) add(tenant string, change func(*tally)) {
	t.lock.Lock()
	defer t.lock.Unlock()
	if t.all[tenant] == nil {
		t.all[tenant] = &tally{tools: toolCounts{}}
	}
	change(t.all[tenant])
}

// countTools remembers the tools that the settings do not describe.
func (a *asking) countTools() {
	for _, one := range a.units {
		if one.tool == nil || one.kind != call && one.kind != ran || one.tool.Kind != "mcp_tool" || one.tool.MCPServer == nil || a.now.describes(*one.tool.MCPServer, one.tool.Name) {
			continue
		}
		server, name := leaks.Redact(*one.tool.MCPServer), leaks.Redact(one.tool.Name)
		a.tallies.add(a.tenant, func(all *tally) {
			if all.tools[server][name] > 0 || all.tools.size() < maxTools {
				all.tools.add(server, name, 1)
			}
		})
	}
}

// writeTallies adds the counters to the database. What cannot be written stays for the
// next time.
func (c *Core) writeTallies(ctx context.Context) {
	if skipped := c.orders.skipped.Swap(0); skipped > 0 {
		c.log.Info("answers of tools were not checked for orders", "count", skipped)
	}
	c.tallies.lock.Lock()
	all := c.tallies.all
	c.tallies.all = map[string]*tally{}
	c.tallies.lock.Unlock()
	day := c.clock().UTC().Format(time.DateOnly)
	for tenant, one := range all {
		known := func(string, string) bool { return false }
		if now := c.known(tenant); now != nil {
			known = now.describes
		}
		limited, cancel := context.WithTimeout(ctx, storeTime)
		err := c.store.AddTally(limited, tenant, day, *one, known)
		cancel()
		if err == nil {
			continue
		}
		c.log.Error("the counters of a connection cannot be stored", "company", tenant, "error", err)
		c.tallies.add(tenant, func(now *tally) {
			now.requests, now.denied, now.refused, now.unknownTypes = now.requests+one.requests, now.denied+one.denied, now.refused+one.refused, now.unknownTypes+one.unknownTypes
			now.late += one.late
			if now.lastAt.IsZero() {
				now.lastAt, now.lastMS = one.lastAt, one.lastMS
			}
			for server, names := range one.tools {
				for name, count := range names {
					now.tools.add(server, name, count)
				}
			}
		})
	}
}

// AddTally is a part of store. tools_unknown is {"<server>": {"<tool>": <count>}}.
func (d *Database) AddTally(ctx context.Context, tenant, day string, one tally, known func(server, tool string) bool) error {
	return d.inCompany(ctx, tenant, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO vendor_connections (tenant_id, vendor, day, requests, denied, refused, unknown_types)
			VALUES ($1, $2, $3::text::date, 0, 0, 0, 0) ON CONFLICT DO NOTHING`, tenant, d.vendor, day); err != nil {
			return err
		}
		var data []byte
		err := tx.QueryRow(ctx, `SELECT tools_unknown FROM vendor_connections WHERE tenant_id = $1 AND vendor = $2 FOR UPDATE`, tenant, d.vendor).Scan(&data)
		if err != nil {
			return err
		}
		stored := toolCounts{}
		if json.Unmarshal(data, &stored) != nil {
			return errors.New("the counted tools cannot be read")
		}
		if data, err = json.Marshal(stored.join(one.tools, known), json.Deterministic(true)); err != nil {
			return err
		}
		var at *time.Time
		var ms *float32
		if !one.lastAt.IsZero() {
			at, ms = &one.lastAt, &one.lastMS
		}
		_, err = tx.Exec(ctx, `UPDATE vendor_connections SET
				last_verdict_ms = CASE WHEN $3::timestamptz >= coalesce(last_request_at, '-infinity') THEN $4 ELSE last_verdict_ms END,
				last_request_at = greatest(last_request_at, $3),
				requests = $6 + CASE WHEN day = $5::text::date THEN requests ELSE 0 END,
				denied = $7 + CASE WHEN day = $5::text::date THEN denied ELSE 0 END,
				refused = $8 + CASE WHEN day = $5::text::date THEN refused ELSE 0 END,
				unknown_types = $9 + CASE WHEN day = $5::text::date THEN unknown_types ELSE 0 END,
				late = $11 + CASE WHEN day = $5::text::date THEN late ELSE 0 END, late_total = late_total + $11,
				day = $5::text::date, tools_unknown = $10
			WHERE tenant_id = $1 AND vendor = $2`,
			tenant, d.vendor, at, ms, day, one.requests, one.denied, one.refused, one.unknownTypes, data, one.late)
		return err
	})
}

// join adds the new counts, drops what the settings describe by now, and keeps the names
// that were used most.
func (t toolCounts) join(more toolCounts, known func(server, tool string) bool) toolCounts {
	type row struct {
		server, tool string
		count        int64
	}
	sums := toolCounts{}
	for _, all := range []toolCounts{t, more} {
		for server, names := range all {
			for name, count := range names {
				if !known(server, name) {
					sums.add(server, name, count)
				}
			}
		}
	}
	var rows []row
	for server, names := range sums {
		for name, count := range names {
			rows = append(rows, row{server, name, count})
		}
	}
	slices.SortFunc(rows, func(a, b row) int {
		if a.count != b.count {
			return int(max(min(b.count-a.count, 1), -1))
		}
		return strings.Compare(a.server+"\x00"+a.tool, b.server+"\x00"+b.tool)
	})
	kept := toolCounts{}
	for _, one := range rows[:min(len(rows), maxTools)] {
		kept.add(one.server, one.tool, one.count)
	}
	return kept
}
