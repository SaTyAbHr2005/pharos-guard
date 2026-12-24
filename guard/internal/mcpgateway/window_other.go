//go:build !windows

package mcpgateway

import "os/exec"

func withoutWindow(*exec.Cmd) {}

func systemFolders() []string { return nil }
