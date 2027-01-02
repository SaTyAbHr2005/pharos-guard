package cloud

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/cloud/cloudtest"
	vendor "github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/claudeenterprise"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/control"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/envelope"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

const private = "Quarterly-Lemon" // in names and texts that no log may show

// secret looks like a key and is none.
var secret = "AKIA" + strings.Repeat("Q7", 8)

var (
	publicKey, signingKey, _ = ed25519.GenerateKey(nil)
	fingerprintKey           = bytes.Repeat([]byte{7}, 32)
)

func settings() contracts.Settings {
	return contracts.Settings{
		TrustedDomains: []string{"example.com", "*.example.com"},
		PathLabels: []contracts.PathLabel{
			{Pattern: "**/hr/**", Label: "confidential"}, {Pattern: "site:wiki.example.com", Label: "confidential"}, {Pattern: "table:hr.pay", Label: "personal_data"},
		},
		MCPTools: []contracts.MCPTool{
			{Server: "mcp.crm.example.com", Tool: "find", Effects: []string{"read"}, Labels: []string{"personal_data"}},
			{Server: "claude:unknown", Tool: "find", Effects: []string{"read"}, Labels: []string{"personal_data"}},
			{Server: "mcp.crm.example.com", Tool: "list", Effects: []string{"read"}, Labels: []string{}},
			{Server: "mcp.crm.example.com", Tool: "drop", Effects: []string{"delete"}, Labels: []string{}},
			{Server: "mcp.crm.example.com", Tool: "mail", Effects: []string{"send_external"}, Labels: []string{}},
			{Server: "mcp.crm.example.com", Tool: "page", Effects: []string{"fetch_external"}, Labels: []string{}},
		},
		DetectorTimeoutMS: 250, ApprovalRequestHours: 24, ApprovalUseHours: 8,
		SensitivityLabels: []contracts.SensitivityLabel{{LabelID: "22222222-2222-2222-2222-222222222222", Label: "confidential"}},
		UnreadFiles:       new("personal_data"),
	}
}

func seal(t testing.TB, tenant string, version int64, key ed25519.PrivateKey, policies []contracts.Policy, settings contracts.Settings) storedBundle {
	t.Helper()
	payload, err := contracts.Encode(contracts.Bundle{
		SchemaVersion: contracts.Version, TenantID: tenant, BundleVersion: version, CreatedAt: "2026-12-28T10:00:00.000Z",
		SigningKeys: []string{base64.StdEncoding.EncodeToString(publicKey)}, Policies: policies, Settings: settings,
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := envelope.Seal(envelope.Bundle, "", payload, key)
	if err != nil {
		t.Fatal(err)
	}
	return storedBundle{version, string(data)}
}

func builtIn(t testing.TB) []contracts.Policy {
	t.Helper()
	policies, err := decision.BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	return policies
}

// pretendStore keeps everything in memory, with one lock for all.
type pretendStore struct {
	lock     sync.Mutex
	away     error // instead of every answer
	broken   error // only when something is stored
	requests map[string]bool
	sessions map[string]*state
	people   map[string]person
	numbers  map[string]int64
	events   []contracts.Event
	bundles  []storedBundle
	stops    []stop
	tallies  []tally
	between  func(*state) // changes a session just before it is locked
}

func newStore() *pretendStore {
	return &pretendStore{requests: map[string]bool{}, sessions: map[string]*state{}, people: map[string]person{}, numbers: map[string]int64{}}
}

func (s *pretendStore) state(session string) state {
	if s.sessions[session] == nil {
		s.sessions[session] = &state{}
	}
	found := *s.sessions[session]
	found.stops = s.stops
	return found
}

func (s *pretendStore) Look(_ context.Context, key key, who person) (person, state, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	if s.away != nil {
		return person{}, state{}, s.away
	}
	if s.requests[key.tenant+key.request] {
		return person{}, state{}, ErrRepeated
	}
	if who.UserID == "" {
		name := key.tenant + "/" + key.vendorUser
		if _, known := s.people[name]; !known {
			user, _ := ids.New("usr")
			device, _ := ids.New("dev")
			s.people[name] = person{user, device, list(key.groups)}
		}
		who = s.people[name]
	}
	return who, s.state(key.session), nil
}

func (s *pretendStore) Settle(_ context.Context, key key, decide func(state) (change, error)) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	if s.away != nil {
		return s.away
	}
	if s.requests[key.tenant+key.request] {
		return ErrRepeated
	}
	if s.people[key.tenant+"/"+key.vendorUser].DeviceID != key.who.DeviceID {
		return errGone
	}
	found := s.state(key.session)
	if s.between != nil {
		s.between(&found)
	}
	next, err := decide(found)
	if err != nil {
		return err
	}
	if s.broken != nil {
		return s.broken
	}
	s.requests[key.tenant+key.request] = true
	found.labels, found.recent, found.passed = next.labels, next.recent, next.passed
	found.calls = next.calls
	s.sessions[key.session] = &found
	for _, data := range next.events {
		event, err := contracts.Decode[contracts.Event](data)
		if err != nil {
			return err
		}
		s.numbers[event.Actor.DeviceID]++
		event.DeviceSequence = s.numbers[event.Actor.DeviceID]
		s.events = append(s.events, event)
	}
	return nil
}

func (s *pretendStore) Remember(_ context.Context, tenant, request string) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	if s.requests[tenant+request] {
		return ErrRepeated
	}
	s.requests[tenant+request] = true
	return s.away
}

func (s *pretendStore) SuspectOrders(_ context.Context, _, session string) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	found := s.state(session)
	found.orders = true
	s.sessions[session] = &found
	return s.away
}

func (s *pretendStore) Bundles(_ context.Context, _ string, above int64) ([]storedBundle, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	var found []storedBundle
	for _, one := range slices.Backward(s.bundles) {
		if one.version > above {
			found = append(found, one)
		}
	}
	return found, s.away
}

func (s *pretendStore) Stops(context.Context, string) ([]stop, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	return s.stops, s.away
}

func (s *pretendStore) AddTally(_ context.Context, _, _ string, one tally, _ func(string, string) bool) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	if s.away == nil {
		s.tallies = append(s.tallies, one)
	}
	return s.away
}

// pretendServer finds what a text says that it holds.
type pretendServer struct {
	lock    sync.Mutex
	away    bool
	partly  int   // so many answers that are not complete
	refuses error // each request for an approval
	asked   [][]contracts.DetectPart
	effects []contracts.Effect
	orders  chan bool // the answers about orders, one for each question
	status  func(control.ApprovalRequest) string
	seeking [][]control.ApprovalRequest
	waits   time.Duration
}

func (s *pretendServer) Look(ctx context.Context, _, device string, _ time.Duration, parts []contracts.DetectPart) (contracts.DetectAnswer, error) {
	if s.waits > 0 {
		select {
		case <-time.After(s.waits):
		case <-ctx.Done():
			return contracts.DetectAnswer{}, ctx.Err()
		}
	}
	s.lock.Lock()
	defer s.lock.Unlock()
	s.asked = append(s.asked, parts)
	if s.away || device == "" {
		return contracts.DetectAnswer{}, errors.New("no answer")
	}
	if s.partly > 0 {
		s.partly--
		return contracts.DetectAnswer{}, nil
	}
	answer := contracts.DetectAnswer{Complete: true, Effects: s.effects}
	for _, part := range parts {
		for _, word := range []string{"personal_data", "confidential_data", "package_risk"} {
			if at := strings.Index(part.Text, word); at >= 0 {
				answer.Findings = append(answer.Findings, contracts.Finding{
					FindingID: newID("fnd"), Detector: "pretend", DetectorVersion: "1", Category: word, Severity: "high", Confidence: 0.9,
					Location: &contracts.Location{Field: part.Field, Start: int64(at), Length: int64(len(word))}, Note: "Found by a test",
				})
			}
		}
	}
	return answer, nil
}

func (s *pretendServer) Orders(context.Context, string, string, []contracts.DetectPart) (contracts.DetectAnswer, error) {
	if s.orders == nil {
		return contracts.DetectAnswer{}, errors.New("no model")
	}
	answer := contracts.DetectAnswer{Complete: true}
	if <-s.orders {
		answer.Findings = []contracts.Finding{{FindingID: newID("fnd"), Detector: "orders", DetectorVersion: "1", Category: ordersCategory, Severity: "medium", Confidence: 0.86, Note: "x"}}
	}
	return answer, nil
}

func (s *pretendServer) Approve(_ context.Context, _, _ string, requests []control.ApprovalRequest) ([]control.ApprovalAnswer, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.seeking = append(s.seeking, requests)
	if s.refuses != nil {
		return nil, s.refuses
	}
	if s.away || s.status == nil {
		return nil, errors.New("no answer")
	}
	var answers []control.ApprovalAnswer
	for _, one := range requests {
		answers = append(answers, control.ApprovalAnswer{
			ApprovalID: one.Approval.ApprovalID, Status: s.status(one), Approvers: one.Approval.Approvers,
			URL: "https://pharos.example.com/approvals/" + one.Approval.ApprovalID, ExpiresAt: one.Approval.ExpiresAt,
		})
	}
	return answers, nil
}

func newID(prefix string) string {
	id, err := ids.New(prefix)
	if err != nil {
		panic(err)
	}
	return id
}

// setup is a core with pretend parts and one company.
type setup struct {
	*Core
	store  *pretendStore
	server *pretendServer
	tenant string
	log    *lockedBuffer
	time   *time.Time
	last   *int
}

type lockedBuffer struct {
	lock sync.Mutex
	bytes.Buffer
}

func (b *lockedBuffer) Write(data []byte) (int, error) {
	b.lock.Lock()
	defer b.lock.Unlock()
	return b.Buffer.Write(data)
}

func (b *lockedBuffer) text() string {
	b.lock.Lock()
	defer b.lock.Unlock()
	return b.String()
}

var connector = Connector{
	ID: vendor.ID, Vendor: "anthropic", HowToGoOn: func(string) string { return "Edit the message, or start a new conversation." },
	Pace: Calm,
}

func start(t testing.TB, policies ...contracts.Policy) setup {
	t.Helper()
	store, server, tenant, log, last := newStore(), &pretendServer{}, newID("ten"), &lockedBuffer{}, 0
	store.bundles = []storedBundle{seal(t, tenant, 1, signingKey, append(builtIn(t), policies...), settings())}
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	s := setup{newCore(connector, store, server, keyTexts([]ed25519.PublicKey{publicKey}), fingerprintKey, slog.New(slog.NewTextHandler(log, nil))), store, server, tenant, log, &at, &last}
	s.clock = func() time.Time { return at }
	t.Cleanup(func() {
		if text := log.text(); strings.Contains(text, private) || strings.Contains(text, secret) {
			t.Errorf("the log holds something private: %s", text)
		}
	})
	return s
}

// frame makes a request of the person ann in one session.
func (s setup) frame(kind string, parts ...vendor.Part) vendor.Frame {
	*s.last++
	return vendor.Frame{
		Kind: kind, RequestID: "req-" + strconv.Itoa(*s.last), Product: "claude_ai", SessionID: "chat-1", Parts: parts,
		Person: vendor.Person{ID: "ann", Email: "ann@example.com", Groups: []string{"finance"}, GroupsKnown: true},
	}
}

func (s setup) send(t testing.TB, kind string, parts ...vendor.Part) Answer {
	t.Helper()
	answer, err := s.Decide(t.Context(), s.tenant, s.frame(kind, parts...))
	if err != nil {
		t.Fatal(err)
	}
	if answer.After != nil {
		answer.After()
	}
	return answer
}

// session returns what is kept about the session of ann.
func (s setup) session(t testing.TB) state {
	t.Helper()
	id, err := s.sessionID(s.tenant, vendor.Frame{SessionID: "chat-1", Person: vendor.Person{ID: "ann"}})
	if err != nil {
		t.Fatal(err)
	}
	s.store.lock.Lock()
	defer s.store.lock.Unlock()
	return s.store.state(id)
}

// news returns the events since the last call.
func (s setup) news() []contracts.Event {
	s.store.lock.Lock()
	defer s.store.lock.Unlock()
	found := s.store.events
	s.store.events = nil
	return found
}

func part(role, kind, text string, tool *contracts.Tool) vendor.Part {
	one := vendor.Part{Role: role, Kind: kind, Text: text, Tool: tool}
	data, err := json.Marshal([]any{role, kind, text, tool}, json.Deterministic(true))
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(data)
	one.Hash = [16]byte(sum[:16])
	return one
}

func says(text string) vendor.Part   { return part("user", "text", text, nil) }
func writes(text string) vendor.Part { return part("assistant", "text", text, nil) }

func crm(id, name, input string) *contracts.Tool {
	server := "mcp.crm.example.com"
	return &contracts.Tool{Kind: "mcp_tool", Name: name, MCPServer: &server, VendorCallID: &id, Input: jsontext.Value(input)}
}

func shellTool(id, command string) *contracts.Tool {
	input, _ := json.Marshal(map[string]string{"command": command})
	return &contracts.Tool{Kind: "shell", Name: "Bash", VendorCallID: &id, Input: input}
}

func uses(tool *contracts.Tool) vendor.Part { return part("assistant", "tool_use", "", tool) }

func gets(tool *contracts.Tool, text string) vendor.Part {
	one := part("user", "tool_result", text, tool)
	one.IsError = new(false)
	return one
}

// realDatabase returns a store on PostgreSQL with the policies of one company, or skips the test.
func realDatabase(t testing.TB) (*pgx.Conn, *Database, string, string) {
	t.Helper()
	owner, address := cloudtest.Open(t)
	database, err := Open(address, vendor.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	tenant := newID("ten")
	bundle := seal(t, tenant, 1, signingKey, builtIn(t), settings())
	if _, err := owner.Exec(t.Context(), `INSERT INTO bundles VALUES ($1, $2, $3)`, tenant, bundle.version, bundle.envelope); err != nil {
		t.Fatal(err)
	}
	return owner, database, tenant, address
}
