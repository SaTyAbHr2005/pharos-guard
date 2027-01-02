# Pharos Connector Facts

What each agent really lets an outside program see and stop. **Vendor field names, limits and failure behaviour may be used in code only if they are in this file with a mark and a source (D-015).**

## How to read this file

| Mark | Meaning | May code rely on it? |
|---|---|---|
| **Verified** | Read on the vendor's own page on the date shown | Yes, and cover it with a test |
| **Tested** | Seen in a real run. The version and date are written down | Yes |
| **Summary** | Seen only in a shortened copy of the page | No. Open the page first, then change the mark |
| **Unknown** | The page does not say | No. Test it, then record the result |

Everything below was read on **23 December 2026** and is **Verified** unless a line says otherwise. Sections 3 and 4 were read again on 24 December 2026. Sections 13 and 14 were read on 25 December 2026, section 7 on 28 December 2026, and GitHub Copilot on 30 December 2026. Tested facts are only in sections 3 and 4 and in the LangChain part of section 11.

Vendors change these formats often. Before starting a connector module, open its source page again and update this file first.

## 1. Connector list

| Connector ID | Agent | Module | How it connects | Expected level |
|---|---|---|---|---|
| `claude_code` | Claude Code | M5 | Command hook | `partly_protected`. `protected` only when an admin installed it, and after F-12 is answered |
| `codex` | OpenAI Codex | M6 | Command hook | `partly_protected` |
| `mcp_gateway` | Any agent that uses MCP | M7 | Gateway | `partly_protected` |
| `python_sdk` | Agents a company builds | M8 | Library | `partly_protected` |
| `langchain` | LangChain and LangGraph | M8 | Library | `partly_protected` |
| `claude_enterprise` | Claude apps for Enterprise | M23 | Web request from the vendor | `partly_protected` |
| `copilot_studio` | Microsoft Copilot Studio | M24 | Web request from the vendor | `partly_protected` |
| `github_copilot` | GitHub Copilot | M25 | Command hook | `partly_protected` |
| `grok_build` | Grok Build in the terminal | M25 | Command hook | `partly_protected` |
| `cursor` | Cursor, now the desktop app of Grok Build | M25 | Command hook | `partly_protected` |
| `chatgpt_logs` | ChatGPT Enterprise | M26 | Reads logs afterwards | `monitor_only` |
| `openai_agents` | OpenAI Agents SDK | M27 | Library | `partly_protected` |
| `browser` | AI chat websites | M28 | Browser extension | `partly_protected` |

Left out: Gemini CLI. Its own documentation says Antigravity CLI replaced it on 18 June 2026.

### Abilities of agents on a computer

Every `yes` for `claude_code`, `codex`, `github_copilot` and `grok_build` is Tested, unless a fact is named. The other columns come from the vendors' pages. **For `cursor`, nobody tried them in the app.**

| Ability | `claude_code` | `codex` | `mcp_gateway` | `python_sdk` | `langchain` | `github_copilot` | `grok_build` | `cursor` |
|---|---|---|---|---|---|---|---|---|
| `sees_prompt` | yes | yes | no | no | yes | yes | yes | yes |
| `can_block_prompt` | yes | yes | no | no | yes | yes | yes | yes |
| `can_block_tool_call` | yes | yes | yes | yes | yes | yes | yes | yes |
| `can_rewrite_tool_call` | yes | yes | yes | yes | yes | yes | yes | yes |
| `can_ask_user` | yes | no | no | no | yes, when the developer's program shows the question | yes, F-24 | yes | no |
| `sees_tool_result` | yes | yes | yes | yes | yes | yes | yes | yes |
| `can_rewrite_tool_result` | yes | no | yes | no, the value goes back to the developer's program | yes | yes | yes | no, only of MCP tools |
| `covers_all_tools` | yes, from v2.1.332 | no | no, only MCP tools | no, only wrapped functions | no, see section 11 | no | no, not in a folder that the person does not trust | no |
| `strict_on_failure` | yes, with `onFailure`, from v2.1.295 | yes, with `onFailure`, from 0.173.0 | yes | yes | yes | no, a hook that runs out of time lets the tool run | yes, with `onFailure`, in 1.0.122 | unknown, `failClosed` should do it (F-25) |
| `user_cannot_disable` | no. Unknown when installed by an admin (F-12) | no. Unknown when installed by an admin (F-13) | no | no | no | no. Unknown when installed by an admin (F-23) | no | no |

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

**Sources:** [hooks](https://code.claude.com/docs/en/hooks.md), [settings](https://code.claude.com/docs/en/settings.md), [settings reference](https://code.claude.com/docs/en/settings-reference.md), [managed settings](https://code.claude.com/docs/en/managed-settings.md), [headless use](https://code.claude.com/docs/en/headless.md), [environment variables](https://code.claude.com/docs/en/env-vars.md), [tools](https://code.claude.com/docs/en/tools-reference.md). All read on 24 December 2026.

**Tested** in this section means: seen in real sessions of version 2.1.357 in the terminal on Windows 11, on 24 December 2026. The captured messages are in `guard/internal/connectors/claudecode/testdata/`.

### Events Pharos uses

| Claude Code event | Pharos checkpoint | Can stop it? | Mark |
|---|---|---|---|
| `SessionStart` | `agent_startup` | No | Tested |
| `UserPromptSubmit` | `input` | Yes | Tested |
| `PreToolUse` | `pre_tool_call` | Yes | Tested |
| `PostToolUse` | `post_tool_call` | No, the tool already ran. The result can be replaced | Tested |
| `PostToolUseFailure` | `post_tool_call` with `is_error` true | No | Tested |
| `PreSkillShellCommand` (needs v2.1.332) | `pre_tool_call` | Yes. It cannot ask, change the command or see its output | Tested |
| `SessionEnd` | `agent_shutdown` | No | Tested |

`SessionStart` accepts only `command` and `mcp_tool` hooks, not `http`. This is one reason for D-017.

### Input

| Event | Fields |
|---|---|
| Every event | `session_id`, `prompt_id` (missing until the first message), `transcript_path`, `cwd`, `permission_mode` (not on every event), `hook_event_name`. Newer versions add `scratchpad_dir` (v2.1.257), `model` and `context_window` (v2.1.345). Inside a sub-agent also `agent_id` and `agent_type` |
| `PreToolUse` | `tool_name`, `tool_input`, `tool_use_id`. MCP tools also have `mcp_server` with `name` and `source` (v2.1.274) |
| `PostToolUse` | The same, plus `tool_response` and `duration_ms`. `tool_input` holds what really ran, also when a hook changed it (Tested) |
| `PostToolUseFailure` | `tool_name`, `tool_input`, `tool_use_id`, `error`, `is_interrupt`, `duration_ms` |
| `PreSkillShellCommand` | `tool_name` (`Bash` or `PowerShell`), `tool_input` with `command`, `tool_use_id`, `command_name`, `command_source`, `invoked_by`. No event follows when the command has run |
| `SessionStart` | `source`: `startup`, `resume`, `clear`, `compact` or `fork` |
| `SessionEnd` | `reason`: `clear`, `resume`, `logout`, `prompt_input_exit` or `other` |
| `UserPromptSubmit` | `prompt`, and `attachments` with `type` (`image` or `document`), `media_type` and `file_path`. Files named with `@` are not listed anywhere (Tested) |

- `permission_mode` is `default`, `plan`, `acceptEdits`, `auto`, `dontAsk` or `bypassPermissions`.
- No field has the version. The environment of a hook has `AI_AGENT`, for example `claude-code_2-1-357_harness` (Tested, not in the documentation). A project can set this variable too, so the version is only used to show a level and a notice, never to allow something.
- Project settings can set most environment variables for hooks, but not the home folder and `CLAUDE_CONFIG_DIR` (Tested). So a project cannot lead a hook to another Pharos folder.
- Paths for `Read`, `Write` and `Edit` arrive as absolute paths, with backslashes on Windows.
- A long output is cut and can then hold half a character. Its JSON is not valid Unicode.

**Sessions (Tested).** Inside a sub-agent, `session_id` is that of its parent. Resuming and continuing keep the `session_id`. A fork gets a new one, and no hook message names the old one. The conversation file does: near its start is a line with the type `derived-from`, and it is there from the first tool call on, but not yet at the start of the session or at the first message. This line is not in the documentation. A fork that is not saved never has it.

**MCP servers (Verified).** `mcp_server.source` says who set up a server: `user`, `local`, `project`, `managed`, `enterprise`, `plugin`, `claudeai`, `dynamic`, `sdk`, `agent`, and maybe more later. Anybody can give a server the name of another one, so trust depends on the source. Pharos uses the plain name only for `user`, `local`, `managed`, `enterprise` and `claudeai`. All others become `<source>:<name>`, for example `project:crm`, so the settings for `crm` do not fit them.

### Tools

| Claude Code tool | `tool.kind` | Input fields |
|---|---|---|
| `Bash`, `PowerShell` | `shell` | `command`, `description`, `timeout`, `run_in_background` |
| `Monitor` | `shell` with a `command`, otherwise `other` | `command` or `ws` |
| `Read` | `file_read` | `file_path`, `offset`, `limit` |
| `Glob`, `Grep` | `file_search` | `pattern`, `path`, and for `Grep` also `glob` and more |
| `Write` | `file_write` | `file_path`, `content` |
| `Edit` | `file_write` | `file_path`, `old_string`, `new_string`, `replace_all` |
| `NotebookEdit` | `file_write` | `notebook_path` and more ([Agent SDK reference](https://code.claude.com/docs/en/agent-sdk/typescript.md), because the hooks page does not list this tool) |
| `WebFetch` | `web_fetch` | `url`, `prompt` |
| `WebSearch` | `web_search` | `query`, `allowed_domains`, `blocked_domains` |
| `Agent`, `Workflow`, `REPL`, `SendMessage`, `CronCreate` | `sub_agent` | They start other work. Each tool call in it reaches the hooks by itself (Tested for `Agent`) |
| `mcp__<server>__<tool>` | `mcp_tool` | Whatever that server defines |
| Anything else | `other` | A tool on the harmless list counts as a harmless `read`. Every other one is unknown and needs approval |

The harmless list is `Harmless` in `message.go` of the connector: tools that talk to the person, keep notes for the agent or load instructions, such as `AskUserQuestion` and `TodoWrite`.

### Output

A hook answers on stdout with exit code 0. Exit code 2 blocks, and stderr becomes the reason.

| Verdict | Answer to `PreToolUse` | Mark |
|---|---|---|
| `allow` | Nothing. No output means the normal permission prompts still run. **Never send `allow`, because it skips those prompts** | Tested |
| `allow` with a notice | `systemMessage` only | Tested in every mode |
| `transform` | `updatedInput` with the **complete** new input, and no decision. The permission rules are then checked on the new input | Tested in every mode |
| `deny`, approver `self`, no `approval_id` | `permissionDecision` is `ask`. The question reaches the person, also in `bypassPermissions`. Where nobody can answer, Claude Code refuses | Tested, not in `dontAsk` and `plan` |
| `deny` | `permissionDecision` is `deny`. `permissionDecisionReason` goes to the agent, `systemMessage` goes to the person | Tested in every mode and in a sub-agent |
| `deny` with a cleaned version | The same. The cleaned version stands below the text for the person, never in the reason for the agent | Not tested in a real session |
| `deny` with an `approval_id`, also for `self` | `deny`, never `ask`: a yes in the terminal would run the action without the request on the server. The address of the request stands below the text for the person, before a cleaned version | Not tested in a real session |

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

- **Prompts** can be blocked but not rewritten: `decision` is `block`, with a `reason`. `suppressOriginalPrompt` inside `hookSpecificOutput` keeps the message from showing the secret again (Tested). The blocked prompt can still be stored on the person's disk.
- **Results** can be replaced with `updatedToolOutput`, which must keep the shape of that tool's normal output. It changes only what the agent sees (Tested for Bash and MCP tools). No policy uses this before M14.
- When several hooks answer, the strictest wins: `deny`, then `defer`, `ask`, `allow`.
- When two hooks send `updatedInput`, the slower one wins (Tested). So another hook can change a command after Pharos checked it. Pharos then sees in `PostToolUse` that something else ran, and tells the person.
- `systemMessage` and the other texts hold at most 10,000 characters.

### When the hook fails

**Tested:** a missing program, a crash with exit code 1 and a timeout let the action go ahead, unless `onFailure` is `block`. That setting needs v2.1.295. Exit code 2 always blocks.

**Tested, and easy to get wrong:** an answer that is cut off, such as `{"a": `, counts as plain text. The action goes ahead, also with `onFailure`. So `pharos-edge hook` makes its whole answer first and writes it in one piece.

The default time limit is 600 seconds, or 30 seconds for `UserPromptSubmit`. All `SessionEnd` hooks together get 1.5 seconds.

### Installing

`pharos-edge install claude_code` adds one entry for each event above. A real entry:

```json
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
```

- With `args`, the program is started directly without a shell. On Windows it must be a real `.exe`.
- For one person, it goes into `settings.json` in the folder `.claude` of the home folder, or in `CLAUDE_CONFIG_DIR`. A running session notices the change by itself.
- `disableAllHooks` in the settings of a person or a project switches these hooks off. So do the options `--bare` and `--safe-mode`. Pharos stops an agent that tries this, but not the person.
- The programs inside the VS Code extension (2.1.346) and the desktop app (2.1.355) obey the same hooks from a settings file (Tested by starting these programs directly).

For a company, `--scope managed` writes one file of its own, `managed-settings.d/pharos.json`, and never edits another team's settings.

| System | Managed settings folder |
|---|---|
| Windows | `C:\Program Files\ClaudeCode\` |
| macOS | `/Library/Application Support/ClaudeCode/` |
| Linux and WSL | `/etc/claude-code/` |

It holds the same hooks and three more settings:

| Setting | Why |
|---|---|
| `allowManagedHooksOnly` | No other hook can change a command after Pharos checked it |
| `requiredMinimumVersion`, `2.1.332` | Older versions do not start, because some of their commands never reach Pharos |
| `CLAUDE_CODE_DISABLE_FILE_MENTIONS` in `env` (v2.1.299) | A file named with `@` is then read with the `Read` tool, where Pharos sees it (Tested) |

- Personal settings cannot override managed settings, and `disableAllHooks` outside them does not reach managed hooks.
- When a company also sends settings from the Claude website or through its device management, Claude Code may use only those and skip this file. `managedSourcesBehavior` set to `merge` changes that. `/status` in Claude Code shows which source is used.
- **Not tested yet:** a managed installation on a real machine (F-12). Until then Pharos shows `partly_protected` for it, never `protected`.

### Known gaps

| Gap | What Pharos does |
|---|---|
| A file mentioned with `@` in a message is added without a tool call, so no hook sees it being read | Reads the mentions from the message and adds labels from their paths. The content is not checked for passwords. A managed installation closes this gap |
| The output of a command that ran while a skill loaded is never shown to a hook | The command itself is checked. When its output can come from anywhere, the session gets `untrusted_content` |
| When a person says no to a question, no event follows | The outcome stays empty |
| Other programs that Claude Code starts, such as the status line and other hooks, are not tool calls | Nothing. A managed installation stops other hooks |
| What a session did before Pharos was installed is unknown | Nothing. Start a new session after installing |
| Calls rejected as invalid fire no tool hook | Nothing to do, the tool did not run |
| A repeated or late answer cannot undo a tool that already ran | Decide before, never after |

---

## 4. OpenAI Codex

**Sources:** [hooks](https://learn.chatgpt.com/docs/hooks.md), [managed configuration](https://learn.chatgpt.com/docs/enterprise/managed-configuration.md), [configuration reference](https://learn.chatgpt.com/docs/config-file/config-reference.md), and the [source code of version 0.180.0](https://github.com/openai/codex/tree/rust-v0.180.0/codex-rs/hooks). All read on 24 December 2026.

- **Read in the source** in this section means: OpenAI's page does not say it, but the code of 0.180.0 does. It counts as Verified for that version only.
- **Tested** means: seen with the real program, version 0.180.0 on Windows 11, on 24 December 2026. In most tests a stand-in took the place of the model: a small local server that asks for fixed tool calls. It got the same description of tools as the model `gpt-6-luna`. Three sessions with the real `gpt-6-luna` gave the same picture. The captured messages are in `guard/internal/connectors/codex/testdata/`.

### Events Pharos uses

| Codex event | Pharos checkpoint | Can stop it? | Mark |
|---|---|---|---|
| `SessionStart` | `agent_startup` | No | Tested |
| `UserPromptSubmit` | `input` | Yes | Tested |
| `PreToolUse` | `pre_tool_call` | Yes | Tested |
| `PostToolUse`, also after a command that failed | `post_tool_call` | No. The result can be replaced with a text | Tested |
| `SessionEnd` | `agent_shutdown` | No | Tested |

Only `command` and `mcp_tool` hooks run. `SessionEnd` has a 1 second limit by default and 3 at most, and does not fire for sub-agents. It can come late: up to 30 minutes after a conversation was last used.

### Input

| Event | Fields |
|---|---|
| Every event | `session_id`, `transcript_path` (can be null), `cwd`, `hook_event_name`, `model` |
| `SessionStart`, `UserPromptSubmit`, `PreToolUse`, `PostToolUse` | Also `permission_mode`: `default`, `acceptEdits`, `plan`, `dontAsk` or `bypassPermissions` |
| `UserPromptSubmit`, `PreToolUse`, `PostToolUse` | Also `turn_id` |
| `UserPromptSubmit` | `prompt` |
| `PreToolUse` | `tool_name`, `tool_use_id`, `tool_input`. Inside a sub-agent also `agent_id` and `agent_type` (Tested). Read in the source: sometimes also `workspace_cwd`, `workspace_roots`, `parent_tool_use_id`, `tool_target_is_remote` and `review_only` |
| `PostToolUse` | `tool_name`, `tool_use_id`, `tool_input`, `tool_response`. `tool_input` holds what really ran |
| `SessionStart` | `source`: `startup`, `resume`, `clear`, `compact` or `fork` |
| `SessionEnd` | `reason`, always `other` |

- `tool_response` of a shell command is only its output. **Nothing says if the command failed** (Tested), so the outcome is `unknown`. A patch starts its answer with `Exit code: `, and an MCP tool can say `isError`.
- A file that a message names with `@` is not added to the message (Tested with `codex exec`, not in the window of Codex). The model reads it with a tool.
- `cwd` is the folder of the command, also when the model chose another one (Tested).

**Sessions (Tested).** Hooks inside a sub-agent carry the parent's `session_id`. Resuming keeps the `session_id`. A fork gets a new one. The first line of the conversation file has the type `session_meta`. It holds `cli_version` and, in a fork, `forked_from_id`, and it is there from the start of the session on. OpenAI says that this file is not a stable interface. Without it, Pharos does not know the version and treats a fork as a copy of an unknown conversation.

### Tools

Newer models write a small program that calls the tools ("code mode"). The hooks see each tool call in it, but not the program itself (Tested).

| Codex tool | `tool.kind` | Input |
|---|---|---|
| `Bash` | `shell` | `command`. **It is not always Bash**, see below |
| `apply_patch` | `file_write` | `command` holds the patch, see below |
| `view_image` | `file_read` | `path` |
| `mcp__<server>__<tool>` | `mcp_tool` | The tool's arguments. Nothing says who set up the server, so its name becomes `unknown:<server>` |
| `spawn_agent` and messages to other agents | `sub_agent` | Their arguments. The commands of a sub-agent reach the hooks by themselves (Tested) |
| Anything else | `other` | As for Claude Code: a harmless list, and all others need approval |

Codex writes the group of a tool in front of its name without a sign between them, such as `collaborationspawn_agent` or `multi_agent_v1spawn_agent`. The group depends on the model (Tested).

**Shells on Windows (Tested).** The model can choose PowerShell, `cmd` or Bash for each command, and PowerShell is the default. The hook calls all of them `Bash` and does not say which one runs. The same text can do different things in them. So Pharos reads a command as PowerShell and makes sure that nothing else runs it:

- Every command gets a wrapper: `if($true){`, a line break, the command, a line break and `}`. PowerShell runs it as before. Bash, `sh` and `cmd` refuse the whole text because of the first line. 70 attempts to run something in another shell in spite of it all failed.
- No command is simple enough to go without it. `cmd` first looks in the current folder, so a `git.cmd` in a downloaded project would run instead of `git`.
- When the model really wanted Bash or `cmd` on Windows, the command fails with a syntax error, and nothing runs (Tested).
- Codex sees the wrapped command, also in its own questions to the person. The person's own rules for the start of a command, such as `git status`, may no longer fit it (not tested).
- On Linux and macOS, Pharos reads a command as Bash. A model that chooses PowerShell there is not noticed.

**Typing into a running program (Tested).** The tool `write_stdin` types into a program that already runs, and no hook sees it. So a shell or an interpreter that waits for input, such as `python -i` or `bash` alone, counts as an unknown action and is stopped. Other programs that read commands from the keyboard, such as database clients, are not covered.

**The patch** starts with `*** Begin Patch` and ends with `*** End Patch`. Each file has one of these lines, with the path after the colon (read in the source, Tested):

| Line | Effect |
|---|---|
| `*** Add File: ` | `write` |
| `*** Update File: ` | `write`. A line `*** Move to: ` can follow, which is a `delete` of the old path and a `write` to the new one |
| `*** Delete File: ` | `delete` |

Codex accepts extra spaces around these lines, so the reader accepts them too. A path is taken as it is: `~` and `$HOME` are names of folders (read in the source). When a shell command contains a patch in a here-document, Codex handles the patch by itself. First comes a message for `Bash`, then one for `apply_patch` (Tested).

### Output

| Verdict | Answer to `PreToolUse` | Mark |
|---|---|---|
| `allow` | Nothing. For a shell command on Windows, the wrapped command as `updatedInput` | Tested |
| `allow` with a notice | `systemMessage`. `codex exec` does not show it | Tested |
| `transform` | `updatedInput` together with `permissionDecision` set to `allow`. Codex refuses any other form. **This `allow` grants nothing:** Codex's own question still comes, with the changed command | Tested |
| `deny`, approver `self` | Deny. **Never send `ask`: Codex marks the hook as failed and lets the tool run** | Tested |
| `deny` | The same `hookSpecificOutput` as for Claude Code. The reason must not be empty. It holds the text for the person as well, because not every kind of session shows `systemMessage` | Tested |
| `deny` with a cleaned version | The same. The cleaned version is only in `systemMessage` | Not tested in a real session |
| `deny` with an `approval_id` | The same. The address of the request stands below the text for the person, in `systemMessage` and in the reason. The agent may read it, because the page needs the sign-in of a person | Not tested in a real session |

- To block a prompt, send `decision` as `block` with a `reason` (Tested).
- After a tool ran, `decision` as `block` replaces the result with the reason (Tested). A partial rewrite of a result is not supported.
- When several hooks answer, one `deny` is enough. When several change the input, the last one to finish wins (read in the source). So T-4 applies here too.

### When the hook fails

All **Tested** with and without `onFailure` set to `block`. OpenAI's page does not mention this setting. It is in the code since version 0.173.0.

| The hook | Without it | With it |
|---|---|---|
| cannot be started | The command runs | Blocked |
| ends with exit code 1 | The command runs | Blocked |
| ends with exit code 2 and a text on stderr | Blocked | Blocked |
| ends with exit code 2 and no text | The command runs | Blocked |
| runs out of time | The command runs | Blocked |
| prints JSON that is cut off | The command runs | Blocked |
| prints other text | The command runs | **The command runs** |

The default time limit is 600 seconds.

### Installing

- `pharos-edge install codex` changes `hooks.json` in `CODEX_HOME`, or in the folder `.codex` of the home folder.
- **The person must trust it.** A new or changed hook does not run until the person has reviewed it with `/hooks`, and Codex skips it without a word (Tested). The installer says so, and `pharos-edge status` says when no message has come.
- Codex starts the command through a shell. On Windows this is PowerShell (Tested). On Linux and macOS it is the person's own shell with `-c` (read in the source).
- **A quoted path alone does nothing in PowerShell (Tested).** `"C:\...\pharos-edge.exe" hook codex` only prints a text, and Codex takes that for success, also with `onFailure`. The installer writes a path without special signs as it is, and any other one as `& '...'`.
- `hooks = false` under `[features]` in `config.toml` switches all of them off. **A project that the person trusts can do that too** (Tested), and so can the options `--disable hooks` and `-c`. Pharos stops an agent that tries this, but not the person.
- Starting PowerShell takes most of the time of each hook ([numbers](benchmarks/hook.md)).

- Codex reads the file `.env` in its folder and gives it to the hooks (read in the source). So Pharos protects this file, and it asks the system for the home folder and not the environment.

For everybody on a machine, `--scope managed` changes the `hooks.json` of the system. On Windows, everybody may make folders in `C:\ProgramData`. So Pharos makes the folder with rights for administrators only, and refuses one that others can change. Codex trusts it without a question (Verified, not tested, F-13).

| System | File |
|---|---|
| Windows | `C:\ProgramData\OpenAI\Codex\hooks.json` |
| Linux and macOS | `/etc/codex/hooks.json` |

A company that also wants to stop people from switching hooks off adds this to `requirements.toml` in the same folder. Pharos does not write that file, because it belongs to the whole company:

```toml
allow_managed_hooks_only = true

[features]
hooks = true
```

Tasks that run in OpenAI's cloud ignore all `command` hooks.

### Known gaps

| Gap | What Pharos does |
|---|---|
| Hosted tools such as web search, direct calls from MCP Apps and some special tools do not reach hooks | Nothing. That is why `covers_all_tools` is `no` |
| Text that the model types into a running program | Stops shells and interpreters that wait for input. Nothing for others |
| Codex cannot ask the person from a hook | An action that only needs the person's own yes is stopped |
| The outcome of a shell command | The event says `unknown` |
| Startup files of the shell run before each command of the model | A change to a PowerShell profile is blocked (policy `persist.powershell_profile`). For other shells, writing to one is only recorded as `change_persistence` |
| Pictures and files that a person attaches to a message | Nothing, the hook does not name them |

OpenAI's own page says to treat hooks as a guardrail and not as a complete boundary.

---

## 5. MCP gateway

**Sources:** version 2026-07-28 of the [changelog](https://modelcontextprotocol.io/specification/2026-07-28/changelog.md), [tools](https://modelcontextprotocol.io/specification/2026-07-28/server/tools.md), [Streamable HTTP](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http.md), [versioning](https://modelcontextprotocol.io/specification/2026-07-28/basic/versioning.md), [authorization](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization.md) and [security practices](https://modelcontextprotocol.io/docs/2026-07-28/tutorials/security/security_best_practices.md), and the [Go SDK](https://github.com/modelcontextprotocol/go-sdk). All read on 24 December 2026.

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
| Old local servers | They answer an unknown first request with any error, or not at all. So a client tries `server/discover` and falls back after an error or some time |
| Requests by a server | Removed in 2026-07-28. A server answers with `resultType` `input_required` instead |
| Tool names | 1 to 128 of the signs `A-Z a-z 0-9 _ - .` |
| List of tools | It must not differ between connections. It can differ between logins |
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

**Sessions**

- The agent starts `pharos-edge mcp` over stdio. **One gateway process is one session.** This solves the missing session ID. If an agent keeps one process for several conversations, labels last longer than needed, which is the safe direction.
- Over HTTP, calls with the same agent token belong to one session until 30 minutes pass without a request. Each agent has its own connections to the servers.
- The gateway asks the running edge for every verdict, through the local API. If the edge does not answer, it uses the same risk rule as the hook command.

**Tools**

- Tools are shown as `<server>__<tool>`. The gateway shows tools only. Prompts and resources of a server are not passed on.
- The agent gets the name, title, description, both formats and the hints of a tool. A hash of all of these is stored when a server is used for the first time.
- **A tool that a known server changes or adds is hidden** until the person accepts it with `pharos-edge mcp accept`. The command shows the new text first, and stores exactly what it showed.
- A tool is also hidden when its name has signs that the MCP page does not list, when a server lists the name twice, when its description is larger than 64 KiB, or when the SDK refuses its format. A server can have at most 1,000 tools, and 8 MiB of them together.
- A server can say as often as it wants that its tools changed. The gateway looks again at most every 5 seconds.
- The first list with a tool in it counts as the first use. An empty one may only mean that the server is slow or waits for a login.
- What a tool does comes from the settings ([contracts.md](contracts.md#12-policy-bundle)), never from the server's hints. A tool without settings is stopped, because nobody can be asked here.

**Calls**

- A refused call never reaches the server. The agent gets `isError` with the `agent_note` and the text for the person. A cleaned version is a second text with the MCP mark `audience: ["user"]`. Which agents follow this mark was not checked, so an agent may read it. If it then sends the cleaned version, Pharos checks that like every call.
- When the action waits for an approval on the server, the address of the request is a text of its own, before the cleaned version. It is marked for both sides, the person and the agent, because the agent has to tell the person.
- Only the name and the arguments go to the server. The agent's token, its `_meta` and its name stay here.
- The answer of a server, also an error, is checked before the agent sees it. Secrets are replaced (policy `result.no_secrets`). An answer that cannot be checked, for example because it is larger than 1 MiB, is held back.
- Pictures, sound and other binary data pass, but nobody looks into them. Binary data that is really text, such as an SVG picture or a settings file, is checked and cleaned like a text.
- When Pharos changed something, the answer has one more text that says so.
- A server cannot ask the person or the model for something (elicitation, sampling and roots). The gateway does not offer that, so no server can use it to trick a person.

**Servers**

- A local server gets a short list of harmless environment variables, such as `PATH`, and what `gateway.json` names. It never gets the whole environment of the agent.
- It starts in the person's home folder and not in the folder of the agent. Otherwise a downloaded project could bring its own copy of the server, for example in `node_modules`. The home folder comes from the system, because a project can change the environment of the agent. A command that is found inside the folder of the agent is refused.
- A web server needs `https`. Plain `http` works only for this machine. A redirect to another place is refused by the SDK, and the login is sent to the address in `gateway.json` only.
- When a server stops, the next call starts it again, and its tools are compared with the accepted ones before that call runs. A call that was lost is not repeated, because it may have done its work.
- A server that hangs does not slow down calls to the others.
- What a server says about an error is never written to the log, because it can hold a login. `pharos-edge mcp list` shows it, without secrets.

**Agents over HTTP**

- `pharos-edge mcp --http` listens on `127.0.0.1` only. It accepts only tokens that `pharos-edge mcp token` made, and Pharos keeps only their hash.
- Every request with an `Origin` header gets 403, because no web page has any business here. So does an unexpected `Host`.

### Go SDK

Module [`github.com/modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk), version 1.9.1 of 7 December 2026. It supports versions 2024-11-05 to 2026-07-28 and needs Go 1.25 or newer. New code is Apache-2.0 and older code is MIT. Read in its source on 24 December 2026:

- A client first tries `server/discover` and then falls back to `initialize`. It waits as long as its caller does, so the gateway sets the time limit.
- A server answers both styles in one process.
- `AddTool` stops the whole program when a tool's format is wrong. So the gateway catches that and hides the tool.

---

## 6. Python SDK

This is Pharos's own library, so its behaviour is defined in [contracts.md](contracts.md) section 15. It covers only the functions that a developer wraps.

---

## 7. Claude apps for Enterprise

**Sources**, all read on 28 December 2026: [overview](https://platform.claude.com/docs/en/manage-claude/inference-hooks), [endpoint](https://platform.claude.com/docs/en/manage-claude/inference-hooks-endpoint), [file checks](https://platform.claude.com/docs/en/manage-claude/inference-hooks-file-checks), [settings](https://platform.claude.com/docs/en/manage-claude/inference-hooks-configuration), and the [Compliance API](https://platform.claude.com/docs/en/manage-claude/compliance-api). Everything here is **Verified** and nothing is Tested, because there was no Claude Enterprise account (Q-4). The connector ID is `claude_enterprise`.

### Inference hooks: live checks

| Topic | Fact |
|---|---|
| Covers | claude.ai, Cowork, Claude Code, Claude for Microsoft 365, Claude Tag, Claude in Chrome and others, through one hook for the whole company. Not the API of the Claude Platform |
| Request | `POST` to the address that an Owner typed in, with `Content-Type: application/json` and `User-Agent: anthropic-dlp/1`. The path is free. Up to 16 own headers can be added. The body is never compressed |
| Address | Public HTTPS on port 443, IPv4, a public certificate, no redirect. Tunnel services are blocked |
| Size | Up to 64 MiB. In practice under about 10 MB without files. A 413 is a failure like any other |
| Events | The field `type`: `prompt` before each model call, `tool_call` before tools run (when "Validate tool calls" is on), `file` before an upload is stored (beta, when "Check files" is on) |
| Test | "Test connection" and the check after a failure send a `prompt` with `source.application` = `config-test` |
| Answer | HTTP 200 and `{ "action": "allow" }` or `{ "action": "deny", "deny_reason", "reference_id" }`. `deny_reason` has at most 500 characters and the person reads it. `reference_id` has at most 50 characters from `[A-Za-z0-9._:/-]` and nobody but the company's admins sees it. The answer has at most 64 KiB |
| Not possible | Changing or cleaning a text, asking the person, or allowing only some tool calls of one request |
| Not sent | Claude's own answers before they are shown, system prompts, tool definitions, hidden reasoning, pictures and other raw bytes in prompts. Some tools of claude.ai itself are left out of `tool_call` |
| Time limit | 1 to 10,000 ms for the whole exchange. 5,000 at first, and 10,000 for files. One more try after 100 ms, only when the connection failed, with the same `webhook-id` and signature |
| On failure | Anything but a 200 with a right answer is a failure, never a deny. The admin chooses: block or allow. The first saved choice is allow |
| Many failures | A circuit breaker stops all checks. After 3 minutes the vendor asks again with a test prompt, about once a minute |
| Trying it safely | Shadow mode sends everything and stops nothing. The request does not say that it is on |
| Sender | `160.79.104.0/21` and `153.61.216.0/21`. They carry other traffic as well, so they never replace the signature |

**Signature** ([Standard Webhooks](https://www.standardwebhooks.com/)): `webhook-id` (the same as `request_id` in the body), `webhook-timestamp` (Unix seconds) and `webhook-signature`, one or more `v1,<base64>` with a space between. Each is an HMAC-SHA-256 over `{id}.{timestamp}.{raw body}`. The key is what follows `whsec_`, in standard base64. One right signature is enough. More than 5 minutes off is refused. After a new secret was made, requests with the old one can still come for about a minute.

**Fields of every request**

| Field | Fact |
|---|---|
| `request_id` | A text. New for each request |
| `tenant_id` | The company at the vendor. A text or null |
| `actor` | `{ "type": "user", "id", "email_address", "groups" }`. The last three can be null. `id` stays the same for an account. `groups` is a list of `{ "name" }`, and null or missing means that nobody knows them. A new `type` guarantees nothing else |
| `source` | `application` such as `claude-ai`, `claude-code`, `cowork`, and `client`: `mobile`, `desktop`, `web`, `cli`, `ide` or null. **The app says this about itself, so nothing may rest on it** |
| `session_id` | The conversation. A text or null. For Claude Code the program of the person names it |
| `model`, `metadata` | A text or null, and an empty object for later |

**`prompt`** has `messages`: the **whole** conversation up to now, `{ "role", "content" }` with role `user` or `assistant`. A tool result has the role `user`. A message that was denied is sent again with every later one.

| Block `type` | Fields |
|---|---|
| `text` | `text` |
| `tool_use` | `id`, `tool_name`, `input`, and `tool_info` only in a `tool_call` |
| `tool_result` | `content` (a text), `is_error`, `tool_name`, `tool_use_id`. Several can have the same `tool_use_id` |
| `attachment` | `file_name`, `media_type`, `size_bytes`, `text` |

Every field except `type`, `text`, `content` and `is_error` can be null. A block with an unknown type has to be ignored. A result can also come in a `text` block of a `user` message, in Claude Code and Cowork.

**`tool_call`** has only the last `assistant` message, with one `tool_use` block for each call. One answer counts for all of them. `tool_info` says who runs the tool:

| Field | Fact |
|---|---|
| `type` | `platform` (the Claude API runs it), `application` (the app at the vendor), `third_party` (an MCP server or connector) or `client` (everything else). New values can come |
| `tool_type` | The versioned type of a tool that the vendor defines, such as `web_search_20250305`. It has to be compared as a whole |
| `toolset_name` | A name for the server. Anybody can choose it |
| `origin`, `verified_origin` | Scheme, host and port of the server. Only with `true` has the vendor itself connected there |

The names and inputs of the tools of each app are **not** part of the format. Types that the [tool reference](https://platform.claude.com/docs/en/agents-and-tools/tool-use/tool-reference) names: `web_search_20260318`, `web_search_20260209`, `web_search_20250305`; `web_fetch_20260318`, `web_fetch_20260309`, `web_fetch_20260209`, `web_fetch_20250910`; `code_execution_20260521`, `code_execution_20260120`, `code_execution_20250825`, `code_execution_20250522`; `bash_20250124`; `text_editor_20250728`, `text_editor_20250124`; `memory_20250818`; `tool_search_tool_regex_20251119`, `tool_search_tool_bm25_20251119`; `computer_toolset_20260801`, `computer_20251124`, `computer_20250124`; `browser_toolset_20260801`; `advisor_20260301`; `wait_20261101`.

**`file`** has `file` and no `messages`: `file_name`, `media_type`, `size_bytes` (or null), `sensitivity_labels` and `content`.

| Part | Fact |
|---|---|
| `sensitivity_labels.type` | `found` with 0 to 16 `labels`, `unreadable`, `not_applicable` or `not_checked`. A new value counts as `not_checked` |
| A label | `{ "type": "mip", "label_id", "entra_tenant_id" }`. `label_id` is a GUID in small letters. It is only a text in the file, so whoever edits the file can change it |
| `content` | `{ "type": "base64", "data" }` when "Send file content" is on, otherwise `{ "type": "not_sent", "reason" }` |
| Covers | Files attached in chats and projects of claude.ai. Not Claude Code, Cowork, Claude Tag, Chrome, and not a text file that the app reads itself |

**A new `type` has to be answered with allow**, otherwise the vendor counts a failure.

### Compliance API: history

`https://api.anthropic.com/v1/compliance/...` with the headers `x-api-key` and `anthropic-version: 2026-10-21`. It can stop nothing. The key needs `read:compliance_activities` and `read:compliance_user_data`. **Such a key can read every conversation of the company.**

| Endpoint | Fact |
|---|---|
| `GET /activities` | Newest first. `limit` up to 5,000, `activity_types[]`, `created_at.gte` and so on. `before_id` = the last `first_id` gives what is newer. `has_more` says when to stop. Ready after about a minute, and the same one can come twice |
| `GET /apps/chats` | With `order_by=updated_at` the oldest change first. `after_id` = the last `last_id`. A chat comes again when it has changed. `deleted_at` means that there is no content |
| `GET /apps/chats/{id}/messages` | The chat and `chat_messages`: `id`, `role`, `created_at`, `content` with `text`, `tool_use` (`id`, `name`, `input`) and `tool_result` (`tool_use_id`), and `files` with `filename`. A chat has `user` with `id` and `email_address`, or null. `limit` up to 1,000, `after_id` and `has_more`. `input` of a `tool_use` is a text with JSON |
| `GET /apps/sessions/local` | Newest first, `limit` up to 500, `updated_at.gte`, `page` = `next_page` until it is null. A session has `id`, `user.id`, `user.email_address`, `product_surface`, `created_at`, `updated_at` |
| `GET /apps/sessions/local/{id}/messages` | `data` with `id`, `role`, `created_at`, `provenance` and `content`. Here `input` of a `tool_use` is a **text** with JSON, and not JSON at all when `truncated` is true. `tool_result` has `name`, `is_error` and a list of texts. `page` tokens end after 24 hours. `provenance.type` can be `content_unavailable` or `synthetic_marker`: a note of the vendor and no message. With `client_asserted`, nobody has checked who wrote it |
| `GET /apps/sessions/remote`, `.../remote/{id}/messages` | Sessions in the vendor's cloud. `user` is null for a session of an agent. `order_by=updated_at` and `updated_at.gte` find new activity, and each run has to start 2 hours before the last one |
| Limit | 600 requests a minute for the whole company, shared by all its keys. A 429 has `retry-after` |
| Again or not | 429, 502, 503, 504 and 529 later. 500 only when `x-should-retry` is not `false`. 400, 401, 403 and 404 never |
| Cut | Each input and each text of an answer of a tool ends after 10,000 bytes, in a chat after 10,000 characters. `tool_use_input_max_bytes` and `tool_result_max_bytes` = -1 give up to about 1 MiB. For a chat the names end with `_max_chars`, and -1 has no limit. A cut block has `truncated` |
| How far back | For remote sessions, the first `updated_at.gte` has to be in the last 30 days |
| Left out | Hidden reasoning, pictures, system prompts, content that the company's retention removed |

Activities that say something about the hook. All have `id`, `created_at`, `actor` and `surface`:

| `type` | Says |
|---|---|
| `inference_hooks_circuit_breaker_tripped` | All checks stopped. `fail_mode` is `fail_open` or `fail_closed` |
| `inference_hooks_request_failed_open` | A request went through without an answer. One activity for each |
| `inference_hooks_request_denied` | `event`, `request_id`, `reference_id`, `conversation_id` |
| `inference_hooks_config_updated`, `inference_hooks_config_deleted`, `inference_hooks_signing_secret_generated` | Somebody changed the hook |

### Pharos design

- One address for each company: `https://<server>/claude-enterprise/<company ID>`. See [contracts.md](contracts.md#claude-apps-for-enterprise).
- **Abilities:** `sees_prompt`, `can_block_prompt`, `can_block_tool_call`, `sees_tool_result` and `user_cannot_disable` are `yes`. `can_rewrite_tool_call`, `can_ask_user`, `can_rewrite_tool_result` and `covers_all_tools` are `no`. `strict_on_failure` is `unknown`, because the admin chooses it at the vendor. So the level is `partly_protected`.
- A tool result is checked before Claude reads it, because it comes with the next `prompt`.
- The name of an MCP server counts only when the vendor itself has connected to it. Its name is then the host, such as `mcp.crm.example.com`. Otherwise `unverified:` stands before it.
- Claude Code can be covered twice, by its own hook on the computer and by this one. Both decide, and the stricter one wins. It then has two sessions in Pharos.

---

## 8. Microsoft Copilot Studio

**Sources**, all read on 29 December 2026: [the interface](https://learn.microsoft.com/en-us/microsoft-copilot-studio/external-security-webhooks-interface-developers), [the setup](https://learn.microsoft.com/en-us/microsoft-copilot-studio/external-security-provider) (marked as a preview), [claims of a token](https://learn.microsoft.com/en-us/entra/identity-platform/access-token-claims-reference), [checking a token](https://learn.microsoft.com/en-us/entra/identity-platform/access-tokens), [checking its claims](https://learn.microsoft.com/en-us/entra/identity-platform/claims-validation), and the public key service itself. Everything here is **Verified** and nothing is Tested, because there was no account (Q-4). The connector ID is `copilot_studio`.

### What the vendor does

| Topic | Fact |
|---|---|
| Asks | Each time the agent wants to run a tool. Only agents with generative orchestration ask. Classic agents never do |
| Endpoints we provide | `POST {base}/validate` when an admin saves the setup, and `POST {base}/analyze-tool-execution`. Both have `?api-version=2025-05-01`. A new version must not be refused |
| Headers | `Authorization: Bearer`, and `x-ms-correlation-id`, a GUID to follow a request |
| Time limit | Less than 1,000 ms |
| No answer in time, or an error | The admin chooses under "Set error behavior". The first choice is **allow** |
| After a block | The agent stops at once and tells the user that the message is blocked. If the user sees `reason` is not written there (F-22) |
| Set up | For each environment by hand. There is no setting for the whole company, so a new environment is not covered |

**Answer:** HTTP 200 with `blockAction` (true or false), and when wanted `reasonCode` (a whole number of our own), `reason` (a text) and `diagnostics` (a text that holds JSON). `/validate` answers `{ "isSuccessful": true, "status": "OK" }`. An error is another HTTP status with `errorCode`, `message`, `httpStatus` and `diagnostics`.

**The request**

| Field | Fact |
|---|---|
| `plannerContext.userMessage` | The message that started this. Required |
| `plannerContext.thought` | Why the agent chose the tool |
| `plannerContext.chatHistory` | **Recent** messages: `id`, `role` such as `user` and `assistant`, `content`, `timestamp` |
| `plannerContext.previousToolOutputs` | **Recent** answers of tools: `toolId`, `toolName`, `outputs`, `timestamp`. An output has `name`, `description`, `type`, `value`. The table of the page calls the list `previousToolsOutputs`, and the example has `outputs` as one object and not as a list. **Pharos reads both names and both forms** |
| `toolDefinition` | `id`, `type` such as `PrebuiltToolDefinition`, `name`, `description`, `inputParameters`, `outputParameters`. The person who builds the agent writes the name and the description |
| `inputValues` | An object with the input |
| `conversationMetadata` | `agent` (`id`, `tenantId`, `environmentId`, `version`, `isPublished`), `user` (`id` is the object ID in Entra, `tenantId`; both can be missing), `trigger`, `conversationId`, `planId`, `planStepId`, `parentAgentComponentId` |

There is no signature over the body and no ID that counts only once. TLS and the token are all.

### The token

Microsoft Entra gives it to an app that the company registers itself. The app has no secret, only a federated credential that names our address.

| Check | Fact |
|---|---|
| Signature | RS256, with a key from `https://login.microsoftonline.com/{tenant}/discovery/v2.0/keys`, chosen by `kid`. A key has an `issuer`, which has to fit, with `{tenantid}` replaced by the tenant. Keys change, and once in 24 hours is a good time to look |
| `iss` | `https://login.microsoftonline.com/{tenant}/v2.0` in version 2.0 and `https://sts.windows.net/{tenant}/` in version 1.0. Both were read from the public metadata |
| `tid` | The tenant |
| `aud` | Version 2.0: the client ID of our API. Version 1.0: that or its URI. The page asks for the base URL without a path as the scope, such as `https://pharos.example.com` |
| `azp` or `appid` | The app that asks, in version 2.0 or 1.0. The company says which one may |
| `idtyp`, `scp` | `idtyp` is `app` for an app that acts by itself, when the token has it. `scp` is only in a token of a user |
| `exp`, `nbf` | When it counts |

Which version comes and which of these claims it has was not seen (F-21).

### Pharos design

- The base address is `https://<server>/copilot-studio/<company ID>`. See [contracts.md](contracts.md#copilot-studio).
- **Abilities:** `can_block_tool_call`, `sees_tool_result` and `user_cannot_disable` are `yes`. `can_block_prompt`, `can_rewrite_tool_call`, `can_ask_user`, `can_rewrite_tool_result` and `covers_all_tools` are `no`. `sees_prompt` is `yes`, but only when a tool follows. `strict_on_failure` is `unknown`, because the admin chooses it at the vendor. So the level is `partly_protected`.
- The messages and answers of tools have reached the model before Pharos sees them. A block keeps the agent from acting on them.

---

## 9. GitHub Copilot and Cursor

### GitHub Copilot

**Sources:** [hooks](https://docs.github.com/en/copilot/reference/hooks-configuration), [commands and tools](https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-command-reference), [the settings folder](https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-config-dir-reference), [the change log](https://github.com/github/copilot-cli/blob/main/changelog.md) and [VS Code's page about hooks](https://code.visualstudio.com/docs/agent-customization/hooks). All read on 30 December 2026.

**Tested** in this section means: seen with the real program, Copilot CLI 1.0.129 on Windows 11, on 30 December 2026. A stand-in took the place of the model, and `COPILOT_OFFLINE` was on. So there was no account and no real model. The captured messages are in `guard/internal/connectors/githubcopilot/testdata/`.

**Which Copilot.** The connector is for Copilot CLI. GitHub says that agent sessions in VS Code with the "Copilot" harness read the same folder of hooks. That was not tried (F-24). VS Code's own "Local" sessions, code completion and Copilot in the cloud are not covered. The cloud reads only `.github/hooks/*.json` in the repository.

#### Events Pharos uses

| Copilot event | Pharos checkpoint | Can stop it? | Mark |
|---|---|---|---|
| `sessionStart` | `agent_startup` | No | Tested |
| `userPromptSubmitted` | `input` | Yes, see below | Tested |
| `preToolUse` | `pre_tool_call` | Yes | Tested |
| `postToolUse`, also after a command with another exit code than 0 | `post_tool_call` | No. The result can be replaced | Tested |
| `postToolUseFailure` | `post_tool_call` | No | Tested |
| `sessionEnd` | `agent_shutdown` | No | Tested |
| `subagentStart` | None. It only says to which session a sub-agent belongs | No | Tested. The page says that `general-purpose` does not send it, but it does |

**The spelling of the event chooses the form of the message.** Names such as `preToolUse` give the fields below and the real name of a tool. Names such as `PreToolUse` give other fields and call PowerShell `Bash`. So Pharos uses the first ones.

#### Input

| Event | Fields |
|---|---|
| Every event | `sessionId`, `timestamp`, `cwd`. In a sub-agent also `agentId`, `agentType` and `parentAgentId` |
| `sessionStart` | `source`: `startup`, `resume` or `new`. `initialPrompt` |
| `userPromptSubmitted` | `prompt` |
| `preToolUse` | `toolName`, `toolArgs`. `toolCallId` is not on the page (Tested) |
| `postToolUse` | The same, and `toolResult` with `resultType` and `textResultForLlm` |
| `postToolUseFailure` | The same, and `error` |
| `sessionEnd` | `reason` |

- **No field names the event** (Tested). Pharos tells them apart by the fields that only one of them has.
- The version is only in the variable `COPILOT_CLI_BINARY_VERSION` of the hook (Tested, not on the page).
- The result of a shell command ends with a line such as `<shellId: 0 completed with exit code 3>` (Tested).
- A file that a message names with `@` is only listed, without its content (Tested). The model reads it with a tool.

**Sessions (Tested).** A sub-agent has a `sessionId` of its own, equal to its `agentId`, and `parentAgentId` is who started it. For a sub-agent of the main agent, that is the main session. Sub-agents can start more of them, and then these fields do not name the main session. `subagentStart` does, at every depth: `transcriptPath` is a file in a folder with the ID of the main session. So Pharos remembers this for each sub-agent when it starts, and counts everything to the main session (D-085). A sub-agent whose start Pharos did not see counts to its parent, when that one has a folder in `session-state`. Otherwise its tools are stopped. `userPromptSubmitted` also comes for the task of a sub-agent. No person wrote it, so Pharos leaves it out.

#### Tools

| Copilot tool | `tool.kind` | Input |
|---|---|---|
| `powershell`, `bash` | `shell` | `command`, and more fields such as `mode` |
| `view` | `file_read` | `path` |
| `create`, `edit` | `file_write` | `path` |
| `apply_patch`, for GPT models in place of the two above | `file_write` | The patch as plain text, in the same form as for Codex |
| `grep` or `rg`, `glob` | `file_search` | `pattern`, `glob`, and `paths`: a text or a list |
| `web_fetch` | `web_fetch` | `url`. The input was not seen, because it needs a network. Another form counts as unreadable |
| `task`, `write_agent` | `sub_agent` | Their arguments. The calls of a sub-agent reach the hooks by themselves (Tested) |
| `<server>-<tool>` | `mcp_tool` | The tool's arguments. Nothing says where the name of the server ends or who set it up. So the server is `unknown:`, and the tool keeps the whole name |
| Anything else | `other` | As for Claude Code: a harmless list, and all others need approval |

- The tools of Copilot itself have no `-` in their names, and an MCP tool always has one (Tested).
- `sql` works on a small database of the session. It refuses `ATTACH`, `VACUUM INTO` and `load_extension`, and has no functions for files (Tested), so it cannot reach one. `session_store_sql` reads earlier conversations, so it is not on the harmless list.
- `write_bash` and `write_powershell` type into a running program. They reach the hook and need approval.

#### Output

| Verdict | Answer to `preToolUse` | Mark |
|---|---|---|
| `allow` | Nothing. Copilot's own question still comes | Tested |
| `allow` with a notice | A line with `type` set to `progress`. Sessions with `-p` do not show it | Tested |
| `transform` | `modifiedArgs` alone. Copilot's own question still comes | Tested |
| `deny` | `permissionDecision` set to `deny`, `permissionDecisionReason`, and exit code 2 | Tested |
| `deny`, approver `self`, without an `approval_id` | `permissionDecision` set to `ask`. Where nobody can answer, it is a no: with `-p`, autopilot, `--yolo`, `COPILOT_ALLOW_ALL`, `--assisted-approval`, and next to a hook that allows everything | The no is Tested. The question itself is Verified (F-24) |

- **A `progress` line next to a decision cancels the decision, and the tool runs** (Tested with `exec`, on one line or two, before or after it). The page calls this pattern safe. So Pharos prints it only when there is no decision.
- **Exit code 2 denies whatever is printed**, and the printed reason still reaches the agent (Tested).
- The person sees the reason as well. So a cleaned version is never in it, because the agent would get it too.
- To block a message, send `decision` as `block` with a `reason` to `userPromptSubmitted`. The model then never gets it, also later in the same conversation (Tested). **GitHub's page says that this output is dropped, but the change log of 1.0.115 says that hooks block messages.** The text of a blocked message stays in Copilot's own files on the computer (Tested).
- When several hooks change the input, the last one wins (Tested). So T-4 applies here too.

#### When the hook fails

| The `preToolUse` hook | The tool | Mark |
|---|---|---|
| cannot be started, or may not start because of `COPILOT_ALLOW_PROCESS_SPAWN` | Stopped | Tested |
| ends with exit code 1 or 2 | Stopped | Tested |
| **runs out of time** | **Runs**, after Copilot's own question. Also for hooks of an administrator | Tested |
| **prints cut off JSON or other text** | **Runs**, the same | Tested |

A failing hook never stops a message, also not with exit code 2. So Pharos prints a `block` as well when it cannot read a message, for example because it is too large. Pharos itself needs 5 seconds at most, and the limit in the file is 60. Only a computer that stands still for a minute gets there.

#### Installing

- `pharos-edge install github_copilot` writes a file of its own, `hooks/pharos.json` in `COPILOT_HOME` or in the folder `.copilot` of the home folder. No other file changes. When somebody adds another hook to this file, Pharos neither changes nor deletes it.
- With `COPILOT_HOME`, the edge has to be started with the same value. Otherwise it does not know which folder to protect.
- `exec` starts Pharos directly. No shell reads the path (Tested).
- For everybody on a machine, `--scope managed` writes `pharos.json` into the folder below. Its place does not depend on the environment (Tested). Whether it works was not tried, because it needs administrator rights (F-23).

| System | Folder |
|---|---|
| Windows | `C:\ProgramData\GitHub\Copilot\policy.d` |
| Linux and macOS | `/etc/github-copilot/policy.d` |

#### Known gaps

| Gap | What Pharos does |
|---|---|
| **A repository that the person trusts can switch the hooks off** with `disableAllHooks` in `.github/copilot/settings.json`, `.github/copilot/settings.local.json` or `.claude/settings.json` (Tested) | Stops an agent that writes these files. Nothing against a downloaded repository. GitHub says that hooks of an administrator still run |
| A person can switch single hooks off in Copilot, or start it with another `COPILOT_HOME` or `--config-dir` (Tested) | Stops an agent that does so. Nothing against the person |
| When the session sandbox is on, hooks of a person run inside it (Verified). Then Pharos may not be reachable | The hook counts as one without the edge |
| MCP servers are not known by name | A tool needs a description under the server `unknown:` |
| Pictures and files that a person attaches | Nothing, the hook does not name them |

### Cursor, now Grok Build

cursor.com says "Cursor is now Grok Build", and its pages lead to docs.grok.com. **These are two programs with different hooks:**

| | Desktop app, the old Cursor | Terminal program `grok` |
|---|---|---|
| Source | [hooks of the desktop app](https://docs.grok.com/build/agents-window/hooks) | [hooks of the terminal](https://docs.grok.com/build/features/hooks), [settings](https://docs.grok.com/build/settings/reference), [enterprise](https://docs.grok.com/build/enterprise) |
| Hook files | `hooks.json` in `.cursor`, in the home folder or in a project | `*.json` in `.grok/hooks`, in the home folder or in a project |
| Connector | `cursor`. **Built from the vendor's page, and never tried in the app**, because that needs an account | `grok_build`. It takes an own model, so no account is needed |

All pages were read in full on 30 December 2026.

#### The desktop app

**Verified** on the vendor's pages about [hooks](https://docs.grok.com/build/agents-window/hooks) and [hooks of other tools](https://docs.grok.com/build/agents-window/reference/third-party-hooks), read on 30 December 2026 and 1 January 2027. The terminal program can run hooks in the format of the app (`cursor_hook_entries`). What was seen there is marked Imitated. It is no proof for the app.

| Topic | Fact | Mark |
|---|---|---|
| Messages | `conversation_id`, `generation_id`, `hook_event_name`, `cursor_version`, `workspace_roots`, `tool_name`, `tool_input`, `tool_use_id`. Also `user_email`, which Pharos never reads | Verified, Imitated |
| Before a tool | `preToolUse` comes before every tool. `permission` with `deny` stops it, and `updated_input` changes the input. `ask` has no effect, so Pharos says no where it would ask | Verified. Imitated for commands |
| Names of tools | `Shell`, `Read`, `Write`, `Grep`, `Delete`, `Task`, `MCP:<tool>`. Before an MCP tool runs, nobody says which server it belongs to | Verified |
| Fields of tools | `Shell` has `command` and `working_directory`. For the others the page names none. Pharos reads `file_path`, and stops a call in which it finds no path | Verified, Imitated |
| Messages of a person | `beforeSubmitPrompt` stops one with `continue` set to `false`. Files that the person attached are in `attachments` | Verified, Imitated |
| Results | `tool_output` is a text with JSON in it. A hook can only change those of MCP tools | Verified |
| Sub-agents | `subagentStart` names one in `subagent_id`, and its parent in `parent_conversation_id`. In the imitation, the sub-agent then has its ID as `conversation_id` | Verified, Imitated |
| A failing hook | With `failClosed`, a crash, a timeout, an exit code and an empty answer stop the action. Without it, only broken JSON and exit code 2 do | Verified, Imitated |
| Commands of hooks | On Windows, PowerShell starts them | Verified |
| Hooks of Claude Code | **The app runs them too, unless somebody switches that off** | Verified |

**What Pharos does with it**

- It answers every message with one JSON object, because silence is a failure. When there is nothing to say, that is `{}`. It never says `allow`, because no page tells if that skips the app's own question.
- A message that comes through the hook for Claude Code gets its answer from this connector. When the app also has its own hook of Pharos, both answer, and the edge counts the event once (D-086).
- It puts commands on Windows into the same wrapper as for Codex, because nobody says which shell runs them.
- `pharos-edge install cursor` adds hooks to `hooks.json` in `.cursor` of the home folder. Other hooks in this file stay as they are. `--scope managed` uses `C:\ProgramData\Cursor`, `/etc/cursor` or `/Library/Application Support/Cursor`.

**Known gaps:** PowerShell stands between the app and Pharos on Windows, and could turn letters such as é into a question mark (F-25). When a sub-agent does not use its `subagent_id` as `conversation_id`, it counts as a session of its own (F-25). Hooks of a person do not run for agents in the cloud (Verified). Inline completions read files, and Pharos does not check that. The name of an MCP server is unknown, so its tools need a description under the server `unknown:`.

**The test in the app (F-25).** It needs a free account, and about 15 minutes:

1. Install the app, sign in, and run `pharos-edge install cursor`.
2. Ask the agent to run `echo hello`. It has to work, and `pharos-edge events` has to show it with the connector `cursor`.
3. Send a message with a made-up password in it, such as `my password=` and a word. It has to be stopped.
4. Ask the agent to read a file, to write one, to search for a word, to delete a file, and to let a sub-agent do something. None of it may be stopped as `base.unreadable`, except the deleting.
5. Ask for `echo héllo`. The answer has to show the same letters.
6. Mark a folder as confidential in `settings.json`. Let a sub-agent read a file in it, and then ask the main agent to send something outside. That has to be stopped.
7. Close the folder, so that no project is open, and ask for a command. `pharos-edge events` has to show it as `PowerShell` on Windows.
8. Stop Pharos, and ask for a command. It has to be stopped.

#### The terminal program

**Tested** with version 1.0.122 on Windows 11, on 30 December 2026 and 1 January 2027, with a stand-in for the model, without an account and without the internet. The program also writes its own guide to the disk, in `~/.grok/docs/user-guide`. Its chapter `10-hooks.md` was read, and facts from there are marked Verified.

**Messages (Tested)**

| Topic | Fact |
|---|---|
| Fields | `hook_event_name`, `session_id`, `cwd`, `timestamp`, `permission_mode`. For tools also `tool_name`, `tool_input`, `tool_use_id`, and afterwards `tool_response` or `error`. The same fields come a second time in the spelling `toolName`. None of them names the version |
| Long inputs | Above 128 KiB, long texts are cut and `toolInputTruncated` is `true`. A command and the input of an MCP tool are never cut. Pharos stops a cut call |
| Results | The output of some tools is a list of bytes. Pharos turns it into text, or nobody would find a password in it |
| Commands | `run_terminal_command` and `monitor`. On Windows, PowerShell runs them, or Git Bash with `GROK_SHELL=bash`. The message does not say which one. So Pharos puts each command into the same wrapper as for Codex, and Git Bash refuses it |
| MCP tools | `<server>__<tool>`, with the arguments in `tool_input.tool_input`. When the agent keeps them in a file, they still come in full. There is never a second `__` in a name (Verified). Nothing says who set the server up |
| Other tools | `read_file` has the path in `target_file`, and `list_dir` in `target_directory`. `write`, `search_replace`, `grep`, `web_fetch`, `spawn_subagent` |
| Sub-agents | They have a `session_id` of their own and an `agent_type`. `SubagentStart` names one in `agent_id`, with the `session_id` of the agent that started it. It ends before the first tool of the sub-agent |
| Copies of a session | A new `session_id`. The file `summary.json` next to the conversation has the old one in `parent_session_id` |

**Files named with `@` (Tested).** The program adds their content to a message without a tool call. **It does the same in the task that an agent writes for a sub-agent.** So Pharos reads such a task as reading these files.

**Answers (Tested).** The form of Claude Code works: `deny`, `ask` and `updatedInput`, which needs no decision next to it. With `-p`, an `ask` is a no. An empty answer leaves the program's own question in place. `UserPromptSubmit` stops a message with `block`, and the model never got it. After a tool, `updatedToolOutput` replaces what the model reads.

| The `PreToolUse` hook | Without `onFailure` | With `"onFailure": "block"` |
|---|---|---|
| answers `deny`, or ends with exit code 2 | Stopped | Stopped |
| ends with exit code 1 | **Runs** | Stopped |
| runs out of time | **Runs** | Stopped |
| cannot be started | Not tried | Stopped |
| prints cut off JSON | Not tried | Stopped |
| prints other text or nothing | Not tried | **Runs** |

**It also runs the hooks in the settings of Claude Code (Tested)**, one after the other, until one says no. Both get the same message with the same `timestamp`.

- Pharos sees from the message that it comes from Grok Build, and answers as the connector `grok_build`. Before that, it stopped every tool, because nobody knew their names.
- When both hooks are installed, the edge gives the second one the same answer (D-086).
- With only the hooks for Claude Code, **sub-agents are stopped**, because nothing says where they belong. `pharos-edge install grok_build` solves that.

The hooks of Codex are not read (Verified). Those of the desktop app are read only with `GROK_CURSOR_HOOK_ENTRIES=1` or a setting (Tested).

**Installing.** `pharos-edge install grok_build` writes `hooks/pharos.json` in `GROK_HOME` or in `.grok` of the home folder. With `args` in it, no shell reads the path of Pharos (Tested).

**Known gaps**

| Gap | What Pharos does |
|---|---|
| **In a folder that the person has not trusted in Grok Build, no hook of the person runs** (Verified). With `-p` they do run (Tested) | Says so after installing |
| A person can switch single hooks off with `/hooks` (Verified) | `status` then shows that nothing is installed. Stops an agent that writes this file |
| There is no installation for everybody on a machine. On Linux and macOS, `/etc/grok/requirements.toml` can hold hooks that nobody switches off (Verified). On Windows there is no such file (Verified) | Nothing yet. An administrator can add the lines by hand |
| Another hook of the person can change a command after Pharos has read it (Verified) | The edge compares the command afterwards and warns |
| Git Bash as the shell | Every command is refused |
| `workflow`, scheduled tasks and tools for pictures and videos | Stopped, because Pharos does not know what they do |

---

## 10. ChatGPT Enterprise

**Sources**, all read on 2 January 2027: the [public reference](https://chatgpt.com/public/admin/api-reference) in version 2.5.56, the [help page](https://help.openai.com/en/articles/9261474-compliance-api-for-enterprise), the [guide for admins](https://learn.chatgpt.com/docs/enterprise/compliance-api) and the vendor's own [download script](https://developers.openai.com/downloads/compliance-api/download_compliance_files.sh). Everything here is **Verified** and nothing is Tested, because there was no ChatGPT Enterprise account (Q-4). The connector ID is `chatgpt_logs`.

**The level is `monitor_only`.** These pages describe files with records and nothing that could stop an action. The guide also names hooks that an admin can set up for some agents in the cloud. What they can do was not looked at (F-27).

| Topic | Fact |
|---|---|
| Who gets it | Workspaces of ChatGPT Enterprise and Edu |
| Key | An Admin key, sent as `Authorization: Bearer`. A key can have the right to read each kind by itself: `chatgpt.enterprise.compliance_logs_platform.conversation_message.read`, and the same with `app_log` and `codex_log` |
| List | `GET https://api.chatgpt.com/v1/compliance/workspaces/{workspace}/logs` with `event_type`, `after`, `before` and `limit` (1 to 100). Sorted by `end_time`. The answer has `data`, `has_more` and `last_end_time`, and each file has `id`, `event_type`, `end_time`, `file_name`, `file_size` and `file_sha256` |
| `after` | Files whose `end_time` is strictly later. Two files with the same time at the border of a page would be lost, so Pharos goes back one second |
| File | `GET .../logs/{id}` answers 307 with an address at another host, which counts for a short time. **The key must not go there** |
| Content | One JSON object in each line. A file holds about 10 minutes and normally at most 15 MB |
| Time | 99 of 100 records are in a file within 30 minutes. A late one can be in a later file |
| Twice | A record can come more than once. `event_id` stays the same. A message comes again, with the same `message.id`, when something about it changes |
| How long | 30 days. Nobody can ask for older ones, except by writing to the vendor's support |
| Who | `actor` with `type`. `ACCOUNT_USER` has `user_id` and `user_email`. An `AGENT` can name the person in `agent_runtime.delegator` |
| Too many requests | 429, with `Retry-After` in seconds. No number is named |

**What Pharos reads**

| Kind | Becomes |
|---|---|
| `CONVERSATION_MESSAGE` of a person | A message, with the names of its files. What is in a file is not in the records |
| The same of the model | Only its `tools_used`, each as one action with an unknown effect. The answer itself is not kept, as with every other agent |
| `APP_LOG` | One action for each use of an app. The request and the answer have no ID in common, so an answer belongs to the oldest open request to the same app in the conversation. When a file ends between the two, they are two steps |
| `CODEX_LOG`: `PROMPT_SENT`, `TOOL_CALL_COMPLETED`, `TOOL_CALL_FAILED`, `APP_MCP_CALL` and `APP_MCP_RESULT` | Messages and actions, when the company switches it on. What Codex did on a computer with Pharos is then there twice |

The name of an app is only a name (D-079), so its server is `unverified:` and the name. A company can describe it in `mcp_tools`.

**Known gaps**

- Chats that a person has locked are in the records too, and so in Pharos.
- Agent traces, and the kinds about settings and sign-ins, are not read.
- Nobody looks for orders in the answers of apps, because that takes seconds for each text and nothing could be stopped.
- Which names the tools in `CODEX_LOG` have is not written down, so their effect is unknown.

---

## 11. Agent libraries

### LangChain and LangGraph

**Source:** [custom middleware](https://docs.langchain.com/oss/python/langchain/middleware/custom). **Tested** on 23 December 2026 with `langchain` 1.5.2, `langgraph` 1.2.25 and Python 3.11, using a scripted model and a tool that creates a file. On 24 December 2026 the tests of the Python kit also passed on GitHub with `langchain` 1.7.1, `langgraph` 1.3.6 and `langgraph-prebuilt` 1.2.0, on Windows and Linux. Each push repeats them with the newest version.

| Topic | Fact |
|---|---|
| Stopping a tool | `wrap_tool_call` returns a `ToolMessage` and does not call the handler. The tool never started, also with two calls at once |
| `async` agents | They need `awrap_tool_call` as well. With only `wrap_tool_call`, the tool did not run and the agent stopped with `NotImplementedError` |
| The check crashes | The tool did not run, and the agent stopped with the error |
| Changing a call or its result | `request.override(tool_call=...)` changes the input. The returned message can be changed too |
| The person's message | `before_agent` can clean it, or end the run before the model is called |
| Asking a person | `interrupt()` pauses the agent, and the tool ran only after a yes. The developer's app must show the question. The check then runs a second time, for the same tool call ID. In a graph built by hand, several calls share one node, and LangGraph gives the answers out in the order of the questions, so an answer must name its action. When conversations were not saved with a checkpointer, the tool did not run |
| Order | **Pharos must be the last middleware in the list.** When it was first, another middleware changed the call after the check, and the changed call ran. The vendor's page advises putting critical middleware first |
| Finding a wrong order | A middleware does not see the others. But the function that it gets to run the tool is the one of `ToolNode` itself only for the last middleware (read in the source of `langgraph-prebuilt` 1.1.3) |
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
| F-12 | Claude Code: do managed hooks also run with `--bare` and `--safe-mode`, in the desktop app and in VS Code? Can a person without admin rights avoid them? | Install once as an administrator and try each | A level of `protected` |
| F-13 | Codex: does the system-wide `hooks.json` run without a question, and can a person without admin rights avoid it? | Install once as an administrator and try | A level above `partly_protected` cannot be reached for Codex, so only the facts |
| F-14 | Windows: does the entry in the Run key start the edge at a real sign-in, does the window close, and does Windows 11 delay it? | `pharos-edge autostart on` on a test machine, sign out and in, `pharos-edge status` | Saying in the README that it works |
| F-15 | macOS: does the launch agent start it, also for a program that is not signed? | The same on a Mac | The same |
| F-16 | Linux: does the unit start it on a desktop with systemd, and does it end when the person signs out? | The same on Linux | The same |
| F-17 | Slack: do the messages, the dialog and the buttons work in a real workspace? Is an address in a `plain_text` clickable? | [chat.md](chat.md) with a free workspace, and a server that Slack can reach | Saying in the README that it works |
| F-18 | Teams: what does a workflow answer, and does the card look right? | [chat.md](chat.md) with a work account of Microsoft 365 | The same |
| F-19 | Claude apps for Enterprise: is the `session_id` of a request the ID of the chat or session in the Compliance API? | Compare one conversation in both, with a real account | Joining a live session with its history. Until then they are two |
| F-20 | Claude apps for Enterprise: which `tool_name`, `tool_info` and inputs do claude.ai and Cowork really send? | A real account in shadow mode, and the names in the dashboard | Effects for these tools without a line in the settings |
| F-21 | Copilot Studio: is the token of version 1.0 or 2.0, and does it have `idtyp`? | A real environment, and the log of the listener, which says why a token was refused | A shorter list of what is accepted |
| F-22 | Copilot Studio: does the user see `reason`? | A real environment and a blocked tool | Promising that people read why something was stopped |
| F-23 | GitHub Copilot: do hooks in `policy.d` run, also in a repository with `disableAllHooks`, and can a person without admin rights avoid them? | Install once as an administrator and try | A level above `partly_protected` cannot be reached, so only the facts |
| F-24 | GitHub Copilot: does it all hold with a real account and model, in VS Code, and when the person answers the question of a hook? | A free account, one session in the terminal and one in VS Code | Saying in the README that VS Code is covered |
| F-25 | Desktop app of Grok Build, the old Cursor: does the connector work in it? What are the fields of its tools, does it accept `{}`, and which shell runs commands on Windows? | A free account and the test in section 9 | Trusting `cursor` |
| F-26 | ChatGPT Enterprise: do the records look like the reference says? Is a message of ChatGPT Work in `CONVERSATION_MESSAGE` and also in `CODEX_LOG`? Which values does `tools_used` have? | A real workspace, and the names in the dashboard | Saying in the README that it works |
| F-27 | ChatGPT Enterprise: can the hooks for cloud agents stop an action, and for which agents? | The vendor's page about them, then a real workspace | A level above `monitor_only` |

## 13. Chat services

Slack and Microsoft Teams are no agents. Pharos sends messages about approvals there (M19). Every line was read on **25 December 2026** and is **Verified**, unless it says otherwise.

**Not tested with the real service.** There was no Slack or Teams account. The code was tested with a simulator that answers as these pages say.

### Slack: sending

| Topic | Fact | Source |
|---|---|---|
| Calling a method | `POST https://slack.com/api/<method>` with `Content-type: application/json` and `Authorization: Bearer <token>`. The answer is JSON with `ok`. When `ok` is false, `error` has a short code | [Web API](https://docs.slack.dev/apis/web-api/) |
| `chat.postMessage` | Needs `channel` and the scope `chat:write`. It answers `channel` and `ts`, which together name the message. With `blocks`, `text` is only for notifications. Errors include `channel_not_found`, `not_in_channel`, `is_archived`, `invalid_auth`, `account_inactive` and `token_revoked` | [chat.postMessage](https://docs.slack.dev/reference/methods/chat.postMessage/) |
| `chat.update` | Needs `channel` as an ID, `ts` and the scope `chat:write`. Only the app's own messages. Errors include `message_not_found`, `cant_update_message` and `edit_window_closed`. Without `parse` it is set back to `client` | [chat.update](https://docs.slack.dev/reference/methods/chat.update/) |
| No previews of links | `unfurl_links` and `unfurl_media` both `false` | [Unfurling](https://docs.slack.dev/messaging/unfurling-links-in-messages/) |
| No markup | `&`, `<` and `>` are control characters in text objects and have to be written as `&amp;`, `&lt;` and `&gt;`. Mentions such as `<!channel>` and links need them. A text object of the type `plain_text` shows the text as written. For the top-level `text`, `mrkdwn: false` and `parse: "none"` switch markup and links off | [Formatting](https://docs.slack.dev/messaging/formatting-message-text/), [text object](https://docs.slack.dev/reference/block-kit/composition-objects/text-object/) |
| Links in `plain_text` | **Unknown.** The page does not say whether the app of Slack still makes a written address clickable | See F-17 |
| Sizes | 50 blocks in a message, 100 in a dialog. A text object has 1 to 3000 characters. An `actions` block has 25 elements | [Blocks](https://docs.slack.dev/reference/block-kit/blocks/), [actions](https://docs.slack.dev/reference/block-kit/blocks/actions-block/) |
| Button | `text` (75 characters, `plain_text`), `action_id` (255), `value` (2000), `url` (3000), `style` `primary` or `danger`. A press on a button with `url` is sent to the app too, and needs an answer | [Button](https://docs.slack.dev/reference/block-kit/block-elements/button-element/) |
| Limits | One message in a second for each channel. `chat.update` about 50 in a minute, `views.open` about 100. Too many get status 429 with `Retry-After` in seconds. A limit counts for one method in one workspace | [Rate limits](https://docs.slack.dev/apis/web-api/rate-limits/) |

### Slack: a press on a button

| Topic | Fact | Source |
|---|---|---|
| Form | `POST` with `application/x-www-form-urlencoded`. The field `payload` holds JSON, and its `type` says what happened | [Handling interaction](https://docs.slack.dev/interactivity/handling-user-interaction/) |
| Signature | `X-Slack-Signature` is `v0=` and the hexadecimal HMAC-SHA256 of `v0:<timestamp>:<raw body>`, with the signing secret as the key. `X-Slack-Request-Timestamp` may be at most five minutes away. The page has an example with values, and a test uses it | [Verifying requests](https://docs.slack.dev/authentication/verifying-requests-from-slack/) |
| Time | Status 200 within 3 seconds, otherwise the person sees an error | Handling interaction |
| `block_actions` | `team.id`, `user.id`, `user.username`, `user.team_id`, `trigger_id`, `response_url`, and `actions` with `action_id` and `value`. `team` is null for an app that was installed for a whole organisation, so Pharos refuses those | [block_actions](https://docs.slack.dev/reference/interaction-payloads/block_actions-payload/) |
| `response_url` | Takes 5 answers in 30 minutes. `response_type: "ephemeral"` is seen only by the person who pressed. `replace_original: "true"` changes the message, `"false"` keeps it. The host in the examples is `hooks.slack.com`. Slack for the government of the USA uses another one, which Pharos refuses | Handling interaction |
| `views.open` | Opens a dialog with `trigger_id`, which works once and for 3 seconds. No scope is needed | [views.open](https://docs.slack.dev/reference/methods/views.open/) |
| Dialog | `type: "modal"`, `title` and `submit` (24 characters each), `callback_id`, `blocks`. An `input` block has `block_id`, `label` and `element` | [Modal views](https://docs.slack.dev/reference/views/modal-views/), [input](https://docs.slack.dev/reference/block-kit/blocks/input-block/) |
| `view_submission` | `team.id`, `user.id`, `user.username`, `view.callback_id`, and the text in `view.state.values.<block_id>.<action_id>.value` | [View payloads](https://docs.slack.dev/reference/interaction-payloads/view-interactions-payload/) |
| Answer to a dialog | Within 3 seconds: `response_action` `errors` with `errors` by `block_id`, or `update` with a new `view` | [Modals](https://docs.slack.dev/surfaces/modals/) |

### Microsoft Teams

| Topic | Fact | Source |
|---|---|---|
| What there is | The Office 365 connectors were retired in May 2026. The Workflows app replaced them. A workflow with the trigger "When a Teams webhook request is received" has an address that takes a `POST` | [Incoming webhook](https://learn.microsoft.com/en-us/microsoftteams/platform/webhooks-and-connectors/how-to/add-incoming-webhook) |
| Form | `type` is `message`. `attachments` has `contentType` `application/vnd.microsoft.card.adaptive`, `contentUrl` null and the card in `content` | [Teams connector](https://learn.microsoft.com/en-us/connectors/teams/) |
| Who may send | With the setting "Anyone", the request must have no token. The other two settings need one, and Pharos does not support them | Teams connector |
| The address is a secret | The address of a Logic Apps workflow holds a signature in `sig`, and who has it can start the workflow. The page is about Azure Logic Apps, not about Teams. Pharos treats every address as a secret | [Callable workflows](https://learn.microsoft.com/en-us/azure/logic-apps/logic-apps-http-endpoint) |
| Buttons | `Action.OpenUrl` with `title` and `url` works. `Action.Submit` does not | [Sending cards](https://learn.microsoft.com/en-us/microsoftteams/platform/webhooks-and-connectors/how-to/connectors-using), [Action.OpenUrl](https://learn.microsoft.com/en-us/adaptive-cards/schema-explorer/action-open-url) |
| No markup | A `TextBlock` reads Markdown, also links. A `RichTextBlock` with a `TextRun` does not, from card version 1.2. Both fill in dates such as `{{DATE(...)}}` | [Text features](https://learn.microsoft.com/en-us/adaptive-cards/authoring-cards/text-features), [RichTextBlock](https://learn.microsoft.com/en-us/adaptive-cards/schema-explorer/rich-text-block) |
| Size | 28 KB for a message | Incoming webhook |
| Limits | More than four requests in a second are slowed down. The page advises growing pauses | Incoming webhook |
| Answer | A Logic Apps workflow without a "Response" action answers 202 right away. So 202 says that the workflow started, not that somebody sees the card. That the workflows of Teams do the same is **not written on the pages that were read** | Callable workflows, F-18 |
| Errors with status 200 | The old connectors could answer 200 with "Microsoft Teams endpoint returned HTTP error 429" in the text. Pharos counts this as an error | Sending cards |
| Changing a message | No page that was read says how. So a card stays as it is after a decision | |

## 14. Object store

No agent either. Evidence is kept in a store that speaks S3 (M20, D-065). Every line was read on **25 December 2026** and is **Verified**, unless it says otherwise. The code is `server/src/pharos_server/objects.py`.

**Tested on 25 December 2026** with SeaweedFS 4.59 in the container of `deploy/compose.yaml`: `server/tests/live/test_live_evidence.py`. No other store was tried.

### S3: signing a request

Source: [Signature calculations for the Authorization header](https://docs.aws.amazon.com/AmazonS3/latest/developerguide/sig-v4-header-based-auth.html).

| Topic | Fact |
|---|---|
| Canonical request | Method, URI, query, headers, signed headers and payload hash, with a line break between them. Each header is `name:value` and a line break, so an empty line follows the last one |
| URI and query | Every byte is encoded except `A-Z a-z 0-9 - . _ ~`, with upper-case `%1A`. `/` stays in the name of an object only. The path is not normalised. Query names are sorted after encoding, and one without a value gets `name=` |
| Headers | Lower-case names, sorted, values without spaces at the ends. `host` and all `x-amz-*` have to be signed. Signing all headers is advised |
| Payload hash | `x-amz-content-sha256` is required: the SHA-256 of the body in hexadecimal, of an empty text when there is no body. `UNSIGNED-PAYLOAD` is possible, and Pharos does not use it |
| String to sign | `AWS4-HMAC-SHA256`, the time as `20130524T000000Z`, the scope `<date>/<region>/s3/aws4_request` and the SHA-256 of the canonical request, with line breaks between them |
| Key | HMAC-SHA256 four times: `AWS4` and the secret with the date, then the region, then `s3`, then `aws4_request` |
| Header | `AWS4-HMAC-SHA256 Credential=<key>/<scope>,SignedHeaders=<a;b>,Signature=<hexadecimal>` |
| Examples | Four, with all values: GET and PUT of an object, GET of the lifecycle, and a list. A test uses all four |
| Deleting | [DeleteObject](https://docs.aws.amazon.com/AmazonS3/latest/API/API_DeleteObject.html) answers 204 |

### SeaweedFS 4.59

"Source" means the source code at the tag [4.59](https://github.com/seaweedfs/seaweedfs/tree/4.59).

| Topic | Fact | Where |
|---|---|---|
| Image | `chrislusf/seaweedfs:4.59`, index `sha256:99e4fa17c0e5e449e75faa67957a6216b4c342f9c5ab868474c25d5f028c3aef`. Released on 21 December 2026 | Docker Hub, [release](https://github.com/seaweedfs/seaweedfs/releases/tag/4.59) |
| One container | `server -s3` starts master, volume server, filer and S3 together, with the data in `/data` | [Wiki](https://github.com/seaweedfs/seaweedfs/wiki/Amazon-S3-API), `docker/entrypoint.sh` |
| User | Started as root, the image changes to the user `seaweed` (1000). Started as another user, it skips that step | `docker/entrypoint.sh` |
| Addresses | `-ip.bind` is for all parts, and `-s3.ip.bind` only for S3. So with 127.0.0.1 for the first, master, volume server and filer listen inside of the container only | Source, `weed/command/server.go` |
| Ports of S3 | 8333. The Iceberg (8181) and Lance (9101) ports are off with `-s3.port.iceberg=0` and `-s3.port.lance=0` | The same |
| The gRPC port of S3 | 10000 more than the S3 port, so 18333. It uses the address of S3. **No setting was found that switches it off or gives it an address of its own** | Source, `weed/command/s3.go` |
| Access key | `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` make one key with all rights, when there is no other configuration. Without any key, everybody may do everything | [Wiki](https://github.com/seaweedfs/seaweedfs/wiki/S3-Credentials) |
| Admin secret | `WEED_JWT_FILER_SIGNING_KEY` stands for `jwt.filer_signing.key` | Source, `scaffold/security.toml` |
| Statistics | It sends anonymous statistics to its makers, unless `-master.telemetry=false` is set | Source, `weed/command/server.go` |
| Health | `GET /healthz` on the S3 port | Source, `weed/s3api/s3api_server.go` |

### The advisories of 9 November 2026

| Advisory | What | What Pharos sets |
|---|---|---|
| [GHSA-g96f-g546-47xf](https://github.com/seaweedfs/seaweedfs/security/advisories/GHSA-g96f-g546-47xf), high, up to 4.47 | Without an admin secret, everybody who reaches the gRPC port of S3 can add a key with all rights | `WEED_JWT_FILER_SIGNING_KEY`, a network with only the programs that need the store, and no published port. The advisory names no fixed version. In the source code of 4.59, the port refuses other computers when there is no secret |
| [GHSA-25hp-4mw7-9c75](https://github.com/seaweedfs/seaweedfs/security/advisories/GHSA-25hp-4mw7-9c75), critical, from 4.34 | The interfaces for tables let requests in without a key, when an admin secret is set and `-s3.iam` is on, which is the default | `-s3.iam=false`, and the ports of Iceberg and Lance are off. No fixed version is named here either. In the source code of 4.59, a wrong signature is refused |

What is left: port 18333 can be reached by the API, the worker, Keycloak and the dashboard, because the API shares the address of Keycloak. It needs the admin secret, which only the store has.
