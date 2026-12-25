package shell

import (
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Limits for what the readers remember. More than this counts as not known.
const (
	maxAlternatives = 8       // values that one variable can have at the same time
	maxValueText    = 8 << 10 // characters in one value
	maxValues       = 500     // variables, and items in an array
	maxFilled       = 1 << 20 // characters that values put into words, all together
	maxSteps        = 35_000  // words and commands read, counting each time that a loop is read again
	maxRounds       = 32      // values for which a loop is read one by one
	maxPicks        = 16      // ways to read one command when its variables have several values
	maxPasses       = 4       // times a loop is read to find out what its variables can hold
	digits          = "[0-9]" // a value that is only known to be a number, written as a glob
	anyName         = "*"     // a value that is only known to be a name without a slash
	maxChanged      = 1024    // characters in a value that ${x%.txt} and the like still change
)

// value is what a variable can hold: one of several lists of words, or
// nothing that is known. A plain variable is a list of one word.
type value struct {
	alts  [][]Word
	list  bool
	from  *Source   // the output of these commands. Then alts is empty
	table *table    // PowerShell: a hash table
	block *function // PowerShell: a script block
	class string    // PowerShell: a type such as [IO.File] in lower case, or $true, $false and $null
	plain bool      // PowerShell: only data, such as numbers and the rows of a table. Its text is not known
	fresh bool      // plain, and just made, so that no other variable can hold the same thing
}

// table is a hash table of PowerShell at one moment. In PowerShell a table is a
// reference: after $g = $h, a change of $g changes $h too. So a change here
// makes a new table with the same id, which every holder of the old one gets.
type table struct {
	id   *int
	keys []string // in lower case
	vals []value
	open bool // it can have more keys than these
	// Made by [pscustomobject]. It has properties, and no arguments for a command.
	object bool
}

// holds says whether a value is this table or has it inside.
func (v value) holds(id *int) bool {
	return v.table != nil && (v.table.id == id || slices.ContainsFunc(v.table.vals, func(one value) bool { return one.holds(id) }))
}

// copied is a new table with the same content.
func (t *table) copied() *table {
	n := *t
	n.id = new(int)
	return &n
}

// without drops a key.
func (t *table) without(key string) *table {
	n := &table{id: t.id, open: t.open, object: t.object}
	for i, one := range t.keys {
		if one != strings.ToLower(key) {
			n.keys, n.vals = append(n.keys, one), append(n.vals, t.vals[i])
		}
	}
	return n
}

func (t *table) get(key string) (value, bool) {
	at := slices.Index(t.keys, strings.ToLower(key))
	if at < 0 {
		return value{}, false
	}
	return t.vals[at], true
}

func (t *table) with(key string, v value) *table {
	n := &table{id: t.id, keys: slices.Clone(t.keys), vals: slices.Clone(t.vals), open: t.open, object: t.object}
	key = strings.ToLower(key)
	switch at := slices.Index(n.keys, key); {
	case at >= 0:
		n.vals[at] = v
	case len(n.keys) >= maxValues:
		n.open = true
	default:
		n.keys, n.vals = append(n.keys, key), append(n.vals, v)
	}
	return n
}

func text(s string) value   { return one(Word{Text: s}) }
func one(w Word) value      { return value{alts: [][]Word{{w}}} }
func number() value         { return one(Word{Text: digits, Glob: true}) }
func (v value) known() bool { return len(v.alts) > 0 }

func (v value) same(o value) bool {
	return v.list == o.list && v.from == o.from && v.table == o.table && v.block == o.block && v.class == o.class && v.plain == o.plain && v.fresh == o.fresh &&
		slices.EqualFunc(v.alts, o.alts, slices.Equal[[]Word])
}

// data says whether a value of PowerShell is only data. Its properties can be
// set and its methods called without touching a file or a program.
func (v value) data() bool { return v.known() || v.plain || v.table != nil }

// single is the one word that a variable is known to hold.
func (v value) single() (Word, bool) {
	if len(v.alts) == 1 && len(v.alts[0]) == 1 {
		return v.alts[0][0], true
	}
	return Word{}, false
}

var wholeNumber = regexp.MustCompile(`^-?[0-9]{1,18}$`)

func isNumber(w Word) bool {
	return w.Text == digits && w.Glob || !w.Dynamic && wholeNumber.MatchString(w.Text)
}

// numeric says whether every possible value is a number.
func (v value) numeric() bool {
	return v.known() && !slices.ContainsFunc(v.alts, func(list []Word) bool { return len(list) != 1 || !isNumber(list[0]) })
}

// limited drops what is too large to be followed.
func limited(v value) value {
	if len(v.alts) > maxAlternatives {
		if v.numeric() {
			return number()
		}
		return value{}
	}
	for _, list := range v.alts {
		size := 0
		for _, w := range list {
			size += len(w.Text)
		}
		if size > maxValueText || len(list) > maxValues {
			return value{}
		}
	}
	return v
}

// join gives what a variable can hold when it got one value or the other.
func join(a, b value) value {
	if a.same(b) {
		return a
	}
	if !a.known() || !b.known() || a.list != b.list {
		return value{plain: a.data() && b.data()}
	}
	if a.numeric() && b.numeric() && len(a.alts)+len(b.alts) > 2 {
		return number()
	}
	all := slices.Clone(a.alts)
	for _, list := range b.alts {
		if !slices.ContainsFunc(all, func(other []Word) bool { return slices.Equal(list, other) }) {
			all = append(all, list)
		}
	}
	return limited(value{alts: all, list: a.list})
}

// function is a function that the text defines. Its body is read at each call.
type function struct {
	body   string
	called bool
	shared bool // it is given to other shells too
}

// env is what the variables and functions are at one place of the text. It is
// never changed: a change makes a new one. So a branch can keep the old one.
type env struct {
	vars map[string]value
	// Every body that a name can have. perhaps says that the name can also
	// still be a program or another command.
	funcs   map[string][]*function
	perhaps map[string]bool
	args    value // the arguments of the function or script
}

var start = &env{}

func (e *env) set(name string, v value) *env {
	n := *e
	n.vars = maps.Clone(e.vars)
	if n.vars == nil {
		n.vars = map[string]value{}
	}
	if len(n.vars) >= maxValues {
		v = value{}
	}
	n.vars[name] = limited(v)
	return &n
}

func (e *env) define(name string, f *function) *env {
	n := *e
	n.funcs, n.perhaps = maps.Clone(e.funcs), maps.Clone(e.perhaps)
	if n.funcs == nil {
		n.funcs, n.perhaps = map[string][]*function{}, map[string]bool{}
	}
	n.funcs[name] = []*function{f}
	n.perhaps[name] = false
	return &n
}

// forget drops every value, for commands that can set any variable.
func (e *env) unset(name string) *env {
	n := *e
	n.vars = maps.Clone(e.vars)
	delete(n.vars, name)
	return &n
}

func (e *env) forget() *env {
	n := *e
	n.vars, n.args = nil, value{}
	n.perhaps = map[string]bool{}
	for name := range n.funcs {
		n.perhaps[name] = true
	}
	return &n
}

// drop forgets the values that fit.
func (e *env) drop(fits func(value) bool) *env {
	found := e
	for name, v := range e.vars {
		if fits(v) {
			found = found.set(name, value{})
		}
	}
	return found
}

// merge gives what is known when either of two ways led here. Nil is a way that nobody can take.
func merge(a, b *env) *env {
	switch {
	case a == b || b == nil:
		return a
	case a == nil:
		return b
	}
	n := &env{vars: map[string]value{}, funcs: map[string][]*function{}, perhaps: map[string]bool{}, args: join(a.args, b.args)}
	for name, v := range a.vars {
		if other, there := b.vars[name]; there {
			n.vars[name] = join(v, other)
		} // a name that only one side has was never set on the other one, so it is not known
	}
	for _, side := range []*env{a, b} {
		for name, bodies := range side.funcs {
			for _, body := range bodies {
				if !slices.Contains(n.funcs[name], body) {
					n.funcs[name] = append(n.funcs[name], body)
				}
			}
			n.perhaps[name] = n.perhaps[name] || side.perhaps[name] || len(a.funcs[name]) == 0 || len(b.funcs[name]) == 0
		}
	}
	return n
}

func (e *env) same(o *env) bool {
	return e == o || e.args.same(o.args) && maps.EqualFunc(e.vars, o.vars, value.same) && maps.Equal(e.perhaps, o.perhaps) &&
		maps.EqualFunc(e.funcs, o.funcs, func(a, b []*function) bool { return slices.Equal(a, b) })
}

// event is an assignment that was read inside a loop or a function.
type event struct {
	name string
	v    value
}

// after adds everything that was assigned on the way, because break, continue
// and return can leave at any place.
func (e *env) after(events []event) *env {
	for _, one := range events {
		if one.name == "@" && !e.args.same(value{}) { // the arguments of the function
			n := *e
			n.args, e = value{}, &n
		}
		old, there := e.vars[one.name]
		if !there { // it is not known already
			continue
		}
		if joined := join(old, one.v); !joined.same(old) {
			e = e.set(one.name, joined)
		}
	}
	return e
}

func names(events []event) []string {
	var list []string
	for _, one := range events {
		if !slices.Contains(list, one.name) {
			list = append(list, one.name)
		}
	}
	return list
}

// spread gives the redirects of a group to every command in it.
func spread(out []Command, group Command) []Command {
	if len(out) == 0 {
		out = []Command{{Words: []Word{{Text: "true"}}}}
	}
	for i := range out {
		out[i].Redirects = append(slices.Clip(out[i].Redirects), group.Redirects...)
		if out[i].Input == nil {
			out[i].Input = group.Input
		}
	}
	return out
}

// piped marks the commands of one part of a pipe. The flat list cannot say
// which command of a group uses the pipe, so all of them may.
func piped(commands []Command, loose bool) {
	for i := range commands {
		commands[i].Piped = true
		commands[i].Loose = commands[i].Loose || loose
	}
}

// home matches a value that only refers to the home folder or the current one.
var homeValue = regexp.MustCompile(`(?i)^\$(?:HOME|\{HOME\}|PWD|\{PWD\}|env:USERPROFILE|\{env:USERPROFILE\}|env:HOME)(?:[/\\][^$(){}` + "`" + `]*)?$`)

func inFolder(v value) bool {
	return slices.ContainsFunc(v.alts, func(list []Word) bool {
		return slices.ContainsFunc(list, func(w Word) bool { return w.Dynamic && strings.Contains(strings.ToUpper(w.Text), "PWD") })
	})
}
