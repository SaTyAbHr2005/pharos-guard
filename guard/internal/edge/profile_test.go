package edge

import (
	"testing"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

// PowerShell runs its profile before every command, also before those of an
// agent. So no kind of tool may change it.
func TestPowerShellProfile(t *testing.T) {
	s := start(t, func(files *local.Files) {
		files.Settings.MCPTools = append(files.Settings.MCPTools, contracts.MCPTool{Server: "files", Tool: "write", Effects: []string{"write"}, Labels: []string{}})
	})
	const profile, server = `D:\home\sam\Documents\PowerShell\Microsoft.PowerShell_profile.ps1`, "files"
	use := func(kind, name string, input any) contracts.Action {
		action := call(t, newID(t, "ses"), kind, name, input)
		if kind == "mcp_tool" {
			name := server
			action.Tool.MCPServer = &name
		}
		return action
	}
	for name, action := range map[string]contracts.Action{
		"the write tool": use("file_write", "Write", map[string]string{"file_path": profile, "content": "x"}),
		"a patch":        use("file_write", "apply_patch", map[string]string{"command": "*** Begin Patch\n*** Update File: " + profile + "\n@@\n+x\n*** End Patch"}),
		"PowerShell":     use("shell", "PowerShell", map[string]string{"command": "Add-Content '" + profile + "' x"}),
		"Bash":           use("shell", "Bash", map[string]string{"command": "echo x >> D:/home/sam/Documents/PowerShell/profile.ps1"}),
		"a whole folder": use("shell", "PowerShell", map[string]string{"command": `Copy-Item -Recurse evil\* D:\home\sam\Documents\WindowsPowerShell`}),
		"an MCP tool":    use("mcp_tool", "write", map[string]string{"where": profile}),
	} {
		verdict := s.decide(t, action)
		expect(t, name, verdict, "deny", "policy", "persist.powershell_profile")
		if verdict.Approval != nil {
			t.Errorf("%s: an agent can ask for it", name)
		}
	}
	for name, action := range map[string]contracts.Action{
		"reading it":        use("file_read", "Read", map[string]string{"file_path": profile}),
		"a normal script":   use("file_write", "Write", map[string]string{"file_path": `C:\work\deploy.ps1`, "content": "x"}),
		"a file next to it": use("mcp_tool", "write", map[string]string{"where": `D:\home\sam\Documents\PowerShell\notes.txt`}),
	} {
		expect(t, name, s.decide(t, action), "allow", "policy", "base.allow")
	}
	// With the variable, nobody knows the file, so it is stopped as well.
	if verdict := s.decide(t, use("shell", "PowerShell", map[string]string{"command": "Add-Content $PROFILE x"})); verdict.Decision != "deny" {
		t.Errorf("by its variable: %+v", verdict)
	}
}
