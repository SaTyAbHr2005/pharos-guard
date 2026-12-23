@id("base.unreadable")
@title("Unreadable actions need approval")
@on_deny("ask_approval")
@what("Pharos stopped this action.")
@why("It could not work out what the action would do.")
@next("Ask the agent to do it in simpler steps, or ask for approval.")
forbid (principal, action in Pharos::Action::"any_effect", resource)
when { context.certainty == "unknown" };
