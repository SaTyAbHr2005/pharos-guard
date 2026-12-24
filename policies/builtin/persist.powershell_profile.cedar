@id("persist.powershell_profile")
@title("Do not change a PowerShell profile")
@on_deny("block")
@what("Pharos stopped a change to a PowerShell profile.")
@why("PowerShell runs this file each time it starts, so a harmful line in it would run again and again.")
@next("If you want this change, make it yourself, outside the agent.")
forbid (principal, action == Pharos::Action::"change_persistence", resource)
when { resource.value like "*powershell*" || resource.value like "*PowerShell*" };
