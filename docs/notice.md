# Notice for employees

## For the company: read this first

Below the line is a text that you can give to the people who work with AI agents. It describes how Pharos works. It does not know your company, so somebody has to adapt it.

1. Fill in everything in `[square brackets]`, and take out what does not fit.
2. Compare the days in the table with the page Privacy in the dashboard. An operator can have chosen fewer or more.
3. Two sentences depend on your settings. They begin with **[Choose]**.
4. Say in your own words why you use Pharos, and what happens after a serious incident. People ask that first.
5. Translate it into the languages that your people speak.
6. Put it on a page that everybody can open, and show the address in the dashboard: `python -m pharos_server.admin notice <company> <address>`. The address starts with `https://`. People then find it under **My activity**.
7. Give it to people before Pharos starts on their computer, and again when something changes.

**Ask a lawyer before you start.** This text is an example and no legal advice. Ask at least about these points: which law allows you to record this, whether people or a works council have to agree, whether you need a written risk assessment, how long you may keep each kind of data, in which country the server may be, and how people can complain. [Security, section 6](security.md#6-data-and-privacy) says what Pharos keeps, and [the blueprint, section 14](../blueprint.md#14-privacy-and-law) names two laws to raise with a lawyer.

---

# How [company] uses Pharos

*Valid from [date]. Questions: [name or team], [email], [phone].*

## What Pharos is for

An AI agent is a program that does tasks for you. It can read files, run commands and send data. Sometimes it makes a mistake, or somebody tricks it with a hidden instruction on a web page.

Pharos looks at what an agent wants to do before it does it. Most of the time, nothing happens and you go on with your work. When something looks risky, Pharos stops it or asks first, and tells you why.

[Company] uses Pharos to protect [customer data, salaries, passwords, ...]. It does not use Pharos to check how well or how fast you work.

## Which agents

Pharos is connected to these agents: [list, for example Claude Code, OpenAI Codex, our own support agent].

It works only with these agents. It does not record your other programs, your screen, your emails, your calls or the web pages that you open yourself. When an agent opens one of these things for you, that is a part of what the agent did.

## What is recorded

- **What you ask the agent.** At most the first 500 letters of each message.
- **What the agent does.** Which command it ran, which file it read or changed, which address it sent something to, when, and if it worked. This includes names of files, web addresses and email addresses. Of commands and results, at most 500 letters are kept.
- **What was stopped**, which rule did it, and who said yes or no when somebody was asked.
- **What kind of data was in the task**, such as "confidential" or "personal data".
- **Who you are:** your name, your work email, your groups, your computer, and when it was last connected.

Your own computer also remembers, encrypted and for 90 days, which files got a copy of private data. This list is not sent to the server.

Pharos looks for passwords and keys and takes them out before anything is recorded. It knows the common kinds, but not every one. So please do not give a password to an agent, and do not write private things into a message that is meant for one.

## What is not recorded

- **No scores and no rankings.** Pharos does not measure how much you work, and it does not compare people.
- **Nothing outside of these agents**, as described above.
- **No whole texts on the server in normal work.** To check a text, your computer can send it to [company]'s Pharos server. Known passwords are taken out before. The server looks at it and does not keep it.
- **[Choose] Whole texts are never kept.** *Or:* **Whole texts stay on your own computer for up to [hours, at most 72] hours**, encrypted. They are sent to the server only when they belong to a security incident.

## Who can see it

| Who | What they can see |
|---|---|
| You | Everything under **My activity** and your own tasks |
| The security team: [names or team] | A list of tasks, with the name, the agent and the time. Requests, reports of a wrong stop, and security incidents. To open the texts of your task, they have to write down a reason first |
| People who may approve: [groups] | Your request, when an agent needs their yes: your name, what the agent wants to do, and why it was stopped |
| The privacy officer: [name] | Who looked at what. Requests to delete data. This person can make a copy of your data, with a written reason, but cannot open tasks or incidents |
| Administrators: [names or team] | How well the agents on all computers are protected. Not your tasks |
| The operators of the server: [names or team] | They look after the technology, and could reach the stored data directly. [How this is limited and checked] |

**Every look at your data in the dashboard by somebody else is written down.** You find it under My activity, with the kind of person who looked, such as "security". It appears after 7 days. When there is an open security case about you, it appears only after the case was closed. The page cannot tell you that there is such a case. You can always ask [contact].

**[Choose]** [Company] sends messages about requests and incidents to [Slack, Microsoft Teams, email]. *Or:* No data goes to another service.

## How long it is kept

| What | Days |
|---|---|
| Texts of messages, commands and results | [30] |
| What the agent did, and the list of tasks | [400] |
| Your reports that a stop was wrong | [180] |
| Requests for approval, and the answers | [400] |
| Security incidents, and the texts that belong to them | [365] after something was added last |
| Who looked at what | [730] |
| Your name and email, when you do not use Pharos any more | [730] |

These are the longest times that are set for [company]. After that, the data is deleted, at most about a day later. [If you make backups: how long you keep them.]

## What you can do

Sign in at [address of the dashboard] and open **My activity**. There you can

- see what is recorded about you, and how much of it;
- see that somebody looked at your data;
- download a copy of it;
- ask to have it deleted.

When Pharos stopped something that was right, open the task in the dashboard and press **This was wrong** at this step. The security team reads it. A report does not count against you.

**When you ask for a deletion**, the privacy officer decides and gives you an answer with a reason. Nobody can decide about their own request. The request has to wait while there is an open security case about you.

**What stays after a deletion:**

- closed security cases, with the texts that were collected for them, until their own time is over;
- the list of who looked at what, and your request itself;
- the numbers of the computers that you used;
- orders of the security team to stop an agent, after they have ended;
- what you decided about the requests of other people;
- your name and work email, as long as you work with Pharos. When you leave, they can be deleted too.

What your computer has not sent yet is recorded when it arrives, and so is what you do with an agent afterwards.

## Whom to ask

- About this notice and your data: [privacy officer, email, phone].
- When Pharos stops your work: [help desk or security team].
- When you are not happy with an answer: [works council, data protection authority, address].

You may ask at any time, and asking has no bad consequences for you.
