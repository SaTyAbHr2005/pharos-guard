// Package shell splits simple Bash and PowerShell command lines into commands.
// It reads text only and never runs anything.
package shell

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Word is one word of a command after quotes are removed.
type Word struct {
	Text    string
	Dynamic bool // a part is only known when the command runs, such as $FILE or $(date)
	Glob    bool // it has an unquoted *, ? or [
	Quoted  bool // it was quoted as a whole or in part
}

// Redirect sends the output of a command to a file, or reads its input from one.
type Redirect struct {
	Write  bool // false: the command reads this file
	Append bool
	Target Word
}

// Command is one simple command. Words[0] is the program.
type Command struct {
	Words     []Word
	Redirects []Redirect
	Piped     bool  // it reads the output of the command before it
	Input     *Word // text given on standard input, as in <<< or a here-document
}

const (
	maxText      = 64 << 10
	maxCommands  = 200
	maxWords     = 2000
	maxRedirects = 100
	maxDepth     = 8
	maxBraces    = 100
)

// No error repeats the text: it can hold secrets.
var (
	errEmpty     = errors.New("shell: there is no command")
	errSize      = errors.New("shell: the text is too long")
	errCharacter = errors.New("shell: a character is not allowed here")
	errLimit     = errors.New("shell: too many commands, words or redirects")
	errDepth     = errors.New("shell: nested too deep")
	errSyntax    = errors.New("shell: the syntax is wrong or not supported")
	errQuote     = errors.New("shell: a quote, bracket or here-document is not closed")
	errExpansion = errors.New("shell: this expansion is not supported")
	errAmbiguous = errors.New("shell: a quoted $ or ~ could be mistaken for a live one")
	errBrace     = errors.New("shell: these braces are not supported")
	errRedirect  = errors.New("shell: this redirect is not supported")
	errPipe      = errors.New("shell: this group or substitution in a pipe cannot be described")
	errVariable  = errors.New("shell: this variable can change what runs")
)

// check refuses text that no reader should start with.
func check(text string) error {
	if len(text) > maxText {
		return errSize
	}
	if !utf8.ValidString(text) {
		return errCharacter
	}
	for _, r := range text {
		if unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' {
			return errCharacter
		}
	}
	return nil
}

// source is the part that both readers share: the text, the position and the limits.
type source struct {
	s        string
	i        int
	depth    int
	commands int
	assigned bool      // an assignment without a command was read
	inner    []Command // commands found inside words, which run before the command that holds them
}

func (s *source) eof() bool { return s.i >= len(s.s) }

// peek returns 0 at the end. The text itself never holds a 0.
func (s *source) peek() byte {
	if s.eof() {
		return 0
	}
	return s.s[s.i]
}

func (s *source) has(prefix string) bool { return strings.HasPrefix(s.s[s.i:], prefix) }

// enter counts one level of nesting. The whole text is level 1.
func (s *source) enter() error {
	s.depth++
	if s.depth > maxDepth+1 {
		return errDepth
	}
	return nil
}

func (s *source) leave() { s.depth-- }

func (s *source) count() error {
	s.commands++
	if s.commands > maxCommands {
		return errLimit
	}
	return nil
}

// within runs read on another text, such as the body of a here-document.
func (s *source) within(text string, read func() error) error {
	outer, at := s.s, s.i
	s.s, s.i = text, 0
	err := read()
	s.s, s.i = outer, at
	return err
}

func (s *source) finish(out []Command) ([]Command, error) {
	if len(out) == 0 {
		if !s.assigned {
			return nil, errEmpty
		}
		return []Command{{Words: []Word{{Text: "true"}}}}, nil
	}
	return out, nil
}

// addRune adds one unquoted character. Unicode spaces are refused because shells and systems disagree about them.
func (s *source) addRune(w *word) error {
	r, size := utf8.DecodeRuneInString(s.s[s.i:])
	if r > 127 && unicode.IsSpace(r) {
		return errCharacter
	}
	w.add(s.s[s.i:s.i+size], false)
	s.i += size
	return nil
}

// word is a Word while it is being read.
type word struct {
	Word
	raw      string // as written
	text     []byte
	hidden   []int // places of $ and ~ that the shell takes literally
	marks    []int // places of unquoted { , }
	nameEnd  int   // where the text ended right after a $NAME
	nameMark bool  // a mark follows a $NAME directly
	unclear  bool
}

func (w *word) add(text string, quoted bool) {
	if text == "" {
		return
	}
	// "$HO"ME is not $HOME, but both would give the same text.
	if w.nameEnd > 0 && w.nameEnd == len(w.text) && isNameByte(text[0]) {
		w.unclear = true
	}
	if quoted {
		w.Quoted = true
		for i := range len(text) {
			if text[i] == '$' || text[i] == '~' {
				w.hidden = append(w.hidden, len(w.text)+i)
			}
		}
	}
	w.text = append(w.text, text...)
}

// addDollar adds a $ that starts no expansion.
func (w *word) addDollar() {
	w.hidden = append(w.hidden, len(w.text))
	w.add("$", false)
}

func (w *word) addDynamic(raw string, isName bool) {
	w.Dynamic = true
	w.add(raw, false)
	if isName {
		w.nameEnd = len(w.text)
	}
}

func (w *word) addMark(c string) {
	if w.nameEnd > 0 && w.nameEnd == len(w.text) {
		w.nameMark = true
	}
	w.marks = append(w.marks, len(w.text))
	w.add(c, false)
}

// Callers replace these variables themselves, so a literal one must never reach them.
var homeName = regexp.MustCompile(`(?i)^\$\{?(?:env:)?(?:HOME|USERPROFILE|HOMEDRIVE|HOMEPATH|PWD|OLDPWD|TMPDIR|TEMP|TMP)\b`)

// close sets the text. liveTilde matches the raw words in which a ~ at the start means the home folder.
func (w *word) close(raw string, liveTilde *regexp.Regexp) error {
	w.raw, w.Text = raw, string(w.text)
	if w.unclear || strings.HasPrefix(w.Text, "~") && !liveTilde.MatchString(raw) {
		return errAmbiguous
	}
	for _, at := range w.hidden {
		if w.text[at] == '~' && (at == 0 || w.text[at-1] == '=' || w.text[at-1] == ':') {
			return errAmbiguous
		}
		// Every name above is far shorter than this window.
		if w.text[at] == '$' && homeName.Match(w.text[at:min(at+32, len(w.text))]) {
			return errAmbiguous
		}
	}
	return nil
}

func isNameByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// Variables that change which program runs, what it loads, where it connects, or what a path means.
var runVariable = regexp.MustCompile(`^(?:` +
	`(?:LD|DYLD|BASH|PYTHON|NODE|NPM|PNPM|YARN|BUN|DENO|PIP|UV|POETRY|CONDA|GIT|SSH|GPG|PERL|RUBY|GEM|BUNDLE|JAVA|JDK|MAVEN|GRADLE|DOTNET|CORECLR|COR|MSBUILD|NUGET|GO|CGO|CARGO|RUST|RUSTC|RUSTUP|CMAKE|DOCKER|PS|XDG|COMP|LESS|MAN|CURL|WGET|PHP|LUA|R|TCL)(?:_.*)?` +
	`|(?:PYTHON|LESS|RUST|GO|PERL5|RUBY|PS|MAN|LUA)[A-Z0-9_]+` +
	`|.*_(?:PROXY|OPTIONS|OPTS|PRELOAD|PAGER|EDITOR|SHELL|COMMAND|ASKPASS|WRAPPER|RSH)` +
	`|.*PATH|PATHEXT|COMSPEC|ENV|IFS|FPATH|ZDOTDIR|SHELL|SHELLOPTS|PROMPT_COMMAND|GLOBIGNORE|EXECIGNORE|FIGNORE` +
	`|EDITOR|VISUAL|PAGER|BROWSER|MAKEFLAGS|MAKE|CC|CXX|LDFLAGS|CFLAGS|KUBECONFIG|WGETRC|INPUTRC|HOSTALIASES` +
	`|HOME|HOMEDRIVE|USERPROFILE|APPDATA|LOCALAPPDATA|PROGRAMDATA|SYSTEMROOT|WINDIR|PWD|OLDPWD|TMPDIR|TEMP|TMP` +
	`)$`)

// harmless variables have a name like a risky one, but only choose a mode or a
// target. Developers set them every day.
var harmless = regexp.MustCompile(`^(?:NODE_ENV|GOOS|GOARCH|GOARM|GOAMD64|GOMAXPROCS|GOGC|GOMEMLIMIT|CGO_ENABLED|RUST_BACKTRACE|RUST_LOG|CARGO_TERM_COLOR|PYTHONUNBUFFERED|PYTHONDONTWRITEBYTECODE|PYTHONIOENCODING|PYTHONUTF8|PYTHONHASHSEED|PIP_DISABLE_PIP_VERSION_CHECK|GIT_TERMINAL_PROMPT|DOCKER_BUILDKIT)$`)

// ChangesRun says whether an environment variable can change which program
// runs, what it loads or where it connects. It ignores upper and lower case,
// because environment names do so on Windows.
func ChangesRun(name string) bool {
	name = strings.ToUpper(name)
	return !harmless.MatchString(name) && runVariable.MatchString(name)
}
