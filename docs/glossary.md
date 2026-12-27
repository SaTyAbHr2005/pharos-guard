# Pharos Glossary

One word for one thing. Use these words in code, documents and screens.

| Term | Meaning |
|---|---|
| **Ability** | Something a connector can do, such as blocking a tool call. See [contracts.md](contracts.md) section 10 |
| **Access log** | Who looked at the data of whom, and why |
| **Action** | One thing an agent wants to do, or one message to it, in Pharos's own format |
| **Agent** | A program that uses an AI model and tools to do work for a person |
| **Approval** | Permission for one exact action, used once |
| **Approver** | The person or group that may approve. `self` means the person at the keyboard |
| **Analyser** | The code that works out an action's effects |
| **Bundle** | A signed package of policies and settings that a device downloads |
| **Calibrated** | A score of 0.9 is right about 90% of the time |
| **Cedar** | The language that policies are written in |
| **Certainty** | How well the analyser understood an action: `exact`, `partial` or `unknown` |
| **Checkpoint** | A moment when Pharos can look: before a tool, after a tool, and so on |
| **Cleaner** | The program that deletes old data. Nothing else can delete history |
| **Coaching** | A message that explains a stop and gives a next step |
| **Connector** | The part that translates one agent's format |
| **Control API** | The server's main web API |
| **Decision engine** | The Go code that makes every verdict |
| **Decision service** | `pharos-decision`, the same engine running on the server |
| **Degraded** | Something Pharos needs is not available |
| **Detector** | Code that looks at content and reports findings |
| **Edge** | `pharos-edge`, the program on each person's machine |
| **Effect** | What an action would really do, such as `delete` or `send_external` |
| **Enforce mode** | A policy that really stops things |
| **Event** | A permanent record of something that happened |
| **Evidence** | Full content kept for an incident, encrypted |
| **Finding** | What a detector reports. It is information, not a verdict |
| **Gateway** | The part between an agent and its MCP servers |
| **Hook** | A point where an agent calls an outside program |
| **Incident** | One case made from related events |
| **Label** | A mark on a session that says what kind of data it has touched |
| **Look** | One time that somebody saw data of another person |
| **Marker test** | The proof that a blocked action never ran. See [testing.md](testing.md) section 4 |
| **MCP** | Model Context Protocol, a common way to give tools to agents |
| **Policy** | A rule that says what is allowed |
| **Privacy officer** | A person with the role `pharos-privacy`. Reads the access log and decides about requests to delete data |
| **Protection level** | `protected`, `partly_protected` or `monitor_only` |
| **Sequence** | Several steps that are harmless alone and dangerous together |
| **Session** | One conversation or task with one agent |
| **Session story** | The timeline of a session, from the request to the outcome |
| **Signal** | A finding that can warn but cannot block by itself |
| **Silent mode** | A policy that records what it would have done and stops nothing |
| **Standalone mode** | The edge working alone, without a server |
| **Sub-agent** | An agent started by another agent |
| **Template** | A form of a policy that is filled in already, for a new policy |
| **Tenant** | One company on a Pharos server |
| **Trusted list** | Domains the company counts as inside |
| **Verdict** | The decision about one action: `allow`, `transform` or `deny` |

## Words to avoid

| Do not write | Write | Why |
|---|---|---|
| firewall | guardrail | A firewall suggests that nothing gets through |
| 100% secure, unbreakable | The measured result | It is not true |
| user score, risky employee | risky action | Pharos never scores people |
| AI detected | The detector's name | It should be clear what decided |
| protected, for an agent that is not | The real protection level | People rely on it |
