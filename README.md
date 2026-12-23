# Pharos

One place to see what people ask AI agents and what the agents do, to stop risky actions, and to explain why in plain words. It is designed for many agents, not for one vendor.

> **Status: early.** Pharos does not watch or stop any agent yet. The shared message formats and the policy engine exist. The [plan](docs/plan.md) shows what is built.

## What it is for

| Job | Meaning |
|---|---|
| Track | Link a person's request to every action the agent took and what came of it |
| Detect | Find risky actions, private data, hidden instructions and dangerous sequences of steps |
| Control | Allow, clean, ask for approval or block before the action runs, where the agent allows it |
| Guide | Tell the person what happened, why, and what to do next |

## What works today

The policy engine. Give it what an action would do, and it answers: allow, clean, ask for approval or block, with a message in plain words. Nothing sends it real actions yet.

Read the [built-in policies](policies/builtin), then run their tests in the `guard` folder:

```powershell
go run ./cmd/pharos-edge policy test ../policies/tests
```

Its answers were [compared with Cedar's own tool](docs/decisions.md#d-026-check-policies-with-the-go-checker-and-compare-it-with-cedars-own-tool), and its [speed was measured](docs/benchmarks/policy-engine.md).

## How it will work

1. A connector receives what the agent is about to do.
2. Pharos works out what that action would really do. It never runs it to find out.
3. Policies decide, using what the action does and which data the session has already touched.
4. The agent continues, or the person gets a clear message and a next step.
5. The whole session can be read later as one story.

## Planned agents

- **First:** Claude Code, OpenAI Codex, any agent that uses MCP, and agents built in Python, including with LangChain.
- **Later:** Claude apps for Enterprise, Microsoft Copilot Studio, GitHub Copilot, Cursor, ChatGPT Enterprise (history only), OpenAI Agents SDK and AI chat websites.

What each one lets Pharos see and stop is listed in [connector facts](docs/connectors.md).

## Documents

| Document | Answers |
|---|---|
| [Plan](docs/plan.md) | What is built, and what comes next? |
| [Architecture](docs/architecture.md) | How do the parts fit together? |
| [Contracts](docs/contracts.md) | What are the exact names, messages and policies? |
| [Connector facts](docs/connectors.md) | What can each agent do, and where is the source? |
| [Decisions](docs/decisions.md) | Why was it done this way? What is still open? |
| [Security](docs/security.md) | What can go wrong, and what stops it? |
| [Testing](docs/testing.md) | How is it proven? |
| [Glossary](docs/glossary.md) | What does this word mean? |
| [Blueprint](blueprint.md) | What is the vision, and which research is behind it? |

## What it cannot do

- See personal devices, personal accounts or agents that are not connected.
- See everything that happens inside a vendor's own cloud.
- Replace a sandbox or limited permissions. Pharos is a guardrail and can be bypassed.

## Developing

You need Go 1.27.5 or newer and Python 3.11, both on your PATH. No virtual environment is used.

```powershell
py -3.11 -m pip install -r server/requirements-dev.txt
py -3.11 scripts/get_cedar.py
py -3.11 scripts/check.py
```

On Linux, use `python3.11` instead of `py -3.11`. The second command downloads [Cedar's own tool](https://github.com/cedar-policy/cedar), which only the tests use. The last one checks formatting, linting and tests for every part.

## Security

To report a problem privately, see [SECURITY.md](SECURITY.md).

## Licence

[Apache-2.0](LICENSE)
