@id("limit.many_deletes")
@title("Ask before an agent deletes many files")
@on_deny("ask_approval")
@approver("self")
@what("Pharos paused this change.")
@why("The agent has deleted more than 20 files or folders in the last 10 minutes.")
@next("Check that you want to delete this much, then approve it.")
forbid (principal, action == Pharos::Action::"delete", resource)
when { context.recent.delete > 20 };
