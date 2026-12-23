# Pharos Connector Facts

What each agent really lets an outside program see and stop. **Vendor field names, limits and failure behaviour may be used in code only if they are in this file with a mark and a source (D-015).**

## How to read this file

| Mark | Meaning | May code rely on it? |
|---|---|---|
| **Verified** | Read on the vendor's own page on the date shown | Yes, and cover it with a test |
| **Tested** | Seen in a real run. The version and date are written down | Yes |
| **Summary** | Seen only in a shortened copy of the page | No. Open the page first, then change the mark |
| **Unknown** | The page does not say | No. Test it, then record the result |

Everything below was read on **23 December 2026** and is **Verified** unless a line says otherwise. Only the LangChain facts in section 11 are Tested so far.

Vendors change these formats often. Before starting a connector module, open its source page again and update this file first.

## 1. Connector list

| Connector ID | Agent | Module | How it connects | Expected level |
|---|---|---|---|---|
| `claude_code` | Claude Code | M5 | Command hook | `partly_protected`. `protected` only when an admin installed it, and after M5 has closed its gaps and answered F-1 to F-4 |
| `codex` | OpenAI Codex | M6 | Command hook | `partly_protected` |
| `mcp_gateway` | Any agent that uses MCP | M7 | Gateway | `partly_protected` |
| `python_sdk` | Agents a company builds | M8 | Library | `partly_protected` |
| `langchain` | LangChain and LangGraph | M8 | Library | `partly_protected` |
| `claude_enterprise` | Claude apps for Enterprise | M23 | Web request from the vendor | `partly_protected` |
| `copilot_studio` | Microsoft Copilot Studio | M24 | Web request from the vendor | `partly_protected` |
| `github_copilot` | GitHub Copilot | M25 | Command hook | `partly_protected` |
| `cursor` | Cursor | M25 | Command hook | `partly_protected` |
| `chatgpt_logs` | ChatGPT Enterprise | M26 | Reads logs afterwards | `monitor_only` |
| `openai_agents` | OpenAI Agents SDK | M27 | Library | `partly_protected` |
| `browser` | AI chat websites | M28 | Browser extension | `partly_protected` |

Left out: Gemini CLI. Its own documentation says Antigravity CLI replaced it on 18 June 2026.

### Abilities in Stage 1

| Ability | `claude_code` | `codex` | `mcp_gateway` | `python_sdk` | `langchain` |
|---|---|---|---|---|---|
| `sees_prompt` | yes | yes | no | no | yes |
| `can_block_prompt` | yes | yes | no | no | yes |
| `can_block_tool_call` | yes | yes | yes | yes | yes |
| `can_rewrite_tool_call` | yes | unknown (F-8) | yes | yes | yes |
| `can_ask_user` | yes | no | no | no | only when the developer's app shows the question |
| `sees_tool_result` | yes | yes | yes | yes | yes |
| `can_rewrite_tool_result` | yes | no | yes | yes | yes |
| `covers_all_tools` | unknown until M5 closes its gaps | no | no, only MCP tools | no, only wrapped functions | no, see section 11 |
| `strict_on_failure` | yes, with `onFailure` | unknown (F-7) | yes | yes | yes |
| `user_cannot_disable` | only when installed by an admin | only when installed by an admin | no | no | no |

## 2. Rules for every connector

1. **Never grant.** Pharos only restricts. When the verdict is `allow`, stay silent and let the agent's own permission prompts run (D-019).
2. Use one small command, `pharos-edge hook <connector>`, for every agent that supports command hooks (D-017).
3. Protect an agent with hooks **or** with the gateway, not both (D-018).
4. Ignore vendor fields you do not know. Treat a missing field that you need as an unreadable action.
5. Keep one real, cleaned vendor message per event in the connector's `testdata/` folder, with the agent version and capture date.
6. On a deny, tell the agent and the person. Send `agent_note` to the agent and `message` to the person.
7. Say in the README when a connector was tested only against a simulator.

---

## 3. Claude Code

**Sources:** [hooks](https://code.claude.com/docs/en/hooks.md), [settings](https://code.claude.com/docs/en/settings.md), [managed settings](https://code.claude.com/docs/en/managed-settings.md)

### Events Pharos uses

| Claude Code event | Pharos checkpoint | Can stop it? |
|---|---|---|
| `SessionStart` | `agent_startup` | No |
| `UserPromptSubmit` | `input` | Yes |
| `PreToolUse` | `pre_tool_call` | Yes |
| `PostToolUse` | `post_tool_call` | No, the tool already ran. The result can be replaced |
| `PostToolUseFailure` | `post_tool_call` with `is_error` true | No |
| `PreSkillShellCommand` (needs v2.1.332) | `pre_tool_call` | Unknown (F-5) |
| `SessionEnd` | `agent_shutdown` | No |

`SessionStart` accepts only `command` and `mcp_tool` hooks, not `http`. This is one reason for D-017.

### Input

| Event | Fields |
|---|---|
| Every event | `session_id`, `prompt_id` (missing until the first message), `transcript_path`, `cwd`, `permission_mode`, `hook_event_name`. Newer versions add `scratchpad_dir` (v2.1.257), `model` and `context_window` (v2.1.345). Inside a sub-agent also `agent_id` and `agent_type` |
| `PreToolUse` | `tool_name`, `tool_input`, `tool_use_id`. MCP tools also have `mcp_server` with `name` and `source` (v2.1.274) |
| `PostToolUse` | The same, plus `tool_response` and `duration_ms` |
| `PostToolUseFailure` | `tool_name`, `tool_input`, `tool_use_id`, `error`, `is_interrupt`, `duration_ms` |
| `SessionStart` | `source`: `startup`, `resume`, `clear`, `compact` or `fork` |
| `SessionEnd` | `reason`: `clear`, `resume`, `logout`, `prompt_input_exit` or `other` |
| `UserPromptSubmit` | `prompt`, and `attachments` from v2.1.348. **Summary**, see F-5 |

- `permission_mode` is `default`, `plan`, `acceptEdits`, `auto`, `dontAsk` or `bypassPermissions`.
- There is no field with the Claude Code version, so `agent.version` stays null.
- Paths for `Read`, `Write` and `Edit` arrive as absolute paths, with backslashes on Windows.
- For MCP servers, base trust on `source`, not on `name`.

### Tools

| Claude Code tool | `tool.kind` | Input fields |
|---|---|---|
| `Bash`, `PowerShell` | `shell` | `command`, `description`, `timeout`, `run_in_background` |
| `Read` | `file_read` | `file_path`, `offset`, `limit` |
| `Glob`, `Grep` | `file_search` | `pattern`, `path`, and for `Grep` also `glob` and more |
| `Write` | `file_write` | `file_path`, `content` |
| `Edit` | `file_write` | `file_path`, `old_string`, `new_string`, `replace_all` |
| `NotebookEdit` | `file_write` | `notebook_path` and more ([Agent SDK reference](https://code.claude.com/docs/en/agent-sdk/typescript.md), because the hooks page does not list this tool) |
| `WebFetch` | `web_fetch` | `url`, `prompt` |
| `WebSearch` | `web_search` | `query`, `allowed_domains`, `blocked_domains` |
| `Agent` | `sub_agent` | `prompt`, `description`, `subagent_type`, `model` |
| `mcp__<server>__<tool>` | `mcp_tool` | Whatever that server defines |
| Anything else | `other` | Harmless tools, such as `AskUserQuestion`, go on the connector's harmless list |

### Output

A hook answers on stdout with exit code 0. Exit code 2 blocks, and stderr becomes the reason.

| Verdict | Answer to `PreToolUse` |
|---|---|
| `allow` | Nothing. No output means the normal permission prompts still run. **Never send `allow`, because it skips those prompts** |
| `allow` with a notice | `systemMessage` only. The page suggests this works but does not say so (F-3) |
| `transform` | `updatedInput` with the **complete** new input, and no decision. How each permission mode treats it needs a test (F-3) |
| `deny`, approver `self` | `permissionDecision` is `ask` |
| `deny` | `permissionDecision` is `deny`. `permissionDecisionReason` goes to the agent, `systemMessage` goes to the person |

```json
{
  "systemMessage": "Pharos stopped this upload. The file holds salary details and the website is outside the company. Remove them, or ask the security team to approve it.",
  "hookSpecificOutput": {
    "hookEventName": "PreToolUse",
    "permissionDecision": "deny",
    "permissionDecisionReason": "Company policy stopped this action. Do not try another way. Tell the user what happened."
  }
}
```

- **Prompts** can be blocked but not rewritten. Send `decision` as `block` with a `reason`, and set `suppressOriginalPrompt` so that the message does not repeat the secret. **Summary**. The blocked prompt can still be stored on the person's disk.
- **Results** can be replaced with `updatedToolOutput`, which must keep the shape of that tool's normal output. It changes only what the agent sees.
- When several hooks answer, the strictest wins: `deny`, then `defer`, `ask`, `allow`.

### When the hook fails

By default a crash, a timeout or a bad answer lets the action go ahead. Setting `onFailure` to `block` stops it instead. This needs v2.1.295, so the installer must check the version and refuse to call an older one protected. The default time limit is 600 seconds, or 30 seconds for `UserPromptSubmit`. All `SessionEnd` hooks together get only 1.5 seconds.

### Installing for a company

| System | Managed settings folder |
|---|---|
| Windows | `C:\Program Files\ClaudeCode\` |
| macOS | `/Library/Application Support/ClaudeCode/` |
| Linux and WSL | `/etc/claude-code/` |

Pharos adds its own file, `managed-settings.d/pharos.json`, inside that folder, so it never edits another team's settings.

```json
{
  "allowManagedHooksOnly": true,
  "permissions": { "disableBypassPermissionsMode": "disable" },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "*",
        "hooks": [
          {
            "type": "command",
            "command": "C:\\Program Files\\Pharos\\pharos-edge.exe",
            "args": ["hook", "claude_code"],
            "timeout": 10,
            "onFailure": "block"
          }
        ]
      }
    ]
  }
}
```

- With `args`, the program is started directly without a shell. On Windows it must be a real `.exe`.
- `allowManagedHooksOnly` matters for safety. Hooks run at the same time, so a hook from a downloaded project could rewrite a command after Pharos has checked it.
- Personal settings cannot override managed settings.

### Known gaps

| Gap | What Pharos does |
|---|---|
| A file mentioned with `@` in a message is added without a tool call, so no hook sees it being read | Read the mentions from the message and add labels from them. An admin can also set `CLAUDE_CODE_DISABLE_FILE_MENTIONS=1` (v2.1.299) |
| Shell commands that run while a skill loads do not fire `PreToolUse` | Use `PreSkillShellCommand` |
| Calls rejected as invalid fire no tool hook | Nothing to do, the tool did not run |
| A repeated or late answer cannot undo a tool that already ran | Decide before, never after |

---

## 4. OpenAI Codex

**Source:** [hooks](https://learn.chatgpt.com/docs/hooks)

### Events Pharos uses

`SessionStart`, `UserPromptSubmit`, `PreToolUse`, `PostToolUse` and `SessionEnd`, mapped to the same checkpoints as Claude Code. Only `command` and `mcp_tool` hooks run. `SessionEnd` has a 1 second limit by default and 3 at most, and does not fire for sub-agents.

### Input

| Event | Fields |
|---|---|
| Every event | `session_id`, `transcript_path`, `cwd`, `hook_event_name`, `model` |
| Every event except `SessionEnd` | Also `permission_mode` |
| `UserPromptSubmit`, `PreToolUse`, `PostToolUse` | Also `turn_id` |
| `UserPromptSubmit` | `prompt` |
| `PreToolUse` | `tool_name`, `tool_use_id`, `tool_input` |
| `PostToolUse` | The same, plus `tool_response` |
| `SessionStart` | `source` |
| `SessionEnd` | `reason`, always `other` |

Hooks inside a sub-agent carry the parent's `session_id`, so labels are shared without extra work.

### Tools

| Codex tool | `tool.kind` | Input |
|---|---|---|
| `Bash` | `shell` | `command` |
| `apply_patch` | `file_write` | `command` holds the patch. Its format is not described (F-9) |
| `mcp__<server>__<tool>` | `mcp_tool` | The tool's arguments |
| `spawn_agent` | `sub_agent` | Its arguments |
| `update_plan` | `other`, harmless | Its arguments |

### Output

| Verdict | Answer to `PreToolUse` |
|---|---|
| `allow` | Nothing |
| `allow` with a notice | `systemMessage` |
| `transform` | `updatedInput` is accepted only together with `permissionDecision` set to `allow`. Whether that skips Codex's own approval is not stated (F-8). **Until it is known, deny and offer a cleaned version** |
| `deny`, approver `self` | Deny with instructions. **Never send `ask`: Codex does not support it, marks the hook as failed and lets the tool run** |
| `deny` | The same `hookSpecificOutput` shape as Claude Code |

- Exit code 2 blocks, and stderr becomes the reason.
- To block a prompt, send `decision` as `block` with a `reason`.
- After a tool ran, `decision` as `block` replaces the result with the reason. A partial rewrite of a result is not supported.

### When the hook fails

**Unknown** (F-7). The page does not say what happens to the action when a local hook crashes, runs out of time or prints bad JSON. The default time limit is 600 seconds. `pharos-edge hook` therefore handles its own errors and exits with code 2.

### Installing for a company

```toml
allow_managed_hooks_only = true

[features]
hooks = true

[hooks]
managed_dir = "/opt/pharos"
windows_managed_dir = 'C:\Program Files\Pharos'

[[hooks.PreToolUse]]
matcher = "*"

[[hooks.PreToolUse.hooks]]
type = "command"
command = "/opt/pharos/pharos-edge hook codex"
command_windows = '"C:\Program Files\Pharos\pharos-edge.exe" hook codex'
timeout = 10
```

- This goes in `requirements.toml`. Its location was not on the page (F-10).
- Hooks set by an admin are trusted and cannot be switched off by the person. Any other hook must first be reviewed and trusted with `/hooks`, and again after every change.
- For one person's machine, use `~/.codex/hooks.json`, or `%USERPROFILE%\.codex\hooks.json` on Windows.

### Known gaps

Hosted tools such as web search, direct calls from MCP Apps, later input typed into a running command, and some special tools do not reach hooks. OpenAI's own page says to treat hooks as a guardrail and not as a complete boundary. That is why `covers_all_tools` is `no`.

---

## 5. MCP gateway

**Sources:** version 2026-07-28 of the [changelog](https://modelcontextprotocol.io/specification/2026-07-28/changelog.md), [tools](https://modelcontextprotocol.io/specification/2026-07-28/server/tools.md), [Streamable HTTP](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http.md), [versioning](https://modelcontextprotocol.io/specification/2026-07-28/basic/versioning.md), [authorization](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization.md) and [security practices](https://modelcontextprotocol.io/docs/2026-07-28/tutorials/security/security_best_practices.md), and the [Go SDK](https://github.com/modelcontextprotocol/go-sdk)

### Protocol facts

| Topic | Fact |
|---|---|
| Sessions | Removed in 2026-07-28. There is no `initialize` step and no session header |
| Version | Every request carries `io.modelcontextprotocol/protocolVersion` and `io.modelcontextprotocol/clientCapabilities` in `_meta` |
| Wrong version | Error `-32022`, with the list of supported versions |
| Discovery | Servers must offer `server/discover` |
| HTTP headers | `MCP-Protocol-Version` and `Mcp-Method` on every request, `Mcp-Name` on tool calls. They must match the body, otherwise error `-32020` |
| Transports | stdio and Streamable HTTP. The old HTTP+SSE transport is deprecated |
| Older versions | 2025-11-25 and earlier use `initialize` and `Mcp-Session-Id`. The gateway must support both styles |
| Refusing a tool | A result with `isError` set to true reaches the model, so it can correct itself. A protocol error may not. The page gives no rule for policy refusals, so using `isError` is **our choice** |
| Tool names | Unique only inside one server. A gateway should add a prefix |
| Tool hints | Clients must treat a server's hints about a tool as untrusted unless the server is trusted |

### Security duties of a gateway

| Duty | Source wording |
|---|---|
| Never forward the token received from the agent to another server | Must not |
| Get a separate token for each upstream server, as its client | Stated as the correct way |
| Accept only tokens that were issued for this gateway | Must |
| Check the `Origin` header on HTTP and answer 403 if it is wrong | Must |
| Listen only on the local machine when run locally | Should |
| With stdio, take credentials from the environment | Should |

### Pharos design

- The agent starts `pharos-edge mcp` over stdio. **One gateway process is one session.** This solves the missing session ID. If an agent keeps one process for several conversations, labels last longer than needed, which is the safe direction.
- The gateway asks the running edge for every verdict, through the local API. If the edge does not answer, it uses the same risk rule as the hook command.
- Over HTTP, calls with the same agent token belong to one session until 30 minutes pass without a call.
- Tools are shown as `<server>__<tool>`.
- The name, description and input format of every tool are stored as a hash. If a server changes one, that tool stays hidden until an admin accepts the change.
- A refused call returns `isError` with the `agent_note`.

### Go SDK

Module `github.com/modelcontextprotocol/go-sdk`. It supports versions 2024-11-05 to 2026-07-28 and needs Go 1.26 or newer. New code is Apache-2.0 and older code is MIT.

---

## 6. Python SDK

This is Pharos's own library, so its behaviour is defined in [contracts.md](contracts.md) section 15. It covers only the functions that a developer wraps.

---

## 7. Claude apps for Enterprise

**Sources:** [inference hooks](https://platform.claude.com/docs/en/manage-claude/inference-hooks), [Compliance API](https://platform.claude.com/docs/en/manage-claude/compliance-api). Needs Claude Enterprise.

### Inference hooks: live checks

| Topic | Fact |
|---|---|
| Covers | claude.ai, Cowork, Claude Code, Claude in Chrome and others, through one hook |
| Events | `prompt`, `tool_call` (only when "Validate tool calls" is on) and `file` (beta) |
| Answer | Allow or deny only. No rewriting. `deny_reason` is at most 500 characters |
| Not sent | Claude's own replies |
| Time limit | 1 to 10,000 ms, default 5,000 |
| On failure | The admin chooses. The first saved default is allow |
| Trying it safely | It has a shadow mode |
| Signature | HMAC-SHA-256 in the headers `webhook-id`, `webhook-timestamp` and `webhook-signature`. Reject anything more than 5 minutes off |
| Address | Public HTTPS on port 443 with a public certificate |
| Who | The body names the person, their email and groups, the source app and the session |

### Compliance API: history

Reads activity afterwards through `GET /v1/compliance/activities`, up to 600 requests a minute. Conversation content is available only on Enterprise. It cannot stop anything.

---

## 8. Microsoft Copilot Studio

**Source:** [security webhooks](https://learn.microsoft.com/en-us/microsoft-copilot-studio/external-security-webhooks-interface-developers)

| Topic | Fact |
|---|---|
| Endpoints we provide | `POST /validate` and `POST /analyze-tool-execution?api-version=2025-05-01` |
| Request | `plannerContext`, `toolDefinition`, `inputValues`, `conversationMetadata` |
| Answer | `blockAction`, with optional `reasonCode`, `reason` and `diagnostics` |
| Time limit | Under 1 second. **A late answer counts as allow** |
| Login | Microsoft Entra bearer token |
| Unclear | The page uses both `previousToolsOutputs` and `previousToolOutputs` (F-11) |

---

## 9. GitHub Copilot and Cursor

| Topic | GitHub Copilot | Cursor |
|---|---|---|
| Source | [hooks](https://docs.github.com/en/copilot/reference/hooks-configuration) | [hooks](https://cursor.com/docs/hooks), which now redirects to docs.grok.com |
| Stops a tool | `preToolUse` | `preToolUse`, `beforeShellExecution`, `beforeMCPExecution`, `beforeReadFile` |
| Stops a prompt | No | `beforeSubmitPrompt`. Check the exact behaviour in M25 |
| Rewrites input | Yes, `modifiedArgs` | Check in M25 |
| On failure | Crash: stopped. Timeout or web error: allowed. **Summary** | Allowed, unless `failClosed` is true |
| Admin install | CLI only: `/etc/github-copilot/policy.d/*.json` or `C:\ProgramData\GitHub\Copilot\policy.d\*.json` | `C:\ProgramData\Cursor\hooks.json` on Windows, or from the cloud on team plans |
| Not covered | The cloud agent reads only `.github/hooks/*.json` in the repository | Check in M25 |

---

## 10. ChatGPT Enterprise

**Source:** [compliance platform](https://help.openai.com/en/articles/9261474-compliance-api-for-enterprise). Records are kept for 30 days, so they must be copied out continuously. The page describes no live blocking, so the level is `monitor_only`.

---

## 11. Agent libraries

### LangChain and LangGraph

**Source:** [custom middleware](https://docs.langchain.com/oss/python/langchain/middleware/custom). **Tested** on 23 December 2026 with `langchain` 1.5.2, `langgraph` 1.2.25 and Python 3.11, using a scripted model and a tool that creates a file. Newer versions are not tested yet.

| Topic | Fact |
|---|---|
| Stopping a tool | `wrap_tool_call` returns a `ToolMessage` and does not call the handler. The tool never started, also with two calls at once |
| `async` agents | They need `awrap_tool_call` as well. With only `wrap_tool_call`, the tool did not run and the agent stopped with `NotImplementedError` |
| The check crashes | The tool did not run, and the agent stopped with the error |
| Changing a call or its result | `request.override(tool_call=...)` changes the input. The returned message can be changed too |
| The person's message | `before_agent` can clean it, or end the run before the model is called |
| Asking a person | `interrupt()` pauses the agent, and the tool ran only after a yes. The developer's app must show the question. The check then runs a second time, so one action must not be recorded twice. When conversations were not saved with a checkpointer, the tool did not run |
| Order | **Pharos must be the last middleware in the list.** When it was first, another middleware changed the call after the check, and the changed call ran. The vendor's page advises putting critical middleware first |
| Session | `request.runtime.config["configurable"]["thread_id"]`. It is missing when the developer sets none |
| Graphs built by hand | `ToolNode` accepts `wrap_tool_call` and `awrap_tool_call`. Without them, nothing is checked |
| Not covered | Agents where the developer did not add it, and tools called directly from Python. Tools that the model's provider runs on its own servers are not covered either. That last point was read in the source of `create_agent`, not tested |

### OpenAI Agents SDK

| Library | Where Pharos connects | Not covered |
|---|---|---|
| [OpenAI Agents SDK](https://openai.github.io/openai-agents-python/guardrails/) | Tool input guardrails: allow, reject the content, or stop the run | Hosted tools, handoffs, and the built-in computer, shell and patch tools |

---

## 12. Facts still to find out

Answer each one before the code that needs it. Then update the section above, change the mark and delete the row.

| ID | Question | How to find out | Needed by |
|---|---|---|---|
| F-1 | Claude Code: does a hook's `deny` still hold in `bypassPermissions` and `auto` mode? | Run a blocked marker command in each mode | M5 |
| F-2 | Claude Code: is `session_id` inside a sub-agent the parent's? | Log both and compare | M5 |
| F-3 | Claude Code: does `systemMessage` work without a decision, and how does each mode treat `updatedInput` without one? | Test in every permission mode | M5 |
| F-4 | Claude Code: what happens when two hooks both return `updatedInput`? | Install two test hooks | M5 |
| F-5 | Claude Code: exact fields of `UserPromptSubmit`, its `attachments`, and `PreSkillShellCommand` | Read those parts of the hooks page in full | M5 |
| F-6 | Claude Code: do the desktop app and editor extensions run the same managed hooks as the terminal? | Install once, test in each | M5 |
| F-7 | Codex: what happens to the action when a local hook crashes, times out, exits with another code or prints bad JSON? | Test each case with a marker command | M6 |
| F-8 | Codex: does `permissionDecision` set to `allow` skip Codex's own approval? | Test with approvals switched on | M6 |
| F-9 | Codex: the patch format inside `apply_patch`, and how several hook answers combine | Read the schemas in the `openai/codex` repository | M6 |
| F-10 | Codex: where `requirements.toml` lives on each system, and which shell runs `command_windows` | Read the managed configuration page, then test | M6 |
| F-11 | Copilot Studio: `previousToolsOutputs` or `previousToolOutputs`? | Read the sample code or capture a real request | M24 |
