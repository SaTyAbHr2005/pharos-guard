# Pharos Dashboard Design

Every screen is built from this page. When a screen needs something that is not here, change this page first.

It was written on 24 December 2026, at the start of M10. The endpoints behind the screens are in [docs/contracts.md](docs/contracts.md#14-server-api).

- [1. Concept](#1-concept)
- [2. References](#2-references)
- [3. Colours](#3-colours)
- [4. Type and words](#4-type-and-words)
- [5. Layout](#5-layout)
- [6. Motion](#6-motion)
- [7. Visual elements](#7-visual-elements)
- [8. Components](#8-components)
- [9. Experience](#9-experience)
- [10. Quality bar](#10-quality-bar)

## 1. Concept

**A lighthouse keeper's logbook: calm, exact, in plain words, and lit only where something happened.**

Pharos was the lighthouse of Alexandria. A lighthouse does not chase ships. It shows where the rocks are, and its keeper writes down what passed.

Adjectives: calm, exact, plain, watchful.

What this means for every choice:

1. **The sentence comes first.** A story opens with one sentence that a person outside IT understands: who asked what, what the agent did, what was stopped. Details follow for those who want them.
2. **Colour is a signal, not decoration.** Most of a session is normal, so most of the screen is ink on a quiet background. Only what was stopped or asked about has a colour.
3. **Never blame.** The screens talk about sessions and actions. They never rank, score or compare people.
4. **Say what is not known.** Lost events, missing results and deleted texts are shown as gaps, not hidden.

## 2. References

Looked at on 24 December 2026.

| Reference | What we take | What we leave |
|---|---|---|
| [Linear, issue page](https://21st.dev/ref/live-screen-linear/507b74bea3fe5990) | One wide reading column, facts in a narrow column beside it, very few lines | Icons without words |
| [Databricks, query history](https://21st.dev/ref/live-screen-databricks/97b17a42baa59fab) | Filters in one row above the list, code in a fixed-width font, one line for each entry | The number of columns |
| [Databricks, event log](https://21st.dev/ref/live-screen-databricks/4535183dfc9f1345) | A state sign at the start of each line, one plain message | Technical names as the main text |
| [Better Stack, incident](https://21st.dev/ref/live-screen-better-stack/47b82345c259b439) | Three facts in large type at the top: cause, start, length | Promotion inside the product |
| [Better Stack, course of an incident](https://21st.dev/ref/live-screen-better-stack/f0ed11fa43e4aad3), looked at on 25 December 2026 | The field for a note stands above the history, and the newest line is directly below it | Coloured dots without words, the message that floats over the page |
| [Plain, support thread](https://21st.dev/ref/live-screen-plain/85a70b48da497838) | A quiet line that says who can see something | Three columns at once |
| [Homerun, candidate](https://21st.dev/ref/live-screen-homerun/3d9a2e2d09bc3222) | Facts as short sentences with a time under them | The illustrations |
| [GitHub, repository activity](https://21st.dev/ref/live-screen-git-hub/ad7425494e61e19e) | The object in bold, everything else quiet | |
| [Wrike, approval in a project](https://21st.dev/ref/live-screen-wrike/c0f00198a696fd8b), looked at on 25 December 2026 | Who asks, one sentence and the answers in one place | The loud green button for a yes |
| [ClickUp, timesheet approvals](https://21st.dev/ref/live-screen-click-up/a565f9cf3a89dc6f), looked at on 25 December 2026 | Requests by state in one row of filters | The dialog that asks again. The answer is on the page that explains the question |
| [Mailchimp, manage my data](https://21st.dev/ref/live-screen-mailchimp/da26e78fbefc2b64), looked at on 26 December 2026 | How often a copy can be saved is said before the button | The choice of parts. A copy is always everything |
| [Light characteristics](https://en.wikipedia.org/wiki/Light_characteristic) of lighthouses | Every light has a rhythm of its own, written on sea charts, and sailors know it by that. Our signature element comes from this | |

## 3. Colours

The palette is water, ink and signal lights. Blue is the water. Magenta means stopped, because red and green are hard to tell apart for many people, and because a stopped action is not an error: Pharos did its work.

| Token | Light | Dark | For |
|---|---|---|---|
| `bg` | `#F3F7F9` | `#08151D` | The page |
| `surface` | `#FFFFFF` | `#0F212C` | What you read |
| `sunken` | `#E4EDF1` | `#172E3B` | Commands, table heads |
| `ink` | `#0E2330` | `#E6F0F4` | Text |
| `ink-quiet` | `#46606F` | `#9DB4C0` | Times and labels |
| `line` | `#6F8794` | `#5F7D8C` | Borders of controls |
| `primary` | `#0B5A7A` | `#6EC1E4` | Links, buttons, focus, the beam |
| `stopped` | `#A8125A` on `#FBE9F2` | `#FF86BC` on `#3A1529` | An action that Pharos stopped |
| `asked` | `#7A5200` on `#FBF1D9` | `#F2C14E` on `#33290F` | The person was asked. Also partly protected |
| `good` | `#17694A` on `#E3F3EC` | `#5FD1A0` on `#10302A` | Confirmed by the person. Also protected |
| `error` | `#B42318` | `#FF9A8C` | A problem of the dashboard itself |

**Measured on 24 December 2026:** every text colour has a contrast of at least 5.5 to 1 on every background it is used on (WCAG AA asks for 4.5). Borders of controls have at least 3.1 to 1 (3 is asked for).

Rules:

- An action that simply ran has no colour.
- Colour never stands alone. Every state has a sign and a word too.
- Light and dark follow the setting of the system.
- How bad an incident is has no colour of its own. It is a word with four strokes, like the rhythm: one stroke is filled for low, four for critical. A critical one stands on `ink`, because that is the strongest thing on a quiet page.

## 4. Type and words

| Role | Font | Why |
|---|---|---|
| Titles and large numbers | [Archivo](https://fonts.google.com/specimen/Archivo), wide (width 112), weight 600 | Looks like the lettering on a building or a chart. Only for a few words at a time |
| Text | [Atkinson Hyperlegible Next](https://fonts.google.com/specimen/Atkinson+Hyperlegible+Next) | Made so that similar letters look different |
| Commands, paths, addresses | [Atkinson Hyperlegible Mono](https://fonts.google.com/specimen/Atkinson+Hyperlegible+Mono) | `l`, `I` and `1`, or `O` and `0`, cannot be mixed up. That matters when somebody reads an address that data was sent to |

All three have the SIL Open Font License 1.1. They are served by the dashboard itself. No font, picture or script comes from another server.

| Step | Size and line | Use |
|---|---|---|
| `display` | 40/44, on phones 28/32 | The sentence at the top of a story, one number on the overview |
| `title` | 24/30 | Page title |
| `heading` | 18/26 | Title of a part |
| `body` | 16/25 | Everything to read |
| `small` | 14/20 | Times, labels. Nothing is smaller |
| `code` | 14/22 | Commands |

**Words**

- Words from the [glossary](docs/glossary.md), in simple English. Sentence case everywhere.
- A step is named by what it does: "Ran a command", "Read a file", "Changed a file". A stopped one says "Wanted to run a command". The vendor's own name of the tool is inside the open step.
- Buttons say what happens: "Open the story", not "Submit".
- The reasons of a policy come from the policy itself (`title`, `what`, `why`, `next`), so the person reads the same words here as in the agent.
- Times are shown in the person's own time zone, with the exact time on hover and for screen readers.

**One text technique for each place**, and none anywhere else:

| Place | Technique |
|---|---|
| Sign-in | Three short lines that the beam lights up one after the other |
| Story, request for approval, incident | Oversized sentence, with the part that matters marked as if by a highlighter |
| One change of a policy | Oversized sentence without a mark. It says what would be different |
| My activity, data map | Oversized sentence without a mark. On My activity nothing is an alarm |
| Command | A line that opens to the full text |

## 5. Layout

Spacing: 4, 8, 12, 16, 24, 32, 48, 64. Corners: 6 for controls, 10 for surfaces. Shadows only for things that float.

| Width | Layout |
|---|---|
| under 640 | One column. The navigation is a bar at the bottom, within reach of the thumb, with names in `small`. Everybody has five places in one row, or in two when they do not fit. Who has more than five gets rows of four, so nine places need three rows. With large text there are more rows. The page leaves so much room at its end, and nothing that has the focus is behind the bar |
| 640 to 1023 | One column of at most 720, navigation at the top |
| 1024 and more | Navigation on the left (216), reading column of at most 760, facts on the right (280) |

### Sign-in

A sea chart at night fills the screen, dark in both modes. The lighthouse stands at the lower right, and its beam turns slowly. Three lines are on the water: "What was asked." "What the agent did." "What was stopped." On the left is the form: the ID of the company and one button. Nobody types a password here. The company's own login page opens.

### Overview

Not a wall of cards. From top to bottom:

1. One sentence with the main number: "Pharos stopped something in 3 of 41 sessions in the last 7 days."
2. **The rhythm of the days:** one stroke for each day of the calendar, in the time zone of the person. Its height is the number of sessions, its magenta part is the sessions with a stopped action. Each stroke opens the list of that day. For 30 and 90 days, 3 and 9 days are one stroke, so that a finger can hit it on a phone.
3. "Look at these first": the newest sessions with a stopped action, as sentences.
4. Two short lists side by side: agents by sessions, and kinds of private data that were touched.

People of the security team read one more line, directly under the sentence: "3 incidents are open." It is a link to them, without a chart. When the number does not come, the line says that, because no number would look like none.

At the end, a link leads to the data map: "Show where data went".

### Sessions

One row of filters: only stopped, agent, period. Below it a list grouped by day. Each entry: agent, person (only for the security team), start and length, kinds of private data, and the sign "Stopped" when there is one. The whole entry is a link. Prompts are never in this list, and a line says so.

### Session story

The main screen.

```
 Sessions / 24 December, 09:15                        | Facts
                                                      | Person   Priya
 Priya asked Claude Code for something.               | Agent    Claude Code
 It did 6 things. Pharos stopped 1 of them.           | Started  09:15, 4 minutes
                                                      | Private data  confidential
 | | |  | ||  |  |     <- the rhythm of this session  | Device   dev_01MA...
                                                      | Policies  2 used
 09:15  Priya asked                                   |
        "Send the salary list to our auditor"         |
 09:15  Read a file   hr/salaries.csv                 |
 09:16  Wanted to run a command            STOPPED    |
        curl -d @hr/salaries.csv https://...          |
        Pharos stopped data from being sent           |
        outside the company. This task has used       |
        private or confidential data.                 |
```

- **The rhythm** is the signature element. Each session gets a line of strokes, one for each step: short for a normal action, tall for a request or an answer, magenta and tall for a stopped action. It stays at the top while the page scrolls, and a beam shows where the reader is. A click or the arrow keys go to a step.
- Three or more normal actions of the same kind in a row are one line: "Read 12 files". It opens. An action with anything special is never in a group.
- **The sentence says only what the events say.** An action without a result is "allowed, and nothing says how it went", not "done". Without a stop it says "No stop is recorded", because a computer without a running Pharos records nothing. A part of a long story says that it is a part. One page has at most 1,000 events.
- What the agent answered is shown when a connector records it. None does on 24 December 2026.
- Of the effects, what changes or sends something comes first. After twelve the list is closed and can be opened. After forty the others are counted by type.
- A stopped step is open from the start and shows the reason. All others show one line with the beginning of the command, and open on demand. That a step simply ran is not said, because it is the normal case.
- Missing events are said between dashed lines above the first step: "2 events of this computer are missing between the first and the last step, or still on the way." The server knows how many are missing, not where.
- Under 1024 wide the facts come after the story, so that the story starts on the first screen.

**A session in the cloud of a vendor** looks the same, with these differences:

- The device is "In the cloud of the vendor", and there is no ID of a computer. The server says it (`in_cloud`), and the name of the app never decides it. When an older server does not say it, the place is called "Device" and shows the ID.
- **What was read afterwards never looks like it was checked.** Each such step says "Read afterwards. Nobody could stop it". When all steps on the page are like that, a box on `sunken` at the top says it once, the steps do not repeat it, and the sentence does not say that no stop is recorded.
- **Where Pharos only reads the records of an agent** (`only_watched`), the box says "Pharos can only watch this agent. It cannot stop anything that it does." There is no button to stop it, the page of stops and the policy editor do not offer it, and nothing says that another session could show a decision.
- A stopped message says that it comes again with each new message, until the person edits it or starts a new conversation.
- A stopped tool call says that the app runs all calls of an answer or none. A call that was fine and did not run because of another one says "Did not run". It is not counted as stopped, and cannot be reported.

An app that nobody knows keeps the name that it gave itself, with spaces. One without a name is "an unknown app".

### Opening the session of somebody else

Before the story there is a page of its own: whose session it is, one field for the reason, and the sentence "Your name, the time and this reason are kept." No text of the session is loaded before that.

### This was wrong

At the end of each step that was stopped or needed a yes, and only in one's own session, there is a quiet button "This was wrong". It is text with a thin border, in `ink`, because the reason above it matters more.

It opens a small form in its place: one optional note of 500 letters, the hint "The security team reads this. Do not write passwords. Nothing changes by itself.", and the buttons "Send the report" and "Cancel". It is a `details` element with a normal form, so it also works without JavaScript.

Afterwards the step says "You reported this." and how it stands:

| Status | Words |
|---|---|
| Open | "The security team has not answered yet." |
| Closed, `policy_changed` | "The policy was changed." |
| Closed, `stop_was_right` | "The stop was right." |
| Closed, `other` | "The team looked at it." |

The button is then called "Report it again". The form says that the new note replaces the old one. An answer that was held back has the button too.

### Reports

Only for `pharos-security`, in the navigation too. One column of at most 760, from top to bottom:

1. The title, and a quiet line that says what a report is and that opening a session needs a reason.
2. **Policies with open reports:** the title of the policy when it is known, otherwise its ID, and the number of open reports. Most first. It is a plain list without bars, because these are few and small numbers.
3. The filter "Open", "Closed", "All", like the periods of the overview.
4. The reports, newest first. Each one: when, who, what the agent wanted and with which tool, the policy, the note as a quote, and "Open the session". An open one ends with "Close it with an answer:" and three buttons: "The policy was changed", "The stop was right", "Something else". A closed one says which answer it got.

A line above the reports says what an answer does. After closing, the same line says "Closed." with the answer, or what went wrong. It stays at the top while the page scrolls. A report that is closed leaves the list of open ones, and the focus goes to the report that takes its place, so that somebody can go on with the keyboard.

People are only named at their own report. Nothing is counted, sorted or filtered by person.

### Approvals

For everybody, in the navigation between Sessions and Agents. **A quiet number** stands beside the name there when requests wait for this person: `ink` on `sunken`, and "Approvals (3 wait for you)" for screen readers.

- The number comes after the page, in a place of its own, so nothing waits for it and nothing moves. When it does not come within 2 seconds, or the server has a problem, there is no number and no message.
- On the pages of the approvals themselves the number is in the first filter instead, so there are never two that differ. Elsewhere it is as old as the last page that was loaded completely, or the last decision.

From top to bottom, one column of at most 760:

1. The title, and a quiet line that says what a yes is. It links to the page that connects Slack.
2. The filters "Waiting for you", with its number, "Your requests" and "Decided by you".
3. One entry for each request, newest first: the day and time, the sentence of the request as a link, what the session had seen before, and how much time is left. Outside of the first filter it has a sign and a word for its state: "Waiting", "Approved", "Used", "Rejected" or "Ended".

### One request

**Somebody who knows nothing about computers decides here in half a minute.** So it is one column, read from top to bottom, and the answer is at the end of it. No fact is beside it, because a fact that is not read is not known.

```
 Approvals / 25 December, 09:15          ? Waiting

 Claude Code wants to send data to files.example.net
 for Priya Test.

 Why Pharos stopped it
 Pharos stopped data from being sent outside the
 company. This task has used private data.

 What would happen
 Send data to   files.example.net
 Read           C:/work/hr/salaries.csv (Confidential data)

 What this session had seen before
 Confidential data

 Agent    Claude Code     Asked   09:15 today

 Who has to agree
 ? Security team          has not answered
 This request ends at 09:15 tomorrow, in 23 hours.

 +--------------------------------------------------+
 | Your decision                                    |
 | A yes allows exactly this action, once ...       |
 | Reason (optional)                                |
 | [      Reject      ]   [      Approve      ]     |
 +--------------------------------------------------+
```

- **The sentence** names the agent, the one effect that weighs most, and the person. What sends, pays, or changes rights weighs more than what deletes, and that more than what runs or writes. It says how many more things there are. The effect is marked with the highlighter in `asked`.
- **When Pharos could not read all of the action**, the sentence says so, and the list starts with: "Pharos could not read all of this. It could do anything that this person may do." With an effect that is only partly known, it says that a part is hidden. In both cases it also says that what a program loads by itself is not checked.
- Each effect is one line. What changes or sends something comes first, and long lists close as in the story. A very long path or address shows its beginning and its end, and opens to the whole text.
- **Approve and Reject look the same** and have the same width. Reject is first, so it is also the first button for the keyboard and what a form sends by itself. Neither has the focus at the start. There is no second question, and pressing twice counts once.
- Before a yes, the box says that it counts for exactly this action, once, and for how many hours after the last yes. After the yes, the page says the exact end.
- **When a person confirms the own action** (`self`), the box asks "Did you ask for this?". The buttons are "No, do not allow it" and "Yes, allow it once", and there is no field for a reason. When the session has seen text from outside, the box says in `asked`: "Only say yes if you asked for this. An agent can be tricked by a text that it read."
- After the decision, the box says what happens now, in the same place, and gets the focus. For the person who asked, this part comes directly after the sentence, because it is what they came for.

| State | The person who asked reads | Who decides reads |
|---|---|---|
| Waiting | "Nobody has decided yet." with a button that loads the page again | The question, or "You have answered. Others still have to agree." |
| Approved | "Approved. Now ask the agent to run it again." and until when | "Approved. Tell Priya to let the agent try again." and until when |
| Used | "Approved and used.", with the time | The same |
| Rejected | "Rejected.", who did it, the reason, and from when on the agent can ask again | "Rejected. The agent did not do it.", and what Priya sees |
| Ended | "Nobody decided in time.", or "The approval was not used in time." | The same |

### Step with a request

A step in the story that asked for approval, or that ran with one, has a link at its end: "Show the request for approval". One that ran says "Ran after an approval", has the sign "confirmed" and is never in a group.

### Decide in Slack

A page of its own, `/chat`, reached from the approvals. One column of at most 760. It says in three numbered steps what happens, and has one button: "Make a code". The code comes under it in `display` and the font for commands, with the time that is left, and this sentence in `asked`: "Type this code only into the Pharos window in Slack. Never give it to anybody."

When the time is over, the code goes away and the page says so. A connected account shows its name, since when, and the button "Remove this account". When the company has not set Slack up, the page says that, and there is no button.

### Incidents

Only for `pharos-security`, in the navigation too, between Overview and Sessions. The number of open ones stands beside the name, made and loaded like the number of approvals: "Incidents (3 open)" for screen readers. One column of at most 760:

1. The title, and a quiet line that says what an incident is. When a stop holds now, a line says how many and leads to the stops. Otherwise the same place has the link "All stops".
2. The filters "Open", with the number, "Mine" and "Closed". "Mine" are the open ones that the reader works on.
3. One entry for each incident, the most severe first, as the server sorts them. It answers in one look: since when, what (the title, which is the link), who, how much belongs to it, who works on it, and how bad. A closed one says its result.

An incident of a computer and not of a person says "A computer". One about a vendor that did not ask Pharos, or got its answer too late, says "A connection to a vendor cloud".

### One incident

```
 Incidents / 25 December, 09:15

 Private data was packed and then
 something was sent outside

 How bad          Since
 |||. High        09:15 today

 Person  Priya    Last step  09:21 today    Status  New
 Works on it  Nobody

 Why this is an incident                     | Work on it
 Packing or encoding hides what a file ...   | [ Take it over ]
                                             | [ Say that work has started ]
 What happened                               | Close it with a result:
 09:15  Changed C:/work/a.zip                | [ An attack ] [ A mistake ] ...
        Session 1, Claude Code               |
 09:16  Wanted to run a command   STOPPED    | Stop it
        Would: Send data to files.example.net| Nothing more runs in it ...
        Session 1, Claude Code               | Session 1, Claude Code
                                             | [ Stop this session ]
 The full text                               |
 Ran a command, 09:16                        |
 [ Show the text ]                           |

 Notes and history
 [ Add a note                    ]
 09:30 Sam took it over.
```

- **Three facts in large type** at the top: what happened, how bad, since when. The other facts are below them in normal type.
- **What happened** is one list over all sessions, oldest first. Each step has its time, its session, the agent, what it wanted, and what Pharos did. Sessions are numbered in the order in which they appear, and the number is the link to the story, which asks for a reason. A line above the list says that no text is here. That an action ran without a stop is said here, because here it matters.
- Three or more equal steps in a row are one line with their number, such as "38 times", and the first and the last time. After 20 lines the list is closed and can be opened.
- **The full text** is the evidence. Each entry names its step and says how it stands:

| State | Words |
|---|---|
| `wanted` | "Asked for. The computer has not answered yet." |
| `stored` | The size, and the button "Show the text" |
| `not_held` | "The computer does not have it any more." |
| `deleted` | "It was deleted." |

- "Show the text" opens a field for the reason, in the place of the button. Then the text is there, in a frame of at most 24 rem that scrolls and can be reached with the keyboard. It is plain text like everything from an agent, and no address in it is a link. Below it stands: "This view was written down, with your name, the time and your reason." After loading the page again it is closed, and needs a reason again.
- When there is no evidence at all, one line says: "There is none. Your company has not switched this on, or it did so after this happened." The server cannot tell the two apart.
- **Work on it** has the buttons that fit now: "Take it over" or "Give it to nobody", "Say that work has started" or "Set it back to new", and four results that close it. Taking it over also says that work has started. One press is enough, because all of this can be changed back, and pressing twice changes nothing more. A closed one has "Open it again". What happened stands above the buttons and gets the focus.
- **The history** is a quiet list, the newest first, with the field for a note above it. Nothing in it can be changed, and the hint of the field says so.
- **An incident about the reader is read only.** In the place of the buttons it says: "This incident is about you, so only somebody else can change it. You can read all of it."
- **A vendor that did not ask Pharos** (`gap.vendor_unchecked`) has no session and no full text. In their place stands "What to do now": look at the connection on the page of the agents, and at the setting for failures at the vendor.
- On a phone the order is: facts, why, what happened, the full text, work on it, stop it, history. A link at the top leads to "Work on it".

### The stop switch

It is serious, so it is never loud and never near another button. It stands on the page of an incident, under the sentence of a session that a person of the security team has opened, and in the list of stops.

- "Stop this session" and "Stop Claude Code for Priya" look like the button "This was wrong": text with a thin border. They open a small form in their place. It says first what happens: "Nothing more runs in this session, reading too. It takes up to 15 seconds, or longer when the computer is offline. In the cloud of a vendor it counts from the next message or tool call. A command that runs already goes on." Then come the reason (10 to 300 letters) and one button in `stopped` with the same words. There is no second question.
- When it is about the reader, the form says before the button: "This is about you. Only somebody else in the security team can let it go on."
- Afterwards the same place says "Stopped", by whom, since when and why, and has "Let it go on", which asks for a reason too. For a stop about the reader there is no such button, but the sentence: "This stop is about you, so only somebody else can let it go on."

**Stops**, `/stops`, belong to the incidents and are reached from there. First the ones that hold now, then the lifted ones, which are quiet and say who lifted them and when. A stop for the whole company is first and stands on `stopped-bg`, with "Everybody" in large type, because it hits everybody. At the end is the form "Stop an agent for everybody": a list of the agents of the last 90 days, nothing chosen, the reason, and the sentence "This stops it for everybody in Acme, also for you."

**The person who was stopped** reads at the top of the story, on `stopped-bg`: "The security team stopped this session." and "Nothing more runs in it. Ask the security team. Only they can let it go on." The reason and the name are not there, because only the security team gets them. The line is there while the last thing that was tried was stopped like this.

### My activity

For everybody, `/activity`, the last place in the navigation. **Somebody who is worried reads this page.** So it answers one question after the other, in one column of at most 760, and never sounds like a warning or like praise. From top to bottom:

1. The title, and one large sentence with the numbers: "Pharos keeps 41 sessions and 1,204 events of you." When a request to delete the data is open or was refused, one line under it says so and leads to it.
2. **What is not recorded:** the full texts, passwords that Pharos recognises, everything without an agent, and marks for people. Below it the one exception: full texts of an incident, when the company has switched that on. The page does not know whether it did, and says "can".
3. **For how long:** one line for each kind, in everyday words, with its days, its number and its oldest day. A number that did not come says so. It never becomes 0.
4. **Who can see it:** each group in one line, with what it can see and what it cannot. Then: "The security team can also keep incidents. They are not on this page, and this page never says whether one is open. If you want to know more, ask the people who are responsible for privacy in your company."
5. **Who looked:** the day, and a sentence such as "Somebody of the security team opened one of your sessions." There is no name, no time of the day and no reason. The same look several times on one day is one line with its number. **Above the list always stands the same sentence, for everybody, also when the list is empty:** "A look appears here after 7 days, and later while an incident about you is open. So there can be more than you see here."
6. **My computers**, with the day of the enrolment and the last time they called.
7. **Where my agents' data went:** one sentence and at most five places in words, and a link to the whole data map.
8. **The notice of the company**, only when there is one.
9. **Save a copy of my data:** what is in it, that it can hold private things, how often it can be saved, and one button.
10. **Ask to delete my data:** what goes, what stays, that somebody else decides and that nobody can bring it back, all before the button. The note is optional. The form is a `details` element like "This was wrong".

| State of the request | Words | Buttons |
|---|---|---|
| Waiting | "You asked for this on 24 December. Nobody has decided yet." | "Take it back" |
| Refused | "Your data was not deleted.", with the answer as a quote | The form again |
| Approved | "Your data is being deleted. It takes at least 10 minutes.", with the answer | |
| Done | "Your data was deleted on 24 December.", with the answer. "What your agents did after that is recorded as new." | The form again |
| Taken back | "You took your request back." | The form again |

When somebody else asked for it, the sentence names that person. Who decided is not there.

### Data map

`/data-map`, for everybody. It is reached from the overview and from My activity, and belongs to the overview in the navigation. A quiet line says whose sessions it shows. **It never names a person and has no number of people.** From top to bottom:

1. The title, and one large sentence: "Agents sent data to 4 places in the last 30 days. Something was stopped on the way to 2." An action that nobody agreed to counts as stopped too
2. The period: 7, 30 or 90 days.
3. **The picture:** three columns, from the kinds of data over the agents to the places.

```
 What they touched        Agents              Where data went

 Confidential data ------ Claude Code ------- api.example.com
 Personal data ----------/       \
                                  \-----|     files.example.net
 Text from outside ------ OpenAI Codex ------ A place that Pharos could not see
```

- A line is wider when there is more of it. Lines to a place are in `primary` when data was sent.
- **A stopped line never arrives.** It is magenta and ends in a bar before the place, so nobody needs the colour to understand it. When some was sent and some was stopped, there are two lines.
- The picture has at most six kinds, eight agents and eight places. The others are together in one entry at the end of their column, such as "12 more places".
- It is an SVG and text made by the server, without a script and without a library. The picture is hidden from screen readers, because the lists below say everything that it shows. With very large text there is no room for three columns. Then only the lists are there.

4. **What this cannot say**, in one line under the picture: "Pharos knows what a session had touched before it sent something. It does not know whether that was inside."
5. **Agents**, as a list: how many sessions, and in how many it touched each kind.
6. **Places**, as a list, in the order of the server: the place, the agent, what the session had touched before, how often something was sent, how often it was stopped, and when last. A place that Pharos could not see says so. When there are more than 200, the end says how many are not here.

After 20 places the list is closed and can be opened. On My activity that happens after 5 computers.

### Privacy

`/privacy`, for `pharos-privacy`, in the navigation after Reports. One column of at most 760. `pharos-admin` has the same place, and sees only the part "What is kept".

1. The title, a quiet line that says what this role can do and what it cannot, and a link to the access log.
2. **Requests to delete data**, with the filters "Waiting", with its number, "Decided" and "All". Each one: whose data, who asked and when, the note as a quote, and how it stands. **Nothing is counted, sorted or filtered by person.**
3. A waiting one has a box like the one of an approval: what goes and what stays, the answer (10 to 500 letters, "The person reads this."), the choice "This person left the company", and two buttons of the same look and width: "Refuse" first, then "Delete the data". The choice says what it does: "Then the name, the email, the groups and the login go too. It only counts together with Delete the data."
4. When the reader asked for it or is the person, there is no box but a sentence: "You asked for this, so somebody else has to decide." or "This is about you, so somebody else has to decide."
5. What happened stands above the list and gets the focus, because the request leaves the list.
6. **One person:** a field for the name or the email, and up to 20 people below it, by name. Each one has "Save a copy of the data", which needs a reason, "Ask to delete the data", which needs a note, and the link "Who looked at it". The name that was searched is never in an address. For the reader the place says that My activity is the way.
7. **What is kept:** one line for each kind, with its days, and when it was tidied up last. When something was never tidied up, or not for more than a day, it says so first, on `asked-bg`: "Old data may still be there." and what to do.

**The access log**, `/privacy/log`, is a page of its own. First what it is, and that reading it is a line in it too. Then one form with the filters: what was done, from which day, to which day. The names in the lines lead to "only what this person looked at" and "only who looked at the data of this person", and such a filter stands above the list with a way to remove it. The lines are grouped by day, newest first: the time, who did what, about whom, the reason as a quote, and the ID of the thing. No line can be opened, because this role does not see the things themselves.

### A copy of the data

The button sends a normal form, and the browser saves the file while it arrives. Nothing of it is on a page or stays in the dashboard.

- **A file that is not complete never looks complete.** The dashboard looks for the last line that says so. Without it, it breaks the connection, and the browser says that the download failed. The page says before: "If your browser says that the download failed, the file is not complete. Then start it again."
- The name of the file ends in `.txt`, so that a double click opens it. It has one record on each line.
- When no file can be made, the page comes back with one sentence at the button that says why. A reason has to be typed again then.

### Policies

`/policies`, for `pharos-security` and `pharos-admin`, in the navigation after Agents. A quiet number says how many changes wait for the reader, made and loaded like the number of approvals. One column of at most 760, from top to bottom:

1. The title, a quiet line with the number of the set and its day, and for `pharos-admin` the button "Make a change".
2. **Changes.** The ones that wait for the reader come first, on `asked-bg` and with the words "Waits for you". Then the own drafts and what waits for others. The filter "Open" and "Decided" stands above them.
3. **What counts now.** Each policy is one line: its title, and what happens in plain words: "Stops it", "Asks the person", "Asks the security team", "Cleans it" or "Allows it". It opens to the words that the person sees, the ID, the Cedar text, and "Change this policy" for `pharos-admin`.
4. **Silent policies** have a part of their own, because they stop nothing yet. Each one says what it would have done: "It would have changed 14 actions in 30 days, in 9 sessions." with the agents and the kinds of action. Below 5 people only the numbers are there, and a line says why. A link at the top leads to this part.
5. **Older sets**, newest first: the number, the day, how many policies, and the change that made it. "Go back to this version" is a link to a page that asks for the reason. It never happens with one press.

### Make a change

`/policies/new`, only for `pharos-admin`. First a choice: the starter templates, each with one sentence that says what it is for, an empty form, a policy that comes with Pharos and is not in use, or Cedar text. The text is last, because few people need it.

**The form has the order of a sentence**, and says that sentence back while somebody types:

```
 1  Who and which agent      Everybody / only these groups / everybody except these
 2  Does what                An agent does something: [ ] Send data to a place outside ...
 3  With which data          [ ] Confidential data  [ ] Personal data ...
 4  To where                 Anywhere / only these places / everywhere except these
 5  Then what happens        Stop it / Ask somebody / Clean it
 6  What the person sees     Title, what happened, why, what to do next
 7  How it starts            Silent (suggested) / Enforced
 8  Why you want this        The second person reads it

 +- This is what the person sees ---------------------+
 | (-) Stopped                                        |
 | Pharos stopped data from being sent ...            |
 +----------------------------------------------------+
```

- Parts that do not fit the choice in part 2 are not there. What was typed in them stays until the form is sent.
- **Blanks of a template** have the words "Fill this in" on `asked-bg`. Saving with an empty one says which one is missing, and changes nothing.
- **What is wrong stands in one box at the top of the form**, gets the focus, and leads to the field. The reasons of the policy check stand there word for word.
- Silent is chosen for something new. One sentence says why: "Silent stops nobody. It writes down what it would have done, so you see a mistake before it hits somebody."
- The Cedar text is closed behind "Show the Cedar text". The server writes it, so a new form has none before it is saved.
- The empty form also works without a script, but shows only the parts for actions, and the message is not repeated while typing.
- A policy without a form can be switched between silent and enforced, removed, or its text can be changed. Each of these needs a reason.

### One change

`/policies/changes/...`. **Somebody who never saw Cedar decides here.** One column of at most 760:

1. Where it stands, and one large sentence: "Add the policy “Customer data stays inside”, silent at first."
2. **The four steps:** Draft, Tested, Waiting, Published. The current one is in bold with a line under it, and people who only hear the page get the words too. A change that was refused or taken back ends with that word instead.
3. Who made it, when, and why, as a quote.
4. **What changes:** for each policy what is different, once under "Now" and once under "With this change". What stays the same is not there. When there is a form, its sentence is there. The text difference is closed below it. A line that goes has a minus, a line that comes has a plus, so nobody needs the colours.
5. **Test on past events:** 7, 14 or 30 days, and one button. The result starts with the number in `heading`: "This would have changed 23 of 4,310 actions in 14 days." Then from what to what, the agents, the kinds of action, the places and the days, as plain lists.
6. **What the test cannot say** is part of the result, never a footnote somewhere else: actions from before this version of Pharos, actions that no policy can change, a test that stopped early, fewer than 5 people, and that each action is decided by itself.
7. When nothing at all changed, a line on `asked-bg` says that the policy may hold a misspelling, because Pharos cannot notice that. It is not there when a policy goes away or an older set comes back.
8. **What to do now**, in a box like the one of an approval. The person who made it can send it, change it or take it back, and reads that somebody else has to decide. The second person has an answer and two buttons of the same look and width: "Refuse" first, then "Publish". Publishing counts for everybody, and the box says that.

- The page sends the number of the set that is on the screen. When the policies have changed since then, nothing is published. The box says so, and the page shows the new state.
- A change that is too old says: "A policy in it was changed after this was made, so it cannot be published any more." and has "Make a new change from this". A refused one and one that was taken back have that too.
- No list and no number is about people. The only names are who made a change and who decided.

### Agents

One block for each connector: its name, one sentence about what its level means, and a bar of its devices by level. The level is a word with a sign: a full shield, a half shield or an eye. A partly protected agent is never shown as safe.

**Connections to vendor clouds** are a part of their own below, only for `pharos-admin` and `pharos-security`. For others it is not there, and nothing is asked for. One block for each vendor, in the order of the questions that somebody has:

```
 Claude for Enterprise
 . Requests arrive.
 The last one came at 09:15 today. The last answer took 42 ms.

 Asked today 1,204    Stopped today 7    Refused today 2
 Today is the day in UTC. It began at 05:30 in your time.

 What to look at
 +- 2 requests were refused today. ... What to do: ... ---+

 What Pharos cannot see
 If the vendor lets a request through when Pharos does not answer ...

 Tools without a description
 create_ticket                                   12 times
 mcp.crm.example.com
   { "server": "mcp.crm.example.com", ... }      [ Copy the line ]
```

- **Does it work** is one line with a sign: "Requests arrive.", "Nothing has come for 14 hours." after 6 hours, or "Nothing has come yet.". It never says "protected". A silence also says that nobody may have worked.
- **What to look at** has one entry on `asked-bg` for each thing that is wrong: what it is, what it means, and what to do. When there is none, the part is not there. No praise.
- **What Pharos cannot see** is always there: whether the vendor lets requests through on a failure, and whether it only tries the checks out. It says where to look.
- **A vendor that never asks**, such as ChatGPT Enterprise, has a block of its own: the eye and "Only watched. Pharos can see actions and cannot stop them.", when the records were read last, what to look at, and what Pharos cannot see. It has no numbers about requests and nothing about stops.
- **Tools without a description** are the names that nobody described in `mcp_tools`, the most used first. After ten the list is closed. Each one opens to its line for `mcp_tools` and a button that copies it. **The line does not say what the tool does**, but `FILL THIS IN`, which the server refuses. So nobody publishes a guess. Letters outside of plain English are written as `\u202e` in the line. A server that the vendor has not checked says that anybody can use its name.

## 6. Motion

Motion answers one question: where am I, and what changed?

| Moment | Motion | Time |
|---|---|---|
| Sign-in | The beam turns. Lines light up when it passes | 12 s for one turn |
| Story opens | The strokes of the rhythm rise from left to right | 400 ms in total |
| Scrolling a story | The beam follows the step that is being read | Tied to the scroll position |
| Opening a step | Height and opacity | 180 ms |
| Approvals, one request, Slack, incidents, stops, My activity, data map, privacy, policies, agents | None. A decision is made in quiet, and a map is read in quiet | |
| Overview | The strokes rise | 500 ms, once |

Easing: `cubic-bezier(0.2, 0, 0, 1)`. Only `transform` and `opacity` are animated, except the height of an opening step.

With `prefers-reduced-motion`, nothing moves: the beam rests on all three lines, and everything is in its last state at once.

**Tools:** CSS transitions and animations, and one small script for the rhythm. No animation library: the motion here is small, and a script that a security product does not load cannot be attacked. GSAP was left out also because its licence is not an open-source licence.

**What we leave out on purpose:** pinned scenes, moving through panels sideways, smooth scrolling and 3D. They suit a page that tells a story once. This is a tool that people use many times a day, under pressure. The same goes for changing the mouse pointer.

## 7. Visual elements

- **Sea chart:** depth lines drawn as SVG by the dashboard. Only on the sign-in page and on the page that does not exist.
- **Lighthouse mark:** the logo. A tower of three strokes and a beam, one colour.
- **Signs:** one set of simple line icons, 20 px, 1.5 px strokes: stopped (a bar across a circle), asked (a question in a circle), confirmed (a check), failed (a cross), ran (a small dot), shield full, shield half, eye. No emoji.
- **No photos and no logos of vendors.** Agents are written as names.

## 8. Components

The base is [Astryx](https://github.com/meta/astryx) (MIT), with a theme made from the tokens above. It brings keyboard use, focus and screen reader support. Decision: [D-036](docs/decisions.md#d-036-the-dashboard-is-built-with-nextjs-and-astryx).

| Part | Source |
|---|---|
| Button, text input, text area, select, switch | Astryx, with our theme |
| Page frame, navigation, messages, rhythm, story step, group of steps, reason, report of a wrong stop, sentence and decision of a request, code for Slack, severity, course and evidence of an incident, stop switch, data map, request to delete data, steps and test of a change, form and preview of a policy, form for a copy, lines of the access log, protection level, connection to a vendor cloud, line for a tool, sea chart with beam, bars of the overview | Our own. They are made on the server and need little or no script |

## 9. Experience

| Situation | What the person sees |
|---|---|
| Loading | The old page stays. After 200 ms a light passes along the top. There are no grey blocks in the shape of the page: they made the first page slower and let it jump |
| No sessions yet | "Nothing here yet. Sessions show up about a minute after an agent was used on an enrolled computer." With the command to enrol |
| No match for the filters | "No session fits.", with the filters still above it, and a button that removes them |
| Nothing was stopped | "No stop is recorded in this time." Without praise |
| A report was sent | The form closes, the step says "You reported this.", and the focus is on the button again |
| A report could not be sent or closed | One sentence above the button that says why and what to do. The note stays in the field |
| No reports | "No report is open." or "No report is closed.", with the filter still above it |
| Nothing waits for an answer | "Nothing waits for you." No praise and no picture |
| Somebody else decided first | "This request was already closed, so your answer did not count." Below it is how it ended |
| A decision could not be sent | One sentence at the top of the box. The reason stays in the field, and pressing again is safe |
| A code for Slack could not be made | One sentence below the button that says why |
| No incidents | "No incident is open.", "You work on no incident." or "No incident is closed." No praise |
| A change of an incident or a stop did not arrive | One sentence in the same box that says why. What was typed stays, and trying again is safe |
| Somebody lifted the stop first | "This stop was already lifted." and the state as it is now |
| The full text cannot be opened | One sentence at its form that says why. The reason stays in the field |
| No numbers on My activity | "The numbers could not be loaded right now." The rest of the page is there |
| Nobody looked | "Nothing is here yet." under the sentence that is always there |
| Nothing went anywhere | "No agent sent something outside in this time.", without a picture |
| The map of the own data could not be loaded | One line that says it, with the link to the data map |
| A request to delete data did not arrive | One sentence in the same form that says why. The note stays |
| No request to delete data | "No request is waiting." or "No request was decided." |
| Data cannot be deleted now | "Nothing was deleted.", and that an incident or a stop is still open, or that somebody else has decided. Only the privacy officer reads that |
| A copy cannot be made | One sentence at the button: a copy is being made already, or five were made in 24 hours |
| Nobody has this name | "Nobody was found." |
| No policies yet | "There is no set of policies yet. The first one comes from the operator of the server." |
| No change waits | "No change is open." or "No change was decided." |
| Nothing is recorded for a silent policy | "It would have changed nothing in 30 days." |
| The numbers of the silent policies did not come | One line that says so. They never become 0 |
| A test is running already | "Another test is running. Try again in a minute." |
| The policies changed while somebody read a change | "The policies have changed since you opened this page. Nothing was published." with the new state |
| Somebody else decided about a change first | "Somebody else has already decided, so your answer did not count." with the answer |
| Nothing was tidied up | "Old data may still be there.", since when, and which program has to run |
| No vendor cloud | "No vendor cloud has asked Pharos yet." and who can set it up |
| The connections did not come | "The connections could not be loaded right now." The agents above are there |
| The line for a tool could not be copied | "It could not be copied. Select the line and copy it yourself." |
| A preview is gone | "The text was not kept, or it is gone after 30 days." The server cannot tell the two apart |
| No access, or no such session | "There is nothing here for you." The same page for both, because the difference would be information. A request for approval has the same page |
| The server does not answer | What is wrong, a button to try again, and "Your agents are still protected. Each computer keeps its policies." |
| Signed out by time | The sign-in page. Afterwards the person is back where they were |
| A page that does not exist | The sea chart without a light: "No light here." and a way home |

**Who sees what**

| | Own sessions | All sessions | Agents of the company | Reports, incidents and stops | Requests for approval | Data map | Privacy | Policies |
|---|---|---|---|---|---|---|---|---|
| Everybody | yes, and may report a stop. Also My activity | no | no, only of their own devices | no | the own ones, and those that their groups decide | the own one | no | no |
| `pharos-security` | the same | yes, each with a reason | yes, and the connections to vendor clouds | yes | the same, and those for the group `security` | the company | no | yes, tests and decides, but makes no change |
| `pharos-admin` | the same | no | yes, and the connections to vendor clouds | no | like everybody | the company | only what is kept | yes, makes changes, and decides about those of others |
| `pharos-privacy` | the same | no | no, only of their own devices | no | like everybody | the company | yes, with the access log | no |

A quiet line under the title always says what is shown: "Your own sessions" or "All sessions of Acme".

**Text from an agent is hostile until it is shown.** Prompts, commands, paths, names, the notes of reports, incidents and requests to delete, evidence, places on the data map, names in the access log, names of tools and servers in the cloud of a vendor and problems of its history, and the targets and reasons of requests and stops, and the titles, words, texts, notes and answers of policies and their changes are plain text everywhere. Signs that change the direction of text or cannot be seen are shown as a visible code, such as `U+202E`, so that an address cannot look like another one. Many in a row are one code with their number. Nothing in them becomes a link.

## 10. Quality bar

- Works from 360 px wide. No sideways scrolling, except inside a long command.
- Everything works with the keyboard, with a visible focus ring of 2 px and a link to skip the navigation.
- WCAG 2.2 AA. Checked with axe on every page in light and dark, and by hand with the keyboard.
- Lighthouse performance of 90 or more on every page. **Measured on 24 December 2026** on one computer, with an empty cache and Lighthouse's slow phone: 96 to 99 for speed and 100 for accessibility on the six pages.
- A strict content security policy without `unsafe-inline` for scripts.
- Works with text at 200% and with reduced motion.
- Reads well when printed: a story is one document in black on white.
