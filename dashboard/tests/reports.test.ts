import { readdirSync, readFileSync } from "node:fs";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { closeReport } from "@/app/(inside)/reports/actions";
import { reportStop } from "@/app/(inside)/sessions/[id]/actions";
import type { ReportResult, Step } from "@/server/api";
import { seal } from "@/server/cookies";
import { ANSWERS, answerProblem, canReport, policyName, reportProblem, reportWords } from "@/words";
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

const SESSION = "ses_01MAH2YB1Q5B81W74ME4CZFSH0";
const ACTION = "act_01MAH2YB2WMTB8V4HKF3WM3TB9";
const REPORT = "rep_01MAH2YB2WMTB8V4HKF3WM3TB9";
const OPEN = { report_id: REPORT, status: "open", result: null, at: "2026-12-25T09:00:00.000Z" };

const api = vi.fn<(address: URL, given: RequestInit) => Promise<Response>>();
const answers = (status: number, value: unknown = {}) =>
  api.mockResolvedValueOnce(new Response(JSON.stringify(value), { status }));
/** What the dashboard sent to the API */
const asked = () => {
  const [address, given] = api.mock.calls[0] ?? [];
  return { to: `${given?.method} ${address?.pathname}`, body: JSON.parse(String(given?.body)) };
};
const form = (values: Record<string, string>) => {
  const made = new FormData();
  for (const [name, value] of Object.entries(values)) made.set(name, value);
  return made;
};
const report = (note = "", more = {}) =>
  reportStop(null, form({ session: SESSION, action: ACTION, note, ...more }));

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

describe("a step can be reported", () => {
  const with_id = (one: Step): Step => ({ ...one, action_id: ACTION });
  it.each([
    ["stopped", stopped(), true],
    ["asked, and nothing says that it ran", step("action", { result: "asked" }), true],
    ["ran after a yes", step("action", { result: "confirmed", asked: true }), true],
    ["failed after a yes", step("action", { result: "failed", asked: true }), true],
    ["a stopped message", step("prompt", { decision: "deny" }), true],
    ["ran", step("action"), false],
    ["ran, and its answer was held back", step("action", { answer: "held_back" }), true],
    ["a message", step("prompt", { decision: "allow" }), false],
    ["an answer of the agent", step("answer"), false],
    ["the start", step("started"), false],
  ])("%s: %#", (_, one, want) => expect(canReport(with_id(one))).toBe(want));

  it("only with an ID", () => expect(canReport(stopped())).toBe(false));
});

describe("the words", () => {
  it("say how a report stands", () => {
    const closed = (result: string) =>
      reportWords({ status: "closed", result: result as ReportResult });
    expect(reportWords({ status: "open", result: null })).toContain("not answered yet");
    expect(closed("policy_changed")).toBe("The policy was changed.");
    expect(closed("stop_was_right")).toBe("The stop was right.");
    expect(closed("other")).toBe("The team looked at it.");
    expect(closed("constructor")).toBe("The team looked at it.");
  });

  it("say something different for each problem", () => {
    expect(new Set([0, 404, 409, 422, 429].map(reportProblem)).size).toBe(5);
    expect(reportProblem(403)).toBe(reportProblem(404)); // the difference would be information
    expect(reportProblem(503)).toBe(reportProblem(0));
    expect(new Set([0, 404, 422].map(answerProblem)).size).toBe(3);
  });

  it("know the titles of the policies that come with Pharos", () => {
    const files = readdirSync("../policies/builtin").filter((name) => name.endsWith(".cedar"));
    expect(files.length).toBeGreaterThan(0);
    for (const name of files) {
      const policy = readFileSync(`../policies/builtin/${name}`, "utf8");
      const read = (what: string) => new RegExp(`@${what}\\("(.*?)"\\)`).exec(policy)?.[1] ?? "";
      expect(policyName(read("id"))).toBe(read("title"));
    }
    expect(policyName("company.own_rule")).toBe("company.own_rule");
    expect(policyName("constructor")).toBe("constructor");
  });
});

describe("reporting a stop", () => {
  it("sends the note, and shows the story again", async () => {
    answers(201, OPEN);
    const sent = await report("  It was a test file.\r\nNothing private.  ");
    expect(sent).toEqual({ report: OPEN, problem: null, note: "" });
    expect(asked()).toEqual({
      to: "POST /api/v1/reports",
      body: {
        session_id: SESSION,
        action_id: ACTION,
        note: "It was a test file.\nNothing private.",
      },
    });
    expect(revalidatePath).toHaveBeenCalledWith(`/sessions/${SESSION}`);
  });

  it("works without a note, and a second time", async () => {
    answers(200, OPEN);
    expect((await report("  ")).report).toEqual(OPEN);
    expect(asked().body.note).toBeNull();
  });

  it.each([404, 409, 422, 429, 500])("says what is wrong and keeps the note: %i", async (code) => {
    answers(code);
    expect(await report("my note")).toEqual({
      report: null,
      problem: reportProblem(code),
      note: "my note",
    });
    expect(revalidatePath).not.toHaveBeenCalled();
  });

  it("says when there is no answer, and logs nothing of the report", async () => {
    const log = vi.spyOn(console, "error").mockImplementation(() => {});
    api.mockRejectedValueOnce(new Error("my note"));
    expect((await report("my note")).problem).toBe(reportProblem(0));
    expect(JSON.stringify(log.mock.calls)).not.toMatch(/my note|act_|ses_/);
    log.mockRestore();
  });

  it("asks the API only for something that can be right", async () => {
    expect((await report("x".repeat(501))).problem).toBe("Write at most 500 letters.");
    expect((await report("a\u202Eb")).problem).toContain("nobody can see");
    expect((await report("", { session: "../me" })).problem).toBe(reportProblem(404));
    expect((await report("", { action: SESSION })).problem).toBe(reportProblem(404));
    expect(api).not.toHaveBeenCalled();
    answers(201, OPEN); // letters are counted, not halves of an emoji
    expect((await report("\u{1F600}".repeat(500))).problem).toBeNull();
  });
});

describe("closing a report", () => {
  it.each(Object.keys(ANSWERS))("sends the answer: %s", async (result) => {
    answers(200, { ...OPEN, status: "closed", result });
    const closed = await closeReport(null, form({ close: `${REPORT} ${result}` }));
    expect(closed).toEqual({ report: REPORT, result, problem: null });
    expect(asked()).toEqual({ to: `PATCH /api/v1/reports/${REPORT}`, body: { result } });
    expect(revalidatePath).toHaveBeenCalledWith("/reports");
  });

  it("says what is wrong", async () => {
    const close = (value: string) => closeReport(null, form({ close: value }));
    for (const wrong of ["", "../me other", `${REPORT} constructor`, REPORT]) {
      expect((await close(wrong)).problem, wrong).toBeTruthy();
    }
    expect(api).not.toHaveBeenCalled();
    for (const status of [404, 422, 503]) {
      answers(status);
      expect((await close(`${REPORT} other`)).problem).toBe(answerProblem(status));
    }
    expect(revalidatePath).not.toHaveBeenCalled();
  });
});
