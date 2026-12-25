package edge

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/paths"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/store"
)

// recordPrefix is for a tool that shows the data of one person or company. Rules for
// it are in path_labels, as record:find_customer or record:<MCP server>/<tool>.
const recordPrefix = "record:"

const (
	maxTalks = 10_000
	maxNames = 50 // that one session asks for records with
)

// talk is what the edge remembers of a session to need fewer questions (D-058). It
// is only in the memory. When it is lost, there are more questions again.
type talk struct {
	asked  []wanted
	open   int     // actions that may run and have not ended
	cwd    *string // of the first action after the last message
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

// The fields of tools that Pharos understands well enough for an exception. A tool
// with another field gets none.
var (
	placeFields = wordSet("path file file_path filename source target destination")
	textFields  = wordSet("subject text body content note comment")
	mailFields  = wordSet("to cc bcc attach attachment attachments")
)

// flat returns the fields of an input that is one object with only texts.
func flat(input jsontext.Value) (map[string]string, bool) {
	var fields map[string]string
	err := json.Unmarshal(input, &fields)
	return fields, err == nil && len(fields) > 0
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
	if tool.Kind == "shell" && len(labels) > 0 && len(now.places.records) > 0 &&
		(speaksSQL.MatchString(readable(tool.Input)) || slices.ContainsFunc(effects, func(effect contracts.Effect) bool {
			return hidesOrigin(effect) || effect.Target.Kind != "path" && effect.Type != "read" && effect.Type != "fetch_external" && effect.Type != "execute"
		})) {
		return []store.Mark{{Path: anyRecord, Labels: labels}} // it could write into the database of the records
	}
	if len(labels) == 0 || tool.Kind != "function" && tool.Kind != "mcp_tool" ||
		!slices.ContainsFunc(effects, func(effect contracts.Effect) bool { return effect.Type == "write" }) {
		return nil
	}
	everyRecord := []store.Mark{{Path: anyRecord, Labels: labels}}
	fields, ok := flat(tool.Input)
	if !ok {
		return everyRecord
	}
	places, others, name := 0, 0, ""
	for field, value := range fields {
		switch field = strings.ToLower(field); {
		case placeFields[field] && len(path.Ext(value)) > 1 && shape(strings.ToLower(value)) == "" && !strings.Contains(value, "@"):
			places++ // a file. "C-012" in such a field is a record
		case !textFields[field]:
			others++
			name = strings.ToLower(strings.TrimSpace(value))
		}
	}
	switch {
	case places > 0 && others == 0:
		return nil // it writes a file, and files have marks of their own
	case places == 0 && toColleague(now, fields):
		return nil
	case places > 0 || others != 1 || shape(name) == "":
		return everyRecord
	}
	if known := e.talks[action.Session.ID]; known != nil && known.record != nil && !slices.Contains(labels, "untrusted_content") {
		if one := known.record; !one.spoiled && one.open == 0 && slices.Contains(one.names, name) {
			return nil // it only knows this record, and writes into the same one
		}
	}
	return []store.Mark{{Path: changedRecords + "/" + name, Labels: labels}}
}

var (
	plainAddress = regexp.MustCompile(`\A[a-z0-9._+-]+@[a-z0-9-]+(?:\.[a-z0-9-]+)+\z`)
	// A command with a flag can take the package from another place.
	plainInstall = regexp.MustCompile(`\A(?:pip3?|npm|(?:python3?|py)(?: -3(?:\.\d+)?)? -m pip) install [A-Za-z0-9][A-Za-z0-9._=@-]*\z`)
)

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

// remember keeps what the newest message of the person asks for. A new message takes
// back the old ones. After outside content it keeps nothing, and also not while an
// action runs: an agent that was started by a tool gets its messages from an agent.
func (e *Edge) remember(action contracts.Action, labels []string) {
	one := e.talk(action.Session.ID)
	one.asked, one.cwd = nil, nil
	if action.Session.ParentSessionID == nil && one.open == 0 && !slices.Contains(labels, "untrusted_content") {
		one.asked = requests(action.Content.Text)
	}
}

// begins and ends count the actions that run. The caller holds the turn.
func (e *Edge) begins(action contracts.Action) {
	one := e.talk(action.Session.ID)
	one.open++
	if one.cwd == nil {
		one.cwd = action.Tool.Cwd
	}
}

func (e *Edge) ends(action contracts.Action) {
	if one := e.talk(action.Session.ID); one.open > 0 {
		one.open--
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
			// The effect names only the tool. So the one field of its input has to be
			// what the person named.
			fields, ok := flat(action.Tool.Input)
			for _, text := range fields {
				found[i] = ok && len(fields) == 1 && allows(known.asked, effect.Type, strings.ReplaceAll(text, `\`, "/"))
			}
		default:
			// A package can come from another place than usual, so nothing else may
			// happen in the same command.
			if effect.Certainty != "exact" || effect.Type == "install_package" && (len(effects) > 1 || !plainInstall.MatchString(command(*action.Tool))) {
				continue
			}
			cwd := known.cwd
			if cwd == nil {
				cwd = action.Tool.Cwd
			}
			found[i] = slices.ContainsFunc(known.asked, func(one wanted) bool {
				if one.effect != effect.Type || one.name == "" {
					return false
				}
				if effect.Type == "install_package" {
					return one.name == effect.Target.Value
				}
				places := e.place(now, "file_read", one.name, cwd)
				return len(places) == 1 && places[0].Target.Kind == "path" && places[0].Target.Value == effect.Target.Value
			})
		}
	}
	return found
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
		fields, ok := flat(action.Tool.Input)
		if !ok || len(found.asked)+len(fields) > maxNames {
			found.spoiled = true
			return
		}
		for _, value := range fields {
			if value = strings.ToLower(strings.TrimSpace(value)); value != "" && !slices.Contains(found.asked, value) {
				found.asked = append(found.asked, value)
			}
		}
		return
	}
	found.open--
	subject := ""
	if action.Result == nil || found.open < 0 {
		found.spoiled = true
		return
	}
	text, ok := oneRecord(action.Result.Value)
	shown := strings.ToLower(text)
	for _, word := range strings.FieldsFunc(shown, func(r rune) bool { return strings.ContainsRune(" \t\r\n,;<>()[]", r) }) {
		if !strings.Contains(word, "@") {
			continue
		}
		address := strings.TrimRight(word, ".!?:")
		if !plainAddress.MatchString(address) {
			ok = false // nobody can be sure where it ends
			continue
		}
		if _, host, _ := strings.Cut(address, "@"); trusted(now, host) {
			continue // a note of a colleague
		}
		ok = ok && (subject == "" || subject == address)
		subject = address
	}
	if !ok || subject == "" || found.subject != "" && found.subject != subject {
		found.spoiled = true
	}
	found.subject = subject
	for _, name := range found.asked {
		if strings.Contains(shown, name) && !slices.Contains(found.names, name) {
			found.names = append(found.names, name)
		}
	}
	if e.couldBeChanged(shown) || severalIn(shown) {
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
	for _, word := range wordsIn(shown) {
		forms[shape(word)] = true
	}
	return slices.ContainsFunc(marks, func(one store.Mark) bool {
		name := strings.TrimPrefix(one.Path, changedRecords+"/")
		return one.Path == anyRecord || strings.Contains(shown, name) || !forms[shape(name)]
	})
}

func wordsIn(shown string) []string {
	return strings.FieldsFunc(shown, func(r rune) bool { return strings.ContainsRune(" \t\r\n,;:\"'()[]", r) })
}

// oneRecord returns the text of an answer that has the form of one record: one line,
// with only indented lines below it, or one object with only texts. An MCP server
// puts the text into a list with one part.
func oneRecord(answer jsontext.Value) (string, bool) {
	type part struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	var text string
	var list struct {
		Content []part `json:"content"`
		IsError bool   `json:"isError"`
	}
	strict := json.RejectUnknownMembers(true)
	if err := json.Unmarshal(answer, &text); err != nil {
		if json.Unmarshal(answer, &list.Content, strict) != nil && json.Unmarshal(answer, &list, strict) != nil {
			fields, ok := flat(answer)
			for _, value := range fields {
				text += value + "\n "
			}
			return text, ok
		}
		if len(list.Content) != 1 || list.Content[0].Type != "text" {
			return "", false
		}
		text = list.Content[0].Text
	}
	text = strings.TrimSpace(text)
	for i, line := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("\r\n\v\f\u0085\u2028\u2029", r) }) {
		if i > 0 && strings.TrimLeft(line, " \t") == line {
			return text, false
		}
	}
	return text, true
}

// severalIn says whether an answer shows two numbers in the same form, such as C-012
// and C-013.
func severalIn(shown string) bool {
	seen := map[string]string{}
	for _, word := range wordsIn(shown) {
		form := shape(word)
		if first, ok := seen[form]; form != "" && ok && first != word {
			return true
		}
		seen[form] = word
	}
	return false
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

// toColleague says whether a tool is a mail that stays inside the company.
func toColleague(now *rules, fields map[string]string) bool {
	return fields["to"] != "" && mailTo(fields, func(address string) bool {
		_, host, _ := strings.Cut(address, "@")
		return trusted(now, host)
	})
}

// mailTo says whether the fields are those of a mail and every address in it fits.
func mailTo(fields map[string]string, fits func(address string) bool) bool {
	for field, value := range fields {
		// Other alphabets have letters that become ours in lower case.
		if mailFields[field] && strings.ContainsFunc(value, func(r rune) bool { return r > unicode.MaxASCII }) {
			return false
		}
		switch value = strings.ToLower(strings.TrimSpace(value)); {
		case textFields[field]:
		case !mailFields[field]:
			return false
		case value == "" || strings.HasPrefix(field, "attach"):
		case !plainAddress.MatchString(value) || !fits(value):
			return false
		}
	}
	return true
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
	fields, ok := flat(action.Tool.Input)
	if !ok || strings.ToLower(strings.TrimSpace(fields["to"])) != one.subject || strings.TrimSpace(fields["attach"]+fields["attachment"]+fields["attachments"]) != "" {
		return false
	}
	return mailTo(fields, func(address string) bool {
		_, host, _ := strings.Cut(address, "@")
		return address == one.subject || trusted(now, host)
	})
}

// command returns what a shell gets, or nothing.
func command(tool contracts.Tool) string {
	var input struct {
		Command string `json:"command"`
	}
	if tool.Kind != "shell" || json.Unmarshal(tool.Input, &input) != nil {
		return ""
	}
	return strings.TrimSpace(input.Command)
}
