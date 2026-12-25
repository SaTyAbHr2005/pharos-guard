// Package shell splits Bash and PowerShell text into its commands. It reads
// text only and never runs anything.
//
// Both readers follow what variables hold, so that rm $X is read as rm src
// after X=src. A branch, a loop or a function adds the commands of every way
// that the shell could take. What cannot be known stays a dynamic word, and
// syntax that could hide something is an error.
package shell

import (
	"bytes"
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
	From    *Source
}

// Source says where the unknown part of a dynamic word comes from: it is one
// line, or one item, of what these commands print.
type Source struct {
	Mark     string // the unknown part as it stands in the text of the word
	Commands []Command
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
	Loose     bool  // Piped too, but from more than one command, or perhaps not at all
	Input     *Word // text given on standard input, as in <<< or a here-document
}

const (
	maxText      = 64 << 10
	maxCommands  = 400
	maxWords     = 2000
	maxRedirects = 100
	maxDepth     = 12
	maxDives     = 60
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
	dives    int
	steps    int
	loops    int             // that are being read, one in the other
	fixed    map[string]bool // see fix
	filled   int
	assigned bool      // an assignment without a command was read
	inner    []Command // commands found inside words, which run before the command that holds them

	env     *env
	events  []event     // assignments inside loops and functions, for the way out of them
	watched int         // how many loops and functions are open
	defined []*function // every function of the text
	calls   []*function // the ones that are being read right now
	wanted  string      // a variable with several values that the command at hand uses
	dry     bool        // only the end of this part is looked for, and its values do not matter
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
	return s.step() // a part in brackets can be read twice, so nesting multiplies
}

func (s *source) leave() { s.depth-- }

// dive counts the levels inside an expression. One pair of brackets makes
// several of them, so they have a wider limit of their own.
func (s *source) dive() error {
	s.dives++
	if s.dives > maxDives {
		return errDepth
	}
	return s.step()
}

func (s *source) rise() { s.dives-- }

// step counts one word or command, also when a loop is read again. It limits
// the time for the whole text. Words in loops in loops are read very often, and
// cost more, so that such a text is given up early and a long one is not.
func (s *source) step() error {
	s.steps += 1 + s.loops
	if s.steps > maxSteps {
		return errLimit
	}
	return nil
}

// assign sets a variable. Loops and functions remember it.
func (s *source) assign(name string, v value) {
	v = limited(v)
	if s.fixed[name] {
		v = value{}
	}
	s.env = s.env.set(name, v)
	if s.watched > 0 {
		s.events = append(s.events, event{name, v})
	}
}

// fix is for a variable that does not take every value, such as a read-only
// one. After the next change nothing is known about it.
func (s *source) fix(name string) {
	if s.fixed == nil {
		s.fixed = map[string]bool{}
	}
	s.fixed[name] = true
}

// forget is for commands that can set any variable.
func (s *source) forget() {
	if s.watched > 0 {
		for name := range s.env.vars {
			s.events = append(s.events, event{name, value{}})
		}
	}
	s.env = s.env.forget()
}

// hold looks up a variable that has to have one value. With several, the
// command is read once for each of them, see choices.
func (s *source) hold(name string) value {
	v := s.env.vars[name]
	if len(v.alts) > 1 {
		if s.wanted == "" {
			s.wanted = name
		}
		v.alts = v.alts[:1]
	}
	return v
}

// choices reads one command, and reads it again for every value that its variables can have.
func (s *source) choices(read func() ([]Command, error)) ([]Command, error) {
	at, before, wanted, inner := s.i, s.env, s.wanted, len(s.inner)
	defer func() { s.wanted = wanted }()
	s.wanted = ""
	out, err := read()
	if s.wanted == "" {
		return out, err
	}

	var all, found []Command
	var ends *env
	todo := []*env{}
	open := func(from *env) error {
		v := from.vars[s.wanted]
		if len(v.alts) < 2 { // it got its values while the command was read
			return errExpansion
		}
		for _, alt := range v.alts {
			only := v
			only.alts = [][]Word{alt}
			todo = append(todo, from.set(s.wanted, only))
		}
		return nil
	}
	if err := open(before); err != nil {
		return nil, err
	}
	for round := 0; len(todo) > 0; round++ {
		if round >= maxPicks {
			return nil, errLimit
		}
		one := todo[0]
		todo = todo[1:]
		s.i, s.env, s.inner, s.wanted = at, one, s.inner[:inner:inner], ""
		if out, err = read(); err != nil {
			return nil, err
		}
		if s.wanted != "" {
			if err := open(one); err != nil {
				return nil, err
			}
			continue
		}
		found = append(found, s.inner[inner:]...)
		all = append(all, out...)
		// A variable that this command did not set has all its values again.
		after := s.env
		for name, v := range before.vars {
			if len(v.alts) > 1 && after.vars[name].same(one.vars[name]) {
				after = after.set(name, v)
			}
		}
		ends = merge(ends, after)
	}
	s.inner, s.env = append(s.inner[:inner:inner], found...), ends
	return all, nil
}

// repeat reads the body of a loop until it is known what its variables can
// hold when a round starts, and returns the commands of the last time.
func (s *source) repeat(read func() ([]Command, error)) ([]Command, error) {
	at, inner := s.i, len(s.inner)
	s.watched++
	s.loops++
	defer func() { s.watched--; s.loops-- }()
	for pass := 1; ; pass++ {
		top, mark := s.env, len(s.events)
		s.i, s.inner = at, s.inner[:inner:inner]
		out, err := read()
		if err != nil {
			return nil, err
		}
		news := s.events[mark:]
		wide := merge(top, s.env).after(news)
		if s.dry || wide.same(top) {
			s.env = wide
			return out, nil
		}
		if pass >= maxPasses {
			for _, name := range names(news) {
				wide = wide.set(name, value{})
			}
		}
		if pass > 2*maxPasses {
			return nil, errLimit
		}
		s.env = wide
	}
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
	if len(out) > maxCommands {
		return nil, errLimit
	}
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
	whole    bool // Bash does not split values here, as in X=$Y and [[ $X ]]
	filled   bool // a value without quotes is in it, so it can become several words or none
}

// cut stands between two words that come from one value. Real text never holds a zero.
const cut = "\x00"

// fill adds the value of a variable or the known output of a command. With
// loose it stands without quotes, so Bash splits it and looks for file names.
func (s *source) fill(w *word, one Word, loose bool) error {
	if s.filled += len(one.Text); s.filled > maxFilled {
		return errLimit
	}
	quoted, text := w.Quoted, one.Text
	// $x with the value b behind it is ${x}b, not $xb.
	if at := bytes.LastIndexByte(w.text, '$'); text != "" && w.nameEnd > 0 && w.nameEnd == len(w.text) && at >= 0 && at+1 < len(w.text) && w.text[at+1] != '{' && isNameByte(text[0]) {
		name := string(w.text[at+1:])
		w.text = append(append(append(w.text[:at:at], "${"...), name...), '}')
		w.nameEnd = 0
		if w.From != nil && w.From.Mark == "$"+name {
			w.From = &Source{Mark: "${" + name + "}", Commands: w.From.Commands}
		}
	}
	w.Glob = w.Glob || one.Glob
	if loose {
		w.filled = true
		w.Glob = w.Glob || strings.ContainsAny(text, "*?[")
		if strings.ContainsAny(text, " \t\n") {
			fields := strings.Fields(text)
			lead, trail := strings.ContainsAny(text[:1], " \t\n"), strings.ContainsAny(text[len(text)-1:], " \t\n")
			text = strings.Join(fields, cut)
			if lead {
				text = cut + text
			}
			if trail && len(fields) > 0 {
				text += cut
			}
		}
	}
	if one.Dynamic { // only a $HOME or $PWD that the caller replaces
		w.Dynamic = true
		w.add(text, false)
	} else {
		w.add(text, true)
	}
	w.Quoted = quoted
	return nil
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
