@id("prompt.no_secrets")
@title("Do not send secrets to an agent")
@on_deny("redact")
@what("Pharos stopped this message.")
@why("It contains a password or key.")
@next("Send the cleaned version, and change the password or key if it was real.")
forbid (principal, action == Pharos::Action::"submit_prompt", resource)
when { resource.labels.contains("secret") };
