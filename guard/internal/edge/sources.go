package edge

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/analyse"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/paths"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/store"
)

// Rules for places that are not files are in path_labels too, with these words
// in front.
const (
	tablePrefix = "table:"
	sitePrefix  = "site:"
)

const (
	maxTableWork = 5_000_000 // names compared with rules
	maxNamed     = 500       // texts in the input of a tool that are read as paths
	maxEntries   = 1000      // of a folder that is copied
	maxBelow     = 100       // marks inside a folder that are looked at one by one
)

// places are the label rules of the company, sorted by what they are about.
type places struct {
	tables, sites []contracts.PathLabel
	records       []string // names of tools that show one record
}

// splitRules takes the rules for tables and sites out of the settings, because
// the analyser knows only paths.
func splitRules(settings contracts.Settings) (contracts.Settings, places) {
	var found places
	files := []contracts.PathLabel{}
	for _, rule := range settings.PathLabels {
		pattern := strings.ToLower(rule.Pattern)
		if name, ok := strings.CutPrefix(pattern, tablePrefix); ok {
			found.tables = append(found.tables, contracts.PathLabel{Pattern: name, Label: rule.Label})
		} else if name, ok := strings.CutPrefix(pattern, sitePrefix); ok {
			found.sites = append(found.sites, contracts.PathLabel{Pattern: name, Label: rule.Label})
		} else if name, ok := strings.CutPrefix(pattern, recordPrefix); ok {
			if rule.Label == "personal_data" {
				found.records = append(found.records, name)
			}
		} else {
			files = append(files, rule)
		}
	}
	settings.PathLabels = files
	return settings, found
}

// withSources adds the labels that the analyser cannot know: those of marked
// files, of internal sites, of database tables, and of paths in the input of a
// tool that Pharos knows only by its settings.
func (e *Edge) withSources(now *rules, agent contracts.Agent, tool contracts.Tool, effects []contracts.Effect) []contracts.Effect {
	effects = e.withoutGuesses(now, tool, e.withMarks(now, agent.Connector, tool, effects))
	for i, effect := range effects {
		if effect.Target.Kind != "domain" || effect.Type != "read" && effect.Type != "fetch_external" {
			continue
		}
		for _, rule := range now.places.sites {
			if paths.Trusted([]string{rule.Pattern}, effect.Target.Value) {
				effects[i].Target.Labels = union(effects[i].Target.Labels, []string{rule.Label})
			}
		}
	}
	if tool.Kind == "shell" && slices.ContainsFunc(effects, hidesOrigin) {
		effects = append(effects, e.markedIn(now, tool)...)
	}
	effects = append(effects, now.places.tablesIn(tool, effects)...)
	if tool.Kind == "mcp_tool" || tool.Kind == "function" {
		shared := sharedWith(now, tool, effects)
		effects = append(effects, shared...)
		if slices.ContainsFunc(effects, func(effect contracts.Effect) bool {
			return effect.Type == "read" || effect.Type == "send_external" || hidesOrigin(effect)
		}) || moves(effects) {
			// A tool that gets the path of a private file reads this file.
			for _, one := range e.named(now, agent, tool, len(shared) > 0) {
				if len(withoutOwn(one.Target.Labels)) > 0 {
					effects = append(effects, one.Effect)
				}
			}
		}
		// What a question carries out leaves before the answer comes, so the answer is
		// not the reason for it.
		if slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return effect.Type == "send_external" }) {
			for i, effect := range effects {
				if effect.Type == "fetch_external" {
					effects[i].Target.Labels = without(effect.Target.Labels, []string{"untrusted_content"})
				}
			}
		}
	}
	// That is only true for what is sent. A delete in the same action can come from
	// the answer.
	if slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return slices.Contains(risky, effect.Type) }) {
		for i, effect := range effects {
			if effect.Type == "fetch_external" {
				effects[i].Target.Labels = union(effect.Target.Labels, []string{"untrusted_content"})
			}
		}
	}
	return effects
}

// risky are the effects that need a yes after outside content.
var risky = []string{"delete", "change_permissions", "install_package", "spend", "change_persistence"}

// moves says whether a tool writes and deletes. It can move a file, and that
// carries the content along like reading it.
func moves(effects []contracts.Effect) bool {
	has := func(kind string) bool {
		return slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return effect.Type == kind })
	}
	return has("write") && has("delete")
}

// markedIn returns a read for every marked file that a command names. The
// analyser does not say what a program gets that it does not know, such as gpg.
func (e *Edge) markedIn(now *rules, tool contracts.Tool) []contracts.Effect {
	if !e.store.HasMarks() {
		return nil
	}
	var found []contracts.Effect
	words := strings.FieldsFunc(readable(tool.Input), func(r rune) bool { return strings.ContainsRune(" \t\r\n\"'`=;|&<>(),", r) })
	for _, word := range words[:min(len(words), maxInputs)] {
		if len(word) > maxInputPath || strings.HasPrefix(word, "-") {
			continue
		}
		for _, one := range e.place(now, "file_read", word, tool.Cwd) {
			if one.Target.Kind == "path" && len(e.store.LabelsAt(one.Target.Value, e.clock())) > 0 {
				one.Certainty = "partial"
				found = append(found, one)
			}
		}
	}
	if len(words) > maxInputs {
		found = append(found, e.anything(now, "a command with too many words", len(words)))
	}
	return found
}

// sharedWith returns the people outside the company who get access. Whoever may
// open a file can take it away, so this is the same as sending it.
func sharedWith(now *rules, tool contracts.Tool, effects []contracts.Effect) []contracts.Effect {
	if !slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return effect.Type == "change_permissions" }) {
		return nil
	}
	var found []contracts.Effect
	_ = eachString(tool.Input, func(text string) { // it was checked as strict JSON before
		if text = strings.TrimSpace(text); len(text) > maxInputPath || !isMail.MatchString(text) || len(found) == maxNamed {
			return
		}
		name, host, _ := strings.Cut(text, "@")
		domain, err := paths.Domain(host)
		if err == nil {
			text = name + "@" + domain // the one spelling that policies compare with
		}
		if err != nil || !paths.Trusted(now.files.TrustedDomains, domain) {
			found = append(found, contracts.Effect{
				Type: "send_external", Target: contracts.Target{Kind: "email", Value: text, Labels: []string{}}, Certainty: "partial",
			})
		}
	})
	return found
}

const (
	maxLooked   = 2000
	timeToLook  = 50 * time.Millisecond
	maxPathLine = 1000
)

// withoutGuesses looks into a folder that a command takes along as a whole, such
// as tar czf x.tgz src. A rule like **/hr/** could fit something in every folder,
// so the analyser gives each one its label. The disk says if there is such a
// place. When that is not sure, the label stays.
func (e *Edge) withoutGuesses(now *rules, tool contracts.Tool, effects []contracts.Effect) []contracts.Effect {
	if tool.Kind != "shell" || slices.ContainsFunc(effects, hidesOrigin) {
		return effects
	}
	end := time.Now().Add(timeToLook)
	for i, effect := range effects {
		folder := effect.Target.Value
		if effect.Type != "read" || effect.Target.Kind != "path" || len(withoutOwn(effect.Target.Labels)) == 0 || !isFolder(folder) {
			continue
		}
		// The command could put something there first.
		if slices.ContainsFunc(effects, func(other contracts.Effect) bool {
			place := other.Target.Value
			return other.Type != "read" && other.Target.Kind == "path" && (paths.Inside(folder, place) || paths.Inside(place, folder))
		}) {
			continue
		}
		names, ok := namesBelow(folder, end)
		if !ok {
			continue
		}
		sure := now.analyser.LabelsIn(names, folder)
		for _, one := range e.place(now, "file_read", folder, nil) {
			sure = union(sure, one.Target.Labels)
		}
		for _, one := range e.store.MarksBelow(folder, e.clock()) {
			sure = union(sure, one.Labels)
		}
		effects[i].Target.Labels = slices.DeleteFunc(slices.Clone(effect.Target.Labels), func(label string) bool {
			return slices.Contains(everything, label) && !slices.Contains(sure, label)
		})
	}
	return effects
}

// namesBelow lists everything in a folder, one path in each line. It is false
// when the folder is too large, holds a link, or cannot be read completely.
func namesBelow(folder string, end time.Time) (string, bool) {
	var names strings.Builder
	count := 0
	err := filepath.WalkDir(folder, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if count++; count > maxLooked || !time.Now().Before(end) {
			return errTooMuch
		}
		// A link or a junction leads somewhere else.
		if count > 1 && !entry.IsDir() && !entry.Type().IsRegular() {
			return errTooMuch
		}
		rest, err := filepath.Rel(folder, name)
		if err != nil {
			return err
		}
		if len(folder)+len(rest) > maxPathLine || strings.ContainsAny(rest, "\r\n\x1b") {
			return errTooMuch
		}
		names.WriteString(filepath.ToSlash(rest) + "\n")
		return nil
	})
	return names.String(), err == nil
}

var errTooMuch = errors.New("this folder cannot be looked at completely")

// withMarks adds the labels that stick to files.
func (e *Edge) withMarks(now *rules, agent string, tool contracts.Tool, effects []contracts.Effect) []contracts.Effect {
	at := e.clock()
	effects = slices.Clone(effects)
	var below []store.Mark
	if tool.Kind == "shell" || tool.Kind == "file_search" {
		for _, effect := range effects {
			if effect.Target.Kind == "path" && effect.Type == "read" {
				below = append(below, e.store.MarksBelow(effect.Target.Value, at)...)
			}
		}
	}
	// Listing a folder does not read the files in it, and searching it does. Only
	// the analyser can tell, so it looks again and knows these files.
	if len(below) > 0 && len(below) <= maxBelow {
		again := effectsOf(e.markAnalyser(now, below), agent, tool)
		if !slices.ContainsFunc(again, func(effect contracts.Effect) bool { return effect.Certainty == "unknown" }) {
			effects, below = again, nil
		}
	}
	for i, effect := range effects {
		if effect.Target.Kind != "path" {
			continue
		}
		labels := union(effect.Target.Labels, e.store.LabelsAt(effect.Target.Value, at))
		if effect.Type == "read" {
			for _, one := range below { // too many to look at, so expect that all were read
				if paths.Inside(effect.Target.Value, one.Path) {
					labels = union(labels, one.Labels)
				}
			}
		}
		effects[i].Target.Labels = labels
	}
	return effects
}

// markAnalyser returns an analyser that has these marks as further rules.
func (e *Edge) markAnalyser(now *rules, marks []store.Mark) *analyse.Analyser {
	settings := now.files
	settings.PathLabels = slices.Clone(settings.PathLabels)
	for _, one := range marks {
		for _, label := range one.Labels {
			settings.PathLabels = append(settings.PathLabels, contracts.PathLabel{Pattern: one.Path, Label: label})
		}
	}
	return analyse.New(settings, e.own.Own)
}

// marksIn returns the labels of marked files that the output of a search names.
func (e *Edge) marksIn(now *rules, shown, folder string) []string {
	if folder == "" {
		return nil
	}
	place, err := paths.Clean(folder, "")
	if err != nil {
		return nil // the search could not start there either
	}
	var labels []string
	for _, form := range place.Both() {
		marks := e.store.MarksBelow(form, e.clock())
		if len(marks) > maxBelow {
			for _, one := range marks {
				labels = union(labels, one.Labels)
			}
		} else if len(marks) > 0 {
			labels = union(labels, e.markAnalyser(now, marks).LabelsIn(shown, form))
		}
	}
	return labels
}

// name is something in the input of a tool that can be the path of a file.
type name struct {
	contracts.Effect        // reading it
	mark             string // the place under which it is marked
	file             bool   // it looks like a file and not like a word or a sentence
}

// named returns a read for every path in the input of a tool. With words, a
// single word counts as the name of a folder as well.
func (e *Edge) named(now *rules, agent contracts.Agent, tool contracts.Tool, words bool) []name {
	var found []name
	count := 0
	// The input was checked as strict JSON before, so this cannot fail half way.
	_ = eachString(tool.Input, func(text string) {
		text = strings.TrimPrefix(text, "file://")
		if text == "" || len(text) > maxInputPath || strings.ContainsAny(text, "\r\n") {
			return
		}
		if count++; count > maxNamed {
			return
		}
		ending := path.Ext(text)
		file := strings.ContainsAny(text, `/\`) || len(ending) > 1 && !strings.ContainsAny(ending, " \t")
		if rest := relative(text); tool.Cwd == nil && rest != "" {
			one := e.unplaced(now, agent, tool, rest, words)
			one.file = file
			found = append(found, one)
			return
		}
		for _, one := range e.place(now, "file_read", text, tool.Cwd) {
			if one.Target.Kind == "path" {
				found = append(found, name{one, one.Target.Value, file})
			}
		}
	})
	if count > maxNamed {
		found = append(found, name{Effect: e.anything(now, "an input with too many texts", count)})
	}
	return found
}

// anything is for an input that is too long to look at every name. It counts as
// reading every place that has a label.
func (e *Edge) anything(now *rules, what string, count int) contracts.Effect {
	e.log.Warn("not every name was looked at", "in", what, "count", count)
	labels := e.store.AllLabels(e.clock())
	for _, rule := range now.files.PathLabels {
		labels = union(labels, []string{rule.Label})
	}
	return contracts.Effect{Type: "read", Target: contracts.Target{Kind: "record", Value: what, Labels: labels}, Certainty: "partial"}
}

var (
	startsAnywhere = regexp.MustCompile(`\A(?:[A-Za-z]:|[/~$%])`)
	isMail         = regexp.MustCompile(`\A[^@/\s]+@[^@/\s]+\z`)
)

// relative returns a path without a known start in one spelling, in lower case.
// It is empty for a text that starts somewhere or cannot be a file.
func relative(text string) string {
	text = strings.ToLower(strings.ReplaceAll(text, `\`, "/"))
	if startsAnywhere.MatchString(text) || strings.Contains(text, "://") || isMail.MatchString(text) || strings.ContainsAny(text, "\x00") {
		return ""
	}
	var kept []string
	for part := range strings.SplitSeq(path.Clean(text), "/") {
		part, _, _ = strings.Cut(part, ":") // file.txt::$DATA is the same file
		// Windows ignores dots and spaces at the end of a name. This also drops
		// "..", because nobody knows where that leads.
		if part = strings.TrimRight(part, ". "); part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "/")
}

// unplaced is for a tool that gets hr/pay.csv and knows itself in which folder
// that is. The name can still fit a rule, and a mark counts for all tools of the
// same program or server.
func (e *Edge) unplaced(now *rules, agent contracts.Agent, tool contracts.Tool, rest string, words bool) name {
	owner := "function/" + agent.Product
	if tool.MCPServer != nil {
		owner = "mcp/" + *tool.MCPServer
	}
	found := name{mark: "?" + strings.ToLower(owner) + "/" + rest}
	labels := e.store.LabelsAt(found.mark, e.clock())
	if words || strings.Contains(rest, "/") || path.Ext(rest) != "" { // a single word is seldom a file
		for _, rule := range now.files.PathLabels {
			if !slices.Contains(labels, rule.Label) && couldEnd(rule.Pattern, rest) {
				labels = union(labels, []string{rule.Label})
			}
		}
	}
	found.Effect = contracts.Effect{
		Type: "read", Target: contracts.Target{Kind: "record", Value: rest, Labels: labels}, Certainty: "partial",
	}
	return found
}

// couldEnd says whether a path that ends like this can fit a rule. A part of the
// rule with a fixed name has to be in it. Otherwise every path could.
func couldEnd(pattern, rest string) bool {
	all := strings.Split(strings.ToLower(strings.ReplaceAll(pattern, `\`, "/")), "/")
	for from, part := range all {
		if (from == 0 && part == "**" || !strings.ContainsAny(part, "*?") && part != "") && paths.Match("/"+strings.Join(all[from:], "/"), "/"+rest) {
			return true
		}
	}
	return false
}

// place returns the effects of a file tool on one path, with all labels.
func (e *Edge) place(now *rules, kind, text string, cwd *string) []contracts.Effect {
	input, err := json.Marshal(map[string]string{"file_path": text})
	if err != nil {
		return nil
	}
	tool := contracts.Tool{Kind: kind, Name: "place", Input: input, Cwd: cwd}
	return e.withMarks(now, "", tool, now.analyser.Effects(tool))
}

var (
	speaksSQL = regexp.MustCompile(`(?i)\b(?:select|insert|update|delete|merge|truncate|copy|join|psql|pg_dump|mysql|mysqldump|mariadb|sqlite3?|sqlcmd|bcp|duckdb|bigquery|bq)\b`)
	comment   = regexp.MustCompile(`(?s)/\*.*?\*/`)
	quotes    = strings.NewReplacer(`"`, "", "`", "", "[", "", "]", "", `\`, "")
	dots      = regexp.MustCompile(`\s*\.\s*`)
	tableName = regexp.MustCompile(`[\p{L}\p{N}_$]+(?:\.[\p{L}\p{N}_$]+)*`)
)

// tablesIn finds the names of labelled tables in an input that speaks SQL. It
// does not read the SQL, so a name in a text counts as well.
func (p places) tablesIn(tool contracts.Tool, effects []contracts.Effect) []contracts.Effect {
	if len(p.tables) == 0 {
		return nil
	}
	var names []string
	for _, effect := range effects { // what the server found in the code
		if effect.Target.Kind == "record" {
			names = append(names, strings.ToLower(effect.Target.Value))
		}
	}
	if text := plain(tool.Input); tool.Kind != "file_write" && speaksSQL.MatchString(text) {
		text = dots.ReplaceAllString(quotes.Replace(comment.ReplaceAllString(strings.ToLower(text), "")), ".")
		names = append(names, tableName.FindAllString(text, -1)...)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	var found []contracts.Effect
	tooMuch := len(names)*len(p.tables) > maxTableWork
	for _, rule := range p.tables {
		for _, name := range names {
			if tooMuch || isTable(rule.Pattern, name) {
				found = append(found, contracts.Effect{
					Type: "read", Target: contracts.Target{Kind: "record", Value: rule.Pattern, Labels: []string{rule.Label}}, Certainty: "partial",
				})
				break
			}
		}
	}
	return found
}

// isTable says whether a name can mean the table of a rule. hr.pay is the table
// pay in hr. A name without a dot can mean it too, because a database has a
// default place. A longer name can hold a database before it or a column after it.
func isTable(rule, name string) bool {
	want, have := strings.Split(rule, "."), strings.Split(name, ".")
	last := want[len(want)-1]
	if len(have) == 1 && last != "*" {
		want = want[len(want)-1:]
	}
	for from := 0; from+len(want) <= len(have); from++ {
		fits := true
		for i, part := range want {
			ok, err := path.Match(part, have[from+i])
			fits = fits && ok && err == nil
		}
		if fits {
			return true
		}
	}
	return false
}

// marksFor returns the files that hold what the agent has read, after this
// action. known are the labels of the session.
//
// What the action itself copies keeps every label. A file that a session writes
// later gets only the labels for private data. Most sessions read something from
// outside, and every file of a project would soon count as outside content.
func (e *Edge) marksFor(now *rules, agent contracts.Agent, tool contracts.Tool, effects []contracts.Effect, known []string, ran bool) []store.Mark {
	copied := readLabels(effects)
	written := union(copied, without(known, []string{"untrusted_content"}))
	if len(written) == 0 {
		return nil
	}
	var marks []store.Mark
	add := func(place string, labels, has []string) {
		// A rule gives its label by itself.
		byRule := without(has, e.store.LabelsAt(place, e.clock()))
		if labels = without(labels, byRule); len(labels) > 0 {
			marks = append(marks, store.Mark{Path: place, Labels: labels})
		}
	}
	room := maxEntries // for names that are only on the disk. Those in the action have limits already
	into := func(folder string, has []string, whole bool) {
		inside, all := landing(folder, effects)
		if len(inside) > room {
			e.log.Warn("too many files were copied, so the whole folder is marked", "count", len(inside))
			inside, all = nil, false
		}
		room -= len(inside)
		for _, one := range inside {
			add(one, copied, has)
		}
		if !all || whole && len(inside) == 0 {
			add(folder, copied, has)
		}
	}
	for _, effect := range effects {
		if effect.Type != "write" || effect.Target.Kind != "path" {
			continue
		}
		place, has := effect.Target.Value, effect.Target.Labels
		switch {
		case isFolder(place):
			if len(copied) == 0 {
				continue // a new folder, or a tool that keeps its own files there
			}
			into(place, has, true)
		case tool.Kind == "file_write" || ran || path.Ext(place) != "":
			add(place, written, has)
		default:
			// It can be a new folder. After the action the disk says what it is.
			add(place, copied, has)
		}
	}
	if (tool.Kind == "mcp_tool" || tool.Kind == "function") &&
		slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return effect.Type == "write" }) {
		for _, one := range e.named(now, agent, tool, false) {
			switch {
			case isFolder(one.mark):
				into(one.mark, one.Target.Labels, false)
			case one.file:
				add(one.mark, written, one.Target.Labels)
			}
		}
	}
	return marks
}

// landing returns the names that copied files get in a folder. It is false when
// they cannot all be known. Then the whole folder gets the labels.
func landing(folder string, effects []contracts.Effect) ([]string, bool) {
	var found []string
	add := func(name string) {
		place := strings.TrimSuffix(folder, "/") + "/" + name
		if !slices.Contains(found, place) {
			found = append(found, place)
		}
	}
	for _, effect := range effects {
		source := effect.Target.Value
		if effect.Type != "read" || effect.Target.Kind != "path" || len(withoutOwn(effect.Target.Labels)) == 0 || source == folder {
			continue
		}
		add(path.Base(source))
		if !isFolder(source) {
			continue
		}
		// It is a copy of the folder, or of the files in it.
		file, err := os.Open(source)
		if err != nil {
			return nil, false
		}
		names, err := file.Readdirnames(maxEntries)
		if errors.Is(err, io.EOF) { // the folder is empty
			err = nil
		}
		if closed := file.Close(); closed != nil || err != nil || len(names) == maxEntries {
			return nil, false
		}
		for _, name := range names {
			if spelled, err := paths.Clean(name, folder); err == nil {
				add(path.Base(spelled.Both()[0]))
			}
		}
	}
	return found, true
}

// isFolder never looks at another machine.
func isFolder(place string) bool {
	if strings.HasPrefix(place, "//") {
		return false
	}
	info, err := os.Stat(place)
	return err == nil && info.IsDir()
}

// startTime is how long an agent that another one started may take to report.
const (
	startTime    = time.Hour        // while the command runs
	startTimeEnd = 10 * time.Second // after it, for a program in the background
	maxStarting  = 100
)

// starting is an agent that starts another one with a command. It is kept in a file,
// so that a new start of the edge does not free the other one from its parent.
type starting struct {
	Session   string    `json:"session_id"`
	Action    string    `json:"action_id"`
	Connector string    `json:"connector"`
	Until     time.Time `json:"until"`
}

const startingNote = "starting"

// readStarting returns what was kept. A file that cannot be read is an error.
func readStarting(folder string) (found []starting, err error) {
	data, err := local.ReadNote(folder, startingNote)
	if err != nil || data == nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &found); err != nil {
		return nil, errors.New(startingNote + ".json: damaged")
	}
	return found, nil
}

func (e *Edge) keepStarting() {
	data, err := json.Marshal(e.starting)
	if err == nil {
		err = local.SaveNote(e.files.Folder, startingNote, data)
	}
	if err != nil {
		e.log.Error("a started agent cannot be kept, so a new start of Pharos forgets it", "error", err)
	}
}

// agentPrograms are the agents with a session of their own that Pharos sees.
var agentPrograms = map[string]string{
	"claude": "claude_code", "@anthropic-ai/claude-code": "claude_code",
	"codex": "codex", "@openai/codex": "codex",
	"copilot": "github_copilot", "@github/copilot": "github_copilot",
	"grok": "grok_build", "@xai-official/grok": "grok_build",
}

// startsAgents remembers a command that starts another agent.
func (e *Edge) startsAgents(action contracts.Action, effects []contracts.Effect) {
	if action.Tool.Kind != "shell" {
		return
	}
	text := strings.ToLower(readable(action.Tool.Input))
	e.starting = slices.DeleteFunc(e.starting, func(one starting) bool { return !one.Until.After(e.clock()) })
	changed := false
	for name, connector := range agentPrograms {
		runs := strings.HasPrefix(name, "@") && strings.Contains(text, name) || slices.ContainsFunc(effects, func(effect contracts.Effect) bool {
			return effect.Type == "execute" && effect.Target.Value == name
		})
		one := starting{action.Session.ID, action.ActionID, connector, e.clock().Add(startTime)}
		if !runs {
			continue
		}
		if len(e.starting) >= maxStarting {
			e.log.Warn("too many agents start at once, so the oldest start is forgotten", "count", len(e.starting))
			e.starting = e.starting[1:]
		}
		e.starting, changed = append(e.starting, one), true
	}
	if changed {
		e.keepStarting()
	}
}

// adopt makes a new session the sub-agent of the session that started it. A
// message of the vendor does not say so, because for the vendor both are
// sessions of their own.
func (e *Edge) adopt(ctx context.Context, action *contracts.Action) {
	e.turn.Lock()
	defer e.turn.Unlock()
	if len(e.starting) == 0 || action.Session.ParentSessionID != nil {
		return
	}
	if known, err := e.store.Known(ctx, action.Session.ID); known && err == nil {
		return
	}
	for _, one := range e.starting {
		if one.Session == action.Session.ID || one.Connector != action.Agent.Connector || !one.Until.After(e.clock()) {
			continue
		}
		if action.Session.ParentSessionID != nil {
			// Two agents start one at the same moment. It gets the labels of both.
			if _, err := e.store.Labels(ctx, action.Session); err != nil {
				e.log.Error("the session labels cannot be stored", "action_id", action.ActionID, "error", err)
			}
		}
		parent := one.Session
		action.Session.ParentSessionID = &parent
	}
}

// startEnded shortens the wait for an agent when the command that starts it has ended.
func (e *Edge) startEnded(action contracts.Action) {
	for i, one := range e.starting {
		if one.Action == action.ActionID {
			e.starting[i].Until = e.clock().Add(startTimeEnd)
			e.keepStarting()
		}
	}
}
