import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import type { Step } from "@/server/api";
import {
  allImported,
  byType,
  byWeight,
  entries,
  manyWords,
  placeOf,
  reasonsOf,
  sentence,
} from "@/story";
import {
  agentName,
  canReport,
  FEWER_CHECKS,
  HELD_BACK,
  REASONS,
  resultWords,
  STOP_ID,
  STOPPED_BY_TEAM,
  stateOf,
  titleOf,
  toolWords,
} from "@/words";
import { POLICIES, step, stopped, story } from "./make";

const say = (...args: Parameters<typeof sentence>) =>
  sentence(...args)
    .map((part) => part.text)
    .join("")
    .trim();
const read = { kind: "file_read", name: "Read", mcp_server: null };

describe("the sentence", () => {
  it.each([
    [
      "one stopped action",
      [step("prompt"), step("action"), stopped()],
      "Priya asked Claude Code for something. It did 1 thing. Pharos stopped 1 action.",
    ],
    [
      "nothing stopped",
      [step("prompt"), step("prompt"), step("action"), step("action")],
      "Priya asked Claude Code 2 times. It did 2 things. No stop is recorded.",
    ],
    [
      "only an answer",
      [step("prompt"), step("answer")],
      "Priya asked Claude Code for something. It answered and did nothing else.",
    ],
    [
      "a stopped message",
      [step("prompt", { decision: "deny" })],
      "Priya asked Claude Code for something. Pharos stopped 1 message before the agent got it.",
    ],
    [
      "a question",
      [step("prompt"), step("action", { decision: "deny", result: "asked" })],
      "Priya asked Claude Code for something. Pharos asked about 1 action, and nothing says that it ran.",
    ],
    [
      "an agreement",
      [
        step("prompt"),
        step("action"),
        step("action", { decision: "deny", result: "confirmed", asked: true }),
      ],
      "Priya asked Claude Code for something. It did 2 things. Pharos asked before 1 action, and the person agreed.",
    ],
    [
      "no request",
      [step("action")],
      "Claude Code worked for Priya. It did 1 thing. No stop is recorded.",
    ],
    ["nothing at all", [], "Claude Code worked for Priya. Nothing says that it did anything."],
  ])("%s", (_, steps, want) => expect(say(story(steps), "Priya")).toBe(want));

  it.each([
    [
      "an action without a result is not told as done",
      [step("prompt"), step("action"), step("action", { result: "unknown" })],
      "It did 1 thing. Pharos allowed 1 more action, and nothing says how it went. No stop is recorded.",
    ],
    [
      "an answer that was held back is a stop",
      [step("prompt"), step("action", { answer: "held_back" })],
      "It did 1 thing. Pharos held back 1 answer of a tool.",
    ],
    [
      "an answer that was cleaned",
      [
        step("prompt"),
        step("action", { answer: "cleaned" }),
        step("action", { answer: "cleaned" }),
      ],
      "It did 2 things. Pharos cleaned 2 answers of a tool.",
    ],
    [
      "a question is not forgotten when the action failed",
      [step("prompt"), step("action", { decision: "deny", result: "failed", asked: true })],
      "It did 1 thing. Pharos asked before 1 action, and the person agreed.",
    ],
  ])("%s", (_, steps, want) =>
    expect(say(story(steps), "Priya")).toBe(`Priya asked Claude Code for something. ${want}`),
  );

  it("never says that there was no stop when there is one somewhere else", () => {
    const cut = story([step("action")], { truncated: true });
    expect(say(cut, "Priya")).toBe(
      "This is a part of a long session of Priya with Claude Code. Here the agent did 1 thing. No stop is recorded.",
    );
    cut.session.stopped = true;
    for (const found of [say(cut, "You"), say({ ...cut, truncated: false }, "You", true)]) {
      expect(found).toBe(
        "This is a part of a long session of yours with Claude Code. Here the agent did 1 thing. Something was stopped in another part.",
      );
    }
    expect(say({ ...cut, truncated: false }, "You")).toContain("its event is missing");
  });

  it("marks only what was stopped", () => {
    const marks = sentence(story([step("prompt"), step("action"), stopped()]), "Priya");
    expect(marks.filter((part) => part.mark).map((part) => part.text)).toEqual([
      "Pharos stopped 1 action",
    ]);
  });
});

describe("the entries", () => {
  it("puts three normal actions of a kind together", () => {
    const steps = [
      step("prompt"),
      ...Array.from({ length: 4 }, () => step("action", { tool: read })),
      step("action"),
      step("action"),
      stopped(),
    ];
    const found = entries(steps, POLICIES);
    expect(found.map((one) => [one.first, one.steps.length])).toEqual([
      [0, 1],
      [1, 4],
      [5, 1],
      [6, 1],
      [7, 1],
    ]);
    expect(manyWords(found[1] as (typeof found)[0])).toBe("Read 4 files");
    expect(found.flatMap((one) => one.steps)).toEqual(steps); // nothing is lost or moved
  });

  it.each([
    ["stopped", stopped()],
    ["failed", step("action", { result: "failed" })],
    ["without a result", step("action", { result: "unknown" })],
    ["asked before", step("action", { asked: true })],
    ["answer cleaned", step("action", { answer: "cleaned" })],
    ["answer held back", step("action", { answer: "held_back" })],
    ["fewer checks", step("action", { degraded: true })],
    ["touched private data", step("action", { labels_added: ["confidential"] })],
    ["a policy said something", step("action", { policy_ids: ["flow.private_data_out"] })],
  ])("never hides an action in a group: %s", (_, special) => {
    const steps = [step("action"), step("action"), special, step("action"), step("action")];
    expect(entries(steps, POLICIES)).toHaveLength(5);
  });
});

describe("groups of tools", () => {
  const use = (name: string, mcp_server: string | null, kind = "mcp_tool") =>
    step("action", { tool: { kind, name, mcp_server } });

  it("hold only one tool when its name says what was done", () => {
    const steps = ["find", "find", "find", "delete", "delete", "delete"].map((n) => use(n, "crm"));
    expect(entries(steps, POLICIES).map((one) => one.steps.length)).toEqual([3, 3]);
    const servers = ["crm", "crm", "crm", "shop"].map((server) => use("find", server));
    expect(entries(servers, POLICIES).map((one) => one.steps.length)).toEqual([3, 1]);
  });
});

describe("the effects", () => {
  it("start with what changes or sends something", () => {
    const effect = (type: string) => ({
      type,
      target: { kind: "path", value: type, labels: [] },
      certainty: "exact" as const,
    });
    const all = [...Array.from({ length: 14 }, () => effect("read")), effect("send_external")];
    expect(byWeight(all)[0]?.type).toBe("send_external");
    expect(byWeight(all)).toHaveLength(15);
    expect(byType(all).map(([one, number]) => [one.type, number])).toEqual([
      ["read", 14],
      ["send_external", 1],
    ]);
  });
});

describe("the reasons", () => {
  it("explain an answer that was held back, and checks that were not complete", () => {
    expect(reasonsOf(step("action", { answer: "held_back" }), POLICIES)[0]?.what).toBe(
      "Pharos held back the answer of a tool.",
    );
    expect(reasonsOf(step("action", { degraded: true }), POLICIES)[0]?.what).toContain(
      "fewer checks",
    );
    expect(
      reasonsOf(stopped({ degraded: true, reason_code: "degraded", policy_ids: [] }), POLICIES),
    ).toHaveLength(1);
  });

  it("come from the policy", () => {
    expect(reasonsOf(stopped(), POLICIES)[0]?.why).toBe(
      "This task has used private or confidential data.",
    );
    expect(reasonsOf(step("action", { policy_ids: ["base.allow"] }), POLICIES)).toEqual([]);
  });

  it("are never missing for something that was stopped", () => {
    for (const changes of [
      { policy_ids: ["nobody.knows"] },
      { policy_ids: [], reason_code: null },
      { policy_ids: ["__proto__"], reason_code: "constructor" },
      { policy_ids: [], reason_code: "self_protection" },
    ]) {
      const found = reasonsOf(stopped(changes), POLICIES);
      expect(found).toHaveLength(1);
      expect(found[0]?.why).toBeTruthy();
    }
  });

  it("are the same words as in the contract", () => {
    const contract = readFileSync("../docs/contracts.md", "utf8");
    for (const [code, words] of Object.entries(REASONS)) {
      const name = code === "degraded" ? "`degraded`, denied" : `\`${code}\``;
      expect(contract).toContain(`| ${name} | ${words.what} | ${words.why} | ${words.next} |`);
    }
    const { what, why, next } = STOPPED_BY_TEAM;
    expect(contract).toContain(
      `| \`policy\`, policy ID \`${STOP_ID}\` | ${what} | ${why} | ${next} |`,
    );
    for (const words of [HELD_BACK, FEWER_CHECKS]) {
      expect(contract).toContain(`| ${words.what} | ${words.why} | ${words.next} |`);
    }
  });
});

describe("a session in the cloud of a vendor", () => {
  const late = (more: Partial<Step> = {}) =>
    step("action", { decision: null, reason_code: null, imported: true, ...more });
  const beside = () => step("action", { result: "stopped" }); // allowed, and did not run

  it("makes no claim about what was read afterwards", () => {
    const only = [
      step("prompt", { imported: true }),
      late(),
      late({ result: "unknown" }),
      late({ result: null }),
    ];
    expect(allImported(only)).toBe(true);
    expect(say(story(only), "Priya")).toBe(
      "Priya asked Claude Code for something. It did 1 thing. Nothing says how 2 more actions went.",
    );
    expect(resultWords(only[2] as Step)).toBe("Nothing says how it went");
    expect(allImported([...only, step("action")])).toBe(false);
    expect(allImported([])).toBe(false);
    expect(say(story([...only, step("action")]), "Priya")).toContain("No stop is recorded.");
  });

  it("does not put what was read afterwards together with what was checked", () => {
    const steps = [step("action"), step("action"), late(), late(), late()];
    expect(entries(steps, {}).map((one) => one.steps.length)).toEqual([1, 1, 3]);
  });

  it("says that one stopped call stopped the others of its answer", () => {
    const steps = [step("prompt"), stopped({ action_id: "a" }), beside(), beside()];
    expect(say(story(steps), "Priya")).toBe(
      "Priya asked Claude Code for something. Pharos stopped 1 action. 2 more actions did not run because of that.",
    );
    const other = { ...beside(), action_id: "b" };
    expect([resultWords(other), stateOf(other), canReport(other)]).toEqual([
      "Did not run",
      "quiet",
      false,
    ]);
    expect(reasonsOf(other, POLICIES).map((one) => one.id)).toEqual(["with_others"]);
    expect(canReport(steps[1] as Step)).toBe(true);
  });

  it("has names for the apps", () => {
    expect(["claude_ai", "cowork", "office", "unknown"].map(agentName)).toEqual([
      "claude.ai",
      "Claude Cowork",
      "Claude for Microsoft 365",
      "an unknown app",
    ]);
  });

  it("believes the server about the place, and not the name of the app", () => {
    const { session } = story([]);
    const cloudApp = { ...session, agent: "claude_ai" };
    expect(placeOf(story([], { in_cloud: true }))).toBe("cloud"); // Claude Code
    expect(placeOf(story([], { in_cloud: false, session: cloudApp }))).toBe("computer");
    expect(placeOf(story([], { session: cloudApp }))).toBeNull(); // an older server
  });
});

describe("the words", () => {
  it("say what an agent wanted when it was stopped", () => {
    expect(titleOf(stopped(), "You")).toBe("Wanted to run a command");
    expect(titleOf(step("action", { result: "confirmed" }), "You")).toBe("Ran a command");
    expect(titleOf(step("prompt"), "You")).toBe("You asked");
    expect(titleOf(step("action", { result: "unknown" }), "You")).toBe("Wanted to run a command");
  });

  it("do not break with names that nobody knows", () => {
    expect(agentName("something_new")).toBe("something new");
    expect(agentName("constructor")).toBe("constructor");
    expect(toolWords("toString").did).toBe("Used a tool");
    expect(titleOf(step("action", { tool: null }), "You")).toBe("Used a tool");
  });

  it("give a colour only to what is special", () => {
    expect(stateOf(step("action"))).toBe("quiet");
    expect(stateOf(step("prompt"))).toBe("talk");
    expect(stateOf(step("prompt", { decision: "deny" }))).toBe("stopped");
    expect(stateOf(step("action", { result: "asked" }))).toBe("asked");
    expect(stateOf(stopped())).toBe("stopped");
    expect(stateOf(step("action", { answer: "held_back" }))).toBe("stopped");
    expect(stateOf(step("action", { answer: "cleaned" }))).toBe("asked");
    expect(stateOf(step("action", { result: "failed" }))).toBe("failed");
    expect(stateOf(step("action", { result: "confirmed" }))).toBe("confirmed");
  });
});
