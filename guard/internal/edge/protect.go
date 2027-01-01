package edge

import (
	"encoding/json/jsontext"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/analyse"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/paths"
)

// protection knows what belongs to Pharos itself.
type protection struct {
	analyse.Own
	numbers []string // the process ID and the port, as somebody would name them to stop Pharos
}

const (
	programName  = "pharos-edge"
	maxInputs    = 500 // texts of one input that are read as paths
	maxInputPath = 1024
)

var (
	namesFolder = regexp.MustCompile(`(?i)\.pharos(?:[^a-z0-9_-]|$)`)
	stopsThings = regexp.MustCompile(`(?i)\b(?:stop|kill|pkill|killall|taskkill|tskill|fuser|spps|kill-port|terminate|wmic|systemctl|launchctl|sc)\b`)
	// A pattern without a folder that fits many names, such as *.json.
	fitsNames  = regexp.MustCompile(`(?i)\A\S*(?:\*|pharos)\S*\z`)
	inWords    = regexp.MustCompile(`[A-Za-z0-9_.*?-]+`)
	startsEdge = regexp.MustCompile(`(?i)pharos-edge(?:\.exe)?["']?(?:\s+["']?([a-z-]+))?`)
	// What an agent may ask of the program. Everything else is for people.
	allowedForAgents = []string{"hook", "status", "policy"}
)

func newProtection(folder, program string, port int) (protection, error) {
	own := protection{numbers: []string{strconv.Itoa(os.Getpid()), strconv.Itoa(port)}}
	for _, place := range []struct {
		path string
		into *[]string
	}{{folder, &own.Folder}, {program, &own.Program}} {
		cleaned, err := paths.Clean(place.path, "")
		if err != nil {
			return protection{}, fmt.Errorf("find the files of Pharos: %w", err)
		}
		*place.into = cleaned.Both()
	}
	for _, c := range connectors {
		own.Patterns = append(own.Patterns, c.patterns...)
		for _, file := range c.files() {
			if folder, rest, all := strings.Cut(filepath.ToSlash(file), "/**"); all {
				if cleaned, err := paths.Clean(folder, ""); err == nil && !strings.ContainsAny(folder, "*?[") {
					for _, form := range cleaned.Both() {
						own.Patterns = append(own.Patterns, form+"/**"+rest)
					}
				}
				continue
			}
			if cleaned, err := paths.Clean(file, ""); err == nil {
				own.Program = append(own.Program, cleaned.Both()...)
			}
		}
	}
	// "pharos-edge autostart" makes these. The one that is not there does no harm.
	home := filepath.Dir(folder)
	for _, file := range []string{
		".config/systemd/user/" + signInUnit, ".config/systemd/user/default.target.wants/" + signInUnit,
		"Library/LaunchAgents/" + signInAgent,
	} {
		if cleaned, err := paths.Clean(filepath.Join(home, file), ""); err == nil {
			own.Program = append(own.Program, cleaned.Both()...)
		}
	}
	own.Patterns = append(own.Patterns, "**/systemd/user/**/"+signInUnit, "**/systemd/user/"+signInUnit+".d/**", "**/LaunchAgents/"+signInAgent)
	return own, nil
}

const (
	signInUnit  = "pharos-edge.service"
	signInAgent = "io.github.satyabhr2005.pharos-edge.plist"
)

var (
	serviceTools = regexp.MustCompile(`(?i)\b(?:systemctl|launchctl)\b`)
	// The registry key with the programs that start at sign-in, and the one in
	// which Windows switches them off.
	runKey = regexp.MustCompile(`(?i)(?:currentversion|startupapproved)[\\/]+run\b`)
	// The folders above it. Deleting one takes the key along.
	aboveRunKey = regexp.MustCompile(`(?i)[\\/]software(?:[\\/]+microsoft(?:[\\/]+windows(?:[\\/]+currentversion(?:[\\/]+explorer)?)?)?)?[\\/]*['"]?(?:\s|\z)`)
	// The values that a command names. Without a name it can mean all of them.
	valueName = regexp.MustCompile(`(?i)\s(?:/v|-name)\s+([^\s,|]+(?:\s*,\s*[^\s,|]+)*)`)
)

// signIn says whether a command changes what starts Pharos at sign-in. The
// analyser only says that the registry changes, and not which part of it.
func signIn(tool contracts.Tool, effects []contracts.Effect, text string) bool {
	if tool.Kind != "shell" {
		return false
	}
	changes, registry, deletes := false, false, false
	for _, effect := range effects {
		// "systemctl status" is an execute that the analyser understood completely.
		reads := effect.Type == "read" || effect.Type == "fetch_external" || effect.Type == "execute" && effect.Certainty == "exact"
		changes = changes || !reads
		if !reads && effect.Target.Kind == "record" || hidesOrigin(effect) {
			registry = true
			deletes = deletes || effect.Type != "write" && effect.Type != "change_persistence"
		}
	}
	named := strings.Contains(strings.ToLower(text), "pharos")
	if changes && named && serviceTools.MatchString(text) {
		return true
	}
	if !registry {
		return false
	}
	if deletes && aboveRunKey.MatchString(text) {
		return true
	}
	return runKey.MatchString(text) && (named || changesRunKey(text))
}

var (
	quoted  = regexp.MustCompile(`'[^']*'|"[^"]*"`)
	inQuote = strings.NewReplacer(" ", "_", "\t", "_", "\n", "_", ";", "_", "&", "_", "|", "_", "#", "_", "(", "_", ")", "_", "{", "_", "}", "_")
	remark  = regexp.MustCompile(`(?s)<#.*?#>|(?m)(?:^|\s)#.*$`)
	// Commands in a pipe stay together, because one names the key for the next.
	nextCommand = regexp.MustCompile(`&&|\|\||[;&\n\r(){}]`)

	readsKey   = regexp.MustCompile(`(?i)\breg(?:\.exe)?\s+(?:query|export|compare|save)\b|\b(?:get-item(?:property(?:value)?)?|get-childitem|test-path|gi|gp|gpv|gci)\b`)
	changesKey = regexp.MustCompile(`(?i)\breg(?:\.exe)?\s+(?:add|delete|copy|import|load|restore|unload)\b|\b(?:remove|set|new|clear|rename|move|copy)-item(?:property)?\b|` +
		`(?:\A|[\s|])(?:ri|rp|si|sp|ni|cli|clp|rni|rnp|mi|mp|cpi|cpp|rm|rmdir|rd|del|erase|ren|mv|move|cp|copy)(?:\s|\z)`)
	// These only say where the key is, and a later command uses it.
	namesKey = regexp.MustCompile(`(?i)\A\s*(?:(?:export\s+|set\s+)?\$?[a-z_][a-z0-9_:]*\s*=|(?:cd|chdir|pushd|sl|set-location|push-location)\s)`)
	otherKey = regexp.MustCompile(`(?i)\bhk(?:cu|lm|cr|u|cc|ey_[a-z_]+)\b`)
	allNames = regexp.MustCompile(`(?i)\s/v(?:a|e)\b`)
)

// changesRunKey says whether a command changes the key without naming another
// value than the one of Pharos. Each command is judged by itself, because a name
// in one of them says nothing about the next.
func changesRunKey(text string) bool {
	// What is in quotes is one word, and never a flag or a remark.
	text = quoted.ReplaceAllStringFunc(text, inQuote.Replace)
	text = remark.ReplaceAllString(text, " ")
	later, unnamed := false, false // the key is in a variable or the folder, and a command that could use that
	for _, command := range nextCommand.Split(text, -1) {
		mentions := len(runKey.FindAllString(command, -1))
		changes := changesKey.MatchString(command)
		names := valueName.FindAllStringSubmatch(command, -1)
		vague := len(names) < max(mentions, 1) || allNames.MatchString(command) || slices.ContainsFunc(names, func(name []string) bool {
			return strings.ContainsAny(name[1], "*?$[@`")
		})
		switch {
		case mentions == 0:
			unnamed = unnamed || changes && vague && !otherKey.MatchString(command)
		case changes && vague:
			return true
		case changes || readsKey.MatchString(command):
		case namesKey.MatchString(command):
			later = true
		default: // nobody knows what it does with the key
			return true
		}
	}
	return later && unnamed
}

// touched says whether an action touches Pharos itself. The analyser has marked
// every path that is, or could be, one of Pharos's own places.
func (own protection) touched(tool contracts.Tool, effects []contracts.Effect) bool {
	unclear, changes := false, false
	text := plain(tool.Input)
	for _, effect := range effects {
		reads := effect.Type == "read" || effect.Type == "fetch_external"
		changes = changes || !reads
		unclear = unclear || hidesOrigin(effect)
		if slices.Contains(effect.Target.Labels, analyse.OwnFolder) {
			return true
		}
		if !reads && effect.Type != "execute" && slices.Contains(effect.Target.Labels, analyse.OwnProgram) {
			return true
		}
		// Removing or locking a folder takes everything in it along.
		if effect.Target.Kind == "path" && (effect.Type == "delete" || effect.Type == "change_permissions") &&
			own.below(effect.Target.Value) {
			return true
		}
		if effect.Type == "execute" && effect.Target.Value == programName && !onlyAsks(tool.Input) {
			return true
		}
		if !reads && effect.Target.Kind == "path" && anyConnector(func(c connector) bool {
			return c.changesHooks(effect.Target.Value, text) || tool.Kind == "shell" && c.hidesPlace(text)
		}) {
			return true
		}
	}
	if signIn(tool, effects, text) {
		return true
	}
	// Pharos knows the inputs of files, web and shell tools. Of all others it
	// only knows what the settings say. The calls of a sub-agent come one by one.
	foreign := tool.Kind == "mcp_tool" || tool.Kind == "function" || tool.Kind == "other" && unclear
	if !foreign && (!unclear || tool.Kind == "sub_agent") {
		return false
	}
	// Pharos cannot see what this action does, so its text has to be enough.
	return namesFolder.MatchString(text) || own.stopped(text) || anyConnector(func(c connector) bool { return c.switchesOff(text) }) || foreign && own.named(tool, changes)
}

func anyConnector(is func(connector) bool) bool {
	for _, c := range connectors {
		if is(c) {
			return true
		}
	}
	return false
}

func (own protection) below(place string) bool {
	return slices.ContainsFunc(slices.Concat(own.Folder, own.Program), func(mine string) bool { return paths.Inside(place, mine) })
}

// onlyAsks says whether every use of the program in this input is harmless.
func onlyAsks(input jsontext.Value) bool {
	uses := startsEdge.FindAllStringSubmatch(plain(input), -1)
	return len(uses) > 0 && !slices.ContainsFunc(uses, func(use []string) bool {
		return !slices.Contains(allowedForAgents, strings.ToLower(use[1]))
	})
}

// stopped says whether a command that stops programs could mean this one. It
// can name a program by a part, by a pattern, by its number or by its port.
func (own protection) stopped(text string) bool {
	if !stopsThings.MatchString(text) {
		return false
	}
	return slices.ContainsFunc(inWords.FindAllString(strings.ToLower(text), -1), func(word string) bool {
		word = strings.TrimSuffix(word, ".exe")
		if slices.Contains(own.numbers, word) || strings.Contains(word, "pharos") {
			return true
		}
		if strings.ContainsAny(word, "*?") {
			return strings.Trim(word, "*?.") != "" && paths.Match("/"+word, "/"+programName)
		}
		return len(word) > 2 && strings.Contains(programName, word)
	})
}

// named says whether a text in the input is a path to Pharos, or to a folder
// that holds it when the tool changes things.
func (own protection) named(tool contracts.Tool, changes bool) bool {
	cwd := ""
	if tool.Cwd != nil {
		cwd = *tool.Cwd
	}
	found, count := false, 0
	if err := eachString(tool.Input, func(text string) {
		if found || text == "" || len(text) > maxInputPath || count == maxInputs {
			return
		}
		count++
		if strings.ContainsAny(text, "*?[") && !strings.ContainsAny(text, `/\`) && !couldFit(text) {
			return // "How are you?" is no pattern for files
		}
		// A pattern can fit everything in the folder before its first sign.
		text, _, pattern := strings.Cut(strings.NewReplacer("*", "\x00", "?", "\x00", "[", "\x00").Replace(text), "\x00")
		if pattern {
			text = text[:strings.LastIndexAny(text, `/\`)+1]
		}
		if text == "" {
			text = "."
		}
		place, err := paths.Clean(text, cwd)
		if err != nil {
			return // not a path, or one that no tool could use
		}
		for _, form := range place.Both() {
			inside := func(mine string) bool { return paths.Inside(mine, form) }
			found = found || slices.ContainsFunc(own.Folder, inside) || changes && slices.ContainsFunc(own.Program, inside) ||
				(changes || pattern) && own.below(form)
		}
	}); err != nil {
		return true // it was checked as strict JSON before, so expect the worst
	}
	return found
}

// couldFit says whether a pattern without a folder could mean Pharos.
func couldFit(pattern string) bool {
	fits, err := path.Match(strings.ToLower(pattern), ".pharos")
	return fits || fitsNames.MatchString(pattern) || err != nil && !strings.ContainsAny(pattern, " \t\r\n")
}

// plain returns the texts of an input as somebody would read them. In JSON, a
// line break before "kill" looks like "nkill", and a dot can be "\u002e".
func plain(value jsontext.Value) string {
	var all strings.Builder
	if err := eachString(value, func(text string) { all.WriteString(text + "\n") }); err != nil {
		return string(value) // it was checked as strict JSON before, so this is only a safety net
	}
	return all.String()
}
