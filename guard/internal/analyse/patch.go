package analyse

import "strings"

// patch reads the files in a patch for apply_patch, the tool of Codex. The
// format is in docs/connectors.md, section 4. It rather finds a file too much:
// Codex refuses a patch with a mistake, and then nothing happens.
func (r *reader) patch(text string) {
	found, updating, old := false, false, ""
	for line := range strings.Lines(text) {
		if updating && strings.HasPrefix(line, " ") {
			continue // a line of the file itself
		}
		line = strings.TrimSpace(line)
		types, place := []string(nil), ""
		for _, marker := range patchMarkers {
			if rest, fits := strings.CutPrefix(line, marker.text); fits {
				types, place, updating = marker.types, rest, marker.updates
			}
		}
		if types == nil {
			continue
		}
		found = true
		if !drive.MatchString(place) && !strings.HasPrefix(place, "/") && !strings.HasPrefix(place, `\\`) {
			// Codex takes ~ and $HOME for the names of folders here.
			place = "./" + place
		}
		if len(types) == 0 {
			if old != "" { // moving takes the old file away as well
				r.path("delete", plain(old), exact, alone)
			}
			types = []string{"write"}
		}
		if strings.Contains(place, "://") || strings.HasPrefix(place, "./file:") || place == "./" {
			r.unreadable = true
			return
		}
		old = place
		for _, typ := range types {
			r.path(typ, plain(place), exact, alone)
		}
	}
	r.unreadable = r.unreadable || !found
}

var patchMarkers = []struct {
	text    string
	types   []string // none for a move
	updates bool
}{
	{"*** Add File: ", []string{"write"}, false},
	{"*** Update File: ", []string{"write"}, true},
	{"*** Delete File: ", []string{"delete"}, false},
	{"*** Move to: ", []string{}, true},
}

// applyPatch is the same tool as a command. Without the patch as an argument it
// reads one that nobody can see here.
func applyPatch(r *reader, c call) {
	text := c.text
	if len(c.args) == 1 {
		text = &c.args[0]
	}
	if len(c.args) > 1 || text == nil || text.Dynamic || strings.Contains(text.Text, hidden) {
		r.closed(c)
		return
	}
	r.patch(text.Text)
}
