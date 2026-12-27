package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/edge"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/mcpgateway"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/store"
)

const askTime = 3 * time.Second

var errNotRunning = errors.New("Pharos is not running. Start it with: pharos-edge run")

// runEdge serves the local API until the context ends.
func runEdge(ctx context.Context, out, problems io.Writer) (err error) {
	folder, err := local.Folder()
	if err != nil {
		return err
	}
	files, err := local.Open(folder)
	if err != nil {
		return err
	}
	program, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find this program: %w", err)
	}
	// Take the port first. A second edge then stops before it opens the database.
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(files.Port)))
	if err != nil {
		return fmt.Errorf("port %d is in use. Is Pharos already running?", files.Port)
	}
	defer listener.Close()
	events, err := openStore(ctx, files, false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, events.Close()) }()
	service, err := edge.New(files, events, program, slog.New(slog.NewTextHandler(problems, nil)))
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Pharos is running on %s with %d policies. Press Ctrl+C to stop.\n",
		listener.Addr(), len(files.Policies))
	return service.Serve(ctx, listener)
}

func openStore(ctx context.Context, files *local.Files, readOnly bool) (*store.Store, error) {
	user, from := "", ""
	if files.Server != nil {
		user, from = files.Server.UserID, ids.LocalTenant
	}
	return store.Open(ctx, store.Options{
		Path: filepath.Join(files.Folder, "edge.db"), TenantID: files.TenantID(),
		DeviceID: files.DeviceID, Key: files.BufferKey, ReadOnly: readOnly, UserID: user, From: from,
	})
}

// readFiles reads the folder without making anything. No folder means that
// Pharos never ran here.
func readFiles() (*local.Files, error) {
	folder, err := local.Folder()
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(folder); errors.Is(err, os.ErrNotExist) {
		return nil, errNotRunning
	}
	return local.Read(folder)
}

func showStatus(ctx context.Context, out io.Writer) error {
	files, err := readFiles()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	status, err := edge.Ask(ctx, files.Port, files.Token)
	if err != nil {
		return fmt.Errorf("%w (port %d: %w)", errNotRunning, files.Port, err)
	}
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintf(table, "Pharos\t%s, since %s\n", oneLine(status.Status), oneLine(status.StartedAt))
	fmt.Fprintf(table, "Mode\t%s\n", oneLine(status.Mode))
	fmt.Fprintf(table, "Address\t127.0.0.1:%d\n", files.Port)
	if status.Server != nil {
		showServer(status, table)
	}
	showStops(status, table)
	name := "Policies"
	for _, id := range status.PolicyIDs {
		fmt.Fprintf(table, "%s\t%s\n", name, oneLine(id))
		name = ""
	}
	name = "Connectors"
	for _, connector := range status.Connectors {
		version := ""
		if connector.OldestVersion != nil {
			version = ", version " + *connector.OldestVersion
		}
		fmt.Fprintf(table, "%s\t%s\n", name, oneLine(fmt.Sprintf("%s: %s, installed for %s%s", connector.Connector,
			strings.ReplaceAll(connector.ProtectionLevel, "_", " "), connector.Scope, version)))
		if connector.LastSeen == nil {
			fmt.Fprintf(table, "\t  no message since Pharos started. %s\n", agents[connector.Connector].quiet)
		}
		if connector.Connector == mcpgateway.ID {
			showHidden(files.Folder, table)
		}
		name = ""
	}
	if len(status.Connectors) == 0 {
		fmt.Fprintf(table, "%s\tnone installed\n", name)
	}
	fmt.Fprintf(table, "Events\t%d stored, %d dropped\n", status.Events.Waiting, status.Events.Dropped)
	protection := map[string]string{
		"dpapi": "protected by Windows for this user",
		"file":  "in a file that only this user can read",
	}[status.KeysProtected]
	fmt.Fprintf(table, "Keys\t%s\n", protection)
	return table.Flush()
}

func showServer(status edge.Status, out io.Writer) {
	fmt.Fprintf(out, "Server\t%s\n", oneLine(status.Server.Address))
	switch {
	case status.Server.Problem != nil:
		fmt.Fprintf(out, "\t  %s. Events wait here until it works again\n", oneLine(*status.Server.Problem))
	case status.Server.LastContact != nil:
		fmt.Fprintf(out, "\t  last contact %s\n", oneLine(*status.Server.LastContact))
	default:
		fmt.Fprintf(out, "\t  no contact yet\n")
	}
	if status.BundleVersion == 0 {
		fmt.Fprintf(out, "\t  it has sent no policies yet, so your own are in use\n")
		return
	}
	fmt.Fprintf(out, "\t  policies number %d\n", status.BundleVersion)
}

// showStops says what the security team has stopped, and what is wrong with its orders.
func showStops(status edge.Status, out io.Writer) {
	name := "Stopped"
	for _, stop := range status.Stops {
		what := "one task, " + stop.SessionID
		if stop.Agent != "" {
			what = "the agent " + stop.Agent
		}
		fmt.Fprintf(out, "%s\t%s\n", name, oneLine(what))
		name = ""
	}
	if len(status.Stops) > 0 {
		fmt.Fprintf(out, "\t  the security team stopped this. Only they can let it go on\n")
	}
	if status.OrdersProblem != nil {
		fmt.Fprintf(out, "Orders\t%s\n", printable(*status.OrdersProblem))
	}
}

// showHidden says which servers have tools that somebody has to look at.
func showHidden(folder string, out io.Writer) {
	config, err := mcpgateway.ReadConfig(folder)
	if err != nil {
		fmt.Fprintf(out, "\t  %s\n", oneLine(err.Error()))
		return
	}
	for _, server := range slices.Sorted(maps.Keys(config.Servers)) {
		if hidden := len(mcpgateway.ReadHidden(folder, server)); hidden > 0 {
			fmt.Fprintf(out, "\t  %d hidden tools of %s. Look at them with: pharos-edge mcp list\n", hidden, server)
		}
	}
}

func showEvents(ctx context.Context, limit int, asJSON bool, out io.Writer) error {
	if limit < 1 || limit > 1000 {
		return errors.New("--limit is a number from 1 to 1000")
	}
	files, err := readFiles()
	if err != nil {
		return err
	}
	events, err := openStore(ctx, files, true)
	if err != nil {
		return err
	}
	defer events.Close()
	newest, err := events.Events(ctx, limit)
	if err != nil {
		return err
	}
	if asJSON {
		for _, event := range newest {
			data, err := contracts.Encode(event)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "%s\n", data)
		}
		return nil
	}
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "TIME\tRESULT\tTOOL\tWHAT\tWHY")
	for _, event := range newest {
		fmt.Fprintln(table, strings.Join(describe(event), "\t"))
	}
	return table.Flush()
}

// describe turns an event into the columns of the table.
func describe(event contracts.Event) []string {
	result, tool, what, why := event.EventType, "", "", ""
	if event.Tool != nil {
		tool = event.Tool.Name
	}
	if event.Content != nil && event.Content.Preview != nil {
		what = *event.Content.Preview
	}
	// The verdict of an answer that went through is only there for the silent policies.
	if event.Verdict != nil && (event.EventType != "action_finished" || event.Verdict.Decision != "allow") {
		result = event.Verdict.Decision
		if result == "deny" && event.Tool != nil && event.Outcome == nil {
			result = "asked you" // whether it ran is in the event after it
		}
		why = strings.Join(append([]string{event.Verdict.ReasonCode}, event.Verdict.PolicyIDs...), " ")
	} else if event.Outcome != nil {
		result = "ran: " + event.Outcome.Status
	}
	columns := []string{event.OccurredAt, result, tool, what, why}
	for i, column := range columns {
		columns[i] = oneLine(column)
	}
	return columns
}

// oneLine makes text from an agent safe to print. Control characters could
// change what the terminal shows.
func oneLine(text string) string {
	const longest = 80
	runes := []rune(strings.Map(func(r rune) rune {
		if visible(r) {
			return r
		}
		return ' '
	}, text))
	if len(runes) > longest {
		runes = append(runes[:longest-3], []rune("...")...)
	}
	return string(runes)
}
