package shell

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Bash reads a Bash command line. An error means that it cannot be read safely.
func Bash(text string) ([]Command, error) {
	if err := check(text); err != nil {
		return nil, err
	}
	// Bash on Linux keeps a carriage return as a letter and Git Bash drops it.
	if strings.Contains(text, "\r") {
		return nil, errCharacter
	}
	b := &bash{source: source{s: text, env: start}}
	out, _, err := b.list()
	if err == nil {
		out, err = b.uncalled(out)
	}
	if err != nil {
		return nil, err
	}
	return b.finish(out)
}

type bash struct {
	source
	docs   []document // here-documents whose text starts after the next newline
	piped  bool       // the command being read gets its input from a pipe
	braces int
	stdin  *Source // what the pipe around this command brings
	taken  bool    // read used it
	sums   bool    // inside $(( )), where every value must be a number
	// The variables that the functions being read made local, the innermost last,
	// with the values that they had before.
	locals []local
	lent   map[string]bool // x=1 f gives x to a function, and a local x starts with it
}

type local struct {
	name string
	old  value
	// The name of the same note in the variables. There, after a choice, it is
	// only left when the variable is local on both ways.
	note string
}

type document struct {
	end    string
	quoted bool
	tabs   bool // <<- drops tabs at the start of each line
	piped  bool
	into   *Word
	env    *env // the values when the command was read
}

const bashEnds = " \t\n;&|()<>"

var (
	bashTilde  = regexp.MustCompile(`^~[A-Za-z0-9._+-]*(?:/|$)`)
	assignment = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)(\+?)=`)
	mayAssign  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:\+?=|\[)`)
	setsArray  = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)(\+?)=\(`)
	subscript  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\[`)
	number1    = regexp.MustCompile(`^[0-9]+$`)
	copiedFile = regexp.MustCompile(`^(?:[0-9]+-?|-)$`)
	bashOp     = regexp.MustCompile(`^([0-9]{0,4})(<<<|<<-|<<|<&|<>|<|&>>|&>|>>|>\||>&|>)`)
	docEnd     = regexp.MustCompile(`^[ \t]*(?:'([A-Za-z0-9_.-]+)'|"([A-Za-z0-9_.-]+)"|\\([A-Za-z0-9_.-]+)|([A-Za-z0-9_.-]+))`)
	forHead    = regexp.MustCompile(`^for[ \t]+([A-Za-z_][A-Za-z0-9_]*)(?:[ \t]+(in)(?:[ \t]|;|\n)|[ \t]*(?:;|\n|do[ \t\n]))`)
	forSums    = regexp.MustCompile(`^for[ \t]*\(\(`)
	defines    = regexp.MustCompile(`^(?:function[ \t]+([A-Za-z_][A-Za-z0-9_.:-]*)(?:[ \t]*\([ \t]*\))?|([A-Za-z_][A-Za-z0-9_.:-]*)[ \t]*\([ \t]*\))`)
	variable   = regexp.MustCompile(`^\$[A-Za-z_][A-Za-z0-9_]*`)
	parameter  = regexp.MustCompile(`^\$\{(#?)([A-Za-z_][A-Za-z0-9_]*|[0-9]+|[@*#?])(\[(?:[0-9]+|[@*])\])?`)
	slice      = regexp.MustCompile(`^:[ ]*(-?[0-9]+|[0-9]+)(?::([0-9]+))?\}`)
	anySlice   = regexp.MustCompile(`^:[0-9 :-]*\}`)
	defaults   = regexp.MustCompile(`^(?::[-+?=]|[-+?=]|##?|%%?|//?|\^\^?|,,?)`)
	// These evaluate their operands, and that can run a command hidden in a value.
	compares  = regexp.MustCompile(`^-(?:eq|ne|lt|le|gt|ge)$`)
	evaluates = regexp.MustCompile(`^-(?:v|R)$`)
	sumPart   = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*|0[xX][0-9A-Fa-f]+|[0-9]+(?:#[0-9A-Za-z]+)?|<<=|>>=|\*\*|\+\+|--|&&|\|\||[-+*/%&|^=!<>]=|<<|>>|\S`)
	sumWord   = regexp.MustCompile(`^[A-Za-z_]`)
	setsSum   = regexp.MustCompile(`^(?:[-+*/%&|^]|<<|>>)=$`)
	sequences = regexp.MustCompile(`^(?:(-?[0-9]{1,9})\.\.(-?[0-9]{1,9})(?:\.\.(-?[0-9]{1,9}))?|([A-Za-z])\.\.([A-Za-z]))$`)
	varName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	returns   = regexp.MustCompile(`\breturn\b`)
	alwaysSum = regexp.MustCompile(`^(?:RANDOM|SECONDS|LINENO|EPOCHSECONDS|UID|EUID|PPID|BASHPID|PIPESTATUS|OPTIND)$`)
)

var reserved = map[string]bool{
	"!": true, "time": true, "{": true, "}": true, "[[": true, "]]": true, "if": true, "then": true, "elif": true,
	"else": true, "fi": true, "for": true, "while": true, "until": true, "do": true, "done": true, "case": true,
	"esac": true, "select": true, "function": true, "coproc": true, "in": true,
}

// keyword returns the reserved word at this place, or "".
func (b *bash) keyword() string {
	rest := b.s[b.i:]
	if end := strings.IndexAny(rest, bashEnds); end >= 0 {
		rest = rest[:end]
	}
	if reserved[rest] {
		return rest
	}
	return ""
}

// list reads commands up to one of the closing words and returns the one it found.
func (b *bash) list(closers ...string) ([]Command, string, error) {
	if err := b.enter(); err != nil {
		return nil, "", err
	}
	inner, docs, piped := b.inner, b.docs, b.piped
	b.inner, b.docs, b.piped = nil, nil, false
	defer func() {
		b.leave()
		b.inner, b.docs, b.piped = inner, docs, piped
	}()

	var out []Command
	var works, fails *env // what is known when the command before && or || worked, and when it failed
	needed := byte(0)     // the sign of && or ||, which wait for their second command
	first := b.env
	for {
		if err := b.newlines(); err != nil {
			return nil, "", err
		}
		out, b.inner = append(out, b.inner...), nil
		end := b.keyword()
		if b.peek() == ')' {
			end = ")"
		} else if b.has(";;") || b.has(";&") {
			end = ";;"
		}
		if b.eof() || slices.Contains(closers, end) {
			if needed != 0 {
				return nil, "", errSyntax
			}
			if len(b.docs) > 0 || b.eof() && len(closers) > 0 {
				return nil, "", errQuote
			}
			b.i += len(end)
			return out, end, nil
		}
		switch {
		case needed == 0:
			first = b.env
		case needed == '&' && works != nil:
			b.env = works
		case needed == '|' && fails != nil:
			b.env = fails
		}
		commands, sure, err := b.pipeline()
		if err != nil {
			return nil, "", err
		}
		sure = sure && len(commands) == 0 && len(b.inner) == 0
		out, b.inner = append(append(out, b.inner...), commands...), nil
		failed := b.env
		if sure { // X=1 cannot fail
			failed = nil
		}
		switch needed {
		case 0:
			works, fails = b.env, failed
		case '&':
			works, fails = b.env, merge(fails, failed)
		case '|':
			works, fails = merge(works, b.env), failed
		}
		b.blanks()
		needed = 0
		switch {
		case b.has("&&"), b.has("||"):
			needed = b.peek()
			b.i += 2
			continue
		case b.has("&\\\n"):
			return nil, "", errSyntax // it could join up as && or &>
		case b.has(";;"), b.has(";&"):
		case b.peek() == ';':
			b.i++
		case b.peek() == '&':
			b.i++
			works = merge(first, works) // a shell of its own
		case b.eof(), b.peek() == '\n', b.peek() == ')':
		default:
			return nil, "", errSyntax
		}
		b.env = merge(works, fails)
	}
}

// chain reads one list after the other, each up to its own closing word.
func (b *bash) chain(closers ...string) ([]Command, error) {
	var out []Command
	for _, closer := range closers {
		part, _, err := b.list(closer)
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
	}
	return out, nil
}

// alone reads commands in a shell of their own, which keeps its variables to itself.
func (b *bash) alone(closers ...string) ([]Command, error) {
	before := b.env
	defer func() { b.env = before }()
	return b.chain(closers...)
}

// blanks skips spaces, comments and joined lines, but no newline.
func (b *bash) blanks() {
	for {
		switch {
		case b.peek() == ' ', b.peek() == '\t':
			b.i++
		case b.has("\\\n"):
			b.i += 2
		case b.peek() == '#':
			for !b.eof() && b.peek() != '\n' {
				b.i++
			}
		default:
			return
		}
	}
}

// newlines also skips newlines, and reads the here-documents that start after them.
func (b *bash) newlines() error {
	for {
		b.blanks()
		if b.peek() != '\n' {
			return nil
		}
		b.i++
		docs := b.docs
		b.docs = nil
		for _, doc := range docs {
			if err := b.document(doc); err != nil {
				return err
			}
		}
	}
}

func (b *bash) document(doc document) error {
	var body strings.Builder
	for {
		if b.eof() {
			return errQuote
		}
		line, _, _ := strings.Cut(b.s[b.i:], "\n")
		b.i = min(b.i+len(line)+1, len(b.s))
		if doc.tabs {
			line = strings.TrimLeft(line, "\t")
		}
		if line == doc.end {
			break
		}
		// A joined line can hide the end of the document.
		if !doc.quoted && strings.HasSuffix(line, `\`) {
			return errSyntax
		}
		body.WriteString(line + "\n")
	}
	if doc.quoted {
		*doc.into = Word{Text: body.String(), Quoted: true}
		return nil
	}
	w, before, now := &word{}, len(b.inner), b.env
	b.env = doc.env.drop(func(v value) bool { return len(v.alts) > 1 })
	err := b.within(body.String(), func() error { return b.double(w, 0) })
	b.env = now
	if err != nil {
		return err
	}
	if doc.piped {
		piped(b.inner[before:], true)
	}
	*doc.into = Word{Text: strings.ReplaceAll(string(w.text), cut, " "), Dynamic: w.Dynamic}
	return nil
}

// pipeline also says whether the commands are written without !, which turns
// worked and failed around.
func (b *bash) pipeline() ([]Command, bool, error) {
	sure := true
	for kw := b.keyword(); kw == "!" || kw == "time"; kw = b.keyword() {
		b.i += len(kw)
		if b.peek() == '(' {
			return nil, false, errSyntax
		}
		b.blanks()
		if kw == "!" {
			sure = false
		}
		if kw == "time" && b.peek() == '-' {
			if !b.has("-p ") {
				return nil, false, errSyntax
			}
			b.i += 3
			b.blanks()
		}
	}
	var out []Command
	before, ends, stdin := b.env, b.env, b.stdin
	defer func() { b.stdin = stdin }()
	last := 1
	for n := 0; ; n++ {
		b.blanks()
		inner := len(b.inner)
		if b.piped = n > 0; b.piped {
			b.env = before // each part is a shell of its own
			b.stdin = &Source{Commands: slices.Clip(out)}
			if len(out) == 0 {
				b.stdin = nil
			}
		}
		commands, err := b.command()
		b.piped = false
		if err != nil {
			return nil, false, err
		}
		b.blanks()
		more := b.peek() == '|' && !b.has("||")
		if n > 0 {
			piped(commands, len(commands) != 1 || last != 1)
			// A substitution after the first | also reads from the pipe.
			piped(b.inner[inner:], true)
		}
		last = len(commands)
		out = append(out, commands...)
		if n == 0 && !more {
			return out, sure, nil
		}
		// In some shells the last part of a pipe changes the variables of the shell itself.
		ends = merge(ends, b.env)
		if !more {
			b.env = ends
			return out, false, nil
		}
		b.i++
		if b.peek() == '&' {
			b.i++
		}
		if err := b.newlines(); err != nil {
			return nil, false, err
		}
	}
}

func (b *bash) command() ([]Command, error) {
	docs, rounds := len(b.docs), 0
	out, err := b.choices(func() ([]Command, error) {
		rounds++
		b.docs = b.docs[:docs]
		return b.oneCommand()
	})
	if err == nil && rounds > 1 && len(b.docs) > docs {
		err = errExpansion // the here-document stands there once and would be read several times
	}
	return out, err
}

func (b *bash) oneCommand() ([]Command, error) {
	at, before, inner, stdin, taken := b.i, b.env, len(b.inner), b.stdin, b.taken
	b.taken = false
	defer func() { b.taken = b.taken || taken }()
	out, group, simple, err := b.compound()
	if err != nil || simple {
		return out, err
	}
	reads := group.Input != nil || slices.ContainsFunc(group.Redirects, func(r Redirect) bool { return !r.Write })
	if reads && b.taken && stdin != nil {
		// Its input comes from the redirect and not from the pipe around it.
		b.i, b.env, b.inner, b.stdin = at, before, b.inner[:inner:inner], nil
		defer func() { b.stdin = stdin }()
		if out, group, _, err = b.compound(); err != nil {
			return nil, err
		}
	}
	if group.Redirects != nil || group.Input != nil {
		out = spread(out, group)
	}
	return out, nil
}

// compound reads a command that can hold others, with the redirects behind it.
func (b *bash) compound() (out []Command, group Command, simple bool, err error) {
	switch kw := b.keyword(); {
	case b.has("(("):
		var sum string
		b.i += 2
		if sum, err = b.sum(); err == nil {
			err = b.count(sum)
		}
		out = []Command{{Words: []Word{{Text: "true"}}}}
	case b.peek() == '(':
		if b.has("(\\\n") {
			return nil, group, false, errSyntax
		}
		b.i++
		out, err = b.alone(")")
	case kw == "{":
		b.i++
		out, err = b.chain("}")
	case kw == "if":
		b.i += len(kw)
		out, err = b.conditional()
	case kw == "while", kw == "until":
		b.i += len(kw)
		out, err = b.repeat(func() ([]Command, error) { return b.chain("do", "done") })
	case kw == "for", forSums.MatchString(b.s[b.i:]):
		out, err = b.loop()
	case kw == "case":
		b.i += len(kw)
		out, err = b.cases()
	case kw == "[[":
		out, err = b.test()
	default:
		out, err = b.simple()
		return out, group, true, err
	}
	if err != nil {
		return nil, group, false, err
	}

	// A redirect after a group counts for every command in it.
	for {
		b.blanks()
		found, err := b.redirect(&group)
		if err != nil {
			return nil, group, false, err
		}
		if !found {
			return out, group, false, nil
		}
	}
}

func (b *bash) conditional() ([]Command, error) {
	out, err := b.chain("then")
	if err != nil {
		return nil, err
	}
	var ends *env
	for {
		asked := b.env
		part, end, err := b.list("elif", "else", "fi")
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
		ends = merge(ends, b.env)
		b.env = asked
		if end == "fi" {
			b.env = merge(ends, asked) // no part has to run
			return out, nil
		}
		next := "then"
		if end == "else" {
			next = "fi"
		}
		if part, err = b.chain(next); err != nil {
			return nil, err
		}
		out = append(out, part...)
		if end == "else" {
			b.env = merge(ends, b.env)
			return out, nil
		}
	}
}

// cases reads case ... esac. Every part may run.
func (b *bash) cases() ([]Command, error) {
	b.blanks()
	if _, err := b.word(true); err != nil {
		return nil, err
	}
	if err := b.newlines(); err != nil {
		return nil, err
	}
	if b.keyword() != "in" {
		return nil, errSyntax
	}
	b.i += len("in")
	var out []Command
	asked, always := b.env, false
	var ends *env
	leave := func() {
		if b.env = ends; !always {
			b.env = merge(ends, asked)
		}
	}
	for {
		if err := b.newlines(); err != nil {
			return nil, err
		}
		if b.keyword() == "esac" {
			b.i += len("esac")
			leave()
			return out, nil
		}
		if b.peek() == '(' {
			b.i++
		}
		for {
			b.blanks()
			w, err := b.word(true)
			if err != nil {
				return nil, err
			}
			if w.raw == "*" { // one of the parts always runs
				always = true
			}
			b.blanks()
			c := b.peek()
			b.i++
			if c == ')' {
				break
			}
			if c != '|' {
				return nil, errSyntax
			}
		}
		part, end, err := b.list(";;", "esac")
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
		ends = merge(ends, b.env)
		b.env = asked
		if end == "esac" {
			leave()
			return out, nil
		}
		if strings.HasSuffix(b.s[:b.i], ";&") || b.peek() == '&' { // the next part runs too
			b.env = merge(ends, asked)
			if b.peek() == '&' {
				b.i++
			}
		}
	}
}

func (b *bash) loop() ([]Command, error) {
	if head := forSums.FindString(b.s[b.i:]); head != "" {
		b.i += len(head)
		return b.countingLoop()
	}
	head := forHead.FindStringSubmatch(b.s[b.i:])
	if head == nil {
		return nil, errSyntax
	}
	name := head[1]
	if ChangesRun(name) {
		return nil, errVariable
	}
	var rounds []value
	if head[2] == "" { // for x; do reads the arguments
		b.i += strings.Index(head[0], name) + len(name)
		rounds = b.rounds(b.env.args)
	} else {
		b.i += strings.Index(head[0][len("for"):], name) + len("for") + len(name)
		b.blanks()
		b.i += len("in")
		for n := 0; ; n++ {
			b.blanks()
			if b.peek() == ';' || b.peek() == '\n' {
				break
			}
			if n >= maxWords {
				return nil, errLimit
			}
			w, err := b.word(false)
			if err != nil {
				return nil, err
			}
			words, err := b.expand(w)
			if err != nil {
				return nil, err
			}
			for _, one := range words {
				rounds = append(rounds, valueOf(one))
			}
		}
	}
	b.blanks()
	if b.peek() == ';' {
		b.i++
	}
	if err := b.newlines(); err != nil {
		return nil, err
	}
	if b.keyword() != "do" {
		return nil, errSyntax
	}
	b.i += len("do")
	if b.dry {
		rounds = nil
	}
	return b.each(name, rounds, func() ([]Command, error) { return b.chain("done") })
}

// rounds turns a list into the values that a loop goes through.
func (s *source) rounds(v value) []value {
	if v.from != nil {
		return []value{v}
	}
	var list []value
	for _, alt := range v.alts {
		for _, w := range alt {
			list = append(list, valueOf(w))
		}
	}
	return list
}

// each reads the body of a loop once for every value. With too many values it
// is read once, and only what they have in common is known.
func (s *source) each(name string, rounds []value, body func() ([]Command, error)) ([]Command, error) {
	last := value{}
	for i, v := range rounds {
		if i == 0 {
			last = v
		} else {
			last = join(last, v)
		}
	}
	if len(rounds) == 0 || len(rounds) > maxRounds {
		if len(rounds) > 0 && !slices.ContainsFunc(rounds, func(v value) bool { return !v.numeric() }) {
			last = number()
		}
		rounds = []value{last}
	}
	at := s.i
	out, err := s.repeat(func() ([]Command, error) {
		var out []Command
		top, mark := s.env, len(s.events)
		for _, v := range rounds {
			// Each round starts with what is true for every round.
			top, mark = top.after(s.events[mark:]), len(s.events)
			s.i, s.env = at, top
			s.assign(name, v)
			part, err := body()
			if err != nil {
				return nil, err
			}
			if out = append(out, part...); len(out) > maxCommands {
				return nil, errLimit // finish would refuse it anyway
			}
		}
		return out, nil
	})
	if err == nil {
		if s.fixed[name] {
			last = value{}
		}
		s.env = s.env.set(name, last)
	}
	return out, err
}

// valueOf is what a variable holds after it got this word.
func valueOf(w Word) value {
	w.Quoted = false
	switch {
	case !w.Dynamic, homeValue.MatchString(w.Text):
		w.From = nil
		return one(w)
	case w.From != nil && w.Text == w.From.Mark:
		return value{from: w.From}
	}
	return value{}
}

// countingLoop reads for ((a; b; c)).
func (b *bash) countingLoop() ([]Command, error) {
	head, err := b.sum()
	if err != nil {
		return nil, err
	}
	parts := strings.Split(head, ";")
	if len(parts) != 3 {
		return nil, errSyntax
	}
	b.blanks()
	if b.peek() == ';' {
		b.i++
	}
	if err := b.newlines(); err != nil {
		return nil, err
	}
	if b.keyword() != "do" {
		return nil, errSyntax
	}
	b.i += len("do")
	if err := b.count(parts[0]); err != nil {
		return nil, err
	}
	return b.repeat(func() ([]Command, error) {
		if err := b.count(parts[1]); err != nil {
			return nil, err
		}
		out, err := b.chain("done")
		if err != nil {
			return nil, err
		}
		return out, b.count(parts[2])
	})
}

// test reads [[ ... ]] as one command.
func (b *bash) test() ([]Command, error) {
	b.i += len("[[")
	out := Command{Words: []Word{{Text: "[["}}}
	compared := false // the word before compares numbers
	for {
		b.blanks()
		for b.peek() == '\n' && len(b.docs) == 0 {
			b.i++
			b.blanks()
		}
		if b.has("&&") || b.has("||") {
			b.i += 2
			continue
		}
		before := out.Words[len(out.Words)-1]
		if before.Text == "=~" && !before.Quoted {
			w, err := b.pattern()
			if err != nil {
				return nil, err
			}
			out.Words = append(out.Words, w)
			continue
		}
		w, err := b.word(true)
		if err != nil {
			return nil, err
		}
		if w.raw == "]]" {
			return []Command{out}, b.step()
		}
		if evaluates.MatchString(w.Text) {
			return nil, errExpansion
		}
		sums := compares.MatchString(w.Text)
		if (sums && !b.isCount(before) || compared && !b.isCount(w.Word)) && !b.dry {
			return nil, errExpansion
		}
		compared = sums
		if out.Words = append(out.Words, w.Word); len(out.Words) > maxWords {
			return nil, errLimit
		}
	}
}

// isCount says whether [[ -eq ]] can only find a number in a word.
func (b *bash) isCount(w Word) bool {
	return isNumber(w) || !w.Dynamic && varName.MatchString(w.Text) && (b.env.vars[w.Text].numeric() || alwaysSum.MatchString(w.Text))
}

// pattern reads the regular expression after =~, in which brackets are plain signs.
func (b *bash) pattern() (Word, error) {
	w, depth := &word{whole: true}, 0
	for !b.eof() {
		c := b.peek()
		if depth == 0 && strings.IndexByte(" \t\n", c) >= 0 {
			break
		}
		var err error
		switch c {
		case '(':
			depth++
			w.add("(", false)
			b.i++
		case ')':
			depth--
			w.add(")", false)
			b.i++
		case '\\':
			if b.i+1 >= len(b.s) {
				return Word{}, errQuote
			}
			w.add(b.s[b.i:b.i+2], true)
			b.i += 2
		case '\'', '"', '`', '<', '>', ';', '&':
			return Word{}, errExpansion
		case '$':
			err = b.dollar(w, true)
		default:
			w.add(b.s[b.i:b.i+1], false)
			b.i++
		}
		if err != nil {
			return Word{}, err
		}
		if depth < 0 {
			return Word{}, errSyntax
		}
	}
	if len(w.text) == 0 || depth != 0 {
		return Word{}, errSyntax
	}
	return Word{Text: string(w.text), Dynamic: w.Dynamic, Quoted: true}, b.step()
}

// definition reads a function. Its body is only looked through here, and read when it is called.
func (b *bash) definition(head []string) error {
	name := head[1] + head[2]
	if reserved[name] {
		return errSyntax
	}
	b.i += len(head[0])
	if len(b.docs) > 0 {
		return errSyntax
	}
	if err := b.newlines(); err != nil {
		return err
	}
	if kw := b.keyword(); b.peek() != '(' && !slices.Contains([]string{"{", "if", "while", "until", "for", "case", "[["}, kw) {
		return errSyntax
	}
	at, before, inner, dry, stdin := b.i, b.env, b.inner, b.dry, b.stdin
	b.env, b.dry, b.stdin = &env{}, true, nil
	_, err := b.command()
	b.env, b.inner, b.dry, b.stdin = before, inner, dry, stdin
	if err != nil {
		return err
	}
	if len(b.docs) > 0 {
		return errSyntax
	}
	b.assigned = true
	if !dry {
		b.env = b.env.define(name, b.function(b.s[at:b.i]))
	}
	return nil
}

// function returns the function with this body. A loop reads the same one again.
func (s *source) function(body string) *function {
	for _, f := range s.defined {
		if f.body == body {
			return f
		}
	}
	f := &function{body: body}
	s.defined = append(s.defined, f)
	return f
}

// call reads the body of a function with its arguments.
func (b *bash) call(f *function, args value) ([]Command, error) {
	if slices.Contains(b.calls, f) {
		return nil, errDepth // it calls itself
	}
	if err := b.enter(); err != nil {
		return nil, err
	}
	calls, locals, docs, before, mark := b.calls, len(b.locals), b.docs, b.env, len(b.events)
	b.calls, b.docs = append(slices.Clip(calls), f), nil
	b.watched++
	f.called = true
	inside := *b.env
	inside.args = args
	b.env = &inside
	var out []Command
	err := b.within(f.body, func() error {
		var err error
		out, err = b.command()
		return err
	})
	if returns.MatchString(f.body) {
		b.env = b.env.after(b.events[mark:])
	}
	// What was there before comes back. When the line with local can be one that
	// did not run, the value now counts too.
	mine, last := slices.Clone(b.locals[locals:]), b.env
	b.locals = b.locals[:locals]
	for _, one := range mine {
		old, sure := last.vars[one.note]
		if !sure || returns.MatchString(f.body) {
			if old = one.old; inFolder(old) { // there can be a cd in between
				old = value{}
			}
			old = join(old, b.env.vars[one.name])
		}
		b.assign(one.name, old)
	}
	for _, one := range mine {
		b.env = b.env.unset(one.note)
	}
	outside := *b.env
	outside.args = before.args
	b.env = &outside
	b.leave()
	b.watched--
	b.calls, b.docs = calls, docs
	return out, err
}

// uncalled adds the functions that nothing calls by name. Another shell can still call them.
func (b *bash) uncalled(out []Command) ([]Command, error) {
	for i := 0; i < len(b.defined); i++ {
		if b.defined[i].called && !b.defined[i].shared {
			continue
		}
		b.env, b.stdin, b.inner = &env{funcs: b.env.funcs, perhaps: b.env.perhaps}, nil, nil
		commands, err := b.call(b.defined[i], value{})
		if err != nil {
			return nil, err
		}
		out = append(append(out, b.inner...), commands...)
	}
	return out, nil
}

func (b *bash) simple() ([]Command, error) {
	if head := defines.FindStringSubmatch(b.s[b.i:]); head != nil {
		return nil, b.definition(head)
	}
	var out Command
	before := b.env
	assigned, separator := false, false
	var own *env // with the assignments in front of the command
	var set []string
	for {
		b.blanks()
		c := b.peek()
		if b.eof() || c == '\n' || c == ';' || c == '|' || c == ')' || c == '&' && !b.has("&>") {
			break
		}
		found, err := b.redirect(&out)
		if err != nil {
			return nil, err
		}
		if found {
			continue
		}
		sets := mayAssign.MatchString(b.s[b.i:]) && (len(out.Words) == 0 || declares(out.Words))
		if len(out.Words) == 0 && !sets && own == nil {
			own, b.env = b.env, before // the words of the command do not see them
		}
		if array := setsArray.FindStringSubmatch(b.s[b.i:]); array != nil && sets {
			if err := b.array(array); err != nil {
				return nil, err
			}
			if len(out.Words) > 0 {
				out.Words = append(out.Words, Word{Text: array[1]})
			}
			assigned = true
			continue
		}
		w, err := b.word(sets)
		if err != nil {
			return nil, err
		}
		if len(out.Words) == 0 {
			if name := assignment.FindStringSubmatch(w.raw); name != nil {
				if !sets {
					return nil, errSyntax
				}
				assigned = true
				if name[1] == "IFS" {
					separator = true
					continue
				}
				if ChangesRun(name[1]) {
					return nil, errVariable
				}
				b.assign(name[1], b.assignedTo(name, w.Word, w.raw))
				set = append(set, name[1])
				continue
			}
			// time is a normal program here: after a pipe or an assignment.
			if reserved[w.raw] && w.raw != "time" || subscript.MatchString(w.raw) {
				return nil, errSyntax
			}
		}
		words, err := b.expand(w)
		if err != nil {
			return nil, err
		}
		if out.Words = append(out.Words, words...); len(out.Words) > maxWords {
			return nil, errLimit
		}
	}
	// IFS= read changes how one line is split, and nothing after it.
	if separator && (len(out.Words) == 0 || out.Words[0].Text != "read") {
		return nil, errVariable
	}
	if len(out.Words) == 0 {
		if own != nil { // the command was an empty value
			b.env = own
		}
		if out.Redirects == nil && out.Input == nil {
			if !assigned && own == nil {
				return nil, errSyntax
			}
			b.assigned = true
			return nil, nil
		}
		// A redirect without a command still creates or empties the file.
		out.Words = []Word{{Text: "true"}}
	}
	if err := b.step(); err != nil {
		return nil, err
	}
	return b.builtins(out, before, own, set)
}

func declares(words []Word) bool {
	return !words[0].Dynamic && slices.Contains([]string{"export", "declare", "typeset", "local", "readonly"}, words[0].Text)
}

// assignedTo is the value that NAME=word or NAME+=word gives.
func (b *bash) assignedTo(name []string, w Word, raw string) value {
	w.Text = strings.TrimPrefix(w.Text, name[0])
	w.Quoted = false
	if strings.HasPrefix(w.Text, "~") {
		if !strings.HasPrefix(raw, name[0]+"~") || w.Dynamic || len(w.Text) > 1 && w.Text[1] != '/' {
			return value{}
		}
		w.Text, w.Dynamic = "$HOME"+w.Text[1:], true
	}
	if w.From != nil && !strings.HasSuffix(raw, w.Text) {
		w.From = nil
	}
	v := valueOf(w)
	if name[2] == "" {
		return v
	}
	old := b.hold(name[1])
	a, there := old.single()
	z, known := v.single()
	if !there || !known || old.list || z.Dynamic {
		return value{}
	}
	a.Text += z.Text
	a.Glob = a.Glob || z.Glob
	return valueOf(a)
}

// array reads NAME=(one two).
func (b *bash) array(head []string) error {
	if ChangesRun(head[1]) {
		return errVariable
	}
	b.i += len(head[0])
	list, known := []Word{}, true
	for {
		if err := b.newlines(); err != nil {
			return err
		}
		if b.eof() {
			return errQuote
		}
		if b.peek() == ')' {
			b.i++
			break
		}
		if subscript.MatchString(b.s[b.i:]) || b.peek() == '[' {
			return errSyntax
		}
		w, err := b.word(false)
		if err != nil {
			return err
		}
		words, err := b.expand(w)
		if err != nil {
			return err
		}
		for _, one := range words {
			v := valueOf(one)
			item, plain := v.single()
			known = known && plain
			list = append(list, item)
		}
		if len(list) > maxValues {
			return errLimit
		}
	}
	v := value{alts: [][]Word{list}, list: true}
	if head[2] != "" {
		old := b.hold(head[1])
		if known = known && old.known() && old.list; known {
			v.alts[0] = append(slices.Clone(old.alts[0]), list...)
		}
	}
	if !known {
		v = value{}
	}
	b.assign(head[1], v)
	return nil
}

// builtins follows the commands that belong to the shell itself: calls of
// functions, and commands that set variables.
func (b *bash) builtins(out Command, before, own *env, set []string) ([]Command, error) {
	words := out.Words
	plainWords := !slices.ContainsFunc(words, func(w Word) bool { return w.Dynamic })
	name := words[0].Text
	if words[0].Dynamic || b.dry {
		return []Command{out}, nil
	}
	bodies := b.env.funcs[name]
	if len(bodies) > 0 || name == "eval" && plainWords && len(words) > 1 {
		perhaps := name != "eval" && b.env.perhaps[name]
		without := b.env
		b.env = own
		calls := []func() ([]Command, error){}
		if len(bodies) == 0 {
			calls = append(calls, func() ([]Command, error) { return b.eval(words[1:]) })
		}
		for _, f := range bodies {
			args := value{alts: [][]Word{slices.Clone(words[1:])}, list: true}
			calls = append(calls, func() ([]Command, error) { return b.call(f, args) })
		}
		var all []Command
		var ends *env
		if perhaps {
			all, ends = []Command{out}, without
		}
		for _, one := range set {
			if b.lent == nil {
				b.lent = map[string]bool{}
			}
			b.lent[one] = true
		}
		for _, call := range calls {
			b.env = own
			found, err := call()
			if err != nil {
				return nil, err
			}
			all, ends = append(all, found...), merge(ends, b.env)
		}
		for _, one := range set { // X=1 f sets it for the call only
			ends = ends.set(one, before.vars[one])
		}
		b.env = ends
		if out.Redirects != nil || out.Input != nil {
			all = spread(all, out)
		}
		b.assigned = true
		return all, nil
	}
	for len(words) > 1 && (words[0].Text == "command" || words[0].Text == "builtin") {
		rest := words[1:]
		for len(rest) > 1 && len(rest[0].Text) > 1 && strings.Trim(rest[0].Text[1:], "p") == "" && rest[0].Text[0] == '-' {
			rest = rest[1:]
		}
		if len(rest) > 1 && rest[0].Text == "--" {
			rest = rest[1:]
		}
		if rest[0].Dynamic {
			b.forget()
		}
		if words = rest; strings.HasPrefix(words[0].Text, "-") {
			break // command -v only looks for a program
		}
	}
	args := words[1:]
	switch words[0].Text {
	case "export", "declare", "typeset", "readonly", "local":
		if err := b.declare(words[0].Text, args); err != nil {
			return nil, err
		}
	case "read":
		b.read(out, args)
	case "printf":
		if len(args) > 0 && strings.HasPrefix(args[0].Text, "-v") {
			target, rest := args[0].Text[2:], args[1:]
			if target == "" && len(rest) > 0 {
				target, rest = rest[0].Text, rest[1:]
			}
			v := value{}
			if len(rest) > 0 {
				if text, ok := formatted(rest[0], rest[1:]); ok {
					v = one(text)
				}
			}
			b.lose([]Word{{Text: target}})
			if varName.MatchString(target) {
				b.assign(target, v)
			}
		}
	case "unset":
		for _, w := range args {
			if bodies := b.env.funcs[w.Text]; len(bodies) > 0 || w.Dynamic {
				b.forget()
			}
			// In a function that another one called, this can uncover the variable behind it.
			for i := range b.locals {
				if b.locals[i].name == w.Text || w.Dynamic {
					b.locals[i].old = value{}
					b.assign(b.locals[i].note, value{})
				}
			}
		}
		b.lose(args)
	case "mapfile", "readarray", "getopts", "wait", "select":
		b.lose(append([]Word{{Text: "MAPFILE"}, {Text: "OPTARG"}}, args...))
	case "let":
		for _, w := range args {
			if w.Dynamic {
				return nil, errExpansion
			}
			if err := b.count(w.Text); err != nil {
				return nil, err
			}
		}
	case "set":
		at := slices.IndexFunc(args, func(w Word) bool { return w.Text == "--" })
		if at < 0 && len(args) > 0 && !strings.HasPrefix(args[0].Text, "-") && !strings.HasPrefix(args[0].Text, "+") {
			at = 0
			args = append([]Word{{}}, args...)
		}
		if at >= 0 {
			next := *b.env
			next.args = value{alts: [][]Word{slices.Clone(args[at+1:])}, list: true}
			b.env = &next
			b.assign("@", value{}) // loops and functions have to remember the change
		}
	case "shift":
		b.assign("@", value{})
		next := *b.env
		count := 1
		if len(args) > 0 {
			count, _ = strconv.Atoi(args[0].Text)
		}
		if len(b.env.args.alts) == 1 && len(b.env.args.alts[0]) >= count && count > 0 {
			next.args = value{alts: [][]Word{b.env.args.alts[0][count:]}, list: true}
		} else {
			next.args = value{}
		}
		b.env = &next
	case "eval", "source", ".", "trap", "enable", "alias", "unalias", "exec", "bind", "complete":
		if words[0].Text != "exec" || len(args) > 0 {
			b.forget()
		}
	case "cd", "pushd", "popd":
		b.env = b.env.drop(inFolder)
	}
	return []Command{out}, nil
}

// lose is for commands that set the variables in their arguments to something unknown.
func (b *bash) lose(args []Word) {
	for _, w := range args {
		if w.Dynamic {
			b.forget()
		} else if strings.HasPrefix(w.Text, "-") { // read -ax sets x
			for i := 2; i < len(w.Text); i++ {
				if _, there := b.env.vars[w.Text[i:]]; there {
					b.assign(w.Text[i:], value{})
				}
			}
		} else if name, _, _ := strings.Cut(w.Text, "["); varName.MatchString(name) {
			b.assign(name, value{})
		}
	}
}

func (b *bash) eval(words []Word) ([]Command, error) {
	var texts []string
	for _, w := range words {
		if w.Glob && !w.Quoted {
			return nil, errExpansion
		}
		texts = append(texts, w.Text)
	}
	if err := b.enter(); err != nil {
		return nil, err
	}
	defer b.leave()
	var out []Command
	err := b.within(strings.Join(texts, " "), func() error {
		var err error
		out, _, err = b.list()
		return err
	})
	return out, err
}

// declare follows declare, local, export and the like.
func (b *bash) declare(command string, args []Word) error {
	inside := len(b.calls) > 0
	odd := command == "local" && !inside // the value is changed on its way, or the command fails
	own := inside && command != "export" && command != "readonly"
	global, stays := false, command == "readonly"
	for _, w := range args {
		if strings.HasPrefix(w.Text, "-") || strings.HasPrefix(w.Text, "+") {
			odd = odd || strings.ContainsAny(w.Text, "niulaAc") || w.Dynamic
			global = global || strings.Contains(w.Text, "g") || w.Dynamic
			// Later values are changed or refused too.
			stays = stays || strings.ContainsAny(w.Text, "riulc") || w.Dynamic
			if strings.Contains(w.Text, "n") && command != "export" {
				return errVariable // another name for a variable
			}
			if strings.Contains(w.Text, "p") {
				return nil // it only prints
			}
			if strings.Contains(w.Text, "f") {
				for _, f := range b.defined {
					f.shared = true
				}
			}
			continue
		}
		name := assignment.FindStringSubmatch(w.Text)
		plain := varName.MatchString(w.Text)
		if name == nil && !plain {
			b.lose([]Word{w})
			continue
		}
		if plain {
			name = []string{"", w.Text, ""}
		}
		hidden := false // a local variable has this name, and the global one changes
		if global {
			for i := range b.locals {
				if b.locals[i].name == name[1] {
					b.locals[i].old, hidden = value{}, true
					b.assign(b.locals[i].note, value{})
				}
			}
		} else if own {
			note := strconv.Itoa(len(b.calls)) + " " + name[1]
			if _, there := b.env.vars[note]; !there {
				old := b.env.vars[name[1]]
				b.locals = append(b.locals, local{name[1], old, note})
				b.assign(note, old)
			}
		}
		switch {
		case ChangesRun(name[1]): // the caller refuses it
		case hidden:
			b.assign(name[1], value{})
		case plain && own && !global:
			if b.lent[name[1]] {
				b.assign(name[1], value{})
			} else {
				b.assign(name[1], text(""))
			}
		case plain:
		case odd:
			b.assign(name[1], value{})
		default:
			b.assign(name[1], b.assignedTo(name, w, w.Text))
		}
		if stays {
			b.fix(name[1])
		}
	}
	return nil
}

// read follows the command read. With one name it takes a whole line.
func (b *bash) read(out Command, args []Word) {
	names, simple := []Word{}, true
	for i := 0; i < len(args); i++ {
		w := args[i]
		switch {
		case w.Text == "-r":
		case w.Text == "-d" && i+1 < len(args):
			i++
			simple = simple && args[i].Text == ""
		case strings.HasPrefix(w.Text, "-"):
			simple = false
			b.lose([]Word{w})
		default:
			names = append(names, w)
		}
	}
	own := out.Input != nil || slices.ContainsFunc(out.Redirects, func(r Redirect) bool { return !r.Write })
	b.lose(append(names, Word{Text: "REPLY"}))
	if !simple || len(names) != 1 || !varName.MatchString(names[0].Text) || names[0].Dynamic {
		b.taken = b.taken || !own
		return
	}
	switch {
	case out.Input != nil && !out.Input.Dynamic && len(out.Redirects) == 0:
		line, _, _ := strings.Cut(out.Input.Text, "\n")
		if !strings.Contains(line, `\`) {
			b.assign(names[0].Text, text(strings.TrimSpace(line)))
		}
	case !own && b.stdin != nil:
		b.taken = true
		b.assign(names[0].Text, value{from: b.stdin})
	}
}

// redirect reads one redirect into out. It returns false if there is none here.
func (b *bash) redirect(out *Command) (bool, error) {
	m := bashOp.FindStringSubmatch(b.s[b.i:])
	if m == nil {
		return false, nil
	}
	fd, op := m[1], m[2]
	after := b.s[b.i+len(m[0]):]
	if fd == "" && op == "<" && strings.HasPrefix(after, "(") {
		return false, nil // <(...) is a word
	}
	if strings.HasPrefix(after, "(") || op == "<>" || fd != "" && op[0] == '&' {
		return false, errRedirect
	}
	b.i += len(m[0])
	if strings.HasPrefix(op, "<<") && (fd != "" && fd != "0" || out.Input != nil) {
		return false, errRedirect
	}
	if op == "<<" || op == "<<-" {
		end := docEnd.FindStringSubmatch(b.s[b.i:])
		if end == nil {
			return false, errRedirect
		}
		b.i += len(end[0])
		if !b.eof() && !strings.ContainsRune(bashEnds, rune(b.peek())) {
			return false, errRedirect
		}
		out.Input = &Word{Dynamic: true} // not known before its text is read
		b.docs = append(b.docs, document{
			end:    end[1] + end[2] + end[3] + end[4],
			quoted: end[4] == "",
			tabs:   op == "<<-",
			piped:  b.piped,
			into:   out.Input,
			env:    b.env,
		})
		return true, nil
	}
	b.blanks()
	w, err := b.word(false)
	if err != nil {
		return false, err
	}
	if strings.HasSuffix(op, "&") {
		if copiedFile.MatchString(w.raw) {
			return true, nil // 2>&1 names no file
		}
		if op == "<&" || fd != "" && fd != "1" {
			return false, errRedirect
		}
	}
	words, err := b.expand(w)
	if err != nil {
		return false, err
	}
	if len(words) != 1 {
		return false, errRedirect
	}
	if op == "<<<" {
		out.Input = &words[0]
		return true, nil
	}
	out.Redirects = append(out.Redirects, Redirect{
		Write:  op[0] != '<',
		Append: strings.HasSuffix(op, ">>"),
		Target: words[0],
	})
	if len(out.Redirects) > maxRedirects {
		return false, errLimit
	}
	return true, nil
}

// word reads one word. With whole it is the value of an assignment or a part
// of a test, where Bash does not split values.
func (b *bash) word(whole bool) (*word, error) {
	if err := b.step(); err != nil {
		return nil, err
	}
	w, start := &word{whole: whole}, b.i
loop:
	for !b.eof() {
		var err error
		switch b.peek() {
		case ' ', '\t', '\n', ';', '&', '|', '(', ')':
			break loop
		case '>':
			if b.has(">(") {
				return nil, errExpansion
			}
			break loop
		case '<':
			if !b.has("<(") {
				break loop
			}
			err = b.substitute(w, true)
		case '\\':
			b.i++
			if b.eof() {
				return nil, errQuote
			}
			if b.peek() == '\n' {
				b.i++
				continue
			}
			_, size := utf8.DecodeRuneInString(b.s[b.i:])
			w.add(b.s[b.i:b.i+size], true)
			b.i += size
		case '\'':
			end := strings.IndexByte(b.s[b.i+1:], '\'')
			if end < 0 {
				return nil, errQuote
			}
			w.Quoted = true
			w.add(b.s[b.i+1:b.i+1+end], true)
			b.i += end + 2
		case '"':
			w.Quoted = true
			b.i++
			err = b.double(w, '"')
		case '`':
			err = b.backtick(w, false)
		case '$':
			err = b.dollar(w, false)
		case '{', ',', '}':
			w.addMark(b.s[b.i : b.i+1])
			b.i++
		case '*', '?', '[':
			w.Glob = true
			w.add(b.s[b.i:b.i+1], false)
			b.i++
		default:
			err = b.addRune(w)
		}
		if err != nil {
			return nil, err
		}
	}
	source := b.s[start:b.i]
	if source == "" {
		return nil, errSyntax
	}
	// A newline inside a word moves the start of a waiting here-document.
	if len(b.docs) > 0 && strings.Contains(source, "\n") {
		return nil, errSyntax
	}
	raw := strings.ReplaceAll(source, "\\\n", "")
	// 2> and {name}> redirect a numbered file. Here the number was written in a form that is not read.
	if (b.peek() == '<' || b.peek() == '>') && (number1.MatchString(raw) || raw != "" && raw[0] == '{') {
		return nil, errRedirect
	}
	if raw == "[" {
		w.Glob = false
	}
	return w, w.close(raw, bashTilde)
}

// double reads double-quoted text up to end, or up to the end of the text when end is 0.
func (b *bash) double(w *word, end byte) error {
	for !b.eof() {
		c := b.peek()
		if c == end {
			b.i++
			return nil
		}
		var err error
		switch c {
		case '\\':
			b.i++
			if b.eof() {
				return errQuote
			}
			next := b.peek()
			if next == '\n' {
				b.i++
				continue
			}
			if next == '$' || next == '`' || next == '\\' || next == end {
				w.add(b.s[b.i:b.i+1], true)
				b.i++
			} else {
				w.add(`\`, true)
			}
		case '$':
			err = b.dollar(w, true)
		case '`':
			err = b.backtick(w, true)
		default:
			w.add(b.s[b.i:b.i+1], true)
			b.i++
		}
		if err != nil {
			return err
		}
	}
	if end != 0 {
		return errQuote
	}
	return nil
}

func (b *bash) dollar(w *word, inDouble bool) error {
	start, rest := b.i, b.s[b.i:]
	next := byte(0)
	if len(rest) > 1 {
		next = rest[1]
	}
	switch {
	case strings.HasPrefix(rest, "$\\\n"), next == '[', next == '"' && !inDouble:
		return errExpansion
	case next == '\'' && !inDouble:
		b.i += 2
		from := b.i
		for b.peek() != '\'' {
			if b.peek() == '\\' {
				b.i++
			}
			if b.eof() {
				return errQuote
			}
			b.i++
		}
		text, ok := escapes(b.s[from:b.i])
		b.i++
		w.Quoted = true
		if ok {
			w.add(text, true)
			return nil
		}
	case strings.HasPrefix(rest, "$(("):
		b.i += len("$((")
		sum, err := b.sum()
		if err != nil {
			return err
		}
		if err := b.count(sum); err != nil {
			return err
		}
		return b.put(w, number(), b.s[start:b.i], inDouble, false)
	case next == '(':
		return b.substitute(w, inDouble)
	case next == '{':
		return b.parameter(w, inDouble)
	case next >= '0' && next <= '9', next != 0 && strings.IndexByte("@*#?-$!", next) >= 0:
		b.i += 2
		return b.put(w, b.lookup(string([]byte{next})), b.s[start:b.i], inDouble, false)
	default:
		name := variable.FindString(rest)
		if name == "" {
			w.addDollar()
			b.i++
			return nil
		}
		b.i += len(name)
		return b.put(w, b.lookup(name[1:]), name, inDouble, true)
	}
	w.addDynamic(b.s[start:b.i], false)
	return nil
}

// lookup finds a variable, an argument or a special name.
func (b *bash) lookup(name string) value {
	if number1.MatchString(name) {
		at, err := strconv.Atoi(name)
		if err != nil || at == 0 || len(b.env.args.alts) != 1 {
			return value{}
		}
		if list := b.env.args.alts[0]; at <= len(list) {
			return valueOf(list[at-1])
		}
		return text("")
	}
	switch name {
	case "@", "*":
		return b.env.args
	case "#", "?", "$", "!":
		return number()
	case "IFS":
		return text(" \t\n")
	case "HOME", "PWD":
		return one(Word{Text: "$" + name, Dynamic: true})
	}
	v := b.hold(name)
	if !v.known() && v.from == nil && alwaysSum.MatchString(name) {
		return number()
	}
	return v
}

// put adds a value to a word. raw is the text that asked for it, which stays
// when the value is not known.
func (b *bash) put(w *word, v value, raw string, inDouble, isName bool) error {
	if b.sums {
		if !v.numeric() || len(v.alts) != 1 {
			if b.dry {
				w.add("0", false)
				return nil
			}
			return errExpansion
		}
		if one := v.alts[0][0]; one.Text != digits {
			w.add("("+one.Text+")", false)
		} else {
			w.add("0", false)
		}
		return nil
	}
	if !v.known() || len(v.alts) != 1 {
		if v.from != nil && w.From == nil && !w.Dynamic {
			w.From = &Source{Mark: raw, Commands: v.from.Commands}
		} else {
			w.From = nil
		}
		w.addDynamic(raw, isName)
		return nil
	}
	list := v.alts[0]
	if v.list && !strings.Contains(raw, "@") && !strings.Contains(raw, "*") {
		list = list[:min(1, len(list))] // $a is the first item of the array a
	}
	if v.list && len(list) == 0 {
		w.filled = true
	}
	for i, one := range list {
		if i > 0 {
			sign := cut
			if w.whole || inDouble && strings.Contains(raw, "*") {
				sign = " "
			}
			w.filled = w.filled || sign == cut
			w.text = append(w.text, sign...)
		}
		if one.Dynamic {
			// $HOME stays as it was written.
			if single := len(list) == 1 && homeValue.MatchString(one.Text); !single || w.Dynamic {
				w.From = nil
				w.addDynamic(raw, isName)
				return nil
			}
			if homeValue.MatchString(raw) {
				w.addDynamic(raw, isName)
				continue
			}
		}
		if err := b.fill(w, one, !inDouble && !w.whole); err != nil {
			return err
		}
	}
	return nil
}

// escapes reads the text between $' and '. Signs that not every shell reads in
// the same way are left alone.
func escapes(text string) (string, bool) {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' {
			out.WriteByte(text[i])
			continue
		}
		i++
		digitsFrom := func(most, base int) (int, bool) {
			end := i + 1
			for end < len(text) && end <= i+most && strings.IndexByte("0123456789abcdefABCDEF"[:map[int]int{8: 8, 16: 22}[base]], text[end]) >= 0 {
				end++
			}
			n, err := strconv.ParseInt(text[i+1:end], base, 32)
			i = end - 1
			return int(n), err == nil
		}
		switch c := text[i]; c {
		case 'n':
			out.WriteByte('\n')
		case 't':
			out.WriteByte('\t')
		case '\\', '\'', '"', '?':
			out.WriteByte(c)
		case 'x':
			n, ok := digitsFrom(2, 16)
			if !ok {
				return "", false
			}
			out.WriteByte(byte(n))
		case 'u', 'U':
			n, ok := digitsFrom(map[byte]int{'u': 4, 'U': 8}[c], 16)
			if !ok {
				return "", false
			}
			out.WriteRune(rune(n))
		case '0', '1', '2', '3', '4', '5', '6', '7':
			i--
			n, ok := digitsFrom(3, 8)
			if !ok || n > 255 {
				return "", false
			}
			out.WriteByte(byte(n))
		default:
			return "", false
		}
	}
	found := out.String()
	if !utf8.ValidString(found) || strings.ContainsFunc(found, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		return "", false
	}
	return found, true
}

// sum returns the text up to )). Quotes are not read in it.
func (b *bash) sum() (string, error) {
	from := b.i
	for depth := 0; !b.eof(); b.i++ {
		switch c := b.peek(); {
		case c == '(':
			depth++
		case c == ')' && depth > 0:
			depth--
		case b.has("))"):
			b.i += 2
			return b.s[from : b.i-2], nil
		case strings.IndexByte(")`'\"\\\n#", c) >= 0 && !(c == '#' && b.s[b.i-1] >= '0' && b.s[b.i-1] <= '9' || c == '#' && b.s[b.i-1] == '$'):
			return "", errExpansion
		}
	}
	return "", errQuote
}

// count reads a sum. A variable in it can hold a command that then runs, as in
// x='a[$(command)]', so only names are allowed that are known to hold a number.
func (b *bash) count(sum string) error {
	w, sums := &word{}, b.sums
	b.sums = true
	err := b.within(sum, func() error {
		for !b.eof() {
			var err error
			if b.peek() == '$' {
				err = b.dollar(w, true)
			} else {
				err = b.addRune(w)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if b.sums = sums; err != nil {
		return err
	}
	parts := sumPart.FindAllString(string(w.text), -1)
	perhaps := slices.ContainsFunc(parts, func(part string) bool { return part == "&&" || part == "||" || part == "?" })
	var waiting []string
	settle := func() {
		for _, name := range waiting {
			if perhaps {
				b.assign(name, join(b.env.vars[name], number()))
			} else {
				b.assign(name, number())
			}
		}
		waiting = nil
	}
	at := func(i int) string {
		if i < 0 || i >= len(parts) {
			return ""
		}
		return parts[i]
	}
	for i, part := range parts {
		switch {
		case part == ",":
			settle()
		case sumWord.MatchString(part):
			if ChangesRun(part) {
				return errVariable
			}
			if at(i+1) == "=" {
				waiting = append(waiting, part)
				continue
			}
			if !b.dry && !b.env.vars[part].numeric() && !alwaysSum.MatchString(part) {
				return errExpansion
			}
			if next, last := at(i+1), at(i-1); setsSum.MatchString(next) || next == "++" || next == "--" || last == "++" || last == "--" {
				waiting = append(waiting, part)
			}
		case part[0] >= '0' && part[0] <= '9':
		case strings.Trim(part, "+-*/%<>=!&|^~?:()") != "":
			return errExpansion
		}
	}
	settle()
	return nil
}

// parameter reads ${...}. Forms that evaluate the value, such as ${x@P} and ${!x}, are errors.
func (b *bash) parameter(w *word, inDouble bool) error {
	if err := b.enter(); err != nil {
		return err
	}
	defer b.leave()
	from := b.i
	head := parameter.FindStringSubmatch(b.s[b.i:])
	if head == nil {
		return errExpansion
	}
	b.i += len(head[0])
	name, item := head[2], strings.Trim(head[3], "[]")
	v := b.lookup(name)
	switch {
	case item == "@" || item == "*":
		if v.known() && !v.list {
			v.list = true
		}
	case item != "":
		at, _ := strconv.Atoi(item)
		switch {
		case !v.known() || len(v.alts) != 1:
			if !v.numeric() {
				v = value{}
			}
		case at < len(v.alts[0]):
			v = valueOf(v.alts[0][at])
		default:
			v = text("")
		}
	case v.list && name != "@" && name != "*" && v.known():
		if len(v.alts[0]) == 0 {
			v = text("")
		} else {
			v = valueOf(v.alts[0][0])
		}
	}
	if head[1] != "" {
		if b.peek() != '}' {
			return errExpansion
		}
		b.i++
		return b.put(w, number(), b.s[from:b.i], inDouble, false)
	}
	if b.peek() == '}' {
		b.i++
		return b.put(w, v, b.s[from:b.i], inDouble, false)
	}
	whole := v.list
	if part := anySlice.FindString(b.s[b.i:]); part != "" {
		numbers := slice.FindStringSubmatch(part)
		b.i += len(part)
		return b.put(w, sliced(v, numbers), b.s[from:b.i], inDouble, false)
	}
	op := defaults.FindString(b.s[b.i:])
	if op == "" {
		return errExpansion
	}
	b.i += len(op)
	operand := &word{whole: true}
	slash := -1 // where the new text of ${x/old/new} starts
	for {
		if b.eof() {
			return errQuote
		}
		var err error
		c := b.peek()
		if c == '}' {
			b.i++
			break
		}
		switch {
		case c == '$':
			err = b.dollar(operand, true)
		case c == '`':
			err = b.backtick(operand, true)
		case c == '\\':
			if b.i+1 >= len(b.s) || b.s[b.i+1] == '\n' {
				return errExpansion
			}
			b.i++
			operand.add(b.s[b.i:b.i+1], true)
			b.i++
		case c == '"' && !inDouble, c == '\'' && !inDouble:
			b.i++
			end := strings.IndexByte(b.s[b.i:], c)
			if end < 0 {
				return errQuote
			}
			if strings.ContainsAny(b.s[b.i:b.i+end], "$`\\") {
				return errExpansion
			}
			operand.add(b.s[b.i:b.i+end], true)
			b.i += end + 1
		case strings.IndexByte("'\"<>{(\n", c) >= 0:
			err = errExpansion
		case c == '/' && op[0] == '/' && slash < 0:
			slash = len(operand.text)
			b.i++
		default:
			operand.add(b.s[b.i:b.i+1], false)
			b.i++
		}
		if err != nil {
			return err
		}
	}
	raw := b.s[from:b.i]
	if whole || strings.Contains(string(operand.text), cut) {
		return b.put(w, value{}, raw, inDouble, false)
	}
	given := Word{Text: string(operand.text), Dynamic: operand.Dynamic, Glob: operand.Glob}
	return b.put(w, b.changed(name, v, op, given, slash, operand.Quoted), raw, inDouble, false)
}

func sliced(v value, numbers []string) value {
	w, there := v.single()
	if numbers == nil || !there || v.list || w.Dynamic || w.Glob {
		return value{}
	}
	from, err := strconv.Atoi(numbers[1])
	letters := []rune(w.Text)
	if err != nil {
		return value{}
	}
	if from < 0 {
		from += len(letters)
	}
	if from < 0 {
		return text("")
	}
	letters = letters[min(from, len(letters)):]
	if numbers[2] != "" {
		length, err := strconv.Atoi(numbers[2])
		if err != nil {
			return value{}
		}
		letters = letters[:min(length, len(letters))]
	}
	return text(string(letters))
}

// changed works out ${name<op>operand}.
func (b *bash) changed(name string, v value, op string, operand Word, slash int, quoted bool) value {
	w, there := v.single()
	switch op {
	case ":-", "-", ":=", "=":
		result := value{}
		if there {
			if result = v; w.Text == "" {
				if op[0] != ':' {
					return v
				}
				result = valueOf(operand)
			}
		}
		if strings.HasSuffix(op, "=") && varName.MatchString(name) && !ChangesRun(name) {
			b.assign(name, result)
		}
		return result
	case ":?", "?":
		return v
	case ":+", "+":
		switch {
		case there && w.Text != "":
			return valueOf(operand)
		case there && op == ":+":
			return text("")
		}
		return value{}
	}
	pattern := operand.Text
	if operand.Dynamic || strings.Contains(pattern, "[") || quoted && strings.ContainsAny(pattern, "*?") {
		return value{}
	}
	if v.from != nil {
		switch {
		case op[0] == '%':
			return v // it stays below the same folder
		case op == "##" && pattern == "*/":
			return one(Word{Text: anyName, Glob: true})
		}
		return value{}
	}
	if !there || w.Dynamic && !homeValue.MatchString(w.Text) {
		return value{}
	}
	if len(w.Text)+len(pattern) > maxChanged {
		return value{} // comparing takes the square of this
	}
	if w.Glob || w.Dynamic {
		return changedGlob(w, op, pattern)
	}
	switch op {
	case "^^":
		w.Text = strings.ToUpper(w.Text)
	case ",,":
		w.Text = strings.ToLower(w.Text)
	case "^", ",":
		letters := []rune(w.Text)
		if len(letters) > 0 && op == "^" {
			letters[0] = unicode.ToUpper(letters[0])
		} else if len(letters) > 0 {
			letters[0] = unicode.ToLower(letters[0])
		}
		w.Text = string(letters)
	case "#", "##", "%", "%%":
		w.Text = trim(w.Text, op, pattern)
	default:
		from, to := pattern, ""
		if slash >= 0 {
			from, to = pattern[:slash], pattern[slash:]
		}
		if from == "" || strings.ContainsAny(from, "*?") || from[0] == '#' || from[0] == '%' {
			return value{}
		}
		times := 1
		if op == "//" {
			times = -1
		}
		w.Text = strings.Replace(w.Text, from, to, times)
	}
	if pattern != "" && (op[0] == '^' || op[0] == ',') {
		return value{}
	}
	return limited(one(w))
}

// changedGlob changes a value that stands for several file names, or for a
// place below the home folder. Only changes that fit all of them are read.
func changedGlob(w Word, op, pattern string) value {
	result, ok := w, false
	switch {
	case op == "##" && pattern == "*/":
		result, ok = lastPart(w)
	case op == "%" && pattern == "/*":
		if strings.Contains(w.Text, "/") {
			result, ok = folderPart(w)
		} else {
			ok = !w.Dynamic
		}
	case op == "%" && pattern == ".*", op == "%%" && pattern == ".*" && strings.Count(w.Text, ".") == 1:
		at := strings.LastIndexByte(w.Text, '.')
		if ok = at > 0 && !strings.ContainsAny(w.Text[at:], "*?[/"); ok {
			result.Text = w.Text[:at]
		}
	case op[0] == '%' && !strings.ContainsAny(pattern, "*?"):
		result, ok = withoutEnd(w, pattern)
	case op[0] == '#' && !strings.ContainsAny(pattern, "*?"):
		if text, found := strings.CutPrefix(w.Text, pattern); found && !w.Dynamic {
			result.Text, ok = text, true
		}
	case !w.Dynamic && !strings.Contains(pattern, "/") && strings.Contains("// ^^ ,,", op):
		// Only the name changes when the folder has no letter that the change is about.
		at := strings.LastIndexByte(w.Text, '/') + 1
		if ok = at == 0 || op[0] == '/' && pattern != "" && !strings.Contains(w.Text[:at], pattern[:1]); ok {
			result.Text = w.Text[:at] + anyName
		}
	}
	if !ok {
		return value{}
	}
	return one(result)
}

// trim takes away the shortest (# %) or longest (## %%) part that fits a
// pattern, at the start or at the end.
func trim(text, op, pattern string) string {
	letters := []rune(text)
	many := func(r rune) bool { return r == '*' }
	same := func(p, r rune) bool { return p == '?' || p == r }
	best := -1
	for n := range len(letters) + 1 {
		part := letters[:n]
		if op[0] == '%' {
			part = letters[len(letters)-n:]
		}
		if matches([]rune(pattern), part, many, same) {
			best = n
			if len(op) == 1 {
				break
			}
		}
	}
	switch {
	case best < 0:
		return text
	case op[0] == '%':
		return string(letters[:len(letters)-best])
	}
	return string(letters[best:])
}

// matches compares a text with a pattern. It only goes back to the last star,
// so the time is at most the product of the two lengths.
func matches(pattern, text []rune, many func(rune) bool, same func(p, r rune) bool) bool {
	p, star, from := 0, -1, 0
	for i := 0; i < len(text); {
		switch {
		case p < len(pattern) && many(pattern[p]):
			star, from = p, i
			p++
		case p < len(pattern) && same(pattern[p], text[i]):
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

// substitute reads $(...) or <(...). The commands in it run too.
func (b *bash) substitute(w *word, inDouble bool) error {
	start := b.i
	process := b.has("<(")
	b.i += 2
	if b.has("\\\n") {
		return errSyntax
	}
	sums := b.sums
	b.sums = false
	commands, err := b.alone(")")
	b.sums = sums
	if err != nil {
		return err
	}
	b.inner = append(b.inner, commands...)
	if process {
		w.From = nil
		w.addDynamic(b.s[start:b.i], false)
		return nil
	}
	return b.put(w, b.output(commands), b.s[start:b.i], inDouble, false)
}

func (b *bash) output(commands []Command) value {
	if b.dry {
		return value{}
	}
	return printed(commands)
}

func (b *bash) backtick(w *word, inDouble bool) error {
	text, _, closed := strings.Cut(b.s[b.i+1:], "`")
	if !closed {
		return errQuote
	}
	// A backslash is read twice in here.
	if strings.Contains(text, `\`) {
		return errExpansion
	}
	var found []Command
	before, sums := b.env, b.sums
	b.sums = false
	err := b.within(text, func() error {
		commands, _, err := b.list()
		found = commands
		return err
	})
	b.env, b.sums = before, sums
	if err != nil {
		return err
	}
	b.inner = append(b.inner, found...)
	b.i += len(text) + 2
	return b.put(w, b.output(found), "`"+text+"`", inDouble, false)
}

// expand turns a{b,c} into ab and ac, and splits values that stood without quotes.
func (b *bash) expand(w *word) ([]Word, error) {
	texts := []string{w.Text}
	braced := slices.ContainsFunc(w.marks, func(at int) bool { return w.Text[at] == '{' })
	if braced {
		list, err := b.alternatives(w, 0, len(w.Text), 0)
		if err != nil {
			return nil, err
		}
		if braced = len(list) != 1 || list[0] != w.Text; braced {
			if len(w.hidden) > 0 || strings.Contains(w.Text, "~") || w.Quoted && w.nameMark {
				return nil, errAmbiguous
			}
			texts = list
		}
	}
	if !braced && !w.filled {
		return []Word{w.Word}, nil
	}
	var out []Word
	for _, text := range texts {
		for _, piece := range strings.Split(text, cut) {
			if piece == "" {
				if w.Quoted && !w.filled {
					return nil, errBrace
				}
				continue // Bash drops an empty word without quotes
			}
			one := w.Word
			one.Text = piece
			one.Dynamic = w.Dynamic && strings.ContainsAny(piece, "$`<")
			one.Glob = w.Glob && strings.ContainsAny(piece, "*?[")
			if one.From != nil && !strings.Contains(piece, one.From.Mark) {
				one.From = nil
			}
			out = append(out, one)
		}
	}
	if len(out) == 0 && w.Quoted && w.Text == "" && !strings.Contains(w.raw, "@") {
		return []Word{w.Word}, nil
	}
	return out, nil
}

// alternatives reads the braces between two places of a word.
func (b *bash) alternatives(w *word, from, to, depth int) ([]string, error) {
	if depth > maxDepth {
		return nil, errDepth
	}
	texts, last := []string{""}, from
	times := func(parts []string) error {
		if b.braces += len(texts) * len(parts); b.braces > maxBraces {
			return errLimit
		}
		var next []string
		for _, text := range texts {
			for _, part := range parts {
				next = append(next, text+part)
			}
		}
		texts = next
		return nil
	}
	at, _ := slices.BinarySearch(w.marks, from)
	for ; at < len(w.marks) && w.marks[at] < to; at++ {
		open := w.marks[at]
		if w.Text[open] != '{' {
			continue
		}
		commas, level, end := []int{}, 0, -1
		next := at + 1
		for ; next < len(w.marks) && w.marks[next] < to; next++ {
			switch place := w.marks[next]; w.Text[place] {
			case '{':
				level++
			case ',':
				if level == 0 {
					commas = append(commas, place)
				}
			case '}':
				if level == 0 {
					end = place
				}
				level--
			}
			if end >= 0 {
				break
			}
		}
		if end < 0 {
			return nil, errBrace
		}
		var parts []string
		switch inside := w.Text[open+1 : end]; {
		case len(commas) > 0:
			start := open + 1
			for _, stop := range append(commas, end) {
				list, err := b.alternatives(w, start, stop, depth+1)
				if err != nil {
					return nil, err
				}
				parts = append(parts, list...)
				start = stop + 1
			}
		case strings.Contains(inside, ".."):
			if parts = brace(inside); parts == nil {
				return nil, errBrace
			}
		default: // {} and @{0} are plain text
			list, err := b.alternatives(w, open+1, end, depth+1)
			if err != nil {
				return nil, err
			}
			for _, one := range list {
				parts = append(parts, "{"+one+"}")
			}
		}
		for i := range texts {
			texts[i] += w.Text[last:open]
		}
		if len(parts) == 1 {
			for i := range texts {
				texts[i] += parts[0]
			}
		} else if err := times(parts); err != nil {
			return nil, err
		}
		last, at = end+1, next
	}
	for i := range texts {
		texts[i] += w.Text[last:to]
	}
	return texts, nil
}

// brace reads 1..5, 1..10..2 and a..e.
func brace(text string) []string {
	m := sequences.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	if m[4] != "" {
		from, to, step := m[4][0], m[5][0], 1
		if (from|0x20 == from) != (to|0x20 == to) {
			return nil
		}
		if from > to {
			step = -1
		}
		var list []string
		for c := int(from); ; c += step {
			list = append(list, string(rune(c)))
			if c == int(to) {
				return list
			}
		}
	}
	from, _ := strconv.Atoi(m[1])
	to, _ := strconv.Atoi(m[2])
	step := 1
	if m[3] != "" {
		step, _ = strconv.Atoi(m[3])
		step = max(step, -step, 1)
	}
	if from > to {
		step = -step
	}
	list := counted(from, to, step)
	if width := max(len(m[1]), len(m[2])); width > 1 && (strings.HasPrefix(m[1], "0") || strings.HasPrefix(m[2], "0")) {
		for i := range list {
			list[i] = strings.Repeat("0", max(width-len(list[i]), 0)) + list[i]
		}
	}
	return list
}
