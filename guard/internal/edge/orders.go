package edge

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
)

const (
	ordersCategory = "injected_instructions"
	maxOrders      = 4  // questions to the server at the same time
	maxOpenOrders  = 32 // with those that wait for one of these places
)

// These actions wait for an open answer. The policy flow.risky_after_orders is about
// the same effects.
var riskyAfterOrders = []string{"delete", "change_permissions", "install_package", "spend", "change_persistence", "send_external"}

// orders keeps the questions to the server that have no answer yet. The model
// needs up to some seconds for a long text. So nobody waits for it, except a
// risky action of the same session, and that one only for a moment.
type orders struct {
	lock  sync.Mutex
	open  map[string][]chan struct{} // by session
	count int
	place chan struct{} // holds one thing for each question that runs
}

// lookForOrders asks the server in the background if a result seems to give
// orders to the agent. When it does, the session remembers that. This is a
// warning (D-007): without an answer, everything goes on as before.
func (e *Edge) lookForOrders(now *rules, action contracts.Action, effects []contracts.Effect) {
	if action.Result == nil || !e.mayAsk(now) || !slices.ContainsFunc(effects, bringsContent) {
		return
	}
	// In JSON a control character needs six bytes. Many of them would make the
	// question too long, and nobody would look at the text.
	text := strings.TrimSpace(strings.Map(func(letter rune) rune {
		if unicode.IsControl(letter) && letter != '\n' && letter != '\t' {
			return ' '
		}
		return letter
	}, plain(action.Result.Value)))
	if text == "" {
		return
	}
	if len(text) > maxPart {
		text = strings.ToValidUTF8(text[:maxPart], "")
	}
	session, done := action.Session.ID, make(chan struct{})
	e.orders.lock.Lock()
	if e.orders.count == maxOpenOrders {
		e.orders.lock.Unlock()
		e.log.Info("a result was not checked for orders, because too many wait", "action_id", action.ActionID)
		return
	}
	e.orders.count++
	if e.orders.open == nil {
		e.orders.open, e.orders.place = map[string][]chan struct{}{}, make(chan struct{}, maxOrders)
	}
	e.orders.open[session] = append(e.orders.open[session], done)
	e.orders.lock.Unlock()
	go func() {
		defer func() {
			e.orders.lock.Lock()
			defer e.orders.lock.Unlock()
			e.orders.count--
			left := slices.DeleteFunc(e.orders.open[session], func(one chan struct{}) bool { return one == done })
			if e.orders.open[session] = left; len(left) == 0 {
				delete(e.orders.open, session)
			}
			close(done)
		}()
		e.orders.place <- struct{}{}
		defer func() { <-e.orders.place }()
		ctx := context.Background() // the action that brought the text is over
		if known, err := e.store.OrdersSuspected(ctx, session); err != nil || known {
			return
		}
		seen, err := e.detectors.Orders(ctx, []Part{partFrom("/result/value", "text", leaks.Redact(text))})
		if err != nil {
			e.log.Info("a result was not checked for orders", "action_id", action.ActionID, "error", err)
			return
		}
		if !seen.Complete {
			e.log.Info("a result was only partly checked for orders", "action_id", action.ActionID)
		}
		if slices.Contains(decision.Categories(seen.Findings), ordersCategory) {
			if err := e.store.SuspectOrders(ctx, session); err != nil {
				e.log.Error("a warning cannot be stored", "action_id", action.ActionID, "error", err)
			}
		}
	}()
}

// ordersBefore returns a finding when the session got a text with orders. Only an
// action that such a text could want waits for an open answer.
//
// Where the agent cannot ask the person, the server does. See withoutOrders for
// when it cannot either.
func (e *Edge) ordersBefore(ctx context.Context, now *rules, action contracts.Action, effects []contracts.Effect) []contracts.Finding {
	if len(effects) == 0 {
		return nil
	}
	if slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return slices.Contains(riskyAfterOrders, effect.Type) }) {
		e.waitForOrders(ctx, now, action.Session.ID)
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
		return nil
	}
	severity := "low"
	if connectors[action.Agent.Connector].abilities.CanAskUser == "yes" || e.files.Server != nil {
		severity = "medium"
	}
	return []contracts.Finding{{
		FindingID: id, Detector: "orders", DetectorVersion: "1", Category: ordersCategory, Severity: severity, Confidence: 0.86, // as the detector says
		Note: "An earlier text in this session seems to give orders to the agent",
	}}
}

// withoutOrders is for an action that nobody can approve now. The warning is then
// only written down. With a policy it would be a block that nobody can lift, and a
// model may not do that (D-007).
func withoutOrders(findings []contracts.Finding) []contracts.Finding {
	changed := slices.Clone(findings)
	for i := range changed {
		if changed[i].Category == ordersCategory {
			changed[i].Severity = "low"
		}
	}
	return changed
}

func (e *Edge) waitForOrders(ctx context.Context, now *rules, session string) {
	e.orders.lock.Lock()
	open := slices.Clone(e.orders.open[session])
	e.orders.lock.Unlock()
	late := time.After(time.Duration(now.files.DetectorTimeoutMS) * time.Millisecond)
	for _, one := range open {
		select {
		case <-one:
		case <-late:
			return
		case <-ctx.Done():
			return
		}
	}
}
