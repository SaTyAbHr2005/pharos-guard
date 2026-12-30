package githubcopilot

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

// MinimumVersion is the first version in which hooks also block messages that a
// person sends while the agent works. Older ones let a tool run when a hook fails.
const MinimumVersion = "1.0.115"

const fileName = "pharos.json"

// handler is one hook. Copilot starts the program directly, without a shell.
type handler struct {
	Type    string   `json:"type"`
	Exec    string   `json:"exec"`
	Args    []string `json:"args"`
	Timeout int      `json:"timeoutSec"`
}

type hookFile struct {
	Version int                  `json:"version"`
	Hooks   map[string][]handler `json:"hooks"`
}

// timeout is long, because Copilot lets the tool run when a hook needs longer.
// Pharos itself is done after a few seconds.
const timeout = 60

var arguments = []string{"hook", ID}

// Layout is how Copilot calls Pharos: with a file that holds nothing else.
var Layout = hooks.Layout{Whole: &hooks.Whole{
	Text: func(program string) ([]byte, error) {
		file := hookFile{Version: 1, Hooks: map[string][]handler{}}
		for _, event := range append(slices.Collect(maps.Keys(checkpoints)), agentStart) {
			file.Hooks[event] = []handler{{Type: "command", Exec: program, Args: arguments, Timeout: timeout}}
		}
		text, err := json.Marshal(file, json.Deterministic(true), jsontext.WithIndent("  "))
		return append(text, '\n'), err
	},
	Program: func(text []byte) (program string, alone bool) {
		var file hookFile
		if json.Unmarshal(bytes.TrimPrefix(text, []byte("\ufeff")), &file) != nil {
			return "", false
		}
		alone = true
		for _, all := range file.Hooks {
			for _, one := range all {
				name := one.Exec[strings.LastIndexAny(one.Exec, `/\`)+1:]
				if slices.Equal(one.Args, arguments) && strings.HasPrefix(strings.ToLower(name), "pharos-edge") {
					program = one.Exec
				} else {
					alone = false
				}
			}
		}
		return program, alone
	},
}}

// home returns the folder of Copilot for the current person.
func home() (string, error) {
	if folder := os.Getenv("COPILOT_HOME"); folder != "" {
		return folder, nil
	}
	folder, err := os.UserHomeDir()
	return filepath.Join(folder, ".copilot"), err
}

// UserSettings returns the file with the hooks of Pharos for the current person.
func UserSettings() (string, error) {
	folder, err := home()
	return filepath.Join(folder, "hooks", fileName), err
}

// managedFolder is where an administrator puts hooks for everybody.
var managedFolder = map[string]string{
	"windows": `C:\ProgramData\GitHub\Copilot\policy.d`,
	"darwin":  "/etc/github-copilot/policy.d",
	"linux":   "/etc/github-copilot/policy.d",
}[runtime.GOOS]

// ManagedFile returns the file with the hooks for everybody on this machine.
func ManagedFile() string { return filepath.Join(managedFolder, fileName) }

// Abilities is what Copilot lets Pharos do. A hook that runs out of time lets the
// tool run, so nothing here is strict.
var Abilities = contracts.AbilitySet{
	SeesPrompt: "yes", CanBlockPrompt: "yes", CanBlockToolCall: "yes", CanRewriteToolCall: "yes",
	CanAskUser: "yes", SeesToolResult: "yes", CanRewriteToolResult: "yes",
	CoversAllTools: "no", StrictOnFailure: "no", UserCannotDisable: "unknown",
}

// Check says for whom the connector is installed on this machine, "managed",
// "user" or nobody, and what it can do there.
func Check(string) (scope string, abilities contracts.AbilitySet) {
	abilities = Abilities
	if program, all := Layout.Installed(ManagedFile()); all && hooks.IsPharos(program) && local.OnlyAdminsChange(managedFolder) == nil {
		return "managed", abilities // not "yes" before it was tried on a machine (F-23 in docs/connectors.md)
	}
	if path, err := UserSettings(); err == nil {
		if program, all := Layout.Installed(path); all && hooks.IsPharos(program) {
			abilities.UserCannotDisable = "no"
			return "user", abilities
		}
	}
	return "", abilities
}

// SettingsPatterns are the files that can switch the hooks off or add other
// ones. They are in the fixed spelling of paths. Copilot also reads the project
// settings of Claude Code, and that connector has them.
var SettingsPatterns = []string{
	"**/.copilot/hooks/**", "**/.copilot/settings.json", "**/.copilot/config.json",
	"**/.copilot/installed-plugins/**", "**/.copilot/extensions/**",
	"**/.github/hooks/**", "**/.github/copilot/settings.json", "**/.github/copilot/settings.local.json",
}

// SettingsFiles returns the files that Pharos itself writes into, and those of
// the same person that decide over them. "/**" means everything below a folder.
func SettingsFiles() []string {
	files := []string{ManagedFile()}
	if folder, err := home(); err == nil {
		for _, name := range []string{"hooks/**", "installed-plugins/**", "extensions/**", "settings.json", "config.json"} {
			files = append(files, filepath.Join(folder, name)) // COPILOT_HOME can lead to any folder
		}
	}
	return files
}

var (
	folders = regexp.MustCompile(`(?i)/\.copilot(?:/hooks|/session-state(?:/[^/]*)?)?$|/\.github/(?:hooks|copilot)$` +
		`|^[a-z]:/programdata/github(?:/copilot(?:/policy\.d)?)?$|^/etc/github-copilot(?:/policy\.d)?$`)
	carriers = regexp.MustCompile(`(?i)/\.(?:copilot|github)/agents/`)
	hooksKey = regexp.MustCompile(`(?i)\bhooks["']?\s*:`)
	names    = regexp.MustCompile(`(?i)\.copilot[/\\]+(?:hooks|settings\.json|config\.json|installed-plugins|extensions)\b` +
		`|\.github[/\\]+(?:hooks\b|copilot[/\\]+settings)|disableAllHooks|\bdisabledHooks\b|\bCOPILOT_HOME\b|\bCOPILOT_ALLOW_ALL\b` +
		`|github[/\\]+copilot[/\\]+policy|github-copilot[/\\]+policy`)
	starts = regexp.MustCompile(`(?i)\bcopilot\b`)
	flags  = regexp.MustCompile(`(?i)--(?:trust-folder|config-dir|plugin-dir|extension-preload|extension-sdk-path)\b` +
		`|\bcopilot(?:\.exe|\.cmd)?\s+(?:plugin|config)\b|\bmcp\s+(?:add|remove)`)
)

// ChangesHooks says whether a tool that writes to this place can change which
// hooks run. An agent can bring hooks of its own.
func ChangesHooks(place, input string) bool {
	return folders.MatchString(place) || carriers.MatchString(place) && hooksKey.MatchString(input)
}

// HidesSettings says whether a shell command names the folder of the settings
// with a pattern such as .cop*.
func HidesSettings(command string) bool { return hooks.HidesName(command, ".copilot") }

// SwitchesOff says whether a command names the settings of the hooks, or starts
// Copilot without them. It is for commands that nobody can fully read, so it
// rather stops too much.
func SwitchesOff(input string) bool {
	if names.MatchString(input) {
		return true
	}
	input = hooks.WithoutQuotes(input)
	return starts.MatchString(input) && flags.MatchString(input)
}
