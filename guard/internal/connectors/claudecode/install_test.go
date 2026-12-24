package claudecode

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
)

const program = `C:\Program Files\Pharos\pharos-edge.exe`

func settingsFile(t testing.TB, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func content(t testing.TB, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func meaning(t testing.TB, text string) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal([]byte(strings.TrimPrefix(text, "\ufeff")), &value); err != nil {
		t.Fatalf("%v in %s", err, text)
	}
	return value
}

// withoutOurs returns the meaning of settings with the hooks of Pharos taken out by hand.
func withoutOurs(t testing.TB, text string) map[string]any {
	value := meaning(t, text)
	hooks, _ := value["hooks"].(map[string]any)
	for name, list := range hooks {
		var left []any
		for _, one := range list.([]any) {
			raw, err := json.Marshal(one)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(raw), ID) {
				left = append(left, one)
			}
		}
		if hooks[name] = left; left == nil {
			delete(hooks, name)
		}
	}
	if len(hooks) == 0 {
		delete(value, "hooks")
	}
	return value
}

var settingsTexts = map[string]string{
	"nothing":               "",
	"only a line break":     "\n",
	"an empty object":       "{}",
	"an empty object, open": "{\n}\n",
	"a space inside":        "{ }",
	"usual":                 "{\n  \"model\": \"opus\",\n  \"env\": {\"A\": \"1\"}\n}\n",
	"tabs":                  "{\n\t\"model\": \"opus\"\n}",
	"Windows line ends":     "{\r\n  \"model\": \"opus\"\r\n}\r\n",
	"one line":              `{"model":"opus","n":1.50,"big":12345678901234567890}`,
	"strange spaces":        "  {  \"a\" : [ 1 , 2 ]  ,\n\n \"b\":{ } }  \n\n",
	"other hooks":           "{\n  \"hooks\": {\n    \"PreToolUse\": [\n      {\n        \"matcher\": \"Bash\",\n        \"hooks\": [{\"type\": \"command\", \"command\": \"x\"}]\n      }\n    ],\n    \"Stop\": []\n  },\n  \"z\": \"\\u00e9 é\"\n}\n",
	"empty lists":           `{"hooks":{"PreToolUse":[],"SessionEnd":[ ]},"x":null}`,
	"empty hooks":           "{\n  \"hooks\": {}\n}",
	"signs in names":        `{"a{\"b":"}{][,","\"hooks\"":1}`,
	"a byte order mark":     "\ufeff{\n  \"model\": \"opus\"\n}\n",
	"only that mark":        "\ufeff",
}

func TestInstallAndUninstall(t *testing.T) {
	for name, before := range settingsTexts {
		t.Run(name, func(t *testing.T) {
			path := settingsFile(t, before)
			record, err := Layout.Install(path, program)
			if err != nil {
				t.Fatal(err)
			}
			after := content(t, path)
			if found, all := Layout.Installed(path); !all || found != program {
				t.Fatalf("installed is %q, %v in\n%s", found, all, after)
			}
			if strings.TrimSpace(strings.TrimPrefix(before, "\ufeff")) != "" {
				want := withoutOurs(t, before)
				if got := withoutOurs(t, after); !reflect.DeepEqual(got, want) {
					t.Errorf("other settings changed:\n got %v\nwant %v", got, want)
				}
			}
			if _, err := Layout.Install(path, program); !errors.Is(err, hooks.ErrInstalled) || content(t, path) != after {
				t.Errorf("a second time: %v", err)
			}
			if err := Layout.Uninstall(path, &record); err != nil {
				t.Fatal(err)
			}
			if got := content(t, path); got != before {
				t.Errorf("not what it was:\n got %q\nwant %q", got, before)
			}
		})
	}
}

func TestInstallWithoutAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", ".claude", "settings.json")
	record, err := Layout.Install(path, program)
	if err != nil {
		t.Fatal(err)
	}
	if text := content(t, path); !strings.HasPrefix(text, "{\n  \"hooks\": {\n    \"SessionStart\": [\n      {\n        \"matcher\"") || !strings.HasSuffix(text, "}\n") {
		t.Errorf("it does not look nice:\n%s", text)
	}
	if err := Layout.Uninstall(path, &record); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file is still there: %v", err)
	}
	if err := Layout.Uninstall(path, &record); !errors.Is(err, hooks.ErrNotInstalled) {
		t.Errorf("a second time: %v", err)
	}
}

// People and Claude Code change the file while Pharos is installed.
func TestUninstallAfterOtherChanges(t *testing.T) {
	for name, before := range settingsTexts {
		for _, withRecord := range []bool{true, false} {
			path := settingsFile(t, before)
			record, err := Layout.Install(path, program)
			if err != nil {
				t.Fatal(err)
			}
			at := strings.LastIndexByte(content(t, path), '}')
			text := content(t, path)
			changed := text[:at] + `, "added": {"by": "a person"} ` + text[at:]
			if err := os.WriteFile(path, []byte(changed), 0o600); err != nil {
				t.Fatal(err)
			}
			given := &record
			if !withRecord {
				given = nil
			}
			if err := Layout.Uninstall(path, given); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			got, want := meaning(t, content(t, path)), map[string]any{}
			if strings.TrimSpace(strings.TrimPrefix(before, "\ufeff")) != "" {
				want = meaning(t, before)
			}
			want["added"] = map[string]any{"by": "a person"}
			if withRecord && !reflect.DeepEqual(got, want) {
				t.Errorf("%s:\n got %v\nwant %v", name, got, want)
			}
			if _, all := Layout.Installed(path); all || strings.Contains(content(t, path), "pharos") {
				t.Errorf("%s: something is left: %s", name, content(t, path))
			}
		}
	}
}

func TestSettingsThatPharosDoesNotTouch(t *testing.T) {
	for name, text := range map[string]string{
		"not JSON": "hello marker", "a comment": "{\n  // marker\n}", "a list": "[]", "cut off": `{"a": "marker`, "a name twice": `{"a":1,"a":2}`,
		"hooks is a list": `{"hooks":[]}`, "an event is an object": `{"hooks":{"PreToolUse":{}}}`, "hooks are off": `{"disableAllHooks":true}`,
		"two values": "{} {}", "huge": `{"a":"` + strings.Repeat("x", hooks.MaxSettings) + `"}`,
	} {
		path := settingsFile(t, text)
		if _, err := Layout.Install(path, program); err == nil || strings.Contains(err.Error(), "marker") {
			t.Errorf("%s: %v", name, err)
		}
		if content(t, path) != text {
			t.Errorf("%s: the file was changed", name)
		}
		if files, err := os.ReadDir(filepath.Dir(path)); err != nil || len(files) != 1 {
			t.Errorf("%s: %d files, %v", name, len(files), err)
		}
	}
}

func TestWeakenedHooksAreNoticed(t *testing.T) {
	for name, change := range map[string][2]string{
		"failures are ignored":  {`"onFailure":"block"`, `"onFailure":"continue"`},
		"in the background":     {`"type":"command"`, `"type":"command","async":true`},
		"only for one tool":     {`"matcher":"*"`, `"matcher":"Read"`},
		"another program":       {`pharos-edge.exe","args":["hook","claude_code"],"timeout":10,"onFailure"`, `other.exe","args":["hook","claude_code"],"timeout":10,"onFailure"`},
		"one event is missing":  {`"PreSkillShellCommand"`, `"Stop"`},
		"all hooks are off":     {`{"hooks"`, `{"disableAllHooks":true,"hooks"`},
		"only for some actions": {`"type":"command"`, `"if":"Bash(git *)","type":"command"`},
	} {
		path := settingsFile(t, `{"a":1}`)
		if _, err := Layout.Install(path, program); err != nil {
			t.Fatal(err)
		}
		text := content(t, path)
		if name == "all hooks are off" {
			change = [2]string{`{"a":1`, `{"disableAllHooks":true,"a":1`}
		}
		weaker := strings.Replace(text, change[0], change[1], 1)
		if weaker == text {
			t.Fatalf("%s: nothing was changed in %s", name, text)
		}
		if err := os.WriteFile(path, []byte(weaker), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, all := Layout.Installed(path); all {
			t.Errorf("%s: was not noticed", name)
		}
	}
}

// A hook that somebody adds next to the one of Pharos stays, and Pharos goes.
func TestAnotherHookInTheSameGroup(t *testing.T) {
	path := settingsFile(t, `{"a":1}`)
	record, err := Layout.Install(path, program)
	if err != nil {
		t.Fatal(err)
	}
	const own = `{"type":"command","command":"mine"}`
	text := strings.Replace(content(t, path), `"hooks":[{`, `"hooks":[`+own+`,{`, 2)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if found, all := Layout.Installed(path); !all || found != program {
		t.Errorf("installed is %q, %v", found, all)
	}
	if err := Layout.Uninstall(path, &record); err != nil {
		t.Fatal(err)
	}
	if got := content(t, path); strings.Contains(got, "claude_code") || strings.Count(got, own) != 2 {
		t.Errorf("left is %s", got)
	}
}

func TestSettingsThatWouldGetTooLarge(t *testing.T) {
	text := `{"a":"` + strings.Repeat("x", hooks.MaxSettings-200) + `"}`
	path := settingsFile(t, text)
	if _, err := Layout.Install(path, program); err == nil || content(t, path) != text {
		t.Errorf("got %v", err)
	}
}

func TestDamagedRecord(t *testing.T) {
	path := settingsFile(t, "{}")
	record, err := Layout.Install(path, program)
	if err != nil {
		t.Fatal(err)
	}
	text := content(t, path)
	for _, cut := range [][2]int{{-1, 5}, {5, 1}, {0, len(text) + 1}} {
		damaged := record
		damaged.Cuts = [][2]int{cut}
		if err := Layout.Uninstall(path, &damaged); err == nil || content(t, path) != text {
			t.Errorf("%v: %v", cut, err)
		}
	}
	if err := Layout.Uninstall(settingsFile(t, "{}"), &record); !errors.Is(err, hooks.ErrNotInstalled) {
		t.Errorf("the record of another file: %v", err)
	}
}

// Written out here once more, because a mistake in the list would let actions
// through without any other sign.
func TestEveryHookIsInstalled(t *testing.T) {
	path := settingsFile(t, "{}")
	if _, err := Layout.Install(path, program); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type      string   `json:"type"`
				Command   string   `json:"command"`
				Args      []string `json:"args"`
				Timeout   int      `json:"timeout"`
				OnFailure string   `json:"onFailure"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(content(t, path)), &got, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"SessionStart": "startup|resume|clear|fork ", "UserPromptSubmit": " block", "PreToolUse": "* block",
		"PreSkillShellCommand": "Bash|PowerShell block", "PostToolUse": "* ", "PostToolUseFailure": "* ", "SessionEnd": " ",
	}
	for event, groups := range got.Hooks {
		if len(groups) != 1 || len(groups[0].Hooks) != 1 {
			t.Fatalf("%s: %+v", event, groups)
		}
		hook := groups[0].Hooks[0]
		if text := groups[0].Matcher + " " + hook.OnFailure; text != want[event] {
			t.Errorf("%s: got %q, want %q", event, text, want[event])
		}
		// The hook itself needs 5 seconds at most.
		if hook.Type != "command" || hook.Command != program || strings.Join(hook.Args, " ") != "hook claude_code" || hook.Timeout != 10 && event != "SessionEnd" {
			t.Errorf("%s: %+v", event, hook)
		}
	}
	if len(got.Hooks) != len(want) {
		t.Errorf("%d events, want %d", len(got.Hooks), len(want))
	}
}

func TestManaged(t *testing.T) {
	text, err := Managed(program)
	if err != nil {
		t.Fatal(err)
	}
	path := settingsFile(t, string(text))
	if found, all := Layout.Installed(path); !all || found != program {
		t.Errorf("installed is %q, %v", found, all)
	}
	for _, part := range []string{`"allowManagedHooksOnly": true`, `"requiredMinimumVersion": "2.1.332"`, `"CLAUDE_CODE_DISABLE_FILE_MENTIONS": "1"`} {
		if !strings.Contains(string(text), part) {
			t.Errorf("%s is missing", part)
		}
	}
}

// randomJSON writes a value with random spaces, so that no layout is special.
func randomJSON(r *rand.Rand, depth int, out *bytes.Buffer) {
	space := func() { out.WriteString([]string{"", "", " ", "\n", "\n  ", "\t", "\r\n"}[r.IntN(7)]) }
	if depth == 0 || r.IntN(3) == 0 {
		out.WriteString([]string{"1", "-2.50e3", "true", "null", `"x"`, `"a,]}{\" b"`, "[]", "{}"}[r.IntN(8)])
		return
	}
	if r.IntN(2) == 0 {
		out.WriteByte('[')
		for i := range r.IntN(4) {
			if i > 0 {
				out.WriteByte(',')
			}
			space()
			randomJSON(r, depth-1, out)
			space()
		}
		out.WriteByte(']')
		return
	}
	randomObject(r, depth, out, nil)
}

func randomObject(r *rand.Rand, depth int, out *bytes.Buffer, special map[string]func()) {
	space := func() { out.WriteString([]string{"", "", " ", "\n", "\n  ", "\t", "\r\n"}[r.IntN(7)]) }
	names := []string{"a", "b", "c d", `e\"f`}
	for name := range special {
		if r.IntN(2) == 0 {
			names = append(names, name)
		}
	}
	r.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
	out.WriteByte('{')
	space()
	for i, name := range names[:r.IntN(len(names)+1)] {
		if i > 0 {
			out.WriteByte(',')
		}
		space()
		out.WriteString(`"` + name + `"`)
		space()
		out.WriteByte(':')
		space()
		if write := special[name]; write != nil {
			write()
		} else {
			randomJSON(r, depth-1, out)
		}
		space()
	}
	out.WriteByte('}')
}

func TestAnyLayoutComesBack(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 5))
	path := settingsFile(t, "")
	for round := range 200 {
		var out bytes.Buffer
		pick := func(texts ...string) string { return texts[r.IntN(len(texts))] }
		randomObject(r, 3, &out, map[string]func(){"hooks": func() {
			out.WriteString("{" + pick("", " ", "\n    "))
			for i, name := range []string{"PreToolUse", "SessionEnd", "Stop"}[:r.IntN(4)] {
				if i > 0 {
					out.WriteString(pick(",", ",\n", " , "))
				}
				out.WriteString(`"` + name + pick(`":`, `": `, "\" :\n"))
				// Only lists of groups belong here.
				out.WriteString(pick("[]", "[ ]", "[\n]", `[{"hooks":[]}]`, "[ {\"matcher\": \"x\",\n\"hooks\":[]} , {} ]"))
			}
			out.WriteString(pick("", " ", "\n  ") + "}")
		}})
		before := out.String()
		if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
			t.Fatal(err)
		}
		record, err := Layout.Install(path, program)
		if err != nil {
			t.Fatalf("round %d: %v in %q", round, err, before)
		}
		if _, all := Layout.Installed(path); !all {
			t.Fatalf("round %d: not installed in %q", round, content(t, path))
		}
		if err := Layout.Uninstall(path, &record); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if got := content(t, path); got != before {
			t.Fatalf("round %d:\n got %q\nwant %q", round, got, before)
		}
	}
}

// Claude Code can write its settings while Pharos installs its hooks.
func TestSettingsThatChangeAtTheSameMoment(t *testing.T) {
	path := settingsFile(t, `{"new":1}`)
	if err := hooks.Replace(path, []byte(`{"old":1}`), []byte(`{"pharos":1}`), 0o600); err == nil || content(t, path) != `{"new":1}` {
		t.Errorf("got %v, %s", err, content(t, path))
	}
	if files, err := os.ReadDir(filepath.Dir(path)); err != nil || len(files) != 1 {
		t.Errorf("%d files, %v", len(files), err)
	}
}
