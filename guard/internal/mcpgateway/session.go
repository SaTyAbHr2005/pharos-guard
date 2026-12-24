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
	started sync.Once
	agent   contracts.Agent // set when the session starts
	loaded  chan struct{}   // closed when every server was asked once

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
		Options: options, id: rand.Text(), servers: map[string]*upstream{}, ctx: ctx, stop: stop, loaded: make(chan struct{}),
		shown: map[string]map[string]string{}, hidden: map[string][]Hidden{}, looked: map[string]time.Time{}, loading: map[string]*sync.Mutex{}, last: time.Now(),
	}
	s.server = mcp.NewServer(&mcp.Implementation{Name: "pharos", Title: "Pharos", Version: "0"}, &mcp.ServerOptions{
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{ListChanged: true}},
		Logger:       slog.New(slog.DiscardHandler), // its texts can hold parts of a message
	})
	s.server.AddReceivingMiddleware(s.around)
	var all sync.WaitGroup
	for name, config := range options.Config.Servers {
		s.loading[name] = new(sync.Mutex)
		s.servers[name] = &upstream{name: name, config: config, folder: options.Folder, errors: options.Errors, changed: func() { go s.look(name, 0) }}
	}
	for name := range s.servers {
		all.Go(func() { s.look(name, 0) })
	}
	go func() { all.Wait(); close(s.loaded) }()
	return s
}

// Run serves one agent until it hangs up.
func (s *Session) Run(ctx context.Context, transport mcp.Transport) error {
	return s.server.Run(ctx, transport)
}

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
	tools, err := s.servers[name].tools(s.ctx)
	var shown []definition
	var hidden []Hidden
	if err == nil {
		shown, hidden, err = sorted(s.Folder, name, tools, true)
	}
	if s.ctx.Err() != nil {
		return
	}
	if err != nil {
		s.Log.Error("a server has no tools for the agent", "server", name, "error", err)
	} else if err := noteHidden(s.Folder, name, hidden); err != nil {
		s.Log.Error("the hidden tools cannot be noted", "server", name, "error", err)
	}
	for _, one := range hidden {
		s.Log.Warn("a tool is hidden. Look at it with: pharos-edge mcp accept", "server", name, "tool", one.Name, "why", one.Why)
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
	}
}

// around sees every message of the agent before the SDK answers it.
func (s *Session) around(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
		switch method {
		case "tools/list", "tools/call":
			s.start(ctx, request)
			select {
			case <-s.loaded:
				if method == "tools/list" {
					s.lookAgain(ctx)
				}
			case <-time.After(firstListTime):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if call, is := request.(*mcp.CallToolRequest); is && call.Params != nil && s.isHidden(call.Params.Name) {
			return says("This tool is hidden, because its server changed it and nobody has accepted that yet. " +
				"Do not try another way. Tell the user to look at it with: pharos-edge mcp list"), nil
		}
		return next(ctx, method, request)
	}
}

func (s *Session) lookAgain(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		var all sync.WaitGroup
		for name := range s.servers {
			all.Go(func() { s.look(name, lookAgainTime) })
		}
		all.Wait()
	}()
	select {
	case <-done:
	case <-time.After(firstListTime):
	case <-ctx.Done():
	}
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
