package edge

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"regexp"
	"slices"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/paths"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/store"
)

// recordPrefix is for a tool that shows the data of one person or company. Rules for
// it are in path_labels, as record:find_customer or record:<MCP server>/<tool>.
const recordPrefix = "record:"

const maxTalks = 10_000

// talk is what the edge remembers of a session to need fewer questions (D-058). It
// is only in the memory. When it is lost, there are more questions again.
type talk struct {
	asked  []wanted
	record *record
	wrote  bool // the agent has changed something, perhaps the record itself
}

// record is the one thing with private data that a session has read.
type record struct {
	subject string   // the only address in it
	open    int      // answers that did not come yet
	spoiled bool     // there is other private data too, or nobody can be sure
	asked   []string // how the agent asked for it
	names   []string // those of them that the answer holds too, such as C-012
}

// changedRecords is where the marks of records are, and anyRecord is a mark for all
// of them. A record that a session changed can hold more than the data of its
// subject, or a wrong address, also for a later session.
const (
	changedRecords = "record:"
	anyRecord      = changedRecords + "/*"
)

// recordMarks returns the marks for records that this action could change. labels
// are those of the session. The caller holds the turn.
func (e *Edge) recordMarks(now *rules, action contracts.Action, effects []contracts.Effect, labels []string) []store.Mark {
	tool := *action.Tool
	if len(labels) == 0 || tool.Kind != "function" && tool.Kind != "mcp_tool" ||
		!slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return effect.Type == "write" }) {
		return nil
	}
	var short []string
	file := false
	err := eachValue(tool.Input, func(text string) {
		text = strings.ToLower(strings.TrimSpace(text))
		if text == "" || strings.ContainsAny(text, " \t\r\n") {
			return
		}
		short = append(short, text)
		file = file || strings.ContainsAny(text, `./\`) && !strings.Contains(text, "@") && !strings.Contains(text, "://")
	})
	if err == nil && (file || toColleague(now, tool.Input)) {
		return nil // files have marks of their own, and a mail inside the company is no record
	}
	if known := e.talks[action.Session.ID]; err == nil && known != nil && known.record != nil && len(short) > 0 {
		one := known.record
		if !one.spoiled && one.open == 0 && !slices.Contains(labels, "untrusted_content") &&
			!slices.ContainsFunc(short, func(text string) bool { return !slices.Contains(one.names, text) }) {
			return nil // it only knows this record, and writes into the same one
		}
	}
	if err != nil || len(short) == 0 || slices.ContainsFunc(short, func(text string) bool { return shape(text) == "" }) {
		return []store.Mark{{Path: anyRecord, Labels: labels}}
	}
	var marks []store.Mark
	for _, name := range short {
		marks = append(marks, store.Mark{Path: changedRecords + "/" + name, Labels: labels})
	}
	return marks
}

var addresses = regexp.MustCompile(`[^\s@<>,;:"'()\[\]]+@[^\s@<>,;:"'()\[\]/]+`)

func private(labels []string) []string {
	return without(labels, []string{"untrusted_content"})
}

// talk returns the memory of a session. The caller holds the turn.
func (e *Edge) talk(session string) *talk {
	if e.talks == nil || len(e.talks) >= maxTalks {
		e.talks = map[string]*talk{}
	}
	if e.talks[session] == nil {
		e.talks[session] = &talk{}
	}
	return e.talks[session]
}

// remember keeps what a message of the person asks for. After outside content it
// does not, because a message could then be written by an agent that was tricked.
func (e *Edge) remember(action contracts.Action, labels []string) {
	if action.Session.ParentSessionID != nil || slices.Contains(labels, "untrusted_content") {
		return
	}
	if found := requests(action.Content.Text); len(found) > 0 {
		one := e.talk(action.Session.ID)
		one.asked = append(one.asked, found...)
		one.asked = one.asked[max(0, len(one.asked)-maxWanted):]
	}
}

// asked says for each effect if the person asked for it with these words.
func (e *Edge) asked(now *rules, action contracts.Action, effects []contracts.Effect) []bool {
	known := e.talks[action.Session.ID]
	if known == nil || len(known.asked) == 0 {
		return nil
	}
	found := make([]bool, len(effects))
	for i, effect := range effects {
		if effect.Type != "delete" && effect.Type != "install_package" {
			continue
		}
		switch action.Tool.Kind {
		case "function", "mcp_tool":
			// The effect names only the tool. So every text in the input has to be
			// something that the person named.
			texts, all := 0, true
			err := eachValue(action.Tool.Input, func(text string) {
				texts++
				all = all && allows(known.asked, effect.Type, strings.ReplaceAll(text, `\`, "/"))
			})
			found[i] = err == nil && all && texts > 0
		default:
			if effect.Certainty != "exact" {
				continue
			}
			found[i] = slices.ContainsFunc(known.asked, func(one wanted) bool {
				if one.effect != effect.Type || one.name == "" {
					return false
				}
				if effect.Type == "install_package" {
					return one.name == effect.Target.Value
				}
				places := e.place(now, "file_read", one.name, action.Tool.Cwd)
				return len(places) == 1 && places[0].Target.Kind == "path" && places[0].Target.Value == effect.Target.Value
			})
		}
	}
	return found
}

// eachValue visits the texts of a JSON value, without the names of its fields.
func eachValue(value jsontext.Value, visit func(string)) error {
	return walk(value, func(text string, isField bool) {
		if !isField {
			visit(text)
		}
	})
}

func (p places) isRecord(tool contracts.Tool) bool {
	name := tool.Name
	if tool.Kind == "mcp_tool" && tool.MCPServer != nil {
		name = *tool.MCPServer + "/" + name
	} else if tool.Kind != "function" {
		return false
	}
	return slices.Contains(p.records, strings.ToLower(name))
}

// reads follows what private data a session gets. before is what it had, and got is
// what this action or its answer brings. The caller holds the turn.
func (e *Edge) reads(now *rules, action contracts.Action, before, got []string, answered bool) {
	before, got = private(before), private(got)
	isRecord := action.Tool != nil && now.places.isRecord(*action.Tool)
	if known := e.talks[action.Session.ID]; !isRecord {
		if len(got) > 0 && known != nil && known.record != nil {
			known.record.spoiled = true
		}
		return
	}
	one := e.talk(action.Session.ID)
	if one.record == nil {
		one.record = &record{spoiled: len(before) > 0}
	}
	found := one.record
	if len(without(got, []string{"personal_data"})) > 0 || one.wrote {
		found.spoiled = true
	}
	if !answered {
		found.open++
		if err := eachValue(action.Tool.Input, func(text string) {
			found.asked = append(found.asked, strings.ToLower(strings.TrimSpace(text)))
		}); err != nil {
			found.spoiled = true
		}
		return
	}
	found.open--
	subject := ""
	if action.Result == nil || found.open < 0 {
		found.spoiled = true
		return
	}
	var shown strings.Builder
	err := eachString(action.Result.Value, func(text string) {
		shown.WriteString(strings.ToLower(text) + "\n")
		for _, address := range addresses.FindAllString(text, -1) {
			address = strings.ToLower(strings.TrimRight(address, ".!?"))
			if _, host, _ := strings.Cut(address, "@"); trusted(now, host) {
				continue // a note of a colleague
			}
			if subject != "" && subject != address {
				found.spoiled = true
			}
			subject = address
		}
	})
	if err != nil || subject == "" || found.subject != "" && found.subject != subject {
		found.spoiled = true
	}
	found.subject = subject
	for _, name := range found.asked {
		if name != "" && strings.Contains(shown.String(), name) {
			found.names = append(found.names, name)
		}
	}
	if e.couldBeChanged(shown.String()) {
		found.spoiled = true
	}
}

// couldBeChanged says whether a session has changed this record, as far as anybody
// can see. A mark such as C-004 only leaves out the records that show another
// number in the same form.
func (e *Edge) couldBeChanged(shown string) bool {
	marks := e.store.MarksBelow(changedRecords, e.clock())
	if len(marks) == 0 {
		return false
	}
	forms := map[string]bool{}
	for _, word := range strings.FieldsFunc(shown, func(r rune) bool { return strings.ContainsRune(" \t\r\n,;:\"'()[]", r) }) {
		forms[shape(word)] = true
	}
	return slices.ContainsFunc(marks, func(one store.Mark) bool {
		name := strings.TrimPrefix(one.Path, changedRecords+"/")
		return one.Path == anyRecord || strings.Contains(shown, name) || !forms[shape(name)]
	})
}

// shape returns the form of a number such as C-004: a-000. It is empty for a text
// that is no such number.
func shape(text string) string {
	digits, others := 0, 0
	form := strings.Map(func(r rune) rune {
		switch {
		case r >= '0' && r <= '9':
			digits++
			return '0'
		case r >= 'a' && r <= 'z':
			others++
			return 'a'
		case r == '-' || r == '_':
			return r
		}
		others = -1000
		return r
	}, text)
	if digits < 2 || others < 1 || len(text) > 40 {
		return ""
	}
	return form
}

// toColleague says whether a tool has a field "to" with one address of the company.
func toColleague(now *rules, input jsontext.Value) bool {
	var mail struct {
		To string `json:"to"`
	}
	if err := json.Unmarshal(input, &mail); err != nil || !isMail.MatchString(mail.To) || strings.ContainsAny(mail.To, ",;<>") {
		return false
	}
	_, host, _ := strings.Cut(mail.To, "@")
	return trusted(now, host)
}

func trusted(now *rules, host string) bool {
	domain, err := paths.Domain(host)
	return err == nil && paths.Trusted(now.files.TrustedDomains, domain)
}

// toItsSubject says whether an action sends something only to the person or company
// whose record is the one private thing that this session has read.
func (e *Edge) toItsSubject(ctx context.Context, now *rules, action contracts.Action, effects []contracts.Effect, labels []string) bool {
	known := e.talks[action.Session.ID]
	if known == nil || known.record == nil || action.Session.ParentSessionID != nil {
		return false
	}
	one := known.record
	if one.spoiled || one.open != 0 || one.subject == "" || len(without(private(labels), []string{"personal_data"})) > 0 {
		return false
	}
	if action.Tool.Kind != "function" && action.Tool.Kind != "mcp_tool" || slices.ContainsFunc(effects, func(effect contracts.Effect) bool {
		return effect.Type != "send_external" || len(private(withoutOwn(effect.Target.Labels))) > 0
	}) {
		return false // it also takes a file along, or does something else
	}
	if below, err := e.store.ChildLabels(ctx, action.Session.ID); err != nil || len(private(below)) > 0 {
		return false
	}
	sends, fits := false, true
	err := eachString(action.Tool.Input, func(text string) {
		whole := strings.ToLower(strings.TrimSpace(text))
		if whole == one.subject {
			sends = true
			return
		}
		if strings.ContainsAny(whole, "＠﹫") {
			fits = false
		}
		hosts := addresses.FindAllString(whole, -1)
		for _, address := range hosts {
			address = strings.TrimRight(address, ".!?")
			_, host, _ := strings.Cut(address, "@")
			fits = fits && (address == one.subject || trusted(now, host))
		}
		// A text without spaces and with one of these can be another place: a site, a
		// file, a second address in another form.
		if strings.Count(whole, "@") != len(hosts) || !strings.ContainsAny(whole, " \n") && strings.ContainsAny(whole, `./:\%`) {
			fits = false
		}
	})
	return err == nil && sends && fits
}
