package claudeenterprise

import (
	"cmp"
	"encoding/json/jsontext"
	"net"
	"net/url"
	"strings"
	"unicode"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/claudecode"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/paths"
)

const (
	maxName  = 256
	maxInput = 1 << 20 // the analyser and an action hold no more

	nameless   = "unknown"
	unverified = "unverified:"
	ofClaude   = "claude:"
)

// types are the versioned tools of the vendor whose effect Pharos can work out.
// The analyser reads their input strictly, so a field with another name makes the
// call unreadable. All other types run code, change files or use a screen in a way
// that Pharos cannot tell apart, so their effect stays unknown.
var types = map[string]string{
	"web_search_20260318": "web_search", "web_search_20260209": "web_search", "web_search_20250305": "web_search",
	"web_fetch_20260318": "web_fetch", "web_fetch_20260309": "web_fetch", "web_fetch_20260209": "web_fetch", "web_fetch_20250910": "web_fetch",
	"bash_20250124": "shell",
}

var infoFields = []string{"type", "tool_type", "toolset_name", "origin", "verified_origin"}

// toolOf names a call like docs/contracts.md, section 14. A name never makes a call
// harmless: the tools that Claude Code uses for itself, such as TodoWrite, are here
// tools with an unknown effect, because anybody can use their names (D-079). The
// company can describe them in mcp_tools like every other one.
func toolOf(name, id string, input, info jsontext.Value) *contracts.Tool {
	name = cmp.Or(clean(name), nameless)
	tool := &contracts.Tool{Name: name, VendorCallID: hooks.Optional(clean(id))}
	var ok bool
	if tool.Input, ok = readable(input); !ok {
		// Without its input, no description of the tool may count.
		tool.Kind, tool.Name, tool.Input = "other", "unreadable:"+name[:min(len(name), 200)], jsontext.Value(`{}`)
		tool.Name = strings.ToValidUTF8(tool.Name, "")
		return tool
	}
	var f [5]jsontext.Value
	if fields(info, infoFields, f[:]) != nil {
		clear(f[:])
	}
	who, versioned := text(f[0]), text(f[1])
	server := ofClaude + "unknown"
	switch {
	case who == "third_party":
		server = serverOf(text(f[2]), text(f[3]), f[4].Kind() == 't')
	case types[versioned] != "":
		tool.Kind = types[versioned]
		if tool.Kind == "shell" {
			tool.Name = "bash" // the analyser reads other languages by the name
		}
		return tool
	case who == "client" && (len(f[1]) == 0 || f[1].Kind() == 'n'):
		if rest, isMCP := strings.CutPrefix(name, "mcp__"); isMCP {
			first, last, found := strings.Cut(rest, "__")
			if !found {
				first, last = "", rest
			}
			server, tool.Name = serverOf(first, "", false), cmp.Or(last, nameless)
		} else if tool.Kind = claudecode.Kind(name, tool.Input); tool.Kind != "" {
			return tool
		}
	case who == "application", who == "platform":
		server = ofClaude + who
	}
	tool.Kind, tool.MCPServer = "mcp_tool", &server
	return tool
}

// serverOf returns the host when the vendor itself has connected to it. Anybody
// can choose the other name.
func serverOf(name, origin string, verified bool) string {
	if verified {
		if host := hostOf(origin); host != "" {
			return host
		}
	}
	if name = clean(name); len(name) > maxName-len(unverified) {
		name = ""
	}
	return unverified + name
}

// hostOf reads https://host:port. Another port can be another server.
func hostOf(origin string) string {
	address, err := url.Parse(origin)
	if err != nil || address.Scheme != "https" || address.User != nil || strings.Trim(address.Path, "/") != "" ||
		address.RawQuery != "" || address.Fragment != "" {
		return ""
	}
	host, err := paths.Domain(address.Hostname())
	if err != nil {
		return ""
	}
	if port := address.Port(); port != "" && port != "443" {
		host = net.JoinHostPort(host, port)
	}
	return host
}

// readable returns the input when an action can hold it. Only broken letters are
// repaired.
func readable(input jsontext.Value) (jsontext.Value, bool) {
	if len(input) > maxInput {
		return nil, false
	}
	if contracts.CheckInput(input) == nil {
		return input, true
	}
	input = hooks.Repair(input)
	return input, contracts.CheckInput(input) == nil
}

// clean returns a name, or "" when no message can hold it.
func clean(name string) string {
	if len(name) > maxName || strings.ContainsFunc(name, unicode.IsControl) {
		return ""
	}
	return name
}
