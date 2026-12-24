package mcpgateway

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// withoutWindow keeps a black window from opening for each server when the
// agent has a window of its own.
func withoutWindow(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}

// systemFolders asks Windows for the folders where programs such as npx keep
// what they downloaded. The agent could have changed them.
func systemFolders() (list []string) {
	for name, id := range map[string]*windows.KNOWNFOLDERID{"APPDATA": windows.FOLDERID_RoamingAppData, "LOCALAPPDATA": windows.FOLDERID_LocalAppData} {
		if folder, err := windows.KnownFolderPath(id, 0); err == nil {
			list = append(list, name+"="+folder)
		}
	}
	return list
}
