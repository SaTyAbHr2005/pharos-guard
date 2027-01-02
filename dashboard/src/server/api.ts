/** The API of Pharos. It alone decides what a person may see. */

import "server-only";
import { headers as asked, cookies } from "next/headers";
import { redirect } from "next/navigation";
import { cache } from "react";
import { open } from "./cookies";
import { settings } from "./settings";

const TIME = 15_000; // milliseconds
const SHORT = 2_000; // for what a page can do without

export type Result = "ran" | "failed" | "stopped" | "asked" | "confirmed" | "unknown";
export type Level = "protected" | "partly_protected" | "monitor_only";

export type Role = "pharos-security" | "pharos-admin" | "pharos-privacy";

export interface Me {
  user: { id: string; name: string };
  company: { id: string; name: string };
  roles: Role[];
}

export interface SessionSummary {
  id: string;
  parent_session_id: string | null;
  user: { id: string; name: string };
  device_ids: string[];
  agent: string;
  started_at: string;
  last_event_at: string;
  ended_at: string | null;
  stopped: boolean;
  labels: string[];
}

export interface SessionList {
  sessions: SessionSummary[];
  next_cursor: string | null;
}

export interface Effect {
  type: string;
  target: { kind: string; value: string; labels: string[] };
  certainty: "exact" | "partial" | "unknown";
}

export interface Step {
  kind: "started" | "prompt" | "action" | "answer" | "ended";
  at: string;
  action_id: string | null;
  tool: { kind: string; name: string; mcp_server: string | null } | null;
  preview: string | null;
  effects: Effect[];
  decision: "allow" | "transform" | "deny" | null;
  reason_code: string | null;
  policy_ids: string[];
  /** The request for approval that this step made or used */
  approval_id: string | null;
  result: Result | null;
  /** The person was asked before it */
  asked: boolean;
  /** What happened to the answer of the tool on its way to the agent */
  answer: "held_back" | "cleaned" | null;
  /** A part of Pharos did not work during a check */
  degraded: boolean;
  duration_ms: number | null;
  labels_added: string[];
  /** Read afterwards from the records of a vendor. It has no decision */
  imported?: boolean;
}

export interface PolicyWords {
  title: string;
  what: string | null;
  why: string | null;
  next: string | null;
}

export type ReportResult = "policy_changed" | "stop_was_right" | "other";

/** What the person who reported a stop sees of the report. */
export interface OwnReport {
  report_id: string;
  status: "open" | "closed";
  result: ReportResult | null;
  at: string;
}

/** What the security team sees of a report. */
export interface Report extends OwnReport {
  user: { id: string; name: string };
  session_id: string;
  action_id: string;
  policy_ids: string[];
  reason_code: string | null;
  /** The same as in a step. A message has none */
  tool: Step["tool"];
  note: string | null;
  closed_at: string | null;
}

export interface ReportList {
  reports: Report[];
  policies: { policy_id: string; open: number }[];
  next_cursor: string | null;
}

export type Decision = "approved" | "rejected";

/** A request to allow one exact action once. */
export interface Approval {
  approval_id: string;
  status: "pending" | "approved" | "used" | "rejected" | "expired";
  person: { id: string; name: string };
  session_id: string;
  action_id: string;
  summary: string;
  agent: string;
  tool: Step["tool"];
  effects: Effect[];
  /** What the session had seen before */
  labels: string[];
  message: { what: string; why: string; next: string } | null;
  policies: { id: string; title: string }[];
  /** All of these groups have to agree. ["self"] is the person who asked */
  approvers: string[];
  decisions: {
    approver: string;
    person: { id: string; name: string };
    decision: Decision;
    reason: string | null;
    decided_at: string;
    from: "dashboard" | "slack";
  }[];
  requested_at: string;
  expires_at: string;
  used_at: string | null;
  /** How long a yes will count */
  use_hours: number;
  may_decide: boolean;
}

export interface ApprovalList {
  approvals: Approval[];
  /** How many requests the reader can decide now */
  open: number;
  next_cursor: string | null;
}

export type Severity = "low" | "medium" | "high" | "critical";
export type IncidentStatus = "new" | "working" | "closed";
export type IncidentResult = "attack" | "mistake" | "false_alarm" | "other";
interface Person {
  id: string;
  name: string;
}

/** One case made from related events. It holds no text of a session. */
export interface IncidentSummary {
  incident_id: string;
  title: string;
  severity: Severity;
  status: IncidentStatus;
  result: IncidentResult | null;
  /** Nobody when it is about a computer */
  person: Person | null;
  owner: Person | null;
  sessions: number;
  events: number;
  first_at: string;
  last_at: string;
  created_at: string;
  /** When something was added last */
  updated_at: string;
}

export interface IncidentList {
  /** A rule is its ID and its version, such as gap.events_lost@1 */
  incidents: (IncidentSummary & { rules: string[] })[];
  /** How many are not closed */
  open: number;
  next_cursor: string | null;
}

export interface IncidentStep {
  event_id: string;
  at: string;
  session_id: string | null;
  agent: string | null;
  /** Like in a step, or the type of an event that belongs to a computer */
  kind: string;
  action_id: string | null;
  tool: Step["tool"];
  effects: Effect[];
  decision: Step["decision"];
  reason_code: string | null;
  policy_ids: string[];
  result: Result | null;
}

export interface HistoryLine {
  at: string;
  /** Nobody when Pharos did it */
  by: Person | null;
  kind: string;
  text: string | null;
  from: string | null;
  to: string | null;
}

export interface EvidenceEntry {
  evidence_id: string;
  event_id: string;
  status: "wanted" | "stored" | "not_held" | "deleted";
  kind: "input" | "answer" | "message" | null;
  /** In bytes */
  size: number | null;
  stored_at: string | null;
}

export interface EvidenceText {
  text: string;
  /** It was longer than Pharos keeps */
  cut: boolean;
}

export interface Stop {
  stop_id: string;
  kind: "session" | "agent";
  session_id: string | null;
  /** Nobody when it is for the whole company */
  user: Person | null;
  agent: string | null;
  reason: string;
  by: Person | null;
  at: string;
  lifted_by: Person | null;
  lifted_at: string | null;
}

export interface Incident extends IncidentSummary {
  rules: { id: string; version: number; title: string; why: string; severity: Severity }[];
  steps: IncidentStep[];
  history: HistoryLine[];
  evidence: EvidenceEntry[];
  stops: Stop[];
}

export interface NewStop {
  kind: Stop["kind"];
  session_id: string | null;
  user_id: string | null;
  agent: string | null;
  reason: string;
  incident_id: string | null;
}

export interface ChatAccount {
  /** The company has set Slack up */
  available: boolean;
  slack: { name: string; connected_at: string } | null;
}

export interface ChatCode {
  code: string;
  expires_at: string;
}

export interface Story {
  session: SessionSummary;
  steps: Step[];
  policies: Record<string, PolicyWords>;
  /** The reports of the reader, by the ID of the action */
  reports: Record<string, OwnReport>;
  events_missing: number;
  /** It came from the cloud of a vendor and not from a computer. An older server does not say it */
  in_cloud?: boolean;
  /** Pharos only reads the records of this agent, so it can stop nothing of it */
  only_watched?: boolean;
  truncated: boolean;
  next_cursor: string | null;
}

export interface Overview {
  scope: "own" | "company";
  from: string;
  days: { from: string; sessions: number; stopped: number }[];
  agents: { agent: string; sessions: number; stopped: number; only_watched?: boolean }[];
  labels: { label: string; sessions: number }[];
}

export interface Agents {
  scope: "own" | "company";
  connectors: {
    connector: string;
    devices: Record<Level, number>;
    last_seen_at: string | null;
  }[];
}

/** How the connection to the cloud of a vendor is doing. */
export interface Vendor {
  /** The ID of the connector */
  vendor: string;
  last_request_at: string | null;
  last_verdict_ms: number | null;
  today: { requests: number; denied: number; refused: number; unknown_types: number; late: number };
  /** Tools without a line in mcp_tools. Strangers chose these names */
  tools_unknown: { server: string; tool: string; count: number }[];
  /** Null when it is off */
  history: { last_run_at: string | null; problem: string | null; events: number } | null;
}

/** Which agents touched which kinds of data, and where data went. It names no person. */
export interface DataMap {
  from: string;
  agents: { agent: string; sessions: number; labels: { label: string; sessions: number }[] }[];
  places: DataPlace[];
  /** How many are not in the answer */
  more_places: number;
}

export interface DataPlace {
  agent: string;
  /** A domain, "package" for something else, or null when Pharos could not see it */
  place: string | null;
  /** What the session had touched before */
  labels: string[];
  sent: number;
  stopped: number;
  last_at: string;
}

export type ErasureStatus = "waiting" | "withdrawn" | "refused" | "approved" | "done";

/** A request to delete the data of one person. */
export interface Erasure {
  erasure_id: string;
  user: Person;
  asked_by: Person;
  asked_at: string;
  note: string | null;
  status: ErasureStatus;
  answer: string | null;
  /** The person themself does not get this */
  decided_by?: Person | null;
  decided_at: string | null;
  person_left: boolean;
  done_at: string | null;
}

export interface ErasureList {
  erasures: Erasure[];
  waiting: number;
  next_cursor: string | null;
}

export interface OwnKept {
  kind: string;
  days: number;
  /** Null when the history did not answer in time */
  count: number | null;
  oldest_at: string | null;
}

export interface Activity {
  person: { id: string; name: string; email: string | null; groups: string[] };
  company: Person;
  devices: {
    device_id: string;
    enrolled_at: string;
    last_seen_at: string | null;
    revoked_at: string | null;
  }[];
  kept: OwnKept[];
  map: DataMap | null;
  erasure: Erasure | null;
  notice_url: string | null;
}

/** Somebody looked at data of the reader. There is no name. */
export interface Look {
  at: string;
  what: string;
  by: string;
}

export interface LookList {
  looks: Look[];
  /** So many days later a look appears */
  days: number;
  next_cursor: string | null;
}

export interface Kept {
  kind: string;
  days: number;
  /** When it was tidied up last */
  ran_at: string | null;
  deleted: number | null;
}

export interface FoundPerson extends Person {
  email: string | null;
  last_seen_at: string | null;
}

export interface AccessLine {
  at: string;
  by: Person;
  action: string;
  about: Person[];
  /** How many others it was about */
  about_more: number;
  reason: string | null;
  session_id: string | null;
  incident_id: string | null;
  evidence_id: string | null;
  stop_id: string | null;
  approval_id: string | null;
  report_id: string | null;
  file_id: string | null;
  erasure_id: string | null;
  change_id: string | null;
}

export interface AccessLog {
  lines: AccessLine[];
  next_cursor: string | null;
}

export type PolicyMode = "enforce" | "silent";
export type Match = "in" | "not_in";
export type PolicyResult = "allow" | "notice" | "clean" | "ask" | "block";

interface Names {
  match: Match;
  names: string[];
}

/** What a policy says, without Cedar. The server writes the text from it. */
export interface PolicyForm {
  about: "actions" | "messages" | "answers";
  effects: string[];
  /** It fits when one of them counts. Empty: always */
  labels: string[];
  targets: { match: Match; patterns: string[] } | null;
  tools: Names | null;
  agents: Names | null;
  groups: Names | null;
  more_than: number | null;
  result: "block" | "ask" | "clean";
  /** "self" or a group, only for "ask" */
  approver: string | null;
  title: string;
  what: string;
  why: string;
  next: string;
}

export interface ShownPolicy {
  id: string;
  title: string;
  mode: PolicyMode;
  result: PolicyResult;
  approver: string | null;
  message: { what: string; why: string; next: string } | null;
  cedar: string;
}

export interface Policy extends ShownPolicy {
  /** It is exactly the one that comes with Pharos */
  built_in: boolean;
  /** The form that made this text, or null when somebody wrote the text */
  form: PolicyForm | null;
}

export interface Policies {
  /** Null while there is no set at all */
  bundle_version: number | null;
  published_at: string | null;
  policies: Policy[];
  /** How many changes the reader can decide now */
  waiting: number;
}

export type ChangeKind = "set" | "remove" | "restore";
export type ChangeStatus = "draft" | "waiting" | "withdrawn" | "refused" | "published";

export interface PolicyVersion {
  bundle_version: number;
  published_at: string;
  policies: number;
  /** Null when an operator published a folder */
  change: {
    change_id: string;
    kind: ChangeKind;
    policy_id: string | null;
    title: string | null;
  } | null;
}

interface Counted {
  name: string;
  count: number;
}

/** What a silent policy would have done. It names no person. */
export interface SilentPolicy {
  id: string;
  title: string;
  result: PolicyResult;
  since: string | null;
  changed: number;
  sessions: number;
  /** Then there are only totals */
  few_people: boolean;
  agents: Counted[];
  effects: Counted[];
  by_day: { day: string; count: number }[];
}

export interface PolicyTemplates {
  templates: {
    id: string;
    title: string;
    about: string;
    /** The fields that the company has to fill in */
    blanks: string[];
    form: PolicyForm;
  }[];
  /** Policies that come with Pharos and are not in the newest set */
  built_in: { id: string; title: string; cedar: string }[];
  agents: string[];
  groups: string[];
}

/** A test of a change on past events. It names no person. */
export interface PolicyTest {
  at: string;
  days: number;
  bundle_version: number | null;
  asked: number;
  fixed: number;
  unknown: number;
  complete: boolean;
  changed: number;
  sessions: number;
  few_people: boolean;
  outcomes: { before: string; after: string; count: number }[];
  agents: Counted[];
  effects: Counted[];
  places: { name: string | null; count: number }[];
  by_day: { day: string; count: number }[];
}

export interface ChangeSummary {
  change_id: string;
  kind: ChangeKind;
  policy_id: string | null;
  title: string | null;
  mode: PolicyMode | null;
  restore_version: number | null;
  note: string;
  status: ChangeStatus;
  made_by: Person;
  made_at: string;
  sent_at: string | null;
  /** A policy in it was changed after it was made */
  stale: boolean;
  decided_by: Person | null;
  decided_at: string | null;
  answer: string | null;
  /** The set that it is in */
  bundle_version: number | null;
  may_decide: boolean;
}

export interface PolicyChange extends ChangeSummary {
  cedar: string | null;
  form: PolicyForm | null;
  before: ShownPolicy[];
  after: ShownPolicy[];
  test: PolicyTest | null;
}

/** What does not belong to the kind is null. */
export interface NewChange {
  kind: ChangeKind;
  policy_id: string | null;
  mode: PolicyMode | null;
  form: PolicyForm | null;
  cedar: string | null;
  restore_version: number | null;
  note: string;
}

/**
 * `status` is 0 when there was no answer at all. `problems` says what is wrong with a
 * policy, and is only there for the person who wrote it.
 */
export type Answer<T> = { ok: true; value: T } | { ok: false; status: number; problems?: string[] };

type Query = Record<string, string | number | boolean | undefined>;

const get = <T>(path: string, query: Query = {}, reason?: string) =>
  call<T>("GET", path, { query, reason });

interface Asked {
  query?: Query;
  reason?: string | undefined;
  body?: object;
  time?: number;
}

/** What is sent to the API, in the name of the person who is signed in. */
async function prepare(
  method: "GET" | "POST" | "PUT" | "PATCH" | "DELETE",
  path: string,
  { query = {}, reason, body }: Asked,
): Promise<[URL, RequestInit]> {
  const jar = await cookies();
  const session = await open("session", (name) => jar.get(name)?.value);
  if (!session) redirect("/sign-in");
  const address = new URL(`/api/v1${path}`, settings().api);
  for (const [name, value] of Object.entries(query)) {
    if (value !== undefined) address.searchParams.set(name, String(value));
  }
  const headers: Record<string, string> = { Authorization: `Bearer ${session.access}` };
  if (reason) headers["Pharos-Reason"] = encodeURIComponent(reason);
  if (body) headers["Content-Type"] = "application/json";
  const sent = body ? JSON.stringify(body) : null;
  return [address, { method, body: sent, headers, cache: "no-store", redirect: "error" }];
}

async function call<T>(
  method: "GET" | "POST" | "PUT" | "PATCH" | "DELETE",
  path: string,
  given: Asked,
): Promise<Answer<T>> {
  const [address, what] = await prepare(method, path, given);
  let status = 0;
  try {
    const signal = AbortSignal.timeout(given.time ?? TIME);
    const answer = await fetch(address, { ...what, signal });
    status = answer.status;
    if (status === 204) return { ok: true, value: undefined as T }; // it has no body
    if (answer.ok) return { ok: true, value: (await answer.json()) as T };
    if (status === 422) return { ok: false, status, problems: await problemsOf(answer) };
  } catch {
    // The reason can hold the address, and the address says what somebody looks at.
    console.error("the API did not answer");
    return { ok: false, status: 0 };
  }
  if (status === 401) {
    const from = await asked();
    // Then the token could not be renewed, and signing in would not work either.
    if (from.get("x-pharos-login") === "away") return { ok: false, status: 0 };
    const next = from.get("x-pharos-path") ?? "/";
    redirect(`/sign-in?${new URLSearchParams({ again: "1", next })}`);
  }
  return { ok: false, status };
}

/** The reasons of the policy check. Other answers have none. */
async function problemsOf(answer: Response): Promise<string[]> {
  const body: unknown = await answer.json().catch(() => null);
  const found = body && typeof body === "object" && "problems" in body ? body.problems : null;
  if (!Array.isArray(found)) return [];
  return found.filter((one) => typeof one === "string").slice(0, 20);
}

export const getMe = cache(() => get<Me>("/me"));
export const getOverview = (days: number, zone: string) =>
  get<Overview>("/overview", { days, zone });
export const getAgents = () => get<Agents>("/agents");
export const getVendors = () => get<{ vendors: Vendor[] }>("/vendors");
export const getSessions = (query: Query) => get<SessionList>("/sessions", query);
export const getStory = (id: string, query: Query, reason?: string) =>
  get<Story>(`/sessions/${encodeURIComponent(id)}`, query, reason);
export const getReports = (query: Query) => get<ReportList>("/reports", query);
export const sendReport = (session_id: string, action_id: string, note: string | null) =>
  call<OwnReport>("POST", "/reports", { body: { session_id, action_id, note } });
export const answerReport = (id: string, result: ReportResult) =>
  call<Report>("PATCH", `/reports/${encodeURIComponent(id)}`, { body: { result } });

export const getApprovals = (query: Query) => get<ApprovalList>("/approvals", query);
export const getApproval = (id: string) => get<Approval>(`/approvals/${encodeURIComponent(id)}`);
export const sendDecision = (id: string, decision: Decision, reason: string | null) =>
  call<Approval>("POST", `/approvals/${encodeURIComponent(id)}/decision`, {
    body: { decision, reason },
  });

/** How many requests wait for the reader. 0 also when nobody can say it right now. */
export async function countWaiting(): Promise<number> {
  try {
    const found = await call<ApprovalList>("GET", "/approvals", {
      query: { box: "to_decide", limit: 0 },
      time: SHORT,
    });
    return found.ok ? found.value.open : 0;
  } catch {
    return 0; // the way to the sign-in. The page itself goes there when it has to
  }
}

export const getIncidents = (query: Query) => get<IncidentList>("/incidents", query);
export const getIncident = (id: string) => get<Incident>(`/incidents/${encodeURIComponent(id)}`);
export const changeIncident = (
  id: string,
  body: {
    status?: IncidentStatus;
    result?: IncidentResult;
    owner_id?: string | null;
    updated_at?: string;
  },
) => call<unknown>("PATCH", `/incidents/${encodeURIComponent(id)}`, { body });
export const sendNote = (id: string, text: string) =>
  call<unknown>("POST", `/incidents/${encodeURIComponent(id)}/notes`, { body: { text } });
export const getEvidence = (incident: string, id: string, reason: string) =>
  get<EvidenceText>(
    `/incidents/${encodeURIComponent(incident)}/evidence/${encodeURIComponent(id)}`,
    {},
    reason,
  );

interface StopList {
  stops: Stop[];
  next_cursor: string | null;
}

/** Every stop that holds. A stop that no page shows could not be lifted by anybody. */
export async function getStops(): Promise<Answer<Stop[]>> {
  const stops: Stop[] = [];
  let cursor: string | undefined;
  do {
    const found = await get<StopList>("/stops", { limit: 200, cursor });
    if (!found.ok) return found;
    stops.push(...found.value.stops);
    cursor = found.value.next_cursor ?? undefined;
  } while (cursor);
  return { ok: true, value: stops };
}

/** The newest ones that somebody lifted. */
export const getLiftedStops = () => get<StopList>("/stops", { status: "lifted" });
export const makeStop = (body: NewStop) => call<unknown>("POST", "/stops", { body });
export const liftStop = (id: string, reason: string) =>
  call<unknown>("POST", `/stops/${encodeURIComponent(id)}/lift`, { body: { reason } });

/**
 * How many incidents are not closed, or null when nobody can say it right now.
 * The navigation and the overview of one page ask only once.
 */
export const countIncidents = cache(async (): Promise<number | null> => {
  try {
    const found = await call<IncidentList>("GET", "/incidents", {
      query: { limit: 0 },
      time: SHORT,
    });
    return found.ok ? found.value.open : null;
  } catch {
    return null; // the way to the sign-in, as above
  }
});

export const getChatAccount = () => get<ChatAccount>("/chat-account");
export const makeChatCode = () => call<ChatCode>("POST", "/chat-account/code", {});
export const removeChatAccount = () => call<void>("DELETE", "/chat-account", {});

export const getActivity = () => get<Activity>("/me/activity");
export const getLooks = (query: Query) => get<LookList>("/me/looks", query);
export const getDataMap = (days: number) =>
  get<DataMap & { scope: "own" | "company" }>("/data-map", { days });
export const askErasure = (note: string | null) =>
  call<Erasure>("POST", "/me/erasure", { body: { note } });
export const withdrawErasure = () => call<unknown>("DELETE", "/me/erasure", {});

export const getErasures = (query: Query) => get<ErasureList>("/erasures", query);
export const askErasureOf = (user_id: string, note: string) =>
  call<Erasure>("POST", "/erasures", { body: { user_id, note } });
export const decideErasure = (
  id: string,
  body: { decision: "approved" | "refused"; answer: string; person_left: boolean },
) => call<unknown>("POST", `/erasures/${encodeURIComponent(id)}/decision`, { body });
export const findPeople = (q: string) => get<{ people: FoundPerson[] }>("/people", { q });
export const getRetention = () => get<{ kept: Kept[] }>("/retention");
export const getAccessLog = (query: Query) => get<AccessLog>("/access-log", query);

export const getPolicies = () => get<Policies>("/policies");
export const getVersions = (query: Query) =>
  get<{ versions: PolicyVersion[]; next_before: number | null }>("/policies/versions", query);
export const getSilent = () =>
  get<{ from: string; policies: SilentPolicy[] }>("/policies/silent", { days: 30 });
export const getTemplates = () => get<PolicyTemplates>("/policy-templates");
export const getChanges = (query: Query) =>
  get<{ changes: ChangeSummary[]; next_cursor: string | null }>("/policy-changes", query);
export const getChange = (id: string) =>
  get<PolicyChange>(`/policy-changes/${encodeURIComponent(id)}`);
export const makeChange = (body: NewChange) =>
  call<PolicyChange>("POST", "/policy-changes", { body });
export const editChange = (id: string, body: NewChange) =>
  call<PolicyChange>("PUT", `/policy-changes/${encodeURIComponent(id)}`, { body });
/** The server takes up to 45 seconds for it. */
export const testChange = (id: string, days: number) =>
  call<unknown>("POST", `/policy-changes/${encodeURIComponent(id)}/test`, {
    body: { days },
    time: 60_000,
  });
export const moveChange = (id: string, to: "send" | "withdraw") =>
  call<unknown>("POST", `/policy-changes/${encodeURIComponent(id)}/${to}`, {});
export const decideChange = (
  id: string,
  body: { decision: "published" | "refused"; answer: string | null; seen_version: number | null },
) => call<unknown>("POST", `/policy-changes/${encodeURIComponent(id)}/decision`, { body });

/** How many changes of policies wait for the reader. 0 also when nobody can say it. */
export async function countChanges(): Promise<number> {
  try {
    const found = await call<Policies>("GET", "/policies", { time: SHORT });
    return found.ok ? (found.value.waiting ?? 0) : 0;
  } catch {
    return 0; // the way to the sign-in, as above
  }
}

/**
 * Everything about the reader, or with a reason about one person. The answer comes piece
 * by piece, so only its start has a limit of time. It returns the status when there is none.
 */
export async function getCopy(person: string | null, reason?: string): Promise<Response | number> {
  const path = person ? `/people/${encodeURIComponent(person)}/export` : "/me/export";
  const [address, what] = await prepare("POST", path, { reason });
  const late = new AbortController();
  const clock = setTimeout(() => late.abort(), TIME);
  try {
    const answer = await fetch(address, { ...what, signal: late.signal });
    if (answer.ok && answer.body) return answer;
    await answer.body?.cancel();
    return answer.ok ? 0 : answer.status;
  } catch {
    console.error("the API did not answer"); // not the reason: the address says whose data it is
    return 0;
  } finally {
    clearTimeout(clock);
  }
}
