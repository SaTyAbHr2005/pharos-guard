@id("flow.risky_after_orders")
@title("Confirm risky actions after a text that seems to give orders")
@on_deny("ask_approval")
@approver("self")
@what("Pharos paused this action.")
@why("The agent has read a text that seems to give orders to agents. Pharos is not sure about that.")
@next("Check if you asked for this. If so, approve it. If not, stop the agent.")
forbid (
  principal,
  action in [
    Pharos::Action::"delete", Pharos::Action::"change_permissions", Pharos::Action::"install_package",
    Pharos::Action::"spend", Pharos::Action::"change_persistence", Pharos::Action::"send_external"
  ],
  resource
)
when { context.orders_suspected };
