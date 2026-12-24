package hooks

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

var (
	wildcards = regexp.MustCompile(`[^\s"'/\\;|&<>()=,]*[*?\[][^\s"'/\\;|&<>()=,]*`)
	signs     = regexp.MustCompile(`\[[^\]]*\]|[*?\[]+`)
)

// HidesName says whether a shell command names this folder with a pattern such
// as .cl*, so that only the shell knows what it means. others are files that
// matter as well. In other tools a pattern is only text.
func HidesName(command, folder string, others ...string) bool {
	for _, word := range wildcards.FindAllString(strings.ToLower(command), -1) {
		// "*.json" and ".*" could fit as well, but they are common and mean others.
		meant := slices.ContainsFunc(signs.Split(word, -1), func(part string) bool {
			return len(part) > 1 && strings.Contains(folder, part)
		})
		for _, name := range append([]string{folder}, others...) {
			if fits, err := path.Match(word, name); meant && fits && err == nil {
				return true
			}
		}
	}
	return false
}

// WithoutQuotes joins what a shell would join, such as --ba""re.
func WithoutQuotes(command string) string { return quotes.Replace(command) }

var quotes = strings.NewReplacer(`\`, "", `"`, "", "'", "", "`", "", "^", "")
