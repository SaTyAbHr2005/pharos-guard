package cloud

import (
	"encoding/json/v2"
	"path"
	"regexp"
	"slices"
	"strings"
	"unsafe"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/paths"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/shell"
)

// This file does what guard/internal/edge does with places that have a label, without
// the parts that need a disk: marks on files, folders and links.

const (
	maxTableWork = 5_000_000 // names compared with rules
	maxNamed     = 500       // texts in the input of a tool that are read as paths
	maxPathText  = 4096
	maxEffects   = 1000 // of one event
	maxSeen      = 200  // effects of the server that are used
)

// somewhere stands for the folder of a session, which the vendor does not name. It is
// taken away again, so that no event shows a folder that nobody has.
const somewhere = "/pharos-unknown/folder/of/session"

// places are the label rules of the company that are not about files.
type places struct {
	tables, sites []contracts.PathLabel
}

func splitRules(settings contracts.Settings) (contracts.Settings, places) {
	var found places
	files := []contracts.PathLabel{}
	for _, rule := range settings.PathLabels {
		pattern := strings.ToLower(rule.Pattern)
		if name, ok := strings.CutPrefix(pattern, "table:"); ok {
			found.tables = append(found.tables, contracts.PathLabel{Pattern: name, Label: rule.Label})
		} else if name, ok := strings.CutPrefix(pattern, "site:"); ok {
			found.sites = append(found.sites, contracts.PathLabel{Pattern: name, Label: rule.Label})
		} else if !strings.HasPrefix(pattern, "record:") { // it only allows an exception of the edge
			files = append(files, rule)
		}
	}
	settings.PathLabels = files
	return settings, found
}

// placed gives a tool a folder, because without one no relative path can be read.
func placed(tool contracts.Tool) contracts.Tool {
	if tool.Cwd == nil && (tool.Kind == "shell" || strings.HasPrefix(tool.Kind, "file_")) {
		cwd := somewhere
		tool.Cwd = &cwd
	}
	return tool
}

// effectsOf returns what a tool call would do.
func (a *asking) effectsOf(tool contracts.Tool) []contracts.Effect {
	return a.now.unplace(a.now.analyser.Effects(placed(tool)))
}

// toolKey is one input in the body of a request, with the names of its tool. The input
// itself is not compared, because it can be large.
type toolKey struct {
	start              *byte
	length             int
	kind, name, server string
}

// ranEffects is for a tool that has run. Many answers can belong to one large input, and
// it is looked at once.
func (a *asking) ranEffects(tool contracts.Tool) []contracts.Effect {
	name := toolKey{unsafe.SliceData(tool.Input), len(tool.Input), tool.Kind, tool.Name, ""}
	if tool.MCPServer != nil {
		name.server = *tool.MCPServer
	}
	found, known := a.tools[name]
	if !known {
		found = a.now.withSources(tool, a.effectsOf(tool))
		a.tools[name] = found
	}
	return found
}

// unplace takes the invented folder away. A path below it is written as the agent
// wrote it, and it also gets the label of a rule that it could fit.
func (r *rules) unplace(effects []contracts.Effect) []contracts.Effect {
	for i, effect := range effects {
		if effect.Target.Kind != "path" {
			continue
		}
		up := ""
		for folder := somewhere; folder != "/"; folder = path.Dir(folder) {
			rest, ok := strings.CutPrefix(effect.Target.Value+"/", folder+"/")
			if !ok {
				up += "../"
				continue
			}
			rest = strings.TrimSuffix(rest, "/")
			effects[i].Target.Value = strings.TrimSuffix(up+rest, "/")
			if effects[i].Target.Value == "" {
				effects[i].Target.Value = "."
			}
			effects[i].Target.Labels = union(effect.Target.Labels, r.couldBe(rest))
			break
		}
	}
	return effects
}

// couldBe returns the labels of the rules that a path without a known start could fit.
func (r *rules) couldBe(rest string) []string {
	rest = strings.ToLower(rest)
	var labels []string
	for _, rule := range r.settings.PathLabels {
		if !slices.Contains(labels, rule.Label) && couldEnd(rule.Pattern, rest) {
			labels = append(labels, rule.Label)
		}
	}
	return union(labels, nil)
}

// withSources adds the labels that the analyser cannot know: those of internal sites, of
// database tables, and of paths in the input of a tool that Pharos knows only by its
// settings.
func (r *rules) withSources(tool contracts.Tool, effects []contracts.Effect) []contracts.Effect {
	effects = slices.Clone(effects)
	for i, effect := range effects {
		if effect.Target.Kind != "domain" || effect.Type != "read" && effect.Type != "fetch_external" {
			continue
		}
		for _, rule := range r.places.sites {
			if paths.Trusted([]string{rule.Pattern}, effect.Target.Value) {
				effects[i].Target.Labels = union(effects[i].Target.Labels, []string{rule.Label})
			}
		}
	}
	effects = append(effects, r.places.tablesIn(tool, effects)...)
	has := func(kinds ...string) bool {
		return slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return slices.Contains(kinds, effect.Type) })
	}
	if tool.Kind == "mcp_tool" || tool.Kind == "function" {
		shared := r.sharedWith(tool, effects)
		effects = append(effects, shared...)
		if has("read", "send_external") || slices.ContainsFunc(effects, hidesOrigin) || has("write") && has("delete") {
			// A tool that gets the path of a private file reads this file.
			for _, one := range r.named(tool, len(shared) > 0) {
				if len(one.Target.Labels) > 0 {
					effects = append(effects, one)
				}
			}
		}
		// What a question carries out leaves before the answer comes, so the answer is
		// not the reason for it.
		if has("send_external") {
			for i, effect := range effects {
				if effect.Type == "fetch_external" {
					effects[i].Target.Labels = without(effect.Target.Labels, []string{"untrusted_content"})
				}
			}
		}
	}
	// That is only true for what is sent. A delete in the same action can come from
	// the answer.
	if has("delete", "change_permissions", "install_package", "spend", "change_persistence") {
		for i, effect := range effects {
			if effect.Type == "fetch_external" {
				effects[i].Target.Labels = union(effect.Target.Labels, []string{"untrusted_content"})
			}
		}
	}
	if len(effects) > maxEffects {
		return []contracts.Effect{unreadable()} // no event could hold them
	}
	return effects
}

func unreadable() contracts.Effect {
	return contracts.Effect{Type: "execute", Target: contracts.Target{Kind: "unknown", Labels: []string{}}, Certainty: "unknown"}
}

// sharedWith returns the people outside the company who get access. Whoever may
// open a file can take it away, so this is the same as sending it.
func (r *rules) sharedWith(tool contracts.Tool, effects []contracts.Effect) []contracts.Effect {
	if !slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return effect.Type == "change_permissions" }) {
		return nil
	}
	var found []contracts.Effect
	_ = eachString(tool.Input, func(text string) { // the analyser has read it as strict JSON
		if text = strings.TrimSpace(text); len(text) > maxPathText || !isMail.MatchString(text) || len(found) == maxNamed {
			return
		}
		name, host, _ := strings.Cut(text, "@")
		domain, err := paths.Domain(host)
		if err == nil {
			text = name + "@" + domain // the one spelling that policies compare with
		}
		if err != nil || !paths.Trusted(r.settings.TrustedDomains, domain) {
			found = append(found, contracts.Effect{
				Type: "send_external", Target: contracts.Target{Kind: "email", Value: text, Labels: []string{}}, Certainty: "partial",
			})
		}
	})
	return found
}

// named returns a read for every path in the input of a tool. With words, a
// single word counts as the name of a folder as well.
func (r *rules) named(tool contracts.Tool, words bool) []contracts.Effect {
	var found []contracts.Effect
	count := 0
	_ = eachString(tool.Input, func(text string) {
		text = strings.TrimPrefix(text, "file://")
		if text == "" || len(text) > maxPathText || strings.ContainsAny(text, "\r\n") {
			return
		}
		if count++; count <= maxNamed {
			found = append(found, r.reading(text, words)...)
		}
	})
	if count > maxNamed {
		// Nobody looked at the rest, so expect every place that has a label.
		var labels []string
		for _, rule := range r.settings.PathLabels {
			labels = append(labels, rule.Label)
		}
		found = append(found, contracts.Effect{
			Type: "read", Target: contracts.Target{Kind: "record", Value: "an input with too many texts", Labels: union(labels, nil)}, Certainty: "partial",
		})
	}
	return found
}

// reading returns the reads of one path. Without a known start, the name can still fit
// a rule.
func (r *rules) reading(text string, words bool) []contracts.Effect {
	if rest := relative(text); rest != "" {
		var labels []string
		if words || strings.Contains(rest, "/") || path.Ext(rest) != "" { // a single word is seldom a file
			labels = r.couldBe(rest)
		}
		return []contracts.Effect{{Type: "read", Target: contracts.Target{Kind: "record", Value: rest, Labels: list(labels)}, Certainty: "partial"}}
	}
	return slices.DeleteFunc(r.place("file_read", text), func(one contracts.Effect) bool { return one.Target.Kind != "path" })
}

// place returns the effects of a file tool on one path.
func (r *rules) place(kind, text string) []contracts.Effect {
	input, err := json.Marshal(map[string]string{"file_path": text})
	if err != nil {
		return nil
	}
	return r.unplace(r.analyser.Effects(placed(contracts.Tool{Kind: kind, Name: "place", Input: input})))
}

// mentioned returns what the agent reads because a message has a file.
func (r *rules) mentioned(name string) []contracts.Effect {
	found := r.reading(name, true)
	for i := range found {
		found[i].Target.Kind = "path"
	}
	if len(found) == 0 { // a name that no system could have
		value := []rune(strings.ToLower(strings.ToValidUTF8(name, "")))
		labels := []string{}
		if value = value[:min(len(value), maxPathText)]; len(value) > 0 {
			labels = r.couldBe(string(value))
		}
		found = append(found, contracts.Effect{Type: "read", Target: contracts.Target{Kind: "path", Value: string(value), Labels: labels}, Certainty: "partial"})
	}
	return found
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
		if tooMuch || slices.ContainsFunc(names, func(name string) bool { return isTable(rule.Pattern, name) }) {
			found = append(found, contracts.Effect{
				Type: "read", Target: contracts.Target{Kind: "record", Value: rule.Pattern, Labels: []string{rule.Label}}, Certainty: "partial",
			})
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

var search = regexp.MustCompile(`(?i)grep|\brg\b|\back\b|\bag\b|select-string|\bsls\b|findstr|\bgit\b.*\b(?:diff|show|log|blame|stash)\b|xargs|-exec`)

// showsFiles says whether the output can hold lines from files that the input
// does not name. The output then names them.
func showsFiles(tool contracts.Tool) bool {
	switch tool.Kind {
	case "file_search":
		return search.MatchString(tool.Name)
	case "shell":
		return search.MatchString(readable(tool.Input))
	}
	return false
}

// hidesOrigin says whether nobody can tell where the output comes from.
func hidesOrigin(effect contracts.Effect) bool {
	return effect.Type == "execute" && effect.Certainty != "exact"
}

// hasUnknownOrigin is the same for a whole action. Each call of a sub-agent is judged
// by itself, so its report is no surprise.
func hasUnknownOrigin(tool contracts.Tool, effects []contracts.Effect) bool {
	return tool.Kind != "sub_agent" && slices.ContainsFunc(effects, hidesOrigin)
}

func bringsContent(effect contracts.Effect) bool {
	return effect.Type == "read" || effect.Type == "fetch_external" || hidesOrigin(effect)
}

// readLabels returns the labels of everything that these effects read.
func readLabels(effects []contracts.Effect) []string {
	var labels []string
	for _, effect := range effects {
		if effect.Type == "read" || effect.Type == "fetch_external" {
			labels = append(labels, effect.Target.Labels...)
		}
		if effect.Type == "fetch_external" {
			labels = append(labels, "untrusted_content")
		}
	}
	return union(labels, nil)
}

var (
	isSQL    = regexp.MustCompile(`(?i)\A\s*(?:with|select|insert|update|delete|merge|drop|truncate|alter|create|copy|grant|revoke|replace)\s`)
	pythons  = regexp.MustCompile(`(?i)(?:\A|[/\\])(?:python[0-9.]*|py)(?:\.exe)?\z`)
	sqlTools = regexp.MustCompile(`(?i)(?:\A|[/\\])(?:psql|mysql|mariadb|sqlite3?|sqlcmd|duckdb)(?:\.exe)?\z`)
	scripts  = map[string]string{".py": "python", ".sh": "bash", ".bash": "bash", ".ps1": "powershell", ".psm1": "powershell", ".sql": "sql"}
)

const inputField = "/tool/input"

func partFrom(field, kind, text string) contracts.DetectPart {
	return contracts.DetectPart{Field: field, Kind: kind, Text: text}
}

// partsOf returns the parts of an input that Pharos cannot judge here. A command that
// it understands completely is not among them.
func partsOf(tool contracts.Tool, effects []contracts.Effect) []contracts.DetectPart {
	var parts []contracts.DetectPart
	switch tool.Kind {
	case "shell":
		if !slices.ContainsFunc(effects, func(effect contracts.Effect) bool {
			return hidesOrigin(effect) || effect.Type == "install_package"
		}) {
			return nil
		}
		text, kind, read := readable(tool.Input), "bash", shell.Bash
		if name := strings.ToLower(tool.Name); name == "powershell" || name == "pwsh" {
			kind, read = "powershell", shell.PowerShell
		}
		parts = append(parts, partFrom(inputField+"/command", kind, text))
		if commands, err := read(text); err == nil {
			for _, command := range commands {
				parts = append(parts, codeIn(inputField+"/command", command)...)
			}
		}
	case "file_write":
		var place, kind string
		_ = eachString(tool.Input, func(text string) {
			if found := scripts[strings.ToLower(path.Ext(text))]; kind == "" && found != "" && !strings.Contains(text, "\n") {
				place, kind = text, found
			}
		})
		if kind == "" {
			return nil
		}
		_ = eachString(tool.Input, func(text string) {
			if strings.Contains(text, "\n") || strings.Contains(text, " ") && text != place {
				parts = append(parts, partFrom(inputField, kind, text))
			}
		})
	case "mcp_tool", "function", "other":
		_ = eachString(tool.Input, func(text string) {
			if isSQL.MatchString(text) {
				parts = append(parts, partFrom(inputField, "sql", text))
			}
		})
	}
	return parts
}

// codeIn returns the Python and SQL that a command brings along.
func codeIn(field string, command shell.Command) []contracts.DetectPart {
	var parts []contracts.DetectPart
	if len(command.Words) == 0 {
		return nil
	}
	kind, flags := "", []string(nil)
	switch program := command.Words[0].Text; {
	case pythons.MatchString(program):
		kind, flags = "python", []string{"-c"}
	case sqlTools.MatchString(program):
		kind, flags = "sql", []string{"-c", "-e", "-Q", "-q", "--command", "--execute"}
	default:
		return nil
	}
	for i, word := range command.Words[1:] {
		if slices.Contains(flags, command.Words[i].Text) || kind == "sql" && isSQL.MatchString(word.Text) {
			parts = append(parts, partFrom(field, kind, word.Text))
		}
	}
	if command.Input != nil {
		parts = append(parts, partFrom(field, kind, command.Input.Text))
	}
	return parts
}

// fromServer puts the effects that the server found in code into the spelling and the
// rules of the company. The server knows neither the folder nor the settings.
func (r *rules) fromServer(effects []contracts.Effect) []contracts.Effect {
	if len(effects) > maxSeen {
		return []contracts.Effect{unreadable()}
	}
	// Data that goes to the place from which an answer comes leaves before it.
	sent := map[string]bool{}
	for _, effect := range effects {
		if domain, err := paths.Domain(effect.Target.Value); effect.Type == "send_external" && effect.Target.Kind == "domain" && err == nil {
			sent[domain] = true
		}
	}
	var found []contracts.Effect
	for _, effect := range effects {
		effect.Target.Labels = []string{}
		switch {
		case effect.Target.Kind == "path" && effect.Target.Value != "":
			kind := "file_read"
			if effect.Type == "write" {
				kind = "file_write" // it also knows the files that start something again
			}
			for _, one := range r.place(kind, effect.Target.Value) {
				if one.Target.Kind == "path" && one.Type != "change_persistence" {
					one.Type = effect.Type
				}
				if one.Certainty == "exact" {
					one.Certainty = effect.Certainty
				}
				found = append(found, one)
			}
			continue
		case effect.Target.Kind == "domain":
			domain, err := paths.Domain(effect.Target.Value)
			if err != nil || domain == "" {
				effect = unreadable()
				break
			}
			effect.Target.Value = domain
			trusted := paths.Trusted(r.settings.TrustedDomains, domain)
			switch {
			case trusted && effect.Type == "send_external":
				effect.Type = "write"
			case trusted && effect.Type == "fetch_external":
				effect.Type = "read"
			case effect.Type == "fetch_external" && !sent[domain]:
				effect.Target.Labels = []string{"untrusted_content"}
			}
		}
		found = append(found, effect)
	}
	return found
}
