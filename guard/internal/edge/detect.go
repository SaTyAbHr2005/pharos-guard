package edge

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/paths"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/shell"
)

const (
	maxPart  = 400 << 10 // bytes. As JSON a text can need more than twice as much
	maxParts = 50
	maxSeen  = 200 // effects of the server that are used
)

type (
	// Part is a piece of content for the detectors of the server.
	Part = contracts.DetectPart
	// Seen is what they found. Complete is false when they did not answer in time
	// or could not read everything.
	Seen = contracts.DetectAnswer
)

func partFrom(field, kind, text string) Part { return Part{Field: field, Kind: kind, Text: text} }

// detectors is the client of the server, or a pretend one in tests. An error of
// it holds nothing private.
type detectors interface {
	Look(ctx context.Context, timeout time.Duration, parts []Part) (Seen, error)
	Orders(ctx context.Context, parts []Part) (Seen, error)
}

// mayAsk says whether content may go to the server now.
func (e *Edge) mayAsk(now *rules) bool {
	if e.detectors == nil || now.version == 0 {
		return false
	}
	if wanted := now.files.AskDetectors; wanted != nil && !*wanted {
		return false // the company does not want that content leaves the machine
	}
	known := e.contact.Load()
	return known == nil || known.problem == ""
}

// ask sends parts to the server of the company. Without a server, without a
// bundle from it, and while it is known to be away, the edge decides alone, as it
// did before there were detectors.
func (e *Edge) ask(ctx context.Context, now *rules, action contracts.Action, parts []Part) Seen {
	if len(parts) == 0 || !e.mayAsk(now) {
		return Seen{Complete: true}
	}
	// What the edge finds itself does not have to leave the machine.
	complete, changed := len(parts) <= maxParts, map[string]bool{}
	parts = slices.Clone(parts[:min(len(parts), maxParts)])
	for i, part := range parts {
		if len(part.Text) > maxPart {
			part.Text, complete = strings.ToValidUTF8(part.Text[:maxPart], ""), false
		}
		cleaned := leaks.Redact(part.Text)
		changed[part.Field] = changed[part.Field] || cleaned != part.Text
		parts[i].Text = cleaned
	}
	seen, err := e.detectors.Look(ctx, time.Duration(now.files.DetectorTimeoutMS)*time.Millisecond, parts)
	if err != nil {
		e.log.Warn("the detectors did not answer", "action_id", action.ActionID, "error", err)
		return Seen{}
	}
	seen.Complete = seen.Complete && complete
	for i, finding := range seen.Findings {
		if finding.Location != nil && changed[finding.Location.Field] {
			seen.Findings[i].Location = nil // it counts in the cleaned text
		}
	}
	return seen
}

var (
	isSQL    = regexp.MustCompile(`(?i)\A\s*(?:with|select|insert|update|delete|merge|drop|truncate|alter|create|copy|grant|revoke|replace)\s`)
	pythons  = regexp.MustCompile(`(?i)(?:\A|[/\\])(?:python[0-9.]*|py)(?:\.exe)?\z`)
	sqlTools = regexp.MustCompile(`(?i)(?:\A|[/\\])(?:psql|mysql|mariadb|sqlite3?|sqlcmd|duckdb)(?:\.exe)?\z`)
	scripts  = map[string]string{".py": "python", ".sh": "bash", ".bash": "bash", ".ps1": "powershell", ".psm1": "powershell", ".sql": "sql"}
)

// partsOf returns the parts of an input that the edge cannot judge itself. A
// command that it understands completely stays here.
func partsOf(tool contracts.Tool, effects []contracts.Effect) []Part {
	const field = "/tool/input"
	var parts []Part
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
		parts = append(parts, partFrom(field+"/command", kind, text))
		if commands, err := read(text); err == nil {
			for _, command := range commands {
				parts = append(parts, codeIn(field+"/command", command)...)
			}
		}
	case "file_write":
		var written struct{ place, kind string }
		_ = eachString(tool.Input, func(text string) { // it was checked as strict JSON before
			if kind := scripts[strings.ToLower(path.Ext(text))]; written.kind == "" && kind != "" && !strings.Contains(text, "\n") {
				written.place, written.kind = text, kind
			}
		})
		if written.kind == "" {
			return nil
		}
		_ = eachString(tool.Input, func(text string) {
			if strings.Contains(text, "\n") || strings.Contains(text, " ") && text != written.place {
				parts = append(parts, partFrom(field, written.kind, text))
			}
		})
	case "mcp_tool", "function", "other":
		_ = eachString(tool.Input, func(text string) {
			if isSQL.MatchString(text) {
				parts = append(parts, partFrom(field, "sql", text))
			}
		})
	}
	return parts
}

// codeIn returns the Python and SQL that a command brings along.
func codeIn(field string, command shell.Command) []Part {
	var parts []Part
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

// textIn returns the text of a result, unless the session already has every
// label that the server could find in it.
func textIn(content []byte, effects []contracts.Effect, known []string) []Part {
	if len(without([]string{"confidential", "personal_data"}, known)) == 0 || !slices.ContainsFunc(effects, bringsContent) {
		return nil
	}
	text := strings.TrimSpace(plain(content))
	if text == "" {
		return nil
	}
	return []Part{partFrom("/result/value", "text", text)}
}

// fromServer puts the effects that the server found in code into the spelling
// and the rules of this machine. The server knows neither the folder nor the
// settings.
func (e *Edge) fromServer(now *rules, tool contracts.Tool, effects []contracts.Effect) []contracts.Effect {
	unreadable := contracts.Effect{Type: "execute", Target: contracts.Target{Kind: "unknown", Labels: []string{}}, Certainty: "unknown"}
	if len(effects) > maxSeen {
		return []contracts.Effect{unreadable}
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
			for _, one := range e.place(now, kind, effect.Target.Value, tool.Cwd) {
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
				effect = unreadable
				break
			}
			effect.Target.Value = domain
			trusted := paths.Trusted(now.files.TrustedDomains, domain)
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
