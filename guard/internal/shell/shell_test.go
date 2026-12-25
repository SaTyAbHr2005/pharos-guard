package shell

import (
	"strings"
	"testing"
	"time"
)

type reader func(string) ([]Command, error)

// show writes commands in a short form: one command per line, "| " before a piped one and "|~ " before a loose
// one, [ ] around each word, then the redirects and the input. d, f, g and q after a word stand for Dynamic,
// From, Glob and Quoted.
func show(commands []Command) string {
	var b strings.Builder
	word := func(w Word) {
		b.WriteString("[" + w.Text + "]")
		if w.Dynamic {
			b.WriteString("d")
		}
		if w.From != nil {
			b.WriteString("f")
		}
		if w.Glob {
			b.WriteString("g")
		}
		if w.Quoted {
			b.WriteString("q")
		}
	}
	for i, c := range commands {
		if i > 0 {
			b.WriteString("\n")
		}
		switch {
		case c.Loose:
			b.WriteString("|~ ")
		case c.Piped:
			b.WriteString("| ")
		}
		for _, w := range c.Words {
			word(w)
		}
		for _, r := range c.Redirects {
			switch {
			case r.Append:
				b.WriteString(" >>")
			case r.Write:
				b.WriteString(" >")
			default:
				b.WriteString(" <")
			}
			word(r.Target)
		}
		if c.Input != nil {
			b.WriteString(" <<<")
			word(*c.Input)
		}
	}
	return b.String()
}

type readCase struct{ name, text, want string }

func runCases(t *testing.T, read reader, cases []readCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := read(c.text)
			if err != nil {
				t.Fatalf("%q: %v", c.text, err)
			}
			// The older cases do not say where an unknown word comes from.
			if text := show(got); text != c.want && strings.ReplaceAll(text, "]df", "]d") != c.want {
				t.Errorf("%q\n got: %s\nwant: %s", c.text, text, c.want)
			}
		})
	}
}

func runErrors(t *testing.T, read reader, cases map[string]string) {
	t.Helper()
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := read(text)
			if err == nil {
				t.Fatalf("%q was read as\n%s", text, show(got))
			}
			if got != nil {
				t.Errorf("commands came with the error: %s", show(got))
			}
			if strings.Contains(text, "zzz") && strings.Contains(err.Error(), "zzz") {
				t.Errorf("the error repeats the text: %v", err)
			}
		})
	}
}

// Both readers share these limits.
func TestLimits(t *testing.T) {
	bad := map[string]string{
		"empty":                "",
		"only spaces":          " \t\n ",
		"only a comment":       "# a",
		"too long":             "echo " + strings.Repeat("a", maxText),
		"invalid UTF-8":        "echo \xff",
		"NUL":                  "echo a\x00b",
		"escape character":     "echo \x1b[0m",
		"delete character":     "echo \x7f",
		"C1 control character": "echo \u0085x",
		"too many commands":    strings.Repeat("a;", maxCommands+1),
		"too many inner ones":  strings.Repeat("a $(b);", maxCommands/2+1),
		"too many words":       "a" + strings.Repeat(" b", maxWords),
		"too many redirects":   "a" + strings.Repeat(" >b", maxRedirects+1),
		"nested too deep":      strings.Repeat("echo $(", maxDepth+1) + "a" + strings.Repeat(")", maxDepth+1),
		"endless nesting":      strings.Repeat("$(", 30000),
		"endless groups":       strings.Repeat("( ", 30000),
		"secret in the error":  "zzz 'zzz",
	}
	good := map[string]string{
		"most commands":  strings.Repeat("a;", maxCommands),
		"most words":     "a" + strings.Repeat(" b", maxWords-1),
		"most redirects": "a" + strings.Repeat(" >b", maxRedirects),
		"deepest":        strings.Repeat("echo $(", maxDepth) + "a" + strings.Repeat(")", maxDepth),
		"longest":        "echo " + strings.Repeat("a", maxText-5),
	}
	for name, read := range map[string]reader{"Bash": Bash, "PowerShell": PowerShell} {
		t.Run(name, func(t *testing.T) {
			runErrors(t, read, bad)
			for name, text := range good {
				if _, err := read(text); err != nil {
					t.Errorf("%s: %v", name, err)
				}
			}
		})
	}
}

// The caller waits for the answer, so no text may take long. The limit is wide because test machines are slow.
func TestSpeed(t *testing.T) {
	line := "a" + strings.Repeat(" b", 150) + "\n"
	for name, text := range map[string]string{
		"many words":      strings.Repeat(line, 190),
		"many variables":  strings.Repeat("a"+strings.Repeat(" $b", 100)+"\n", 190),
		"many dollars":    "a '" + strings.Repeat("$H", 30000) + "'",
		"many parameters": strings.Repeat("a"+strings.Repeat(" ${b}", 60)+"\n", 190),
		"many brackets":   strings.Repeat("$(", 30000),
		"many quotes":     "a " + strings.Repeat(`"" `, 1999),
		"many braces":     "a " + strings.Repeat("{b", 30000),
	} {
		for shell, read := range map[string]reader{"Bash": Bash, "PowerShell": PowerShell} {
			start := time.Now()
			_, err := read(text)
			if took := time.Since(start); took > slower*2*time.Second {
				t.Errorf("%s, %s: %v (error: %v)", shell, name, took, err)
			} else {
				t.Logf("%s, %s: %v (error: %v)", shell, name, took, err)
			}
		}
	}
}

func TestChangesRun(t *testing.T) {
	for _, name := range []string{
		"PATH", "path", "Path", "LD_PRELOAD", "LD_LIBRARY_PATH", "DYLD_INSERT_LIBRARIES", "BASH_ENV", "ENV", "IFS",
		"PROMPT_COMMAND", "PYTHONPATH", "PYTHONSTARTUP", "NODE_OPTIONS", "GIT_SSH_COMMAND", "GIT_DIR", "PERL5OPT", "PERL5LIB",
		"RUBYOPT", "HOME", "USERPROFILE", "PS4", "PSModulePath", "HTTPS_PROXY", "npm_config_registry", "PIP_INDEX_URL",
		"LESSOPEN", "JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS", "GOFLAGS", "RUSTC_WRAPPER", "TMPDIR", "SHELL", "EDITOR",
	} {
		if !ChangesRun(name) {
			t.Errorf("%s passes as harmless", name)
		}
	}
	for _, name := range []string{"FOO", "x", "NODE_ENV", "CI", "DEBUG", "PORT", "VERSION", "LANG", "LC_ALL", "TERM", "name"} {
		if ChangesRun(name) {
			t.Errorf("%s is refused", name)
		}
	}
}

func fuzz(f *testing.F, read reader, seeds []string) {
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		began := time.Now()
		commands, err := read(text)
		if took := time.Since(began); took > slower*5*time.Second {
			t.Fatalf("it took %v", took)
		}
		if err != nil {
			if commands != nil {
				t.Fatal("commands came with an error")
			}
			return
		}
		if len(commands) == 0 || len(commands) > maxCommands || commands[0].Piped && !commands[0].Loose {
			t.Fatalf("%d commands, or the first one is piped", len(commands))
		}
		for _, c := range commands {
			if len(c.Words) == 0 || len(c.Words) > maxWords {
				t.Fatalf("%d words", len(c.Words))
			}
			for _, w := range c.Words {
				if strings.Contains(w.Text, cut) || w.From != nil && (!w.Dynamic || !strings.Contains(w.Text, w.From.Mark)) {
					t.Fatalf("a wrong word: %+v", w)
				}
			}
		}
	})
}
