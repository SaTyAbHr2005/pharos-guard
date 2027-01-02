package cloud

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	vendor "github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/claudeenterprise"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
)

const (
	textField   = "/content/text"
	resultField = "/result/value"

	pieceSize   = 128 << 10 // bytes of a text that are looked at together. As JSON it stays below the limit of the detector
	pieceShared = 8 << 10   // bytes that two pieces share, so that no password is cut
	previewSize = 16 << 10  // bytes that a preview is made from

	maxPart     = 400 << 10 // bytes of one text for the server
	maxRequest  = 900 << 10 // bytes of one question to the server, as JSON
	maxParts    = 50
	maxAsking   = 4   // questions to the server for one request at the same time
	maxFindings = 500 // of each detector in one event
	maxCalls    = 200 // of one request
)

// kinds of units.
const (
	message = iota // of the person, with its attachments, or a file
	result         // the answer of a tool
	ran            // a tool that has run already. It only gives labels
	call           // a tool that wants to run
)

// unit is one thing that gets an answer of its own.
type unit struct {
	kind   int
	index  int // its last part in the request
	action string
	tool   *contracts.Tool // with the names as an event shows them
	texts  []string        // of a message or a result
	files  []vendor.Part   // of a message

	effects  []contracts.Effect // of a call, only what Pharos finds here
	labels   []string           // of files, and of what an answer names
	findings []contracts.Finding
	checked  bool // for secrets
	seen     contracts.DetectAnswer
	content  *contracts.EventContent
	shown    string // what content is about
	old      bool   // too old for an event, when it goes through
	failed   *bool  // what the vendor says about a result
	cleans   *int64 // so many findings go away when it is cleaned. Nil when that does not help

	// Of a call, with what the server found in it.
	more           []contracts.Effect
	all            []contracts.Effect
	cleaned        bool               // the input can be cleaned
	cleanedEffects []contracts.Effect // of the cleaned input
	sameEffects    bool               // they are the same

	// What was decided last.
	verdict contracts.EventVerdict
	answer  decision.Answer
	event   contracts.Event
	adds    []string // labels for the session
	link    string   // of the page where somebody can approve it
}

// prepare turns the new parts into units. Nothing here needs the database.
func (a *asking) prepare(ctx context.Context) {
	parts := a.frame.Parts
	switch a.frame.Kind {
	case "prompt":
		a.chain = a.chainOf()
		a.from = passedParts(a.chain, a.first.passed)
		a.units = conversation(parts[a.from:], a.from)
		isNew := func(one *unit) bool { return one.kind != ran }
		if isStopped(a.first.stops, a.session, a.who.UserID, a.agent()) && !slices.ContainsFunc(a.units, isNew) {
			// The same message once more. It went through before the stop.
			for _, one := range slices.Backward(conversation(parts, 0)) {
				if isNew(one) {
					a.units, a.again = []*unit{one}, true
					break
				}
			}
		}
	case "step":
		a.known = a.marks()
		var fresh []vendor.Part
		for i, part := range parts {
			if i == len(parts)-1 || !slices.Contains(a.first.passed, a.known[i]) {
				fresh = append(fresh, part)
			}
		}
		last := fresh[len(fresh)-1]
		a.units = append(conversation(fresh[:len(fresh)-1], 0), &unit{kind: call, index: len(fresh) - 1, tool: last.Tool})
	case "file":
		for i, part := range parts {
			a.units = append(a.units, &unit{kind: message, index: i, files: []vendor.Part{part}})
		}
	case "tool_call":
		for i, part := range parts {
			if len(a.units) == maxCalls {
				a.tooMany = true
				break
			}
			if part.Tool != nil {
				a.units = append(a.units, &unit{kind: call, index: i, tool: part.Tool})
			}
		}
	}
	newest := 0
	for _, one := range slices.Backward(a.units) {
		if one.kind != ran {
			newest++
			one.old = newest > maxEvents
		}
	}
	used, open := map[string]bool{}, slices.Clone(a.first.calls)
	for _, one := range a.units {
		if ctx.Err() != nil {
			return // nobody waits for the answer any more
		}
		if one.tool != nil {
			one.tool = named(*one.tool)
			one.action = a.actionID(one.tool.VendorCallID)
		}
		if a.frame.Kind == "step" && one.kind == result {
			if at := slices.IndexFunc(open, func(other openCall) bool { return other.tool == toolOf(one) }); at >= 0 {
				one.action = open[at].action
				open = slices.Delete(open, at, at+1)
			}
		}
		if one.action == "" || one.kind == call && used[one.action] {
			one.action, _ = ids.New("act") // it only fails for a prefix that does not exist
		}
		used[one.action] = true
		a.check(one)
	}
}

// conversation finds the messages, the answers of tools and the tools that ran. A text
// is one message. An attachment belongs to the text after it, or else before it.
func conversation(parts []vendor.Part, first int) []*unit {
	var units []*unit
	var files []vendor.Part
	at := 0
	var last *unit // the message just before, when nothing came in between
	flush := func() {
		if len(files) > 0 && last != nil {
			last.files, last.index = append(last.files, files...), at-1
		} else if len(files) > 0 {
			units = append(units, &unit{kind: message, index: at - 1, files: files})
		}
		files, last = nil, nil
	}
	for i, part := range parts {
		at = first + i
		switch {
		case part.Role == "user" && part.Kind == "attachment":
			files = append(files, part)
			continue
		case part.Role == "user" && part.Kind == "text":
			one := &unit{kind: message, index: at, texts: []string{part.Text}, files: files}
			units, files, last = append(units, one), nil, one
			continue
		}
		flush()
		switch {
		case part.Kind == "tool_result":
			tool := part.Tool
			if tool == nil {
				tool = &contracts.Tool{Kind: "other", Input: jsontext.Value("{}")}
			}
			units = append(units, &unit{kind: result, index: at, tool: tool, texts: []string{part.Text}, failed: part.IsError})
		case part.Kind == "tool_use" && part.Tool != nil:
			units = append(units, &unit{kind: ran, index: at, tool: part.Tool})
		}
	}
	at = first + len(parts)
	flush()
	return units
}

// named makes the names of a tool fit into an event. The policies get the same names.
func named(tool contracts.Tool) *contracts.Tool {
	tool.Name = tidy(tool.Name)
	if tool.MCPServer != nil {
		server := tidy(*tool.MCPServer)
		tool.MCPServer = &server
	}
	return &tool
}

// actionID gives the messages before and after one call the same ID.
func (a *asking) actionID(call *string) string {
	if call == nil || *call == "" {
		return ""
	}
	id, _ := ids.From("act", a.session, *call)
	return id
}

// check does everything that needs no server: effects, secrets and the preview.
func (a *asking) check(one *unit) {
	one.checked, one.seen.Complete = true, true
	switch one.kind {
	case ran:
		one.effects = a.ranEffects(*one.tool)
	case call:
		one.effects = a.effectsOf(*one.tool)
		found, err := leaks.InJSON(inputField, one.tool.Input)
		one.findings, one.checked = few(found), err == nil
		one.shown = readable(one.tool.Input)
		one.content = a.describe(one.shown)
		one.content.Preview = nil // without redaction there is no preview
		if cleaned, err := leaks.RedactJSON(one.tool.Input); err == nil {
			preview := leaks.Preview(readable(cleaned))
			one.content.Preview = &preview
		}
	case result:
		one.effects = a.ranEffects(*one.tool)
		one.search(resultField, one.texts[0])
		one.shown = one.texts[0]
		one.countCleaned()
		if hasUnknownOrigin(*one.tool, one.effects) {
			one.labels = []string{"untrusted_content"}
		}
		if showsFiles(*one.tool) {
			one.labels = union(one.labels, a.now.analyser.LabelsIn(one.texts[0], *placed(*one.tool).Cwd))
		}
	case message:
		for _, text := range one.texts {
			one.search(textField, text)
		}
		shown := strings.Join(one.texts, "\n")
		for _, file := range one.files {
			before := len(one.findings)
			one.search(textField, file.Text)
			for i := range one.findings[before:] {
				one.findings[before+i].Location = nil // it counts in the file
			}
			one.effects = append(one.effects, a.now.mentioned(file.FileName)...)
			one.labels = union(one.labels, a.now.sensitivity(file.Label, file.LabelIDs))
			if shown == "" {
				shown = file.Text
			}
			if shown == "" {
				shown = file.FileName
			}
		}
		one.findings = few(one.findings)
		one.labels = union(one.labels, readLabels(one.effects))
		if len(one.effects) > maxEffects {
			one.effects = one.effects[:maxEffects] // the labels of the others count
		}
		one.shown = shown
		one.countCleaned()
	}
	if one.content == nil && !one.old {
		one.content = a.describe(one.shown)
	}
}

// countCleaned says how many findings go away when a text is cleaned.
func (u *unit) countCleaned() {
	if len(u.findings) == 0 || !u.checked {
		return
	}
	clean := func(text string) bool { return leaks.Redact(text) == text }
	if slices.ContainsFunc(u.texts, func(text string) bool { return !clean(text) }) ||
		slices.ContainsFunc(u.files, func(file vendor.Part) bool { return !clean(file.Text) }) {
		u.cleans = new(int64(len(u.findings)))
	}
}

// complete joins what was found here and by the server. After it, a decision only has
// to ask the policies.
func (a *asking) complete() {
	for _, one := range a.units {
		if one.kind != call {
			continue
		}
		if one.more = a.now.fromServer(one.seen.Effects); one.tool.Kind == "file_write" {
			one.more = nil // writing a program does not run it
		}
		one.all = a.now.withSources(*one.tool, slices.Concat(one.effects, one.more))
		one.sameEffects = true
		if len(one.findings) == 0 {
			continue
		}
		// The event holds only the effects of the first version. When the cleaned one does
		// something else, nobody can ask the same questions again.
		if input := cleanedInput(one.tool.Input); input != nil {
			tool := *one.tool
			tool.Input = input
			one.cleaned, one.cleanedEffects = true, a.now.withSources(tool, slices.Concat(a.effectsOf(tool), one.more))
			if one.sameEffects = slices.EqualFunc(one.all, one.cleanedEffects, sameEffect); one.sameEffects {
				one.cleans = new(int64(len(one.findings)))
			}
		}
	}
}

// search looks for secrets in a text, piece by piece.
func (u *unit) search(field, text string) {
	for start := 0; ; {
		end := min(start+pieceSize, len(text))
		for end < len(text) && !utf8.RuneStart(text[end]) {
			end--
		}
		value, err := json.Marshal(text[start:end], jsontext.AllowInvalidUTF8(true))
		if err != nil {
			u.checked = false
			return
		}
		found, err := leaks.InJSON(field, value)
		if err != nil {
			u.checked = false
			return
		}
		if start > 0 {
			for i := range found {
				found[i].Location = nil // it counts in the piece
			}
		}
		if u.findings = few(append(u.findings, found...)); end == len(text) {
			return
		}
		for start = end - pieceShared; !utf8.RuneStart(text[start]); {
			start--
		}
	}
}

// few keeps an event small. One finding of each category and severity always stays.
func few(findings []contracts.Finding) []contracts.Finding {
	if len(findings) <= maxFindings {
		return findings
	}
	kept := slices.Clone(findings[:maxFindings-50])
	known := map[string]bool{}
	for _, one := range kept {
		known[one.Category+one.Severity] = true
	}
	for _, one := range findings[len(kept):] {
		if name := one.Category + one.Severity; !known[name] {
			known[name] = true
			kept = append(kept, one)
		}
	}
	return kept
}

// describe says what a text is without holding it.
func (c *Core) describe(text string) *contracts.EventContent {
	mac := hmac.New(sha256.New, c.secret)
	mac.Write([]byte(text))
	start := text
	if len(start) > previewSize {
		start = strings.ToValidUTF8(start[:previewSize], "")
	}
	preview := leaks.Preview(start)
	return &contracts.EventContent{
		Fingerprint: fmt.Sprintf("hmac-sha256:%x", mac.Sum(nil)), Length: int64(utf8.RuneCountInString(text)), Preview: &preview,
	}
}

// question is one request to the detectors of the server.
type question struct {
	parts []contracts.DetectPart
	of    []*unit // of each part
	size  int
}

// mayAsk says whether the company wants the detectors to look at content.
func (r *rules) mayAsk() bool { return r.settings.AskDetectors == nil || *r.settings.AskDetectors }

func (a *asking) unlooked() {
	for _, one := range a.units {
		one.seen.Complete = false
	}
}

// detect asks the server about everything that is new. Nothing is locked and no
// connection to the database is held.
func (a *asking) detect(ctx context.Context) {
	if !a.now.mayAsk() {
		return
	}
	// A very long conversation needs many questions. What has no answer by then counts
	// as not checked.
	ctx, cancel := context.WithTimeout(ctx, a.within(2*max(a.timeout(), defaultTime), a.connector.Pace.DetectBy))
	defer cancel()
	var all questions
	for _, one := range a.units {
		switch one.kind {
		case message:
			if slices.Contains(decision.LabelsOf(one.findings), "secret") {
				continue // it stops here anyway
			}
			for _, text := range one.texts {
				all.add(one, textField, text)
			}
			for i, file := range one.files {
				all.add(one, "/files/"+strconv.Itoa(i), file.Text)
			}
		case result:
			// The decision reads the labels again. Here they only save a question.
			if len(without([]string{"confidential", "personal_data"}, a.first.labels)) > 0 && slices.ContainsFunc(one.effects, bringsContent) {
				all.add(one, resultField, one.texts[0])
			}
		case call:
			// Effects do not say to which part they belong, so each call has its own question.
			if a.tooMany {
				continue
			}
			if parts := partsOf(*one.tool, one.effects); len(parts) > 0 {
				all.list = append(all.list, a.aboutCall(one, parts))
			}
		}
	}
	a.sendAll(ctx, all.list, a.timeout(), 1) // what has no answer counts as not checked
	a.waitForOrders(ctx)
}

// questions collects texts for the detectors, many in one question.
type questions struct {
	list []*question
	open *question
}

func (q *questions) add(one *unit, field, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if len(text) > maxPart {
		text, one.seen.Complete = strings.ToValidUTF8(text[:maxPart], ""), false
	}
	if len(one.findings) > 0 { // otherwise there is nothing to take out
		text = leaks.Redact(text)
	}
	part := partFrom("/"+strconv.Itoa(one.index)+field, "text", text)
	size := sizeOf(part)
	if q.open == nil || len(q.open.parts) == maxParts || q.open.size+size > maxRequest {
		q.open = &question{}
		q.list = append(q.list, q.open)
	}
	q.open.parts, q.open.of, q.open.size = append(q.open.parts, part), append(q.open.of, one), q.open.size+size
}

// sendAll sends the questions and hands out the answers. It returns why some have none.
// An answer that is not complete is asked for again, up to this many tries.
func (a *asking) sendAll(ctx context.Context, all []*question, timeout time.Duration, tries int) []error {
	var work sync.WaitGroup
	places := make(chan struct{}, maxAsking)
	answers, problems := make([]contracts.DetectAnswer, len(all)), make([]error, len(all))
	for i, one := range all {
		work.Go(func() {
			select {
			case places <- struct{}{}:
			case <-ctx.Done():
				problems[i] = ctx.Err()
				return // the empty answer is not complete
			}
			defer func() { <-places }()
			seen, err := a.server.Look(ctx, a.tenant, a.who.DeviceID, timeout, one.parts)
			for range tries - 1 {
				if err == nil && seen.Complete || ctx.Err() != nil {
					break
				}
				select {
				case <-time.After(pastPause):
				case <-ctx.Done():
				}
				seen, err = a.server.Look(ctx, a.tenant, a.who.DeviceID, timeout, one.parts)
			}
			if err != nil {
				a.log.Warn("the detectors did not answer", "company", a.tenant, "error", err)
				seen, problems[i] = contracts.DetectAnswer{}, err
			}
			answers[i] = seen
		})
	}
	work.Wait()
	for i, one := range all {
		a.give(one, answers[i])
	}
	return problems
}

func sizeOf(part contracts.DetectPart) int {
	data, _ := json.Marshal(part, jsontext.AllowInvalidUTF8(true))
	return len(data) + 1
}

func (a *asking) timeout() time.Duration {
	return time.Duration(a.now.settings.DetectorTimeoutMS) * time.Millisecond
}

func (a *asking) aboutCall(one *unit, parts []contracts.DetectPart) *question {
	made := &question{}
	for _, part := range parts {
		text := part.Text
		if len(text) > maxPart {
			text, one.seen.Complete = strings.ToValidUTF8(text[:maxPart], ""), false
		}
		part.Text = leaks.Redact(text)
		size := sizeOf(part)
		if len(made.parts) == maxParts || made.size+size > maxRequest {
			one.seen.Complete = false
			break
		}
		made.parts, made.of, made.size = append(made.parts, part), append(made.of, one), made.size+size
	}
	return made
}

// give hands the findings to the units that they are about.
func (a *asking) give(asked *question, seen contracts.DetectAnswer) {
	for _, one := range asked.of {
		one.seen.Complete = one.seen.Complete && seen.Complete
	}
	if len(asked.of) > 0 && asked.of[0].kind == call {
		one := asked.of[0]
		for i := range seen.Findings {
			seen.Findings[i].Location = nil // the part can be code inside of the input, or have been cleaned
		}
		one.seen.Findings, one.seen.Effects = few(seen.Findings), seen.Effects
		return
	}
	for _, finding := range seen.Findings {
		about := asked.of
		if place := finding.Location; place != nil {
			at := slices.IndexFunc(asked.parts, func(part contracts.DetectPart) bool { return part.Field == place.Field })
			if at >= 0 {
				about = asked.of[at : at+1]
				_, field, _ := strings.Cut(place.Field[1:], "/")
				finding.Location = &contracts.Location{Field: "/" + field, Start: place.Start, Length: place.Length}
				// The place counts in the cleaned text, and an attachment has no field in an event.
				if len(about[0].findings) > 0 || "/"+field != textField && "/"+field != resultField {
					finding.Location = nil
				}
			} else {
				finding.Location = nil
			}
		}
		var last *unit
		for _, one := range about { // a finding without a place can be about each of them
			if one == last {
				continue
			}
			last = one
			copied := finding
			if len(about) > 1 {
				copied.FindingID, _ = ids.New("fnd")
			}
			one.seen.Findings = append(one.seen.Findings, copied)
		}
	}
	for _, one := range asked.of {
		one.seen.Findings = few(one.seen.Findings)
	}
}

// errEvent means that an event breaks the contract.
var errEvent = errors.New("an event cannot be written")
