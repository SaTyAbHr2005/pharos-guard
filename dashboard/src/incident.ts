/** Turn an incident and a stop into what a person reads. */

import type {
  EvidenceEntry,
  HistoryLine,
  IncidentResult,
  IncidentStatus,
  IncidentStep,
  IncidentSummary,
  Severity,
  Step,
  Stop,
} from "./server/api";
import { agentName, count, resultWords, STOP_ID, titleOf } from "./words";

/** `strokes` of four are filled in the sign. */
export const SEVERITIES: Record<Severity, { word: string; strokes: number }> = {
  low: { word: "Low", strokes: 1 },
  medium: { word: "Medium", strokes: 2 },
  high: { word: "High", strokes: 3 },
  critical: { word: "Critical", strokes: 4 },
};
export const STATUSES: Record<IncidentStatus, string> = {
  new: "New",
  working: "Being worked on",
  closed: "Closed",
};
export const RESULTS: Record<IncidentResult, string> = {
  attack: "An attack",
  mistake: "A mistake",
  false_alarm: "A false alarm",
  other: "Something else",
};
export const isResult = (value: string): value is IncidentResult => Object.hasOwn(RESULTS, value);

const wordOf = (words: Record<string, string>, id: string): string =>
  (Object.hasOwn(words, id) ? words[id] : id) ?? id;

export const statusWords = ({ status, result }: Pick<IncidentSummary, "status" | "result">) =>
  status === "closed" && result
    ? `Closed: ${wordOf(RESULTS, result).toLowerCase()}`
    : wordOf(STATUSES, status);

/** The same step as in a story. What an incident does not have is empty. */
export const asStep = (step: IncidentStep): Step => ({
  ...step,
  kind: step.kind as Step["kind"],
  preview: null,
  approval_id: null,
  asked: step.result === "asked" || step.result === "confirmed",
  answer: null,
  degraded: false,
  duration_ms: null,
  labels_added: [],
});

/** A vendor let something through, or may have, because no answer came in time. It is about no session. */
export const isUnchecked = (rule: string): boolean =>
  /^gap\.vendor_(unchecked|late)(@|$)/.test(rule);

// What belongs to a computer has no words in a story.
const EVENTS: Record<string, string> = {
  approval_updated: "A request for approval changed",
  connector_changed: "The protection of an agent changed",
  edge_health: "Pharos on this computer reported a problem",
};

export function stepTitle(step: IncidentStep, who: string): string {
  if (Object.hasOwn(EVENTS, step.kind)) return EVENTS[step.kind] as string;
  // A kind that is not known here has no title.
  return (titleOf(asStep(step), who) as string | undefined) ?? "Something else was recorded";
}

/** What Pharos did. In an incident it matters too that something was not stopped. */
export function didWords(step: IncidentStep): string | null {
  if (step.policy_ids.includes(STOP_ID)) return "Stopped by the security team";
  if (step.kind === "action" && step.result === "ran" && step.reason_code !== "approved") {
    return "Ran. Pharos did not stop it";
  }
  return resultWords(asStep(step));
}

/** Equal steps in a row are one entry, from three on. */
export function course(steps: IncidentStep[]): IncidentStep[][] {
  const found: IncidentStep[][] = [];
  let before = "";
  for (const step of steps) {
    const { event_id, at, action_id, ...what } = step;
    const same = JSON.stringify(what);
    if (same === before) found.at(-1)?.push(step);
    else found.push([step]);
    before = same;
  }
  return found.flatMap((group) => (group.length < 3 ? group.map((step) => [step]) : [group]));
}

/** The sessions in the order in which they appear. Their place is their number. */
export function sessionsOf(steps: IncidentStep[]): { id: string; agent: string | null }[] {
  const found = new Map<string, string | null>();
  for (const { session_id, agent } of steps) {
    if (session_id && !found.get(session_id)) found.set(session_id, agent);
  }
  return [...found].map(([id, agent]) => ({ id, agent }));
}

/** One line of the history: what was done, and the words of a person. */
export function historyWords(line: HistoryLine): { did: string; quote: string | null } {
  const { by, kind, from, to, text } = line;
  const quote = text || null;
  switch (kind) {
    case "opened":
      return { did: "opened it", quote };
    case "reopened":
      return { did: "opened it again, because something new was added", quote };
    case "grew":
      return {
        did:
          from && to && from !== to && Object.hasOwn(SEVERITIES, to)
            ? `added something new. It is now ${SEVERITIES[to as Severity].word.toLowerCase()}`
            : "added something new",
        quote,
      };
    case "status": {
      if (to !== "closed") {
        return { did: `set it to "${wordOf(STATUSES, to ?? "").toLowerCase()}"`, quote };
      }
      const result = text && isResult(text) ? RESULTS[text].toLowerCase() : null;
      return { did: result ? `closed it: ${result}` : "closed it", quote: result ? null : quote };
    }
    case "owner":
      if (!to) return { did: "gave it to nobody", quote };
      return {
        did: by && (to === by.id || to === by.name) ? "took it over" : "gave it to somebody else",
        quote,
      };
    case "note":
      return { did: "wrote a note", quote };
    case "stop":
      return { did: "stopped a session or an agent", quote };
    case "lift":
      return { did: "let a session or an agent go on", quote };
    case "evidence_seen":
      return { did: "opened a full text", quote };
    default:
      return { did: "changed something", quote };
  }
}

export function sizeWords(bytes: number | null): string {
  if (bytes === null) return "It is here.";
  return bytes < 1024
    ? count(bytes, "byte")
    : `${Math.round(bytes / 1024).toLocaleString("en")} KB`;
}

const EVIDENCE: Record<EvidenceEntry["status"], string | null> = {
  stored: null,
  wanted: "Asked for. The computer has not answered yet.",
  not_held: "The computer does not have it any more.",
  deleted: "It was deleted.",
};
export const evidenceWords = ({ status, size }: EvidenceEntry): string =>
  (Object.hasOwn(EVIDENCE, status) ? EVIDENCE[status] : status) ?? sizeWords(size);

/** What a stop is about. */
export type Target =
  | { kind: "session"; session: string; user: string }
  | { kind: "agent"; agent: string; user: string };

/** The stop that holds now for exactly this. One for the whole company counts for its agent. */
export function stopOf(stops: Stop[], target: Target): Stop | undefined {
  const fits = stops.filter(
    (stop) =>
      stop.lifted_at === null &&
      stop.kind === target.kind &&
      (target.kind === "session"
        ? stop.session_id === target.session && stop.user?.id === target.user
        : stop.agent === target.agent && (!stop.user || stop.user.id === target.user)),
  );
  return fits.find((stop) => stop.user === null) ?? fits[0];
}

/** A stop that hits everybody. */
export const forAll = (stop: Stop): boolean => stop.kind === "agent" && stop.user === null;

/** What is stopped, in a few words. */
export function stopWords(stop: Stop): string {
  if (stop.kind === "session") return `One session of ${stop.user?.name ?? "somebody"}`;
  const agent = agentName(stop.agent ?? "An agent");
  return stop.user ? `${agent} for ${stop.user.name}` : `${agent} for the whole company`;
}

const AWAY = "The server does not answer, so nothing may have changed. Try again in a minute.";

/** Why a change of an incident, or a note, did not arrive. */
export function incidentProblem(status: number): string {
  if (status === 403) {
    return "The server did not allow this. Nobody changes an incident about themself, and only the security team may do it.";
  }
  if (status === 404) return "This incident is not there any more.";
  if (status === 409)
    return "Something was added to this incident. Load the page again and look at it first.";
  if (status === 422) return "The server did not take this. Load the page again.";
  return AWAY;
}

/** Why a stop was not made or not lifted. */
export function stopProblem(status: number, lift: boolean): string {
  if (status === 403) {
    return lift
      ? "Nobody lifts a stop about themself. Somebody else in the security team has to do it."
      : "The server did not allow this. Only the security team can stop something.";
  }
  if (status === 409) return lift ? "This stop was already lifted." : "This was already stopped.";
  if (status === 404) {
    return lift
      ? "This stop was already lifted."
      : "This is not there any more. Load the page again.";
  }
  if (status === 422) return "The server did not take this. Load the page again.";
  return lift
    ? "The server does not answer, so the stop may still hold. Try again in a minute."
    : "The server does not answer, so it may still run. Try again now.";
}

/** Why a full text cannot be shown. */
export function evidenceProblem(status: number): string {
  if (status === 403) return "The server did not allow this.";
  if (status === 404 || status === 409 || status === 410) return "This text is not there any more.";
  if (status === 422) return "The server did not take this reason. Write another one.";
  return "The server does not answer, so the text cannot be shown. Try again in a minute.";
}
