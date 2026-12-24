package mcpgateway

import (
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const (
	maxTools      = 1000
	maxDefinition = 64 << 10
	maxFullName   = 128
	between       = "__"
)

// Why a tool is hidden.
const (
	Changed  = "changed"
	New      = "new"
	Unusable = "unusable"
)

// definition is everything about a tool that an agent gets to see. The names
// are those of the protocol. The hash is made of this and not of the SDK's own
// type, so that a new version of the SDK does not hide every tool.
type definition struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitzero"`
	Description string `json:"description,omitzero"`
	Input       any    `json:"inputSchema"`
	Output      any    `json:"outputSchema,omitzero"`
	Hints       *hints `json:"annotations,omitzero"`
	hash        string // of all fields above
}

type hints struct {
	Title       string `json:"title,omitzero"`
	ReadOnly    bool   `json:"readOnlyHint"`
	Destructive *bool  `json:"destructiveHint,omitzero"`
	Idempotent  bool   `json:"idempotentHint"`
	OpenWorld   *bool  `json:"openWorldHint,omitzero"`
}

var toolName = regexp.MustCompile(`\A[A-Za-z0-9_.-]{1,128}\z`)

// define returns what an agent would see of a tool, and false when the gateway
// cannot show it.
func define(server string, tool *mcp.Tool) (definition, bool) {
	d := definition{Name: tool.Name, Title: tool.Title, Description: tool.Description, Input: tool.InputSchema, Output: tool.OutputSchema}
	if a := tool.Annotations; a != nil {
		d.Hints = &hints{a.Title, a.ReadOnlyHint, a.DestructiveHint, a.IdempotentHint, a.OpenWorldHint}
	}
	data, err := json.Marshal(d, json.Deterministic(true))
	canonical := jsontext.Value(data)
	if err != nil || len(data) > maxDefinition || canonical.Canonicalize() != nil {
		return d, false
	}
	d.hash = fmt.Sprintf("sha256:%x", sha256.Sum256(canonical))
	return d, toolName.MatchString(d.Name) && len(server+between+d.Name) <= maxFullName && registers(mcp.NewServer(&mcp.Implementation{Name: "check"}, nil), d.tool(server), nil)
}

// tool returns the tool as the gateway shows it.
func (d definition) tool(server string) *mcp.Tool {
	tool := &mcp.Tool{Name: server + between + d.Name, Title: d.Title, Description: d.Description, InputSchema: d.Input, OutputSchema: d.Output}
	if h := d.Hints; h != nil {
		tool.Annotations = &mcp.ToolAnnotations{Title: h.Title, ReadOnlyHint: h.ReadOnly, DestructiveHint: h.Destructive, IdempotentHint: h.Idempotent, OpenWorldHint: h.OpenWorld}
	}
	return tool
}

// registers adds a tool. The SDK stops the program when it does not like the
// format of a tool, and a server must not be able to do that.
func registers(server *mcp.Server, tool *mcp.Tool, handler mcp.ToolHandler) (ok bool) {
	defer func() { ok = recover() == nil }()
	server.AddTool(tool, handler)
	return true
}

// Hidden is a tool that the agent does not get to see.
type Hidden struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

// accepted is mcp-tools-<server>.json.
type accepted struct {
	Tools map[string]string `json:"tools"` // the hash of each accepted tool
}

func pinsNote(server string) string   { return "mcp-tools-" + server }
func hiddenNote(server string) string { return "mcp-hidden-" + server }

func readPins(folder, server string) (*accepted, error) {
	data, err := local.ReadNote(folder, pinsNote(server))
	if err != nil || data == nil {
		return nil, err
	}
	var pins accepted
	if json.Unmarshal(data, &pins) != nil || pins.Tools == nil {
		return nil, errors.New(pinsNote(server) + ".json: damaged")
	}
	return &pins, nil
}

// sorted splits the tools of a server into those that an agent may see and
// those that stay hidden. keep stores the first list of a new server.
func sorted(folder, server string, tools []*mcp.Tool, keep bool) (shown []definition, hidden []Hidden, err error) {
	usable, twice, seen := map[string]definition{}, map[string]bool{}, map[string]bool{}
	for _, tool := range tools {
		d, ok := define(server, tool)
		twice[d.Name], seen[d.Name] = seen[d.Name], true
		if ok {
			usable[d.Name] = d
		}
	}
	for name := range seen {
		if _, ok := usable[name]; !ok || twice[name] {
			delete(usable, name)
			hidden = append(hidden, Hidden{name, Unusable})
		}
	}
	pins, err := readPins(folder, server)
	if err != nil {
		return nil, nil, err
	}
	if pins == nil {
		pins = &accepted{Tools: map[string]string{}}
		for name, d := range usable {
			pins.Tools[name] = d.hash
		}
		// A server that lists nothing may only be slow, or wait for a login.
		if keep && len(usable) > 0 {
			data, err := json.Marshal(pins, json.Deterministic(true))
			if err == nil {
				err = local.KeepNote(folder, pinsNote(server), data)
			}
			if err != nil {
				return nil, nil, err
			}
			// Another gateway may have been faster. Its list counts.
			if pins, err = readPins(folder, server); err != nil || pins == nil {
				return nil, nil, errors.Join(err, errors.New("the tools of a new server could not be kept"))
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(usable)) {
		switch hash, known := pins.Tools[name]; {
		case !known:
			hidden = append(hidden, Hidden{name, New})
		case hash != usable[name].hash:
			hidden = append(hidden, Hidden{name, Changed})
		default:
			shown = append(shown, usable[name])
		}
	}
	slices.SortFunc(hidden, func(a, b Hidden) int { return strings.Compare(a.Name, b.Name) })
	return shown, hidden, nil
}

// noteHidden tells "pharos-edge status" what is hidden.
func noteHidden(folder, server string, hidden []Hidden) error {
	if len(hidden) == 0 {
		return local.RemoveNote(folder, hiddenNote(server))
	}
	data, err := json.Marshal(hidden)
	if err != nil {
		return err
	}
	return local.SaveNote(folder, hiddenNote(server), data)
}

// ReadHidden returns the tools of a server that were hidden last.
func ReadHidden(folder, server string) []Hidden {
	var hidden []Hidden
	if data, err := local.ReadNote(folder, hiddenNote(server)); err != nil || data == nil || json.Unmarshal(data, &hidden) != nil {
		return nil
	}
	return hidden
}

// accept adds exactly these definitions to what the person accepted.
func accept(folder, server string, tools []definition) error {
	pins, err := readPins(folder, server)
	if err != nil {
		return err
	}
	if pins == nil {
		pins = &accepted{Tools: map[string]string{}}
	}
	for _, d := range tools {
		pins.Tools[d.Name] = d.hash
	}
	data, err := json.Marshal(pins, json.Deterministic(true))
	if err != nil {
		return err
	}
	return local.SaveNote(folder, pinsNote(server), data)
}
