package cloud

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

const (
	recentTime = 10 * time.Minute
	maxRecent  = 300 // entries of one session
	maxPassed  = 8
	personTime = 30 * time.Second // before the database is asked again who somebody is
	maxPeople  = 100_000
)

// store is the database, or a pretend one in tests.
type store interface {
	// Look reads what counts for a request, without a lock. It asks who the person is
	// only when who is empty. ErrRepeated means that the request is known.
	Look(ctx context.Context, key key, who person) (person, state, error)
	// Settle locks the session, lets decide look at it, and stores what comes out. It
	// can call decide more than once. An error of decide is returned, and nothing is stored.
	Settle(ctx context.Context, key key, decide func(state) (change, error)) error
	// Remember keeps the ID of a request that has no verdict.
	Remember(ctx context.Context, tenant, request string) error
	SuspectOrders(ctx context.Context, tenant, session string) error
	// Bundles returns the newest ones with a number above, the newest one first.
	Bundles(ctx context.Context, tenant string, above int64) ([]storedBundle, error)
	Stops(ctx context.Context, tenant string) ([]stop, error)
	AddTally(ctx context.Context, tenant string, day string, one tally, known func(server, tool string) bool) error
}

// key says what a request is about.
type key struct {
	tenant, request, session string
	product                  string
	vendorUser, email        string
	directory                string   // tenant and object ID, or ""
	groups                   []string // nil when the vendor does not know them
	who                      person   // for Settle
}

func (a *asking) key() key {
	one := key{
		tenant: a.tenant, request: a.frame.RequestID, session: a.session, product: tidy(a.frame.Product),
		vendorUser: a.frame.Person.ID, email: a.frame.Person.Email, directory: a.frame.Person.Directory, who: a.who,
	}
	if a.frame.Person.GroupsKnown {
		one.groups = groupsOf(a.frame.Person.Groups)
	}
	return one
}

// groupsOf makes the names fit into a message.
func groupsOf(names []string) []string {
	found := []string{}
	for _, name := range names {
		if name = tidy(name); !slices.Contains(found, name) && len(found) < 1000 {
			found = append(found, name)
		}
	}
	return found
}

// person is somebody whom Pharos knows.
type person struct {
	UserID, DeviceID string
	Groups           []string
}

// state is what the database knows about a session.
type state struct {
	labels []string
	recent []counted
	passed []passage
	calls  []openCall
	orders bool // a text seemed to give orders to the agent
	stops  []stop
	// Something does not work, so the risk rule counts.
	degraded bool
	// The event itself cannot be written, so nothing may go through.
	unwritable bool
}

// same says whether a decision about the other state is also right for this one.
func (s state) same(other state) bool {
	return !s.degraded && !other.degraded && s.orders == other.orders && slices.Equal(s.labels, other.labels) && slices.Equal(s.passed, other.passed) && slices.Equal(s.calls, other.calls) &&
		slices.EqualFunc(s.recent, other.recent, func(a, b counted) bool { return a.kind == b.kind && a.count == b.count && a.at.Equal(b.at) }) &&
		slices.Equal(s.stops, other.stops)
}

// change is what a decision adds.
type change struct {
	labels []string
	recent []counted
	passed []passage
	calls  []openCall
	events [][]byte // with any device_sequence
}

// counted is so many effects of one type at one time.
type counted struct {
	at    time.Time
	kind  string
	count int64
}

func writeRecent(all []counted) ([]byte, error) {
	rows := make([][3]any, len(all))
	for i, one := range all {
		rows[i] = [3]any{one.at.UTC().Format(timeFormat), one.kind, one.count}
	}
	return json.Marshal(rows)
}

var errStored = errors.New("a stored session cannot be read")

func readRecent(data []byte) ([]counted, error) {
	var rows [][]jsontext.Value
	if json.Unmarshal(data, &rows) != nil {
		return nil, errStored
	}
	all := make([]counted, len(rows))
	for i, row := range rows {
		var at string
		if len(row) != 3 || json.Unmarshal(row[0], &at) != nil || json.Unmarshal(row[1], &all[i].kind) != nil || json.Unmarshal(row[2], &all[i].count) != nil {
			return nil, errStored
		}
		var err error
		if all[i].at, err = time.Parse(timeFormat, at); err != nil || all[i].count < 0 {
			return nil, errStored
		}
	}
	return all, nil
}

// lately sums up what a session did in the last minutes.
func lately(all []counted, now time.Time) map[string]int64 {
	sums := map[string]int64{}
	for _, one := range all {
		if now.Sub(one.at) < recentTime {
			sums[one.kind] += one.count
		}
	}
	return sums
}

// addRecent leaves out what is too old. With too many entries, the oldest ones are
// joined into one of a later time, so they count for longer and never for less.
func addRecent(all []counted, effects map[string]int64, now time.Time) []counted {
	all = slices.DeleteFunc(slices.Clone(all), func(one counted) bool { return now.Sub(one.at) >= recentTime })
	for _, kind := range slices.Sorted(maps.Keys(effects)) {
		all = append(all, counted{now, kind, effects[kind]})
	}
	if len(all) <= maxRecent {
		return all
	}
	old, rest := all[:len(all)-maxRecent/2], all[len(all)-maxRecent/2:]
	sums, latest := map[string]int64{}, old[len(old)-1].at
	for _, one := range old {
		sums[one.kind] += one.count
	}
	var joined []counted
	for _, kind := range slices.Sorted(maps.Keys(sums)) {
		joined = append(joined, counted{latest, kind, sums[kind]})
	}
	return append(joined, rest...)
}

// passage is a start of a conversation that was let through: how many parts it has,
// and the hash of all of them.
type passage struct {
	count int
	hash  string
}

func writePassed(all []passage) ([]byte, error) {
	rows := make([][2]any, len(all))
	for i, one := range all {
		rows[i] = [2]any{one.count, one.hash}
	}
	return json.Marshal(rows)
}

func readPassed(data []byte) ([]passage, error) {
	var rows [][]jsontext.Value
	if json.Unmarshal(data, &rows) != nil {
		return nil, errStored
	}
	all := make([]passage, len(rows))
	for i, row := range rows {
		if len(row) != 2 || json.Unmarshal(row[0], &all[i].count) != nil || json.Unmarshal(row[1], &all[i].hash) != nil || all[i].count < 0 {
			return nil, errStored
		}
	}
	return all, nil
}

// chainOf returns the hash up to each part. It has a key, so nobody can find out from
// the database if a session holds a known text.
func (a *asking) chainOf() [][]byte {
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte("passed/" + a.session))
	chain := make([][]byte, 1, len(a.frame.Parts)+1)
	chain[0] = mac.Sum(nil)
	for _, part := range a.frame.Parts {
		mac.Reset()
		mac.Write(chain[len(chain)-1])
		mac.Write(part.Hash[:])
		chain = append(chain, mac.Sum(nil))
	}
	return chain
}

// passedParts says how many parts from the start were let through before.
func passedParts(chain [][]byte, passed []passage) int {
	most := 0
	for _, one := range passed {
		if one.count > most && one.count < len(chain) && hex.EncodeToString(chain[one.count]) == one.hash {
			most = one.count
		}
	}
	return most
}

func addPassed(passed []passage, chain [][]byte) []passage {
	last := len(chain) - 1
	one := passage{last, hex.EncodeToString(chain[last])}
	passed = append(slices.DeleteFunc(slices.Clone(passed), func(other passage) bool { return other == one }), one)
	return passed[max(0, len(passed)-maxPassed):]
}

// openCall is a tool that was let through, and whose answer has not come yet. The vendor
// does not say which call an answer belongs to, only the tool.
type openCall struct{ tool, action string }

const maxCallsOpen = 20

func toolOf(one *unit) string {
	server := ""
	if one.tool.MCPServer != nil {
		server = *one.tool.MCPServer
	}
	return shortHash(server + "\x00" + one.tool.Name)
}

func writeCalls(all []openCall) ([]byte, error) {
	rows := make([][2]string, len(all))
	for i, one := range all {
		rows[i] = [2]string{one.tool, one.action}
	}
	return json.Marshal(rows)
}

func readCalls(data []byte) ([]openCall, error) {
	var rows [][]string
	if json.Unmarshal(data, &rows) != nil {
		return nil, errStored
	}
	all := make([]openCall, len(rows))
	for i, row := range rows {
		if len(row) != 2 {
			return nil, errStored
		}
		all[i] = openCall{row[0], row[1]}
	}
	return all, nil
}

// marks returns a keyed hash for each message and answer of a step. The vendor sends only
// the recent ones, so what they follow does not count (D-082).
func (a *asking) marks() []passage {
	mac := hmac.New(sha256.New, a.secret)
	marks := []passage{}
	for _, part := range a.frame.Parts[:len(a.frame.Parts)-1] {
		mac.Reset()
		mac.Write([]byte("part/" + a.session + "/"))
		mac.Write(part.Hash[:])
		marks = append(marks, passage{0, hex.EncodeToString(mac.Sum(nil)[:16])})
	}
	return marks
}

// stop is an order of the security team.
type stop struct{ session, user, agent string } // user is empty for the whole company

// stops says whether one of them is about this session or this agent.
func isStopped(all []stop, session, user string, agent contracts.Agent) bool {
	return slices.ContainsFunc(all, func(one stop) bool {
		if one.session != "" {
			return one.session == session
		}
		name := plainAgent(one.agent)
		return (one.user == "" || one.user == user) && one.agent != "" && (name == plainAgent(agent.Product) || name == plainAgent(agent.Connector))
	})
}

// plainAgent compares names like the edge does: a sign such as "-" and the case make
// no difference, and "claude" is claude_code.
func plainAgent(name string) string {
	plain := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, name)
	switch plain {
	case "":
		return name
	case "claude":
		return "claudecode"
	}
	return plain
}

// people remembers for a moment who the accounts of a vendor are. While the database
// is away, what it said last counts.
type people struct {
	lock  sync.Mutex
	known map[string]knownPerson
}

type knownPerson struct {
	person
	at time.Time
}

// nameOf changes when the vendor says something else about an account.
func (k key) nameOf() string {
	groups, _ := json.Marshal(k.groups)
	return shortHash(k.tenant + "\x00" + k.vendorUser + "\x00" + k.email + "\x00" + k.directory + "\x00" + string(groups))
}

func (p *people) get(k key, now time.Time) (one person, fresh, found bool) {
	p.lock.Lock()
	defer p.lock.Unlock()
	known, found := p.known[k.nameOf()]
	return known.person, found && now.Sub(known.at) < personTime, found
}

func (p *people) set(k key, one person, now time.Time) {
	p.lock.Lock()
	defer p.lock.Unlock()
	if len(p.known) >= maxPeople {
		clear(p.known)
	}
	p.known[k.nameOf()] = knownPerson{one, now}
}

func (p *people) forget(k key) {
	p.lock.Lock()
	defer p.lock.Unlock()
	delete(p.known, k.nameOf())
}

// look reads who asks and what the session has touched. After an error, the memory
// has to do, and the risk rule counts.
func (a *asking) look(ctx context.Context) error {
	name := a.key()
	who, fresh, found := a.people.get(name, a.clock())
	ask := who
	if !fresh {
		ask = person{}
	}
	limited, cancel := context.WithTimeout(ctx, a.connector.Pace.Look)
	defer cancel()
	got, first, err := a.store.Look(limited, name, ask)
	if err != nil {
		if a.who = who; !found {
			a.who = person{Groups: name.groups}
		}
		a.first = state{degraded: true, stops: a.now.stops}
		return err
	}
	if !fresh {
		a.people.set(name, got, a.clock())
	}
	a.who, a.first = got, first
	return nil
}
