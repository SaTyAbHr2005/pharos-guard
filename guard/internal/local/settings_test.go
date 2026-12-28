package local

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/words"
)

const purview = `{"label_id": "1a2b3c4d-0000-4000-8000-0000000000aa", "label": "secret"}`

const fullSettings = `{
  "port": 1024,
  "trusted_domains": ["example.com", "*.example.net"],
  "path_labels": [{"pattern": "**/hr/**", "label": "confidential"}],
  "mcp_tools": [
    {"server": "crm", "tool": "export", "effects": ["read"], "labels": ["personal_data"]},
    {"server": "crm", "tool": "import", "effects": ["write"], "labels": []}
  ],
  "detector_timeout_ms": 10,
  "approval_request_hours": 168,
  "approval_use_hours": 1
}`

func TestSettings(t *testing.T) {
	t.Parallel()
	var files Files
	if err := parseSettings(&files, []byte(fullSettings)); err != nil {
		t.Fatal(err)
	}
	want := contracts.Settings{
		TrustedDomains: []string{"example.com", "*.example.net"},
		PathLabels:     []contracts.PathLabel{{Pattern: "**/hr/**", Label: "confidential"}},
		MCPTools: []contracts.MCPTool{
			{Server: "crm", Tool: "export", Effects: []string{"read"}, Labels: []string{"personal_data"}},
			{Server: "crm", Tool: "import", Effects: []string{"write"}, Labels: []string{}},
		},
		DetectorTimeoutMS: 10, ApprovalRequestHours: 168, ApprovalUseHours: 1,
	}
	if files.Port != 1024 || !reflect.DeepEqual(files.Settings, want) {
		t.Errorf("got %+v", files)
	}
}

func TestSettingsRefused(t *testing.T) {
	t.Parallel()
	// "hunter" stands for a private value. No error may repeat it.
	tests := []struct{ name, old, new, want string }{
		{"misspelled setting", `"path_labels"`, `"hunter_labels"`, "line 4: there is no setting with this name"},
		{"misspelled field in a list", `"pattern"`, `"hunter"`, "line 4: there is no setting with this name"},
		{"wrong case", `"port"`, `"Port"`, "line 2: there is no setting with this name"},
		{"twice the same setting", `"port": 1024,`, `"port": 1024, "port": 1024,`, "line 2: not strict JSON"},
		{"a comment", `{`, "{ // hunter\n", "line 1: not strict JSON"},
		{"more after the end", "\n}", "\n} {}", "line 12: not strict JSON"},
		{"port missing", `"port": 1024,`, ``, "port must be"},
		{"port null", `1024`, `null`, "port must be"},
		{"port too low", `1024`, `1023`, "port must be"},
		{"port too high", `1024`, `65536`, "port must be"},
		{"port negative", `1024`, `-1`, "port must be"},
		{"port is text", `1024`, `"hunter"`, "line 2: /port has the wrong type"},
		{"port is a fraction", `1024`, `1024.5`, "line 2: /port has the wrong type"},
		{"port is huge", `1024`, strings.Repeat("9", 400), "line 2: /port has the wrong type"},
		{"domains missing", `"trusted_domains": ["example.com", "*.example.net"],`, ``, "trusted_domains is missing"},
		{"domains null", `["example.com", "*.example.net"]`, `null`, "trusted_domains is missing"},
		{"paths missing", `"path_labels": [{"pattern": "**/hr/**", "label": "confidential"}],`, ``, "path_labels is missing"},
		{"tools null", fullSettings[strings.Index(fullSettings, "[\n") : strings.Index(fullSettings, "],\n  \"det")+1], `null`, "mcp_tools is missing"},
		{"domain with an address", `"example.com"`, `"https://hunter.example"`, "/settings/trusted_domains/0"},
		{"domain twice", `"*.example.net"`, `"example.com"`, "/settings/trusted_domains"},
		{"domains nested deeply", `["example.com", "*.example.net"]`, strings.Repeat("[", 100_000), "line 3: not strict JSON"},
		{"label that does not exist", `"confidential"`, `"hunter"`, "/settings/path_labels/0/label"},
		{"label missing", `, "label": "confidential"`, ``, "/settings/path_labels/0/label"},
		{"pattern empty", `"**/hr/**"`, `""`, "/settings/path_labels/0/pattern"},
		{"tool listed twice", `"import"`, `"export"`, "/mcp_tools/1 is a tool that is already listed"},
		{"tool without a server", `"server": "crm", "tool": "import"`, `"tool": "import"`, "/settings/mcp_tools/1/server"},
		{"tool without effects", `"effects": ["read"], `, ``, "/settings/mcp_tools/0/effects"},
		{"tool with an unknown effect", `["read"]`, `["hunter"]`, "/settings/mcp_tools/0/effects/0"},
		{"tool without labels", `, "labels": []`, ``, "/mcp_tools/1/labels is missing"},
		{"sensitivity label twice", `"detector_timeout_ms": 10,`, `"detector_timeout_ms": 10, "sensitivity_labels": [` + purview + `, ` + purview + `],`, "/sensitivity_labels/1 is a label that is already listed"},
		{"sensitivity label is no GUID", `"detector_timeout_ms": 10,`, `"detector_timeout_ms": 10, "sensitivity_labels": [{"label_id": "secret", "label": "secret"}],`, "/settings/sensitivity_labels/0/label_id"},
		{"unread files unknown", `"detector_timeout_ms": 10,`, `"detector_timeout_ms": 10, "unread_files": "hunter",`, "/settings/unread_files"},
		{"timeout missing", `"detector_timeout_ms": 10,`, ``, "/settings/detector_timeout_ms"},
		{"timeout too short", `: 10,`, `: 9,`, "/settings/detector_timeout_ms"},
		{"timeout too long", `: 10,`, `: 2001,`, "/settings/detector_timeout_ms"},
		{"request hours too long", `168`, `169`, "/settings/approval_request_hours"},
		{"use hours zero", `"approval_use_hours": 1`, `"approval_use_hours": 0`, "/settings/approval_use_hours"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			text := strings.Replace(fullSettings, test.old, test.new, 1)
			if text == fullSettings {
				t.Fatal("the test changes nothing")
			}
			var files Files
			err := parseSettings(&files, []byte(text))
			if err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "hunter") {
				t.Errorf("got %v, want %q without the value", err, test.want)
			}
			if files.Port != 0 || files.Settings.TrustedDomains != nil {
				t.Error("refused settings were kept")
			}
		})
	}
	for _, text := range []string{"", " ", "null", "[]", "1", "{}", "\ufeff" + fullSettings, "\xff", `{"port": "` + "\xff"} {
		if err := parseSettings(&Files{}, []byte(text)); err == nil {
			t.Errorf("%.10q was accepted", text)
		}
	}
}

func TestManySettings(t *testing.T) {
	t.Parallel()
	domains := func(count int) []byte {
		read := settingsFile{Port: DefaultPort, Settings: contracts.Settings{
			PathLabels: []contracts.PathLabel{}, MCPTools: []contracts.MCPTool{},
			DetectorTimeoutMS: 250, ApprovalRequestHours: 24, ApprovalUseHours: 8,
		}}
		for i := range count {
			read.TrustedDomains = append(read.TrustedDomains, fmt.Sprintf("d%d.example.com", i))
		}
		data, err := json.Marshal(read)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if err := parseSettings(&Files{}, domains(10_000)); err != nil {
		t.Errorf("10,000 domains: %v", err)
	}
	if err := parseSettings(&Files{}, domains(10_001)); err == nil {
		t.Error("10,001 domains were accepted")
	}
}

// FuzzFiles gives any content to every reader of a single file.
func FuzzFiles(f *testing.F) {
	files := open(f)
	for i, part := range parts {
		f.Add(i, []byte(read(f, files.Folder+string(os.PathSeparator)+part.name)))
	}
	f.Add(0, []byte(fullSettings))
	f.Add(0, []byte(`{"port": 1, "x": [{}]}`))
	f.Add(3, []byte(keysHeader))
	f.Fuzz(func(t *testing.T, which int, data []byte) {
		if which < 0 || which >= len(parts) {
			return
		}
		var files Files
		if err := parts[which].parse(&files, data); err != nil {
			if !reflect.DeepEqual(files, Files{}) {
				t.Error("a refused file left a value")
			}
			return
		}
		if which == 0 {
			again, err := json.Marshal(settingsFile{files.Settings, files.Port, files.Language})
			if err != nil {
				t.Fatal(err)
			}
			var second Files
			if err := parseSettings(&second, again); err != nil || !reflect.DeepEqual(files, second) {
				t.Errorf("accepted settings do not survive being written again: %v", err)
			}
		}
	})
}

func TestLanguage(t *testing.T) {
	t.Parallel()
	files := open(t)
	path := filepath.Join(files.Folder, "settings.json")
	first := read(t, path)
	if files.Language != words.English || strings.Contains(first, "language") {
		t.Errorf("a new folder has the language %q", files.Language)
	}
	with := func(value string) string {
		return strings.Replace(first, `"port"`, `"language": `+value+`, "port"`, 1)
	}
	for _, language := range words.Languages() {
		text := with(`"` + language + `"`)
		write(t, path, text)
		if files, err := Open(files.Folder); err != nil || files.Language != language {
			t.Errorf("%s: got %+v, %v", language, files, err)
		}
		if read(t, path) != text {
			t.Errorf("%s: the settings were written again", language)
		}
	}
	// The edge says what is wrong. A hook goes on, and its texts are English.
	for _, value := range []string{`"hunter"`, `""`, `7`, `["hunter"]`} {
		write(t, path, with(value))
		_, err := Read(files.Folder)
		want := "settings.json: language must be one of: " + strings.Join(words.Languages(), ", ")
		if err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %s", value, err, want)
		}
		if caller, err := ReadForCaller(files.Folder); err != nil || caller.Port != files.Port || caller.Token != files.Token {
			t.Errorf("%s: a hook cannot ask the edge: %v", value, err)
		}
	}
}
