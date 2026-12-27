/** The words about privacy: what is kept, who looked, and requests to delete data. */

import type { AccessLine, Erasure, Kept, Look, OwnKept } from "./server/api";
import { hasHidden } from "./text";
import { day } from "./time";
import { count } from "./words";

const known = (words: Record<string, string>, id: string): string =>
  (Object.hasOwn(words, id) ? words[id] : id) ?? id;

/** One large sentence with the numbers, on My activity. */
export function keptSentence(kept: OwnKept[]): string {
  const number = (kind: string) => kept.find((one) => one.kind === kind)?.count ?? null;
  const [sessions, events] = [number("sessions"), number("events")];
  if (sessions === null || events === null) return "Pharos records what your agents do.";
  if (sessions === 0 && events === 0) return "Pharos keeps nothing of your agents right now.";
  return `Pharos keeps ${count(sessions, "session")} and ${count(events, "event")} of you.`;
}

/** What a kind of data is, for the person whose data it is. */
const OWN_KINDS: Record<string, string> = {
  previews:
    "The beginning of what you asked and of what agents did, without the secrets that Pharos recognises",
  events: "Each step of your agents: when, with which tool, and what Pharos decided",
  sessions: "The list of your sessions, with their times and kinds of private data",
  reports: "Your reports that a stop was wrong",
  approvals: "Your requests for approval, and who decided",
};
export const ownKind = (kind: string): string => known(OWN_KINDS, kind);

/** How much there is of it. A number that did not come is never told as none. */
export function amountWords({ count: number, oldest_at }: OwnKept, zone: string): string {
  if (number === null) return "The number could not be loaded right now";
  if (number === 0) return "Nothing right now";
  const words = `${number.toLocaleString("en")} now`;
  return oldest_at ? `${words}, the oldest from ${day(oldest_at, zone)}` : words;
}

/** The same kinds for the privacy officer and for an administrator. */
const KINDS: Record<string, string> = {
  previews: "Short texts in events",
  events: "Events without texts, and the list of sessions",
  reports: "Reports that a stop was wrong",
  approvals: "Requests for approval, with their decisions",
  incidents: "Incidents, with their history and evidence",
  access_log: "The access log",
  people: "Name, email, groups and login of people who do not use Pharos any more",
};
export const kindName = (kind: string): string => known(KINDS, kind);

const DAY = 86_400_000;
/** What was not tidied up for more than a day, or never. The cleaner runs every hour. */
export function untidy(kept: Kept[], now = Date.now()): { never: boolean; since: string | null } {
  const runs = kept.map((one) => one.ran_at).filter((at) => at !== null);
  const oldest = runs.sort((a, b) => Date.parse(a) - Date.parse(b))[0] ?? null;
  return {
    never: runs.length < kept.length,
    since: oldest && now - Date.parse(oldest) > DAY ? oldest : null,
  };
}

const LOOKERS: Record<string, string> = {
  security: "Somebody of the security team",
  approver: "Somebody who decides about approvals",
  privacy: "Somebody who is responsible for privacy",
};
const LOOKS: Record<string, string> = {
  session: "opened one of your sessions",
  list: "saw data of yours in a list",
  approval: "opened one of your requests for approval",
  report: "worked on one of your reports",
  incident: "opened an incident with data of yours",
  evidence: "opened a full text of yours",
  stop: "worked on a stop of one of your sessions or agents",
  export: "saved a copy of your data",
  erasure: "worked on a request to delete your data",
  access_log: "saw lines about you in the access log",
};
export function lookWords({ by, what }: Pick<Look, "by" | "what">): string {
  const who = Object.hasOwn(LOOKERS, by) ? LOOKERS[by] : "Somebody";
  return `${who} ${Object.hasOwn(LOOKS, what) ? LOOKS[what] : "looked at data of yours"}.`;
}

export interface DayOfLooks {
  day: string;
  at: string;
  looks: { words: string; times: number }[];
}
/** The looks of each day. The same one several times is one line. */
export function lookDays(looks: Look[], zone: string): DayOfLooks[] {
  const days: DayOfLooks[] = [];
  for (const look of looks) {
    const name = day(look.at, zone);
    let last = days.at(-1);
    if (last?.day !== name) {
      last = { day: name, at: look.at, looks: [] };
      days.push(last);
    }
    const words = lookWords(look);
    const same = last.looks.find((one) => one.words === words);
    if (same) same.times++;
    else last.looks.push({ words, times: 1 });
  }
  return days;
}

/** What happens when data is deleted. Everybody reads it before the button. */
export const GOES =
  "Sessions, events with their texts, reports, requests for approval and the connected Slack account.";
export const STAYS =
  "Closed incidents with their full texts, the access log, lifted stops, and decisions about requests of others.";

/** How the own request stands. */
export function ownErasure(erasure: Erasure, zone: string): string {
  const { status, asked_by, asked_at, user, done_at } = erasure;
  switch (status) {
    case "waiting": {
      const asked =
        asked_by.id === user.id
          ? "You asked for this"
          : `${asked_by.name} asked that your data is deleted,`;
      return `${asked} on ${day(asked_at, zone)}. Nobody has decided yet.`;
    }
    case "refused":
      return "Your data was not deleted.";
    case "approved":
      return "Your data is being deleted. It takes at least 10 minutes.";
    case "done":
      return `Your data was deleted${done_at ? ` on ${day(done_at, zone)}` : ""}. What your agents did after that is recorded as new.`;
    case "withdrawn":
      return "You took your request back.";
    default:
      return "Your request is known. How it stands could not be read.";
  }
}

const STATUSES: Record<Erasure["status"], string> = {
  waiting: "Waiting",
  withdrawn: "Taken back by the person",
  refused: "Refused",
  approved: "Being deleted",
  done: "Deleted",
};
export const erasureStatus = (status: string): string => known(STATUSES, status);

/** Why the reader cannot decide about a request, or null. Two people are needed. */
export function cannotDecide(erasure: Erasure, reader: string): string | null {
  if (erasure.user.id === reader) return "This is about you, so somebody else has to decide.";
  if (erasure.asked_by.id === reader) return "You asked for this, so somebody else has to decide.";
  return null;
}

/** Bring a note or an answer into shape, and say what is wrong with it. */
export function readNote(typed: string, least: number): { text: string; problem: string | null } {
  // A form sends every line end as two letters.
  const text = typed.trim().replaceAll("\r\n", "\n");
  const letters = [...text].length;
  const problem = hasHidden(text)
    ? "The text holds letters that nobody can see. Type it again."
    : letters < least || letters > 500
      ? least > 0
        ? `Write ${least} to 500 letters.`
        : "Write at most 500 letters."
      : null;
  return { text, problem };
}

const AWAY = "The server does not answer, so nothing may have changed. Try again in a minute.";

/** Why the own request did not arrive, or was not taken back. */
export function askProblem(status: number): string {
  switch (status) {
    case 409:
      return "There is a request already. Load the page again to see how it stands.";
    case 422:
      return "The server did not take this note. Write at most 500 letters, and send it again.";
    case 429:
      return "You asked 3 times in 30 days. Try again later, or ask the people who are responsible for privacy.";
    case 403:
      return "The server did not allow this. Sign out and in again, and then try it once more.";
    default:
      return AWAY;
  }
}
export function withdrawProblem(status: number): string {
  if (status === 404 || status === 409) {
    return "This request is not waiting any more, so it cannot be taken back. This is how it stands now.";
  }
  return status === 403 ? askProblem(403) : AWAY;
}

/** Why a request for somebody else did not arrive. */
export function askForProblem(status: number): string {
  if (status === 409) return "There is a request about this person already.";
  if (status === 404) return "This person is not there any more.";
  if (status === 422) return "The server did not take this note. Write 10 to 500 letters.";
  if (status === 429) return "There were many requests about this person. Try again later.";
  return status === 403 ? "The server did not allow this." : AWAY;
}

/** Why a decision did not count. */
export function eraseProblem(status: number): string {
  switch (status) {
    case 403:
      return "Your answer did not count. Who asked for it, and whom it is about, cannot decide.";
    case 404:
      return "This request is not there any more.";
    case 409:
      return "Nothing was deleted. An incident or a stop about this person is still open, or somebody else has decided already. When it is an incident, the person should not learn it from you.";
    case 422:
      return "The server did not take this answer. Write 10 to 500 letters.";
    default:
      return "The server does not answer, so your answer may not have arrived. Load the page again to see it.";
  }
}

/** Why there is no copy of the data. The address of the page says which one. */
export function copyProblem(code: string | undefined): string | null {
  switch (code) {
    case undefined:
      return null;
    case "reason":
      return "No copy was made. Write a reason of 10 to 300 letters that everybody can see.";
    case "429":
      return "No copy was made. Too many are on their way right now, or you had 5 in 24 hours.";
    case "403":
    case "404":
      return "No copy was made. The server did not allow it, or this person is not there any more.";
    default:
      return "No copy was made. The server does not answer. Try again in a minute.";
  }
}

/** What somebody did, in the access log. */
export const ACTIONS: Record<string, string> = {
  list_sessions: "Saw a list of sessions",
  open_session: "Opened a session",
  list_files: "Saw the list of confidential files",
  register_file: "Registered a confidential file",
  remove_file: "Removed a confidential file",
  list_reports: "Saw a list of reports",
  close_report: "Closed a report",
  list_approvals: "Saw a list of requests for approval",
  open_approval: "Opened a request for approval",
  decide_approval: "Decided about a request for approval",
  connect_chat: "Connected an account in Slack",
  disconnect_chat: "Removed an account in Slack",
  list_incidents: "Saw a list of incidents",
  open_incident: "Opened an incident",
  change_incident: "Changed an incident",
  open_evidence: "Opened a full text",
  list_stops: "Saw a list of stops",
  make_stop: "Stopped a session or an agent",
  lift_stop: "Lifted a stop",
  show_access_log: "Read the access log",
  find_people: "Searched for a person",
  export_own: "Saved a copy of the own data",
  export_person: "Saved a copy of the data of a person",
  list_erasures: "Saw a list of requests to delete data",
  ask_erasure: "Asked to delete data",
  withdraw_erasure: "Took a request to delete data back",
  decide_erasure: "Decided about a request to delete data",
  test_policy: "Tested a change of a policy on past events",
  silent_results: "Saw what silent policies would have done",
};
export const actionName = (action: string): string => known(ACTIONS, action);

/** The IDs of the things that a line is about. */
export const thingsOf = (line: AccessLine): string[] =>
  [
    line.session_id,
    line.incident_id,
    line.evidence_id,
    line.stop_id,
    line.approval_id,
    line.report_id,
    line.file_id,
    line.erasure_id,
    line.change_id,
  ].filter((id) => id !== null && id !== undefined);
