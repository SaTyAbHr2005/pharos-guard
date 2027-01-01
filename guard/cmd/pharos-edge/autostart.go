package main

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/mcpgateway"
)

// signIn is the part of the system that starts programs when a person signs in.
// Tests always use a pretend one, so that no test changes the computer.
type signIn interface {
	// The entry of Pharos in the Run key of this person, only on Windows. It is
	// empty when there is none.
	entry() (string, error)
	setEntry(command string) error
	// command runs a tool of the system, such as systemctl.
	command(ctx context.Context, name string, args ...string) error
	// start starts a program that goes on after this one, without a window.
	start(program string, args ...string) error
}

var systemLogin signIn = realLogin{}

const (
	unitName  = "pharos-edge.service"
	agentName = "io.github.satyabhr2005.pharos-edge"
	// Windows takes no longer command from the Run key.
	longestEntry = 260
)

// autostart starts the edge when one person signs in, without administrator
// rights. The sources for each system are in docs/decisions.md, D-040.
type autostart struct {
	system, home, program string
	login                 signIn
}

func newAutostart() (autostart, error) {
	program, err := os.Executable()
	if err != nil {
		return autostart{}, fmt.Errorf("find this program: %w", err)
	}
	home, err := local.Home()
	if err != nil {
		return autostart{}, err
	}
	return autostart{runtime.GOOS, home, program, systemLogin}, nil
}

// file is where the system looks. Windows has no file.
func (a autostart) file() string {
	switch a.system {
	case "windows":
		return ""
	case "darwin":
		return filepath.Join(a.home, "Library", "LaunchAgents", agentName+".plist")
	}
	return filepath.Join(a.home, ".config", "systemd", "user", unitName)
}

// wanted is what has to be there: the content of the file, or the command.
func (a autostart) wanted() (string, error) {
	// A path like this could add lines of its own to the file.
	if strings.ContainsFunc(a.program, func(r rune) bool { return r < ' ' || r == 0x7f || r == '"' }) {
		return "", errors.New("the path of this program has signs that the system cannot read. Move it to another folder")
	}
	switch a.system {
	case "windows":
		entry := `"` + a.program + `" run --background`
		if len(utf16.Encode([]rune(entry))) > longestEntry {
			return "", errors.New("the path of this program is too long for Windows. Move it to a shorter one")
		}
		return entry, nil
	case "darwin":
		var program strings.Builder
		if err := xml.EscapeText(&program, []byte(a.program)); err != nil {
			return "", err
		}
		// Started again when it ends with an error. "SuccessfulExit" also starts it at sign-in.
		return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + agentName + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + program.String() + `</string>
		<string>run</string>
		<string>--background</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
</dict>
</plist>
`, nil
	}
	if strings.Contains(a.program, "$") { // systemd reads it as a variable
		return "", errors.New("the path of this program has a $. Move it to another folder")
	}
	program := strings.NewReplacer(`\`, `\\`, "%", "%%").Replace(a.program)
	return `[Unit]
Description=Pharos watches over the AI agents of this person

[Service]
Type=exec
ExecStart="` + program + `" run --background
Restart=on-failure

[Install]
WantedBy=default.target
`, nil
}

// found returns what is there now, or nothing.
func (a autostart) found() (string, error) {
	if a.system == "windows" {
		return a.login.entry()
	}
	file, err := os.Open(a.file())
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("the file for the start of Pharos cannot be read")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 64<<10))
	return string(data), err
}

// add makes the entry. changed is false when it was there already.
func (a autostart) add(ctx context.Context) (changed bool, err error) {
	wanted, err := a.wanted()
	if err != nil {
		return false, err
	}
	found, err := a.found()
	if err != nil {
		return false, err
	}
	if a.system == "windows" {
		if found == wanted {
			return false, nil
		}
		return true, a.login.setEntry(wanted)
	}
	if found != wanted {
		if err := replace(a.file(), wanted); err != nil {
			return false, err
		}
	}
	if a.system == "linux" {
		// Also when the file was there: somebody could have disabled it.
		if err := a.login.command(ctx, "systemctl", "--user", "enable", unitName); err != nil {
			// Only what this call did is undone. An entry from before can still work.
			var undo error
			switch found {
			case wanted:
			case "":
				undo = os.Remove(a.file())
			default:
				undo = replace(a.file(), found)
			}
			return false, errors.Join(errors.New("systemd did not take Pharos. Without systemd, start \"pharos-edge run --background\" with your own desktop"), undo)
		}
	}
	return found != wanted, nil
}

// replace writes a file in one step, so that the system never reads half of it.
func replace(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return errors.New("the folder for programs that start at sign-in cannot be made")
	}
	temporary := path + ".new"
	err := os.WriteFile(temporary, []byte(content), 0o600)
	if err == nil {
		err = os.Rename(temporary, path)
	}
	if err != nil {
		return errors.Join(errors.New("the file for the start of Pharos cannot be written"), os.Remove(temporary))
	}
	return nil
}

// startNow starts the edge without waiting for the next sign-in.
func (a autostart) startNow(ctx context.Context) error {
	switch a.system {
	case "windows":
		return a.login.start(a.program, "run", "--background")
	case "darwin":
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		// An older entry is still loaded, or none is. Both are fine.
		_ = a.login.command(ctx, "launchctl", "bootout", domain+"/"+agentName)
		return a.login.command(ctx, "launchctl", "bootstrap", domain, a.file())
	}
	return a.login.command(ctx, "systemctl", "--user", "restart", unitName)
}

// remove takes the entry away. An edge that runs now goes on.
func (a autostart) remove(ctx context.Context) (changed bool, err error) {
	found, err := a.found()
	if err != nil || found == "" {
		return false, err
	}
	if a.system == "windows" {
		return true, a.login.setEntry("")
	}
	if a.system == "linux" {
		if err := a.login.command(ctx, "systemctl", "--user", "disable", unitName); err != nil {
			return false, errors.New("systemd did not let go of Pharos. Nothing was changed")
		}
	}
	if err := os.Remove(a.file()); err != nil {
		return false, errors.New("the file for the start of Pharos cannot be removed")
	}
	return true, nil
}

// enabled says whether the system starts this program at sign-in. other is true
// when an entry is there, but not this one.
func (a autostart) enabled(ctx context.Context) (on, other bool, err error) {
	found, err := a.found()
	if err != nil || found == "" {
		return false, false, err
	}
	wanted, err := a.wanted()
	if err != nil || found != wanted {
		return false, true, nil
	}
	if a.system == "linux" && a.login.command(ctx, "systemctl", "--user", "is-enabled", "--quiet", unitName) != nil {
		return false, true, nil
	}
	return true, false, nil
}

func manageAutostart(ctx context.Context, what string, out io.Writer) error {
	a, err := newAutostart()
	if err != nil {
		return err
	}
	switch what {
	case "on":
		if fromGoRun.MatchString(a.program) {
			return errors.New("build the program first (go build ./cmd/pharos-edge). \"go run\" deletes it again")
		}
		return a.turnOn(ctx, out)
	case "off":
		changed, err := a.remove(ctx)
		if err != nil {
			return err
		}
		if !changed {
			fmt.Fprintln(out, "Pharos does not start with the computer. Nothing was changed.")
			return nil
		}
		fmt.Fprintln(out, "Pharos no longer starts when you sign in. If it runs now, it goes on until you sign out.")
		return nil
	case "status":
		on, other, err := a.enabled(ctx)
		switch {
		case err != nil:
			return err
		case on:
			fmt.Fprintln(out, "Pharos starts when you sign in.")
		case other:
			fmt.Fprintln(out, "There is an entry, but it does not start this program. Repair it with: pharos-edge autostart on")
		default:
			fmt.Fprintln(out, "Pharos does not start when you sign in. Change that with: pharos-edge autostart on")
		}
		if isRunning(ctx) {
			fmt.Fprintln(out, "It is running now.")
		} else {
			fmt.Fprintln(out, "It is not running now.")
		}
		return nil
	}
	return errUsage
}

func (a autostart) turnOn(ctx context.Context, out io.Writer) error {
	changed, err := a.add(ctx)
	if err != nil {
		return err
	}
	if changed {
		fmt.Fprintln(out, "Pharos now starts by itself when you sign in, without a window.")
	} else {
		fmt.Fprintln(out, "Pharos already starts when you sign in.")
	}
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		if os.Getenv(name) != "" { // the edge finds the settings of an agent with it
			fmt.Fprintf(out, "This terminal sets %s. Set it for your whole account as well, or Pharos cannot protect the settings there.\n", name)
		}
	}
	if isRunning(ctx) {
		fmt.Fprintln(out, "It is running now. If you started it in a window, keep that open until you sign out.")
		return nil
	}
	if err := a.startNow(ctx); err != nil {
		return errors.New("Pharos could not be started now. It starts when you sign in the next time")
	}
	fmt.Fprintln(out, "It was started now as well. Check it with: pharos-edge status")
	return nil
}

// runInBackground is what the system starts at sign-in.
func runInBackground(ctx context.Context, problems io.Writer) error {
	leaveConsole()
	if isRunning(ctx) {
		return nil // one is enough, and an error would start it again and again
	}
	return runEdge(ctx, io.Discard, problems)
}

// removeUnused takes the entry away when nothing on this machine asks Pharos any
// more.
func removeUnused(ctx context.Context, out io.Writer) error {
	for _, one := range agents {
		where, err := one.user()
		if err != nil {
			return err
		}
		for _, path := range append([]string{where}, forAll(one)...) {
			if program, _ := one.layout.Installed(path); program != "" {
				return nil
			}
		}
	}
	folder, err := local.Folder()
	if err != nil {
		return err
	}
	if config, err := mcpgateway.ReadConfig(folder); err != nil || len(config.Servers) > 0 {
		return nil // an agent can still use the gateway
	}
	a, err := newAutostart()
	if err != nil {
		return err
	}
	changed, err := a.remove(ctx)
	if err == nil && changed {
		fmt.Fprintln(out, "No agent asks Pharos any more, so it no longer starts when you sign in. If your own programs use it, turn that on again with: pharos-edge autostart on")
	}
	return err
}

// forAll returns the file with the hooks for everybody, when the agent has one.
func forAll(one agent) []string {
	if one.managed == nil {
		return nil
	}
	return []string{one.managed()}
}
