package shell

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	// dateLetter matches one letter of a date format. The letters that can print
	// a slash or a space are left out.
	dateLetter = regexp.MustCompile(`%[-_0^#]?[aAbBCdeFgGhHIjklmMNpPqRsSTuUVwWXyYzZ]`)
	countFlag  = regexp.MustCompile(`^-[A-Za-z]*c[A-Za-z]*$`)
	hashFlag   = regexp.MustCompile(`^--short(=[0-9]+)?$`)
)

const maxSequence = 100

// printed says what a command substitution of Bash gives. Only a few commands
// have an output that follows from their text. For all others the caller gets
// the commands themselves, because they can still say which files they list.
func printed(commands []Command) value {
	unknown := value{from: &Source{Commands: slices.Clip(commands)}}
	if len(commands) == 0 {
		return text("")
	}
	last := commands[len(commands)-1]
	reads := last.Piped || last.Input != nil
	for _, r := range last.Redirects {
		if r.Write { // it may be the output itself that goes away
			return unknown
		}
		reads = true
	}
	name, args := last.Words[0], last.Words[1:]
	if name.Dynamic || name.Glob {
		return unknown
	}
	flags, rest := []string{}, []Word{}
	for _, w := range args {
		if strings.HasPrefix(w.Text, "-") && len(w.Text) > 1 && !w.Dynamic {
			flags = append(flags, w.Text)
		} else {
			rest = append(rest, w)
		}
	}
	if len(commands) > 1 && !last.Piped {
		return unknown
	}
	switch name.Text {
	case "wc":
		if reads && len(rest) == 0 && len(flags) == 1 && len(flags[0]) == 2 {
			return number()
		}
	case "grep", "egrep", "fgrep":
		if slices.ContainsFunc(flags, countFlag.MatchString) && len(rest) <= 2 && !slices.ContainsFunc(rest, func(w Word) bool { return w.Glob || w.Dynamic }) {
			return number()
		}
	}
	if len(commands) != 1 {
		return unknown
	}
	switch name.Text {
	case "echo":
		if len(args) > 0 && args[0].Text == "-n" {
			args = args[1:]
		}
		if len(args) > 0 && strings.HasPrefix(args[0].Text, "-") {
			return unknown
		}
		return known(args, unknown)
	case "printf":
		if len(args) > 0 {
			if text, ok := formatted(args[0], args[1:]); ok {
				return trimmed(text)
			}
		}
	case "cat":
		if len(args) == 0 && last.Input != nil && !last.Input.Dynamic {
			return trimmed(*last.Input)
		}
	case "pwd":
		if len(args) == 0 {
			return one(Word{Text: "$PWD", Dynamic: true})
		}
	case "basename":
		if len(flags) == 0 && (len(rest) == 1 || len(rest) == 2 && !rest[1].Dynamic && !rest[1].Glob) {
			w, ok := lastPart(rest[0])
			if ok && len(rest) == 2 {
				w, ok = withoutEnd(w, rest[1].Text)
			}
			if ok {
				return one(w)
			}
		} else if len(flags) == 0 && len(rest) == 0 {
			return value{}
		}
		if len(rest) > 0 && rest[0].From != nil && rest[0].Text == rest[0].From.Mark {
			return one(Word{Text: anyName, Glob: true})
		}
	case "dirname":
		if len(flags) == 0 && len(rest) == 1 {
			if w, ok := folderPart(rest[0]); ok {
				return one(w)
			}
			if rest[0].From != nil && rest[0].Text == rest[0].From.Mark {
				return value{from: rest[0].From}
			}
		}
	case "date":
		return dated(args, unknown)
	case "seq":
		return sequence(args, unknown)
	case "mktemp":
		if len(rest) == 0 && !slices.ContainsFunc(flags, func(f string) bool { return f != "-d" && f != "-q" }) {
			return one(Word{Text: "/tmp/tmp.*", Glob: true})
		}
	case "nproc":
		return number()
	case "id":
		if len(args) == 1 && (args[0].Text == "-u" || args[0].Text == "-g") {
			return number()
		}
	case "hostname", "uname":
		if len(rest) == 0 {
			return one(Word{Text: anyName, Glob: true})
		}
	case "git":
		if len(args) > 1 && args[0].Text == "rev-parse" && args[len(args)-1].Text == "HEAD" && (len(args) == 2 || len(args) == 3 && hashFlag.MatchString(args[1].Text)) {
			return one(Word{Text: anyName, Glob: true})
		}
	}
	return unknown
}

// Prints returns the text that a command prints, when it follows from the command alone.
func Prints(c Command, powershell bool) (string, bool) {
	name := c.Words[0].Text
	if powershell {
		if !slices.Contains([]string{"write-output", "echo", "write"}, strings.ToLower(name)) || slices.ContainsFunc(c.Words, func(w Word) bool { return w.Dynamic }) {
			return "", false
		}
		var lines []string
		for _, w := range c.Words[1:] {
			lines = append(lines, w.Text)
		}
		return strings.Join(lines, "\n") + "\n", true
	}
	if name != "echo" && name != "printf" && name != "cat" {
		return "", false
	}
	c.Redirects, c.Piped = nil, false
	w, there := printed([]Command{c}).single()
	return w.Text + "\n", there && !w.Dynamic && !w.Glob
}

// known joins the words that echo prints.
func known(args []Word, unknown value) value {
	if len(args) == 1 && args[0].From != nil && args[0].Text == args[0].From.Mark {
		return value{from: args[0].From}
	}
	var out Word
	for i, w := range args {
		if w.Dynamic && (len(args) > 1 || !homeValue.MatchString(w.Text)) || strings.Contains(w.Text, `\`) {
			return unknown
		}
		if i > 0 {
			out.Text += " "
		}
		out.Text += w.Text
		out.Glob, out.Dynamic = out.Glob || w.Glob, out.Dynamic || w.Dynamic
	}
	return trimmed(out)
}

// trimmed drops the new lines at the end, as Bash does.
func trimmed(w Word) value {
	w.Text, w.Quoted = strings.TrimRight(w.Text, "\n"), false
	return one(w)
}

// sameNumber is a number that %d prints as it is.
var sameNumber = regexp.MustCompile(`^(?:0|-?[1-9][0-9]*)$`)

// formatted fills in a format of printf. Only %s, %d and plain escapes are read.
func formatted(format Word, args []Word) (Word, bool) {
	if format.Dynamic || format.Glob || strings.HasPrefix(format.Text, "-") || slices.ContainsFunc(args, func(w Word) bool { return w.Dynamic }) {
		return Word{}, false
	}
	var out Word
	for first := true; first || len(args) > 0; first = false {
		used := false
		for i := 0; i < len(format.Text); i++ {
			c := format.Text[i]
			if c != '%' && c != '\\' {
				out.Text += string([]byte{c})
				continue
			}
			i++
			if i >= len(format.Text) {
				return Word{}, false
			}
			switch pair := string([]byte{c, format.Text[i]}); pair {
			case "%s", "%d":
				used = true
				if pair == "%d" {
					if len(args) == 0 {
						out.Text += "0"
					} else if !isNumber(args[0]) || !args[0].Glob && !sameNumber.MatchString(args[0].Text) {
						return Word{}, false // 010 is 8
					}
				}
				if len(args) > 0 {
					out.Text += args[0].Text
					out.Glob = out.Glob || args[0].Glob
					args = args[1:]
				}
			case "%%":
				out.Text += "%"
			case `\n`:
				out.Text += "\n"
			case `\t`:
				out.Text += "\t"
			case `\\`:
				out.Text += `\`
			default:
				return Word{}, false
			}
		}
		if !used {
			break
		}
		if len(out.Text) > maxValueText {
			return Word{}, false
		}
	}
	return out, true
}

func dated(args []Word, unknown value) value {
	format := ""
	for i := 0; i < len(args); i++ {
		w := args[i]
		switch {
		case w.Dynamic || w.Glob:
			return unknown
		case strings.HasPrefix(w.Text, "+"):
			format = w.Text[1:]
		case w.Text == "-u", strings.HasPrefix(w.Text, "--date="):
		case w.Text == "-d":
			i++
		default:
			return unknown
		}
	}
	if format == "%s" {
		return number()
	}
	text := dateLetter.ReplaceAllString(format, anyName)
	if format == "" || strings.Contains(text, "%") {
		return unknown
	}
	return one(Word{Text: text, Glob: true})
}

func sequence(args []Word, unknown value) value {
	var list []int
	for _, w := range args {
		n, err := strconv.Atoi(w.Text)
		if err != nil {
			if isNumber(w) {
				return number()
			}
			return unknown
		}
		list = append(list, n)
	}
	from, step, to := 1, 1, 0
	switch len(list) {
	case 1:
		to = list[0]
	case 2:
		from, to = list[0], list[1]
	case 3:
		from, step, to = list[0], list[1], list[2]
	default:
		return unknown
	}
	if items := counted(from, to, step); items != nil {
		return text(strings.Join(items, "\n"))
	}
	return number()
}

// counted lists the numbers from one to another. It returns nothing when there are none or too many.
func counted(from, to, step int) []string {
	const far = 1 << 40
	if step == 0 || from > far || from < -far || to > far || to < -far || step > far || step < -far || (to-from)/step >= maxSequence {
		return nil
	}
	var list []string
	for n := from; step > 0 && n <= to || step < 0 && n >= to; n += step {
		list = append(list, strconv.Itoa(n))
	}
	return list
}

// lastPart is the name at the end of a path. A * never stands for a slash, so
// this works for globs too.
func lastPart(w Word) (Word, bool) {
	if w.Dynamic && !homeValue.MatchString(w.Text) {
		return Word{}, false
	}
	text := strings.TrimRight(w.Text, "/")
	at := strings.LastIndexByte(text, '/')
	if at < 0 && w.Dynamic || text == "" {
		return Word{}, false
	}
	text = text[at+1:]
	return Word{Text: text, Glob: w.Glob && strings.ContainsAny(text, "*?[")}, true
}

func folderPart(w Word) (Word, bool) {
	if w.Dynamic && !homeValue.MatchString(w.Text) {
		return Word{}, false
	}
	text := strings.TrimRight(w.Text, "/")
	at := strings.LastIndexByte(text, '/')
	switch {
	case w.Dynamic && at < 0, text == "":
		return Word{}, false
	case at < 0:
		return Word{Text: "."}, true
	case at == 0:
		return Word{Text: "/"}, true
	}
	text = strings.TrimRight(text[:at], "/")
	return Word{Text: text, Dynamic: w.Dynamic, Glob: w.Glob && strings.ContainsAny(text, "*?[")}, true
}

// withoutEnd takes a fixed ending away.
func withoutEnd(w Word, end string) (Word, bool) {
	text, found := strings.CutSuffix(w.Text, end)
	if !found || text == "" || end == "" {
		// The part that a * stands for may have the ending.
		return w, !w.Glob || end == "" || !strings.HasSuffix(w.Text, "*") && !strings.HasSuffix(w.Text, "?") && !strings.HasSuffix(w.Text, "]")
	}
	w.Text = text
	return w, true
}
