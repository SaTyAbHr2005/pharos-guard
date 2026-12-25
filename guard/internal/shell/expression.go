package shell

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// This file reads the expressions of PowerShell: 'a' + $b, (gci x).Count and
// [IO.File]::Delete('x'). A call into .NET that touches something outside is
// turned into the command that does the same. A call that is not known here
// makes the text unreadable, because its name does not say what it does.

var (
	pwshOperator = regexp.MustCompile(`^(?i:-(?:[ci]?(?:eq|ne|gt|ge|lt|le|like|notlike|match|notmatch|contains|notcontains|in|notin|replace|split)|join|and|or|xor|band|bor|bxor|shl|shr|isnot|is|as|f)\b|\.\.|[-+*/%])`)
	pwshUnary    = regexp.MustCompile(`^(?i:!|-(?:not|bnot|join|split)\b|\+\+|--|[-+])`)
	pwshType     = regexp.MustCompile(`^\[([A-Za-z_][A-Za-z0-9_.]*)((?:\[[A-Za-z0-9_., \[\]]*\])?)\]`)
	pwshMember   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*`)
	pwshKey      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*`)
	placeholder  = regexp.MustCompile(`\{([0-9])(?:,-?[0-9]+)?(?::([^{}]*))?\}`)
	regexSigns   = `\^$.|?*+()[{`
)

// Methods that only work on the value itself, whatever it is.
var safeMethods = wordSet("tostring trim trimstart trimend split toupper tolower toupperinvariant tolowerinvariant substring startswith endswith contains indexof lastindexof padleft padright " +
	"gettype equals compareto toarray tochararray containskey getenumerator gethashcode adddays addhours addminutes addmonths addyears addseconds addmilliseconds touniversaltime tolocaltime " +
	"toshortdatestring tolongdatestring toshorttimestring tofiletime getbytes getstring close dispose")

// Methods that are safe only when the value is known to be data. On other
// things they can change something: Replace of a file writes over another one.
var dataMethods = wordSet("replace append appendline appendformat peek next nextdouble stop start restart reset " +
	"selectnodes selectsinglenode getvalue count subtract join concat item createelement createattribute getattribute")

// These are safe in the same way, but they change the value itself, and with it
// every other variable that holds it.
var changingMethods = wordSet("insert remove removeat add addrange clear push pop enqueue dequeue sort reverse appendchild setattribute set_item")

// Methods of [array] that change the lists they get.
var changingStatics = wordSet("reverse sort copy constrainedcopy clear fill resize setvalue")

// Properties that are numbers or dates, whatever they belong to.
var countProperties = wordSet("count length")

// Types whose static methods only work with their arguments.
var safeTypes = wordSet("math string int int32 int64 long uint32 double decimal float single byte char bool boolean datetime datetimeoffset timespan guid convert regex text.regularexpressions.regex text.encoding " +
	"io.path random array uri web.httputility net.webutility diagnostics.stopwatch bitconverter linq.enumerable console text.stringbuilder version globalization.cultureinfo cultureinfo " +
	"collections.arraylist collections.hashtable collections.generic.list collections.generic.dictionary collections.generic.hashset collections.generic.queue collections.generic.stack " +
	"management.automation.psobject pscustomobject psobject numerics.biginteger runtime.interopservices.runtimeinformation runtime.interopservices.osplatform net.webclient net.http.httpclient tuple timezoneinfo security.principal.windowsidentity")

// Types that a value keeps its meaning in.
var castTypes = wordSet("string int int32 int64 long double decimal float single byte char bool boolean datetime timespan guid version uri xml array object string[] int[] object[] char[] double[] byte[] psobject pscustomobject ordered hashtable " +
	"regex void switch io.path collections.arraylist collections.generic.list[string] collections.generic.list[object] text.stringbuilder")

// OnlyData says whether a new object of this .NET type is only data, so that
// making it touches nothing. A StreamWriter, for example, creates a file.
func OnlyData(name string) bool {
	name = strings.TrimPrefix(strings.ToLower(name), "system.")
	name, _, _ = strings.Cut(name, "[")
	return safeTypes[name] || castTypes[name]
}

func wordSet(list string) map[string]bool {
	found := map[string]bool{}
	for word := range strings.FieldsSeq(list) {
		found[word] = true
	}
	return found
}

// expression reads values with signs between them. With comma, a,b is one value.
func (p *pwsh) expression(comma bool) (value, error) {
	if err := p.dive(); err != nil {
		return value{}, err
	}
	defer p.rise()
	first, err := p.term(comma)
	if err != nil {
		return value{}, err
	}
	signs, values := []string{}, []value{first}
	for {
		at := p.i
		if err := p.blanks(false); err != nil {
			return value{}, err
		}
		sign := pwshOperator.FindString(p.s[p.i:])
		if sign == "" || pwshOp.MatchString(p.s[p.i:]) {
			p.i = at
			break
		}
		p.i += len(sign)
		if p.peek() == '=' {
			return value{}, errSyntax // an assignment in a form that is not read
		}
		if err := p.blanks(true); err != nil {
			return value{}, err
		}
		next, err := p.term(comma)
		if err != nil {
			return value{}, err
		}
		signs, values = append(signs, strings.ToLower(sign)), append(values, next)
		if err := p.step(); err != nil {
			return value{}, err
		}
	}
	if len(signs) == 0 {
		return first, nil
	}
	return p.combine(signs, values), nil
}

func (p *pwsh) term(comma bool) (value, error) {
	v, err := p.unit()
	if err != nil || !comma {
		return v, err
	}
	for {
		at := p.i
		if err := p.blanks(false); err != nil {
			return value{}, err
		}
		if p.peek() != ',' {
			p.i = at
			return v, nil
		}
		p.i++
		if err := p.blanks(true); err != nil {
			return value{}, err
		}
		next, err := p.unit()
		if err != nil {
			return value{}, err
		}
		v = several(v, next)
		if err := p.step(); err != nil {
			return value{}, err
		}
	}
}

// unit reads one value with the signs in front of it, such as ! and [int].
func (p *pwsh) unit() (value, error) {
	if err := p.dive(); err != nil {
		return value{}, err
	}
	defer p.rise()
	if p.peek() == ',' { // ,$x is a list with one item
		p.i++
		v, err := p.unit()
		return value{plain: v.data()}, err
	}
	if sign := pwshUnary.FindString(p.s[p.i:]); sign != "" {
		p.i += len(sign)
		if err := p.blanks(false); err != nil {
			return value{}, err
		}
		v, err := p.unit()
		if err != nil {
			return value{}, err
		}
		switch w, there := v.single(); {
		case strings.EqualFold(sign, "-join"):
			return p.combine([]string{"-join"}, []value{v, text("")}), nil
		case sign == "-" && there && wholeNumber.MatchString(w.Text) && w.Text[0] != '-':
			return text("-" + w.Text), nil
		case sign == "+", sign == "-":
			if v.numeric() {
				return number(), nil
			}
		}
		return value{plain: true}, nil
	}
	if p.peek() == '[' {
		m := pwshType.FindStringSubmatch(p.s[p.i:])
		if m == nil {
			return value{}, errSyntax
		}
		p.i += len(m[0])
		kind := strings.TrimPrefix(strings.ToLower(m[1]), "system.")
		if p.has("::") || p.ends() || p.peek() == '.' {
			return p.parts(value{class: kind}, false)
		}
		if err := p.blanks(false); err != nil {
			return value{}, err
		}
		if !pwshValue.MatchString(p.s[p.i:]) && !isNameByteNumber(p.peek()) {
			return value{class: kind}, nil // $x -is [string]
		}
		if kind == "ref" { // the call sets this variable
			name := pwshVariable.FindStringSubmatch(p.s[p.i:])
			if name == nil || name[3] == "" || pwshOwn.MatchString(name[3]) {
				return value{}, errVariable
			}
			p.i += len(name[0])
			p.assign(strings.ToLower(name[3]), value{})
			return value{plain: true}, nil
		}
		v, err := p.unit()
		if err != nil {
			return value{}, err
		}
		return cast(kind+strings.ToLower(m[2]), v), nil
	}
	return p.primary(false)
}

// cast changes a value to another type. Only for simple types it is still known.
func cast(kind string, v value) value {
	kind = strings.TrimPrefix(kind, "system.")
	switch {
	case kind == "scriptblock":
		return value{}
	case !castTypes[kind]:
		return value{}
	case (kind == "pscustomobject" || kind == "ordered") && v.table != nil:
		// A new thing with the same parts.
		n := v.table.copied()
		n.object = kind == "pscustomobject"
		return value{table: n}
	case strings.HasPrefix(kind, "collections"):
		// A list gets a copy of what is in it. A hash table stays the same one.
		return value{plain: true, fresh: kind != "collections.hashtable" && v.known()}
	case kind == "char" || kind == "bool" || kind == "boolean" || kind == "datetime" || kind == "byte[]" || kind == "char[]",
		kind == "guid", kind == "timespan", kind == "xml", kind == "switch", kind == "void", kind == "string" && v.list:
		return value{plain: true} // [char]65 is A
	case numberTypes[kind]:
		return asNumber(v, !strings.HasPrefix(kind, "d") && kind != "float" && kind != "single")
	case v.known():
		return v
	}
	return value{plain: true}
}

var (
	numberTypes = wordSet("int int32 int64 long byte int[] double decimal float single double[]")

	plainPoint = regexp.MustCompile(`^(?:0|[1-9][0-9]{0,8})\.[0-9]{0,8}[1-9]$`)
	unitSize   = map[string]int64{"kb": 1 << 10, "mb": 1 << 20, "gb": 1 << 30, "tb": 1 << 40}
)

// numberText is a number as PowerShell prints it. 010 is 10, 0x10 is 16 and
// 1kb is 1024. The text of a rare one is not known.
func numberText(raw string) value {
	small := strings.ToLower(raw)
	body, minus := strings.CutPrefix(small, "-")
	size := int64(1)
	if len(body) > 2 && unitSize[body[len(body)-2:]] > 0 && !strings.HasPrefix(body, "0x") {
		size, body = unitSize[body[len(body)-2:]], body[:len(body)-2]
	}
	base := 10
	if hex, there := strings.CutPrefix(body, "0x"); there {
		base, body = 16, hex
	}
	n, err := strconv.ParseInt(body, base, 32) // 0xffffffff is -1
	switch {
	case plainPoint.MatchString(body) && size == 1 && base == 10:
		v := text(raw)
		v.plain = true
		return v
	case err != nil && wholeNumber.MatchString(body) && size == 1 && body[0] != '0':
		return text(raw)
	case err != nil || body[0] == '+' || n*size/size != n:
		return value{plain: true}
	case minus:
		n = -n
	}
	return text(strconv.FormatInt(n*size, 10))
}

// odd says whether PowerShell prints this number in another way.
func odd(raw string) bool {
	if number := strings.TrimPrefix(raw, "-"); number == "" || pwshNumber.FindString(number) != number {
		return false
	}
	w, there := numberText(raw).single()
	return !there || w.Text != raw
}

// asNumber is [int] and the like. A text that is no number is an error there.
func asNumber(v value, whole bool) value {
	out := value{list: v.list, plain: true}
	for _, list := range v.alts {
		var texts []Word
		for _, w := range list {
			one, there := numberText(strings.TrimSpace(w.Text)).single()
			switch {
			case w.Glob && isNumber(w):
				texts = append(texts, w)
			case w.Glob || w.Dynamic || !there:
				return value{plain: true}
			case whole && !isNumber(one): // 2.5 is 2, and 3.5 is 4
				texts = append(texts, Word{Text: digits, Glob: true})
			default:
				texts = append(texts, one)
			}
		}
		out.alts = append(out.alts, texts)
	}
	return out
}

// operand reads one argument of a command that is not a plain word, and gives its text too.
func (p *pwsh) operand() (value, string, error) {
	at := p.i
	v, err := p.primary(true)
	return v, p.s[at:p.i], err
}

// primary reads a value and everything that is glued to it: .Name, [0] and (...).
func (p *pwsh) primary(argument bool) (value, error) {
	if err := p.step(); err != nil {
		return value{}, err
	}
	var v value
	var err error
	at := p.i
	switch c := p.peek(); {
	case p.has("@{"):
		v, err = p.hash()
	case c == '\'', c == '"', p.has("@'"), p.has(`@"`):
		w := &word{}
		switch {
		case c == '@':
			err = p.hereString(w)
		case c == '"':
			p.i++
			err = p.double(w, '"')
		default:
			err = p.single(w)
		}
		if err != nil {
			return value{}, err
		}
		w.raw, w.Text = p.s[at:p.i], string(w.text)
		if v = valueOf(w.Word); !v.known() {
			v.plain = true
		}
		if v.known() && slices.ContainsFunc(w.hidden, func(at int) bool { return homeName.Match(w.text[at:min(at+32, len(w.text))]) }) {
			return value{}, errAmbiguous
		}
	case c == '(', p.has("$("), p.has("@("):
		v, err = p.brackets()
	case c == '$':
		if v, err = p.variable(); err == nil && p.i == at {
			err = errSyntax
		}
	case c == '{' && !argument:
		var body string
		if body, err = p.blockText(); err == nil {
			v = value{block: p.function(body)}
		}
	default:
		number := pwshNumber.FindString(p.s[p.i:])
		if number == "" || argument {
			return value{}, errSyntax
		}
		p.i += len(number)
		if !p.eof() && isNameByte(p.peek()) {
			return value{}, errSyntax
		}
		return numberText(number), nil
	}
	if err != nil {
		return value{}, err
	}
	end := p.i
	v, err = p.parts(v, argument)
	p.glued = p.i > end
	return v, err
}

// hash reads @{ a = 1; b = 2 }.
func (p *pwsh) hash() (value, error) {
	if err := p.dive(); err != nil {
		return value{}, err
	}
	defer p.rise()
	p.i += len("@{")
	t := &table{id: new(int)}
	for {
		if err := p.blanks(true); err != nil {
			return value{}, err
		}
		switch p.peek() {
		case 0:
			return value{}, errQuote
		case ';':
			p.i++
			continue
		case '}':
			p.i++
			return value{table: t}, nil
		}
		key, known := pwshKey.FindString(p.s[p.i:]), true
		if key != "" {
			p.i += len(key)
		} else {
			v, err := p.primary(true)
			if err != nil {
				return value{}, err
			}
			w, there := v.single()
			key, known = w.Text, there && !w.Dynamic && !w.Glob
		}
		if err := p.blanks(false); err != nil {
			return value{}, err
		}
		if p.peek() != '=' {
			return value{}, errSyntax
		}
		p.i++
		out, v, err := p.right()
		if err != nil {
			return value{}, err
		}
		p.inner = append(p.inner, out...)
		if known {
			t = t.with(key, v)
		} else {
			t = &table{id: t.id, keys: t.keys, vals: t.vals, open: true}
		}
		if err := p.blanks(false); err != nil {
			return value{}, err
		}
		if c := p.peek(); c != ';' && c != '\n' && c != '}' && c != 0 {
			return value{}, errSyntax
		}
	}
}

// parts reads .Name, .Method(...), ::Name, [0] and ++ behind a value.
func (p *pwsh) parts(v value, argument bool) (value, error) {
	for {
		static := p.has("::")
		switch c := p.peek(); {
		case static, c == '.' && !p.has(".."):
			at := p.i
			p.i++
			if static {
				p.i++
			}
			name := pwshMember.FindString(p.s[p.i:])
			switch {
			case name != "":
				p.i += len(name)
			case p.peek() == '$':
				found, err := p.variable()
				if err != nil {
					return value{}, err
				}
				w, there := found.single()
				if !there || w.Dynamic {
					if err := p.refuse(errExpansion); err != nil {
						return value{}, err
					}
				}
				name = w.Text
			case argument && !static: // $x. ends a sentence, and "a".txt is one word
				p.i = at
				return v, nil
			default:
				return value{}, errSyntax
			}
			name = strings.ToLower(name)
			var err error
			if p.peek() == '(' {
				var args []value
				if args, err = p.list1(); err != nil {
					return value{}, err
				}
				if static {
					v, err = p.static(v.class, name, args)
				} else {
					v, err = p.method(v, name, args)
				}
				if err != nil {
					if err = p.refuse(err); err != nil {
						return value{}, err
					}
				}
			} else if static {
				v = staticValue(v.class, name)
			} else {
				v = p.property(v, name)
			}
		case c == '[':
			p.i++
			if err := p.blanks(true); err != nil {
				return value{}, err
			}
			at, err := p.expression(true)
			if err != nil {
				return value{}, err
			}
			if err := p.blanks(true); err != nil {
				return value{}, err
			}
			if p.peek() != ']' {
				return value{}, errSyntax
			}
			p.i++
			v = item(v, at)
		case !argument && (p.has("++") || p.has("--")):
			p.i += 2
			// Only a variable can stand here, and it holds a number afterwards.
			name := lastVariable.FindStringSubmatch(p.s[:p.i-2])
			if name == nil || pwshOwn.MatchString(name[1]) {
				return value{}, errVariable
			}
			p.assign(strings.ToLower(name[1]), number())
			return v, nil
		default:
			return v, nil
		}
	}
}

var lastVariable = regexp.MustCompile(`\$([A-Za-z_][A-Za-z0-9_]*)$`)

// list1 reads the arguments of a method.
func (p *pwsh) list1() ([]value, error) {
	p.i++
	list := []value{}
	for {
		if err := p.blanks(true); err != nil {
			return nil, err
		}
		if p.peek() == ')' {
			p.i++
			return list, nil
		}
		v, err := p.expression(false)
		if err != nil {
			return nil, err
		}
		if list = append(list, v); len(list) > maxValues {
			return nil, errLimit
		}
		if err := p.blanks(true); err != nil {
			return nil, err
		}
		switch p.peek() {
		case ',':
			p.i++
		case ')':
		default:
			return nil, errSyntax
		}
	}
}

func item(v, at value) value {
	w, there := at.single()
	switch {
	case v.table != nil:
		if one, found := v.table.get(w.Text); there && found {
			return one
		}
		return value{}
	case v.known() && len(v.alts) == 1 && v.list && there:
		n, err := strconv.Atoi(w.Text)
		if err == nil && n < 0 {
			n += len(v.alts[0])
		}
		if err == nil && n >= 0 && n < len(v.alts[0]) {
			return valueOf(v.alts[0][n])
		}
		return value{plain: true}
	}
	return value{from: v.from, plain: v.data()}
}

// combine works out a value from others. With different signs together only
// their kind is known.
func (p *pwsh) combine(signs []string, values []value) value {
	data := !slices.ContainsFunc(values, func(v value) bool { return !v.data() })
	numbers := !slices.ContainsFunc(values, func(v value) bool { return !v.numeric() })
	result := value{plain: data}
	if slices.ContainsFunc(signs, func(sign string) bool { return sign != signs[0] }) {
		if numbers && !slices.ContainsFunc(signs, func(sign string) bool { return !strings.Contains("+-*/%", sign) }) {
			return number()
		}
		return result
	}
	a, b := values[0], values[1]
	left, one := a.single()
	right, two := b.single()
	switch sign := strings.TrimLeft(signs[0], "-"); {
	case signs[0] == "+":
		if numbers {
			return number()
		}
		all := Word{}
		for i, v := range values {
			w, there := v.single()
			if !there || i > 0 && w.Dynamic || v.list {
				if v.table != nil || a.table != nil || v.list || a.list {
					return value{plain: data}
				}
				return result
			}
			all.Text += w.Text
			all.Dynamic, all.Glob = all.Dynamic || w.Dynamic, all.Glob || w.Glob
		}
		if v := valueOf(all); v.known() {
			return limited(v)
		}
	case signs[0] == "-" || signs[0] == "*" || signs[0] == "/" || signs[0] == "%":
		if numbers {
			return number()
		}
	case signs[0] == "..":
		from, err1 := strconv.Atoi(left.Text)
		to, err2 := strconv.Atoi(right.Text)
		if err1 == nil && err2 == nil && len(signs) == 1 {
			step := 1
			if from > to {
				step = -1
			}
			if items := counted(from, to, step); items != nil {
				list := []Word{}
				for _, item := range items {
					list = append(list, Word{Text: item})
				}
				return value{alts: [][]Word{list}, list: true}
			}
		}
		return number()
	case sign == "join" && len(signs) == 1:
		if len(a.alts) == 1 && two && !right.Dynamic {
			texts, glob := []string{}, false
			for _, w := range a.alts[0] {
				if w.Dynamic {
					return result
				}
				texts, glob = append(texts, w.Text), glob || w.Glob
			}
			return limited(one2(strings.Join(texts, right.Text), glob))
		}
	case sign == "f" && len(signs) == 1:
		if one && !left.Dynamic {
			return format(left.Text, b, data)
		}
	case (sign == "replace" || sign == "ireplace" || sign == "creplace") && len(signs) == 1:
		if one && len(b.alts) == 1 && len(b.alts[0]) > 0 {
			with := Word{}
			if len(b.alts[0]) > 1 {
				with = b.alts[0][1]
			}
			return replaced(left, b.alts[0][0], with, true, sign != "creplace")
		}
	case sign == "eq" || sign == "ne" || strings.HasSuffix(sign, "like") || strings.HasSuffix(sign, "match") || sign == "and" || sign == "or" || sign == "is" || sign == "isnot" || strings.HasSuffix(sign, "in") || strings.HasSuffix(sign, "contains"):
		return value{plain: true}
	case sign == "as":
		return cast(b.class, a)
	}
	return result
}

func one2(text string, glob bool) value { return one(Word{Text: text, Glob: glob}) }

// format fills in '{0}-{1}' -f 'a','b'.
func format(text string, args value, data bool) value {
	if strings.ContainsAny(placeholder.ReplaceAllString(text, ""), "{}") {
		return value{plain: true}
	}
	glob, known := false, len(args.alts) == 1
	found := placeholder.ReplaceAllStringFunc(text, func(part string) string {
		m := placeholder.FindStringSubmatch(part)
		at := int(m[1][0] - '0')
		if !known || at >= len(args.alts[0]) || args.alts[0][at].Dynamic {
			known = false
			return ""
		}
		w := args.alts[0][at]
		glob = glob || w.Glob || m[2] != ""
		if m[2] == "" {
			return w.Text
		}
		if !isNumber(w) || strings.ContainsAny(m[2], `/\`) {
			known = false
		}
		return anyName
	})
	if !known {
		return value{plain: true}
	}
	return limited(one2(found, glob))
}

// replaced works out -replace and .Replace. A pattern with signs is not followed.
func replaced(w, old, now Word, pattern, anyCase bool) value {
	plain := value{plain: true}
	if w.Dynamic || old.Dynamic || old.Glob || now.Dynamic || now.Glob {
		return plain
	}
	from, to := old.Text, now.Text
	if w.Glob {
		// Any name stays any name, as long as nothing brings a slash into it.
		if w.Text == anyName && !strings.ContainsAny(to, `/\$`) {
			return one(w)
		}
		return plain
	}
	if from == "" || pattern && (strings.ContainsAny(from, regexSigns) || strings.Contains(to, "$")) {
		return plain
	}
	if anyCase {
		lower, out := strings.ToLower(w.Text), ""
		if len(lower) != len(w.Text) {
			return plain
		}
		for i := 0; i < len(w.Text); {
			at := strings.Index(lower[i:], strings.ToLower(from))
			if at < 0 {
				out += w.Text[i:]
				break
			}
			out += w.Text[i:i+at] + to
			if i += at + len(from); len(out) > maxValueText {
				return plain
			}
		}
		return limited(text(out))
	}
	if strings.Count(w.Text, from)*len(to) > maxValueText {
		return plain
	}
	return limited(text(strings.ReplaceAll(w.Text, from, to)))
}

var (
	listsFiles = wordSet("get-childitem gci ls dir get-item gi")
	keepsItems = wordSet("where-object where ? sort-object sort select-object select get-unique tee-object")
	// The output of these is text or other data, never a thing that can be changed through it.
	givesData = wordSet("get-content gc cat type select-string sls import-csv ipcsv convertfrom-json convertfrom-csv convertfrom-stringdata convertto-json convertto-csv convertto-html convertto-xml out-string get-date get-random measure-object measure " +
		"measure-command get-filehash test-path join-path split-path invoke-restmethod irm invoke-webrequest iwr read-host group-object group compare-object compare diff get-culture new-guid write-output echo write new-timespan get-host " +
		"git python python3 py node npm npx pnpm yarn dotnet docker go cargo hostname whoami cmd java mvn curl.exe git.exe kubectl gh")
)

// makesNew are commands whose output no variable can hold already.
var makesNew = wordSet("convertfrom-json convertfrom-csv import-csv ipcsv")

func allIn(commands []Command, first map[string]bool) bool {
	for i, c := range commands {
		name := strings.ToLower(c.Words[0].Text)
		if c.Words[0].Dynamic || c.Loose || c.Piped != (i > 0) || !(i == 0 && first[name] || i > 0 && (keepsItems[name] || first[name])) {
			return false
		}
		// Select-Object Name gives new things with this property. Without a name the files stay files.
		if i > 0 && strings.HasPrefix(name, "select") && slices.ContainsFunc(c.Words[1:], func(w Word) bool { return !strings.HasPrefix(w.Text, "-") && !wholeNumber.MatchString(w.Text) }) && !first["get-content"] {
			return false
		}
	}
	return len(commands) > 0
}

// files says whether a value is a list of files.
func files(v value) bool { return v.from != nil && allIn(v.from.Commands, listsFiles) }

func (p *pwsh) property(v value, name string) value {
	w, there := v.single()
	switch {
	case v.table != nil:
		if found, is := v.table.get(name); is {
			return found
		}
		return value{plain: name == "count" || name == "keys" || name == "values"}
	case there && w.Text == "$PWD" && name == "path", there && w.Text == "${PWD}" && name == "path":
		return v
	case files(v):
		switch name {
		case "fullname", "path", "pspath":
			return v
		case "name", "basename", "pschildname":
			return one(Word{Text: anyName, Glob: true})
		case "count", "length":
			return number()
		}
	}
	return value{plain: v.data() || countProperties[name]}
}

func (p *pwsh) method(v value, name string, args []value) (value, error) {
	w, there := v.single()
	switch name {
	case "downloadstring", "downloaddata", "getstringasync", "getasync", "getbytearrayasync", "getstreamasync":
		return p.request(args, "", nil)
	case "downloadfile", "downloadfiletaskasync":
		if len(args) == 2 {
			return p.request(args, "-OutFile", args[1:])
		}
	case "uploadfile":
		if len(args) == 2 || len(args) == 3 {
			return p.request(args, "-InFile", args[len(args)-1:])
		}
	case "uploadstring", "uploaddata", "uploadvalues", "postasync", "putasync":
		return p.request(args, "-Body", []value{text("data")})
	case "save": // of a document or a picture
		if len(args) == 1 {
			return value{}, p.net(args, "Set-Content", "-LiteralPath")
		}
	case "foreach", "where": // of a list. A name instead of a block calls the method with this name
		if len(args) == 1 && args[0].block != nil {
			if p.dry {
				return value{}, nil
			}
			up := p.up
			p.up = v
			err := p.run(args[0].block)
			p.up = up
			return value{}, err
		}
	case "replace":
		if v.data() && len(args) == 2 {
			from, one := args[0].single()
			to, two := args[1].single()
			if there && one && two && !from.Dynamic && !to.Dynamic {
				return replaced(w, from, to, false, false), nil
			}
			return value{plain: true}, nil
		}
	case "trim", "tolower", "toupper":
		if there && !w.Dynamic && !w.Glob && len(args) == 0 {
			return text(map[string]func(string) string{"trim": strings.TrimSpace, "tolower": strings.ToLower, "toupper": strings.ToUpper}[name](w.Text)), nil
		}
	case "tostring":
		if there && len(args) == 0 {
			return v, nil
		}
	}
	if v.table != nil && name == "clone" && len(args) == 0 {
		return value{table: v.table.copied()}, nil
	}
	if changingMethods[name] && v.data() && !p.dry {
		p.changedBy(v, name, args)
	}
	if safeMethods[name] || (dataMethods[name] || changingMethods[name]) && v.data() {
		return value{plain: true}, nil
	}
	return value{}, errExpansion
}

// changedBy follows a method that changes the thing it belongs to. What it does
// to a table with a known key is easy to tell.
func (p *pwsh) changedBy(v value, name string, args []value) {
	if _, there := v.single(); there && !v.list {
		return // a text never changes. Its methods give a new one
	}
	key := Word{}
	known := false
	if len(args) > 0 {
		key, known = args[0].single()
		known = known && !key.Dynamic && !key.Glob
	}
	switch {
	case v.table != nil && !v.table.object && known && (name == "add" || name == "set_item") && len(args) == 2:
		p.change(v.table, v.table.with(key.Text, args[1]))
	case v.table != nil && !v.table.object && known && name == "remove" && len(args) == 1:
		p.change(v.table, v.table.without(key.Text))
	case v.table != nil && name == "clear" && len(args) == 0:
		p.change(v.table, &table{id: v.table.id})
	case v.fresh: // a list of its own, which is not known anyway
		p.putInside(args...)
	default:
		p.unsure()
		p.assign(webClean, value{}) // it can be the headers of a web client
	}
}

// staticValue is a property of a type, such as [Environment]::NewLine.
func staticValue(class, name string) value {
	return value{plain: safeTypes[class] || class == "environment" && name != "currentdirectory"}
}

// static reads [Type]::Method(...).
func (p *pwsh) static(class, method string, args []value) (value, error) {
	switch class + "::" + method {
	case "io.file::readalltext", "io.file::readalllines", "io.file::readlines", "io.file::readallbytes", "io.file::openread", "io.file::opentext":
		return value{plain: true}, p.net(args, "Get-Content", "-LiteralPath")
	case "io.file::writealltext", "io.file::writealllines", "io.file::writeallbytes", "io.file::appendalltext", "io.file::appendalllines", "io.file::create", "io.file::createtext", "io.file::appendtext", "io.file::openwrite":
		return value{}, p.net(args, "Set-Content", "-LiteralPath")
	case "io.file::delete":
		return value{}, p.net(args, "Remove-Item", "-LiteralPath")
	case "io.file::copy":
		return value{}, p.net(args, "Copy-Item", "-LiteralPath", "-Destination")
	case "io.file::move", "io.directory::move":
		return value{}, p.net(args, "Move-Item", "-LiteralPath", "-Destination")
	case "io.file::exists", "io.directory::exists", "io.file::getlastwritetime", "io.file::getcreationtime", "io.file::getattributes":
		return value{plain: true}, nil
	case "io.directory::getfiles", "io.directory::enumeratefiles", "io.directory::getdirectories", "io.directory::enumeratedirectories", "io.directory::getfilesystementries":
		at := len(p.inner)
		err := p.net(args, "Get-ChildItem", "-LiteralPath")
		return value{from: &Source{Commands: slices.Clone(p.inner[at:])}, plain: true}, err
	case "io.directory::createdirectory":
		return value{}, p.net(args, "New-Item", "-Path")
	case "io.directory::delete":
		return value{}, p.net(args, "Remove-Item", "-LiteralPath")
	case "io.compression.zipfile::createfromdirectory":
		return value{}, p.net(args, "Compress-Archive", "-LiteralPath", "-DestinationPath")
	case "io.compression.zipfile::extracttodirectory":
		return value{}, p.net(args, "Expand-Archive", "-LiteralPath", "-DestinationPath")
	case "diagnostics.process::start":
		if len(args) == 1 || len(args) == 2 {
			return value{}, p.net(args, "Start-Process", "-FilePath", "-ArgumentList")
		}
		return value{}, errExpansion
	case "environment::getenvironmentvariable", "environment::getfolderpath", "environment::getcommandlineargs":
		return value{plain: true}, nil
	case "io.path::combine":
		joined := text("")
		for i, v := range args {
			w, there := v.single()
			if !there || i > 0 && (w.Dynamic || strings.HasPrefix(w.Text, "/") || strings.HasPrefix(w.Text, `\`) || strings.Contains(w.Text, ":")) {
				return value{plain: true}, nil
			}
			if i > 0 {
				w.Text = joined.alts[0][0].Text + "/" + w.Text
				w.Dynamic, w.Glob = joined.alts[0][0].Dynamic, w.Glob || joined.alts[0][0].Glob
			}
			joined = one(w)
		}
		return joined, nil
	case "console::setout", "console::seterror", "console::setin":
		return value{}, errExpansion
	}
	if class == "array" && changingStatics[method] && !p.dry {
		p.unsure()
	}
	if safeTypes[class] {
		return value{plain: true, fresh: method == "new" && !shareable(args)}, nil
	}
	return value{}, errExpansion
}

// net adds the command that does the same as a call into .NET. Each option
// gets the argument at its place.
func (p *pwsh) net(args []value, name string, options ...string) error {
	if p.dry {
		return nil
	}
	if len(args) == 0 {
		return errExpansion
	}
	out := Command{Words: []Word{{Text: name}}}
	for i, option := range options {
		if i >= len(args) {
			break
		}
		words, err := p.words(args[i], "$argument")
		if err != nil {
			return err
		}
		// .NET keeps the folder in which PowerShell was started.
		if p.moved && slices.ContainsFunc(words, func(w Word) bool { return !w.Dynamic && !fullPath.MatchString(w.Text) }) {
			return errExpansion
		}
		out.Words = append(append(out.Words, Word{Text: option}), words...)
	}
	p.inner = append(p.inner, out)
	return p.step()
}

var fullPath = regexp.MustCompile(`^(?:[A-Za-z]:[/\\]|[/\\]|[A-Za-z][A-Za-z0-9+.-]+://)`)

// request adds a web request that .NET makes.
func (p *pwsh) request(args []value, option string, file []value) (value, error) {
	if p.dry {
		return value{plain: true}, nil
	}
	if len(args) == 0 {
		return value{}, errExpansion
	}
	words, err := p.words(args[0], "$argument")
	if err != nil {
		return value{}, err
	}
	clean := p.env.vars[webClean].known()
	if w, one := args[0].single(); !clean && one && !strings.Contains(w.Text, "://") {
		words = []Word{{Text: "$address", Dynamic: true}} // it can belong to a base address
	}
	out := Command{Words: append([]Word{{Text: "Invoke-WebRequest"}, {Text: "-Uri"}}, words...)}
	if option != "" {
		if words, err = p.words(file[0], "$argument"); err != nil {
			return value{}, err
		}
		if p.moved && option != "-Body" {
			return value{}, errExpansion
		}
		out.Words = append(append(out.Words, Word{Text: option}), words...)
	}
	if !clean { // the client got something before that goes along
		out.Words = append(out.Words, Word{Text: "-Headers"}, Word{Text: "data", Quoted: true})
	}
	p.inner = append(p.inner, out)
	return value{plain: true}, p.step()
}

// result is the value of what commands print.
func (p *pwsh) result(out []Command) value {
	if len(out) == 0 || p.dry {
		return value{}
	}
	unknown := value{from: &Source{Commands: slices.Clip(out)}, plain: allIn(out, givesData)}
	if last := out[len(out)-1]; last.Piped && !last.Loose && makesNew[strings.ToLower(last.Words[0].Text)] {
		unknown.fresh = true
	}
	if len(out) != 1 || out[0].Words[0].Dynamic || out[0].Redirects != nil {
		return unknown
	}
	var options []string
	var rest []Word
	for _, w := range out[0].Words[1:] {
		if odd(w.Text) {
			return unknown
		}
		if strings.HasPrefix(w.Text, "-") && !w.Quoted {
			options = append(options, strings.ToLower(w.Text))
		} else {
			rest = append(rest, w)
		}
	}
	only := func(allowed string) bool {
		return !slices.ContainsFunc(options, func(option string) bool { return !slices.Contains(strings.Fields(allowed), option) })
	}
	fixed := !slices.ContainsFunc(rest, func(w Word) bool { return w.Dynamic })
	switch strings.ToLower(out[0].Words[0].Text) {
	case "write-output", "echo", "write":
		if len(options) == 0 && fixed {
			for i := range rest {
				rest[i].Quoted = false
			}
			return value{alts: [][]Word{rest}, list: len(rest) != 1}
		}
	case "join-path":
		if only("-path -childpath") && len(rest) == 2 && !rest[1].Dynamic && (fixed || homeValue.MatchString(rest[0].Text)) {
			w := Word{Text: strings.TrimRight(rest[0].Text, `/\`) + `\` + strings.TrimLeft(rest[1].Text, `/\`), Dynamic: rest[0].Dynamic, Glob: rest[0].Glob || rest[1].Glob}
			return one(w)
		}
	case "get-location", "pwd", "gl":
		if len(out[0].Words) == 1 {
			return one(Word{Text: "$PWD", Dynamic: true})
		}
	case "resolve-path", "rvpa", "convert-path", "cvpa":
		if only("-path -literalpath") && len(rest) == 1 && (fixed || homeValue.MatchString(rest[0].Text)) {
			w := rest[0]
			w.Quoted, w.Glob = false, w.Glob || strings.ContainsAny(w.Text, "*?[")
			return one(w)
		}
	case "get-command", "gcm":
		if len(options) == 0 && len(rest) == 1 && fixed && !strings.ContainsAny(rest[0].Text, "*?[") {
			return text(rest[0].Text)
		}
	case "get-date":
		if len(rest) == 1 && fixed && len(options) == 1 && strings.HasPrefix("-format", options[0]) && !strings.ContainsAny(rest[0].Text, `/\gGdDfFtTuUoOrRsS:`) || len(rest) == 1 && fixed && dateFormat.MatchString(rest[0].Text) {
			return one(Word{Text: anyName, Glob: true})
		}
		return value{plain: true}
	case "new-object":
		if len(rest) > 0 && OnlyData(rest[0].Text) {
			return value{plain: true, fresh: !slices.ContainsFunc(rest, func(w Word) bool { return w.Dynamic })}
		}
	}
	unknown.fresh = makesNew[strings.ToLower(out[0].Words[0].Text)]
	return unknown
}

// dateFormat matches formats with at least two different parts, which print no slash.
var dateFormat = regexp.MustCompile(`^(?:y{2,4}|M{1,4}|d{1,4}|H{1,2}|h{1,2}|m{1,2}|s{1,2}|f{1,4}|[-_. ]){2,}$`)

// builtin follows the commands that change what later text means.
func (p *pwsh) builtin(name string, out Command, args []arg) (answer, error) {
	name = name[strings.LastIndexByte(name, '\\')+1:] // Microsoft.PowerShell.Utility\Set-Variable
	first, there := value{}, false
	for i, one := range args {
		if one.option != "" && !strings.HasPrefix("-name", strings.ToLower(one.option)) {
			continue
		}
		if one.option == "" && (i == 0 || args[i-1].option == "" || strings.HasPrefix("-name", strings.ToLower(args[i-1].option))) {
			first, there = one.v, true
			break
		}
	}
	switch name {
	case "set-variable", "sv", "set", "new-variable", "nv", "clear-variable", "clv", "remove-variable", "rv":
		if reaches(args) {
			return answer{}, errVariable
		}
		w, known := first.single()
		if !there || !known || w.Dynamic || strings.ContainsAny(w.Text, ":*?[") {
			p.loseAll()
			break
		}
		v := value{}
		if (name == "set-variable" || name == "sv" || name == "set" || name == "new-variable" || name == "nv") && len(args) == 2 && args[0].option == "" && args[1].option == "" {
			v = args[1].v
		}
		if !pwshOwn.MatchString(w.Text) {
			p.assign(strings.ToLower(w.Text), v)
		}
	case "set-location", "sl", "cd", "chdir", "push-location", "pushd", "pop-location", "popd":
		p.moved = true
		p.env = p.env.drop(inFolder)
	case ".", "import-module", "ipmo", "set-alias", "sal", "new-alias", "nal", "set-item", "si":
		p.loseAll()
	case "invoke-expression", "iex":
		w, known := first.single()
		if len(args) != 1 || args[0].option != "" || !known || w.Dynamic || w.Glob || out.Redirects != nil || p.up.known() || p.up.from != nil {
			p.loseAll()
			break
		}
		if err := p.enter(); err != nil {
			return answer{}, err
		}
		defer p.leave()
		var found []Command
		err := p.within(w.Text, func() error {
			var inner []Command
			inner, p.inner = p.inner, nil
			var err error
			found, _, err = p.list(0)
			found = append(p.inner, found...)
			p.inner = inner
			return err
		})
		p.assigned = true
		return answer{out: found}, err
	}
	return answer{out: []Command{out}}, nil
}
