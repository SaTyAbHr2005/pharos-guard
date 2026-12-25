package main

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/edge"
)

// hasConsole makes this file say if a process has a console. Only Windows knows that.
const hasConsole = "PHAROS_TEST_HAS_CONSOLE"

// pretendLogin stands in for the system in every test. It writes down what it
// is asked for in the pretend home folder, and it starts nothing.
type pretendLogin struct{ fails string }

func (pretendLogin) path(name string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		panic(err)
	}
	return filepath.Join(home, name)
}

func (p pretendLogin) entry() (string, error) {
	data, err := os.ReadFile(p.path("run-entry"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return string(data), err
}

func (p pretendLogin) setEntry(command string) error {
	if command == "" {
		return os.Remove(p.path("run-entry"))
	}
	return os.WriteFile(p.path("run-entry"), []byte(command), 0o600)
}

func (p pretendLogin) command(_ context.Context, name string, args ...string) error {
	log, err := os.OpenFile(p.path("commands"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	line := strings.Join(append([]string{name}, args...), " ")
	_, err = io.WriteString(log, line+"\n")
	if p.fails != "" && strings.Contains(line, p.fails) {
		err = errors.New("no")
	}
	return errors.Join(err, log.Close())
}

func (p pretendLogin) start(program string, args ...string) error {
	return p.command(context.Background(), program, args...)
}

// commands returns what the system was asked to do since the last time.
func (p pretendLogin) commands(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(p.path("commands"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	os.Remove(p.path("commands"))
	return strings.FieldsFunc(string(data), func(r rune) bool { return r == '\n' })
}

func pretendHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func TestAutostartOnEverySystem(t *testing.T) {
	for _, test := range []struct {
		system, program string
		has             []string // parts of what the system gets
		on, off, now    []string // the tools of the system that are used
	}{
		{"windows", `C:\Program Files\Pharos\pharos-edge.exe`, []string{`"C:\Program Files\Pharos\pharos-edge.exe" run --background`}, nil, nil,
			[]string{`C:\Program Files\Pharos\pharos-edge.exe run --background`}},
		{"linux", `/opt/a 100% \ b/pharos-edge`, []string{`ExecStart="/opt/a 100%% \\ b/pharos-edge" run --background` + "\n", "WantedBy=default.target\n", "Restart=on-failure\n"},
			[]string{"systemctl --user enable pharos-edge.service"}, []string{"systemctl --user disable pharos-edge.service"},
			[]string{"systemctl --user restart pharos-edge.service"}},
		{"darwin", "/Applications/A & <B>/pharos-edge", []string{"<string>/Applications/A &amp; &lt;B&gt;/pharos-edge</string>", "<string>--background</string>"}, nil, nil,
			[]string{"launchctl bootout gui/", "launchctl bootstrap gui/"}},
	} {
		t.Run(test.system, func(t *testing.T) {
			login := pretendLogin{}
			a := autostart{test.system, pretendHome(t), test.program, login}
			state := func(wantOn, wantOther bool) {
				t.Helper()
				if on, other, err := a.enabled(t.Context()); on != wantOn || other != wantOther || err != nil {
					t.Errorf("enabled says %v, %v, %v", on, other, err)
				}
				login.commands(t)
			}
			state(false, false)
			if changed, err := a.remove(t.Context()); changed || err != nil {
				t.Errorf("removing nothing: %v, %v", changed, err)
			}
			if changed, err := a.add(t.Context()); !changed || err != nil {
				t.Fatalf("adding: %v, %v", changed, err)
			}
			if got := login.commands(t); !slices.Equal(got, test.on) {
				t.Errorf("on used %q", got)
			}
			found, err := a.found()
			if err != nil {
				t.Fatal(err)
			}
			for _, part := range test.has {
				if !strings.Contains(found, part) {
					t.Errorf("%s is not in\n%s", part, found)
				}
			}
			state(true, false)
			if changed, err := a.add(t.Context()); changed || err != nil {
				t.Errorf("adding again: %v, %v", changed, err)
			}
			// The program was moved.
			before := a.program
			a.program = strings.Replace(before, "pharos-edge", "other/pharos-edge", 1)
			state(false, true)
			if changed, err := a.add(t.Context()); !changed || err != nil {
				t.Errorf("repairing: %v, %v", changed, err)
			}
			state(true, false)
			a.program = before
			if err := a.startNow(t.Context()); err != nil {
				t.Error(err)
			}
			got := login.commands(t)
			if len(got) != len(test.now) {
				t.Fatalf("starting used %q", got)
			}
			for i, part := range test.now {
				if !strings.HasPrefix(got[i], part) {
					t.Errorf("starting used %q", got[i])
				}
			}
			if changed, err := a.remove(t.Context()); !changed || err != nil {
				t.Errorf("removing: %v, %v", changed, err)
			}
			if got := login.commands(t); !slices.Equal(got, test.off) {
				t.Errorf("off used %q", got)
			}
			state(false, false)
			if a.file() != "" {
				if left, err := os.ReadDir(filepath.Dir(a.file())); err != nil || len(left) > 0 {
					t.Errorf("files are left: %v, %v", left, err)
				}
			}
		})
	}
}

// macOS reads the file as XML, so it has to be one with the exact path in it.
func TestLaunchAgentIsXML(t *testing.T) {
	const program = "/Users/sam/A & <B> 'é'/pharos-edge"
	text, err := (autostart{system: "darwin", program: program}).wanted()
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Dict struct {
			Keys   []string `xml:"key"`
			Label  string   `xml:"string"`
			Starts []string `xml:"array>string"`
		} `xml:"dict"`
	}
	if err := xml.Unmarshal([]byte(text), &file); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(file.Dict.Keys, []string{"Label", "ProgramArguments", "RunAtLoad", "KeepAlive"}) || file.Dict.Label != agentName ||
		!slices.Equal(file.Dict.Starts, []string{program, "run", "--background"}) {
		t.Errorf("got %+v", file.Dict)
	}
}

func TestAutostartThatCannotWork(t *testing.T) {
	for name, a := range map[string]autostart{
		"a line break":        {system: "linux", program: "/opt/a\nExecStartPre=x/pharos-edge"},
		"a quote":             {system: "linux", program: `/opt/a" b "/pharos-edge`},
		"a variable":          {system: "linux", program: "/opt/$HOME/pharos-edge"},
		"a line break, macOS": {system: "darwin", program: "/opt/a\nb/pharos-edge"},
		"too long":            {system: "windows", program: `C:\` + strings.Repeat("x", 250) + `\pharos-edge.exe`},
	} {
		a.home, a.login = pretendHome(t), pretendLogin{}
		if changed, err := a.add(t.Context()); changed || err == nil {
			t.Errorf("%s: %v, %v", name, changed, err)
		}
		if left, _ := os.ReadDir(a.home); len(left) > 0 {
			t.Errorf("%s left files", name)
		}
	}
	// A computer without systemd.
	a := autostart{"linux", pretendHome(t), "/opt/pharos-edge", pretendLogin{fails: "enable"}}
	if _, err := a.add(t.Context()); err == nil || !strings.Contains(err.Error(), "systemd") {
		t.Errorf("got %v", err)
	}
	if on, other, err := a.enabled(t.Context()); on || other || err != nil {
		t.Errorf("a half of it is left: %v, %v, %v", on, other, err)
	}
	// systemd says no to the second call, or to a newer program. What was there stays.
	for name, old := range map[string]string{"the same entry": a.program, "an older entry": "/opt/old/pharos-edge"} {
		b := autostart{"linux", pretendHome(t), old, pretendLogin{}}
		if _, err := b.add(t.Context()); err != nil {
			t.Fatal(err)
		}
		before, err := b.found()
		if err != nil || before == "" {
			t.Fatalf("%q, %v", before, err)
		}
		b.program, b.login = a.program, pretendLogin{fails: "enable"}
		if changed, err := b.add(t.Context()); changed || err == nil {
			t.Errorf("%s: %v, %v", name, changed, err)
		}
		if after, err := b.found(); after != before || err != nil {
			t.Errorf("%s changed: %q, %v", name, after, err)
		}
	}
	// Somebody disabled the unit, but its file is still there.
	a.login = pretendLogin{}
	if _, err := a.add(t.Context()); err != nil {
		t.Fatal(err)
	}
	a.login = pretendLogin{fails: "is-enabled"}
	if on, other, _ := a.enabled(t.Context()); on || !other {
		t.Errorf("a disabled unit: %v, %v", on, other)
	}
	a.login = pretendLogin{fails: "disable"}
	if changed, err := a.remove(t.Context()); changed || err == nil {
		t.Errorf("systemd refuses, but: %v, %v", changed, err)
	}
}

// The commands of the real program, with a pretend system.
func TestAutostartCommand(t *testing.T) {
	m := newMachine(t)
	t.Setenv("PATH", t.TempDir())
	says := func(want string, args ...string) {
		t.Helper()
		if out := m.output(t, 0, args...); !strings.Contains(out, want) {
			t.Errorf("%q: %s", args, out)
		}
	}
	says("does not start when you sign in", "autostart", "status")
	says("Nothing was changed", "autostart", "off")
	says("It was started now as well", "autostart", "on")
	says("Pharos starts when you sign in", "autostart", "status")
	says("already starts", "autostart", "on")
	says("no longer starts", "autostart", "off")
	says("does not start when you sign in", "autostart", "status")
	for _, args := range [][]string{{"autostart"}, {"autostart", "always"}, {"autostart", "on", "x"}, {"run", "--hidden"}} {
		m.output(t, 2, args...)
	}

	// Whoever takes out the last agent does not need the entry any more.
	m.output(t, 0, "autostart", "on")
	m.output(t, 0, "install", "claude_code")
	m.output(t, 0, "install", "codex")
	if out := m.output(t, 0, "uninstall", "codex"); strings.Contains(out, "sign in") {
		t.Errorf("one agent is left, but: %s", out)
	}
	says("Pharos starts when you sign in", "autostart", "status")
	says("no longer starts when you sign in", "uninstall", "claude_code")
	says("does not start when you sign in", "autostart", "status")

	// The gateway needs the edge as well.
	m.withServers(t)
	m.output(t, 0, "autostart", "on")
	m.output(t, 0, "install", "claude_code")
	m.output(t, 0, "uninstall", "claude_code")
	says("Pharos starts when you sign in", "autostart", "status")
}

// What the system starts at sign-in works like "run", and a second one ends by
// itself, without an error that would start it again.
func TestBackground(t *testing.T) {
	m := newMachine(t)
	started := m.background(t)
	if out := m.output(t, 0, "run", "--background"); out != "" {
		t.Errorf("the second one said %q", out)
	}
	if out := m.output(t, 0, "status"); !strings.Contains(out, "ok") {
		t.Errorf("the first one is gone: %s", out)
	}
	if out := m.output(t, 0, "autostart", "on"); !strings.Contains(out, "It is running now") || strings.Contains(out, "started now") {
		t.Errorf("got %s", out)
	}
	if runtime.GOOS != "windows" {
		return
	}
	if m.sees(t, started) {
		t.Error("it still has a console, so a window would stay open")
	}
	// The test can see a console when there is one.
	other := newMachine(t)
	if !other.sees(t, other.inWindow(t, "run")) {
		t.Error("a normal start has no console, so this test proves nothing")
	}
}

// Only a person decides if Pharos starts by itself. The files and the registry
// entry are not protected yet, see T-57 in docs/security.md.
func TestAgentsCannotTurnAutostartOff(t *testing.T) {
	m := newMachine(t)
	m.run(t, io.Discard)
	for _, command := range []string{
		"pharos-edge autostart off", "pharos-edge autostart on", "pharos-edge run --background",
		"systemctl --user disable " + unitName, "launchctl bootout gui/501/" + agentName,
	} {
		verdict, err := m.decide(&http.Client{Timeout: 10 * time.Second}, shell(t, newSession(t), command))
		if err != nil || verdict.Decision != "deny" || verdict.ReasonCode != "self_protection" {
			t.Errorf("%s: %s, %s, %v", command, verdict.Decision, verdict.ReasonCode, err)
		}
	}
}

// waits until the edge answers.
func (m machine) waits(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, err := edge.Ask(t.Context(), m.files.Port, m.files.Token); err == nil {
			return
		}
	}
	t.Fatal("the edge does not answer")
}
