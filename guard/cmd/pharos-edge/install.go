package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/edge"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const versionTime = 10 * time.Second

var (
	errAdmin = errors.New("this needs administrator rights. Open a terminal as administrator and run the same command there")
	// "go run" deletes the program afterwards. The hooks would then stop everything.
	fromGoRun = regexp.MustCompile(`[/\\]go-build[0-9]+[/\\].*[/\\]exe[/\\]`)
	versionIn = regexp.MustCompile(`[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}`)
)

// install adds the hooks of Pharos to the settings of an agent.
func install(ctx context.Context, id, scope string, out io.Writer) error {
	to := agents[id]
	program, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find this program: %w", err)
	}
	if fromGoRun.MatchString(program) {
		return errors.New("build the program first (go build ./cmd/pharos-edge) and install with that. \"go run\" deletes it again")
	}
	where, err := settingsOf(to, scope)
	if err != nil {
		return err
	}
	// Whoever can change the program can switch the protection off.
	if scope == "managed" && !local.OnlyAdmins(program) {
		return errors.New("first copy pharos-edge to a folder that only administrators can change (on Windows below C:\\Program Files), and run it from there")
	}
	if scope == "managed" && to.installManaged != nil {
		err = to.installManaged(program)
	} else {
		err = installIn(id, where, program, scope == "managed")
	}
	switch {
	case errors.Is(err, hooks.ErrInstalled):
		fmt.Fprintf(out, "%s already asks Pharos. Nothing was changed.\n", to.name)
	case errors.Is(err, fs.ErrPermission) && scope == "managed":
		return errAdmin
	case err != nil:
		return err
	default:
		fmt.Fprintf(out, "%s now asks Pharos before it does something.\nChanged: %s\n", to.name, where)
	}
	if to.next != "" && scope == "user" {
		fmt.Fprintln(out, to.next)
	}
	switch version := installedVersion(ctx, to.program); {
	case version == "":
		fmt.Fprintf(out, "Pharos could not find the version of %s. It needs %s or later.\n", to.name, to.minimum)
	case hooks.Older(version, to.minimum):
		fmt.Fprintf(out, "%s %s is too old, so Pharos cannot protect it fully. Update it to %s or later.\n", to.name, version, to.minimum)
	}
	if !isRunning(ctx) {
		fmt.Fprintf(out, "Pharos is not running. Until you start it, %s can only read. \"pharos-edge autostart on\" starts it now and each time you sign in.\n", to.name)
	}
	return nil
}

func settingsOf(to agent, scope string) (string, error) {
	if scope != "managed" {
		return to.user()
	}
	if to.managed == nil {
		return "", fmt.Errorf("%s has no file of its own for everybody on a machine, so Pharos can only be installed for one person", to.name)
	}
	return to.managed(), nil
}

func installIn(id, path, program string, forAll bool) error {
	layout := agents[id].layout
	// The hook needs the token and the settings, so they are made now.
	folder, err := local.Folder()
	if err != nil {
		return err
	}
	if _, err := local.Open(folder); err != nil {
		return err
	}
	if found, all := layout.Installed(path); all && found == program {
		return hooks.ErrInstalled
	}
	if forAll {
		var places []string // the folders below the one of the system, the highest first
		for place := filepath.Dir(path); place != filepath.Dir(place) && !slices.Contains([]string{"ProgramData", "etc"}, filepath.Base(place)); place = filepath.Dir(place) {
			places = append([]string{place}, places...)
		}
		for _, place := range places {
			if err := local.MakeAdminFolder(place); err != nil {
				return fmt.Errorf("%s: %w", place, err)
			}
		}
	}
	record, err := layout.Install(path, program)
	if errors.Is(err, hooks.ErrInstalled) {
		// For another copy of the program, or somebody changed the hooks.
		if err := uninstallIn(id, folder, path); err != nil {
			return err
		}
		record, err = layout.Install(path, program)
	}
	if err != nil {
		return err
	}
	data, err := json.Marshal(record)
	if err == nil {
		err = local.SaveNote(folder, noteFor(id, path), data)
	}
	if err == nil && forAll && record.Created {
		err = os.Chmod(path, 0o644) // everybody has to read it
	}
	if err != nil {
		return errors.Join(err, layout.Uninstall(path, &record))
	}
	return nil
}

// noteFor names the record of one settings file. A person can have several.
func noteFor(id, path string) string {
	hash := sha256.Sum256([]byte(path))
	return "install-" + id + "-" + hex.EncodeToString(hash[:8])
}

func uninstall(ctx context.Context, id, scope string, out io.Writer) error {
	from := agents[id]
	folder, err := local.Folder()
	if err != nil {
		return err
	}
	where, err := settingsOf(from, scope)
	if err != nil {
		return err
	}
	if scope == "managed" && from.uninstallManaged != nil {
		err = from.uninstallManaged()
	} else {
		err = uninstallIn(id, folder, where)
	}
	switch {
	case errors.Is(err, hooks.ErrNotInstalled):
		fmt.Fprintf(out, "%s does not ask Pharos. Nothing was changed.\n", from.name)
	case errors.Is(err, fs.ErrPermission) && scope == "managed":
		return errAdmin
	case err != nil:
		return err
	default:
		fmt.Fprintf(out, "%s no longer asks Pharos. All other settings are as they were.\n", from.name)
	}
	return removeUnused(ctx, out)
}

func uninstallIn(id, folder, path string) error {
	var record *hooks.Record
	data, err := local.ReadNote(folder, noteFor(id, path))
	if err == nil && data != nil {
		var found hooks.Record
		if json.Unmarshal(data, &found) == nil {
			record = &found
		}
	}
	// Without a record, only the hooks of Pharos are taken out.
	if err := agents[id].layout.Uninstall(path, record); err != nil {
		return err
	}
	if data == nil {
		return nil
	}
	return local.RemoveNote(folder, noteFor(id, path))
}

// installedVersion asks the agent of the terminal. Other programs can
// have their own copy, and the edge sees those versions later.
func installedVersion(ctx context.Context, program string) string {
	ctx, cancel := context.WithTimeout(ctx, versionTime)
	defer cancel()
	command := exec.CommandContext(ctx, program, "--version")
	command.WaitDelay = time.Second
	text, err := command.Output()
	if err != nil {
		return ""
	}
	return versionIn.FindString(string(text))
}

func isRunning(ctx context.Context) bool {
	files, err := readFiles()
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	_, err = edge.Ask(ctx, files.Port, files.Token)
	return err == nil
}
