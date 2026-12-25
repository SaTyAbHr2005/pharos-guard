package leaks

import (
	"regexp"
	"slices"
	"strings"
)

const (
	maxName     = 128 // the end of a longer name decides
	maxHarmless = 256 // a longer value is never a placeholder
	maxRefused  = 20  // so often a part of the text is read again
)

// keywords are the parts of a name that make its value a secret. The name is
// compared in lower case and without - _ . and spaces.
var keywords = []struct {
	word string
	kind
}{
	{"password", kind{"Password", "high", 0.8}},
	{"passwd", kind{"Password", "high", 0.8}},
	{"passphrase", kind{"Password", "high", 0.8}},
	{"pwd", kind{"Password", "high", 0.8}},
	{"token", kind{"Access token", "high", 0.8}},
	{"secret", kind{"Secret value", "high", 0.8}},
	{"apikey", kind{"API key", "high", 0.8}},
	{"accesskey", kind{"Access key", "high", 0.8}},
	{"privatekey", kind{"Private key", "critical", 0.8}},
	{"encryptionkey", kind{"Encryption key", "critical", 0.8}},
	{"signingkey", kind{"Signing key", "critical", 0.8}},
	{"accountkey", kind{"Azure storage key", "critical", 0.9}},
	{"secretaccesskey", kind{"AWS secret access key", "critical", 0.9}},
	{"authorization", kind{"Sign-in header", "high", 0.9}},
}

// about lists what can follow a keyword when the value only describes the
// secret, such as password_file or token_count.
var about = regexp.MustCompile(`^s?(?:name|type|id|count|limit|len|size|file|path|dir|ur[il]|endpoint|policy|ttl|expir|lifetime|field|label|prompt|enabled|required|usage|budget|version|manager|provider|ref|regex|pattern|placeholder|store|reset|status|valid|strength|min|max|format|error|help|description|stdin|per|used|left|less|class|rotat|chang|updat|creat|last|keyref|iz|ary)`)

// pageToken is a place in a long list. Many harmless answers hold one.
var pageToken = regexp.MustCompile(`(?:page|continuation|next)token$`)

var separators = strings.NewReplacer("_", "", "-", "", ".", "", " ", "")

func plain(name string) string {
	if strings.Contains(name, "[SECRET") {
		name = marks.ReplaceAllString(name, "")
	}
	if len(name) > maxName {
		name = name[len(name)-maxName:]
	}
	return separators.Replace(strings.ToLower(name))
}

// secretName reports whether a value with this name is a secret.
func secretName(name string) (kind, bool) {
	name = strings.TrimSpace(name)
	short := plain(name)
	end, what := 0, kind{}
	for _, k := range keywords {
		if at := strings.LastIndex(short, k.word); at >= 0 && at+len(k.word) >= end {
			end, what = at+len(k.word), k.kind
		}
	}
	if end == 0 {
		lower := strings.ToLower(name)
		// DBPASS is a setting. PASS alone is mostly a test result.
		upper := name == strings.ToUpper(name) && len(name) > len("PASS") && strings.HasSuffix(name, "PASS")
		if strings.HasSuffix(lower, "_pass") || strings.HasSuffix(lower, "-pass") || upper && !strings.HasSuffix(name, "BYPASS") {
			return keywords[0].kind, true
		}
		return kind{}, false
	}
	return what, !about.MatchString(strings.TrimLeft(short[end:], "0123456789")) && !pageToken.MatchString(short[:end])
}

func quote(c byte) bool { return c == '"' || c == '\'' || c == '`' }

// nameBefore returns the name that ends before position end.
func nameBefore(text string, end int) string {
	name, start := wordBefore(text, end)
	if name == "" || !typeName(name) {
		return name
	}
	// password: str = "x" and password string = "x" have a type in between.
	if start > 0 && text[start-1] == '[' {
		_, start = wordBefore(text, start-1)
	}
	for start > 0 && (text[start-1] == ' ' || text[start-1] == '\t') {
		start--
	}
	if start > 0 && text[start-1] == ':' {
		start--
	}
	name, _ = wordBefore(text, start)
	return name
}

func wordBefore(text string, end int) (string, int) {
	for end > 0 && strings.IndexByte(" \t\"'`\\]?*", text[end-1]) >= 0 {
		end--
	}
	start := end
	for start > 0 && end-start < maxName && (wordDashDot(text[start-1]) || text[start-1] == '$') {
		start--
	}
	name := text[start:end]
	if name == "SECRET" && start > 0 && text[start-1] == '[' {
		return "", start // an earlier replacement, not a name
	}
	if strings.EqualFold(name, "key") && start > 1 && text[start-1] == ' ' {
		// API key: x
		first := start - 1
		for first > 0 && start-first < maxName && alnum(text[first-1]) {
			first--
		}
		return text[first:end], first
	}
	return name, start
}

// value is where the value after a name or an option is, without its quotes.
type value struct {
	start, end int
	quoted     bool
	signIn     bool // a word such as Bearer came first
}

// scheme is the word before the secret in a sign-in header. A quote can come first.
var scheme = regexp.MustCompile(`(?i)^[ \t]*[fbru$@]?\\*["'` + "`" + `]?[ \t]*(?:bearer|basic|token)[ \t]+`)

func valueAt(text string, i int) value {
	// Markdown: **Password:** x
	if strings.HasPrefix(text[i:], "**") {
		i += 2
	}
	if skip := len(scheme.FindString(text[i:min(len(text), i+64)])); skip > 0 {
		v := bare(text, i+skip)
		v.signIn = true
		return v
	}
	for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
		i++
	}
	open := i
	if open+1 < len(text) && strings.IndexByte("bBfFrRuU@$", text[open]) >= 0 && quote(text[open+1]) {
		open++ // b"x" and $'x'
	}
	slashes := open
	for open < len(text) && open-slashes < 16 && text[open] == '\\' {
		open++
	}
	if open == len(text) || !quote(text[open]) {
		return bare(text, i)
	}
	return quoted(text, open, open-slashes)
}

// quoted reads to the matching quote or the end of the line. A quote that is
// itself inside a quoted text has slashes before it, and so does its partner.
func quoted(text string, open, slashes int) value {
	mark := text[open]
	start := open + 1
	if strings.HasPrefix(text[start:], strings.Repeat(string(mark), 2)) {
		start += 2 // """x"""
	}
	run := 0
	for i := start; i < len(text) && text[i] != '\n'; i++ {
		switch {
		case text[i] == '\\':
			run++
			continue
		case text[i] == mark && (run < slashes || run%(2*slashes+2) == slashes):
			end := i - min(run, slashes)
			// In a shell, 'a'b and 'a'"b" are one value.
			if slashes == 0 && i+1 < len(text) && (alnum(text[i+1]) || quote(text[i+1])) && open+1 == start {
				if rest := bare(text, i+1); rest.end > i+1 {
					end = rest.end
					if text[end-1] == mark {
						end-- // keep the text around the value balanced
					}
				}
			}
			return value{start, end, true, false}
		}
		run = 0
	}
	end := start + len(text[start:])
	if line := strings.IndexByte(text[start:], '\n'); line >= 0 {
		end = start + line
	}
	return value{start, end, true, false}
}

// bare reads a value without quotes. When its end is not clear it reads on,
// because half a secret must never stay visible.
func bare(text string, start int) value {
	for start < len(text) && (text[start] == ' ' || text[start] == '\t') {
		start++
	}
	i := start
scan:
	for i < len(text) && text[i] > ' ' && text[i] != 0x7F {
		switch c := text[i]; c {
		case '"', '\'', '`':
			if i+1 == len(text) || !alnum(text[i+1]) {
				break scan
			}
			// A quote inside a word opens a part that can hold spaces.
			for end := i + 1; end < len(text) && text[end] != '\n'; end++ {
				if text[end] == c {
					i = end
					break
				}
			}
		case '\\':
			if i+1 < len(text) && text[i+1] == ' ' {
				i++ // an escaped space
			}
		case ',', ';', '&':
			if endsValue(text[i+1:]) {
				break scan
			}
		case '<':
			if strings.HasPrefix(text[i:], "</") {
				break scan
			}
		}
		i++
	}
	end := i
	// Closing characters without a partner belong to the text around the value.
	extra := map[byte]int{}
	for _, pair := range []string{"()", "[]", "{}"} {
		extra[pair[1]] = strings.Count(text[start:end], pair[1:]) - strings.Count(text[start:end], pair[:1])
	}
	for end > start {
		c := text[end-1]
		escape := c == '\\' && end < len(text) && quote(text[end])
		if extra[c] <= 0 && c != ',' && c != ';' && !escape {
			break
		}
		extra[c]--
		end--
	}
	return value{start, end, false, false}
}

// endsValue reports whether the text after a , ; or & starts something new.
func endsValue(rest string) bool {
	if rest == "" || rest[0] <= ' ' || quote(rest[0]) || strings.IndexByte(",;&", rest[0]) >= 0 {
		return true
	}
	for i := 0; i < len(rest) && i < 40; i++ {
		if rest[i] == '=' || rest[i] == ':' {
			return i > 0
		}
		if !wordDashDot(rest[i]) && rest[i] != ' ' {
			return false
		}
	}
	return false
}

var (
	reference = regexp.MustCompile(`^(?:(?:\$\{[^{}]*\}?|\$\([^)]*\)?|\$\{?\{\{[^}]*(?:\}\})?|\{\{[^}]*(?:\}\})?|\{[\w.]*\}|\$env:\w+|\$[A-Za-z_]\w*|\$[0-9@*#?]|%\w+%|%[sdvq])[-_:./@]*)+$`)
	settings  = regexp.MustCompile(`^(?:process\.env\b|os\.environ\b|os\.getenv\b|import\.meta\.env\b|env\.[A-Za-z_]|ENV\[|System\.getenv\b|getenv\()`)
	template  = regexp.MustCompile(`^<[A-Za-z][\w .:|/-]*>?$`)
	yours     = regexp.MustCompile(`(?i)^your(?:[-_ ][-_ a-z]*|password|token|secret|key)$`)
	generic   = regexp.MustCompile(`(?i)^(?:list|dict|set|tuple|optional|union|option|vec|array|map|promise|result)[\[<]`)
	structure = regexp.MustCompile(`^(?:[\[({][\w.,$:\[\]()]*[\])}]*$|\(+[A-Za-z_][\w$]*\.[A-Za-z_])`)
	call      = regexp.MustCompile(`^[&*!]?[A-Za-z_$][\w$]*(?:(?:(?:\.|->|::)[A-Za-z_$][\w$]*)+\(|\((?:\)|["'A-Za-z_]|$))`)
	index     = regexp.MustCompile(`^[&*]?[A-Za-z_$][\w$.]*\[(?:["':]\w|\d+\]|\w+\]$|[^\]]*\]$)`)
	member    = regexp.MustCompile(`^[&*!]?[A-Za-z_$][\w$]*(?:(?:\.|->|::|\?\.)[A-Za-z_$][\w$]*)+$`)
	// Keys that the documentation of AWS uses.
	example = regexp.MustCompile(`^(?:A[KS]IA[A-Z0-9]{9}EXAMPLE|[A-Za-z0-9/+]{30}EXAMPLEKEY)$`)
	// The names in minified code, as in {token:e} and n.token=function.
	minified = regexp.MustCompile(`^(?:void 0|![01]|function|typeof|[A-Za-z_$]{1,2}(?:$|[})?;]|\|\||&&|=\w+\())`)
	// In "token: " + x the quote ends a text, and code goes on after it.
	joined = regexp.MustCompile(`^[+%] ?[A-Za-z_$][\w$.]*[(),+]`)
	owner  = regexp.MustCompile(`^[&*!]?(?:self|this|config|cfg|settings|args|opts|options|props|req|request|env|user|params|data|ctx)\W`)
)

func set(words string) map[string]bool {
	out := map[string]bool{}
	for word := range strings.FieldsSeq(words) {
		out[word] = true
	}
	return out
}

var (
	types = set(`string str text varchar char byte bytes number int integer float bool boolean any object unknown
		never void secretstr interface`)
	nothing = set(`null none nil undefined true false yes no optional required redacted placeholder replace_me
		replace-me replaceme todo tbd n/a hidden masked`)
	// Without quotes these are code or a sentence, such as "token: the one from step 2".
	sentence = set(`the a an your my must should is are was see for to in not this that and or if with it be of on
		can will new await async function func lambda flag option argument parameter auth authentication
		authorization credentials header`)
)

func typeName(word string) bool {
	return types[strings.ToLower(strings.Trim(word, "*&?[]"))]
}

// harmless reports whether a value only stands for a secret.
func harmless(value string, quoted bool) bool {
	value = strings.TrimSpace(value)
	if strings.Contains(value, "[SECRET") {
		if rest := marks.ReplaceAllString(value, ""); rest != value {
			return strings.IndexFunc(rest, func(r rune) bool { return r > 0x7F || alnum(byte(r)) }) < 0
		}
	}
	if len(value) > maxHarmless {
		return false
	}
	lower := strings.ToLower(value)
	switch {
	case strings.IndexFunc(value, func(r rune) bool { return r > 0x7F || alnum(byte(r)) }) < 0 && len(value) <= 2:
		return true
	case strings.Trim(value, "*") == "", len(value) > 2 && strings.Trim(value, "xX*.-_#?") == "":
		return true
	case nothing[strings.Trim(lower, "[]()<>:")], typeName(value), yours.MatchString(value), example.MatchString(value):
		return true
	case reference.MatchString(value), settings.MatchString(value), template.MatchString(value):
		return true
	}
	if quoted {
		return joined.MatchString(value)
	}
	return structure.MatchString(value) || generic.MatchString(value) ||
		call.MatchString(value) || index.MatchString(value) || strings.HasPrefix(value, "-") && strings.Trim(value, "-") == ""
}

// isSecret reports whether the value of a name that secretName accepted is a secret.
func isSecret(name, text string, v value) bool {
	content := text[v.start:v.end]
	if harmless(content, v.quoted) {
		return false
	}
	// {token:e,password:t} and n.password=e
	if !v.quoted && v.start > 0 && (text[v.start-1] == ':' || strings.Contains(name, ".")) && minified.MatchString(content) {
		return false
	}
	if !v.quoted && v.start > 0 && text[v.start-1] == ' ' && sentence[strings.ToLower(content)] {
		return false
	}
	setting := v.start > 0 && text[v.start-1] > ' ' || name == strings.ToUpper(name) && strings.Contains(name, "_")
	if !v.quoted && !setting && plainWord(content) {
		return false
	}
	short := plain(name)
	if strings.HasSuffix(short, "authorization") && !v.signIn && (len(content) < 16 || strings.Contains(content, " ")) {
		return false
	}
	if strings.Trim(content, "0123456789.,-") == "" &&
		(strings.HasSuffix(short, "tokens") || strings.HasSuffix(short, "token") && len(content) < 6) {
		return false // a count
	}
	if strings.HasSuffix(short, "pwd") && location.MatchString(content) {
		return false // the working directory
	}
	return v.quoted || !variable(name, content)
}

func letter(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }

// plainWord reports whether a value is one word in one case, as in
// "unexpected token: identifier". A weak password that is only letters is
// therefore missed after "password: ". It is found in quotes, after
// password= without a space, and after a name such as DB_PASSWORD.
func plainWord(text string) bool {
	text = strings.TrimRight(text, ".")
	return len(text) <= 20 && strings.TrimFunc(text, letter) == "" &&
		(text == strings.ToLower(text) || text == strings.ToUpper(text))
}

// plainWords reports whether a value is a phrase, such as "Enter your password".
func plainWords(text string) bool {
	fields := strings.Fields(text)
	return len(fields) > 1 && !slices.ContainsFunc(fields, func(word string) bool {
		return strings.TrimFunc(word, func(r rune) bool { return letter(r) || r == '.' }) != ""
	})
}

var location = regexp.MustCompile(`^(?:[/~.]|[A-Za-z]:[\\/])`)

// variable reports whether a value without quotes is a name in program code,
// as in password=password or token: cfg.Token.
func variable(name, value string) bool {
	if member.MatchString(value) {
		if owner.MatchString(value) {
			return true
		}
		for part := range strings.FieldsFuncSeq(value, func(r rune) bool { return strings.ContainsRune(".->:?&*!", r) }) {
			if _, ok := secretName(part); ok {
				return true
			}
		}
		return false
	}
	value = strings.TrimLeft(value, "&*!")
	name = name[strings.LastIndexByte(name, '.')+1:]
	if name == strings.ToUpper(name) {
		return name == value // DB_PASSWORD=password is a weak password, not code
	}
	cut := len(value) - len(name)
	if cut < 0 || !strings.EqualFold(value[cut:], name) {
		return false
	}
	// access_token and accessToken end with the name token, mytoken does not.
	return cut == 0 || value[cut-1] == '_' || upperOrDigit(value[cut]) && alnum(value[cut-1])
}
