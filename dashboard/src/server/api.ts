/** The API of Pharos. It alone decides what a person may see. */

import "server-only";
import { headers as asked, cookies } from "next/headers";
import { redirect } from "next/navigation";
import { cache } from "react";
import { open } from "./cookies";
import { settings } from "./settings";

const TIME = 15_000; // milliseconds

export type Result = "ran" | "failed" | "stopped" | "asked" | "confirmed" | "unknown";
export type Level = "protected" | "partly_protected" | "monitor_only";

export interface Me {
  user: { id: string; name: string };
  company: { id: string; name: string };
  roles: ("pharos-security" | "pharos-admin")[];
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
  result: Result | null;
  /** The person was asked before it */
  asked: boolean;
  /** What happened to the answer of the tool on its way to the agent */
  answer: "held_back" | "cleaned" | null;
  /** A part of Pharos did not work during a check */
  degraded: boolean;
  duration_ms: number | null;
  labels_added: string[];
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

export interface Story {
  session: SessionSummary;
  steps: Step[];
  policies: Record<string, PolicyWords>;
  /** The reports of the reader, by the ID of the action */
  reports: Record<string, OwnReport>;
  events_missing: number;
  truncated: boolean;
  next_cursor: string | null;
}

export interface Overview {
  scope: "own" | "company";
  from: string;
  days: { from: string; sessions: number; stopped: number }[];
  agents: { agent: string; sessions: number; stopped: number }[];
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

/** `status` is 0 when there was no answer at all. */
export type Answer<T> = { ok: true; value: T } | { ok: false; status: number };

type Query = Record<string, string | number | boolean | undefined>;

const get = <T>(path: string, query: Query = {}, reason?: string) =>
  call<T>("GET", path, { query, reason });

async function call<T>(
  method: "GET" | "POST" | "PATCH",
  path: string,
  { query = {}, reason, body }: { query?: Query; reason?: string | undefined; body?: object },
): Promise<Answer<T>> {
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
  let status = 0;
  try {
    const answer = await fetch(address, {
      method,
      body: body ? JSON.stringify(body) : null,
      headers,
      cache: "no-store",
      redirect: "error",
      signal: AbortSignal.timeout(TIME),
    });
    status = answer.status;
    if (answer.ok) return { ok: true, value: (await answer.json()) as T };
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

export const getMe = cache(() => get<Me>("/me"));
export const getOverview = (days: number, zone: string) =>
  get<Overview>("/overview", { days, zone });
export const getAgents = () => get<Agents>("/agents");
export const getSessions = (query: Query) => get<SessionList>("/sessions", query);
export const getStory = (id: string, query: Query, reason?: string) =>
  get<Story>(`/sessions/${encodeURIComponent(id)}`, query, reason);
export const getReports = (query: Query) => get<ReportList>("/reports", query);
export const sendReport = (session_id: string, action_id: string, note: string | null) =>
  call<OwnReport>("POST", "/reports", { body: { session_id, action_id, note } });
export const answerReport = (id: string, result: ReportResult) =>
  call<Report>("PATCH", `/reports/${encodeURIComponent(id)}`, { body: { result } });
