package mcpgateway

import (
	"context"
	"io"
	"slices"
	"strings"
)

// Look is what a person sees of one server.
type Look struct {
	Shown  []string // the names of the tools that the agent gets
	Hidden []Found
}

// Found is a hidden tool with everything that an agent would see of it.
type Found struct {
	Hidden
	Description string
	Text        string // all of it, as JSON
	what        definition
}

// LookAt starts a server and says what an agent would get. It accepts nothing.
// What a local server writes for people is dropped: it could paint over the
// screen on which the person decides.
func LookAt(ctx context.Context, folder, name string, server Server) (Look, error) {
	ctx, cancel := context.WithCancel(ctx)
	connection := &upstream{ctx: ctx, name: name, config: server, folder: folder, errors: io.Discard, changed: func() {}}
	defer connection.close()
	defer cancel()
	_, tools, err := connection.tools(ctx)
	if err != nil {
		return Look{}, err
	}
	shown, hidden, err := sorted(folder, name, tools, false)
	if err != nil {
		return Look{}, err
	}
	var look Look
	for _, d := range shown {
		look.Shown = append(look.Shown, d.Name)
	}
	for _, one := range hidden {
		found := Found{Hidden: one}
		for _, tool := range tools {
			if tool.Name == one.Name {
				found.what, _ = define(name, tool)
				found.Description = tool.Description
			}
		}
		if data, err := write(found.what); err == nil {
			found.Text = string(data)
		}
		look.Hidden = append(look.Hidden, found)
	}
	return look, nil
}

// Accept accepts exactly the tools that the person has just seen.
func Accept(folder, server string, tools []Found) error {
	var list []definition
	var names []string
	for _, one := range tools {
		if one.Why != Unusable {
			list, names = append(list, one.what), append(names, one.Name)
		}
	}
	if err := accept(folder, server, list); err != nil {
		return err
	}
	left := slices.DeleteFunc(ReadHidden(folder, server), func(one Hidden) bool { return slices.Contains(names, one.Name) })
	return noteHidden(folder, server, left)
}

// NeedsTyping says whether a login of this server is typed in, and refuses a
// variable that the server does not have.
func (s Server) NeedsTyping(variable string) bool {
	if s.URL != "" {
		return s.Login == "pharos" && variable == ""
	}
	return s.Logins[variable] == "pharos"
}

// Typed returns the variables whose login is typed in.
func (s Server) Typed() string {
	var names []string
	for name, source := range s.Logins {
		if source == "pharos" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}
