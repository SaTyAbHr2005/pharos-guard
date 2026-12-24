//go:build !windows

package mcpgateway

import "os/exec"

func withoutWindow(*exec.Cmd) {}
