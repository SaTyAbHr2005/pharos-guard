package shell

import (
	"regexp"
	"slices"
	"strings"
)

// PowerShell reads a PowerShell command line. An error means that it cannot be read safely.
func PowerShell(text string) ([]Command, error) {
	if err := check(text); err != nil {
		return nil, err
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	// PowerShell takes curly quotes for normal ones, so they can end a string where nobody expects it.
	if strings.ContainsAny(text, "\r\u2018\u2019\u201a\u201b\u201c\u201d\u201e") {
		return nil, errCharacter
	}
	p := &pwsh{source{s: text, env: start}}
	out, err := p.list(0)
	if err != nil {
		return nil, err
	}
	return p.finish(out)
}

type pwsh struct{ source }

var (
	pwshTilde = regexp.MustCompile(`^~(?:[/\\]|$)`)
	pwshSet   = regexp.MustCompile(`^\$(?:(?i:(env:))([A-Za-z_][A-Za-z0-9_]*)|([A-Za-z_][A-Za-z0-9_]*))[ \t]*=[ \t]*`)
	// These change how PowerShell itself works.
	pwshOwn      = regexp.MustCompile(`(?i)^(?:PS.*|HOME|PWD|PROFILE|ExecutionContext|OutputEncoding|OFS|input|args|this|_)$`)
	pwshNumber   = regexp.MustCompile(`^-?[0-9]+(?:\.[0-9]+)?`)
	pwshOp       = regexp.MustCompile(`^(?:([1-6*]>&[12])|[1-6*]?(>>?))`)
	pwshVariable = regexp.MustCompile(`^\$(?:(?i:env:)?[A-Za-z0-9_]+|\{(?i:env:)?[A-Za-z0-9_]+\}|[$?^])`)
	pwshOption   = regexp.MustCompile(`^-[A-Za-z_?][A-Za-z0-9_?=+/\\*%!~^@#-]*`)
	pwshStart    = regexp.MustCompile(`^(?:[A-Za-z_./\\~]|[%?]$)`)
	pwshRequires = regexp.MustCompile(`(?i)^#requires`)
	// A filter that only compares a property of the current item runs nothing.
	pwshFilter = regexp.MustCompile(`^\s*\$_(?:\.[A-Za-z][A-Za-z0-9]*)*(?:\s+(?i:-(?:eq|ne|gt|ge|lt|le|like|notlike|match|notmatch|contains))\s+(?:'[^']*'|[0-9]+(?i:[kmg]b)?))?\s*\}`)
	eachOption = regexp.MustCompile(`(?i)^-(?:Begin|Process|End)$`)
	// PowerShell also takes the short forms -e, -ec and -enc, which other programs use for other things.
	encoded      = regexp.MustCompile(`(?i)^[-/]encoded[a-z]*$`)
	encodedShort = regexp.MustCompile(`(?i)^[-/](?:e|ec|en|enc[a-z]*)$`)
	pwshName     = regexp.MustCompile(`(?i)(?:^|[/\\])(?:powershell|pwsh)(?:\.exe)?$`)
)

var pwshKeywords = map[string]bool{
	"begin": true, "break": true, "catch": true, "class": true, "clean": true, "configuration": true, "continue": true,
	"data": true, "define": true, "do": true, "dynamicparam": true, "else": true, "elseif": true, "end": true,
	"enum": true, "exit": true, "filter": true, "finally": true, "for": true, "foreach": true, "from": true,
	"function": true, "hidden": true, "if": true, "in": true, "inlinescript": true, "interface": true, "module": true,
	"namespace": true, "parallel": true, "param": true, "private": true, "process": true, "public": true,
	"return": true, "sequence": true, "static": true, "switch": true, "throw": true, "trap": true, "try": true,
	"until": true, "using": true, "var": true, "while": true, "workflow": true,
}

// list reads statements up to the closing character, or to the end of the text when it is 0.
func (p *pwsh) list(closer byte) ([]Command, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	inner := p.inner
	p.inner = nil
	defer func() {
		p.leave()
		p.inner = inner
	}()

	var out []Command
	needed := false // && and || wait for their second command
	for {
		if err := p.blanks(true); err != nil {
			return nil, err
		}
		if p.eof() || p.peek() == closer {
			if needed {
				return nil, errSyntax
			}
			if p.eof() && closer != 0 {
				return nil, errQuote
			}
			if closer != 0 {
				p.i++
			}
			return out, nil
		}
		if p.peek() == ';' && !needed {
			p.i++
			continue
		}
		commands, err := p.statement()
		if err != nil {
			return nil, err
		}
		out, p.inner = append(append(out, p.inner...), commands...), nil
		if err := p.blanks(false); err != nil {
			return nil, err
		}
		needed = false
		switch {
		case p.has("&&"), p.has("||"):
			p.i += 2
			needed = true
		case p.eof(), p.peek() == '\n', p.peek() == ';', p.peek() == closer:
		default:
			return nil, errSyntax
		}
	}
}

// blanks skips spaces, comments and joined lines.
func (p *pwsh) blanks(newlines bool) error {
	for {
		switch {
		case p.peek() == ' ', p.peek() == '\t', newlines && p.peek() == '\n':
			p.i++
		case p.has("`\n"):
			p.i += 2
		case p.has("<#"):
			end := strings.Index(p.s[p.i+2:], "#>")
			if end < 0 {
				return errQuote
			}
			p.i += end + 4
		case p.peek() == '#':
			if pwshRequires.MatchString(p.s[p.i:]) {
				return errSyntax // it can load a module
			}
			for !p.eof() && p.peek() != '\n' {
				p.i++
			}
		default:
			return nil
		}
	}
}

// ends says whether a word stops here.
func (p *pwsh) ends() bool { return p.eof() || strings.IndexByte(" \t\n;,|&)}", p.peek()) >= 0 }

func (p *pwsh) statement() ([]Command, error) {
	assigned := false
	for {
		set := pwshSet.FindStringSubmatch(p.s[p.i:])
		if set == nil {
			break
		}
		if set[1] != "" && ChangesRun(set[2]) || set[1] == "" && pwshOwn.MatchString(set[3]) {
			return nil, errVariable
		}
		p.i += len(set[0])
		assigned = true
	}
	if !assigned {
		out, _, err := p.pipeline()
		return out, err
	}
	p.assigned = true
	if number := pwshNumber.FindString(p.s[p.i:]); number != "" {
		p.i += len(number)
		if !p.ends() {
			return nil, errSyntax
		}
		return nil, nil
	}
	out, value, err := p.pipeline()
	if value {
		return nil, err
	}
	return out, err
}

// pipeline also says whether it was a plain value, which runs nothing.
func (p *pwsh) pipeline() ([]Command, bool, error) {
	var out []Command
	for n := 0; ; n++ {
		commands, value, err := p.element(n > 0)
		if err != nil {
			return nil, false, err
		}
		if err := p.blanks(false); err != nil {
			return nil, false, err
		}
		more := p.peek() == '|' && !p.has("||")
		if n > 0 || more {
			// The flat list cannot say which command of a group uses the pipe.
			if len(commands) != 1 {
				return nil, false, errPipe
			}
			commands[0].Piped = n > 0
		}
		out = append(out, commands...)
		if !more {
			return out, value && n == 0, nil
		}
		p.i++
		if err := p.blanks(true); err != nil {
			return nil, false, err
		}
	}
}

func (p *pwsh) element(piped bool) ([]Command, bool, error) {
	switch c := p.peek(); c {
	case '(':
		if piped {
			return nil, false, errSyntax
		}
		p.i++
		out, err := p.list(')')
		if err == nil && !p.ends() {
			err = errSyntax // a method call or an operator
		}
		return out, false, err
	case '\'', '"', '$', '@':
		if piped {
			return nil, false, errSyntax
		}
		w, err := p.word()
		if err != nil {
			return nil, false, err
		}
		// Here $a/b is a division, not a path.
		if c == '$' && !strings.HasPrefix(w.raw, "$(") && strings.ContainsAny(w.raw, `/\`) {
			return nil, false, errSyntax
		}
		// PowerShell prints a value that stands alone.
		out := Command{Words: []Word{{Text: "Write-Output"}, w.Word}}
		redirects, err := p.arguments(&out, true)
		return []Command{out}, !redirects, err
	}

	called := p.peek() == '&'
	if called {
		p.i++
		if err := p.blanks(false); err != nil {
			return nil, false, err
		}
	}
	w, err := p.word()
	if err != nil {
		return nil, false, err
	}
	if !called {
		name := strings.ToLower(w.raw)
		if !pwshStart.MatchString(w.raw) || w.Dynamic || name == "." ||
			pwshKeywords[name] && !(piped && name == "foreach") {
			return nil, false, errSyntax
		}
	}
	if w.raw == "?" {
		w.Glob = false // the short name of Where-Object
	}
	out := Command{Words: []Word{w.Word}}
	if p.peek() == ',' {
		return nil, false, errSyntax
	}
	if _, err := p.arguments(&out, false); err != nil {
		return nil, false, err
	}
	if err := checkNames(out.Words); err != nil {
		return nil, false, err
	}
	return []Command{out}, false, nil
}

func blockCommand(name string) (each, where bool) {
	name = strings.ToLower(name[strings.LastIndexByte(name, '\\')+1:])
	return name == "foreach-object" || name == "foreach" || name == "%", name == "where-object" || name == "where" || name == "?"
}

func checkNames(words []Word) error {
	each, _ := blockCommand(words[0].Text)
	shell := slices.ContainsFunc(words, func(w Word) bool { return pwshName.MatchString(w.Text) })
	for _, w := range words[1:] {
		// ForEach-Object Delete calls the method Delete of every item.
		if each && !strings.HasPrefix(w.Text, "{") && !eachOption.MatchString(w.Text) {
			return errSyntax
		}
		if encoded.MatchString(w.Text) || shell && encodedShort.MatchString(w.Text) {
			return errExpansion
		}
	}
	return nil
}

// arguments reads the rest of a command, or of a list of values, and says whether it had redirects.
func (p *pwsh) arguments(out *Command, values bool) (bool, error) {
	redirects, dashes := false, false
	afterWord := values // a comma or a value may only follow another value
	for {
		if err := p.blanks(false); err != nil {
			return false, err
		}
		if p.ends() && p.peek() != ',' {
			if err := p.step(); err != nil {
				return false, err
			}
			return redirects, nil
		}
		if op := pwshOp.FindStringSubmatch(p.s[p.i:]); op != nil {
			redirects, afterWord = true, false
			if err := p.redirect(out, op); err != nil {
				return false, err
			}
			continue
		}
		comma := p.peek() == ','
		if comma {
			if !afterWord {
				return false, errSyntax
			}
			p.i++
			if err := p.blanks(true); err != nil {
				return false, err
			}
			if p.ends() {
				return false, errSyntax
			}
		}
		if values && !comma {
			return false, errSyntax
		}
		if p.peek() == '{' {
			if err := p.block(out); err != nil {
				return false, err
			}
			afterWord = false
			continue
		}
		w, err := p.word()
		if err != nil {
			return false, err
		}
		if values && !strings.HasPrefix(w.raw, "'") && !strings.HasPrefix(w.raw, `"`) {
			return false, errSyntax
		}
		// After -- an option is plain text, so -a:b is one word again.
		if dashes && strings.HasSuffix(w.raw, ":") && !strings.HasSuffix(w.Text, ":") {
			return false, errSyntax
		}
		dashes = dashes || w.raw == "--"
		if out.Words = append(out.Words, w.Word); len(out.Words) > maxWords {
			return false, errLimit
		}
		afterWord = true
	}
}

// block reads { ... } after ForEach-Object and Where-Object.
func (p *pwsh) block(out *Command) error {
	if each, where := blockCommand(out.Words[0].Text); !each && !where {
		return errSyntax
	}
	start := p.i
	p.i++
	if filter := pwshFilter.FindString(p.s[p.i:]); filter != "" {
		p.i += len(filter)
	} else {
		commands, err := p.list('}')
		if err != nil {
			return err
		}
		p.inner = append(p.inner, commands...)
	}
	if !p.ends() {
		return errSyntax
	}
	if out.Words = append(out.Words, Word{Text: p.s[start:p.i], Dynamic: true}); len(out.Words) > maxWords {
		return errLimit
	}
	return nil
}

func (p *pwsh) redirect(out *Command, op []string) error {
	p.i += len(op[0])
	if op[1] != "" { // 2>&1 names no file
		if !p.ends() {
			return errRedirect
		}
		return nil
	}
	if err := p.blanks(false); err != nil {
		return err
	}
	w, err := p.word()
	if err != nil {
		return err
	}
	if w.raw[0] == '-' || p.peek() == ',' {
		return errRedirect
	}
	if strings.EqualFold(w.raw, "$null") {
		return nil
	}
	out.Redirects = append(out.Redirects, Redirect{Write: true, Append: op[2] == ">>", Target: w.Word})
	if len(out.Redirects) > maxRedirects {
		return errLimit
	}
	return nil
}

func (p *pwsh) word() (*word, error) {
	w, start := &word{}, p.i
	var err error
	whole := true // the word must end where this part ends
	switch c := p.peek(); {
	case c == '\'':
		err = p.single(w)
	case c == '"':
		p.i++
		err = p.double(w, '"')
	case p.has("@'"), p.has(`@"`):
		err = p.hereString(w)
	case c == '(', p.has("@("), p.has("$("):
		err = p.substitute(w)
	case c == '@', p.has("--%"):
		err = errSyntax // splatting, hash tables and the stop-parsing mark
	case c == '$':
		// $a.b reads a property, but $a/b and $a\b are paths.
		if err = p.dollar(w); err == nil && !w.Dynamic {
			err = errExpansion
		}
		if err == nil && (p.peek() == '/' || p.peek() == '\\') {
			err = p.bare(w)
		}
	default:
		option := pwshOption.FindString(p.s[p.i:])
		if option == "" {
			err = p.bare(w)
			break
		}
		p.i += len(option)
		switch p.peek() {
		case '\'', '"': // a quote turns it into a normal word
			p.i = start
			err = p.bare(w)
		case ':': // -Path:x is -Path x
			w.add(option, false)
			p.i++
			whole = false
		default:
			w.add(option, false)
		}
		w.Glob = w.Glob || strings.ContainsAny(option, "*?")
	}
	if err != nil {
		return nil, err
	}
	if p.i == start || whole && !p.ends() {
		return nil, errSyntax
	}
	return w, w.close(p.s[start:p.i], pwshTilde)
}

// bare reads a word that does not start with a quote. It can have quoted parts.
func (p *pwsh) bare(w *word) error {
	for !p.ends() {
		var err error
		switch p.peek() {
		case '\'':
			err = p.single(w)
		case '"':
			p.i++
			err = p.double(w, '"')
		case '`':
			err = p.escape(w)
		case '$':
			err = p.dollar(w)
		case '(', '{', '<', '>':
			err = errSyntax
		case '*', '?', '[':
			w.Glob = true
			w.add(p.s[p.i:p.i+1], false)
			p.i++
		default:
			// PowerShell takes these long dashes for a normal one.
			if p.has("\u2013") || p.has("\u2014") || p.has("\u2015") {
				return errCharacter
			}
			err = p.addRune(w)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *pwsh) single(w *word) error {
	w.Quoted = true
	for {
		p.i++
		end := strings.IndexByte(p.s[p.i:], '\'')
		if end < 0 {
			return errQuote
		}
		w.add(p.s[p.i:p.i+end], true)
		p.i += end + 1
		if p.peek() != '\'' {
			return nil
		}
		w.add("'", true)
	}
}

// double reads double-quoted text up to end, or up to the end of the text when end is 0.
func (p *pwsh) double(w *word, end byte) error {
	w.Quoted = true
	for !p.eof() {
		var err error
		switch c := p.peek(); {
		case c == end:
			p.i++
			if p.peek() != end {
				return nil
			}
			w.add(p.s[p.i:p.i+1], true)
			p.i++
		case c == '`':
			err = p.escape(w)
		case c == '$':
			err = p.dollar(w)
		default:
			w.add(p.s[p.i:p.i+1], true)
			p.i++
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

// escape reads a backtick and the character after it.
func (p *pwsh) escape(w *word) error {
	p.i++
	switch c := p.peek(); c {
	case 'n':
		w.add("\n", true)
	case 't':
		w.add("\t", true)
	case 'r':
		w.add("\r", true)
	case 0, ' ', '\t', '\n', '0', 'a', 'b', 'e', 'f', 'u', 'v':
		return errExpansion // control characters, and escapes that differ between versions
	default:
		if c > 127 {
			return errExpansion
		}
		w.add(p.s[p.i:p.i+1], true)
	}
	p.i++
	return nil
}

func (p *pwsh) dollar(w *word) error {
	if p.has("$(") {
		return p.substitute(w)
	}
	name := pwshVariable.FindString(p.s[p.i:])
	if name == "" {
		p.i++
		if c := p.peek(); c == '{' || c == ':' || c > 127 {
			return errExpansion
		}
		w.addDollar()
		return nil
	}
	p.i += len(name)
	// The name could go on: $x:y and $x? are other variables.
	if c := p.peek(); c == ':' || c == '?' || c > 127 {
		return errExpansion
	}
	w.addDynamic(name, isNameByte(name[len(name)-1]))
	return nil
}

// substitute reads (...), $(...) or @(...). The commands in it run too.
func (p *pwsh) substitute(w *word) error {
	start := p.i
	p.i += strings.IndexByte(p.s[p.i:], '(') + 1
	commands, err := p.list(')')
	if err != nil {
		return err
	}
	p.inner = append(p.inner, commands...)
	w.addDynamic(p.s[start:p.i], false)
	return nil
}

// hereString reads @'...'@ or @"..."@. The marks stand on their own lines.
func (p *pwsh) hereString(w *word) error {
	quote := p.s[p.i+1 : p.i+2]
	head, text, _ := strings.Cut(p.s[p.i+2:], "\n")
	if strings.TrimSpace(head) != "" {
		return errSyntax
	}
	// The newline of the first line counts, so that an empty text is found too.
	end := strings.Index("\n"+text, "\n"+quote+"@")
	if end < 0 {
		return errQuote
	}
	p.i += 2 + len(head) + 1 + end + 2
	body := text[:max(end-1, 0)]
	w.Quoted = true
	if quote == "'" {
		w.add(body, true)
		return nil
	}
	return p.within(body, func() error { return p.double(w, 0) })
}
