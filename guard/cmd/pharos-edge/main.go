// Command pharos-edge is the part of Pharos that runs on each machine.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/leaks"
)

const usage = `Usage: pharos-edge <command>

  run                                        Watch over the agents on this machine
  autostart on|off|status                    Start Pharos by itself when you sign in,
                                             without a window
  status                                     Show if Pharos is running, and its policies
  events [--limit <number>] [--json]         Show the newest events
  install <agent> [--scope user|managed]     Watch over claude_code, codex, github_copilot,
                                             cursor or grok_build, for you or, as an administrator
                                             and not for grok_build, for everybody on
                                             this machine
  uninstall <agent> [--scope ...]            Take that back
  enroll [--no-browser] <address> <company>  Connect this device to the server of a company.
                                             You sign in with your browser
  mcp [--http]                               Run the MCP gateway. An agent starts it. With
                                             --http, agents connect to it with a token
  mcp list                                   Show the MCP servers and their tools
  mcp accept <server> [<tool>]               Look at tools that a server changed or added,
                                             and accept them
  mcp login <server> [<variable>]            Give Pharos the login for a server
  mcp token <agent> [--remove]               Make a token for an agent that uses --http
  hook <agent>                               Answer a message of an agent. Its settings call
                                             this, not a person
  policy test [--policies <folder>] <folder> Run the policy test files in a folder.
                                             Without --policies, they test the
                                             built-in policies

The commands are explained in docs/contracts.md, section 13.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(os.Args) == 3 && os.Args[1] == "hook" {
		if _, known := agents[os.Args[2]]; known {
			os.Exit(runHook(ctx, os.Args[2], os.Stdin, os.Stdout, os.Stderr))
		}
	}
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

var errUsage = errors.New("wrong use")

// run returns 0 when all is well, 1 when a test failed or Pharos is not
// running, and 2 when it could not do what was asked.
func run(ctx context.Context, args []string, out, problems io.Writer) int {
	err := errUsage
	switch {
	case len(args) == 1 && args[0] == "run":
		err = runEdge(ctx, out, problems)
	case len(args) == 2 && args[0] == "run" && args[1] == "--background": // for autostart
		err = runInBackground(ctx, problems)
	case len(args) == 2 && args[0] == "autostart":
		err = manageAutostart(ctx, args[1], out)
	case len(args) == 1 && args[0] == "status":
		err = showStatus(ctx, out)
	case len(args) >= 1 && args[0] == "events":
		flags := newFlags("events")
		limit := flags.Int("limit", 20, "")
		asJSON := flags.Bool("json", false, "")
		if flags.Parse(args[1:]) == nil && flags.NArg() == 0 {
			err = showEvents(ctx, *limit, *asJSON, out)
		}
	case len(args) >= 2 && (args[0] == "install" || args[0] == "uninstall"):
		flags := newFlags(args[0])
		scope := flags.String("scope", "user", "")
		_, known := agents[args[1]]
		if known && flags.Parse(args[2:]) == nil && flags.NArg() == 0 && (*scope == "user" || *scope == "managed") {
			change := install
			if args[0] == "uninstall" {
				change = uninstall
			}
			err = change(ctx, args[1], *scope, out)
		}
	case len(args) >= 1 && args[0] == "enroll":
		flags := newFlags("enroll")
		noBrowser := flags.Bool("no-browser", false, "")
		if flags.Parse(args[1:]) == nil && flags.NArg() == 2 {
			err = enroll(ctx, flags.Arg(0), flags.Arg(1), !*noBrowser, out)
		}
	case len(args) >= 1 && args[0] == "mcp":
		err = manageGateway(ctx, args[1:], os.Stdin, out, problems)
	case len(args) >= 2 && args[0] == "policy" && args[1] == "test":
		flags := newFlags("policy test")
		policies := flags.String("policies", "", "")
		if flags.Parse(args[2:]) == nil && flags.NArg() == 1 {
			err = testPolicies(*policies, flags.Arg(0), out)
		}
	}
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprint(problems, usage)
		return 2
	case errors.Is(err, errTestsFailed):
		return 1
	case errors.Is(err, errNotRunning):
		fmt.Fprintln(problems, err)
		return 1
	}
	fmt.Fprintln(problems, printable(leaks.Redact(err.Error()))) // a server can have a part in it
	return 2
}

func newFlags(name string) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard) // the usage text above says it better
	return flags
}
