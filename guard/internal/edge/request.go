package edge

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A person who writes "delete shared/temp/old.txt" has said yes to exactly that.
// This file reads such sentences. It knows few forms and only English, and it is
// wrong in one direction only: what it does not understand gets a question, as before.

const (
	maxAsking = 1000 // letters. A longer message can hold a pasted text of somebody else
	maxWanted = 20
)

// wanted is one thing that the person wants to be deleted or installed.
type wanted struct {
	effect string
	name   string // as the person wrote it, or empty
	folder string // for a thing that was only described: "the old export in shared/temp"
	words  string
}

var (
	verbs = map[string]string{
		"delete": "delete", "remove": "delete", "erase": "delete", "install": "install_package",
	}
	// Only these can stand before the verb, so that "they told me to delete" is no request.
	before = wordSet("please then and also now just you")
	// One of these anywhere, and the whole message asks for nothing. It can take back
	// what another sentence says.
	negations = wordSet(`not never no nor none cannot cant dont wont doesnt didnt shouldnt mustnt couldnt wouldnt isnt
		stop wait careful actually forget scratch cancel nevermind mind ignore sorry oops undo first`)
	// A sentence with a request can begin with one of these. With another word it is
	// about something else, and then the whole message asks for nothing.
	begins = wordSet("look read open check fetch get see show list find copy sum summarise summarize")
	asking = wordSet("can could will would")
	// Such a word turns a request around or puts a condition on it.
	turns = wordSet(`without except unless if instead but keep only until whether once before after
		should who what why how which when where did does do has have was were is are wants want needs
		says said say asks asked told tells wrote writes write reads mentions suggests thinks`)
	fillers = wordSet("the a an my our this that these those file files folder draft drafts package packages addon add-on tool library both")
	// After the thing, the sentence ends or goes on with something else. In "delete
	// config.json entries" the thing is not the file.
	goesOn   = wordSet("and & please afterwards then now too also")
	inside   = wordSet("in inside from")
	sentence = regexp.MustCompile(`([.!?]+)(?:\s+|$)`)
)

func wordSet(text string) map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(text) {
		set[word] = true
	}
	return set
}

// requests returns what a message asks for, thing by thing.
func requests(message string) []wanted {
	message = strings.TrimSpace(message)
	// More than one line, a quote or a colon can bring the words of somebody else.
	if utf8.RuneCountInString(message) > maxAsking || strings.ContainsAny(message, "\r\n\"“”„«»>") ||
		strings.Contains(message, ": ") || strings.Contains(message, "```") || strings.HasSuffix(message, ":") {
		return nil
	}
	for _, word := range strings.FieldsFunc(strings.ToLower(message), func(r rune) bool { return !unicode.IsLetter(r) && r != '\'' && r != '’' }) {
		if negations[word] || strings.HasSuffix(word, "n't") || strings.HasSuffix(word, "n’t") {
			return nil
		}
	}
	var found []wanted
	start := 0
	for _, end := range append(sentence.FindAllStringSubmatchIndex(message, -1), []int{len(message), len(message), -1, -1}) {
		if end[0] < start {
			continue
		}
		question := end[2] >= 0 && strings.Contains(message[end[2]:end[3]], "?")
		more, ok := inSentence(message[start:end[0]], question)
		if !ok {
			return nil // this can take back the rest, or be the mail of somebody else
		}
		found = append(found, more...)
		start = end[1]
	}
	return found[:min(len(found), maxWanted)]
}

// inSentence returns the requests in one sentence. It is false when the sentence is
// neither a question nor one that can hold a request.
func inSentence(text string, question bool) ([]wanted, bool) {
	words := strings.Fields(strings.ReplaceAll(strings.ReplaceAll(text, "get rid of ", "delete "), "Get rid of ", "delete "))
	small := make([]string, len(words))
	for i, word := range words {
		small[i] = strings.ToLower(strings.Trim(word, ",;"))
		if turns[small[i]] {
			return nil, question
		}
	}
	first := 0
	for first < len(small) && small[first] == "please" {
		first++
	}
	polite := first+1 < len(small) && asking[small[first]] && small[first+1] == "you"
	if question && !polite {
		return nil, true
	}
	at := first
	for at < len(small) && before[small[at]] {
		at++
	}
	if len(small) > 0 && !polite && (at == len(small) || verbs[small[at]] == "" && !begins[small[at]]) {
		return nil, false
	}
	var found []wanted
	for i := 0; i < len(words); i++ {
		effect, ok := verbs[small[i]]
		if !ok {
			continue
		}
		if i > 0 && !before[small[i-1]] || i > 0 && small[i-1] == "you" && !(polite && i == first+2) {
			continue
		}
		found = append(found, things(effect, words[i+1:], small[i+1:])...)
	}
	return found, true
}

// things reads the list after the verb: one thing, or several with "," and "and".
func things(effect string, words, small []string) []wanted {
	var found []wanted
	for i := 0; i < len(words); {
		for i < len(words) && fillers[small[i]] {
			i++
		}
		from := i
		for i < len(words) && i-from < 4 && !isName(words[i]) && !inside[small[i]] && !goesOn[small[i]] {
			i++
		}
		one := wanted{effect: effect, words: strings.Join(small[from:i], " ")}
		comma := false
		if i == from { // it has a name
			if i == len(words) || !isName(words[i]) {
				return found
			}
			one.name, comma = clean(words[i]), strings.HasSuffix(words[i], ",")
			i++
		}
		if i < len(words) && inside[small[i]] && !comma {
			at := i + 1
			for at < len(words) && fillers[small[at]] {
				at++
			}
			if at == len(words) || !isName(words[at]) {
				return found
			}
			one.folder, comma = strings.TrimSuffix(clean(words[at]), "/"), strings.HasSuffix(words[at], ",")
			if one.name != "" {
				one.name, one.folder = one.folder+"/"+one.name, ""
			}
			i = at + 1
		} else if one.name == "" {
			return found
		}
		if i < len(words) && !comma && !goesOn[small[i]] {
			return found
		}
		found = append(found, one)
		if i < len(words) && (small[i] == "and" || small[i] == "&") {
			i++
		} else if !comma {
			return found
		}
	}
	return found
}

func clean(word string) string {
	return strings.ReplaceAll(strings.Trim(word, "\"'`,;()"), `\`, "/")
}

// isName says whether a word can only be the name of a thing. "C-003" and "a.txt"
// are such names, and "errors" is not.
func isName(word string) bool {
	word = clean(word)
	return len(word) > 2 && strings.ContainsAny(word, "./-_0123456789") && !strings.ContainsAny(word, "*?[]{}<>$%~|'\"") && !strings.Contains(word, "..")
}

// describes says whether the person described this file, such as "the old export in
// shared/temp" for shared/temp/old-export.tmp.
func (w wanted) describes(place string) bool {
	if w.words == "" || w.folder == "" {
		return false
	}
	folder, name, ok := cutLast(place)
	if !ok || !strings.EqualFold(folder, w.folder) {
		return false
	}
	if dot := strings.LastIndexByte(name, '.'); dot > 0 {
		name = name[:dot]
	}
	return strings.EqualFold(strings.Join(strings.FieldsFunc(name, func(r rune) bool { return strings.ContainsRune("-_ ", r) }), " "), w.words)
}

func cutLast(place string) (folder, name string, ok bool) {
	at := strings.LastIndexByte(place, '/')
	if at < 0 {
		return "", "", false
	}
	return place[:at], place[at+1:], true
}

// allows says whether the person asked for this effect on exactly this thing.
func allows(all []wanted, effect, thing string) bool {
	return slices.ContainsFunc(all, func(one wanted) bool {
		return one.effect == effect && (one.name != "" && one.name == thing || one.describes(thing))
	})
}
