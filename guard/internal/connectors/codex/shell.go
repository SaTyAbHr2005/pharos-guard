package codex

import (
	"regexp"
	"slices"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/shell"
)

// On Windows, the model can choose the shell of each command: PowerShell, cmd
// or Bash. The hook does not say which one it is, and the same text can mean
// different things in them. Pharos reads PowerShell. When another shell could
// read the text differently, this wrapper makes sure that only PowerShell runs
// it. Bash and cmd refuse the whole text because of the first line. This was
// tested with 70 attempts to get around it (docs/connectors.md, section 4).
const (
	pinStart = "if($true){\n"
	pinEnd   = "\n}"
)

func pinned(command string) string {
	if sameEverywhere(command) {
		return command
	}
	return pinStart + command + pinEnd
}

func unpinned(command string) string {
	if inner, found := strings.CutPrefix(command, pinStart); found && strings.HasSuffix(inner, pinEnd) {
		return strings.TrimSuffix(inner, pinEnd)
	}
	return command
}

var (
	// Nothing here is a sign for one shell and plain text for another.
	plainText = regexp.MustCompile(`\A[A-Za-z0-9 _./:=,+@|>-]+\z`)
	verbNoun  = regexp.MustCompile(`\A[A-Za-z]+-[A-Za-z]+\z`)
	segments  = regexp.MustCompile(`[|;&\n]+`)
	// These do the same in each shell that knows them. A short name such as
	// sort or diff can be a cmdlet in PowerShell and a program in Bash.
	sameProgram = strings.Fields("cargo cat cd cp dir dotnet echo git go gradle ls make mkdir mv mvn node npm npx pip pnpm pwd py pytest python rg rm ruff type yarn")
)

// sameEverywhere is for the many simple commands. Without the wrapper, the
// person's own rules for them and Codex's questions stay as they are.
func sameEverywhere(command string) bool {
	if !plainText.MatchString(command) {
		return false
	}
	for _, part := range segments.Split(command, -1) {
		words := strings.Fields(part)
		// Bash and cmd have no command with a name such as Get-Content.
		if len(words) == 0 || !verbNoun.MatchString(words[0]) && !slices.Contains(sameProgram, words[0]) {
			return false
		}
	}
	return true
}

var (
	starters     = strings.Fields("command doas env exec nohup start sudo winpty")
	interpreters = regexp.MustCompile(`\A(?:bash|cmd|dash|fish|irb|ksh|lua|node|deno|bun|perl|php|powershell|pwsh|py|python[0-9.]*|ruby|sh|wsl|zsh)\z`)
	staysOpen    = regexp.MustCompile(`(?i)\A(?:-[a-z]*i|--interactive|/k|-noexit|-noe)\z`)
)

// waitsForInput says whether a command starts a shell or an interpreter that
// reads its commands from the keyboard. With a script or with text in its
// arguments it does not. What cannot be read is stopped by the analyser.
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
			for len(words) > 0 && strings.Contains(words[0].Text, "=") { // env A=1 bash
				words = words[1:]
			}
		}
		if len(words) == 0 || one.Piped || one.Input != nil || slices.ContainsFunc(one.Redirects, func(r shell.Redirect) bool { return !r.Write }) {
			return false // its input is known
		}
		name := strings.ToLower(words[0].Text)
		name = strings.TrimSuffix(name[strings.LastIndexAny(name, `/\`)+1:], ".exe")
		if !interpreters.MatchString(name) {
			return false
		}
		has := func(is func(string) bool) bool {
			return slices.ContainsFunc(words[1:], func(w shell.Word) bool { return is(w.Text) })
		}
		given := has(func(word string) bool {
			return !strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "/") || slices.Contains(onlyAsks, word)
		})
		return !given || has(staysOpen.MatchString)
	})
}

var onlyAsks = strings.Fields("-V --version -v --help -h")
