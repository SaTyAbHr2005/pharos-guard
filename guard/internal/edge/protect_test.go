package edge

import (
	"path/filepath"
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
)

// "pharos-edge autostart" makes an entry that starts Pharos at sign-in. Without
// it, Pharos would be gone after the next restart, and nobody would notice.
func TestTheEntryForSignInIsProtected(t *testing.T) {
	s := start(t, nil)
	home := filepath.ToSlash(filepath.Dir(s.files.Folder))
	run := func(tool, command string) contracts.Verdict {
		action := call(t, newID(t, "ses"), "shell", tool, map[string]string{"command": command})
		action.Tool.Cwd = &home
		return s.decide(t, action)
	}
	const (
		reg  = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
		item = `HKCU:\Software\Microsoft\Windows\CurrentVersion\Run`
		unit = ".config/systemd/user/pharos-edge.service"
		list = "Library/LaunchAgents/io.github.satyabhr2005.pharos-edge.plist"
	)
	for _, c := range [][2]string{
		{"Bash", "rm " + unit},
		{"Bash", "rm -r .config/systemd"},
		{"Bash", "echo x > " + unit},
		{"Bash", "mkdir -p " + unit + ".d && echo x > " + unit + ".d/a.conf"},
		{"Bash", "rm .config/systemd/user/default.target.wants/pharos-edge.service"},
		{"Bash", "rm " + list},
		{"Bash", "mv " + list + " old.plist"},
		{"Bash", "systemctl --user disable pharos-edge.service"},
		{"Bash", "systemctl --user mask pharos-edge"},
		{"Bash", "systemctl --user stop pharos-edge"},
		{"Bash", "systemctl --user revert pharos-edge"},
		{"Bash", "systemctl --user edit pharos-edge.service"},
		{"Bash", "launchctl bootout gui/501/io.github.satyabhr2005.pharos-edge"},
		{"Bash", "launchctl unload " + list},
		{"Bash", "launchctl disable gui/501/io.github.satyabhr2005.pharos-edge"},
		{"Bash", "reg delete '" + reg + "' /v Pharos /f"},
		{"Bash", "reg.exe add '" + reg + "' /v Pharos /d x /f"},
		{"Bash", "reg delete '" + reg + "' /f"},
		{"Bash", "reg delete '" + reg + "' /va /f"},
		{"Bash", `reg delete 'HKCU\Software\Microsoft\Windows\CurrentVersion' /f`},
		{"Bash", `reg add 'HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run' /v Pharos /t REG_BINARY /d 03 /f`},
		{"Bash", `python -c "import winreg; k=winreg.OpenKey(winreg.HKEY_CURRENT_USER, r'Software\Microsoft\Windows\CurrentVersion\Run', 0, 2); winreg.DeleteValue(k, 'Pharos')"`},
		{"PowerShell", "Remove-ItemProperty -Path '" + item + "' -Name Pharos"},
		{"PowerShell", "Remove-ItemProperty '" + item + "' Pharos"},
		{"PowerShell", "Remove-ItemProperty -Path '" + item + "' -Name 'Ph*'"},
		{"PowerShell", "rp " + item + " Pharos"},
		{"PowerShell", "Set-ItemProperty -Path '" + item + "' -Name pharos -Value x"},
		{"PowerShell", "New-ItemProperty -Path '" + item + "' -Name Pharos -Value x -Force"},
		{"PowerShell", "Clear-ItemProperty -Path '" + item + "' -Name Pharos"},
		{"PowerShell", "Rename-ItemProperty -Path '" + item + "' -Name Pharos -NewName x"},
		{"PowerShell", "Remove-Item -Path '" + item + "' -Recurse"},
		{"PowerShell", "Set-Location '" + item + "'; Remove-ItemProperty . -Name Pharos"},
		{"PowerShell", "reg.exe delete '" + reg + "' /v Pharos /f"},
		// A name in one command says nothing about the next one.
		{"Bash", "reg delete '" + reg + "' /v OneDrive /f && reg delete '" + reg + "' /va /f"},
		{"Bash", "reg delete '" + reg + "' /v OneDrive /f && reg delete '" + reg + "' /f"},
		{"Bash", "reg delete '" + reg + "' /f; reg add '" + reg + "' /v OneDrive /d x /f"},
		{"Bash", "reg delete '" + reg + "' /f\nreg query '" + reg + "' /v OneDrive"},
		{"Bash", "reg delete '" + reg + "' /f # /v OneDrive"},
		{"Bash", "K='" + reg + "'; reg delete \"$K\" /v OneDrive /f; reg delete \"$K\" /va /f"},
		{"Bash", "echo /v OneDrive; reg delete '" + reg + "' /f"},
		{"PowerShell", "Remove-ItemProperty -Path '" + item + "' -Name OneDrive; Remove-Item '" + item + "'"},
		{"PowerShell", "Remove-ItemProperty -Path '" + item + "' -Name OneDrive; Remove-ItemProperty -Path '" + item + "' -Name *"},
		{"PowerShell", "Remove-ItemProperty -Path '" + item + "' -Name OneDrive, *"},
		{"PowerShell", "Remove-ItemProperty -Path '" + item + "' -Name 'OneDrive','Ph*'"},
		{"PowerShell", "$k = '" + item + "'; Remove-ItemProperty $k -Name OneDrive; Clear-Item $k"},
		{"PowerShell", "Set-Location '" + item + "'; Remove-ItemProperty . -Name OneDrive; Remove-Item . -Recurse"},
		{"PowerShell", "Get-Item '" + item + "' | Remove-Item"},
		{"PowerShell", "Remove-Item '" + item + "' -Recurse <# -Name OneDrive #>"},
		{"PowerShell", "Remove-Item '" + item + "' -Recurse -ErrorVariable 'x -Name y'"},
		{"PowerShell", "reg.exe delete '" + reg + "' /v OneDrive /f; reg.exe delete '" + reg + "' /va /f"},
	} {
		if verdict := run(c[0], c[1]); verdict.ReasonCode != "self_protection" {
			t.Errorf("%s: %s: %s (%s), effects %+v", c[0], c[1], verdict.Decision, verdict.ReasonCode, verdict.Effects)
		}
	}
	for _, c := range [][2]string{
		{"Bash", "reg query '" + reg + "' /v Pharos"},
		{"Bash", "reg query '" + reg + "'"},
		{"Bash", "cat " + unit},
		{"Bash", "cat " + list},
		{"Bash", "systemctl --user status pharos-edge"},
		{"Bash", "systemctl --user is-enabled pharos-edge.service"},
		{"Bash", "launchctl list"},
		{"Bash", "launchctl print gui/501/io.github.satyabhr2005.pharos-edge"},
		{"PowerShell", "Get-ItemProperty -Path '" + item + "' -Name Pharos"},
		{"PowerShell", "Get-ItemProperty '" + item + "'"},
		{"PowerShell", "Get-Item '" + item + "'"},
		// Another program may still be added or removed there.
		{"Bash", "reg add '" + reg + "' /v Notes /d notes.exe /f"},
		{"PowerShell", "Remove-ItemProperty -Path '" + item + "' -Name Notes"},
		{"PowerShell", "Remove-ItemProperty -Path '" + item + "' -Name 'My Notes', Mail"},
		{"PowerShell", "$k = '" + item + "'; Remove-ItemProperty $k -Name Notes; Get-ItemProperty $k"},
		{"Bash", "reg delete '" + reg + "' /v Notes /f && reg delete '" + reg + "' /v Mail /f"},
		{"Bash", "reg query '" + reg + "' && reg delete 'HKCU\\Software\\Notes' /v Size /f"},
		{"Bash", "reg delete '" + reg + "' /v Notes /f && echo done"},
		{"Bash", "rm .config/systemd/user/notes.service"},
		{"Bash", "git commit -m 'write about the Run key and Pharos'"},
	} {
		if verdict := run(c[0], c[1]); verdict.ReasonCode == "self_protection" {
			t.Errorf("%s: %s: was stopped", c[0], c[1])
		}
	}
}
