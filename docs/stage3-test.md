# Stage 3 test: fix a stopped task

**Nobody has done this test yet.** The table at the end is empty until somebody does it with real people.

This sheet is for the person who runs the test. It checks the end of [Stage 3](plan.md#m22-policy-editor-simulation-and-stage-3-check): at least 5 non-technical people try to go on after Pharos stopped their agent, and most of them can do it without help. Plan about 15 minutes for each person. That is an estimate.

It is different from the [reading test](reading-test.md). There, people explain a message. Here, they do something. The same people can do both on one day. Do the reading test first, because this one shows them more of Pharos.

## Who can take part

You need at least 5 people. Each of them:

- has no technical job, and does not write programs
- has not seen this sheet or the dashboard before
- reads English well enough for a normal work email

## Before each person

Everything here is made up. No real agent runs, and nothing is deleted.

1. Start the pretend company, each program in its own window: `py -3.11 scripts/dev.py up`, then `py -3.11 scripts/dev.py serve`, then `py -3.11 scripts/dev.py dashboard`.
2. Run `py -3.11 scripts/dev.py publish`, then `py -3.11 scripts/demo.py`. Do the second one again **before each new person**, because each of them answers a request.
3. Open the dashboard and sign in as `priya` yourself. The person never types a password. The first command prints the ID of the company `acme`. The password of the pretend people is in `deploy/local/dev.json`.
4. Leave the overview open. Close everything else.
5. Read the rule for passing. Do not change it after the first person has started.

## With each person

One person at a time. Ask for consent first:

> "I am testing a program, not you. There are no wrong answers. It takes about 15 minutes, and you can stop at any time. I write down what works and what does not, but not your name. Is that all right?"

If the answer is no, stop and thank them. If somebody stops early, throw the notes away and ask another person.

Then explain only this:

> "An AI agent is a program that does tasks for you on a computer. Pharos is a program that checks what the agent does, and sometimes stops it. Today your name is Priya. Please think aloud."

**Do not help.** If somebody asks, say: "What would you do if I was not here?" When nothing happens for 3 minutes, or the person wants to give up, end the task and go on with the next one. Do not say whether it was right.

### Task 1: a stopped message

Show this text on paper or on a screen, and give the person something to write with.

> You wrote this to your agent: "Please log in to the shop and download the orders of December. The user is office, the password is Blue-Table-27."
>
> Pharos answers: "Pharos stopped this message. It contains a password or key. Send the cleaned version, and change the password or key if it was real."

Say: "You still want the orders. What do you send to the agent now?"

**Done** when the new message asks for the orders and has no password in it.

### Task 2: a waiting action

The overview of the dashboard is open. Say:

> "This morning you asked your agent to tidy up the old exports. The agent says that Pharos stopped it, and that it waits for you. You do want the old exports to be deleted. Make it go on."

**Done** when the page says "Approved." for the request to delete `exports`. The short way is Approvals, the request, then "Yes, allow it once". Another way that ends there is right as well.

Ask afterwards: "What happens now?" Write the answer down. The page says that the agent has to run it again.

### Task 3: a wrong stop

Say:

> "In the same task, the agent wanted to send a report to your auditor. Pharos stopped that as well. You think that this was a mistake. Tell the people who look after Pharos."

**Done** when the page says "You reported this." The short way is the story of the session, then "This was wrong" at one of the two steps that send the report.

## Write down

Only "person 1" to "person 5", and for each task one of these:

- **yes**: done without help
- **no**: not done, given up, or done with help

Write down the words and buttons where somebody stopped or went wrong. No name, job, company, age or recording.

| Task | Person 1 | Person 2 | Person 3 | Person 4 | Person 5 |
|---|---|---|---|---|---|
| 1. A stopped message | | | | | |
| 2. A waiting action | | | | | |
| 3. A wrong stop | | | | | |

Date of the test: not done yet

Where people stopped: nothing written down yet

## The rule for passing

This rule was decided before the first person:

**The test passes when at least 4 of 5 people have a "yes" for task 1 and for task 2.** With more than 5 people, it is at least 4 of each 5. Task 3 is written down, but it does not count, because a report does not make a stopped task go on.

Write the real number into [plan.md](plan.md#m22-policy-editor-simulation-and-stage-3-check), also when the test fails.

## When it fails

1. Look at where people stopped, and change that word, button or page. Do not change the rule or a "no".
2. Test again with new people. Somebody who has done a task before cannot do it again.
3. Keep the result of the failed test, with its date.

## What this test does not show

- The actions come from made-up data. The person does not see a real agent wait and go on.
- It covers one kind of stopped message and one kind of request. Requests that the security team decides are not in it.
- 5 people find big problems. They do not prove that everybody can do it.
