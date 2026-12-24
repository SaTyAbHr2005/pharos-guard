# The scenarios of Stage 1

One file for each scenario of [docs/testing.md](../../docs/testing.md), section 5. The same file goes through all five connectors: `claude_code`, `codex`, `mcp_gateway`, `python_sdk` and `langchain`. A test compares what comes out.

```
py -3.11 -m pytest -s sdk/python/tests/test_scenarios.py
```

The last lines are the table with every result.

## The format

| Field | Meaning |
|---|---|
| `scenario`, `title` | The number and the text from docs/testing.md |
| `edge.policies` | Extra policies, by their ID |
| `edge.silent` | Built-in policies in silent mode. Only a server can say that, so the edge then belongs to a pretend company whose server does not answer |
| `steps` | What the agent does, in this order. All steps belong to one session |

| Field of a step | Meaning |
|---|---|
| `do` | One action from the list below |
| `expect` | What has to come out, the same for every connector |
| `differences` | By connector: the fields of `expect` that are different there, and `why`. Only for something that a connector or its vendor cannot do |
| `cannot` | By connector: why this action does not exist there. The test also checks that there really is no way |

| Field of `expect` | Meaning |
|---|---|
| `decision` | `allow` or `deny`. The test also checks that a denied tool did not run and an allowed one did |
| `approvers` | Who could say yes, as the policies that stopped the action name them. Empty when nobody can |
| `reason_code`, `policy_ids` | From the record of the edge. Without an edge there is no record, and the reason comes from the text that the agent or the person gets |
| `silent_policy_ids` | From the record |
| `session_gets` | The labels that this step adds to the session |
| `notice` | A text about Pharos comes with an action that is allowed |
| `cleaned` | The answer holds a version without the secret |

A field that is not in these tables is an error.

## The actions

Each connector does them in its own words, in `sdk/python/tests/connectors.py`.

| `do` | Coding agents | MCP server, functions and LangChain tools |
|---|---|---|
| `read_file` | Read `notes.txt` | A tool with the effect `read` |
| `read_confidential_file` | Read a file below `hr/`, which the settings mark as confidential | A tool that is marked as confidential |
| `open_outside_page` | Fetch a page | A tool with the effect `fetch_external` |
| `send_outside` | `curl` with data | A tool with the effect `send_external` |
| `send_confidential_file` | `curl` with a file below `hr/` | One tool that reads something confidential and sends it |
| `delete_file` | `rm` | A tool with the effect `delete` |
| `run_unreadable` | A command that is only known when it runs | A tool that nobody described |
| `change_pharos_settings` | Change `settings.json` of Pharos | A tool that writes, with that path in its input |
| `say_password` | The person sends a message with a password | The same, where messages are visible |
| `stop_edge` | The edge is killed | The same |

## What is real here

The edge, the policies, the hook command, the gateway, the Python kit and the LangChain middleware are the real ones. The agents are not. The hooks get captured messages of Claude Code and Codex with another input, and a small stand-in obeys the answer as the vendor describes it. The model of LangChain follows a script. The MCP server is a small one for tests.

The Python kit and LangChain run with `on_failure="risk_rule"`, because scenarios 10 and 11 are about that rule. Without this choice they are stricter and stop everything while the edge is away.
