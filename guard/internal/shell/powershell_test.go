package shell

import "testing"

func TestPowerShell(t *testing.T) {
	runCases(t, PowerShell, []readCase{
		// Words and quotes
		{"words", "Remove-Item  -Recurse\tx", "[Remove-Item][-Recurse][x]"},
		{"backtick inside a word", "r`m x", "[rm]q[x]"},
		{"empty quotes inside", `c""url x`, "[curl]q[x]"},
		{"single quotes", `echo 'a;b' 'it''s' ''`, "[echo][a;b]q[it's]q[]q"},
		{"double quotes", "echo \"a|b\" \"say \"\"x\"\"\" \"a`\"b`n\"", "[echo][a|b]q[say \"x\"]q[a\"b\n]q"},
		{"quote inside a word", `echo a"b c"d --m="x y"`, "[echo][ab cd]q[--m=x y]q"},
		{"backslash is a letter", `type C:\a\b.txt`, `[type][C:\a\b.txt]`},
		{"program path", `C:\bin\x.exe a; .\b.ps1; ..\c`, `[C:\bin\x.exe][a]` + "\n" + `[.\b.ps1]` + "\n" + `[..\c]`},
		{"joined line", "rm `\n  x `\r\n y", "[rm][x][y]"},
		{"escaped space is refused only outside", "echo 'a b'", "[echo][a b]q"},
		{"end of options", "rm -- -x", "[rm][--][-x]"},
		{"at sign inside a word", "npm i a@1.0", "[npm][i][a@1.0]"},
		{"long dash in quotes", "echo 'a \u2014 b'", "[echo][a \u2014 b]q"},

		// Comments
		{"hash inside a word", "echo a#b", "[echo][a#b]"},
		{"comment", "echo a # b; rm x\nc", "[echo][a]\n[c]"},
		{"block comment", "echo <# rm\n x #> a", "[echo][a]"},

		// Operators
		{"separators", "a;b\nc\r\nd && e || f;;", "[a]\n[b]\n[c]\n[d]\n[e]\n[f]"},
		{"pipes", "a | b |\n c", "[a]\n| [b]\n| [c]"},
		{"call operator", `& "C:\a b\x.exe" y; & c`, `[C:\a b\x.exe]q[y]` + "\n[c]"},
		{"call of a variable", "& $x y", "[$x]d[y]"},

		// Redirects
		{"redirects", "a > b >> c 2> d *> e 3>>f", "[a] >[b] >>[c] >[d] >[e] >>[f]"},
		{"streams and nowhere", "a 2>&1 >$null 2>$null b", "[a][b]"},
		{"text into a file", `"a" > b`, "[Write-Output][a]q >[b]"},

		// Lists and options
		{"list", "rm a,b , 'c'", "[rm][a][b][c]q"},
		{"list over lines", "rm a,\n b", "[rm][a][b]"},
		{"option with a colon", `rm -Path:x -Force:$false -LiteralPath: C:\y`, `[rm][-Path][x][-Force][$false]d[-LiteralPath][C:\y]`},
		{"option in quotes", `a '-Path:x' --b:c`, "[a][-Path:x]q[--b:c]"},
		{"encoding is no encoded command", "Out-File x -Encoding utf8", "[Out-File][x][-Encoding][utf8]"},
		{"option -e of other programs", "sed -e x", "[sed][-e][x]"},

		// Variables and inner commands
		{"home stays as text", `rm $HOME/x "$env:USERPROFILE\y" $env:TEMP\z.txt ${HOME}`,
			`[rm][$HOME/x]d[$env:USERPROFILE\y]dq[$env:TEMP\z.txt]d[${HOME}]d`},
		{"variable inside a word", `a b$x\c "$x.y"`, `[a][b$x\c]d[$x.y]dq`},
		{"inner commands", "rm (dir x) $(b) @(c; d)", "[dir][x]\n[b]\n[c]\n[d]\n[rm][(dir x)]d[$(b)]d[@(c; d)]d"},
		{"inner command in quotes", `a "x $(rm "y") z"`, "[rm][y]q\n[a][x $(rm \"y\") z]dq"},
		{"inner commands stand before the pipe", "a | b (c)", "[c]\n[a]\n| [b][(c)]d"},
		{"brackets around a command", "(a x) | b", "[a][x]\n| [b]"},
		{"value into a command", `"rm x" | iex; $x | iex`, "[Write-Output][rm x]q\n| [iex]\n[Write-Output][$x]d\n| [iex]"},
		{"list of values", `'a','b' | c`, "[Write-Output][a]q[b]q\n| [c]"},
		{"globs", "rm *.a b? [cd]*", "[rm][*.a]g[b?]g[[cd]*]g"},
		{"tilde", `cd ~; rm ~\x ~/y`, `[cd][~]` + "\n" + `[rm][~\x][~/y]`},
		{"dollar at the end", `findstr "a$" x`, "[findstr][a$]q[x]"},

		// Here-strings
		{"plain here-string", "a @'\n$(rm x)\n'b'\n'@ c", "[a][$(rm x)\n'b']q[c]"},
		{"here-string that runs", "a @\"\nx \"y\" $(rm z)\n\"@", "[rm][z]\n[a][x \"y\" $(rm z)]dq"},
		{"empty here-string", "a @'\n'@", "[a][]q"},
		{"here-string with Windows lines", "a @'\r\nb\r\n'@\r\nc", "[a][b]q\n[c]"},

		// Assignments
		{"the command runs", "$x = curl y; $z=(b)", "[curl][y]\n[b]"},
		{"only values", "$x = 'a'; $y = 5; $z = $x", "[true]"},
		{"value and pipe", "$x = 'a' | iex", "[Write-Output][a]q\n| [iex]"},
		{"command in a value", `$x = "$(rm y)"`, "[rm][y]"},
		{"harmless environment", "$env:NODE_ENV='test'; npm test", "[npm][test]"},
		{"error preference", "$ErrorActionPreference = 'Stop'\na", "[a]"},

		// Blocks
		{"filter", "dir | ? { $_.Name -like '*.a' } | b", "[dir]\n| [?][{ $_.Name -like '*.a' }]d\n| [b]"},
		{"each", "dir | ForEach-Object { rm $_ }", "[rm][$_]d\n[dir]\n| [ForEach-Object][{ rm $_ }]d"},
		{"each by its short name", "dir | foreach { rm $_; b }", "[rm][$_]d\n[b]\n[dir]\n| [foreach][{ rm $_; b }]d"},
	})
}

func TestPowerShellErrors(t *testing.T) {
	runErrors(t, PowerShell, map[string]string{
		"open single quote":        "echo 'a",
		"open double quote":        `echo "a`,
		"open quote with backtick": "echo \"a`\"",
		"open escape":              "echo a`",
		"open bracket":             "a (b",
		"open inner command":       `a "$(b"`,
		"open comment":             "a <# b",
		"open here-string":         "a @'\nb",
		"here-string on one line":  "a @'b'@",
		"stray bracket":            "a )",
		"stray brace":              "a }",
		"lone carriage return":     "a\rrm x",
		"curly single quote":       "echo \u2018a\u2019",
		"curly quote in quotes":    "echo 'a\u2019; rm x; echo \u2018b'",
		"curly double quote":       "echo \u201ca\u201d",
		"en dash":                  "rm \u2013Recurse x",
		"em dash":                  "rm \u2014Recurse x",
		"horizontal bar":           "rm \u2015Recurse x",
		"no-break space":           "rm\u00a0x",
		"ideographic space":        "rm\u3000x",
		"escape to a control":      "echo \"`0\"",
		"escape by number":         "echo \"`u{41}\"",
		"joined inside a word":     "r`\nm x",
		"error hides the text":     "zzz 'zzz",

		"nothing before a pipe":    "| a",
		"nothing after a pipe":     "a |",
		"nothing after and":        "a &&",
		"pipe on the next line":    "a\n| b",
		"background":               "a &",
		"background between":       "a & b",
		"address with &":           "curl http://example.com/?a=1&b=2",
		"input redirect":           "a < b",
		"no target":                "a >",
		"redirect inside a word":   "echo a>b",
		"redirect of stream 7":     "a 7>b",
		"target is an option":      "a > -b",
		"group reads a pipe":       "a | (b)",
		"two commands into a pipe": "(a; b) | c",
		"two quoted parts":         `a "b"c`,
		"quote then variable":      `a "b"$c`,
		"comma without a word":     "a , b",
		"comma at the end":         "a b,",
		"list as a command":        "a,b",
		"option with a dot":        "a -b.c",
		"option with a variable":   "a -b$c",
		"stop parsing":             "a --% b",
		"splatting":                "a @b",
		"hash table":               "a @{b=1}",

		"script block":           "a { rm x }",
		"called block":           "& { rm x }",
		"block that is not read": "dir | ? { $_.Delete() }",
		"method by name":         "dir | % Delete",
		"method by quoted name":  "dir | ForEach-Object 'Delete'",
		"function":               "function f { a }",
		"if":                     "if ($x) { a }",
		"foreach":                "foreach ($x in $y) { a }",
		"try":                    "try { a } catch { }",
		"class":                  "class A { }",
		"keyword in capitals":    "WHILE ($x) { a }",
		"dot sourcing":           ". .\\a.ps1",
		"static call":            "[IO.File]::Delete('x')",
		"type":                   "[void](a)",
		"method":                 "$x.Delete()",
		"method of a string":     "'a'.Replace('b','c')",
		"method of a command":    "(dir x).Delete()",
		"method in an argument":  "a $x.Delete()",
		"property":               "a $x.b",
		"index":                  "a $x[0]",
		"operator":               "'a' + 'b'",
		"join":                   "('a','b') -join ''",
		"division":               "$x/2",
		"number":                 "1..5",
		"negation":               "!$x",
		"requires":               "#Requires -Modules x\na",
		"variable as a name":     "a$x b",

		"encoded command":           "powershell -EncodedCommand x",
		"encoded in capitals":       "pwsh.exe -ENC x",
		"encoded by one letter":     `C:\x\powershell.exe -e x`,
		"encoded with a slash":      "powershell /ec x",
		"encoded with a colon":      "powershell -enc:x",
		"encoded with a backtick":   "powershell -e`nc x",
		"encoded through a program": "Start-Process pwsh -ArgumentList '-enc','x'",

		"PATH":                    "$env:PATH = 'x'; a",
		"PATH in lower case":      "$ENV:path='x'",
		"HOME":                    "$HOME = 'x'",
		"default values":          "$PSDefaultParameterValues = 'x'",
		"added to":                "$x += 'a'",
		"other scope":             "$global:x = 'a'",
		"function by a variable":  "$function:a = 'b'",
		"unknown value":           "$x = if ($y) { a }",
		"file as a variable":      `a ${C:\x}`,
		"name goes on":            "echo $x:y",
		"scope in quotes":         `echo "$x:y"`,
		"question mark in quotes": `echo "$x?"`,
		"option after two dashes": "rm -- -Path:x",
		"name goes on in quotes":  "echo \"$HO`ME\"",
		"home in single quotes":   "rm '$HOME/x'",
		"home by env in quotes":   `rm '$env:USERPROFILE\x'`,
		"escaped home":            "rm `$HOME/x",
		"quoted tilde":            "rm '~/x'",
		"escaped tilde":           "rm `~/x",
		"dollar as a word":        "a $ b",
	})
}

func FuzzPowerShell(f *testing.F) {
	fuzz(f, PowerShell, []string{
		"r`m x | iex", "a @'\nb\n'@ c", "a @\"\n$(b)\n\"@", "$x = curl y; $env:A='b'", "dir | ? { $_.A -eq 1 } | % { rm $_ }",
		`& "a b" -c:d,e 2>&1 >$null`, "a <# b #> # c", `"a" | b (c) @(d) "$(e)"`, "'", "`", "${", "@'", "a &&\r\nb",
	})
}
