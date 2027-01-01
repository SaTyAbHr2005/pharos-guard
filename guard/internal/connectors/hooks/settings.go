// Package hooks holds what the connectors for agents with command hooks share.
// Such an agent calls a program at each event and obeys its answer. The hooks
// are in a JSON file that also holds settings of the person.
package hooks

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// MaxSettings is the largest settings file that Pharos touches.
const MaxSettings = 2 << 20

var (
	errOff      = errors.New("the settings of the agent switch all hooks off. Remove that first")
	errForeign  = errors.New("the file with the hooks of Pharos also holds others, or belongs to somebody else. Move those to another file first. Nothing was changed")
	errSettings = errors.New("the settings of the agent are not valid JSON, or too large, so Pharos does not touch them")
	// ErrInstalled means that there is nothing to do.
	ErrInstalled = errors.New("the connector is already installed")
	// ErrNotInstalled means that there is nothing to remove.
	ErrNotInstalled = errors.New("the connector is not installed")
)

// Layout says how one agent calls Pharos.
type Layout struct {
	Events []Event
	// Hook returns the hook that starts this program.
	Hook func(program string) Handler
	// Program returns the program that a hook starts. It is empty when the hook
	// was not made by Pharos.
	Program func(Handler) string
	// Flat is for an agent that lists the hooks of an event without groups, next to
	// the version of the file.
	Flat bool
	// Whole replaces all of that for an agent that reads a file of Pharos alone.
	Whole *Whole
}

// Whole is a settings file that holds nothing but the hooks of Pharos.
type Whole struct {
	Text func(program string) ([]byte, error)
	// Program returns the program of Pharos that this text starts, or nothing, and
	// whether nobody added another hook.
	Program func(text []byte) (program string, alone bool)
}

func (w *Whole) install(path, program string) (Record, error) {
	before, exists, err := ReadSettings(path)
	if err != nil {
		return Record{}, err
	}
	if len(bytes.TrimSpace(before)) > 0 {
		if program, alone := w.Program(before); program == "" || !alone {
			return Record{}, errForeign
		}
		return Record{}, ErrInstalled
	}
	text, err := w.Text(program)
	if err != nil {
		return Record{}, err
	}
	return Record{Path: path, SHA256: sum(text), Created: !exists}, Replace(path, before, text, 0o600)
}

func (w *Whole) uninstall(path string) error {
	text, exists, err := ReadSettings(path)
	if err != nil {
		return err
	}
	program, alone := w.Program(text)
	switch {
	case !exists || program == "":
		return ErrNotInstalled
	case !alone:
		return errForeign
	}
	return os.Remove(path)
}

func (w *Whole) installed(path string) (program string, all bool) {
	text, exists, err := ReadSettings(path)
	if err != nil || !exists {
		return "", false
	}
	program, _ = w.Program(text)
	want, err := w.Text(program)
	if program == "" || err != nil || !bytes.Equal(text, want) {
		return "", false
	}
	return program, true
}

// Event is one moment at which the agent asks. Where something can still be
// stopped, a hook that fails has to stop it as well.
type Event struct {
	Name, Matcher string
	Timeout       int // in seconds, or 0 for the limit of the agent
	Blocks        bool
}

// Handler is one hook.
type Handler struct {
	Type      string   `json:"type"`
	Command   string   `json:"command"`
	Args      []string `json:"args,omitzero"`
	Timeout   int      `json:"timeout,omitzero"`
	OnFailure string   `json:"onFailure,omitzero"`
}

// Group is a hook with the tools that it is for.
type Group struct {
	Matcher string    `json:"matcher,omitzero"`
	Hooks   []Handler `json:"hooks"`
}

// Group returns what the settings hold for one event.
func (l Layout) Group(event Event, program string) Group {
	hook := l.Hook(program)
	hook.Type, hook.Timeout = "command", event.Timeout
	if event.Blocks {
		hook.OnFailure = "block"
	}
	return Group{Matcher: event.Matcher, Hooks: []Handler{hook}}
}

// flatHook is a hook in a file without groups.
type flatHook struct {
	Command    string `json:"command"`
	Matcher    string `json:"matcher,omitzero"`
	Timeout    int    `json:"timeout,omitzero"`
	FailClosed bool   `json:"failClosed,omitzero"`
}

// entry returns what stands in the list of one event.
func (l Layout) entry(event Event, program string) any {
	if l.Flat {
		return flatHook{l.Hook(program).Command, event.Matcher, event.Timeout, event.Blocks}
	}
	return l.Group(event, program)
}

// ours returns the place of the hook of Pharos in a group, or -1.
func (l Layout) ours(raw jsontext.Value) int {
	if l.Flat {
		var hook Handler
		if json.Unmarshal(raw, &hook) != nil || l.Program(hook) == "" {
			return -1
		}
		return 0
	}
	var found struct {
		Hooks []jsontext.Value `json:"hooks"`
	}
	if json.Unmarshal(raw, &found) != nil {
		return -1
	}
	return slices.IndexFunc(found.Hooks, func(one jsontext.Value) bool {
		var hook Handler
		return json.Unmarshal(one, &hook) == nil && l.Program(hook) != ""
	})
}

// Some editors put this sign at the start of a file. Agents accept it.
const byteOrderMark = "\ufeff"

func withoutMark(text []byte) []byte { return bytes.TrimPrefix(text, []byte(byteOrderMark)) }

// Record remembers how the settings were changed, so that the change can be
// undone exactly. It holds no part of the settings.
type Record struct {
	Path    string   `json:"path"`
	SHA256  string   `json:"sha256"` // of the whole file after the change
	Created bool     `json:"created"`
	Cuts    [][2]int `json:"cuts"`    // the bytes that Pharos added
	Members []string `json:"members"` // the lists that Pharos added
}

// Install adds the hooks to a settings file. Every other setting stays as it is.
func (l Layout) Install(path, program string) (Record, error) {
	if l.Whole != nil {
		return l.Whole.install(path, program)
	}
	before, exists, err := ReadSettings(path)
	if err != nil {
		return Record{}, err
	}
	text := before
	if !exists || len(bytes.TrimSpace(withoutMark(before))) == 0 {
		text = []byte("{}")
	}
	if err := checkSettings(text); err != nil {
		return Record{}, err
	}
	change := edit{text: slices.Clone(text), unit: indentation(text)} // before must stay as it was
	if err := change.addHooks(l, program); err != nil {
		return Record{}, err
	}
	if !bytes.Equal(text, before) { // there was no file, or an empty one
		change.text = slices.Concat(before, change.text, []byte("\n"))
		change.cuts = [][2]int{{len(before), len(change.text)}}
	}
	if err := checkSettings(change.text); err != nil {
		return Record{}, fmt.Errorf("the new settings would be broken: %w", err)
	}
	if len(change.text) > MaxSettings {
		return Record{}, errors.New("the settings of the agent would be too large")
	}
	record := Record{Path: path, SHA256: sum(change.text), Created: !exists, Cuts: change.cuts, Members: change.members}
	return record, Replace(path, before, change.text, 0o600)
}

// Uninstall takes the hooks out again. When nobody changed the file since then,
// it becomes exactly what it was. Otherwise only the hooks of Pharos disappear.
func (l Layout) Uninstall(path string, record *Record) error {
	if l.Whole != nil {
		return l.Whole.uninstall(path)
	}
	now, exists, err := ReadSettings(path)
	if err != nil {
		return err
	}
	if !exists {
		return ErrNotInstalled
	}
	if record != nil && record.Path == path && record.SHA256 == sum(now) {
		if record.Created {
			return os.Remove(path)
		}
		clean := slices.Clone(now)
		for _, cut := range slices.Backward(record.Cuts) {
			if cut[0] < 0 || cut[1] < cut[0] || cut[1] > len(clean) {
				return errors.New("the record of the installation is damaged")
			}
			clean = slices.Delete(clean, cut[0], cut[1])
		}
		return Replace(path, now, clean, 0o600)
	}
	if err := checkSettings(now); err != nil && !errors.Is(err, errOff) {
		return err
	}
	change := edit{text: slices.Clone(now)}
	var members []string
	if record != nil && record.Path == path {
		members = record.Members
	}
	found, err := change.removeHooks(l, members)
	if err != nil {
		return err
	}
	if !found {
		return ErrNotInstalled
	}
	return Replace(path, now, change.text, 0o600)
}

// Installed says whether a settings file holds every hook of Pharos, and which
// program they start.
func (l Layout) Installed(path string) (program string, all bool) {
	if l.Whole != nil {
		return l.Whole.installed(path)
	}
	text, exists, err := ReadSettings(path)
	if err != nil || !exists || checkSettings(text) != nil {
		return "", false
	}
	var settings struct {
		Hooks map[string][]jsontext.Value `json:"hooks"`
	}
	if json.Unmarshal(withoutMark(text), &settings) != nil {
		return "", false
	}
	for _, event := range l.Events {
		at := slices.IndexFunc(settings.Hooks[event.Name], func(raw jsontext.Value) bool { return l.ours(raw) >= 0 })
		if at < 0 {
			return "", false
		}
		var found struct {
			Matcher string           `json:"matcher"`
			Hooks   []jsontext.Value `json:"hooks"`
		}
		raw := settings.Hooks[event.Name][at]
		if l.Flat {
			var hook Handler
			if json.Unmarshal(raw, &hook) != nil {
				return "", false
			}
			if program == "" {
				program = l.Program(hook)
			}
			if !same(raw, l.entry(event, program)) {
				return "", false
			}
			continue
		}
		if json.Unmarshal(raw, &found, json.RejectUnknownMembers(true)) != nil || found.Matcher != event.Matcher {
			return "", false
		}
		got := found.Hooks[l.ours(raw)]
		if program == "" {
			var hook Handler
			if json.Unmarshal(got, &hook) != nil {
				return "", false
			}
			program = l.Program(hook)
		}
		// Somebody can weaken a hook with one more word, such as "async".
		if !same(got, l.Group(event, program).Hooks[0]) {
			return "", false
		}
	}
	return program, true
}

func same(got jsontext.Value, wanted any) bool {
	want, err := json.Marshal(wanted)
	return err == nil && got.Canonicalize() == nil && (*jsontext.Value)(&want).Canonicalize() == nil && bytes.Equal(got, want)
}

// ReadSettings returns the text of a settings file.
func ReadSettings(path string) (text []byte, exists bool, err error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err == nil && (!info.Mode().IsRegular() || info.Size() > MaxSettings) {
		return nil, true, errSettings
	}
	if err == nil {
		text, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, true, errors.New("the settings of the agent cannot be read")
	}
	return text, true, nil
}

func checkSettings(text []byte) error {
	var settings struct {
		Hooks map[string][]jsontext.Value `json:"hooks"`
		Off   bool                        `json:"disableAllHooks"`
	}
	text = withoutMark(text)
	if jsontext.Value(text).Kind() != '{' || json.Unmarshal(text, &settings) != nil {
		return errSettings
	}
	if settings.Off {
		return errOff
	}
	return nil
}

// Replace writes the whole file under another name first, so that nobody ever
// reads half of it. A link stays a link, and mode is only for a new file.
func Replace(path string, before, after []byte, mode fs.FileMode) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	} else if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return errors.New("the folder of the settings cannot be made")
	}
	temporary := path + ".pharos-" + rand.Text()
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("the settings cannot be written: %w", err)
	}
	_, err = file.Write(after)
	err = errors.Join(err, file.Chmod(mode), file.Sync(), file.Close())
	if now, _, readErr := ReadSettings(path); err == nil && (readErr != nil || !bytes.Equal(now, before)) {
		err = errors.New("the settings changed at the same moment")
	}
	if err == nil {
		err = os.Rename(temporary, path)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("the settings were not changed: %w", err), os.Remove(temporary))
	}
	return nil
}

func sum(text []byte) string {
	hash := sha256.Sum256(text)
	return hex.EncodeToString(hash[:])
}

// edit changes JSON text in place, so that everything else keeps its order, its
// spaces and its numbers.
type edit struct {
	text    []byte
	unit    string   // one level of indentation, or nothing for a file in one line
	cuts    [][2]int // what was added, sorted
	members []string
}

// child is one member of an object or one element of a list.
type child struct {
	name       string
	start, end int // from the name on, or from the value on in a list
	value      int
}

// children reads the object or list that starts at this place.
func (e *edit) children(at int) ([]child, error) {
	decoder := jsontext.NewDecoder(bytes.NewReader(e.text[at:]))
	open, err := decoder.ReadToken()
	if err != nil {
		return nil, errSettings
	}
	var found []child
	for decoder.PeekKind() != '}' && decoder.PeekKind() != ']' {
		one := child{start: -1}
		if open.Kind() == '{' {
			before := int(decoder.InputOffset())
			name, err := decoder.ReadToken()
			if err != nil {
				return nil, errSettings
			}
			one.name = name.String()
			one.start = at + before + bytes.IndexByte(e.text[at+before:], '"')
		}
		value, err := decoder.ReadValue()
		if err != nil {
			return nil, errSettings
		}
		one.end = at + int(decoder.InputOffset())
		one.value = one.end - len(value)
		if one.start < 0 {
			one.start = one.value
		}
		found = append(found, one)
	}
	return found, nil
}

// insert puts text at a place and remembers it.
func (e *edit) insert(at int, text string) {
	e.text = slices.Insert(e.text, at, []byte(text)...)
	inside := false
	for i, cut := range e.cuts {
		if at <= cut[0] {
			e.cuts[i][0] += len(text)
		}
		if at < cut[1] {
			e.cuts[i][1] += len(text)
			inside = inside || at > cut[0]
		}
	}
	if !inside {
		e.cuts = append(e.cuts, [2]int{at, at + len(text)})
		slices.SortFunc(e.cuts, func(a, b [2]int) int { return a[0] - b[0] })
	}
}

// add puts a new child at the end of the object or list at this place, on this
// level of indentation, and returns where its text starts.
func (e *edit) add(at, level int, text string) (int, error) {
	children, err := e.children(at)
	if err != nil {
		return 0, err
	}
	line, end := "", ""
	if e.unit != "" {
		line, end = "\n"+strings.Repeat(e.unit, level), "\n"+strings.Repeat(e.unit, level-1)
	}
	if len(children) > 0 {
		last := children[len(children)-1].end
		e.insert(last, ","+line+text)
		return last + 1 + len(line), nil
	}
	if next := e.text[at+1]; next != '}' && next != ']' {
		end = "" // the file has its own line break here
	}
	e.insert(at+1, line+text+end)
	return at + 1 + len(line), nil
}

// member returns where the value of a member starts, and makes it when needed.
func (e *edit) member(at, level int, name, empty, path string) (int, error) {
	children, err := e.children(at)
	if err != nil {
		return 0, err
	}
	for _, one := range children {
		if one.name == name {
			return one.value, nil
		}
	}
	e.members = append(e.members, path)
	key := `"` + name + `":`
	if e.unit != "" {
		key += " "
	}
	start, err := e.add(at, level, key+empty)
	return start + len(key), err
}

func (e *edit) addHooks(l Layout, program string) error {
	root := bytes.IndexByte(e.text, '{')
	if l.Flat {
		if _, err := e.member(root, 1, "version", "1", "version"); err != nil {
			return err
		}
	}
	for _, event := range l.Events {
		// The place of everything can move with each change, so look again.
		hooks, err := e.member(root, 1, "hooks", "{}", "hooks")
		if err != nil {
			return err
		}
		list, err := e.member(hooks, 2, event.Name, "[]", event.Name)
		if err != nil {
			return err
		}
		groups, err := e.children(list)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(groups, func(one child) bool { return l.ours(e.text[one.value:one.end]) >= 0 }) {
			return ErrInstalled
		}
		options := []json.Options{}
		if e.unit != "" {
			options = append(options, jsontext.WithIndentPrefix(strings.Repeat(e.unit, 3)), jsontext.WithIndent(e.unit))
		}
		text, err := json.Marshal(l.entry(event, program), options...)
		if err != nil {
			return err
		}
		if _, err := e.add(list, 3, strings.TrimSpace(string(text))); err != nil {
			return err
		}
	}
	return nil
}

// removeHooks takes out every group of Pharos, and the lists in members when
// they are empty afterwards.
func (e *edit) removeHooks(l Layout, members []string) (bool, error) {
	root, found := bytes.IndexByte(e.text, '{'), false
	find := func(at int, name string) (int, bool, error) {
		children, err := e.children(at)
		for _, one := range children {
			if one.name == name {
				return one.value, true, err
			}
		}
		return 0, false, err
	}
	for _, event := range l.Events {
		for {
			hooks, exists, err := find(root, "hooks")
			if err != nil || !exists {
				return found, err
			}
			list, exists, err := find(hooks, event.Name)
			if err != nil {
				return found, err
			}
			if !exists {
				break
			}
			groups, err := e.children(list)
			if err != nil {
				return found, err
			}
			if at := slices.IndexFunc(groups, func(one child) bool { return l.ours(e.text[one.value:one.end]) >= 0 }); at >= 0 {
				found = true
				if l.Flat {
					e.remove(list, groups, at)
					continue
				}
				place := l.ours(e.text[groups[at].value:groups[at].end])
				hooks, _, err := find(groups[at].value, "hooks")
				if err != nil {
					return found, err
				}
				inside, err := e.children(hooks)
				if err != nil {
					return found, err
				}
				if len(inside) > 1 { // somebody added a hook to the group of Pharos
					e.remove(hooks, inside, place)
				} else {
					e.remove(list, groups, at)
				}
				continue
			}
			if len(groups) == 0 && slices.Contains(members, event.Name) {
				if err := e.removeMember(hooks, event.Name); err != nil {
					return found, err
				}
			}
			break
		}
	}
	hooks, exists, err := find(root, "hooks")
	if err != nil || !exists || !slices.Contains(members, "hooks") {
		return found, err
	}
	if left, err := e.children(hooks); err != nil || len(left) > 0 {
		return found, err
	}
	return found, e.removeMember(root, "hooks")
}

func (e *edit) removeMember(at int, name string) error {
	children, err := e.children(at)
	if err != nil {
		return err
	}
	e.remove(at, children, slices.IndexFunc(children, func(one child) bool { return one.name == name }))
	return nil
}

// remove takes out one child with the comma and the space that belong to it.
func (e *edit) remove(at int, children []child, i int) {
	from, to := at+1, children[i].end
	switch {
	case i > 0:
		from = children[i-1].end
	case len(children) > 1:
		from, to = children[0].start, children[1].start
	default:
		// The only one: what is left is an empty object or list.
		to += len(e.text[to:]) - len(bytes.TrimLeft(e.text[to:], " \t\r\n"))
	}
	e.text = slices.Delete(e.text, from, to)
}

// indentation returns the spaces before the first member, or nothing for a file
// in one line.
func indentation(text []byte) string {
	start := bytes.IndexByte(text, '{') + 1
	rest := text[start:]
	space := rest[:len(rest)-len(bytes.TrimLeft(rest, " \t\r\n"))]
	if at := bytes.LastIndexByte(space, '\n'); at >= 0 && len(space) > at+1 && rest[len(space)] != '}' {
		return string(space[at+1:])
	}
	if bytes.Equal(bytes.TrimSpace(rest), []byte("}")) || len(space) > 0 {
		return "  "
	}
	return ""
}

// IsPharos notices hooks that start nothing, or something else.
func IsPharos(program string) bool {
	// Looking at a network path would contact its server.
	if !filepath.IsAbs(program) || strings.HasPrefix(program, `\\`) || strings.HasPrefix(program, "//") {
		return false
	}
	info, err := os.Stat(program)
	return err == nil && info.Mode().IsRegular() && strings.HasPrefix(strings.ToLower(filepath.Base(program)), "pharos-edge")
}

// MakePublicFolder makes a folder that everybody can read, whatever this
// terminal allows for new files.
func MakePublicFolder(path string) error {
	err := os.Mkdir(path, 0o755)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.Chmod(path, 0o755)
}

// Older compares two versions such as 2.1.332.
func Older(version, than string) bool {
	return slices.Compare(numbers(version), numbers(than)) < 0
}

func numbers(version string) []int {
	var all []int
	for part := range strings.SplitSeq(version, ".") {
		number, _ := strconv.Atoi(part) // versions only come from a pattern of digits
		all = append(all, number)
	}
	return all
}
