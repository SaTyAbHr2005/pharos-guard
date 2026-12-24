package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/term"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/mcpgateway"
)

// onlyPeople is false in tests, which have no terminal.
var onlyPeople = true

// manageGateway runs the gateway or one of the commands around it.
func manageGateway(ctx context.Context, args []string, in io.Reader, out, problems io.Writer) error {
	folder, err := local.Folder()
	if err != nil {
		return err
	}
	files, err := local.Open(folder)
	if err != nil {
		return err
	}
	if err := mcpgateway.MakeConfig(folder); err != nil {
		return err
	}
	config, err := mcpgateway.ReadConfig(folder)
	if err != nil {
		return err
	}
	person := &keyboard{in: bufio.NewReader(in), out: out}
	switch {
	case len(args) == 0:
		return runGateway(ctx, files, config, in, out, problems)
	case len(args) == 1 && args[0] == "--http":
		return runGatewayHTTP(ctx, files, config, out, problems)
	case len(args) == 1 && args[0] == "list":
		return listTools(ctx, files, config, out)
	case (len(args) == 2 || len(args) == 3) && args[0] == "accept":
		return acceptTools(ctx, folder, config, args[1], strings.Join(args[2:], ""), person)
	case (len(args) == 2 || len(args) == 3) && args[0] == "login":
		return login(ctx, folder, config, args[1], strings.Join(args[2:], ""), person)
	case (len(args) == 2 || len(args) == 3 && args[2] == "--remove") && args[0] == "token":
		return agentToken(folder, config, args[1], len(args) == 3, person)
	}
	return errUsage
}

func gatewayOptions(files *local.Files, config mcpgateway.Config, problems io.Writer) mcpgateway.Options {
	return mcpgateway.Options{
		Folder: files.Folder, DeviceID: files.DeviceID, Config: config,
		Decide: func(ctx context.Context, action contracts.Action) (contracts.Verdict, error) {
			return decide(ctx, files, true, action)
		},
		Log: slog.New(slog.NewTextHandler(problems, nil)), Errors: io.Discard, // it could hold private data
	}
}

// runGateway serves the agent that started this program.
func runGateway(ctx context.Context, files *local.Files, config mcpgateway.Config, in io.Reader, out, problems io.Writer) error {
	session := mcpgateway.NewSession(gatewayOptions(files, config, problems))
	defer session.Close()
	if err := session.Run(ctx, &mcp.IOTransport{Reader: untilEnd{in, session.HungUp}, Writer: stays{out}}); err != nil && ctx.Err() == nil && !errors.Is(err, io.EOF) {
		return errors.New("the agent sent something that is not MCP")
	}
	return nil
}

// untilEnd says when the agent hung up. Without that, a slow tool would keep the
// gateway running.
type untilEnd struct {
	io.Reader
	ended func()
}

func (u untilEnd) Read(into []byte) (int, error) {
	n, err := u.Reader.Read(into)
	if err != nil {
		u.ended()
	}
	return n, err
}

func (untilEnd) Close() error { return nil }

type stays struct{ io.Writer }

func (stays) Close() error { return nil }

func runGatewayHTTP(ctx context.Context, files *local.Files, config mcpgateway.Config, out, problems io.Writer) error {
	listener, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(config.HTTPPort))
	if err != nil {
		return fmt.Errorf("port %d is not free. Choose another http_port in gateway.json", config.HTTPPort)
	}
	fmt.Fprintf(out, "The MCP gateway is running at http://%s/mcp. Press Ctrl+C to stop it.\n", listener.Addr())
	fmt.Fprintln(out, "Each agent needs its own token. Make one with: pharos-edge mcp token <agent>")
	return mcpgateway.NewHTTP(gatewayOptions(files, config, problems), listener.Addr().String()).Serve(ctx, listener)
}

func listTools(ctx context.Context, files *local.Files, config mcpgateway.Config, out io.Writer) error {
	if len(config.Servers) == 0 {
		fmt.Fprintln(out, "There is no server yet. Add one to gateway.json in the folder .pharos.")
		return nil
	}
	known := map[string]string{}
	for _, tool := range files.Settings.MCPTools {
		known[tool.Server+"/"+tool.Tool] = strings.Join(tool.Effects, ", ")
	}
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "SERVER\tTOOL\tSTATE\tWHAT IT DOES")
	missing := false
	for _, name := range slices.Sorted(maps.Keys(config.Servers)) {
		look, err := mcpgateway.LookAt(ctx, files.Folder, name, config.Servers[name])
		if err != nil {
			fmt.Fprintf(table, "%s\t\tnot working\t%s\n", name, oneLine(leaks.Redact(err.Error())))
			continue
		}
		for _, tool := range look.Shown {
			does := known[name+"/"+tool]
			missing = missing || does == ""
			fmt.Fprintf(table, "%s\t%s\tshown\t%s\n", name, oneLine(tool), cmp.Or(does, "not in settings.json, so it is stopped"))
		}
		for _, tool := range look.Hidden {
			why := map[string]string{
				mcpgateway.New: "it is new", mcpgateway.Changed: "its server changed it", mcpgateway.Unusable: "its name or format is not usable",
			}[tool.Why]
			fmt.Fprintf(table, "%s\t%s\thidden\t%s\n", name, oneLine(tool.Name), why)
		}
	}
	if err := table.Flush(); err != nil {
		return err
	}
	if missing {
		fmt.Fprintln(out, "\nSay in settings.json, under mcp_tools, what a tool does. Then start Pharos again.")
	}
	return nil
}

func acceptTools(ctx context.Context, folder string, config mcpgateway.Config, server, tool string, person *keyboard) error {
	settings, found := config.Servers[server]
	if !found {
		return errServer
	}
	if err := person.isThere(); err != nil {
		return err
	}
	look, err := mcpgateway.LookAt(ctx, folder, server, settings)
	if err != nil {
		return fmt.Errorf("%s: %w", server, err)
	}
	var wanted []mcpgateway.Found
	for _, one := range look.Hidden {
		if one.Why != mcpgateway.Unusable && (tool == "" || one.Name == tool) {
			wanted = append(wanted, one)
		}
	}
	if len(wanted) == 0 {
		fmt.Fprintln(person.out, "There is nothing to accept.")
		return nil
	}
	fmt.Fprintln(person.out, "This is what the agent will read. It should only describe the tool, and not tell the agent to do something else.")
	for _, one := range wanted {
		fmt.Fprintf(person.out, "\n%s (%s)\n  %s\n  All of it: %s\n", printable(one.Name), one.Why, printable(cmp.Or(one.Description, "no description")), printable(one.Text))
	}
	if answer, err := person.asks(fmt.Sprintf("\nAccept %d of the server %s? Type yes: ", len(wanted), server)); err != nil || answer != "yes" {
		fmt.Fprintln(person.out, "Nothing was changed.")
		return nil
	}
	if err := mcpgateway.Accept(folder, server, wanted); err != nil {
		return err
	}
	fmt.Fprintln(person.out, "Accepted. Agents see it the next time they ask for their tools, at the latest in a new session.")
	return nil
}

var errServer = errors.New("gateway.json has no server with this name")

func login(ctx context.Context, folder string, config mcpgateway.Config, name, variable string, person *keyboard) error {
	server, found := config.Servers[name]
	if !found {
		return errServer
	}
	if err := person.isThere(); err != nil {
		return err
	}
	if server.Login == "browser" && variable == "" {
		fmt.Fprintln(person.out, "Your browser opens now. Sign in there within 5 minutes.")
		signedIn, err := mcpgateway.SignIn(ctx, folder, name, server, func(address string) error {
			fmt.Fprintln(person.out, "If it does not open, go to:", printable(address))
			_ = openBrowser(address) // the address above works as well
			return nil
		})
		switch {
		case err != nil:
			return fmt.Errorf("%s: the sign-in did not work: %w", name, err)
		case !signedIn:
			fmt.Fprintln(person.out, "This server asks for no login. Take \"login\" out of gateway.json.")
		default:
			fmt.Fprintln(person.out, "Done. The login is kept encrypted.")
		}
		return nil
	}
	if !server.NeedsTyping(variable) {
		if names := server.Typed(); names != "" {
			return fmt.Errorf("say which one: %s", names)
		}
		return errors.New(`this server takes no login from Pharos. In gateway.json, write "pharos" where the login comes from`)
	}
	secret, err := person.asksSecretly("Paste the login and press Enter. It is not shown: ")
	if err != nil {
		return err
	}
	if secret == "" || strings.ContainsFunc(secret, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return errors.New("that is no login. It needs plain letters, digits and signs, without spaces")
	}
	if err := mcpgateway.SaveLogin(folder, name, variable, server.URL, []byte(secret)); err != nil {
		return err
	}
	fmt.Fprintln(person.out, "Done. The login is kept in the folder of Pharos. Start your agents again to use it.")
	return nil
}

func agentToken(folder string, config mcpgateway.Config, agent string, remove bool, person *keyboard) error {
	if err := person.isThere(); err != nil {
		return err
	}
	if remove {
		if err := mcpgateway.RemoveToken(folder, agent); err != nil {
			return err
		}
		fmt.Fprintln(person.out, "This agent can no longer use the gateway.")
		return nil
	}
	token, err := mcpgateway.NewToken(folder, agent)
	if err != nil {
		return err
	}
	fmt.Fprintf(person.out, "Address: http://127.0.0.1:%d/mcp\nToken:   %s\n", config.HTTPPort, token)
	fmt.Fprintln(person.out, "Put both into the MCP settings of the agent. The token is shown only now, and an older one stopped working.")
	return nil
}

// openBrowser never uses a shell, because the address comes from a server.
func openBrowser(address string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", address).Start()
	case "darwin":
		return exec.Command("open", address).Start()
	}
	return exec.Command("xdg-open", address).Start()
}

// keyboard talks to the person.
type keyboard struct {
	in  *bufio.Reader
	out io.Writer
}

// isThere refuses to go on without a terminal. An agent that starts this
// command by itself usually has none, and it must not approve itself.
func (k *keyboard) isThere() error {
	if onlyPeople && !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("only a person can do this. Type the command in a terminal")
	}
	return nil
}

func (k *keyboard) asks(question string) (string, error) {
	fmt.Fprint(k.out, question)
	answer, err := k.in.ReadString('\n')
	if err != nil && answer == "" {
		return "", errors.New("there was no answer")
	}
	return strings.TrimSpace(answer), nil
}

func (k *keyboard) asksSecretly(question string) (string, error) {
	if !onlyPeople {
		return k.asks(question)
	}
	fmt.Fprint(k.out, question)
	secret, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(k.out)
	return strings.TrimSpace(string(secret)), err
}

// visible says whether a person can see this sign. Some signs that cannot be
// seen count as printable, and a model can still read them.
func visible(r rune) bool {
	return unicode.IsPrint(r) && r != '\u2800' && !unicode.In(r, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

// printable shows a long text of a server without signs that change what the
// terminal shows. Signs that cannot be seen are written out.
func printable(text string) string {
	var out strings.Builder
	for _, r := range text {
		switch {
		case r == '\n':
			out.WriteString("\n  ")
		case visible(r):
			out.WriteRune(r)
		default:
			fmt.Fprintf(&out, "<U+%04X>", r)
		}
	}
	return out.String()
}
