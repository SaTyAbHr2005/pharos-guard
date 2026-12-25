// Package words holds every text for a person, in one file for each language.
// The policies and the engine say everything in English. After the decision,
// this package finds the same text in the language of the person.
package words

import (
	"cmp"
	"embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// English is the language that counts. Every other file has the same parts.
const English = "en"

// The most characters of each part. Together with two spaces they are 500.
const (
	maxWhat = 160
	maxWhy  = 170
	maxNext = 168
)

//go:embed *.json
var files embed.FS

type file struct {
	Language string           `json:"language"`
	Name     string           `json:"name"`
	Reviewed bool             `json:"reviewed"`
	Policies map[string]entry `json:"policies"`
	Fixed    map[string]entry `json:"fixed"`
	// One sentence for each finding category.
	Found map[string]string `json:"found"`
	More  Others            `json:"more"`
}

// entry is one message. Alone replaces Next when nobody can approve.
type entry struct {
	What  string  `json:"what"`
	Why   string  `json:"why"`
	Next  string  `json:"next"`
	Alone *string `json:"alone"`
}

// Others are short texts that are no message.
type Others struct {
	Cleaned   string `json:"cleaned"`
	Requested string `json:"requested"` // stands before the address of an approval
	Confirm   string `json:"confirm"`   // the same when the person alone has to say yes
}

func (e entry) message() contracts.Message {
	return contracts.Message{What: e.What, Why: e.Why, Next: e.Next}
}

func (e entry) alone() string {
	if e.Alone == nil {
		return ""
	}
	return *e.Alone
}

func (e entry) same(other entry) bool {
	return e.message() == other.message() && e.alone() == other.alone()
}

// order says which finding is named when an action has more than one.
var order = []string{
	"secret", "personal_data", "confidential_data", "data_leaving", "destructive", "hidden_code",
	"persistence_or_privilege", "package_risk", "resource_abuse", "internal_network", "injected_instructions",
}

// These texts never name a finding. They are about the answer of a tool, about
// the agent, or about Pharos itself.
var plain = []string{
	"result.no_secrets", "secret_in_result", "unchecked_result", "changed_command", "old_agent", "approval_rejected", "stopped",
	"self_protection", "degraded_deny", "degraded_notice", "not_running_deny", "not_running_notice",
}

// These texts already say what the finding would say.
var said = map[string]string{
	"prompt.no_secrets":       "secret",
	"secret_in_message":       "secret",
	"package.suspicious":      "package_risk",
	"flow.risky_after_orders": "injected_instructions",
}

// place is where a name goes, such as {agent}. A single bracket is one too, so
// that a damaged place does not look like plain text.
var place = regexp.MustCompile(`\{[^{}]*\}|[{}]`)

// pattern finds an English message that has names in it.
type pattern struct {
	key    string
	shape  *regexp.Regexp
	places []string
}

// all is every language after the check.
type all struct {
	files    map[string]file
	entries  map[string]map[string]entry // by language, then by key
	keys     map[contracts.Message]string
	patterns []pattern
}

// ready reads the files when the first text is needed. A hook that gets its
// answer from the edge does not need any.
var ready = sync.OnceValues(func() (*all, error) {
	names, err := fs.Glob(files, "*.json")
	if err != nil {
		return nil, err
	}
	data := map[string][]byte{}
	for _, name := range names {
		if data[name], err = files.ReadFile(name); err != nil {
			return nil, err
		}
	}
	return load(data)
})

// load checks the files, by name.
func load(data map[string][]byte) (*all, error) {
	a := &all{map[string]file{}, map[string]map[string]entry{}, map[contracts.Message]string{}, nil}
	for _, name := range slices.Sorted(maps.Keys(data)) {
		var one file
		if err := json.Unmarshal(data[name], &one, json.RejectUnknownMembers(true)); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if one.Language+".json" != name || one.Name == "" {
			return nil, fmt.Errorf("%s: the language or its name is wrong", name)
		}
		entries := map[string]entry{}
		maps.Copy(entries, one.Policies)
		for key, text := range one.Fixed {
			if _, twice := entries[key]; twice {
				return nil, fmt.Errorf("%s: %s is there twice", name, key)
			}
			entries[key] = text
		}
		a.files[one.Language], a.entries[one.Language] = one, entries
	}
	english, found := a.files[English]
	if !found {
		return nil, errors.New("the English file is missing")
	}
	for _, language := range a.languages() {
		if err := a.files[language].check(english); err != nil {
			return nil, fmt.Errorf("%s.json: %w", language, err)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(a.entries[English])) {
		text := a.entries[English][key]
		// Two entries may share an English text only when it does not matter
		// which one is found.
		if first, twice := a.keys[text.message()]; twice {
			for _, language := range a.languages() {
				if entries := a.entries[language]; !entries[first].same(entries[key]) {
					return nil, fmt.Errorf("%s.json: %s and %s are the same in English, so they must be the same here", language, first, key)
				}
			}
			continue
		}
		a.keys[text.message()] = key
		if joined := join(text.message()); place.MatchString(joined) {
			a.patterns = append(a.patterns, patternOf(key, joined))
		}
	}
	return a, nil
}

func (a *all) languages() []string { return slices.Sorted(maps.Keys(a.files)) }

// check compares a file with the English one.
func (f file) check(english file) error {
	for _, part := range []struct{ got, want map[string]entry }{{f.Policies, english.Policies}, {f.Fixed, english.Fixed}} {
		if err := sameKeys(part.got, part.want); err != nil {
			return err
		}
		for key, want := range part.want {
			got := part.got[key]
			if (got.Alone == nil) != (want.Alone == nil) {
				return fmt.Errorf("%s: alone must be there in every language or in none", key)
			}
			err := errors.Join(
				fits("what", got.What, want.What, maxWhat), fits("why", got.Why, want.Why, maxWhy), fits("next", got.Next, want.Next, maxNext),
			)
			if got.Alone != nil {
				err = errors.Join(err, fits("alone", *got.Alone, *want.Alone, maxNext))
			}
			if err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
	}
	if err := sameKeys(f.Found, english.Found); err != nil {
		return err
	}
	for key, want := range english.Found {
		if err := fits(key, f.Found[key], want, maxWhy); err != nil {
			return err
		}
	}
	return errors.Join(
		fits("cleaned", f.More.Cleaned, english.More.Cleaned, maxNext), fits("requested", f.More.Requested, english.More.Requested, maxNext),
		fits("confirm", f.More.Confirm, english.More.Confirm, maxNext),
	)
}

func sameKeys[T any](got, want map[string]T) error {
	for key := range want {
		if _, found := got[key]; !found {
			return fmt.Errorf("%s is missing", key)
		}
	}
	for key := range got {
		if _, found := want[key]; !found {
			return fmt.Errorf("%s is not in the English file", key)
		}
	}
	return nil
}

func fits(name, got, want string, limit int) error {
	switch {
	case strings.TrimSpace(got) == "":
		return fmt.Errorf("%s is empty", name)
	case utf8.RuneCountInString(got) > limit:
		return fmt.Errorf("%s has more than %d characters", name, limit)
	case !slices.Equal(placesIn(got), placesIn(want)):
		return fmt.Errorf("%s has other places for names than English", name)
	}
	return nil
}

func placesIn(text string) []string {
	found := place.FindAllString(text, -1)
	slices.Sort(found)
	return slices.Compact(found)
}

// join makes one text of a message. The sign between the parts is in no text.
func join(message contracts.Message) string {
	return message.What + "\x00" + message.Why + "\x00" + message.Next
}

func patternOf(key, joined string) pattern {
	places := place.FindAllString(joined, -1)
	shape := regexp.QuoteMeta(joined)
	for _, name := range places {
		shape = strings.Replace(shape, regexp.QuoteMeta(name), `([^\x00]+?)`, 1)
	}
	return pattern{key, regexp.MustCompile(`\A` + shape + `\z`), places}
}

// find returns the key of an English message, and the names in it.
func (a *all) find(message contracts.Message) (key string, names *strings.Replacer) {
	if key, found := a.keys[message]; found {
		return key, strings.NewReplacer()
	}
	for _, one := range a.patterns {
		values := one.shape.FindStringSubmatch(join(message))
		if values == nil {
			continue
		}
		var pairs []string
		for i, name := range one.places {
			pairs = append(pairs, name, values[i+1])
		}
		names := strings.NewReplacer(pairs...)
		// The same place has to hold the same name everywhere.
		if names.Replace(join(a.entries[English][one.key].message())) == join(message) {
			return one.key, names
		}
	}
	return "", nil
}

// final is Final with these files.
func (a *all) final(language string, message contracts.Message, alone bool, found []string) contracts.Message {
	key, names := a.find(message)
	if key == "" {
		return message // a company wrote it
	}
	if _, known := a.files[language]; !known {
		language = English
	}
	text := a.entries[language][key]
	if alone {
		text.Next = cmp.Or(text.alone(), text.Next)
	}
	said, plain := said[key], slices.Contains(plain, key)
	first := slices.IndexFunc(order, func(category string) bool {
		return !plain && category != said && slices.Contains(found, category)
	})
	if first >= 0 {
		if why := text.Why + " " + a.files[language].Found[order[first]]; utf8.RuneCountInString(why) <= maxWhy {
			text.Why = why
		}
	}
	return contracts.Message{What: names.Replace(text.What), Why: names.Replace(text.Why), Next: names.Replace(text.Next)}
}

// Final turns the English message of a verdict into the one for the person.
// alone says that nobody can approve the action. found are the categories of what
// was found in the action itself, without the ones of low severity. A text that
// is not in the English file stays as it is. An unknown language means English.
func Final(language string, message *contracts.Message, alone bool, found []string) *contracts.Message {
	if message == nil {
		return nil
	}
	a, err := ready()
	if err != nil {
		return message // it is English and complete
	}
	changed := a.final(language, *message, alone, found)
	return &changed
}

// More returns the short texts. An unknown language means English.
func More(language string) Others {
	a, err := ready()
	if err != nil {
		return Others{}
	}
	if one, known := a.files[language]; known {
		return one.More
	}
	return a.files[English].More
}

// Languages returns the languages that a person can choose.
func Languages() []string {
	a, err := ready()
	if err != nil {
		return []string{English}
	}
	return a.languages()
}

// Check says whether a person can choose this language. It never repeats it.
func Check(language string) error {
	if _, err := ready(); err != nil {
		return fmt.Errorf("the words of Pharos are damaged: %w", err)
	}
	if known := Languages(); !slices.Contains(known, language) {
		return fmt.Errorf("language must be one of: %s", strings.Join(known, ", "))
	}
	return nil
}
