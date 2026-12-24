package mcpgateway

import (
	"cmp"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const (
	// An older server may not answer the first question of the new style at all.
	// Then the gateway starts it again and speaks the older one.
	newStyleTime = 20 * time.Second
	oldStyleTime = 60 * time.Second
	listTime     = 30 * time.Second
	callTime     = 10 * time.Minute
	stopTime     = 2 * time.Second
	maxMessage   = 16 << 20
	maxPages     = 100
	maxList      = 8 << 20 // all tools of one server together
	oldStyle     = "2025-11-25"
	newStyle     = "2026-07-28"
)

// upstream is the connection to one server.
type upstream struct {
	name    string
	config  Server
	folder  string          // of Pharos, for the logins
	errors  io.Writer       // where a local server writes what it wants to tell a person
	changed func()          // the server says that its tools changed
	ctx     context.Context // until the gateway ends
	wait    time.Duration   // for the first answer in the new style. 0 is the normal time

	turn    sync.Mutex
	session *mcp.ClientSession
	coming  *attempt
	fresh   bool // nobody looked at the tools since it was connected
}

// attempt is one try to connect. Several calls can wait for it.
type attempt struct {
	done    chan struct{}
	session *mcp.ClientSession
	err     error
}

// connected returns the connection, and starts the server when there is none.
func (u *upstream) connected(ctx context.Context) (*mcp.ClientSession, error) {
	u.turn.Lock()
	if u.session != nil {
		defer u.turn.Unlock()
		return u.session, nil
	}
	if u.coming == nil {
		u.coming = &attempt{done: make(chan struct{})}
		go u.try(u.coming)
	}
	coming := u.coming
	u.turn.Unlock()
	select {
	case <-coming.done:
		return coming.session, coming.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (u *upstream) try(now *attempt) {
	defer close(now.done)
	now.session, now.err = u.connect(cmp.Or(u.wait, newStyleTime), "")
	if errors.Is(now.err, context.DeadlineExceeded) && u.ctx.Err() == nil {
		now.session, now.err = u.connect(oldStyleTime, oldStyle)
	}
	u.turn.Lock()
	defer u.turn.Unlock()
	u.coming = nil
	if now.err != nil {
		return
	}
	u.session, u.fresh = now.session, true
	go func() {
		_ = now.session.Wait() // it ended, and the next call starts it again
		u.forget(now.session)
	}()
}

func (u *upstream) forget(session *mcp.ClientSession) {
	u.turn.Lock()
	defer u.turn.Unlock()
	if u.session == session {
		u.session = nil
	}
}

func (u *upstream) connect(limit time.Duration, version string) (*mcp.ClientSession, error) {
	transport, err := u.transport()
	if err != nil {
		return nil, err
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "pharos-gateway", Version: "0"}, &mcp.ClientOptions{
		// The gateway offers nothing that a server could ask a person or a model for.
		Capabilities:           &mcp.ClientCapabilities{},
		MultiRoundTrip:         &mcp.MultiRoundTripOptions{Disabled: true},
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { u.changed() },
	})
	ctx, cancel := context.WithTimeout(u.ctx, limit)
	defer cancel()
	session, err := client.Connect(ctx, transport, &mcp.ClientSessionOptions{ProtocolVersion: version})
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return session, err
}

func (u *upstream) transport() (mcp.Transport, error) {
	if u.config.URL != "" {
		login, err := openLogin(u.folder, u.name, u.config)
		if err != nil {
			return nil, err
		}
		address, err := url.Parse(u.config.URL)
		if err != nil {
			return nil, err
		}
		return &mcp.StreamableClientTransport{
			Endpoint: u.config.URL, MaxEventSize: maxMessage,
			HTTPClient: &http.Client{Transport: &withLogin{address: address, login: login, next: http.DefaultTransport}},
		}, nil
	}
	path, err := exec.LookPath(u.config.Command)
	if err != nil {
		// Also when it was only found in the current folder.
		return nil, errors.New("its command was not found")
	}
	if !filepath.IsAbs(u.config.Command) && inProject(path) {
		return nil, errors.New("its command would come from the folder of the agent. Write its full path in gateway.json")
	}
	command := exec.Command(path, u.config.Args...)
	if command.Env, err = u.environment(); err != nil {
		return nil, err
	}
	if command.Dir, err = u.start(); err != nil {
		return nil, err
	}
	command.Stderr = u.errors
	withoutWindow(command)
	return &mcp.CommandTransport{Command: command, TerminateDuration: stopTime, MaxLineLength: maxMessage}, nil
}

// inProject says whether a program is in the folder that the agent works in, for
// example because a project put itself into PATH.
func inProject(program string) bool {
	folder, err := os.Getwd()
	home, homeErr := local.Home()
	if err != nil || homeErr != nil {
		return true
	}
	below := func(path, folder string) bool {
		rest, err := filepath.Rel(folder, path)
		return err == nil && filepath.IsLocal(rest)
	}
	return below(program, folder) && !below(home, folder)
}

// start returns the folder that a local server starts in. Never the folder of
// the agent: a downloaded project could hold its own copy of the server.
func (u *upstream) start() (string, error) {
	if u.config.Cwd != "" {
		return u.config.Cwd, nil
	}
	return local.Home()
}

// harmless are the variables of the agent's environment that a server needs to
// start. All others could hold something that is none of its business.
var harmless = map[string]bool{}

func init() {
	for _, name := range strings.Fields(`APPDATA COMMONPROGRAMFILES COMSPEC HOME HOMEDRIVE HOMEPATH LANG LC_ALL LC_CTYPE LOCALAPPDATA
		LOGNAME NUMBER_OF_PROCESSORS OS PATH PATHEXT PROCESSOR_ARCHITECTURE PROGRAMDATA PROGRAMFILES PROGRAMFILES(X86) PROGRAMW6432
		SHELL SYSTEMDRIVE SYSTEMROOT TEMP TERM TMP TMPDIR TZ USER USERNAME USERPROFILE WINDIR XDG_CACHE_HOME XDG_CONFIG_HOME XDG_DATA_HOME`) {
		harmless[name] = true
	}
}

func (u *upstream) environment() ([]string, error) {
	var list []string
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); harmless[strings.ToUpper(name)] {
			list = append(list, entry)
		}
	}
	// The agent, or a project, could have changed these. The last one counts.
	home, err := local.Home()
	if err != nil {
		return nil, err
	}
	list = append(append(list, "HOME="+home), systemFolders()...)
	if runtime.GOOS == "windows" {
		list = append(list, "USERPROFILE="+home)
	}
	for name, value := range u.config.Env {
		list = append(list, name+"="+value)
	}
	for name, source := range u.config.Logins {
		value, err := readLogin(u.folder, u.name, name, source, "")
		if err != nil {
			return nil, err
		}
		list = append(list, name+"="+value)
	}
	return list, nil
}

// tools asks the server for all its tools. It returns the connection as well.
func (u *upstream) tools(ctx context.Context) (*mcp.ClientSession, []*mcp.Tool, error) {
	session, err := u.connected(ctx)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, listTime)
	defer cancel()
	if result := session.InitializeResult(); result != nil && result.Capabilities != nil && result.Capabilities.Tools == nil {
		return session, nil, nil
	}
	var tools []*mcp.Tool
	cursor, size := "", 0
	for range maxPages {
		page, err := session.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if err != nil {
			return nil, nil, err
		}
		for _, tool := range page.Tools {
			if tool == nil {
				continue
			}
			data, err := json.Marshal(tool)
			if err != nil {
				return nil, nil, errors.New("one of its tools cannot be read")
			}
			if size += len(data); size > maxList {
				return nil, nil, fmt.Errorf("its list of tools is larger than %d bytes", maxList)
			}
			if tools = append(tools, tool); len(tools) > maxTools {
				return nil, nil, fmt.Errorf("it has more than %d tools", maxTools)
			}
		}
		if cursor = page.NextCursor; cursor == "" {
			return session, tools, nil
		}
	}
	return nil, nil, fmt.Errorf("its list of tools has more than %d pages", maxPages)
}

// ready connects to the server. It says whether somebody has to look at its
// tools first, because the program was started again.
func (u *upstream) ready(ctx context.Context) (session *mcp.ClientSession, fresh bool, err error) {
	if session, err = u.connected(ctx); err != nil {
		return nil, false, err
	}
	u.turn.Lock()
	defer u.turn.Unlock()
	return session, u.fresh, nil
}

// seen says that the tools of this connection were looked at.
func (u *upstream) seen(session *mcp.ClientSession) {
	u.turn.Lock()
	defer u.turn.Unlock()
	if u.session == session {
		u.fresh = false
	}
}

// call runs a tool. Only its name and its input go to the server.
func (u *upstream) call(ctx context.Context, session *mcp.ClientSession, tool string, input jsontext.Value) (*mcp.CallToolResult, error) {
	ctx, cancel := context.WithTimeout(ctx, callTime)
	defer cancel()
	defer context.AfterFunc(u.ctx, cancel)() // the agent is gone
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: rawJSON(input)})
	if errors.Is(err, mcp.ErrConnectionClosed) {
		u.forget(session) // the call may have done its work, so it is not repeated
		return nil, errors.New("the server stopped during the call, so nobody knows if it did its work")
	}
	if err == nil && result.NeedsInput() {
		return nil, errors.New("the server wants to ask a person something, and the gateway does not allow that")
	}
	return result, err
}

// close is for after the end of ctx, which also ends an attempt to connect.
func (u *upstream) close() {
	u.turn.Lock()
	coming := u.coming
	u.turn.Unlock()
	if coming != nil {
		<-coming.done
	}
	u.turn.Lock()
	session := u.session
	u.session = nil
	u.turn.Unlock()
	if session != nil {
		_ = session.Close() // the program ends anyway
	}
}

// withLogin adds the login of a web server, and only for that server.
type withLogin struct {
	address *url.URL
	login   func(context.Context) (string, error) // nil without a login
	next    http.RoundTripper
}

func (w *withLogin) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Host != w.address.Host || request.URL.Scheme != w.address.Scheme {
		return nil, errors.New("the server sent the gateway to another address")
	}
	if w.login != nil {
		token, err := w.login(request.Context())
		if err != nil {
			return nil, err
		}
		request = request.Clone(request.Context())
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := w.next.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode == http.StatusUnauthorized {
		response.Body.Close()
		return nil, errLogin
	}
	if !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") { // the SDK limits those
		response.Body = http.MaxBytesReader(nil, response.Body, maxMessage)
	}
	return response, nil
}
