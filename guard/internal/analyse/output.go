package analyse

import (
	"regexp"
	"slices"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/paths"
)

const (
	maxLine     = 1024
	maxContexts = 8
)

var (
	// context matches the mark of a line next to a match, as in hr/pay.csv-3-text.
	context = regexp.MustCompile(`-[0-9]+-`)
	colour  = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	mounted = regexp.MustCompile(`^/([a-z])(/|$)`)
)

// LabelsIn finds labelled places in the output of a tool, such as the file
// names that a search prints. It compares text only and never uses the disk.
// When the output is too much to check, it returns every label of the settings.
func (a *Analyser) LabelsIn(result, cwd string) []string {
	if strings.Contains(result, "\x1b") {
		result = colour.ReplaceAllString(result, "")
	}
	text, folder := fold(result), fold(cwd)
	labels, work := []string{}, 0
	for _, rule := range a.settings.PathLabels {
		if slices.Contains(labels, rule.Label) {
			continue
		}
		pattern := fold(rule.Pattern)
		sign := needle(pattern, folder)
		// Only lines that hold a fixed part of the pattern can name its place.
		for from := 0; from < len(text); {
			at := strings.Index(text[from:], sign)
			if at < 0 {
				break
			}
			at += from
			start := strings.LastIndexAny(text[from:at], lineEnds) + 1 + from
			end := len(text)
			if next := strings.IndexAny(text[at:], lineEnds); next >= 0 {
				end = at + next
			}
			from = end + 1
			for _, place := range candidates(text[start:end]) {
				if work += (len(folder) + len(place)) * len(pattern); work > maxWork {
					return a.allLabels()
				}
				if paths.Match(pattern, absolutePath(place, folder)) {
					labels = append(labels, rule.Label)
					from = len(text)
					break
				}
			}
		}
	}
	slices.Sort(labels)
	return labels
}

// lineEnds also has the zero character, which find -print0 and grep -Z write after a name.
const lineEnds = "\n\r\x00"

func (a *Analyser) allLabels() []string {
	labels := []string{}
	for _, rule := range a.settings.PathLabels {
		labels = append(labels, rule.Label)
	}
	slices.Sort(labels)
	return slices.Compact(labels)
}

// needle returns the longest fixed text that a line must hold to fit the
// pattern, or nothing when the folder can bring all of it.
func needle(pattern, folder string) string {
	best := ""
	for _, part := range parts(pattern) {
		for _, piece := range strings.FieldsFunc(part, func(r rune) bool { return r == '*' || r == '?' }) {
			// The drive can be written as /c/ and a dot at the end of a name can be missing.
			if len(piece) > len(best) && !drive.MatchString(piece) && strings.Trim(piece, ". ") == piece && !strings.Contains(folder, piece) {
				best = piece
			}
		}
	}
	return best
}

// candidates returns the texts in a line that can be a path.
func candidates(line string) []string {
	var list []string
	if whole := strings.TrimSpace(line); whole != "" && len(whole) <= maxLine {
		list = append(list, whole)
	}
	line = strings.TrimSpace(line[:min(len(line), maxValue)])
	from := 0
	if drive.MatchString(line) {
		from = 2
	}
	if at := strings.IndexByte(line[from:], ':'); at > 0 {
		list = append(list, line[:from+at])
	}
	for _, at := range context.FindAllStringIndex(line, maxContexts) {
		if at[0] > 0 {
			list = append(list, line[:at[0]])
		}
	}
	return list
}

// absolutePath joins and cleans by text only. Both texts are folded.
func absolutePath(place, folder string) string {
	root := ""
	if drive.MatchString(folder) {
		root = folder[:2]
	}
	switch {
	case drive.MatchString(place):
		root, place = place[:2], place[2:]
	case strings.HasPrefix(place, "//"):
		root, place = "/", place[1:]
	case root != "" && mounted.MatchString(place):
		root, place = place[1:2]+":", place[2:]
	case strings.HasPrefix(place, "/"):
	case strings.HasPrefix(folder, "//"):
		root, place = "/", folder[1:]+"/"+place
	default:
		place = folder[len(root):] + "/" + place
	}
	var kept []string
	for part := range strings.SplitSeq(place, "/") {
		switch part {
		case "", ".":
		case "..":
			kept = kept[:max(len(kept)-1, 0)]
		default:
			// Windows ignores dots and spaces at the end of a name.
			if part = strings.TrimRight(part, ". "); part != "" {
				kept = append(kept, part)
			}
		}
	}
	return strings.ToUpper(root) + "/" + strings.Join(kept, "/")
}
