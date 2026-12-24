package analyse

import (
	"encoding/json/v2"
	"slices"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

func TestPatch(t *testing.T) {
	settings := contracts.Settings{PathLabels: []contracts.PathLabel{{Pattern: "**/hr/**", Label: "confidential"}}}
	analyser := New(settings, Own{Folder: []string{"C:/home/sam/.pharos"}, Patterns: []string{"**/.codex/hooks.json"}})
	const begin, end = "*** Begin Patch\n", "*** End Patch"
	for name, test := range map[string]struct {
		patch string
		want  []string
	}{
		"all kinds": {begin + "*** Add File: a.txt\n+x\n*** Update File: b.txt\n@@\n-x\n+y\n*** Delete File: c.txt\n" + end, []string{
			"write C:/work/a.txt", "write C:/work/b.txt", "delete C:/work/c.txt"}},
		"a move":                 {begin + "*** Update File: a.txt\n*** Move to: hr/b.txt\n@@\n-x\n+y\n" + end, []string{"write C:/work/a.txt", "delete C:/work/a.txt", "write C:/work/hr/b.txt confidential"}},
		"spaces and Windows":     {" " + begin + "  *** Delete File: C:\\x\\a.txt  \n" + end, []string{"delete C:/x/a.txt"}},
		"a folder up":            {begin + "*** Add File: ../a.txt\n+x\n" + end, []string{"write C:/a.txt"}},
		"signs in a name":        {begin + "*** Add File: a[b] $x.txt\n+x\n" + end, []string{"write C:/work/a[b] $x.txt"}},
		"a folder named ~":       {begin + "*** Add File: ~/../a.txt\n+x\n" + end, []string{"write C:/work/a.txt"}},
		"a folder named $HOME":   {begin + "*** Add File: $HOME/../../b.txt\n+x\n" + end, []string{"execute "}}, // not readable, so nothing is allowed
		"text about a patch":     {begin + "*** Update File: a.md\n@@\n *** Delete File: b.txt\n+*** Delete File: c.txt\n" + end, []string{"write C:/work/a.md"}},
		"the files of Pharos":    {begin + "*** Delete File: C:\\home\\sam\\.pharos\\token\n" + end, []string{"delete C:/home/sam/.pharos/token pharos_folder"}},
		"the hooks of an agent":  {begin + "*** Update File: .codex/hooks.json\n@@\n+x\n" + end, []string{"write C:/work/.codex/hooks.json pharos_program"}},
		"no file":                {begin + end, []string{"execute "}},
		"not a patch":            {"hello", []string{"execute "}},
		"an address, not a path": {begin + "*** Add File: file:///C:/a.txt\n+x\n" + end, []string{"execute "}},
	} {
		cwd := "C:/work"
		for _, tool := range []contracts.Tool{{Kind: "file_write", Name: "apply_patch"}, {Kind: "shell", Name: "Bash"}} {
			text := test.patch
			if tool.Kind == "shell" {
				text = "apply_patch '" + text + "'"
			}
			input, err := json.Marshal(map[string]string{"command": text})
			if err != nil {
				t.Fatal(err)
			}
			tool.Input, tool.Cwd = input, &cwd
			var got []string
			for _, effect := range analyser.Effects(tool) {
				line := effect.Type + " " + effect.Target.Value
				for _, label := range effect.Target.Labels {
					line += " " + label
				}
				got = append(got, line)
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("%s, %s:\n got %q\nwant %q", name, tool.Name, got, test.want)
			}
		}
	}
	cwd := "C:/work"
	input := []byte(`{"command":"apply_patch <<'E'\n*** Begin Patch\n*** Add File: a.txt\n+x\n*** End Patch\nE"}`)
	if got := analyser.Effects(contracts.Tool{Kind: "shell", Name: "Bash", Input: input, Cwd: &cwd}); len(got) != 1 || got[0].Target.Value != "C:/work/a.txt" {
		t.Errorf("a here-document: %+v", got)
	}
	input = []byte(`{"command":"cat a.patch | apply_patch"}`)
	if got := analyser.Effects(contracts.Tool{Kind: "shell", Name: "Bash", Input: input, Cwd: &cwd}); got[0].Certainty != unknown && got[len(got)-1].Certainty != unknown {
		t.Errorf("a patch that nobody can see: %+v", got)
	}
}
