import { NextRequest } from "next/server";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { decide } from "@/app/(inside)/approvals/[id]/actions";
import { changeChat } from "@/app/(inside)/chat/actions";
import { asking, clarity, missing, outcome, STATES } from "@/approval";
import { proxy } from "@/proxy";
import { type Approval, countWaiting, type Effect } from "@/server/api";
import { seal } from "@/server/cookies";
import { entries, reasonsOf } from "@/story";
import { short } from "@/text";
import { near } from "@/time";
import { chatProblem, decisionProblem, groupName, resultWords, stateOf } from "@/words";
import { POLICIES, step } from "./make";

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

const ID = "apr_01MAH2YB6B9JZAATB9Z45T92ZG";
const PRIYA = { id: "usr_01MAH2YAZDHSNH30P2FYN1FW2C", name: "Priya Test" };
const SAM = { id: "usr_01MAH2YAZDHSNH30P2FYN1FW2D", name: "Sam Test" };
const NOW = Date.parse("2026-12-25T10:00:00.000Z");

const effect = (type: string, value = type, certainty: Effect["certainty"] = "exact"): Effect => ({
  type,
  target: { kind: "path", value, labels: [] },
  certainty,
});
const said = (approver: string, decision: "approved" | "rejected", person = SAM) => ({
  approver,
  person,
  decision,
  reason: null,
  decided_at: "2026-12-25T09:30:00.000Z",
  from: "dashboard" as const,
});
const request = (more: Partial<Approval> = {}): Approval => ({
  approval_id: ID,
  status: "pending",
  person: PRIYA,
  session_id: "ses_01MAH2YB1Q5B81W74ME4CZFSH0",
  action_id: "act_01MAH2YB2WMTB8V4HKF3WM3TB9",
  summary: "Upload hr/salaries.csv to files.example.net",
  agent: "claude_code",
  tool: { kind: "shell", name: "Bash", mcp_server: null },
  effects: [effect("read", "hr/salaries.csv"), effect("send_external", "files.example.net")],
  labels: ["confidential"],
  message: { what: "What.", why: "Why.", next: "Next." },
  policies: [],
  approvers: ["security"],
  decisions: [],
  requested_at: "2026-12-25T09:00:00.000Z",
  expires_at: "2026-12-26T09:00:00.000Z",
  used_at: null,
  use_hours: 8,
  may_decide: true,
  ...more,
});

const api = vi.fn<(address: URL, given: RequestInit) => Promise<Response>>();
const answers = (status: number, value?: unknown) =>
  api.mockResolvedValueOnce(
    new Response(value === undefined ? null : JSON.stringify(value), { status }),
  );
const asked = (call = 0) => {
  const [address, given] = api.mock.calls[call] ?? [];
  const body = given?.body ? JSON.parse(String(given.body)) : null;
  return { to: `${given?.method} ${address?.pathname}${address?.search}`, body };
};
const form = (values: Record<string, string>) => {
  const made = new FormData();
  for (const [name, value] of Object.entries(values)) made.set(name, value);
  return made;
};
const press = (decision: string, more = {}) =>
  decide(null, form({ approval: ID, decision, ...more }));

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

describe("the sentence of a request", () => {
  const say = (effects: Effect[], own = false, more: Partial<Approval> = {}) =>
    asking(request({ effects, ...more }), own)
      .map((part) => part.text)
      .join("");
  it.each([
    [
      "what leaves weighs more than what is read",
      [effect("read", "a"), effect("send_external", "files.example.net")],
      "Claude Code wants to send data to files.example.net for Priya Test.",
    ],
    [
      "what is sent weighs more than what is deleted, and the other is counted",
      [effect("delete", "a"), effect("send_external", "x.test"), effect("write", "b")],
      "Claude Code wants to send data to x.test for Priya Test, and to do 2 more things.",
    ],
    [
      "several of a kind",
      [effect("delete", "a"), effect("delete", "b"), effect("delete", "c")],
      "Claude Code wants to delete a and 2 more for Priya Test.",
    ],
    [
      "the tool of a payment is not whom it pays",
      [effect("spend", "billing/pay")],
      "Claude Code wants to pay for Priya Test.",
    ],
    [
      "nothing could be read",
      [effect("execute", "", "unknown")],
      "Claude Code wants to run a command for Priya Test. Pharos could not read all of it.",
    ],
    [
      "a part could not be read",
      [effect("execute", "", "unknown"), effect("send_external", "x.test")],
      "Claude Code wants to send data to x.test for Priya Test. Pharos could not read all of it.",
    ],
    [
      "what is read does not hide that the rest is not known",
      [effect("read", "a.txt"), effect("execute", "x.exe", "unknown")],
      "Claude Code wants to run a command for Priya Test. Pharos could not read all of it.",
    ],
    [
      "no effect at all",
      [],
      "Claude Code wants to run a command for Priya Test. Pharos could not read all of it.",
    ],
    [
      "a type that is not known here",
      [effect("read", "a"), effect("teleport", "b")],
      "Claude Code wants to teleport b for Priya Test.",
    ],
  ])("%s", (_, effects, want) => expect(say(effects)).toBe(want));

  it("speaks to the person who asked", () =>
    expect(say([effect("delete", "a")], true)).toBe("Claude Code wants to delete a for you."));

  it("does not grow with a long path", () => {
    const text = say([effect("delete", `C:/${"x".repeat(5000)}/end.txt`)]);
    expect(text.length).toBeLessThan(200);
    expect(text).toContain("/end.txt");
  });

  it("works without a tool", () =>
    expect(say([], false, { tool: null })).toContain("wants to use a tool"));

  it("marks what matters", () => {
    const marks = asking(request(), false).filter((part) => part.mark);
    expect(marks.map((part) => part.text)).toEqual(["send data to files.example.net"]);
  });
});

it("nothing is called clear when a part is not", () => {
  expect(clarity([])).toBe("unknown");
  expect(clarity([effect("read")])).toBe("exact");
  expect(clarity([effect("read"), effect("execute", "x", "partial")])).toBe("partial");
  expect(clarity([effect("execute", "x", "partial"), effect("execute", "y", "unknown")])).toBe(
    "unknown",
  );
});

describe("how a request stands", () => {
  const tell = (more: Partial<Approval>, reader = SAM.id) => {
    const { title, next } = outcome(request(more), reader, "UTC", NOW);
    return `${title} ${next}`;
  };
  const yes = [said("security", "approved")];

  it("says what to do now after a yes", () => {
    const more = {
      status: "approved" as const,
      decisions: yes,
      expires_at: "2026-12-25T18:00:00.000Z",
    };
    expect(tell(more)).toBe(
      "Approved. Tell Priya Test to let the agent try again. This allows exactly this action, once, until 18:00 today.",
    );
    expect(tell(more, PRIYA.id)).toContain("Now ask the agent to run it again.");
  });

  it("tells the two ends without a use apart", () => {
    expect(tell({ status: "expired" })).toContain("Nobody decided in time.");
    expect(tell({ status: "expired", decisions: yes })).toContain("was not used in time");
    expect(tell({ status: "expired", approvers: ["security", "legal"], decisions: yes })).toContain(
      "Nobody decided in time.",
    );
  });

  it("says who still has to answer", () => {
    const both = { approvers: ["security", "legal"], decisions: yes };
    expect(tell(both)).toContain("You have answered.");
    expect(tell(both, PRIYA.id)).toContain("Not everybody agreed yet.");
    expect(tell({}, PRIYA.id)).toContain("Nobody has decided yet.");
    expect(missing(request(both))).toEqual(["legal"]);
  });

  it("says when it was used, and when to ask again after a no", () => {
    expect(tell({ status: "used", used_at: "2026-12-25T09:45:00.000Z" })).toContain(
      "at 09:45 today",
    );
    expect(tell({ status: "rejected" }, PRIYA.id)).toContain("again after 09:00 tomorrow");
    expect(tell({ status: "rejected" })).toContain("Priya Test can see who decided");
  });

  it("has a word and a sign for every state", () =>
    expect(new Set(Object.values(STATES).map((one) => one.word)).size).toBe(5));
});

describe("deciding", () => {
  it.each(["approved", "rejected"])("sends it, and shows every page again: %s", async (one) => {
    answers(200, request());
    expect(await press(one, { reason: "  It is\r\nfine.  " })).toEqual({
      over: true,
      problem: null,
      reason: "",
    });
    expect(asked()).toEqual({
      to: `POST /api/v1/approvals/${ID}/decision`,
      body: { decision: one, reason: "It is\nfine." },
    });
    expect(revalidatePath).toHaveBeenCalledWith("/", "layout");
  });

  it("works without a reason", async () => {
    answers(200, request());
    await press("approved");
    expect(asked().body.reason).toBeNull();
  });

  const closed = (decisions: Approval["decisions"]) => {
    answers(409);
    // Both are asked for at the same time, so either can come first.
    const me = { user: SAM, company: { id: "ten_x", name: "Acme" }, roles: [] };
    const found = request({ status: "approved", decisions });
    const look = async (address: URL) =>
      Response.json(address.pathname.endsWith("/me") ? me : found);
    api.mockImplementationOnce(look).mockImplementationOnce(look);
  };

  it("counts once when somebody presses twice", async () => {
    closed([said("security", "approved")]);
    expect(await press("approved")).toEqual({ over: true, problem: null, reason: "" });
  });

  it("says when the other button was pressed before", async () => {
    closed([said("security", "approved")]);
    expect((await press("rejected")).problem).toContain("You have already decided");
  });

  it("says when somebody else was faster", async () => {
    closed([said("security", "approved", { ...SAM, id: "usr_other" })]);
    expect(await press("approved")).toMatchObject({ over: true, problem: decisionProblem(409) });
    expect(revalidatePath).toHaveBeenCalled();
  });

  it("never says that it worked when it cannot look", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    for (const status of [409, 500, 500]) answers(status);
    expect((await press("approved")).problem).toBe(decisionProblem(409));
    vi.restoreAllMocks();
  });

  it.each([403, 404, 422, 500])("says what is wrong and keeps the reason: %i", async (code) => {
    answers(code);
    expect(await press("approved", { reason: "my reason" })).toEqual({
      over: false,
      problem: decisionProblem(code),
      reason: "my reason",
    });
    expect(revalidatePath).not.toHaveBeenCalled();
  });

  it("says when there is no answer, and logs nothing of the request", async () => {
    const log = vi.spyOn(console, "error").mockImplementation(() => {});
    api.mockRejectedValueOnce(new Error("my reason"));
    expect((await press("approved", { reason: "my reason" })).problem).toBe(decisionProblem(0));
    expect(JSON.stringify(log.mock.calls)).not.toMatch(/my reason|apr_/);
    log.mockRestore();
  });

  it("asks the API only for something that can be right", async () => {
    for (const wrong of ["", "used", "constructor", "Approved"]) {
      expect((await press(wrong)).problem, wrong).toBeTruthy();
    }
    expect((await press("approved", { approval: "../me" })).problem).toBe(decisionProblem(404));
    expect((await press("approved", { reason: "x".repeat(501) })).problem).toContain("at most 500");
    expect((await press("approved", { reason: "a\u202Eb" })).problem).toContain("nobody can see");
    expect(api).not.toHaveBeenCalled();
  });
});

describe("the number in the navigation", () => {
  it("asks for as little as possible", async () => {
    answers(200, { approvals: [], open: 3, next_cursor: null });
    expect(await countWaiting()).toBe(3);
    expect(asked().to).toBe("GET /api/v1/approvals?box=to_decide&limit=0");
  });

  it("breaks no page", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    for (const status of [401, 404, 500]) {
      answers(status);
      expect(await countWaiting(), String(status)).toBe(0);
    }
    api.mockRejectedValueOnce(new Error("no connection"));
    expect(await countWaiting()).toBe(0);
    vi.restoreAllMocks();
  });
});

describe("the account in Slack", () => {
  const change = (what: string) => changeChat(null, form({ do: what }));

  it("gets a code", async () => {
    const code = { code: "ABCD-1234", expires_at: "2026-12-25T10:10:00.000Z" };
    answers(200, code);
    expect(await change("code")).toEqual({ code, removed: false, problem: null });
    expect(asked()).toEqual({ to: "POST /api/v1/chat-account/code", body: null });
    answers(409);
    expect(await change("code")).toEqual({
      code: null,
      removed: false,
      problem: chatProblem(409),
    });
  });

  it("is removed, and the answer has no body", async () => {
    answers(204);
    expect(await change("remove")).toEqual({ code: null, removed: true, problem: null });
    expect(asked().to).toBe("DELETE /api/v1/chat-account");
    expect(revalidatePath).toHaveBeenCalledWith("/chat");
    answers(404); // pressed twice
    expect(await change("remove")).toMatchObject({ removed: true, problem: null });
    answers(500);
    expect(await change("remove")).toMatchObject({ removed: false, problem: chatProblem(500) });
  });
});

describe("a step that ran with an approval", () => {
  const approved = step("action", { reason_code: "approved", approval_id: ID });

  it("says so, and is never in a group", () => {
    expect(resultWords(approved)).toBe("Ran after an approval");
    expect(stateOf(approved)).toBe("confirmed");
    expect(reasonsOf(approved, POLICIES).map((one) => one.what)).toEqual([
      "An approval allowed this action.",
    ]);
    const steps = [step("action"), step("action"), approved, step("action"), step("action")];
    expect(entries(steps, POLICIES)).toHaveLength(5);
  });

  it("does not say that it ran when nothing says that", () => {
    const words = (result: "failed" | "unknown") => resultWords({ ...approved, result });
    expect(words("unknown")).toBe("Approved. Nothing says how it went");
    expect(words("failed")).toBe("It was approved. It did not work");
    expect(stateOf({ ...approved, result: "failed" })).toBe("failed");
  });
});

describe("small words", () => {
  it("name a moment close to now, in the zone of the person", () => {
    expect(near("2026-12-25T18:00:00.000Z", "UTC", NOW)).toBe("18:00 today");
    expect(near("2026-12-25T19:00:00.000Z", "Asia/Kolkata", NOW)).toBe("00:30 tomorrow");
    expect(near("2026-12-28T18:00:00.000Z", "UTC", NOW)).toBe("18:00 on 28 December");
  });

  it("shorten only what is long, and never cut an emoji", () => {
    expect(short("C:/work/a.txt")).toBe("C:/work/a.txt");
    expect(short("\u{1F600}".repeat(400))).toBe(
      `${"\u{1F600}".repeat(200)} … ${"\u{1F600}".repeat(60)}`,
    );
  });

  it("name the groups", () => {
    expect(groupName("security")).toBe("Security team");
    expect(groupName("legal")).toBe("legal");
  });
});

describe("a link from a chat", () => {
  const visit = async (path: string) =>
    new URL(
      (await proxy(new NextRequest(`http://localhost:47618${path}`))).headers.get("location") ?? "",
    );

  it("brings people back to the request after the sign-in", async () => {
    const to = await visit(`/approvals/${ID}`);
    expect(to.pathname).toBe("/sign-in");
    expect(to.searchParams.get("next")).toBe(`/approvals/${ID}`);
    const { safeNext } = await import("@/server/login");
    expect(safeNext(to.searchParams.get("next"))).toBe(`/approvals/${ID}`);
  });

  it("never leads to another site", async () => {
    const { safeNext } = await import("@/server/login");
    for (const path of ["//evil.example.com", "/%5Cevil.example.com", "/.//evil.example.com"]) {
      const to = await visit(path);
      expect(to.origin, path).toBe("http://localhost:47618");
      const back = new URL(safeNext(to.searchParams.get("next")), "http://127.0.0.1:47618");
      expect(back.origin, path).toBe("http://127.0.0.1:47618");
    }
    expect(safeNext(`/approvals/../..//evil.example.com`)).toBe("/");
  });
});
