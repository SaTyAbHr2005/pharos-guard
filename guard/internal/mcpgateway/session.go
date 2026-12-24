package mcpgateway

import (
	"cmp"
	"context"
	"crypto/rand"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

const (
	// Agents wait 10 seconds or more for a list of tools. What comes later is
	// added, and the agent is told.
	firstListTime = 8 * time.Second
	lookAgainTime = 10 * time.Second
	changeTime    = 5 * time.Second
	endTime       = 500 * time.Millisecond
)

// Options are what a session needs.
type Options struct {
	Folder   string // of Pharos
	DeviceID string
	Config   Config
	// Decide asks the edge, or the risk rule when it does not answer. An error
	// means that nobody checked the action.
	Decide func(context.Context, contracts.Action) (contracts.Verdict, error)
	Log    *slog.Logger
	Errors io.Writer // what local servers write on stderr
}

// Session is one agent with its own connections to all servers.
type Session struct {
	Options
	id      string // of the session, made here
	server  *mcp.Server
	servers map[string]*upstream
	ctx     context.Context
	stop    context.CancelFunc
	again   map[string]func() // looks at a server again, but not too often
	started sync.Once
	agent   contracts.Agent          // set when the session starts
	first   map[string]chan struct{} // closed when a server was asked once

	turn    sync.Mutex
	shown   map[string]map[string]string // server and tool: the hash that the agent sees
	hidden  map[string][]Hidden
	looked  map[string]time.Time // when a server was asked for its tools
	loading map[string]*sync.Mutex
	last    time.Time // of the last call
	running int
}

// NewSession starts to connect to all servers. Close ends them.
func NewSession(options Options) *Session {
	ctx, stop := context.WithCancel(context.Background())
	s := &Session{
		Options: options, id: rand.Text(), servers: map[string]*upstream{}, ctx: ctx, stop: stop, first: map[string]chan struct{}{}, again: map[string]func(){},
		shown: map[string]map[string]string{}, hidden: map[string][]Hidden{}, looked: map[string]time.Time{}, loading: map[string]*sync.Mutex{}, last: time.Now(),
	}
	s.server = mcp.NewServer(&mcp.Implementation{Name: "pharos", Title: "Pharos", Version: "0"}, &mcp.ServerOptions{
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{ListChanged: true}},
		Logger:       slog.New(slog.DiscardHandler), // its texts can hold parts of a message
	})
	s.server.AddReceivingMiddleware(s.around)
	for name, config := range options.Config.Servers {
		s.loading[name], s.first[name] = new(sync.Mutex), make(chan struct{})
		s.again[name] = s.watch(name)
		s.servers[name] = &upstream{ctx: ctx, name: name, config: config, folder: options.Folder, errors: options.Errors, changed: s.again[name]}
	}
	for name := range s.servers {
		go func() { defer close(s.first[name]); s.look(name, 0) }()
	}
	return s
}

// watch looks at a server again after it said that its tools changed. A server
// can say that without an end, so it only counts once in a while.
func (s *Session) watch(name string) (changed func()) {
	again := make(chan struct{}, 1)
	go func() {
		for {
			select {
			case <-again:
				s.look(name, 0)
			case <-s.ctx.Done():
				return
			}
			select {
			case <-time.After(changeTime):
			case <-s.ctx.Done():
				return
			}
		}
	}()
	return func() {
		select {
		case again <- struct{}{}:
		default: // it will be looked at anyway
		}
	}
}

// Run serves one agent until it hangs up.
func (s *Session) Run(ctx context.Context, transport mcp.Transport) error {
	return s.server.Run(ctx, transport)
}

// HungUp ends all work, because the agent is gone and nobody waits for it.
func (s *Session) HungUp() { s.stop() }

// Close ends the session and all its servers.
func (s *Session) Close() {
	s.stop()
	s.started.Do(func() {}) // nobody can start it now
	if s.agent.Connector != "" {
		if action, err := s.action("agent_shutdown", ""); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), endTime)
			defer cancel()
			_, _ = s.Decide(ctx, *action) // there is nothing left to stop
		}
	}
	var all sync.WaitGroup
	for _, server := range s.servers {
		all.Go(server.close)
	}
	for agent := range s.server.Sessions() {
		all.Go(func() { _ = agent.Close() }) // it may still be waiting to hear about new tools
	}
	all.Wait()
}

// look asks a server for its tools, unless that happened a moment ago.
func (s *Session) look(name string, notBefore time.Duration) {
	s.loading[name].Lock()
	defer s.loading[name].Unlock()
	s.turn.Lock()
	recent := notBefore > 0 && time.Since(s.looked[name]) < notBefore
	s.turn.Unlock()
	if recent || s.ctx.Err() != nil {
		return
	}
	session, tools, err := s.servers[name].tools(s.ctx)
	var shown []definition
	var hidden []Hidden
	if err == nil {
		shown, hidden, err = sorted(s.Folder, name, tools, true)
	}
	if s.ctx.Err() != nil {
		return
	}
	if err != nil {
		// What a server says can hold a login, so it is not logged.
		s.Log.Error("a server gave no tools. Look at it with: pharos-edge mcp list", "server", name)
	} else if err := noteHidden(s.Folder, name, hidden); err != nil {
		s.Log.Error("the hidden tools cannot be noted", "server", name, "error", err)
	}
	if len(hidden) > 0 {
		s.Log.Warn("tools are hidden. Look at them with: pharos-edge mcp list", "server", name, "tools", len(hidden))
	}
	s.turn.Lock()
	defer s.turn.Unlock()
	s.looked[name] = time.Now()
	if err != nil {
		if s.shown[name] != nil {
			return // it may only be away for a moment, and the agent sees what was accepted
		}
	}
	now := map[string]string{}
	for _, d := range shown {
		now[d.Name] = d.hash
		if s.shown[name][d.Name] != d.hash {
			registers(s.server, d.tool(name), s.handler(name, d.Name))
		}
	}
	var gone []string
	for tool := range s.shown[name] {
		if _, still := now[tool]; !still {
			gone = append(gone, name+between+tool)
		}
	}
	if len(gone) > 0 {
		s.server.RemoveTools(gone...)
	}
	if err == nil {
		s.shown[name], s.hidden[name] = now, hidden
		s.servers[name].seen(session)
	}
}

// around sees every message of the agent before the SDK answers it.
func (s *Session) around(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
		switch method {
		case "tools/list":
			s.start(ctx, request)
			s.lookAgain(ctx)
		case "tools/call":
			s.start(ctx, request)
			call, is := request.(*mcp.CallToolRequest)
			if !is || call.Params == nil {
				break
			}
			// Only for this server. Another one that hangs is no reason to wait.
			server, _, _ := strings.Cut(call.Params.Name, between)
			if first, known := s.first[server]; known {
				wait(ctx, first)
			}
			if s.isHidden(call.Params.Name) {
				return says(hiddenTool), nil
			}
		}
		return next(ctx, method, request)
	}
}

func wait(ctx context.Context, done <-chan struct{}) {
	select {
	case <-done:
	case <-time.After(firstListTime):
	case <-ctx.Done():
	}
}

// lookAgain asks every server for its tools before the agent gets the list. It
// waits for a new server, and for one that has answered before. Any other one
// may never answer, so it can only add its tools later.
func (s *Session) lookAgain(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		var all sync.WaitGroup
		for name := range s.servers {
			select {
			case <-s.first[name]:
			default:
				all.Go(func() { <-s.first[name] })
				continue
			}
			s.turn.Lock()
			worked := s.shown[name] != nil
			s.turn.Unlock()
			if worked {
				all.Go(func() { s.look(name, lookAgainTime) })
			} else {
				s.again[name]()
			}
		}
		all.Wait()
	}()
	wait(ctx, done)
}

func (s *Session) isShown(server, tool string) bool {
	s.turn.Lock()
	defer s.turn.Unlock()
	return s.shown[server][tool] != ""
}

func (s *Session) isHidden(name string) bool {
	server, tool, found := strings.Cut(name, between)
	s.turn.Lock()
	defer s.turn.Unlock()
	return found && slices.ContainsFunc(s.hidden[server], func(one Hidden) bool { return one.Name == tool })
}

// start records the start of the session at the first use of a tool.
func (s *Session) start(ctx context.Context, request mcp.Request) {
	s.started.Do(func() {
		s.agent = agentOf(request)
		if action, err := s.action("agent_startup", ""); err == nil {
			_, _ = s.Decide(context.WithoutCancel(ctx), *action) // there is nothing to stop yet
		}
	})
}

var (
	plainName    = regexp.MustCompile(`[^A-Za-z0-9 ._-]+`)
	plainVersion = regexp.MustCompile(`\A[0-9][0-9A-Za-z.+-]{0,31}\z`)
)

// agentOf returns what the agent says about itself. It chooses that freely, so
// nothing may depend on it.
func agentOf(request mcp.Request) contracts.Agent {
	agent := contracts.Agent{Vendor: "unknown", Product: "unknown", Connector: ID}
	session, is := request.GetSession().(*mcp.ServerSession)
	if !is || session.InitializeParams() == nil || session.InitializeParams().ClientInfo == nil {
		return agent
	}
	info := session.InitializeParams().ClientInfo
	name := strings.TrimSpace(plainName.ReplaceAllString(info.Name, " "))
	agent.Product = cmp.Or(name[:min(len(name), 64)], "unknown")
	if plainVersion.MatchString(info.Version) {
		agent.Version = &info.Version
	}
	return agent
}

// action makes the parts that every message to the edge has.
func (s *Session) action(checkpoint, call string) (*contracts.Action, error) {
	action, err := hooks.Vendor{Name: "unknown", Connector: ID}.NewAction(checkpoint, s.DeviceID, time.Now(), hooks.Origin{Session: s.id, Tool: call})
	if err == nil {
		action.Agent = s.agent
	}
	return action, err
}
