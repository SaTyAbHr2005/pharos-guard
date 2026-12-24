package edge

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/analyse"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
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
	maxNamed     = 100       // texts in the input of a tool that are read as paths
	maxEntries   = 1000      // of a folder that is copied
	maxBelow     = 100       // marks inside a folder that are looked at one by one
)

// places are the label rules of the company, sorted by what they are about.
type places struct {
	tables, sites []contracts.PathLabel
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
func (e *Edge) withSources(now *rules, agent string, tool contracts.Tool, effects []contracts.Effect) []contracts.Effect {
	effects = e.withMarks(now, agent, tool, effects)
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
	effects = append(effects, now.places.tablesIn(tool, effects)...)
	if tool.Kind == "mcp_tool" || tool.Kind == "function" {
		if slices.ContainsFunc(effects, func(effect contracts.Effect) bool {
			return effect.Type == "read" || effect.Type == "send_external" || hidesOrigin(effect)
		}) {
			// A tool that gets the path of a private file reads this file.
			for _, place := range e.named(now, tool) {
				if len(withoutOwn(place.Target.Labels)) > 0 {
					effects = append(effects, place)
				}
			}
		}
	}
	return effects
}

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

// named returns a read for every path in the input of a tool.
func (e *Edge) named(now *rules, tool contracts.Tool) []contracts.Effect {
	var found []contracts.Effect
	count := 0
	// The input was checked as strict JSON before, so this cannot fail half way.
	_ = eachString(tool.Input, func(text string) {
		text = strings.TrimPrefix(text, "file://")
		if text == "" || len(text) > maxInputPath || strings.ContainsAny(text, "\r\n") || count == maxNamed {
			return
		}
		count++
		found = append(found, e.place(now, "file_read", text, tool.Cwd)...)
	})
	return found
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
func (e *Edge) marksFor(now *rules, tool contracts.Tool, effects []contracts.Effect, known []string, ran bool) []store.Mark {
	copied := readLabels(effects)
	written := union(copied, without(known, []string{"untrusted_content"}))
	if len(written) == 0 {
		return nil
	}
	var marks []store.Mark
	add := func(place string, labels, has []string) {
		// A rule gives its label by itself.
		byRule := without(has, e.store.LabelsAt(place, e.clock()))
		if labels = without(labels, byRule); len(labels) > 0 && len(marks) < maxEntries {
			marks = append(marks, store.Mark{Path: place, Labels: labels})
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
			inside := landing(place, effects)
			for _, one := range inside {
				add(one, copied, has)
			}
			if len(inside) == 0 {
				add(place, copied, has)
			}
		case tool.Kind == "file_write" || ran || path.Ext(place) != "":
			add(place, written, has)
		default:
			// It can be a new folder. After the action the disk says what it is.
			add(place, copied, has)
		}
	}
	if (tool.Kind == "mcp_tool" || tool.Kind == "function") &&
		slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return effect.Type == "write" }) {
		for _, one := range e.named(now, tool) {
			place := one.Target.Value
			if one.Target.Kind == "path" && path.Ext(place) != "" && !isFolder(place) {
				add(place, written, one.Target.Labels)
			}
		}
	}
	return marks
}

// landing returns the names that copied files get in a folder.
func landing(folder string, effects []contracts.Effect) []string {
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
			return nil
		}
		names, err := file.Readdirnames(maxEntries)
		if errors.Is(err, io.EOF) { // the folder is empty
			err = nil
		}
		if closed := file.Close(); closed != nil || err != nil || len(names) == maxEntries {
			return nil // then the whole folder gets the labels
		}
		for _, name := range names {
			if spelled, err := paths.Clean(name, folder); err == nil {
				add(path.Base(spelled.Both()[0]))
			}
		}
	}
	return found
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

// starting is an agent that starts another one with a command.
type starting struct {
	session, action, connector string
	until                      time.Time
}

// agentPrograms are the agents with a session of their own that Pharos sees.
var agentPrograms = map[string]string{
	"claude": "claude_code", "@anthropic-ai/claude-code": "claude_code",
	"codex": "codex", "@openai/codex": "codex",
}

// startsAgents remembers a command that starts another agent.
func (e *Edge) startsAgents(action contracts.Action, effects []contracts.Effect) {
	if action.Tool.Kind != "shell" {
		return
	}
	text := strings.ToLower(readable(action.Tool.Input))
	e.starting = slices.DeleteFunc(e.starting, func(one starting) bool { return !one.until.After(e.clock()) })
	for name, connector := range agentPrograms {
		runs := strings.HasPrefix(name, "@") && strings.Contains(text, name) || slices.ContainsFunc(effects, func(effect contracts.Effect) bool {
			return effect.Type == "execute" && effect.Target.Value == name
		})
		one := starting{action.Session.ID, action.ActionID, connector, e.clock().Add(startTime)}
		if runs && len(e.starting) < maxStarting {
			e.starting = append(e.starting, one)
		}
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
		if one.session == action.Session.ID || one.connector != action.Agent.Connector || !one.until.After(e.clock()) {
			continue
		}
		if action.Session.ParentSessionID != nil {
			// Two agents start one at the same moment. It gets the labels of both.
			if _, err := e.store.Labels(ctx, action.Session); err != nil {
				e.log.Error("the session labels cannot be stored", "action_id", action.ActionID, "error", err)
			}
		}
		parent := one.session
		action.Session.ParentSessionID = &parent
	}
}

// startEnded shortens the wait for an agent when the command that starts it has ended.
func (e *Edge) startEnded(action contracts.Action) {
	for i, one := range e.starting {
		if one.action == action.ActionID {
			e.starting[i].until = e.clock().Add(startTimeEnd)
		}
	}
}
