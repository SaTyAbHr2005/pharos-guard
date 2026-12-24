package main

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	runKey   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue = "Pharos"
)

type realLogin struct{}

func (realLogin) entry() (string, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("the list of programs that start at sign-in cannot be read")
	}
	defer key.Close()
	entry, _, err := key.GetStringValue(runValue)
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return "", errors.New("the entry of Pharos cannot be read")
	}
	return entry, nil
}

func (realLogin) setEntry(command string) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return errors.New("the list of programs that start at sign-in cannot be changed")
	}
	defer key.Close()
	if command == "" {
		err = key.DeleteValue(runValue)
	} else {
		err = key.SetStringValue(runValue, command)
	}
	if err != nil {
		return errors.New("the entry of Pharos cannot be changed")
	}
	return nil
}

func (realLogin) command(ctx context.Context, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Run()
}

func (realLogin) start(program string, args ...string) error {
	command := exec.Command(program, args...)
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}

var freeConsole = windows.NewLazySystemDLL("kernel32.dll").NewProc("FreeConsole")

// leaveConsole closes the window that Windows opens for this program at sign-in.
// A console closes when its last process leaves it.
func leaveConsole() { _, _, _ = freeConsole.Call() }
