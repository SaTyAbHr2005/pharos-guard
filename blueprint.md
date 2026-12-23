# Pharos: AI Agent Security and Governance Platform

23 December 2026. Design only, nothing is built yet. Product facts were checked against the sources in section 17. Numbers marked **(target)** are goals proposed here, not measurements.

> This is the vision and the research behind it. The working documents are in [docs/](docs/plan.md). **Where they differ from this page, they win.**

## 1. What it is

Pharos is one control centre for every AI agent a company uses. It is named after the lighthouse of Alexandria: it shows what is hidden, warns of danger and guides people safely. It does four jobs:

1. **Track**: what the person asked, what the agent did, and what happened as a result.
2. **Detect**: malicious prompts, risky actions, policy violations and private data leaving the company.
3. **Control**: allow, redact, ask for approval or block, before the action happens where the agent supports it.
4. **Guide**: tell a non-technical person, in plain words, what went wrong and what to do instead.

It works across vendors. Claude, Codex, Copilot, custom agents and MCP tools all feed the same policies, history and dashboard.

### Who uses it

| Person | What they need |
|---|---|
| Employee, often non-technical | Clear help at the moment something is stopped |
| Manager or data owner | One-click approve or reject, with enough context to decide |
| Security analyst | Alerts, and the full story of a session |
| Privacy or compliance officer | Reports, retention control, and a record of who viewed what |
| Platform admin | Connect agents, write policies, see unprotected machines |
| Developer | An SDK to protect agents the company builds itself |

## 2. Why this is worth building

**The risk is real.** In 2026, according to its founder, a coding agent deleted PocketOS's production database and backups in nine seconds. It used an access connection that had nothing to do with its task but had the power to delete [1].

**The market is real, and crowded.**

- Microsoft Agent 365 became generally available on 1 May 2026 as a control plane for agents [2].
- F5 announced on 3 December 2026 that it will buy Zenity for about $700 million [3].
- Check Point bought Lakera and SentinelOne bought Prompt Security in 2025 [4].
- Microsoft also publishes a free, MIT-licensed Agent Governance Toolkit [5].

**Where there is room.** Microsoft's toolkit lists its own limits: it governs actions and not what agents say, it does not connect a series of allowed actions into one attack, and it logs attempts and not outcomes [5]. This platform targets those gaps:

| Focus | What makes it different |
|---|---|
| Session story | Links request, actions and outcome, even across several agents |
| Sequence detection | Catches three harmless-looking steps that add up to a leak |
| Intent check | Compares what was asked with what the agent is about to do |
| Coaching | Written for non-technical staff, not only security teams |
| Self-hosted and private | Prompts stay inside the company |

These gaps are confirmed only for that one open-source toolkit. Commercial products may already cover some of them, so do not claim to be the first.

## 3. Architecture

Every agent connects through a small adapter called a connector. It turns the vendor's format into one common format. After that there are two paths:

| Path | What it does | Where it runs |
|---|---|---|
| **Fast path** | Checks one action before it happens and answers at once | On the person's machine, or on the server for agents that live in a vendor's cloud |
| **Slow path** | Looks at the whole session: dangerous sequences, drift from the request, unusual behaviour | On the server, in the background |

The full picture, with every part, is in [docs/architecture.md](docs/architecture.md).

**Why two paths.** A person is waiting on the fast path, so it does only quick checks. Anything that needs the whole session runs in the background, and its findings change how the next action in that session is treated.

## 4. Connecting many agents

Vendors differ in what they let an outside system see and stop. The platform has to be honest about that for each one.

| Agent | Can see | Can stop before it happens | Main limits | Test account |
|---|---|---|---|---|
| **Claude Code** (hooks) | Prompts, tool calls, results | Prompts and tool calls. Can also ask the user or rewrite the input | If a hook fails the action goes ahead, unless `onFailure` is set to `block` [6] | Personal |
| **Claude apps for Enterprise** (inference hooks): claude.ai, Cowork, Claude Code, Claude in Chrome and others | Prompt and transcript, plus tool calls if switched on | Allow or deny only, no redaction | Claude's replies are not sent. Claude Enterprise only [7] | Enterprise |
| **Claude Enterprise** (Compliance API) | Chats, files, Cowork and Claude Code sessions | Nothing, it reads records afterwards | History and investigation only [8] | Enterprise |
| **OpenAI Codex** (hooks) | Prompts, shell, file edits, MCP tools | Prompts and tool calls. Can rewrite input. Cannot ask | Hosted tools such as web search are not seen [9] | Personal |
| **GitHub Copilot** (hooks) | Prompts and tool calls | Tool calls, not prompts | Machine-wide admin hooks cover the CLI, not the cloud agent. A timeout lets the call through [10] | Personal |
| **Cursor** (hooks) | Prompts, tool, shell and MCP calls | Tool, shell and MCP calls | A failed hook lets the action proceed unless `failClosed` is set. Admins can install hooks for everyone [11] | Personal |
| **ChatGPT Enterprise** (compliance logs) | Conversations, afterwards | No live blocking confirmed | Logs are kept 30 days, so copy them out continuously [12] | Enterprise |
| **Microsoft Copilot Studio** (security webhook) | User message, chat history, planned tool call | Tool calls | Must answer within 1 second. A late answer counts as allow [13] | Microsoft tenant |
| **LangChain / LangGraph** (middleware) | Model and tool calls | Tool calls | Developer must add it [14] | None |
| **OpenAI Agents SDK** (tool guardrails) | Function tools, local MCP tools | Those same tools | Hosted tools, handoffs and the built-in shell tool are not covered [15] | None |
| **Any agent using MCP** (gateway) | Every call routed through the gateway | Those calls | Cannot see the prompt or the agent's built-in tools | None |
| **Personal AI chat sites** (browser extension) | Text and files on supported sites | Sending or uploading | Breaks when sites change. Needs company-managed browsers | None |

Gemini CLI is left out because its own docs say Antigravity CLI replaced it on 18 June 2026 [16].

### One contract for all of them

Do not invent new names. **Agent Hooks** is an open, MIT-licensed contract with eight checkpoints (startup, input, before and after the model, before and after a tool, output, shutdown) and three verdicts: allow, transform and deny. A deny can carry an approval request [17]. Pharos uses the same names in its own messages. The contract is still beta, so one internal module holds the mapping and can be updated in a single place.

### When an agent cannot do what the policy wants

Each connector declares its abilities, and the platform picks the closest safe option:

| Policy wants | Agent supports it | Agent does not |
|---|---|---|
| Redact | Rewrite the input | Deny, and give the person a cleaned version to resend |
| Ask for approval | Pause and wait | Deny with an approval link. A retry works after approval |
| Block | Deny | Alert at once, and mark the agent as **monitor only** |

The dashboard shows each agent as **protected**, **partly protected** or **monitor only**, so nobody assumes coverage that does not exist.

## 5. The common event

Every connector produces the same event. It holds the person, the agent, the session, the action, the data labels, a redacted preview, the verdict and the outcome. The exact format is in [docs/contracts.md](docs/contracts.md) section 8.

- `parent_session_id` links sub-agents and agent-to-agent work into one story.
- `event_id` lets a connector resend safely, because duplicates are dropped.
- A second event at `post_tool_call` records the **outcome**.
- Full content is not in the event. It is kept only for an incident, in encrypted storage.

## 6. Detection

Four layers, cheapest first. Most actions should finish in the first two.

| Layer | Checks | Method |
|---|---|---|
| 1. Rules | Known-bad commands, protected paths, unknown domains, secrets | Policies and pattern matching |
| 2. Code understanding | What Python, shell and SQL really do | Parsers. This part grew out of the CodeGuard hackathon problem |
| 3. Small models | Prompt injection, personal data, unclear code | CPU models with calibrated scores |
| 4. Session checks | Dangerous sequences, and drift from the request | Data labels plus the intent model |

### Data labels stop leaks without guessing

Every session collects labels as it goes:

- Reads the salary file: add `confidential`
- Reads an outside web page or email: add `untrusted_content`
- Tries to send data outside the company: check the labels first

`confidential` + `untrusted_content` + external send is the classic data-theft pattern. This rule does not depend on recognising the attacker's wording, which matters: researchers broke most of 12 published prompt-attack defences more than 90% of the time once they adapted to them [18]. **Treat a prompt-injection classifier as a warning signal, never as the wall.**

The cost is over-blocking, because labels build up in long sessions. Use narrow labels, let data owners approve exceptions, and clear labels when a new session starts.

### Intent check: the main research feature

- **Input**: the person's own messages, and the action the agent proposes.
- **Output**: a calibrated score for "does this action serve that request?"
- **Safety rule**: only the person's messages define the goal. Text from files, web pages or tools never does, so hidden instructions cannot change it.
- **When unsure**: abstain and ask a human. This idea comes from the Decide hackathon problem.
- **Rollout**: score silently first, then warn, then ask for approval. It should not block on its own until its false-alarm rate is proven.

Meta's LlamaFirewall includes an experimental alignment checker, which makes a useful baseline to compare against [19].

## 7. Policies

Admins choose from plain-language templates. Underneath, each becomes a Cedar policy. One example: private data needs approval before it leaves the company. The policies themselves are in [docs/contracts.md](docs/contracts.md) section 11.

Cedar itself only answers allow or deny. The platform reads the `@on_deny` note to choose between block, approval and redaction.

Policy life cycle: **draft, test against past events, silent mode, enforce, roll back**. The test step answers "how many real actions last month would this have stopped?" before anyone is affected.

Starter templates: production changes, customer data, secrets, unknown websites, new packages, payments, bulk deletes, unapproved agents.

## 8. Guiding non-technical people

Every stop answers three questions:

> **What happened:** I stopped this email.
> **Why:** The file has salary details, and the recipient is outside the company.
> **What you can do:** Remove the names, or ask Priya (HR data owner) to approve it.

- Keep it under 500 characters, the limit for a deny message in Claude's inference hooks [7].
- Never repeat the secret or the private data in the message.
- Offer a safe next step every time. A block with no alternative teaches people to go around the tool.
- Add a "this was wrong" button. Those reports become training data and policy fixes.

## 9. Dashboard

| Screen | Purpose |
|---|---|
| Overview | Risk today, open incidents, protected and unprotected agents |
| **Session story** | Timeline from request to actions, verdicts and outcome. The signature screen |
| Incidents | Group related alerts, assign, resolve |
| Approvals | Context, risk and approve or reject. Also in Slack and Teams |
| Agent inventory | Every agent, owner, permissions, coverage level, unknown agents |
| Policies | Templates, testing on past events, versions |
| Data map | Which agents touched which types of data, and where it went |
| Reports | Audit exports |
| My activity | What the company has recorded about me, for every employee |

## 10. Main APIs and data

The endpoints, tables and message formats are in [docs/contracts.md](docs/contracts.md).

An approval is tied to one exact action by its hash, expires, and works once. Otherwise an agent could get approval for one thing and do another.

## 11. Technology

| Part | Choice | Why |
|---|---|---|
| Decision engine, edge guard and MCP gateway | Go | One small file that starts fast on any machine, and one meaning for every policy |
| Server API and detectors | Python, FastAPI | Same language as the models |
| Models | PyTorch to train, ONNX Runtime on CPU | No GPU needed in production |
| Policy engine | Cedar | Readable, deny by default, with an official Go version [20] |
| Personal data | Presidio plus own rules | MIT licence. Knows Aadhaar, PAN and GSTIN [21] |
| Event queue | NATS JetStream | Light to self-host. Apache-2.0, CNCF graduated [22] |
| Settings and approvals | PostgreSQL | Reliable transactions, row-level tenant separation |
| Events and analytics | ClickHouse | Fast queries over very large event history |
| Evidence | S3-compatible storage, encrypted | Large content, separate access rules |
| Dashboard | Next.js, TypeScript | Common and easy to hire for |
| Login | OpenID Connect and SAML through Keycloak | Works with company accounts |
| Traces | OpenTelemetry GenAI conventions | Common format, though still in development [23] |
| Deployment | Docker Compose for development, Helm for production | Same containers in both |

Check each licence again before release. Meta's Prompt Guard models use a Llama community licence, not a standard open-source one [24].

## 12. Scale and reliability

**Load for one large company:** 5,000 people x 300 events a day = 1.5 million events a day. Over 8 hours that is about 52 a second, or about 260 a second at 5x peak. At 2 KB each that is 3 GB a day, about 1.1 TB a year before compression.

**For 100 such companies:** 150 million events a day and about 26,000 a second at peak. That is where the separate queue and ClickHouse earn their place.

| Goal | Target |
|---|---|
| Edge guard decision, 95th percentile | 50 ms **(target)** |
| Decision service, 95th percentile | 300 ms **(target)**, well inside Copilot Studio's 1 second |
| Decision service availability | 99.9% **(target)** |
| Accepted events lost | 0 **(target)** |

**If the platform is down:**

- The edge guard keeps working with its last signed policies and stores events, encrypted, until it reconnects.
- Low-risk actions, such as reading a normal file, continue.
- High-risk actions, such as deleting, paying, sending outside or touching production, are blocked until someone approves them.
- Because many agents allow actions when a hook fails, the connector must set the strict option wherever one exists.

## 13. Security of the platform itself

It sees every prompt, so attackers will want it.

| Threat | Protection |
|---|---|
| Employee removes the hook | Install through managed settings. Missing heartbeat raises an alert |
| Fake events | Each device has its own key and signs its events |
| Attacker pushes an "allow everything" policy | Two-person approval, signed policies, instant roll back |
| Malicious text in logs attacks the dashboard or an AI summary | Treat all logged content as untrusted. Escape it, and give summary models no tools |
| An insider reads colleagues' prompts | Redacted by default, reason required, every view logged |
| One company sees another's data | Tenant ID on every record, row-level rules, automated isolation tests |
| Code samples run by accident | Detectors only parse code. They never execute it |

## 14. Privacy and law

This monitors employees, so privacy is part of the design.

- **Tell people.** Show what is recorded and why. Give everyone the My activity page.
- **Collect little.** Store metadata and redacted previews. Keep full content only for incidents.
- **Delete on time.** Suggested defaults: previews 30 days, incidents 1 year, audit records as policy requires.
- **Never score people.** No productivity ranking or performance ratings.

Two rules to raise with a lawyer:

- **India**: most duties under the DPDP Rules start in May 2027 [25]. Section 7(i) allows some employment processing without consent, including protecting the employer from loss, but commentators disagree on how far it goes [26].
- **EU**: the AI Act's high-risk duties for employment AI were moved to 2 December 2027 [27]. Monitoring and evaluating workers' behaviour falls in that area, which is another reason to avoid scoring people.

This is general information, not legal advice.

## 15. Proving it works

**Build a pretend company.** Fake employees, HR files, email, database and websites, with no real data. Every attack and every normal task runs there safely. It is the test bed, the source of training data and the demo.

| Test | Measure |
|---|---|
| Normal work | False blocks at or below 1% of safe actions **(target)** |
| Known attacks | AgentDojo: 97 tasks and 629 security cases [28] |
| Adaptive attacks | Attackers who know the defence. Report the success rate openly |
| Connectors | Same scenarios through every agent, same verdict expected |
| Failure | Kill each service and confirm the behaviour in section 12 |
| Messages | Can non-technical people explain why they were stopped? |

### Coverage of the OWASP agentic top 10 [29]

| Risk | Coverage | Through |
|---|---|---|
| ASI01 Agent goal hijack | Strong | Intent check, data labels |
| ASI02 Tool misuse and exploitation | Strong | Action guard, policies |
| ASI03 Identity and privilege abuse | Partial | Inventory, approvals. Needs least-privilege accounts too |
| ASI04 Agentic supply chain | Partial | Approved MCP servers, package checks |
| ASI05 Unexpected code execution | Strong | Code understanding. Still pair it with a sandbox |
| ASI06 Memory and context poisoning | Partial | Untrusted labels |
| ASI07 Insecure inter-agent communication | Partial | Linked sessions, signed events |
| ASI08 Cascading failures | Partial | Rate limits, stop switch |
| ASI09 Human-agent trust exploitation | Strong | Clear approvals, coaching |
| ASI10 Rogue agents | Partial | Behaviour baselines, inventory |

"Strong" is the design goal. It counts only after the tests above support it.

## 16. Build order

The full scope stays. The order exists because later parts need earlier ones. Nothing here is throwaway work. The 35 modules and their status are in [docs/plan.md](docs/plan.md).

| Stage | Built | Done when |
|---|---|---|
| **1. Multi-agent core** | Common event, decision API, edge guard, Cedar policies, storage, login, session story. Connectors: **Claude Code, Codex, MCP gateway, Python SDK, LangChain** | One policy gives the same result in all five, and a blocked action provably never ran |
| **2. Detection engine** | Python, shell and SQL analysis, secrets, personal data, data labels, sequence rules, pretend company | Published results for false blocks and attacks |
| **3. People layer** | Coaching, Slack and Teams approvals, incidents, privacy controls, My activity | A non-technical tester fixes a blocked task without help |
| **4. Enterprise reach** | Claude Enterprise, Copilot Studio, ChatGPT logs, Copilot, Cursor, browser extension, SIEM export, Helm, high availability | Survives a failure test at 260 events a second |
| **5. Intelligence** | Intent model, behaviour baselines, policy suggestions, agent discovery, red-team suite | The intent model beats the baseline on unseen attacks |

Stage 1 uses those five connectors because they can be tested without a company contract. Claude Enterprise, ChatGPT Enterprise and Copilot Studio need paid or company accounts. Without one, those connectors can only be built from the documents and tested against a simulator, and the README must say so.

### Main trade-offs

| Decision | Gain | Cost | Revisit when |
|---|---|---|---|
| Self-hosted first | Trust and privacy | Customers must run it | Users ask for hosting |
| Go and Python together | Fast edge, easy ML | Two toolchains | Edge logic stays tiny |
| ClickHouse from the start | No later migration | Heavier for small installs | Small companies are the main users |
| Labels over classifiers for blocking | Harder to trick | More false stops in long sessions | False blocks go above 1% |
| Building on beta Agent Hooks | Works with other tools | The format may change | Version 1.0 is released |

### What it cannot do

- See personal devices, personal accounts or agents that are not connected.
- See everything inside a vendor's own cloud tools.
- Replace sandboxes and limited permissions. Hooks are a guardrail and can be bypassed, so agents should also have only the access they need.

## 17. Sources

Read 23 December 2026. "Search" means the point comes from search results and the page itself was not opened.

1. PocketOS deletion: https://ia.acs.org.au/article/2026/gone-in-9-seconds--ai-agent-deletes-company-database.html
2. Agent 365: https://microsoft.com/en-us/security/blog/2026/05/01/microsoft-agent-365-now-generally-available-expands-capabilities-and-integrations (search)
3. F5 and Zenity: https://www.sec.gov/Archives/edgar/data/0001048695/000104869526000080/exhibit991-december2026.htm (search)
4. Lakera and Prompt Security deals: https://pipelab.org/blog/ai-agent-security-acquisition-wave-2026/ (search)
5. Microsoft toolkit and its limits: https://github.com/microsoft/agent-governance-toolkit/blob/main/docs/LIMITATIONS.md
6. Claude Code hooks: https://code.claude.com/docs/en/hooks
7. Claude inference hooks: https://platform.claude.com/docs/en/manage-claude/inference-hooks
8. Claude Compliance API: https://platform.claude.com/docs/en/manage-claude/compliance-api
9. Codex hooks: https://learn.chatgpt.com/docs/hooks
10. Copilot hooks: https://docs.github.com/en/copilot/reference/hooks-configuration
11. Cursor hooks: https://cursor.com/docs/hooks (now redirects to https://docs.grok.com/build/agents-window/hooks)
12. ChatGPT compliance logs: https://help.openai.com/en/articles/9261474-compliance-api-for-enterprise
13. Copilot Studio webhook: https://learn.microsoft.com/en-us/microsoft-copilot-studio/external-security-webhooks-interface-developers
14. LangChain middleware: https://docs.langchain.com/oss/python/langchain/middleware/custom
15. OpenAI Agents SDK guardrails: https://openai.github.io/openai-agents-python/guardrails/
16. Gemini CLI hooks: https://geminicli.com/docs/hooks/
17. Agent Hooks: https://github.com/responsibleai/agent-hooks
18. "The Attacker Moves Second": https://arxiv.org/abs/2510.09023
19. LlamaFirewall: https://arxiv.org/abs/2505.03574 (search)
20. Cedar for Go: https://pkg.go.dev/github.com/cedar-policy/cedar-go
21. Presidio entities: https://microsoft.github.io/presidio/supported_entities (search)
22. NATS graduation: https://www.cncf.io/announcements/2026/11/10/cncf-announces-nats-graduation-solidifying-a-production-ready-foundation-for-messaging-across-cloud-and-edge/ (search)
23. OpenTelemetry agent spans: https://raw.githubusercontent.com/open-telemetry/semantic-conventions-genai/main/docs/gen-ai/gen-ai-agent-spans.md (search)
24. Prompt Guard 2: https://huggingface.co/meta-llama/Llama-Prompt-Guard-2-22M (search)
25. DPDP Rules timeline: https://www.hlc.com/en/publications/indias-digital-personal-data-protection-act-2023-brought-into-force-
26. DPDP section 7(i): https://www.barandbench.com/law-firms/view-point/navigating-legitimate-use-exemption-employee-data-digital-personal-data-protection-act-2023 (search)
27. EU AI Act changes: https://natlawreview.com/article/eu-digital-omnibus-ai-enters-force
28. AgentDojo: https://arxiv.org/abs/2406.13352
29. OWASP agentic top 10: https://genai.owasp.org/agentic-applications-2026/asi01-agent-goal-hijack/ and https://www.picussecurity.com/resource/blog/owasp-top-10-for-agentic-applications-2026-what-every-security-team-should-know
