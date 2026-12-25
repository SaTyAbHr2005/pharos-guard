package local

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
)

const firstSettings = `{
  "trusted_domains": [],
  "path_labels": [],
  "mcp_tools": [],
  "detector_timeout_ms": 250,
  "approval_request_hours": 24,
  "approval_use_hours": 8,
  "port": 47600
}
`

// open starts Pharos in a new folder.
func open(t testing.TB) *Files {
	t.Helper()
	files, err := Open(filepath.Join(t.TempDir(), ".pharos"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func write(t testing.TB, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t testing.TB, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// refused checks that both ways to start fail and that the error keeps the
// folder private.
func refused(t *testing.T, folder, want string) {
	t.Helper()
	for name, start := range map[string]func(string) (*Files, error){"Open": Open, "Read": Read} {
		files, err := start(folder)
		if err == nil || files != nil {
			t.Fatalf("%s accepted it", name)
		}
		if !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), filepath.Dir(folder)) {
			t.Errorf("%s: %q, want %q and no path", name, err, want)
		}
	}
}

func TestFolder(t *testing.T) {
	// An agent can change the environment of a hook, so it must not count.
	system, err := Folder()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	if again, err := Folder(); err != nil || again != system {
		t.Errorf("the environment changed the folder to %q, %v", again, err)
	}
	HomeFromEnvironment = true
	t.Cleanup(func() { HomeFromEnvironment = false })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if folder, err := Folder(); err != nil || folder != filepath.Join(home, ".pharos") {
		t.Errorf("Folder() = %q, %v", folder, err)
	}
}

func TestFirstStart(t *testing.T) {
	t.Parallel()
	first := open(t)
	if got := read(t, filepath.Join(first.Folder, "settings.json")); got != firstSettings {
		t.Errorf("settings.json is\n%s", got)
	}
	builtIn, err := decision.BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first.Policies, builtIn) {
		t.Error("the policies are not the built-in ones")
	}
	if first.Port != DefaultPort || !tokenPattern.MatchString(first.Token) || !strings.HasPrefix(first.DeviceID, "dev_") ||
		len(first.BufferKey) != 32 || len(first.FingerprintKey) != 32 || bytes.Equal(first.BufferKey, first.FingerprintKey) {
		t.Error("a value is missing or wrong")
	}
	if stored := read(t, filepath.Join(first.Folder, "keys")); first.KeysProtected == "dpapi" &&
		(strings.Contains(stored, string(first.BufferKey)) || strings.Contains(stored, string(first.FingerprintKey))) {
		t.Error("the keys are readable in their file")
	}
	for name, again := range map[string]func(string) (*Files, error){"Open": Open, "Read": Read} {
		if second, err := again(first.Folder); err != nil || !reflect.DeepEqual(first, second) {
			t.Errorf("%s after the first start gives something else (%v)", name, err)
		}
	}
	if other := open(t); other.Token == first.Token || other.DeviceID == first.DeviceID || bytes.Equal(other.BufferKey, first.BufferKey) {
		t.Error("two folders share a random value")
	}
}

func TestManyFirstStarts(t *testing.T) {
	t.Parallel()
	folder := filepath.Join(t.TempDir(), ".pharos")
	var all [20]*Files
	var group sync.WaitGroup
	for i := range all {
		group.Go(func() {
			files, err := Open(folder)
			if err != nil {
				t.Errorf("start %d: %v", i, err)
			}
			all[i] = files
		})
	}
	group.Wait()
	for i, files := range all {
		if !reflect.DeepEqual(files, all[0]) {
			t.Errorf("start %d has other values than start 0", i)
		}
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 6 {
		t.Errorf("%d things in the folder, want 6: %v", len(entries), entries)
	}
}

func TestLaterStartsKeepChanges(t *testing.T) {
	t.Parallel()
	first := open(t)
	removed := filepath.Join(first.Folder, "policies", first.Policies[0].ID+".cedar")
	if err := os.Remove(removed); err != nil {
		t.Fatal(err)
	}
	settings := strings.Replace(firstSettings, "47600", "50000", 1)
	write(t, filepath.Join(first.Folder, "settings.json"), settings)

	files, err := Open(first.Folder)
	if err != nil {
		t.Fatal(err)
	}
	if files.Port != 50000 || !reflect.DeepEqual(files.Policies, first.Policies[1:]) {
		t.Error("a later start changed what a person had changed")
	}
	for _, policy := range files.Policies {
		if err := os.Remove(filepath.Join(first.Folder, "policies", policy.ID+".cedar")); err != nil {
			t.Fatal(err)
		}
	}
	refused(t, first.Folder, "no .cedar files found")
}

// A start that was killed leaves its temporary files. They must not count as
// the real ones, and nobody but that start may remove them.
func TestStartAfterAKilledStart(t *testing.T) {
	t.Parallel()
	folder := open(t).Folder
	policies := filepath.Join(folder, "policies")
	half := policies + ".tmp-HALF"
	if err := errors.Join(os.RemoveAll(policies), os.Remove(filepath.Join(folder, "keys")), os.Mkdir(half, 0o700)); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(half, "base.allow.cedar"), "half a pol")
	write(t, filepath.Join(folder, "keys.tmp-HALF"), "half a key")

	builtIn, err := decision.BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		files, err := Open(folder)
		if err != nil {
			t.Fatal(err)
		}
		if len(builtIn) != 11 || !reflect.DeepEqual(files.Policies, builtIn) {
			t.Errorf("%d policies, want the %d built-in ones", len(files.Policies), len(builtIn))
		}
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 8 {
		t.Errorf("%d things in the folder, want 6 and the 2 old ones: %v", len(entries), entries)
	}
}

// No other start may ever see the policies before the last one is written.
func TestPoliciesAppearAtOnce(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "policies")
	err := create(path, func(temporary string) error {
		if err := makePolicies(temporary); err != nil {
			return err
		}
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the folder has its name before it is complete: %v", err)
		}
		// Another start wins at this moment.
		if err := os.Mkdir(path, 0o700); err != nil {
			return err
		}
		return writeNew(filepath.Join(path, "winner.cedar"), []byte("w"))
	})
	if err != nil {
		t.Fatal(err)
	}
	if policies, err := ReadPolicies(path); err != nil || len(policies) != 1 || policies[0].ID != "winner" {
		t.Errorf("the winner's folder was changed: %d policies, %v", len(policies), err)
	}
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 1 {
		t.Errorf("the loser left its copy: %v, %v", entries, err)
	}
}

func TestReadMakesNothing(t *testing.T) {
	t.Parallel()
	folder := filepath.Join(t.TempDir(), ".pharos")
	if _, err := Read(folder); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing folder: %v", err)
	}
	if _, err := os.Lstat(folder); !errors.Is(err, fs.ErrNotExist) {
		t.Error("Read made the folder")
	}
	for _, name := range []string{"settings.json", "token", "device", "keys", "policies"} {
		folder := open(t).Folder
		path := filepath.Join(folder, name)
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(folder); !errors.Is(err, fs.ErrNotExist) || !strings.HasPrefix(err.Error(), name+": ") {
			t.Errorf("without %s: %v", name, err)
		}
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Read made %s", name)
		}
	}
}

func TestDamagedFilesStopTheStart(t *testing.T) {
	t.Parallel()
	good := open(t)
	keys := read(t, filepath.Join(good.Folder, "keys"))
	id := good.DeviceID
	tests := []struct{ name, file, text, want string }{
		{"empty token", "token", "", "token: damaged"},
		{"short token", "token", good.Token[1:], "token: damaged"},
		{"token with a new line", "token", good.Token + "\n", "token: damaged"},
		{"token in upper case", "token", strings.Repeat("A", 64), "token: damaged"},
		{"huge token", "token", strings.Repeat("a", maxFileSize+1), "token: larger than"},
		{"empty device", "device", "", "device: damaged"},
		{"device of another kind", "device", "usr_local", "device: damaged"},
		{"device with an ID of another kind", "device", "usr" + id[3:], "device: damaged"},
		{"half a device", "device", id[:12], "device: damaged"},
		{"empty keys", "keys", "", "keys: damaged"},
		{"keys of a later version", "keys", strings.Replace(keys, "v1", "v2", 1), "keys: damaged"},
		{"only the first line of the keys", "keys", keysHeader, "keys: "},
		{"half the keys", "keys", keys[:len(keys)-40], "keys: "},
		{"huge keys", "keys", keysHeader + strings.Repeat("x", maxFileSize), "keys: larger than"},
		{"empty settings", "settings.json", "", "settings.json: line 1: not strict JSON"},
		{"huge settings", "settings.json", firstSettings + strings.Repeat(" ", maxSettingsSize), "settings.json: larger than"},
		{"huge policy", "policies/base.allow.cedar", strings.Repeat(" ", maxFileSize+1), "base.allow.cedar: larger than"},
		{"another file with the policies", "policies/notes.txt", "x", "notes.txt: only .cedar files"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			folder := open(t).Folder
			path := filepath.Join(folder, test.file)
			write(t, path, test.text)
			refused(t, folder, test.want)
			if read(t, path) != test.text {
				t.Error("the damaged file was changed")
			}
		})
	}
}

func TestWrongPlaces(t *testing.T) {
	t.Parallel()
	for _, folder := range []string{"", ".", ".pharos", "../.pharos"} {
		refused(t, folder, "absolute path")
	}
	parent := t.TempDir()
	write(t, filepath.Join(parent, "file"), "x")
	refused(t, filepath.Join(parent, "file"), "file: it is a link")
	if _, err := Open(filepath.Join(parent, "missing", ".pharos")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a folder in a missing folder: %v", err)
	}
	if _, err := Open(filepath.Join(parent, "a\x00b")); err == nil {
		t.Error("a name with a zero byte was accepted")
	}
	for _, name := range []string{"settings.json", "token", "device", "keys"} {
		folder := open(t).Folder
		path := filepath.Join(folder, name)
		if err := errors.Join(os.Remove(path), os.Mkdir(path, 0o700)); err != nil {
			t.Fatal(err)
		}
		refused(t, folder, name+": it is a link")
	}
}

func TestLinksAreRefused(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"", "settings.json", "token", "device", "keys", "policies", "policies/base.allow.cedar"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			folder := open(t).Folder
			path := filepath.Join(folder, name)
			moved := filepath.Join(filepath.Dir(folder), "moved")
			if err := os.Rename(path, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, path); err != nil {
				t.Skip("this account may not make symbolic links")
			}
			refused(t, folder, filepath.Base(path)+": it is a link")
		})
	}
	t.Run("to nowhere", func(t *testing.T) {
		folder := open(t).Folder
		path := filepath.Join(folder, "keys")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(folder, "nothing"), path); err != nil {
			t.Skip("this account may not make symbolic links")
		}
		refused(t, folder, "keys: it is a link")
	})
}

func TestFailedWritesLeaveNothing(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	err := create(filepath.Join(folder, "keys"), func(temporary string) error {
		if err := writeNew(temporary, []byte("half")); err != nil {
			t.Fatal(err)
		}
		if err := writeNew(temporary, []byte("again")); !errors.Is(err, fs.ErrExist) {
			t.Errorf("writeNew used a file that existed: %v", err)
		}
		return errors.New("the disk is full")
	})
	if err == nil || err.Error() != "keys: the disk is full" {
		t.Errorf("the error is %v", err)
	}
	if entries, err := os.ReadDir(folder); err != nil || len(entries) != 0 {
		t.Errorf("left behind: %v, %v", entries, err)
	}
}

func TestRenameReplacesNothing(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	from, to := filepath.Join(folder, "from"), filepath.Join(folder, "to")
	write(t, from, "new")
	write(t, to, "old")
	if err := rename(from, to); !errors.Is(err, fs.ErrExist) {
		t.Errorf("rename to an existing file: %v", err)
	}
	if read(t, to) != "old" {
		t.Error("rename replaced a file")
	}
}

func TestReadPolicies(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		files map[string]string
		ids   []string
		want  string
	}{
		{"sorted by ID", map[string]string{"b.cedar": "2", "a.b.cedar": "1", "a.cedar": "0"}, []string{"a", "a.b", "b"}, ""},
		{"an empty text", map[string]string{"a.cedar": ""}, []string{"a"}, ""},
		{"the largest text", map[string]string{"a.cedar": strings.Repeat("x", maxFileSize)}, []string{"a"}, ""},
		{"no files", nil, nil, "no .cedar files found"},
		{"another file", map[string]string{"a.cedar": "", "b.json": ""}, nil, "b.json: only .cedar files"},
		{"a file without an ending", map[string]string{"cedar": ""}, nil, "cedar: only .cedar files"},
		{"a longer ending", map[string]string{"a.cedar.bak": ""}, nil, "a.cedar.bak: only .cedar files"},
		{"a text that is too large", map[string]string{"a.cedar": strings.Repeat("x", maxFileSize+1)}, nil, "a.cedar: larger than"},
		{"a folder", map[string]string{"a.cedar/b.cedar": ""}, nil, "a.cedar: only .cedar files"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			folder := t.TempDir()
			for name, text := range test.files {
				path := filepath.Join(folder, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				write(t, path, text)
			}
			policies, err := ReadPolicies(folder)
			if test.want != "" {
				if err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), filepath.Dir(folder)) {
					t.Fatalf("got %v, want %q and no path", err, test.want)
				}
				return
			}
			var want []contracts.Policy
			for _, id := range test.ids {
				want = append(want, contracts.Policy{ID: id, Mode: "enforce", Cedar: test.files[id+".cedar"]})
			}
			if err != nil || !reflect.DeepEqual(policies, want) {
				t.Errorf("got other policies (%v)", err)
			}
		})
	}
	if _, err := ReadPolicies(filepath.Join(t.TempDir(), "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing folder: %v", err)
	}
}

// The limit is small here, because making 10,000 files takes seconds on Windows.
func TestTooManyPolicies(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	for i := range 30 {
		write(t, filepath.Join(folder, fmt.Sprintf("p%d.cedar", i)), "")
	}
	for most, want := range map[int]string{30: "", 31: "", 29: "more than 29 files", 1: "more than 1 files"} {
		policies, err := readPolicies(folder, most, readFile)
		if want == "" && (err != nil || len(policies) != 30) {
			t.Errorf("limit %d: %d policies, %v", most, len(policies), err)
		}
		if want != "" && (err == nil || policies != nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("limit %d: %v, want %q", most, err, want)
		}
	}
}

func TestReadForCaller(t *testing.T) {
	full := open(t)
	files, err := ReadForCaller(full.Folder)
	if err != nil || files.Token != full.Token || files.DeviceID != full.DeviceID || files.Port != full.Port {
		t.Fatalf("got %+v, %v", files, err)
	}
	if files.BufferKey != nil || files.FingerprintKey != nil || files.Policies != nil {
		t.Error("the caller got the keys or the policies")
	}
	write(t, filepath.Join(full.Folder, "token"), "damaged")
	if _, err := ReadForCaller(full.Folder); err == nil {
		t.Error("a damaged token was accepted")
	}
}

func TestNotes(t *testing.T) {
	folder := open(t).Folder
	want := func(text string) {
		t.Helper()
		if data, err := ReadNote(folder, "a"); err != nil || string(data) != text {
			t.Errorf("got %q, %v", data, err)
		}
	}
	want("")
	for _, text := range []string{"one", "two"} {
		if err := SaveNote(folder, "a", []byte(text)); err != nil {
			t.Fatal(err)
		}
		want(text)
	}
	if _, err := Read(folder); err != nil {
		t.Errorf("the folder cannot be read any more: %v", err)
	}
	for range 2 {
		if err := RemoveNote(folder, "a"); err != nil {
			t.Fatal(err)
		}
		want("")
	}
}

func TestMissed(t *testing.T) {
	folder := filepath.Join(t.TempDir(), ".pharos")
	const one, two = "ses_01MAH2YB1Q5B81W74ME4CZFSH0", "ses_01MAH2YB1Q5B81W74ME4CZFSH1"
	if WasMissed(folder, one) {
		t.Error("missed before anything happened")
	}
	for range 2 {
		if err := AddMissed(folder, one); err != nil {
			t.Fatal(err)
		}
	}
	if !WasMissed(folder, one) || WasMissed(folder, two) {
		t.Error("the wrong session was missed")
	}
	if _, err := Open(folder); err != nil {
		t.Errorf("the edge cannot start in this folder: %v", err)
	}
	for range 2 {
		if err := ForgetMissed(folder, one); err != nil {
			t.Fatal(err)
		}
	}
	if WasMissed(folder, one) {
		t.Error("not forgotten")
	}
	for _, session := range []string{"", "../token", "ses_1"} {
		if err := AddMissed(folder, session); err == nil {
			t.Errorf("%q was accepted", session)
		}
	}
}

// Tests do not run as an administrator, so this is somebody else's folder.
func TestAdminFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root is an administrator")
	}
	if err := MakeAdminFolder(t.TempDir()); !errors.Is(err, errNotAdmin) {
		t.Errorf("a folder of the person: %v", err)
	}
}

func TestNewPoliciesReachAnOldFolder(t *testing.T) {
	t.Parallel()
	folder := filepath.Join(t.TempDir(), ".pharos")
	if _, err := Open(folder); err != nil {
		t.Fatal(err)
	}
	policy := func(id string) string { return filepath.Join(folder, "policies", id+".cedar") }
	// As it was before result.no_secrets existed, with one policy deleted.
	for _, path := range []string{policy("result.no_secrets"), policy("flow.risky_after_untrusted"), filepath.Join(folder, "policies-known.json")} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []string{"an old folder", "the person deletes the new one"} {
		if _, err := Open(folder); err != nil {
			t.Fatal(err)
		}
		_, err := os.Stat(policy("result.no_secrets"))
		if is := err == nil; is != (step == "an old folder") {
			t.Errorf("%s: the new policy is there: %v", step, is)
		}
		if _, err := os.Stat(policy("flow.risky_after_untrusted")); err == nil {
			t.Errorf("%s: a deleted policy came back", step)
		}
		_ = os.Remove(policy("result.no_secrets"))
	}
	// Reading what one folder knows must not change what an old one means.
	if slices.Contains(firstPolicies, "result.no_secrets") || firstPolicies[0] != "base.allow" {
		t.Errorf("the list became %v", firstPolicies)
	}
	strange := []byte(`["a","b","c","d","e","f"]`)
	if err := SaveNote(folder, "policies-known", strange); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(folder); err != nil || firstPolicies[0] != "base.allow" {
		t.Errorf("the list became %v, %v", firstPolicies, err)
	}
}

// Several programs use the same notes.
func TestNotesAtTheSameTime(t *testing.T) {
	t.Parallel()
	folder := filepath.Join(t.TempDir(), ".pharos")
	if _, err := Open(folder); err != nil {
		t.Fatal(err)
	}
	if err := SaveNote(folder, "x", []byte("a")); err != nil {
		t.Fatal(err)
	}
	var all sync.WaitGroup
	for range 3 {
		all.Go(func() {
			for range 60 {
				if data, err := ReadNote(folder, "x"); err != nil || len(data) != 1 {
					t.Errorf("read %q, %v", data, err)
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
	for range 60 {
		if err := SaveNote(folder, "x", []byte("b")); err != nil {
			t.Error(err)
		}
		time.Sleep(time.Millisecond)
	}
	all.Wait()
}
