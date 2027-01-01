// Package analyse works out what a tool call would really do. It reads text
// only and never runs anything.
package analyse

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/url"
	"path"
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

// inside follows a folder and stands for files somewhere below it, such as the
// ones that find hands to another command. It is refused in real text too.
const inside = "\x01"

// Labels for the places of Pharos itself. They stay inside the edge program.
const (
	OwnFolder  = "pharos_folder"
	OwnProgram = "pharos_program"
)

// Own holds the places of Pharos in the fixed spelling, each in its written and
// its resolved form. Patterns are for files that count like the program wherever
// they are, such as the settings that call it.
type Own struct{ Folder, Program, Patterns []string }

// depth says how much below a path a command takes along.
type depth int

const (
	alone depth = iota // the path itself
	// Everything below it, for rules that start at a fixed place. A rule that
	// starts with ** could fit below every folder, so it would mark every command.
	searched
	whole // everything below it, for every rule
)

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
	fixed bool // it starts at a fixed place and not with **
	exact bool // only a path that is fully known can fit
}

// New returns an analyser for these settings and the places of Pharos itself.
func New(settings contracts.Settings, own Own) *Analyser {
	a := &Analyser{settings: settings}
	add := func(label contracts.PathLabel, fixed bool) {
		a.rules = append(a.rules, rule{label, literal(parts(label.Pattern)), fixed, false})
		a.length += len(label.Pattern) + 1
	}
	for _, label := range settings.PathLabels {
		first := parts(strings.TrimPrefix(label.Pattern, "/"))[0]
		add(label, !strings.ContainsAny(first, "*?"))
	}
	for _, folder := range own.Folder {
		if folder != "" {
			add(contracts.PathLabel{Pattern: strings.TrimSuffix(folder, "/") + "/**", Label: OwnFolder}, true)
		}
	}
	for _, program := range own.Program {
		if program != "" {
			add(contracts.PathLabel{Pattern: program, Label: OwnProgram}, true)
		}
	}
	for _, pattern := range own.Patterns {
		add(contracts.PathLabel{Pattern: pattern, Label: OwnProgram}, false)
		// Otherwise "rm *.json" would look like an attack in every folder.
		a.rules[len(a.rules)-1].exact = true
	}
	return a
}

// fits compares a path that is fully known. The places of Pharos are compared as
// plain text, because a sign such as * in them is part of a name.
func (r rule) fits(form string) bool {
	switch r.Label {
	case OwnFolder:
		return paths.Inside(strings.TrimSuffix(r.Pattern, "/**"), form)
	case OwnProgram:
		if r.fixed {
			return form == r.Pattern
		}
	}
	return paths.Match(r.Pattern, form)
}

// Effects returns at least one effect. It never fails: what cannot be read is
// an execute with certainty unknown.
func (a *Analyser) Effects(tool contracts.Tool) []contracts.Effect {
	r := &reader{Analyser: a, seen: map[string]bool{}, cwds: []string{""}, places: map[[2]string]found{}}
	if tool.Cwd != nil {
		r.cwds[0] = *tool.Cwd
	}
	r.tool(tool)
	if r.unreadable || len(r.effects) == 0 {
		slices.Sort(r.own)
		return []contracts.Effect{{
			Type:      "execute",
			Target:    contracts.Target{Kind: "unknown", Labels: append([]string{}, slices.Compact(r.own)...)},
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
	cwds        []string
	effects     []contracts.Effect
	seen        map[string]bool
	unreadable  bool                            // one part cannot be read, so nothing about the action is sure
	partial     bool                            // the command at hand gets arguments that cannot be seen
	powershell  bool                            // the text at hand is PowerShell
	own         []string                        // labels of Pharos's own places that were touched
	feed        []shell.Word                    // file names that the command before gave to the next one in a pipe
	inOrder     bool                            // a command runs only when the one before it worked
	sourced     bool                            // the shell ran a file that can change what later commands mean
	gitChanged  bool                            // the settings of git changed, so a remote name can lead anywhere
	said        said                            // the text that the command before printed
	written     map[string]script               // files that this command line wrote, by their path
	tied        []string                        // both ends of the links that this command line makes
	tiedChanged bool                            // something was written to one of them
	earlier     map[string]script               // the same, before the command at hand
	outputs     map[*shell.Command][]shell.Word // what listed found out before
	places      map[[2]string]found             // paths that were looked up on the disk, shared by every reader of this call
	added       int
	work        int
	ran         int // commands read, counting each time that a script is read again
}

type found struct {
	path paths.Path
	err  error
}

// clean looks up a path once for each tool call. That saves time, and the same
// path cannot lead to two places within one answer.
func (r *reader) clean(text, cwd string) (paths.Path, error) {
	key := [2]string{text, cwd}
	place, there := r.places[key]
	if !there {
		place.path, place.err = paths.Clean(text, cwd)
		if r.places != nil {
			r.places[key] = place
		}
	}
	return place.path, place.err
}

func (r *reader) add(typ, kind, value, certainty string, labels ...string) {
	r.added++
	for _, label := range labels {
		if label == OwnFolder || label == OwnProgram {
			r.own = append(r.own, label)
		}
	}
	if (r.partial || r.sourced) && certainty == exact {
		certainty = partial
	}
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxValue || strings.ContainsAny(value, hidden+inside) {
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
	if tool.Kind == "function" && tool.Declared != nil {
		r.stated(tool.Name, tool.Declared.Effects, tool.Declared.Labels)
		r.inputTexts(tool.Name, tool.Input)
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
		if tool.Name == "apply_patch" {
			r.patch(in.need("command"))
			return
		}
		if tool.Name == "Delete" { // of Cursor
			r.fileTool(in, "delete")
			return
		}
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
	if json.Unmarshal(raw, &text) != nil || text == "" || strings.ContainsAny(text, hidden+inside) {
		in.r.unreadable = true
	}
	return text
}

// list returns a field that holds one text or a list of them.
func (in fields) list(name string) []string {
	raw, there := in.values[name]
	if !there || raw.Kind() != '[' {
		if text := in.get(name); text != "" {
			return []string{text}
		}
		return nil
	}
	var all []string
	if json.Unmarshal(raw, &all) != nil || len(all) > maxEffects ||
		slices.ContainsFunc(all, func(text string) bool { return text == "" || strings.ContainsAny(text, hidden+inside) }) {
		in.r.unreadable = true
		return nil
	}
	return all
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
		r.stated(name, known.Effects, known.Labels)
	}
	if r.added == 0 {
		r.add("execute", "unknown", name, unknown)
		return
	}
	r.inputTexts(name, tool.Input)
}

// stated adds what a person said that a tool or a function does.
func (r *reader) stated(name string, effects, known []string) {
	for _, effect := range effects {
		labels := slices.Clone(known)
		if effect == "fetch_external" && !slices.Contains(effects, "send_external") && !slices.Contains(labels, "untrusted_content") {
			labels = append(labels, "untrusted_content")
		}
		r.add(effect, "tool", name, exact, labels...)
	}
}

const (
	maxPathText = 1024
	maxLookups  = 50 // paths in one input that are looked up on the disk
	// The longest text that still counts as the subject of a question, such as
	// the number of a parcel. Everything longer can carry something out.
	shortText = 24
)

// inputTexts looks at the texts in the input of a tool or function that a
// person described. That person said what it does, and not with which file or
// with what in its question. Which field means what is not known.
func (r *reader) inputTexts(name string, input jsontext.Value) {
	does := func(types ...string) bool {
		return slices.ContainsFunc(r.effects, func(e contracts.Effect) bool { return slices.Contains(types, e.Type) })
	}
	writes, asks := does("write"), does("fetch_external") && !does("send_external")
	// A tool that only changes files does not hand on what is in them.
	takes := does("read", "fetch_external", "send_external", "execute")
	decoder := jsontext.NewDecoder(bytes.NewReader(input))
	together, lookups, long := 0, 0, false
	for {
		token, err := decoder.ReadToken()
		if err != nil {
			break // the end. An input that nobody can read was refused before
		}
		kind, count := decoder.StackIndex(decoder.StackDepth())
		isName := kind == '{' && count%2 == 1
		if token.Kind() == '0' {
			together += len(token.String())
			long = long || len(token.String()) > shortText
		}
		if token.Kind() != '"' {
			continue
		}
		text := token.String()
		if asks {
			for _, one := range webAddress.FindAllString(text, -1) {
				r.carries(one)
			}
			rest := utf8.RuneCountInString(webAddress.ReplaceAllString(text, ""))
			long = long || rest > shortText
			if !isName {
				together += rest
			}
		}
		if isName {
			continue
		}
		text = strings.ReplaceAll(strings.TrimPrefix(text, "file://"), `\`, "/")
		if len(text) > maxPathText { // ./././x is short for the disk
			if text = path.Clean(text); len(text) > maxPathText {
				continue
			}
		}
		if len(text) > 3 && text[0] == '/' && drive.MatchString(text[1:]) { // file:///C:/x
			text = text[1:]
		}
		if writes && likePath.MatchString(text) && startsAgain(path.Clean("/"+strings.TrimRight(text, " ./"))) {
			forms, labels, ok := r.tryLocate(plain(text))
			if !ok {
				forms = []string{strings.ToLower(text)}
			}
			for _, form := range forms {
				r.add("change_persistence", "path", form, partial, labels...)
			}
		}
		if takes && (likePath.MatchString(text) || likeFile.MatchString(text)) {
			lookups++
			r.private(text, lookups <= maxLookups)
		}
		if r.unreadable {
			return
		}
	}
	if asks && (long || together > longPart) {
		r.add("send_external", "tool", name, partial)
	}
}

// private adds the read of a file with a label that a text names. Links are
// followed only when look is set, because that needs the disk.
func (r *reader) private(text string, look bool) {
	if len(r.rules) == 0 {
		return
	}
	if look {
		if forms, labels, ok := r.tryLocate(plain(text)); ok {
			for _, form := range forms {
				if len(labels) > 0 {
					r.add("read", "path", form, partial, labels...)
				}
			}
			return
		}
	}
	// Without a folder, or without the disk, only the text can be compared.
	place := absolutePath(fold(text), fold(r.cwds[0]))
	if !r.spend(len(place)) {
		return
	}
	labels := []string{}
	for _, rule := range r.rules {
		if !slices.Contains(labels, rule.Label) && (rule.fits(place) || paths.Match(fold(rule.Pattern), fold(place))) {
			labels = append(labels, rule.Label)
		}
	}
	if len(labels) > 0 {
		r.add("read", "path", place, partial, labels...)
	}
}

// carries adds the sending in a web address that a tool opens. The rule is the
// same as for a tool that opens web pages.
func (r *reader) carries(address string) {
	quiet := &reader{Analyser: r.Analyser, cwds: r.cwds, seen: map[string]bool{}, places: r.places}
	quiet.visit(address, false, exact)
	if quiet.unreadable {
		r.add("send_external", "unknown", "", partial)
		return
	}
	for _, one := range quiet.effects {
		if one.Type == "send_external" || one.Type == "write" {
			r.add(one.Type, one.Target.Kind, one.Target.Value, partial)
		}
	}
}

var (
	webAddress = regexp.MustCompile(`(?i)https?://[^\s"'<>]+`)
	likeFile   = regexp.MustCompile(`\A[^\s/:]+\.[A-Za-z0-9]{1,8}\z`)
)

// likePath matches C:/x, /x, ~/x, $HOME/x and x/y, and not a sentence about a path.
var likePath = regexp.MustCompile(`\A(?:[A-Za-z]:|[/~.$%]|[^\s/]+/)[^\r\n]*\z`)

func (r *reader) fileTool(in fields, typ string) {
	for _, field := range []string{"file_path", "path", "notebook_path"} {
		if text := in.get(field); text != "" {
			r.path(typ, plain(text), exact, alone)
		}
	}
	if r.added == 0 {
		r.unreadable = true
	}
}

// search handles tools that list or search a folder. A content search prints
// what it reads, so it takes everything below. For rules that start with **,
// nearly every folder could hold a labelled place, so a search gets those labels
// only when its pattern names such a place. LabelsIn finds the rest in the output.
func (r *reader) search(tool string, in fields) {
	pattern, glob, places := in.get("pattern"), in.get("glob"), in.list("paths")
	if folder := in.get("path"); folder != "" {
		places = append(places, folder)
	}
	if pattern == "" && glob == "" && len(places) == 0 {
		r.unreadable = true
		return
	}
	if len(places) == 0 {
		places = []string{"."}
	}
	below := alone
	if strings.Contains(strings.ToLower(tool), "grep") || tool == "rg" {
		below = searched
	} else if pattern != "" { // in a content search it is text to look for, never a place
		if strings.HasPrefix(pattern, "~") || strings.HasPrefix(pattern, "/") || strings.HasPrefix(pattern, `\`) ||
			drive.MatchString(pattern) || slices.Contains(parts(pattern), "..") {
			glob := plain(pattern)
			glob.Glob = strings.ContainsAny(pattern, "*?[")
			r.path("read", glob, exact, alone)
		}
	}
	for _, folder := range places {
		r.searchIn(plain(folder), below, pattern, glob)
	}
}

func (r *reader) searchIn(folder shell.Word, below depth, patterns ...string) {
	forms, labels, ok := r.locate(folder, below)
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
	place := slices.Concat(literal(parts(strings.TrimSuffix(folder, "/"))), anything, signs(wanted), anything)
	if !overlap(place, rule.parts) {
		return false
	}
	says := func(part string) bool { return strings.Trim(part, "*?") != "" }
	for i, part := range signs(wanted) {
		if says(wanted[i]) && slices.ContainsFunc(rule.parts, func(place []rune) bool { return says(string(place)) && overlapPart(place, part) }) {
			return true
		}
	}
	return false
}

func plain(text string) shell.Word { return shell.Word{Text: text} }

var (
	drive = regexp.MustCompile(`^[A-Za-z]:`)
	// The rest of the path must be plain, so that only the home folder is left to fill in.
	bashHome       = regexp.MustCompile(`^(\$HOME|\$\{HOME\}|\$PWD|\$\{PWD\})([/\\][^$(){}` + "`" + `]*)?$`)
	powershellHome = regexp.MustCompile(`(?i)^(\$HOME|\$\{HOME\}|\$env:HOME|\$env:USERPROFILE|\$\{env:USERPROFILE\}|\$PWD(?:\.Path)?|\$\{PWD\})([/\\][^$(){}` + "`" + `]*)?$`)
	currentFolder  = regexp.MustCompile(`(?i)^\$(?:PWD(?:\.Path)?|\{PWD\})`)
	noFile         = regexp.MustCompile(`(?i)^(/dev/(null|stdin|stdout|stderr|tty|fd/[0-9]+))$`)
	windowsNoFile  = regexp.MustCompile(`(?i)^nul:?$`)
	network        = regexp.MustCompile(`(?i)^/dev/(tcp|udp)/([^/]*)/`)
)

// readable says whether the text of a word is all there.
func (r *reader) readable(w shell.Word) bool {
	if !w.Dynamic {
		return true
	}
	if _, ok := r.listed(w); ok {
		return true
	}
	if r.powershell {
		return powershellHome.MatchString(w.Text)
	}
	return bashHome.MatchString(w.Text)
}

// path adds the effects of touching a path.
func (r *reader) path(typ string, w shell.Word, certainty string, below depth) {
	if strings.Contains(w.Text, hidden) {
		r.add(typ, "unknown", "", partial)
		return
	}
	// The shell gives the output of <(...) as a file, and the commands in it are read on their own.
	if typ == "read" && isOutput(w) || noFile.MatchString(w.Text) || drive.MatchString(r.cwds[0]) && windowsNoFile.MatchString(w.Text) || r.powershell && strings.EqualFold(w.Text, "$null") {
		return
	}
	if place := network.FindStringSubmatch(w.Text); place != nil && r.readable(w) {
		r.send(place[2], exact)
		r.relays(w.Text[len(place[0]):])
		return
	}
	forms, labels, ok := r.locate(w, below)
	if ok {
		if w.From != nil && w.Dynamic {
			certainty = partial // it is one of the files that a command lists
		}
		r.gitChanged = r.gitChanged || typ == "write" && (below != alone || w.Glob || w.From != nil || slices.ContainsFunc(forms, gitSettings.MatchString))
		r.addPath(typ, forms, labels, certainty)
		if typ == "write" {
			r.overwritten(forms)
		}
		if typ == "write" && certainty == exact && below == alone && !w.Glob {
			r.wrote(w, said{}, false, nil)
		}
	}
}

// gitSettings matches the files that say where a git remote leads.
var gitSettings = regexp.MustCompile(`(?i)/(\.git|\.git/config(\.worktree)?|\.gitconfig|\.config/git/config)$`)

func isOutput(w shell.Word) bool {
	return w.Dynamic && !w.Quoted && strings.HasPrefix(w.Text, "<(") && strings.HasSuffix(w.Text, ")")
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
func (r *reader) locate(w shell.Word, below depth) (forms, labels []string, ok bool) {
	if list, found := r.listed(w); found {
		labels = []string{}
		for _, one := range list {
			more, others, ok := r.locate(one, below)
			if !ok {
				return nil, nil, false
			}
			forms, labels = append(forms, more...), append(labels, others...)
		}
		slices.Sort(labels)
		return forms, slices.Compact(labels), true
	}
	text, rest := w.Text, []string(nil)
	if place := currentFolder.FindString(text); place != "" && w.Dynamic && r.readable(w) {
		text, w.Dynamic = "."+text[len(place):], false
	}
	if folder, _, marked := strings.Cut(text, inside); marked {
		text, below = folder, max(below, searched)
	}
	if r.powershell {
		text = strings.ReplaceAll(text, `\`, "/")
	}
	if text == "" || !r.readable(w) {
		r.unreadable = true
		return nil, nil, false
	}
	if w.Glob {
		first := strings.IndexAny(text, "*?[")
		if first < 0 {
			r.unreadable = true
			return nil, nil, false
		}
		cut := strings.LastIndexAny(text[:first], `/\`) + 1
		// The first part stays, so that a glob is always more than its folder.
		rest = slices.DeleteFunc(parts(text[cut:]), func(part string) bool { return part == "" || part == "." })
		if text = text[:cut]; text == "" {
			text = "."
		}
	}
	if slices.Contains(rest, "..") {
		r.unreadable = true
		return nil, nil, false
	}
	for _, cwd := range r.cwds {
		path, err := r.clean(text, cwd)
		if err != nil {
			r.unreadable = true
			return nil, nil, false
		}
		for _, form := range path.Both() {
			if !slices.Contains(forms, form) {
				forms = append(forms, form)
			}
		}
	}
	labels = []string{}
	for _, form := range forms {
		if !r.spend(len(form) + len(w.Text)) {
			return nil, nil, false
		}
		// The root ends with a slash, which is not one more part.
		area := append(literal(parts(strings.TrimSuffix(form, "/"))), signs(rest)...)
		deep := slices.Concat(area, anything)
		for _, rule := range r.rules {
			if slices.Contains(labels, rule.Label) {
				continue
			}
			if rule.fits(form) || !rule.exact && (rest != nil && overlap(area, rule.parts) ||
				(below == whole || below == searched && rule.fixed) && overlap(deep, rule.parts)) {
				labels = append(labels, rule.Label)
			}
		}
	}
	return forms, labels, true
}

// spend limits the time for comparing paths with the label rules.
func (r *reader) spend(length int) bool {
	r.work += length * r.length
	r.unreadable = r.unreadable || r.work > maxWork
	return r.work <= maxWork
}

func parts(path string) []string {
	return strings.Split(strings.ReplaceAll(path, `\`, "/"), "/")
}

var (
	set      = regexp.MustCompile(`\[.*\]`)
	choice   = regexp.MustCompile(`\{[^{}]*\}`)
	anything = [][]rune{[]rune("**")}
)

// literal prepares parts in which [ is a plain character. Upper and lower case
// are dropped, which can only add labels.
func literal(list []string) [][]rune {
	var found [][]rune
	for _, part := range list {
		found = append(found, []rune(fold(part)))
	}
	return found
}

// signs prepares the parts of a glob. Shells read [..] in different ways, so it
// stands for any text here.
func signs(list []string) [][]rune {
	var found [][]rune
	for _, part := range list {
		found = append(found, []rune(fold(set.ReplaceAllString(part, "*"))))
	}
	return found
}

// fold drops the difference between upper and lower case, and between slashes.
func fold(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\\':
			return '/'
		case r >= utf8.RuneSelf:
			return unicode.ToLower(unicode.ToUpper(r))
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		}
		return r
	}, text)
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
	`|/\.git/hooks(/.*)?|/\.git/config(\.worktree)?|/\.gitconfig|/\.config/git/config|/\.husky/.*|/\.ssh/authorized_keys2?|/programs/startup(/.*)?|/launch(agents|daemons)(/.*)?|/systemd/(system|user)(/.*)?|/autostart/.*|/spool/cron(/.*)?` +
	// The whole folder of a PowerShell profile. A new one brings a new profile.
	`|/(documents|\.config)/(windows)?powershell|/windowspowershell/v1\.0|/powershell/[0-9][^/]*` +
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
		r.path("read", plain(path), certainty, alone)
		return
	}
	if sends {
		r.send(u.Hostname(), certainty)
		r.fetch(u.Hostname(), certainty, true) // the answer comes back to the agent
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
