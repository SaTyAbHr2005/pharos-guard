/** Turn the state of a connection to the cloud of a vendor into what a person reads. */

import type { Vendor } from "./server/api";
import { clock, length } from "./time";
import { count } from "./words";

const HOUR = 3_600_000;
const QUIET = 6 * HOUR; // then a silence is worth a look
const LATE = 24 * HOUR; // the same for the history
const SLOW = 1000; // milliseconds. The vendor waits 5 seconds at first, and an admin can choose less

/** Say in one line whether requests arrive. It never says that anything is protected. */
export function arrives(
  { last_request_at }: Pick<Vendor, "last_request_at">,
  now = Date.now(),
): { good: boolean; words: string } {
  if (!last_request_at) return { good: false, words: "Nothing has come yet." };
  if (now - Date.parse(last_request_at) < QUIET) return { good: true, words: "Requests arrive." };
  const since = length(last_request_at, new Date(now).toISOString());
  return { good: false, words: `Nothing has come for ${since}.` };
}

/** Which day the numbers of today are about. The server counts in UTC. */
export const dayWords = (zone: string, now = Date.now()): string =>
  `Today is the day in UTC. It began at ${clock(new Date(now).toISOString().slice(0, 10), zone)} in your time.`;

export interface Trouble {
  id: string;
  what: string;
  means: string;
  next: string;
}

const TEST =
  "Use “Test connection” in the settings of the hook at the vendor. Then load this page again.";

/** Vendors that never ask. Pharos reads what they have written down. */
const ONLY_READ = ["chatgpt_logs"];
export const onlyRead = ({ vendor }: Pick<Vendor, "vendor">): boolean => ONLY_READ.includes(vendor);

const STUDIO = "copilot_studio";
const SAVE =
  "Save the setup in the Power Platform admin center again, because that asks Pharos once. Then load this page again.";

/** Everything that somebody should look at, the most serious first. */
export function troubles(vendor: Vendor, now = Date.now()): Trouble[] {
  const { last_request_at, last_verdict_ms, today } = vendor;
  const found: Trouble[] = [];
  const add = (id: string, what: string, means: string, next: string) =>
    found.push({ id, what, means, next });
  if (onlyRead(vendor)) return historyTroubles(vendor, now);
  const studio = vendor.vendor === STUDIO;
  const test = studio ? SAVE : TEST;

  if (today.late > 0) {
    add(
      "late",
      `${count(today.late, "answer")} came too late today.`,
      "The vendor had stopped waiting by then. It let the tool run or blocked it, as an admin chose there.",
      "Look at how busy the server, its database and its detectors are. In the settings of the vendor, “Block the query” is the stricter choice.",
    );
  }
  if (!last_request_at) {
    add(
      "never",
      "The vendor has never asked Pharos.",
      "So nothing in its apps is checked.",
      `Check the address and ${studio ? "the app" : "the secret"} at the vendor. ${test}`,
    );
  } else if (!arrives(vendor, now).good) {
    add(
      "silent",
      arrives(vendor, now).words,
      "Maybe nobody worked, for example at night or on a holiday. It can also mean that the vendor does not ask any more, or that its requests do not reach Pharos.",
      test,
    );
  }
  if (today.refused > 0) {
    add(
      "refused",
      `${count(today.refused, "request")} ${today.refused === 1 ? "was" : "were"} refused today.`,
      studio
        ? "Pharos could not accept their token. A stranger can cause this. When it was the vendor, its choice for failures decided."
        : "Pharos could not accept or read them, for example because of a wrong signature, a wrong time or a repeated request. A stranger can cause this. When it was the vendor, its choice for failures decided.",
      studio
        ? "The log of pharos-decision says what was wrong with a token of your company. Compare the tenant, the address and the app in the vendor file with those at the vendor."
        : "Compare the secret in the vendor file with the one at the vendor, and check the clock of the server.",
    );
  }
  if (today.unknown_types > 0) {
    const one = today.unknown_types === 1;
    add(
      "unknown_types",
      `${count(today.unknown_types, "request")} today ${one ? "was" : "were"} of a kind that Pharos does not know.`,
      `${one ? "It was" : "They were"} let through without a check.`,
      "Look for a newer version of Pharos. The vendor has probably added something.",
    );
  }
  if (last_verdict_ms !== null && last_verdict_ms >= SLOW) {
    add(
      "slow",
      `The last answer took ${tookWords(last_verdict_ms)}.`,
      "When an answer takes longer than the vendor waits, its choice for failures decides.",
      "Compare it with the time limit at the vendor, and look at how busy the server is.",
    );
  }
  if (studio) return found; // it has no history that Pharos can read
  return [...found, ...historyTroubles(vendor, now)];
}

function historyTroubles(vendor: Vendor, now: number): Trouble[] {
  const { history } = vendor;
  const found: Trouble[] = [];
  const add = (id: string, what: string, means: string, next: string) =>
    found.push({ id, what, means, next });
  const missing = onlyRead(vendor)
    ? "What people did with this agent may be missing here."
    : "What the vendor let through without asking Pharos may be missing here.";
  if (!history) {
    add(
      "history_off",
      "The history is off.",
      "So nobody notices here when the vendor lets something through without asking Pharos.",
      "The person who runs the server can switch it on with a key for the records of the vendor. Such a key can read every conversation, so it needs care.",
    );
  } else if (history.problem) {
    add(
      "history_problem",
      onlyRead(vendor)
        ? `Not everything could be read: ${history.problem}.`
        : `The history could not be read: ${history.problem}.`,
      missing,
      onlyRead(vendor)
        ? "When this stays for a day, check the key and its rights at the vendor, and whether pharos-decision and its detectors run."
        : "Check the key for the history and its rights at the vendor.",
    );
  } else if (!history.last_run_at || now - Date.parse(history.last_run_at) > LATE) {
    add(
      "history_late",
      history.last_run_at
        ? `The history was not read for ${length(history.last_run_at, new Date(now).toISOString())}.`
        : "The history was never read.",
      missing,
      "The program that reads it has to run all the time. Ask the person who runs the server.",
    );
  }
  return found;
}

/** How long an answer took. */
export const tookWords = (milliseconds: number): string =>
  milliseconds < 1
    ? "less than 1 ms"
    : milliseconds < SLOW
      ? `${Math.round(milliseconds)} ms`
      : `${(milliseconds / 1000).toLocaleString("en", { maximumFractionDigits: 1 })} seconds`;

/** Stands in the place of the effect. The check of the settings refuses it. */
export const FILL_IN = "FILL THIS IN";

/**
 * The line for mcp_tools. It does not say what the tool does, because nobody knows it here.
 * Everything but plain letters is written as a code, so nothing in a name can hide.
 */
export function toolLine({ server, tool }: { server: string; tool: string }): string {
  const text = (value: string) =>
    JSON.stringify(value).replace(
      /[^ -~]/g,
      (one) => `\\u${one.charCodeAt(0).toString(16).padStart(4, "0")}`,
    );
  return `{ "server": ${text(server)}, "tool": ${text(tool)}, "effects": ["${FILL_IN}"], "labels": [] }`;
}

/** What the name of a server is worth. */
export function serverWords(server: string): string | null {
  if (server.startsWith("unverified:")) {
    return "The vendor has not checked this name, so anybody can use it. A line for it counts for everybody who does.";
  }
  if (server.startsWith("copilot:")) {
    return "One agent in one environment. Who builds the agent chose the name of the tool. The ID in brackets belongs to it.";
  }
  if (server === "claude:application") return "A tool of the app itself.";
  if (server === "claude:platform") return "A tool that the vendor runs.";
  if (server === "claude:unknown") return "The vendor did not say who runs it.";
  return null;
}
