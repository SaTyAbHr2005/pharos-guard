/** Turn a request for approval into what a person reads. */

import type { Approval, Effect } from "./server/api";
import type { Part } from "./story";
import { short } from "./text";
import { near } from "./time";
import { agentName, count, effectWords, type State, toolWords } from "./words";

/** What weighs most comes first. Everything else that only reads is not counted. */
const WEIGHT = [
  "send_external",
  "spend",
  "change_permissions",
  "delete",
  "change_persistence",
  "install_package",
  "execute",
  "write",
];
// Their target is only the tool or the program that does it.
const ALONE = new Set(["spend", "change_persistence"]);

const quiet = (effect: Effect) => effect.type === "read" || effect.type === "fetch_external";
const weight = (effect: Effect) => {
  const place = WEIGHT.indexOf(effect.type);
  if (place >= 0) return place;
  // A type that is not known here weighs more than one that only reads.
  return quiet(effect) ? WEIGHT.length + 1 : WEIGHT.length;
};

/** Say how much of the action Pharos could read. */
export function clarity(effects: Effect[]): "exact" | "partial" | "unknown" {
  const has = (certainty: string) => effects.some((one) => one.certainty === certainty);
  if (effects.length === 0 || has("unknown")) return "unknown";
  return has("partial") ? "partial" : "exact";
}

/** The sentence at the top: which agent wants to do what, for whom. */
export function asking(approval: Approval, own: boolean): Part[] {
  const { effects, tool } = approval;
  const known = effects.filter((one) => one.certainty !== "unknown" && one.target.value !== "");
  const unclear = clarity(effects) === "unknown";
  const [main] = [...known].sort((one, other) => weight(one) - weight(other));
  // Something that only reads must not hide that nobody knows the rest.
  const first = main && unclear && quiet(main) ? undefined : main;
  let wish = toolWords(tool?.kind).wanted;
  let more = "";
  if (first) {
    const same = known.filter((one) => one.type === first.type).length - 1;
    // What hides its target is counted, and what nobody could read has its own sentence.
    const others = effects.filter(
      (one) => one.type !== first.type && !quiet(one) && one.certainty !== "unknown",
    ).length;
    wish = effectWords(first, false);
    wish = wish.charAt(0).toLowerCase() + wish.slice(1);
    if (!ALONE.has(first.type)) wish += ` ${short(first.target.value, 50, 25)}`;
    if (same > 0) wish += ` and ${same.toLocaleString("en")} more`;
    if (others > 0) more = `, and to do ${count(others, "more thing")}`;
  }
  const parts: Part[] = [
    { text: `${agentName(approval.agent)} wants to `, mark: null },
    { text: wish, mark: "asked" },
    { text: ` for ${own ? "you" : approval.person.name}${more}.`, mark: null },
  ];
  if (unclear) {
    parts.push({ text: " ", mark: null });
    parts.push({ text: "Pharos could not read all of it.", mark: "asked" });
  }
  return parts;
}

export const STATES: Record<Approval["status"], { word: string; state: State }> = {
  pending: { word: "Waiting", state: "asked" },
  approved: { word: "Approved", state: "confirmed" },
  used: { word: "Used", state: "confirmed" },
  rejected: { word: "Rejected", state: "stopped" },
  expired: { word: "Ended", state: "quiet" },
};

/** The groups that have not agreed yet. */
export const missing = ({ approvers, decisions }: Approval): string[] =>
  approvers.filter(
    (group) => !decisions.some((one) => one.approver === group && one.decision === "approved"),
  );

export interface Outcome {
  title: string;
  /** What happens now */
  next: string;
}

/** How a request stands, and what to do now. `reader` is the ID of who reads it. */
export function outcome(
  approval: Approval,
  reader: string,
  zone: string,
  now = Date.now(),
): Outcome {
  const own = approval.person.id === reader;
  const name = approval.person.name;
  const end = near(approval.expires_at, zone, now);
  switch (approval.status) {
    case "pending":
      if (approval.decisions.some((one) => one.person.id === reader)) {
        return {
          title: "You have answered.",
          next: "Others still have to agree. The agent does nothing until then.",
        };
      }
      return {
        title:
          approval.decisions.length === 0 ? "Nobody has decided yet." : "Not everybody agreed yet.",
        next: "The agent has not done it. Load this page again later to see the answer.",
      };
    case "approved":
      return {
        title: "Approved.",
        next: `${own ? "Now ask the agent to run it again." : `Tell ${name} to let the agent try again.`} This allows exactly this action, once, until ${end}.`,
      };
    case "used":
      return {
        title: "Approved and used.",
        next: `The agent got its one permission${approval.used_at ? ` at ${near(approval.used_at, zone, now)}` : ""}. To do it again, it has to ask again.`,
      };
    case "rejected":
      return {
        title: "Rejected.",
        next: own
          ? `The agent did not do it. It can ask for the same action again after ${end}.`
          : `The agent did not do it. ${name} can see who decided, and the reason.`,
      };
    case "expired": {
      const again = own
        ? "Ask the agent to try again. That makes a new request."
        : `When ${name} lets the agent try again, that makes a new request.`;
      return {
        title:
          missing(approval).length === 0
            ? "The approval was not used in time."
            : "Nobody decided in time.",
        next: `The agent did not do it. ${again}`,
      };
    }
  }
}
