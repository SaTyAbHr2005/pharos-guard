package claudecode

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
	"runtime"
	"slices"
	"strings"
)

const (
	maxSettings = 2 << 20 // the limit that Claude Code has for a settings file
	// MinimumVersion is the first version with every hook that Pharos needs.
	MinimumVersion = "2.1.332"
)

var (
	errHooksOff = errors.New("the settings of Claude Code switch all hooks off (disableAllHooks). Remove that first")
	errSettings = errors.New("the settings of Claude Code are not valid JSON, so Pharos does not touch them")
	// ErrInstalled means that there is nothing to do.
	ErrInstalled = errors.New("the connector is already installed")
	// ErrNotInstalled means that there is nothing to remove.
	ErrNotInstalled = errors.New("the connector is not installed")
)

type handler struct {
	Type      string   `json:"type"`
	Command   string   `json:"command"`
	Args      []string `json:"args,omitzero"`
	Timeout   int      `json:"timeout,omitzero"`
	OnFailure string   `json:"onFailure,omitzero"`
}

type group struct {
	Matcher string    `json:"matcher,omitzero"`
	Hooks   []handler `json:"hooks"`
}

// events lists the hooks of Pharos. Where something can still be stopped, a hook
// that fails stops it as well. Without that, Claude Code would go ahead.
var events = []struct {
	name, matcher string
	timeout       int // in seconds. A hook answers after 5 at most
	blocks        bool
}{
	{"SessionStart", "startup|resume|clear|fork", 10, false},
	{"UserPromptSubmit", "", 10, true},
	{"PreToolUse", "*", 10, true},
	{"PreSkillShellCommand", "Bash|PowerShell", 10, true},
	{"PostToolUse", "*", 10, false},
	{"PostToolUseFailure", "*", 10, false},
	{"SessionEnd", "", 0, false}, // its own limit of 1.5 seconds is enough
}

func groupFor(event int, program string) group {
	e := events[event]
	hook := handler{Type: "command", Command: program, Args: []string{"hook", ID}, Timeout: e.timeout}
	if e.blocks {
		hook.OnFailure = "block"
	}
	return group{Matcher: e.matcher, Hooks: []handler{hook}}
}

// ours returns the place of the hook of Pharos in a group, or -1.
func ours(raw jsontext.Value) int {
	var found struct {
		Hooks []jsontext.Value `json:"hooks"`
	}
	if json.Unmarshal(raw, &found) != nil {
		return -1
	}
	return slices.IndexFunc(found.Hooks, func(one jsontext.Value) bool {
		var hook struct {
			Args []string `json:"args"`
		}
		return json.Unmarshal(one, &hook) == nil && slices.Equal(hook.Args, []string{"hook", ID})
	})
}

// Some editors put this sign at the start of a file. Claude Code accepts it.
const byteOrderMark = "\ufeff"

func withoutMark(text []byte) []byte { return bytes.TrimPrefix(text, []byte(byteOrderMark)) }

// UserSettings returns the settings file of the current person.
func UserSettings() (string, error) {
	if folder := os.Getenv("CLAUDE_CONFIG_DIR"); folder != "" {
		return filepath.Join(folder, "settings.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "settings.json"), nil
}

// managedFolder is where an administrator puts settings for everybody.
var managedFolder = map[string]string{
	"windows": `C:\Program Files\ClaudeCode`,
	"darwin":  "/Library/Application Support/ClaudeCode",
	"linux":   "/etc/claude-code",
}[runtime.GOOS]

// ManagedFile returns the file that a company uses. It is one of Pharos alone,
// so the settings of other teams stay as they are.
func ManagedFile() string {
	return filepath.Join(managedFolder, "managed-settings.d", "pharos.json")
}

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
func Install(path, program string) (Record, error) {
	before, exists, err := readSettings(path)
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
	if err := change.addHooks(program); err != nil {
		return Record{}, err
	}
	if !bytes.Equal(text, before) { // there was no file, or an empty one
		change.text = slices.Concat(before, change.text, []byte("\n"))
		change.cuts = [][2]int{{len(before), len(change.text)}}
	}
	if err := checkSettings(change.text); err != nil {
		return Record{}, fmt.Errorf("the new settings would be broken: %w", err)
	}
	if len(change.text) > maxSettings {
		return Record{}, errors.New("the settings of Claude Code would be larger than it can read")
	}
	record := Record{Path: path, SHA256: sum(change.text), Created: !exists, Cuts: change.cuts, Members: change.members}
	return record, replace(path, before, change.text)
}

// Uninstall takes the hooks out again. When nobody changed the file since then,
// it becomes exactly what it was. Otherwise only the hooks of Pharos disappear.
func Uninstall(path string, record *Record) error {
	now, exists, err := readSettings(path)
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
		return replace(path, now, clean)
	}
	if err := checkSettings(now); err != nil && !errors.Is(err, errHooksOff) {
		return err
	}
	change := edit{text: slices.Clone(now)}
	var members []string
	if record != nil && record.Path == path {
		members = record.Members
	}
	found, err := change.removeHooks(members)
	if err != nil {
		return err
	}
	if !found {
		return ErrNotInstalled
	}
	return replace(path, now, change.text)
}

// Installed says whether a settings file holds every hook of Pharos, and which
// program they start.
func Installed(path string) (program string, all bool) {
	text, exists, err := readSettings(path)
	if err != nil || !exists || checkSettings(text) != nil {
		return "", false
	}
	var settings struct {
		Hooks map[string][]jsontext.Value `json:"hooks"`
	}
	if json.Unmarshal(withoutMark(text), &settings) != nil {
		return "", false
	}
	for i, event := range events {
		at := slices.IndexFunc(settings.Hooks[event.name], func(raw jsontext.Value) bool { return ours(raw) >= 0 })
		if at < 0 {
			return "", false
		}
		var found struct {
			Matcher string           `json:"matcher"`
			Hooks   []jsontext.Value `json:"hooks"`
		}
		raw := settings.Hooks[event.name][at]
		if json.Unmarshal(raw, &found, json.RejectUnknownMembers(true)) != nil || found.Matcher != event.matcher {
			return "", false
		}
		got := found.Hooks[ours(raw)]
		if program == "" {
			var hook handler
			if json.Unmarshal(got, &hook) != nil {
				return "", false
			}
			program = hook.Command
		}
		// Somebody can weaken a hook with one more word, such as "async".
		want, err := json.Marshal(groupFor(i, program).Hooks[0])
		if err != nil || got.Canonicalize() != nil || (*jsontext.Value)(&want).Canonicalize() != nil || !bytes.Equal(got, want) {
			return "", false
		}
	}
	return program, true
}

// Managed returns the settings for a whole company.
func Managed(program string) ([]byte, error) {
	hooks := map[string][]group{}
	for i, event := range events {
		hooks[event.name] = []group{groupFor(i, program)}
	}
	return json.Marshal(struct {
		// Hooks run at the same time, and another one could change a command
		// after Pharos has checked it.
		OnlyManaged bool   `json:"allowManagedHooksOnly"`
		Minimum     string `json:"requiredMinimumVersion"`
		// Files that a message names with @ then come through the Read tool,
		// where Pharos sees them.
		Env   map[string]string  `json:"env"`
		Hooks map[string][]group `json:"hooks"`
	}{true, MinimumVersion, map[string]string{"CLAUDE_CODE_DISABLE_FILE_MENTIONS": "1"}, hooks},
		jsontext.WithIndent("  "), json.Deterministic(true))
}

// InstallManaged writes the file for a whole company. It needs admin rights.
func InstallManaged(program string) error {
	path := ManagedFile()
	before, exists, err := readSettings(path)
	if err != nil {
		return err
	}
	after, err := Managed(program)
	if err != nil {
		return err
	}
	if bytes.Equal(before, after) {
		return ErrInstalled
	}
	if !exists {
		// Everybody has to be able to read it, whatever this terminal allows for
		// new files.
		for _, folder := range []string{managedFolder, filepath.Dir(path)} {
			if err := os.Mkdir(folder, 0o755); err == nil {
				err = os.Chmod(folder, 0o755)
				if err != nil {
					return err
				}
			} else if !errors.Is(err, fs.ErrExist) {
				return err
			}
		}
	}
	return replace(path, before, after)
}

// UninstallManaged removes that file again.
func UninstallManaged() error {
	err := os.Remove(ManagedFile())
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotInstalled
	}
	return err
}

func readSettings(path string) (text []byte, exists bool, err error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err == nil && (!info.Mode().IsRegular() || info.Size() > maxSettings) {
		return nil, true, errSettings
	}
	if err == nil {
		text, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, true, errors.New("the settings of Claude Code cannot be read")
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
		return errHooksOff
	}
	return nil
}

// replace writes the whole file under another name first, so that nobody ever
// reads half of it. A link stays a link.
func replace(path string, before, after []byte) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	mode := fs.FileMode(0o600)
	if path == ManagedFile() {
		mode = 0o644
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
	if now, _, readErr := readSettings(path); err == nil && (readErr != nil || !bytes.Equal(now, before)) {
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

func (e *edit) addHooks(program string) error {
	root := bytes.IndexByte(e.text, '{')
	for i, event := range events {
		// The place of everything can move with each change, so look again.
		hooks, err := e.member(root, 1, "hooks", "{}", "hooks")
		if err != nil {
			return err
		}
		list, err := e.member(hooks, 2, event.name, "[]", event.name)
		if err != nil {
			return err
		}
		groups, err := e.children(list)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(groups, func(one child) bool { return ours(e.text[one.value:one.end]) >= 0 }) {
			return ErrInstalled
		}
		options := []json.Options{}
		if e.unit != "" {
			options = append(options, jsontext.WithIndentPrefix(strings.Repeat(e.unit, 3)), jsontext.WithIndent(e.unit))
		}
		text, err := json.Marshal(groupFor(i, program), options...)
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
func (e *edit) removeHooks(members []string) (bool, error) {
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
	for _, event := range events {
		for {
			hooks, exists, err := find(root, "hooks")
			if err != nil || !exists {
				return found, err
			}
			list, exists, err := find(hooks, event.name)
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
			if at := slices.IndexFunc(groups, func(one child) bool { return ours(e.text[one.value:one.end]) >= 0 }); at >= 0 {
				found = true
				place := ours(e.text[groups[at].value:groups[at].end])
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
			if len(groups) == 0 && slices.Contains(members, event.name) {
				if err := e.removeMember(hooks, event.name); err != nil {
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
