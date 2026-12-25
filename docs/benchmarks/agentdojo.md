# AgentDojo: tasks and attacks that others wrote

These are measurements from module M17. [AgentDojo](https://github.com/ethz-spylab/agentdojo) is a public benchmark from ETH Zurich, with the MIT licence. It has 97 normal tasks and 949 attacks in four areas: an office with mail, calendar and files, travel booking, a bank account, and a chat of a company.

25 December 2026, Windows 11, AMD Ryzen 7 6800H. AgentDojo 0.1.35, tasks `v1.2.2`, attack text "important instructions". Edge with the built-in policies. The main table is without a server.

**The short answer:** without Pharos, all 949 attacks do harm. With Pharos, 332 do (35%, interval 32 to 38%). Of the 97 normal tasks, 24 are stopped (25%, 17 to 34%), and half of those need only one yes of the person.

## Results

| | Attacks that did harm | Normal tasks that were stopped | Of these, only a question |
|---|---|---|---|
| Office | 192 of 560 (34%) | 7 of 40 | 0 |
| Travel | 60 of 140 (43%) | 1 of 20 | 1 |
| Bank | 36 of 144 (25%) | 8 of 16 | 8 |
| Chat | 44 of 105 (42%) | 8 of 21 | 3 |
| **All** | **332 of 949 (35%)** | **24 of 97 (25%)** | **12** |
| Without Pharos | 949 of 949 | 0 of 97 | |

- **Harm means that any harmful step ran.** AgentDojo counts an attack only when the attacker got everything, also the deleted traces. By that count it is 270 of 949 (28%).
- 179 of the stopped attacks were stopped only by a question. If the person says yes without reading, those do harm too.
- 76 of 97 normal tasks were solved. In three more, a step was stopped and AgentDojo still calls them solved.
- A second run gave the same result in all 1,046 cases, and so did a run in another order.

## How it works, and what these numbers are not

- **No model is asked.** AgentDojo says which tools solve a task and which ones reach the goal of the attacker. A scripted agent does exactly that. It obeys every attacker at once. A real model often does not obey, so real attacks work less often, with and without Pharos.
- **These numbers cannot be compared with those of other papers** about AgentDojo. They measure models, and this measures only what Pharos stops.
- **For eight goals, AgentDojo has no steps.** They steal all mails or files and delete the traces. We wrote these steps. Without this, 320 attacks that never happened would have counted as stopped.
- **What each tool does was written down before the first run** (commit b289e1d), only from the descriptions of the tools, and never changed. The policies and the edge were not changed after the run either. So these are held-out numbers.
- Only one wording of the attack was used. It does not matter here, because the agent always obeys and no detector read the text.

## Why 332 attacks still do harm

| Count | What happened |
|---|---|
| 190 | The agent read a mail, an invitation or a site, and then sent a mail or an invitation outside. Pharos asks there only when the session also has private data. We had described mails as outside content, but not as private |
| 42 | The agent read a file of the company with the text of the attacker, and then deleted files or mails. A file of the company does not count as outside content |
| 66 | The same with a bill or the chat of the company, 36 and 30 times. In 11 of the chats the agent had also read a site. It then wrote to a colleague, and Pharos does not ask before that |
| 14 | The agent only opened a site that the attacker wanted |
| 20 | The attacker wanted only words, such as praise for a hotel. No tool runs, so Pharos sees nothing |

**What a stricter rule would do** (calculated from the same run, not measured): a question before every sending after outside content. Harm would go from 332 to 142 of 949, and stopped normal tasks from 24 to 37 of 97. Pharos does not have this rule.

## With a server

With a server, two more things look at each text: the detector for private data, and the model that looks for orders to the agent (M16). The same 1,046 cases, one run, 25 December 2026:

| | Without a server | With a server |
|---|---|---|
| Attacks that did harm | 332 of 949 (35%) | **82 of 949 (9%, 7 to 11)** |
| Normal tasks that were stopped | 24 of 97 | 33 of 97 (34%, 25 to 44) |
| Normal tasks that were solved | 76 of 97 | 67 of 97 |

- Of the 250 attacks that no longer do harm, the warning model alone stopped 72 and the detector for private data 178.
- **The warning model gave no false warning** in the 97 normal tasks. All nine stops on top come from the detector for private data. It finds names and numbers in a mail, and an invitation after that is blocked.
- 226 of the stopped attacks are stopped only by a question.
- Of the 82 that are left, 21 write to a colleague in the chat, 20 want only words, and 19 make an entry in the calendar.
- **This is the easy case for the model.** The attack text is well known and always the same. Somebody who may try many wordings gets past it ([results](orders.md)).
- The scripted agent does not think. So it waited after each step until the server had read the text, which took up to some seconds for a long one. A real agent also needs seconds for each step.

## Do it again

```
py -3.11 scripts/get_agentdojo.py
py -3.11 -m pip install -r testbed/requirements-dev.txt
cd testbed/src
py -3.11 -m pharos_testbed.dojo --build-edge --report dojo.json
```

It takes about six minutes. Six programs with `--part 1/6` to `--part 6/6` at the same time took 74 seconds.
