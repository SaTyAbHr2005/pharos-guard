package analyse

import (
	"regexp"
	"slices"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/shell"
)

// cmdlet describes one PowerShell command. The parameters are name=role:
// r reads a path, w writes it, d deletes it, m moves it away, p changes its
// access, v is another value and s is a switch without a value.
type cmdlet struct {
	params string
	slots  string // parameters that are filled by position, in order
	folder bool   // without a path it uses the current folder
	prints bool   // it prints the content of what it reads
	do     func(r *reader, c call, g given)
}

const (
	commonParams = " verbose=s debug=s erroraction=v ea=v warningaction=v wa=v informationaction=v infa=v progressaction=v errorvariable=v ev=v warningvariable=v wv=v " +
		"informationvariable=v iv=v outvariable=v ov=v outbuffer=v ob=v pipelinevariable=v pv=v whatif=s confirm=s"
	filterParams = " filter=v include=v exclude=v force=s credential=v "
	webParams    = "uri=v method=v custommethod=v body=v form=v infile=r outfile=w headers=v contenttype=v useragent=v credential=v token=v authentication=v websession=v sessionvariable=v proxy=v proxycredential=v " +
		"certificate=v certificatethumbprint=v usedefaultcredentials=s proxyusedefaultcredentials=s usebasicparsing=s disablekeepalive=s maximumredirection=v timeoutsec=v transferencoding=v skipcertificatecheck=s " +
		"skiphttperrorcheck=s skipheadervalidation=s passthru=s resume=s sslprotocol=v httpversion=v maximumretrycount=v retryintervalsec=v noproxy=s allowunencryptedauthentication=s preserveauthorizationonredirect=s " +
		"followrellink=s maximumfollowrellink=v responseheadersvariable=v statuscodevariable=v unixsocket=v"
	readParams = "path=r literalpath=r pspath=r" + filterParams
)

// cmdlets is filled in init, because the functions in it look up other commands.
var cmdlets = map[string]cmdlet{}

func init() {
	for names, kind := range map[string]cmdlet{
		"get-content gc cat type":              {params: readParams + "totalcount=v head=v first=v tail=v last=v readcount=v encoding=v delimiter=v stream=v raw=s wait=s asbytestream=s", slots: "path"},
		"select-string sls":                    {params: "pattern=v path=r literalpath=r include=v exclude=v encoding=v context=v culture=v simplematch=s casesensitive=s quiet=s list=s notmatch=s allmatches=s raw=s noemphasis=s recurse=s", slots: "pattern path", prints: true},
		"get-childitem gci ls dir":             {params: readParams + "recurse=s depth=v name=s file=s directory=s hidden=s readonly=s system=s attributes=v followsymlink=s ad=s af=s", slots: "path filter", folder: true},
		"get-item gi":                          {params: readParams + "stream=v", slots: "path"},
		"get-itemproperty gp":                  {params: readParams + "name=v", slots: "path name"},
		"get-itempropertyvalue gpv":            {params: readParams + "name=v", slots: "path name"},
		"get-acl":                              {params: readParams + "audit=s", slots: "path"},
		"get-filehash":                         {params: "path=r literalpath=r algorithm=v", slots: "path algorithm"},
		"import-csv ipcsv":                     {params: "path=r literalpath=r delimiter=v header=v encoding=v useculture=s", slots: "path delimiter"},
		"import-clixml":                        {params: "path=r literalpath=r", slots: "path"},
		"set-content sc":                       {params: "path=w literalpath=w value=v encoding=v nonewline=s stream=v asbytestream=s passthru=s" + filterParams, slots: "path value"},
		"add-content ac":                       {params: "path=w literalpath=w value=v encoding=v nonewline=s stream=v asbytestream=s passthru=s" + filterParams, slots: "path value"},
		"clear-content clc":                    {params: "path=w literalpath=w stream=v" + filterParams, slots: "path"},
		"set-item si":                          {params: "path=w literalpath=w value=v passthru=s" + filterParams, slots: "path value"},
		"set-itemproperty sp":                  {params: "path=w literalpath=w name=v value=v type=v passthru=s" + filterParams, slots: "path name value"},
		"new-itemproperty":                     {params: "path=w literalpath=w name=v value=v propertytype=v type=v" + filterParams, slots: "path name"},
		"remove-itemproperty rp":               {params: "path=w literalpath=w name=v" + filterParams, slots: "path name"},
		"out-file":                             {params: "filepath=w literalpath=w path=w encoding=v append=s force=s noclobber=s nonewline=s width=v inputobject=v", slots: "filepath encoding"},
		"tee-object tee":                       {params: "filepath=w literalpath=w path=w variable=v append=s encoding=v inputobject=v", slots: "filepath"},
		"export-csv epcsv":                     {params: "path=w literalpath=w delimiter=v encoding=v append=s force=s noclobber=s notypeinformation=s nti=s includetypeinformation=s useculture=s inputobject=v usequotes=v", slots: "path delimiter"},
		"export-clixml":                        {params: "path=w literalpath=w depth=v encoding=v force=s noclobber=s inputobject=v", slots: "path"},
		"new-item ni md mkdir":                 {params: "path=w name=v itemtype=v type=v value=v target=v force=s credential=v", slots: "path", do: newItem},
		"copy-item cp copy cpi":                {params: "path=r literalpath=r destination=w recurse=s container=s passthru=s fromsession=v tosession=v" + filterParams, slots: "path destination", do: copyItem},
		"move-item mv move mi":                 {params: "path=m literalpath=m destination=w passthru=s" + filterParams, slots: "path destination", do: copyItem},
		"rename-item ren rni":                  {params: "path=m literalpath=m newname=v passthru=s force=s credential=v", slots: "path newname", do: renameItem},
		"remove-item rm del erase rd ri rmdir": {params: "path=d literalpath=d recurse=s stream=v" + filterParams, slots: "path"},
		"compress-archive":                     {params: "path=r literalpath=r destinationpath=w compressionlevel=v update=s force=s passthru=s", slots: "path destinationpath", do: copyItem},
		"expand-archive":                       {params: "path=r literalpath=r destinationpath=w force=s passthru=s", slots: "path destinationpath", do: copyItem},
		"set-acl":                              {params: "path=p literalpath=p aclobject=v passthru=s clearcentralaccesspolicy=s centralaccesspolicy=v inputobject=v" + filterParams, slots: "path aclobject"},
		"unblock-file":                         {params: "path=p literalpath=p", slots: "path"},
		"set-executionpolicy":                  {params: "executionpolicy=v scope=v force=s", slots: "executionpolicy scope", do: func(r *reader, c call, _ given) { r.add("change_permissions", "command", c.name, exact) }},
		"invoke-webrequest iwr curl wget":      {params: webParams, slots: "uri", do: webRequest},
		"invoke-restmethod irm":                {params: webParams, slots: "uri", do: webRequest},
		"start-bitstransfer":                   {params: "source=v destination=v transfertype=v credential=v proxylist=v proxyusage=v asynchronous=s priority=v description=v displayname=v", slots: "source destination", do: bitsTransfer},
		"start-process saps start":             {params: "filepath=v argumentlist=v args=v workingdirectory=v verb=v windowstyle=v wait=s passthru=s nonewwindow=s redirectstandardoutput=w redirectstandarderror=w redirectstandardinput=r credential=v", slots: "filepath argumentlist", do: startProcess},
		"send-mailmessage":                     {params: "to=l subject=v body=v smtpserver=v from=v cc=l bcc=l attachments=r credential=v port=v priority=v encoding=v usessl=s bodyashtml=s replyto=v deliverynotificationoption=v", slots: "to subject body smtpserver", do: sendMail},
		"set-location cd sl chdir":             {params: "path=v literalpath=v passthru=s stackname=v", slots: "path", do: setLocation},
		"push-location pushd":                  {params: "path=v literalpath=v passthru=s stackname=v", slots: "path", do: setLocation},
		"install-module inmo":                  {params: installParams, slots: "name", do: installModule},
		"install-package":                      {params: installParams, slots: "name", do: installModule},
		"install-script":                       {params: installParams, slots: "name", do: installModule},
		"install-psresource isres":             {params: installParams, slots: "name", do: installModule},
	} {
		for name := range strings.FieldsSeq(names) {
			cmdlets[name] = kind
		}
	}
	simple := func(names string, do func(r *reader, c call)) {
		for name := range strings.FieldsSeq(names) {
			cmdlets[name] = cmdlet{do: func(r *reader, c call, _ given) { do(r, c) }}
		}
	}
	simple("write-output echo write write-host write-error write-warning write-verbose write-information get-location pwd gl get-process ps gps get-date test-path get-command gcm get-help help man get-member gm "+
		"get-service gsv get-host get-history get-variable gv get-alias gal get-module gmo get-executionpolicy get-psdrive get-computerinfo get-random get-unique start-sleep sleep clear-host cls clear "+
		"measure-object measure sort-object select-object select group-object group compare-object compare where-object where ? foreach-object foreach % format-table ft format-list fl format-wide fw "+
		"out-string out-null out-host oh convertto-json convertfrom-json convertto-csv convertfrom-csv convertto-html convertto-xml join-path split-path resolve-path rvpa set-strictmode exit", func(*reader, call) {})
	simple("set-variable sv set new-variable nv", func(r *reader, c call) {
		if slices.ContainsFunc(c.args, func(w shell.Word) bool { return w.Dynamic || shell.ChangesRun(w.Text) }) {
			r.closed(c) // it can change $HOME
		}
	})
	// Outside Windows these names are the programs. In a pipe they sort objects.
	simple("sort diff", func(r *reader, c call) {
		if !c.input {
			commands[c.name](r, c)
		}
	})
	simple("register-scheduledtask set-scheduledtask enable-scheduledtask disable-scheduledtask unregister-scheduledtask register-scheduledjob enable-scheduledjob disable-scheduledjob unregister-scheduledjob new-service set-service remove-service register-wmievent register-cimindicationevent register-objectevent",
		func(r *reader, c call) { r.add("change_persistence", "command", c.name, exact) })
	simple("iex invoke-expression invoke-command icm invoke-history ihy r set-alias sal new-alias nal import-alias ipal add-type start-job sajb invoke-wmimethod invoke-cimmethod", (*reader).closed)
	simple("new-object", func(r *reader, c call) {
		for i, w := range c.args {
			if strings.HasPrefix(strings.ToLower(w.Text), "-t") {
				continue
			}
			if i > 1 || w.Dynamic || !shell.OnlyData(w.Text) { // also -ComObject, which can start any program
				break
			}
			return
		}
		r.closed(c)
	})
	simple("pop-location popd", func(r *reader, c call) { loseFolder(r, c) })
}

const installParams = "name=v repository=v requiredversion=v version=v minimumversion=v maximumversion=v scope=v force=s allowclobber=s skippublishercheck=s allowprerelease=s acceptlicense=s credential=v proxy=v proxycredential=v source=v providername=v trustrepository=s"

// given holds the arguments of a cmdlet by parameter name.
type given struct {
	named map[string][]shell.Word
	odd   bool
}

func (g given) first(names string) (shell.Word, bool) {
	for name := range strings.FieldsSeq(names) {
		if len(g.named[name]) > 0 {
			return g.named[name][0], true
		}
	}
	return shell.Word{}, false
}

func (g given) has(names string) bool {
	for name := range strings.FieldsSeq(names) {
		if _, there := g.named[name]; there {
			return true
		}
	}
	return false
}

// cmdlet returns false when the name is not a PowerShell command.
func (r *reader) cmdlet(c call) bool {
	kind, known := cmdlets[c.name]
	if !known {
		return false
	}
	if kind.params == "" {
		kind.do(r, c, given{})
		return true
	}
	web := c.name == "curl" || c.name == "wget"
	// Only Windows PowerShell takes curl for its own command. These flags belong to the real one.
	if web && slices.ContainsFunc(c.args, func(w shell.Word) bool {
		return !w.Quoted && (strings.HasPrefix(w.Text, "--") || len(w.Text) == 2 && w.Text[0] == '-')
	}) {
		return false
	}
	g, clear := r.parameters(kind, c.args)
	if web && (!clear || g.odd) {
		return false
	}
	if web && slices.ContainsFunc(c.args, func(w shell.Word) bool { return shortOption.MatchString(w.Text) }) {
		commands[c.name](r, c) // -sT fits both, so both are read
	}
	if !clear {
		r.unreadable = true
		return true
	}
	if kind.do != nil {
		kind.do(r, c, g)
		return true
	}
	r.byRole(c, kind, g)
	// Newer PowerShell has no sc of its own, so there it is the service program.
	if c.name == "sc" && slices.Contains([]string{"create", "config", "failure"}, verb(c.args)) {
		serviceControl(r, c)
	}
	return true
}

// shortOption matches a group of letters of the real curl, but no full name such as -Uri.
var shortOption = regexp.MustCompile(`^-[A-Za-z]{2,3}$`)

// roles reads the parameter list of a cmdlet.
func roles(list string) map[string]string {
	found := map[string]string{}
	for one := range strings.FieldsSeq(list) {
		name, role, _ := strings.Cut(one, "=")
		found[name] = role
	}
	return found
}

// parameters sorts arguments by parameter. It is not clear when a short form fits several.
func (r *reader) parameters(kind cmdlet, args []shell.Word) (given, bool) {
	own, common := roles(kind.params), roles(commonParams)
	g := given{named: map[string][]shell.Word{}}
	slots := strings.Fields(kind.slots)
	var loose []shell.Word
	last := ""
	for i := 0; i < len(args); i++ {
		w := args[i]
		if w.Quoted || len(w.Text) < 2 || w.Text[0] != '-' || strings.Trim(w.Text, "-0123456789.") == "" {
			open := slices.ContainsFunc(slots, func(slot string) bool { return !g.has(slot) && !(slot == "path" && g.has("literalpath pspath")) })
			// a,b after a parameter arrives here as two words, just like a and
			// then a value for the next open place. A path counts as both.
			switch {
			case last != "" && !open:
				g.named[last] = append(g.named[last], w)
				continue
			case last != "" && own[last] == "l":
				g.named[last] = append(g.named[last], w)
			case last != "" && own[last] != "v":
				if !r.readable(w) {
					g.odd = true
				} else if _, _, ok := r.tryLocate(w); ok {
					g.named[last] = append(g.named[last], w)
				}
			}
			loose = append(loose, w)
			continue
		}
		name, role := find1(own, strings.ToLower(w.Text[1:]))
		if name == "" {
			name, role = find1(common, strings.ToLower(w.Text[1:]))
		}
		if role == "?" {
			return g, false
		}
		last = ""
		if name == "" {
			g.odd = true
			continue
		}
		if role == "s" {
			g.named[name] = nil
			continue
		}
		if i+1 >= len(args) {
			return g, false
		}
		i++
		g.named[name] = append(g.named[name], args[i])
		last = name
	}
	slots = slices.DeleteFunc(slots, func(slot string) bool {
		return g.has(slot) || (slot == "path" || slot == "filepath") && g.has("literalpath pspath path")
	})
	if len(slots) == 0 && len(loose) > 0 {
		first := strings.Fields(kind.slots)
		if len(first) == 0 {
			return g, false
		}
		slots = first[:1]
	}
	middle := 0
	if len(slots) > 1 && own[slots[0]] == "v" {
		middle = 1
	}
	for i, w := range loose {
		slot := middle
		switch {
		case i == 0:
			slot = 0
		case i < len(slots) && len(loose) <= len(slots):
			slot = i
		case i == len(loose)-1:
			slot = len(slots) - 1
		}
		g.named[slots[slot]] = append(g.named[slots[slot]], w)
	}
	return g, true
}

// find1 finds a parameter by its name or by the start of it. The role "?" means that several fit.
func find1(list map[string]string, short string) (name, role string) {
	if role, there := list[short]; there {
		return short, role
	}
	for full, one := range list {
		if strings.HasPrefix(full, short) {
			if name != "" {
				return "", "?"
			}
			name, role = full, one
		}
	}
	return name, role
}

func (r *reader) byRole(c call, kind cmdlet, g given) {
	own := roles(kind.params)
	used := false
	typ := ""
	// Reading comes first, so that the order of the effects is always the same.
	for _, role := range []string{"r", "d", "p", "w"} {
		below := alone
		if role == "d" || role == "r" && kind.prints && g.has("recurse") {
			below = searched
		}
		names := []string{}
		for name, one := range own {
			if one == role {
				names = append(names, name)
				typ = map[string]string{"r": "read", "d": "delete", "p": "change_permissions", "w": "write"}[role]
			}
		}
		slices.Sort(names)
		for _, name := range names {
			for _, w := range g.named[name] {
				used = true
				if name == "literalpath" {
					w.Glob = false
				} else if w.Quoted && !w.Dynamic { // quotes do not matter for a pattern here
					w.Glob = w.Glob || strings.ContainsAny(w.Text, "*?[")
				}
				r.item(typ, w, sure(g.odd), below)
			}
		}
	}
	if kind.folder {
		r.feed = filesIn(slices.Concat(g.named["path"], g.named["literalpath"]))
		if !used {
			r.feed = filesIn([]shell.Word{plain(".")})
		}
	}
	if c.name == "get-item" || c.name == "gi" {
		r.feed = slices.Concat(g.named["path"], g.named["literalpath"])
	}
	switch {
	case used || typ == "":
	case kind.folder:
		r.path("read", plain("."), sure(g.odd), alone)
	case len(c.given) > 0:
		for _, w := range c.given {
			r.item(typ, w, partial, alone)
		}
	case c.input:
		r.add(typ, "unknown", "", partial)
	default:
		r.add("execute", "command", c.name, partial)
	}
}

var (
	provider    = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]+):`)
	registryKey = regexp.MustCompile(`(?i)^(hklm|hkcu|hkcr|hku|hkcc|registry):`)
)

// item is a PowerShell path, which can also lead to the registry or to the environment.
func (r *reader) item(typ string, w shell.Word, certainty string, below depth) {
	place := provider.FindStringSubmatch(w.Text)
	switch {
	case w.From != nil:
		r.path(typ, w, certainty, below)
	case place == nil && !strings.Contains(w.Text, "::"):
		r.path(typ, w, certainty, below)
	case registryKey.MatchString(w.Text) && !w.Dynamic:
		r.add(typ, "record", "registry", certainty)
		if typ == "write" && startKey.MatchString(strings.ReplaceAll(w.Text, "/", `\`)) {
			r.add("change_persistence", "record", "registry", certainty)
		}
	case typ == "read" && place != nil && !strings.Contains(w.Text, "::"):
		r.add("read", "record", strings.ToLower(place[1]), partial)
	default: // Env:PATH, Function: and Alias: change what later commands mean
		r.unreadable = true
	}
}

func newItem(r *reader, c call, g given) {
	var links []shell.Word
	kind, _ := g.first("itemtype type")
	if text := strings.ToLower(kind.Text); kind.Dynamic || strings.HasPrefix(text, "s") || strings.HasPrefix(text, "h") || strings.HasPrefix(text, "j") {
		for _, w := range slices.Concat(g.named["value"], g.named["target"]) {
			r.item("read", w, exact, searched)
			r.linked(w)
			links = append(links, w)
		}
	}
	places := g.named["path"]
	name, named := g.first("name")
	if named {
		if len(places) == 0 {
			places = []shell.Word{plain(".")}
		}
		for i, place := range places {
			places[i] = shell.Word{Text: place.Text + "/" + name.Text, Dynamic: place.Dynamic || name.Dynamic}
		}
	}
	for _, place := range places {
		r.item("write", place, sure(g.odd), alone)
		for _, w := range links {
			r.tie(w)
			r.tie(place)
			if strings.HasPrefix(strings.ToLower(kind.Text), "s") {
				r.fromLink(w, place)
			}
		}
	}
	if len(places) == 0 {
		r.add("write", "unknown", "", partial)
	}
}

// copyItem also reads moves and archives, which have a source and a target.
func copyItem(r *reader, c call, g given) {
	moves := roles(cmdlets[c.name].params)["path"] == "m"
	if g.has("fromsession tosession") {
		r.add("send_external", "unknown", "", partial)
	}
	sources := slices.Concat(g.named["path"], g.named["literalpath"])
	if len(sources) == 0 {
		sources = c.given
	}
	if len(sources) == 0 {
		sources = []shell.Word{plain(hidden)}
	}
	from, to := alone, alone
	switch {
	case c.name == "compress-archive":
		from = whole
	case g.has("recurse"):
		from, to = whole, searched
	case moves:
		from, to = searched, searched
		for _, target := range g.named["destination"] {
			from = max(from, r.moved(sources, target))
		}
	case c.name == "expand-archive":
		to = searched
	}
	for _, w := range sources {
		r.item("read", w, sure(g.odd), from)
		if moves {
			r.item("delete", w, sure(g.odd), from)
		}
	}
	targets := slices.Concat(g.named["destination"], g.named["destinationpath"])
	if len(targets) == 0 {
		targets = []shell.Word{plain(".")}
	}
	for _, target := range targets {
		r.item("write", target, sure(g.odd), to)
		if c.name != "expand-archive" {
			r.placed(target, sources)
			r.copied(sources, target, to == alone)
		}
	}
}

func renameItem(r *reader, c call, g given) {
	name, there := g.first("newname")
	places := slices.Concat(g.named["path"], g.named["literalpath"])
	if !there || len(places) == 0 {
		r.add("write", "unknown", "", partial)
		return
	}
	for _, place := range places {
		r.item("read", place, sure(g.odd), searched)
		r.item("delete", place, sure(g.odd), searched)
		folder := place.Text[:strings.LastIndexAny(place.Text, `/\`)+1]
		if place.From != nil || strings.Contains(place.Text, inside) { // the new name lands next to a listed file
			r.item("write", place, sure(g.odd), alone)
			continue
		}
		one := shell.Word{Text: folder + name.Text, Dynamic: place.Dynamic || name.Dynamic, Glob: place.Glob || name.Glob}
		r.item("write", one, sure(g.odd), alone)
		r.copied([]shell.Word{place}, one, true)
	}
}

func webRequest(r *reader, c call, g given) {
	sends := c.input || g.has("custommethod body form infile headers useragent credential token websession certificate certificatethumbprint usedefaultcredentials proxycredential proxyusedefaultcredentials")
	if method, there := g.first("method"); there {
		sends = sends || r.changesThings(method)
	}
	if g.has("unixsocket") {
		r.closed(c)
		return
	}
	for _, w := range g.named["infile"] {
		r.item("read", w, exact, alone)
	}
	for _, w := range g.named["proxy"] {
		r.proxies([]flag{{name: "proxy", value: w}}, "proxy", sends)
	}
	for _, w := range g.named["uri"] {
		r.webPlace(w, sends, sure(g.odd))
	}
	if len(g.named["uri"]) == 0 {
		r.add("send_external", "unknown", "", partial)
	}
	for _, w := range g.named["outfile"] {
		r.item("write", w, exact, alone)
	}
}

func bitsTransfer(r *reader, c call, g given) {
	source, there := g.first("source")
	target, _ := g.first("destination")
	switch {
	case !there:
		r.add("send_external", "unknown", "", partial)
	case strings.Contains(target.Text, "://"):
		r.item("read", source, exact, alone)
		r.webPlace(target, true, exact)
	default:
		if strings.Contains(source.Text, "://") {
			r.webPlace(source, g.has("credential"), exact)
		} else {
			r.item("read", source, exact, alone)
		}
		if target.Text == "" {
			target = plain(".")
		}
		r.item("write", target, exact, alone)
	}
}

// startProcess reads the program and its arguments like any other command.
func startProcess(r *reader, c call, g given) {
	program, there := g.first("filepath")
	args := []shell.Word{program}
	for _, w := range slices.Concat(g.named["argumentlist"], g.named["args"]) {
		if w.Dynamic || strings.Count(w.Text, `"`)%2 != 0 || strings.Contains(w.Text, `\"`) {
			r.unreadable = true
			return
		}
		args = append(args, split(w.Text)...)
	}
	if !there || program.Dynamic || g.has("workingdirectory") || c.depth >= maxDepth {
		r.unreadable = true
		return
	}
	for _, w := range g.named["redirectstandardinput"] {
		r.item("read", w, exact, alone)
	}
	if strings.Contains(program.Text, "://") {
		r.add("execute", "command", c.name, partial)
		r.arguments(args, alone)
	} else {
		r.powershell = false // the names are real programs here
		r.run(call{args: args, input: g.has("redirectstandardinput"), depth: c.depth + 1})
		r.powershell = true
	}
	for _, w := range slices.Concat(g.named["redirectstandardoutput"], g.named["redirectstandarderror"]) {
		r.item("write", w, exact, alone)
	}
}

// split cuts a line of arguments at spaces that are not between double quotes.
func split(text string) []shell.Word {
	var list []shell.Word
	quoted := false
	for piece := range strings.FieldsFuncSeq(text, func(r rune) bool {
		if r == '"' {
			quoted = !quoted
		}
		return !quoted && (r == ' ' || r == '\t')
	}) {
		list = append(list, plain(strings.ReplaceAll(piece, `"`, "")))
	}
	return list
}

func sendMail(r *reader, c call, g given) {
	files := g.named["attachments"]
	if len(files) == 0 && c.input {
		if files = c.given; len(files) == 0 {
			r.add("read", "unknown", "", partial)
		}
	}
	for _, w := range files {
		r.item("read", w, exact, alone)
	}
	for _, name := range []string{"to", "cc", "bcc"} {
		for _, w := range g.named[name] {
			r.recipients(w)
		}
	}
	if server, there := g.first("smtpserver"); there {
		r.host(server, exact)
		return
	}
	r.add("send_external", "unknown", "", partial)
}

func setLocation(r *reader, c call, g given) {
	place, there := g.first("path literalpath")
	if !there {
		return
	}
	if provider.MatchString(place.Text) || place.Text == "+" {
		loseFolder(r, c)
		return
	}
	c.args = []shell.Word{place}
	changeFolder(r, c)
}

func installModule(r *reader, c call, g given) {
	for _, w := range g.named["name"] {
		r.packageName(c, w)
	}
	if len(g.named["name"]) == 0 {
		r.add("install_package", "unknown", "", partial)
	}
	for _, name := range []string{"source", "repository", "proxy"} {
		if place, there := g.first(name); there && strings.Contains(place.Text, "://") {
			r.webPlace(place, false, exact)
		}
	}
}
