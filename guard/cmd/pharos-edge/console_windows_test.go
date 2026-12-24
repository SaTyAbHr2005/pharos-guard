package main

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

var attachConsole = windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")

// consoleOf runs in a process without a console. Windows lets it use the one of
// another process, when that has one.
func consoleOf(number string) int {
	id, err := strconv.ParseUint(number, 10, 32)
	if err != nil {
		return 9
	}
	if ok, _, _ := attachConsole.Call(uintptr(id)); ok != 0 {
		return 0
	}
	return 4
}

// inWindow starts the program with a console of its own, as Windows does at
// sign-in. Here the window is hidden from the start.
func (m machine) inWindow(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	edge := m.command(context.Background(), args...)
	edge.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE, HideWindow: true}
	if err := edge.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { edge.Process.Kill(); edge.Wait() })
	m.waits(t)
	return edge
}

func (m machine) background(t *testing.T) *exec.Cmd { return m.inWindow(t, "run", "--background") }

func (m machine) sees(t *testing.T, edge *exec.Cmd) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	look := exec.CommandContext(ctx, os.Args[0])
	look.Env = append(os.Environ(), hasConsole+"="+strconv.Itoa(edge.Process.Pid))
	look.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS}
	_ = look.Run()
	switch look.ProcessState.ExitCode() {
	case 0:
		return true
	case 4:
		return false
	}
	t.Fatalf("exit code %d", look.ProcessState.ExitCode())
	return false
}
