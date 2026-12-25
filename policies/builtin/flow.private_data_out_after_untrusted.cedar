@id("flow.private_data_out_after_untrusted")
@title("Block private data leaving after outside content was read")
@on_deny("block")
@what("Pharos blocked data from being sent outside the company.")
@why("This task has used private data and also read content from outside, which may contain hidden instructions.")
@next("Start a new task that does not read the outside content, then try again.")
forbid (principal, action == Pharos::Action::"send_external", resource)
when {
  context.labels.contains("untrusted_content") &&
  context.labels.containsAny(["confidential", "personal_data", "secret"])
}
unless { context.to_its_subject };
