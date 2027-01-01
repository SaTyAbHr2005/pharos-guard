package main

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/cursor"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/grokbuild"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/edge"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/mcpgateway"
)

const (
	hookTime = 5 * time.Second
	// Agents give the end of a session very little time.
	hookTimeAtEnd = 500 * time.Millisecond
	// Every agent with hooks stops the action on this code.
	stopAction = 2
)

// runHook answers one message of an agent. Whatever goes wrong here must lead to
// the stricter answer, because the agent carries on when a hook says nothing.
func runHook(ctx context.Context, id string, in io.Reader, out, problems io.Writer) int {
	from := agents[id]
	refuse := func() int {
		fmt.Fprintln(problems, "Pharos could not read this message, so it stopped the action.")
		_, _ = out.Write(from.unread) // the exit code counts, also without it
		return stopAction
	}
	data, err := io.ReadAll(io.LimitReader(in, hooks.MaxMessage+1))
	if err != nil {
		return refuse()
	}
	// Both also start the hooks that are meant for another agent.
	if grokbuild.Sent(data) {
		from = agents[grokbuild.ID]
	} else if cursor.Sent(data) {
		from = agents[cursor.ID]
	}
	files := &local.Files{}
	folder, err := local.Folder()
	if err == nil {
		var found *local.Files
		if found, err = local.ReadForCaller(folder); err == nil {
			files = found
		}
		files.Folder = folder
	}
	message, readErr := from.read(data, files.DeviceID, time.Now())
	if readErr != nil {
		return refuse()
	}
	if message.Action == nil {
		if _, err := out.Write(from.quietly); err != nil {
			return refuse()
		}
		return 0
	}
	verdict, err := decide(ctx, files, err == nil, *message.Action)
	if err != nil {
		return refuse()
	}
	message.Language = files.Language
	reply, err := from.answer(message, verdict)
	if err != nil {
		return refuse()
	}
	// In one piece: Claude Code takes half an answer for plain text and goes on.
	if _, err := out.Write(reply); err != nil {
		return refuse()
	}
	if from.exitCode != nil {
		return from.exitCode(reply)
	}
	return 0
}

// withoutDetails is for a message that the running edge cannot read, for example
// because it is too large. The edge still records that something happened.
func withoutDetails(ctx context.Context, files *local.Files, action contracts.Action) (contracts.Verdict, error) {
	switch {
	case action.Result != nil:
		action.Result = nil
		verdict, err := edge.Send(ctx, files.Port, files.Token, action)
		if err == nil && action.Agent.Connector == mcpgateway.ID {
			err = errors.New("nobody saw this result") // the gateway can still hold it back
		}
		return verdict, err
	case action.Checkpoint == "pre_tool_call":
		tool := *action.Tool
		tool.Kind, tool.Input, tool.Cwd = "other", jsontext.Value("{}"), nil
		action.Tool = &tool
		verdict, err := edge.Send(ctx, files.Port, files.Token, action)
		if err == nil && verdict.Decision != "deny" {
			err = errors.New("nobody saw what this action does")
		}
		return verdict, err
	}
	return contracts.Verdict{}, edge.ErrRefused
}

// decide asks the edge. Without it, the risk rule decides.
func decide(ctx context.Context, files *local.Files, canAsk bool, action contracts.Action) (contracts.Verdict, error) {
	limit := hookTime
	if action.Checkpoint == "agent_shutdown" {
		limit = hookTimeAtEnd
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if canAsk {
		verdict, err := edge.Send(ctx, files.Port, files.Token, action)
		if errors.Is(err, edge.ErrRefused) {
			return withoutDetails(ctx, files, action)
		}
		if err == nil {
			return verdict, nil
		}
	}
	program, err := os.Executable()
	if err != nil {
		program = "" // the folder is protected all the same
	}
	return edge.Offline(*files, program, action)
}
