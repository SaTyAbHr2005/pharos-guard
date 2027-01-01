package hooks

import (
	"regexp"
	"strings"
)

var simplePath = regexp.MustCompile(`\A[A-Za-z0-9_:\\./-]+\z`)

// CommandLine writes the start of a program for an agent that uses a shell.
// PowerShell only prints a quoted path that stands alone. The agent takes that
// for success, and nothing is protected. So it needs the & in front.
func CommandLine(program, ending, system string) string {
	switch {
	case system != "windows":
		return "'" + strings.ReplaceAll(program, "'", `'\''`) + "'" + ending
	case simplePath.MatchString(program):
		return program + ending
	}
	return "& '" + strings.ReplaceAll(program, "'", "''") + "'" + ending
}

// ProgramIn returns the program of Pharos in a command. Other tools can have a
// command with the same ending.
func ProgramIn(command, ending string) string {
	program := unquoted(command, ending)
	if !strings.HasPrefix(strings.ToLower(program[strings.LastIndexAny(program, `/\`)+1:]), "pharos-edge") {
		return ""
	}
	return program
}

func unquoted(command, ending string) string {
	program, found := strings.CutSuffix(command, ending)
	if !found {
		return ""
	}
	if inner, windows := strings.CutPrefix(program, "& '"); windows {
		return strings.ReplaceAll(strings.TrimSuffix(inner, "'"), "''", "'")
	}
	if inner, quoted := strings.CutPrefix(program, "'"); quoted {
		return strings.ReplaceAll(strings.TrimSuffix(inner, "'"), `'\''`, "'")
	}
	return program
}
