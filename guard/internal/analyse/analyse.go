// Package analyse works out what a tool call would really do. It reads text
// only and never runs anything.
package analyse

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/paths"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/shell"
)

const (
	exact   = "exact"
	partial = "partial"
	unknown = "unknown"

	maxEffects = 1000
	maxValue   = 8192
	maxInput   = 1 << 20
	maxWork    = 50_000_000 // characters compared with label rules, so that a long command cannot take minutes
	longPart   = 64
)

// hidden stands for an argument that only exists when the command runs. Real
// words never hold this character, because text with it is refused.
const hidden = "\x00"

// Analyser finds the effects of tool calls under one set of settings.
type Analyser struct {
	settings contracts.Settings
	rules    []rule
	length   int // of all patterns together
}

// rule is a path label with its pattern split up once.
type rule struct {
	contracts.PathLabel
	parts [][]rune
}

// New returns an analyser for these settings.
func New(settings contracts.Settings) *Analyser {
	a := &Analyser{settings: settings}
	for _, label := range settings.PathLabels {
		a.rules = append(a.rules, rule{label, simple(parts(label.Pattern))})
		a.length += len(label.Pattern) + 1
	}
	return a
}

// Effects returns at least one effect. It never fails: what cannot be read is
// an execute with certainty unknown.
func (a *Analyser) Effects(tool contracts.Tool) []contracts.Effect {
	r := &reader{Analyser: a, seen: map[string]bool{}, cwds: []string{""}}
	if tool.Cwd != nil {
		r.cwds[0] = *tool.Cwd
	}
	r.tool(tool)
	if r.unreadable || len(r.effects) == 0 {
		return []contracts.Effect{{
			Type:      "execute",
			Target:    contracts.Target{Kind: "unknown", Labels: []string{}},
			Certainty: unknown,
		}}
	}
	return r.effects
}

// reader collects the effects of one tool call.
type reader struct {
	*Analyser
	// cwds[0] is the current folder. The others are folders that the command
	// would still be in if a cd before it failed.
	cwds       []string
	effects    []contracts.Effect
	seen       map[string]bool
	unreadable bool // one part cannot be read, so nothing about the action is sure
	partial    bool // the command at hand gets arguments that cannot be seen
	powershell bool // the text at hand is PowerShell
	added      int
	work       int
}

func (r *reader) add(typ, kind, value, certainty string, labels ...string) {
	r.added++
	if r.partial && certainty == exact {
		certainty = partial
	}
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxValue || strings.Contains(value, hidden) {
		r.unreadable = true
		return
	}
	key := strings.Join(append([]string{typ, kind, value, certainty}, labels...), hidden)
	if r.seen[key] {
		return
	}
	if len(r.effects) == maxEffects {
		r.unreadable = true
		return
	}
	r.seen[key] = true
	r.effects = append(r.effects, contracts.Effect{
		Type:      typ,
		Target:    contracts.Target{Kind: kind, Value: value, Labels: append([]string{}, labels...)},
		Certainty: certainty,
	})
}

func (r *reader) tool(tool contracts.Tool) {
	if tool.Kind == "mcp_tool" {
		r.mcp(tool)
		return
	}
	if tool.Kind == "sub_agent" {
		r.add("execute", "tool", tool.Name, partial)
		return
	}
	in := r.input(tool.Input)
	switch tool.Kind {
	case "shell":
		command := in.need("command")
		switch strings.ToLower(tool.Name) {
		case "powershell", "pwsh":
			r.script(command, true, 0)
		case "cmd":
			r.unreadable = true
		default:
			r.script(command, false, 0)
		}
	case "file_read":
		r.fileTool(in, "read")
	case "file_write":
		r.fileTool(in, "write")
	case "file_search":
		r.search(tool.Name, in)
	case "web_fetch":
		r.visit(in.need("url"), false, exact)
	case "web_search":
		in.need("query")
		r.add("fetch_external", "unknown", "web search", exact)
		r.add("send_external", "unknown", "web search", partial)
	default:
		r.add("execute", "unknown", tool.Name, unknown)
	}
}

// fields is the input of a tool.
type fields struct {
	r      *reader
	values map[string]jsontext.Value
}

func (r *reader) input(raw jsontext.Value) fields {
	in := fields{r: r}
	// This decoder refuses repeated names, where two programs could read two different values.
	if len(raw) > maxInput || json.Unmarshal(raw, &in.values) != nil {
		r.unreadable = true
	}
	return in
}

// get returns "" when the field is missing. A field that is there and is not
// a text with something in it makes the action unreadable.
func (in fields) get(name string) string {
	raw, there := in.values[name]
	if !there || raw.Kind() == 'n' {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) != nil || text == "" || strings.Contains(text, hidden) {
		in.r.unreadable = true
	}
	return text
}

func (in fields) need(name string) string {
	text := in.get(name)
	if text == "" {
		in.r.unreadable = true
	}
	return text
}

func (r *reader) mcp(tool contracts.Tool) {
	server := ""
	if tool.MCPServer != nil {
		server = *tool.MCPServer
	}
	name := server + "/" + tool.Name
	for _, known := range r.settings.MCPTools {
		if server == "" || known.Server != server || known.Tool != tool.Name {
			continue
		}
		for _, effect := range known.Effects {
			labels := slices.Clone(known.Labels)
			if effect == "fetch_external" && !slices.Contains(known.Effects, "send_external") && !slices.Contains(labels, "untrusted_content") {
				labels = append(labels, "untrusted_content")
			}
			r.add(effect, "tool", name, exact, labels...)
		}
	}
	if r.added == 0 {
		r.add("execute", "unknown", name, unknown)
	}
}

func (r *reader) fileTool(in fields, typ string) {
	for _, field := range []string{"file_path", "path", "notebook_path"} {
		if text := in.get(field); text != "" {
			r.path(typ, plain(text), exact, false)
		}
	}
	if r.added == 0 {
		r.unreadable = true
	}
}

// search handles tools that list or search a folder. Nearly every folder could
// hold a labelled place somewhere below it, so a search gets those labels only
// when its pattern names such a place. A search for *.csv in a folder that
// holds hr/ is therefore not labelled. The label comes when a found file is read.
func (r *reader) search(tool string, in fields) {
	pattern, glob, folder := in.get("pattern"), in.get("glob"), in.get("path")
	if pattern == "" && glob == "" && folder == "" {
		r.unreadable = true
		return
	}
	if folder == "" {
		folder = "."
	}
	// In a content search the pattern is text to look for, never a place.
	if !strings.Contains(strings.ToLower(tool), "grep") && pattern != "" {
		if strings.HasPrefix(pattern, "~") || strings.HasPrefix(pattern, "/") || strings.HasPrefix(pattern, `\`) ||
			drive.MatchString(pattern) || slices.Contains(parts(pattern), "..") {
			glob := plain(pattern)
			glob.Glob = strings.ContainsAny(pattern, "*?[")
			r.path("read", glob, exact, false)
		}
	}
	r.searchIn(plain(folder), pattern, glob)
}

func (r *reader) searchIn(folder shell.Word, patterns ...string) {
	forms, labels, ok := r.locate(folder, false)
	if !ok {
		return
	}
	var all []string
	for _, pattern := range patterns {
		list := expand(pattern)
		if list == nil {
			r.unreadable = true
			return
		}
		all = append(all, list...)
	}
	for _, form := range forms {
		for _, pattern := range all {
			if !r.spend(len(form) + len(pattern)) {
				return
			}
			for _, rule := range r.rules {
				if !slices.Contains(labels, rule.Label) && names(form, pattern, rule) {
					labels = append(labels, rule.Label)
				}
			}
		}
	}
	r.addPath("read", forms, labels, exact)
}

const maxChoices = 64

// expand turns a{b,c} into ab and ac. It returns nothing when there are too many choices.
func expand(pattern string) []string {
	list := []string{pattern}
	for i := 0; i < len(list); {
		at := choice.FindStringIndex(list[i])
		if at == nil {
			i++
			continue
		}
		before, options, after := list[i][:at[0]], strings.Split(list[i][at[0]+1:at[1]-1], ","), list[i][at[1]:]
		if len(list)+len(options) > maxChoices {
			return nil
		}
		list = slices.Delete(list, i, i+1)
		for _, option := range options {
			list = append(list, before+option+after)
		}
	}
	return list
}

// names says whether a search pattern names a place that a label rule is about.
func names(folder, pattern string, rule rule) bool {
	if pattern == "" || strings.HasPrefix(pattern, "!") {
		return false
	}
	wanted := parts(pattern)
	if !overlap(simple(slices.Concat(parts(folder), []string{"**"}, wanted, []string{"**"})), rule.parts) {
		return false
	}
	says := func(part []rune) bool { return strings.Trim(string(part), "*?") != "" }
	for _, part := range simple(wanted) {
		if says(part) && slices.ContainsFunc(rule.parts, func(place []rune) bool { return says(place) && overlapPart(place, part) }) {
			return true
		}
	}
	return false
}

func plain(text string) shell.Word { return shell.Word{Text: text} }

var (
	drive = regexp.MustCompile(`^[A-Za-z]:`)
	// The rest of the path must be plain, so that only the home folder is left to fill in.
	bashHome       = regexp.MustCompile(`^(\$HOME|\$\{HOME\})([/\\][^$(){}` + "`" + `]*)?$`)
	powershellHome = regexp.MustCompile(`(?i)^(\$HOME|\$\{HOME\}|\$env:HOME|\$env:USERPROFILE|\$\{env:USERPROFILE\})([/\\][^$(){}` + "`" + `]*)?$`)
	noFile         = regexp.MustCompile(`(?i)^(/dev/(null|stdin|stdout|stderr|tty|fd/[0-9]+))$`)
	windowsNoFile  = regexp.MustCompile(`(?i)^nul:?$`)
	network        = regexp.MustCompile(`(?i)^/dev/(tcp|udp)/([^/]*)/`)
)

// readable says whether the text of a word is all there.
func (r *reader) readable(w shell.Word) bool {
	if !w.Dynamic {
		return true
	}
	if r.powershell {
		return powershellHome.MatchString(w.Text)
	}
	return bashHome.MatchString(w.Text)
}

// path adds the effects of touching a path. below says that the command also
// takes everything inside a folder.
func (r *reader) path(typ string, w shell.Word, certainty string, below bool) {
	if strings.Contains(w.Text, hidden) {
		r.add(typ, "unknown", "", partial)
		return
	}
	if noFile.MatchString(w.Text) || drive.MatchString(r.cwds[0]) && windowsNoFile.MatchString(w.Text) || r.powershell && strings.EqualFold(w.Text, "$null") {
		return
	}
	if place := network.FindStringSubmatch(w.Text); place != nil && r.readable(w) {
		r.send(place[2], exact)
		return
	}
	forms, labels, ok := r.locate(w, below)
	if ok {
		r.addPath(typ, forms, labels, certainty)
	}
}

func (r *reader) addPath(typ string, forms, labels []string, certainty string) {
	for _, form := range forms {
		r.add(typ, "path", form, certainty, labels...)
	}
	for _, form := range forms {
		if server, found := strings.CutPrefix(form, "//"); found {
			server, _, _ = strings.Cut(server, "/")
			if server == "wsl.localhost" { // Linux on this machine
				continue
			}
			domain := r.domain(server)
			switch {
			case domain == "" || paths.Trusted(r.settings.TrustedDomains, domain):
			case typ == "read":
				r.fetch(server, certainty, false)
			case typ == "write":
				r.send(server, certainty)
			}
		}
		if typ == "write" && startsAgain(form) {
			r.add("change_persistence", "path", form, certainty, labels...)
		}
	}
}

// locate puts a path in the fixed spelling, once as written and once with
// links followed, and finds its labels.
func (r *reader) locate(w shell.Word, below bool) (forms, labels []string, ok bool) {
	text, rest := w.Text, []string(nil)
	if w.Glob {
		first := strings.IndexAny(text, "*?[")
		if first < 0 {
			r.unreadable = true
			return nil, nil, false
		}
		cut := strings.LastIndexAny(text[:first], `/\`) + 1
		text, rest = text[:cut], parts(text[cut:])
		if text == "" {
			text = "."
		}
	}
	if below {
		rest = append(rest, "**")
	}
	if w.Text == "" || !r.readable(w) || slices.Contains(rest, "..") {
		r.unreadable = true
		return nil, nil, false
	}
	var found []string
	for i, cwd := range r.cwds {
		path, err := paths.Clean(text, cwd)
		if err != nil {
			r.unreadable = true
			return nil, nil, false
		}
		if i == 0 {
			forms = path.Both()
		}
		found = append(found, path.Both()...)
	}
	slices.Sort(found)
	labels = []string{}
	for _, form := range slices.Compact(found) {
		if !r.spend(len(form) + len(w.Text)) {
			return nil, nil, false
		}
		var area [][]rune
		if rest != nil {
			area = simple(append(parts(form), rest...))
		}
		for _, rule := range r.rules {
			if slices.Contains(labels, rule.Label) {
				continue
			}
			if paths.Match(rule.Pattern, form) || rest != nil && overlap(area, rule.parts) {
				labels = append(labels, rule.Label)
			}
		}
	}
	return forms, labels, true
}

// spend limits the time for comparing paths with the label rules.
func (r *reader) spend(length int) bool {
	r.work += length * r.length
	if r.work > maxWork {
		r.unreadable = true
	}
	return !r.unreadable
}

func parts(path string) []string {
	return strings.Split(strings.ReplaceAll(path, `\`, "/"), "/")
}

var (
	set    = regexp.MustCompile(`\[[^\]]*\]`)
	choice = regexp.MustCompile(`\{[^{}]*\}`)
)

// simple leaves only * and ? as signs, and drops upper and lower case. That can only add labels.
func simple(list []string) [][]rune {
	var found [][]rune
	for _, part := range list {
		found = append(found, []rune(strings.ToLower(set.ReplaceAllString(part, "?"))))
	}
	return found
}

// overlap says whether two patterns of path parts can fit the same path.
func overlap(a, b [][]rune) bool {
	return meets(a, b, func(part []rune) bool { return string(part) == "**" }, overlapPart)
}

func overlapPart(a, b []rune) bool {
	return meets(a, b, func(r rune) bool { return r == '*' }, func(x, y rune) bool { return x == y || x == '?' || y == '?' })
}

// meets says whether two patterns can fit the same thing. many marks an item
// that stands for any number of items.
func meets[T any](a, b []T, many func(T) bool, same func(x, y T) bool) bool {
	row := make([]bool, len(b)+1)
	row[0] = true
	for j, y := range b {
		row[j+1] = row[j] && many(y)
	}
	next := make([]bool, len(b)+1)
	for _, x := range a {
		next[0] = row[0] && many(x)
		for j, y := range b {
			if many(x) || many(y) {
				next[j+1] = row[j+1] || next[j]
			} else {
				next[j+1] = row[j] && same(x, y)
			}
		}
		row, next = next, row
	}
	return row[len(b)]
}

// again matches files that a system or program reads by itself when it starts.
var again = regexp.MustCompile(`(?i)(/(\.bashrc|\.bash_profile|\.bash_login|\.bash_logout|\.bash_aliases|\.profile|\.zshrc|\.zprofile|\.zshenv|\.zlogin|[^/]*profile\.ps1|config\.fish)` +
	`|/\.git/hooks(/.*)?|/\.ssh/authorized_keys2?|/programs/startup(/.*)?|/launch(agents|daemons)(/.*)?|/systemd/(system|user)(/.*)?|/autostart/.*|/spool/cron(/.*)?` +
	`|^/etc/(cron[^/]*|profile|bash\.bashrc|zshrc|rc\.local|init\.d|profile\.d|ld\.so\.preload)(/.*)?)$`)

func startsAgain(path string) bool { return again.MatchString(path) }

// domain returns "" and marks the action as unreadable when a host has no fixed spelling.
func (r *reader) domain(host string) string {
	domain, err := paths.Domain(host)
	if err != nil || domain == "" {
		r.unreadable = true
		return ""
	}
	return domain
}

// send adds the effect of sending data to a host. A trusted host is inside the company.
func (r *reader) send(host, certainty string) {
	if domain := r.domain(host); paths.Trusted(r.settings.TrustedDomains, domain) {
		r.add("write", "domain", domain, certainty)
	} else {
		r.add("send_external", "domain", domain, certainty)
	}
}

// fetch adds the effect of getting something from a host. When the same request
// also sends data there, that data leaves before the answer comes back, so the
// answer cannot have influenced it and the label stays off.
func (r *reader) fetch(host, certainty string, sends bool) {
	domain := r.domain(host)
	switch {
	case paths.Trusted(r.settings.TrustedDomains, domain):
		r.add("read", "domain", domain, certainty)
	case sends:
		r.add("fetch_external", "domain", domain, certainty)
	default:
		r.add("fetch_external", "domain", domain, certainty, "untrusted_content")
	}
}

// visit adds the effects of one web request. sends says that the request
// carries data besides its address.
func (r *reader) visit(address string, sends bool, certainty string) {
	if strings.Contains(address, hidden) {
		if !sends {
			r.add("fetch_external", "unknown", "", partial)
		}
		r.add("send_external", "unknown", "", partial)
		return
	}
	u := r.parse(address)
	if u == nil {
		return
	}
	if u.Scheme == "file" {
		path := u.Path
		if len(path) > 2 && drive.MatchString(path[1:]) {
			path = path[1:]
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			path = "//" + u.Host + path
		}
		r.path("read", plain(path), certainty, false)
		return
	}
	if sends {
		r.send(u.Hostname(), certainty)
		return
	}
	carries := u.RawQuery != "" || u.Fragment != ""
	for part := range strings.SplitSeq(u.EscapedPath(), "/") {
		text, err := url.PathUnescape(part)
		carries = carries || err != nil || utf8.RuneCountInString(text) > longPart
	}
	r.fetch(u.Hostname(), certainty, carries || u.User != nil)
	if u.User != nil {
		r.send(u.Hostname(), certainty)
	} else if carries {
		r.send(u.Hostname(), partial)
	}
}

// parse reads a web or file address. Everything else marks the action as unreadable.
func (r *reader) parse(address string) *url.URL {
	u, err := url.Parse(address)
	if err != nil || len(address) > maxValue || strings.Contains(address, `\`) || strings.ContainsFunc(address, unicode.IsControl) ||
		u.Opaque != "" || u.Scheme != "file" && (u.Host == "" || u.Scheme != "http" && u.Scheme != "https") {
		r.unreadable = true
		return nil
	}
	return u
}
