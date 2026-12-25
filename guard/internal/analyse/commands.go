package analyse

import (
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/shell"
)

// maxDepth limits commands inside commands, such as bash -c "bash -c ...".
const maxDepth = 4

// call is one command after sudo, env and similar words are taken away.
type call struct {
	name  string // the program in lower case, without folder and .exe
	args  []shell.Word
	input bool         // it can read something on standard input
	given []shell.Word // the words on standard input, when the text says which they are
	text  *shell.Word  // the text on standard input, as in a here-document
	depth int
}

type handler func(r *reader, c call)

// commands is filled in init, because some handlers look up other commands.
var commands map[string]handler

func init() {
	commands = map[string]handler{
		"cp": copyFiles, "mv": copyFiles, "install": copyFiles, "ln": copyFiles,
		"dd": diskCopy, "patch": patch, "tar": tar, "bsdtar": tar, "zip": zip, "unzip": unzip,
		"gzip": gzip, "gunzip": gzip, "bzip2": gzip, "bunzip2": gzip, "xz": gzip, "unxz": gzip, "zstd": gzip,
		"find": find, "sed": sed, "gsed": sed, "awk": awk, "gawk": awk, "mawk": awk, "nawk": awk, "jq": jq,
		"chmod": changeAccess, "chown": changeAccess, "chgrp": changeAccess, "icacls": icacls, "takeown": takeown, "attrib": attrib,
		"cd": changeFolder, "chdir": changeFolder, "pushd": changeFolder, "popd": loseFolder,
		"export": declare, "declare": declare, "typeset": declare, "readonly": declare, "local": declare,
		"crontab": crontab, "at": persist, "batch": persist, "schtasks": schtasks, "systemctl": systemctl,
		"launchctl": launchctl, "sc": serviceControl, "reg": registry,
		"curl": curl, "wget": wget, "nc": netcat, "ncat": netcat, "netcat": netcat, "telnet": netcat, "ftp": netcat,
		"ssh": ssh, "scp": scp, "rsync": scp, "sftp": sftp, "git": git,
	}
	for name, kind := range readers {
		commands[name] = func(r *reader, c call) { r.readFiles(c, kind) }
	}
	for name, kind := range changers {
		commands[name] = func(r *reader, c call) { r.changeFiles(c, kind) }
	}
	for name := range strings.FieldsSeq("echo pwd whoami true false : which type uname sleep exit clear basename dirname seq id hostname tty nproc uptime wait set umask " +
		"shift return break continue shopt mktemp let") {
		commands[name] = func(*reader, call) {}
	}
	for name := range strings.FieldsSeq("test [ [[ unset") {
		commands[name] = func(r *reader, c call) { r.evaluates(c) }
	}
	commands["date"] = func(r *reader, c call) {
		for _, w := range c.args {
			r.labelled(w, alone) // -f reads a file and prints it in its errors
		}
	}
	commands["printf"] = func(r *reader, c call) {
		if len(c.args) > 1 && strings.HasPrefix(c.args[0].Text, "-v") { // it sets a variable, which can be PATH
			name := c.args[1]
			if c.args[0].Text != "-v" {
				name = after(c.args[0], 2)
			}
			if name.Dynamic || name.Glob || shell.ChangesRun(name.Text) {
				r.closed(c)
			}
		}
	}
	// These too set variables.
	for name := range strings.FieldsSeq("read mapfile readarray getopts") {
		commands[name] = func(r *reader, c call) {
			if slices.ContainsFunc(c.args, func(w shell.Word) bool { return w.Dynamic || shell.ChangesRun(w.Text) }) {
				r.closed(c)
			}
		}
	}
	commands["arch"] = arch
	commands["source"], commands["."] = source, source
	commands["su"] = switchUser
	commands["openssl"] = func(r *reader, c call) {
		if strings.HasPrefix(verb(c.args), "s_") || verb(c.args) == "" { // it opens a connection
			r.closed(c)
			return
		}
		if slices.ContainsFunc(c.args, func(w shell.Word) bool { return w.Text == "-engine" || w.Text == "-provider" || w.Text == "-config" }) {
			r.closed(c) // it loads a library
			return
		}
		r.other(c)
		for i, w := range c.args[1:] {
			if (w.Text == "-in" || w.Text == "-out") && i+2 < len(c.args) {
				r.path(map[string]string{"-in": "read", "-out": "write"}[w.Text], c.args[i+2], exact, alone)
			}
		}
	}
	commands["certutil"] = func(r *reader, c call) {
		var names []shell.Word
		coding := false
		for _, w := range c.args {
			option := strings.ToLower(strings.TrimLeft(w.Text, "-/"))
			switch {
			case option == "encode", option == "decode", option == "encodehex", option == "decodehex", option == "hashfile":
				coding = true
			case !strings.HasPrefix(w.Text, "-"):
				names = append(names, w)
			}
		}
		if !coding || len(names) == 0 { // it can also load files from the web and change what the system trusts
			r.closed(c)
			return
		}
		r.path("read", names[0], exact, alone)
		if len(names) > 1 && !strings.EqualFold(verb(c.args), "sha256") && !slices.ContainsFunc(c.args, func(w shell.Word) bool { return strings.EqualFold(strings.TrimLeft(w.Text, "-/"), "hashfile") }) {
			r.path("write", names[1], exact, alone)
		}
	}
	commands["split"] = func(r *reader, c call) {
		flags, rest, odd := r.flags(c.args, "a b C l n t suffix-length bytes line-bytes lines number separator additional-suffix filter", "d e u x numeric-suffixes hex-suffixes elide-empty-files unbuffered verbose")
		if has(flags, "filter") { // it runs a program
			r.closed(c)
			return
		}
		folder := plain("./x")
		for i, w := range rest {
			if i == 0 {
				r.stream("read", w, sure(odd))
			} else {
				folder = w
			}
		}
		if place := strings.LastIndexAny(folder.Text, `/\`); place >= 0 {
			folder.Text = folder.Text[:place+1]
		} else {
			folder.Text = "."
		}
		r.path("write", folder, partial, alone) // the names end in aa, ab and so on
	}
	for name := range strings.FieldsSeq("eval iex invoke-expression alias trap enable hash socat fish csh tcsh parallel watch wsl wscript cscript mshta rundll32 regsvr32") {
		commands[name] = (*reader).closed
	}
	// These talk to services outside, and what they send is not in the text.
	for name := range strings.FieldsSeq("gh glab aws az gcloud gsutil s3cmd rclone heroku vercel netlify wrangler firebase flyctl http https xh httpie aria2c lynx w3m dig nslookup host whois ping") {
		commands[name] = outside
	}
	for name := range strings.FieldsSeq("mail mailx nail s-nail bsd-mailx heirloom-mailx mutt neomutt sendmail ssmtp esmtp msmtp msmtpq exim exim4 swaks sendemail mpack blat") {
		commands[name] = sendsMail
	}
	for _, name := range []string{"docker", "podman"} {
		commands[name] = func(r *reader, c call) {
			packs(r, c) // -v ~:/data gives everything below to the container
		}
	}
	for name := range strings.FieldsSeq("7z 7za 7zr rar unrar cpio pax ditto restic borg xcopy robocopy") {
		commands[name] = packs
	}
	for name := range strings.FieldsSeq("bash sh zsh dash ksh ash rbash rzsh rksh mksh lksh oksh pdksh yash posh") {
		commands[name] = shellProgram
	}
	commands["apply_patch"], commands["applypatch"] = applyPatch, applyPatch
	commands["pwsh"], commands["powershell"], commands["cmd"] = powershellProgram, powershellProgram, cmdProgram
	addRunners()
}

var (
	assignment = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)(\[[^\]]*\])?\+?=`)
	prints     = regexp.MustCompile(`(?i)^(echo|printf|write-output)$`)
	// Programs in these folders are taken for what their name says.
	systemFolder = regexp.MustCompile(`(?i)^(/bin|/sbin|/usr/s?bin|/usr/local/s?bin|/opt/homebrew/bin|[a-z]:/windows/system32(/windowspowershell/v1\.0)?|/c/windows/system32)$`)
	ownModule    = regexp.MustCompile(`(?i)^microsoft\.powershell\.[a-z]+/`)
	extension    = regexp.MustCompile(`\.(exe|cmd|bat|com)$`)
)

// script reads a command line and adds the effects of every command in it.
func (r *reader) script(text string, powershell bool, depth int) {
	if depth > maxDepth {
		r.add("execute", "unknown", "", unknown)
		return
	}
	read := shell.Bash
	if powershell {
		read = shell.PowerShell
	}
	list, err := read(text)
	if err != nil {
		r.unreadable = true
		return
	}
	before, inOrder := r.powershell, onlyAnd(text)
	r.powershell = powershell
	// The rest is read even after a part that cannot be read, to find Pharos's own places.
	for i, one := range list {
		if !one.Piped {
			r.feed = nil
		}
		// In a pipe a cd can work without changing the folder.
		r.inOrder = inOrder && !one.Piped && (i+1 == len(list) || !list[i+1].Piped) && (powershell || one.Words[0].Text == "cd")
		r.command(one, depth)
	}
	r.powershell = before
}

var sameOutput = regexp.MustCompile(`[0-9]?>&[0-9]`)

// onlyAnd says whether commands are joined by && alone, so that none of them
// runs after one that failed.
func onlyAnd(text string) bool {
	text = strings.ReplaceAll(sameOutput.ReplaceAllString(text, " "), "&&", " ")
	return !strings.ContainsAny(text, ";&\n!(`") && !strings.Contains(text, "||")
}

// maxRan is how many commands one tool call can hold, with the ones in the
// scripts that it writes and runs.
const maxRan = 2000

func (r *reader) command(one shell.Command, depth int) {
	if r.ran++; r.ran > maxRan {
		r.unreadable = true
		return
	}
	c := call{args: one.Words, input: one.Piped || one.Input != nil, text: one.Input, depth: depth}
	for _, redirect := range one.Redirects {
		if !redirect.Write {
			c.input = true
			r.path("read", redirect.Target, exact, alone)
		}
	}
	// What echo or a here-document gives to xargs is known.
	if one.Piped && !one.Loose {
		c.given = r.feed
	}
	handed := c.given
	if one.Input != nil {
		c.given = nil
		if !one.Input.Dynamic {
			c.given = words(one.Input.Text)
		}
	}
	before, earlier := r.said, maps.Clone(r.written)
	r.feed, r.earlier = nil, earlier
	r.run(c)
	if r.feed == nil && passes(one, r.powershell) {
		r.feed = handed
	}
	defer func() { r.remember(one, before, earlier) }()
	if len(one.Words) > 1 && prints.MatchString(one.Words[0].Text) {
		r.feed = nil
		// echo -e, printf and xargs give quotes, backslashes and % a meaning of their own.
		if !slices.ContainsFunc(one.Words, func(w shell.Word) bool {
			return w.Dynamic || strings.ContainsAny(w.Text, `"'%`) || !r.powershell && strings.Contains(w.Text, `\`)
		}) {
			for _, word := range one.Words[1:] {
				if word.Text == "-n" || word.Text == "-e" {
					continue
				}
				for _, piece := range words(word.Text) {
					piece.Glob = word.Glob && strings.ContainsAny(piece.Text, "*?[")
					r.feed = append(r.feed, piece)
				}
			}
		}
	}
	for _, redirect := range one.Redirects {
		if redirect.Write {
			r.path("write", redirect.Target, exact, alone)
		}
	}
}

func words(text string) []shell.Word {
	var list []shell.Word
	for word := range strings.FieldsSeq(text) {
		list = append(list, plain(word))
	}
	return list
}

// run looks through words that only start another command, then reads that command.
func (r *reader) run(c call) {
	hides := r.partial
	defer func() { r.partial = hides }()
	for {
		for len(c.args) > 0 && !r.powershell {
			variable := assignment.FindStringSubmatch(c.args[0].Text)
			if variable == nil {
				break
			}
			if shell.ChangesRun(variable[1]) {
				r.closed(c)
				return
			}
			c.args = c.args[1:]
		}
		if len(c.args) == 0 {
			return
		}
		program := c.args[0]
		c.args = c.args[1:]
		if program.Text == "" || program.Glob && program.Text != "?" || program.From != nil || !r.readable(program) || strings.ContainsAny(program.Text, hidden+inside) {
			c.name = ""
			r.closed(c)
			return
		}
		text := strings.ReplaceAll(program.Text, `\`, "/")
		if r.powershell {
			text = ownModule.ReplaceAllString(text, "")
		}
		cut := strings.LastIndex(text, "/")
		base := strings.ToLower(text[cut+1:])
		c.name = extension.ReplaceAllString(base, "")
		if c.name == "" {
			r.closed(c)
			return
		}
		// A program from any other folder can be something else under a known name.
		if cut >= 0 && !systemFolder.MatchString(text[:cut]) {
			r.add("execute", "command", c.name, partial)
			r.path("read", program, exact, alone)
			if r.runMade(c, program, strings.HasSuffix(base, ".ps1")) {
				return
			}
		}
		known, wraps := wrappers[c.name]
		if wraps {
			flags, rest, odd := r.wrapped(c.args, known)
			if odd || has(flags, known.never) {
				r.closed(c)
				return
			}
			if c.name == "command" && has(flags, "v V") {
				r.add("execute", "command", c.name, exact)
				return
			}
			c.args = rest[min(known.skip, len(rest)):]
			if c.name == "xargs" {
				c.args = r.xargs(flags, c.args, c.given)
			}
			if len(c.args) == 0 {
				if c.input && c.name == "sudo" && has(flags, "s shell i login") {
					r.closed(c) // a shell that reads its commands from the pipe
				} else if c.name != "exec" {
					r.add("execute", "command", c.name, partial)
				}
				return
			}
			continue
		}
		if slices.Contains([]string{"declare", "typeset", "local", "readonly", "export"}, c.name) && r.evaluates(c) {
			return
		}
		before := r.added
		if !r.powershell || cut >= 0 || c.name != base || !r.cmdlet(c) {
			handle, found := commands[c.name]
			if !found {
				handle, found = commands[versioned.ReplaceAllString(c.name, "$1")]
			}
			if found {
				handle(r, c)
			} else {
				r.other(c)
			}
			r.publishes(c)
		}
		if r.added == before && !r.unreadable {
			r.add("execute", "command", c.name, exact)
		}
		return
	}
}

// closed is for commands whose real behaviour cannot be read from their text.
func (r *reader) closed(c call) { r.add("execute", "command", c.name, unknown) }

// wrapper is a command that starts the command in its own arguments.
type wrapper struct {
	with, without string // its flags with and without a value
	never         string // flags that change too much to look through
	skip          int    // words before the command
}

var wrappers = map[string]wrapper{
	"sudo":    {with: "u g h p C r t U T D R user group host prompt chdir chroot", without: "A b E H n P S k K i s e preserve-env non-interactive login shell edit", never: "e edit D chdir R chroot"},
	"doas":    {with: "u C", without: "n s L", never: "C"},
	"env":     {with: "u unset C chdir S split-string", without: "i 0 v ignore-environment null", never: "C chdir S split-string"},
	"nohup":   {},
	"time":    {with: "o f output format", without: "p v a l portability verbose append", never: "o output"},
	"timeout": {with: "s k signal kill-after", without: "v foreground preserve-status verbose", skip: 1},
	"nice":    {with: "n adjustment"},
	"ionice":  {with: "c n class classdata", without: "t"},
	"stdbuf":  {with: "i o e input output error"},
	"setsid":  {without: "c f w ctty fork wait"},
	"xargs": {with: "I L n P s E d a max-args max-procs max-lines max-chars delimiter arg-file replace",
		without: "0 r t p x o i null no-run-if-empty verbose interactive exit"},
	"command": {without: "p v V"},
	"builtin": {},
	"exec":    {with: "a", without: "c l"},
	"busybox": {},
}

// wrapped splits the wrapper's own flags from the command, which starts at the first other word.
func (r *reader) wrapped(args []shell.Word, w wrapper) ([]flag, []shell.Word, bool) {
	with := strings.Fields(w.with)
	end := 0
	for end < len(args) {
		text := args[end].Text
		if text == "--" || len(text) < 2 || text[0] != '-' {
			break
		}
		name := strings.TrimPrefix(text, "--")
		if name == text {
			name = text[len(text)-1:]
		}
		end++
		// A value in its own word comes after a flag that ends the word.
		if !strings.Contains(text, "=") && slices.Contains(with, name) && (strings.HasPrefix(text, "--") || !r.valueInside(text, with)) {
			end++
		}
	}
	end = min(end, len(args))
	flags, _, odd := r.flags(args[:end], w.with, w.without)
	rest := args[end:]
	if len(rest) > 0 && rest[0].Text == "--" {
		rest = rest[1:]
	}
	return flags, rest, odd
}

// valueInside says whether an earlier letter of a group such as -n10 already took the rest as its value.
func (r *reader) valueInside(text string, with []string) bool {
	for i := 1; i < len(text)-1; i++ {
		if slices.Contains(with, text[i:i+1]) {
			return true
		}
	}
	return false
}

// xargs adds the arguments that come from standard input, or a hidden one when they are not known.
func (r *reader) xargs(flags []flag, args, given []shell.Word) []shell.Word {
	r.partial = true
	mark := ""
	for _, f := range flags {
		switch f.name {
		case "I", "replace":
			mark = f.value.Text
		case "i":
			mark = "{}"
		case "a", "arg-file":
			r.path("read", f.value, exact, alone)
			given = nil
		}
	}
	if len(given) == 0 {
		given = []shell.Word{plain(hidden)}
	}
	if len(args) == 0 {
		return nil
	}
	if mark == "" {
		return slices.Concat(args, given)
	}
	return fill(args, mark, given)
}

// fill puts every given word in the place of a mark such as {}. A hidden word
// inside a longer one becomes a glob, so that labels that could fit are kept.
func fill(args []shell.Word, mark string, given []shell.Word) []shell.Word {
	var list []shell.Word
	for _, arg := range args {
		if !strings.Contains(arg.Text, mark) {
			list = append(list, arg)
			continue
		}
		for _, one := range given {
			filled := arg
			if one.Text == hidden && arg.Text != mark && !strings.Contains(arg.Text, "://") {
				one = shell.Word{Text: "*", Glob: true}
				filled.Text += inside
			}
			filled.Text = strings.ReplaceAll(filled.Text, mark, one.Text)
			filled.Glob, filled.Dynamic = arg.Glob || one.Glob, arg.Dynamic || one.Dynamic
			list = append(list, filled)
		}
	}
	return list
}

// flag is one flag with its value, if it takes one.
type flag struct {
	name  string // without dashes
	value shell.Word
}

func has(flags []flag, names string) bool {
	list := strings.Fields(names)
	return slices.ContainsFunc(flags, func(f flag) bool { return slices.Contains(list, f.name) })
}

func after(w shell.Word, n int) shell.Word {
	w.Text = w.Text[n:]
	return w
}

// flags splits arguments into flags and other words. with and without name the
// flags that do and do not take a value, so that a value is never taken for a
// path and a path never for a value. odd says that a flag was not in the lists.
func (r *reader) flags(args []shell.Word, with, without string) (flags []flag, rest []shell.Word, odd bool) {
	valued, simple := strings.Fields(with), strings.Fields(without)
	for i := 0; i < len(args); i++ {
		w := args[i]
		next := func() shell.Word {
			i++
			if i < len(args) {
				return args[i]
			}
			odd = true
			return shell.Word{}
		}
		if w.Text == "--" {
			return flags, append(rest, args[i+1:]...), odd
		}
		if len(w.Text) < 2 || w.Text[0] != '-' {
			// An unquoted variable can become any number of flags.
			if w.Dynamic && !w.Quoted && !r.readable(w) && !isOutput(w) {
				r.unreadable = true
			}
			rest = append(rest, w)
			continue
		}
		if name, long := strings.CutPrefix(w.Text, "--"); long {
			name, _, inside := strings.Cut(name, "=")
			if w.Dynamic && !inside {
				r.unreadable = true
			}
			if !slices.Contains(valued, name) && !slices.Contains(simple, name) {
				odd = true
				// Many programs accept the start of a long name.
				starts := func(full string) bool { return len(full) > 1 && len(name) > 0 && strings.HasPrefix(full, name) }
				i, j := slices.IndexFunc(valued, starts), slices.IndexFunc(simple, starts)
				switch {
				case i >= 0 && j >= 0:
					r.unreadable = true
				case i >= 0:
					name = valued[i]
				case j >= 0:
					name = simple[j]
				}
			}
			switch {
			case inside:
				flags = append(flags, flag{name, after(w, strings.Index(w.Text, "=")+1)})
			case slices.Contains(valued, name):
				flags = append(flags, flag{name, next()})
			default:
				flags = append(flags, flag{name: name})
			}
			continue
		}
		for j := 1; j < len(w.Text); j++ {
			letter := w.Text[j : j+1]
			if slices.Contains(valued, letter) {
				value := after(w, j+1)
				if value.Text == "" {
					value = next()
				}
				flags = append(flags, flag{letter, value})
				break
			}
			if letter == "$" && w.Dynamic {
				r.unreadable = true
			}
			odd = odd || !slices.Contains(simple, letter) && (letter < "0" || letter > "9")
			flags = append(flags, flag{name: letter})
		}
	}
	return flags, rest, odd
}

// sure lowers the certainty when a flag was not understood.
func sure(odd bool) string {
	if odd {
		return partial
	}
	return exact
}

// reads describes a command that reads files.
type reads struct {
	with   string // flags with a value
	files  string // flags whose value is a file that it reads
	out    string // flags whose value is a file that it writes
	never  string // flags that run a program or take their file names from a file
	text   string // flags that take the place of the leading text
	skip   int    // leading words that are not files
	second bool   // the second file is written
	folder bool   // without a file it reads the current folder
	prints bool   // it prints the content of everything below a folder
}

const grepFlags = "A B C m d D after-context before-context context max-count include exclude exclude-dir directories devices label color colour binary-files "

var readers = map[string]reads{
	"cat": {}, "tac": {with: "s separator"}, "rev": {}, "nl": {with: "b d f h i l n s v w"}, "bat": {with: "l r H language line-range style theme paging color wrap", never: "pager"},
	"head": {with: "n c lines bytes"}, "tail": {with: "n c s lines bytes pid sleep-interval"},
	"less": {with: "b h j p P t T x y z", files: "k", out: "o O log-file"}, "more": {with: "n"},
	"grep":  {with: grepFlags + "e regexp", files: "f file exclude-from", text: "e regexp f file", skip: 1},
	"egrep": {with: grepFlags + "e regexp", files: "f file exclude-from", text: "e regexp f file", skip: 1},
	"fgrep": {with: grepFlags + "e regexp", files: "f file exclude-from", text: "e regexp f file", skip: 1},
	"rg": {with: "A B C m M j E d r t T g e regexp after-context before-context context max-count max-columns threads encoding max-depth replace type type-not type-add " +
		"glob iglob sort sortr color colors engine max-filesize", files: "f file ignore-file", text: "e regexp f file files type-list", never: "pre hostname-bin", skip: 1, folder: true, prints: true},
	"ag": {with: "A B C G m", skip: 1, folder: true, prints: true}, "ack": {with: "A B C m", skip: 1, folder: true, prints: true},
	"fd":   {with: "e t d E extension type max-depth exclude", never: "x X exec exec-batch", skip: 1, folder: true},
	"sort": {with: "k t S T parallel key field-separator buffer-size temporary-directory batch-size", files: "random-source", out: "o output", never: "compress-program files0-from"},
	"uniq": {with: "f s w skip-fields skip-chars check-chars", second: true},
	"wc":   {never: "files0-from"}, "cut": {with: "b c d f bytes characters delimiter fields output-delimiter"},
	"paste": {with: "d delimiters"}, "join": {with: "1 2 a e j o t v"}, "comm": {}, "column": {with: "s o c t"}, "fold": {with: "w"}, "fmt": {with: "w"},
	"diff": {with: "U C W x I F unified context width exclude ignore-matching-lines label color", files: "X exclude-from from-file to-file", out: "output"},
	"cmp":  {with: "i n ignore-initial bytes"}, "file": {with: "F e P separator exclude", files: "f m magic-file", never: "files-from"},
	"stat": {with: "c format printf"}, "od": {with: "A j N S t w"}, "xxd": {with: "c g l o s", second: true}, "hexdump": {with: "e n s", files: "f"},
	"strings": {with: "n t e"}, "md5sum": {}, "sha1sum": {}, "sha256sum": {}, "sha512sum": {}, "shasum": {with: "a algorithm"}, "cksum": {}, "b2sum": {},
	"base64": {with: "w b wrap break", out: "o output"}, "readlink": {}, "realpath": {},
	"ls":   {with: "I w T hide ignore width block-size", folder: true},
	"tree": {with: "L P I H T filelimit charset", out: "o", folder: true},
	"du":   {with: "d B t max-depth block-size exclude threshold", files: "X exclude-from", never: "files0-from", folder: true},
}

var harmlessStart = regexp.MustCompile(`^\+([FG0-9]*|/[^!|]*)$`)

func (r *reader) readFiles(c call, kind reads) {
	flags, rest, _ := r.flags(c.args, kind.with+" "+kind.files+" "+kind.out+" "+kind.never, "")
	if has(flags, kind.never) || (c.name == "less" || c.name == "more") && slices.ContainsFunc(c.args, func(w shell.Word) bool {
		return strings.HasPrefix(w.Text, "+") && !harmlessStart.MatchString(w.Text) // it runs as if typed
	}) {
		r.closed(c)
		return
	}
	for _, f := range flags {
		if slices.Contains(strings.Fields(kind.files), f.name) {
			r.stream("read", f.value, exact)
		}
	}
	if !has(flags, kind.text) {
		rest = rest[min(kind.skip, len(rest)):]
	}
	below := alone
	grep := strings.HasSuffix(c.name, "grep")
	if kind.prints || (grep || c.name == "diff") && has(flags, "r R recursive") ||
		grep && slices.ContainsFunc(flags, func(f flag) bool { return f.value.Text == "recurse" }) {
		below = searched
	}
	if len(rest) == 0 && (kind.folder && !(kind.prints && c.input) || grep && below == searched) {
		rest = []shell.Word{plain(".")}
	}
	// A content search prints lines, unless it is asked for the names only.
	if kind.folder && len(rest) > 0 && (!kind.prints || has(flags, "l files files-with-matches")) {
		r.feed = filesIn(rest)
	}
	for i, w := range rest {
		if i == 1 && kind.second {
			r.stream("write", w, exact)
		} else if w.Text != "-" {
			r.path("read", w, exact, below)
		}
	}
	for _, f := range flags {
		if slices.Contains(strings.Fields(kind.out), f.name) {
			r.stream("write", f.value, exact)
		}
	}
}

// filesIn turns folders into words that stand for files below them.
func filesIn(places []shell.Word) []shell.Word {
	list := slices.Clone(places)
	for i := range list {
		list[i].Text += inside
	}
	return list
}

// stream is a path where a single dash means standard input or output.
func (r *reader) stream(typ string, w shell.Word, certainty string) {
	if w.Text != "-" {
		r.path(typ, w, certainty, alone)
	}
}

// changes describes a command that does the same thing to every path it gets.
type changes struct {
	typ           string
	with, without string
	files         string // flags whose value is a file that it reads
}

var changers = map[string]changes{
	"touch":    {typ: "write", with: "d t date time", without: "a c m h f no-create", files: "r reference"},
	"mkdir":    {typ: "write", with: "m mode", without: "p v parents verbose"},
	"tee":      {typ: "write", without: "a i p append ignore-interrupts"},
	"truncate": {typ: "write", with: "s size", without: "c o no-create io-blocks", files: "r reference"},
	"rm":       {typ: "delete", without: "r R f i I d v recursive force dir verbose one-file-system no-preserve-root preserve-root"},
	"rmdir":    {typ: "delete", without: "p v parents verbose ignore-fail-on-non-empty"},
	"unlink":   {typ: "delete"},
	"shred":    {typ: "delete", with: "n s iterations size", without: "f u v x z force remove verbose exact zero", files: "random-source"},
	"setfacl":  {typ: "change_permissions", with: "m x modify remove", without: "b k n d R L P remove-all remove-default recursive default", files: "M X"},
}

func (r *reader) changeFiles(c call, kind changes) {
	flags, rest, odd := r.flags(c.args, kind.with+" "+kind.files, kind.without)
	below := alone
	if kind.typ != "write" && has(flags, "r R recursive") {
		below = searched
	}
	for _, f := range flags {
		if slices.Contains(strings.Fields(kind.files), f.name) {
			r.path("read", f.value, exact, alone)
		}
	}
	for _, w := range rest {
		if w.Text == "-" && c.name == "tee" {
			continue
		}
		r.path(kind.typ, w, sure(odd), below)
	}
	if len(rest) == 0 && odd {
		r.add("execute", "command", c.name, partial)
	}
}

// changeAccess reads chmod, chown and chgrp, where the first word is the mode or the owner.
func changeAccess(r *reader, c call) {
	skip := 1
	var args []shell.Word
	for _, w := range c.args {
		// chmod -x file: this is a mode and not a flag.
		if skip > 0 && c.name == "chmod" && removesMode.MatchString(w.Text) {
			skip--
			continue
		}
		args = append(args, w)
	}
	flags, rest, odd := r.flags(args, "reference from", "R f v c h H L P recursive silent quiet verbose changes preserve-root no-preserve-root dereference no-dereference")
	for _, f := range flags {
		if f.name == "reference" {
			r.path("read", f.value, exact, alone)
			skip = 0
		}
	}
	below := alone
	if has(flags, "R recursive") {
		below = searched
	}
	for _, w := range rest[min(skip, len(rest)):] {
		r.path("change_permissions", w, sure(odd), below)
	}
	if len(rest) <= skip {
		r.add("execute", "command", c.name, partial)
	}
}

var removesMode = regexp.MustCompile(`^-[rwxXst]+$`)

// windowsSwitch matches /f or //f, which programs on Windows use for flags.
var windowsSwitch = regexp.MustCompile(`^//?[A-Za-z?]+(:.*)?$`)

// tree says whether a Windows program got the flag for everything below a folder.
func tree(args []shell.Word, name string) depth {
	if slices.ContainsFunc(args, func(w shell.Word) bool {
		return strings.EqualFold(strings.TrimLeft(w.Text, "/"), name) && w.Text[0] == '/'
	}) {
		return searched
	}
	return alone
}

func icacls(r *reader, c call) {
	if len(c.args) == 1 {
		r.path("read", c.args[0], exact, alone)
	} else if len(c.args) > 1 {
		r.path("change_permissions", c.args[0], exact, tree(c.args, "t"))
	}
}

func takeown(r *reader, c call) {
	for i, w := range c.args {
		if strings.EqualFold(strings.TrimLeft(w.Text, "/"), "f") && i+1 < len(c.args) {
			r.path("change_permissions", c.args[i+1], exact, tree(c.args, "r"))
			return
		}
	}
	r.add("change_permissions", "command", c.name, partial)
}

func attrib(r *reader, c call) {
	for _, w := range c.args {
		if !strings.HasPrefix(w.Text, "+") && !strings.HasPrefix(w.Text, "-") && !windowsSwitch.MatchString(w.Text) {
			r.path("change_permissions", w, exact, tree(c.args, "s"))
		}
	}
}

// changeFolder keeps the folders from before, because a cd that fails leaves the
// next command there, unless that command only runs when the cd worked.
func changeFolder(r *reader, c call) {
	_, rest, _ := r.flags(c.args, "", "L P e")
	if len(rest) == 0 {
		rest = []shell.Word{plain("~")}
	}
	if len(rest) > 1 || rest[0].Text == "" || stackPlace.MatchString(rest[0].Text) || rest[0].Glob || !r.readable(rest[0]) || strings.ContainsAny(rest[0].Text, hidden+inside) {
		loseFolder(r, c)
		return
	}
	var list []string
	for _, cwd := range r.cwds {
		path, err := r.clean(rest[0].Text, cwd)
		if err != nil {
			loseFolder(r, c)
			return
		}
		for _, form := range path.Both() {
			if !slices.Contains(list, form) {
				list = append(list, form)
			}
		}
	}
	for _, cwd := range r.cwds {
		if !r.inOrder && !slices.Contains(list, cwd) {
			list = append(list, cwd)
		}
	}
	if len(list) > maxFolders {
		loseFolder(r, c)
		return
	}
	r.cwds = list
}

// stackPlace matches cd - and pushd +1, which go to a folder from before.
var stackPlace = regexp.MustCompile(`^[-+][0-9]*$`)

// maxFolders limits the folders that a line of cd commands could end in.
const maxFolders = 16

// loseFolder makes every later relative path unreadable.
func loseFolder(r *reader, _ call) { r.cwds = []string{""} }

// evaluates refuses words that the shell would read a second time: in
// a[$(command)] the command runs even when the word is in quotes.
func (r *reader) evaluates(c call) bool {
	if slices.ContainsFunc(c.args, func(w shell.Word) bool {
		return strings.Contains(w.Text, "[") && (strings.Contains(w.Text, "$(") || strings.Contains(w.Text, "`"))
	}) {
		r.closed(c)
		return true
	}
	return false
}

// arch runs a program for another kind of processor.
func arch(r *reader, c call) {
	args := c.args
	for len(args) > 0 && slices.Contains([]string{"-x86_64", "-x86_64h", "-arm64", "-arm64e", "-i386", "-32", "-64"}, args[0].Text) {
		args = args[1:]
	}
	if len(args) == 0 {
		return
	}
	if strings.HasPrefix(args[0].Text, "-") {
		r.closed(c)
		return
	}
	c.args = args
	r.run(c)
}

// source runs a file inside the shell itself, so later commands can mean something else.
func source(r *reader, c call) {
	if len(c.args) == 0 || strings.HasPrefix(c.args[0].Text, "-") || c.args[0].Dynamic && !r.readable(c.args[0]) {
		r.closed(c)
		return
	}
	r.runScript(c, c.args)
	r.sourced = true
}

func switchUser(r *reader, c call) {
	flags, _, odd := r.flags(c.args, "c command s shell g group G supp-group w whitelist-environment", "l m p P f login preserve-environment pty fast")
	if odd || has(flags, "s shell") {
		r.closed(c)
		return
	}
	for _, f := range flags {
		if f.name == "c" || f.name == "command" {
			if f.value.Dynamic {
				r.unreadable = true
				return
			}
			r.inside(c, f.value.Text, false)
			return
		}
	}
	if c.input {
		r.closed(c)
		return
	}
	r.other(c)
}

func declare(r *reader, c call) {
	for _, w := range c.args {
		name, _, _ := strings.Cut(w.Text, "=")
		reference := c.name != "export" && strings.HasPrefix(name, "-") && strings.Contains(name, "n")
		if reference || shell.ChangesRun(strings.TrimSuffix(name, "+")) || w.Dynamic && !assignment.MatchString(w.Text) {
			r.closed(c)
			return
		}
	}
}

func copyFiles(r *reader, c call) {
	flags, rest, odd := r.flags(c.args, "S t suffix target-directory m o g mode owner group strip-program", "a b f i n p r R d H L P u v x l s T D C c "+
		"archive backup force interactive no-clobber recursive update verbose symbolic preserve no-target-directory directory parents no-dereference dereference relative logical physical compare reflink sparse")
	if has(flags, "strip-program") {
		r.closed(c)
		return
	}
	if c.name == "install" && has(flags, "d directory") {
		for _, w := range rest {
			r.path("write", w, sure(odd), alone)
		}
		return
	}
	var target *shell.Word
	for _, f := range flags {
		if f.name == "t" || f.name == "target-directory" {
			target = &f.value
		}
	}
	if target == nil && len(rest) > 1 {
		target, rest = &rest[len(rest)-1], rest[:len(rest)-1]
	}
	if target == nil && c.name == "ln" && len(rest) == 1 {
		target = &shell.Word{Text: "."}
	}
	// A copied folder brings names that are not in the text, and so does a moved
	// one. A link gives a second way to everything below its target.
	from, to := alone, alone
	switch {
	case c.name == "cp" && has(flags, "r R a recursive archive"):
		from, to = whole, searched
	case c.name == "mv":
		from, to = searched, searched
		if target != nil {
			from = r.moved(rest, *target)
		}
	case c.name == "ln":
		from = searched
	}
	for _, w := range rest {
		r.path("read", w, sure(odd), from)
		if c.name == "ln" {
			r.linked(w)
		}
		if c.name == "mv" {
			r.path("delete", w, sure(odd), from)
		}
	}
	if target == nil {
		r.add("execute", "command", c.name, partial)
		return
	}
	r.path("write", *target, sure(odd), to)
	r.placed(*target, rest)
	r.copied(rest, *target, to == alone)
	if c.name == "ln" {
		r.tie(*target)
		for _, w := range rest {
			r.tie(w)
			if has(flags, "s symbolic") {
				r.fromLink(w, *target)
			}
			w.Text = target.Text + "/" + path.Base(w.Text)
			r.tie(w)
		}
	}
}

var fileName = regexp.MustCompile(`[^/\\.][^/\\]*\.[A-Za-z0-9]+$`)

// moved says how much a move takes along. The text does not say whether it is a
// file or a folder, so only a name with an ending that stays on this machine is
// taken for a file.
func (r *reader) moved(sources []shell.Word, target shell.Word) depth {
	forms, _, ok := r.tryLocate(target)
	if !ok || slices.ContainsFunc(forms, func(form string) bool { return strings.HasPrefix(form, "//") }) ||
		slices.ContainsFunc(sources, func(w shell.Word) bool { return !fileName.MatchString(w.Text) }) {
		return whole
	}
	return searched
}

// linked adds what a link opens up: writing through it changes the place that it leads to.
func (r *reader) linked(w shell.Word) {
	forms, labels, ok := r.tryLocate(w)
	if !ok {
		return
	}
	for _, form := range forms {
		if strings.HasPrefix(form, "//") {
			r.sendTo(form)
		}
		if startsAgain(form) {
			r.add("change_persistence", "path", form, partial, labels...)
		}
	}
}

// fromLink adds the place that a symbolic link with a relative path leads to.
// The path counts from the folder of the link, and the link can be inside target.
func (r *reader) fromLink(source, target shell.Word) {
	name := strings.ReplaceAll(source.Text, `\`, "/")
	if absolute(name) || source.Dynamic || target.Dynamic || source.From != nil || target.From != nil {
		return
	}
	place := strings.ReplaceAll(target.Text, `\`, "/")
	for _, folder := range []string{path.Dir(place), place} {
		if folder == "." {
			continue
		}
		one := shell.Word{Text: folder + "/" + name, Glob: source.Glob || target.Glob}
		r.tie(one)
		// Without .. it stays below the link, and only a new label says something new.
		_, labels, ok := r.tryLocate(one)
		if _, known, _ := r.tryLocate(source); ok && !strings.Contains(name, "..") &&
			!slices.ContainsFunc(labels, func(label string) bool { return !slices.Contains(known, label) }) {
			continue
		}
		r.path("read", one, partial, searched)
		r.linked(one)
	}
}

// sendTo adds the effect of handing a network path to a program that may write there.
func (r *reader) sendTo(form string) {
	if server, _, _ := strings.Cut(strings.TrimLeft(form, `/\`), "/"); server != "wsl.localhost" {
		r.send(server, partial)
	}
}

// placed looks at the names that files get inside a target folder: cp x/.bashrc ~ changes ~/.bashrc.
func (r *reader) placed(target shell.Word, sources []shell.Word) {
	if target.Glob || strings.ContainsAny(target.Text, hidden+inside) {
		return
	}
	for _, source := range sources {
		names := parts(strings.TrimRight(source.Text, `/\`))
		name := names[len(names)-1]
		name = name[strings.LastIndexByte(name, ':')+1:]
		one := target
		one.Text += "/" + name
		one.Glob = source.Glob && strings.ContainsAny(name, "*?[")
		if strings.ContainsAny(source.Text, hidden+inside) || source.Dynamic && strings.Contains(name, "$") {
			one.Text, one.Glob = target.Text+"/*", true
		}
		forms, labels, ok := r.tryLocate(one)
		switch {
		case !ok:
		case slices.Contains(labels, OwnProgram), slices.Contains(labels, OwnFolder) && !one.Glob:
			r.addPath("write", forms, labels, exact)
		case !one.Glob && startsAgain(forms[0]) && !startsAgain("/"+strings.TrimRight(target.Text, "/")):
			for _, form := range forms {
				r.add("change_persistence", "path", form, exact, labels...)
			}
		}
	}
}

func diskCopy(r *reader, c call) {
	for _, typ := range []string{"if=", "of="} {
		for _, w := range c.args {
			if strings.HasPrefix(w.Text, typ) {
				r.path(map[string]string{"if=": "read", "of=": "write"}[typ], after(w, 3), exact, alone)
			} else if w.Dynamic && !strings.Contains(w.Text, "=") {
				r.unreadable = true
			}
		}
	}
}

func patch(r *reader, c call) {
	flags, rest, odd := r.flags(c.args, "i o d p D F B z r V Y g input output directory strip reject-file fuzz", "R N E f l s t u c b forward reverse dry-run backup batch silent force")
	for _, f := range flags {
		switch f.name {
		case "i", "input":
			r.stream("read", f.value, exact)
		case "o", "output", "r", "reject-file":
			r.stream("write", f.value, exact)
		case "d", "directory":
			r.path("write", f.value, partial, searched)
		}
	}
	if len(rest) == 0 && !has(flags, "d directory") {
		r.path("write", plain("."), partial, searched) // the patch names the files
	}
	for i, w := range rest {
		if i == 0 {
			r.path("write", w, sure(odd), alone)
		} else {
			r.path("read", w, exact, alone)
		}
	}
}

const tarValues = "f C T X b K N V g H I L F file directory files-from exclude-from exclude transform strip-components owner group mode " +
	"use-compress-program to-command checkpoint-action rsh-command info-script new-volume-script one-top-level"

func tar(r *reader, c call) {
	args := c.args
	// tar czf a.tgz dir: the first word holds flags without a dash, and their values follow in order.
	if len(args) > 0 && !strings.HasPrefix(args[0].Text, "-") {
		var opened []shell.Word
		rest := args[1:]
		for _, letter := range args[0].Text {
			opened = append(opened, plain("-"+string(letter)))
			if slices.Contains(strings.Fields(tarValues), string(letter)) && len(rest) > 0 {
				opened = append(opened, rest[0])
				rest = rest[1:]
			}
		}
		args = append(opened, rest...)
	}
	flags, rest, odd := r.flags(args, tarValues, "c x t r u d A z j J a v p P k m O h S Z w W n G l o i "+
		"create extract get list append update delete gzip bzip2 xz zstd verbose preserve-permissions keep-old-files dereference auto-compress wildcards no-same-owner numeric-owner exclude-vcs remove-files to-stdout")
	if has(flags, "I F use-compress-program to-command checkpoint-action rsh-command info-script new-volume-script T files-from") {
		r.closed(c)
		return
	}
	archive, folder, folders := shell.Word{}, plain("."), 0
	for _, f := range flags {
		switch f.name {
		case "f", "file":
			archive = f.value
		case "C", "directory":
			folder = f.value
			folders++
		}
	}
	if folders > 1 { // each one counts only for the names after it
		r.closed(c)
		return
	}
	toFile := func(typ string) {
		if host, _, there := r.machine(archive); there {
			r.reach(host, typ == "write")
		} else if archive.Text != "" {
			r.stream(typ, archive, sure(odd))
		}
	}
	if !has(flags, "c create r append u update") {
		toFile("read")
		if !has(flags, "t list d O to-stdout") {
			r.path("write", folder, partial, searched)
		}
		return
	}
	for _, w := range rest {
		if strings.HasPrefix(w.Text, "@") { // bsdtar adds the files of another archive
			r.path("read", after(w, 1), partial, alone)
		}
		if folder.Text != "." && !absolute(w.Text) && w.Text != "" {
			text := w.Text
			w = shell.Word{Text: folder.Text + "/" + text, Dynamic: w.Dynamic || folder.Dynamic, Glob: w.Glob}
		}
		r.path("read", w, sure(odd), whole)
		if has(flags, "remove-files") {
			r.path("delete", w, sure(odd), searched)
		}
	}
	toFile("write")
}

func absolute(text string) bool {
	return text != "" && strings.ContainsAny(text[:1], `/\~$`) || drive.MatchString(text)
}

func zip(r *reader, c call) {
	flags, rest, odd := r.flags(c.args, "b n t P i x TT password unzip-command", "r R q v j m u f y 0 e D X g o T l S FS recurse-paths quiet encrypt test junk-paths update")
	if has(flags, "unzip-command") || slices.ContainsFunc(c.args, func(w shell.Word) bool { return strings.HasPrefix(w.Text, "-") && strings.Contains(w.Text, "TT") }) {
		r.closed(c)
		return
	}
	if has(flags, "@") { // the names come from standard input
		if len(c.given) == 0 {
			c.given = []shell.Word{plain(hidden)}
		}
		for _, w := range c.given {
			r.path("read", w, partial, alone)
		}
	}
	if has(flags, "R") {
		r.path("read", plain("."), sure(odd), whole)
	}
	for _, w := range rest[min(1, len(rest)):] {
		below := alone
		if has(flags, "r recurse-paths R") {
			below = whole
		}
		r.path("read", w, sure(odd), below)
		if has(flags, "m") {
			r.path("delete", w, exact, below)
		}
	}
	if len(rest) > 0 {
		r.stream("write", rest[0], sure(odd))
	}
}

func unzip(r *reader, c call) {
	flags, rest, odd := r.flags(c.args, "d x P O I", "l p t v o n q u j a b C L z Z f")
	if len(rest) > 0 {
		r.stream("read", rest[0], sure(odd))
	}
	if has(flags, "l p t v z Z") {
		return
	}
	folder := plain(".")
	for _, f := range flags {
		if f.name == "d" {
			folder = f.value
		}
	}
	r.path("write", folder, partial, searched)
}

// gzip also reads the other programs that replace a file with its packed or unpacked form.
func gzip(r *reader, c call) {
	flags, rest, odd := r.flags(c.args, "S suffix o T threads", "c d f k l n N q r t v z s stdout to-stdout decompress uncompress keep force list test quiet verbose recursive best fast rm")
	for _, w := range rest {
		if w.Text == "-" {
			continue
		}
		from, to := alone, alone
		if has(flags, "r recursive") {
			from, to = whole, searched
		}
		r.path("read", w, sure(odd), from)
		if !has(flags, "c stdout to-stdout l list t test") {
			r.path("write", w, partial, to)
		}
	}
	for _, f := range flags {
		if f.name == "o" {
			r.stream("write", f.value, exact)
		}
	}
}

func jq(r *reader, c call) {
	var args []shell.Word
	filter := 1
	for i := 0; i < len(c.args); i++ {
		w := c.args[i]
		// These flags take two values, which the shared helper does not know.
		switch w.Text {
		case "--arg", "--argjson":
			i += 2
		case "--slurpfile", "--rawfile":
			if i+2 < len(c.args) {
				r.path("read", c.args[i+2], exact, alone)
			}
			i += 2
		case "--args", "--jsonargs":
			i = len(c.args)
		default:
			args = append(args, w)
		}
	}
	flags, rest, _ := r.flags(args, "f from-file L indent", "")
	for _, f := range flags {
		if f.name == "f" || f.name == "from-file" || f.name == "L" {
			r.path("read", f.value, exact, alone)
			if f.name != "L" {
				filter = 0
			}
		}
	}
	for _, w := range rest[min(filter, len(rest)):] {
		r.stream("read", w, exact)
	}
}

var (
	findStart = regexp.MustCompile(`^-([HLP]|O[0-9]*)$`)
	findValue = regexp.MustCompile(`^-(i?name|i?path|i?wholename|i?regex|regextype|type|xtype|size|[acm]time|[acm]min|newer..|[ac]?newer|user|group|uid|gid|perm|maxdepth|mindepth|samefile|inum|links|used|fstype)$`)
)

func find(r *reader, c call) {
	args := c.args
	for len(args) > 0 && findStart.MatchString(args[0].Text) {
		args = args[1:]
	}
	var places []shell.Word
	for len(args) > 0 && !strings.HasPrefix(args[0].Text, "-") && args[0].Text != "(" && args[0].Text != "!" {
		places = append(places, args[0])
		args = args[1:]
	}
	if len(places) == 0 {
		places = []shell.Word{plain(".")}
	}
	var names []string
	for i, w := range args {
		if slices.Contains(strings.Fields("-name -iname -path -ipath -wholename -iwholename"), w.Text) && i+1 < len(args) {
			names = append(names, strings.TrimPrefix(args[i+1].Text, "./"))
		}
	}
	for _, place := range places {
		if strings.ContainsAny(place.Text, hidden+inside) || place.Glob {
			r.path("read", place, exact, alone)
		} else {
			r.searchIn(place, alone, names...)
		}
	}
	r.feed = filesIn(places)
	for i := 0; i < len(args); i++ {
		w := args[i]
		if w.Dynamic && (!w.Quoted || i == 0 || !findValue.MatchString(args[i-1].Text)) {
			r.unreadable = true // it can be -delete
		}
		switch w.Text {
		case "-delete":
			for _, place := range places {
				r.path("delete", place, exact, searched)
			}
		case "-fprint", "-fprint0", "-fprintf", "-fls":
			if i+1 < len(args) {
				r.path("write", args[i+1], exact, alone)
			}
			i++
		case "-files0-from":
			r.closed(c)
		case "-exec", "-execdir", "-ok", "-okdir":
			end := i + 1
			for end < len(args) && args[end].Text != ";" && !(args[end].Text == "+" && args[end-1].Text == "{}") {
				end++
			}
			hides, feed := r.partial, r.feed
			r.partial = true
			r.run(call{args: fill(args[i+1:end], "{}", foundIn(places, args)), input: c.input, depth: c.depth})
			r.partial, r.feed = hides, feed
			i = end
		}
	}
}

// foundIn stands for the files that find hands to a command. One -name narrows them down.
func foundIn(places, args []shell.Word) []shell.Word {
	end, count := "/**", 0
	for i, w := range args {
		switch w.Text {
		case "-name", "-iname":
			count++
			if i+1 < len(args) && !args[i+1].Dynamic && !strings.Contains(args[i+1].Text, "/") {
				end = "/**/" + args[i+1].Text
			}
		case "-o", "-or", "!", "-not", ",":
			count = 2
		}
	}
	if count > 1 {
		end = "/**"
	}
	var list []shell.Word
	for _, place := range places {
		place.Text += end
		place.Glob = true
		list = append(list, place)
	}
	return list
}

func sed(r *reader, c call) {
	// -i can be followed by a suffix in the same word, on macOS also in the next word.
	flags, rest, _ := r.flags(c.args, "e f l expression file line-length", "n E r s u z a i")
	inPlace, script := false, false
	for _, w := range c.args {
		inPlace = inPlace || strings.HasPrefix(w.Text, "--i") || strings.HasPrefix(w.Text, "-") && !strings.HasPrefix(w.Text, "--") && sedInPlace.MatchString(w.Text)
	}
	programs := []shell.Word{}
	for _, f := range flags {
		switch f.name {
		case "e", "expression":
			script = true
			programs = append(programs, f.value)
		case "f", "file":
			script = true
			r.path("read", f.value, exact, alone)
			r.closed(c)
		}
	}
	if !script && len(rest) > 0 {
		programs, rest = rest[:1], rest[1:]
	}
	for _, program := range programs {
		if program.Dynamic || strings.ContainsAny(program.Text, hidden+inside) || !harmlessSed(program.Text) {
			r.closed(c)
		}
	}
	for _, w := range rest {
		r.stream("read", w, exact)
		if inPlace {
			r.path("write", w, exact, alone)
		}
	}
}

var sedInPlace = regexp.MustCompile(`^-[a-dg-km-zA-Z]*[iI]`)

// harmlessSed says whether a sed program only selects and changes text. The
// commands w and e write files and run programs, and r reads files.
func harmlessSed(program string) bool {
	i := 0
	// section moves behind the next mark that has no backslash before it.
	section := func(mark byte) bool {
		for ; i < len(program); i++ {
			if program[i] == '\\' {
				i++
			} else if program[i] == mark {
				i++
				return true
			}
		}
		return false
	}
	skip := func(letters string) {
		for i < len(program) && strings.IndexByte(letters, program[i]) >= 0 {
			i++
		}
	}
	for {
		skip(" \t\r\n;{}")
		if i >= len(program) {
			return true
		}
		for i < len(program) && (program[i] == '/' || strings.IndexByte("0123456789$,~+! ", program[i]) >= 0) {
			i++
			if program[i-1] == '/' {
				if !section('/') {
					return false
				}
				skip("IM")
			}
		}
		if i >= len(program) {
			return false
		}
		command := program[i]
		i++
		switch {
		case command == 's' || command == 'y':
			if i >= len(program) || program[i] == '\\' || program[i] == '\n' {
				return false
			}
			mark := program[i]
			i++
			if !section(mark) || !section(mark) {
				return false
			}
			skip("gpiIM0123456789")
		case strings.IndexByte("pPdDqQ=gGhHxnNlz", command) >= 0:
			skip(" 0123456789")
		default:
			return false
		}
		if i < len(program) && strings.IndexByte(" \t\r\n;}", program[i]) < 0 {
			return false
		}
	}
}

// awkSign matches the parts of an awk program that run commands, write files or
// read other files. After print, > writes a file. Before it, > compares.
var awkSign = regexp.MustCompile(`(?s)system|getline|ARGV|@|\||print.*>`)

func awk(r *reader, c call) {
	flags, rest, _ := r.flags(c.args, "F v f E i l e source file include load exec assign field-separator", "")
	if has(flags, "f E i l file include load exec") {
		for _, f := range flags {
			if slices.Contains(strings.Fields("f E file exec"), f.name) {
				r.path("read", f.value, exact, alone)
			}
		}
		r.closed(c)
	}
	var programs []shell.Word
	for _, f := range flags {
		if f.name == "e" || f.name == "source" {
			programs = append(programs, f.value)
		}
	}
	if len(programs) == 0 && !has(flags, "f E file exec") && len(rest) > 0 {
		programs, rest = rest[:1], rest[1:]
	}
	for _, program := range programs {
		text := strings.NewReplacer("||", " ", ">=", " ").Replace(program.Text)
		if program.Dynamic || strings.ContainsAny(text, hidden+inside) || awkSign.MatchString(text) {
			r.closed(c)
		}
	}
	for _, w := range rest {
		if !assignment.MatchString(w.Text) {
			r.stream("read", w, exact)
		}
	}
}

func persist(r *reader, c call) {
	if len(c.args) > 0 && slices.Contains([]string{"-l", "-V", "-c"}, c.args[0].Text) {
		return
	}
	r.add("change_persistence", "command", c.name, exact)
}

func crontab(r *reader, c call) {
	flags, rest, _ := r.flags(c.args, "u", "l e r i")
	if has(flags, "l") {
		return
	}
	for _, w := range rest {
		r.stream("read", w, exact)
	}
	r.add("change_persistence", "command", c.name, exact)
}

// verb is the first argument that is not a flag, in lower case.
func verb(args []shell.Word) string {
	for _, w := range args {
		if !strings.HasPrefix(w.Text, "-") {
			if w.Dynamic {
				return ""
			}
			return strings.ToLower(w.Text)
		}
	}
	return ""
}

func schtasks(r *reader, c call) {
	if len(c.args) == 0 {
		return
	}
	switch strings.ToLower(strings.TrimLeft(c.args[0].Text, "/-")) {
	case "query":
	case "run", "end":
		r.other(c)
	default:
		r.add("change_persistence", "command", c.name, exact)
	}
}

func systemctl(r *reader, c call) {
	switch verb(c.args) {
	case "enable", "reenable", "link", "edit", "preset", "preset-all", "add-wants", "add-requires", "unmask", "set-default", "revert", "":
		r.add("change_persistence", "command", c.name, exact)
	case "status", "show", "cat", "is-active", "is-enabled", "is-failed", "list-units", "list-unit-files", "list-timers":
	default:
		r.other(c)
	}
}

func launchctl(r *reader, c call) {
	switch verb(c.args) {
	case "load", "bootstrap", "enable", "submit", "":
		r.add("change_persistence", "command", c.name, exact)
	case "list", "print":
	default:
		r.other(c)
	}
}

func serviceControl(r *reader, c call) {
	args := c.args
	if len(args) > 0 && strings.HasPrefix(args[0].Text, `\\`) {
		args = args[1:]
	}
	switch verb(args) {
	case "create", "config", "failure", "":
		r.add("change_persistence", "command", c.name, exact)
	case "query", "queryex", "qc":
	default:
		r.other(c)
	}
}

// startKey matches places in the Windows registry that start programs.
var startKey = regexp.MustCompile(`(?i)\\(run|runonce|runonceex|runservices|winlogon|services|image file execution options|appinit_dlls|active setup)(\\|$)`)

func registry(r *reader, c call) {
	if len(c.args) < 2 {
		r.add("execute", "command", c.name, partial)
		return
	}
	key := c.args[1]
	if key.Dynamic {
		r.unreadable = true
		return
	}
	switch action := verb(c.args); action {
	case "query", "compare":
		r.add("read", "record", "registry", exact)
	case "export", "save":
		r.add("read", "record", "registry", exact)
		if len(c.args) > 2 {
			r.path("write", c.args[2], exact, alone)
		}
	case "add", "copy", "delete":
		typ := map[string]string{"add": "write", "copy": "write", "delete": "delete"}[action]
		r.add(typ, "record", "registry", exact)
		if typ == "write" && startKey.MatchString(strings.ReplaceAll(key.Text, "/", `\`)) {
			r.add("change_persistence", "record", "registry", exact)
		}
	default: // import and load bring in keys that cannot be seen here
		r.add("write", "record", "registry", partial)
		r.add("change_persistence", "record", "registry", partial)
		r.path("read", key, exact, alone)
	}
}

// address matches a web or other address anywhere in an argument.
var address = regexp.MustCompile("(?i)[a-z][a-z0-9+.-]*://[^\\s\"'<>|`,;)]*")

// other reads a command that Pharos does not know. Its name is all that is
// sure, so addresses and labelled files in its arguments count as used.
func (r *reader) other(c call) {
	r.add("execute", "command", c.name, partial)
	r.arguments(c.args, alone)
	// Most programs name the file that they write in one of these ways.
	for i, w := range c.args {
		file := shell.Word{}
		switch name, value, found := strings.Cut(w.Text, "="); {
		case found && (name == "--output" || name == "--out" || name == "--outfile"):
			file = after(w, len(w.Text)-len(value))
		case (name == "-o" || name == "--output" || name == "-out" || name == "--out" || name == "--outfile") && i+1 < len(c.args):
			file = c.args[i+1]
		}
		if !looksLikeFile.MatchString(file.Text) {
			continue
		}
		if forms, labels, ok := r.tryLocate(file); ok {
			r.addPath("write", forms, labels, partial)
		}
	}
}

var looksLikeFile = regexp.MustCompile(`^[^-:=,][^:=,]*(?:[/\\][^:=,]*|\.[A-Za-z0-9]{1,8})$|^[A-Za-z]:[/\\]`)

// packs is for programs that take or fill whole folders, but whose flags are not read.
func packs(r *reader, c call) {
	r.add("execute", "command", c.name, partial)
	r.arguments(c.args, searched)
	for _, w := range c.args {
		for _, form := range r.starters(w) { // it may be the target
			r.add("change_persistence", "path", form, partial)
		}
	}
}

// starters returns the forms of a path that something reads when it starts.
func (r *reader) starters(w shell.Word) []string {
	forms, _, ok := r.tryLocate(w)
	if !ok {
		return nil
	}
	return slices.DeleteFunc(forms, func(form string) bool { return !startsAgain(form) })
}

// publishes finds the many ways to upload a package or an image.
func (r *reader) publishes(c call) {
	if !publisher.MatchString(c.name) {
		return
	}
	for _, w := range c.args {
		if slices.Contains([]string{"publish", "push", "--push", "upload"}, strings.ToLower(w.Text)) {
			r.add("send_external", "unknown", "package registry", partial)
			return
		}
	}
}

var publisher = regexp.MustCompile(`^(docker|podman|nerdctl|buildah|skopeo|cargo|gem|poetry|pdm|hatch|flit|uv|twine|npm|yarn|pnpm|bun|dotnet|nuget|helm|lerna)$`)

func outside(r *reader, c call) {
	r.other(c)
	r.add("send_external", "unknown", "", partial)
}

func (r *reader) arguments(args []shell.Word, below depth) {
	for _, w := range args {
		found := address.FindAllString(w.Text, -1)
		for _, one := range found {
			scheme, _, _ := strings.Cut(strings.ToLower(one), "://")
			switch {
			case scheme == "file":
				r.visit(one, true, partial)
			case w.Dynamic || scheme != "http" && scheme != "https":
				r.add("send_external", "unknown", "", partial)
			default:
				r.visit(one, true, partial)
			}
		}
		if len(found) > 0 {
			w.Text = address.ReplaceAllString(w.Text, "")
		}
		if w.Text != "" {
			r.labelled(w, below)
		}
	}
}

// labelled looks for paths in an argument whose meaning is not known, also
// between signs such as = and @. A labelled path counts as read, and a path on
// another machine as a place where data can go.
func (r *reader) labelled(w shell.Word, below depth) {
	if strings.Contains(w.Text, hidden) || w.Glob && w.Text == "[0-9]" { // a number from $((i+1))
		return
	}
	if len(w.Text) > maxValue {
		r.unreadable = true
		return
	}
	texts := []string{w.Text}
	if strings.HasPrefix(w.Text, "-") && len(w.Text) > 2 { // -Fhr/pay.csv
		texts = append(texts, w.Text[2:])
	}
	from := 0
	for i := range len(w.Text) {
		if strings.IndexByte("=:@,;", w.Text[i]) >= 0 && len(texts) < maxPieces {
			// docker run -v ~:/data and --data=@file,address
			texts = append(texts, w.Text[from:i], w.Text[i+1:])
			from = i + 1
		}
	}
	for _, text := range texts {
		one := w
		one.Text = text
		one.Glob = w.Glob && strings.ContainsAny(text, "*?[")
		forms, labels, ok := r.tryLocateBelow(one, below)
		if place := networkPath.FindStringSubmatch(text); !ok && place != nil && text != "" {
			r.send(place[1], partial) // the rest of the path is not known, but the machine is
		}
		for _, form := range forms {
			if strings.HasPrefix(form, "//") {
				r.sendTo(form)
			}
		}
		if ok && len(labels) > 0 {
			for _, form := range forms {
				r.add("read", "path", form, partial, labels...)
			}
			return
		}
	}
}

const maxPieces = 24

// networkPath matches a path on another machine, also in the long form of Windows.
var networkPath = regexp.MustCompile(`(?i)^[/\\]{2}(?:[?.][/\\]+unc[/\\]+)?([a-z0-9][^/\\$%` + "`" + `]*)[/\\]+[^/\\]`)

// tryLocate is for words that may be no path at all, where that is no reason to stop.
func (r *reader) tryLocate(w shell.Word) (forms, labels []string, ok bool) {
	return r.tryLocateBelow(w, alone)
}

func (r *reader) tryLocateBelow(w shell.Word, below depth) (forms, labels []string, ok bool) {
	quiet := &reader{Analyser: r.Analyser, cwds: r.cwds, powershell: r.powershell, work: r.work, outputs: r.outputs, places: r.places, seen: map[string]bool{}}
	forms, labels, ok = quiet.locate(w, below)
	r.work = quiet.work
	r.unreadable = r.unreadable || r.work > maxWork
	return forms, labels, ok
}
