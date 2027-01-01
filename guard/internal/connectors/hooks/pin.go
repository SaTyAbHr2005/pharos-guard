package hooks

import "strings"

// On Windows, a command can go to PowerShell, cmd or Bash. In some agents the
// model chooses, in others a setting does. The hook does not say which one it is,
// and the same text can do different things in them. Even "git status" is not safe: cmd would start a
// git.cmd that lies in the project. So Pharos reads PowerShell, and this wrapper
// makes sure that only PowerShell runs it. Bash and cmd refuse the whole text
// because of the first line. This was tested with 70 attempts to get around it
// (docs/connectors.md, section 4).
const (
	pinStart = "if($true){\n"
	pinEnd   = "\n}"
)

// Pinned returns the command in this wrapper.
func Pinned(command string) string { return pinStart + command + pinEnd }

// Unpinned takes the wrapper off again.
func Unpinned(command string) string {
	if inner, found := strings.CutPrefix(command, pinStart); found && strings.HasSuffix(inner, pinEnd) {
		return strings.TrimSuffix(inner, pinEnd)
	}
	return command
}
