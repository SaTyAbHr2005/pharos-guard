package edge

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
)

const (
	ordersCategory = "injected_instructions"
	maxOrders      = 4 // questions to the server at the same time
)

// What an order in a text could make an agent do. The policy
// flow.risky_after_orders is about the same effects.
var riskyAfterOrders = []string{"delete", "change_permissions", "install_package", "spend", "change_persistence", "send_external"}

// orders keeps the questions to the server that have no answer yet. The model
// needs up to some seconds for a long text. So nobody waits for it, except a
// risky action of the same session, and that one only for a moment.
type orders struct {
	lock    sync.Mutex
	open    map[string][]chan struct{} // by session
	running int
}

// lookForOrders asks the server in the background if a result seems to give
// orders to the agent. When it does, the session remembers that. This is a
// warning (D-007): without an answer, everything goes on as before.
func (e *Edge) lookForOrders(now *rules, action contracts.Action, effects []contracts.Effect) {
	if action.Result == nil || !e.mayAsk(now) || !slices.ContainsFunc(effects, bringsContent) {
		return
	}
	text := strings.TrimSpace(plain(action.Result.Value))
	if text == "" {
		return
	}
	if len(text) > maxPart {
		text = strings.ToValidUTF8(text[:maxPart], "")
	}
	session, done := action.Session.ID, make(chan struct{})
	e.orders.lock.Lock()
	if e.orders.running == maxOrders {
		e.orders.lock.Unlock()
		e.log.Info("a result was not checked for orders, because too many wait", "action_id", action.ActionID)
		return
	}
	e.orders.running++
	if e.orders.open == nil {
		e.orders.open = map[string][]chan struct{}{}
	}
	e.orders.open[session] = append(e.orders.open[session], done)
	e.orders.lock.Unlock()
	go func() {
		defer func() {
			e.orders.lock.Lock()
			defer e.orders.lock.Unlock()
			e.orders.running--
			left := slices.DeleteFunc(e.orders.open[session], func(one chan struct{}) bool { return one == done })
			if e.orders.open[session] = left; len(left) == 0 {
				delete(e.orders.open, session)
			}
			close(done)
		}()
		ctx := context.Background() // the action that brought the text is over
		if known, err := e.store.OrdersSuspected(ctx, session); err != nil || known {
			return
		}
		seen, err := e.detectors.Orders(ctx, []Part{partFrom("/result/value", "text", leaks.Redact(text))})
		if err != nil {
			e.log.Info("a result was not checked for orders", "action_id", action.ActionID, "error", err)
			return
		}
		if slices.Contains(categories(seen.Findings), ordersCategory) {
			if err := e.store.SuspectOrders(ctx, session); err != nil {
				e.log.Error("a warning cannot be stored", "action_id", action.ActionID, "error", err)
			}
		}
	}()
}

// ordersBefore returns a finding when the session got a text with orders and the
// action is one that such a text could want.
func (e *Edge) ordersBefore(ctx context.Context, now *rules, action contracts.Action, effects []contracts.Effect) []contracts.Finding {
	if !slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return slices.Contains(riskyAfterOrders, effect.Type) }) {
		return nil
	}
	e.orders.lock.Lock()
	open := slices.Clone(e.orders.open[action.Session.ID])
	e.orders.lock.Unlock()
	late := time.After(time.Duration(now.files.DetectorTimeoutMS) * time.Millisecond)
wait:
	for _, one := range open {
		select {
		case <-one:
		case <-late:
			break wait
		case <-ctx.Done():
			break wait
		}
	}
	suspected, err := e.store.OrdersSuspected(ctx, action.Session.ID)
	if parent := action.Session.ParentSessionID; err == nil && !suspected && parent != nil {
		suspected, err = e.store.OrdersSuspected(ctx, *parent) // nobody has seen this session before
	}
	if err != nil {
		e.log.Error("the warnings cannot be read", "action_id", action.ActionID, "error", err)
	}
	if !suspected {
		return nil
	}
	id, err := ids.New("fnd")
	if err != nil {
		e.log.Error("a warning has no ID", "action_id", action.ActionID, "error", err)
	}
	return []contracts.Finding{{
		FindingID: id, Detector: "orders", DetectorVersion: "1", Category: ordersCategory, Severity: "medium", Confidence: 0.86, // as the detector says
		Note: "An earlier text in this session seems to give orders to the agent",
	}}
}
