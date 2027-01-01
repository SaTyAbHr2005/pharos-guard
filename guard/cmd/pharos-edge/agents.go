package main

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/claudecode"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/codex"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/cursor"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/githubcopilot"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/grokbuild"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// agent is what the commands need to know about one agent with hooks.
type agent struct {
	name    string // for people
	program string // its own command, which can say its version
	minimum string // the first version that Pharos fully supports
	read    func(data []byte, deviceID string, now time.Time) (hooks.Message, error)
	answer  func(hooks.Message, contracts.Verdict) ([]byte, error)
	// The exit code after this answer. Without it, the code is always 0.
	exitCode func(answer []byte) int
	quietly  []byte // what to print when there is nothing to decide
	unread   []byte // what to print when a message cannot be checked, besides the exit code
	layout   hooks.Layout
	user     func() (string, error) // the settings file of the person
	// For everybody on the machine, where the agent has a file for that. Without
	// functions of its own, the file is changed like the one of a person.
	managed          func() string
	installManaged   func(program string) error
	uninstallManaged func() error
	next             string // what the person still has to do after installing
	quiet            string // what to try when no message comes
}

var agents = map[string]agent{
	claudecode.ID: {
		name: "Claude Code", program: "claude", minimum: claudecode.MinimumVersion,
		read: claudecode.Read, answer: claudecode.Answer, layout: claudecode.Layout, user: claudecode.UserSettings,
		managed: claudecode.ManagedFile, installManaged: claudecode.InstallManaged, uninstallManaged: claudecode.UninstallManaged,
		quiet: "Start a new session.",
	},
	codex.ID: {
		name: "Codex", program: "codex", minimum: codex.MinimumVersion,
		read: codex.Read, answer: codex.Answer, layout: codex.Layout, user: codex.UserSettings, managed: codex.ManagedFile,
		next:  "One step is left: start codex, type /hooks, and trust the hooks of Pharos. Until then, Codex skips them and nothing is protected.",
		quiet: "In Codex, type /hooks and trust them.",
	},
	githubcopilot.ID: {
		name: "GitHub Copilot", program: "copilot", minimum: githubcopilot.MinimumVersion,
		read: githubcopilot.Read, answer: githubcopilot.Answer, exitCode: githubcopilot.ExitCode, unread: githubcopilot.Unread,
		layout: githubcopilot.Layout, user: githubcopilot.UserSettings, managed: githubcopilot.ManagedFile,
		next:  "A folder that you trust in Copilot can switch the hooks off. Look at its files before you trust it.",
		quiet: "Start a new session.",
	},
	cursor.ID: {
		name: "Cursor", program: "cursor", minimum: cursor.MinimumVersion,
		read: cursor.Read, answer: cursor.Answer, quietly: cursor.Quiet, unread: cursor.Unread,
		layout: cursor.Layout, user: cursor.UserSettings, managed: cursor.ManagedFile,
		next:  "This connector was never tried in the app itself. Ask the agent for something that Pharos stops, and look if it does.",
		quiet: "Start a new chat.",
	},
	grokbuild.ID: {
		name: "Grok Build", program: "grok", minimum: grokbuild.MinimumVersion,
		read: grokbuild.Read, answer: grokbuild.Answer, layout: grokbuild.Layout, user: grokbuild.UserSettings,
		next:  "Grok Build runs no hooks in a folder that you have not trusted there, so nothing is protected in it.",
		quiet: "Start a new session, in a folder that you trust in Grok Build.",
	},
}

func agentIDs() string { return strings.Join(slices.Sorted(maps.Keys(agents)), " or ") }
