package analyse

import (
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/paths"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/shell"
)

const (
	curlValues = "A b c C d D e E F H K m o P Q r t T u U w x X y Y z output-dir data data-ascii data-binary data-raw data-urlencode json form form-string upload-file request cookie cookie-jar " +
		"header proxy-header user proxy-user user-agent referer oauth2-bearer aws-sigv4 config output dump-header trace trace-ascii stderr libcurl etag-save etag-compare hsts alt-svc write-out " +
		"proxy preproxy socks4 socks4a socks5 socks5-hostname proxy1.0 noproxy url url-query connect-to resolve doh-url mail-from mail-rcpt mail-auth login-options sasl-authzid unix-socket abstract-unix-socket variable max-time connect-timeout retry retry-delay retry-max-time " +
		"limit-rate max-redirs range cert key cacert capath cert-type key-type pass ciphers tls-max interface dns-servers local-port quote speed-limit speed-time netrc-file engine continue-at time-cond max-filesize " +
		"proto proto-default proto-redir keepalive-time expect100-timeout parallel-max pinnedpubkey crlfile"
	curlSimple = "0 1 2 3 4 6 a B f g G i I j J k l L M n N O p q R s S v V Z h # : fail fail-with-body silent show-error location location-trusted insecure compressed include head get verbose globoff http1.0 http1.1 http2 http3 " +
		"ipv4 ipv6 no-buffer no-progress-meter progress-bar remote-name remote-name-all remote-header-name create-dirs parallel netrc netrc-optional tlsv1 tlsv1.2 tlsv1.3 ssl-reqd next version help retry-all-errors retry-connrefused " +
		"tcp-nodelay raw path-as-is disable no-keepalive basic digest anyauth"
	// These can carry data out next to the address.
	curlSends = "d data data-ascii data-binary data-raw data-urlencode json F form form-string T upload-file b cookie H header proxy-header u user U proxy-user A user-agent e referer " +
		"oauth2-bearer aws-sigv4 E cert n netrc netrc-optional netrc-file Q quote url-query"
	// These run something, read more flags from a file or connect to another place than the address says.
	curlClosed = "K config variable connect-to resolve unix-socket abstract-unix-socket engine proto-default"
)

func curl(r *reader, c call) {
	flags, rest, odd := r.flags(c.args, curlValues, curlSimple+" mail-rcpt-allowfails")
	if has(flags, curlClosed) || slices.ContainsFunc(flags, func(f flag) bool {
		return strings.HasPrefix(f.name, "expand-") || (f.name == "w" || f.name == "write-out") && strings.Contains(f.value.Text, "%output{")
	}) {
		r.closed(c)
		return
	}
	sends, folder := has(flags, curlSends), "."
	places := []shell.Word{}
	for _, f := range flags {
		switch f.name {
		case "url":
			if strings.HasPrefix(f.value.Text, "@") {
				r.closed(c)
				return
			}
			places = append(places, f.value)
		case "X", "request":
			sends = sends || r.changesThings(f.value)
		case "mail-rcpt":
			sends = true
			r.recipients(f.value)
		case "output-dir":
			folder = f.value.Text
			if f.value.Dynamic {
				r.unreadable = true
			}
		case "d", "data", "data-ascii", "data-binary", "json", "H", "header", "proxy-header", "w", "write-out":
			r.maybeFile(f.value)
			if strings.HasPrefix(f.value.Text, "@") {
				r.stream("read", after(f.value, 1), exact)
			}
		case "data-urlencode", "url-query":
			if !strings.Contains(f.value.Text, "=") {
				r.maybeFile(f.value)
			}
			if at := strings.IndexAny(f.value.Text, "@="); at >= 0 && f.value.Text[at] == '@' {
				r.stream("read", after(f.value, at+1), exact)
			}
		case "F", "form":
			r.form(f.value)
		case "b", "cookie":
			if !strings.Contains(f.value.Text, "=") {
				r.stream("read", f.value, exact)
			}
		case "T", "upload-file":
			if strings.ContainsAny(f.value.Text, "{[") { // curl makes several names of it
				r.unreadable = true
			}
			if f.value.Text != "." {
				r.stream("read", f.value, exact)
			}
		case "E", "cert", "key", "cacert", "netrc-file", "etag-compare":
			r.stream("read", f.value, exact)
		}
		if f.value.Dynamic && !f.value.Quoted {
			r.unreadable = true
		}
	}
	places = append(places, rest...)
	r.proxies(flags, "x proxy preproxy socks4 socks4a socks5 socks5-hostname proxy1.0 doh-url", sends)
	for _, place := range places {
		if mailPlace.MatchString(place.Text) {
			r.host(place, sure(odd))
			if !has(flags, "mail-rcpt mail-rcpt-allowfails") {
				r.add("send_external", "unknown", "", partial)
			}
			continue
		}
		r.webPlace(place, sends, sure(odd))
	}
	if len(places) == 0 && !has(flags, "V version h help") {
		r.add("execute", "command", c.name, partial)
	}
	for _, f := range flags {
		switch f.name {
		case "o", "output", "c", "cookie-jar", "D", "dump-header", "trace", "trace-ascii", "stderr", "libcurl", "etag-save", "hsts", "alt-svc":
			if f.value.Text != "-" && f.value.Text != "" {
				if folder != "." && !absolute(f.value.Text) {
					f.value.Text = folder + "/" + f.value.Text
				}
				r.path("write", f.value, exact, alone)
			}
		case "O", "remote-name", "remote-name-all":
			for _, place := range places {
				r.download(folder, place, "", has(flags, "J remote-header-name"))
			}
		}
	}
}

var mailPlace = regexp.MustCompile(`(?i)^smtps?://`)

// maybeFile refuses a value that starts with a variable, because it can hold @ and a file name.
func (r *reader) maybeFile(value shell.Word) {
	if value.Dynamic && strings.IndexAny(value.Text, "$`(<") == 0 {
		r.unreadable = true
	}
}

var formHeaders = regexp.MustCompile(`(?i);\s*headers\s*=\s*[@<]`)

// form reads name=@file;type=text/csv, name=<file and several files with commas between them.
func (r *reader) form(value shell.Word) {
	if formHeaders.MatchString(value.Text) {
		r.unreadable = true
		return
	}
	at := strings.IndexByte(value.Text, '=')
	r.maybeFile(after(value, at+1))
	if at < 0 || at+1 >= len(value.Text) || !strings.ContainsAny(value.Text[at+1:at+2], "@<") {
		return
	}
	for file := range strings.SplitSeq(value.Text[at+2:], ",") {
		one := value
		one.Text, _, _ = strings.Cut(file, ";")
		one.Text = strings.Trim(one.Text, `"`)
		r.stream("read", one, exact)
	}
}

// changesThings says whether a request method does more than get something.
func (r *reader) changesThings(method shell.Word) bool {
	if method.Dynamic {
		r.unreadable = true
	}
	return !slices.Contains([]string{"GET", "HEAD", "OPTIONS"}, strings.ToUpper(method.Text))
}

// webPlace is an address on a command line, which may come without http://.
func (r *reader) webPlace(w shell.Word, sends bool, certainty string) {
	if w.Dynamic {
		r.unreadable = true
		return
	}
	text := w.Text
	lower := strings.ToLower(text)
	if !strings.Contains(text, "://") && !strings.HasPrefix(lower, "file:") && !strings.HasPrefix(lower, "http:") && !strings.HasPrefix(lower, "https:") &&
		!strings.Contains(text, hidden) {
		text = "http://" + text
	}
	r.visit(text, sends, certainty)
}

// proxies adds other machines that the whole request passes through.
func (r *reader) proxies(flags []flag, names string, sends bool) {
	list := strings.Fields(names)
	for _, f := range flags {
		if slices.Contains(list, f.name) && f.value.Text != "" {
			place := f.value
			if _, host, found := strings.Cut(place.Text, "://"); found {
				place.Text = "http://" + host
			}
			r.webPlace(place, sends, exact)
		}
	}
}

// download writes a file that gets its name from the address.
func (r *reader) download(folder string, place shell.Word, standard string, serverChooses bool) {
	name := standard
	text, _, _ := strings.Cut(place.Text, "?")
	if _, rest, found := strings.Cut(text, "://"); found {
		text = rest
	}
	if names := strings.Split(text, "/"); len(names) > 1 && names[len(names)-1] != "" {
		name = names[len(names)-1]
		if plain, err := url.PathUnescape(name); err == nil && !strings.ContainsAny(plain, `/\`) {
			name = plain
		}
	}
	if name == "" || serverChooses || strings.Contains(name, hidden) {
		r.path("write", plain(folder), partial, searched)
		return
	}
	r.path("write", plain(folder+"/"+name), exact, alone)
}

func wget(r *reader, c call) {
	// These are pairs of letters and not groups of flags.
	args := slices.DeleteFunc(slices.Clone(c.args), func(w shell.Word) bool {
		return slices.Contains([]string{"-nv", "-nc", "-np", "-nd", "-nH"}, w.Text)
	})
	flags, rest, odd := r.flags(args, "a A B D e g i I l o O P Q R t T U w X output-document output-file append-output directory-prefix post-data post-file body-data body-file method header user password http-user http-password "+
		"proxy-user proxy-password load-cookies save-cookies referer user-agent input-file execute config use-askpass tries timeout wait limit-rate level accept reject domains exclude-domains certificate private-key ca-certificate base cut-dirs quota warc-file rejected-log",
		"q v c N r k p m S x E K H L h V b d F 4 6 quiet verbose no-verbose continue timestamping recursive convert-links page-requisites mirror server-response spider no-check-certificate content-disposition no-clobber show-progress "+
			"no-parent no-directories no-host-directories version help https-only trust-server-names background")
	if has(flags, "i input-file e execute config use-askpass") {
		r.closed(c)
		return
	}
	sends := has(flags, "post-data post-file body-data body-file header user password http-user http-password proxy-user proxy-password load-cookies referer U user-agent certificate")
	folder, writes := ".", !has(flags, "spider V version h help")
	for _, f := range flags {
		switch f.name {
		case "method":
			sends = sends || r.changesThings(f.value)
		case "post-file", "body-file", "load-cookies", "certificate", "private-key", "ca-certificate":
			r.stream("read", f.value, exact)
		case "P", "directory-prefix":
			folder = f.value.Text
			if f.value.Dynamic {
				r.unreadable = true
			}
		}
		if f.value.Dynamic && !f.value.Quoted {
			r.unreadable = true
		}
	}
	for _, place := range rest {
		r.webPlace(place, sends, sure(odd))
	}
	if len(rest) == 0 && writes {
		r.add("execute", "command", c.name, partial)
	}
	for _, f := range flags {
		switch f.name {
		case "O", "output-document":
			writes = false
			r.stream("write", f.value, exact)
		case "o", "output-file", "a", "append-output", "save-cookies", "warc-file", "rejected-log":
			r.stream("write", f.value, exact)
		}
	}
	if writes {
		for _, place := range rest {
			r.download(folder, place, "index.html", has(flags, "content-disposition r recursive m mirror p page-requisites trust-server-names"))
		}
	}
}

func netcat(r *reader, c call) {
	flags, rest, odd := r.flags(c.args, "e c g G i I m o O p P q s T V w W x X exec sh-exec lua-exec proxy proxy-type proxy-auth source-port wait idle-timeout output",
		"4 6 b C D d F h k l L N n r S t U u v z Z a A listen udp verbose ssl ssl-verify send-only recv-only keep-open nodns crlf")
	if has(flags, "e c exec sh-exec lua-exec U") {
		r.closed(c)
		return
	}
	r.proxies(flags, "x proxy", true)
	for _, f := range flags {
		if c.name != "telnet" && (f.name == "o" || f.name == "output") {
			r.path("write", f.value, exact, alone)
		}
	}
	if len(rest) == 0 || has(flags, "l listen") {
		r.add("send_external", "unknown", "", partial)
		return
	}
	r.host(rest[0], sure(odd))
	for _, port := range rest[1:] {
		r.relays(port.Text)
	}
}

// host sends to a machine that is named on its own, such as user@example.net.
func (r *reader) host(w shell.Word, certainty string) {
	switch {
	case strings.Contains(w.Text, hidden):
		r.add("send_external", "unknown", "", partial)
	case w.Dynamic:
		r.unreadable = true
	default:
		text := w.Text
		if _, rest, found := strings.Cut(text, "://"); found {
			text, _, _ = strings.Cut(rest, "/")
			text = text[strings.LastIndexByte(text, '@')+1:]
			if !strings.HasPrefix(text, "[") {
				text, _, _ = strings.Cut(text, ":")
			}
		}
		r.send(text[strings.LastIndexByte(text, '@')+1:], certainty)
	}
}

const sshValues = "b B c D e E F i I J L m o O p P Q R S w W l"

// sshFlags refuses options that can start a program or choose another machine.
func (r *reader) sshFlags(c call, flags []flag) bool {
	for _, f := range flags {
		option := strings.ToLower(f.value.Text)
		if f.name == "F" || (f.name == "S" || f.name == "D") && c.name != "ssh" || (f.name == "W" || f.name == "I") && c.name == "ssh" || f.name == "o" && (f.value.Dynamic || strings.Contains(option, "command") || strings.Contains(option, "proxy") ||
			strings.Contains(option, "hostname") || strings.Contains(option, "include") || strings.Contains(option, "provider") || strings.Contains(option, "xauth")) {
			r.closed(c)
			return false
		}
		if f.name == "E" && c.name == "ssh" {
			r.path("write", f.value, exact, alone)
		}
		if f.name == "i" {
			r.path("read", f.value, exact, alone)
		}
		if f.name == "J" {
			for _, jump := range strings.Split(f.value.Text, ",") {
				jump, _, _ = strings.Cut(jump, ":")
				r.host(shell.Word{Text: jump, Dynamic: f.value.Dynamic}, exact)
			}
		}
	}
	return true
}

func ssh(r *reader, c call) {
	// Everything behind the machine is the command that runs there, with its own flags.
	flags, rest, odd := r.wrapped(c.args, wrapper{with: sshValues, without: "4 6 A a C f G g K k M N n q s T t V v X x Y y"})
	if !r.sshFlags(c, flags) {
		return
	}
	if len(rest) == 0 {
		return
	}
	r.host(rest[0], sure(odd))
	r.add("execute", "command", c.name, partial)
	r.arguments(rest[1:], alone)
}

func sftp(r *reader, c call) {
	flags, rest, odd := r.flags(c.args, "b B c D F i J l o P R s S X", "4 6 A a C f N p q r v")
	if !r.sshFlags(c, flags) {
		return
	}
	for _, f := range flags {
		if f.name == "b" {
			r.stream("read", f.value, exact)
		}
	}
	for _, w := range rest[:min(1, len(rest))] {
		if host, _, there := r.machine(w); there {
			r.send(host, sure(odd))
		} else {
			r.host(w, sure(odd))
		}
	}
	r.add("execute", "command", c.name, partial)
}

// machine splits user@host:path and scheme://host/path. A drive letter is not a machine.
func (r *reader) machine(w shell.Word) (host, path string, there bool) {
	if scheme, rest, found := strings.Cut(w.Text, "://"); found && scheme != "file" {
		u, err := url.Parse(w.Text)
		if err != nil || u.Host == "" {
			r.unreadable = true
			return "", "", false
		}
		_, path, _ = strings.Cut(rest, "/")
		return u.Hostname(), path, true
	}
	colon := strings.IndexByte(w.Text, ':')
	if colon <= 0 || strings.ContainsAny(w.Text[:colon], `/\`) {
		return "", "", false
	}
	host = w.Text[strings.LastIndexByte(w.Text[:colon], '@')+1 : colon]
	if drive.MatchString(w.Text) && (drive.MatchString(r.cwds[0]) || absolute(w.Text[2:])) {
		return "", "", false
	}
	return host, strings.TrimPrefix(w.Text[colon+1:], ":"), true
}

// reach adds the effect of copying to or from another machine. A name without a
// dot can be a short name from a settings file, so it is not sure.
func (r *reader) reach(host string, sends bool) {
	certainty := sure(!strings.Contains(host, "."))
	if sends {
		r.send(host, certainty)
	} else {
		r.fetch(host, certainty, false)
	}
}

// scp also reads rsync, which names files and machines in the same way.
func scp(r *reader, c call) {
	with, without := "c D F i J l o P S X", "3 4 6 A B C O p q R r s T v"
	if c.name == "rsync" {
		with = "e f B M T rsh rsync-path exclude exclude-from include include-from files-from filter log-file password-file port timeout bwlimit max-size min-size backup-dir suffix temp-dir partial-dir compare-dest copy-dest link-dest chmod chown out-format info " +
			"remote-option compress-level max-delete write-batch read-batch"
		without = "a v r z P n u l L p t g o D h H A X x c q i R S W b k K O J E N U C 4 6 y archive verbose recursive compress progress partial dry-run update links copy-links perms times group owner delete delete-before delete-during delete-after delete-excluded " +
			"human-readable checksum quiet relative inplace append whole-file stats ignore-existing existing remove-source-files force mkpath numeric-ids itemize-changes prune-empty-dirs backup"
	}
	flags, rest, odd := r.flags(c.args, with, without)
	if c.name == "scp" && !r.sshFlags(c, flags) {
		return
	}
	for _, f := range flags {
		if c.name != "rsync" {
			break
		}
		switch f.name {
		case "e", "rsh":
			if f.value.Text != "ssh" {
				r.closed(c)
				return
			}
		case "rsync-path", "M", "remote-option", "files-from", "read-batch":
			r.closed(c)
			return
		case "password-file", "exclude-from", "include-from":
			r.stream("read", f.value, exact)
		case "log-file", "write-batch":
			r.path("write", f.value, exact, alone)
		}
	}
	if len(rest) < 2 {
		r.add("execute", "command", c.name, partial)
		r.arguments(rest, alone)
		return
	}
	last := len(rest) - 1
	from, to := alone, alone
	if c.name == "rsync" || has(flags, "r") {
		from, to = whole, searched
	}
	for i, w := range rest {
		host, _, there := r.machine(w)
		if w.Dynamic && !r.readable(w) {
			r.unreadable = true
			return
		}
		switch {
		case there:
			r.reach(host, i == last)
		case i < last:
			r.path("read", w, sure(odd), from)
			if has(flags, "remove-source-files") {
				r.path("delete", w, exact, searched)
			}
		default:
			r.path("write", w, sure(odd), to)
			r.placed(w, rest[:last])
		}
		if i == last && slices.ContainsFunc(flags, func(f flag) bool { return strings.HasPrefix(f.name, "delete") }) {
			if there {
				r.add("delete", "domain", r.domain(host), partial)
			} else {
				r.path("delete", w, exact, searched)
			}
		}
	}
}

const gitHere = "." // git works on the whole folder, so the folder is the target

// gitCommands says what the common git commands do to the folder: r reads, w
// writes and d deletes. A capital letter means every file below it.
var gitCommands = map[string]string{
	"status": "r", "log": "r", "diff": "r", "show": "r", "rev-parse": "r", "blame": "r", "describe": "r", "shortlog": "r", "reflog": "r", "ls-files": "r", "ls-tree": "r",
	"cat-file": "r", "grep": "R", "rev-list": "r", "merge-base": "r", "show-ref": "r", "for-each-ref": "r", "name-rev": "r", "count-objects": "r", "fsck": "r", "check-ignore": "r", "whatchanged": "r",
	"version": "r", "help": "r", "var": "r", "symbolic-ref": "w",
	"add": "W", "commit": "w", "checkout": "W", "switch": "W", "merge": "W", "rebase": "W", "stash": "W", "reset": "W", "restore": "W", "cherry-pick": "W", "revert": "W", "tag": "w", "branch": "w",
	"init": "w", "mv": "W", "apply": "W", "am": "W", "notes": "w", "worktree": "W", "gc": "w", "remote": "w", "config": "w", "format-patch": "w", "archive": "w", "bundle": "w", "update-index": "w",
	"clean": "WD", "rm": "WD", "prune": "wd",
}

func git(r *reader, c call) {
	args := c.args
	cwds := r.cwds
	defer func() { r.cwds = cwds }()
	for len(args) > 0 && strings.HasPrefix(args[0].Text, "-") {
		switch args[0].Text {
		case "-C":
			if len(args) < 2 {
				r.closed(c)
				return
			}
			forms, _, ok := r.locate(args[1], alone)
			if !ok {
				return
			}
			r.cwds = []string{forms[0]}
			args = args[2:]
		case "--no-pager", "-P", "-p", "--paginate", "--no-optional-locks", "--literal-pathspecs", "--version", "--help":
			args = args[1:]
		default: // -c, --git-dir and others can make every command run something
			r.closed(c)
			return
		}
	}
	if len(args) == 0 {
		return
	}
	name, args := args[0], args[1:]
	if name.Dynamic {
		r.unreadable = true
		return
	}
	for i, w := range args {
		text := w.Text
		short := gitShort[name.Text]
		if strings.Contains(text, "::") && strings.HasPrefix(text, "ext") || gitClosed.MatchString(text) || short != nil && short.MatchString(text) ||
			name.Text == "bisect" && text == "run" || name.Text == "submodule" && text == "foreach" {
			r.closed(c)
			return
		}
		// A variable can be a flag, unless it is the value of one.
		if w.Dynamic && strings.IndexAny(text, "$`") == 0 && !isBranch(w) && (!w.Quoted || i == 0 || !gitValue.MatchString(args[i-1].Text)) {
			r.unreadable = true
		}
	}
	switch name.Text {
	case "push":
		r.gitPush(args)
	case "clone":
		r.gitClone(args)
	case "fetch", "pull", "ls-remote":
		_, rest, odd := r.flags(args, "o j depth deepen shallow-since shallow-exclude refmap server-option jobs strategy s X sort", "a f p t P q v u n r k 4 6 e all append force prune tags no-tags quiet verbose rebase no-rebase ff-only ff no-ff heads refs unshallow dry-run set-upstream autostash")
		place := shell.Word{}
		if len(rest) > 0 {
			place = rest[0]
		}
		r.gitPlace(place, false, sure(odd))
		if name.Text != "ls-remote" {
			r.path("write", plain(gitHere), exact, map[bool]depth{true: searched}[name.Text == "pull"])
		}
	case "send-email", "send-pack", "http-push", "lfs", "subtree", "svn", "p4":
		r.add("execute", "command", "git", partial)
		r.add("send_external", "unknown", "", partial)
		r.arguments(args, alone)
	case "submodule":
		r.gitPlace(plain(hidden), false, partial)
		r.path("write", plain(gitHere), partial, searched)
	default:
		what, known := gitCommands[name.Text]
		if !known { // an alias from the settings of git can run any program
			r.other(c)
			return
		}
		r.gitLocal(name.Text, what, args)
	}
}

// gitClosed matches git arguments that run a program. Git accepts the start of a long name.
var gitClosed = regexp.MustCompile(`^--(upl|rece|exe|ext-?[cd]|open|templ|conf)`)

// gitShort matches the short flags that run a program, also inside a group of letters.
var gitShort = map[string]*regexp.Regexp{
	"grep":   regexp.MustCompile(`^-[A-Za-z]*O`),
	"rebase": regexp.MustCompile(`^-[A-Za-z]*x`),
	"clone":  regexp.MustCompile(`^-[A-Za-z]*[uc]`),
}

// gitValue matches flags that take the next word as their value.
var gitValue = regexp.MustCompile(`^(-[A-Za-z]*[mFC]|--message|--file|--author|--date|--)$`)

var gitMessage = regexp.MustCompile(`^(-[abeopqsv]*m|--message)$`)

// isBranch says whether a word is the name of a branch that git itself printed.
// Git allows no name that starts with a dash, so it cannot be a flag.
func isBranch(w shell.Word) bool {
	if w.From == nil || w.Text != w.From.Mark || len(w.From.Commands) != 1 {
		return false
	}
	var texts []string
	for _, one := range w.From.Commands[0].Words {
		texts = append(texts, one.Text)
	}
	return slices.Contains([]string{"git branch --show-current", "git rev-parse --abbrev-ref HEAD", "git symbolic-ref --short HEAD"}, strings.Join(texts, " "))
}

// gitSetting matches settings that make later git commands run a program or go to another place.
var gitSetting = regexp.MustCompile(`(?i)^(alias\.|core\.(hookspath|sshcommand|pager|editor|fsmonitor|askpass|gitproxy|worktree)|credential|filter\.|diff\.|merge\.|url\.|include|sequence\.|gpg|pager\.|http\.|remote\.|` +
	`init\.templatedir|interactive\.|difftool\.|mergetool\.|branch\..*remote|.*\.(command|cmd|program|driver|process|textconv)$)`)

func (r *reader) gitLocal(name, what string, args []shell.Word) {
	first := verb(args)
	set := func(texts ...string) bool {
		return slices.ContainsFunc(args, func(w shell.Word) bool { return slices.Contains(texts, w.Text) })
	}
	short := func(letters, long string) bool {
		flag := regexp.MustCompile(`^-[A-Za-z]*` + letters)
		return slices.ContainsFunc(args, func(w shell.Word) bool { return flag.MatchString(w.Text) || strings.HasPrefix(w.Text, long) })
	}
	switch {
	case name == "branch" && short(`[dD]`, "--del"), name == "tag" && short("d", "--del"),
		name == "reset" && short("[^A-Za-z-]", "--ha"), name == "stash" && (first == "drop" || first == "clear"), name == "worktree" && first == "remove",
		name == "checkout" && (set("--", ".") || short("f", "--fo")), name == "remote" && (first == "remove" || first == "rm"), name == "restore":
		what = "wd"
		if name != "branch" && name != "tag" && name != "remote" {
			what = "WD"
		}
	case name == "branch" && (first == "" || set("--list", "-l", "--show-current", "--contains")), name == "tag" && (first == "" || set("-l", "--list")),
		name == "stash" && (first == "list" || first == "show"), name == "worktree" && first == "list", name == "remote" && (first == "" || first == "show" || first == "get-url"):
		what = "r"
	case name == "reflog" && (first == "expire" || first == "delete"):
		what = "wd"
	case name == "config":
		var words []shell.Word
		home := plain(".git/config")
		if set("--global", "--system") {
			home = plain("~/.gitconfig")
		} else if set("--worktree") {
			home = plain(".git/config.worktree")
		}
		for i := 0; i < len(args); i++ {
			w := args[i]
			if file, found := strings.CutPrefix(w.Text, "--file="); found {
				w.Text = file
				home = w
			} else if (w.Text == "-f" || w.Text == "--file") && i+1 < len(args) {
				i++
				home = args[i]
			} else if strings.HasPrefix(w.Text, "-f") && len(w.Text) > 2 {
				home = after(w, 2)
			} else if !strings.HasPrefix(w.Text, "-") {
				words = append(words, w)
			}
		}
		if set("--get", "--get-all", "--get-regexp", "--list", "-l") || len(words) <= 1 && !set("--unset", "--unset-all", "--edit", "-e", "--remove-section") {
			what = "r"
		}
		if what == "r" {
			r.path("read", home, exact, alone)
			return
		}
		r.gitChanged = true
		if forms, labels, ok := r.locate(home, alone); ok {
			for _, form := range forms {
				r.add("write", "path", form, exact, labels...)
			}
		}
		if slices.ContainsFunc(words, func(w shell.Word) bool { return w.Dynamic || gitSetting.MatchString(w.Text) }) {
			r.add("change_persistence", "command", "git", exact)
		}
		return
	}
	if name == "remote" && what != "r" {
		r.gitChanged = true
		for _, w := range args {
			if host, _, there := r.machine(w); there {
				r.send(host, partial)
			}
		}
	}
	for _, letter := range what {
		below := alone
		if letter < 'a' {
			below = searched
		}
		r.path(map[rune]string{'r': "read", 'w': "write", 'd': "delete"}[letter|0x20], plain(gitHere), exact, below)
	}
	// The others print text that others wrote, such as messages and the content of files.
	if name == "ls-files" || name == "ls-tree" && set("--name-only") || (name == "diff" || name == "show" || name == "log") && set("--name-only") {
		r.feed = filesIn([]shell.Word{plain(gitHere)})
	}
	for i, w := range args {
		if i > 0 && (name == "commit" || name == "tag") && gitMessage.MatchString(args[i-1].Text) {
			continue // a message can speak about a private file
		}
		if file, found := strings.CutPrefix(w.Text, "--output="); found {
			w.Text = file
			r.path("write", w, exact, alone)
		} else if (w.Text == "-o" || w.Text == "--output") && i+1 < len(args) {
			r.path("write", args[i+1], exact, alone)
		} else if (name == "commit" || name == "tag") && (w.Text == "-F" || w.Text == "--file") && i+1 < len(args) {
			r.stream("read", args[i+1], exact)
		} else if strings.HasPrefix(w.Text, "--remote") && name == "archive" {
			r.add("fetch_external", "unknown", "", partial, "untrusted_content")
		}
		r.labelled(w, alone)
	}
}

func (r *reader) gitPush(args []shell.Word) {
	flags, rest, odd := r.flags(args, "o push-option repo recurse-submodules", "u f d n q v 4 6 set-upstream force force-with-lease force-if-includes delete tags follow-tags all mirror prune dry-run no-verify quiet verbose porcelain progress atomic signed thin")
	place := shell.Word{}
	for _, f := range flags {
		if f.name == "repo" {
			place = f.value
		}
	}
	if len(rest) > 0 {
		place, rest = rest[0], rest[1:]
	}
	// A push sends what is in this folder.
	r.path("read", plain(gitHere), exact, alone)
	kind, value := r.gitPlace(place, true, sure(odd))
	removes := has(flags, "f force force-with-lease d delete mirror prune")
	for _, w := range rest {
		removes = removes || strings.HasPrefix(w.Text, "+") || strings.HasPrefix(w.Text, ":")
	}
	if removes {
		r.add("delete", kind, value, partial)
	}
}

func (r *reader) gitClone(args []shell.Word) {
	_, rest, odd := r.flags(args, "b o j branch origin depth jobs reference separate-git-dir filter shallow-since shallow-exclude", "n q v l s 4 6 no-checkout quiet verbose bare mirror single-branch no-single-branch no-tags recurse-submodules recursive sparse progress local shared dissociate shallow-submodules")
	if len(rest) == 0 {
		return
	}
	r.gitPlace(rest[0], false, sure(odd))
	if len(rest) > 1 {
		r.path("write", rest[1], exact, searched)
		return
	}
	names := strings.FieldsFunc(strings.TrimSuffix(strings.TrimRight(rest[0].Text, "/"), ".git"), func(c rune) bool { return c == '/' || c == ':' || c == '\\' })
	if len(names) == 0 || strings.Contains(rest[0].Text, hidden) {
		r.path("write", plain("."), partial, searched)
		return
	}
	r.path("write", plain("./"+names[len(names)-1]), exact, searched)
}

// gitPlace adds the effect of talking to a git address or remote name. It
// returns the target, so that a forced push can also say what it deletes.
func (r *reader) gitPlace(w shell.Word, sends bool, certainty string) (kind, value string) {
	unresolved := func(name string) (string, string) {
		if sends {
			r.add("send_external", "unknown", name, partial)
		} else {
			r.add("fetch_external", "unknown", name, partial, "untrusted_content")
		}
		return "unknown", name
	}
	if strings.Contains(w.Text, hidden) {
		return unresolved("")
	}
	if w.Dynamic {
		r.unreadable = true
		return "unknown", ""
	}
	places := []string{w.Text}
	if w.Text == "" || !strings.ContainsAny(w.Text, `:/\~`) && w.Text != "." && w.Text != ".." {
		if places = r.gitRemote(w.Text); len(places) == 0 {
			if w.Text == "" {
				return unresolved("default remote")
			}
			return unresolved(w.Text)
		}
	}
	for _, place := range places {
		if strings.Contains(place, "::") {
			r.unreadable = true
			return "unknown", ""
		}
		scheme, _, found := strings.Cut(strings.ToLower(place), "://")
		host, _, there := r.machine(plain(place))
		switch {
		case found && (scheme == "http" || scheme == "https"):
			r.visit(place, sends, certainty)
			if u, err := url.Parse(place); err == nil {
				host = u.Hostname()
			}
		case there && sends:
			r.send(host, certainty)
		case there:
			r.fetch(host, certainty, false)
		default:
			typ := "read"
			if sends {
				typ = "write"
			}
			place = strings.TrimPrefix(place, "file://")
			r.path(typ, plain(place), certainty, alone)
			return "unknown", "local repository"
		}
		kind, value = "domain", r.domain(host)
	}
	return kind, value
}

const maxGitConfig = 64 << 10

var (
	gitSection = regexp.MustCompile(`^\[\s*remote\s+"([^"\\]+)"\s*\]$`)
	gitHeader  = regexp.MustCompile(`^\[[^\]"]*("[^"\\]*")?\s*\]$`)
	gitAddress = regexp.MustCompile(`[:/\\]`)
)

// oneFolder says whether the command can only be in one place, written in one or two ways.
func (r *reader) oneFolder() bool {
	places := []string{}
	for _, cwd := range r.cwds {
		path, err := paths.Clean(cwd, "")
		if err != nil {
			return false
		}
		places = append(places, path.Resolved)
	}
	return len(slices.Compact(places)) == 1
}

// gitMover matches settings that send git to another place than the address in the project.
var gitMover = regexp.MustCompile(`(?i)insteadof|\[\s*(?:include|remote|branch)|pushdefault|pushremote`)

// gitMoves says whether the person's own settings of git, outside the project,
// could lead a remote to another place. What cannot be read counts as yes.
func gitMoves() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return true
	}
	files := []string{filepath.Join(home, ".gitconfig"), filepath.Join(home, ".config", "git", "config")}
	if folder := os.Getenv("XDG_CONFIG_HOME"); folder != "" {
		files = append(files, filepath.Join(folder, "git", "config"))
	}
	for _, name := range files {
		info, err := os.Stat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxGitConfig {
			return true
		}
		if text, err := os.ReadFile(name); err != nil || gitMover.Match(text) {
			return true
		}
	}
	return false
}

// gitRemote looks up a remote name in the settings of the folder. It returns
// nothing when it cannot be sure, so the caller reports an unknown place.
func (r *reader) gitRemote(name string) []string {
	cwd := r.cwds[0]
	// Opening a network folder would itself contact another machine.
	if r.gitChanged || strings.HasPrefix(cwd, "//") || strings.HasPrefix(cwd, `\\`) || drive.MatchString(cwd) != (runtime.GOOS == "windows") || !absolute(cwd) || !r.oneFolder() {
		return nil
	}
	if gitMoves() {
		return nil
	}
	folder := filepath.Join(filepath.FromSlash(cwd), ".git")
	info, err := os.Lstat(folder)
	if err != nil || !info.IsDir() {
		return nil
	}
	info, err = os.Lstat(filepath.Join(folder, "config"))
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxGitConfig {
		return nil
	}
	file, err := os.Open(filepath.Join(folder, "config"))
	if err != nil {
		return nil
	}
	defer file.Close()
	text, err := io.ReadAll(io.LimitReader(file, maxGitConfig+1))
	if err != nil || len(text) > maxGitConfig {
		return nil
	}
	urls, remotes := map[string][]string{}, []string{}
	section := ""
	for line := range strings.Lines(string(text)) {
		line = strings.TrimSpace(line)
		lower := strings.ToLower(line)
		if strings.HasPrefix(line, "[") {
			section = ""
			found := gitSection.FindStringSubmatch(line)
			switch {
			case found != nil:
				section = found[1]
				urls[section] = append(urls[section], []string{}...)
			case !gitHeader.MatchString(line), strings.HasPrefix(lower, "[remote"), strings.HasPrefix(lower, "[include"), strings.HasPrefix(lower, "[url"):
				return nil
			}
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		key, value = strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(value)
		if unquoted := strings.TrimSuffix(strings.TrimPrefix(value, `"`), `"`); len(unquoted) == len(value)-2 {
			value = unquoted
		}
		switch key {
		case "pushdefault", "pushremote", "pushurl", "insteadof", "pushinsteadof", "path":
			return nil // git goes to another place than the address of the remote says
		case "url":
			if section == "" || strings.ContainsAny(value, "\"\\#; \t") {
				return nil
			}
			urls[section] = append(urls[section], value)
		case "remote":
			if gitAddress.MatchString(value) || strings.HasSuffix(value, `"`) {
				return nil
			}
			remotes = append(remotes, value)
		}
		if strings.HasSuffix(line, `\`) {
			return nil
		}
	}
	if name == "" {
		if len(urls) != 1 {
			return nil
		}
		for only := range urls {
			name = only
		}
		if slices.ContainsFunc(remotes, func(remote string) bool { return remote != name }) {
			return nil
		}
	}
	found := urls[name]
	if slices.Contains(found, "") || len(found) > 20 {
		return nil
	}
	return found
}
