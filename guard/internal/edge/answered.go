package edge

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"sync"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/cursor"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/grokbuild"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

const (
	answerKept = time.Minute
	maxAnswers = 1000
)

// answered holds the newest answers for an agent that asks twice. Two agents also
// start the hooks of another one, so Pharos can hear about one event from two of
// them. The second answer has to be the same. Otherwise an approval would be used
// up by the first one, and each action would count twice.
type answered struct {
	turn sync.Mutex
	kept map[string]*oldAnswer
}

type oldAnswer struct {
	ready   chan struct{} // closed when there is an answer, or when there will be none
	found   bool
	verdict contracts.Verdict
	until   time.Time
}

func asksTwice(action contracts.Action) bool {
	return action.Agent.Connector == grokbuild.ID || action.Agent.Connector == cursor.ID
}

// nameOf names a message by all of its content, or returns nothing. Both messages
// of Grok Build have the same time in them. So the same command with the same ID at
// another time is a new action. Those of Cursor have no time, only the ID of the
// call. Without that, the ID of the action is a new one each time.
func nameOf(action contracts.Action) string {
	if action.Agent.Connector == cursor.ID {
		action.OccurredAt = ""
	}
	data, err := json.Marshal(action, json.Deterministic(true))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return string(sum[:])
}

// ask returns the answer to a message that came before, and waits when somebody is
// just looking at it. Otherwise the caller decides and hands the answer to first.
func (a *answered) ask(ctx context.Context, name string, now time.Time) (_ contracts.Verdict, found bool, first func(contracts.Verdict, error)) {
	nothing := func(contracts.Verdict, error) {}
	if name == "" {
		return contracts.Verdict{}, false, nothing
	}
	a.turn.Lock()
	old := a.kept[name]
	if old == nil || !now.Before(old.until) {
		if a.kept == nil || len(a.kept) >= maxAnswers {
			a.kept = map[string]*oldAnswer{} // at worst, an action counts twice
		}
		mine := &oldAnswer{ready: make(chan struct{}), until: now.Add(answerKept)}
		a.kept[name] = mine
		a.turn.Unlock()
		return contracts.Verdict{}, false, func(verdict contracts.Verdict, err error) {
			mine.verdict, mine.found = verdict, err == nil
			close(mine.ready)
		}
	}
	a.turn.Unlock()
	select {
	case <-old.ready:
		return old.verdict, old.found, nothing
	case <-ctx.Done():
		return contracts.Verdict{}, false, nothing
	}
}
