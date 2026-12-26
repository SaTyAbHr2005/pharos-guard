package edge

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/control"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/envelope"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const mebibyte = 1 << 20

type fields = map[string]any

func stopSession(t testing.TB, id string) fields {
	return fields{"stop_id": newID(t, "stp"), "kind": "session", "session_id": id, "agent": nil}
}

func stopAgent(t testing.TB, name string) fields {
	return fields{"stop_id": newID(t, "stp"), "kind": "agent", "session_id": nil, "agent": name}
}

// signed makes the envelope with orders that the pretend server sends.
func (e enrolled) signed(t testing.TB, key ed25519.PrivateKey, at time.Time, change fields) []byte {
	t.Helper()
	payload := fields{
		"tenant_id": e.files.Server.TenantID, "device_id": e.files.Server.DeviceID, "issued_at": at.UTC().Format(timeFormat),
		"stops": []fields{}, "evidence_hours": 0, "evidence_wanted": []fields{},
	}
	for name, value := range change {
		payload[name] = value
	}
	data, err := envelope.Seal(local.DeviceOrders, "", text(payload), key)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// order lets the server send these orders, and the edge get them.
func (e enrolled) order(t testing.TB, at time.Time, change fields) {
	t.Helper()
	e.send(t, e.signed(t, e.signer, at, change))
}

func (e enrolled) send(t testing.TB, orders []byte) {
	t.Helper()
	e.company.set(func() { e.company.orders = orders })
	e.link.asked = time.Time{}
	if err := e.link.once(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (e enrolled) reads(t testing.TB, session string) contracts.Action {
	action := inProject(t, session, "cat notes.txt")
	action.Agent.Connector, action.Agent.Product = "claude_code", "claude_code"
	return action
}

// inProject is a command in a folder that is absolute on every system.
func inProject(t testing.TB, session, command string) contracts.Action {
	return at(filepath.ToSlash(t.TempDir()), bash(t, session, command))
}

func message(t testing.TB, session, words string) contracts.Action {
	action := inProject(t, session, "x")
	action.Checkpoint, action.Tool, action.Content = "input", nil, &contracts.Content{Role: "user", Text: words, Mentions: []string{}}
	return action
}

func (e enrolled) isStoppedNow(t *testing.T, name string, action contracts.Action) {
	t.Helper()
	verdict := e.decide(t, action)
	expect(t, name, verdict, "deny", "policy", "pharos.stop")
	if verdict.Approval != nil || verdict.Transform != nil {
		t.Errorf("%s: there is a way around it: %+v", name, verdict)
	}
	events, err := e.store.Events(t.Context(), 1)
	if err != nil || len(events) != 1 || events[0].Verdict == nil || events[0].Verdict.Decision != "deny" || !slices.Equal(events[0].Verdict.PolicyIDs, []string{"pharos.stop"}) {
		t.Errorf("%s: the event is %s, %v", name, text(events), err)
	}
}

func (e enrolled) goesOn(t *testing.T, name string, action contracts.Action) {
	t.Helper()
	if verdict := e.decide(t, action); verdict.Decision != "allow" || verdict.Degraded {
		t.Errorf("%s: got %s (%s) %q", name, verdict.Decision, verdict.ReasonCode, verdict.PolicyIDs)
	}
}

// back starts the edge again, as after a crash.
func (e enrolled) back(t *testing.T) enrolled {
	t.Helper()
	return enrolled{again(t, e.setup), e.company, nil, e.signer, e.signers}.linked()
}

func TestAStoppedSessionDoesNothing(t *testing.T) {
	e, now := enroll(t), time.Now()
	session, other := newID(t, "ses"), newID(t, "ses")
	e.goesOn(t, "before", e.reads(t, session))
	below := e.reads(t, newID(t, "ses"))
	below.Session.ParentSessionID = &session
	e.goesOn(t, "a sub-agent before", below)
	deep := e.reads(t, newID(t, "ses"))
	deep.Session.ParentSessionID = &below.Session.ID
	e.goesOn(t, "a sub-agent of it", deep)

	e.order(t, now, fields{"stops": []fields{stopSession(t, session)}})
	check := func(e enrolled, when string) {
		t.Helper()
		e.isStoppedNow(t, when+", reading", e.reads(t, session))
		e.isStoppedNow(t, when+", deleting", inProject(t, session, "rm notes.txt"))
		e.isStoppedNow(t, when+", a message", message(t, session, "go on"))
		key := "AKIA" + strings.Repeat("Q7", 8)
		e.isStoppedNow(t, when+", a message with a key", message(t, session, "use "+key))
		e.isStoppedNow(t, when+", a command with a key", inProject(t, session, "echo "+key))
		e.isStoppedNow(t, when+", a sub-agent", e.reads(t, below.Session.ID)) // its message does not name the parent
		e.isStoppedNow(t, when+", one below it", e.reads(t, deep.Session.ID))
		fresh := e.reads(t, newID(t, "ses"))
		fresh.Session.ParentSessionID = &deep.Session.ID
		e.isStoppedNow(t, when+", a new one below", fresh)
		result := ran(t, e.reads(t, session), "a text")
		result.Agent.Connector = "mcp_gateway"
		e.isStoppedNow(t, when+", an answer that the gateway holds", result)
		result = ran(t, e.reads(t, session), "a text")
		e.goesOn(t, when+", an answer that the agent has already", result)
		expect(t, when+", Pharos itself", e.decide(t, inProject(t, session, "cat "+filepath.ToSlash(e.files.Folder)+"/token")), "deny", "self_protection")
		e.goesOn(t, when+", another session", e.reads(t, other))
		e.goesOn(t, when+", a message in another session", message(t, other, "hello"))
	}
	check(e, "stopped")
	e = e.back(t)
	check(e, "after a restart")
	e.company.set(func() { e.company.orders = nil }) // an older server
	e.link.asked = time.Time{}
	e.once(t, "")
	check(e, "an answer without orders")

	e.order(t, now.Add(time.Second), nil)
	e.goesOn(t, "lifted", e.reads(t, session))
	e.goesOn(t, "lifted, a sub-agent", e.reads(t, deep.Session.ID))
}

// A session that names another parent later still belongs to the first one.
func TestAStopFollowsEveryParent(t *testing.T) {
	e := enroll(t)
	first, second, child := newID(t, "ses"), newID(t, "ses"), newID(t, "ses")
	for _, parent := range []string{first, second} {
		action := e.reads(t, child)
		action.Session.ParentSessionID = &parent
		e.decide(t, action)
	}
	e.order(t, time.Now(), fields{"stops": []fields{stopSession(t, first)}})
	e.isStoppedNow(t, "the first parent", e.reads(t, child))
	e.goesOn(t, "the other parent", e.reads(t, second))
	e.order(t, time.Now().Add(time.Second), fields{"stops": []fields{stopSession(t, child)}})
	e.goesOn(t, "above a stopped one", e.reads(t, second))
}

// The command that runs already can start another agent after the stop.
func TestAStoppedSessionStartsNoOther(t *testing.T) {
	e := enroll(t)
	session := newID(t, "ses")
	e.goesOn(t, "the start", inProject(t, session, "claude -p hello"))
	e.order(t, time.Now(), fields{"stops": []fields{stopSession(t, session)}})
	started := e.reads(t, newID(t, "ses"))
	e.isStoppedNow(t, "the started one", started)
	e.isStoppedNow(t, "again", e.reads(t, started.Session.ID))
}

func TestAStoppedAgent(t *testing.T) {
	e, now := enroll(t), time.Now()
	e.order(t, now, fields{"stops": []fields{stopAgent(t, "claude_code")}})
	named := func(product, connector string) contracts.Action {
		action := inProject(t, newID(t, "ses"), "cat notes.txt")
		action.Agent.Product, action.Agent.Connector = product, connector
		return action
	}
	e.isStoppedNow(t, "the agent", named("claude_code", "claude_code"))
	e.isStoppedNow(t, "with another name", named("friendly", "claude_code"))
	e.isStoppedNow(t, "at the gateway", named("Claude-Code", "mcp_gateway"))
	e.goesOn(t, "another agent", named("codex", "codex"))
	e.order(t, now.Add(time.Second), fields{"stops": []fields{stopAgent(t, "mcp_gateway")}})
	e.isStoppedNow(t, "everything at the gateway", named("whatever", "mcp_gateway"))
	e.goesOn(t, "the agent itself", named("claude_code", "claude_code"))
}

func TestOrdersThatAreRefused(t *testing.T) {
	e, now := enroll(t), time.Now()
	session := newID(t, "ses")
	e.order(t, now, fields{"stops": []fields{stopSession(t, session)}})
	_, stranger, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	later := now.Add(time.Hour)
	unknown := stopSession(t, session)
	unknown["kind"] = "tool"
	both := stopSession(t, session)
	both["agent"] = "codex"
	many := func(count int, one func() fields) (all []fields) {
		for range count {
			all = append(all, one())
		}
		return all
	}
	wants := func() fields { return fields{"evidence_id": newID(t, "evd"), "event_id": newID(t, "evt")} }
	for name, orders := range map[string][]byte{
		"forged":               e.signed(t, stranger, later, nil),
		"older":                e.signed(t, e.signer, now.Add(-time.Minute), nil),
		"another device":       e.signed(t, e.signer, later, fields{"device_id": newID(t, "dev")}),
		"another company":      e.signed(t, e.signer, later, fields{"tenant_id": newID(t, "ten")}),
		"a wrong time":         e.signed(t, e.signer, later, fields{"issued_at": "tomorrow"}),
		"no list":              e.signed(t, e.signer, later, fields{"stops": nil}),
		"an unknown stop":      e.signed(t, e.signer, later, fields{"stops": []fields{unknown}}),
		"a stop with both":     e.signed(t, e.signer, later, fields{"stops": []fields{both}}),
		"a wrong session":      e.signed(t, e.signer, later, fields{"stops": []fields{stopSession(t, "ses_x")}}),
		"a nameless agent":     e.signed(t, e.signer, later, fields{"stops": []fields{stopAgent(t, "")}}),
		"too many stops":       e.signed(t, e.signer, later, fields{"stops": many(1001, func() fields { return stopAgent(t, "x") })}),
		"too many wishes":      e.signed(t, e.signer, later, fields{"evidence_wanted": many(51, wants)}),
		"hundreds of thousand": e.signed(t, e.signer, later, fields{"evidence_wanted": slices.Repeat([]fields{wants()}, 200_000)}),
		"too many hours":       e.signed(t, e.signer, later, fields{"evidence_hours": 73}),
		"no hours":             e.signed(t, e.signer, later, fields{"evidence_hours": nil}),
		"not an envelope":      []byte(`"hello"`),
	} {
		e.send(t, orders)
		e.isStoppedNow(t, name, e.reads(t, session))
		if e.standing.Load().problem == "" {
			t.Errorf("%s: the status does not say it", name)
		}
	}
	if waiting := e.waiting(t); waiting.Dropped != 0 {
		t.Errorf("events were lost: %+v", waiting)
	}
	if len(e.company.asked) > 0 {
		t.Errorf("refused orders were followed: %v", e.company.asked)
	}
	e.order(t, later, nil)
	e.goesOn(t, "good ones", e.reads(t, session))
	if problem := e.standing.Load().problem; problem != "" {
		t.Errorf("the problem stays: %s", problem)
	}
}

// Without the last orders nobody knows what is stopped. Reading is allowed, the
// rest waits for the server.
func TestOrdersThatAreLost(t *testing.T) {
	now := time.Now()
	for name, change := range map[string]func(e enrolled, file string) error{
		"deleted": func(_ enrolled, file string) error { return os.Remove(file) },
		"damaged": func(_ enrolled, file string) error { return os.WriteFile(file, []byte("{"), 0o600) },
		"an older copy": func(e enrolled, file string) error {
			return os.WriteFile(file, e.signed(t, e.signer, now.Add(-time.Hour), nil), 0o600)
		},
		"another key": func(e enrolled, _ string) error {
			public, _, err := ed25519.GenerateKey(nil)
			if err != nil {
				return err
			}
			server := *e.files.Server
			server.SigningKeys = []string{base64.StdEncoding.EncodeToString(public)}
			return local.SaveServer(e.files.Folder, server)
		},
	} {
		e := enroll(t)
		session := newID(t, "ses")
		e.order(t, now, fields{"stops": []fields{stopSession(t, session)}})
		if err := change(e, filepath.Join(e.files.Folder, "orders.json")); err != nil {
			t.Fatal(err)
		}
		e = e.back(t)
		if verdict := e.decide(t, e.reads(t, session)); verdict.Decision != "allow" || !verdict.Degraded {
			t.Errorf("%s, reading: %+v", name, verdict)
		}
		expect(t, name+", deleting", e.decide(t, inProject(t, session, "rm notes.txt")), "deny", "degraded")
		if e.standing.Load().problem == "" {
			t.Errorf("%s: the status does not say it", name)
		}
		if name == "another key" {
			continue
		}
		e.order(t, now.Add(-time.Minute), nil)
		expect(t, name+", old orders come", e.decide(t, inProject(t, session, "rm notes.txt")), "deny", "degraded")
		e.order(t, now.Add(time.Minute), fields{"stops": []fields{stopSession(t, session)}})
		e.isStoppedNow(t, name+", new orders came", e.reads(t, session))
		e.goesOn(t, name+", another one", e.reads(t, newID(t, "ses")))
	}
}

// New signing keys come with a bundle and count for the next orders at once.
func TestOrdersAfterNewSigningKeys(t *testing.T) {
	e, now := enroll(t), time.Now()
	session := newID(t, "ses")
	e.order(t, now, nil)
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	old := e.signers[0]
	e.signers = []string{old, base64.StdEncoding.EncodeToString(public)}
	e.publish(t, 1, nil)
	e.link.asked = time.Time{}
	e.once(t, "")
	e.send(t, e.signed(t, key, now.Add(time.Second), fields{"stops": []fields{stopSession(t, session)}}))
	e.isStoppedNow(t, "the new key", e.reads(t, session))
	e.back(t).isStoppedNow(t, "after a restart", e.reads(t, session))
}

// The answer to a request for an approval is signed with the newest key too.
func TestAnApprovalAfterNewSigningKeys(t *testing.T) {
	o := withDesk(t)
	newer := *o.files.Server
	public, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	o.files.Server.SigningKeys = []string{base64.StdEncoding.EncodeToString(public)} // from the start
	o.trusted.Store(&newer)
	o.pending(t, "the new key", o.decide(t, o.shell(t, sends)))
}

// After the server was away, a stop must not wait for minutes while an agent works.
func TestThePauseWhileAnAgentWorks(t *testing.T) {
	e := enroll(t)
	if e.worked.Store(0); e.mostPause() != longestPause {
		t.Error("a quiet device asks too often")
	}
	e.reads(t, newID(t, "ses"))
	e.decide(t, e.reads(t, newID(t, "ses")))
	if e.mostPause() != activePause {
		t.Error("an active device waits too long")
	}
}

// Somebody stops the session while the server is asked for an approval, which
// comes back used.
func TestAStopDuringAnApproval(t *testing.T) {
	o := withDesk(t)
	o.pending(t, "first", o.decide(t, o.shell(t, sends)))
	o.desk.say("approved")
	stop := func(at time.Time, stops ...local.Stop) {
		o.useOrders(t.Context(), &local.Orders{IssuedAt: at, Stops: stops}, nil)
	}
	o.desk.now = func(*control.ApprovalAnswer) { stop(time.Now(), local.Stop{SessionID: o.session}) }
	verdict := o.decide(t, o.shell(t, sends))
	expect(t, "during the approval", verdict, "deny", "policy", "pharos.stop")
	if verdict.Approval != nil {
		t.Errorf("got %+v", verdict.Approval)
	}
	if event := o.events(t)[0]; event.Outcome == nil || event.Outcome.Status != "not_run" {
		t.Errorf("got the event %s", text(event))
	}
	o.desk.now = nil
	asked := o.desk.count()
	expect(t, "after it", o.decide(t, o.shell(t, sends)), "deny", "policy", "pharos.stop")
	if o.desk.count() != asked {
		t.Error("the server was asked for an approval of something stopped")
	}
}

func TestStopsWithoutTheEdge(t *testing.T) {
	e := enroll(t)
	session, now := newID(t, "ses"), time.Now()
	below := e.reads(t, newID(t, "ses"))
	below.Session.ParentSessionID = &session
	e.goesOn(t, "a sub-agent", below)
	below.Session.ParentSessionID = nil
	e.order(t, now, fields{"stops": []fields{stopSession(t, session)}})
	e.store.Close()
	offline := func(action contracts.Action) contracts.Verdict {
		t.Helper()
		verdict, err := Offline(local.Files{Folder: e.files.Folder, Port: 1}, e.files.Folder+"/../pharos-edge", action)
		if err != nil {
			t.Fatal(err)
		}
		return verdict
	}
	expect(t, "reading", offline(e.reads(t, session)), "deny", "policy", "pharos.stop")
	expect(t, "a sub-agent", offline(below), "deny", "policy", "pharos.stop")
	expect(t, "a message", offline(message(t, session, "hello")), "deny", "policy", "pharos.stop")
	held := ran(t, e.reads(t, session), "a text")
	held.Agent.Connector = "mcp_gateway"
	expect(t, "a held answer", offline(held), "deny", "policy", "pharos.stop")
	expect(t, "Pharos itself", offline(inProject(t, session, "cat "+filepath.ToSlash(e.files.Folder)+"/token")), "deny", "self_protection")
	expect(t, "another session", offline(e.reads(t, newID(t, "ses"))), "allow", "degraded")
	if err := os.WriteFile(filepath.Join(e.files.Folder, "edge.db"), []byte("damaged, and long enough to be read"), 0o600); err != nil {
		t.Fatal(err)
	}
	expect(t, "nobody knows the parents", offline(e.reads(t, newID(t, "ses"))), "deny", "policy", "pharos.stop")
}

// The agent chooses its name. A strange one must not free all others from their stops.
func TestAStopForAStrangeName(t *testing.T) {
	e, session := enroll(t), newID(t, "ses")
	for number, name := range []string{"My\u00a0Helper", " ", "a\x1b[2J", "\u200b", strings.Repeat("ü", 256)} {
		e.order(t, time.Now().Add(time.Duration(number)*time.Second), fields{"stops": []fields{stopAgent(t, name), stopSession(t, session)}})
		e.isStoppedNow(t, "the other stop", e.reads(t, session))
		strange := e.reads(t, newID(t, "ses"))
		strange.Agent.Product = name
		e.isStoppedNow(t, "this agent", strange)
		e.goesOn(t, "another agent", e.reads(t, newID(t, "ses")))
	}
}

// An agent that a stopped one started just before does not get free when Pharos
// starts again, or while it does not run.
func TestAStartedAgentAfterARestart(t *testing.T) {
	e, session := enroll(t), newID(t, "ses")
	e.decide(t, bash(t, session, "claude -p hello"))
	e.order(t, time.Now(), fields{"stops": []fields{stopSession(t, session)}})
	again := e.back(t)
	again.isStoppedNow(t, "after a restart", again.reads(t, newID(t, "ses")))

	e = enroll(t)
	known := newID(t, "ses")
	e.decide(t, e.reads(t, known))
	e.decide(t, bash(t, session, "claude -p hello"))
	e.order(t, time.Now(), fields{"stops": []fields{stopSession(t, session)}})
	e.store.Close()
	offline := func(id string) contracts.Verdict {
		verdict, err := Offline(local.Files{Folder: e.files.Folder, Port: 1}, e.files.Folder+"/../pharos-edge", e.reads(t, id))
		if err != nil {
			t.Fatal(err)
		}
		return verdict
	}
	expect(t, "the hook alone", offline(newID(t, "ses")), "deny", "policy", "pharos.stop")
	expect(t, "one from before", offline(known), "allow", "degraded")
}

func TestADeviceWithWorkAsksMoreOften(t *testing.T) {
	e := enroll(t)
	count := func() (batches int) {
		e.company.set(func() { batches = len(e.company.batches) })
		return batches
	}
	e.link.asked = time.Now().Add(-14 * time.Second)
	e.once(t, "")
	if count() != 0 {
		t.Error("a quiet device asked already")
	}
	e.worked.Store(time.Now().Add(-29 * time.Minute).Unix())
	e.once(t, "")
	if count() != 1 {
		t.Error("a device with work did not ask")
	}
	e.worked.Store(time.Now().Add(-31 * time.Minute).Unix())
	e.link.asked = time.Now().Add(-14 * time.Second)
	e.once(t, "")
	if count() != 1 {
		t.Error("the work is long over")
	}
}

func (e enrolled) lastEvent(t *testing.T) string {
	t.Helper()
	events, err := e.store.Events(t.Context(), 1)
	if err != nil || len(events) != 1 {
		t.Fatalf("%v, %v", events, err)
	}
	return events[0].EventID
}

func want(evidence, event string) fields { return fields{"evidence_id": evidence, "event_id": event} }

func TestEvidence(t *testing.T) {
	e, now := enroll(t), time.Now()
	session := newID(t, "ses")
	e.goesOn(t, "while it is off", e.reads(t, session))
	off := e.lastEvent(t)
	e.order(t, now, fields{"evidence_hours": 2})
	if len(e.company.asked) > 0 {
		t.Fatal("something was sent without a request")
	}

	word := "Zebra7" + "crossing9"
	action := e.reads(t, session)
	action.Tool.Input = jsontext.Value(`{ "command" : "cat notes.txt",  "pass` + `word": "` + word + `" }`)
	e.decide(t, action)
	input := e.lastEvent(t)
	e.decide(t, ran(t, e.reads(t, session), "line one\nline two"))
	answer := e.lastEvent(t)
	e.decide(t, message(t, session, "hello "+strings.Repeat("ü", 200<<10)))
	message := e.lastEvent(t)
	unseen := ran(t, e.reads(t, session), "x")
	unseen.Result = nil
	e.decide(t, unseen)
	nothing := e.lastEvent(t)

	names := map[string]string{}
	var wanted []fields
	for name, event := range map[string]string{"off": off, "input": input, "answer": answer, "message": message, "nothing": nothing, "stranger": newID(t, "evt")} {
		names[name] = newID(t, "evd")
		wanted = append(wanted, want(names[name], event))
	}
	e.order(t, now.Add(time.Second), fields{"evidence_hours": 2, "evidence_wanted": wanted})
	for _, name := range []string{"off", "nothing", "stranger"} {
		if got := e.company.held[names[name]]; got != `{"held":false}` {
			t.Errorf("%s: got %s", name, got)
		}
	}
	if got := e.company.held[names["input"]]; got != `{"held":true,"kind":"input","text":"{\"command\":\"cat notes.txt\",\"pass`+`word\":\"[SECRET]\"}","cut":false}` {
		t.Errorf("input: got %s", got)
	}
	if got := e.company.held[names["answer"]]; got != `{"held":true,"kind":"answer","text":"line one\nline two","cut":false}` {
		t.Errorf("answer: got %s", got)
	}
	if got := e.company.held[names["message"]]; !strings.HasSuffix(got, `ü","cut":true}`) || len(got) < 255<<10 || len(got) > 257<<10 {
		t.Errorf("message: %d bytes", len(got))
	}
	if len(e.company.asked) != len(wanted) {
		t.Errorf("%d were sent", len(e.company.asked))
	}
	// The same request again gets no second answer.
	e.order(t, now.Add(2*time.Second), fields{"evidence_hours": 2, "evidence_wanted": wanted})
	if len(e.company.asked) != len(wanted) {
		t.Errorf("%d were sent after the second request", len(e.company.asked))
	}
	// A server that is busy gets it later, and the events do not wait for that.
	late := []fields{want(newID(t, "evd"), answer), want(newID(t, "evd"), input)}
	e.company.set(func() { e.company.refused = 503 })
	e.order(t, now.Add(3*time.Second), fields{"evidence_hours": 2, "evidence_wanted": late})
	e.company.set(func() { e.company.refused = 0 })
	e.order(t, now.Add(4*time.Second), fields{"evidence_hours": 2, "evidence_wanted": late})
	for _, one := range late {
		if !strings.Contains(e.company.held[one["evidence_id"].(string)], `"held":true`) {
			t.Error("a second try did not send it")
		}
	}
	if strings.Contains(e.log.String(), word) || strings.Contains(e.log.String(), "line two") {
		t.Error("the log holds content")
	}

	// After the time, and after it was switched off, nothing is left.
	kept := func() int {
		count := 0
		for _, event := range []string{input, answer, message} {
			found, err := e.store.Evidence(t.Context(), event, now)
			if err != nil {
				t.Fatal(err)
			}
			if found != nil {
				count++
			}
		}
		return count
	}
	e.cleanEvidence(t.Context())
	if kept() != 3 {
		t.Errorf("%d are kept", kept())
	}
	e.clock = func() time.Time { return now.Add(2*time.Hour + time.Minute) }
	e.cleanEvidence(t.Context())
	if kept() != 0 {
		t.Errorf("%d are kept after the time", kept())
	}
	e.clock = time.Now
	e.decide(t, ran(t, e.reads(t, session), "x"))
	answer = e.lastEvent(t)
	if kept() != 1 {
		t.Error("nothing new was kept")
	}
	e.order(t, now.Add(5*time.Second), nil)
	if kept() != 0 {
		t.Error("it is kept while evidence is off")
	}
}

// The next person at this computer gets nothing of the one before.
func TestEvidenceOfAnotherPerson(t *testing.T) {
	e, now := enroll(t), time.Now()
	session := newID(t, "ses")
	e.order(t, now, fields{"evidence_hours": 72, "stops": []fields{stopSession(t, newID(t, "ses"))}})
	e.decide(t, e.reads(t, session))
	event := e.lastEvent(t)
	e = e.back(t)
	if found, err := e.store.Evidence(t.Context(), event, now); err != nil || found == nil {
		t.Fatalf("after a restart: %v, %v", found, err)
	}
	server := *e.files.Server
	if err := local.Enroll(e.files.Folder, server, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	e = e.back(t)
	if len(e.standing.Load().orders.Stops) != 1 {
		t.Error("the same person got rid of a stop")
	}
	server.UserID = newID(t, "usr")
	if err := local.Enroll(e.files.Folder, server, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	e = e.back(t)
	if found, err := e.store.Evidence(t.Context(), event, now); err != nil || found != nil {
		t.Errorf("another person: %v, %v", found, err)
	}
	if standing := e.standing.Load(); standing.orders != nil || standing.lost {
		t.Errorf("another person: %+v", standing)
	}
}

// A new device ID does not free anything, with Pharos and without it.
func TestStopsAfterANewDeviceID(t *testing.T) {
	e, session := enroll(t), newID(t, "ses")
	e.order(t, time.Now(), fields{"stops": []fields{stopSession(t, session)}})
	for range 2 {
		server := *e.files.Server
		server.DeviceID, server.FormerDevices = newID(t, "dev"), nil
		if err := local.Enroll(e.files.Folder, server, make([]byte, 32)); err != nil {
			t.Fatal(err)
		}
		e = e.back(t)
		e.isStoppedNow(t, "the session", e.reads(t, session))
		e.goesOn(t, "another session", e.reads(t, newID(t, "ses")))
	}
	if err := os.Remove(filepath.Join(e.files.Folder, "orders.json")); err != nil {
		t.Fatal(err)
	}
	if e = e.back(t); !e.standing.Load().lost {
		t.Error("nobody noticed that the orders are gone")
	}
}

// Content that is too large to be cleaned is not kept.
func TestEvidenceThatCannotBeCleaned(t *testing.T) {
	e := enroll(t)
	e.order(t, time.Now(), fields{"evidence_hours": 1})
	e.decide(t, ran(t, e.reads(t, newID(t, "ses")), strings.Repeat("a ", 20*mebibyte)))
	if found, err := e.store.Evidence(t.Context(), e.lastEvent(t), time.Now()); err != nil || found != nil {
		t.Errorf("got %v, %v", found != nil, err)
	}
}

// Without a server, an event stays for 30 days. With one, until it was sent.
func TestOldEventsOfTheEdge(t *testing.T) {
	alone, enrolled := start(t, nil), enroll(t)
	for name, one := range map[string]setup{"alone": alone, "enrolled": enrolled.setup} {
		one.decide(t, inProject(t, newID(t, "ses"), "cat notes.txt"))
		count := func() int {
			t.Helper()
			events, err := one.store.Events(t.Context(), 100)
			if err != nil {
				t.Fatal(err)
			}
			return len(events)
		}
		before := count()
		one.cleanEvents(t.Context())
		if before == 0 || count() != before {
			t.Errorf("%s: %d of %d events are left at once", name, count(), before)
		}
		one.clock = func() time.Time { return time.Now().Add(30*24*time.Hour + time.Hour) }
		one.cleanEvents(t.Context())
		if left := count(); name == "alone" && left != 0 || name == "enrolled" && left != before {
			t.Errorf("%s: %d of %d events are left after 30 days", name, left, before)
		}
		if strings.Contains(one.log.String(), "old events") {
			t.Errorf("%s: the log has an error", name)
		}
	}
}

func TestAClockThatJumpsIsNotBelieved(t *testing.T) {
	at := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	var clock steady
	running := time.Duration(0)
	minutes := func(count int, want bool) {
		t.Helper()
		for range count {
			at, running = at.Add(time.Minute), running+time.Minute
			if got := clock.look(at, running); got != want {
				t.Fatalf("after %v: got %v", running, got)
			}
		}
	}
	minutes(10, false)
	minutes(5, true)
	at = at.AddDate(10, 0, 0)
	minutes(10, false)
	minutes(1, true)
	at = at.AddDate(-10, 0, 0) // and back
	minutes(10, false)
	minutes(1, true)
	at = time.Time{}.AddDate(3000, 0, 0) // further than a duration can hold
	minutes(10, false)
	minutes(1, true)
}
