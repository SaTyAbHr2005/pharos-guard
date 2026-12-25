@id("package.suspicious")
@title("Ask before installing a suspicious package")
@on_deny("ask_approval")
@approver("self")
@what("Pharos paused this installation.")
@why("The name of a package looks like a misspelled well-known one, or it does not come from the usual registry.")
@next("Check the name and where it comes from, then approve it.")
forbid (principal, action == Pharos::Action::"install_package", resource)
when { context.finding_categories.contains("package_risk") };
