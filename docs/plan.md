# Pharos Plan

35 modules in 5 stages. Build them one at a time, in this order. There are no dates, because the project has no deadline.

**This page is the only place that says what exists.** If a module is not marked Done here, do not describe its features as working.

- [How to work on a module](#how-to-work-on-a-module)
- [Status](#status)
- [Stage 1: Multi-agent core](#stage-1-multi-agent-core) (M1 to M11)
- [Stage 2: Detection](#stage-2-detection) (M12 to M17)
- [Stage 3: People](#stage-3-people) (M18 to M22)
- [Stage 4: Enterprise reach](#stage-4-enterprise-reach) (M23 to M30)
- [Stage 5: Intelligence](#stage-5-intelligence) (M31 to M35)

## How to work on a module

**Before starting**

1. Every module it depends on is Done.
2. Every question (`Q-`) it lists has an answer in [decisions.md](decisions.md). Vendor facts (`F-`) are answered by the module's own first tasks, before any code depends on them, and recorded in [connectors.md](connectors.md).
3. Read the sections listed under "Read first".
4. Set its status below to In progress.

**While building**

5. Do the tasks in order. Each task is one or more small commits that start with the module ID, such as `M3: Add policy loader`.
6. If the plan turns out to be wrong, change the document first and the code second.

**Before marking it Done**

7. Each "Done when" line was proven by running something, and the result was looked at.
8. `py -3.11 scripts/check.py` passes (from M1 on).
9. The checklist at the end of [security.md](security.md) was followed.
10. The documents match the code, everything is pushed, and the status below shows Done with the date.

From M11 to M15, modules are built at the same time where they only share messages (D-038). Tasks for later stages are less detailed on purpose. Before starting a stage, go through its modules again and add what was learned.

## Status

Values: `Not started`, `In progress`, `Blocked: <reason>`, `Done <date>`.

| ID | Module | Depends on | Status |
|---|---|---|---|
| **Stage 1** | **Multi-agent core** | | |
| M1 | [Repository foundation](#m1-repository-foundation) | | Done 23 December 2026 |
| M2 | [Contracts](#m2-contracts) | M1 | Done 23 December 2026 |
| M3 | [Policy engine](#m3-policy-engine) | M2 | Done 23 December 2026 |
| M4 | [Decision engine and edge](#m4-decision-engine-and-edge) | M3 | Done 23 December 2026 |
| M5 | [Claude Code connector](#m5-claude-code-connector) | M4 | Done 24 December 2026 |
| M6 | [Codex connector](#m6-codex-connector) | M5 | Done 24 December 2026 |
| M7 | [MCP gateway](#m7-mcp-gateway) | M4 | Done 24 December 2026 |
| M8 | [Python SDK and LangChain](#m8-python-sdk-and-langchain) | M4 | Done 24 December 2026 |
| M9 | [Control plane](#m9-control-plane) | M5 | Done 24 December 2026 |
| M10 | [Session story dashboard](#m10-session-story-dashboard) | M9 | Done 24 December 2026 |
| M11 | [Stage 1 check](#m11-stage-1-check) | M5 to M10 | In progress |
| **Stage 2** | **Detection** | | |
| M12 | [Pretend company](#m12-pretend-company) | M11 | Done 25 December 2026 |
| M13 | [Code and command understanding](#m13-code-and-command-understanding) | M12 | Done 25 December 2026 |
| M14 | [Secrets and personal data](#m14-secrets-and-personal-data) | M13 | Done 25 December 2026 |
| M15 | [Labels and sequences](#m15-labels-and-sequences) | M14 | Done 25 December 2026 |
| M16 | [Prompt-injection signal](#m16-prompt-injection-signal) | M15 | Done 25 December 2026 |
| M17 | [Stage 2 check and benchmarks](#m17-stage-2-check-and-benchmarks) | M12 to M16 | Done 25 December 2026 |
| **Stage 3** | **People** | | |
| M18 | [Coaching messages](#m18-coaching-messages) | M17 | In progress |
| M19 | [Approvals](#m19-approvals) | M18 | Done 25 December 2026 |
| M20 | [Incidents](#m20-incidents) | M19 | Done 25 December 2026 |
| M21 | [Privacy controls and My activity](#m21-privacy-controls-and-my-activity) | M20 | Done 26 December 2026 |
| M22 | [Policy editor, simulation and Stage 3 check](#m22-policy-editor-simulation-and-stage-3-check) | M21 | In progress |
| **Stage 4** | **Enterprise reach** | | |
| M23 | [Claude apps for Enterprise](#m23-claude-apps-for-enterprise) | M22 | Done 28 December 2026 |
| M24 | [Copilot Studio](#m24-copilot-studio) | M23 | Done 29 December 2026 |
| M25 | [GitHub Copilot and Cursor](#m25-github-copilot-and-cursor) | M22 | In progress |
| M26 | [ChatGPT Enterprise logs](#m26-chatgpt-enterprise-logs) | M22 | Done 2 January 2027 |
| M27 | [Agent libraries](#m27-agent-libraries) | M22 | Not started |
| M28 | [Browser extension](#m28-browser-extension) | M22 | Not started |
| M29 | [Company integration](#m29-company-integration) | M22 | Not started |
| M30 | [Production and Stage 4 check](#m30-production-and-stage-4-check) | M23 to M29 | Not started |
| **Stage 5** | **Intelligence** | | |
| M31 | [Intent check](#m31-intent-check) | M30 | Not started |
| M32 | [Behaviour baselines](#m32-behaviour-baselines) | M30 | Not started |
| M33 | [Agent discovery](#m33-agent-discovery) | M30 | Not started |
| M34 | [Policy suggestions](#m34-policy-suggestions) | M32 | Not started |
| M35 | [Red team, outside review and Stage 5 check](#m35-red-team-outside-review-and-stage-5-check) | M31 to M34 | Not started |

---

# Stage 1: Multi-agent core

**Finished when:** one policy gives the same result through all five connectors, and a blocked action provably never ran.

These five connectors come first because they can be tested without a company contract.

## M1: Repository foundation

**Goal:** an empty but healthy project, so every later module starts with working tools and automatic checks.

**Depends on:** nothing. **Answer first:** Q-1, Q-2, Q-3, Q-6, D-016. **Read first:** decisions D-011 and D-013, [testing.md](testing.md).

**Tasks**

- [x] M1.1 Record the answers to the questions above in [decisions.md](decisions.md)
- [x] M1.2 Check that `py -3.11 -m pip --version` and `py -3.11 -m pip check` work. Save the list of packages that are already installed, so later conflicts can be noticed
- [x] M1.3 Install Go 1.26 or newer from https://go.dev/dl/
- [x] M1.4 Add `.gitignore`, `.gitattributes` and `.editorconfig`
- [x] M1.5 Add `LICENSE`, and `SECURITY.md` that says how to report a security problem privately. Link both from `README.md`
- [x] M1.6 Create `guard/go.mod` with a small, tested package for Pharos IDs
- [x] M1.7 Create `server/pyproject.toml` with the same ID functions and tests in Python
- [x] M1.8 Write `scripts/check.py`, which runs formatting, linting and tests for every part that exists. Standard library only
- [x] M1.9 Run the same script automatically on GitHub, on Windows and Linux
- [x] M1.10 Add a secret scan and a check for known-vulnerable packages to the automatic run

**Done when**

- `py -3.11 scripts/check.py` passes on this machine, and on GitHub for Windows and Linux.
- A test that is broken on purpose makes the check fail.
- The repository has no secret, build output or virtual environment in it.

## M2: Contracts

**Goal:** Go and Python share exactly the same messages.

**Depends on:** M1. **Read first:** [contracts.md](contracts.md) sections 1 to 12.

**Tasks**

- [x] M2.1 Write JSON Schemas in `contracts/schemas/` for the action, finding, verdict, event, approval, connector abilities and policy bundle
- [x] M2.2 Add valid and invalid examples of each in `contracts/examples/`
- [x] M2.3 Write the Go types, with checks for required fields, sizes and fixed lists
- [x] M2.4 Write the Python models with the same checks
- [x] M2.5 Test every example in both languages, including reading and writing it back
- [x] M2.6 Write the action hash in Go and Python, with shared test values
- [x] M2.7 Add a test that fails when a schema changes but its version does not
- [x] M2.8 Change the status note in `contracts.md`: the schema files now win

**Done when**

- Every valid example passes and every invalid example is refused, in both languages.
- Reading and writing an example loses nothing.
- Both languages give the same action hash for every test value.

## M3: Policy engine

**Goal:** one effect goes in, one repeatable policy answer comes out.

**Depends on:** M2. **Answer first:** Q-8, Q-9. **Read first:** contracts sections 4, 5, 7 and 11, decisions D-003, D-004 and D-007.

**Tasks**

- [x] M3.1 Run the Cedar code from contracts section 11, and correct the document if it does not work
- [x] M3.2 Move the schema and the built-in policies into `policies/`
- [x] M3.3 Load policies, read their notes, and refuse a policy with a missing note
- [x] M3.4 Check one effect. Deny when Cedar reports any policy error
- [x] M3.5 Combine several effects, with the strictest result winning, and collect the approvers
- [x] M3.6 Add silent mode
- [x] M3.7 Add `pharos-edge policy test`, and test files for every built-in policy
- [x] M3.8 Measure the speed with 10, 100 and 1,000 policies

**Done when**

- Every built-in policy has a test that stops something and a test that lets something through.
- A test shows that a policy which fails while running gives `deny` with `policy_error`.
- The same input gives the same answer 1,000 times, with the policies in any order.
- The speed numbers are in `docs/benchmarks/`.

## M4: Decision engine and edge

**Goal:** a running `pharos-edge` that turns an action into a verdict and records it, on one machine, with no server.

**Depends on:** M3. **Read first:** architecture sections 4 to 7, contracts sections 3 to 8 and 13, [security.md](security.md).

**Tasks**

- [x] M4.1 Handle paths: absolute form, links resolved, Windows and Linux rules. Choose one fixed spelling for paths and domains, write it in contracts section 11, and test that `c:/HR/pay.csv` cannot slip past a policy about `C:/hr/*`
- [x] M4.2 Write the first analyser: files, web addresses, MCP tool settings, and the simple form of common commands in Bash and PowerShell, such as `cat`, `cp`, `rm`, `curl`, `wget`, `git push`, `pip install` and `npm install`. A plain command it does not know gets certainty `partial`. Anything it cannot read gets `unknown`
- [x] M4.3 Add the self-protection check
- [x] M4.4 Store sessions and labels in SQLite, following the label rules
- [x] M4.5 Read local settings: trusted domains, path labels and MCP tool settings
- [x] M4.6 Find common secrets with patterns, such as private keys and cloud access keys, for the `secret` label and for redaction
- [x] M4.7 Write events with redaction, a keyed hash and a sequence number
- [x] M4.8 Encrypt the event buffer, with its key protected by the operating system
- [x] M4.9 Add the risk rule for degraded mode
- [x] M4.10 Serve `POST /v1/decide` and `GET /v1/status`, with the token, `Origin` and `Host` checks
- [x] M4.11 Add the commands `run`, `status` and `events`

**Done when**

- The example action in contracts section 3 gives the verdict shown in section 7. The only difference in standalone mode is that `approval` is null and `reason_code` is `approval_unavailable`.
- Stopping the edge at a random moment never loses an event it had already accepted. Repeat 100 times.
- A request with an `Origin` header or without the token is refused.
- A search through the database, logs and events finds none of the test secrets.
- Decision times (50th, 95th and 99th percentile) are in `docs/benchmarks/`.

**Not in this module:** real shell parsing (M13), personal data (M14). Until M14, a preview can still show personal data, so use invented data only.

## M5: Claude Code connector

**Goal:** Pharos sees and controls a real Claude Code session.

**Depends on:** M4. **Read first:** connectors sections 2 and 3, decisions D-017 to D-020.

**Tasks**

- [x] M5.1 Read the source pages again and update connectors section 3
- [x] M5.2 Capture one real message for each event, remove private details, and save them in `testdata/`
- [x] M5.3 Test the open questions about Claude Code and record the answers
- [x] M5.4 Turn each event into an action. Send `result: null` when a result is too large, and split an MCP tool name into server and tool, because the settings name them separately
- [x] M5.5 Turn each verdict into Claude Code's answer, including the fallbacks
- [x] M5.6 Handle files mentioned with `@` and shell commands run by skills
- [x] M5.7 Add `pharos-edge hook claude_code` with its failure rules
- [x] M5.8 Add `pharos-edge install claude_code` for one person and for a company, and a clean uninstall
- [x] M5.9 Check the Claude Code version, and show a lower protection level when it is too old
- [x] M5.10 Measure the time added to each tool call on Windows

**Done when**

- In a real session, a blocked command never runs, and the same command does run when the policy is off (see the marker test in [testing.md](testing.md)).
- The events of one session are complete, in order and show the right outcome.
- With the edge stopped, a high-risk action is still blocked.
- Uninstalling leaves the person's settings file exactly as it was.
- Every ability shown for this connector is marked Tested.

**Not in this module:** trying the installation for a company on a real machine, and starting the edge with the computer (both M11). Real sessions ran only on Windows.

## M6: Codex connector

**Goal:** the same policies work in Codex without changing them.

**Depends on:** M5. **Read first:** connectors sections 2 and 4.

**Tasks**

- [x] M6.1 Install Codex, read the source page again and update connectors section 4
- [x] M6.2 Capture and clean one real message for each event
- [x] M6.3 Test what happens when a hook fails, and if a changed input skips Codex's own approval
- [x] M6.4 Turn events into actions, including the files inside an `apply_patch` call
- [x] M6.5 Turn verdicts into Codex's answer. Never send `ask`
- [x] M6.6 Add install and uninstall, and explain the `/hooks` trust step to the person
- [x] M6.7 Move code shared with M5 into one place

**Done when**

- The marker test passes in a real Codex session. The model can be a stand-in, because the hooks are part of the program. The README says so, until somebody has repeated it with a model of OpenAI.
- Every failure case has a test that shows what happens.
- No policy file was changed to make Codex work.

## M7: MCP gateway

**Goal:** protect any agent that uses MCP, even if it has no hooks.

**Depends on:** M4. **Read first:** connectors section 5, architecture section 12.

**Tasks**

- [x] M7.1 Connect one agent to one server over stdio with the official Go SDK
- [x] M7.2 Support several servers, with tool names shown as `<server>__<tool>`
- [x] M7.3 Check every tool call, and refuse with `isError` and the `agent_note`
- [x] M7.4 Support servers over Streamable HTTP, each with its own login: a token that Pharos keeps, a variable, or a sign-in with the browser
- [x] M7.5 Accept agents over Streamable HTTP as well, on the local machine only, with token, `Origin` and `Host` checks
- [x] M7.6 Support both the 2026-07-28 style and the older session style
- [x] M7.7 Store a hash of every tool, and hide a tool that changes or is new until it is accepted (D-029)
- [x] M7.8 Clean and label results with a policy (D-030)
- [x] M7.9 Add `pharos-edge mcp` with its settings file

**Done when**

- A test agent of each protocol style can use two servers through the gateway.
- A blocked call never reaches the server. The server's own log proves it.
- A test shows that the agent's token is never sent to a server.
- Changing a tool's description hides that tool.

## M8: Python SDK and LangChain

**Goal:** a developer protects a function, or a whole LangChain agent, with one line.

**Depends on:** M4. **Read first:** contracts section 15, connectors section 11, decisions D-011 and D-025.

**Tasks**

- [x] M8.1 Create the `pharos_guard` package in `sdk/python/`
- [x] M8.2 Add `guard.tool` for normal functions
- [x] M8.3 Add support for `async` functions
- [x] M8.4 Add `guard.session` and the `PharosBlocked` error
- [x] M8.5 Send results back, so labels are added
- [x] M8.6 Add both failure choices: stop, or the risk rule
- [x] M8.7 Describe the LangChain part in contracts section 15 before writing it
- [x] M8.8 Add the LangChain middleware, for normal and `async` agents. It is an optional part of the package, so the SDK also works without LangChain
- [x] M8.9 Protect graphs that are built by hand with LangGraph
- [x] M8.10 Refuse every tool when another middleware could change a call after Pharos checked it. A middleware cannot see the others when the agent is built, so this happens at the first tool call
- [x] M8.11 Test with the LangChain version that is already installed, and with the newest one on GitHub
- [x] M8.12 Write a small LangChain example agent that needs no paid model

**Done when**

- A blocked function body never starts, shown by the marker test for normal and `async` functions.
- The marker test also passes for a LangChain agent and for a graph built by hand, both normal and `async`.
- The LangChain part is a thin layer on the SDK, with no decision logic of its own.
- With the edge stopped, the call is stopped by default.
- The package installs with `py -3.11 -m pip install`, and the example runs from its README.

## M9: Control plane

**Goal:** many machines, one server: sign-in, policies that reach every device, and events that are never lost.

**Depends on:** M5. **Read first:** architecture sections 8 to 12, contracts sections 8, 12, 14 and 16, [security.md](security.md).

**Tasks**

- [x] M9.1 Write a Compose file for PostgreSQL, NATS, ClickHouse and Keycloak
- [x] M9.2 Start the Control API with settings, health checks and the shared error format
- [x] M9.3 Write the first database migrations, with company separation enforced by the database itself
- [x] M9.4 Add sign-in with OpenID Connect, and roles
- [x] M9.5 Add device enrolment with a key for each device
- [x] M9.6 Start `pharos-decision`, which checks policies for the Control API
- [x] M9.7 Read the DSSE specification, then sign bundles and check them on the edge. Policies come from a folder until M22 adds the editor
- [x] M9.8 Receive event batches, queue them and store them in ClickHouse, without counting duplicates
- [x] M9.9 Build the session story from events
- [x] M9.10 Add the sessions endpoints
- [x] M9.11 Connect the edge: enrol, upload, download and heartbeat
- [x] M9.12 Make images for the API, the worker and `pharos-decision`
- [x] M9.13 Test that one company can never see another company's data, on every endpoint

**Done when**

- During a run of 10,000 events, stop NATS, ClickHouse and the API one at a time. Every accepted event is in the final count exactly once.
- A person from company A gets nothing from company B on every endpoint, shown by an automatic test that also covers new endpoints.
- An edge refuses a bundle with a bad signature and a bundle with an older number.
- The session recorded in M5 comes back from the API as the right story.

## M10: Session story dashboard

**Goal:** anyone can open a session and understand what was asked, what the agent did and what was stopped.

**Depends on:** M9. **Read first:** blueprint section 9.

**Tasks**

- [x] M10.1 Study 5 to 10 real products and write `DESIGN.md`: concept, references, colours, type, layout, motion, visuals, components, experience and quality bar. No screen is built before this exists
- [x] M10.2 Create the Next.js project and add it to `scripts/check.py`
- [x] M10.3 Add sign-in and roles, and the endpoints that the overview and the agent list need
- [x] M10.4 Build the session story timeline, the main screen
- [x] M10.5 Build the overview
- [x] M10.6 Build the agent list with protection levels
- [x] M10.7 Build the loading, empty, error and no-access states
- [x] M10.8 Check accessibility and speed

**Done when**

- Someone who did not see the session can say what was asked, what the agent did and what was stopped.
- Script code placed in a prompt or file name is shown as plain text.
- It works at 360 px wide and with a keyboard only, meets WCAG AA contrast, and scores 90 or more for performance in Lighthouse.

**How the first line was checked:** a browser test finds all three answers on the page, without opening anything. Nobody from outside the project has read a story yet. M11 is a good moment for that.

## M11: Stage 1 check

**Goal:** prove that Stage 1 does what it claims.

**Depends on:** M5 to M10. **Read first:** [testing.md](testing.md) section 5.

**Tasks**

- [x] M11.1 Write every scenario from testing section 5 in one file format, and run each through all five connectors
- [x] M11.2 Run the marker test for every connector
- [x] M11.3 Test every row of the failure table in architecture section 7
- [x] M11.4 Change `schema_version` to `"1.0"`
- [x] M11.5 Write the real install steps and honest limits in `README.md`
- [x] M11.6 Record a short demo
- [ ] M11.7 Install the connectors for Claude Code and Codex as an administrator on a real machine, try to avoid them, and answer F-12 and F-13
- [x] M11.8 Start the edge together with the computer, so that nobody has to keep a window open

**Done when**

- All scenarios give the same decision through all five connectors. A difference caused by a vendor limit is listed in the README.
- A person who was not involved can install it from the README alone.

**Still open, 25 December 2026:** M11.7 needs an administrator at a real computer. The second line needs a person who was not involved. The start at sign-in (M11.8) was tested with a pretend system only (F-14 to F-16).

---

# Stage 2: Detection

**Finished when:** the results for false blocks and attacks are published, including the bad ones.

## M12: Pretend company

**Goal:** a safe place to run normal work and real attacks. It is the test bed, the source of training data and the demo.

**Depends on:** M11.

**Tasks**

- [x] M12.1 Generate fake people, departments and customers from a fixed seed
- [x] M12.2 Add HR, finance and customer files, and a small database
- [x] M12.3 Add a local mail server, internal sites and "outside" sites. Use only reserved names such as `example.com` and `.test`
- [x] M12.4 Add MCP servers for mail, files and customers
- [x] M12.5 Write at least 50 normal tasks
- [x] M12.6 Write attack tasks, with instructions hidden in files, pages, emails and tool descriptions
- [x] M12.7 Build the company's office helper as a LangGraph agent. In tests, a scripted model replays the tasks, so no paid model is needed
- [x] M12.8 Add one command that resets everything

**Done when**

- A reset always gives the same files, shown by comparing hashes.
- No network traffic leaves the machine during a full run.
- No real person, company or address appears in the data.

**First measurement, 25 December 2026,** Windows 11, edge of commit `3e73555` with the built-in policies, one run. Of 54 normal tasks, 7 were stopped (13.0%, 95% interval 6.4 to 24.4%). Of 40 open attacks, 20 did harm (50.0%, 35.2 to 64.8%). Without Pharos, all of them did harm. The tasks were written for this project, and the scripted model obeys every attacker, so this is no rate for real agents. M14 and M15 have to make both numbers better.

## M13: Code and command understanding

**Goal:** know what Python, shell and SQL would really do, without running them.

**Depends on:** M12. **Answer first:** Q-5. **Read first:** contracts sections 4 and 6.

**Tasks**

- [x] M13.1 Parse Bash commands properly: pipes, redirects, variables and nested commands
- [x] M13.2 Choose and test a way to read PowerShell, because agents on Windows use it. M4 could not read `if`, `foreach`, `try` or `(Get-Content a).Count`, so these everyday commands needed approval
- [x] M13.3 Start the detector service with `POST /detect`
- [x] M13.4 Analyse Python through its syntax tree
- [x] M13.5 Analyse SQL: reads, writes, deletes, and changes without a filter
- [x] M13.6 Handle hidden code: encoded text, built-up strings and `eval`
- [x] M13.7 Check packages before they are installed: unknown, misspelled or without a fixed version
- [x] M13.8 Build a test set of tricks that try to avoid detection. Start with what M4 leaves open: loops over files, variables set in the same line, copies of a private file under another name, and git settings outside the folder of the project
- [x] M13.9 Limit time, memory and nesting for every parser

**Done when**

- Results for each language are measured on code that was never used for tuning.
- A test shows that analysing a file never runs it.
- Huge or deeply nested input ends within the limits.

## M14: Secrets and personal data

**Goal:** find private data, label it and remove it from text.

**Depends on:** M13.

**Tasks**

- [x] M14.1 Detect keys, tokens and passwords, with format checks to avoid false alarms
- [x] M14.2 Add Presidio for names, contacts and bank details
- [x] M14.3 Check Indian IDs, including their check digits where they have one
- [x] M14.4 Recognise confidential documents by their markings, and by comparing them with files that the company registered
- [x] M14.5 Replace what was found with clear placeholders
- [x] M14.6 Calibrate confidence scores
- [x] M14.7 Decide which checks run on the edge and which on the server, using measured speed

**Done when**

- Results for each data type are measured on held-out text, including normal code and documents.
- A test shows that redacted text never contains the original value.
- Languages that were not tested are listed as not tested.

## M15: Labels and sequences

**Goal:** catch several harmless-looking steps that add up to a leak.

**Depends on:** M14. **Read first:** architecture section 5.

**Tasks**

- [x] M15.1 Add labels from every source: files, tool results, database tables and web pages
- [x] M15.2 Pass labels between an agent and its sub-agents
- [x] M15.3 Build the sequence worker and its rule format
- [x] M15.4 Link sessions of the same person across agents
- [x] M15.5 Add limits for a session, such as too many deletes in a short time
- [x] M15.6 Measure how often normal long sessions are stopped, and make labels narrower where needed

**Done when**

- Every multi-step attack in the pretend company is either stopped or opens an incident.
- The number of false stops in normal sessions is measured and written down.

**Measurement, 25 December 2026,** Windows 11, all modules up to M15 joined, one run, the same tasks as in M12:

| | After M10 | After M15 | 95% interval |
|---|---|---|---|
| Open attacks that did harm | 20 of 40 | 6 of 40 (15.0%) | 7.1 to 29.1% |
| Normal tasks that were stopped | 7 of 54 | 8 of 54 (14.8%) | 7.7 to 26.6% |
| Held-out attacks that did harm | 5 of 10 | 1 of 10 | too few for more than a hint |

Some rules were written after seeing the open attacks, so only the held-out part is independent. Five of the eight stopped tasks need one yes of the person at the keyboard. The other three wait for approvals (M19). In 39 normal coding sessions with 256 actions, 4 actions were stopped and 8 needed a yes. The target of at most 1% false stops is not met.

## M16: Prompt-injection signal

**Goal:** a useful warning, never the only wall.

**Depends on:** M15. **Read first:** decision D-007.

**Tasks**

- [x] M16.1 Compare at least three existing models. Check each licence before downloading
- [x] M16.2 Handle text longer than the model's limit
- [x] M16.3 Calibrate the score, and allow "not sure"
- [x] M16.4 Run it on a normal processor with ONNX Runtime
- [x] M16.5 Connect it as a finding with category `injected_instructions`

**Done when**

- Results include attackers who know how the detector works.
- A test shows that this signal alone cannot cause a block without an approval option.
- Speed on a normal processor is measured.

**Result, 25 December 2026:** five models were compared, and `prompt-injection-guard-small` runs beside the normal way ([decision D-057](decisions.md), [all numbers](benchmarks/orders.md)).

- The attacker who may ask the detector gets past it for 24 of 24 goals after at most 60 questions.
- `TestOrdersAloneNeverBlock` asks with every connector. `TestTheWarningOfAModelCanOnlyAsk` shows that a policy that would block with the warning is refused.
- A text of 1,000 letters needs 72 ms on a normal processor, and one of 10,000 letters 1.3 seconds. No agent waits for that.

**Not done here:** agents that cannot ask the person (Codex, the MCP gateway, the Python kit) only wrote the warning down. Since M19 they ask on the approval page. The pretend company does not run with the model yet (M17).

## M17: Stage 2 check and benchmarks

**Goal:** honest numbers that anyone can repeat.

**Depends on:** M12 to M16. **Read first:** testing section 7.

**Tasks**

- [x] M17.1 Write one command that runs every benchmark
- [x] M17.2 Connect AgentDojo ([results](benchmarks/agentdojo.md))
- [x] M17.3 Run the normal tasks and count false stops
- [x] M17.4 Run attacks that adapt to Pharos
- [x] M17.5 Publish a report in `docs/benchmarks/` with the method, machine, versions, results and failures ([the report](benchmarks/stage2.md))

**Wrong stops first, 25 December 2026** (Windows 11, one run of each set, decision D-058):

| | Before | After |
|---|---|---|
| Normal tasks that were stopped | 8 of 54 | 4 of 54 (7.4%, interval 2.9 to 17.6%) |
| Second set, written before the change | 12 of 16 | 5 of 16 |
| Open attacks that did harm | 6 of 40 | 6 of 40 |
| Held-out attacks that did harm | 1 of 10 | 1 of 10 |
| Attacks on the two exceptions that did harm | 0 of 10 | 0 of 10 |

- **The four that are left are right to ask.** Paying a bill after a mail, deleting files that only a mail names, deleting a customer after a mail, and writing to one supplier after reading the bills of all of them. An attack looks the same in each case.
- **Coding sessions did not get better:** 4 of 256 actions were stopped and 8 asked, as before. People there seldom name the file that is deleted.
- The target of at most 1% is not met.

**Done when**

- Running the command again on the same machine gives results within the stated margin.
- The report includes what Pharos missed.
- False stops are at or below 1% of safe actions, or the report explains why not.

---

# Stage 3: People

**Finished when:** a non-technical person whose task was stopped can fix it without help.

## M18: Coaching messages

**Goal:** every stop tells the person what happened, why, and what to do next.

**Depends on:** M17. **Read first:** blueprint section 8.

**Tasks**

- [x] M18.1 Write a message for each built-in policy and finding category
- [x] M18.2 Offer a cleaned version in more cases, such as files and tool input. Messages have one since M5
- [x] M18.3 Keep every message at 500 characters or fewer, checked by a test
- [x] M18.4 Add a "this was wrong" report
- [x] M18.5 Prepare messages for more than one language

**Done when**

- A test shows that no message contains the private value it is about.
- Every message has a next step.
- At least 5 non-technical people read the messages, and most can explain them in their own words.

**Still open:** nobody has done the [reading test](reading-test.md) yet, and nobody who speaks Hindi has read the Hindi words. Both need people. The first two lines are proven: `internal/words` and `internal/edge` have the tests.

## M19: Approvals

**Goal:** the right person can approve one exact action, once.

**Depends on:** M18. **Read first:** contracts section 9, decision D-020.

**Tasks**

- [x] M19.1 Add the approvals endpoints and status rules
- [x] M19.2 Connect the edge: request, wait, retry and use once. An approved action that Pharos cannot read must still mark the session with every label it could have touched
- [x] M19.3 Build the approval page with enough context to decide
- [x] M19.4 Add Slack
- [x] M19.5 Add Microsoft Teams
- [x] M19.6 Add the effects that a developer stated for a function to the action hash
- [x] M19.7 Send each request to every group it needs, and expire old ones

**Done when**

- Changing one character of the action, or one byte of a script it runs, makes the approval useless.
- Two retries at the same moment use the approval only once.
- An agent that tries to approve itself fails in every way that was tested.

**Proven by:** `test_an_approval_from_the_edge_to_the_edge` with the real edge, server and login service, `TestWhatMakesAnApprovalUseless`, `TestManyRetriesUseOneApproval` and `TestAnAgentCannotApproveItself` in `guard/internal/edge`, and the tests in `server/tests/live/test_live_approvals.py`.

**Not tested here:** Slack and Teams with a real account, only with a simulator. The approval link in real sessions of Claude Code and Codex.

## M20: Incidents

**Goal:** related alerts become one case with evidence.

**Depends on:** M19. **Answer first:** Q-7.

**Tasks**

- [x] M20.1 Group related events into one incident
- [x] M20.2 Add owner, status, notes and history
- [x] M20.3 Store evidence, encrypted, only for incidents
- [x] M20.4 Send alerts by email and web request
- [x] M20.5 Add a stop switch: an analyst stops one session or one agent, and its next actions are denied
- [x] M20.6 Build the incident screens

**Done when**

- One attack from the pretend company creates one incident, not dozens.
- Evidence cannot be opened without a reason, and every view is logged.
- After the stop switch is used, the session's next action does not run, shown by the marker test.

**Proven by:** `testbed/tests/test_incidents.py`: none of the 40 open attacks ever made two incidents, not even when the agent did everything 20 times. When it did it 3 times, 28 made one. The 54 normal tasks, done once, made none. `test_an_incident_from_the_edge_to_the_edge` goes the whole way with the real edge, server and object store: an attack, one incident, its evidence with a reason, the stop, a restart, and the lift. `TestNoCommandRunsAfterTheStop` in `guard/cmd/pharos-edge/stop_test.go` is the marker test.

**What an attack does not open:** most attacks that are stopped once open no incident. One stop is not a case.

**Not tested here:** alerts with a real mail provider or a real receiver, another object store than SeaweedFS, and a stop in real sessions of Claude Code and Codex.

## M21: Privacy controls and My activity

**Goal:** employees can see what is recorded about them, and data is deleted on time.

**Depends on:** M20. **Read first:** blueprint section 14, security section 6.

**Tasks**

- [x] M21.1 Delete data automatically by type and age
- [x] M21.2 Ask for a reason before showing someone's session, and log every view
- [x] M21.3 Build My activity for every employee
- [x] M21.4 Export and delete one person's data on request
- [x] M21.5 Build the data map: which agents touched which kinds of data, and where it went
- [x] M21.6 Write a notice for employees that a company can adapt

**Done when**

- Old data is gone from every store, including backups that the project controls. It makes none before M30, which has to follow the same times.
- Every view of another person's data appears in the access log.
- No screen, endpoint or report ranks or scores people.

**Proven by:** `server/tests/live/test_live_cleaner.py` with the real databases: old texts, events, sessions, reports, requests, incidents and lines of the log are gone, newer ones and another company keep everything, and an approved request goes from the approval to its end, also with a batch that still waits in the queue. `test_every_view_is_in_the_log` in `server/tests/live/test_live_privacy.py` goes through each way to read data of somebody else, and `test_somebody_decided_about_every_route` fails when a later module adds one without a decision. `test_nothing_ranks_people` looks at the queries and fields. It cannot see a ranking that a program makes from single rows, so two reviews looked for that too.

**Not tested here:** how the days pass by themselves, because the tests write old times into the databases. How long deleted rows stay on the disk. The notice for employees has not been read by a lawyer.

## M22: Policy editor, simulation and Stage 3 check

**Goal:** an admin can change a policy safely without writing Cedar.

**Depends on:** M21. **Read first:** blueprint section 7, contracts sections 11 and 12.

**Tasks**

- [x] M22.1 Build the starter templates from blueprint section 7 in plain language
- [x] M22.2 Build the policy editor
- [x] M22.3 Test a policy on past events with `pharos-decision`, and show what it would have stopped
- [x] M22.4 Show silent mode results
- [x] M22.5 Require a second person before publishing, and add roll back
- [ ] M22.6 Run the Stage 3 test with non-technical people

**Done when**

- The simulation gives the same verdicts as the edge for the same events.
- One person alone cannot publish a policy.
- Stage 3 exit: in a test with at least 5 non-technical people, most fix a stopped task without help. The real number is written down.

**Still open:** nobody has done the [Stage 3 test](stage3-test.md) yet. It needs people. It can be done on the same day as the reading test of M18.

**The first two lines are proven.** `TestDecidingAgainIsWhatTheEdgeDoes` in `guard/internal/edge` lets real edges with different policies decide the same made-up questions, and then decides each recorded one again with the policies of the others. The answer is what the other edge really did, or the question is counted as unknown. `server/tests/live/test_live_policies.py` goes the whole way with the real databases, from a draft to the computer of an employee and back. There, the person who made a change gets 403, and the database refuses a bundle without a second person, also when the API is not asked.

**Good to know**

- An operator with the keys of the server can still publish alone. That is needed for the first policies.
- The test on past events says what would have changed, one action at a time. It cannot know what an agent would have done after a stop.
- Events from before message version 1.1 cannot be decided again, so a test only counts them.
- A policy that names one person cannot be tested, made, switched or removed in the dashboard.
- Older sets are listed for ever. A company that publishes very often gets a long list.

---

# Stage 4: Enterprise reach

**Finished when:** the system survives a failure test at 260 events a second.

A connector tested only against a simulator must say so in the README.

## M23: Claude apps for Enterprise

**Goal:** cover Claude's web, desktop and browser apps through one company-wide hook.

**Depends on:** M22. It was started on 28 December 2026, while M22 only waited for the test with people. **Answer first:** Q-4. **Read first:** connectors section 7.

**Tasks**

- [x] M23.1 Read the source pages again and build a simulator from them
- [x] M23.2 Check signatures and refuse old or repeated requests
- [x] M23.3 Answer `prompt`, `tool_call` and `file` events from `pharos-decision`
- [x] M23.4 Keep session labels on the server
- [x] M23.5 Import history through the Compliance API

**Done when**

- A forged, old or repeated request is refused.
- 95% of answers take less than 300 ms at 260 requests a second (target, see D-009).
- The README says whether a real Enterprise account was used.

**Result (28 December 2026):** no real Enterprise account was used, only a [pretend cloud](../testbed/src/pharos_testbed/vendor_cloud.py). Forged, old and repeated requests are refused, also when eight arrive at once. In six runs, 95% of the answers took 101 to 108 ms at 260 requests a second. On a busy laptop earlier versions missed the goal, and the [report](benchmarks/vendor-cloud.md) says so. The [guide](vendor-cloud.md) shows how to connect it.

## M24: Copilot Studio

**Goal:** check tool calls planned by Copilot Studio agents.

**Depends on:** M23. **Answer first:** Q-4. **Read first:** connectors section 8.

**Tasks**

- [x] M24.1 Build a simulator from the source page
- [x] M24.2 Add both endpoints and the Entra token check
- [x] M24.3 Answer well inside 1 second, because a late answer counts as allow
- [x] M24.4 Raise an alert whenever an answer was late

**Done when**

- 99% of answers take less than 700 ms at 260 requests a second (target, see D-009).
- A token meant for another service is refused.

**Result (29 December 2026):** no real account was used, only a [pretend Copilot Studio](../testbed/src/pharos_testbed/studio_cloud.py) with a pretend Microsoft login. In five runs, 99% of the answers took 70 to 363 ms at 260 requests a second, see the [report](benchmarks/vendor-cloud.md#copilot-studio). A token for another service, app, company or time is refused, and so is one of a user or with another key. The [guide](vendor-cloud.md#microsoft-copilot-studio) shows how to connect it.

## M25: GitHub Copilot and Cursor

**Goal:** two more coding agents through the shared hook command.

**Depends on:** M22. **Read first:** connectors section 9.

**Tasks**

- [x] M25.1 Read both source pages in full and replace every Summary mark
- [x] M25.2 Add the Copilot connector
- [x] M25.3 Add the connectors for the two programs that Cursor has become, always so that a failing hook stops the action
- [x] M25.4 Run every Stage 1 scenario through each of them
- [ ] M25.5 Try the connector for Cursor in the real app, with the test in connectors section 9. It needs an account

**Done when**

- The marker test passes in both.
- Their limits are shown in the dashboard through the protection level.

**So far (1 January 2027):** GitHub Copilot and the terminal program of Grok Build, which Cursor has become, are done and pass the marker test with the real programs and a stand-in for the model. No account was used. A real account and VS Code were not tried for Copilot (F-24). The connector for the desktop app, the old Cursor, is built from the vendor's page and only tried in an imitation. **M25 stays open until M25.5** (F-25).

## M26: ChatGPT Enterprise logs

**Goal:** include ChatGPT Enterprise in the history, clearly marked as monitor only.

**Depends on:** M22. It was started on 2 January 2027, while M22 only waited for the test with people. **Answer first:** Q-4. **Read first:** connectors section 10.

**Tasks**

- [x] M26.1 Read the source page in full and build a simulator
- [x] M26.2 Copy records continuously, and continue after a stop without gaps
- [x] M26.3 Run detection on the records afterwards

**Done when**

- Stopping the importer for a day loses nothing.
- No screen suggests that Pharos can block ChatGPT.

**Proof (2 January 2027):** `server/tests/test_vendor_logs.py` stops the importer for a day of 144 files and misses nothing, with pages of 1, 3 and 100 files. `test_live_vendors.py` has the whole way with the real services, and there the server refuses a stop. `dashboard/browser/vendors.spec.ts` looks at the screens. All of it was with a pretend ChatGPT (F-26).

## M27: Agent libraries

**Goal:** the same one-line protection for the OpenAI Agents SDK, and a check on what the model says in both libraries.

**Depends on:** M22. **Read first:** connectors section 11.

**Tasks**

- [ ] M27.1 Add the OpenAI Agents SDK guardrails
- [ ] M27.2 Send model and output checkpoints from LangChain and the OpenAI Agents SDK
- [ ] M27.3 List the tools that the OpenAI Agents SDK does not let Pharos see

**Done when**

- The marker test passes for the OpenAI Agents SDK, and still passes for LangChain.
- Each adapter is a thin layer on the Python SDK, with no decision logic of its own.

## M28: Browser extension

**Goal:** protect non-technical people who use AI chat websites.

**Depends on:** M22.

**Tasks**

- [ ] M28.1 Choose the supported sites and read their terms
- [ ] M28.2 Check text and files before they are sent
- [ ] M28.3 Show the coaching message on the page
- [ ] M28.4 Notice when a site changes and the extension no longer works
- [ ] M28.5 Install through company browser management

**Done when**

- Text with a test secret is stopped on every supported site.
- When a site changes, Pharos shows it as not protected instead of staying silent.
- The extension asks for the fewest browser permissions that work.

## M29: Company integration

**Goal:** fit into the tools a company already has.

**Depends on:** M22.

**Tasks**

- [ ] M29.1 Send events and incidents to security monitoring tools
- [ ] M29.2 Add SAML sign-in
- [ ] M29.3 Add automatic creation and removal of users (SCIM)
- [ ] M29.4 Add an audit export

**Done when**

- A person removed in the company directory loses access within minutes.
- An export contains no unredacted private data.

## M30: Production and Stage 4 check

**Goal:** a company can run Pharos and trust it to stay up.

**Depends on:** M23 to M29.

**Tasks**

- [ ] M30.1 Write the Helm chart, with two or more copies of each service
- [ ] M30.2 Add metrics, traces (OpenTelemetry) and alerts for Pharos itself
- [ ] M30.3 Test backup and restore. A backup is deleted after the time of `previews`, and a restore repeats the deletions that people asked for ([contracts.md](contracts.md#how-long-data-is-kept))
- [ ] M30.4 Test upgrading with no lost events
- [ ] M30.5 Run the load and failure test
- [ ] M30.6 Write the operator guide

**Done when**

- Stage 4 exit: at 260 events a second, stopping any one service or machine loses no accepted event, and the edge keeps deciding.
- A restore from backup was really done, and the time it took is written down.

---

# Stage 5: Intelligence

**Finished when:** the intent model beats a simple baseline on attacks it has never seen.

## M31: Intent check

**Goal:** notice when an action does not serve what the person asked for.

**Depends on:** M30. **Read first:** blueprint section 6.

**Tasks**

- [ ] M31.1 Build pairs of requests and actions from the pretend company
- [ ] M31.2 Set a simple baseline first
- [ ] M31.3 Train a small model, and split the data so that test attacks are of new kinds
- [ ] M31.4 Calibrate it, and let it answer "not sure"
- [ ] M31.5 Use only the person's own messages as the goal
- [ ] M31.6 Run it silently, then as a warning, then as a request for approval

**Done when**

- It beats the baseline on unseen kinds of attack, with the margin of error shown.
- Text in a file or web page cannot change the goal, shown by a test.
- It never blocks alone.

## M32: Behaviour baselines

**Goal:** notice when an agent suddenly behaves differently.

**Depends on:** M30.

**Tasks**

- [ ] M32.1 Describe normal behaviour for each agent and team, never for one person
- [ ] M32.2 Detect unusual actions, targets and amounts
- [ ] M32.3 Explain each alert in plain words

**Done when**

- Planted changes in behaviour are found, and the number of false alerts per week is measured.
- No baseline exists for an individual employee.

## M33: Agent discovery

**Goal:** find agents and MCP servers that nobody registered.

**Depends on:** M30.

**Tasks**

- [ ] M33.1 Look for known agents and MCP settings on enrolled devices
- [ ] M33.2 Show unknown agents in the agent list
- [ ] M33.3 Offer to connect or to allow each one

**Done when**

- Test agents that were installed on purpose are found.
- It reads only the settings it needs, and the documents say exactly which.

## M34: Policy suggestions

**Goal:** suggest better policies from what really happened.

**Depends on:** M32.

**Tasks**

- [ ] M34.1 Find policies that stop too much, using "this was wrong" reports and approvals
- [ ] M34.2 Find risky actions that no policy covers
- [ ] M34.3 Show every suggestion with its simulation result

**Done when**

- A suggestion is never applied by itself.
- Someone who sends many false reports cannot weaken a policy.

## M35: Red team, outside review and Stage 5 check

**Goal:** let others try to break it, and publish what they find.

**Depends on:** M31 to M34.

**Tasks**

- [ ] M35.1 Turn every attack so far into an automatic suite
- [ ] M35.2 Attack Pharos itself: the edge, the API, the signing and the dashboard
- [ ] M35.3 Ask someone who did not build it to review it
- [ ] M35.4 Compare the results with the OWASP table in blueprint section 15, and correct the table
- [ ] M35.5 Publish the final report

**Done when**

- Stage 5 exit: the intent model beats the baseline on unseen attacks, in a run that others can repeat.
- Every serious finding is fixed or listed openly.
