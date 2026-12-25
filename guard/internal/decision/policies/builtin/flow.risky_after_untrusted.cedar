@id("flow.risky_after_untrusted")
@title("Risky changes after reading outside content need approval")
@on_deny("ask_approval")
@approver("self")
@what("Pharos paused this change.")
@why("The agent has read content from outside the company, which may contain hidden instructions.")
@next("Check that you asked for this change, then approve it.")
forbid (
  principal,
  action in [
    Pharos::Action::"delete",
    Pharos::Action::"change_permissions",
    Pharos::Action::"install_package"
  ],
  resource
)
when { context.labels.contains("untrusted_content") }
unless { context.asked_by_person };
