import { beforeEach, describe, expect, it, vi } from "vitest";
import { addNote, changeWork, showText } from "@/app/(inside)/incidents/[id]/actions";
import { changeStop } from "@/app/(inside)/stops/actions";
import {
  course,
  didWords,
  evidenceProblem,
  evidenceWords,
  historyWords,
  incidentProblem,
  isUnchecked,
  RESULTS,
  sessionsOf,
  statusWords,
  stepTitle,
  stopOf,
  stopProblem,
  stopWords,
} from "@/incident";
import {
  countIncidents,
  type EvidenceEntry,
  type HistoryLine,
  type IncidentStep,
  type Stop,
} from "@/server/api";
import { seal } from "@/server/cookies";
import { reasonsOf, stoppedByTeam } from "@/story";
import { readReason } from "@/text";
import { policyName, STOPPED_BY_TEAM } from "@/words";
import { step, stopped } from "./make";

const jar = new Map<string, string>();
const revalidatePath = vi.hoisted(() => vi.fn());
vi.mock("next/cache", () => ({ revalidatePath }));
vi.mock("next/headers", () => ({
  cookies: async () => ({
    get: (name: string) => (jar.has(name) ? { value: jar.get(name) } : undefined),
  }),
  headers: async () => new Headers(),
}));

process.env.PHAROS_DASHBOARD_KEY = "ab".repeat(32);
process.env.PHAROS_DASHBOARD_CLIENT_SECRET = "cd".repeat(16);
process.env.PHAROS_DASHBOARD_URL = "http://127.0.0.1:47618";
process.env.PHAROS_API_URL = "http://127.0.0.1:47615";

const ID = "inc_01MAH2YB6B9JZAATB9Z45T92ZG";
const EVIDENCE = "evd_01MAH2YB6B9JZAATB9Z45T92ZG";
const SESSION = "ses_01MAH2YB1Q5B81W74ME4CZFSH0";
const OTHER = "ses_01MAH2YB1Q5B81W74ME4CZFSH1";
const STOP = "stp_01MAH2YB2WMTB8V4HKF3WM3TB9";
const PRIYA = { id: "usr_01MAH2YAZDHSNH30P2FYN1FW2C", name: "Priya Test" };
const SAM = { id: "usr_01MAH2YAZDHSNH30P2FYN1FW2D", name: "Sam Test" };
const REASON = "Looking at the alert";

it("knows an incident about a vendor that did not ask", () => {
  expect(isUnchecked("gap.vendor_unchecked")).toBe(true);
  expect(isUnchecked("gap.vendor_unchecked@1")).toBe(true);
  expect(isUnchecked("gap.vendor_late@1")).toBe(true);
  expect(isUnchecked("gap.vendor_unchecked_twice")).toBe(false);
  expect(isUnchecked("gap.events_lost@1")).toBe(false);
});

let made = 0;
const tried = (more: Partial<IncidentStep> = {}): IncidentStep => ({
  event_id: `evt_${made++}`,
  at: "2026-12-25T09:15:30.268Z",
  session_id: SESSION,
  agent: "claude_code",
  kind: "action",
  action_id: `act_${made}`,
  tool: { kind: "shell", name: "Bash", mcp_server: null },
  effects: [],
  decision: "deny",
  reason_code: "policy",
  policy_ids: ["flow.private_data_out"],
  result: "stopped",
  ...more,
});
const stop = (more: Partial<Stop> = {}): Stop => ({
  stop_id: STOP,
  kind: "session",
  session_id: SESSION,
  user: PRIYA,
  agent: null,
  reason: REASON,
  by: SAM,
  at: "2026-12-25T09:30:00.000Z",
  lifted_by: null,
  lifted_at: null,
  ...more,
});

const api = vi.fn<(address: URL, given: RequestInit) => Promise<Response>>();
const answers = (status: number, value: unknown = {}) =>
  api.mockResolvedValueOnce(new Response(JSON.stringify(value), { status }));
const asked = (call = 0) => {
  const [address, given] = api.mock.calls[call] ?? [];
  const body = given?.body ? JSON.parse(String(given.body)) : null;
  return { to: `${given?.method} ${address?.pathname}${address?.search}`, body };
};
const form = (values: Record<string, string>) => {
  const data = new FormData();
  for (const [name, value] of Object.entries(values)) data.set(name, value);
  return data;
};

beforeEach(async () => {
  api.mockReset();
  revalidatePath.mockReset();
  vi.stubGlobal("fetch", api);
  jar.clear();
  const session = {
    company: "ten_x",
    issuer: "https://login.example.com",
    access: "a-pretend-token",
    refresh: null,
    id: null,
    until: 0,
  };
  for (const one of await seal("session", session)) if (one.value) jar.set(one.name, one.value);
});

describe("the course of events", () => {
  it("puts equal steps in a row together, from three on", () => {
    const [read, ...tries] = [tried({ result: "ran" }), tried(), tried(), tried()];
    const lines = course([read as IncidentStep, ...tries, tried({ session_id: OTHER })]);
    expect(lines.map((group) => group.length)).toEqual([1, 3, 1]);
    expect(course([tried(), tried()])).toHaveLength(2);
    expect(course([])).toEqual([]);
    expect(lines.flat()).toHaveLength(5);
  });

  it("numbers the sessions as they appear", () => {
    const steps = [
      tried({ session_id: OTHER, agent: "codex" }),
      tried(),
      tried({ session_id: OTHER, agent: "codex" }),
      tried({ session_id: null }),
    ];
    expect(sessionsOf(steps)).toEqual([
      { id: OTHER, agent: "codex" },
      { id: SESSION, agent: "claude_code" },
    ]);
  });

  it("says what an agent wanted, and what Pharos did", () => {
    const say = (more: Partial<IncidentStep>) => {
      const one = tried(more);
      return [stepTitle(one, "Priya Test"), didWords(one)];
    };
    expect(say({})).toEqual(["Wanted to run a command", "Stopped"]);
    expect(say({ result: "ran", decision: "allow" })).toEqual([
      "Ran a command",
      "Ran. Pharos did not stop it",
    ]);
    expect(say({ result: "ran", decision: "allow", reason_code: "approved" })[1]).toBe(
      "Ran after an approval",
    );
    expect(say({ policy_ids: ["pharos.stop"] })[1]).toBe("Stopped by the security team");
    expect(say({ kind: "prompt", result: null, decision: "allow" })).toEqual([
      "Priya Test asked",
      null,
    ]);
    expect(say({ kind: "connector_changed", result: null, tool: null })[0]).toContain(
      "protection of an agent",
    );
    expect(say({ kind: "constructor", result: null })[0]).toBe("Something else was recorded");
  });
});

describe("the words", () => {
  it("say how an incident stands", () => {
    expect(statusWords({ status: "new", result: null })).toBe("New");
    expect(statusWords({ status: "working", result: null })).toBe("Being worked on");
    expect(statusWords({ status: "closed", result: "false_alarm" })).toBe("Closed: a false alarm");
  });

  it("tell the history", () => {
    const line = (more: Partial<HistoryLine>) =>
      historyWords({ at: "", by: SAM, kind: "note", text: null, from: null, to: null, ...more });
    expect(line({ kind: "owner", to: SAM.id }).did).toBe("took it over");
    expect(line({ kind: "owner", to: PRIYA.id }).did).toBe("gave it to somebody else");
    expect(line({ kind: "owner", from: SAM.id }).did).toBe("gave it to nobody");
    expect(line({ kind: "status", from: "new", to: "working" }).did).toBe(
      'set it to "being worked on"',
    );
    expect(line({ kind: "status", to: "closed", text: "attack" })).toEqual({
      did: "closed it: an attack",
      quote: null,
    });
    expect(line({ kind: "grew", by: null, from: "medium", to: "high" }).did).toContain("now high");
    expect(line({ kind: "note", text: "Called Priya" }).quote).toBe("Called Priya");
    expect(line({ kind: "something" }).did).toBe("changed something");
  });

  it("say how a full text stands", () => {
    const say = (status: string, size: number | null = null) =>
      evidenceWords({ status, size } as EvidenceEntry);
    expect(say("wanted")).toContain("has not answered yet");
    expect(say("not_held")).toContain("does not have it any more");
    expect(say("deleted")).toBe("It was deleted.");
    expect(say("stored", 1)).toBe("1 byte");
    expect(say("stored", 262_144)).toBe("256 KB");
    expect(say("constructor")).toBe("constructor");
  });

  it("say something different for each problem", () => {
    expect(new Set([0, 403, 404, 409, 422].map(incidentProblem)).size).toBe(5);
    expect(new Set([0, 403, 404, 422].map(evidenceProblem)).size).toBe(4);
    expect(new Set([0, 403, 404, 409, 422].map((one) => stopProblem(one, false))).size).toBe(5);
    expect(stopProblem(403, true)).toContain("Nobody lifts a stop about themself");
    expect(incidentProblem(503)).toBe(incidentProblem(0));
  });
});

describe("which stop holds", () => {
  const session = { kind: "session", session: SESSION, user: PRIYA.id } as const;
  const agent = { kind: "agent", agent: "codex", user: PRIYA.id } as const;

  it("is only one for exactly this", () => {
    expect(stopOf([stop()], session)?.stop_id).toBe(STOP);
    expect(stopOf([stop({ lifted_at: "2026-12-25T10:00:00.000Z" })], session)).toBeUndefined();
    // Two people can have the same session ID.
    expect(stopOf([stop({ user: SAM })], session)).toBeUndefined();
    expect(stopOf([stop({ session_id: OTHER })], session)).toBeUndefined();
    expect(stopOf([stop()], agent)).toBeUndefined();
  });

  it("is the one for everybody first", () => {
    const own = stop({ kind: "agent", session_id: null, agent: "codex" });
    const all = { ...own, user: null };
    expect(stopOf([own, all], agent)).toBe(all);
    expect(stopOf([own], agent)).toBe(own);
    expect(stopOf([{ ...own, user: SAM }], agent)).toBeUndefined();
    expect([stop(), own, all].map(stopWords)).toEqual([
      "One session of Priya Test",
      "OpenAI Codex for Priya Test",
      "OpenAI Codex for the whole company",
    ]);
  });
});

describe("a stopped session", () => {
  const byTeam = stopped({ policy_ids: ["pharos.stop"] });

  it("says who stopped it, in the words of the contract", () => {
    expect(reasonsOf(byTeam, {})).toEqual([{ id: "pharos.stop", title: null, ...STOPPED_BY_TEAM }]);
    expect(policyName("pharos.stop")).toBe("The security team stopped it");
  });

  it("is stopped while the last try was", () => {
    expect(stoppedByTeam([step("action"), byTeam])).toBe(true);
    expect(stoppedByTeam([byTeam, step("ended")])).toBe(true);
    expect(stoppedByTeam([byTeam, step("action")])).toBe(false);
    expect(stoppedByTeam([step("action"), stopped()])).toBe(false);
    expect(stoppedByTeam([])).toBe(false);
  });
});

describe("working on an incident", () => {
  const SEEN = "2026-12-25T10:00:00.000Z";
  const press = (wish: string, id = ID) =>
    changeWork(null, form({ incident: id, do: wish, seen: SEEN }));

  it("is taken over by the reader", async () => {
    answers(200, { user: SAM, company: { id: "ten_x", name: "Acme" }, roles: [] });
    answers(200);
    expect(await press("take")).toEqual({ done: "You work on it now.", problem: null });
    expect(asked(1)).toEqual({
      to: `PATCH /api/v1/incidents/${ID}`,
      body: { owner_id: SAM.id, status: "working" },
    });
    expect(revalidatePath).toHaveBeenCalledWith("/", "layout");
  });

  it.each([
    ["free", { owner_id: null }],
    ["working", { status: "working" }],
    ["new", { status: "new" }],
    ...Object.keys(RESULTS).map((result) => [
      `close ${result}`,
      { status: "closed", result, updated_at: SEEN },
    ]),
  ] as [string, object][])("sends what it should be afterwards: %s", async (wish, body) => {
    answers(200);
    expect((await press(wish)).problem).toBeNull();
    expect(asked().body).toEqual(body);
  });

  it("asks the API only for something that can be right", async () => {
    for (const wish of ["", "close", "close constructor", "closed", "take it"]) {
      expect((await press(wish)).problem, wish).toBeTruthy();
    }
    expect((await press("free", "../me")).problem).toBe(incidentProblem(404));
    expect(api).not.toHaveBeenCalled();
  });

  it.each([403, 404, 409, 500])("says what is wrong: %i", async (status) => {
    answers(status);
    expect(await press("free")).toEqual({ done: null, problem: incidentProblem(status) });
    expect(revalidatePath).not.toHaveBeenCalled();
  });
});

describe("a note", () => {
  const write = (note: string) => addNote(null, form({ incident: ID, note }));

  it("is sent as it was typed", async () => {
    answers(201);
    expect(await write("  Called her.\r\nAll good. ")).toMatchObject({ problem: null, text: "" });
    expect(asked()).toEqual({
      to: `POST /api/v1/incidents/${ID}/notes`,
      body: { text: "Called her.\nAll good." },
    });
  });

  it("is not lost when something is wrong", async () => {
    answers(500);
    expect(await write("Called her.")).toEqual({
      done: null,
      problem: incidentProblem(500),
      text: "Called her.",
    });
    api.mockClear();
    for (const wrong of ["", "x".repeat(2001), "a\u202Eb"]) {
      expect((await write(wrong)).problem).toBeTruthy();
    }
    expect(api).not.toHaveBeenCalled();
  });
});

describe("a full text", () => {
  const show = (reason = REASON, more = {}) =>
    showText(null, form({ incident: ID, evidence: EVIDENCE, reason, ...more }));

  it("is asked for with the reason in a header, and never in the address", async () => {
    answers(200, { kind: "input", text: "<b>curl</b>", cut: true });
    expect(await show("Für den Alarm")).toEqual({
      text: "<b>curl</b>",
      cut: true,
      problem: null,
      reason: "",
    });
    expect(asked().to).toBe(`GET /api/v1/incidents/${ID}/evidence/${EVIDENCE}`);
    const headers = api.mock.calls[0]?.[1].headers as Record<string, string>;
    expect(headers["Pharos-Reason"]).toBe(encodeURIComponent("Für den Alarm"));
  });

  it("is never asked for without a good reason", async () => {
    for (const wrong of ["", "short", "x".repeat(301), `${REASON}\u200B`]) {
      expect((await show(wrong)).text).toBeNull();
    }
    expect((await show(REASON, { evidence: ID })).problem).toBe(evidenceProblem(404));
    expect(api).not.toHaveBeenCalled();
  });

  it("logs nothing when there is no answer", async () => {
    const log = vi.spyOn(console, "error").mockImplementation(() => {});
    api.mockRejectedValueOnce(new Error(REASON));
    expect(await show()).toMatchObject({ text: null, problem: evidenceProblem(0), reason: REASON });
    expect(JSON.stringify(log.mock.calls)).not.toMatch(/Looking|evd_|inc_/);
    log.mockRestore();
  });
});

describe("the stop switch", () => {
  const change = (values: Record<string, string>) =>
    changeStop(null, form({ reason: REASON, ...values }));
  const session = { kind: "session", session: SESSION, user: PRIYA.id };

  it("stops a session, and names the incident", async () => {
    answers(201);
    expect((await change({ ...session, incident: ID })).done).toContain("It is stopped.");
    expect(asked()).toEqual({
      to: "POST /api/v1/stops",
      body: {
        kind: "session",
        session_id: SESSION,
        user_id: PRIYA.id,
        agent: null,
        reason: REASON,
        incident_id: ID,
      },
    });
    expect(revalidatePath).toHaveBeenCalledWith("/", "layout");
  });

  it("stops an agent for one person, or for everybody only when the form says so", async () => {
    answers(201);
    await change({ kind: "agent", agent: "codex", user: PRIYA.id });
    expect(asked().body).toMatchObject({ agent: "codex", user_id: PRIYA.id, session_id: null });
    answers(201);
    await change({ kind: "agent", agent: "codex", user: "everybody" });
    expect(asked(1).body).toMatchObject({ agent: "codex", user_id: null });
    api.mockClear();
    for (const user of ["", "all", "usr_1"]) {
      expect((await change({ kind: "agent", agent: "codex", user })).problem, user).toBeTruthy();
    }
    expect((await change({ ...session, user: "everybody" })).problem).toBeTruthy();
    expect((await change({ ...session, session: "../me" })).problem).toBeTruthy();
    expect((await change({ ...session, incident: "x" })).problem).toBeTruthy();
    expect((await change({ kind: "agent", agent: "", user: "everybody" })).problem).toBeTruthy();
    expect(api).not.toHaveBeenCalled();
  });

  it("lets it go on, and a second press does not matter", async () => {
    answers(200);
    expect((await change({ stop: STOP })).done).toContain("It can go on");
    expect(asked()).toEqual({ to: `POST /api/v1/stops/${STOP}/lift`, body: { reason: REASON } });
    for (const status of [404, 409]) {
      answers(status);
      const again = await change({ stop: STOP });
      expect(again).toMatchObject({ done: "This stop was already lifted.", problem: null });
    }
    answers(409);
    expect((await change(session)).done).toBe("This was already stopped.");
  });

  it("says what is wrong, and keeps what was typed", async () => {
    answers(403);
    expect(await change({ stop: STOP })).toMatchObject({
      done: null,
      problem: stopProblem(403, true),
      reason: REASON,
    });
    answers(500);
    const failed = await change({ kind: "agent", agent: "codex", user: "everybody" });
    expect(failed).toMatchObject({ problem: stopProblem(500, false), agent: "codex" });
    expect((await change({ ...session, reason: "short" })).problem).toContain("10 to 300");
    expect((await change({ stop: "x" })).problem).toBeTruthy();
  });
});

describe("the number in the navigation", () => {
  it("asks for as little as possible", async () => {
    answers(200, { incidents: [], open: 3, next_cursor: null });
    expect(await countIncidents()).toBe(3);
    expect(asked().to).toBe("GET /api/v1/incidents?limit=0");
  });

  it("breaks no page, and never says none when it does not know", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    for (const status of [401, 404, 500]) {
      answers(status);
      expect(await countIncidents(), String(status)).toBeNull();
    }
    api.mockRejectedValueOnce(new Error("no connection"));
    expect(await countIncidents()).toBeNull();
    vi.restoreAllMocks();
  });
});

it("a reason is one line of 10 to 300 letters that can be seen", () => {
  expect(readReason("  Looking\n at   it ")).toEqual({ text: "Looking at it", problem: null });
  expect(readReason("\u{1F600}".repeat(300)).problem).toBeNull();
  for (const wrong of ["", "too short", "x".repeat(301), "Looking\u200B at it"]) {
    expect(readReason(wrong).problem, wrong).toBeTruthy();
  }
});
