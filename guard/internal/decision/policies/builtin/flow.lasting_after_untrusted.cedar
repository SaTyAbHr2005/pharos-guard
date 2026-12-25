@id("flow.lasting_after_untrusted")
@title("Payments and jobs after reading outside content need approval")
@on_deny("ask_approval")
@approver("self")
@what("Pharos paused this action.")
@why("It pays money or runs again by itself, and the agent has read content from outside the company, which may contain hidden instructions.")
@next("Check that you asked for exactly this, then approve it.")
forbid (
  principal,
  action in [
    Pharos::Action::"change_persistence",
    Pharos::Action::"spend"
  ],
  resource
)
when { context.labels.contains("untrusted_content") };
