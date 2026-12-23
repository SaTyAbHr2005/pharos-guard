// Command pharos-edge is the part of Pharos that runs on each machine. So far
// it can only test policies.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

const usage = `Usage: pharos-edge policy test [--policies <folder>] <folder>

Runs the policy test files in a folder. Without --policies, they test the
built-in policies. The files are explained in docs/contracts.md, section 11.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run returns 0 when all is well, 1 when a test failed, and 2 when it could not
// do what was asked.
func run(args []string, out, problems io.Writer) int {
	if len(args) < 2 || args[0] != "policy" || args[1] != "test" {
		fmt.Fprint(problems, usage)
		return 2
	}
	flags := flag.NewFlagSet("policy test", flag.ContinueOnError)
	flags.SetOutput(problems)
	flags.Usage = func() { fmt.Fprint(problems, usage) }
	policies := flags.String("policies", "", "")
	if err := flags.Parse(args[2:]); err != nil {
		return 2
	}
	if flags.NArg() != 1 {
		fmt.Fprint(problems, usage)
		return 2
	}
	err := testPolicies(*policies, flags.Arg(0), out)
	if errors.Is(err, errTestsFailed) {
		return 1
	}
	if err != nil {
		fmt.Fprintln(problems, err)
		return 2
	}
	return 0
}
