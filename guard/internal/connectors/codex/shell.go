package codex

import (
	"regexp"
	"slices"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/shell"
)

// On Windows, the model can choose the shell of each command: PowerShell, cmd
// or Bash. The hook does not say which one it is, and the same text can do
// different things in them. Even "git status" is not safe: cmd would start a
// git.cmd that lies in the project. So Pharos reads PowerShell, and this wrapper
// makes sure that only PowerShell runs it. Bash and cmd refuse the whole text
// because of the first line. This was tested with 70 attempts to get around it
// (docs/connectors.md, section 4).
const (
	pinStart = "if($true){\n"
	pinEnd   = "\n}"
)

func pinned(command string) string { return pinStart + command + pinEnd }

func unpinned(command string) string {
	if inner, found := strings.CutPrefix(command, pinStart); found && strings.HasSuffix(inner, pinEnd) {
		return strings.TrimSuffix(inner, pinEnd)
	}
	return command
}

// starters start the program in their arguments.
var starters = strings.Fields("command doas env exec nice nohup setsid start stdbuf sudo time timeout winpty")

// programs lists shells and interpreters. The pattern fits the flags after which
// they run a given text or module and do not wait for the keyboard.
var programs = []struct{ names, text *regexp.Regexp }{
	{regexp.MustCompile(`\A(?:ba|da|fi|k|z)?sh\z`), regexp.MustCompile(`\A-[A-Za-z]*c\z`)},
	{regexp.MustCompile(`\A(?:py|pypy|python)[0-9.]*\z`), regexp.MustCompile(`\A-[A-Za-z]*[cm]\z`)},
	{regexp.MustCompile(`\A(?:powershell|pwsh)\z`), regexp.MustCompile(`(?i)\A-(?:c|command|cwa|commandwithargs|f|file|e|ec|enc|encodedcommand)\z`)},
	{regexp.MustCompile(`\Acmd\z`), regexp.MustCompile(`(?i)\A/c`)},
	{regexp.MustCompile(`\A(?:node|bun|deno)\z`), regexp.MustCompile(`\A(?:-e|-p|-pe|--eval|--print)\z`)},
	{regexp.MustCompile(`\A(?:irb|lua|perl|php|ruby|wsl)[0-9.]*\z`), regexp.MustCompile(`\A(?:-[A-Za-z]*[eEr]|--|--exec)\z`)},
}

var (
	notProgram  = regexp.MustCompile(`\A(?:-.*|.*=.*|[0-9.]+[smhd]?)\z`)
	staysOpen   = regexp.MustCompile(`\A(?:-i[A-Za-z]*|-[A-Za-z]+i|--interactive|(?i:/k.*|-noexit|-noe))\z`)
	onlyAsks    = strings.Fields("-V --version -v --help -h")
	loadsBefore = strings.Fields("-r --require --import --loader --rcfile --init-file")
)

// waitsForInput says whether a command starts a shell or an interpreter that
// reads its commands from the keyboard. When that is not clear, it does. What
// cannot be read at all is stopped by the analyser.
func waitsForInput(command string, powershell bool) bool {
	read := shell.Bash
	if powershell {
		read = shell.PowerShell
	}
	list, err := read(command)
	return err == nil && slices.ContainsFunc(list, func(one shell.Command) bool {
		words := one.Words
		for len(words) > 0 && slices.Contains(starters, strings.ToLower(words[0].Text)) {
			words = words[1:]
			for len(words) > 0 && notProgram.MatchString(words[0].Text) { // env -i A=1 bash
				words = words[1:]
			}
		}
		if len(words) == 0 || one.Piped || one.Input != nil || slices.ContainsFunc(one.Redirects, func(r shell.Redirect) bool { return !r.Write }) {
			return false // its input is known
		}
		name := strings.ToLower(words[0].Text)
		name = strings.TrimSuffix(name[strings.LastIndexAny(name, `/\`)+1:], ".exe")
		for _, program := range programs {
			if program.names.MatchString(name) {
				return waits(name, program.text, words[1:])
			}
		}
		return false
	})
}

// waits reads the program's own flags. What follows a script or a given text
// belongs to that one.
func waits(name string, text *regexp.Regexp, words []shell.Word) bool {
	for i, word := range words {
		flag := strings.HasPrefix(word.Text, "-") || strings.HasPrefix(word.Text, "+") || name == "cmd" && strings.HasPrefix(word.Text, "/")
		switch {
		case staysOpen.MatchString(word.Text) && name != "perl" && name != "ruby":
			return true
		case text.MatchString(word.Text), slices.Contains(onlyAsks, word.Text):
			return false
		case flag:
		case i == 0:
			return false
		case slices.Contains(loadsBefore, words[i-1].Text):
		case strings.ContainsAny(word.Text, `./\`):
			return false // a script. A word such as "ignore" belongs to the flag before it
		}
	}
	return true
}
