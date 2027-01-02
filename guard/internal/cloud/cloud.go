// Package cloud answers the cloud of a vendor. It decides like the edge does, for a
// session that is on no computer that Pharos knows. What a session has touched is in
// PostgreSQL, so that several copies of the program can answer (D-077). It knows
// nothing about HTTP.
package cloud

import (
	"context"
	"crypto/ed25519"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	vendor "github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/claudeenterprise"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/control"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

const (
	timeFormat = "2006-01-02T15:04:05.000Z"

	maxRounds = 2 // questions for an approval for one request
)

// Pace says how long each step may take. What ends with By counts from the start of the
// request. After that, the risk rule counts.
type Pace struct {
	Look               time.Duration // the first questions to the database
	DetectBy           time.Duration // the detectors. 0 means twice the time that the company allows
	Approve, ApproveBy time.Duration
	Settle, SettleBy   time.Duration
	SettleLeast        time.Duration
}

var (
	// Calm is for a vendor that waits for 5 seconds. A disk that is slow for a moment must
	// not deny what is harmless.
	Calm = Pace{
		Look: 2 * time.Second, Approve: 2 * time.Second, ApproveBy: 4 * time.Second,
		Settle: 2500 * time.Millisecond, SettleBy: 4500 * time.Millisecond, SettleLeast: 500 * time.Millisecond,
	}
	// Quick is for a vendor that goes on after one second (D-081).
	Quick = Pace{
		Look: 200 * time.Millisecond, DetectBy: 420 * time.Millisecond, Approve: 200 * time.Millisecond, ApproveBy: 550 * time.Millisecond,
		Settle: 300 * time.Millisecond, SettleBy: 700 * time.Millisecond, SettleLeast: 80 * time.Millisecond,
	}
)

// within returns what is left for a step: at most this long, and not after by.
func (a *asking) within(most, by time.Duration) time.Duration {
	if by == 0 {
		return most
	}
	return max(min(most, by-time.Since(a.start)), 0)
}

var (
	// ErrNoPolicies means that nobody can decide for this company.
	ErrNoPolicies = errors.New("there are no policies for this company")
	// ErrRepeated means that a request with this ID was answered before.
	ErrRepeated = errors.New("this request was seen before")
)

// Connector is what the core needs to know about one vendor.
type Connector struct {
	ID     string
	Vendor string
	// HowToGoOn is the last sentence for a person whose message was stopped.
	HowToGoOn func(product string) string
	Pace      Pace
	// Watched means that the vendor never asks, so its history is all that there is. Then
	// the detectors look at it, and the input of a call counts as well as its answer.
	Watched bool
}

// server is the Control API, or a pretend one in tests.
type server interface {
	Look(ctx context.Context, tenant, device string, timeout time.Duration, parts []contracts.DetectPart) (contracts.DetectAnswer, error)
	Orders(ctx context.Context, tenant, device string, parts []contracts.DetectPart) (contracts.DetectAnswer, error)
	Approve(ctx context.Context, tenant, device string, requests []control.ApprovalRequest) ([]control.ApprovalAnswer, error)
}

// Options says what the core works with.
type Options struct {
	Connector      Connector
	Database       *Database
	Server         *Server
	SigningKeys    []ed25519.PublicKey // of the bundles
	FingerprintKey []byte
	Log            *slog.Logger
}

// Core answers requests. Many goroutines can use it.
type Core struct {
	connector Connector
	store     store
	server    server
	keys      []string // to check bundles
	secret    []byte
	log       *slog.Logger
	clock     func() time.Time

	companies companies
	people    people
	seen      memory
	orders    orders
	tallies   tallies
}

// New returns a core. Run has to be started as well.
func New(options Options) (*Core, error) {
	if len(options.FingerprintKey) < 32 {
		return nil, errors.New("the key for fingerprints needs 32 bytes")
	}
	if len(options.SigningKeys) == 0 {
		return nil, errors.New("there is no key to check policies with")
	}
	return newCore(options.Connector, options.Database, options.Server, keyTexts(options.SigningKeys), options.FingerprintKey, options.Log), nil
}

func newCore(connector Connector, store store, server server, keys []string, secret []byte, log *slog.Logger) *Core {
	return &Core{
		connector: connector, store: store, server: server, keys: keys, secret: secret, log: log, clock: time.Now,
		companies: companies{all: map[string]*company{}}, people: people{known: map[string]knownPerson{}},
		seen: memory{now: map[string]bool{}}, orders: orders{open: map[string][]chan struct{}{}, place: make(chan struct{}, maxOrders)},
		tallies: tallies{all: map[string]*tally{}},
	}
}

// Answer is what the vendor gets.
type Answer struct {
	Allow     bool
	Reason    string // for the person, when it is no
	Reference string // the ID of the verdict
	Why       Why    // when it is no
	// After is what can wait until the answer was sent. It returns at once.
	After func()
}

// Why is the kind of a no.
type Why int

// A policy, a wait for an approval, a stop of the security team, or something that did
// not work.
const (
	ByPolicy Why = iota + 1
	WaitsForApproval
	ByStop
	ByFailure
)

func whyOf(verdict contracts.EventVerdict, link string) Why {
	switch {
	case link != "":
		return WaitsForApproval
	case slices.Contains(verdict.PolicyIDs, decision.StopID):
		return ByStop
	case verdict.Degraded:
		return ByFailure
	}
	return ByPolicy
}

// asking is one request on its way.
type asking struct {
	*Core
	tenant  string
	frame   vendor.Frame
	session string // our ID
	now     *rules
	start   time.Time

	who   person
	first state // as it was before the detectors were asked
	units []*unit
	chain [][]byte  // of a conversation: the hash up to each part. chain[0] is about nothing
	from  int       // the first part that is new
	known []passage // of a step: a hash of each message and answer in it
	// tooMany says that there are more calls than anybody can look at in time.
	tooMany bool
	again   bool // there is nothing new, but a stop counts for the newest part once more
	last    bool // there is no other try
	tools   map[toolKey][]contracts.Effect
	asked   map[string]decision.Answer // the policies give the same answer to the same question
}

// Decide answers one request. An error means that there is no answer.
func (c *Core) Decide(ctx context.Context, tenant string, frame vendor.Frame) (Answer, error) {
	start := time.Now()
	if !c.seen.claim(tenant, frame.RequestID) {
		return Answer{}, ErrRepeated
	}
	answered := false
	defer func() {
		if !answered { // the vendor can ask the same again
			c.seen.release(tenant, frame.RequestID)
		}
	}()
	if frame.Kind != "prompt" && frame.Kind != "tool_call" && frame.Kind != "file" && frame.Kind != "step" {
		// The vendor asks to allow what is new, otherwise it counts as a failure.
		if err := c.keepID(ctx, tenant, frame.RequestID); err != nil {
			return Answer{}, err
		}
		answered = true
		c.tallies.add(tenant, func(one *tally) { one.requests++; one.unknownTypes++ })
		return Answer{Allow: true}, nil
	}
	now, err := c.rules(ctx, tenant)
	if err != nil {
		return Answer{}, err
	}
	a := c.newAsking(tenant, frame, now)
	a.start = start
	if a.session, err = c.sessionID(tenant, frame); err != nil {
		return Answer{}, err
	}
	answer, err := a.decide(ctx)
	if errors.Is(err, errGone) {
		// The account belongs to another person by now, so everything starts again.
		c.people.forget(a.key())
		session := a.session
		a = c.newAsking(tenant, frame, now)
		a.start, a.session, a.last = start, session, true
		answer, err = a.decide(ctx)
	}
	if err != nil {
		return Answer{}, err
	}
	answered = true
	took := time.Since(start)
	c.tallies.add(tenant, func(one *tally) {
		one.requests++
		one.lastAt, one.lastMS = c.clock(), float32(took.Microseconds())/1000
		if !answer.Allow {
			one.denied++
		}
	})
	return answer, nil
}

// Unreadable says no to a request that was signed, but that nobody can look at. There is no
// event, because nobody knows whose request it is.
func (c *Core) Unreadable(ctx context.Context, tenant, request, why string) (Answer, error) {
	if c.Repeated(ctx, tenant, request) {
		return Answer{}, ErrRepeated
	}
	return c.Unseen(tenant, why), nil
}

// Unseen is a no about something that nobody looked at.
func (c *Core) Unseen(tenant, why string) Answer {
	c.log.Warn("a request of a vendor cannot be looked at, so the answer is no", "company", tenant, "why", why)
	c.tallies.add(tenant, func(one *tally) { one.requests++; one.denied++; one.lastAt = c.clock() })
	return Answer{Reason: "Pharos stopped this request. " + why + " " + c.connector.HowToGoOn(""), Why: ByFailure}
}

// Late counts an answer that came after the vendor had gone on.
func (c *Core) Late(tenant string) {
	c.log.Warn("an answer came too late for the vendor", "company", tenant)
	c.tallies.add(tenant, func(one *tally) { one.late++ })
}

// Ready says whether the company has policies that can be used.
func (c *Core) Ready(ctx context.Context, tenant string) bool {
	_, err := c.rules(ctx, tenant)
	return err == nil
}

// Repeated keeps the ID of a request that cannot be read, and says if it was there.
func (c *Core) Repeated(ctx context.Context, tenant, request string) bool {
	return !c.seen.claim(tenant, request) || errors.Is(c.keepID(ctx, tenant, request), ErrRepeated)
}

// keepID only fails for an ID that is known. Without the database, the memory has it.
func (c *Core) keepID(ctx context.Context, tenant, request string) error {
	limited, cancel := context.WithTimeout(ctx, c.connector.Pace.Look)
	defer cancel()
	err := c.store.Remember(limited, tenant, request)
	if errors.Is(err, ErrRepeated) {
		return err
	}
	if err != nil {
		c.log.Error("the ID of a request cannot be stored", "company", tenant, "error", err)
	}
	return ctx.Err()
}

// sessionID joins the account and the name of the session, because a person can name
// the session of somebody else.
func (c *Core) sessionID(tenant string, frame vendor.Frame) (string, error) {
	if frame.SessionID == "" {
		return ids.New("ses")
	}
	return ids.From("ses", tenant, c.connector.ID, frame.Person.ID, frame.SessionID)
}

func (c *Core) newAsking(tenant string, frame vendor.Frame, now *rules) *asking {
	return &asking{
		Core: c, tenant: tenant, frame: frame, now: now, start: time.Now(),
		tools: map[toolKey][]contracts.Effect{}, asked: map[string]decision.Answer{},
	}
}

func (a *asking) agent() contracts.Agent {
	return contracts.Agent{Vendor: a.connector.Vendor, Product: tidy(a.frame.Product), Connector: a.connector.ID}
}

func (a *asking) actor() contracts.Actor {
	return contracts.Actor{UserID: a.who.UserID, DeviceID: a.who.DeviceID, Groups: list(a.who.Groups), IdentitySource: "vendor"}
}

// errWait means that the server has to be asked for an approval first.
var errWait = errors.New("an approval is needed")

func (a *asking) decide(ctx context.Context) (Answer, error) {
	away := a.look(ctx)
	if errors.Is(away, ErrRepeated) || ctx.Err() != nil {
		return Answer{}, errors.Join(away, ctx.Err())
	}
	if away != nil {
		a.log.Error("the database does not answer, so the risk rule counts", "company", a.tenant, "error", away)
	}
	a.prepare(ctx)
	if away == nil {
		a.detect(ctx)
	} else {
		a.unlooked()
	}
	a.complete()
	if err := ctx.Err(); err != nil {
		return Answer{}, err
	}
	var replies map[*unit]*reply
	var done *outcome
	var ready *change // what to store when nobody else has changed the session
	if away == nil {
		// Nothing is locked here, so the work takes no time from others.
		var wants []*unit
		if done, wants = a.settle(a.first, nil); len(wants) > 0 {
			replies = a.seekApprovals(ctx, wants)
			done, wants = a.settle(a.first, replies)
		}
		if next, err := done.change(a); err == nil && len(wants) == 0 {
			ready = &next
		}
	}
	for round := 1; away == nil; round++ {
		limited, cancel := context.WithTimeout(ctx, max(a.within(a.connector.Pace.Settle, a.connector.Pace.SettleBy), a.connector.Pace.SettleLeast))
		var wants []*unit
		away = a.store.Settle(limited, a.key(), func(st state) (change, error) {
			if ready != nil && st.same(a.first) {
				return *ready, nil
			}
			ready = nil // the units hold only the last decision
			done, wants = a.settle(st, replies)
			if len(wants) > 0 && round <= maxRounds {
				return change{}, errWait
			}
			return done.change(a)
		})
		cancel()
		if !errors.Is(away, errWait) {
			break
		}
		// The session has changed since the first look, so there is something new to ask.
		asked := a.seekApprovals(ctx, wants)
		for one, answer := range replies {
			if asked[one] == nil {
				asked[one] = answer
			}
		}
		replies, away = asked, nil
	}
	if errors.Is(away, ErrRepeated) || away != nil && ctx.Err() != nil { // what is stored counts
		return Answer{}, errors.Join(away, ctx.Err())
	}
	if errors.Is(away, errGone) && !a.last {
		return Answer{}, errGone
	}
	if away != nil {
		// Without a record, only the stricter answer counts.
		a.log.Error("a verdict cannot be stored, so the risk rule counts", "company", a.tenant, "error", away)
		st := a.first
		st.degraded, st.unwritable = true, errors.Is(away, errEvent)
		done, _ = a.settle(st, map[*unit]*reply{})
	}
	a.countTools()
	return a.answer(done, away == nil), nil
}

// answer turns what was decided into words.
func (a *asking) answer(done *outcome, stored bool) Answer {
	if done.stopped == nil {
		return Answer{Allow: true, After: func() {
			if stored { // otherwise nothing can keep the warning
				a.lookForOrders(done)
			}
		}}
	}
	return Answer{Reason: a.reason(done.stopped), Reference: done.stopped.verdict.VerdictID, Why: whyOf(done.stopped.verdict, done.stopped.link), After: func() {}}
}

// Run looks for new policies and writes the counters, until the context ends.
func (c *Core) Run(ctx context.Context) {
	policies, counters, old := time.NewTicker(policyTime), time.NewTicker(tallyTime), time.NewTicker(memoryTime)
	defer policies.Stop()
	defer counters.Stop()
	defer old.Stop()
	var work sync.WaitGroup
	defer work.Wait()
	// Each kind of work has its own goroutine, so that a slow database does not hold up the others.
	loop := func(tick <-chan time.Time, do func()) {
		work.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick:
					do()
				}
			}
		})
	}
	loop(policies.C, func() { c.refresh(ctx) })
	loop(counters.C, func() { c.writeTallies(ctx) })
	loop(old.C, c.seen.age)
}

// Close writes the last counters.
func (c *Core) Close(ctx context.Context) { c.writeTallies(ctx) }

// Know loads the policies of these companies, so that the first request does not wait.
func (c *Core) Know(ctx context.Context, tenants []string) {
	for _, tenant := range tenants {
		if _, err := c.rules(ctx, tenant); err != nil {
			c.log.Warn("a company has no policies that can be used yet", "company", tenant)
		}
	}
}

// Refused counts a request without a verdict.
func (c *Core) Refused(tenant string) { c.tallies.add(tenant, func(one *tally) { one.refused++ }) }

// memory holds the IDs of the requests of this copy of the program. PostgreSQL has
// them for all copies. This one also works while PostgreSQL is away.
type memory struct {
	lock     sync.Mutex
	now, old map[string]bool
}

// memoryTime is longer than a signature counts, so an ID stays for at least that long.
const memoryTime = 15 * time.Minute

func (m *memory) claim(tenant, request string) bool {
	m.lock.Lock()
	defer m.lock.Unlock()
	name := tenant + "/" + request
	if m.now[name] || m.old[name] {
		return false
	}
	m.now[name] = true
	return true
}

func (m *memory) release(tenant, request string) {
	m.lock.Lock()
	defer m.lock.Unlock()
	delete(m.now, tenant+"/"+request)
	delete(m.old, tenant+"/"+request)
}

func (m *memory) age() {
	m.lock.Lock()
	defer m.lock.Unlock()
	m.now, m.old = map[string]bool{}, m.now
}

// tidy makes a name from a vendor fit into a message.
func tidy(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < ' ' || r >= 0x7F && r <= 0x9F {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, "\uFFFD"))
	if name == "" {
		return "unknown"
	}
	if letters := []rune(name); len(letters) > maxName {
		// The end makes sure that a long name never becomes the name of another tool.
		return string(letters[:maxName-20]) + "..." + shortHash(name)
	}
	return name
}

const maxName = 256
