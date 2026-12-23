package shell

import (
	"regexp"
	"slices"
	"strings"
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
	b := &bash{source: source{s: text}}
	out, _, err := b.list()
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
}

type document struct {
	end    string
	quoted bool
	tabs   bool // <<- drops tabs at the start of each line
	piped  bool
	into   *Word
}

const bashEnds = " \t\n;&|()<>"

var (
	bashTilde  = regexp.MustCompile(`^~[A-Za-z0-9._+-]*(?:/|$)`)
	assignment = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)\+?=`)
	subscript  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\[`)
	digits     = regexp.MustCompile(`^[0-9]+$`)
	copiedFile = regexp.MustCompile(`^(?:[0-9]+-?|-)$`)
	bashOp     = regexp.MustCompile(`^([0-9]{0,4})(<<<|<<-|<<|<&|<>|<|&>>|&>|>>|>\||>&|>)`)
	docEnd     = regexp.MustCompile(`^[ \t]*(?:'([A-Za-z0-9_.-]+)'|"([A-Za-z0-9_.-]+)"|\\([A-Za-z0-9_.-]+)|([A-Za-z0-9_.-]+))`)
	forHead    = regexp.MustCompile(`^for[ \t]+([A-Za-z_][A-Za-z0-9_]*)[ \t]+in[ \t]`)
	variable   = regexp.MustCompile(`^\$[A-Za-z_][A-Za-z0-9_]*`)
	parameter  = regexp.MustCompile(`^\$\{#?(?:[A-Za-z_][A-Za-z0-9_]*|[0-9]+|[@*#?])`)
	slice      = regexp.MustCompile(`^:[0-9 :-]*\}`)
	defaults   = regexp.MustCompile(`^(?::[-+?]|[-+?#%/^,])`)
	// These evaluate their operands, and that can run a command hidden in a value.
	evaluates = regexp.MustCompile(`^-(?:eq|ne|lt|le|gt|ge|v|R)$`)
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
	needed := false // && and || wait for their second command
	for {
		if err := b.newlines(); err != nil {
			return nil, "", err
		}
		out, b.inner = append(out, b.inner...), nil
		end := b.keyword()
		if b.peek() == ')' {
			end = ")"
		}
		if b.eof() || slices.Contains(closers, end) {
			if needed {
				return nil, "", errSyntax
			}
			if len(b.docs) > 0 || b.eof() && len(closers) > 0 {
				return nil, "", errQuote
			}
			b.i += len(end)
			return out, end, nil
		}
		commands, err := b.pipeline()
		if err != nil {
			return nil, "", err
		}
		out, b.inner = append(append(out, b.inner...), commands...), nil
		b.blanks()
		needed = false
		switch {
		case b.has("&&"), b.has("||"):
			b.i += 2
			needed = true
		case b.has("&\\\n"):
			return nil, "", errSyntax // it could join up as && or &>
		case b.peek() == ';', b.peek() == '&':
			b.i++
		case b.eof(), b.peek() == '\n', b.peek() == ')':
		default:
			return nil, "", errSyntax
		}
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
	w, before := &word{}, len(b.inner)
	if err := b.within(body.String(), func() error { return b.double(w, 0) }); err != nil {
		return err
	}
	if doc.piped && len(b.inner) > before {
		return errPipe
	}
	*doc.into = Word{Text: string(w.text), Dynamic: w.Dynamic}
	return nil
}

func (b *bash) pipeline() ([]Command, error) {
	for kw := b.keyword(); kw == "!" || kw == "time"; kw = b.keyword() {
		b.i += len(kw)
		if b.peek() == '(' {
			return nil, errSyntax
		}
		b.blanks()
		if kw == "time" && b.peek() == '-' {
			if !b.has("-p ") {
				return nil, errSyntax
			}
			b.i += 3
			b.blanks()
		}
	}
	var out []Command
	for n := 0; ; n++ {
		b.blanks()
		before := len(b.inner)
		b.piped = n > 0
		commands, err := b.command()
		b.piped = false
		if err != nil {
			return nil, err
		}
		b.blanks()
		more := b.peek() == '|' && !b.has("||")
		if n > 0 || more {
			// The flat list cannot say which command of a group uses the pipe. A substitution
			// after the first | also reads from the pipe.
			if len(commands) != 1 || n > 0 && len(b.inner) > before {
				return nil, errPipe
			}
			commands[0].Piped = n > 0
		}
		out = append(out, commands...)
		if !more {
			return out, nil
		}
		b.i++
		if b.peek() == '&' {
			b.i++
		}
		if err := b.newlines(); err != nil {
			return nil, err
		}
	}
}

func (b *bash) command() ([]Command, error) {
	var out []Command
	var err error
	switch kw := b.keyword(); {
	case b.peek() == '(':
		if b.has("((") || b.has("(\\\n") {
			return nil, errSyntax
		}
		b.i++
		out, err = b.chain(")")
	case kw == "{":
		b.i++
		out, err = b.chain("}")
	case kw == "if":
		b.i += len(kw)
		out, err = b.conditional()
	case kw == "while", kw == "until":
		b.i += len(kw)
		out, err = b.chain("do", "done")
	case kw == "for":
		out, err = b.loop()
	case kw == "[[":
		out, err = b.test()
	default:
		return b.simple()
	}
	if err != nil {
		return nil, err
	}

	// A redirect after a group counts for every command in it.
	var group Command
	for {
		b.blanks()
		found, err := b.redirect(&group)
		if err != nil {
			return nil, err
		}
		if !found {
			break
		}
	}
	if len(out) == 0 && (group.Redirects != nil || group.Input != nil) {
		return nil, errRedirect
	}
	for i := range out {
		out[i].Redirects = append(slices.Clip(out[i].Redirects), group.Redirects...)
		if out[i].Input == nil {
			out[i].Input = group.Input
		}
	}
	return out, nil
}

func (b *bash) conditional() ([]Command, error) {
	out, err := b.chain("then")
	for err == nil {
		part, end, listErr := b.list("elif", "else", "fi")
		if listErr != nil {
			return nil, listErr
		}
		out = append(out, part...)
		if end == "fi" {
			return out, nil
		}
		next := "then"
		if end == "else" {
			next = "fi"
		}
		part, err = b.chain(next)
		out = append(out, part...)
		if end == "else" {
			return out, err
		}
	}
	return nil, err
}

func (b *bash) loop() ([]Command, error) {
	head := forHead.FindStringSubmatch(b.s[b.i:])
	if head == nil {
		return nil, errSyntax
	}
	if ChangesRun(head[1]) {
		return nil, errVariable
	}
	b.i += len(head[0])
	for n := 0; ; n++ {
		b.blanks()
		if b.peek() == ';' || b.peek() == '\n' {
			break
		}
		if n >= maxWords {
			return nil, errLimit
		}
		if _, err := b.word(); err != nil {
			return nil, err
		}
	}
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
	return b.chain("done")
}

// test reads [[ ... ]] as one command.
func (b *bash) test() ([]Command, error) {
	b.i += len("[[")
	out := Command{Words: []Word{{Text: "[["}}}
	for {
		b.blanks()
		if b.has("&&") || b.has("||") {
			b.i += 2
			continue
		}
		w, err := b.word()
		if err != nil {
			return nil, err
		}
		if w.raw == "]]" {
			return []Command{out}, b.count()
		}
		if evaluates.MatchString(w.Text) {
			return nil, errExpansion
		}
		if out.Words = append(out.Words, w.Word); len(out.Words) > maxWords {
			return nil, errLimit
		}
	}
}

func (b *bash) simple() ([]Command, error) {
	var out Command
	assigned := false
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
		w, err := b.word()
		if err != nil {
			return nil, err
		}
		if len(out.Words) == 0 {
			if set := assignment.FindStringSubmatch(w.raw); set != nil {
				if ChangesRun(set[1]) {
					return nil, errVariable
				}
				assigned = true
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
	if len(out.Words) == 0 {
		if out.Redirects == nil && out.Input == nil {
			if !assigned {
				return nil, errSyntax
			}
			b.assigned = true
			return nil, nil
		}
		// A redirect without a command still creates or empties the file.
		out.Words = []Word{{Text: "true"}}
	}
	return []Command{out}, b.count()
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
		out.Input = &Word{}
		b.docs = append(b.docs, document{
			end:    end[1] + end[2] + end[3] + end[4],
			quoted: end[4] == "",
			tabs:   op == "<<-",
			piped:  b.piped,
			into:   out.Input,
		})
		return true, nil
	}
	b.blanks()
	w, err := b.word()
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

func (b *bash) word() (*word, error) {
	w, start := &word{}, b.i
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
			err = b.substitute(w)
		case '\\':
			b.i++
			if b.eof() {
				return nil, errQuote
			}
			if b.peek() == '\n' {
				b.i++
				continue
			}
			w.add(b.s[b.i:b.i+1], true)
			b.i++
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
			err = b.backtick(w)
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
	if (b.peek() == '<' || b.peek() == '>') && (digits.MatchString(raw) || raw[0] == '{') {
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
			err = b.backtick(w)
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
		for b.peek() != '\'' {
			if b.peek() == '\\' {
				b.i++
			}
			if b.eof() {
				return errQuote
			}
			b.i++
		}
		b.i++
		w.Quoted = true
	case strings.HasPrefix(rest, "$(("):
		if err := b.arithmetic(); err != nil {
			return err
		}
	case next == '(':
		return b.substitute(w)
	case next == '{':
		if err := b.parameter(); err != nil {
			return err
		}
	case next >= '0' && next <= '9', next != 0 && strings.IndexByte("@*#?-$!", next) >= 0:
		b.i += 2
	default:
		name := variable.FindString(rest)
		if name == "" {
			w.addDollar()
			b.i++
			return nil
		}
		b.i += len(name)
		w.addDynamic(name, true)
		return nil
	}
	w.addDynamic(b.s[start:b.i], false)
	return nil
}

// arithmetic allows plain numbers only: a variable in it can hold a command that then runs.
func (b *bash) arithmetic() error {
	b.i += len("$((")
	for depth := 0; !b.eof(); b.i++ {
		switch c := b.peek(); {
		case c == '(':
			depth++
		case c == ')' && depth > 0:
			depth--
		case b.has("))"):
			b.i += 2
			return nil
		case c == ')' || strings.IndexByte("0123456789 \t+-*/%<>=!&|^~?:,", c) < 0:
			return errExpansion
		}
	}
	return errQuote
}

// parameter reads ${...}. Forms that evaluate the value, such as ${x@P} and ${!x}, are errors.
func (b *bash) parameter() error {
	if err := b.enter(); err != nil {
		return err
	}
	defer b.leave()
	head := parameter.FindString(b.s[b.i:])
	if head == "" {
		return errExpansion
	}
	b.i += len(head)
	if b.peek() == '}' {
		b.i++
		return nil
	}
	if part := slice.FindString(b.s[b.i:]); part != "" {
		b.i += len(part)
		return nil
	}
	op := defaults.FindString(b.s[b.i:])
	if op == "" {
		return errExpansion
	}
	b.i += len(op)
	for !b.eof() {
		var err error
		switch b.peek() {
		case '}':
			b.i++
			return nil
		case '$':
			err = b.dollar(&word{}, true)
		case '`':
			err = b.backtick(&word{})
		case '\'', '"', '\\', '<', '>', '{', '(', '\n':
			err = errExpansion
		default:
			b.i++
		}
		if err != nil {
			return err
		}
	}
	return errQuote
}

// substitute reads $(...) or <(...). The commands in it run too.
func (b *bash) substitute(w *word) error {
	start := b.i
	b.i += 2
	if b.has("\\\n") {
		return errSyntax
	}
	commands, err := b.chain(")")
	if err != nil {
		return err
	}
	b.inner = append(b.inner, commands...)
	w.addDynamic(b.s[start:b.i], false)
	return nil
}

func (b *bash) backtick(w *word) error {
	text, _, closed := strings.Cut(b.s[b.i+1:], "`")
	if !closed {
		return errQuote
	}
	// A backslash is read twice in here.
	if strings.Contains(text, `\`) {
		return errExpansion
	}
	err := b.within(text, func() error {
		commands, _, err := b.list()
		b.inner = append(b.inner, commands...)
		return err
	})
	if err != nil {
		return err
	}
	w.addDynamic("`"+text+"`", false)
	b.i += len(text) + 2
	return nil
}

// expand turns a{b,c} into ab and ac.
func (b *bash) expand(w *word) ([]Word, error) {
	texts, last, open := []string{""}, 0, -1
	var commas []int
	seen, expanded := false, false
	for _, at := range w.marks {
		switch w.Text[at] {
		case '{':
			if open >= 0 {
				return nil, errBrace
			}
			seen, open, commas = true, at, nil
		case ',':
			commas = append(commas, at)
		case '}':
			if open < 0 {
				if seen {
					return nil, errBrace
				}
				continue
			}
			if len(commas) == 0 {
				if strings.Contains(w.Text[open:at], "..") {
					return nil, errBrace
				}
				open = -1 // {} and @{0} are plain text
				continue
			}
			if b.braces += len(texts) * (len(commas) + 1); b.braces > maxBraces {
				return nil, errLimit
			}
			var next []string
			for _, text := range texts {
				from := open + 1
				for _, to := range append(commas, at) {
					next = append(next, text+w.Text[last:open]+w.Text[from:to])
					from = to + 1
				}
			}
			texts, last, open, expanded = next, at+1, -1, true
		}
	}
	if open >= 0 {
		return nil, errBrace
	}
	if !expanded {
		return []Word{w.Word}, nil
	}
	if len(w.hidden) > 0 || strings.Contains(w.Text, "~") || w.Quoted && w.nameMark {
		return nil, errAmbiguous
	}
	var out []Word
	for _, text := range texts {
		one := w.Word
		one.Text = text + w.Text[last:]
		if one.Text == "" {
			if w.Quoted {
				return nil, errBrace
			}
			continue // Bash drops an empty word without quotes
		}
		out = append(out, one)
	}
	return out, nil
}
