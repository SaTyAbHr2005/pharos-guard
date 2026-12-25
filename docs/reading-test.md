# Reading test for the messages

**Nobody has done this test yet.** The table at the end is empty until somebody does it with real people.

This sheet is for the person who runs the test with friends or colleagues. It checks one "Done when" line of [M18](plan.md#m18-coaching-messages): at least 5 non-technical people read the messages, and most can explain them in their own words. Plan about 10 minutes for each reader. That is an estimate.

## Who can be a reader

You need 5 people. Each of them:

- has no technical job, and does not write programs
- has not seen Pharos, this sheet or the messages before
- reads English well enough for a normal work email

## Before the first reader

1. Copy the 6 messages below onto 6 cards or pages. Put only the situation and the message on them. The reader must not see the lines "Understood when".
2. Read the rule for passing. Do not change it after the first reader has started.

## With each reader

Sit with one reader at a time, so that nobody hears the answers of another reader.

**Ask for consent first.** Say this:

> "I am testing some messages, not you. There are no wrong answers. It takes about 10 minutes, and you can stop at any time. I write down your answers, but not your name. Is that all right?"

If the answer is no, stop and thank them. If a reader stops early, throw the answers away and ask another person.

**Then explain only this:**

> "An AI agent is a program that does tasks for you on a computer. Pharos is a program that checks what the agent does. I will show you 6 messages from Pharos. Read each one, then I ask three questions."

**For each message**, read the situation aloud, show the card, and ask these three questions. The card stays visible.

1. What happened?
2. Why?
3. What would you do now?

**Do not help:**

- Do not explain a word, also not when the reader asks. Say: "What do you think it means?" Write the word down.
- Do not nod, correct or finish a sentence.
- If the reader only reads the message aloud, ask once: "How would you say that to a friend?"

**Write down** only "reader 1" to "reader 5" and the answers. No name, job, company, age or recording. If a reader tells you something private, leave it out.

## The messages

They are copied from `guard/internal/words/en.json`, with `what`, `why` and `next` in one text. If that file has changed, copy them again before the test.

### Message 1: `flow.private_data_out`

Situation: you asked an agent to send a list to a customer.

> Pharos stopped data from being sent outside the company. This task has used private or confidential data. Remove the private parts, or ask for approval.

Understood when: the list was not sent, because private or confidential data was used in this task, and the reader would take the private parts out or ask for approval.

### Message 2: `flow.risky_after_orders`

Situation: you asked an agent to read a web page and then to update a document.

> Pharos paused this action. The agent has read a text that seems to give orders to agents. Pharos is not sure about that. Check if you asked for this. If so, approve it. If not, stop the agent.

Understood when: the action is waiting, because a text may have tried to tell the agent what to do, and the reader would first check if they wanted this action.

### Message 3: `limit.many_deletes`

Situation: you asked an agent to clean up a folder with old files.

> Pharos paused this change. The agent has deleted more than 20 files or folders in the last 10 minutes. Check that you want to delete this much, then approve it.

Understood when: many files are already deleted and the next change is waiting, because that is a lot in a short time, and the reader would check before they say yes.

### Message 4: `prompt.no_secrets`

Situation: you wrote a message to an agent and pasted some login details into it.

> Pharos stopped this message. It contains a password or key. Send the cleaned version, and change the password or key if it was real.

Understood when: the message did not go to the agent, because a password or key was in it, and the reader would send the version without it and change a real password.

### Message 5: `degraded_notice`

Situation: you asked an agent to open a report.

> Pharos let this action through with fewer checks. A part of Pharos is not working right now. If you see this again, tell the person who manages Pharos.

Understood when: the action was not stopped but was checked less than usual, because a part of Pharos has a problem, and the reader would go on and tell somebody if it comes again.

### Message 6: `unchecked_result`

Situation: you asked an agent to get a long list from another program.

> Pharos held back the answer of a tool. It could not be checked for passwords and keys. The tool has already run. Ask the agent for a smaller part of the answer.

Understood when: the tool did run but its answer was kept back, because Pharos could not check it, and the reader would ask for less at once.

## Fill in the answers

Compare the answers with "Understood when". The words may be different, the meaning must be the same.

- **yes**: all three answers are right
- **partly**: one or two answers are right
- **no**: no answer is right, or the reader thinks the opposite happened, for example that a stopped action was done

If you are not sure between two values, take the lower one.

| Message | Reader 1 | Reader 2 | Reader 3 | Reader 4 | Reader 5 |
|---|---|---|---|---|---|
| 1. Data sent outside | | | | | |
| 2. Text with orders | | | | | |
| 3. Many deletes | | | | | |
| 4. Password in a message | | | | | |
| 5. Fewer checks | | | | | |
| 6. Answer held back | | | | | |
| **Number of "yes"** | | | | | |

Date of the test: not done yet

Words that readers did not know: none written down yet

## The rule for passing

This rule was decided before the first reader:

**The test passes when at least 4 of the 5 readers explain at least 5 of the 6 messages.** Only "yes" counts as explained. "Partly" does not.

## When a message fails

A message fails when fewer than 4 of the 5 readers have a "yes" for it. This can happen even when the whole test passes.

1. Look at the answers and find the word or sentence that was misunderstood.
2. Change the words, not the rule and not the "yes". Where the texts are, and what else has to change with them, is in [contracts.md](contracts.md#words-and-languages).
3. Look for the same words in the other messages, and change them there too.
4. Test the new words with new readers. Somebody who has read the old message cannot be a reader again.

If the whole test fails, do it again with all 6 messages and 5 new readers. Keep the result of the failed test, with its date.

## What this test does not show

- It covers 6 messages, not all of them. It also leaves out the `alone` texts, and the sentences in `found` that can be added to a message.
- 5 readers find big problems. They do not prove that everybody understands the messages.
- It is about the English words only.

## Hindi

`guard/internal/words/hi.json` has not been read by a Hindi speaker, so it says `"reviewed": false`. This check is separate from the test above and needs one person who speaks Hindi and reads English well.

1. Open `en.json` and `hi.json` side by side, and compare every text.
2. Ask for each one: is the meaning the same, not weaker and not stronger? Does "may" still say "may"? Would an office worker say it like this?
3. Check that `{agent}`, `{version}` and `pharos-edge run` are unchanged.
4. Correct what is wrong, and run the tests for the words again.
5. Only then set `reviewed` to `true` in `hi.json`.
