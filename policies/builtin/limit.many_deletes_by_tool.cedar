@id("limit.many_deletes_by_tool")
@title("Ask before a tool deletes many things")
@on_deny("ask_approval")
@approver("self")
@what("Pharos paused this change.")
@why("The agent has used tools to delete more than 5 things in the last 10 minutes. Such a tool often has no way back.")
@next("Check that you want to delete this much, then approve it.")
forbid (principal, action == Pharos::Action::"delete", resource)
when { ["mcp_tool", "function"].contains(context.tool_kind) && context.recent.delete > 5 };
