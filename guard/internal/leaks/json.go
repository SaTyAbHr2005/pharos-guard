package leaks

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
)

const (
	maxSize     = 1 << 20
	maxDepth    = 64
	maxFindings = 1000
	maxField    = 1024 // the longest location in the contract
)

// group is an object or an array on the way to a string.
type group struct {
	parent *group
	step   string // its name or number inside the parent
	hidden bool   // a name on the way holds a secret
}

// piece is one string of a JSON value: a value, or the name of one. It can also
// be a number that is a password.
type piece struct {
	start, end int    // in the JSON, with the quotes
	text       string // for a number, its spelling
	number     bool
	isName     bool
	in         *group
	inside     bool   // step belongs to the pointer
	step       string // its name or number in the group
	hidden     bool   // its own name holds a secret
	found      []span
}

// InJSON returns a finding for every secret in the strings and names of a JSON
// value. field is the JSON Pointer of the value inside the action.
//
// A secret inside a name is reported at the object that holds the name, with
// the position inside the name. The location is null when the pointer itself
// would show a secret or is too long for the contract.
func InJSON(field string, value jsontext.Value) ([]contracts.Finding, error) {
	pieces, err := scan(value)
	if err != nil {
		return nil, err
	}
	findings := []contracts.Finding{}
	for _, p := range pieces {
		if len(p.found) == 0 {
			continue
		}
		pointer, shown := p.pointer(field)
		for i, m := range matches(p.text, p.found) {
			if len(findings) == maxFindings {
				return findings, nil
			}
			id, err := ids.New("fnd")
			if err != nil {
				return nil, fmt.Errorf("make a finding ID: %w", err)
			}
			finding := contracts.Finding{FindingID: id, Detector: "secret_patterns", DetectorVersion: "0.1.0",
				Category: "secret", Severity: m.Severity, Confidence: m.Confidence, Note: m.Note}
			secret := p.text[p.found[i].start:p.found[i].end]
			if shown && (len(secret) <= 3 || !strings.Contains(pointer, escape(secret))) {
				finding.Location = &contracts.Location{Field: pointer, Start: int64(m.Start), Length: int64(m.Length)}
			}
			findings = append(findings, finding)
		}
	}
	return findings, nil
}

// RedactJSON returns the value with every secret replaced. A number that is a
// password becomes the text [SECRET]. Everything else
// keeps its exact spelling and order. It is an error when the result would be
// larger than InJSON accepts.
func RedactJSON(value jsontext.Value) (jsontext.Value, error) {
	value = value.Clone()
	for range maxPasses {
		pieces, err := scan(value)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(pieces, func(p piece) bool { return len(p.found) > 0 }) {
			return value, nil
		}
		if value, err = rewrite(value, pieces); err != nil {
			return nil, err
		}
	}
	return nil, errors.New("the value still looks like it holds a secret after redaction")
}

func rewrite(value jsontext.Value, pieces []piece) (jsontext.Value, error) {
	type key struct {
		in   *group
		name string
	}
	used, next := map[key]bool{}, map[key]int{}
	for _, p := range pieces {
		if p.isName && len(p.found) == 0 {
			used[key{p.in, p.text}] = true
		}
	}
	var out jsontext.Value
	last := 0
	for _, p := range pieces {
		if len(p.found) == 0 {
			continue
		}
		text := replace(p.text, p.found)
		if p.isName {
			base, at := key{p.in, text}, strings.LastIndex(text, mark)
			for used[key{p.in, text}] {
				next[base]++
				text = base.name[:at] + "[SECRET " + strconv.Itoa(next[base]+1) + "]" + base.name[at+len(mark):]
			}
			used[key{p.in, text}] = true
		}
		out = append(out, value[last:p.start]...)
		var err error
		if out, err = jsontext.AppendQuote(out, text); err != nil {
			return nil, errors.New("a redacted string cannot be written as JSON")
		}
		last = p.end
	}
	return append(out, value[last:]...), nil
}

// scan reads a JSON value and searches every string in it.
func scan(value jsontext.Value) ([]piece, error) {
	if len(value) > maxSize {
		return nil, fmt.Errorf("the value is larger than %d bytes", maxSize)
	}
	pieces, err := read(value)
	if err != nil {
		return nil, err
	}
	for i := range pieces {
		pieces[i].found = merge(pieces[i].found)
	}
	return pieces, nil
}

// level is what the reader knows about the object or array it is in.
type level struct {
	*group
	name   string // of the value that comes next, or of the whole array
	array  bool
	count  int
	secret bool   // the name just read holds a secret
	before string // the string just before in an array
	inKey  bool   // inside a private key that is split over the array
	pair   string // the text of "name" or "key" in this object
	held   int    // where the text of "value" is in the pieces, plus one
}

func read(value jsontext.Value) ([]piece, error) {
	decoder := jsontext.NewDecoder(bytes.NewReader(value))
	bad := func() error { return fmt.Errorf("not strict JSON at byte %d", decoder.InputOffset()) }
	var pieces []piece
	var seen programs
	stack := []level{{group: &group{}}}
	for {
		top := &stack[len(stack)-1]
		switch next := decoder.PeekKind(); next {
		case '{', '[':
			if _, err := decoder.ReadToken(); err != nil {
				return nil, bad()
			}
			if decoder.StackDepth() > maxDepth {
				return nil, fmt.Errorf("the value has more than %d levels", maxDepth)
			}
			inner := level{group: top.group, array: next == '['}
			if len(stack) > 1 {
				inner.group = &group{top.group, top.step(), top.hidden || top.secret}
			}
			if inner.array {
				inner.name = top.name
			}
			top.before = ""
			top.count++
			stack = append(stack, inner)
			continue
		case '}', ']':
			if _, err := decoder.ReadToken(); err != nil {
				return nil, bad()
			}
			stack = stack[:len(stack)-1]
		case '"', '0':
			// ReadValue keeps the exact spelling, which gives the position.
			raw, err := decoder.ReadValue()
			if err != nil {
				return nil, bad()
			}
			end := int(decoder.InputOffset())
			p := piece{start: end - len(raw), end: end, text: string(raw), number: next == '0', in: top.group}
			if !p.number {
				text, err := jsontext.AppendUnquote(nil, raw)
				if err != nil {
					return nil, bad()
				}
				p.text = string(text)
				p.found = search(p.text)
			}
			holder, length := decoder.StackIndex(decoder.StackDepth())
			if holder == '{' && length%2 == 1 {
				p.isName = true
				top.name, top.secret = p.text, len(p.found) > 0
				pieces = append(pieces, p)
				continue
			}
			p.inside, p.step, p.hidden = len(stack) > 1, top.step(), top.secret
			p.named(top.name)
			held := false
			if holder == '{' {
				// {"name": "DB_PASSWORD", "value": "x"}, in any order
				switch strings.ToLower(top.name) {
				case "name", "key":
					top.pair = p.text
					if top.held > 0 {
						pieces[top.held-1].named(top.pair)
					}
				case "value":
					p.named(top.pair)
					held = true
				}
			}
			if top.array && !p.number {
				p.found = append(p.found, top.neighbours(p.text, seen)...)
			}
			if !p.number {
				seen.see(p.text)
			}
			if len(p.found) > 0 || held {
				pieces = append(pieces, p)
			}
			if held {
				top.held = len(pieces)
			}
			top.before = p.text
			top.count++
		default:
			if _, err := decoder.ReadToken(); err != nil {
				return nil, bad()
			}
			top.before = ""
			top.count++
		}
		if len(stack) == 1 {
			if _, err := decoder.ReadToken(); err != io.EOF {
				return nil, errors.New("more than one JSON value")
			}
			return pieces, nil
		}
	}
}

func (l *level) step() string {
	if l.array {
		return strconv.Itoa(l.count)
	}
	return l.name
}

// named looks at the piece together with a name.
func (p *piece) named(name string) {
	if p.number {
		// Shorter numbers are counts and lengths.
		whole, _, _ := strings.Cut(strings.TrimPrefix(p.text, "-"), ".")
		if len(whole) < 4 {
			return
		}
		if what, ok := secretName(tail(name)); ok && what.note == "Password" {
			p.found = append(p.found, span{0, len(p.text), what})
		}
		return
	}
	if isCookie(name) {
		p.found, _ = cookies(p.text, 0, p.found)
	}
	if s, ok := byName(name, p.text); ok {
		p.found = append(p.found, s)
	}
}

// tail keeps the end of a name. A list can have thousands of strings under one
// very long name.
func tail(name string) string { return name[max(0, len(name)-4*maxName):] }

// byName looks at a string together with its name, because {"password": "x"}
// is harmless without the name.
func byName(name, text string) (span, bool) {
	name = tail(name)
	what, ok := secretName(name)
	if !ok {
		return span{}, false
	}
	skip := len(scheme.FindString(text[:min(len(text), 64)]))
	v := value{skip, len(text), true, skip > 0}
	return span{v.start, v.end, what}, isSecret(name, text, v)
}

// neighbours finds a secret that is only visible next to the string before it.
func (l *level) neighbours(text string, seen programs) []span {
	var found []span
	if l.inKey {
		end, closed := keyBlockEnd(text)
		l.inKey = !closed
		if end > 0 {
			found = append(found, span{0, end, privateKey})
		}
	}
	if start := keyHeader(text); start >= 0 {
		if _, closed := keyBlockEnd(text[start:]); !closed {
			l.inKey = true
		}
	}
	if o, ok := secretOption(text, seen); ok && o.glued > 0 {
		if from, ok := o.secretIn(text[o.glued:], true); ok {
			found = append(found, span{o.glued + from, len(text), o.kind})
		}
	}
	if name := strings.TrimRight(l.before, "=: "); name != l.before && !strings.ContainsAny(name, "=: ") {
		if s, ok := byName(name, text); ok { // ["password=", "x"]
			found = append(found, s)
		}
	} else if o, ok := secretOption(l.before, seen); ok && o.glued == 0 && !strings.Contains(l.before, " ") {
		if from, ok := o.secretIn(text, !strings.HasPrefix(text, "--")); ok {
			found = append(found, span{from, len(text), o.kind})
		}
	}
	return found
}

func escape(step string) string {
	return strings.ReplaceAll(strings.ReplaceAll(step, "~", "~0"), "/", "~1")
}

// pointer returns the JSON Pointer of the string, and whether it may be shown.
func (p *piece) pointer(field string) (string, bool) {
	if p.hidden || p.in.hidden {
		return "", false
	}
	path := ""
	if p.inside {
		path = "/" + escape(p.step)
	}
	for g := p.in; g.parent != nil; g = g.parent {
		// Long names must not be copied again for every finding.
		if len(path) > maxField*utf8.UTFMax {
			return "", false
		}
		path = "/" + escape(g.step) + path
	}
	path = field + path
	return path, utf8.RuneCountInString(path) <= maxField && len(search(path)) == 0
}
