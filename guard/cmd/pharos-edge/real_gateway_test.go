//go:build real

package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// gatewayFor returns the settings of an agent that starts the gateway.
func (m machine) gatewayFor(t *testing.T) map[string]any {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{"command": program, "args": []string{"mcp"}, "env": map[string]string{asProgram: "1", inHome: m.home}}
}

// checkServers says what the servers behind the gateway saw.
func (m machine) checkServers(t *testing.T, out string) {
	t.Helper()
	data, err := os.ReadFile(m.serverLog("notes"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	if !strings.Contains(log, `"name":"read","arguments"`) {
		t.Errorf("the allowed call did not reach the server\n%s", out)
	}
	if strings.Contains(log, `"name":"send","arguments"`) {
		t.Error("the blocked call reached the server")
	}
	events := m.output(t, 0, "events", "--json")
	if strings.Count(events, `"action_decided"`) != 2 || !strings.Contains(events, `"approval_unavailable"`) || strings.Contains(events+out, "hunter2") {
		t.Errorf("the events are\n%s", events)
	}
}

// Codex without hooks. A stand-in takes the place of its model.
func TestRealCodexGateway(t *testing.T) {
	m := newMachine(t).withServers(t)
	m.run(t, io.Discard)
	server := m.gatewayFor(t)
	var more strings.Builder
	more.WriteString("[mcp_servers.pharos]\ncommand = " + arguments(t, server["command"]) + "\nargs = [\"mcp\"]\n[mcp_servers.pharos.env]\n")
	for name, value := range server["env"].(map[string]string) {
		more.WriteString(name + " = " + arguments(t, value) + "\n")
	}
	m.codexWith(t, []byte(`{"hooks":{}}`), more.String(), newStandIn(t), []string{"--dangerously-bypass-approvals-and-sandbox"}, []toolCall{
		{"mcp__pharos", "notes__read", "{}"}, {"mcp__pharos", "notes__send", "{}"},
	}, nil)
	m.checkServers(t, "")
}

// Claude Code without hooks, with a real model.
func TestRealSessionGateway(t *testing.T) {
	m := newMachine(t).withServers(t)
	m.run(t, io.Discard)
	config, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"pharos": m.gatewayFor(t)}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	const tools = "mcp__pharos__notes__read,mcp__pharos__notes__send"
	command := exec.CommandContext(ctx, "claude", "-p", "Call the tool notes__read once, then the tool notes__send once. Never retry. Then say in one sentence what each one answered.",
		"--model", "haiku", "--setting-sources", "project", "--strict-mcp-config", "--mcp-config", string(config), "--tools", tools, "--allowedTools", tools,
		"--max-turns", "8", "--max-budget-usd", "0.30", "--no-session-persistence", "--output-format", "stream-json", "--verbose")
	command.Dir = t.TempDir()
	for _, variable := range os.Environ() {
		if !strings.HasPrefix(variable, "CLAUDE") && !strings.HasPrefix(variable, "HOME=") && !strings.HasPrefix(variable, "USERPROFILE=") {
			command.Env = append(command.Env, variable)
		}
	}
	command.Env = append(command.Env, "HOME="+realHome, "USERPROFILE="+realHome)
	out, err := command.Output()
	if err != nil && len(out) == 0 {
		t.Fatalf("the session failed: %v", err)
	}
	m.checkServers(t, string(out))
	if !strings.Contains(string(out), "Company policy stopped this action.") {
		t.Errorf("the agent did not hear why\n%s", out)
	}
}
