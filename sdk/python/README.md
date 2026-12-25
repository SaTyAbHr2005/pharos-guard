# pharos-guard

Protect the functions of a Python agent, or a whole LangChain agent, with [Pharos](https://github.com/SaTyAbHr2005/pharos-guard). Before a function runs, the package asks the Pharos edge on the same machine. When a policy says no, the function never starts.

The package is part of an unfinished project and is not on PyPI yet.

## Install

You need Python 3.11 or newer, and a running edge (`pharos-edge run`, see the main README). From the main folder of the repository:

```powershell
py -3.11 -m pip install "./sdk/python[langchain]"
```

Without LangChain, leave out `[langchain]`. The package then needs nothing except Python.

## Protect a function

```python
from pharos_guard import PharosBlocked, guard

@guard.tool(effects=["read"], labels=["personal_data"])
def find_customer(name: str) -> dict:
    ...

@guard.tool(effects=["send_external"])
def send_email(to: str, body: str) -> str:
    ...

with guard.session():
    find_customer("Asha")
    try:
        send_email("someone@example.net", "Hello")
    except PharosBlocked as stopped:
        print(stopped.message.what, stopped.message.why, stopped.message.next)
```

`str(stopped)` has the same text and, when somebody can approve the action, the address of the page. It is in `stopped.approval` as well.

It works the same for `async` functions. You say what a function does, and the policies decide. If you state the wrong effects, the policies decide about something else, and Pharos cannot find that out.

| Effects | |
|---|---|
| Getting data | `read`, `fetch_external` |
| Changing things | `write`, `delete`, `execute`, `install_package`, `change_permissions`, `change_persistence` |
| Reaching others | `send_external`, `spend` |

`labels` say what kind of data a function reads: `confidential`, `personal_data`, `secret` or `untrusted_content`.

## Protect a LangChain agent

```python
from langchain.agents import create_agent
from pharos_guard.langchain import Does, PharosMiddleware

agent = create_agent(
    model,
    tools=[find_customer, search_web],
    middleware=[PharosMiddleware(tools={"search_web": Does("fetch_external")})],
)
```

- `PharosMiddleware` must be the last one in the list. Otherwise the run stops with `WrongOrder` before any tool starts.
- A tool that has no `guard.tool` and is not in `tools` does not run.
- Passwords and keys are removed from the answers of tools before the model reads them.
- With a `thread_id`, that conversation is the session. A `guard.session` around the agent then needs the same name.
- With `ask=True`, the agent pauses with LangGraph's `interrupt()` when an action needs a yes from the person. Your program shows the question (`tool`, `input`, `what`, `why`, `next`) and resumes with `Command(resume=question["yes"])`. Any other answer is a no. This needs a checkpointer.

For a graph that you build by hand:

```python
pharos = PharosMiddleware(tools={"search_web": Does("fetch_external")})
tools = ToolNode([search_web], wrap_tool_call=pharos.wrap_tool_call, awrap_tool_call=pharos.awrap_tool_call)
```

## Try it

The example needs no paid model. Start the edge in one terminal, then run:

```powershell
py -3.11 sdk/python/examples/office_agent.py
```

The agent sends a harmless email, reads a customer, and then tries to send that customer's data out. The last step is stopped:

```text
The agent wants: send_email {'to': 'someone@example.net', 'body': 'Asha bought 3 lamps.'}
Answer (error): Company policy stopped this action. Do not try another way. Tell the user what happened. Pharos stopped data from being sent outside the company. This task has used private or confidential data. Remove the private parts, or ask for approval.
```

## When the edge is not running

Every call is stopped after about one second. With `Guard(on_failure="risk_rule")`, functions that only read still run, and the session is then treated as if it had read private data. Each such call writes a warning to the logger `pharos_guard`, because the kit cannot show anything to a person.

## How long it takes

The checks before and after a call took 34.7 ms together (median of 500 calls, 95% below 51.2 ms). Measured on 24 December 2026 on Windows 11 with an empty function and a short argument.

## What it does not cover

- Functions without `guard.tool`, and agents without the middleware.
- Tools that a model provider runs on its own servers.
- Tracing and `astream_events`. They show the answer of a tool before it is cleaned.
- A developer who switches it off. The package protects against an agent, not against the person who writes the program.

All rules are in [section 15 of the contracts](https://github.com/SaTyAbHr2005/pharos-guard/blob/main/docs/contracts.md).
