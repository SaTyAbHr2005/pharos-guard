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
	p := &pwsh{source: source{s: text, env: start.set(webClean, one(Word{Text: "clean"}))}}
	out, _, err := p.list(0)
	if err == nil {
		out, err = p.uncalled(out)
	}
	if err != nil {
		return nil, err
	}
	return p.finish(out)
}

type pwsh struct {
	source
	up    value    // what the pipe brings to the command at hand
	glued bool     // the last value had a .Name, a [0] or a call behind it
	moved bool     // the current folder changed. The calls of .NET do not follow it
	leaks []string // variables that a function set for its caller

	touched []*int // the tables that changed, in this order
	doubts  int    // how often something changed that cannot be told
	mixed   int    // how often a fresh value got a part that can be shared
	lost    int    // how often any variable could change, also one of a caller
}

// answer is one statement: its commands, or a value that runs nothing by itself.
type answer struct {
	out  []Command
	v    value
	pure bool   // it is only a value, which PowerShell prints when nothing takes it
	raw  string // the value as it is written
}

// arg is one argument of a call: -Name, or a value.
type arg struct {
	option string
	v      value
}

var (
	pwshTilde = regexp.MustCompile(`^~(?:[/\\]|$)`)
	// $x = and [int]$x += and the like. The sign == does not exist here.
	pwshSet = regexp.MustCompile(`^(\[[A-Za-z_][A-Za-z0-9_.]*(?:\[\])?\][ \t]*)?\$(?:([A-Za-z]+):([A-Za-z_][A-Za-z0-9_]*)|([A-Za-z_][A-Za-z0-9_]*))[ \t]*(=|\+=|-=|\*=|/=|%=)`)
	// $x.a.b = and $x['a'] =
	pwshSetPart = regexp.MustCompile(`^\$([A-Za-z_][A-Za-z0-9_]*)((?:\.[A-Za-z_][A-Za-z0-9_-]*|\[(?:'[^'\n]*'|"[^"$` + "`" + `\n]*"|\$?[A-Za-z0-9_]+)\])+)[ \t]*(=|\+=|-=)`)
	pwshSetMany = regexp.MustCompile(`^\$[A-Za-z_][A-Za-z0-9_]*(?:[ \t]*,[ \t]*\$[A-Za-z_][A-Za-z0-9_]*)+[ \t]*=`)
	pwshSetType = regexp.MustCompile(`^(?i:\[(?:System\.)?(?:Console\]::(?:Output|Input)Encoding|Net\.ServicePointManager\]::SecurityProtocol))[ \t]*=`)
	pwshAnyName = regexp.MustCompile(`\$([A-Za-z_][A-Za-z0-9_]*)`)
	// These change how PowerShell itself works.
	pwshOwn      = regexp.MustCompile(`(?i)^(?:PS.*|HOME|PWD|PROFILE|ExecutionContext|OutputEncoding|OFS|input|args|this|_|true|false|null)$`)
	pwshNumber   = regexp.MustCompile(`^(?i:0x[0-9a-f]+|[0-9]+(?:\.[0-9]+)?(?:e[+-]?[0-9]+)?[dl]?(?:[kmgtp]b)?)`)
	pwshOp       = regexp.MustCompile(`^(?:([1-6*]>&[12])|[1-6*]?(>>?))`)
	pwshVariable = regexp.MustCompile(`^\$(?:([A-Za-z]+):([A-Za-z_][A-Za-z0-9_]*)|([A-Za-z0-9_]+)|\{(?:(?i:(env)):)?([A-Za-z0-9_]+)\}|([$?^]))`)
	pwshOption   = regexp.MustCompile(`^-[A-Za-z_?][A-Za-z0-9_?=+/\\*%!~^@#-]*`)
	pwshStart    = regexp.MustCompile(`^(?:[A-Za-z0-9_./\\~]|[%?]$)`)
	pwshValue    = regexp.MustCompile(`^(?:['"$(@{\[!,+]|-[0-9.($]|--|(?i:-(?:not|bnot|split|join)\b))`)
	pwshGlued    = regexp.MustCompile(`^(?:[%?]|[A-Za-z][A-Za-z-]*)\{`)
	pwshCase     = regexp.MustCompile(`^[A-Za-z0-9_.*?-]+`)
	pwshCounts   = regexp.MustCompile(`^(?:(?:\+\+|--)\$[A-Za-z0-9_]+|\$[A-Za-z0-9_]+(?:\+\+|--))$`)
	pwshRequires = regexp.MustCompile(`(?i)^#requires`)
	pwshWord     = regexp.MustCompile(`^[A-Za-z]+`)
	pwshLabel    = regexp.MustCompile(`^:[A-Za-z_][A-Za-z0-9_]*[ \t]+`)
	pwshDefine   = regexp.MustCompile(`^(?i:function|filter)[ \t]+([A-Za-z_][A-Za-z0-9_-]*)[ \t]*`)
	pwshSwitches = regexp.MustCompile(`^(?i:-(?:regex|wildcard|exact|casesensitive))\b`)
	pwshEach     = regexp.MustCompile(`^\$([A-Za-z_][A-Za-z0-9_]*)[ \t\n]+(?i:in)\b`)
	pwshCatch    = regexp.MustCompile(`^(?:[ \t\n]*,?[ \t\n]*\[[A-Za-z0-9_.]+\])*`)
	eachOption   = regexp.MustCompile(`(?i)^-(?:Begin|Process|End|MemberName)$`)
	// ForEach-Object Name reads a property, or calls the method with this name.
	eachMember = regexp.MustCompile(`(?i)^(?:Name|FullName|BaseName|Extension|Length|Count|Key|Value|Line|Id|ToString|Trim|ToUpper|ToLower)$`)
	// PowerShell also takes the short forms -e, -ec and -enc, which other programs use for other things.
	encoded      = regexp.MustCompile(`(?i)^[-/]encoded[a-z]*$`)
	encodedShort = regexp.MustCompile(`(?i)^[-/](?:e|ec|en|enc[a-z]*)$`)
	pwshDrive    = regexp.MustCompile(`(?i)^(?:[a-z.]+\\[a-z]+::|variable:|env:|function:|alias:)`)
	pwshName     = regexp.MustCompile(`(?i)(?:^|[/\\])(?:powershell|pwsh)(?:\.exe)?$`)
	setsVariable = regexp.MustCompile(`(?i)^-(?:[a-z]*variable|ov|ev|wv|iv|pv)$`)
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

// pwshAliases are the short names of PowerShell 5.1 and 7. An alias wins over a
// function with the same name, so for these names both are read.
var pwshAliases = strings.Fields("% ? ac asnp cat cd cfs chdir clc clear clhy cli clp cls clv cnsn compare copy cp cpi cpp curl cvpa dbp del diff dir dnsn ebp echo " +
	"epal epcsv epsn erase etsn exsn fc fhx fl foreach ft fw gal gbp gc gcb gci gcm gcs gdr gerr ghy gi gin gjb gl gm gmo gp gps gpv group gsn gsnp gsv gtz gu gv gwmi h history icm iex ihy ii inmo ipal ipcsv ipmo ipsn irm ise iwmi iwr " +
	"kill lp ls man md measure mi mount move mp mv nal ndr ni nmo npssc nsn nv ogv oh popd ps pushd pwd r rbp rcjb rcsn rd rdr ren ri rjb rm rmdir rmo rni rnp rp rsn rsnp rujb rv rvpa rwmi sajb sal saps sasv sbp sc scb select set shcm si sl sleep " +
	"sls sort sp spjb spps spsv start stz sujb sv swmi tee trcm type wget where wjb write")

// refuse is for text that depends on a value. Where only the end of a part is
// looked for, no value is known yet.
func (p *pwsh) refuse(err error) error {
	if p.dry {
		return nil
	}
	return err
}

// list reads statements up to the closing character, or to the end of the text
// when it is 0. In brackets, a single value is given back and not printed.
func (p *pwsh) list(closer byte) ([]Command, value, error) {
	if err := p.enter(); err != nil {
		return nil, value{}, err
	}
	inner := p.inner
	p.inner = nil
	defer func() {
		p.leave()
		p.inner = inner
	}()

	var out []Command
	var v value
	count, chained, done := 0, false, true
	for {
		if err := p.blanks(true); err != nil {
			return nil, v, err
		}
		if p.eof() || p.peek() == closer {
			if chained {
				return nil, v, errSyntax
			}
			if p.eof() && closer != 0 {
				return nil, v, errQuote
			}
			if closer != 0 {
				p.i++
			}
			if count != 1 {
				v = p.result(out)
			}
			return out, v, nil
		}
		if p.peek() == ';' && !chained {
			p.i++
			done = true
			continue
		}
		if !done {
			return nil, v, errSyntax
		}
		before := p.env
		one, block, err := p.statement()
		if err != nil {
			return nil, v, err
		}
		if chained { // it runs only when the one before it worked, or failed
			p.env = merge(before, p.env)
		}
		count++
		if v = one.v; one.pure {
			at := p.i
			if err := p.blanks(true); err != nil {
				return nil, v, err
			}
			if closer != ')' || p.peek() != closer || count > 1 {
				words, err := p.words(one.v, one.raw)
				if err != nil {
					return nil, v, err
				}
				one.out = []Command{{Words: append([]Word{{Text: "Write-Output"}}, words...)}}
			}
			p.i = at
		}
		out, p.inner = append(append(out, p.inner...), one.out...), nil
		if err := p.blanks(false); err != nil {
			return nil, v, err
		}
		chained, done = false, block
		switch {
		case p.has("&&"), p.has("||"):
			p.i += 2
			chained, done = true, true
		case p.eof(), p.peek() == '\n', p.peek() == ';', p.peek() == closer:
			done = true
		case !block:
			return nil, v, errSyntax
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

// keyword returns the word of the language at this place, or "".
func (p *pwsh) keyword() string {
	word := pwshWord.FindString(p.s[p.i:])
	next := byte(0)
	if p.i+len(word) < len(p.s) {
		next = p.s[p.i+len(word)]
	}
	if word = strings.ToLower(word); pwshKeywords[word] && strings.IndexByte("-_.\\/:0123456789", next) < 0 {
		return word
	}
	return ""
}

// next moves to one of these words when it comes after spaces and new lines.
func (p *pwsh) next(words ...string) (string, error) {
	at := p.i
	if err := p.blanks(true); err != nil {
		return "", err
	}
	word := p.keyword()
	if word == "" || !slices.Contains(words, word) {
		p.i = at
		return "", nil
	}
	p.i += len(word)
	return word, nil
}

// group reads ( ... ), as after if.
func (p *pwsh) group() ([]Command, value, error) {
	if err := p.blanks(true); err != nil {
		return nil, value{}, err
	}
	if p.peek() != '(' {
		return nil, value{}, errSyntax
	}
	p.i++
	return p.list(')')
}

// body reads { ... } after a word of the language. It runs in the same scope.
func (p *pwsh) body() ([]Command, error) {
	if err := p.blanks(true); err != nil {
		return nil, err
	}
	if p.peek() != '{' {
		return nil, errSyntax
	}
	p.i++
	out, _, err := p.list('}')
	return out, err
}

// statement also says whether it ended with a block, after which no ; is needed.
func (p *pwsh) statement() (answer, bool, error) {
	if label := pwshLabel.FindString(p.s[p.i:]); label != "" {
		p.i += len(label)
	}
	word := p.keyword()
	var out []Command
	var err error
	switch word {
	case "":
		one, err := p.assignment()
		return one, false, err
	case "if":
		p.i += len(word)
		out, err = p.conditional()
	case "switch":
		p.i += len(word)
		out, err = p.selection()
	case "foreach":
		p.i += len(word)
		out, err = p.foreach()
	case "for":
		p.i += len(word)
		out, err = p.counting()
	case "while":
		p.i += len(word)
		out, err = p.repeat(func() ([]Command, error) {
			asked, _, err := p.group()
			if err != nil {
				return nil, err
			}
			part, err := p.body()
			return append(asked, part...), err
		})
	case "do":
		p.i += len(word)
		out, err = p.repeat(func() ([]Command, error) {
			part, err := p.body()
			if err != nil {
				return nil, err
			}
			if end, err := p.next("while", "until"); err != nil || end == "" {
				return nil, errSyntax
			}
			asked, _, err := p.group()
			return append(part, asked...), err
		})
	case "try":
		p.i += len(word)
		out, err = p.attempt()
	case "trap":
		p.i += len(word)
		p.i += len(pwshCatch.FindString(p.s[p.i:]))
		mark := len(p.events)
		p.watched++
		before := p.env
		out, err = p.body()
		p.env = before
		if p.watched--; err == nil && len(p.events) > mark {
			err = errVariable // it runs later, at a place that nobody can tell
		}
	case "function", "filter":
		return answer{}, true, p.definition()
	case "begin", "process", "end":
		p.i += len(word)
		out, err = p.body()
	case "return", "throw", "exit":
		p.i += len(word)
		if err := p.blanks(false); err != nil {
			return answer{}, false, err
		}
		if p.eof() || strings.IndexByte("\n;)}", p.peek()) >= 0 {
			p.assigned = true
			return answer{}, false, nil
		}
		one, err := p.pipeline()
		return one, false, err
	case "break", "continue":
		p.i += len(word)
		if err := p.blanks(false); err != nil {
			return answer{}, false, err
		}
		p.i += len(pwshWord.FindString(p.s[p.i:]))
		p.assigned = true
		return answer{}, false, nil
	default:
		err = errSyntax
	}
	p.assigned = true
	return answer{out: out}, true, err
}

func (p *pwsh) conditional() ([]Command, error) {
	var out []Command
	var ends *env
	for {
		asked, _, err := p.group()
		if err != nil {
			return nil, err
		}
		before := p.env
		part, err := p.body()
		if err != nil {
			return nil, err
		}
		out = append(append(out, asked...), part...)
		ends, p.env = merge(ends, p.env), before
		word, err := p.next("elseif", "else")
		if err != nil {
			return nil, err
		}
		if word == "elseif" {
			continue
		}
		if word == "else" {
			if part, err = p.body(); err != nil {
				return nil, err
			}
			out = append(out, part...)
		}
		p.env = merge(ends, p.env)
		return out, nil
	}
}

// selection reads switch. Every part may run, also one after the other.
func (p *pwsh) selection() ([]Command, error) {
	for {
		if err := p.blanks(true); err != nil {
			return nil, err
		}
		flag := pwshSwitches.FindString(p.s[p.i:])
		if flag == "" {
			break
		}
		p.i += len(flag)
	}
	out, v, err := p.group() // -File reads a file, and is no group
	if err != nil {
		return nil, err
	}
	if err := p.blanks(true); err != nil {
		return nil, err
	}
	if p.peek() != '{' {
		return nil, errSyntax
	}
	p.i++
	return out, p.withItem(v, func() error {
		for {
			if err := p.blanks(true); err != nil {
				return err
			}
			switch p.peek() {
			case 0:
				return errQuote
			case '}':
				p.i++
				return nil
			case ';':
				p.i++
				continue
			case '{':
				asked, err := p.body()
				if err != nil {
					return err
				}
				out = append(out, asked...)
			case '\'', '"', '$', '(':
				if _, _, err := p.operand(); err != nil {
					return err
				}
			default:
				word := pwshCase.FindString(p.s[p.i:])
				if word == "" {
					return errSyntax
				}
				p.i += len(word)
			}
			before := p.env
			part, err := p.body()
			if err != nil {
				return err
			}
			out = append(append(out, p.inner...), part...)
			p.inner, p.env = nil, merge(before, p.env)
		}
	})
}

// withItem sets $_ while something is read.
func (p *pwsh) withItem(v value, read func() error) error {
	old := p.env.vars["_"]
	p.env = p.env.set("_", v)
	err := read()
	p.env = p.env.set("_", old)
	return err
}

func (p *pwsh) foreach() ([]Command, error) {
	if err := p.blanks(true); err != nil {
		return nil, err
	}
	if p.peek() != '(' {
		return nil, errSyntax // -Parallel
	}
	p.i++
	if err := p.blanks(true); err != nil {
		return nil, err
	}
	head := pwshEach.FindStringSubmatch(p.s[p.i:])
	if head == nil || pwshOwn.MatchString(head[1]) {
		return nil, errSyntax
	}
	p.i += len(head[0])
	asked, v, err := p.list(')')
	if err != nil {
		return nil, err
	}
	part, err := p.each(strings.ToLower(head[1]), p.items(v), p.body)
	return append(asked, part...), err
}

// items are the values that a loop goes through.
func (p *pwsh) items(v value) []value {
	if p.dry {
		return nil
	}
	if v.known() {
		return p.rounds(v)
	}
	return []value{v}
}

func (p *pwsh) counting() ([]Command, error) {
	if err := p.blanks(true); err != nil {
		return nil, err
	}
	if p.peek() != '(' {
		return nil, errSyntax
	}
	p.i++
	var out []Command
	// part reads one of the three parts, up to the sign behind it.
	part := func(end byte) error {
		if err := p.blanks(true); err != nil {
			return err
		}
		if p.peek() != end {
			one, _, err := p.statement()
			if err != nil {
				return err
			}
			out = append(append(out, p.inner...), one.out...)
			p.inner = nil
			if err := p.blanks(true); err != nil {
				return err
			}
		}
		if p.peek() != end {
			return errSyntax
		}
		p.i++
		return nil
	}
	if err := part(';'); err != nil {
		return nil, err
	}
	first := out
	loop, err := p.repeat(func() ([]Command, error) {
		out = nil
		if err := part(';'); err != nil {
			return nil, err
		}
		// The third part runs after the body.
		at, before, dry, asked := p.i, p.env, p.dry, out
		p.dry = true
		if err := part(')'); err != nil {
			return nil, err
		}
		p.dry, p.env, p.inner = dry, before, nil
		body, err := p.body()
		if err != nil {
			return nil, err
		}
		end := p.i
		p.i, out = at, nil
		if err := part(')'); err != nil {
			return nil, err
		}
		p.i = end
		return append(append(asked, body...), out...), nil
	})
	return append(first, loop...), err
}

func (p *pwsh) attempt() ([]Command, error) {
	p.watched++
	defer func() { p.watched-- }()
	before, mark := p.env, len(p.events)
	out, err := p.body()
	if err != nil {
		return nil, err
	}
	// An error can come at any place.
	ends, caught := p.env, merge(before, p.env).after(p.events[mark:])
	found := false
	for {
		word, err := p.next("catch", "finally")
		if err != nil {
			return nil, err
		}
		if word == "" {
			break
		}
		found = true
		p.env = caught
		if word == "catch" {
			p.i += len(pwshCatch.FindString(p.s[p.i:]))
		} else {
			p.env = merge(ends, caught)
		}
		var part []Command
		err = p.withItem(value{plain: true}, func() error {
			part, err = p.body()
			return err
		})
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
		if word == "finally" {
			ends = p.env
			break
		}
		ends = merge(ends, p.env)
	}
	if !found {
		return nil, errSyntax
	}
	p.env = ends
	return out, nil
}

// definition reads a function. Its body is only looked through here, and read when it is called.
func (p *pwsh) definition() error {
	head := pwshDefine.FindStringSubmatch(p.s[p.i:])
	if head == nil {
		return errSyntax
	}
	p.i += len(head[0])
	params := ""
	if p.peek() == '(' {
		p.i++
		at := p.i
		if err := p.look(func() error {
			_, err := p.params()
			return err
		}); err != nil {
			return err
		}
		params = "param(" + p.s[at:p.i] + "\n"
	}
	if err := p.blanks(true); err != nil {
		return err
	}
	body, err := p.blockText()
	if err != nil {
		return err
	}
	p.assigned = true
	if p.dry {
		return nil
	}
	name := strings.ToLower(head[1])
	p.env = p.env.define(name, p.function(params+body))
	if slices.Contains(pwshAliases, name) {
		perhaps := map[string]bool{name: true}
		for other, is := range p.env.perhaps {
			perhaps[other] = perhaps[other] || is
		}
		next := *p.env
		next.perhaps, p.env = perhaps, &next
	}
	return nil
}

// look reads something only to find its end.
func (p *pwsh) look(read func() error) error {
	before, inner, dry := p.env, p.inner, p.dry
	p.env, p.inner, p.dry = &env{}, nil, true
	err := read()
	p.env, p.inner, p.dry = before, inner, dry
	return err
}

// blockText returns the text between { and }.
func (p *pwsh) blockText() (string, error) {
	if p.peek() != '{' {
		return "", errSyntax
	}
	p.i++
	at := p.i
	err := p.look(func() error {
		if _, err := p.param(); err != nil {
			return err
		}
		_, _, err := p.list('}')
		return err
	})
	if err != nil {
		return "", err
	}
	return p.s[at : p.i-1], nil
}

// param is one parameter of a function.
type param struct {
	name  string
	v     value
	flips bool // a switch, which takes no value
}

// param reads param( ... ) at the start of a body, if it is there.
func (p *pwsh) param() ([]param, error) {
	at := p.i
	for {
		if err := p.blanks(true); err != nil {
			return nil, err
		}
		if !p.has("[") {
			break
		}
		if _, err := p.squares(); err != nil { // [CmdletBinding()]
			p.i = at
			return nil, nil
		}
	}
	if p.keyword() != "param" {
		p.i = at
		return nil, nil
	}
	p.i += len("param")
	if err := p.blanks(true); err != nil {
		return nil, err
	}
	if p.peek() != '(' {
		return nil, errSyntax
	}
	p.i++
	return p.params()
}

// squares skips [ ... ] with a type or an attribute in it.
func (p *pwsh) squares() (string, error) {
	at, depth := p.i, 0
	for ; !p.eof(); p.i++ {
		switch c := p.peek(); c {
		case '[':
			depth++
		case ']':
			if depth--; depth == 0 {
				p.i++
				return strings.ToLower(p.s[at:p.i]), nil
			}
		case '\'':
			end := strings.IndexByte(p.s[p.i+1:], '\'')
			if end < 0 {
				return "", errQuote
			}
			p.i += end + 1
		case '{', '`', '"', '#', ';':
			return "", errSyntax // code in it, or something that could hide it
		case '$':
			if !strings.HasPrefix(strings.ToLower(p.s[p.i:]), "$true") && !strings.HasPrefix(strings.ToLower(p.s[p.i:]), "$false") {
				return "", errSyntax
			}
		}
	}
	return "", errQuote
}

func (p *pwsh) params() ([]param, error) {
	var list []param
	for {
		one := param{}
		for {
			if err := p.blanks(true); err != nil {
				return nil, err
			}
			if p.peek() != '[' {
				break
			}
			kind, err := p.squares()
			if err != nil {
				return nil, err
			}
			one.flips = one.flips || kind == "[switch]" || kind == "[bool]"
		}
		if p.peek() == ')' && len(list) == 0 {
			p.i++
			return nil, nil
		}
		m := pwshVariable.FindStringSubmatch(p.s[p.i:])
		if m == nil || m[3] == "" || pwshOwn.MatchString(m[3]) || len(list) >= maxValues {
			return nil, errSyntax
		}
		p.i += len(m[0])
		one.name = strings.ToLower(m[3])
		if err := p.blanks(true); err != nil {
			return nil, err
		}
		if p.peek() == '=' {
			p.i++
			if err := p.blanks(true); err != nil {
				return nil, err
			}
			v, err := p.expression(false)
			if err != nil {
				return nil, err
			}
			one.v = v
			if err := p.blanks(true); err != nil {
				return nil, err
			}
		}
		list = append(list, one)
		c := p.peek()
		p.i++
		if c == ')' {
			return list, nil
		}
		if c != ',' {
			return nil, errSyntax
		}
	}
}

// call reads the body of a function or block with its arguments. A block of
// ForEach-Object runs in the scope around it, everything else in its own.
func (p *pwsh) call(f *function, args []arg, item value, own bool) ([]Command, value, error) {
	if slices.Contains(p.calls, f) {
		return nil, value{}, errDepth // it calls itself
	}
	if err := p.enter(); err != nil {
		return nil, value{}, err
	}
	calls, before, mark, leaks, up := p.calls, p.env, len(p.events), p.leaks, p.up
	touched, doubts, mixed, lost, web := len(p.touched), p.doubts, p.mixed, p.lost, false
	p.calls, p.leaks = append(slices.Clip(calls), f), nil
	p.watched++
	f.called = true
	var out []Command
	var v value
	err := p.within(f.body, func() error {
		p.env = p.env.set("_", item)
		params, err := p.param()
		if err != nil {
			return err
		}
		if params != nil || args != nil {
			p.bind(params, args)
		}
		var inner []Command
		inner, p.inner = p.inner, nil
		out, v, err = p.list(0)
		out = append(p.inner, out...)
		p.inner = inner
		return err
	})
	if own {
		web = p.env.vars[webClean].known()
		p.env = before
		for _, name := range p.leaks {
			p.assign(name, value{})
		}
		// Its variables are gone, but what it did to a table of the caller stays.
		for _, id := range p.touched[touched:] {
			p.replace(id, value{plain: true})
		}
		if p.doubts > doubts {
			p.unsure()
		}
		if p.lost > lost {
			p.forget()
		}
		if p.mixed > mixed {
			p.putInside(value{})
		}
		if !web && before.vars[webClean].known() {
			p.assign(webClean, value{})
		}
	} else {
		if returns.MatchString(strings.ToLower(f.body)) {
			p.env = p.env.after(p.events[mark:])
		}
		p.env = p.env.set("_", before.vars["_"])
	}
	p.leave()
	p.watched--
	p.calls, p.up = calls, up
	p.leaks = append(leaks, p.leaks...) // the caller can be a function too
	return out, v, err
}

// bind gives the arguments to the parameters. When it is not clear which one
// goes where, none of them is known.
func (p *pwsh) bind(params []param, args []arg) {
	given, taken, clear := map[string]value{}, map[string]bool{}, true
	var rest []value
	for i := 0; i < len(args); i++ {
		if args[i].option == "" {
			rest = append(rest, args[i].v)
			continue
		}
		short := strings.ToLower(strings.TrimPrefix(args[i].option, "-"))
		at := slices.IndexFunc(params, func(one param) bool { return one.name == short })
		if at < 0 {
			fits := func(one param) bool { return strings.HasPrefix(one.name, short) }
			at = slices.IndexFunc(params, fits)
			clear = clear && at >= 0 && !slices.ContainsFunc(params[max(at, 0)+min(1, len(params)):], fits)
		}
		if at < 0 || taken[params[at].name] {
			clear = false
			continue
		}
		name := params[at].name
		taken[name] = true
		if params[at].flips {
			given[name] = value{plain: true}
			continue
		}
		if i+1 >= len(args) || args[i+1].option != "" {
			clear = false
			continue
		}
		i++
		given[name] = args[i].v
	}
	for _, one := range params {
		switch v, there := given[one.name]; {
		case !clear:
			p.env = p.env.set(one.name, value{})
		case there:
			p.env = p.env.set(one.name, v)
		case !one.flips && len(rest) > 0:
			p.env = p.env.set(one.name, rest[0])
			rest = rest[1:]
		default:
			p.env = p.env.set(one.name, one.v)
		}
	}
	all := value{alts: [][]Word{{}}, list: true}
	for _, v := range rest {
		if w, one := v.single(); one && all.known() {
			all.alts[0] = append(all.alts[0], w)
		} else {
			all = value{}
		}
	}
	if !clear {
		all = value{}
	}
	p.env = p.env.set("args", all)
}

// uncalled adds the functions and blocks that nothing here calls. Something else may call them later.
func (p *pwsh) uncalled(out []Command) ([]Command, error) {
	for i := 0; i < len(p.defined); i++ {
		if p.defined[i].called {
			continue
		}
		p.env, p.inner = &env{funcs: p.env.funcs, perhaps: p.env.perhaps}, nil
		commands, _, err := p.call(p.defined[i], nil, value{}, true)
		if err != nil {
			return nil, err
		}
		out = append(append(out, p.inner...), commands...)
	}
	return out, nil
}

// assignment reads $x = ... and everything else that is one pipeline.
func (p *pwsh) assignment() (answer, error) {
	rest := p.s[p.i:]
	if m := pwshSet.FindStringSubmatch(rest); m != nil {
		out, err := p.choices(func() ([]Command, error) { return p.set(m) })
		return answer{out: out}, err
	}
	if m := pwshSetPart.FindStringSubmatch(rest); m != nil {
		out, err := p.choices(func() ([]Command, error) { return p.setPart(m) })
		return answer{out: out}, err
	}
	if head := pwshSetMany.FindString(rest); head != "" {
		names := pwshAnyName.FindAllStringSubmatch(head, -1)
		if slices.ContainsFunc(names, func(m []string) bool { return pwshOwn.MatchString(m[1]) && !strings.EqualFold(m[1], "null") }) {
			return answer{}, errVariable
		}
		p.i += len(head)
		out, v, err := p.right()
		for _, m := range names {
			p.assign(strings.ToLower(m[1]), value{plain: v.data()})
		}
		return answer{out: out}, err
	}
	if head := pwshSetType.FindString(rest); head != "" {
		p.i += len(head)
		out, _, err := p.right()
		return answer{out: out}, err
	}
	return p.pipeline()
}

// right reads what stands behind =. It can be a whole statement, such as if.
func (p *pwsh) right() ([]Command, value, error) {
	p.assigned = true
	if err := p.blanks(true); err != nil {
		return nil, value{}, err
	}
	one, _, err := p.statement()
	if err != nil {
		return nil, value{}, err
	}
	if !one.pure && one.v.same(value{}) {
		one.v = p.result(one.out)
	}
	return one.out, one.v, nil
}

func (p *pwsh) set(m []string) ([]Command, error) {
	kind, scope, name := strings.ToLower(strings.Trim(m[1], "[] \t")), strings.ToLower(m[2]), strings.ToLower(m[3]+m[4])
	sets := m[5][0]
	switch scope {
	case "":
		if pwshOwn.MatchString(name) && name != "null" {
			return nil, errVariable
		}
	case "env":
		if ChangesRun(name) {
			return nil, errVariable
		}
		name = "env:" + name
	case "script", "global", "local", "private":
		if pwshOwn.MatchString(name) {
			return nil, errVariable
		}
	default: // $function:x and $alias:x
		return nil, errVariable
	}
	p.i += len(m[0])
	out, v, err := p.right()
	if err != nil {
		return nil, err
	}
	if sets != '=' {
		v = p.combine([]string{string(sets)}, []value{p.hold(name), v})
	}
	if kind != "" {
		v = cast(kind, v)
	}
	switch scope {
	case "env": // the whole program has one
		p.leaks = append(p.leaks, name)
	case "script", "global": // it can be another variable than the one with the same name here
		v = value{}
		p.leaks = append(p.leaks, name)
	case "private": // a function that is called from here sees another variable
		v = value{}
	}
	if name != "null" {
		p.assign(name, v)
	}
	return out, nil
}

// setPart reads $x.a = ... and $x['a'] = ... Only data may be changed this way.
// On other things, such as files, it changes something outside.
func (p *pwsh) setPart(m []string) ([]Command, error) {
	name := strings.ToLower(m[1])
	old := p.hold(name)
	if !old.data() || pwshOwn.MatchString(name) {
		if err := p.refuse(errVariable); err != nil {
			return nil, err
		}
	}
	p.i += len(m[0])
	out, v, err := p.right()
	if err != nil {
		return nil, err
	}
	key := strings.Trim(m[2], `.[]'"`)
	direct := !strings.ContainsAny(key, `.[]'"$`)
	if webSettings.MatchString(m[2]) {
		p.assign(webClean, value{})
	}
	switch {
	case old.table != nil && direct && m[3] == "=":
		p.change(old.table, old.table.with(key, v))
	case old.fresh && direct: // its parts are not known anyway, and nothing else holds it
		p.putInside(v)
	default:
		p.unsure()
	}
	return out, nil
}

// change replaces a table everywhere, because every name for it is a reference.
func (p *pwsh) change(old, now *table) {
	p.touched = append(p.touched, old.id)
	p.replace(old.id, value{table: now})
}

func (p *pwsh) replace(id *int, now value) {
	for name, v := range p.env.vars {
		switch {
		case v.table != nil && v.table.id == id:
			p.assign(name, now)
		case v.holds(id):
			p.assign(name, value{plain: true})
		}
	}
}

// unsure is for a change of something that cannot be told. Every table and
// list can be another name for it, so none of them is known any more.
func (p *pwsh) unsure() {
	p.doubts++
	for name, v := range p.env.vars {
		if v.table != nil || v.list || v.fresh {
			p.assign(name, value{plain: true})
		}
	}
}

// putInside is for a value that became a part of a fresh one. When the value can
// be a table, something else holds it too, so nothing counts as fresh any more.
func (p *pwsh) putInside(values ...value) {
	if !shareable(values) {
		return
	}
	p.mixed++
	for name, v := range p.env.vars {
		if v.fresh {
			p.assign(name, value{plain: true})
		}
	}
}

func shareable(values []value) bool {
	return slices.ContainsFunc(values, func(v value) bool { return !v.known() && !v.fresh })
}

// webClean is no variable of PowerShell. It holds something as long as no web
// client got headers, a proxy or the like.
const webClean = "(web)"

var webSettings = regexp.MustCompile(`(?i)header|proxy|credential|querystring|baseaddress|cookie`)

// pipeline reads one pipeline, once for every value that its variables can have.
func (p *pwsh) pipeline() (answer, error) {
	var last answer
	var v value
	count := 0
	out, err := p.choices(func() ([]Command, error) {
		one, err := p.pipe()
		if err != nil || p.wanted != "" {
			return one.out, err
		}
		if count++; count == 1 {
			v = one.v
		} else {
			v = join(v, one.v)
		}
		last = one
		return one.out, nil
	})
	if err != nil {
		return answer{}, err
	}
	last.out, last.v = out, v
	return last, nil
}

func (p *pwsh) pipe() (answer, error) {
	var out []Command
	last := 1
	up := p.up
	defer func() { p.up = up }()
	for n := 0; ; n++ {
		one, err := p.element(n > 0)
		if err != nil {
			return answer{}, err
		}
		if err := p.blanks(false); err != nil {
			return answer{}, err
		}
		more := p.peek() == '|' && !p.has("||")
		if one.pure {
			if !more {
				return one, nil
			}
			words, err := p.words(one.v, one.raw)
			if err != nil {
				return answer{}, err
			}
			one.out = []Command{{Words: append([]Word{{Text: "Write-Output"}}, words...)}}
		}
		if n > 0 {
			piped(one.out, len(one.out) != 1 || last != 1)
		}
		last = len(one.out)
		out = append(out, one.out...)
		if !more {
			if n > 0 || one.v.same(value{}) {
				one.v = p.result(out)
			}
			return answer{out: out, v: one.v}, nil
		}
		if p.up = one.v; n > 0 || !one.pure {
			p.up = p.result(out)
		}
		p.i++
		if err := p.blanks(true); err != nil {
			return answer{}, err
		}
	}
}

func (p *pwsh) element(piped bool) (answer, error) {
	rest := p.s[p.i:]
	number := pwshNumber.FindString(rest)
	isNumber := number != "" && (len(number) == len(rest) || strings.IndexByte("_-\\/:", rest[len(number)]) < 0 && !isNameByte(rest[len(number)]) || rest[len(number)] == '-')
	if !pwshValue.MatchString(rest) && !isNumber {
		return p.command(piped)
	}
	if piped {
		return answer{}, errSyntax
	}
	if p.peek() == '(' {
		// Brackets around a whole command change nothing.
		at, before, inner, moved := p.i, p.env, p.inner[:len(p.inner):len(p.inner)], p.moved
		p.i++
		out, v, err := p.list(')')
		if err != nil {
			return answer{}, err
		}
		if err := p.blanks(false); err != nil {
			return answer{}, err
		}
		if len(out) > 0 && (p.ends() && p.peek() != ',' || p.peek() == '\n') && !p.has("&&") {
			return answer{out: out, v: v}, nil
		}
		p.i, p.env, p.inner, p.moved = at, before, inner, moved
	}
	at := p.i
	v, err := p.expression(true)
	if err != nil {
		return answer{}, err
	}
	raw := strings.TrimRight(p.s[at:p.i], " \t")
	out := Command{}
	for {
		if err := p.blanks(false); err != nil {
			return answer{}, err
		}
		op := pwshOp.FindStringSubmatch(p.s[p.i:])
		if op == nil {
			break
		}
		if err := p.redirect(&out, op); err != nil {
			return answer{}, err
		}
	}
	if pwshCounts.MatchString(raw) && p.peek() != '|' { // it prints nothing
		p.assigned = true
		return answer{v: v}, nil
	}
	if out.Redirects == nil {
		return answer{v: v, pure: true, raw: raw}, nil
	}
	words, err := p.words(v, raw)
	if err != nil {
		return answer{}, err
	}
	out.Words = append([]Word{{Text: "Write-Output"}}, words...)
	return answer{out: []Command{out}}, nil
}

// words turns a value into the words that a command gets. raw stays in the text when it is not known.
func (p *pwsh) words(v value, raw string) ([]Word, error) {
	if raw == "" {
		raw = "$null"
	}
	if !v.known() || len(v.alts) != 1 {
		w := Word{Text: raw, Dynamic: true}
		if v.from != nil {
			w.From = &Source{Mark: raw, Commands: v.from.Commands}
		}
		return []Word{w}, nil
	}
	var list []Word
	for _, one := range v.alts[0] {
		if one.Dynamic && homeValue.MatchString(raw) {
			one.Text = raw
		}
		w := &word{}
		if err := p.fill(w, one, false); err != nil {
			return nil, err
		}
		if err := w.close(raw, pwshTilde); err != nil {
			return nil, err
		}
		w.Quoted = !isNumber(w.Word) && !w.Dynamic
		list = append(list, w.Word)
	}
	return list, nil
}

func (p *pwsh) command(piped bool) (answer, error) {
	var name Word
	var block *function
	called := p.peek() == '&'
	switch {
	case called:
		p.i++
		if err := p.blanks(false); err != nil {
			return answer{}, err
		}
		if p.peek() == '{' {
			body, err := p.blockText()
			if err != nil {
				return answer{}, err
			}
			block = p.function(body)
			break
		}
		fallthrough
	default:
		at := p.i
		if called && strings.IndexByte("$('\"", p.peek()) >= 0 {
			v, raw, err := p.operand()
			if err != nil {
				return answer{}, err
			}
			if block = v.block; block != nil {
				break
			}
			words, err := p.words(v, raw)
			if err != nil {
				return answer{}, err
			}
			if len(words) != 1 || !p.ends() {
				return answer{}, errSyntax
			}
			name = words[0]
			name.From = nil
			break
		}
		if p.has(". ") {
			p.i++
			name = Word{Text: "."}
			break
		}
		w := &word{}
		if short := pwshGlued.FindString(p.s[p.i:]); short != "" { // %{ $_ }
			w.Text = short[:len(short)-1]
			p.i += len(w.Text)
		} else {
			var err error
			if w, err = p.word(); err != nil {
				return answer{}, err
			}
		}
		raw := p.s[at:p.i]
		lower := strings.ToLower(raw)
		if !called && (!pwshStart.MatchString(raw) || w.Dynamic || pwshKeywords[lower] && !(piped && lower == "foreach")) {
			return answer{}, errSyntax
		}
		if raw == "?" {
			w.Glob = false // the short name of Where-Object
		}
		name = w.Word
	}
	if p.peek() == ',' {
		return answer{}, errSyntax
	}
	if block != nil {
		out := Command{Words: []Word{{Text: "&"}}}
		args, err := p.arguments(&out)
		if err != nil {
			return answer{}, err
		}
		found, v, err := p.call(block, args, p.up, true)
		if err != nil {
			return answer{}, err
		}
		if out.Redirects != nil {
			found = spread(found, out)
		}
		p.assigned = true
		return answer{out: found, v: v}, nil
	}
	out := Command{Words: []Word{name}}
	args, err := p.arguments(&out)
	if err != nil {
		return answer{}, err
	}
	if err := checkNames(out.Words); err != nil {
		if err := p.refuse(err); err != nil {
			return answer{}, err
		}
	}
	if p.dry || name.Dynamic {
		return answer{out: []Command{out}}, nil
	}
	lower := strings.ToLower(name.Text)
	bodies := p.env.funcs[lower]
	if len(bodies) == 0 {
		return p.builtin(lower, out, args)
	}
	var all []Command
	var v value
	if p.env.perhaps[lower] {
		all = []Command{out}
	}
	for i, f := range bodies {
		found, one, err := p.call(f, args, p.up, true)
		if err != nil {
			return answer{}, err
		}
		all = append(all, found...)
		if i == 0 && !p.env.perhaps[lower] {
			v = one
		} else {
			v = join(v, one)
		}
	}
	if out.Redirects != nil {
		all = spread(all, out)
	}
	p.assigned = true
	return answer{out: all, v: v}, nil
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
		if each && !strings.HasPrefix(w.Text, "{") && !eachOption.MatchString(w.Text) && (w.Dynamic || !eachMember.MatchString(w.Text)) {
			return errSyntax
		}
		if encoded.MatchString(w.Text) || shell && encodedShort.MatchString(w.Text) {
			return errExpansion
		}
	}
	return nil
}

// arguments reads the rest of a command.
func (p *pwsh) arguments(out *Command) ([]arg, error) {
	var args []arg
	dashes := false
	afterWord := false // a comma may only follow another value
	add := func(option string, v value, words ...Word) error {
		if out.Words = append(out.Words, words...); len(out.Words) > maxWords {
			return errLimit
		}
		args = append(args, arg{option, v})
		return nil
	}
	for {
		if err := p.blanks(false); err != nil {
			return nil, err
		}
		if p.ends() && p.peek() != ',' {
			return args, p.step()
		}
		if op := pwshOp.FindStringSubmatch(p.s[p.i:]); op != nil {
			afterWord = false
			if err := p.redirect(out, op); err != nil {
				return nil, err
			}
			continue
		}
		comma := p.peek() == ','
		if comma {
			if !afterWord {
				return nil, errSyntax
			}
			p.i++
			if err := p.blanks(true); err != nil {
				return nil, err
			}
			if p.ends() {
				return nil, errSyntax
			}
		}
		at, c := p.i, p.peek()
		if c == '{' {
			w, f, err := p.block()
			if err != nil {
				return nil, err
			}
			if !p.ends() {
				return nil, errSyntax
			}
			if err := add("", value{block: f}, w); err != nil {
				return nil, err
			}
			afterWord = true
			continue
		}
		if c == '@' && at+1 < len(p.s) && isNameByte(p.s[at+1]) {
			if err := p.splat(add); err != nil {
				return nil, err
			}
			afterWord = false
			continue
		}
		var words []Word
		var v value
		option := ""
		if strings.IndexByte("$(@'\"", c) >= 0 && !p.has("@'") && !p.has(`@"`) {
			before, inner := p.env, p.inner[:len(p.inner):len(p.inner)]
			again := func() { p.i, p.env, p.inner = at, before, inner }
			found, raw, err := p.operand()
			if err != nil {
				return nil, err
			}
			next := p.peek()
			switch {
			case (next == '/' || next == '\\') && c == '$' && !strings.ContainsAny(raw, ".[(") || !p.ends() && c == '$' && strings.HasPrefix(raw, "$("):
				again() // $a/b and $a\b are paths
			case !p.ends():
				return nil, errSyntax
			case (c == '\'' || c == '"') && !p.glued:
				again() // a plain text, which can hold an unknown part
			default:
				v = found
				if v.table != nil {
					if err := p.runTable(v.table); err != nil {
						return nil, err
					}
				}
				if words, err = p.words(v, raw); err != nil {
					return nil, err
				}
			}
		}
		if words == nil {
			w, err := p.word()
			if err != nil {
				return nil, err
			}
			// After -- an option is plain text, so -a:b is one word again.
			if dashes && strings.HasSuffix(w.raw, ":") && !strings.HasSuffix(w.Text, ":") {
				return nil, errSyntax
			}
			dashes = dashes || w.raw == "--"
			if !dashes && w.raw[0] == '-' && len(w.raw) > 1 && !isNameByteNumber(w.raw[1]) {
				option = w.Text
			}
			words, v = []Word{w.Word}, valueOf(w.Word)
			if v.same(value{}) && !w.Dynamic {
				v = one(w.Word)
			}
			if odd(w.raw) { // a function gets 10 for 010, or 010 when it asks for a text
				v = value{plain: true}
			}
		}
		// -Force:$true is the same as -Force, and with $false it is not there.
		if (v.class == "$true" || v.class == "$false") && at > 0 && p.s[at-1] == ':' && len(args) > 0 && args[len(args)-1].option != "" {
			if v.class == "$false" {
				args, out.Words = args[:len(args)-1], out.Words[:len(out.Words)-1]
			}
			afterWord = false
			continue
		}
		if comma && len(args) > 0 { // a,b is one argument with two values
			last := &args[len(args)-1]
			last.v = several(last.v, v)
			if out.Words = append(out.Words, words...); len(out.Words) > maxWords {
				return nil, errLimit
			}
		} else if err := add(option, v, words...); err != nil {
			return nil, err
		}
		if n := len(args); n > 1 && setsVariable.MatchString(args[n-2].option) {
			p.lose(v)
		}
		afterWord = option == ""
	}
}

func isNameByteNumber(c byte) bool { return c >= '0' && c <= '9' }

// several puts two values into one list.
func several(a, b value) value {
	if len(a.alts) != 1 || len(b.alts) != 1 {
		return value{plain: a.data() && b.data()}
	}
	return limited(value{alts: [][]Word{append(slices.Clone(a.alts[0]), b.alts[0]...)}, list: true})
}

// lose forgets the variable with this name, which a command set.
func (p *pwsh) lose(name value) {
	w, there := name.single()
	if !there || w.Dynamic || strings.ContainsAny(w.Text, ":*?[") { // global:x
		p.loseAll()
		return
	}
	p.assign(strings.ToLower(strings.TrimPrefix(w.Text, "+")), value{})
}

// loseAll is for commands that can set any variable, also for the caller.
func (p *pwsh) loseAll() {
	p.lost++
	p.forget()
}

// reaches says whether the options of Set-Variable and its family name a
// variable of somebody else, or make one that behaves in a special way: a
// constant keeps its value, and AllScope is one variable for all functions.
func reaches(args []arg) bool {
	for i, one := range args {
		option := strings.TrimSuffix(strings.ToLower(one.option), ":")
		scope := strings.HasPrefix("-scope", option)
		if len(option) < 2 || !scope && !strings.HasPrefix("-option", option) {
			continue
		}
		if i+1 == len(args) {
			return true
		}
		w, known := args[i+1].v.single()
		text := strings.ToLower(w.Text)
		if !known || w.Dynamic || w.Glob || scope && text != "local" && text != "0" || !scope && text != "none" {
			return true
		}
	}
	return false
}

// splat reads @name, which stands for arguments in a hash table or a list.
func (p *pwsh) splat(add func(option string, v value, words ...Word) error) error {
	p.i++
	name := varStart.FindString(p.s[p.i:])
	p.i += len(name)
	if name == "" || !p.ends() {
		return errSyntax
	}
	v := p.hold(strings.ToLower(name))
	switch {
	case p.dry:
		return nil
	case v.table != nil && !v.table.open && !v.table.object:
		if err := p.runTable(v.table); err != nil {
			return err
		}
		for i, key := range v.table.keys {
			one := v.table.vals[i]
			if one.class == "$false" {
				continue
			}
			option := "-" + key
			if err := add(option, value{}, Word{Text: option}); err != nil {
				return err
			}
			if setsVariable.MatchString(option) {
				p.lose(one)
			}
			if one.class == "$true" {
				continue
			}
			words, err := p.words(one, "$"+name+"."+key)
			if err != nil {
				return err
			}
			if err := add("", one, words...); err != nil {
				return err
			}
		}
		return nil
	case len(v.alts) == 1:
		for _, w := range v.alts[0] {
			words, err := p.words(one(w), "$"+name)
			if err != nil {
				return err
			}
			if err := add("", one(w), words...); err != nil {
				return err
			}
		}
		return nil
	}
	return errSyntax
}

var varStart = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*`)

// block reads { ... } as an argument. Whatever the command does with it, its
// commands may run, once for every item of the pipe.
func (p *pwsh) block() (Word, *function, error) {
	at := p.i
	body, err := p.blockText()
	if err != nil {
		return Word{}, nil, err
	}
	w, f := Word{Text: p.s[at:p.i], Dynamic: true}, p.function(body)
	if p.dry {
		return w, f, nil
	}
	return w, f, p.run(f)
}

// run reads a block for every item that the pipe brings.
func (p *pwsh) run(f *function) error {
	before := p.env
	out, err := p.each("_", p.items(p.up), func() ([]Command, error) {
		found, _, err := p.call(f, nil, p.env.vars["_"], false)
		return found, err
	})
	if err != nil {
		return err
	}
	p.env = merge(before, p.env.set("_", before.vars["_"]))
	for i, one := range out {
		// The command that got the block takes its values, so nothing prints them.
		if one.Words[0].Text != "Write-Output" || one.Redirects != nil || i+1 < len(out) && out[i+1].Piped {
			p.inner = append(p.inner, one)
		}
	}
	return nil
}

// runTable reads the blocks in a hash table, as in Select-Object @{ e = { ... } }.
func (p *pwsh) runTable(t *table) error {
	for _, v := range t.vals {
		if v.block != nil && !p.dry {
			if err := p.run(v.block); err != nil {
				return err
			}
		}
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
	if pwshDrive.MatchString(w.Text) { // > variable:x sets $x
		return errVariable
	}
	out.Redirects = append(out.Redirects, Redirect{Write: true, Append: op[2] == ">>", Target: w.Word})
	if len(out.Redirects) > maxRedirects {
		return errLimit
	}
	return nil
}

func (p *pwsh) word() (*word, error) {
	if err := p.step(); err != nil {
		return nil, err
	}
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
		err = errSyntax // hash tables, and the mark that stops the reading
	case c == '$':
		// $a.b reads a property, but $a/b and $a\b are paths.
		if err = p.dollar(w); err == nil && len(w.hidden) > 0 && len(w.text) == 1 {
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
	at := p.i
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
	if p.i == at {
		return errSyntax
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
	at := p.i
	v, err := p.variable()
	if err != nil {
		return err
	}
	if p.i == at {
		p.i++
		if c := p.peek(); c == '{' || c == ':' || c > 127 {
			return errExpansion
		}
		w.addDollar()
		return nil
	}
	raw := p.s[at:p.i]
	return p.put(w, v, raw, isNameByte(raw[len(raw)-1]))
}

// put adds a value to a text.
func (p *pwsh) put(w *word, v value, raw string, isName bool) error {
	if !v.known() || len(v.alts) != 1 {
		if v.from != nil && w.From == nil && !w.Dynamic {
			w.From = &Source{Mark: raw, Commands: v.from.Commands}
		} else {
			w.From = nil
		}
		w.addDynamic(raw, isName)
		return nil
	}
	for i, one := range v.alts[0] {
		if i > 0 {
			w.add(" ", true)
		}
		if one.Dynamic && homeValue.MatchString(raw) {
			w.addDynamic(raw, isName)
			continue
		}
		if err := p.fill(w, one, false); err != nil {
			return err
		}
	}
	return nil
}

// variable reads the name of a variable and looks it up. It does not move when there is none.
func (p *pwsh) variable() (value, error) {
	m := pwshVariable.FindStringSubmatch(p.s[p.i:])
	if m == nil {
		return value{}, nil
	}
	scope, name := strings.ToLower(m[1]+m[4]), strings.ToLower(m[2]+m[3]+m[5])
	p.i += len(m[0])
	// The name could go on: $x:y and $x? are other variables.
	if c := p.peek(); m[6] == "" && !strings.HasSuffix(m[0], "}") && (c == ':' && !p.has("::") || c == '?' || c > 127) {
		return value{}, errExpansion
	}
	switch scope {
	case "":
	case "env":
		if name == "home" || name == "userprofile" {
			return one(Word{Text: m[0], Dynamic: true}), nil
		}
		return p.hold("env:" + name), nil
	case "using", "local", "private":
	case "script", "global":
		return value{}, nil
	default:
		return value{}, errExpansion
	}
	switch name {
	case "true", "false", "null":
		return value{plain: true, class: "$" + name}, nil
	case "home", "pwd":
		return one(Word{Text: "$" + strings.ToUpper(name), Dynamic: true}), nil
	case "matches", "lastexitcode", "psversiontable", "error":
		return value{plain: true}, nil
	case "psitem":
		name = "_"
	}
	return p.hold(name), nil
}

// substitute reads (...), $(...) or @(...). The commands in it run too.
func (p *pwsh) substitute(w *word) error {
	at := p.i
	v, err := p.brackets()
	if err != nil {
		return err
	}
	return p.put(w, v, p.s[at:p.i], false)
}

// brackets reads the same three and gives the value.
func (p *pwsh) brackets() (value, error) {
	list := p.has("@(")
	p.i += strings.IndexByte(p.s[p.i:], '(') + 1
	commands, v, err := p.list(')')
	if err != nil {
		return value{}, err
	}
	p.inner = append(p.inner, commands...)
	if list {
		if len(commands) == 0 && v.same(value{}) {
			v = value{alts: [][]Word{{}}}
		}
		if v.known() {
			v.list = true
		}
		if v.table != nil {
			v = value{plain: true}
		}
	}
	return v, nil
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
