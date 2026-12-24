package mcpgateway

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	oldStyleTime = 60 * time.Second
	listTime     = 30 * time.Second
	callTime     = 10 * time.Minute
	stopTime     = 2 * time.Second
	maxMessage   = 16 << 20
	oldStyle     = "2025-11-25"
	newStyle     = "2026-07-28"
)

// An older server may not answer the first question of the new style at all.
// Then the gateway starts it again and speaks the older one.
var newStyleTime = 20 * time.Second // shorter in tests

// upstream is the connection to one server.
type upstream struct {
	name    string
	config  Server
	folder  string    // of Pharos, for the logins
	errors  io.Writer // where a local server writes what it wants to tell a person
	changed func()    // the server says that its tools changed

	turn    sync.Mutex
	session *mcp.ClientSession
	ended   bool
}

func (u *upstream) connected(ctx context.Context) (*mcp.ClientSession, error) {
	u.turn.Lock()
	defer u.turn.Unlock()
	if u.ended {
		return nil, errors.New("the gateway is stopping")
	}
	if u.session != nil {
		return u.session, nil
	}
	session, err := u.connect(ctx, newStyleTime, "")
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		session, err = u.connect(ctx, oldStyleTime, oldStyle)
	}
	if err != nil {
		return nil, err
	}
	u.session = session
	go func() {
		_ = session.Wait() // it ended, and the next call starts it again
		u.forget(session)
	}()
	return session, nil
}

func (u *upstream) forget(session *mcp.ClientSession) {
	u.turn.Lock()
	defer u.turn.Unlock()
	if u.session == session {
		u.session = nil
	}
}

func (u *upstream) connect(ctx context.Context, limit time.Duration, version string) (*mcp.ClientSession, error) {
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
	ctx, cancel := context.WithTimeout(ctx, limit)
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
	command := exec.Command(path, u.config.Args...)
	if command.Env, err = u.environment(); err != nil {
		return nil, err
	}
	if command.Dir = u.config.Cwd; command.Dir == "" {
		if command.Dir, err = os.UserHomeDir(); err != nil {
			return nil, err
		}
	}
	command.Stderr = u.errors
	withoutWindow(command)
	return &mcp.CommandTransport{Command: command, TerminateDuration: stopTime, MaxLineLength: maxMessage}, nil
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

// tools asks the server for all its tools.
func (u *upstream) tools(ctx context.Context) ([]*mcp.Tool, error) {
	session, err := u.connected(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, listTime)
	defer cancel()
	if result := session.InitializeResult(); result != nil && result.Capabilities != nil && result.Capabilities.Tools == nil {
		return nil, nil
	}
	var tools []*mcp.Tool
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		if tool == nil {
			continue
		}
		if tools = append(tools, tool); len(tools) > maxTools {
			return nil, fmt.Errorf("it has more than %d tools", maxTools)
		}
	}
	return tools, nil
}

// call runs a tool. Only its name and its input go to the server.
func (u *upstream) call(ctx context.Context, tool string, input jsontext.Value) (*mcp.CallToolResult, error) {
	session, err := u.connected(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, callTime)
	defer cancel()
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

func (u *upstream) close() {
	u.turn.Lock()
	session := u.session
	u.session, u.ended = nil, true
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
		response.Body = &limited{response.Body, maxMessage}
	}
	return response, nil
}

// limited fails when an answer is too long. A cut one could be misread.
type limited struct {
	io.ReadCloser
	left int64
}

func (l *limited) Read(into []byte) (int, error) {
	n, err := l.ReadCloser.Read(into)
	if l.left -= int64(n); l.left < 0 {
		return 0, errors.New("the answer is too long")
	}
	return n, err
}
