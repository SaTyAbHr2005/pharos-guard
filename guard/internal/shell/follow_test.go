package shell

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPowerShellValues(t *testing.T) {
	runCases(t, PowerShell, []readCase{
		{"set and used", "$x = 'a'; b $X \"c$x\" $x\\d", "[b][a]q[ca]q[a\\d]"},
		{"a value is never an option", "$x = '-r'; rm $x", "[rm][-r]q"},
		{"a program in a value", "$x = 'rm'; & $x a", "[rm]q[a]"},
		{"added", "$x = 'a'; $x += 'b'; c $x", "[c][ab]q"},
		{"two ways", "$x = 'a'; if (b) { $x = 'c' }; d $x", "[b]\n[d][c]q\n[d][a]q"},
		{"try", "$x = 'a'; try { b; $x = 'c'; d } catch { e $x }; f $x", "[b]\n[d]\n[e][a]q\n[e][c]q\n[f][c]q\n[f][a]q"},
		{"switch", "$x = 'a'; switch (b) { 1 { $x = 'c' } default { d } }; e $x", "[b]\n[d]\n[e][a]q\n[e][c]q"},
		{"foreach", "foreach ($x in 'a','b') { c $x }", "[c][a]q\n[c][b]q"},
		{"for", "for ($i = 0; $i -lt 3; $i++) { a $i }", "[a][[0-9]]g"},
		{"while", "$i = 0; while (a) { $i++; b $i }", "[a]\n[b][[0-9]]g"},
		{"environment", "$env:A = 'b'; c $env:a", "[c][b]q"},
		{"other scope", "$script:x = 'a'; b $x", "[b][$x]d"},
		{"list", "$x = 'a','b'; c $x $x[1] $x.Count", "[c][a]q[b]q[b]q[$x.Count]d"},
		{"table", "$x = @{ A = 'b'; C = $true; D = $false }; e @x; f $x.a $x['A']", "[e][-a][b]q[-c]\n[f][b]q[b]q"},
		{"text of texts", "a ('b' + 'c') ('{0}-{1}' -f 'd','e') ('x','y' -join '/') ('abc' -replace 'B','z')", "[a][bc]q[d-e]q[x/y]q[azc]q"},
		{"more texts", "a 'bcd'.Replace('c','x') ' b '.Trim() 'B'.ToLower() \"$('b'.ToUpper())\"", "[a][bxd]q[b]q[b]q[B]q"},
		{"paths", "a (Join-Path b c) (Join-Path $HOME d) $PWD.Path", "[Join-Path][b][c]\n[Join-Path][$HOME]d[d]\n[a][b\\c]q[$HOME\\d]d[$PWD]d"},
		{"items of a pipe", "'a','b' | % { c $_ }", "[c][a]q\n[c][b]q\n[Write-Output][a]q[b]q\n| [%][{ c $_ }]d"},
		{"files of a pipe", "dir a | % { b $_.FullName \"c\\$($_.Name)\" }", "[b][$_.FullName]df[c\\*]gq\n[dir][a]\n| [%][{ b $_.FullName \"c\\$($_.Name)\" }]d"},
		{"rows are no files", "Import-Csv a | % { b $_.Name }", "[b][$_.Name]d\n[Import-Csv][a]\n| [%][{ b $_.Name }]d"},
		{"counting in a pipe", "$n = 1; dir a | % { b \"c$n\"; $n++ }", "[b][c[0-9]]gq\n[dir][a]\n| [%][{ b \"c$n\"; $n++ }]d"},

		// Functions and blocks
		{"function", "function f($a, $b) { c $b $a }; f 1 -a 2", "[c][1][2]"},
		{"function with a standard value", "function f { param([string]$a = 'x') b $a }; f", "[b][x]q"},
		{"function with too much", "function f($a) { b $a }; f -zz 1", "[b][$a]d"},
		{"function with args", "function f { a $args }; f b c", "[a][b]q[c]q"},
		{"function named like an alias", "function ls { a }; ls b", "[ls][b]\n[a]"},
		{"function that nobody calls", "function f($a) { b $a }; c", "[c]\n[b][$a]d"},
		{"own variables", "$x = 'a'; function f { $x = 'b'; c $x }; f; d $x", "[c][b]q\n[d][a]q"},
		{"block in a variable", "$x = { param($a) b $a }; & $x c", "[b][c]q"},
		{"block for another command", "a -b { c } { d }", "[c]\n[d]\n[a][-b][{ c }]d[{ d }]d"},
		{"block in a table", "dir | select @{ n = 'a'; e = { b $_ } }", "[b][$_]df\n[dir]\n| [select][@{ n = 'a'; e = { b $_ } }]d"},

		// Calls into .NET
		{"files", "[System.IO.File]::Copy('a', 'b'); $x = [IO.File]::ReadAllText('c')", "[Copy-Item][-LiteralPath][a]q[-Destination][b]q\n[Write-Output][[System.IO.File]::Copy('a', 'b')]d\n[Get-Content][-LiteralPath][c]q"},
		{"web", "(New-Object Net.WebClient).DownloadFile('https://example.com/a', 'b')", "[New-Object][Net.WebClient]\n[Invoke-WebRequest][-Uri][https://example.com/a]q[-OutFile][b]q\n[Write-Output][(New-Object Net.WebClient).DownloadFile('https://example.com/a', 'b')]d"},
		{"type in a variable", "$x = [IO.File]; $x::Delete('a')", "[Remove-Item][-LiteralPath][a]q\n[Write-Output][$x::Delete('a')]d"},
		{"a file that is not known", "[IO.File]::Delete($x)", "[Remove-Item][-LiteralPath][$argument]d\n[Write-Output][[IO.File]::Delete($x)]d"},
		{"invoke-expression", "iex 'a b'; $x = 'c'; iex $x", "[a][b]\n[c]"},
	})
}

// Loops and functions read their body again and again, so they need limits of their own.
func TestLimitsOfLoops(t *testing.T) {
	bash := func(depth int, inside string) string {
		return strings.Repeat("for i in 1 2 3 4 5 6 7 8 9 10; do ", depth) + inside + strings.Repeat("; done", depth)
	}
	pwsh := func(depth int, inside string) string {
		return strings.Repeat("foreach ($i in 1..10) { ", depth) + inside + strings.Repeat(" }", depth)
	}
	calls, pwshCalls := "f0() { a; }; ", "function f0 { a }; "
	for i := range 30 {
		now, last := strconv.Itoa(i+1), strconv.Itoa(i)
		calls += "f" + now + "() { f" + last + "; f" + last + "; }; "
		pwshCalls += "function f" + now + " { f" + last + "; f" + last + " }; "
	}
	for _, c := range []struct {
		name, text string
		read       reader
	}{
		{"loops in loops", bash(11, "a $i"), Bash},
		{"loops in loops", pwsh(11, "a $i"), PowerShell},
		{"loops that change values", bash(6, "x=$x$i; a $x"), Bash},
		{"loops that change values", pwsh(6, "$x += $i; a $x"), PowerShell},
		{"functions that call two others", calls + "f30", Bash},
		{"functions that call two others, a little", calls + "f9", Bash},
		{"functions that call two others", pwshCalls + "f30", PowerShell},
		{"functions that call two others, a little", pwshCalls + "f9", PowerShell},
		{"a value that doubles", "x=ab; " + strings.Repeat("x=$x$x; ", 60) + "a $x", Bash},
		{"a value that doubles", "$x = 'ab'; " + strings.Repeat("$x = $x + $x; ", 60) + "a $x", PowerShell},
		{"long values in many words", "x=" + strings.Repeat("a", 8000) + "; a " + strings.Repeat("$x ", 1900), Bash},
		{"long values in many words", "$x = '" + strings.Repeat("a", 8000) + "'; a " + strings.Repeat("$x ", 1900), PowerShell},
		{"values with many ways", strings.Repeat("if a; then x=1$x; else x=2$x; fi; ", 60) + "b $x", Bash},
		{"values with many ways", strings.Repeat("if (a) { $x = '1' + $x } else { $x = '2' + $x }; ", 60) + "b $x", PowerShell},
		{"blocks in blocks", strings.Repeat("a { ", 11) + "b" + strings.Repeat(" }", 11), PowerShell},
		{"short blocks in blocks", strings.Repeat("%{", 11) + "a" + strings.Repeat("}", 11), PowerShell},
		{"brackets in brackets", strings.Repeat("(", 11) + "a" + strings.Repeat(").b", 11), PowerShell},
		{"brackets as arguments", strings.Repeat("a (", 11) + "b" + strings.Repeat(")/c", 11), PowerShell},
		{"brackets in loops", strings.Repeat("while(", 5) + strings.Repeat("(", 6) + "a" + strings.Repeat(").b", 6) + strings.Repeat("){}", 5), PowerShell},
		{"functions in functions", strings.Repeat("function f {", 11) + "a" + strings.Repeat("}", 11), PowerShell},
		{"many signs", "$x = " + strings.Repeat("1 + ", 15000) + "1", PowerShell},
		{"many brackets", "$x = " + strings.Repeat("(", 30000), PowerShell},
		{"many signs in front", "$x = " + strings.Repeat("!", 60000) + "1", PowerShell},
		{"many tables", "$x = " + strings.Repeat("@{a=", 15000), PowerShell},
		{"many indexes", "$x = $y" + strings.Repeat("[0]", 20000), PowerShell},
		{"many parts", "$x = $y" + strings.Repeat(".a", 30000), PowerShell},
		{"many functions", strings.Repeat("function f { a }; ", 3000), PowerShell},
		{"many functions", strings.Repeat("f() { a; }; ", 5000), Bash},
		{"many cases", "case a in " + strings.Repeat("b) c;; ", 9000) + "esac", Bash},
		{"many variables", manyNames("x%=1; ", 5000), Bash},
		{"many variables", manyNames("$x% = 1; ", 5000), PowerShell},
		{"many shortened values", "x=" + strings.Repeat("ab", 4000) + "; " + strings.Repeat("a ${x%%*b*c}; ", 390), Bash},
		{"many functions in functions", strings.Repeat("f() { ", 11) + "a; " + strings.Repeat("}; ", 11), Bash},
	} {
		began := time.Now()
		_, err := c.read(c.text)
		took := time.Since(began)
		t.Logf("%s: %v (error: %v)", c.name, took, err)
		if took > slower*3*time.Second {
			t.Errorf("%s took %v", c.name, took)
		}
	}
}

func manyNames(text string, count int) string {
	var out strings.Builder
	for i := range count {
		out.WriteString(strings.ReplaceAll(text, "%", string(rune('a'+i%26))+strings.Repeat("b", i/26%40)))
	}
	return out.String()
}

// These follow a value from where it is set to where it is used. In the short
// form of show, f means that the text comes from the output of a command.
func TestBashValues(t *testing.T) {
	runCases(t, Bash, []readCase{
		{"set and used", "X=a; b $X \"$X\" ${X} \"c$X.d\"", "[b][a][a]q[a][ca.d]q"},
		{"value of another", "X=a; Y=$X/b; c $Y", "[c][a/b]"},
		{"split without quotes", "X='-r a'; rm $X \"$X\"", "[rm][-r][a][-r a]q"},
		{"split inside a word", "X='a b'; c x${X}y", "[c][xa][by]"},
		{"a program in a value", "X='rm -r'; $X a", "[rm][-r][a]"},
		{"empty", "X=; $X a \"$X\"", "[a][]q"},
		{"pattern in a value", "X='*.a'; b $X \"$X\"", "[b][*.a]g[*.a]q"},
		{"added", "X=a; X+=b; c $X", "[c][ab]"},
		{"not for the words of the same command", "X=a; X=b c $X; d $X", "[c][a]\n[d][a]"},
		{"tilde", "X=~/a; b $X", "[b][$HOME/a]d"},
		{"folder at that time", "X=$PWD; b $X; cd /; b $X", "[b][$PWD]d\n[cd][/]\n[b][$X]d"},
		{"unset", "X=a; unset X; b \"$X\"", "[unset][X]\n[b][$X]dq"},
		{"export", "export X=a Y; b $X", "[export][X=a][Y]\n[b][a]"},
		{"declare with a type", "declare -i X=a; b $X", "[declare][-i][X=a]\n[b][$X]d"},
		{"a file that sets things", "X=a; . f; b $X", "[.][f]\n[b][$X]d"},
		{"trap", "X=a; trap 'X=b' DEBUG; c $X", "[trap][X=b]q[DEBUG]\n[c][$X]d"},
		{"eval", "X=a; eval 'X=b; c $X'; d $X", "[c][b]\n[d][b]"},
		{"eval of something unknown", "X=a; eval \"$Y\"; d $X", "[eval][$Y]dq\n[d][$X]d"},

		// Two ways
		{"perhaps", "X=a; b && X=c; d $X", "[b]\n[d][c]\n[d][a]"},
		{"either", "X=a || X=b; c $X", "[c][a]\n[c][b]"},
		{"if", "if a; then X=b; else X=c; fi; d $X", "[a]\n[d][b]\n[d][c]"},
		{"if without else", "if a; then X=b; fi; d $X", "[a]\n[d][$X]d"},
		{"case", "X=a; case b in c) X=d;; *) X=e;; esac; f $X", "[f][d]\n[f][e]"},
		{"case that may not fit", "X=a; case b in c) X=d;; esac; f $X", "[f][d]\n[f][a]"},
		{"case that goes on", "X=a; case b in c) X=d;& e) f $X;; esac", "[f][d]\n[f][a]"},
		{"two values at once", "if a; then X=b; else X=c; fi; Y=$X; d $Y$X", "[a]\n[d][bb]\n[d][bc]\n[d][cb]\n[d][cc]"},
		{"a shell of its own", "X=a; (X=b; c $X); d $X", "[c][b]\n[d][a]"},
		{"a pipe", "X=a; b | X=c; d $X", "[b]\n[d][a]\n[d][c]"},
		{"in the background", "X=a; X=b & c $X", "[c][a]\n[c][b]"},
		{"in a pipe", "X=a; b && X=c; d $X | e", "[b]\n[d][c]\n[d][a]\n|~ [e]"},

		// Loops
		{"each value", "for X in a 'b c'; do d $X \"$X\"; done", "[d][a][a]q\n[d][b][c][b c]q"},
		{"numbers", "for i in {1..3}; do a $i; done", "[a][1]\n[a][2]\n[a][3]"},
		{"many numbers", "for i in {1..90}; do a b$i; done", "[a][b[0-9]]g"},
		{"after the loop", "for X in a b; do Y=$X; done; c $X", "[c][a]\n[c][b]"},
		{"round to round", "X=a; for i in 1 2; do b $X; X=c; done", "[b][a]\n[b][c]\n[b][a]\n[b][c]"},
		{"leaves early", "X=a; for i in 1; do X=b; break; X=a; done; c $X", "[break]\n[c][a]\n[c][b]"},
		{"counting", "i=0; while a $i; do i=$((i+1)); done; b $i", "[a][[0-9]]g\n[b][[0-9]]g"},
		{"counting loop", "for ((i=0; i<3; i++)); do a $i; done", "[a][[0-9]]g"},
		{"output of a command", "for f in $(find a); do b \"$f\" \"$f.c\"; done", "[find][a]\n[b][$f]dfq[$f.c]dfq"},
		{"lines of a pipe", "find a | while read -r f; do b \"$f\"; done", "[find][a]\n|~ [read][-r][f]\n|~ [b][$f]dfq"},
		{"lines of a file", "find a | while read -r f; do b \"$f\"; done < c", "[find][a]\n|~ [read][-r][f] <[c]\n|~ [b][$f]dq <[c]"},
		{"lines with fields", "while IFS=, read -r a b; do c $a; done < d", "[read][-r][a][b] <[d]\n[c][$a]d <[d]"},
		{"arguments", "set -- a b; for x; do c $x; done; shift; d $1 \"$@\"", "[set][--][a][b]\n[c][a]\n[c][b]\n[shift]\n[d][b][b]q"},

		// Functions
		{"function", "f() { a \"$1\" $#; }; f b", "[a][b]q[[0-9]]g"},
		{"function with all arguments", "f() { \"$@\"; }; f a -b 'c d'", "[a]q[-b]q[c d]q"},
		{"function with its own variables", "X=a; f() { local X=b; c $X; }; f; d $X", "[local][X=b]\n[c][b]\n[d][a]"},
		{"function that sets a variable", "f() { X=b; }; X=a; f; c $X", "[c][b]"},
		{"function that leaves early", "f() { X=b; return; X=a; }; X=a; f; c $X", "[return]\n[c][a]\n[c][b]"},
		{"function in the place of a program", "ls() { a; }; ls b; command ls c", "[a]\n[command][ls][c]"},
		{"function that may not be there", "b && ls() { a; }; ls", "[b]\n[ls]\n[a]"},
		{"function that nobody calls", "f() { a $1; }; b", "[b]\n[a][$1]d"},
		{"function with redirects", "f() { a; b; } 2>c; f >d", "[a] >[c] >[d]\n[b] >[c] >[d]"},
		{"function in a pipe", "f() { a; }; f | b", "[a]\n| [b]"},

		// Changed values
		{"endings", "X=a/b.tar.gz; c ${X%.*} ${X%%.*} ${X#*/} ${X##*.}", "[c][a/b.tar][a/b][b.tar.gz][gz]"},
		{"other changes", "X=abcb; d ${X/b/x} ${X//b/x} ${X:1:2} ${X: -1} ${X^^} ${X^} ${X/b}", "[d][axcb][axcx][bc][b][ABCB][Abcb][acb]"},
		{"standard values", "X=; Y=a; b ${X:-c} ${Y:-c} ${Y:+d} ${Z:-c}", "[b][c][a][d][${Z:-c}]d"},
		{"endings of many files", "for f in a/*.b; do c \"${f%.b}.d\" \"${f##*/}\" \"${f%/*}\"; done", "[c][a/*.d]gq[*.b]gq[a]q"},
		{"endings of a list", "for f in $(find a); do b \"${f%.c}\" \"${f##*/}\"; done", "[find][a]\n[b][${f%.c}]dfq[*]gq"},
		{"arrays", "X=(a 'b c'); X+=(d); e \"${X[@]}\" ${X[1]} $X ${#X[@]}", "[e][a]q[b c]q[d]q[b][c][a][[0-9]]g"},
		{"spaces", "a${IFS}b$IFS'c d'", "[a]q[b]q[c d]q"},
		{"a pattern that looks like a value", "[[ $X =~ ^(a|b)$ ]] && c", "[[[][$X]d[=~][^(a|b)$]q\n[c]"},
		{"numbers in a test", "X=5; [[ $X -gt 3 && $# -eq 0 ]] && c", "[[[][5][-gt][3][[0-9]]g[-eq][0]\n[c]"},

		// Known output
		{"echo", "a $(echo b c) \"$(echo b c)\"", "[echo][b][c]\n[echo][b][c]\n[a][b][c][b c]q"},
		{"printf", "a $(printf '%s/%s' b c)", "[printf][%s/%s]q[b][c]\n[a][b/c]"},
		{"names", "a $(basename b/c.d .d) $(dirname b/c.d) $(pwd)/x", "[basename][b/c.d][.d]\n[dirname][b/c.d]\n[pwd]\n[a][c][b][$PWD/x]d"},
		{"dates and numbers", "a b-$(date +%F).c $(date +%s) $(wc -l < d) $(nproc)", "[date][+%F]\n[date][+%s]\n[wc][-l] <[d]\n[nproc]\n[a][b-*.c]g[[0-9]]g[[0-9]]g[[0-9]]g"},
		{"date with slashes", "a $(date +%D)", "[date][+%D]\n[a][$(date +%D)]df"},
		{"output that went to a file", "a \"$(echo b > c)\"", "[echo][b] >[c]\n[a][$(echo b > c)]dfq"},
		{"document with a value", "X=a; cat <<E; X=b\n$X\nE", "[cat] <<<[a\n]"},
		{"read from a text", "read X <<< 'a b'; c \"$X\"", "[read][X] <<<[a b]q\n[c][a b]q"},
		{"braces in braces", "a {b,{c,d}e}f {1..3} {x..z} {01..03}", "[a][bf][cef][def][1][2][3][x][y][z][01][02][03]"},
	})
}
