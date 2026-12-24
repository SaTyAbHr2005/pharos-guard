/** Turn the steps of a session into what a person reads. */

import type { PolicyWords, Step, Story } from "./server/api";
import { agentName, count, REASONS, type State, stateOf, toolWords } from "./words";

export interface Entry {
  /** The number of the first step, counted from 0 */
  first: number;
  steps: Step[];
}

/** Normal actions of the same kind in a row are one entry, from three on. */
export function entries(steps: Step[], policies: Record<string, PolicyWords>): Entry[] {
  const found: Entry[] = [];
  let run: Entry | null = null;
  const finish = () => {
    if (!run) return;
    const { first, steps: inside } = run;
    if (inside.length >= 3) found.push(run);
    else found.push(...inside.map((step, at) => ({ first: first + at, steps: [step] })));
    run = null;
  };
  steps.forEach((step, at) => {
    const plain =
      step.kind === "action" &&
      step.result === "ran" &&
      step.labels_added.length === 0 &&
      reasonsOf(step, policies).length === 0;
    if (!plain || (run && run.steps[0]?.tool?.kind !== step.tool?.kind)) finish();
    if (!plain) found.push({ first: at, steps: [step] });
    else if (run) run.steps.push(step);
    else run = { first: at, steps: [step] };
  });
  finish();
  return found;
}

export interface Reason {
  id: string;
  title: string | null;
  what: string;
  why: string;
  next: string;
}

/** What the policies say about a step, or Pharos itself when no policy decided. */
export function reasonsOf(step: Step, policies: Record<string, PolicyWords>): Reason[] {
  const found: Reason[] = [];
  for (const id of step.policy_ids) {
    const words = Object.hasOwn(policies, id) ? policies[id] : undefined;
    if (words?.what && words.why && words.next) {
      found.push({ id, title: words.title, what: words.what, why: words.why, next: words.next });
    }
  }
  if (found.length > 0 || step.decision !== "deny") return found;
  const code = step.reason_code ?? "";
  const words = Object.hasOwn(REASONS, code) ? REASONS[code] : undefined;
  if (words) return [{ id: code, title: null, ...words }];
  // A policy whose words the server does not know, for example one of a single device.
  return [
    {
      id: step.policy_ids.join(", ") || code,
      title: null,
      what: "Pharos stopped this action.",
      why: "A policy does not allow it. This server does not have its words.",
      next: "Ask the person who manages Pharos.",
    },
  ];
}

export interface Part {
  text: string;
  mark: State | null;
}

/** The sentence at the top: who asked what, what happened, and what was stopped. */
export function sentence(story: Story, who: string): Part[] {
  const agent = agentName(story.session.agent);
  const actions = story.steps.filter((step) => step.kind === "action");
  const done = actions.filter((step) => !["stopped", "asked"].includes(step.result ?? ""));
  const stopped = actions.filter((step) => step.result === "stopped").length;
  const agreed = actions.filter((step) => step.result === "confirmed").length;
  const asked = actions.filter((step) => step.result === "asked").length;
  const messages = story.steps.filter((step) => step.kind === "prompt");
  const refused = messages.filter((step) => stateOf(step) === "stopped").length;
  const more = story.truncated ? "at least " : "";

  const parts: Part[] = [];
  const say = (text: string, mark: State | null = null) => parts.push({ text, mark });
  if (messages.length === 0) say(`${agent} worked for ${who === "You" ? "you" : who}. `);
  else if (messages.length === 1) say(`${who} asked ${agent} for something. `);
  else say(`${who} asked ${agent} ${more}${messages.length.toLocaleString("en")} times. `);

  if (refused > 0) {
    say(`Pharos stopped ${count(refused, "message")}`, "stopped");
    say(" before the agent got it. ".replace("it", refused === 1 ? "it" : "them"));
  }
  if (actions.length === 0) say(refused > 0 ? "" : "It answered and did nothing else.");
  else if (done.length > 0) say(`It did ${more}${count(done.length, "thing")}. `);
  if (agreed > 0) {
    say(`Pharos asked before ${more}${count(agreed, "action")}`, "confirmed");
    say(who === "You" ? ", and you agreed. " : ", and the person agreed. ");
  }
  if (stopped > 0) {
    say(`Pharos stopped ${more}${count(stopped, "action")}`, "stopped");
    say(". ");
  }
  if (asked > 0) {
    say(`Pharos asked about ${more}${count(asked, "action")}`, "asked");
    say(`, and nothing says that ${asked === 1 ? "it" : "they"} ran. `);
  }
  if (actions.length > 0 && stopped + asked + refused + agreed === 0)
    say("Pharos stopped nothing.");
  return parts.filter((part) => part.text !== "");
}

/** The name of a group, such as "Read 12 files". */
export const manyWords = (entry: Entry): string =>
  toolWords(entry.steps[0]?.tool?.kind).many.replace("#", entry.steps.length.toLocaleString("en"));
