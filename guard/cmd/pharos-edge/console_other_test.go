//go:build !windows

package main

import (
	"context"
	"os/exec"
	"testing"
)

func consoleOf(string) int { return 9 }

func (m machine) background(t *testing.T) *exec.Cmd {
	t.Helper()
	edge := m.command(context.Background(), "run", "--background")
	if err := edge.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { edge.Process.Kill(); edge.Wait() })
	m.waits(t)
	return edge
}

func (m machine) inWindow(*testing.T, ...string) *exec.Cmd { return nil }
func (m machine) sees(*testing.T, *exec.Cmd) bool          { return false }
