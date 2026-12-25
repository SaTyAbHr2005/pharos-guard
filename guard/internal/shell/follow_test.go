package shell

import "testing"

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
