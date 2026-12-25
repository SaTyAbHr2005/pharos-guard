@id("flow.private_data_out")
@title("Private data needs approval before it leaves")
@on_deny("ask_approval")
@what("Pharos stopped data from being sent outside the company.")
@why("This task has used private or confidential data.")
@next("Remove the private parts, or ask for approval.")
forbid (principal, action == Pharos::Action::"send_external", resource)
when { context.labels.containsAny(["confidential", "personal_data", "secret"]) }
unless { context.to_its_subject };
