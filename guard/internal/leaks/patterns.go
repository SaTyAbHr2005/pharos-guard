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
	spokenSecret   = kind{"Password in a sentence", "high", 0.7}
	signedAddress  = kind{"Signature in an address", "high", 0.9}
	sessionCookie  = kind{"Session cookie", "high", 0.8}
)

// A format is a secret that starts with fixed text. The lengths are shorter
// than the ones in use, so that a small change by the vendor is still found.
type format struct {
	prefix string
	inside func(byte) bool // may follow the prefix
	least  int             // characters after the prefix
	dots   int
	kind
	source string // the vendor's page with the prefix, or empty when none was found
}

// The sources were read on 24 December 2026. They give the prefix. The lengths
// are our own. A format without a source is certain enough to hide the value,
// but not to call the finding always right.
//
// GitHub writes that its tokens end with a checksum, but not with which order of
// digits. A key that does not fit its checksum is also worth hiding, because it
// can be a damaged real one. So no checksum is used here.
//
// The server reads this table from formats.json. TestFormatsFile writes it.
var formats = []format{
	{"AKIA", upperOrDigit, 16, 0, kind{"AWS access key ID", "high", 1}, "https://docs.aws.amazon.com/IAM/latest/UserGuide/reference_identifiers.html"},
	{"ASIA", upperOrDigit, 16, 0, kind{"AWS temporary access key ID", "high", 1}, "https://docs.aws.amazon.com/IAM/latest/UserGuide/reference_identifiers.html"},
	{"AIza", wordOrDash, 35, 0, kind{"Google API key", "high", 1}, "https://docs.cloud.google.com/docs/authentication/api-keys"},
	{"ghp_", wordDashDot, 20, 0, kind{"GitHub token", "critical", 1}, "https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/about-authentication-to-github"},
	{"gho_", wordDashDot, 20, 0, kind{"GitHub token", "critical", 1}, "https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/about-authentication-to-github"},
	{"ghu_", wordDashDot, 20, 0, kind{"GitHub token", "critical", 1}, "https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/about-authentication-to-github"},
	{"ghs_", wordDashDot, 20, 0, kind{"GitHub token", "critical", 1}, "https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/about-authentication-to-github"},
	{"ghr_", wordDashDot, 20, 0, kind{"GitHub token", "critical", 1}, "https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/about-authentication-to-github"},
	{"github_pat_", wordOrDash, 20, 0, kind{"GitHub token", "critical", 1}, "https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/about-authentication-to-github"},
	{"glpat-", wordDashDot, 16, 0, kind{"GitLab token", "critical", 1}, "https://docs.gitlab.com/security/tokens/"},
	{"glrt-", wordDashDot, 16, 0, kind{"GitLab runner token", "critical", 1}, "https://docs.gitlab.com/security/tokens/"},
	{"glrtr-", wordDashDot, 16, 0, kind{"GitLab runner token", "critical", 1}, "https://docs.gitlab.com/security/tokens/"},
	{"gldt-", wordDashDot, 16, 0, kind{"GitLab deploy token", "critical", 1}, "https://docs.gitlab.com/security/tokens/"},
	{"glcbt-", wordDashDot, 16, 0, kind{"GitLab job token", "critical", 1}, "https://docs.gitlab.com/security/tokens/"},
	{"glptt-", wordDashDot, 16, 0, kind{"GitLab trigger token", "critical", 1}, "https://docs.gitlab.com/security/tokens/"},
	{"glft-", wordDashDot, 16, 0, kind{"GitLab feed token", "critical", 1}, "https://docs.gitlab.com/security/tokens/"},
	{"glimt-", wordDashDot, 16, 0, kind{"GitLab mail token", "critical", 1}, "https://docs.gitlab.com/security/tokens/"},
	{"glagent-", wordDashDot, 16, 0, kind{"GitLab agent token", "critical", 1}, "https://docs.gitlab.com/security/tokens/"},
	{"gloas-", wordDashDot, 16, 0, kind{"GitLab application secret", "critical", 1}, "https://docs.gitlab.com/security/tokens/"},
	{"glsoat-", wordDashDot, 16, 0, kind{"GitLab SCIM token", "critical", 1}, "https://docs.gitlab.com/security/tokens/"},
	{"glwt-", wordDashDot, 16, 0, kind{"GitLab workspace token", "critical", 1}, "https://docs.gitlab.com/security/tokens/"},
	{"glffct-", wordDashDot, 16, 0, kind{"GitLab feature flag token", "critical", 1}, "https://docs.gitlab.com/security/tokens/"},
	{"xoxb-", wordDashDot, 10, 0, kind{"Slack token", "high", 1}, "https://docs.slack.dev/authentication/tokens/"},
	{"xoxp-", wordDashDot, 10, 0, kind{"Slack token", "high", 1}, "https://docs.slack.dev/authentication/tokens/"},
	{"xapp-", wordDashDot, 10, 0, kind{"Slack token", "high", 1}, "https://docs.slack.dev/authentication/tokens/"},
	{"xwfp-", wordDashDot, 10, 0, kind{"Slack token", "high", 1}, "https://docs.slack.dev/authentication/tokens/"},
	{"xoxe-", wordDashDot, 10, 0, kind{"Slack refresh token", "high", 1}, "https://docs.slack.dev/authentication/using-token-rotation/"},
	{"xoxa-", wordDashDot, 10, 0, kind{"Slack token", "high", 0.9}, ""},
	{"xoxr-", wordDashDot, 10, 0, kind{"Slack token", "high", 0.9}, ""},
	{"xoxs-", wordDashDot, 10, 0, kind{"Slack token", "high", 0.9}, ""},
	{"xoxc-", wordDashDot, 10, 0, kind{"Slack token", "high", 0.9}, ""},
	{"hooks.slack.com/", pathPart, 24, 0, kind{"Slack hook address", "high", 1}, "https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/"},
	{"discord.com/api/webhooks/", pathPart, 40, 0, kind{"Discord hook address", "high", 1}, "https://docs.discord.com/developers/resources/webhook"},
	{"discord.com/api/v10/webhooks/", pathPart, 40, 0, kind{"Discord hook address", "high", 1}, "https://docs.discord.com/developers/resources/webhook"},
	{"discordapp.com/api/webhooks/", pathPart, 40, 0, kind{"Discord hook address", "high", 0.9}, ""},
	{"sk_live_", wordOrDash, 10, 0, kind{"Stripe live key", "critical", 1}, "https://docs.stripe.com/keys"},
	{"rk_live_", wordOrDash, 10, 0, kind{"Stripe live key", "critical", 1}, "https://docs.stripe.com/keys"},
	{"sk_org_live_", wordOrDash, 10, 0, kind{"Stripe live key", "critical", 1}, "https://docs.stripe.com/keys"},
	{"sk_test_", wordOrDash, 10, 0, kind{"Stripe test key", "medium", 1}, "https://docs.stripe.com/keys"},
	{"rk_test_", wordOrDash, 10, 0, kind{"Stripe test key", "medium", 1}, "https://docs.stripe.com/keys"},
	{"sk_org_test_", wordOrDash, 10, 0, kind{"Stripe test key", "medium", 1}, "https://docs.stripe.com/keys"},
	{"sk-ant-", wordOrDash, 16, 0, kind{"Anthropic API key", "critical", 1}, "https://platform.claude.com/docs/en/api/beta/organization/api_keys/retrieve"},
	{"sk-proj-", wordOrDash, 16, 0, kind{"OpenAI API key", "critical", 0.9}, ""},
	{"sk-admin-", wordOrDash, 16, 0, kind{"OpenAI API key", "critical", 1}, "https://platform.openai.com/docs/api-reference/admin-api-keys/list"},
	{"sk-or-v1-", wordOrDash, 40, 0, kind{"OpenRouter API key", "critical", 1}, "https://openrouter.ai/docs/api_reference/authentication"},
	{"sk-", wordOrDash, 20, 0, kind{"AI service API key", "high", 0.9}, ""},
	{"npm_", alnum, 30, 0, kind{"npm token", "critical", 0.9}, ""},
	{"pypi-", wordOrDash, 32, 0, kind{"PyPI token", "critical", 1}, "https://docs.pypi.org/api/secrets/"},
	{"SG.", wordDashDot, 32, 1, kind{"SendGrid API key", "high", 1}, "https://www.twilio.com/docs/sendgrid/api-reference/api-keys/create-api-keys"},
	{"hf_", alnum, 30, 0, kind{"Hugging Face token", "high", 1}, "https://huggingface.co/docs/hub/security-tokens"},
	{"dckr_pat_", wordOrDash, 20, 0, kind{"Docker token", "critical", 1}, "https://docs.docker.com/reference/api/hub/latest.yaml"},
	{"dckr_oat_", wordOrDash, 20, 0, kind{"Docker token", "critical", 1}, "https://docs.docker.com/reference/api/hub/latest.yaml"},
	{"dop_v1_", wordOrDash, 40, 0, kind{"DigitalOcean token", "critical", 0.9}, ""},
	{"doo_v1_", wordOrDash, 40, 0, kind{"DigitalOcean token", "critical", 1}, "https://docs.digitalocean.com/reference/api/oauth/"},
	{"shpat_", wordOrDash, 24, 0, kind{"Shopify token", "critical", 1}, "https://shopify.dev/docs/apps/build/authentication-authorization/access-tokens"},
	{"shppa_", wordOrDash, 24, 0, kind{"Shopify token", "critical", 1}, "https://shopify.dev/docs/apps/build/authentication-authorization/access-tokens"},
	{"shpss_", wordOrDash, 24, 0, kind{"Shopify shared secret", "critical", 0.9}, ""},
	{"gsk_", wordOrDash, 40, 0, kind{"Groq API key", "high", 1}, "https://console.groq.com/docs/production-readiness/security-onboarding"},
	{"xai-", wordOrDash, 40, 0, kind{"xAI API key", "high", 0.9}, ""},
	{"GOCSPX-", wordOrDash, 20, 0, kind{"Google client secret", "critical", 0.9}, ""},
	{"ya29.", wordDashDot, 20, 0, kind{"Google access token", "high", 1}, "https://docs.cloud.google.com/iam/docs/create-short-lived-credentials-direct"},
	{"ATATT3x", base64Part, 40, 0, kind{"Atlassian API token", "critical", 0.9}, ""},
	{"lin_api_", wordOrDash, 30, 0, kind{"Linear API key", "high", 0.9}, ""},
	{"ntn_", wordOrDash, 36, 0, kind{"Notion token", "high", 1}, "https://developers.notion.com/page/changelog"},
	{"sbp_", wordOrDash, 30, 0, kind{"Supabase token", "critical", 1}, "https://supabase.com/docs/reference/api/introduction"},
	{"sb_secret_", wordOrDash, 20, 0, kind{"Supabase secret key", "critical", 1}, "https://supabase.com/docs/guides/getting-started/api-keys"},
	{"whsec_", base64Part, 20, 0, kind{"Webhook signing secret", "high", 1}, "https://docs.stripe.com/webhooks"},
	{"hvs.", wordDashDot, 20, 0, kind{"HashiCorp Vault token", "critical", 1}, "https://developer.hashicorp.com/vault/docs/concepts/tokens"},
	{"hvb.", wordDashDot, 20, 0, kind{"HashiCorp Vault token", "critical", 1}, "https://developer.hashicorp.com/vault/docs/concepts/tokens"},
	{"hvr.", wordDashDot, 20, 0, kind{"HashiCorp Vault token", "critical", 1}, "https://developer.hashicorp.com/vault/docs/concepts/tokens"},
	{"AGE-SECRET-KEY-1", upperOrDigit, 40, 0, kind{"age secret key", "critical", 1}, "https://github.com/C2SP/C2SP/blob/main/age.md"},
	{"eyJ", wordDashDot, 16, 2, kind{"JSON web token", "high", 0.9}, "https://www.rfc-editor.org/rfc/rfc7519"},
}

func digit(c byte) bool        { return c >= '0' && c <= '9' }
func upperOrDigit(c byte) bool { return c >= 'A' && c <= 'Z' || digit(c) }
func alnum(c byte) bool        { return upperOrDigit(c) || c >= 'a' && c <= 'z' }
func wordOrDash(c byte) bool   { return alnum(c) || c == '_' || c == '-' }
func wordDashDot(c byte) bool  { return wordOrDash(c) || c == '.' }
func pathPart(c byte) bool     { return wordOrDash(c) || c == '/' }
func base64Part(c byte) bool   { return pathPart(c) || c == '+' || c == '=' }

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
	found = elements(text, found)
	found = spoken(text, found)
	found = netrc(text, found)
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
		if example.MatchString(text[start:i]) {
			continue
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
	cookiesRead := 0
	var long refused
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
		if isCookie(name) {
			if sep >= cookiesRead {
				found, cookiesRead = cookies(text, sep+1, found)
			}
			continue
		}
		switch strings.ToLower(name) {
		case "sig":
			start := sep - len(name)
			if start == 0 || strings.IndexByte("?&;", text[start-1]) >= 0 {
				if v := bare(text, i); v.end-v.start >= 20 {
					found = append(found, span{v.start, v.end, signedAddress})
					i = v.end
				}
			}
			continue
		case "value":
			name = pairName(text, sep)
		}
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
		compared := after > sep+1 && text[after-1] == '=' && !v.quoted && v.start > after // if token == x
		typed := text[sep] == ':' && !v.quoted && strings.HasPrefix(text[v.end:], " = ")  // token: Token = x
		if (compared || typed || !isSecret(name, text, v)) && !long.often(v) {
			continue
		}
		found = append(found, span{v.start, v.end, what})
		i = max(i, v.end)
	}
}

// refused counts how often a long value was read and then not taken. A name
// inside such a value reads the rest of it once more, so token=x_token=x_token
// and so on would take the square of its length. After a few times, the whole
// value is hidden. That is the safe side, and no ordinary text looks like this.
type refused struct{ until, times int }

func (r *refused) often(v value) bool {
	if v.end-v.start <= maxHarmless {
		return false
	}
	if v.start >= r.until {
		r.times = 0
	}
	r.until = max(r.until, v.end)
	r.times++
	return r.times > maxRefused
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
type programs struct{ curl, mysql, sshpass, redis, docker, login bool }

func (p *programs) see(text string) {
	p.curl = p.curl || strings.Contains(text, "curl")
	p.mysql = p.mysql || strings.Contains(text, "mysql") || strings.Contains(text, "mariadb")
	p.sshpass = p.sshpass || strings.Contains(text, "sshpass")
	p.redis = p.redis || strings.Contains(text, "redis-cli")
	p.docker = p.docker || strings.Contains(text, "docker") || strings.Contains(text, "podman")
	p.login = p.login || strings.Contains(text, "login")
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
	signIn := seen.docker && seen.login
	if (seen.mysql || seen.sshpass || signIn) && strings.HasPrefix(word, "-p") && len(word) > 2 {
		if signIn && word[2] == '=' && len(word) > 3 {
			return option{passwordOption, 3, false}, true
		}
		return option{passwordOption, 2, false}, true
	}
	if (seen.sshpass || signIn) && word == "-p" || seen.redis && (word == "-a" || word == "--pass") {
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
	if ports.MatchString(value) {
		return 0, false // docker run -p 80:80
	}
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

var ports = regexp.MustCompile(`^(?:[\d.]+:)?\d+:\d+(?:/\w+)?$`)

// options finds the value in --password value, curl -u and mysql -p.
func options(text string, found []span) []span {
	if !strings.Contains(text, "-") {
		return found
	}
	var known, seen programs
	known.see(text)
	watch := known != programs{}
	read := 0
	var long refused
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
		if from, ok := o.secretIn(text[v.start:v.end], v.quoted); ok || long.often(v) {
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
		case 'c', 'm', 's', 'r', 'd', 'p', 'l':
			p.curl = p.curl || strings.HasPrefix(rest, "curl")
			p.mysql = p.mysql || strings.HasPrefix(rest, "mysql") || strings.HasPrefix(rest, "mariadb")
			p.sshpass = p.sshpass || strings.HasPrefix(rest, "sshpass")
			p.redis = p.redis || strings.HasPrefix(rest, "redis-cli")
			p.docker = p.docker || strings.HasPrefix(rest, "docker") || strings.HasPrefix(rest, "podman")
			p.login = p.login || strings.HasPrefix(rest, "login")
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

// pair is the first half of name: DB_PASSWORD, value: x, with or without quotes.
var pair = regexp.MustCompile(`(?i)(?:name|key)["'\\]*\s*[:=]\s*["'\\]*([\w.-]+)["'\\]*\s*,?\s*["'\\]*$`)

// pairName returns the name that belongs to the word value before position end.
func pairName(text string, end int) string {
	_, start := wordBefore(text, end)
	if half := pair.FindStringSubmatch(text[max(0, start-200):start]); half != nil {
		return half[1]
	}
	return ""
}

var (
	// cookieDetail is a part of Set-Cookie that says how to use the cookie.
	cookieDetail = regexp.MustCompile(`(?i)^(?:path|domain|expires|max-age|samesite|priority|version|comment)$`)
	cookieName   = regexp.MustCompile(`(?i)sess|sid|auth|jwt|csrf|xsrf|login|remember`)
)

func isCookie(name string) bool {
	return strings.EqualFold(name, "cookie") || strings.EqualFold(name, "set-cookie")
}

// cookies finds the values in the rest of a Cookie or Set-Cookie header, and
// returns where the header ends. A short value such as theme=dark is no secret.
func cookies(text string, start int, found []span) ([]span, int) {
	for start < len(text) && strings.IndexByte(" \t\"'`\\", text[start]) >= 0 {
		start++
	}
	end := len(text)
	if stop := strings.IndexAny(text[start:], "\"'`\\\r\n"); stop >= 0 {
		end = start + stop
	}
	at := start
	for part := range strings.SplitSeq(text[start:end], ";") {
		name, content, ok := strings.Cut(part, "=")
		from := at + len(name) + 1
		at += len(part) + 1
		name = strings.TrimSpace(name)
		if !ok || cookieDetail.MatchString(name) || harmless(content, true) {
			continue
		}
		if _, secret := secretName(name); secret || len(content) >= 16 || cookieName.MatchString(name) {
			found = append(found, span{from, from + len(content), sessionCookie})
		}
	}
	return found, end
}

// elements finds the value in <password>value</password>.
func elements(text string, found []span) []span {
	last := 0
	for i := 0; ; {
		next := strings.Index(text[i:], "</")
		if next < 0 {
			return found
		}
		end := i + next
		i = end + 2
		for i < len(text) && (wordDashDot(text[i]) || text[i] == ':') {
			i++
		}
		// Only the text since the last closing tag is read, so the work stays linear.
		open := strings.LastIndexByte(text[last:end], '>')
		from := last + open + 1
		last = i
		if open < 0 || i == len(text) || text[i] != '>' {
			continue
		}
		content := text[from:end]
		if what, ok := secretName(text[end+2 : i]); ok && !harmless(content, true) && !plainWords(content) {
			found = append(found, span{from, end, what})
		}
	}
}

// spoken finds "the password is x". Most sentences only describe a password, so
// x needs letters together with a digit or a sign.
func spoken(text string, found []span) []span {
	const is = " is "
	for i := 0; ; {
		next := strings.Index(text[i:], is)
		if next < 0 {
			return found
		}
		at := i + next
		i = at + len(is) - 1 // the space can start the next one
		name, _ := wordBefore(text, at)
		if _, ok := secretName(name); !ok {
			continue
		}
		v := valueAt(text, at+len(is))
		content := strings.TrimRight(text[v.start:v.end], ".,:!?")
		if strings.ContainsFunc(content, letter) && strings.ContainsAny(content, "0123456789!@#$%^&*+=~") &&
			!harmless(content, v.quoted) && !technical.MatchString(content) && !member.MatchString(content) {
			found = append(found, span{v.start, v.end, spokenSecret})
			i = max(i, v.end)
		}
	}
}

// technical is a word with a digit that describes a password.
var technical = regexp.MustCompile(`(?i)^(?:\d+-?[a-z]{2,}|(?:base|sha-?|md|utf-?|oauth|aes-?|hs|rs|es|v)\d+(?:-?[a-z]+)?)$`)

var netrcLine = regexp.MustCompile(`\b(?:machine\s+\S+|default)\s+login\s+\S+\s+password\s+`)

// netrc finds the value in machine example.com login bob password x.
func netrc(text string, found []span) []span {
	if !strings.Contains(text, "login") || !strings.Contains(text, "password") {
		return found
	}
	for _, line := range netrcLine.FindAllStringIndex(text, -1) {
		if v := bare(text, line[1]); !harmless(text[v.start:v.end], false) {
			found = append(found, span{v.start, v.end, keywords[0].kind})
		}
	}
	return found
}
