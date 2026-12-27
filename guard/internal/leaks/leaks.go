// Package leaks finds common secrets in text and replaces them.
package leaks

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	mark        = "[SECRET]"
	maxPreview  = 500
	maxPasses   = 8
	replacement = "\uFFFD"
)

// Redacted names can carry a number, so that two of them stay different.
var marks = regexp.MustCompile(`\[SECRET(?: \d+)?\]`)

// Match is one secret in a text. It says where, and never holds the secret.
type Match struct {
	Start, Length int // in Unicode code points
	Note          string
	Severity      string
	Confidence    float64
}

// kind describes a secret without its value.
type kind struct {
	note, severity string
	confidence     float64
}

// span is a secret between two byte positions.
type span struct {
	start, end int
	kind
}

// Find returns the secrets in a text, in order and without overlaps.
func Find(text string) []Match { return matches(text, search(text)) }

// Redact replaces every secret with [SECRET].
func Redact(text string) string {
	for range maxPasses {
		found := search(text)
		if len(found) == 0 {
			return text
		}
		text = replace(text, found)
	}
	// Each pass can join two harmless parts into something that looks like a
	// secret. Text that never settles is hidden completely.
	if len(search(text)) > 0 {
		return mark
	}
	return text
}

// RedactAnyCase also finds a key whose upper and lower case was changed, as in
// the fixed spelling of a path.
func RedactAnyCase(text string) string {
	text = Redact(text)
	lower := strings.ToLower(text)
	var found []span
	for _, f := range formats {
		f.prefix = strings.ToLower(f.prefix)
		inside := f.inside
		f.inside = func(c byte) bool { return inside(c) || c >= 'a' && c <= 'z' && inside(c-'a'+'A') }
		found = f.find(lower, found)
	}
	if len(found) > 0 && len(lower) != len(text) { // some letters have another length in lower case
		text = lower
	}
	return replace(text, merge(found))
}

// Preview redacts first and then cuts to at most 500 code points. It also hides
// the personal data that a fixed form shows.
func Preview(text string) string {
	// Cleaning comes first, because a changed character can end a secret in
	// another place. It never makes the text shorter.
	text = Redact(printable(text))
	// Hiding makes the text shorter, so a longer start is read than is shown.
	if start := first(text, 4*maxPreview); len(start) < len(text) {
		text = start[:max(strings.LastIndexAny(start, " \n"), len(start)/2)]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	return first(hidePersonal(text), maxPreview)
}

// first returns at most so many code points from the start of a text.
func first(text string, most int) string {
	for i := range text {
		if most == 0 {
			return text[:i]
		}
		most--
	}
	return text
}

// printable replaces what a terminal or a page could act on instead of showing.
func printable(text string) string {
	var out strings.Builder
	out.Grow(len(text))
	for _, r := range text { // broken UTF-8 arrives here as U+FFFD
		switch {
		case r == '\n' || r == '\t':
			out.WriteRune(r)
		case r < ' ', r >= 0x7F && r <= 0x9F, r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
			out.WriteString(replacement)
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

func matches(text string, found []span) []Match {
	var out []Match
	runes, last := 0, 0
	for _, s := range found {
		runes += utf8.RuneCountInString(text[last:s.start])
		length := utf8.RuneCountInString(text[s.start:s.end])
		out = append(out, Match{runes, length, s.note, s.severity, s.confidence})
		runes, last = runes+length, s.end
	}
	return out
}

func replace(text string, found []span) string {
	var out strings.Builder
	last := 0
	for _, s := range found {
		out.WriteString(text[last:s.start])
		out.WriteString(mark)
		last = s.end
	}
	out.WriteString(text[last:])
	return out.String()
}

var ranks = map[string]int{"low": 0, "medium": 1, "high": 2, "critical": 3}

// merge sorts the spans and joins those that overlap. The joined one keeps the
// more severe kind.
func merge(found []span) []span {
	slices.SortStableFunc(found, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	var out []span
	for _, s := range found {
		if len(out) == 0 || s.start >= out[len(out)-1].end {
			out = append(out, s)
			continue
		}
		last := &out[len(out)-1]
		last.end = max(last.end, s.end)
		if c := cmp.Compare(ranks[s.severity], ranks[last.severity]); c > 0 || c == 0 && s.confidence > last.confidence {
			last.kind = s.kind
		}
	}
	return out
}
