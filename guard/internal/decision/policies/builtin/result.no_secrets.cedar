@id("result.no_secrets")
@title("Do not show secrets to an agent")
@on_deny("redact")
@what("Pharos removed a password or key from the answer of a tool.")
@why("The agent does not need it, and could pass it on.")
@next("If this task needs it, use it yourself, outside the agent.")
forbid (principal, action == Pharos::Action::"receive_result", resource)
when { resource.labels.contains("secret") };
