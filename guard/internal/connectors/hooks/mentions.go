package hooks

import (
	"regexp"
	"slices"
	"strings"
)

// MaxMentions is the most that Mentions returns.
const MaxMentions = 1000

var (
	mention  = regexp.MustCompile(`(?:^|[^A-Za-z0-9._%+-])@(?:"([^"\n]+)"|([^\s\p{Z}"]+))`)
	lines    = regexp.MustCompile(`#L?[0-9]+(?:-L?[0-9]+)?$`)
	resource = regexp.MustCompile(`^[^/\\:]{2,}:`) // server:address, a resource of an MCP server
	absolute = regexp.MustCompile(`^(?:[A-Za-z]:|[/\\~])`)
)

// Mentions returns the files that a message names with @. Some agents add their
// content without a tool call. A name that is no file does no harm.
func Mentions(prompt, cwd string) []string {
	found := []string{}
	add := func(path string) {
		if path == "" || len(found) == MaxMentions {
			return
		}
		if !resource.MatchString(path) && !absolute.MatchString(path) && cwd != "" {
			path = cwd + "/" + path
		}
		if len(path) <= 8192 && !slices.Contains(found, path) {
			found = append(found, path)
		}
	}
	for _, match := range mention.FindAllStringSubmatch(prompt, -1) {
		if match[1] != "" {
			add(match[1])
			continue
		}
		path := lines.ReplaceAllString(match[2], "")
		add(path)
		add(lines.ReplaceAllString(strings.TrimRight(path, ".,;:!?)]}>'`"), "")) // the end of a sentence
	}
	return found
}
