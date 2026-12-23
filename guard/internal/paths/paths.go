// Package paths gives every path and domain one fixed spelling, so that a rule
// about a place cannot be avoided by writing the place in another way.
package paths

import (
	"errors"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	onWindows = runtime.GOOS == "windows"
	onMac     = runtime.GOOS == "darwin"
	maxPoints = 8192 // the limit of a target value in the contract
)

var (
	errText      = errors.New("the path is empty, too long or has characters that are not allowed")
	errNoFolder  = errors.New("the path is relative and its folder is not known")
	errVariable  = errors.New("the path holds a variable, a command or another user's home folder")
	errDevice    = errors.New("the path names a device")
	errServer    = errors.New("the network path has no usable server and share")
	errAmbiguous = errors.New("programs would read the path as different places")
	errShortName = errors.New("the path has a short name that cannot be resolved")
)

var (
	home = regexp.MustCompile(`^(?:~|\$HOME|\$\{HOME\}|(?i:%USERPROFILE%|%HOMEDRIVE%%HOMEPATH%|\$env:USERPROFILE|\$env:HOME))(?:/|$)`)
	// A part that is only $NAME is a variable; $Recycle.Bin and a$b.txt are names.
	variable = regexp.MustCompile("%[A-Za-z_][^%]*%|\\$[{(]|(?i:\\$env:)|`|(?:^|/)\\$[A-Za-z0-9_]+(?:/|$)")
)

// Path is one path in the two forms that every rule is checked against.
type Path struct {
	Written  string // absolute and in the fixed spelling, links not followed
	Resolved string // the same with links and short names followed
}

// Both returns the forms without a repeat.
func (p Path) Both() []string {
	if p.Resolved == p.Written || p.Resolved == "" {
		return []string{p.Written}
	}
	return []string{p.Written, p.Resolved}
}

// Clean puts a path in the fixed spelling. An error means that the path cannot
// be resolved, so the action is unreadable. The error never repeats the path.
func Clean(written, cwd string) (Path, error) {
	if !allowed(written) || cwd != "" && !allowed(cwd) {
		return Path{}, errText
	}
	// An unusable folder matters only to a path that needs it.
	var base *place
	if cwd != "" {
		if folder, err := locate(cwd, nil, windowsFolder(cwd)); err == nil {
			base = &folder
		}
	}
	windows := windowsForm(written) || windowsFolder(cwd)
	real, err := locate(written, base, windows)
	if err != nil {
		return Path{}, err
	}
	result := Path{Written: real.text()}

	// Linux opens //home/x and c:/../x as ordinary paths, so a path that only
	// looks like Windows is checked in that reading too.
	if windows && !onWindows && !windowsFolder(cwd) && (base != nil || strings.HasPrefix(written, "/")) {
		if real, err = locate(written, base, false); err != nil {
			return Path{}, err
		}
	}
	if real.windows() == onWindows {
		real, err = resolve(real)
	} else if real.hasShortName(0) {
		err = errShortName
	}
	if err != nil {
		return Path{}, err
	}
	result.Resolved = real.text()
	if !allowed(result.Written) || !allowed(result.Resolved) {
		return Path{}, errText
	}
	return result, nil
}

func allowed(p string) bool {
	return p != "" && utf8.ValidString(p) && utf8.RuneCountInString(p) <= maxPoints &&
		!strings.ContainsFunc(p, unicode.IsControl)
}

// place is an absolute path in parts. The parts keep their case and their "..",
// because the disk needs both.
type place struct {
	root  string // "C:", "//server/share", or empty for the root of other systems
	parts []string
}

func (p place) windows() bool { return p.root != "" }
func (p place) network() bool { return strings.HasPrefix(p.root, "//") }

func (p place) text() string {
	parts := lexical(p.parts)
	if len(parts) == 0 && p.network() {
		return p.root
	}
	rest := "/" + strings.Join(parts, "/")
	if p.windows() || onMac {
		rest = lower(rest)
	}
	return p.root + rest
}

// hasShortName looks for names such as SALARI~1.CSV from the given part on.
func (p place) hasShortName(from int) bool {
	return p.windows() && slices.ContainsFunc(p.parts[from:], func(part string) bool {
		name, end, _ := strings.Cut(part, ".")
		_, number, found := strings.Cut(name, "~")
		return found && number != "" && strings.Trim(number, "0123456789") == "" &&
			utf8.RuneCountInString(name) <= 8 && utf8.RuneCountInString(end) <= 3
	})
}

// lower goes through upper case first, because Windows compares names in upper
// case: the two forms of the small sigma are one name there.
func lower(s string) string {
	return strings.Map(func(r rune) rune { return unicode.ToLower(unicode.ToUpper(r)) }, s)
}

func lexical(parts []string) []string {
	var kept []string
	for _, part := range parts {
		if part != ".." {
			kept = append(kept, part)
		} else if len(kept) > 0 {
			kept = kept[:len(kept)-1]
		}
	}
	return kept
}

func startsWithDrive(p string) bool {
	return len(p) >= 2 && p[1] == ':' && isLetter(p[:1])
}

func isLetter(s string) bool {
	return len(s) == 1 && (s[0]|0x20) >= 'a' && (s[0]|0x20) <= 'z'
}

// windowsForm says whether the text alone shows a Windows path.
func windowsForm(p string) bool {
	if startsWithDrive(p) || strings.HasPrefix(p, `\\`) {
		return true
	}
	if rest, ok := strings.CutPrefix(p, "//"); ok {
		server, share, _ := strings.Cut(rest, "/")
		return onWindows || server != "" && strings.Trim(share, "/") != ""
	}
	if !onWindows || !strings.HasPrefix(p, "/") {
		return false
	}
	parts, err := windowsParts(p)
	_, mounted := mount(lexical(parts))
	return err == nil && mounted
}

func windowsFolder(cwd string) bool {
	return windowsForm(cwd) || onWindows && !strings.HasPrefix(cwd, "/")
}

func locate(p string, base *place, windows bool) (place, error) {
	if windows {
		p = strings.ReplaceAll(p, `\`, "/")
	}
	if found := home.FindString(p); found != "" {
		if windows != onWindows {
			return place{}, errNoFolder
		}
		rest := "/" + p[len(found):]
		if variable.MatchString(rest) {
			return place{}, errVariable
		}
		folder, err := os.UserHomeDir()
		if err != nil {
			return place{}, errNoFolder
		}
		p, base = folder+rest, nil
	} else if variable.MatchString(p) || strings.HasPrefix(p, "~") && !strings.HasPrefix(p, "~$") {
		return place{}, errVariable
	}
	var found place
	var err error
	if windows {
		found, err = windowsPlace(p, base, true)
	} else {
		found, err = posixPlace(p, base)
		// In the root folder of Git Bash, c/x is on drive C.
		if full := "/" + strings.Join(lexical(found.parts), "/"); err == nil && onWindows && windowsForm(full) {
			found, err = windowsPlace(full, nil, true)
		}
	}
	if err == nil && found.ofProcess() {
		err = errAmbiguous
	}
	return found, err
}

// ofProcess finds /proc/self/cwd and the like. They lead to another place for
// the agent than for this program.
func (p place) ofProcess() bool {
	parts := lexical(p.parts)
	return len(parts) > 0 && strings.EqualFold(parts[0], "proc") && slices.ContainsFunc(parts, func(part string) bool {
		return strings.EqualFold(part, "cwd") || strings.EqualFold(part, "root")
	})
}

func posixPlace(p string, base *place) (place, error) {
	var parts []string
	if !strings.HasPrefix(p, "/") {
		if base == nil || base.windows() {
			return place{}, errNoFolder
		}
		parts = slices.Clone(base.parts)
	}
	for part := range strings.SplitSeq(p, "/") {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	return place{parts: parts}, nil
}

// windowsPlace reads a Windows path. typed is false for the target of a link,
// where the spellings of Git Bash, Cygwin and WSL have no meaning.
func windowsPlace(p string, base *place, typed bool) (place, error) {
	p = strings.ReplaceAll(p, `\`, "/")
	if rest, ok := strings.CutPrefix(p, "//"); ok {
		kind, after, _ := strings.Cut(rest, "/")
		if kind != "?" && kind != "." {
			return networkPlace(rest)
		}
		if name, tail, _ := strings.Cut(after, "/"); strings.EqualFold(name, "unc") {
			return networkPlace(tail)
		}
		// Without the slash, \\.\C: is the raw disk.
		if !startsWithDrive(after) || !strings.HasPrefix(after[2:], "/") {
			return place{}, errDevice
		}
		p = after
	}
	explicit := startsWithDrive(p)
	if explicit {
		root := strings.ToUpper(p[:2])
		p = p[2:]
		if strings.HasPrefix(p, "/") {
			base = &place{root: root}
		} else if base == nil || base.root != root {
			return place{}, errNoFolder
		}
	}
	parts, err := windowsParts(p)
	if err != nil {
		return place{}, err
	}
	absolute := strings.HasPrefix(p, "/")
	if absolute && typed && !explicit {
		if found, ok := mount(parts); ok {
			return found, sameInShell(found, parts)
		}
	}
	if base == nil || !base.windows() {
		return place{}, errNoFolder
	}
	if absolute {
		found := place{base.root, parts}
		if explicit || !typed {
			return found, nil
		}
		return found, sameInShell(found, parts)
	}
	found := place{base.root, slices.Concat(base.parts, parts)}
	if !typed || found.network() {
		return found, nil
	}
	return found, sameInShell(found, append([]string{found.root[:1]}, found.parts...))
}

// mount reads the names that Git Bash, Cygwin and WSL give to a drive.
func mount(parts []string) (place, bool) {
	at := 0
	if len(parts) > 2 && strings.EqualFold(parts[0], "proc") && strings.EqualFold(parts[1], "cygdrive") {
		at = 2
	} else if len(parts) > 1 && (strings.EqualFold(parts[0], "cygdrive") || strings.EqualFold(parts[0], "mnt")) {
		at = 1
	}
	if at >= len(parts) || !isLetter(parts[at]) {
		return place{}, false
	}
	return place{strings.ToUpper(parts[at]) + ":", parts[at+1:]}, true
}

// sameInShell refuses a path that climbs out of its drive into another one. In
// Git Bash ../../d/x leads from C:/work to D:/x, elsewhere to C:/d/x.
func sameInShell(found place, parts []string) error {
	if other, ok := mount(lexical(parts)); ok && other.text() != found.text() {
		return errAmbiguous
	}
	return nil
}

func windowsParts(p string) ([]string, error) {
	if strings.ContainsAny(p, `<>"|?*`) {
		return nil, errText
	}
	var parts []string
	for part := range strings.SplitSeq(p, "/") {
		if part == "" || part == "." {
			continue
		}
		if part != ".." {
			// Everything after a colon names a stream of the same file.
			name, _, _ := strings.Cut(part, ":")
			if part = strings.TrimRight(name, ". "); part == "" {
				return nil, errText
			}
		}
		parts = append(parts, part)
	}
	return parts, nil
}

// Match says whether a path in the fixed spelling fits a pattern from the settings.
func Match(pattern, path string) bool {
	if pattern == "" || path == "" {
		return false
	}
	pattern = strings.ReplaceAll(pattern, `\`, "/")
	if startsWithDrive(path) || strings.HasPrefix(path, "//") || onMac {
		pattern = lower(pattern)
		if startsWithDrive(pattern) {
			pattern = strings.ToUpper(pattern[:1]) + pattern[1:]
		}
	}
	return wild(matchParts(pattern), matchParts(path),
		func(part string) bool { return part == "**" },
		func(part, name string) bool {
			return wild([]rune(part), []rune(name),
				func(r rune) bool { return r == '*' },
				func(r, letter rune) bool { return r == '?' || r == letter })
		})
}

// matchParts keeps the start of a network path as a part of its own, so that
// /** does not reach the network.
func matchParts(p string) []string {
	first, rest, _ := strings.Cut(p, "/")
	if after, ok := strings.CutPrefix(p, "//"); ok {
		first, rest = "//", after
	}
	return append([]string{first}, slices.DeleteFunc(strings.Split(rest, "/"), func(part string) bool {
		return part == "" || part == "."
	})...)
}

// wild matches a list against a pattern. It only ever goes back to the last
// wildcard, so the time is at most the product of the two lengths.
func wild[T any](pattern, list []T, many func(T) bool, one func(T, T) bool) bool {
	p, star, from := 0, -1, 0
	for i := 0; i < len(list); {
		switch {
		case p < len(pattern) && many(pattern[p]):
			star, from = p, i
			p++
		case p < len(pattern) && one(pattern[p], list[i]):
			p++
			i++
		case star >= 0:
			from++
			p, i = star+1, from
		default:
			return false
		}
	}
	for p < len(pattern) && many(pattern[p]) {
		p++
	}
	return p == len(pattern)
}

// Inside says whether a path is the folder itself or something in it. Both are
// in the fixed spelling.
func Inside(folder, path string) bool {
	if folder == "" || strings.HasPrefix(path, "//") != strings.HasPrefix(folder, "//") {
		return false
	}
	return path == folder || strings.HasPrefix(path, strings.TrimSuffix(folder, "/")+"/")
}
