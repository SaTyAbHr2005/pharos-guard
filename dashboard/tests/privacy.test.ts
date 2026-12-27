import { readdirSync, readFileSync } from "node:fs";
import type { NextRequest } from "next/server";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { changeErasure } from "@/app/(inside)/activity/actions";
import { decideRequest, type People, workOnPerson } from "@/app/(inside)/privacy/actions";
import { GET, POST } from "@/app/copy/route";
import {
  ACTIONS,
  actionName,
  amountWords,
  askForProblem,
  askProblem,
  cannotDecide,
  copyProblem,
  eraseProblem,
  erasureStatus,
  keptSentence,
  kindName,
  lookDays,
  lookWords,
  ownErasure,
  ownKind,
  readNote,
  thingsOf,
  untidy,
  withdrawProblem,
} from "@/privacy";
import type { AccessLine, Erasure, OwnKept } from "@/server/api";
import { onlyComplete } from "@/server/complete";
import { seal } from "@/server/cookies";
import { inDays, startOf } from "@/time";
import { placesFor } from "@/ui/places";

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

const HERE = "http://127.0.0.1:47618";
const REQUEST = "ers_01MAH2YB2WMTB8V4HKF3WM3TB9";
const PRIYA = { id: "usr_01MAH2YAZDHSNH30P2FYN1FW2C", name: "Priya Test" };
const MIRA = { id: "usr_01MAH2YAZDHSNH30P2FYN1FW2D", name: "Mira Test" };
const ANSWER = "Your data goes today";
const END = '{"type": "end", "complete": true}\n';

const erasure = (more: Partial<Erasure> = {}): Erasure => ({
  erasure_id: REQUEST,
  user: PRIYA,
  asked_by: PRIYA,
  asked_at: "2026-12-24T09:15:00Z",
  note: null,
  status: "waiting",
  answer: null,
  decided_at: null,
  person_left: false,
  done_at: null,
  ...more,
});

const api = vi.fn<(address: URL, given: RequestInit) => Promise<Response>>();
const answers = (status: number, value: unknown = {}) =>
  api.mockResolvedValueOnce(
    new Response(status === 204 ? null : JSON.stringify(value), { status }),
  );
/** What the dashboard sent to the API */
const asked = (at = 0) => {
  const [address, given] = api.mock.calls[at] ?? [];
  return {
    to: `${given?.method} ${address?.pathname}${address?.search}`,
    body: given?.body ? JSON.parse(String(given.body)) : null,
    headers: given?.headers as Record<string, string>,
  };
};
const form = (values: Record<string, string>) => {
  const made = new FormData();
  for (const [name, value] of Object.entries(values)) made.set(name, value);
  return made;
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

describe("what is kept about me", () => {
  const kept = (sessions: number | null, events: number | null): OwnKept[] => [
    { kind: "events", days: 400, count: events, oldest_at: null },
    { kind: "sessions", days: 400, count: sessions, oldest_at: null },
  ];

  it("is one sentence", () => {
    expect(keptSentence(kept(41, 1204))).toBe("Pharos keeps 41 sessions and 1,204 events of you.");
    expect(keptSentence(kept(1, 1))).toBe("Pharos keeps 1 session and 1 event of you.");
    expect(keptSentence(kept(0, 0))).toBe("Pharos keeps nothing of your agents right now.");
  });

  it("never tells a missing number as none", () => {
    for (const some of [kept(null, null), kept(null, 0), kept(0, null), []]) {
      expect(keptSentence(some)).toBe("Pharos records what your agents do.");
    }
    const one = { kind: "events", days: 400, count: null, oldest_at: null };
    expect(amountWords(one, "UTC")).toBe("The number could not be loaded right now");
    expect(amountWords({ ...one, count: 0 }, "UTC")).toBe("Nothing right now");
    expect(amountWords({ ...one, count: 1204, oldest_at: "2026-11-23T20:00:00Z" }, "UTC")).toBe(
      "1,204 now, the oldest from 23 November",
    );
  });

  it("has words for every kind, and keeps the name of an unknown one", () => {
    for (const kind of ["previews", "events", "sessions", "reports", "approvals"]) {
      expect(ownKind(kind)).not.toBe(kind);
    }
    for (const kind of ["previews", "events", "reports", "approvals", "incidents", "people"]) {
      expect(kindName(kind)).not.toBe(kind);
    }
    expect(kindName("access_log")).toBe("The access log");
    for (const id of ["new_kind", "constructor"]) {
      expect([ownKind(id), kindName(id), actionName(id)]).toEqual([id, id, id]);
    }
  });
});

describe("who looked", () => {
  it("is told without a name", () => {
    expect(lookWords({ by: "security", what: "session" })).toBe(
      "Somebody of the security team opened one of your sessions.",
    );
    expect(lookWords({ by: "constructor", what: "toString" })).toBe(
      "Somebody looked at data of yours.",
    );
  });

  it("has words for everything in the contract", () => {
    const contract = readFileSync(new URL("../../docs/contracts.md", import.meta.url), "utf8");
    const line = contract.split("\n").find((one) => one.startsWith("- `what` is `session`"));
    const [what = "", by = ""] = (line ?? "").split("`by` is");
    const names = (text: string) =>
      [...text.matchAll(/`([a-z_]+)`/g)].map(([, name]) => name ?? "");
    const whats = names(what).slice(1);
    expect(whats.length).toBeGreaterThan(9);
    for (const one of whats) {
      expect(lookWords({ by: "security", what: one }), one).not.toContain(
        "looked at data of yours",
      );
    }
    for (const one of names(by.split(".")[0] ?? "")) {
      expect(lookWords({ by: one, what: "list" }), one).not.toMatch(/^Somebody saw/);
    }
  });

  it("is one line for the same look several times on a day", () => {
    const look = (at: string, what = "session") => ({ at, what, by: "security" });
    const days = lookDays(
      [
        look("2026-12-18T10:00:00Z"),
        look("2026-12-18T09:00:00Z", "list"),
        look("2026-12-18T08:00:00Z"),
        look("2026-12-17T08:00:00Z"),
      ],
      "UTC",
    );
    expect(days.map((one) => [one.day, one.looks.map(({ times }) => times)])).toEqual([
      ["18 December", [2, 1]],
      ["17 December", [1]],
    ]);
  });
});

describe("the own request", () => {
  it.each([
    [{}, "You asked for this on 24 December. Nobody has decided yet."],
    [
      { asked_by: MIRA },
      "Mira Test asked that your data is deleted, on 24 December. Nobody has decided yet.",
    ],
    [{ status: "refused" as const }, "Your data was not deleted."],
    [{ status: "approved" as const }, "Your data is being deleted. It takes at least 10 minutes."],
    [
      { status: "done" as const, done_at: "2026-12-25T09:15:00Z" },
      "Your data was deleted on 25 December. What your agents did after that is recorded as new.",
    ],
    [{ status: "withdrawn" as const }, "You took your request back."],
  ])("says how it stands: %o", (more, words) => {
    expect(ownErasure(erasure(more), "UTC")).toBe(words);
  });

  it("is sent with or without a note", async () => {
    answers(201, erasure());
    const sent = await changeErasure(null, form({ do: "ask", note: " a\r\nb " }));
    expect(sent).toEqual({ done: "Your request was sent.", problem: null, note: "" });
    expect(asked()).toMatchObject({ to: "POST /api/v1/me/erasure", body: { note: "a\nb" } });
    answers(201, erasure());
    await changeErasure(null, form({ do: "ask", note: " " }));
    expect(asked(1).body).toEqual({ note: null });
    expect(revalidatePath).toHaveBeenCalledTimes(2);
  });

  it("is taken back", async () => {
    answers(204);
    const sent = await changeErasure(null, form({ do: "back" }));
    expect(asked().to).toBe("DELETE /api/v1/me/erasure");
    expect(sent.done).toContain("Nothing was deleted");
    answers(409);
    const late = await changeErasure(null, form({ do: "back" }));
    expect(late.problem).toBe(withdrawProblem(409));
    expect(revalidatePath).toHaveBeenCalledTimes(2); // the page shows how it stands now
  });

  it("does not leave the dashboard when it is wrong, and keeps the note", async () => {
    for (const [values, words] of [
      [{ do: "ask", note: "a\u200Bb" }, "nobody can see"],
      [{ do: "ask", note: "x".repeat(501) }, "at most 500"],
      [{ do: "delete everything", note: "x" }, "Press one of the buttons"],
      [{ note: "x" }, "Press one of the buttons"],
    ] as const) {
      const sent = await changeErasure(null, form(values));
      expect(sent.problem).toContain(words);
      expect(sent.note).toBe(values.note);
    }
    expect(api).not.toHaveBeenCalled();
    answers(429);
    expect(await changeErasure(null, form({ do: "ask", note: "Please" }))).toEqual({
      done: null,
      problem: askProblem(429),
      note: "Please",
    });
    expect(revalidatePath).not.toHaveBeenCalled();
  });
});

describe("a decision about a request", () => {
  const decide = (more: Record<string, string> = {}) =>
    decideRequest(null, form({ request: REQUEST, decision: "approved", answer: ANSWER, ...more }));

  it("needs a second person", () => {
    expect(cannotDecide(erasure(), MIRA.id)).toBeNull();
    expect(cannotDecide(erasure(), PRIYA.id)).toContain("This is about you");
    expect(cannotDecide(erasure({ asked_by: MIRA }), MIRA.id)).toContain("You asked for this");
    expect(cannotDecide(erasure({ asked_by: MIRA }), PRIYA.id)).toContain("This is about you");
  });

  it("is sent", async () => {
    answers(200);
    expect(await decide({ left: "yes" })).toMatchObject({ request: REQUEST, problem: null });
    expect(asked()).toMatchObject({
      to: `POST /api/v1/erasures/${REQUEST}/decision`,
      body: { decision: "approved", answer: ANSWER, person_left: true },
    });
    answers(200);
    // Who refuses deletes nothing, also not the name.
    const refused = await decide({ decision: "refused", left: "yes" });
    expect(asked(1).body).toEqual({ decision: "refused", answer: ANSWER, person_left: false });
    expect(refused.done).toContain("Nothing was deleted.");
  });

  it.each([
    [{ request: "ers_x" }, eraseProblem(404)],
    [{ request: "../me" }, eraseProblem(404)],
    [{ decision: "" }, "Press one of the buttons."],
    [{ decision: "done" }, "Press one of the buttons."],
    [{ answer: "short" }, "Write 10 to 500 letters."],
    [{ answer: "x".repeat(501) }, "Write 10 to 500 letters."],
    [
      { answer: "\u202Eabcdefghijkl" },
      "The text holds letters that nobody can see. Type it again.",
    ],
  ])("is not sent when it is wrong: %o", async (more, words) => {
    expect((await decide(more)).problem).toBe(words);
    expect(api).not.toHaveBeenCalled();
  });

  it("keeps the answer when it did not count", async () => {
    for (const status of [403, 404, 409, 422, 500]) {
      revalidatePath.mockReset();
      answers(status);
      const sent = await decide({ left: "yes" });
      expect(sent).toMatchObject({ problem: eraseProblem(status), answer: ANSWER, left: true });
      expect(sent.done).toBeNull();
      expect(revalidatePath).toHaveBeenCalledTimes([404, 409].includes(status) ? 1 : 0);
    }
  });

  it("has a word for every state", () => {
    for (const status of ["waiting", "withdrawn", "refused", "approved", "done"]) {
      expect(erasureStatus(status)).not.toBe(status);
    }
  });
});

describe("one person", () => {
  const before: People = {
    found: [{ ...PRIYA, email: "priya@example.com", last_seen_at: null }],
    typed: "pri",
    about: null,
    done: null,
    problem: null,
    note: "",
  };
  const NOTE = "She left and cannot sign in";
  const ask = (more: Record<string, string> = {}) =>
    workOnPerson(before, form({ person: PRIYA.id, note: NOTE, ...more }));

  it("is found by name", async () => {
    answers(200, { people: before.found });
    expect(await workOnPerson(null, form({ name: " pri & co " }))).toMatchObject({
      found: before.found,
      typed: "pri & co",
      problem: null,
    });
    expect(asked().to).toBe("GET /api/v1/people?q=pri+%26+co");
  });

  it("is not searched with a wrong name, and the last people stay", async () => {
    for (const name of ["", "p", "x".repeat(101), "a\u200Bb"]) {
      const sent = await workOnPerson(before, form({ name }));
      expect(sent.problem).toBeTruthy();
      expect(sent.found).toEqual(before.found);
    }
    expect(api).not.toHaveBeenCalled();
    answers(500);
    expect((await workOnPerson(null, form({ name: "priya" }))).problem).toContain(
      "does not answer",
    );
  });

  it("gets a request to delete the data", async () => {
    answers(200, { user: MIRA, company: MIRA, roles: ["pharos-privacy"] });
    answers(201, erasure());
    expect(await ask()).toMatchObject({ about: PRIYA.id, found: before.found, problem: null });
    expect(asked(1)).toMatchObject({
      to: "POST /api/v1/erasures",
      body: { user_id: PRIYA.id, note: NOTE },
    });
  });

  it("is never the reader", async () => {
    answers(200, { user: PRIYA, company: MIRA, roles: ["pharos-privacy"] });
    expect((await ask()).problem).toContain("use My activity");
    expect(api).toHaveBeenCalledTimes(1);
  });

  it.each([
    [{ person: "usr_x" }, askForProblem(404)],
    [{ note: "short" }, "Write 10 to 500 letters."],
  ])("needs an ID and a note: %o", async (more, words) => {
    expect((await ask(more)).problem).toBe(words);
    expect(api).not.toHaveBeenCalled();
  });
});

describe("a copy of the data", () => {
  const post = (values: Record<string, string> = {}, headers: Record<string, string> = {}) => {
    const body = new URLSearchParams(values).toString();
    return POST(
      new Request(`${HERE}/copy`, {
        method: "POST",
        body,
        headers: {
          origin: HERE,
          "content-type": "application/x-www-form-urlencoded",
          "content-length": String(body.length),
          ...headers,
        },
      }) as NextRequest,
    );
  };
  const file = (text = `{"type":"about"}\n${END}`) =>
    api.mockResolvedValueOnce(new Response(text, { status: 200 }));
  const REASON = "Prüfung: sie hat gefragt";

  it("is a file with everything", async () => {
    file();
    const answer = await post();
    expect(asked().to).toBe("POST /api/v1/me/export");
    expect(asked().headers.Authorization).toBe("Bearer a-pretend-token");
    expect(asked().headers["Pharos-Reason"]).toBeUndefined();
    expect(answer.headers.get("content-disposition")).toMatch(
      /^attachment; filename="pharos-my-data-\d{4}-\d\d-\d\d\.txt"$/,
    );
    expect(answer.headers.get("cache-control")).toBe("no-store");
    expect(await answer.text()).toBe(`{"type":"about"}\n${END}`);
  });

  it("of somebody else needs a reason, and sends it encoded", async () => {
    file();
    const answer = await post({ person: PRIYA.id, reason: REASON });
    expect(asked().to).toBe(`POST /api/v1/people/${PRIYA.id}/export`);
    expect(asked().headers["Pharos-Reason"]).toBe(encodeURIComponent(REASON));
    expect(answer.headers.get("content-disposition")).toContain(`pharos-${PRIYA.id}-`);
    api.mockReset();
    for (const reason of ["", "short", "x".repeat(301), `\u200B${REASON}`]) {
      const back = await post({ person: PRIYA.id, reason });
      expect(back.status).toBe(303);
      expect(back.headers.get("location")).toBe(`${HERE}/privacy?copy=reason#person`);
    }
    const wrong = await post({ person: "../me", reason: REASON });
    expect(wrong.headers.get("location")).toBe(`${HERE}/privacy?copy=404#person`);
    expect(api).not.toHaveBeenCalled();
  });

  it("is only for our own forms", async () => {
    for (const origin of ["https://evil.example.com", "null", "", `${HERE}.example.com`]) {
      expect((await post({}, { origin })).status, origin).toBe(403);
    }
    expect((await post({}, { "content-length": "20001" })).status).toBe(413);
    expect((await post({}, { "content-length": "x" })).status).toBe(413);
    expect(api).not.toHaveBeenCalled();
    expect(() => GET()).toThrow("NEXT_REDIRECT");
  });

  it("says on the page why there is none", async () => {
    for (const [status, code] of [
      [403, "403"],
      [404, "404"],
      [429, "429"],
      [500, "away"],
    ] as const) {
      answers(status);
      const back = await post();
      expect(back.headers.get("location")).toBe(`${HERE}/activity?copy=${code}#copy`);
      expect(copyProblem(code)).toContain("No copy was made.");
    }
    vi.spyOn(console, "error").mockImplementationOnce(() => {});
    api.mockRejectedValueOnce(new Error("away"));
    expect((await post()).headers.get("location")).toContain("copy=away");
    answers(401);
    expect((await post()).headers.get("location")).toBe(`${HERE}/sign-in?again=1`);
    expect(copyProblem(undefined)).toBeNull();
    expect(copyProblem("<b>")).toContain("No copy was made.");
  });

  it("breaks when its end is missing", async () => {
    const event = `{"type":"event","text":"${"x".repeat(500)}"}\n`;
    for (const text of [
      "",
      event,
      `${event}${END.slice(0, 20)}`,
      `${event}{"type":"end","complete":false}\n`,
      `${END}${event}`,
      // The words of an agent are not the end of the file.
      `${event}${JSON.stringify({ type: "event", text: `\n${END}` })}\n`,
      `${"x".repeat(300)}${END}`,
      "null\n",
    ]) {
      file(text);
      await expect((await post()).text(), text.slice(-60)).rejects.toThrow();
    }
  });

  it("goes through piece by piece, wherever it is cut", async () => {
    const text = `{"type":"about","name":"Prüfung"}\n${END}`;
    const bytes = new TextEncoder().encode(text);
    for (const size of [1, 7, 33, 1000]) {
      const pieces = new ReadableStream<Uint8Array>({
        start(out) {
          for (let at = 0; at < bytes.length; at += size) out.enqueue(bytes.slice(at, at + size));
          out.close();
        },
      });
      expect(await new Response(pieces.pipeThrough(onlyComplete())).text()).toBe(text);
    }
    // The first piece arrives before the last one exists.
    let more: ReadableStreamDefaultController<Uint8Array> | undefined;
    const slow = new ReadableStream<Uint8Array>({
      start(out) {
        more = out;
      },
    });
    const out = slow.pipeThrough(onlyComplete()).getReader();
    more?.enqueue(bytes.slice(0, 10));
    expect((await out.read()).value).toEqual(bytes.slice(0, 10));
    more?.close();
    await expect(out.read()).rejects.toThrow("not complete");
  });
});

describe("tidying up", () => {
  const NOW = Date.parse("2026-12-26T12:00:00Z");
  const kept = (...runs: (string | null)[]) =>
    runs.map((ran_at) => ({ kind: "events", days: 400, ran_at, deleted: 0 }));
  it.each([
    [kept("2026-12-26T11:00:00Z", "2026-12-25T13:00:00Z"), false, null],
    [kept("2026-12-26T11:00:00Z", "2026-12-25T11:00:00Z"), false, "2026-12-25T11:00:00Z"],
    [kept(null, null), true, null],
    [kept("2026-12-26T11:00:00Z", null), true, null],
    [[], false, null],
  ])("is late or not: %o", (all, never, since) => {
    expect(untidy(all, NOW)).toEqual({ never, since });
  });
});

describe("the access log", () => {
  it("has words for every action of the server", () => {
    const folder = new URL("../../server/src/pharos_server/migrations/", import.meta.url);
    const checks = readdirSync(folder)
      .sort()
      .flatMap((name) => {
        const text = readFileSync(new URL(name, folder), "utf8");
        const start = text.indexOf("ADD CONSTRAINT access_log_action_check");
        return start < 0 ? [] : [text.slice(start, text.indexOf("));", start))];
      });
    const actions = [...(checks.at(-1) ?? "").matchAll(/'([a-z_]+)'/g)].map(([, one]) => one ?? "");
    expect(actions.length).toBeGreaterThan(18);
    expect(actions.filter((one) => !Object.hasOwn(ACTIONS, one))).toEqual([]);
  });

  it("names the things of a line", () => {
    const line = { session_id: "ses_1", incident_id: null, stop_id: "stp_1" } as AccessLine;
    expect(thingsOf(line)).toEqual(["ses_1", "stp_1"]);
  });

  it("starts and ends a day in the zone of the person", () => {
    expect(startOf("2026-12-24", "UTC")).toBe("2026-12-24T00:00:00.000Z");
    expect(startOf("2026-12-24", "Asia/Kolkata")).toBe("2026-12-23T18:30:00.000Z");
    expect(startOf("2026-12-24", "Asia/Kolkata", 1)).toBe("2026-12-24T18:30:00.000Z");
    expect(startOf("2026-12-31", "America/New_York", 1)).toBe("2027-01-01T05:00:00.000Z");
    // The clocks change on this day.
    expect(startOf("2026-03-29", "Europe/Berlin")).toBe("2026-03-28T23:00:00.000Z");
    expect(startOf("2026-03-29", "Europe/Berlin", 1)).toBe("2026-03-29T22:00:00.000Z");
    for (const wrong of ["", "24.12.2026", "2026-13-01", "1999-01-01", "2026-12-24T00:00"]) {
      expect(startOf(wrong, "UTC"), wrong).toBeUndefined();
    }
    expect(inDays(["2026-12-24T20:00:00Z"], (one) => one, "Asia/Kolkata")).toEqual([
      ["Friday 25 December", ["2026-12-24T20:00:00Z"]],
    ]);
  });
});

it("a note can be of 500 letters, also of large ones", () => {
  expect(readNote("😀".repeat(500), 10).problem).toBeNull();
  expect(readNote("😀".repeat(501), 10).problem).toBeTruthy();
  expect(readNote("", 0)).toEqual({ text: "", problem: null });
});

it("the navigation has the places of each role", () => {
  const names = (...roles: string[]) => placesFor(roles).map((one) => one.name);
  const everybody = ["Overview", "Sessions", "Approvals", "Agents", "My activity"];
  expect(names()).toEqual(everybody);
  expect(names("pharos-privacy")).toEqual([...everybody.slice(0, 4), "Privacy", "My activity"]);
  expect(names("pharos-admin")).toEqual([
    ...everybody.slice(0, 4),
    "Policies",
    "Privacy",
    "My activity",
  ]);
  expect(names("pharos-security")).toContain("Incidents");
  expect(names("pharos-security")).not.toContain("Privacy");
  expect(names("pharos-security")).toContain("Policies");
  expect(names("pharos-privacy")).not.toContain("Policies");
  expect(names("pharos-security", "pharos-privacy")).toHaveLength(9);
});
