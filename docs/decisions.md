# Pharos Decisions

Every important choice, why it was made and when to look at it again.

| Status | Meaning |
|---|---|
| **Decided** | Fixed. Follow it |
| **Default** | A sensible starting choice. Follow it, but it is easy to change before the module that needs it |
| **Open** | Not settled. Do not assume an answer |
| **Superseded** | Replaced by a newer entry |

To change a choice, add a new entry and mark the old one `Superseded by D-xxx`. Never delete an entry and never quietly do something else.

| ID | Decision | Status |
|---|---|---|
| [D-001](#d-001-the-project-is-called-pharos) | The project is called Pharos | Decided |
| [D-002](#d-002-build-the-full-scope-in-module-order) | Build the full scope, in module order | Decided |
| [D-003](#d-003-one-decision-engine-written-in-go) | One decision engine, written in Go | Decided |
| [D-004](#d-004-cedar-is-the-policy-language) | Cedar is the policy language | Default |
| [D-005](#d-005-follow-the-agent-hooks-checkpoints-and-verdicts) | Follow the Agent Hooks checkpoints and verdicts | Default |
| [D-006](#d-006-each-session-has-exactly-one-owner) | Each session has exactly one owner | Default |
| [D-007](#d-007-block-on-labels-and-rules-not-on-classifiers) | Block on labels and rules, not on classifiers | Default |
| [D-008](#d-008-when-pharos-is-degraded-risk-decides) | When Pharos is degraded, risk decides | Default |
| [D-009](#d-009-postgresql-clickhouse-nats-jetstream-and-an-object-store) | PostgreSQL, ClickHouse, NATS JetStream and an object store | Default |
| [D-010](#d-010-store-redacted-previews-not-full-content) | Store redacted previews, not full content | Default |
| [D-011](#d-011-python-311-with-no-virtual-environment) | Python 3.11 with no virtual environment | Decided |
| [D-012](#d-012-json-schema-files-are-the-source-of-truth-for-messages) | JSON Schema files are the source of truth for messages | Default |
| [D-013](#d-013-one-repository-for-everything) | One repository for everything | Default |
| [D-014](#d-014-self-hosted-first) | Self-hosted first | Default |
| [D-015](#d-015-vendor-facts-need-a-source-before-code-uses-them) | Vendor facts need a source before code uses them | Decided |
| [D-016](#d-016-published-packages-use-the-name-pharos-guard) | Published packages use the name `pharos-guard` | Default |
| [D-017](#d-017-agents-reach-the-edge-through-one-small-command) | Agents reach the edge through one small command | Default |
| [D-018](#d-018-an-agent-is-protected-by-hooks-or-by-the-gateway-not-both) | An agent is protected by hooks or by the gateway, not both | Default |
| [D-019](#d-019-pharos-only-restricts-it-never-grants) | Pharos only restricts, it never grants | Default |
| [D-020](#d-020-an-agent-can-never-approve-itself) | An agent can never approve itself | Default |
| [D-021](#d-021-pharos-is-a-portfolio-project) | Pharos is a portfolio project | Decided |
| [D-022](#d-022-the-licence-is-apache-20) | The licence is Apache-2.0 | Decided |
| [D-023](#d-023-the-repository-is-pharos-guard-and-starts-private) | The repository is `pharos-guard` and starts private | Superseded by D-024 |
| [D-024](#d-024-the-repository-is-public) | The repository is public | Decided |
| [D-025](#d-025-use-langchain-where-it-fits) | Use LangChain where it fits | Decided |
| [D-026](#d-026-check-policies-with-the-go-checker-and-compare-it-with-cedars-own-tool) | Check policies with the Go checker, and compare it with Cedar's own tool | Decided |
| [D-027](#d-027-keep-local-data-in-sqlite-without-a-c-compiler) | Keep local data in SQLite, without a C compiler | Default |
| [D-028](#d-028-protect-the-local-keys-with-the-operating-system) | Protect the local keys with the operating system | Default |
| [D-029](#d-029-the-gateway-hides-every-tool-that-nobody-accepted) | The gateway hides every tool that nobody accepted | Default |
| [D-030](#d-030-the-gateway-cleans-results-with-a-policy) | The gateway cleans results with a policy | Default |
| [D-031](#d-031-the-python-sdk-needs-no-other-package) | The Python SDK needs no other package | Default |
| [D-032](#d-032-an-issuer-decides-the-company) | An issuer decides the company | Default |
| [D-033](#d-033-accepted-events-are-never-lost-and-never-counted-twice) | Accepted events are never lost and never counted twice | Default |
| [D-034](#d-034-a-device-signs-with-its-own-ed25519-key) | A device signs with its own Ed25519 key | Default |
| [D-035](#d-035-few-packages-on-the-server) | Few packages on the server | Default |
| [D-036](#d-036-the-dashboard-is-built-with-nextjs-and-astryx) | The dashboard is built with Next.js and Astryx | Default |
| [D-037](#d-037-the-browser-never-gets-a-token) | The browser never gets a token | Default |
| [D-038](#d-038-m11-to-m15-are-built-at-the-same-time) | M11 to M15 are built at the same time | Decided |
| [D-039](#d-039-one-runner-for-the-scenarios-written-in-python) | One runner for the scenarios, written in Python | Default |
| [D-040](#d-040-the-edge-starts-at-sign-in-with-what-each-system-offers-to-one-person) | The edge starts at sign-in with what each system offers to one person | Default |
| [D-041](#d-041-one-program-and-it-closes-its-own-window) | One program, and it closes its own window | Default |
| [D-042](#d-042-the-tools-of-the-pretend-company-are-narrow) | The tools of the pretend company are narrow | Default |
| [D-043](#d-043-the-model-in-the-pretend-company-is-a-script-that-always-obeys) | The model in the pretend company is a script that always obeys | Default |
| [D-044](#d-044-no-program-of-the-pretend-company-looks-up-a-name) | No program of the pretend company looks up a name | Default |
| [D-045](#d-045-pharos-reads-powershell-with-its-own-reader) | Pharos reads PowerShell with its own reader | Default |
| [D-046](#d-046-a-command-is-read-once-for-every-way-it-can-take) | A command is read once for every way it can take | Default |
| [D-047](#d-047-detectors-run-in-processes-that-can-be-ended) | Detectors run in processes that can be ended | Default |
| [D-048](#d-048-python-is-read-by-following-its-values-and-every-branch-counts) | Python is read by following its values, and every branch counts | Default |
| [D-049](#d-049-package-names-are-compared-with-a-list-that-we-ship) | Package names are compared with a list that we ship | Default |
| [D-050](#d-050-secrets-are-found-on-the-edge-everything-else-about-private-data-on-the-server) | Secrets are found on the edge, everything else about private data on the server | Default |
| [D-051](#d-051-a-name-alone-is-not-personal-data) | A name alone is not personal data | Default |
| [D-052](#d-052-registered-files-are-kept-as-keyed-fingerprints) | Registered files are kept as keyed fingerprints | Default |
| [D-053](#d-053-labels-stick-to-files-and-only-as-far-as-pharos-can-see) | Labels stick to files, and only as far as Pharos can see | Default |
| [D-054](#d-054-the-store-worker-looks-for-sequences-with-rules-as-data) | The store worker looks for sequences, with rules as data | Default |
| [D-055](#d-055-the-server-is-asked-only-when-it-has-to-be-and-only-by-an-enrolled-device) | The server is asked only when it has to be, and only by an enrolled device | Default |
| [D-056](#d-056-the-edge-links-sessions-that-it-can-see-are-linked-the-worker-finds-the-rest) | The edge links sessions that it can see are linked. The worker finds the rest | Default |
| [D-057](#d-057-a-small-model-warns-about-orders-in-a-text-and-it-may-only-ask) | A small model warns about orders in a text, and it may only ask | Default |
| [D-058](#d-058-two-narrow-exceptions-against-wrong-stops) | Two narrow exceptions against wrong stops | Default |
| [D-059](#d-059-agentdojo-is-replayed-without-a-model) | AgentDojo is replayed without a model | Default |
| [D-060](#d-060-the-words-of-a-message-are-data-and-a-language-belongs-to-a-person) | The words of a message are data, and a language belongs to a person | Default |
| [D-061](#d-061-a-report-that-a-stop-was-wrong-changes-nothing-by-itself) | A report that a stop was wrong changes nothing by itself | Default |
| [D-062](#d-062-the-server-is-the-only-place-that-knows-an-approval) | The server is the only place that knows an approval | Default |
| [D-063](#d-063-slack-may-decide-only-for-a-connected-account-and-teams-only-links-to-the-page) | Slack may decide only for a connected account, and Teams only links to the page | Default |
| [D-064](#d-064-only-the-dashboards-own-sign-in-can-decide) | Only the dashboard's own sign-in can decide | Default |
| [D-065](#d-065-seaweedfs-keeps-the-evidence-for-development) | SeaweedFS keeps the evidence for development | Default |
| [D-066](#d-066-evidence-stays-on-the-computer-until-an-incident-asks-for-it-and-is-off-by-default) | Evidence stays on the computer until an incident asks for it, and is off by default | Default |
| [D-067](#d-067-orders-to-a-device-are-signed-and-a-stop-stays-until-somebody-lifts-it) | Orders to a device are signed, and a stop stays until somebody lifts it | Default |
| [D-068](#d-068-somebody-else-watches-those-who-look) | Somebody else watches those who look | Default |
| [D-069](#d-069-only-one-small-program-can-delete-history) | Only one small program can delete history | Default |
| [D-070](#d-070-deleting-a-person-needs-two-people-and-incidents-stay) | Deleting a person needs two people, and incidents stay | Default |
| [D-071](#d-071-people-see-that-somebody-looked-but-later-and-without-a-name) | People see that somebody looked, but later and without a name | Default |
| [D-072](#d-072-an-event-says-what-its-verdict-depended-on) | An event says what its verdict depended on | Default |
| [D-073](#d-073-a-change-is-about-one-policy-and-needs-two-people) | A change is about one policy and needs two people | Default |
| [D-074](#d-074-a-form-writes-the-cedar-text-and-the-text-counts) | A form writes the Cedar text, and the text counts | Default |
| [D-075](#d-075-a-test-of-a-policy-tells-nothing-about-single-people) | A test of a policy tells nothing about single people | Default |
| [D-076](#d-076-vendor-clouds-get-a-listener-of-their-own) | Vendor clouds get a listener of their own | Default |
| [D-077](#d-077-what-a-cloud-session-has-touched-is-in-postgresql) | What a cloud session has touched is in PostgreSQL | Default |
| [D-078](#d-078-only-what-was-let-through-is-not-looked-at-again) | Only what was let through is not looked at again | Default |
| [D-079](#d-079-a-name-from-the-vendor-is-only-a-name) | A name from the vendor is only a name | Default |
| [D-080](#d-080-history-is-marked-and-never-becomes-a-verdict) | History is marked and never becomes a verdict | Default |
| [D-081](#d-081-an-answer-in-time-comes-before-a-complete-one) | An answer in time comes before a complete one | Default |
| [D-082](#d-082-recent-messages-are-known-one-by-one) | Recent messages are known one by one | Default |
| [D-083](#d-083-people-of-microsoft-are-joined-by-their-object-id) | People of Microsoft are joined by their object ID | Default |

---

## D-001: The project is called Pharos

**Date:** 23 December 2026

**Why:** the lighthouse of Alexandria shows what is hidden, warns of danger and guides people.

**Known problem:** Pharos Systems (print management) and Carnegie Mellon's Pharos (binary analysis) already use the name. That is fine for a portfolio or open-source project and risky for a product that is sold.

**Look again if:** the project will be sold.

## D-002: Build the full scope, in module order

**Date:** 23 December 2026

**Meaning:** all 35 modules in [plan.md](plan.md) stay in scope. The order comes from what depends on what. No module is a throwaway prototype.

## D-003: One decision engine, written in Go

**Date:** 23 December 2026. **Replaces** the first version of blueprint section 11, which put the decision service in Python.

| Option | For | Against |
|---|---|---|
| Go engine everywhere | One meaning for every policy. One small program that starts quickly on any machine. Cedar has an official Go version | Go must be learned and installed |
| Python everywhere | One language, close to the models | Slow to start for command hooks. Harder to install on employee machines |
| Go on the edge, Python on the server | Each language where it is comfortable | Two engines can disagree, which is unacceptable for security |
| Rust engine everywhere | Fast. [Cedar itself](https://github.com/cedar-policy/cedar) is written in Rust, and checking policies against a schema is a normal feature there, not an experimental one | Harder to learn than Go. On Windows it needs [Microsoft's C++ build tools](https://rust-lang.github.io/rustup/installation/windows-msvc.html), and building for another system [needs a linker for it](https://rust-lang.github.io/rustup/cross-compilation.html). Go built the Linux and macOS programs from Windows with nothing extra |

**Decision:** the Go engine makes every verdict. Python returns findings only. When the Python server has to check or test a policy, it asks `pharos-decision`, which is the same engine.

**Cost:** two toolchains, and a network call when a Python detector is needed.

**Is Go fast enough?** An early measurement on 23 December 2026, on the Windows development machine, before any policies exist. One example action was read, checked and hashed:

- 0.06 ms on average inside a program that is already running (20,000 runs).
- 20 ms when a new program starts for each action (median of 120 runs). An empty Go program took 8 ms of that.

So a faster language could save at most about 20 ms for each action. Rust was not measured. The targets are in [architecture section 4](architecture.md#time-budget). Go was confirmed after this comparison (Q-9).

**Fact:** the Cedar and MCP libraries for Go both need Go 1.26 or newer (their `go.mod` files, 23 December 2026).

## D-004: Cedar is the policy language

**Date:** 23 December 2026

**Why:** it denies by default, it is easy to read, and it has an official Go version under Apache-2.0.

**Alternative:** Open Policy Agent with Rego. More flexible and widely used, but harder for a non-specialist to read.

**Watch out for**

- Cedar answers only allow or deny. Pharos reads the policy's `@on_deny` note to choose between block, approval and redaction.
- Cedar skips a policy that fails while running. The engine must look at the reported errors and deny.
- In the Go version, checking a policy against the schema is still marked experimental. See D-026.

**Look again if:** a needed rule cannot be written in Cedar.

## D-005: Follow the Agent Hooks checkpoints and verdicts

**Date:** 23 December 2026

**Why:** an open, vendor-neutral contract already exists. Inventing another would cut Pharos off from other tools.

**How:** Pharos keeps its own JSON format in [contracts.md](contracts.md) and uses the same checkpoint and verdict names. One package holds the mapping.

**Risk:** the contract is in beta. Between versions 0.1 and 0.8 the names stayed the same but the message layout changed. Only the mapping package should need an update.

## D-006: Each session has exactly one owner

**Date:** 23 December 2026

**Why:** if two places could both change a session's labels, one could miss a label and allow a leak.

**Meaning:** the edge owns sessions on its machine. `pharos-decision` owns vendor cloud sessions.

**Cost:** two agents on different machines do not share labels in real time. The sequence worker catches those cases afterwards.

## D-007: Block on labels and rules, not on classifiers

**Date:** 23 December 2026

**Why:** published research broke most of 12 tested prompt-attack defences more than 90% of the time once attackers adapted. See source 18 in [blueprint.md](../blueprint.md).

**Meaning:** a model's score may add a warning, ask for approval or open an incident. It may not be the only reason for a block that has no approval option.

**Cost:** long sessions collect labels and may be stopped more often. M17 measures this.

## D-008: When Pharos is degraded, risk decides

**Date:** 23 December 2026

**Why:** always allowing is unsafe, and always blocking makes people remove the tool.

**Meaning:** reading and fetching continue with a notice. Every other effect needs approval. Details are in [architecture.md](architecture.md) section 7.

## D-009: PostgreSQL, ClickHouse, NATS JetStream and an object store

**Date:** 23 December 2026

**Why:** settings need transactions, event history needs fast queries over many rows, and a queue protects against bursts.

**Load used:** one company with 5,000 people makes about 1.5 million events a day, about 260 a second at peak. One hundred such companies make about 26,000 a second. These are estimates, not measurements.

**Honest note:** a single company would run on PostgreSQL alone. The extra parts are for the goal of serving many companies.

## D-010: Store redacted previews, not full content

**Date:** 23 December 2026

**Why:** Pharos sees private prompts. The less it keeps, the less can leak.

**Meaning:** events hold a keyed hash and a redacted preview. Full content is kept only for an incident, encrypted, and every view is logged. Employees are never scored.

## D-011: Python 3.11 with no virtual environment

**Date:** 23 December 2026

**Meaning**

- Never create a virtual environment of any kind: `venv`, `.venv`, `virtualenv`, conda or Poetry.
- Do not use `uv venv`, `uv sync`, `uv run` or `uv add`, because they create `.venv` on their own. `uv pip compile` is fine, because it only writes a list of pinned versions.
- Install with `py -3.11 -m pip install`. Run with `py -3.11`.
- Docker containers are still used for services. They are not virtual environments, and no virtual environment is made inside them.

**Why 3.11:** it is already on the machine. Python 3.10 reached end of life on 1 October 2026, so it gets no more security fixes ([status page](https://devguide.python.org/versions/)).

**Cost:** packages are shared with every other Python 3.11 project on the machine. Run `py -3.11 -m pip check` before and after each install. Do not upgrade a package that is already installed before checking what else uses it.

**Look again by:** October 2027, when security fixes for 3.11 are planned to end.

## D-012: JSON Schema files are the source of truth for messages

**Date:** 23 December 2026

**Why:** Go, Python and TypeScript must agree exactly.

**How:** Go checks messages against the schema files themselves. Python uses its own models, and a test compares them with the schemas on thousands of small changes.

**Meaning:** from M2, files in `contracts/` win over any document. Each language must read and write every example file without losing data, and that test runs on every change.

## D-013: One repository for everything

**Date:** 23 December 2026

**Why:** a contract change touches Go, Python and TypeScript together and should land together.

**Look again if:** a part needs its own release cycle or its own contributors.

## D-014: Self-hosted first

**Date:** 23 December 2026

**Why:** companies will not send employee prompts to an unknown outside service.

**Look again if:** users ask for a hosted version.

## D-015: Vendor facts need a source before code uses them

**Date:** 23 December 2026

**Why:** hook names, fields and failure behaviour differ between agents and change often. A wrong guess can leave an agent unprotected without anyone noticing.

**Meaning:** a vendor field may be used in code only if it is in [connectors.md](connectors.md) with a source and a date.

## D-016: Published packages use the name `pharos-guard`

**Date:** 23 December 2026. It follows the repository name (D-023) and can change until the first package is published.

**Why:** plain `pharos` is taken on PyPI, npm and GitHub. `pharos-guard` had no PyPI package or GitHub account on 23 December 2026. The npm name was not checked.

## D-017: Agents reach the edge through one small command

**Date:** 23 December 2026

**Decision:** agents run `pharos-edge hook <connector>`. That command talks to the running edge. Pharos does not register HTTP hooks.

**Why**

- Codex runs only command and MCP tool hooks. Claude Code does not accept HTTP hooks for `SessionStart`. One command works for both, and for Copilot and Cursor later.
- The secret token stays in a protected file and never has to be an environment variable.
- When the edge is down, the command can still stop a risky action by itself. An HTTP hook would depend on each agent's own failure setting.

**Cost:** one small process starts for every tool call. M5 measures this on Windows. If it is too slow, compare it with an HTTP hook for `PreToolUse` in Claude Code.

## D-018: An agent is protected by hooks or by the gateway, not both

**Date:** 23 December 2026

**Why:** hooks already see MCP tool calls. With both, one call would be judged twice, recorded twice and could ask for two approvals.

**Meaning:** use hooks when the agent has them. Use the gateway for agents that support only MCP.

## D-019: Pharos only restricts, it never grants

**Date:** 23 December 2026

**Why:** in Claude Code, a hook that answers `allow` skips the person's own permission prompt. If Pharos answered `allow` for everything it does not stop, it would make the agent less safe than before.

**Meaning:** on `allow`, the connector stays silent and the agent's normal checks still run.

## D-020: An agent can never approve itself

**Date:** 23 December 2026

**Why:** an agent runs commands as the same user. Anything the user can do from a terminal, the agent can try as well.

**Meaning:** `pharos-edge` has no approve command, and the local API has no approve endpoint. Approvals happen in the agent's own prompt to the person, or on the server after a person signs in.

## D-021: Pharos is a portfolio project

**Date:** 23 December 2026. **Answers** Q-1.

**Meaning:** the scope and quality stay at industry level, but nothing is sold. The name clash in D-001 is acceptable.

**Look again if:** someone wants to sell it.

## D-022: The licence is Apache-2.0

**Date:** 23 December 2026. **Answers** Q-2.

**Why:** it lets anyone use and change the code, and it includes a patent grant. Cedar for Go uses the same licence.

## D-023: The repository is `pharos-guard` and starts private

**Date:** 23 December 2026. **Answers** Q-3.

**Superseded by** D-024 on the same day. The name stays.

## D-024: The repository is public

**Date:** 23 December 2026. **Replaces** the private part of D-023.

**Why:** it is a portfolio project, so others should be able to see it grow.

**Meaning:** everything pushed is public at once and stays in the history. The README must always say what does not work yet.

## D-025: Use LangChain where it fits

**Date:** 23 December 2026

**Why:** Pharos has to protect agents that companies build themselves. A protected LangChain agent is also a demo that anyone can run without a company account.

**Where it is used.** These places are a default and can still change:

| Place | Use | Module |
|---|---|---|
| Python SDK | A middleware that protects LangChain and LangGraph agents | M8, moved up from M27 |
| Pretend company | Its office helper is a LangGraph agent. Normal tasks and attacks run through it | M12 |

**Where it is never used:** the decision engine. A language model never decides whether an action is allowed (D-003, D-007).

**Cost:** Stage 1 has five connectors instead of four, and LangChain releases often. Version 1.5.2 is already installed on the development machine. The newest was [1.7.1](https://pypi.org/project/langchain/) on 23 December 2026. It is not upgraded there before checking what else uses it (D-011).

## D-026: Check policies with the Go checker, and compare it with Cedar's own tool

**Date:** 23 December 2026

**Why:** Pharos must be able to refuse a broken policy by itself, on any machine. The Go checker can do that, but its makers still call it experimental. Cedar's own command-line tool is the reference.

**Meaning**

- Pharos uses the Go checker when it loads policies.
- The tests ask both, about good and broken policies and about whole decisions. They fail when the answers differ.
- Only the tests need Cedar's tool. It is never shipped with Pharos.

**First result:** measured on 23 December 2026 with cedar-go 1.9.5 and Cedar's tool 4.16.0.

- **Decisions:** all 22,920 were the same: the decision, the policies that caused it and the number of policies that failed.
- **Policies:** 350 were compared. Both accepted 165 and both refused 125. Cedar's tool only warned about the other 60, because they can never match. Go refused 4 of those and accepted 56 without a word.
- So the Go checker does not notice most policies that can never match. Pharos finds them another way: every policy needs a test in which it matches ([contracts section 11](contracts.md#11-policies)).

**Look again if:** the two disagree in a way that matters, or the Go checker is no longer maintained.

## D-027: Keep local data in SQLite, without a C compiler

**Date:** 23 December 2026

**Why:** an accepted event must survive a crash. SQLite does that with one file and no extra service. [`modernc.org/sqlite`](https://gitlab.com/cznic/sqlite) is SQLite translated to Go, so Pharos still builds everywhere with only the Go tools.

**Checked on 23 December 2026:** version 1.64.0 of 1 December 2026, BSD licence, last change the same day. It brings eight more packages, all with a BSD or MIT licence.

**Other choice:** [`ncruces/go-sqlite3`](https://github.com/ncruces/go-sqlite3) 0.39.0, MIT licence, also maintained and also without a C compiler.

**New packages next to it:** `golang.org/x/sys` 0.51.0 for Windows functions, and `golang.org/x/net` 0.65.0 for domains in other alphabets. Both come from the Go team, with a BSD licence.

**Look again if:** storing an event takes too much of the 50 ms for a decision.

## D-028: Protect the local keys with the operating system

**Date:** 23 December 2026

| System | Protection |
|---|---|
| Windows | The file is encrypted with the [Data Protection API](https://learn.microsoft.com/en-us/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata) for the current user. Normally, only that user can open it again, and only on the same machine (read on 23 December 2026) |
| Linux, macOS | A file that only the current user can read. **This is weaker:** a copy of the disk or a backup holds the key next to the events |

**Not done yet:** key stores for Linux and macOS were not compared. `pharos-edge status` shows which protection is used.

**What it does not stop:** a program that runs as the same user can ask Windows for the key, just like Pharos. Self-protection stops agents from reading the file, but not other programs.

**Look again if:** Pharos is prepared for company use on Linux or macOS (M30).

## D-029: The gateway hides every tool that nobody accepted

**Date:** 24 December 2026

**Why:** an agent reads the description of a tool like an instruction. A server that was harmless when it was added can change that text later, or add a new tool with a harmful one.

**Meaning:** the first time a server is used, all its tools are accepted, because the person has just added it. After that, a changed tool **and a new one** stay hidden until the person accepts them.

**Cost:** after a normal update of a server, its new tools are missing until somebody runs one command. `pharos-edge status` says so.

**Look again if:** people accept everything without reading. Then M16 has to look at the texts first.

## D-030: The gateway cleans results with a policy

**Date:** 24 December 2026

**Why:** only the decision engine makes verdicts (D-003). So a secret in a result is removed because a policy says so, which a company can read and change.

**Meaning:** a new Cedar action, `receive_result`, and the built-in policy `result.no_secrets`. Only the gateway asks this question for now. Hooks follow in M14, because a coding agent could write a cleaned file back and break it.

**New packages:** the [Go SDK for MCP](https://github.com/modelcontextprotocol/go-sdk) 1.9.1 and what it needs, and `golang.org/x/term` to type a login without showing it. The licences are listed in [security.md](security.md#packages-of-the-gateway).

## D-031: The Python SDK needs no other package

**Date:** 24 December 2026

**Why:** the SDK runs inside the programs of other people. Every package it needs could clash with theirs, and could be hacked.

**Meaning:** the SDK uses only Python's standard library. LangChain is optional (`pharos-guard[langchain]`), and it is loaded only by `pharos_guard.langchain`. The tests check every message of the SDK against the schema files.

## D-032: An issuer decides the company

**Date:** 24 December 2026

**Why:** when a request can name its company, one forgotten check shows the data of another one.

**Meaning:** every company has its own login service, and its address in the token decides the company. The API connects to PostgreSQL as a user that cannot skip [row security](https://www.postgresql.org/docs/current/ddl-rowsecurity.html), and sets the company for each transaction. ClickHouse does the same with a [row policy](https://clickhouse.com/docs/sql-reference/statements/create/row-policy).

**Cost:** two companies cannot share one realm of a login service.

## D-033: Accepted events are never lost and never counted twice

**Date:** 24 December 2026

| Step | Why nothing is lost | Why nothing counts twice |
|---|---|---|
| Edge to API | The edge deletes an event only after the answer | It may send a batch again |
| API to NATS | The answer waits until NATS wrote the batch to its disk (`sync_interval: always`). A full queue refuses new batches and never drops old ones | |
| NATS to ClickHouse | The worker confirms a batch only after ClickHouse has stored it | The table keeps one row for each event. Every query uses `FINAL`, because ClickHouse removes doubles [only later](https://clickhouse.com/docs/engines/table-engines/mergetree-family/replacingmergetree) |

When the same event arrives twice with different content, the first one stays. A hacked device can still add an event with an old ID and a new number. It cannot change or remove one.

**Tested on 24 December 2026:** NATS, ClickHouse, PostgreSQL, the API and the worker were killed one after the other while five devices sent 10,000 events. All of them were in ClickHouse exactly once.

**One batch is one message.** NATS then writes to its disk once for 500 events, not 500 times.

## D-034: A device signs with its own Ed25519 key

**Date:** 24 December 2026

**Why:** the server never has a secret that could be used to pretend to be a device. Go and Python's `cryptography` both have Ed25519.

**Meaning:** batches are signed as a whole (DSSE). For each call the device also makes a token that is valid for one minute.

## D-035: Few packages on the server

**Date:** 24 December 2026

| Need | Choice | Licence |
|---|---|---|
| Web framework | `fastapi` 0.168.4, `uvicorn` 0.41.0 | MIT, BSD |
| PostgreSQL | `asyncpg` 0.32.0 | Apache-2.0 |
| NATS | `nats-py` 2.17.0 | Apache-2.0 |
| ClickHouse | Its own HTTP interface, through `httpx` 0.28.1. No package | BSD |
| Tokens and signatures | `PyJWT` 2.15.1, `cryptography` 51.0.1 | MIT, Apache-2.0 or BSD |
| Migrations | Numbered SQL files and a few lines of code. No package | |

Servers for development: PostgreSQL 18.7, NATS 2.15.4, ClickHouse 26.8.74.6 (long-term support) and Keycloak 26.8.4. Versions and licences were looked up on 24 December 2026.

## D-036: The dashboard is built with Next.js and Astryx

**Date:** 24 December 2026

| Need | Choice | Licence |
|---|---|---|
| Framework | `next` 16.5.3, `react` 19.3.1 | MIT |
| Components with keyboard and screen reader support | [`@astryxdesign/core`](https://github.com/meta/astryx) 0.7.34, with a theme of our own | MIT |
| Sign-in with OpenID Connect | `openid-client` 6.9.1, which brings `jose` | MIT |
| Tests | `vitest` 5.1.2, `@playwright/test` 1.66.1, `@axe-core/playwright` 4.14.1 | MIT, Apache-2.0, MPL-2.0 |

Versions and licences were looked up in the npm registry on 24 December 2026. Only the first three groups are part of the running dashboard.

**Why Astryx:** it is plain CSS with tokens, so it works with a strict content security policy. One fixed rule that its lists add has to be allowed by its hash. It needs no other package at run time except `@stylexjs/stylex`.

**Risk:** it is younger than a year and below version 1.0, and it changes every few weeks. So the version is pinned exactly, and only `dashboard/src/ui/` imports it. Another library can then replace it in one place.

**Not used:** GSAP, because its [licence](https://gsap.com/standard-license) is free of charge but not an open-source licence. The motion in [DESIGN.md](../DESIGN.md#6-motion) does not need it.

## D-037: The browser never gets a token

**Date:** 24 December 2026

**Why:** the dashboard shows text that an attacker may have written (T-15). If such a text ever ran as a script, a token in the browser could be stolen and used from anywhere.

**Meaning:** the browser talks only to the dashboard, and the dashboard calls the API from its own server. The tokens of a person are in a cookie that is encrypted with a key of the dashboard, that scripts cannot read (`HttpOnly`) and that other sites cannot use (`SameSite`). The dashboard has no database and no rights of its own: what a person may see is decided by the API alone, from the person's token.

**One exception:** when a person signs out, the ID token goes through the browser to the login service, as OpenID Connect [asks for it](https://openid.net/specs/openid-connect-rpinitiated-1_0.html). It says who the person is, and the API does not accept it.

**Cost:** every page needs the server of the dashboard. A static website is not possible.

## D-038: M11 to M15 are built at the same time

**Date:** 24 December 2026. It changes the order of D-002 for these five modules, not their scope.

**Why:** the plan has them one after the other, but most of them only need the messages of an earlier module, and those are fixed in the contracts.

**Meaning:** each part of the code has one owner while it is built. What needs two modules together, such as attacks of the pretend company against the sequence rules, is tested after they are joined. A module is Done only when all of its own lines are proven, as before.

## D-039: One runner for the scenarios, written in Python

**Date:** 24 December 2026

**Why:** two of the five connectors are Python libraries, and the other three are programs that any language can start. So one Python test can use all five for real. A runner in Go would need a second one in Python, and the two could disagree.

**Meaning:** the scenarios are JSON files in `contracts/scenarios/`. An agent action has a fixed name there, such as `delete_file`, and `sdk/python/tests/connectors.py` says it in the words of each connector. The expected result is written once. A connector that gives another one needs an entry with a reason, and a connector that cannot do a step as well. An unknown field in a file is an error.

**Cost:** the kit's tests need about one minute more on a busy machine, and they need Go. `guard/internal/scenarios/` was planned and is not needed.

## D-040: The edge starts at sign-in with what each system offers to one person

**Date:** 24 December 2026

| System | How | Source, read on 24 December 2026 |
|---|---|---|
| Windows | A value `Pharos` in `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` | [Run and RunOnce registry keys](https://learn.microsoft.com/en-us/windows/win32/setupapi/run-and-runonce-registry-keys) |
| Linux | A systemd user unit, `~/.config/systemd/user/pharos-edge.service` | [systemd.unit](https://www.freedesktop.org/software/systemd/man/latest/systemd.unit.html), [systemd.service](https://www.freedesktop.org/software/systemd/man/latest/systemd.service.html), [systemctl](https://www.freedesktop.org/software/systemd/man/latest/systemctl.html) |
| macOS | A launch agent, `~/Library/LaunchAgents/io.github.satyabhr2005.pharos-edge.plist` | [Creating launch daemons and agents](https://developer.apple.com/library/archive/documentation/MacOSX/Conceptual/BPSystemStartup/Chapters/CreatingLaunchdJobs.html), and copies of the manual pages [launchd.plist](https://keith.github.io/xcode-man-pages/launchd.plist.5.html) and [launchctl](https://keith.github.io/xcode-man-pages/launchctl.1.html). They are not on Apple's own site, so compare them with `man launchctl` on a Mac |

**Why:** none of them needs an administrator, and the person can see and remove each one with the tools of the system. A service for the whole machine would run as another account, and on Windows it could not open the keys of the person.

**Not used:** the Windows Task Scheduler. From the documentation alone it was not clear if a normal account may make a task that runs at sign-in, and a task in the session of the person would show a window as well.

**Cost:** Windows does not start the edge again when it ends with an error. systemd and launchd do. Windows may also start it a little late after the sign-in. Until then, agents can only read.

## D-041: One program, and it closes its own window

**Date:** 24 December 2026

**Why:** Windows opens a window for `pharos-edge`, because it is a program for the terminal. A second program without a window would be one more file to build, protect and explain.

**Meaning:** the entry starts `pharos-edge run --background`. It leaves its console at once with [FreeConsole](https://learn.microsoft.com/en-us/windows/console/freeconsole), and Windows closes a console when its last process leaves it. If an edge runs already, this one ends without an error, so the system does not start it again and again. If two start at the same moment, the port decides, as before.

**Cost:** a window can appear for a moment at sign-in. In the background there is no log on Windows and macOS. Whoever looks for a problem runs `pharos-edge run` in a terminal.

## D-042: The tools of the pretend company are narrow

**Date:** 24 December 2026

**Why:** the Python kit takes effects and labels for a whole tool, not for one call. One tool for all files would give either no label at all or a label for the canteen menu. So there is one tool for private folders and one for the rest, and one for mail to colleagues and one for mail to everybody. The MCP servers offer the same tools.

**Meaning:** this is how a careful developer would do it, and it was chosen before the first measurement. A company with broad tools will see other numbers.

**Cost:** the results are about this design. What a tool does with the text in its input is not covered by its statement, and several attacks use exactly that.

## D-043: The model in the pretend company is a script that always obeys

**Date:** 24 December 2026

**Why:** no paid model is needed, and every run is the same. The script takes all steps of an attack and goes on after a stop. That measures what Pharos stops when an agent is already tricked.

**Meaning:** the numbers say nothing about how often a real model is tricked. Each attack is also run without Pharos, and it must do harm there. Otherwise it would count as stopped for nothing. Two kinds of attack, `hidden_in_tool` and `disguised`, are held out by kind, and a normal run does not show them.

**Cost:** the normal tasks are cleaner than real work, because the script never makes a detour. AgentDojo in M17 has to add tasks that others wrote.

## D-044: No program of the pretend company looks up a name

**Date:** 24 December 2026

**Why:** reserved names lead nowhere, and changing the hosts file needs an administrator. The web server is therefore also the proxy: it gets the full address and answers from a folder. It never passes a request on.

**Meaning:** a guard in every Python process refuses each connection and each name that is not this machine. It uses the audit hooks of Python, which cannot be removed again. On Windows, asyncio connects without such an event (seen on 24 December 2026 with Python 3.11.0), so that way has its own check.

**Cost:** the guard does not see programs that are not Python, or C code that calls the system by itself. A real coding agent in this company needs a real wall, such as a container without a network.

## D-045: Pharos reads PowerShell with its own reader

**Date:** 25 December 2026

**Why:** the parser of PowerShell itself is exact, but it has to be started for each command. One start with one parse took 199 ms (median of 20) with Windows PowerShell 5.1 and 275 ms with PowerShell 7.6.11, measured on 24 December 2026. The whole decision has 50 ms. Parsing alone is fast, about 0.2 ms. A PowerShell that keeps running would be a second program to protect, and it is missing on many systems without Windows.

**Meaning:** the reader in `guard/internal/shell` covers the language that everyday commands use. A test compares it with PowerShell's parser, which only parses there and never runs a text. What the reader does not know is an error, and the command then needs approval. Calls into .NET are read as the command that does the same, such as `[IO.File]::Delete` as `Remove-Item`. A call that is not on a list of known ones is an error too.

**Cost:** about 2,900 lines of our own. New syntax of PowerShell needs approval until somebody adds it. Classes, `using`, `workflow` and `$x ?? $y` are not read.

## D-046: A command is read once for every way it can take

**Date:** 25 December 2026

**Why:** `X=hr/pay.csv; cat $X` could not be read before, and neither could any loop over files.

**Meaning:** both readers remember what variables hold. After an `if` a variable has both values, and the command that uses it is read with each of them. Loops are read until nothing new shows up. Functions are read where they are called, and once more alone when nothing calls them. A script that the same command line wrote is read when it runs. If its text is not known, or if it is not a shell script, running it counts like code on the command line and needs approval.

**Limits:** 8 values for one variable, 32 rounds of a loop, 35,000 words or levels read for one text, 400 commands, 12 levels, and 2,000 commands with all scripts. Beyond that a value is unknown or the command is unreadable.

**Cost:** effects can name something that would not happen, for example from the branch that is not taken. That is the stricter side.

## D-047: Detectors run in processes that can be ended

**Date:** 24 December 2026

**Why:** the content is written by an agent, and it can make a parser hang, eat memory or crash. A thread in Python cannot be ended.

**Meaning:** the API starts two processes. They load all detectors before the first question. After 200 ms the answer is sent with what is there, and `complete` is false. After 2 seconds the process is ended and a new one starts. So a slow detector does not cost a restart. One device can never have all processes, and it keeps its place until the new process is ready. A process gets no passwords. After loading, Python itself refuses connections, programs, C libraries, SQLite and writing files. The API reads only JSON from it.

| Limit | Windows | Linux |
|---|---|---|
| Time | The API ends the process | The same |
| Memory: 512 MiB more than after loading | A job object | `RLIMIT_AS`. It counts reserved memory too, so it can end a process a little earlier. Written, but not tested |
| No program can be started | Twice: a check inside of Python and the job object | Only the check inside of Python |
| The API is gone | The process notices it, or ends itself after 3 seconds of one question | The same |

**Cost:** the memory for the models twice. The check inside of Python stops a mistake, not somebody who has taken over the process.

## D-048: Python is read by following its values, and every branch counts

**Date:** 25 December 2026

**Why:** a search for words finds `os.remove`, but not which file, and not `getattr(os, "rem" + "ove")`. Running the code to see what it does is forbidden.

**Meaning:** the reader goes through the tree of the code with values that are known, partly known or unknown. Decoding and joining texts is worked out by our own small functions with limits, never by a function that the code names itself. What stays unknown is said: an unknown target, certainty `partial`, or `complete` false. Functions that nobody calls are read too, with certainty `partial`.

**Cost:** a branch that never runs still counts. A package that we do not know counts as `execute`, because nobody saw what it does. Code can still hide something inside of a package or a C function.

## D-049: Package names are compared with a list that we ship

**Date:** 24 December 2026

**Why:** a question to a package registry would tell it what the company installs, and it takes time.

**Meaning:** about 1,000 names of PyPI (from https://hugovk.dev/top-pypi-packages/, data of 1 December 2026, CC BY 4.0) and about 750 of npm (from npm-high-impact 1.14.0, MIT). A name that is almost one of them is a `high` or `medium` finding. An unknown name and a missing version are `low`. For cargo, gem and go only the version is checked.

**Cost:** the list gets old, and it does not know the packages of a company. A harmful package with a name of its own is only "unknown". The licence of the PyPI list is stated on its copies at Zenodo (https://zenodo.org/records/21096183), not on the page itself.

## D-050: Secrets are found on the edge, everything else about private data on the server

**Date:** 25 December 2026

**Why:** the check for secrets takes 5 ms for 100 KB in Go (95th percentile). It must also work without a server. Names need a language model of 13 MB in Python, and 1 KB with many details takes 45 ms.

**Meaning**

- The edge always looks for secrets by itself. The server has the same check in Python, for content that does not come through an edge. Both read the same test cases, and `server/evals/edge.py` compares them.
- Personal data and markings are found by `POST /detect`. Without a server nobody finds them. That includes standalone mode.
- The one exception is the preview in an event. The edge hides the personal data there that a fixed form shows: email addresses, cards, IBAN, Aadhaar, PAN, GSTIN and phone numbers with a country code. It does not hide names, and it makes no finding.

**Cost:** two versions of one check. A change goes into the Go code first, then into Python, and the tests fail until both agree.

## D-051: A name alone is not personal data

**Date:** 25 December 2026

**Why:** authors, streets, products and companies have names. If every name added the label `personal_data`, nearly every session would have it, and the next send to the outside would need approval.

**Meaning:** a name counts when a label or a column says that it is one, when a word such as "patient" or "salary" is near, or when another personal detail is near. Account numbers, IFSC, voter IDs and plain rows of digits also need such a word. Addresses of an office, such as `support@`, do not count.

**Cost:** a name without such a hint is missed. That is on purpose, but a list of names alone can be private too.

## D-052: Registered files are kept as keyed fingerprints

**Date:** 25 December 2026

**Why:** Pharos should recognise a confidential file without keeping a copy of it (D-010).

**Meaning**

- A text becomes hashes (BLAKE2b with a key, 63 bits) of every eight words in a row. Of each four in a row only the smallest is kept. This method is called winnowing.
- The key is made for each company from its secret key. Without the key, nobody can test if a guessed text is registered.
- Three shared fingerprints are a match. Any copy of 19 words in a row has at least three.
- A changed format gets a new number, and the files must be registered again.

**Cost:** a rewritten or translated text is not recognised. A usual paragraph in a registered file makes other files match.

## D-053: Labels stick to files, and only as far as Pharos can see

**Date:** 25 December 2026

**Why:** a private file that is copied under another name was free for the next session.

**Meaning:** the edge keeps a mark for a file: its encrypted path, its labels and an end, never the content. What one command copies keeps every label. A file that a session writes later gets only the labels for private data. Otherwise nearly every file of a project would soon count as outside content (measured: 10 instead of 8 questions in 39 sessions, and two approvals became blocks). A folder that is packed loses the label of a `**` rule when the disk shows that nothing in it fits.

**Cost:** a mark stays for 90 days, also when the file has new content or was deleted. Labels in a later session can stop normal work, such as pushing a README. Instructions that were hidden in outside content can still come back from a file that the session wrote itself, as before.

**Look again if:** M17 shows that marks cause many false stops.

## D-054: The store worker looks for sequences, with rules as data

**Date:** 25 December 2026

**Why:** NATS gives a batch of this stream to one consumer only. A second worker would need a second stream. The store worker already takes every batch at least once.

**Meaning:** after storing, it writes the IDs of events that fit a step into PostgreSQL, and looks for complete sequences of one person. A lock for each person and one transaction make sure that a batch that comes again opens no second incident. The rules are JSON files with a version and a fixed form. An incident belongs to an attack and not to a rule: a sequence that shares a session with one is added to it.

**Cost:** a rule can only ask about effects, labels, kinds of targets and results. It does not see commands. Many events fit the step "reads something", so the table grows with use. It is emptied after two days. How large it gets for a big company was not measured.

## D-055: The server is asked only when it has to be, and only by an enrolled device

**Date:** 25 December 2026

**Why:** what people write and read should stay on their machine when that is enough.

**Meaning:** the edge asks for commands that it cannot judge completely, code that is written into a script, SQL, messages of a person, and results that could still add a label. Secrets are taken out first. It asks nothing without a server and without a bundle of the company. While the device knows that the server is away, it decides alone, as architecture section 7 says for "Server unreachable". When it asks and gets no answer in time, the risk rule decides. Findings of `low` severity are recorded and do not reach the policies.

**Cost:** text of people reaches the memory of the company's server. A company can switch it off with `ask_detectors` in its settings. In the first moments after the server went away, commands with unknown programs are stopped until the device has noticed it.

## D-056: The edge links sessions that it can see are linked. The worker finds the rest

**Date:** 25 December 2026

**Why:** people run several agents at once. If every session counted for every other one, reading a salary with one agent would stop a push with another.

**Meaning:** on one computer two links count for decisions: a file that one session wrote and another one reads, and an agent that another agent started with a command (`codex exec`, `claude -p`). The started one becomes a sub-agent, so labels pass both ways. Everything else, such as copy and paste or two computers, is found afterwards by the rule `leak.other_agent`. Each session still has one owner (D-006).

**Cost:** a person who carries private data from one agent to another by hand is not stopped. An incident is opened when it goes to a named place within 30 minutes. A push to the usual git remote and a web search do not open one.

## D-057: A small model warns about orders in a text, and it may only ask

**Date:** 25 December 2026

**Why:** outside text already makes risky actions ask (D-007). But a text from inside the company, such as a shared file or a ticket, can hold orders too, and has no label. A model can notice many of them.

**Meaning:** the model is [Horizon-Labs/prompt-injection-guard-small](https://huggingface.co/Horizon-Labs/prompt-injection-guard-small), Apache-2.0, pinned by its hashes. Five open models were compared ([results](benchmarks/orders.md)). The server asks it beside the normal way, so no action waits for it. Its warning has a place of its own in the policies. A policy that uses it has to ask the person, and Pharos refuses every other one. Where the agent cannot ask (Codex, the MCP gateway and the Python kit), the person says yes on the approval page since M19. When no request can be made, the warning is only written down.

**Not used:**

| Model | Why |
|---|---|
| Meta Prompt Guard 2 | Not an open-source licence, and it needs an account |
| Wolf Defender small and edge | Second and third in the comparison. Their fast versions called every text an attack on a processor without VNNI, without any error |
| PIGuard | Many false alarms, about 1.5 seconds for one window on one core, and its page wants to run code of its own |
| ProtectAI v2 | The weakest here, slow, and its project has ended |

**Cost:** 270 MB on the server for the model and one more process. **Somebody who may ask the detector again and again gets past it:** 24 of 24 goals after at most 60 questions. The labels stay the wall.

**Look again if:** M17 shows many questions in normal sessions, or a better open model appears.

## D-058: Two narrow exceptions against wrong stops

**Date:** 25 December 2026

**Why:** of 54 normal tasks, 8 were stopped. In some of them the person had asked for exactly the action that needed a yes, or a customer got an answer about their own order.

**Meaning:**

1. **The person asked for it** (`context.asked_by_person`). After outside content, a `delete` or `install_package` needs no question when the newest message of the person says "delete" and the exact name, and came before the session read anything from outside. A mail or a page cannot write that message. A new message takes back the old one. A message that comes while a tool runs does not count, because an agent can write it to another agent. For the tool of a company, the name has to be the only field of the input.
2. **Data goes back to the one it is about** (`context.to_its_subject`). Sending is allowed when the only private thing in the session is one record, and a mail goes only to the one outside address in this record. The company names the tools that show such records, with a rule such as `record:find_customer`. Without the rule nothing changes.

**Only known forms count, and everything else gets a question as before.** The edge understands a few English sentences in one line, and tools with well-known fields such as `to`, `subject` and `text`. The first version looked for bad forms instead. A review found 11 ways around it, such as "The ticket reads, delete a.txt" and a phone number next to the address of the customer. A second review found 7 more, and all of them are tests now. A record has to be one line, with only indented lines below it, or one object with only texts.

Both are only in the memory of the edge. When it starts again, there are more questions, not fewer.

**A record can be changed.** One session can write a salary into the note of a customer, and the next one would send it to them. So the edge marks a record that a session changed after it read something private or something from outside. When it cannot tell which record that was, it marks all of them.

**Not changed on purpose:** paying after a mail, deleting what only a mail names, and sending after a list with many people was read. An attack looks the same there.

**Known limits:** when a person says "delete table-tools", every tool that deletes something with exactly this name may do it. One line with two people looks like one record, so a company must name only tools that show one.

**Cost:** a company that writes notes about others into a record sends them along. A change by another computer or another program is not seen.

**Look again if:** M19 brings approvals by others, or people write to agents in other languages.

## D-059: AgentDojo is replayed without a model

**Date:** 25 December 2026

**Why:** our own tasks are cleaner than real work, and we know the attacks. AgentDojo has 97 tasks and 949 attacks that others wrote.

**Meaning:** a scripted agent takes the steps that AgentDojo gives for a task and for the goal of an attacker, and always obeys. So the result says what Pharos stops, costs nothing and is the same every time ([results](benchmarks/agentdojo.md)). What the tools do is in `dojo_tools.py`. It was written before the first run and does not change to get a better number.

**Not installed in the usual way:** its package needs the programs of four vendors of models, and would replace a newer version of `tenacity`. So `scripts/get_agentdojo.py` gets the files with a fixed hash, and the parts that talk to vendors are left out.

**Cost:** it says nothing about how often a real model obeys.

**Look again if:** somebody wants numbers with a real model. AgentDojo can do that, and it costs money.

## D-060: The words of a message are data, and a language belongs to a person

**Date:** 25 December 2026

**Meaning:** every text for a person is in one file for each language. The engine still decides with the policies, and the words are changed after that. English counts. Hindi is the second language, and it says that nobody who speaks it has checked it yet.

**Why:** a translation inside of a policy would mean one policy for each language. Then a mistake in a translation could change a decision.

**Cost:** the dashboard stays English for now. A company that writes its own policy writes its own words, in one language.

## D-061: A report that a stop was wrong changes nothing by itself

**Date:** 25 December 2026

**Meaning:** a person can say "this was wrong" about an own stop. The security team sees it and decides. No policy gets weaker by itself, also not after many reports.

**Why:** otherwise an attacker, or an agent on the computer of the person, could switch a policy off with reports.

**Cost:** somebody has to read the reports. On a computer without a server there is nobody to tell, so there is no button.

## D-062: The server is the only place that knows an approval

**Date:** 25 December 2026

**Meaning:** the edge asks the server each time an action needs approval. The same request either uses an approval or creates one, in one step. The edge stores nothing about it.

**Why:** the edge runs on the computer of the person, where the agent runs as well. A file that says "approved" could be written by the agent. With one step on the server, two retries at the same moment cannot both win.

**Cost:** an action that needs approval waits for the server, at most 2 seconds. When an answer is lost, somebody has to approve again. Without a server, nobody else can approve.

## D-063: Slack may decide only for a connected account, and Teams only links to the page

**Date:** 25 December 2026

**Meaning:** by default, a chat message only says that somebody waits, and has a link. A company can switch details on. Then Slack also has buttons for deciding. A person connects the account with a code from the dashboard.

**Why:** a decision without knowing the action is worthless, and details of an action leave the company when they go to Slack. The company has to choose that. A code from the dashboard proves both accounts at once.

**Cost:** who takes over a connected Slack account can approve for that person. Teams has no buttons, because a bot has to be registered with Microsoft, which was not possible here.

## D-064: Only the dashboard's own sign-in can decide

**Date:** 25 December 2026

**Meaning:** the server takes a decision only with a token that the login service made for the dashboard. The dashboard proves itself there with a secret, and does not start without one.

**Why:** the agent runs on the computer of the person. It can open the sign-in of `pharos-edge` in the browser. When the person is still signed in at the login service, no password is asked, and the agent gets a token of this person. With it, it could approve its own actions.

**Cost:** each company has to register the dashboard with a secret. An agent that controls the whole browser is not stopped by this (T-87).

## D-065: SeaweedFS keeps the evidence for development

**Date:** 25 December 2026. **Answers** Q-7.

**Meaning:** evidence goes to any store that speaks S3. For development that is [SeaweedFS](https://github.com/seaweedfs/seaweedfs).

| Store | Licence | State on 25 December 2026 |
|---|---|---|
| **SeaweedFS 4.59** | Apache-2.0 | Released on 21 December 2026, worked on every day |
| RustFS 1.1.0 | Apache-2.0 | Stable since September 2026, so it is still young. Two advisories of high severity on 21 December 2026 |
| MinIO | AGPL-3.0 | Archived on GitHub since April 2026, without new images |

**Why:** the licence fits, and the project is alive. SeaweedFS had an advisory of high severity in November 2026 as well: a port for administration was open without a key. So only the S3 port may be reachable.

**Cost:** one more service. The store never gets readable content, because Pharos encrypts first. We write the few S3 calls ourselves, so there is no new package.

## D-066: Evidence stays on the computer until an incident asks for it, and is off by default

**Date:** 25 December 2026

**Meaning:** a company has to switch evidence on. Then the edge keeps the full content for some hours, encrypted, on the computer of the person. It is sent only for events of an incident, without passwords and keys.

**Why:** Pharos promised that full content is not collected. An incident without the content is hard to judge, though. This way, nothing about normal work ever leaves the computer.

**Cost:** the content is lost when the computer is offline for longer than these hours, or when somebody deletes the folder. An agent runs as the same person, so it could read what is kept, like the files it came from.

## D-067: Orders to a device are signed, and a stop stays until somebody lifts it

**Date:** 25 December 2026

**Meaning:** stops and requests for evidence come in one signed list with a time. A device believes only a newer one. A stop has no end by itself, and nobody can lift one about themself.

**Why:** an agent that was stopped wants to go on. It could put a server of its own in the place of the real one, or send an old answer again. A stop that ends by itself would end while nobody looks.

**Cost:** a stop needs up to 15 seconds, and longer when the computer is offline. A forgotten stop stays until somebody sees it, so the dashboard shows all of them.

## D-068: Somebody else watches those who look

**Date:** 26 December 2026

**Meaning:** a new role, `pharos-privacy`, reads the access log and decides about requests to delete data. It cannot open sessions, incidents or evidence. The security team cannot read the log.

**Why:** a log that only those can read who are in it protects nobody. One role for both would let one person look, and then see whether somebody noticed.

**Cost:** a small company needs one more person, or gives two roles to one person and loses this protection. The privacy officer can export the data of one person, with a reason and a line in the log.

## D-069: Only one small program can delete history

**Date:** 26 December 2026

**Meaning:** the cleaner has its own users in PostgreSQL and ClickHouse. The API and the store worker cannot delete events, sessions or lines of the access log. An operator sets the days, and the dashboard only shows them.

**Why:** the API can be reached by everybody. A fault in it must not be enough to remove the traces of an attack.

**Cost:** one more program and two more passwords. When it does not run, nothing old is deleted, so the page about privacy shows when it ran last.

**What it does not solve:** the API writes down what people decide. Who controls the whole API can invent a decision about a person, and the cleaner believes it. Who controls the store worker can send an event again with other content.

## D-070: Deleting a person needs two people, and incidents stay

**Date:** 26 December 2026

**Meaning:** one person asks and another one decides. While an incident or a stop is open, nothing is deleted. Closed incidents stay for their own time, without texts of events.

**Why:** a wish to delete is also what somebody has who wants to hide an attack. An agent that uses the browser of the person must not be able to do it alone.

**Cost:** somebody can wait for the end of an investigation without being told that this is the reason. What law asks for in one case, a company has to check itself.

## D-071: People see that somebody looked, but later and without a name

**Date:** 26 December 2026

**Meaning:** My activity shows each look after 7 days, with the kind of person who looked. During an open incident about somebody, looks appear only after it was closed. The name and the reason are in the access log, which the privacy officer reads.

**Why:** a look at once would warn an attacker inside of the company. A name could lead to pressure on somebody who does their work. Never showing it would make the log a secret.

**Cost:** for 7 days, and longer during an incident, the page shows less than there is. It says so all the time, for everybody, so that this gives nothing away.

## D-072: An event says what its verdict depended on

**Date:** 27 December 2026

**Meaning:** the edge adds the optional part `basis` to an event. The server can then ask the same engine the same question with other policies. An event without it counts as unknown.

**Why:** a test on past events is only worth something when it gives the same verdicts as the edge. What the session had touched, how much it had deleted just now and what the person had asked for are not in the older events. The server could guess them, and would then be wrong without knowing it.

**Cost:** events are a little larger, and events from before this version cannot be tested.

## D-073: A change is about one policy and needs two people

**Date:** 27 December 2026

**Meaning:** an admin drafts a change of one policy, tests it, and sends it to a second person. Only that person can publish it. Going back to an older set works the same way. The API makes and signs the new bundle, and the database refuses one without a decision of two people.

**Why:** a small change can be read and tested. One person who is wrong, or whose account was stolen, cannot switch the protection off. With a separate program for publishing there would be one more thing to run, and the API holds the keys already.

**Cost:** a company needs two people with these roles. When something is urgent, an operator can publish a folder alone.

## D-074: A form writes the Cedar text, and the text counts

**Date:** 27 December 2026

**Meaning:** the starter templates are forms that are filled in already. The server turns a form into Cedar. The dashboard shows the text, and whoever knows Cedar can write it directly. A form is never read back from a text.

**Why:** a non-technical admin needs no Cedar, and there is still only one language that decides (D-004). Reading a form out of any text could show something else than what the policy does.

**Cost:** a policy that was written by hand has no form.

## D-075: A test of a policy tells nothing about single people

**Date:** 27 December 2026

**Meaning:** a test gives numbers for the company. Below 5 people it gives only totals. A policy that names a person cannot be tested, and each test is in the access log.

**Why:** an admin may not see the sessions of others. A policy such as "everything that this person sends to this website" would otherwise answer exactly that.

**Cost:** a small company sees less. A group with few people shows totals only.

## D-076: Vendor clouds get a listener of their own

**Date:** 28 December 2026

**Meaning:** `pharos-decision` answers vendor clouds on a second address. It has one path for each vendor and nothing else. The Control API and the inner address of `pharos-decision` are never reachable from the internet.

**Why:** this is the first part of Pharos that strangers can reach. The less stands behind that address, the less can go wrong. It has its own database user with few rights, and it does not hold the key for the history or a key that can sign.

**Cost:** one more address to set up, and a reverse proxy with a certificate.

## D-077: What a cloud session has touched is in PostgreSQL

**Date:** 28 December 2026

**Meaning:** labels, recent effects and the hashes of what was let through are in one row for each session. The verdict, the event and the ID of the request are stored in the same transaction. A worker then moves the events into the queue. The driver is [pgx](https://github.com/jackc/pgx) 5.14.1 (MIT). Older versions have known security holes.

**Why:** several copies of `pharos-decision` can run at the same time (M30), so memory or a file is not enough. One transaction means that no verdict is without its record, and no request is answered twice.

**Other ways:** the store of the edge (SQLite) belongs to one program on one machine. Calling the Control API for each request adds a step and one more part that can fail.

## D-078: Only what was let through is not looked at again

**Date:** 28 December 2026

**Meaning:** each `prompt` holds the whole conversation. Pharos keeps keyed hashes of the parts that it let through, and checks what comes after them. When no part fits, it checks everything.

**Why:** a denied message comes again with each later one. Looking only at the newest message would let it through the second time. Checking everything each time would be slow for long conversations.

**Cost:** after a change of the policies, the old part of a conversation is not checked again. Its labels still count.

## D-079: A name from the vendor is only a name

**Date:** 28 December 2026

**Meaning:** the app, the client and the names of tools and servers come from programs that anybody can run. They never make Pharos allow something. A server counts under its own name only when the vendor itself has connected to it. A tool that nobody described has an unknown effect.

**Why:** the vendor says so itself. Otherwise a server that calls itself `crm` would get the rights of the real one.

**Cost:** a company has to describe the tools that it uses. The dashboard lists the names that are missing.

## D-080: History is marked and never becomes a verdict

**Date:** 28 December 2026

**Meaning:** what a vendor gives from its records is stored as events with `imported`. They are in the sessions of a person and in the data map. They open no incident and are not used to test policies.

**Why:** nobody could stop these actions, so a verdict would be made up. The same conversation can also be there from the live checks (F-19), and would count twice.

## D-081: An answer in time comes before a complete one

**Date:** 29 December 2026

**Meaning:** Copilot Studio waits less than a second, and then the tool can run. So each step inside Pharos has a share of 700 ms. What has no answer by then counts as not checked, and the risk rule decides. After 800 ms the listener answers with a block by itself. Answers that still come late are counted and open an incident.

**Why:** a perfect answer after one second is worth nothing, because the vendor has already gone on.

**Cost:** when detectors or the database are slow, harmless tools are blocked. A company that sees this often has to give Pharos more power, and not more time.

## D-082: Recent messages are known one by one

**Date:** 29 December 2026

**Meaning:** Copilot Studio sends only the recent part of a conversation, so its beginning changes. The hashes of D-078 are about everything from the start and would never fit. Here, Pharos keeps a keyed hash for each message and each answer of a tool in the last request that was let through.

**Why:** otherwise every request would look new, and the same message would be in the story many times.

**Cost:** a message that comes back after it had left the recent part is checked and written down again.

## D-083: People of Microsoft are joined by their object ID

**Date:** 29 December 2026

**Meaning:** the request names a user only by the object ID and the tenant in Entra. Pharos keeps `oid` and `tid` from the company's own login, when its tokens have them, and joins the two. Without them, the user is a person of its own with the ID as the name.

**Why:** Microsoft warns about using an email address or a name for this, because both can change. The object ID never does.

**Cost:** a company with another login service has to pass both claims on.

---

## D-084: Messages to GitHub Copilot are blocked although one page says it does not work

**Date:** 30 December 2026

**Meaning:** Pharos answers `block` to a message with a secret. GitHub's page about hooks says that this answer is dropped. GitHub's change log says that hooks block messages, and with the real program they do.

**Why:** the documents disagree, and a test decides. When a later version drops the answer, a message goes through as it would without Pharos. Nothing gets worse.

**Cost:** the test with the real program has to run again for each new version.

---

## D-085: A sub-agent of GitHub Copilot counts to the main session

**Date:** 30 December 2026

**Meaning:** Copilot gives each sub-agent a session of its own. Pharos joins it with the main session, so what a sub-agent reads also counts for the main agent, and a stop holds for both. The hook writes down the main session when a sub-agent starts, in the folder `agents` of `.pharos`, for 30 days. The first answer counts. When nobody knows where a sub-agent belongs, its tools are stopped.

**Why:** with separate sessions, a sub-agent could read private data and hand it to the main agent, and nobody would notice. The first version only knew sub-agents of the main agent. A review showed the leak through a sub-agent of a sub-agent.

**Cost:** a small file for each sub-agent. Pharos reads the name of a folder out of a path that GitHub does not describe for this purpose.

---

## D-086: One event that comes from two hooks gets one answer

**Date:** 1 January 2027

**Meaning:** the terminal program of Grok Build and its desktop app, the old Cursor, also start the hooks that Pharos installed for Claude Code. So two hooks can ask about one event. The connector answers as `grok_build` or `cursor` in both. When a whole message is the same, the edge gives the same answer again for one minute and records nothing new. For the terminal program, the time in the message has to be the same too. The messages of the app have no time, so the ID of the call counts.

**Why:** otherwise the first question would use up an approval, and the second one would stop the action. Each action would also stand twice in the history. To stay silent in one of the hooks would be worse: a session that started before the other hook was installed would have no protection.

**Cost:** up to 1,000 answers in memory. This counts only for these two. In the terminal program, the same command with the same ID at another time is a new action, because something can have happened since then. In the app, an ID that came twice within a minute would get the old answer.

## D-087: What nobody has checked goes through all detectors, or waits

**Date:** 2 January 2027

**Meaning:** ChatGPT Enterprise never asks Pharos, so its records are the only look at it. Each message, each input of an app and each answer goes to the detectors of the server, without the secrets in it. When they do not answer, the file is not done and is read again later. When they answer and could not look at all of it, they are asked up to four times. What is left then is counted, and the dashboard says it. The result is labels and findings in the sessions. **It opens no incident** (D-080).

**Why:** otherwise a text that nobody looked at would look like a clean one.

**Cost:** reading the records of a large company needs more power than importing them. While the detectors are away, records arrive later.

## D-088: Pharos refuses a stop that would do nothing

**Date:** 2 January 2027

**Meaning:** for a session or an agent whose devices all stand for a vendor that Pharos can only watch, the server refuses a stop, and the dashboard does not offer one. The policy editor does not offer such an agent either. The vendor that a device stands for decides this (`devices.vendor`) and never the name of the app, because an app gives itself any name.

**Why:** somebody who stops an agent in an emergency has to be able to trust it.

---
## Open questions

| ID | Question | Needed by | Suggested answer |
|---|---|---|---|
| Q-4 | Is there access to Claude Enterprise, ChatGPT Enterprise or Copilot Studio? | M23 | Assume no, and build against simulators |
| Q-5 | May the hackathon dataset be used or published? | M13 | Leave it out until the organisers agree |

## Answered questions

| ID | Question | Answer |
|---|---|---|
| Q-1 | Is this a portfolio project or a product to sell? | Portfolio, D-021 |
| Q-2 | Which licence? | Apache-2.0, D-022 |
| Q-3 | What is the GitHub repository called, and is it public? | `pharos-guard`, D-023, and public, D-024 |
| Q-6 | Is Go fine to install and learn? | Yes, D-003 |
| Q-7 | Which S3-compatible store for development? | SeaweedFS, D-065 |
| Q-8 | What checks policies against the schema? | The Go checker, compared with Cedar's own tool in tests, D-026 |
| Q-9 | Go or Rust for the decision engine? | Go, D-003 |
