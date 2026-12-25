//go:build !windows

package main

import (
	"context"
	"errors"
	"os/exec"
	"time"
)

type realLogin struct{}

var errOnlyWindows = errors.New("only Windows has this")

func (realLogin) entry() (string, error)        { return "", errOnlyWindows }
func (realLogin) setEntry(string) error         { return errOnlyWindows }
func (realLogin) start(string, ...string) error { return errOnlyWindows }

func (realLogin) command(ctx context.Context, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Run()
}

// leaveConsole has nothing to do here: the system starts the program without a window.
func leaveConsole() {}
