import { describe, expect, it } from "vitest";
import type { Vendor } from "@/server/api";
import { arrives, dayWords, FILL_IN, serverWords, tookWords, toolLine, troubles } from "@/vendor";
import { EFFECT_NAMES } from "@/words";

const NOW = Date.parse("2026-12-28T12:00:00.000Z");
const vendor = (more: Partial<Vendor> = {}): Vendor => ({
  vendor: "claude_enterprise",
  last_request_at: "2026-12-28T11:59:00.000Z",
  last_verdict_ms: 42.4,
  today: { requests: 1204, denied: 7, refused: 0, unknown_types: 0, late: 0 },
  tools_unknown: [],
  history: { last_run_at: "2026-12-28T11:55:00.000Z", problem: null, events: 310 },
  ...more,
});
const ids = (more: Partial<Vendor>) => troubles(vendor(more), NOW).map((one) => one.id);
const today = vendor().today;

describe("a connection to the cloud of a vendor", () => {
  it("says whether requests arrive, and never that something is protected", () => {
    const say = (last_request_at: string | null) => arrives({ last_request_at }, NOW);
    expect(say("2026-12-28T06:01:00.000Z")).toEqual({ good: true, words: "Requests arrive." });
    expect(say("2026-12-27T22:00:00.000Z").words).toBe("Nothing has come for 14 hours.");
    expect(say(null)).toEqual({ good: false, words: "Nothing has come yet." });
    const wrong = vendor({
      last_request_at: null,
      last_verdict_ms: 3000,
      today: { requests: 0, denied: 0, refused: 1, unknown_types: 1, late: 1 },
      history: null,
    });
    expect(JSON.stringify(troubles(wrong, NOW))).not.toMatch(/protect|safe/i);
  });

  it.each<[string[], Partial<Vendor>]>([
    [[], {}],
    [["never"], { last_request_at: null, last_verdict_ms: null }],
    [["silent"], { last_request_at: "2026-12-27T22:00:00.000Z" }],
    [["refused"], { today: { ...today, refused: 2 } }],
    [["unknown_types"], { today: { ...today, unknown_types: 1 } }],
    [["late"], { today: { ...today, late: 2 } }],
    [["slow"], { last_verdict_ms: 1000 }],
    [["history_off"], { history: null }],
    [["history_problem"], { history: { last_run_at: null, problem: "401", events: 0 } }],
    [["history_late"], { history: { last_run_at: null, problem: null, events: 0 } }],
    [
      ["history_late"],
      { history: { last_run_at: "2026-12-26T11:00:00Z", problem: null, events: 9 } },
    ],
  ])("finds what is wrong: %j", (want, more) => expect(ids(more)).toEqual(want));

  it("says that nobody may have worked, and that kinds without a name were not checked", () => {
    const [silent] = troubles(vendor({ last_request_at: "2026-12-27T22:00:00.000Z" }), NOW);
    expect(silent?.means).toContain("Maybe nobody worked");
    const [kind] = troubles(vendor({ today: { ...today, unknown_types: 1 } }), NOW);
    expect(`${kind?.what} ${kind?.means}`).toBe(
      "1 request today was of a kind that Pharos does not know. It was let through without a check.",
    );
  });

  it("has words of its own for Copilot Studio, and misses no history there", () => {
    const studio = { vendor: "copilot_studio", history: null };
    expect(ids(studio)).toEqual([]);
    const all = troubles(
      vendor({ ...studio, last_request_at: null, today: { ...today, refused: 1, late: 3 } }),
      NOW,
    );
    expect(all.map((one) => one.id)).toEqual(["late", "never", "refused"]);
    expect(all[0]?.what).toBe("3 answers came too late today.");
    expect(JSON.stringify(all)).not.toMatch(/hook|secret|signature|protect|safe/i);
    expect(serverWords("copilot:env/agent")).toContain("ID in brackets");
  });

  it("never asks a vendor for more than its records when it only has those", () => {
    const logs = { vendor: "chatgpt_logs", last_request_at: null, last_verdict_ms: null };
    expect(ids(logs)).toEqual([]);
    const all = [null, { last_run_at: null, problem: "x", events: 0 }].flatMap((history) =>
      troubles(vendor({ ...logs, history }), NOW),
    );
    expect(all.map((one) => one.id)).toEqual(["history_off", "history_problem"]);
    expect(JSON.stringify(all)).not.toMatch(/hook|never asked|let through|protect|stop/i);
  });

  it("says that today is the day in UTC", () => {
    expect(dayWords("Asia/Kolkata", NOW)).toBe(
      "Today is the day in UTC. It began at 05:30 in your time.",
    );
    expect(dayWords("UTC", NOW)).toContain("at 00:00");
  });

  it("says how long an answer took", () => {
    expect([0.2, 42.4, 999.9, 1500].map(tookWords)).toEqual([
      "less than 1 ms",
      "42 ms",
      "1000 ms",
      "1.5 seconds",
    ]);
  });
});

describe("the line for a tool", () => {
  it("holds exactly the names, with nothing hidden in them", () => {
    const of = { server: 'unverified:c"rm\n', tool: "send\u202Eliam\u{1F600}\u00E9" };
    const line = toolLine(of);
    expect(line).toMatch(/^[ -~]+$/);
    expect(line).toContain("\\u202e");
    expect(JSON.parse(line)).toEqual({
      server: of.server,
      tool: of.tool,
      effects: [FILL_IN],
      labels: [],
    });
  });

  it("does not guess what the tool does", () => {
    expect(Object.hasOwn(EFFECT_NAMES, FILL_IN)).toBe(false); // so the check refuses it
  });

  it("says what the name of a server is worth", () => {
    expect(serverWords("unverified:crm")).toContain("anybody can use it");
    expect(serverWords("claude:unknown")).toContain("did not say");
    expect(serverWords("mcp.crm.example.com")).toBeNull();
  });
});
