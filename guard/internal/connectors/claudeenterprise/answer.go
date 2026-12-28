// Package claudeenterprise connects Pharos to the Claude apps of a company. The
// cloud of the vendor asks before each model call, each tool call and each upload.
// This package checks who asks, reads the question and writes the answer. It never
// decides. The facts it relies on are in docs/connectors.md, section 7.
package claudeenterprise

import (
	"encoding/json/v2"
	"regexp"
	"strings"
	"unicode"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// ID is the name of this connector.
const ID = "claude_enterprise"

// Abilities is what the hook lets Pharos do. It comes from the vendor's pages, and
// nobody has tested it with a real account. The admin chooses at the vendor what
// happens when Pharos fails.
var Abilities = contracts.AbilitySet{
	SeesPrompt: "yes", CanBlockPrompt: "yes", CanBlockToolCall: "yes", CanRewriteToolCall: "no",
	CanAskUser: "no", SeesToolResult: "yes", CanRewriteToolResult: "no",
	CoversAllTools: "no", StrictOnFailure: "unknown", UserCannotDisable: "yes",
}

const (
	maxReason    = 500
	maxReference = 50
)

type answer struct {
	Action    string `json:"action"`
	Reason    string `json:"deny_reason,omitzero"`
	Reference string `json:"reference_id,omitzero"`
}

// Allow lets the request go on. Unlike other agents, this vendor counts silence
// as a failure, so the word has to be said.
func Allow() []byte { return answer{Action: "allow"}.print() }

// Deny stops the request. The person reads the reason, and the admins of the
// company see the reference.
func Deny(reason, reference string) []byte {
	reason = cut(strings.TrimSpace(strings.ToValidUTF8(reason, "\uFFFD")))
	if reason == "" {
		reason = "Pharos stopped this request."
	}
	reference = notInReference.ReplaceAllString(reference, "")
	return answer{"deny", reason, reference[:min(len(reference), maxReference)]}.print()
}

var notInReference = regexp.MustCompile(`[^A-Za-z0-9._:/-]`)

func (a answer) print() []byte {
	data, err := json.Marshal(a)
	if err != nil { // three texts in valid UTF-8 can always be written
		return []byte(`{"action":"deny","deny_reason":"Pharos stopped this request."}`)
	}
	return data
}

// cut returns the start of a text. A letter outside of the first 65,536 counts
// twice, as in JavaScript, because the vendor does not say how it counts.
func cut(text string) string {
	runes, length := []rune(text), 0
	for i, one := range runes {
		if length++; one > 0xFFFF {
			length++
		}
		if length <= maxReason {
			continue
		}
		// A sign that belongs to the letter before it, such as a vowel in Hindi,
		// goes together with this letter.
		for end := i; end > 0; end-- {
			if !joins(runes[end]) && !holds(runes[end-1]) {
				return string(runes[:end])
			}
		}
		return string(runes[:i])
	}
	return text
}

const joiner = '\u200d'

func joins(r rune) bool {
	return unicode.Is(unicode.M, r) || r == joiner || r >= 0x1F3FB && r <= 0x1F3FF // the colour of a hand
}

// holds says whether the next letter is drawn together with this one.
func holds(r rune) bool { return r == joiner || r == '\u094d' }

// HowToGoOn returns the last sentence of a reason. A denied message comes again
// with every later one, so just writing the next message does not help.
func HowToGoOn(product string) string {
	switch product {
	case "claude_code", "cowork":
		return "To go on, start a new session."
	}
	return "To go on, edit your message or start a new conversation."
}
