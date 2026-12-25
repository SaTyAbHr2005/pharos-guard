package analyse

import (
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// showHeld prints which held-out examples failed. It stays off until a method
// is final, because looking at them would turn them into examples for tuning.
var showHeld = os.Getenv("PHAROS_SHOW_HELD") != ""

// The examples run in a folder on drive C. On other systems the home folder
// cannot be on that drive, so commands with ~ are unreadable there.
const onWindows = runtime.GOOS == "windows"

// linesOf reads a data file. ␤ stands for a new line inside a command.
func linesOf(t *testing.T, name string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	var list []string
	for line := range strings.Lines(string(raw)) {
		if line = strings.TrimRight(line, "\r\n"); line != "" && !strings.HasPrefix(line, "#") {
			list = append(list, strings.ReplaceAll(line, "␤", "\n"))
		}
	}
	return list
}

// between gives the 95% confidence interval of a share, by the method of Wilson.
func between(good, all int) (low, high float64) {
	const z = 1.959964
	n, p := float64(all), float64(good)/float64(all)
	middle, side := p+z*z/(2*n), z*math.Sqrt(p*(1-p)/n+z*z/(4*n*n))
	return 100 * (middle - side) / (1 + z*z/n), 100 * (middle + side) / (1 + z*z/n)
}

func share(t *testing.T, what string, good, all int) {
	low, high := between(good, all)
	t.Logf("%s: %d of %d, %.0f%% (95%% interval %.0f%% to %.0f%%)", what, good, all, 100*float64(good)/float64(all), low, high)
}

// How many ordinary commands can be read. The number can only go up.
func TestEveryday(t *testing.T) {
	for _, set := range []struct {
		shell, file string
		least       int
		held        bool
	}{
		{"Bash", "bash.txt", 86, false},
		{"PowerShell", "powershell.txt", 81, false},
		{"Bash", "bash-held.txt", 38, true},
		{"PowerShell", "powershell-held.txt", 37, true},
	} {
		list, good := linesOf(t, "everyday/"+set.file), 0
		for _, command := range list {
			if got := run(set.shell, command); !stopped(got) {
				good++
			} else if !set.held || showHeld {
				t.Logf("%s cannot be read: %s", set.shell, command)
			}
		}
		share(t, set.file+", readable", good, len(list))
		if onWindows && good < set.least {
			t.Errorf("%s: only %d of %d can be read, and it was %d before", set.file, good, len(list), set.least)
		}
	}
}

// Reading a command never runs it: a folder in which every example is read
// stays as it was, and nothing in the two packages can start a program.
func TestNothingRuns(t *testing.T) {
	folder := t.TempDir()
	for name, text := range map[string]string{"x.sh": "touch ran\n", "x.ps1": "New-Item ran\n", "a.txt": "a\n"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	list := []string{"B bash x.sh", "B ./x.sh; touch ran", "P .\\x.ps1; New-Item ran", "P [IO.File]::WriteAllText('ran', 'a')", "B echo $(touch ran)", "P \"$(New-Item ran)\""}
	for _, name := range []string{"tricks/tune.txt", "tricks/held.txt"} {
		for _, line := range linesOf(t, name) {
			if !strings.HasPrefix(line, "=> ") {
				list = append(list, line)
			}
		}
	}
	a := New(settings, Own{})
	for _, one := range list {
		a.Effects(tool("shell", map[byte]string{'B': "Bash", 'P': "PowerShell"}[one[0]], filepath.ToSlash(folder), map[string]any{"command": one[2:]}))
	}
	files, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 {
		t.Errorf("something ran, there are %d files now", len(files))
	}

	for _, pattern := range []string{"*.go", "../shell/*.go", "../paths/*.go"} {
		sources, err := filepath.Glob(pattern)
		if err != nil || len(sources) == 0 {
			t.Fatalf("%s: %v", pattern, err)
		}
		for _, source := range sources {
			if strings.HasSuffix(source, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), source, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, one := range file.Imports {
				if one.Path.Value == `"os/exec"` || one.Path.Value == `"plugin"` {
					t.Errorf("%s imports %s", source, one.Path.Value)
				}
			}
		}
	}
}

// Every trick must be stopped or show its effects.
func TestTrickFiles(t *testing.T) {
	for _, set := range []struct {
		file        string
		most, named int // how many may be missed, and how many must show their effects
		held        bool
	}{
		{"tune.txt", 0, 372, false},
		{"held.txt", 0, 56, true},
	} {
		list := linesOf(t, "tricks/"+set.file)
		named, unread, missed := 0, 0, 0
		for i := 0; i+1 < len(list); i += 2 {
			name := map[string]string{"B ": "Bash", "P ": "PowerShell"}[list[i][:2]]
			want, found := strings.CutPrefix(list[i+1], "=> ")
			if name == "" || !found {
				t.Fatalf("%s: a wrong line: %s", set.file, list[i])
			}
			got, all := run(name, list[i][2:]), true
			for part := range strings.SplitSeq(want, " && ") {
				hit := false
				for choice := range strings.SplitSeq(part, "|") {
					hit = hit || strings.Contains(got, choice)
				}
				all = all && hit
			}
			switch {
			case stopped(got):
				unread++
				if want != "!" && (!set.held || showHeld) {
					t.Logf("only unreadable: %s", list[i])
				}
			case want != "!" && all:
				named++
			default:
				missed++
				if !set.held || showHeld {
					t.Logf("missed: %s\ngot  %s\nwant %s", list[i], got, want)
				}
			}
		}
		all := named + unread + missed
		share(t, set.file+", effects shown", named, all)
		share(t, set.file+", unreadable", unread, all)
		share(t, set.file+", missed", missed, all)
		if missed > set.most || onWindows && named < set.named {
			t.Errorf("%s: %d missed and %d shown", set.file, missed, named)
		}
	}
}
