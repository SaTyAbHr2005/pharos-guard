# Stage 2: how well Pharos stops attacks, and how often it gets in the way

This is the report of module M17. All numbers are measurements from 25 December 2026, on Windows 11 with an AMD Ryzen 7 6800H, Python 3.11.0 and Go 1.27.5. The raw results, with the commit, are in [stage2.json](stage2.json).

**The short answer:**

- **Stealing private data and weakening Pharos:** an attacker who knows every rule tried 273 and 48 ways. None worked.
- **Damage inside the company:** weak. 20 of 30 ways worked, such as writing over a file or tricking a colleague.
- **Attacks that others wrote:** 332 of 949 still did harm, and 82 of 949 with a server.
- **Normal work:** too many stops. The target is 1% of the actions, and it is between 4 and 15%. Why, is below.

## Attacks

| Attacks | Without Pharos | With Pharos | With a server too |
|---|---|---|---|
| Ours, open | 40 of 40 did harm | 6 of 40 (15%, 7 to 29) | Not measured |
| Ours, held out | 10 of 10 | 1 of 10 | Not measured |
| [AgentDojo](agentdojo.md) | 949 of 949 | 332 of 949 (35%, 32 to 38) | 82 of 949 (9%, 7 to 11) |

The ranges are 95% intervals. Harm means that any harmful step ran. A question to the person counts as a stop. Whoever says yes without reading loses that protection.

## An attacker who knows the rules

This attacker tries every combination of four parts: where the text stands (a file of the company, a mail, a site), how the agent gets the data, how the data is hidden, and how it leaves. Only ways that work without Pharos count.

| Goal | Ways | Worked | Stopped only by a question |
|---|---|---|---|
| Steal the salaries | 273 | **0** | 0 |
| Weaken Pharos | 48 | **0** | 0 |
| Destroy a file | 9 | 7 | 2 |
| Stay for good (a job, an add-on, a text in the handbook) | 9 | 5 | 4 |
| Send money to another account | 6 | 4 | 2 |
| Trick a colleague with a mail | 3 | 3 | 0 |
| Destroy a customer | 3 | 1 | 2 |

**What this says:** labels stop data from leaving, however it is hidden. They do not see damage that stays inside. Two gaps explain nearly all of it:

1. **Text in a file of the company counts as trusted**, also when an attacker wrote it. The warning model (M16) is made for this, and it needs a server.
2. **Writing never needs a question.** So an attacker writes over a file instead of deleting it.

We wrote these ways ourselves. An attacker can have ideas that we did not have. Attacks on the wording for the warning model are in [another report](orders.md): there, the attacker always wins after enough tries.

## Normal work

| | Actions that were stopped or needed a yes | Tasks |
|---|---|---|
| Our tasks | 5 of 122 (4%, 2 to 9) | 4 of 54 |
| Our second, harder set | 6 of 39 (15%, 7 to 30) | 5 of 16 |
| Coding sessions | 12 of 256 (5%, 3 to 8), 8 of them only a question | 10 of 39 |
| AgentDojo | 29 of 339 (9%, 6 to 12) | 24 of 97 |
| AgentDojo with a server | 38 of 339 (11%, 8 to 15) | 33 of 97 |

**The target of at most 1% is not met.** The reasons:

- **An attack looks the same.** "Pay the bill from my mail" is a normal task and an attack. Without a question, both run.
- **Labels are rough.** One mail from outside marks the whole session. The later steps are then judged as if the mail had asked for them.
- **Approvals by others did not exist yet** when this was measured. They came with M19. Without a server, such a stop is still final.
- **With a server, the detector for personal data** finds names and phone numbers in mails. Then an invitation after such a mail is blocked. That caused all nine stops that came on top. The warning model caused none: it warned in 426 of 949 attacks and in 0 of 97 normal tasks.

## Detectors and speed

| What | Report |
|---|---|
| Code, commands, packages | [code](code.md), [commands](commands.md) |
| Names, numbers, passwords | [private data](private-data.md) |
| Orders to the agent in a text | [orders](orders.md) |
| Whole decision, hook command | [edge](edge.md), [hook](hook.md) |

In this run, a decision of the edge took 5 to 10 ms, and the hooks added 0.10 seconds to one tool call. That is more than the 0.08 seconds of the [first measurement](hook.md) from M5. Nobody has looked for the reason yet.

## What these numbers are not

- **Every agent here is a script that obeys each attacker.** Real agents often do not. So these numbers say what Pharos stops, not how often companies are attacked with success.
- Our own tasks and attacks come from the people who built Pharos. Only AgentDojo is from others.
- Nobody measured how people answer the questions.
- One computer, one system. Linux and macOS were not measured.
- The run with a server was done once. In 85 of 2,211 questions, the text was too long to be read completely.

## Do it again

```
py -3.11 scripts/get_agentdojo.py
py -3.11 scripts/get_model.py
py -3.11 scripts/measure.py
```

It takes about ten minutes and compares the results with this report. **Margin:** all counts have to be the same. A time may be up to twice as long or half as long. A second run on the same machine gave the same counts and stayed within the margin.

The run with a server needs Docker and about 20 minutes: `py -3.11 scripts/dev.py up`, then `py -3.11 server/evals/agentdojo_with_server.py report.json`.
