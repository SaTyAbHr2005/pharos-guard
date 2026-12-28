package cloud

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	maxOpenOrders  = 64 // with those that wait for one of these places
	ordersTime     = 12 * time.Second
	storeTime      = 5 * time.Second
)

// These actions wait for an open answer. The policy flow.risky_after_orders is about
// the same effects.
var riskyAfterOrders = []string{"delete", "change_permissions", "install_package", "spend", "change_persistence", "send_external"}

// orders keeps the questions to the server that have no answer yet, like at the edge.
// Another copy of the program does not know them. It only sees what was found.
type orders struct {
	lock    sync.Mutex
	open    map[string][]chan struct{} // by session
	count   int
	place   chan struct{} // holds one thing for each question that runs
	skipped atomic.Int64  // answers of tools that nobody looked at, since the last line in the log
}

// lookForOrders asks the server in the background if an answer of a tool seems to give
// orders to the agent. This is a warning (D-007): without an answer, everything goes on
// as before.
func (a *asking) lookForOrders(done *outcome) {
	if a.frame.SessionID == "" || done.before.orders || !a.now.mayAsk() {
		return // nothing follows in this session, or it has the warning already
	}
	for _, one := range done.units {
		if one.kind != result || !slices.ContainsFunc(one.effects, bringsContent) {
			continue
		}
		text := one.texts[0]
		if len(text) > maxPart {
			text = text[:maxPart]
		}
		// In JSON a control character needs six bytes.
		text = strings.TrimSpace(strings.Map(func(letter rune) rune {
			if unicode.IsControl(letter) && letter != '\n' && letter != '\t' {
				return ' '
			}
			return letter
		}, strings.ToValidUTF8(text, "")))
		if text != "" {
			a.orders.ask(a.Core, a.tenant, a.who.DeviceID, a.session, strings.Clone(text))
		}
	}
}

func (o *orders) ask(c *Core, tenant, device, session, text string) {
	done := make(chan struct{})
	o.lock.Lock()
	if o.count == maxOpenOrders {
		o.lock.Unlock()
		o.skipped.Add(1)
		return
	}
	o.count++
	o.open[session] = append(o.open[session], done)
	o.lock.Unlock()
	go func() {
		defer func() {
			if recover() != nil { // here it would end the whole program
				c.log.Error("a question about orders failed in an unexpected way", "company", tenant)
			}
			o.lock.Lock()
			defer o.lock.Unlock()
			o.count--
			left := slices.DeleteFunc(o.open[session], func(one chan struct{}) bool { return one == done })
			if o.open[session] = left; len(left) == 0 {
				delete(o.open, session)
			}
			close(done)
		}()
		o.place <- struct{}{}
		defer func() { <-o.place }()
		ctx, cancel := context.WithTimeout(context.Background(), ordersTime) // the request that brought the text is over
		defer cancel()
		seen, err := c.server.Orders(ctx, tenant, device, []contracts.DetectPart{partFrom(resultField, "text", leaks.Redact(text))})
		if err != nil || !seen.Complete {
			o.skipped.Add(1)
		}
		if !slices.Contains(decision.Categories(seen.Findings), ordersCategory) {
			return
		}
		ctx, cancel = context.WithTimeout(context.Background(), storeTime)
		defer cancel()
		if err := c.store.SuspectOrders(ctx, tenant, session); err != nil {
			c.log.Error("a warning cannot be stored", "company", tenant, "error", err)
		}
	}()
}

// waitForOrders is for a call that such a text could want. It waits for a moment. What
// was found is then in the database, where the decision reads it.
func (a *asking) waitForOrders(ctx context.Context) {
	if !slices.ContainsFunc(a.units, func(one *unit) bool {
		return one.kind == call && slices.ContainsFunc(slices.Concat(one.effects, one.seen.Effects), func(effect contracts.Effect) bool {
			return slices.Contains(riskyAfterOrders, effect.Type)
		})
	}) {
		return
	}
	a.orders.lock.Lock()
	open := slices.Clone(a.orders.open[a.session])
	a.orders.lock.Unlock()
	late := time.After(a.timeout())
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

// warning returns a finding when the session got a text with orders. When nobody can
// be asked about the action, it is only written down. With a policy it would be a block that
// nobody can lift, and a model may not do that.
func (a *asking) warning(st state, effects []contracts.Effect, reply *reply) []contracts.Finding {
	if !st.orders || len(effects) == 0 {
		return nil
	}
	severity := "medium"
	if reply != nil && reply.ApprovalID == "" && !reply.refused {
		severity = "low"
	}
	id, _ := ids.New("fnd")
	return []contracts.Finding{{
		FindingID: id, Detector: "orders", DetectorVersion: "1", Category: ordersCategory, Severity: severity, Confidence: 0.86, // as the detector says
		Note: "An earlier text in this session seems to give orders to the agent",
	}}
}
