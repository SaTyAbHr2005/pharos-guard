package analyse

import (
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/shell"
)

// This file follows what goes from one command to the next: file names that a
// command lists, and files that a command writes and a later one runs.

// listed turns a word whose unknown part is the output of other commands, such
// as $f in "for f in $(find .)", into words for the files that they list.
func (r *reader) listed(w shell.Word) ([]shell.Word, bool) {
	if !w.Dynamic || w.From == nil || len(w.From.Commands) == 0 {
		return nil, false
	}
	key := &w.From.Commands[0]
	files, known := r.outputs[key]
	if !known {
		files = r.output(w.From.Commands)
		if r.outputs == nil {
			r.outputs = map[*shell.Command][]shell.Word{}
		}
		r.outputs[key] = files
	}
	before, after, found := strings.Cut(w.Text, w.From.Mark)
	if len(files) == 0 || !found || strings.ContainsAny(before+after, "$`(<") {
		return nil, false
	}
	var list []shell.Word
	for _, one := range files {
		folder, _, marked := strings.Cut(one.Text, inside)
		if strings.Contains(one.Text, hidden) || one.Dynamic && !r.readable(one) || slices.Contains(parts(folder), "..") && before != "" {
			return nil, false
		}
		switch {
		case before != "": // a file somewhere below the folder that the text names
			one = shell.Word{Text: before[:strings.LastIndexAny(before, `/\`)+1] + "." + inside}
		case !marked:
			one.Text += after
		}
		list = append(list, one)
	}
	return list, true
}

// output gives the files that commands list, or nothing when that is not clear.
func (r *reader) output(commands []shell.Command) []shell.Word {
	sub := *r
	sub.effects, sub.seen, sub.unreadable, sub.own, sub.feed = nil, map[string]bool{}, false, nil, nil
	sub.cwds, sub.written = slices.Clone(r.cwds), maps.Clone(r.written)
	for i, one := range commands {
		if one.Loose || one.Piped != (i > 0) {
			return nil // several commands print one after the other
		}
		sub.command(one, maxDepth)
	}
	if r.work, r.ran = sub.work, sub.ran; sub.unreadable {
		return nil
	}
	return sub.feed
}

var (
	// These print some of the lines that they get, or all of them in another order.
	passing    = regexp.MustCompile(`^(?i:head|tail|sort|uniq|tac|shuf|tee|cat|where-object|where|\?|sort-object|select-object|select|get-unique|tee-object)$`)
	searching  = regexp.MustCompile(`^(?:grep|egrep|fgrep|rg)$`)
	otherLines = regexp.MustCompile(`^(?:-[A-Za-z]*[och][A-Za-z]*|--(?:only-matching|count|no-filename|file.*))$`)
)

// passes says whether a command hands on the names that it gets without changing them.
func passes(one shell.Command, powershell bool) bool {
	name := one.Words[0].Text
	others := 0
	for _, w := range one.Words[1:] {
		if !strings.HasPrefix(w.Text, "-") && strings.Trim(w.Text, "0123456789") != "" {
			others++
		}
	}
	switch {
	case searching.MatchString(name):
		return others <= 1 && !slices.ContainsFunc(one.Words, func(w shell.Word) bool { return otherLines.MatchString(w.Text) })
	case name == "tr": // find | tr '\n' '\0'
		return len(one.Words) == 3 && one.Words[1].Text == `\n` && one.Words[2].Text == `\0`
	case !passing.MatchString(name):
		return false
	case strings.EqualFold(name, "tee"), strings.EqualFold(name, "tee-object"), powershell && !strings.HasPrefix(strings.ToLower(name), "select"):
		return true
	}
	return others == 0
}

// script is what a file holds that this command line wrote itself: one of
// several texts, or none when the text is not known.
type script struct{ texts []string }

const maxTexts = 8

// made looks up a file that this command line wrote.
func (r *reader) made(w shell.Word) (script, bool) {
	if len(r.written) == 0 {
		return script{}, false
	}
	forms, _, ok := r.tryLocate(w)
	if !ok {
		return script{}, false
	}
	for _, form := range forms {
		if found, there := r.written[form]; there {
			return found, true
		}
	}
	return script{}, false
}

// wrote remembers the text of a file. Without a text the file is known to be
// new, and what is in it is not.
// earlier holds the files from before the command that writes this one.
func (r *reader) wrote(w shell.Word, text said, adds bool, earlier map[string]script) {
	forms, _, ok := r.tryLocate(w)
	if !ok {
		return
	}
	old, there := earlier[forms[0]]
	next := script{}
	switch {
	case !text.known, there && old.texts == nil, adds && !there: // a file from before can hold anything
	case adds:
		next.texts = slices.Clone(old.texts)
		for _, one := range old.texts {
			next.texts = append(next.texts, one+text.text)
		}
	default: // the command may not run, so the old text stays possible
		next.texts = append(slices.Clone(old.texts), text.text)
	}
	size := 0
	for _, one := range next.texts {
		size += len(one)
	}
	if len(next.texts) > maxTexts || size > maxInput {
		next.texts = nil
	}
	if r.written == nil {
		r.written = map[string]script{}
	}
	for _, form := range forms {
		r.written[form] = next
		r.tiedChanged = r.tiedChanged || r.isTied(form)
	}
}

// tie remembers both ends of a link. A write to one of them changes the other.
func (r *reader) tie(w shell.Word) {
	forms, _, _ := r.tryLocate(w)
	r.tied = append(r.tied, forms...)
}

func (r *reader) isTied(file string) bool {
	return slices.ContainsFunc(r.tied, func(end string) bool { return within(file, end) })
}

// overwritten forgets the texts of the files that a write can reach. Nobody
// knows what the files of an archive or of another folder hold.
func (r *reader) overwritten(forms []string) {
	for file := range r.written {
		if slices.ContainsFunc(forms, func(form string) bool { return within(file, form) }) {
			r.written[file] = script{}
		}
	}
}

func within(file, folder string) bool {
	rest, found := strings.CutPrefix(file, strings.TrimSuffix(folder, "/"))
	return found && (rest == "" || rest[0] == '/')
}

// copied gives a copy the same text as its source, also when a whole folder is
// copied. single says that only the files with these names change.
func (r *reader) copied(sources []shell.Word, target shell.Word, single bool) {
	if len(r.written) == 0 {
		return
	}
	into, _, ok := r.tryLocate(target)
	if !ok {
		return
	}
	var reached []string
	next := map[string]script{}
	for _, source := range sources {
		single = single && !source.Glob && source.From == nil && !strings.Contains(source.Text, inside)
		places := slices.Clone(into)
		inFolder := target
		inFolder.Text += "/" + path.Base(strings.ReplaceAll(source.Text, `\`, "/"))
		if forms, _, ok := r.tryLocate(inFolder); ok {
			places = append(places, forms...)
		}
		reached = append(reached, places...)
		r.tiedChanged = r.tiedChanged || slices.ContainsFunc(places, r.isTied)
		from, _, _ := r.tryLocate(source)
		for file, text := range r.earlier {
			at := slices.IndexFunc(from, func(form string) bool { return within(file, form) })
			if at < 0 {
				continue
			}
			for _, place := range places {
				place = strings.TrimSuffix(place, "/") + file[len(strings.TrimSuffix(from[at], "/")):]
				// The copy may not happen, so an old text stays possible.
				old, there := r.earlier[place]
				if other, twice := next[place]; twice {
					old, there = other, true
				}
				if texts := slices.Concat(old.texts, text.texts); text.texts != nil && (!there || old.texts != nil) && len(texts) <= maxTexts {
					next[place] = script{texts}
				} else {
					next[place] = script{}
				}
			}
		}
	}
	if single {
		for file, text := range r.earlier {
			if !slices.Contains(reached, file) {
				r.written[file] = text
			}
		}
	}
	maps.Copy(r.written, next)
}

var otherProgram = regexp.MustCompile(`(?i)\.(?:py|pyw|js|mjs|cjs|ts|rb|pl|php|lua|bat|cmd|vbs|exe|com|jar)$`)

// runMade reads the script that this command line wrote and now runs. It
// returns false when the file was there before, so that nobody knows its text.
func (r *reader) runMade(c call, file shell.Word, powershell bool) bool {
	found, there := r.made(file)
	if r.tiedChanged {
		if forms, _, ok := r.tryLocate(file); ok && slices.ContainsFunc(forms, r.isTied) {
			r.closed(c)
			return true
		}
	}
	if !there {
		return false
	}
	if found.texts == nil || otherProgram.MatchString(file.Text) {
		r.closed(c)
		return true
	}
	for _, text := range found.texts {
		if first, _, _ := strings.Cut(text, "\n"); strings.HasPrefix(first, "#!") && !strings.HasSuffix(strings.TrimSpace(first), "sh") {
			r.closed(c)
			return true
		}
		if c.name == "source" || c.name == "." {
			r.script(text, powershell, c.depth+1) // it can change the folder
		} else {
			r.inside(c, text, powershell)
		}
	}
	return true
}

var writesText = regexp.MustCompile(`^(?i:tee|tee-object|set-content|sc|add-content|ac|out-file)$`)

// remember keeps the text that a command prints, and the files that got a text.
func (r *reader) remember(one shell.Command, before said, earlier map[string]script) {
	now := said{}
	now.text, now.known = shell.Prints(one, r.powershell)
	name := one.Words[0].Text
	if one.Piped && !one.Loose && (name == "tee" || name == "cat" && len(one.Words) == 1) {
		now = before
	}
	for _, redirect := range one.Redirects {
		if redirect.Write {
			r.wrote(redirect.Target, now, redirect.Append, earlier)
		}
	}
	if !writesText.MatchString(name) {
		r.said = now
		return
	}
	adds := strings.EqualFold(name, "add-content") || strings.EqualFold(name, "ac")
	text, files := before, []shell.Word{}
	if one.Loose || !one.Piped {
		text = said{}
	}
	for i := 1; i < len(one.Words); i++ {
		w := one.Words[i]
		option := strings.ToLower(w.Text)
		switch {
		case w.Quoted || !strings.HasPrefix(option, "-"):
			if len(files) == 1 && !one.Piped && !strings.HasPrefix(strings.ToLower(name), "tee") { // Set-Content file text
				text = said{w.Text + "\n", !w.Dynamic}
				continue
			}
			files = append(files, w)
		case option == "-a" || option == "-append":
			adds = true
		case option == "-value" && i+1 < len(one.Words):
			i++
			text = said{one.Words[i].Text + "\n", !one.Words[i].Dynamic && i+1 == len(one.Words)}
		case option == "-encoding" || option == "-width" || option == "-stream":
			i++
		}
	}
	for _, file := range files {
		r.wrote(file, text, adds, earlier)
	}
	r.said = now
}

// said is the text that a command printed.
type said struct {
	text  string
	known bool
}
