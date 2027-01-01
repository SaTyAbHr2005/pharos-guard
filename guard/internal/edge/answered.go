package edge

import (
	"crypto/sha256"
	"encoding/json/v2"
	"sync"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

const (
	answerKept = time.Minute
	maxAnswers = 1000
)

// answered holds the newest answers for an agent that asks twice. Grok Build also
// starts the hooks of another agent, so Pharos can hear about one event from two
// of them, one after the other. The second answer has to be the same. Otherwise an
// approval would be used up by the first one, and each action would count twice.
//
// Both messages have the same time in them. So the same command with the same ID
// at another time is a new action.
type answered struct {
	turn sync.Mutex
	kept map[string]oldAnswer
}

type oldAnswer struct {
	verdict contracts.Verdict
	until   time.Time
}

// nameOf names a message by all of its content, or returns nothing.
func nameOf(action contracts.Action) string {
	data, err := json.Marshal(action, json.Deterministic(true))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return string(sum[:])
}

func (a *answered) get(name string, now time.Time) (contracts.Verdict, bool) {
	a.turn.Lock()
	defer a.turn.Unlock()
	one, found := a.kept[name]
	return one.verdict, found && now.Before(one.until)
}

func (a *answered) keep(name string, verdict contracts.Verdict, now time.Time) {
	if name == "" {
		return
	}
	a.turn.Lock()
	defer a.turn.Unlock()
	if a.kept == nil || len(a.kept) >= maxAnswers {
		a.kept = map[string]oldAnswer{} // at worst, an action counts twice
	}
	a.kept[name] = oldAnswer{verdict, now.Add(answerKept)}
}
