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
	"regexp"
	"strings"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/claudecode"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/edge"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const versionTime = 10 * time.Second

var (
	errAdmin = errors.New("this needs administrator rights. Open a terminal as administrator and run the same command there")
	// "go run" deletes the program afterwards. The hooks would then stop everything.
	fromGoRun    = regexp.MustCompile(`[/\\]go-build[0-9]+[/\\].*[/\\]exe[/\\]`)
	versionStart = regexp.MustCompile(`\A[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}`)
)

// install adds the hooks of Pharos to the settings of Claude Code.
func install(ctx context.Context, scope string, out io.Writer) error {
	program, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find this program: %w", err)
	}
	if fromGoRun.MatchString(program) {
		return errors.New("build the program first (go build ./cmd/pharos-edge) and install with that. \"go run\" deletes it again")
	}
	where := ""
	if scope == "managed" {
		where = claudecode.ManagedFile()
		err = installManaged(program)
	} else {
		where, err = installForUser(program)
	}
	switch {
	case errors.Is(err, hooks.ErrInstalled):
		fmt.Fprintln(out, "Claude Code already asks Pharos. Nothing was changed.")
	case err != nil:
		return err
	default:
		fmt.Fprintf(out, "Claude Code now asks Pharos before it does something.\nChanged: %s\n", where)
	}
	switch version := installedVersion(ctx); {
	case version == "":
		fmt.Fprintf(out, "Pharos could not find the version of Claude Code. It needs %s or later.\n", claudecode.MinimumVersion)
	case hooks.Older(version, claudecode.MinimumVersion):
		fmt.Fprintf(out, "Claude Code %s is too old, so some actions do not reach Pharos. Update it to %s or later.\n",
			version, claudecode.MinimumVersion)
	}
	if !isRunning(ctx) {
		fmt.Fprintln(out, "Pharos is not running. Until you start it with \"pharos-edge run\", Claude Code can only read.")
	}
	return nil
}

func installForUser(program string) (string, error) {
	path, err := claudecode.UserSettings()
	if err != nil {
		return "", err
	}
	// The hook needs the token and the settings, so they are made now.
	folder, err := local.Folder()
	if err != nil {
		return "", err
	}
	if _, err := local.Open(folder); err != nil {
		return "", err
	}
	if found, all := claudecode.Layout.Installed(path); all && found == program {
		return path, hooks.ErrInstalled
	}
	record, err := claudecode.Layout.Install(path, program)
	if errors.Is(err, hooks.ErrInstalled) {
		// For another copy of the program, or somebody changed the hooks.
		if err := uninstallForUser(folder, path); err != nil {
			return path, err
		}
		record, err = claudecode.Layout.Install(path, program)
	}
	if err != nil {
		return path, err
	}
	data, err := json.Marshal(record)
	if err == nil {
		err = local.SaveNote(folder, noteFor(path), data)
	}
	if err != nil {
		return path, errors.Join(err, claudecode.Layout.Uninstall(path, &record))
	}
	return path, nil
}

// noteFor names the record of one settings file. A person can have several.
func noteFor(path string) string {
	hash := sha256.Sum256([]byte(path))
	return "install-" + claudecode.ID + "-" + hex.EncodeToString(hash[:8])
}

func installManaged(program string) error {
	// Whoever can change the program can switch the protection off.
	if !local.OnlyAdmins(program) {
		return errors.New("first copy pharos-edge to a folder that only administrators can change (on Windows below C:\\Program Files), and run it from there")
	}
	err := claudecode.InstallManaged(program)
	if errors.Is(err, fs.ErrPermission) {
		return errAdmin
	}
	return err
}

func uninstall(_ context.Context, scope string, out io.Writer) error {
	var err error
	if scope == "managed" {
		if err = claudecode.UninstallManaged(); errors.Is(err, fs.ErrPermission) {
			return errAdmin
		}
	} else {
		var folder, path string
		if folder, err = local.Folder(); err != nil {
			return err
		}
		if path, err = claudecode.UserSettings(); err != nil {
			return err
		}
		err = uninstallForUser(folder, path)
	}
	if errors.Is(err, hooks.ErrNotInstalled) {
		fmt.Fprintln(out, "Claude Code does not ask Pharos. Nothing was changed.")
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "Claude Code no longer asks Pharos. All other settings are as they were.")
	return nil
}

func uninstallForUser(folder, path string) error {
	var record *hooks.Record
	data, err := local.ReadNote(folder, noteFor(path))
	if err == nil && data != nil {
		var found hooks.Record
		if json.Unmarshal(data, &found) == nil {
			record = &found
		}
	}
	// Without a record, only the hooks of Pharos are taken out.
	if err := claudecode.Layout.Uninstall(path, record); err != nil {
		return err
	}
	if data == nil {
		return nil
	}
	return local.RemoveNote(folder, noteFor(path))
}

// installedVersion asks the Claude Code of the terminal. Other programs can
// have their own copy, and the edge sees those versions later.
func installedVersion(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, versionTime)
	defer cancel()
	command := exec.CommandContext(ctx, "claude", "--version")
	command.WaitDelay = time.Second
	text, err := command.Output()
	if err != nil {
		return ""
	}
	return versionStart.FindString(strings.TrimSpace(string(text)))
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
