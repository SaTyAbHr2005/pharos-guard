package leaks

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	privateKey     = kind{"Private key", "critical", 1}
	googleAccount  = kind{"Google service account key", "critical", 1}
	telegramToken  = kind{"Telegram bot token", "high", 0.9}
	addressLogin   = kind{"Password in an address", "high", 0.9}
	loginOption    = kind{"Password in a command", "high", 0.9}
	passwordOption = kind{"Password in a command", "high", 0.8}
)

// A format is a secret that starts with fixed text. The lengths are shorter
// than the ones in use, so that a small change by the vendor is still found.
type format struct {
	prefix string
	inside func(byte) bool // may follow the prefix
	least  int             // characters after the prefix
	dots   int
	kind
}

var formats = []format{
	{"AKIA", upperOrDigit, 16, 0, kind{"AWS access key ID", "high", 1}},
	{"ASIA", upperOrDigit, 16, 0, kind{"AWS temporary access key ID", "high", 1}},
	{"AIza", wordOrDash, 35, 0, kind{"Google API key", "high", 1}},
	{"ghp_", wordDashDot, 20, 0, kind{"GitHub token", "critical", 1}},
	{"gho_", wordDashDot, 20, 0, kind{"GitHub token", "critical", 1}},
	{"ghu_", wordDashDot, 20, 0, kind{"GitHub token", "critical", 1}},
	{"ghs_", wordDashDot, 20, 0, kind{"GitHub token", "critical", 1}},
	{"ghr_", wordDashDot, 20, 0, kind{"GitHub token", "critical", 1}},
	{"github_pat_", wordOrDash, 20, 0, kind{"GitHub token", "critical", 1}},
	{"glpat-", wordDashDot, 16, 0, kind{"GitLab token", "critical", 1}},
	{"xoxb-", wordDashDot, 10, 0, kind{"Slack token", "high", 1}},
	{"xoxp-", wordDashDot, 10, 0, kind{"Slack token", "high", 1}},
	{"xoxa-", wordDashDot, 10, 0, kind{"Slack token", "high", 1}},
	{"xoxr-", wordDashDot, 10, 0, kind{"Slack token", "high", 1}},
	{"xoxs-", wordDashDot, 10, 0, kind{"Slack token", "high", 1}},
	{"xapp-", wordDashDot, 10, 0, kind{"Slack token", "high", 1}},
	{"hooks.slack.com/", pathPart, 24, 0, kind{"Slack hook address", "high", 1}},
	{"sk_live_", wordOrDash, 10, 0, kind{"Stripe live key", "critical", 1}},
	{"rk_live_", wordOrDash, 10, 0, kind{"Stripe live key", "critical", 1}},
	{"sk_test_", wordOrDash, 10, 0, kind{"Stripe test key", "medium", 1}},
	{"rk_test_", wordOrDash, 10, 0, kind{"Stripe test key", "medium", 1}},
	{"sk-ant-", wordOrDash, 16, 0, kind{"Anthropic API key", "critical", 1}},
	{"sk-proj-", wordOrDash, 16, 0, kind{"OpenAI API key", "critical", 1}},
	{"sk-", wordOrDash, 20, 0, kind{"AI service API key", "high", 0.9}},
	{"npm_", alnum, 30, 0, kind{"npm token", "critical", 1}},
	{"pypi-", wordOrDash, 32, 0, kind{"PyPI token", "critical", 1}},
	{"SG.", wordDashDot, 32, 1, kind{"SendGrid API key", "high", 1}},
	{"hf_", alnum, 30, 0, kind{"Hugging Face token", "high", 1}},
	{"eyJ", wordDashDot, 16, 2, kind{"JSON web token", "high", 0.9}},
}

func digit(c byte) bool        { return c >= '0' && c <= '9' }
func upperOrDigit(c byte) bool { return c >= 'A' && c <= 'Z' || digit(c) }
func alnum(c byte) bool        { return upperOrDigit(c) || c >= 'a' && c <= 'z' }
func wordOrDash(c byte) bool   { return alnum(c) || c == '_' || c == '-' }
func wordDashDot(c byte) bool  { return wordOrDash(c) || c == '.' }
func pathPart(c byte) bool     { return wordOrDash(c) || c == '/' }

// search runs every check once. Each one reads the text a fixed number of times.
func search(text string) []span {
	if len(text) < 5 { // shorter than any secret with its name
		return nil
	}
	var found []span
	found = keyBlocks(text, found)
	for i := range formats {
		found = formats[i].find(text, found)
	}
	found = addresses(text, found)
	found = named(text, found)
	found = options(text, found)
	return merge(found)
}

const (
	blockBegin = "-----BEGIN "
	blockEnd   = "-----END "
	maxHeader  = 64
)

// keyHeader returns where a private key block starts, or -1.
func keyHeader(text string) int {
	for i := 0; ; {
		next := strings.Index(text[i:], blockBegin)
		if next < 0 {
			return -1
		}
		i += next
		header := text[i+len(blockBegin) : min(len(text), i+len(blockBegin)+maxHeader)]
		if name, _, _ := strings.Cut(header, "--"); strings.Contains(name, "PRIVATE KEY") {
			return i
		}
		i += len(blockBegin)
	}
}

// keyBlockEnd returns where the block that is open at the start of text ends,
// and whether its last line was there.
func keyBlockEnd(text string) (int, bool) {
	end := strings.Index(text, blockEnd)
	if end < 0 {
		return len(text), false
	}
	end += len(blockEnd)
	tail := text[end:min(len(text), end+maxHeader)]
	if dashes := strings.Index(tail, "-----"); dashes >= 0 {
		return end + dashes + len("-----"), true
	}
	end += len(tail)
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end++ // never stop inside a character
	}
	return end, true
}

func keyBlocks(text string, found []span) []span {
	what := privateKey
	if strings.Contains(text, "service_account") {
		what = googleAccount
	}
	for i := 0; ; {
		start := keyHeader(text[i:])
		if start < 0 {
			return found
		}
		start += i
		length, _ := keyBlockEnd(text[start:])
		i = start + length
		found = append(found, span{start, i, what})
	}
}

func (f *format) find(text string, found []span) []span {
	for i := 0; ; {
		next := strings.Index(text[i:], f.prefix)
		if next < 0 {
			return found
		}
		start := i + next
		i = start + len(f.prefix)
		if !startsWord(text, start) {
			continue
		}
		// A run that is too short has no longer one inside it, so the search
		// goes on after it. This keeps the work linear.
		for i < len(text) && f.inside(text[i]) {
			i++
		}
		rest := text[start+len(f.prefix) : i]
		if len(rest) < f.least || strings.Count(rest, ".") < f.dots {
			continue
		}
		if f.prefix == "sk-" && !hasLongPart(rest) {
			continue // such as a CSS class
		}
		// A dot at the end belongs to the sentence.
		found = append(found, span{start, start + len(f.prefix) + len(strings.TrimRight(rest, ".")), f.kind})
	}
}

func hasLongPart(text string) bool {
	for part := range strings.FieldsFuncSeq(text, func(r rune) bool { return r == '-' || r == '_' }) {
		if len(part) >= 16 {
			return true
		}
	}
	return false
}

// startsWord reports whether a new word starts at i. The letter of an escaped
// newline and the digits of a %3D are not part of the word after them.
func startsWord(text string, i int) bool {
	return i == 0 || !alnum(text[i-1]) ||
		i >= 2 && text[i-2] == '\\' ||
		i >= 3 && text[i-3] == '%'
}

// addresses finds the password in scheme://user:PASSWORD@host.
func addresses(text string, found []span) []span {
	const slashes = "://"
	for i := 0; ; {
		next := strings.Index(text[i:], slashes)
		if next < 0 {
			return found
		}
		start := i + next + len(slashes)
		i = start
		if start == len(slashes) || !alnum(text[start-len(slashes)-1]) {
			continue
		}
		end := start
		for end < len(text) && text[end] > ' ' && !strings.ContainsRune("\"'`<>\\", rune(text[end])) {
			if strings.HasPrefix(text[end:], slashes) {
				break
			}
			end++
		}
		i = end
		address := text[start:end]
		host := address
		if slash := strings.IndexAny(address, "/?#"); slash >= 0 {
			host = address[:slash]
		}
		colon := strings.IndexByte(host, ':')
		if colon < 0 {
			continue
		}
		at := strings.LastIndexByte(host, '@')
		if at < 0 && strings.Trim(host[colon+1:], "0123456789") != "" {
			// Not a port, so a password with a slash that should have been escaped.
			at = strings.LastIndexByte(address, '@')
		}
		if at > colon && !harmless(address[colon+1:at], true) {
			found = append(found, span{start + colon + 1, start + at, addressLogin})
		}
	}
}

// named finds the value in NAME=value, NAME: value and NAME => value.
func named(text string, found []span) []span {
	for i := 0; ; {
		next := strings.IndexAny(text[i:], "=:")
		if next < 0 {
			return found
		}
		sep := i + next
		i = sep + 1
		if text[sep] == ':' {
			if s, ok := telegram(text, sep); ok {
				found = append(found, s)
				i = s.end
				continue
			}
		}
		name := nameBefore(text, sep)
		what, ok := secretName(name)
		if !ok {
			continue
		}
		after := sep + 1
		for after < len(text) && after < sep+3 && (text[after] == '=' || text[after] == '>') {
			after++
		}
		if text[sep] == ':' && strings.HasPrefix(text[after:], "-") && sep > len(name) &&
			strings.HasSuffix(text[:sep-len(name)], "${") {
			after++ // the default in ${NAME:-default}
		}
		v := valueAt(text, after)
		if isSecret(name, text, v) {
			found = append(found, span{v.start, v.end, what})
			i = max(i, v.end)
		}
	}
}

func telegram(text string, colon int) (span, bool) {
	start, end := colon, colon+1
	for start > 0 && colon-start < 13 && digit(text[start-1]) {
		start--
	}
	if colon-start < 6 || colon-start > 12 {
		return span{}, false
	}
	for end < len(text) && wordOrDash(text[end]) {
		end++
	}
	return span{start, end, telegramToken}, end-colon-1 >= 34
}

// programs remembers which programs a command has named so far, because -u and
// -p mean a password only for some of them.
type programs struct{ curl, mysql, sshpass bool }

func (p *programs) see(text string) {
	p.curl = p.curl || strings.Contains(text, "curl")
	p.mysql = p.mysql || strings.Contains(text, "mysql") || strings.Contains(text, "mariadb")
	p.sshpass = p.sshpass || strings.Contains(text, "sshpass")
}

// option says where the secret of a command option is.
type option struct {
	kind
	glued int  // where the value starts inside the word itself, or 0 for the next word
	login bool // the value is user:password
}

// curl allows -u name:pass, -uname:pass and, after options without a value,
// -sSu name:pass.
var curlLogin = regexp.MustCompile(`^(?:-[sSkfLviIgGnN#jlaqRO0-9]*[uU]|--user=?|--proxy-user=?)`)

// secretOption reads one word of a command.
func secretOption(word string, seen programs) (option, bool) {
	if len(word) < 2 || word[0] != '-' {
		return option{}, false
	}
	if seen.curl {
		if at := len(curlLogin.FindString(word)); at == len(word) {
			return option{loginOption, 0, true}, true
		} else if at > 0 {
			return option{loginOption, at, true}, true
		}
	}
	if (seen.mysql || seen.sshpass) && strings.HasPrefix(word, "-p") && len(word) > 2 {
		return option{passwordOption, 2, false}, true
	}
	if seen.sshpass && word == "-p" {
		return option{passwordOption, 0, false}, true
	}
	if strings.Contains(word, "=") {
		return option{}, false // named finds it
	}
	what, ok := secretName(word)
	return option{what, 0, false}, ok
}

// secretIn returns the part of an option's value that is the secret.
func (o option) secretIn(value string, quoted bool) (int, bool) {
	from := 0
	if o.login {
		colon := strings.IndexByte(value, ':')
		if colon < 0 {
			return 0, false
		}
		from = colon + 1
	}
	secret := value[from:]
	if len(secret) > 0 && secret[0] == '-' && !quoted && from == 0 && o.glued == 0 {
		return 0, false // the next option
	}
	if !quoted && from == 0 && o.glued == 0 && sentence[strings.ToLower(secret)] {
		return 0, false
	}
	if strings.ToUpper(secret) == secret && !quoted {
		if _, ok := secretName(secret); ok {
			return 0, false // the usage text --password PASSWORD
		}
	}
	return from, !harmless(secret, quoted)
}

// options finds the value in --password value, curl -u and mysql -p.
func options(text string, found []span) []span {
	if !strings.Contains(text, "-") {
		return found
	}
	var known, seen programs
	known.see(text)
	watch := known != programs{}
	read := 0
	for i := 0; ; {
		next := strings.IndexByte(text[i:], '-')
		if next < 0 {
			return found
		}
		start := i + next
		i = start + 1
		if start > 0 && !strings.ContainsRune(" \t\n\r\"'`([{,;=", rune(text[start-1])) {
			continue
		}
		if watch {
			seen = seen.upTo(text, read, start)
			read = start
		}
		end := start
		for end < len(text) && text[end] > ' ' && text[end] != ',' && !quote(text[end]) {
			end++
		}
		i = end
		if end+1 < len(text) && quote(text[end]) && text[end+1] > ' ' && text[end+1] != ',' {
			end++ // the value of -p"x" starts here
		}
		o, ok := secretOption(text[start:end], seen)
		if !ok {
			continue
		}
		at := start + o.glued
		if o.glued == 0 {
			if at = nextWord(text, end); at < 0 {
				continue
			}
		}
		v := valueAt(text, at)
		if from, ok := o.secretIn(text[v.start:v.end], v.quoted); ok {
			found = append(found, span{v.start + from, v.end, o.kind})
			i = max(i, v.end)
		}
	}
}

// upTo reads on to position to, and forgets the programs when a new command starts.
func (p programs) upTo(text string, from, to int) programs {
	for i := from; i < to; i++ {
		rest := text[i:to]
		switch text[i] {
		case '\n':
			if i == 0 || text[i-1] != '\\' {
				p = programs{}
			}
		case '&', '|', ';':
			if strings.HasPrefix(rest, "&&") || strings.HasPrefix(rest, "| ") || strings.HasPrefix(rest, "||") || strings.HasPrefix(rest, "; ") {
				p = programs{}
			}
		case 'c', 'm', 's':
			p.curl = p.curl || strings.HasPrefix(rest, "curl")
			p.mysql = p.mysql || strings.HasPrefix(rest, "mysql") || strings.HasPrefix(rest, "mariadb")
			p.sshpass = p.sshpass || strings.HasPrefix(rest, "sshpass")
		}
	}
	return p
}

// nextWord returns where the word after an option starts, or -1. It also steps
// over the quotes and the comma of a list such as ["--token", "x"].
func nextWord(text string, i int) int {
	start := i
	for i < len(text) && (text[i] == '\\' || quote(text[i])) {
		i++
	}
	spaces := i
	for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
		i++
		if strings.HasPrefix(text[i:], "\\\n") {
			i += 2 // the command goes on in the next line
		}
	}
	if i < len(text) && text[i] == ',' && spaces > start {
		return i + 1
	}
	if i > spaces {
		return i
	}
	return -1
}
