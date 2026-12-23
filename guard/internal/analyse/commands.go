package analyse

import (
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
	for name := range strings.FieldsSeq("echo pwd date whoami true false : test [ [[ which type uname sleep exit clear basename dirname " +
		"seq id hostname tty nproc arch uptime wait unset set umask") {
		commands[name] = func(*reader, call) {}
	}
	commands["printf"] = func(r *reader, c call) {
		if len(c.args) > 0 && strings.HasPrefix(c.args[0].Text, "-v") { // it sets a variable, which can be PATH
			r.closed(c)
		}
	}
	commands["openssl"] = func(r *reader, c call) {
		if strings.HasPrefix(verb(c.args), "s_") { // it opens a connection
			r.closed(c)
			return
		}
		r.other(c)
	}
	for name := range strings.FieldsSeq("eval source . iex invoke-expression alias trap enable hash socat fish csh tcsh parallel watch") {
		commands[name] = (*reader).closed
	}
	// These talk to services outside, and what they send is not in the text.
	for name := range strings.FieldsSeq("gh glab aws az gcloud gsutil s3cmd rclone heroku vercel netlify wrangler firebase flyctl mail mailx sendmail mutt dig nslookup host whois ping") {
		commands[name] = outside
	}
	for _, name := range []string{"docker", "podman"} {
		commands[name] = func(r *reader, c call) {
			if verb(c.args) == "push" {
				outside(r, c)
				return
			}
			r.other(c)
		}
	}
	for name := range strings.FieldsSeq("bash sh zsh dash ksh ash") {
		commands[name] = shellProgram
	}
	commands["pwsh"], commands["powershell"], commands["cmd"] = powershellProgram, powershellProgram, cmdProgram
	addRunners()
}

var (
	assignment = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)(\[[^\]]*\])?\+?=`)
	// These variables change which program runs, what it loads or where it connects.
	riskyVariable = regexp.MustCompile(`(?i)^(PATH|PATHEXT|HOME|USERPROFILE|IFS|ENV|BASH_.*|SHELL.*|ZDOTDIR|PROMPT_COMMAND|PS[0-4]|CDPATH|GLOBIGNORE|.*EDITOR|VISUAL|.*PAGER|BROWSER|LESS.*|` +
		`LD_.*|DYLD_.*|GIT_.*|.*ASKPASS|.*PROXY|CURL_HOME|WGETRC|PIP_.*|UV_.*|NPM_CONFIG_.*|CARGO_.*|RUSTC.*|TAR_OPTIONS|RSYNC_.*|RIPGREP_CONFIG_PATH|POSIXLY_CORRECT)$`)
	prints = regexp.MustCompile(`(?i)^(echo|printf|write-output)$`)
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
	before := r.powershell
	r.powershell = powershell
	for i, one := range list {
		var from []shell.Word
		if one.Piped && i > 0 {
			from = list[i-1].Words
		}
		r.command(one, from, depth)
		if r.unreadable {
			break
		}
	}
	r.powershell = before
}

func (r *reader) command(one shell.Command, from []shell.Word, depth int) {
	c := call{args: one.Words, input: one.Piped || one.Input != nil, depth: depth}
	for _, redirect := range one.Redirects {
		if !redirect.Write {
			c.input = true
			r.path("read", redirect.Target, exact, false)
		}
	}
	// What echo or a here-document gives to xargs is known.
	switch {
	case one.Input != nil && !one.Input.Dynamic:
		c.given = words(one.Input.Text)
	case len(from) > 1 && prints.MatchString(from[0].Text):
		for _, word := range from[1:] {
			if word.Dynamic {
				c.given = nil
				break
			}
			c.given = append(c.given, words(word.Text)...)
		}
	}
	r.run(c)
	for _, redirect := range one.Redirects {
		if redirect.Write {
			r.path("write", redirect.Target, exact, false)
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
			if riskyVariable.MatchString(variable[1]) {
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
		if program.Text == "" || program.Glob && program.Text != "?" || !r.readable(program) || strings.Contains(program.Text, hidden) {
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
			r.path("read", program, exact, false)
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
				if c.name != "exec" {
					r.add("execute", "command", c.name, partial)
				}
				return
			}
			continue
		}
		before := r.added
		if !r.powershell || cut >= 0 || c.name != base || !r.cmdlet(c) {
			if handle, found := commands[c.name]; found {
				handle(r, c)
			} else {
				r.other(c)
			}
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
			r.path("read", f.value, exact, false)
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

// fill puts every given word in the place of a mark such as {}.
func fill(args []shell.Word, mark string, given []shell.Word) []shell.Word {
	var list []shell.Word
	for _, arg := range args {
		if !strings.Contains(arg.Text, mark) {
			list = append(list, arg)
			continue
		}
		for _, one := range given {
			filled := arg
			filled.Text = strings.ReplaceAll(arg.Text, mark, one.Text)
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
			if w.Dynamic && !w.Quoted && !r.readable(w) {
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
				if i := slices.IndexFunc(valued, func(full string) bool { return len(full) > 1 && strings.HasPrefix(full, name) }); i >= 0 {
					name = valued[i]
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
}

const grepFlags = "A B C m d D after-context before-context context max-count include exclude exclude-dir directories devices label color colour binary-files "

var readers = map[string]reads{
	"cat": {}, "tac": {with: "s separator"}, "rev": {}, "nl": {with: "b d f h i l n s v w"}, "bat": {with: "l r H language line-range style theme"},
	"head": {with: "n c lines bytes"}, "tail": {with: "n c s lines bytes pid sleep-interval"},
	"less": {with: "b h j p P t T x y z", files: "k", out: "o O log-file"}, "more": {with: "n"},
	"grep":  {with: grepFlags + "e regexp", files: "f file exclude-from", text: "e regexp f file", skip: 1},
	"egrep": {with: grepFlags + "e regexp", files: "f file exclude-from", text: "e regexp f file", skip: 1},
	"fgrep": {with: grepFlags + "e regexp", files: "f file exclude-from", text: "e regexp f file", skip: 1},
	"rg": {with: "A B C m M j E d r t T g e regexp after-context before-context context max-count max-columns threads encoding max-depth replace type type-not type-add " +
		"glob iglob sort sortr color colors engine max-filesize", files: "f file ignore-file", text: "e regexp f file files type-list", never: "pre hostname-bin", skip: 1, folder: true},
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

func (r *reader) readFiles(c call, kind reads) {
	flags, rest, _ := r.flags(c.args, kind.with+" "+kind.files+" "+kind.out+" "+kind.never, "")
	if has(flags, kind.never) {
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
	folder := kind.folder && !(c.name == "rg" && c.input) || strings.HasSuffix(c.name, "grep") && has(flags, "r R recursive")
	if len(rest) == 0 && folder {
		rest = []shell.Word{plain(".")}
	}
	for i, w := range rest {
		if i == 1 && kind.second {
			r.stream("write", w, exact)
		} else {
			r.stream("read", w, exact)
		}
	}
	for _, f := range flags {
		if slices.Contains(strings.Fields(kind.out), f.name) {
			r.stream("write", f.value, exact)
		}
	}
}

// stream is a path where a single dash means standard input or output.
func (r *reader) stream(typ string, w shell.Word, certainty string) {
	if w.Text != "-" {
		r.path(typ, w, certainty, false)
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
	for _, f := range flags {
		if slices.Contains(strings.Fields(kind.files), f.name) {
			r.path("read", f.value, exact, false)
		}
	}
	for _, w := range rest {
		if w.Text == "-" && c.name == "tee" {
			continue
		}
		r.path(kind.typ, w, sure(odd), false)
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
			r.path("read", f.value, exact, false)
			skip = 0
		}
	}
	for _, w := range rest[min(skip, len(rest)):] {
		r.path("change_permissions", w, sure(odd), false)
	}
	if len(rest) <= skip {
		r.add("execute", "command", c.name, partial)
	}
}

var removesMode = regexp.MustCompile(`^-[rwxXst]+$`)

// windowsSwitch matches /f or //f, which programs on Windows use for flags.
var windowsSwitch = regexp.MustCompile(`^//?[A-Za-z?]+(:.*)?$`)

func icacls(r *reader, c call) {
	if len(c.args) == 1 {
		r.path("read", c.args[0], exact, false)
	} else if len(c.args) > 1 {
		r.path("change_permissions", c.args[0], exact, false)
	}
}

func takeown(r *reader, c call) {
	for i, w := range c.args {
		if strings.EqualFold(strings.TrimLeft(w.Text, "/"), "f") && i+1 < len(c.args) {
			r.path("change_permissions", c.args[i+1], exact, false)
			return
		}
	}
	r.add("change_permissions", "command", c.name, partial)
}

func attrib(r *reader, c call) {
	for _, w := range c.args {
		if !strings.HasPrefix(w.Text, "+") && !strings.HasPrefix(w.Text, "-") && !windowsSwitch.MatchString(w.Text) {
			r.path("change_permissions", w, exact, false)
		}
	}
}

// changeFolder keeps the folder from before, because a cd that fails leaves the next command there.
func changeFolder(r *reader, c call) {
	_, rest, _ := r.flags(c.args, "", "L P e")
	if len(rest) == 0 {
		rest = []shell.Word{plain("~")}
	}
	if len(rest) > 1 || rest[0].Text == "-" || rest[0].Glob || !r.readable(rest[0]) || len(r.cwds) > 8 {
		loseFolder(r, c)
		return
	}
	if forms, _, ok := r.locate(rest[0], false); ok && !slices.Contains(r.cwds, forms[0]) {
		r.cwds = append([]string{forms[0]}, r.cwds...)
	} else if ok {
		i := slices.Index(r.cwds, forms[0])
		r.cwds[0], r.cwds[i] = r.cwds[i], r.cwds[0]
	}
}

// loseFolder makes every later relative path unreadable.
func loseFolder(r *reader, _ call) { r.cwds = []string{""} }

func declare(r *reader, c call) {
	for _, w := range c.args {
		name, _, _ := strings.Cut(w.Text, "=")
		if riskyVariable.MatchString(strings.TrimSuffix(name, "+")) || w.Dynamic && !assignment.MatchString(w.Text) {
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
			r.path("write", w, sure(odd), false)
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
	for _, w := range rest {
		r.path("read", w, sure(odd), c.name == "cp" && has(flags, "r R a recursive archive"))
		if c.name == "mv" {
			r.path("delete", w, sure(odd), false)
		}
	}
	if target == nil {
		r.add("execute", "command", c.name, partial)
		return
	}
	r.path("write", *target, sure(odd), false)
	r.placed(*target, rest)
}

// placed looks at the names that files get inside a target folder: cp x/.bashrc ~ changes ~/.bashrc.
func (r *reader) placed(target shell.Word, sources []shell.Word) {
	if target.Glob || strings.Contains(target.Text, hidden) {
		return
	}
	for _, source := range sources {
		if source.Glob || source.Dynamic || strings.Contains(source.Text, hidden) {
			continue
		}
		names := parts(strings.TrimRight(source.Text, `/\`))
		inside := target
		inside.Text += "/" + names[len(names)-1]
		if !startsAgain(inside.Text) {
			continue
		}
		if forms, labels, ok := r.locate(inside, false); ok {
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
				r.path(map[string]string{"if=": "read", "of=": "write"}[typ], after(w, 3), exact, false)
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
			r.path("write", f.value, partial, false)
		}
	}
	if len(rest) == 0 && !has(flags, "d directory") {
		r.path("write", plain("."), partial, false)
	}
	for i, w := range rest {
		if i == 0 {
			r.path("write", w, sure(odd), false)
		} else {
			r.path("read", w, exact, false)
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
	archive, folder := shell.Word{}, plain(".")
	for _, f := range flags {
		switch f.name {
		case "f", "file":
			archive = f.value
		case "C", "directory":
			folder = f.value
		}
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
			r.path("write", folder, partial, false)
		}
		return
	}
	for _, w := range rest {
		if folder.Text != "." && !absolute(w.Text) && w.Text != "" {
			text := w.Text
			w = shell.Word{Text: folder.Text + "/" + text, Dynamic: w.Dynamic || folder.Dynamic, Glob: w.Glob}
		}
		r.path("read", w, sure(odd), true)
		if has(flags, "remove-files") {
			r.path("delete", w, sure(odd), false)
		}
	}
	toFile("write")
}

func absolute(text string) bool {
	return text != "" && strings.ContainsAny(text[:1], `/\~$`) || drive.MatchString(text)
}

func zip(r *reader, c call) {
	flags, rest, odd := r.flags(c.args, "b n t P i x TT password unzip-command", "r R q v j m u f y 0 e D X g o T l S FS recurse-paths quiet encrypt test junk-paths update")
	if has(flags, "unzip-command TT") {
		r.closed(c)
		return
	}
	for _, w := range rest[min(1, len(rest)):] {
		r.path("read", w, sure(odd), has(flags, "r recurse-paths"))
		if has(flags, "m") {
			r.path("delete", w, exact, false)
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
	r.path("write", folder, partial, false)
}

// gzip also reads the other programs that replace a file with its packed or unpacked form.
func gzip(r *reader, c call) {
	flags, rest, odd := r.flags(c.args, "S suffix o T threads", "c d f k l n N q r t v z s stdout to-stdout decompress uncompress keep force list test quiet verbose recursive best fast rm")
	for _, w := range rest {
		if w.Text == "-" {
			continue
		}
		r.path("read", w, sure(odd), has(flags, "r recursive"))
		if !has(flags, "c stdout to-stdout l list t test") {
			r.path("write", w, partial, false)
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
				r.path("read", c.args[i+2], exact, false)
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
			r.path("read", f.value, exact, false)
			if f.name != "L" {
				filter = 0
			}
		}
	}
	for _, w := range rest[min(filter, len(rest)):] {
		r.stream("read", w, exact)
	}
}

func find(r *reader, c call) {
	args := c.args
	for len(args) > 0 && slices.Contains([]string{"-H", "-L", "-P"}, args[0].Text) {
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
		if strings.Contains(place.Text, hidden) || place.Glob {
			r.path("read", place, exact, false)
		} else {
			r.searchIn(place, names...)
		}
	}
	for i := 0; i < len(args); i++ {
		w := args[i]
		if w.Dynamic && !w.Quoted {
			r.unreadable = true
		}
		switch w.Text {
		case "-delete":
			for _, place := range places {
				r.path("delete", place, exact, false)
			}
		case "-fprint", "-fprint0", "-fprintf", "-fls":
			if i+1 < len(args) {
				r.path("write", args[i+1], exact, false)
			}
			i++
		case "-files0-from":
			r.closed(c)
		case "-exec", "-execdir", "-ok", "-okdir":
			end := i + 1
			for end < len(args) && args[end].Text != ";" && !(args[end].Text == "+" && args[end-1].Text == "{}") {
				end++
			}
			hides := r.partial
			r.partial = true
			// The found files are inside these folders.
			r.run(call{args: fill(args[i+1:end], "{}", places), input: c.input, depth: c.depth})
			r.partial = hides
			i = end
		}
	}
}

func sed(r *reader, c call) {
	// -i can be followed by a suffix in the same word, on macOS also in the next word.
	flags, rest, _ := r.flags(c.args, "e f l expression file line-length", "n E r s u z a i")
	inPlace, script := false, false
	for _, w := range c.args {
		inPlace = inPlace || strings.HasPrefix(w.Text, "--in-place") || strings.HasPrefix(w.Text, "-") && !strings.HasPrefix(w.Text, "--") && sedInPlace.MatchString(w.Text)
	}
	programs := []shell.Word{}
	for _, f := range flags {
		switch f.name {
		case "e", "expression":
			script = true
			programs = append(programs, f.value)
		case "f", "file":
			script = true
			r.path("read", f.value, exact, false)
			r.closed(c)
		}
	}
	if !script && len(rest) > 0 {
		programs, rest = rest[:1], rest[1:]
	}
	for _, program := range programs {
		if program.Dynamic || !harmlessSed(program.Text) {
			r.closed(c)
		}
	}
	for _, w := range rest {
		r.stream("read", w, exact)
		if inPlace {
			r.path("write", w, exact, false)
		}
	}
}

var sedInPlace = regexp.MustCompile(`^-[nErsuz]*i`)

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

// awkSign matches the parts of an awk program that run commands, write files or read other files.
var awkSign = regexp.MustCompile(`system|getline|ARGV|[|>@]`)

func awk(r *reader, c call) {
	flags, rest, _ := r.flags(c.args, "F v f E i l e source file include load exec assign field-separator", "")
	if has(flags, "f E i l file include load exec") {
		for _, f := range flags {
			if slices.Contains(strings.Fields("f E file exec"), f.name) {
				r.path("read", f.value, exact, false)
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
		if program.Dynamic || awkSign.MatchString(text) {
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
	for _, w := range c.args {
		switch strings.ToLower(strings.TrimLeft(w.Text, "/")) {
		case "query":
			return
		case "run", "end":
			r.other(c)
			return
		}
	}
	if len(c.args) > 0 {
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
			r.path("write", c.args[2], exact, false)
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
		r.path("read", key, exact, false)
	}
}

// address matches a web or other address anywhere in an argument.
var address = regexp.MustCompile("(?i)[a-z][a-z0-9+.-]*://[^\\s\"'<>|`,;)]*")

// other reads a command that Pharos does not know. Its name is all that is
// sure, so addresses and labelled files in its arguments count as used.
func (r *reader) other(c call) {
	r.add("execute", "command", c.name, partial)
	r.arguments(c.args)
}

func outside(r *reader, c call) {
	r.other(c)
	r.add("send_external", "unknown", "", partial)
}

func (r *reader) arguments(args []shell.Word) {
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
			continue
		}
		r.labelled(w)
	}
}

// labelled adds a read when an argument, or the part behind =, : or @, names a labelled path.
func (r *reader) labelled(w shell.Word) {
	if strings.Contains(w.Text, hidden) || !r.readable(w) {
		return
	}
	texts := []string{w.Text}
	for i := range len(w.Text) {
		if strings.IndexByte("=:@", w.Text[i]) >= 0 && len(texts) < 8 {
			texts = append(texts, w.Text[i+1:])
		}
	}
	for _, text := range texts {
		one := w
		one.Text = text
		one.Glob = w.Glob && strings.ContainsAny(text, "*?[")
		if forms, labels, ok := r.tryLocate(one); ok && len(labels) > 0 {
			r.addPath("read", forms, labels, partial)
			return
		}
	}
}

// tryLocate is for words that may be no path at all, where that is no reason to stop.
func (r *reader) tryLocate(w shell.Word) (forms, labels []string, ok bool) {
	quiet := &reader{Analyser: r.Analyser, cwds: r.cwds, powershell: r.powershell, work: r.work}
	forms, labels, ok = quiet.locate(w, false)
	r.work = quiet.work
	r.unreadable = r.unreadable || r.work > maxWork
	return forms, labels, ok
}
