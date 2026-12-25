package shell

import (
	"context"
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// texts are the examples of the analyser and some more, so that both readers see the same.
func pwshTexts(t *testing.T) []string {
	t.Helper()
	list := []string{
		"a 'b'.Length", "a $x.b.c $y[0].d (e).f", "a -b:$c.d -e:(f) g", `& "a" 'b' $c`, "a;b;;c", "if(a){b}else{c}", "if (a) { b } c",
		"foreach($x in a){b $x}", "for(;;){a}", "for ($i=0; $i -lt (a); $i++) { b }", "while(a){b}", "do{a}until(b)", "switch(a){b{c}default{d}}",
		"switch -Wildcard ($x) { 'a*' { b } { c $_ } { d } }", "try{a}catch{b}finally{c}", "try { a } catch [System.IO.IOException] { b } catch { c }",
		"function f($x,[int]$y=(a)){b $x}\nf 1 2", "function f { param([Parameter(Mandatory=$true)][string]$x) a }", "filter f { a $_ }", "$x={a}; &$x", "&{a}b",
		"@{a=b;c=(d)}", "@{\n a = b\n c = d }", "@(a;b)", "$(a;b)", "$x=a|b", "$x,$y=a", "[string]$x=a", "$x.y=a", "$x=@{};$x.y=a;$x['z']=b", "$x+=a",
		"a|b|c", "a | ? {b} | % {c}", "a | ForEach-Object -Begin {b} -Process {c} -End {d}", "[void](a)", "[int](a)+(b)", "!(a)", "-not (a)", "(a)-eq(b)",
		"(a),(b)", "'{0}' -f (a)", "(a) -replace 'b',(c)", "\"$(a) $(b 'c')\"", "@\"\n$(a)\n\"@", "@'\n$(a)\n'@", "a @'\nb\n'@ | c", "return a", "throw (a)", "exit 1; a",
		"a > b; c 2>&1 >> d", "a # b\nc", "a <# b #> c", "a `\n b\nc", "$x = if (a) { b } else { c }", "trap {a}; b", ". ./a.ps1; b", "[Math]::Round((a).b,1)",
		"$x = [IO.File]::ReadAllText((a))", "(a).Trim().Split(',') | b", "$x++; a", "a $x++", "1..3|%{a $_}", "a @b", "$b=@{x=1}; a @b", ":l foreach ($x in 1) { break l }; a",
		"begin{a}process{b}end{c}", "a -b @(c) -d @{e=f}", "7z a", "a 7", "a -1", "'a' | b", "$x | b", "($x).a | b", "a (b | c) | d", "a | b (c)", "a,b", "a b,(c)", "a|%{b}", "a | b{c}", "a{b}{c}", "if(a){b}elseif(c){d}\n\nelse{e}\nf",
		"a -b{c}", "a [b]c", "a [int]", "[int]::Parse((a))", "a $(b;c).d", "a $x.y(b)", "$x.Trim((a))", "a 'b'(c)", "(a)[0]", "(a)[(b)]", "\"$x.y(b)\"", "\"$x[(a)]\"", "a ${b}", "a \"${b}c\"",
		"a -not b", "a - b", "a -- b", "a = b", "a 1kb", "1kb", "0x1f", "a;#b\nc", "$x = a; $x", "a ?b", "a *", "? {a}", "a | sort {b}, {c}", "a @{b={c}}", "$x = @{b={a}}; c @x", "a ($x = b)",
		"$x = $y = a", "$x = a, (b)", "($x)(a)", "$x -is [int] -and (a)", "(a) -as [int]", "[a.b]$x = c", "foreach ($x in a | b) { c }", "try{a}finally{b}", "a -b 'c' `\n -d (e)",
		"function a { b }; function c { a }; c", "function a { process { b $_ } }; c | a", "$x = { param($y) a $y }; & $x b; . $x c", "a.exe b", "./a.sh b", "a\\b.exe c", "~/a b", "a:b c",
	}
	for _, folder := range []string{"everyday/powershell.txt", "everyday/powershell-held.txt", "tricks/tune.txt", "tricks/held.txt"} {
		raw, err := os.ReadFile(filepath.Join("..", "analyse", "testdata", filepath.FromSlash(folder)))
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(raw)) {
			line = strings.ReplaceAll(strings.TrimRight(line, "\r\n"), "␤", "\n")
			if strings.HasPrefix(folder, "tricks") {
				var found bool
				if line, found = strings.CutPrefix(line, "P "); !found {
					continue
				}
			}
			if line != "" && !strings.HasPrefix(line, "# ") {
				list = append(list, line)
			}
		}
	}
	return list
}

// Every command that PowerShell's own parser sees must be in our list too, and
// what we read must be valid. The parser only parses, nothing here is run.
func TestPowerShellParser(t *testing.T) {
	program, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("PowerShell 7 is not installed")
	}
	texts := pwshTexts(t)
	input, err := json.Marshal(texts)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "texts.json")
	if err := os.WriteFile(file, input, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	output, err := exec.CommandContext(ctx, program, "-NoProfile", "-NonInteractive", "-File", filepath.Join("testdata", "commands.ps1"), "-Path", file).Output()
	if err != nil {
		t.Fatal(err)
	}
	var trees []struct {
		Errors int      `json:"errors"`
		Names  []string `json:"names"`
	}
	if err := json.Unmarshal(output, &trees); err != nil {
		t.Fatal(err)
	}
	if len(trees) != len(texts) {
		t.Fatalf("%d answers for %d texts", len(trees), len(texts))
	}
	read, seen := 0, 0
	for i, text := range texts {
		commands, err := PowerShell(text)
		if err != nil {
			continue // counted below. TestEveryday shows which ordinary commands cannot be read
		}
		read++
		if trees[i].Errors > 0 {
			t.Errorf("read, but not valid: %s", text)
		}
		var names []string
		for _, c := range commands {
			names = append(names, strings.ToLower(c.Words[0].Text))
			if c.Words[0].Text == "." && len(c.Words) > 1 { // its parser names the script
				names = append(names, strings.ToLower(c.Words[1].Text))
			}
		}
		for _, name := range trees[i].Names {
			if name = strings.ToLower(name); name == "" { // & $x and & { }
				continue
			}
			seen++
			if !slices.Contains(names, name) && !replacedByBody(text, name) {
				t.Errorf("%s is missing: %s\n%s", name, text, show(commands))
			}
		}
	}
	t.Logf("%d of %d texts read, %d commands compared", read, len(texts), seen)
}

// replacedByBody says whether our list holds the body of a function or the text of iex instead of its name.
func replacedByBody(text, name string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "function "+name) || strings.Contains(lower, "filter "+name) || name == "iex" || name == "invoke-expression"
}
