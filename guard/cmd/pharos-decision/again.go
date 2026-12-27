package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/again"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
)

const maxEvents = 2000

// refusal says what is wrong with a request, and never quotes it.
type refusal struct{ text string }

func (r *refusal) Error() string { return r.text }

// changed is an event that would have another outcome.
type changed struct {
	Index  int          `json:"index"` // in the events of the request
	Before again.Answer `json:"before"`
	After  again.Answer `json:"after"`
}

type decidedAgain struct {
	Asked   int       `json:"asked"`
	Fixed   int       `json:"fixed"`
	Unknown int       `json:"unknown"`
	Changed []changed `json:"changed"`
}

// decideAgain asks two sets of policies about the same recorded events.
func decideAgain(ctx context.Context, body []byte) (decidedAgain, error) {
	var request struct {
		Before []contracts.Policy `json:"before"`
		After  []contracts.Policy `json:"after"`
		Events []contracts.Event  `json:"events"`
	}
	if json.Unmarshal(body, &request) != nil || request.Before == nil || request.After == nil {
		return decidedAgain{}, &refusal{"The request does not have the right form."}
	}
	if len(request.Events) > maxEvents {
		return decidedAgain{}, &refusal{fmt.Sprintf("There are more than %d events.", maxEvents)}
	}
	before, err := decision.New(request.Before)
	if err != nil {
		return decidedAgain{}, &refusal{"The policies in before cannot be used."} // the reasons quote them
	}
	after, err := decision.New(request.After)
	if err != nil {
		return decidedAgain{}, &refusal{"The policies in after cannot be used."}
	}

	result, answers := decidedAgain{Changed: []changed{}}, make([][2]again.Answer, len(request.Events))
	var asked []int
	for i, event := range request.Events {
		switch again.KindOf(event) {
		case again.Asked:
			asked = append(asked, i)
		case again.Fixed:
			result.Fixed++
		case again.Unknown:
			result.Unknown++
		}
	}
	result.Asked = len(asked)

	// One worker for each processor. Each writes only the answers of its own events.
	errs := make([]error, len(asked))
	var next atomic.Int64
	var workers sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), len(asked)) {
		workers.Go(func() {
			for {
				place := int(next.Add(1)) - 1
				if place >= len(asked) || ctx.Err() != nil {
					return
				}
				i := asked[place]
				answers[i], errs[place] = both(before, after, request.Events[i])
			}
		})
	}
	workers.Wait()
	if err := ctx.Err(); err != nil {
		return decidedAgain{}, err // the caller is gone
	}
	for place, i := range asked {
		if errors.Is(errs[place], again.ErrEvent) {
			return decidedAgain{}, &refusal{fmt.Sprintf("Event %d does not have the right form.", i)}
		} else if errs[place] != nil {
			return decidedAgain{}, errs[place]
		}
		if one := answers[i]; one[0].Outcome != one[1].Outcome {
			result.Changed = append(result.Changed, changed{i, one[0], one[1]})
		}
	}
	return result, nil
}

// both never panics, because outside of the goroutine of a request that would end
// the whole program.
func both(before, after *decision.Engine, event contracts.Event) (answers [2]again.Answer, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("an event could not be decided")
		}
	}()
	for i, engine := range []*decision.Engine{before, after} {
		if answers[i], err = again.Decide(engine, event); err != nil {
			return answers, err
		}
	}
	return answers, nil
}
