import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { entries, manyWords, reasonsOf, sentence } from "@/story";
import { agentName, REASONS, stateOf, titleOf, toolWords } from "@/words";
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
      "Priya asked Claude Code 2 times. It did 2 things. Pharos stopped nothing.",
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
      [step("prompt"), step("action"), step("action", { decision: "deny", result: "confirmed" })],
      "Priya asked Claude Code for something. It did 2 things. Pharos asked before 1 action, and the person agreed.",
    ],
    [
      "no request",
      [step("action")],
      "Claude Code worked for Priya. It did 1 thing. Pharos stopped nothing.",
    ],
    ["nothing at all", [], "Claude Code worked for Priya. It answered and did nothing else."],
  ])("%s", (_, steps, want) => expect(say(story(steps), "Priya")).toBe(want));

  it("does not claim to know everything when the story is cut", () => {
    const found = say(
      story([step("prompt"), step("action"), stopped()], { truncated: true }),
      "You",
    );
    expect(found).toBe(
      "You asked Claude Code for something. It did at least 1 thing. Pharos stopped at least 1 action.",
    );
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
    ["touched private data", step("action", { labels_added: ["confidential"] })],
    ["a policy said something", step("action", { policy_ids: ["flow.private_data_out"] })],
  ])("never hides an action in a group: %s", (_, special) => {
    const steps = [step("action"), step("action"), special, step("action"), step("action")];
    expect(entries(steps, POLICIES)).toHaveLength(5);
  });
});

describe("the reasons", () => {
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
  });
});

describe("the words", () => {
  it("say what an agent wanted when it was stopped", () => {
    expect(titleOf(stopped(), "You")).toBe("Wanted to run a command");
    expect(titleOf(step("action", { result: "confirmed" }), "You")).toBe("Ran a command");
    expect(titleOf(step("prompt"), "You")).toBe("You asked");
  });

  it("do not break with names that nobody knows", () => {
    expect(agentName("something_new")).toBe("something_new");
    expect(agentName("constructor")).toBe("constructor");
    expect(toolWords("toString").did).toBe("Used a tool");
    expect(titleOf(step("action", { tool: null }), "You")).toBe("Used a tool");
  });

  it("give a colour only to what is special", () => {
    expect(stateOf(step("action"))).toBe("quiet");
    expect(stateOf(step("prompt"))).toBe("talk");
    expect(stateOf(step("prompt", { decision: "deny" }))).toBe("stopped");
    expect(stateOf(step("action", { result: "asked" }))).toBe("asked");
  });
});
