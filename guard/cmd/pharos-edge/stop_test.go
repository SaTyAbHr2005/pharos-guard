package main

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/envelope"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

// ordersFor signs orders as the server of this company does.
func (o *office) ordersFor(t *testing.T, stops ...map[string]any) []byte {
	t.Helper()
	if stops == nil {
		stops = []map[string]any{}
	}
	payload, err := json.Marshal(map[string]any{
		"tenant_id": o.TenantID, "device_id": o.DeviceID, "issued_at": time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		"stops": stops, "evidence_hours": 0, "evidence_wanted": []any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := envelope.Seal(local.DeviceOrders, "", payload, o.signer)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The marker test of the stop switch: an agent asks the hook before each command,
// and runs it only when the hook does not deny it. Each command leaves a file.
func TestNoCommandRunsAfterTheStop(t *testing.T) {
	t.Parallel()
	m, company := enrolled(t)
	company.open(t)
	var log bytes.Buffer
	edge := m.run(t, &log)
	folder := t.TempDir()
	runs := func(name, vendorSession string) bool {
		t.Helper()
		marker := filepath.Join(folder, name)
		code, out, _ := m.hook(t, message(t, "pre_bash", map[string]any{
			"session_id": vendorSession, "tool_use_id": "toolu_" + name, "cwd": filepath.ToSlash(folder),
			"tool_input": map[string]string{"command": "cat notes.txt"},
		}))
		if code == 0 && !strings.Contains(out, `"deny"`) && !strings.Contains(out, `"ask"`) {
			if err := os.WriteFile(marker, nil, 0o600); err != nil { // the command
				t.Fatal(err)
			}
		} else if !strings.Contains(out, "The security team has stopped this task or this agent.") {
			t.Errorf("%s: exit code %d, %q", name, code, out)
		}
		_, err := os.Stat(marker)
		return err == nil
	}
	if !runs("before", "one") || !runs("other-before", "two") {
		t.Fatal("nothing runs before the stop")
	}
	session, err := ids.From("ses", "claude_code", "one")
	if err != nil {
		t.Fatal(err)
	}
	id, err := ids.New("stp")
	if err != nil {
		t.Fatal(err)
	}
	stopped := time.Now()
	orders := company.ordersFor(t, map[string]any{"stop_id": id, "kind": "session", "session_id": session, "agent": nil})
	company.set(func() { company.orders = orders })
	eventually(t, "the stop arrives", func() bool {
		out := m.output(t, 0, "status")
		return strings.Contains(out, "one task, "+session) && strings.Contains(out, "the security team stopped this")
	})
	if took := time.Since(stopped); took > 20*time.Second { // 15 seconds, and a busy machine
		t.Errorf("the stop needed %v", took)
	}
	if runs("after", "one") {
		t.Error("a command ran after the stop")
	}
	if code, out, _ := m.hook(t, message(t, "prompt", map[string]any{"session_id": "one", "prompt": "go on"})); code != 0 || !strings.Contains(out, `"block"`) {
		t.Errorf("a message after the stop: %d, %q", code, out)
	}
	if !runs("other-after", "two") {
		t.Error("another task was stopped")
	}

	// The hook alone, after the edge was killed.
	kill(edge)
	if runs("alone", "one") {
		t.Error("a command ran without the edge")
	}
	if !runs("other-alone", "two") {
		t.Error("reading in another task was stopped without the edge")
	}

	// A new edge without the server.
	company.server.Close()
	edge = m.run(t, &log)
	if runs("restarted", "one") {
		t.Error("a command ran after a restart")
	}
	kill(edge)

	// Lifted.
	orders = company.ordersFor(t)
	company.set(func() { company.orders = orders })
	company.open(t)
	m.run(t, &log)
	eventually(t, "the stop is lifted", func() bool { return !strings.Contains(m.output(t, 0, "status"), session) })
	if !runs("lifted", "one") {
		t.Error("nothing runs after the stop was lifted")
	}
}

func kill(edge *exec.Cmd) {
	edge.Process.Kill()
	edge.Wait()
}
