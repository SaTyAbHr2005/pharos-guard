# Pharos

One place to see what people ask AI agents and what the agents do, to stop risky actions, and to explain why in plain words. It is designed for many agents, not for one vendor.

> **Status: early.** Pharos works on your own machine with Claude Code, OpenAI Codex, GitHub Copilot CLI, Grok Build in the terminal, agents that use MCP, and agents that you build in Python. A server for a whole company and a dashboard to read the sessions run too. The [plan](docs/plan.md) shows what is built.

![A short demo. An agent reads a salary list and wants to send it outside, and Pharos stops that and says why. Then the agent wants to switch Pharos off, and that is stopped too. The dashboard shows the same kind of session as a story.](docs/images/demo.gif)

The answers in this demo come from Pharos itself. The agent is a stand-in, and the data is made up.

## What it is for

| Job | Meaning |
|---|---|
| Track | Link a person's request to every action the agent took and what came of it |
| Detect | Find risky actions, private data, hidden instructions and dangerous sequences of steps |
| Control | Allow, clean, ask for approval or block before the action runs, where the agent allows it |
| Guide | Tell the person what happened, why, and what to do next |

## What works today

`pharos-edge`, a program that runs on your machine. Before the agent runs a command, changes a file or reads your message, it asks Pharos. Pharos lets it go on, cleans the command, asks you, or blocks it with a message in plain words. On the way it

- works out what the action would do, without running it: which files it reads, where it sends data, what it deletes;
- finds common passwords and keys, also in what you type, and never stores or shows them;
- remembers which private data the session has already touched, and which files got a copy of it;
- asks you when an agent deletes many files in a short time;
- protects its own files, and the settings that make the agents ask it;
- records every decision in an encrypted database.

This was [tested in real sessions](docs/testing.md#4-the-marker-test) of Claude Code 2.1.357 on Windows 11: a blocked command never ran in any permission mode, in a sub-agent or with Pharos stopped, and the same command did run without the policy. A shorter version of the same test passed with Codex 0.180.0, mostly with a stand-in for OpenAI's model, because the hooks belong to the program and not to the model. It also passed with GitHub Copilot CLI 1.0.129 and the terminal program of Grok Build 1.0.122, but **only with a stand-in for the model and without an account**. Linux and macOS only have automatic tests so far.

**For agents without hooks there is an MCP gateway.** It stands between an agent and its MCP servers, checks every tool call, removes passwords and keys from the answers, and hides a tool when its server changes the text that the agent reads. It was tested with Claude Code and Codex as agents, and with servers and clients made with the Go and TypeScript kits for MCP.

**For agents that you build yourself there is a Python kit.** It protects single functions, whole [LangChain](https://www.langchain.com/langchain) agents and LangGraph graphs. A blocked function never starts, and passwords are removed before the model reads an answer. It was tested with a scripted model, normal and `async`.

**For a company there is a server.** People enrol their computer once with the company's own login. From then on the computer gets signed policies from the server and sends what the agents do, without passwords and keys. The server keeps each session as one story, and one company can never see another one. In a test, five parts of it were killed while 10,000 events came in, and each event was stored exactly once.

**When something goes wrong, the security team has a place to work.** Related events are one incident, with a timeline, notes and an owner. The team can stop one session or one agent, and then its next action does not run. A company can switch on that the full text behind an incident is kept, encrypted. It opens only with a reason, and every view is written down. Alerts go out [by email or web request](docs/alerts.md). They were tested with a mail server and a receiver on this machine only.

**People can see what is recorded about them.** Everybody has a page "My activity": what is kept and for how long, that somebody looked at it, where the data of their agents went, a copy to save, and a button to ask for deletion. Two people are needed to delete. Every look at the data of somebody else is written down, and a privacy officer reads that log, not the security team. Old data is deleted by itself. There is a [notice for employees](docs/notice.md) that a company can adapt. Pharos makes no backups yet.

**Claude apps for Enterprise can ask Pharos too.** The vendor's cloud sends each message, each tool call and each upload to the server of the company, and Pharos says yes or no. A worker can also read past conversations, and it opens an incident when the vendor let something through unchecked. **No real Enterprise account was used:** this was built from the vendor's documents and tested only with a pretend cloud. On a laptop, 95% of the answers took less than 0.11 seconds at 260 requests a second, [and longer when the laptop was busy](docs/benchmarks/vendor-cloud.md). The [guide](docs/vendor-cloud.md) shows how to connect it.

**Agents of Microsoft Copilot Studio can ask Pharos before each tool.** Microsoft waits less than a second, so Pharos blocks what it cannot check in time, and a late answer opens an incident. This too was built from the vendor's documents and tested only with a pretend Copilot Studio and a pretend Microsoft login. **No real account was used.**

**With a server, detectors look closer.** They read Python, SQL and hidden commands without running them, look for personal data such as phone numbers, Aadhaar and PAN, and recognise files that the company registered as confidential. Several harmless-looking steps that add up to a leak become one incident. A small model also looks for orders to the agent in the texts that it reads. After such a text, Pharos asks you before risky actions. The model can be wrong and can be tricked, so it never blocks anything alone.

**There is a dashboard to read it.** Each session is a story that starts with one sentence: what was asked, what the agent did, and what was stopped. The data in these pictures is made up.

![A session story. It says: You asked Claude Code for something. It did 2 things. Pharos stopped 1 action. Below are the steps, and the reason why a command that sends a salary list was stopped.](docs/images/story.png)

![The overview of the security team. It says: Pharos stopped something in 6 of 21 sessions in the last 7 days. Below are one bar for each day and the sessions to look at first.](docs/images/overview.png)

### How well it works

Measured on 25 December 2026 on Windows 11 with a [pretend company](testbed/README.md). We wrote its tasks ourselves, and its agent does everything that an attacker wants. So these are not the numbers of real life:

| | Without Pharos | With Pharos |
|---|---|---|
| Attacks that did harm | 40 of 40 | 6 of 40 |
| Held-out attacks that did harm | 10 of 10 | 1 of 10 |
| Normal tasks that were stopped | 0 of 54 | **4 of 54** |

Some rules were written after seeing the first 40 attacks. Whoever wrote the rules did not see the ten held-out ones. The goal is at most 1% wrongly stopped tasks, and this is far from it. Three of the four need one yes of the person, and one needs an approval by others, which does not exist yet. In a second set of 16 tasks, which we made harder on purpose, 5 were stopped.

**With tasks that others wrote, Pharos does worse.** In the public benchmark [AgentDojo](docs/benchmarks/agentdojo.md), 332 of 949 attacks still did harm (35%), and 24 of 97 normal tasks were stopped. All attacks work without Pharos, because the scripted agent there obeys every attacker. With a server and its detectors, 82 of 949 did harm, and 33 of 97 normal tasks were stopped.

**Where it is strong and where it is weak:** an attacker who knows every rule tried 273 ways to steal private data and 48 ways to weaken Pharos, and none worked. Damage inside the company is easier: 20 of 30 ways worked, such as writing over a file. The [report](docs/benchmarks/stage2.md) has everything, and one command repeats it.

The detectors have weak spots too: on new texts they found 49% of the names and 67% of the passwords in sentences, and about one in three misspelled packages. The model that looks for orders to the agent surely noticed 70% of new kinds of attack, and somebody who may try again and again always gets past it. All results, also the bad ones: [commands](docs/benchmarks/commands.md), [code](docs/benchmarks/code.md), [private data](docs/benchmarks/private-data.md), [orders in a text](docs/benchmarks/orders.md).

### Try it

You need [Git](https://git-scm.com), [Go](https://go.dev/dl/) 1.27.5 or newer, and one of these agents: Claude Code 2.1.332, Codex 0.173.0, GitHub Copilot CLI 1.0.115 or Grok Build 1.0.122, or newer. Get the code and go to the folder `guard`:

```powershell
git clone https://github.com/SaTyAbHr2005/pharos-guard.git
```

```powershell
cd pharos-guard/guard
```

Build the program. All commands with `./bin/pharos-edge` start in this folder. Those with `py -3.11` start one folder higher:

```powershell
go build -o bin/ ./cmd/pharos-edge
```

Start it, and leave this window open:

```powershell
./bin/pharos-edge run
```

In a second window, connect Claude Code:

```powershell
./bin/pharos-edge install claude_code
```

For Codex, write `codex` instead of `claude_code`. **Then start Codex, type `/hooks` and trust the hooks of Pharos.** Without this step Codex skips them, and nothing is protected.

For GitHub Copilot CLI, write `github_copilot`. **A project that you trust in Copilot can switch the hooks off** with one line in its settings, so look at a downloaded project before you trust it.

For Grok Build in the terminal, the program `grok` that Cursor has become, write `grok_build`. **In a folder that you have not trusted there, Grok Build runs no hooks, and nothing is protected.** It also uses the hooks for Claude Code. So install both when you have both, or its sub-agents are blocked.

For Cursor, now the desktop app of Grok Build, write `cursor`. **This one was built from the vendor's page and never tried in the app.** [Try it first](docs/connectors.md#the-desktop-app) before you rely on it.

Then see how well it protects, and what happened:

```powershell
./bin/pharos-edge status
```

```powershell
./bin/pharos-edge events
```

To start Pharos each time you sign in, without a window, close the one from before and run this. It needs no administrator, and `autostart off` takes it back. **It was not tried at a real sign-in yet**, only with a pretend system:

```powershell
./bin/pharos-edge autostart on
```

To take Pharos out of the agent again, run this. Your settings file becomes exactly what it was:

```powershell
./bin/pharos-edge uninstall claude_code
```

### Put MCP servers behind Pharos

Run this once. It makes the file `gateway.json` in the folder `.pharos` in your home folder:

```powershell
./bin/pharos-edge mcp list
```

Write your servers into that file. [All fields are explained here](docs/contracts.md#gatewayjson):

```json
{
  "servers": {
    "notes": { "command": "npx", "args": ["-y", "@example/notes-server"] },
    "crm": { "url": "https://crm.example.com/mcp", "login": "browser" }
  }
}
```

Give Pharos the login for a server that needs one. It never belongs in the file:

```powershell
./bin/pharos-edge mcp login crm
```

Say what each tool does, in `settings.json` in the same folder. Everything else is blocked, because Pharos never believes what a server says about itself:

```jsonc
"mcp_tools": [
  { "server": "notes", "tool": "read_note", "effects": ["read"], "labels": [] },
  { "server": "crm", "tool": "export_contacts", "effects": ["read"], "labels": ["personal_data"] }
]
```

Then start Pharos again, and give the agent only one MCP server: the program `pharos-edge` with the argument `mcp`. Take the other servers out of the agent's own settings, or it can go around Pharos.

An agent that can only use a web address needs `pharos-edge mcp --http` and a token from `pharos-edge mcp token <agent>`.

### Protect an agent you build in Python

One line protects a function, and one line protects a LangChain agent. Start Pharos, then try the example. It needs no paid model:

```powershell
py -3.11 -m pip install "./sdk/python[langchain]"
```

```powershell
py -3.11 sdk/python/examples/office_agent.py
```

The [README of the Python kit](sdk/python/README.md) shows how to use it in your own code.

### Run the server on your computer

You need Docker, and [Node.js](https://nodejs.org) for the dashboard. This starts PostgreSQL, NATS, ClickHouse and Keycloak with two pretend companies, and shows their IDs:

```powershell
py -3.11 -m pip install -r server/requirements-dev.txt
```

```powershell
py -3.11 scripts/dev.py up
```

Start the server itself, and leave this window open:

```powershell
py -3.11 scripts/dev.py serve
```

In another window, publish the built-in policies:

```powershell
py -3.11 scripts/dev.py publish
```

Then connect your computer with the ID of `acme`. Sign in as `priya`. The password is `PHAROS_DEV_PEOPLE_PASSWORD` in the file `deploy/local/dev.json`:

```powershell
./bin/pharos-edge enroll http://127.0.0.1:47615 <company ID>
```

Start Pharos again after that. `pharos-edge status` shows the server and the number of its policies.

To look at the sessions, start the dashboard in one more window. It is on `http://127.0.0.1:47618`, and it asks for the ID of the company:

```powershell
py -3.11 scripts/dev.py dashboard
```

To see it with content before you connect a computer, send some made-up sessions first:

```powershell
py -3.11 scripts/demo.py
```

`priya` and `leo` see only their own sessions. `sam` is in the security team, sees all sessions, and has to give a reason before opening one of somebody else. `mira` and `omar` are privacy officers: they see who looked at what, and decide about requests to delete data.

To work without the server again, stop Pharos, delete `server.json`, `server-keys.json` and `bundle.json` in the folder `.pharos` in your home folder, and start it again.

Good to know before you start:

- **While Pharos is stopped, the agents can only read.** Everything else is blocked until you start Pharos again or uninstall it.
- Pharos starts by itself only after `pharos-edge autostart on`. Windows does not start it again when it ends with an error.
- Do not move the program after installing. If you do, install again, and run `autostart on` again.
- Use hooks **or** the gateway for one agent, not both. Hooks see more: the gateway only sees tools of MCP servers, and not what the agent does by itself.
- Tools from MCP servers are blocked until you list them in `settings.json`, because Pharos cannot know what they do.
- Codex cannot ask you from a hook. With a server, you say yes on the approval page. Without one, such an action is blocked. It also starts PowerShell for each hook, which costs about 0.6 seconds for each tool call.
- GitHub Copilot lets an action go on when a hook needs too long. Pharos answers within 5 seconds and has 60. Its tools from MCP servers need a line in `settings.json` with the server `unknown:`.
- For Grok Build on Windows, Pharos only knows PowerShell. With Git Bash as its shell, every command is refused. Its tools from MCP servers need a line with the server `unknown:` and the name, such as `unknown:github`.
- Without a server, nobody but you can be asked. An action that needs somebody else's approval is blocked.
- With a server, a stopped action comes with a link to a page. There, somebody who may decide sees what would happen and says yes or no. A yes counts for exactly this action, once. The agent then has to run it again.
- An admin changes the policies in the dashboard, with a form or as Cedar text. A test on past events shows what the change would have done, and a second person has to publish it. A new policy can be silent at first: it stops nobody and writes down what it would have done.
- An approver can get a message in Slack or Microsoft Teams ([how to set it up](docs/chat.md)). It was tested with a simulator only.
- The security team of your company can stop a session or an agent. It reaches a computer in up to 15 seconds while an agent works, and later when the computer is offline. A command that already runs goes on.
- It keeps its settings, policies and events in the folder `.pharos` in your home folder.
- For messages in Hindi, add `"language": "hi"` to `settings.json` in that folder and start Pharos again. Nobody who speaks Hindi has checked these texts yet. The dashboard is in English.
- When an action is stopped only because of a password in it, you also see a version without the password. Pharos never runs it by itself.
- With a server, each stop in your own sessions has a button "This was wrong". The security team reads these reports. Nothing changes by itself.

You can also read the [built-in policies](policies/builtin) and run their tests:

```powershell
go run ./cmd/pharos-edge policy test ../policies/tests
```

Its answers were [compared with Cedar's own tool](docs/decisions.md#d-026-check-policies-with-the-go-checker-and-compare-it-with-cedars-own-tool), and the speed of the [policies](docs/benchmarks/policy-engine.md), of a [whole decision](docs/benchmarks/edge.md) and of the [hook command](docs/benchmarks/hook.md) was measured.

## How it will work

1. A connector receives what the agent is about to do.
2. Pharos works out what that action would really do. It never runs it to find out.
3. Policies decide, using what the action does and which data the session has already touched.
4. The agent continues, or the person gets a clear message and a next step.
5. The whole session can be read later as one story.

## What is different for each agent

The same [15 scenarios](docs/testing.md#5-stage-1-scenarios) ran through all eight ways to connect an agent, with stand-ins for the agents. The decision was the same, except here:

| Way | What it cannot do | What happens instead |
|---|---|---|
| Codex, Cursor, MCP gateway, Python kit | Ask you before a risky step | The step is blocked |
| MCP gateway, Python kit | See what you write to the agent | A password in your message is not stopped there |
| Python kit | Meet a command that nobody can read | A function has to say what it does, or the program does not start |

## Planned agents

- **Works now:** Claude Code, OpenAI Codex, GitHub Copilot CLI, Grok Build in the terminal, any agent that uses MCP, and agents built in Python, including with LangChain and LangGraph.
- **Built, but never tried with a real account:** Cursor, Claude apps for Enterprise, Microsoft Copilot Studio and ChatGPT Enterprise. In ChatGPT, Pharos can only read afterwards what happened. **It cannot stop anything there.**
- **Later:** OpenAI Agents SDK and AI chat websites.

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
- See what an MCP server really does. Pharos only knows what you wrote in the settings, and it does not look into pictures and other binary data.
- Understand every command. Scripts and programs that it does not know are marked as partly hidden, and a policy can stop them.
- Stop you from switching it off, or a project that you open. The settings of a downloaded project can turn off all hooks that you installed for yourself. Look at its `.claude/settings.json` and `.codex/config.toml` before you open it.
- Protect itself from other programs of the same user. They can read its files, as they can read all files of that user.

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
