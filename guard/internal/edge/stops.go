package edge

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/store"
)

// This file is about the orders of the server: stops and evidence. The orders of
// orders.go are something else, those that a text gives to an agent.

const (
	cleanTime = time.Minute // between two looks for old evidence and old events

	settleTime = 10 * time.Minute // without a jump of the clock, before old events go
	clockJump  = time.Minute
	lookTime   = 2 * time.Second
)

// standing is what the server ordered last.
type standing struct {
	orders *local.Orders // nil when there are none, or when nobody can read them
	newest time.Time     // when the newest ones were made, also when they are lost
	// lost means that this device had newer orders than the ones that it can read.
	// There could be a stop in them, so the risk rule counts until the server answers.
	lost bool
	// problem says why orders were refused, for the status.
	problem string
}

const lostOrders = "the last orders of the security team cannot be read, so only reading is allowed until the server answers"

// readStanding reads the orders that were kept. The store knows when the newest
// ones were made, so a file that is gone, damaged or older is noticed.
func (e *Edge) readStanding(ctx context.Context) error {
	now := &standing{}
	e.standing.Store(now)
	if e.files.Server == nil {
		return nil
	}
	newest, err := e.store.OrdersAt(ctx)
	if err != nil {
		return err
	}
	orders, err := local.ReadOrders(e.files.Folder, *e.files.Server)
	if err != nil {
		e.log.Error("the orders of the server cannot be read", "error", err)
	}
	now.orders, now.newest = orders, newest
	if orders != nil && orders.IssuedAt.After(newest) {
		now.newest = orders.IssuedAt
	}
	if now.lost = err != nil || !newest.IsZero() && (orders == nil || orders.IssuedAt.Before(newest)); now.lost {
		now.problem = lostOrders
		e.log.Error("the last orders of the server are missing, so the risk rule counts until it answers")
	}
	return nil
}

// useOrders follows new orders of the server. It keeps the last ones when these
// are not newer, because an old answer could take a stop away.
func (e *Edge) useOrders(ctx context.Context, orders *local.Orders, refused error) {
	before := e.standing.Load()
	if refused == nil && orders == nil || orders != nil && orders.IssuedAt.Equal(before.newest) && !before.lost {
		return // an older server, or the same orders again
	}
	if refused == nil && orders.IssuedAt.Before(before.newest) {
		refused = errors.New("the orders are older than the ones that this device had")
	}
	if refused != nil {
		problem := "orders of the server were refused: " + refused.Error()
		if before.lost {
			problem = lostOrders + ". New " + problem
		}
		if before.problem != problem {
			e.log.Error("orders of the server were refused, so nothing changes", "error", refused)
			changed := *before
			changed.problem = problem
			e.standing.Store(&changed)
		}
		return
	}
	// The file first. When it cannot be kept, the time in the store says after a
	// restart that something is missing.
	if err := local.SaveOrders(e.files.Folder, orders); err != nil {
		e.log.Error("the orders of the server cannot be kept", "error", err)
	}
	if err := e.store.SetOrdersAt(ctx, orders.IssuedAt); err != nil {
		e.log.Error("the time of the orders cannot be kept", "error", err)
	}
	e.turn.Lock() // no decision is half done with the old ones
	e.standing.Store(&standing{orders: orders, newest: orders.IssuedAt})
	e.turn.Unlock()
	if before.orders == nil && len(orders.Stops) > 0 || before.orders != nil && !slices.Equal(before.orders.Stops, orders.Stops) {
		e.log.Info("the stops changed", "count", len(orders.Stops))
	}
	e.cleanEvidence(ctx)
}

// isStopped says whether the security team stopped this session or this agent.
// The caller holds the turn.
func (e *Edge) isStopped(ctx context.Context, action contracts.Action) bool {
	stopped, err := stoppedBy(e.standing.Load().orders, action, func(parent string) ([]string, error) {
		return e.store.Above(ctx, action.Session.ID, parent)
	})
	if err != nil {
		e.log.Error("the sessions above cannot be read, so this one counts as stopped", "action_id", action.ActionID, "error", err)
	}
	return stopped
}

// stoppedOffline is isStopped for the hook command, without an edge.
func stoppedOffline(files local.Files, action contracts.Action) bool {
	if files.Server == nil {
		return false
	}
	// Orders that cannot be read change nothing: the risk rule counts here anyway.
	orders, err := local.ReadOrders(files.Folder, *files.Server)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), lookTime)
	defer cancel()
	database := filepath.Join(files.Folder, "edge.db")
	above := func(parent string) ([]string, error) {
		return store.AboveIn(ctx, database, files.TenantID(), action.Session.ID, parent)
	}
	if stopped, _ := stoppedBy(orders, action, above); stopped || orders == nil || action.Session.ParentSessionID != nil {
		return stopped
	}
	// A session that the edge has not seen yet can come from a stopped one.
	starts, err := readStarting(files.Folder)
	if err != nil {
		return true
	}
	for _, one := range starts {
		if one.Connector != action.Agent.Connector || one.Session == action.Session.ID || !one.Until.After(time.Now()) {
			continue
		}
		if known, err := store.KnownIn(ctx, database, files.TenantID(), action.Session.ID); err == nil && known {
			return false
		}
		child := action
		child.Session.ParentSessionID = &one.Session
		if stopped, _ := stoppedBy(orders, child, above); stopped {
			return true
		}
	}
	return false
}

// stoppedBy also stops the sessions that a stopped one has started. When nobody
// can say who started this one, it counts as stopped.
func stoppedBy(orders *local.Orders, action contracts.Action, above func(parent string) ([]string, error)) (bool, error) {
	if orders == nil {
		return false, nil
	}
	sessions := false
	for _, stop := range orders.Stops {
		if stop.SessionID == action.Session.ID || stop.Agent != "" && isAgent(stop.Agent, action.Agent) {
			return true, nil
		}
		sessions = sessions || stop.SessionID != ""
	}
	if !sessions {
		return false, nil
	}
	parent := ""
	if action.Session.ParentSessionID != nil {
		parent = *action.Session.ParentSessionID
	}
	line, err := above(parent)
	return err != nil || slices.ContainsFunc(orders.Stops, func(stop local.Stop) bool {
		return stop.SessionID != "" && slices.Contains(line, stop.SessionID)
	}), err
}

// isAgent compares the name in a stop with both names of an agent. The product
// can be chosen by the agent, but the connector cannot. A sign such as "-" and the
// case make no difference: "claude-code" at the gateway is claude_code.
func isAgent(name string, agent contracts.Agent) bool {
	name = plainAgent(name)
	return name == plainAgent(agent.Product) || name == plainAgent(agent.Connector)
}

func plainAgent(name string) string {
	plain := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, name)
	if plain == "" {
		return name
	}
	if known := agentPrograms[plain]; known != "" { // "claude" is claude_code
		return strings.ReplaceAll(known, "_", "")
	}
	return plain
}

// evidence returns what is kept behind an event, or nothing. cleaned is the
// content without passwords and keys, nil when they could not be replaced.
func (e *Edge) evidence(kind string, cleaned []byte) *store.Evidence {
	orders := e.standing.Load().orders
	if orders == nil || orders.EvidenceHours == 0 || len(cleaned) == 0 {
		return nil
	}
	text, found := plainText(cleaned)
	if !found {
		return nil
	}
	return &store.Evidence{Kind: kind, Text: text, Hours: orders.EvidenceHours}
}

// cleanEvidence deletes what is too old, and everything when evidence is off.
func (e *Edge) cleanEvidence(ctx context.Context) {
	now, hours := e.standing.Load(), 0
	if now.orders != nil {
		hours = now.orders.EvidenceHours
	} else if now.lost {
		hours = 72 // nobody knows if it is off. What is there still ends in time
	}
	if err := e.store.CleanEvidence(ctx, e.clock(), hours); err != nil && ctx.Err() == nil {
		e.log.Error("old evidence cannot be deleted", "error", err)
	}
}

// cleanEvents deletes the old events that were recorded without a server. An
// enrolled computer deletes the others when the server has them.
func (e *Edge) cleanEvents(ctx context.Context) {
	if err := e.store.ForgetOld(ctx, e.clock()); err != nil && ctx.Err() == nil {
		e.log.Error("old events cannot be deleted", "error", err)
	}
}

// watchOld deletes old evidence and old events, also while nothing else happens.
func (e *Edge) watchOld(ctx context.Context) {
	ticker := time.NewTicker(cleanTime)
	defer ticker.Stop()
	var clock steady
	for {
		e.cleanEvidence(ctx)
		if clock.look(e.clock(), time.Since(e.started)) {
			e.cleanEvents(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// steady says whether the clock of this computer can be believed. One that jumps
// far ahead would delete every event, and the system often puts it right soon.
// So it has to go on without a jump for settleTime first.
type steady struct {
	wall           time.Time
	running, since time.Duration
}

// look takes the time of the clock, and how long the edge runs. The second one
// does not change when somebody sets the clock.
func (s *steady) look(wall time.Time, running time.Duration) bool {
	wall = wall.Round(0) // only the clock
	if moved := wall.Sub(s.wall) - (running - s.running); s.wall.IsZero() || moved.Abs() > clockJump {
		s.since = running
	}
	s.wall, s.running = wall, running
	return running-s.since >= settleTime
}
