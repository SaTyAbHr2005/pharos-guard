package mcpgateway

import (
	"context"
	"crypto/rand"
	"encoding/json/jsontext"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/connectors/hooks"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// These texts are for the agent. They never explain how to get around a rule.
const (
	unread     = "Pharos could not read this call, so it did not run. Send the arguments as one plain JSON object."
	unchecked  = "Pharos could not check this call, so it did not run. Do not try another way. Tell the user what happened."
	heldBack   = "The tool has run, but Pharos could not check its answer and held it back. Do not call it again. Tell the user what happened."
	noServer   = "The server of this tool does not answer, so nothing ran. Tell the user to look at it with: pharos-edge mcp list"
	hiddenTool = "This tool is hidden, because its server changed it and nobody has accepted that yet. " +
		"Do not try another way. Tell the user to look at it with: pharos-edge mcp list"
	note       = "Note from Pharos: "
	maxProblem = 2000
)

// handler answers one tool of one server. This is the only way to a server.
func (s *Session) handler(server, tool string) mcp.ToolHandler {
	return func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		s.turn.Lock()
		s.running++
		s.turn.Unlock()
		defer func() {
			s.turn.Lock()
			s.running, s.last = s.running-1, time.Now()
			s.turn.Unlock()
		}()
		return s.call(ctx, s.servers[server], tool, request), nil
	}
}

func (s *Session) call(ctx context.Context, server *upstream, tool string, request *mcp.CallToolRequest) *mcp.CallToolResult {
	input := jsontext.Value(request.Params.Arguments)
	if len(input) == 0 || input.Kind() == 'n' {
		input = jsontext.Value("{}")
	}
	// Two programs can read a name that is there twice in two ways.
	if input.Kind() != '{' || !input.IsValid() {
		return says(unread)
	}
	session, fresh, err := server.ready(ctx)
	if err != nil {
		return says(noServer)
	}
	if fresh {
		// The program was started again, and it may be another one now.
		s.look(server.name, 0)
		if session, fresh, err = server.ready(ctx); err != nil || fresh {
			return says(noServer)
		}
		if !s.isShown(server.name, tool) {
			return says(hiddenTool)
		}
	}
	id := rand.Text()
	about := func(checkpoint string) (*contracts.Action, error) {
		action, err := s.action(checkpoint, id)
		if err == nil {
			action.Tool = &contracts.Tool{Kind: "mcp_tool", Name: tool, MCPServer: &server.name, VendorCallID: &id, Input: input, Cwd: server.place()}
		}
		return action, err
	}
	action, err := about("pre_tool_call")
	if err != nil {
		return says(unchecked)
	}
	before, err := s.Decide(ctx, *action)
	if err != nil {
		return says(unchecked)
	}
	switch {
	case before.Decision == "transform" && before.Transform != nil && before.Transform.Target == "tool_input":
		input = before.Transform.Value
	case before.Decision != "allow":
		result := refusal(before)
		if approval := strings.TrimPrefix(hooks.Approval(s.Language, before), "\n\n"); approval != "" {
			// For the person, but the agent has to pass it on. Only a person who signs in can open it.
			result.Content = append(result.Content, &mcp.TextContent{Text: approval, Annotations: &mcp.Annotations{Audience: []mcp.Role{"user", "assistant"}}})
		}
		if offer := strings.TrimPrefix(hooks.Offer(s.Language, before, action.Tool), "\n\n"); offer != "" {
			// Marked for the person. An agent that ignores the mark finds no order in it.
			result.Content = append(result.Content, &mcp.TextContent{Text: offer, Annotations: &mcp.Annotations{Audience: []mcp.Role{"user"}}})
		}
		return result
	}

	start := time.Now()
	result, err := server.call(ctx, session, tool, input)
	took := time.Since(start).Milliseconds()
	if err != nil {
		text := err.Error()
		result = says("The tool did not work: " + text[:min(len(text), maxProblem)])
	}
	isError := result.IsError
	checked, held, err := open(result)
	finished, wrong := about("post_tool_call")
	if wrong != nil {
		return says(heldBack)
	}
	if err == nil {
		finished.Result = &contracts.Result{IsError: &isError, Value: checked, DurationMS: &took}
		hooks.Fit(finished)
	}
	// The agent may have given up, but the tool has run and that is recorded.
	after, err := s.Decide(context.WithoutCancel(ctx), *finished)
	if err != nil {
		return says(heldBack)
	}
	return passOn(before, after, checked, held, isError, finished.Result != nil)
}

// passOn gives the agent what the verdict about the answer allows.
func passOn(before, after contracts.Verdict, checked jsontext.Value, held []binary, isError, seen bool) *mcp.CallToolResult {
	switch {
	case after.Decision == "transform" && after.Transform != nil && after.Transform.Target == "tool_result":
		checked = after.Transform.Value
	case after.Decision == "deny":
		return refusal(after)
	case after.Decision != "allow" || !seen:
		return says(heldBack)
	}
	result, err := closed(checked, held, isError)
	if err != nil {
		return says(heldBack)
	}
	first, second := hooks.Sentence(before.Message), hooks.Sentence(after.Message)
	if first != "" {
		add(result, note+first)
	}
	if second != "" && second != first {
		add(result, note+second)
	}
	return result
}

func refusal(verdict contracts.Verdict) *mcp.CallToolResult {
	text := hooks.Note(verdict)
	if more := hooks.Sentence(verdict.Message); more != "" {
		text += " " + more
	}
	return says(text)
}

// place is where a path without its start begins.
func (u *upstream) place() *string {
	folder, err := u.start()
	if u.config.URL != "" || err != nil {
		return nil
	}
	return &folder
}
