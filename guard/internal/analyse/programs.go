package analyse

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/shell"
)

// addRunners fills in the commands that run other code or install it.
func addRunners() {
	for name := range strings.FieldsSeq("python python2 python3 pythonw py pypy pypy3 node nodejs ruby perl php lua luajit rscript osascript deno bun java tsx ts-node") {
		commands[name] = interpreter
	}
	for name := range strings.FieldsSeq("npm pnpm yarn") {
		commands[name] = nodePackages
	}
	for name := range strings.FieldsSeq("npx bunx pnpx uvx") {
		commands[name] = func(r *reader, c call) { r.runPackage(c, c.args) }
	}
	for name, kind := range installers {
		commands[name] = func(r *reader, c call) { r.installer(c, kind) }
	}
	commands["pipx"] = pipx
	commands["uv"] = uv
}

var (
	versioned = regexp.MustCompile(`^(python|pythonw|pypy|ruby|perl|php|lua|pip|node|gem|bash)-?[0-9][0-9.]*$`)
	// Code given on the command line, alone or in a group of letters.
	pythonCode   = regexp.MustCompile(`^-[bBdEhiIOPqRsSuvVx]*c`)
	pythonModule = regexp.MustCompile(`^-[bBdEhiIOPqRsSuvVx]*m(.*)$`)
	otherCode    = regexp.MustCompile(`^(-[A-Za-z0-9.]*[eEpr]|--ev|--pr|--ex|--ru)`)
	loadsData    = regexp.MustCompile(`^(--import|--require|--loader|--experimental-loader|-r)(=?data:|$)`)
	asksOnly     = regexp.MustCompile(`^(--version|-V|-v|--help|-h|-version)$`)
)

// interpreter reads programs that run a script. What the script does is hidden.
func interpreter(r *reader, c call) {
	args := c.args
	switch c.name {
	case "deno", "bun":
		switch knownVerb(r, args, "eval repl - install i add a x create update publish remove run test bench task serve") {
		case "eval", "repl", "-":
			r.closed(c)
			return
		case "install", "i", "add", "a", "x", "create", "update", "publish", "remove":
			nodePackages(r, c)
			return
		case "run", "test", "bench", "task", "serve":
			_, args = splitAt(args, knownVerb(r, args, "run test bench task serve"))
		}
	}
	for i := 0; i < len(args); i++ {
		w := args[i]
		switch {
		case strings.Contains(w.Text, hidden):
			r.closed(c)
			return
		case w.Dynamic && !r.readable(w):
			r.unreadable = true
			return
		case w.Text == "-" || w.Text == "/dev/stdin":
			r.closed(c)
			return
		case strings.HasPrefix(c.name, "py") && pythonModule.MatchString(w.Text):
			module := w
			module.Text = pythonModule.FindStringSubmatch(w.Text)[1]
			rest := args[i+1:]
			if module.Text == "" && len(rest) > 0 {
				module, rest = rest[0], rest[1:]
			}
			if module.Dynamic {
				r.unreadable = true
				return
			}
			if module.Text == "pip" || module.Text == "pipx" || module.Text == "twine" || module.Text == "uv" || module.Text == "poetry" {
				r.run(call{args: append([]shell.Word{module}, rest...), input: c.input, depth: c.depth})
				return
			}
			r.add("execute", "command", c.name, partial)
			r.arguments(rest, alone)
			return
		case loadsData.MatchString(w.Text) && (strings.Contains(w.Text, "data:") || i+1 < len(args) && strings.HasPrefix(args[i+1].Text, "data:")):
			r.closed(c)
			return
		case (w.Text == "-r" || w.Text == "--require" || w.Text == "--import" || w.Text == "--loader" || w.Text == "--env-file") && strings.HasPrefix(c.name, "node") && i+1 < len(args):
			r.add("execute", "command", c.name, partial)
			i++
			r.labelled(args[i], alone)
		case w.Text == "-jar" && i+1 < len(args), w.Text == "-f" && c.name == "php" && i+1 < len(args):
		case strings.HasPrefix(c.name, "py") && pythonCode.MatchString(w.Text), !strings.HasPrefix(c.name, "py") && c.name != "java" && otherCode.MatchString(w.Text):
			r.closed(c)
			r.arguments(args[i+1:], alone)
			return
		case strings.HasPrefix(w.Text, "-"), c.name == "py" && w.Text == "":
			if len(args) == 1 && asksOnly.MatchString(w.Text) {
				return
			}
			if (w.Text == "-W" || w.Text == "-X" || w.Text == "-cp" || w.Text == "-classpath" || w.Text == "--config") && i+1 < len(args) {
				i++
				r.labelled(args[i], alone)
			} else {
				r.labelled(w, alone)
			}
		default:
			r.add("execute", "command", c.name, partial)
			switch {
			case strings.Contains(w.Text, "://"):
				r.webPlace(w, false, exact)
			case c.name != "java" || strings.HasSuffix(strings.ToLower(w.Text), ".jar") || strings.HasSuffix(strings.ToLower(w.Text), ".java"):
				r.path("read", w, exact, alone)
				if _, made := r.made(w); made { // the same as code given on the command line
					r.closed(c)
				}
			}
			r.arguments(args[i+1:], alone)
			return
		}
	}
	// Without a script the program reads its code from standard input.
	if c.input {
		r.closed(c)
		return
	}
	r.add("execute", "command", c.name, partial)
}

// shellProgram reads bash -c "text" again, or names the script that a shell runs.
func shellProgram(r *reader, c call) {
	flags, rest, odd := r.flags(c.args, "o O rcfile init-file", "c l i e x u v r s n a f h m p B C E H P T login norc noprofile posix version help restricted verbose")
	if odd || has(flags, "s rcfile init-file") || strings.Contains(first(rest).Text, hidden) {
		r.closed(c)
		return
	}
	if has(flags, "c") {
		if len(rest) == 0 || rest[0].Dynamic {
			r.closed(c)
			return
		}
		r.inside(c, rest[0].Text, false)
		r.arguments(rest[1:], alone)
		return
	}
	if has(flags, "version help") {
		return
	}
	if len(rest) == 0 {
		if c.input {
			r.closed(c)
		} else {
			r.add("execute", "command", c.name, partial)
		}
		return
	}
	r.runScript(c, rest)
}

func first(list []shell.Word) shell.Word {
	if len(list) == 0 {
		return shell.Word{}
	}
	return list[0]
}

// runScript is for a script file: Pharos knows which file, not what it does.
func (r *reader) runScript(c call, args []shell.Word) {
	if args[0].Text == "-" || strings.HasPrefix(args[0].Text, "/dev/") || isOutput(args[0]) {
		r.closed(c)
		return
	}
	r.add("execute", "command", c.name, partial)
	r.path("read", args[0], exact, alone)
	r.arguments(args[1:], alone)
	r.runMade(c, args[0], r.powershell && c.name == "." || c.name == "pwsh" || c.name == "powershell")
}

// inside reads a command line that was the argument of another command.
func (r *reader) inside(c call, text string, powershell bool) {
	hides, cwds := r.partial, r.cwds
	r.script(text, powershell, c.depth+1)
	r.partial, r.cwds = hides, cwds
}

func powershellProgram(r *reader, c call) {
	args := c.args
	for i := 0; i < len(args); i++ {
		w := args[i]
		if w.Dynamic || strings.Contains(w.Text, hidden) {
			r.closed(c)
			return
		}
		name, isFlag := strings.CutPrefix(strings.ToLower(w.Text), "-")
		short := func(full string, least int) bool {
			return isFlag && len(name) >= least && strings.HasPrefix(full, name)
		}
		switch {
		case short("command", 1):
			r.powershellText(c, args[i+1:])
			return
		case short("file", 1):
			if i+1 < len(args) {
				r.runScript(c, args[i+1:])
			} else {
				r.closed(c)
			}
			return
		case short("version", 1) && len(args) == 1 || short("help", 1):
			return
		case short("noprofile", 3), short("noninteractive", 4), short("nologo", 3), short("noexit", 3), short("mta", 2), short("sta", 2), short("login", 1):
		case short("executionpolicy", 2), name == "ep" && isFlag, short("windowstyle", 1), short("inputformat", 2), short("outputformat", 1), short("version", 1):
			i++
		case isFlag: // -EncodedCommand, -WorkingDirectory, -Settings and everything not known
			r.closed(c)
			return
		case c.name == "pwsh":
			r.runScript(c, args[i:])
			return
		default:
			r.powershellText(c, args[i:])
			return
		}
	}
	if c.input {
		r.closed(c)
		return
	}
	r.add("execute", "command", c.name, partial)
}

func (r *reader) powershellText(c call, args []shell.Word) {
	var texts []string
	for _, w := range args {
		if w.Dynamic || w.Glob || strings.Contains(w.Text, hidden) {
			r.closed(c)
			return
		}
		texts = append(texts, w.Text)
	}
	text := strings.Join(texts, " ")
	if text == "" || text == "-" {
		r.closed(c)
		return
	}
	r.inside(c, text, true)
}

// plainCmd matches text without the signs that cmd.exe gives a meaning of its own.
var plainCmd = regexp.MustCompile(`^[^\^%!&|<>()"'` + "`" + `$;@{},=\r\n*?\[\]]+$`)

// cmdOwn matches the commands of cmd.exe that PowerShell has under the same name.
var cmdOwn = regexp.MustCompile(`(?i)^(del|erase|copy|type|move|ren|rd|rmdir|md|mkdir|dir|echo|cd|chdir|start)$`)

// cmdSpecial matches words that start another command, and commands with a sign
// glued to them, as in copy/y.
var cmdSpecial = regexp.MustCompile(`(?i)^(if|for|call|else|do|goto|rem|set|setlocal|pushd|popd|verify|path|assoc|ftype)$|^(del|erase|copy|type|move|ren|rename|rd|rmdir|md|mkdir|dir|echo|cd|chdir|start|call|if|for|mklink|set)[^A-Za-z0-9_-]`)

func cmdProgram(r *reader, c call) {
	args := c.args
	for len(args) > 0 && windowsSwitch.MatchString(args[0].Text) {
		name := strings.ToLower(strings.TrimLeft(args[0].Text, "/"))
		args = args[1:]
		if name != "c" && name != "k" {
			continue
		}
		var texts []string
		for _, w := range args {
			if w.Dynamic || strings.Contains(w.Text, hidden) {
				r.closed(c)
				return
			}
			texts = append(texts, w.Text)
		}
		text := strings.Join(texts, " ")
		list := words(text)
		if !plainCmd.MatchString(text) || len(list) == 0 || c.depth >= maxDepth || cmdSpecial.MatchString(list[0].Text) {
			r.closed(c)
			return
		}
		// For its own commands, words such as /s and /q are flags. Programs may see them as paths.
		own := cmdOwn.MatchString(list[0].Text)
		if own {
			list = append(list[:1], slices.DeleteFunc(list[1:], func(w shell.Word) bool { return windowsSwitch.MatchString(w.Text) })...)
			// copy a+b joins files, and in del x/q the flag belongs to no name.
			if slices.ContainsFunc(list[1:], func(w shell.Word) bool { return strings.ContainsAny(w.Text, "/+") }) {
				r.closed(c)
				return
			}
		}
		before, cwds := r.powershell, r.cwds
		r.powershell = own
		r.run(call{args: list, input: c.input, depth: c.depth + 1})
		r.powershell, r.cwds = before, cwds
		return
	}
	r.closed(c)
}

// installer describes a program that installs packages.
type installer struct {
	verbs string // subcommands that install
	names string // flags with a value
	files string // flags whose value is a file with more packages
	paths string // flags whose value is itself a package
	links string // flags whose value is a web address to install from
	quiet string // subcommands that only show something
}

var installers = map[string]installer{
	"pip": {verbs: "install download wheel", names: "t target prefix root src platform python-version implementation abi cache-dir log timeout retries trusted-host only-binary no-binary progress-bar config-settings global-option d dest w wheel-dir proxy",
		files: "r requirement c constraint", paths: "e editable", links: "i index-url extra-index-url f find-links", quiet: "list show freeze check --version help index"},
	"pip3":           {},
	"gem":            {verbs: "install i update", names: "v version i install-dir n bindir P", links: "s source", quiet: "list search info env"},
	"cargo":          {verbs: "install add", names: "version vers features F p package bin example target root j jobs branch tag rev rename registry profile", paths: "git path", links: "index", quiet: "tree metadata search --version version"},
	"go":             {verbs: "install get", names: "o p ldflags tags gcflags mod", quiet: "version env list doc help"},
	"brew":           {verbs: "install reinstall upgrade tap", quiet: "list info search --version doctor deps outdated"},
	"apt":            {verbs: "install reinstall upgrade full-upgrade", names: "o t c", quiet: "list search show policy"},
	"apt-get":        {verbs: "install reinstall upgrade dist-upgrade", names: "o t c"},
	"dnf":            {verbs: "install reinstall upgrade update", quiet: "list search info"},
	"yum":            {verbs: "install reinstall upgrade update", quiet: "list search info"},
	"apk":            {verbs: "add upgrade", names: "t virtual", links: "X repository", quiet: "info search list"},
	"choco":          {verbs: "install upgrade", names: "version", links: "s source", quiet: "list search info"},
	"winget":         {verbs: "install upgrade add", names: "v version scope e l location", paths: "id name", files: "m manifest", links: "s source", quiet: "list search show"},
	"scoop":          {verbs: "install update", names: "a arch", quiet: "list search info status"},
	"conda":          {verbs: "install create update", names: "n name p prefix c channel", files: "f file", quiet: "list info search"},
	"poetry":         {verbs: "add install update", names: "G group source extras E", quiet: "show check version"},
	"pdm":            {verbs: "add install update sync", names: "G group", quiet: "list info"},
	"composer":       {verbs: "require install update", names: "d working-dir", quiet: "show"},
	"install-module": {}, "install-package": {}, "install-script": {},
}

func (r *reader) installer(c call, kind installer) {
	if c.name == "pip3" {
		kind = installers["pip"]
	}
	what := knownVerb(r, c.args, kind.verbs+" "+kind.quiet)
	if c.name == "go" && slices.ContainsFunc(c.args, func(w shell.Word) bool { return goClosed.MatchString(w.Text) }) ||
		c.name == "cargo" && slices.ContainsFunc(c.args, func(w shell.Word) bool { return strings.HasPrefix(w.Text, "--conf") }) {
		r.closed(c)
		return
	}
	if slices.Contains(strings.Fields(kind.quiet), what) || what == "" && len(c.args) == 1 && asksOnly.MatchString(c.args[0].Text) {
		return
	}
	if !slices.Contains(strings.Fields(kind.verbs), what) {
		r.other(c)
		return
	}
	// What stands before the verb is a flag or the value of one, never a package.
	before, rest := splitAt(c.args, what)
	r.install(c, slices.Concat(flagsOf(before), rest), kind)
}

// goClosed matches flags of go that run a program, and -w of go env, which changes later runs.
var goClosed = regexp.MustCompile(`^--?(toolexec|exec|vettool|w|u|overlay|modfile)(=.*)?$`)

// knownVerb returns the first word from the list, so that the value of a flag
// before it is not taken for the verb. A verb in a variable cannot be read.
func knownVerb(r *reader, args []shell.Word, list string) string {
	verbs := strings.Fields(list)
	for _, w := range args {
		if slices.Contains(verbs, strings.ToLower(w.Text)) {
			return strings.ToLower(w.Text)
		}
		if w.Dynamic && strings.IndexAny(w.Text, "$`") == 0 {
			r.unreadable = true
		}
	}
	return verb(args)
}

// splitAt returns the arguments before and after the verb.
func splitAt(args []shell.Word, verb string) (before, rest []shell.Word) {
	at := slices.IndexFunc(args, func(w shell.Word) bool { return strings.ToLower(w.Text) == verb })
	if at < 0 {
		return nil, args
	}
	return args[:at], args[at+1:]
}

// flagsOf keeps flags and addresses, such as --registry https://example.com.
func flagsOf(args []shell.Word) []shell.Word {
	var list []shell.Word
	for i, w := range args {
		if strings.Contains(w.Text, "://") && i > 0 && !strings.Contains(args[i-1].Text, "=") {
			list = append(list, args[i-1], w)
		} else if strings.HasPrefix(w.Text, "--") && strings.Contains(w.Text, "=") {
			list = append(list, w)
		}
	}
	return list
}

// install adds one effect for each package. Without a name, the project's own list is installed.
func (r *reader) install(c call, args []shell.Word, kind installer) {
	flags, rest, _ := r.flags(args, strings.Join([]string{kind.names, kind.files, kind.paths, kind.links}, " "), "")
	before := len(rest)
	for _, f := range flags {
		switch {
		case slices.Contains(strings.Fields(kind.files), f.name):
			if strings.Contains(f.value.Text, "://") {
				r.webPlace(f.value, false, exact)
			} else {
				r.path("read", f.value, exact, alone)
			}
		case slices.Contains(strings.Fields(kind.paths), f.name):
			rest = append(rest, f.value)
			before++
		case slices.Contains(strings.Fields(kind.links), f.name):
			if strings.Contains(f.value.Text, "://") {
				r.webPlace(f.value, false, exact)
			}
		case f.name == "proxy":
			r.proxies([]flag{f}, "proxy", true)
		}
	}
	for _, w := range rest {
		r.packageName(c, w)
	}
	if before == 0 {
		r.add("install_package", "package", "project dependencies", exact)
	}
}

var (
	versionPart = regexp.MustCompile(`[=<>!~;\[\s^].*$`)
	shortGitHub = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+(#.*)?$`)
	gitHost     = regexp.MustCompile(`^(github|gitlab|bitbucket):`)
	packageForm = regexp.MustCompile(`^[@A-Za-z0-9_][A-Za-z0-9_.@/+:-]*$`)
)

func (r *reader) packageName(c call, w shell.Word) {
	text := w.Text
	nodeStyle := slices.Contains([]string{"npm", "pnpm", "yarn", "bun", "npx", "bunx", "pnpx", "deno"}, c.name)
	switch {
	case strings.Contains(text, hidden):
		r.add("install_package", "unknown", "", partial)
	case w.Dynamic:
		r.unreadable = true
	case strings.Contains(text, "://"):
		// Only the machine is kept, because an address can hold a password.
		u, err := url.Parse(text[strings.LastIndexAny(text[:strings.Index(text, "://")], "@ ")+1:])
		if err != nil || u.Host == "" && !strings.HasSuffix(u.Scheme, "file") {
			r.unreadable = true
			return
		}
		if u.Host == "" {
			r.add("install_package", "package", "local package", exact)
			return
		}
		host := r.domain(u.Hostname())
		r.add("install_package", "package", host, exact)
		r.fetch(u.Hostname(), exact, u.User != nil)
		if u.User != nil {
			r.send(u.Hostname(), exact)
		}
	case gitHost.MatchString(text), nodeStyle && shortGitHub.MatchString(text) && !strings.HasPrefix(text, "@") && !strings.HasPrefix(text, "."):
		host := map[string]string{"gitlab": "gitlab.com", "bitbucket": "bitbucket.org"}[strings.Split(text, ":")[0]]
		if host == "" {
			host = "github.com"
		}
		r.add("install_package", "package", host, exact)
		r.fetch(host, exact, false)
	case strings.HasPrefix(text, "file:"), strings.HasPrefix(text, "."), absolute(text), w.Glob:
		r.add("install_package", "package", "local package", exact)
		file := after(w, len(text)-len(strings.TrimPrefix(text, "file:")))
		if c.name == "go" { // ./... means every package below
			file.Text = strings.TrimSuffix(file.Text, "...")
		}
		if cut := strings.IndexByte(file.Text, '['); cut > 0 && !w.Glob {
			file.Text = file.Text[:cut]
		}
		r.path("read", file, exact, alone)
	default:
		name := text
		if at := strings.LastIndexByte(name, '@'); at > 0 {
			name = name[:at]
		}
		name = versionPart.ReplaceAllString(name, "")
		if host, _, there := r.machine(plain(name)); there && strings.Contains(host, ".") {
			r.add("install_package", "package", r.domain(host), exact)
			r.fetch(host, exact, false)
			return
		}
		if !packageForm.MatchString(name) {
			r.add("install_package", "unknown", "", partial)
			return
		}
		r.add("install_package", "package", name, exact)
	}
}

var nodeInstaller = installer{names: "C prefix w workspace filter F loglevel cache userconfig tag omit include dir cwd p package", links: "registry"}

const nodeVerbs = "install i in ins inst insta instal isnt isnta isntal isntall add a ci clean-install it install-test update up upgrade link import dedupe rebuild global exec x dlx create init publish " +
	"ls list outdated why root bin prefix version help run run-script test t tst start stop restart uninstall remove rm un r unlink pack view info show search audit config get set cache login logout whoami doctor fund node"

func nodePackages(r *reader, c call) {
	what := knownVerb(r, c.args, nodeVerbs)
	args := c.args
	if what == "global" { // yarn global add
		before, rest := splitAt(args, what)
		c.args = slices.Concat(before, rest)
		nodePackages(r, c)
		return
	}
	if what != "" {
		before, rest := splitAt(args, what)
		args = slices.Concat(flagsOf(before), rest)
	}
	switch what {
	case "install", "i", "in", "ins", "inst", "insta", "instal", "isnt", "isnta", "isntal", "isntall", "add", "a", "ci", "clean-install", "it", "install-test", "update", "up", "upgrade", "link", "import", "dedupe", "rebuild":
		r.install(c, args, nodeInstaller)
	case "":
		if c.name == "yarn" && !slices.ContainsFunc(args, func(w shell.Word) bool { return asksOnly.MatchString(w.Text) }) {
			r.install(c, args, nodeInstaller)
		} else if len(args) != 1 || !asksOnly.MatchString(args[0].Text) {
			r.other(c)
		}
	case "exec", "x", "dlx", "create", "init":
		if what == "init" && len(args) == 0 || what == "init" && strings.HasPrefix(args[0].Text, "-") {
			r.path("write", plain("."), exact, alone)
			return
		}
		r.runPackage(c, args)
	case "publish":
		r.path("read", plain("."), exact, searched)
	case "version":
		typ := "read"
		if len(args) > 0 { // npm version major
			typ = "write"
		}
		r.path(typ, plain("."), exact, alone)
	case "ls", "list", "outdated", "why", "root", "bin", "prefix", "help":
		r.path("read", plain("."), exact, alone)
	default: // run, test, start and the names of scripts
		r.other(c)
	}
}

// runPackage is for npx and similar: it installs a package and runs it at once.
func (r *reader) runPackage(c call, args []shell.Word) {
	flags, rest, _ := r.wrapped(args, wrapper{with: "p package from with python c call registry cache", without: "y q yes no quiet silent"})
	if has(flags, "c call") {
		r.closed(c)
		return
	}
	named := false
	for _, f := range flags {
		switch f.name {
		case "p", "package", "from", "with":
			named = true
			r.packageName(c, f.value)
		case "registry":
			r.webPlace(f.value, false, exact)
		}
	}
	if !named && len(rest) > 0 {
		r.packageName(c, rest[0])
	}
	r.add("execute", "command", c.name, partial)
	r.arguments(rest[min(1, len(rest)):], alone)
}

func pipx(r *reader, c call) {
	what := knownVerb(r, c.args, "install inject upgrade run list uninstall")
	_, rest := splitAt(c.args, what)
	switch what {
	case "install", "inject", "upgrade":
		r.install(c, rest, installers["pip"])
		r.add("execute", "command", c.name, partial)
	case "run":
		r.runPackage(c, rest)
	case "list":
	default:
		r.other(c)
	}
}

func uv(r *reader, c call) {
	what := knownVerb(r, c.args, "pip add sync lock tool run remove init venv python cache build publish version tree export help self")
	_, rest := splitAt(c.args, what)
	switch what {
	case "pip":
		c.args = rest
		r.installer(c, installers["pip"])
	case "add":
		r.install(c, rest, installers["pip"])
	case "sync", "lock":
		r.add("install_package", "package", "project dependencies", exact)
	case "tool":
		if inner := verb(rest); inner == "run" || inner == "install" {
			_, rest = splitAt(rest, inner)
			r.runPackage(c, rest)
			return
		}
		r.other(c)
	case "run":
		r.add("install_package", "package", "project dependencies", partial)
		_, inner, odd := r.wrapped(rest, wrapper{with: "with p python extra group package env-file", without: "q isolated no-project frozen locked no-sync active"})
		if odd || len(inner) == 0 {
			r.closed(c)
			return
		}
		r.add("execute", "command", c.name, partial)
		if strings.HasSuffix(inner[0].Text, ".py") {
			r.runScript(c, inner)
			return
		}
		r.run(call{args: inner, input: c.input, depth: c.depth})
	default:
		if what != "" || len(c.args) == 0 {
			r.other(c)
		}
	}
}
