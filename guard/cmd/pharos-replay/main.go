// Command pharos-replay decides recorded actions again and counts how many were
// stopped, and by which policy. It is a tool for the people who build Pharos.
//
//	go run ./cmd/pharos-replay [flags] <file with one action in each line>
//
// It works in a temporary folder and never runs what the actions say.
package main

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/edge"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const maxSettings = 16 << 20

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, words []string, out io.Writer) (err error) {
	flags := flag.NewFlagSet("pharos-replay", flag.ContinueOnError)
	settings := flags.String("settings", "", "a file with settings, such as deploy/settings.example.json")
	policies := flags.String("policies", "", "a folder with policies. The built-in ones when left out")
	events := flags.String("events", "", "write the events to this new file, for the sequence checker")
	asJSON := flags.Bool("json", false, "print the result as JSON")
	if err := flags.Parse(words); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return errors.New("name one file with actions")
	}
	var options edge.ReplayOptions
	if *settings != "" {
		if options.Settings, err = readSettings(*settings); err != nil {
			return err
		}
	}
	if *policies != "" {
		if options.Policies, err = local.ReadPolicies(*policies); err != nil {
			return err
		}
	}
	if *events != "" {
		file, err := os.OpenFile(*events, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, file.Close()) }()
		options.Events = file
	}
	in, err := os.Open(flags.Arg(0))
	if err != nil {
		return err
	}
	defer in.Close()
	result, err := edge.Replay(ctx, in, options)
	if err != nil {
		return err
	}
	if *asJSON {
		return json.MarshalWrite(out, result, jsontext.WithIndent("  "))
	}
	show(out, result)
	return nil
}

func readSettings(path string) (*contracts.Settings, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var settings contracts.Settings
	if err := json.UnmarshalRead(io.LimitReader(file, maxSettings), &settings, json.RejectUnknownMembers(true)); err != nil {
		return nil, errors.New("the settings do not have the right form")
	}
	return &settings, local.CheckSettings(settings)
}

func show(out io.Writer, result edge.Replayed) {
	fmt.Fprintf(out, "actions   %6d\n  stopped %6d  %s\n  asked   %6d  %s\n  cleaned %6d  %s\n",
		result.Actions, result.Stopped, share(result.Stopped, result.Actions),
		result.Asked, share(result.Asked, result.Actions), result.Cleaned, share(result.Cleaned, result.Actions))
	fmt.Fprintf(out, "sessions  %6d\n  stopped %6d  %s\n  asked   %6d  %s\n",
		result.Sessions, result.SessionsStopped, share(result.SessionsStopped, result.Sessions),
		result.SessionsAsked, share(result.SessionsAsked, result.Sessions))
	if len(result.Policies) > 0 {
		fmt.Fprintln(out, "by policy")
	}
	names := slices.SortedFunc(maps.Keys(result.Policies), func(a, b string) int {
		return cmp.Or(cmp.Compare(result.Policies[b], result.Policies[a]), cmp.Compare(a, b))
	})
	for _, name := range names {
		fmt.Fprintf(out, "  %-42s %6d\n", name, result.Policies[name])
	}
	for _, stop := range result.Stops {
		fmt.Fprintf(out, "line %d, %s: %s (%s) %v\n", stop.Line, stop.SessionID, stop.Decision, stop.Reason, stop.PolicyIDs)
	}
}

func share(part, all int) string {
	if all == 0 {
		return ""
	}
	return fmt.Sprintf("%.1f%%", 100*float64(part)/float64(all))
}
