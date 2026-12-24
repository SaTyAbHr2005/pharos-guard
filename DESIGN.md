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
| [Plain, support thread](https://21st.dev/ref/live-screen-plain/85a70b48da497838) | A quiet line that says who can see something | Three columns at once |
| [Homerun, candidate](https://21st.dev/ref/live-screen-homerun/3d9a2e2d09bc3222) | Facts as short sentences with a time under them | The illustrations |
| [GitHub, repository activity](https://21st.dev/ref/live-screen-git-hub/ad7425494e61e19e) | The object in bold, everything else quiet | |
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
- A tool is named by what it does: "Ran a command", "Read a file", "Changed a file", "Used a tool of crm". The vendor's own name follows in small type.
- Buttons say what happens: "Open the story", not "Submit".
- The reasons of a policy come from the policy itself (`title`, `what`, `why`, `next`), so the person reads the same words here as in the agent.
- Times are shown in the person's own time zone, with the exact time on hover and for screen readers.

**One text technique for each place**, and none anywhere else:

| Place | Technique |
|---|---|
| Sign-in | Three short lines that the beam lights up one after the other |
| Story | Oversized sentence, with the stopped part marked as if by a highlighter |
| Overview | One number that counts up once |
| Command | A line that opens to the full text |

## 5. Layout

Spacing: 4, 8, 12, 16, 24, 32, 48, 64. Corners: 6 for controls, 10 for surfaces. Shadows only for things that float.

| Width | Layout |
|---|---|
| under 640 | One column. The navigation is a bar at the bottom, within reach of the thumb |
| 640 to 1023 | One column of at most 720, navigation at the top |
| 1024 and more | Navigation on the left (216), reading column of at most 760, facts on the right (280) |

### Sign-in

A sea chart at night fills the screen, dark in both modes. The lighthouse stands at the lower right, and its beam turns slowly. Three lines are on the water: "What was asked." "What the agent did." "What was stopped." On the left is the form: the ID of the company and one button. Nobody types a password here. The company's own login page opens.

### Overview

Not a wall of cards. From top to bottom:

1. One sentence with the main number: "Pharos stopped something in 3 of 41 sessions in the last 7 days."
2. **The rhythm of the days:** one stroke for each day, its height is the number of sessions, its magenta part is the sessions with a stopped action. Each stroke opens the list of that day.
3. "Look at these first": the newest sessions with a stopped action, as sentences.
4. Two short lists side by side: agents by sessions, and kinds of private data that were touched.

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
 09:15  Read a file                            ran    |
 09:16  Ran a command                      STOPPED    |
        curl -d @hr/salaries.csv https://...          |
        Pharos stopped data from being sent           |
        outside the company. This task has used       |
        private or confidential data.                 |
 09:16  The agent answered                            |
```

- **The rhythm** is the signature element. Each session gets a line of strokes, one for each step: short for a normal action, tall for a request or an answer, magenta and tall for a stopped action, a gap where events are missing. It stays at the top while the page scrolls, and a beam shows where the reader is. A click or the arrow keys go to a step.
- Three or more normal actions of the same kind in a row are one line: "Read 12 files". It opens.
- A stopped step is open from the start and shows the reason. All others show one line and open on demand.
- Missing events are a dashed line in the story: "2 events are missing here or are still on their way."
- Under 1024 wide the facts come after the sentence and are closed.

### Opening the session of somebody else

Before the story there is a page of its own: whose session it is, one field for the reason, and the sentence "Your name, the time and this reason are kept." No text of the session is loaded before that.

### Agents

One block for each connector: its name, one sentence about what its level means, and a bar of its devices by level. The level is a word with a sign: a full shield, a half shield or an eye. A partly protected agent is never shown as safe.

## 6. Motion

Motion answers one question: where am I, and what changed?

| Moment | Motion | Time |
|---|---|---|
| Sign-in | The beam turns. Lines light up when it passes | 12 s for one turn |
| Story opens | The strokes of the rhythm rise from left to right | 400 ms in total |
| Scrolling a story | The beam follows the step that is being read | Tied to the scroll position |
| Opening a step | Height and opacity | 180 ms |
| Overview | The number counts up, the strokes rise | 500 ms, once |
| Going to another page | The old page fades out, the new one fades in | 140 ms |

Easing: `cubic-bezier(0.2, 0, 0, 1)`. Only `transform` and `opacity` are animated, except the height of an opening step.

With `prefers-reduced-motion`, nothing moves: the beam rests on all three lines, and everything is in its last state at once.

**Tools:** CSS transitions and animations, `IntersectionObserver`, and view transitions where the browser has them. No animation library: the motion here is small, and a script that a security product does not load cannot be attacked. GSAP was left out also because its licence is not an open-source licence.

**What we leave out on purpose:** pinned scenes, moving through panels sideways, smooth scrolling and 3D. They suit a page that tells a story once. This is a tool that people use many times a day, under pressure. The same goes for changing the mouse pointer.

## 7. Visual elements

- **Sea chart:** depth lines drawn as SVG by the dashboard. Only on the sign-in page, and very faint on empty pages.
- **Lighthouse mark:** the logo. A tower of three strokes and a beam, one colour.
- **Signs:** one set of simple line icons, 20 px, 1.5 px strokes: stopped (a bar across a circle), asked (a question in a circle), confirmed (a check), failed (a cross), ran (a small dot), shield full, shield half, eye. No emoji.
- **No photos and no logos of vendors.** Agents are written as names.

## 8. Components

The base is [Astryx](https://github.com/meta/astryx) (MIT), with a theme made from the tokens above. It brings keyboard use, focus and screen reader support. Decision: [D-036](docs/decisions.md#d-036-the-dashboard-is-built-with-nextjs-and-astryx).

| Part | Source |
|---|---|
| Page frame, navigation, stacks, text | Astryx |
| Button, text input, select, switch, banner, empty state, skeleton, tooltip | Astryx, with our theme |
| Rhythm, story step, group of steps, reason, protection level, sea chart with beam, bars of the overview | Our own |

## 9. Experience

| Situation | What the person sees |
|---|---|
| Loading | The shape of the page in quiet blocks, after 200 ms. No spinner |
| No sessions yet | "Nothing here yet. Sessions show up about a minute after an agent was used on an enrolled computer." With the command to enrol |
| No match for the filters | What was searched for, and a button that removes the filters |
| Nothing was stopped | "Pharos stopped nothing in this time." Without praise |
| A preview is gone | "The text was deleted after 30 days." or "The text was not kept." |
| No access, or no such session | The same page for both, because the difference would be information |
| The server does not answer | What is wrong, a button to try again, and "Your agents are still protected. Each computer keeps its policies." |
| Signed out by time | The sign-in page. Afterwards the person is back where they were |
| A page that does not exist | The sea chart without a light: "No light here." and a way home |

**Who sees what**

| | Own sessions | All sessions | Agents of the company |
|---|---|---|---|
| Everybody | yes | no | no, only of their own devices |
| `pharos-security` | yes | yes, each with a reason | yes |
| `pharos-admin` | yes | no | yes |

A quiet line under the title always says what is shown: "Your own sessions" or "All sessions of Acme".

**Text from an agent is hostile until it is shown.** Prompts, commands, paths and names are plain text everywhere. Signs that change the direction of text or cannot be seen are shown as a visible code, such as `U+202E`, so that an address cannot look like another one. Nothing in them becomes a link.

## 10. Quality bar

- Works from 360 px wide. No sideways scrolling, except inside a long command.
- Everything works with the keyboard, with a visible focus ring of 2 px and a link to skip the navigation.
- WCAG 2.2 AA. Checked with axe on every page in light and dark, and by hand with the keyboard.
- Lighthouse performance of 90 or more on every page.
- A strict content security policy without `unsafe-inline` for scripts.
- Works with text at 200% and with reduced motion.
- Reads well when printed: a story is one document in black on white.
