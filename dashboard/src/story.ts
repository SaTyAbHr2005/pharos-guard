/** Turn the steps of a session into what a person reads. */

import type { Effect, PolicyWords, Step, Story } from "./server/api";
import {
  APPROVED,
  agentName,
  count,
  FEWER_CHECKS,
  HELD_BACK,
  happened,
  REASONS,
  STOP_ID,
  STOPPED_BY_TEAM,
  type State,
  stateOf,
  stoppedWithOthers,
  toolWords,
  WITH_OTHERS,
} from "./words";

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
      !step.asked &&
      step.answer === null &&
      step.labels_added.length === 0 &&
      reasonsOf(step, policies).length === 0;
    if (!plain || (run && !sameTool(run.steps[0], step))) finish();
    if (!plain) found.push({ first: at, steps: [step] });
    else if (run) run.steps.push(step);
    else run = { first: at, steps: [step] };
  });
  finish();
  return found;
}

/** Tools without a plain word of their own are only the same with the same name. */
function sameTool(one: Step | undefined, other: Step): boolean {
  const [a, b] = [one?.tool, other.tool];
  if (a?.kind !== b?.kind || one?.imported !== other.imported) return false;
  return !hasName(other) || (a?.name === b?.name && a?.mcp_server === b?.mcp_server);
}

/** Say whether the name of the tool belongs into its title. */
export const hasName = (step: Step): boolean =>
  ["mcp_tool", "function", "other"].includes(step.tool?.kind ?? "");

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
    if (id === STOP_ID) found.push({ id, title: null, ...STOPPED_BY_TEAM });
    const words = Object.hasOwn(policies, id) ? policies[id] : undefined;
    if (words?.what && words.why && words.next) {
      found.push({ id, title: words.title, what: words.what, why: words.why, next: words.next });
    }
  }
  if (found.length === 0 && step.answer === "held_back") {
    found.push({ id: "held_back", title: null, ...HELD_BACK });
  }
  if (step.degraded && step.decision !== "deny") {
    found.push({ id: "degraded", title: null, ...FEWER_CHECKS });
  }
  if (step.decision === "allow" && step.reason_code === "approved") {
    found.push({ id: "approved", title: null, ...APPROVED });
  }
  if (stoppedWithOthers(step)) found.push({ id: "with_others", title: null, ...WITH_OTHERS });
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

/** Say whether the last thing that was tried here was stopped by the security team. */
export const stoppedByTeam = (steps: Step[]): boolean =>
  steps.findLast((step) => step.decision !== null)?.policy_ids.includes(STOP_ID) ?? false;

/** Say whether every step was read afterwards from the records of a vendor. */
export const allImported = (steps: Step[]): boolean =>
  steps.length > 0 && steps.every((step) => step.imported);

/** Where a session ran. The name of the app never decides it. Null when the server did not say. */
export function placeOf({ in_cloud }: Pick<Story, "in_cloud">): "cloud" | "computer" | null {
  return in_cloud === undefined ? null : in_cloud ? "cloud" : "computer";
}

export interface Part {
  text: string;
  mark: State | null;
}

/**
 * The sentence at the top: who asked what, what happened, and what was stopped.
 * It says only what the events say. `part` means that there is more of the story.
 */
export function sentence(story: Story, who: string, part = story.truncated): Part[] {
  const agent = agentName(story.session.agent);
  const actions = story.steps.filter((step) => step.kind === "action");
  const number = (test: (step: Step) => boolean) => actions.filter(test).length;
  const done = number(happened);
  const open = number((step) => step.result === "unknown" && !step.imported);
  const untold = number((step) => Boolean(step.imported) && !happened(step));
  const stopped = number((step) => step.result === "stopped" && !stoppedWithOthers(step));
  const others = number(stoppedWithOthers);
  const held = number((step) => step.answer === "held_back");
  const cleaned = number((step) => step.answer === "cleaned");
  const agreed = number((step) => step.asked && happened(step));
  const asked = number((step) => step.result === "asked");
  const messages = story.steps.filter((step) => step.kind === "prompt");
  const refused = messages.filter((step) => stateOf(step) === "stopped").length;
  const answered = story.steps.some((step) => step.kind === "answer");
  const nobody = who === "You" ? "you" : who;
  const owner = who === "You" ? "yours" : who;

  const parts: Part[] = [];
  const say = (text: string, mark: State | null = null) => parts.push({ text, mark });
  if (part) say(`This is a part of a long session of ${owner} with ${agent}. `);
  else if (messages.length === 0) say(`${agent} worked for ${nobody}. `);
  else if (messages.length === 1) say(`${who} asked ${agent} for something. `);
  else say(`${who} asked ${agent} ${messages.length.toLocaleString("en")} times. `);

  if (refused > 0) {
    say(`Pharos stopped ${count(refused, "message")}`, "stopped");
    say(` before the agent got ${refused === 1 ? "it" : "them"}. `);
  }
  if (done > 0) say(`${part ? "Here the agent" : "It"} did ${count(done, "thing")}. `);
  if (open > 0) {
    const more = done > 0 ? " more" : "";
    const [things, go] = open === 1 ? ["action", "it"] : ["actions", "they"];
    say(
      `Pharos allowed ${open.toLocaleString("en")}${more} ${things}, and nothing says how ${go} went. `,
    );
  }
  if (untold > 0) {
    say(`Nothing says how ${count(untold, done > 0 ? "more action" : "action")} went. `);
  }
  if (agreed > 0) {
    say(`Pharos asked before ${count(agreed, "action")}`, "confirmed");
    say(who === "You" ? ", and you agreed. " : ", and the person agreed. ");
  }
  if (stopped > 0) {
    say(`Pharos stopped ${count(stopped, "action")}`, "stopped");
    say(". ");
  }
  if (others > 0) say(`${count(others, "more action")} did not run because of that. `);
  if (held > 0) {
    say(`Pharos held back ${count(held, "answer")}`, "stopped");
    say(" of a tool. ");
  }
  if (cleaned > 0) {
    say(`Pharos cleaned ${count(cleaned, "answer")}`, "asked");
    say(" of a tool. ");
  }
  if (asked > 0) {
    say(`Pharos asked about ${count(asked, "action")}`, "asked");
    say(`, and nothing says that ${asked === 1 ? "it" : "they"} ran. `);
  }
  if (actions.length === 0 && refused === 0) {
    say(answered ? "It answered and did nothing else. " : "Nothing says that it did anything. ");
  }
  if (stopped + held + refused === 0) {
    if (!story.session.stopped) {
      // About what was read afterwards, that would sound like a check.
      const checked = actions.some((step) => !step.imported);
      if (checked && agreed + asked + cleaned === 0) say("No stop is recorded.");
    } else
      say(
        part
          ? "Something was stopped in another part."
          : "Something was stopped, and its event is missing.",
        "stopped",
      );
  }
  return parts.filter((one) => one.text !== "");
}

/** The name of a group, such as "Read 12 files". The name of the tool follows it. */
export const manyWords = (entry: Entry): string =>
  toolWords(entry.steps[0]?.tool?.kind).many.replace("#", entry.steps.length.toLocaleString("en"));

/** What a reader has to know comes first, because long lists are closed. */
export function byWeight(effects: Effect[]): Effect[] {
  const quiet = (one: Effect) => one.type === "read" || one.type === "fetch_external";
  return [...effects.filter((one) => !quiet(one)), ...effects.filter(quiet)];
}

/** One effect of each type, with the number of all of that type. */
export function byType(effects: Effect[]): [Effect, number][] {
  const found = new Map<string, [Effect, number]>();
  for (const one of effects) found.set(one.type, [one, (found.get(one.type)?.[1] ?? 0) + 1]);
  return [...found.values()];
}
