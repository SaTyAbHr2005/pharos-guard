import { readFileSync } from "node:fs";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { workOnChange } from "@/app/(inside)/policies/changes/[id]/actions";
import { saveChange } from "@/app/(inside)/policies/new/actions";
import {
  asIfEnforced,
  CHOICES,
  careWith,
  changeSentence,
  deedProblem,
  differences,
  draftOf,
  either,
  FIELDS,
  formOf,
  formSentence,
  happens,
  idIn,
  LIMITS,
  outcomeWords,
  readDraft,
  saveProblem,
  silentWords,
  stagesOf,
  statusOf,
  testLimits,
  testSentence,
  textDifference,
  wouldHappen,
  wrongWith,
} from "@/policy";
import {
  countChanges,
  getTemplates,
  type PolicyChange,
  type PolicyForm,
  type PolicyTest,
  type ShownPolicy,
} from "@/server/api";
import { seal } from "@/server/cookies";
import { effectName } from "@/words";

const jar = new Map<string, string>();
const revalidatePath = vi.hoisted(() => vi.fn());
vi.mock("next/cache", () => ({ revalidatePath }));
vi.mock("next/navigation", () => ({
  redirect: (to: string) => {
    throw new Error(`to ${to}`);
  },
}));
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

const CHANGE = "chg_01MAH2YB2WMTB8V4HKF3WM3TB9";
const ADA = { id: "usr_01MAH2YAZDHSNH30P2FYN1FW2C", name: "Ada Test" };
const NOTE = "Customers asked for this";

const FORM: PolicyForm = {
  about: "actions",
  effects: ["send_external"],
  labels: ["confidential", "personal_data"],
  targets: { match: "not_in", patterns: ["*.example.com"] },
  tools: null,
  agents: null,
  groups: null,
  more_than: null,
  result: "ask",
  approver: "security",
  title: "Customer data stays inside",
  what: "Pharos stopped data from being sent.",
  why: "It may hold customer data.",
  next: "Ask for approval.",
};
const policy = (more: Partial<ShownPolicy> = {}): ShownPolicy => ({
  id: "company.customer_data",
  title: FORM.title,
  mode: "enforce",
  result: "ask",
  approver: "security",
  message: { what: FORM.what, why: FORM.why, next: FORM.next },
  cedar: "forbid (principal, action, resource);",
  ...more,
});
const change = (more: Partial<PolicyChange> = {}): PolicyChange => ({
  change_id: CHANGE,
  kind: "set",
  policy_id: "company.customer_data",
  title: FORM.title,
  mode: "silent",
  restore_version: null,
  note: NOTE,
  status: "draft",
  made_by: ADA,
  made_at: "2026-12-27T09:15:00Z",
  sent_at: null,
  stale: false,
  decided_by: null,
  decided_at: null,
  answer: null,
  bundle_version: null,
  may_decide: false,
  cedar: "forbid (principal, action, resource);",
  form: FORM,
  before: [],
  after: [policy({ mode: "silent" })],
  test: null,
  ...more,
});
const result = (more: Partial<PolicyTest> = {}): PolicyTest => ({
  at: "2026-12-27T09:20:00Z",
  days: 14,
  bundle_version: 7,
  asked: 4310,
  fixed: 0,
  unknown: 0,
  complete: true,
  changed: 23,
  sessions: 9,
  few_people: false,
  outcomes: [{ before: "allow", after: "ask_others", count: 23 }],
  agents: [],
  effects: [],
  places: [],
  by_day: [],
  ...more,
});

const api = vi.fn<(address: URL, given: RequestInit) => Promise<Response>>();
const answers = (status: number, value: unknown = {}) =>
  api.mockResolvedValueOnce(
    new Response(status === 204 ? null : JSON.stringify(value), { status }),
  );
const asked = (at = 0) => {
  const [address, given] = api.mock.calls[at] ?? [];
  return {
    to: `${given?.method} ${address?.pathname}${address?.search}`,
    body: given?.body ? JSON.parse(String(given.body)) : null,
  };
};
const send = (values: Record<string, string | string[]>) => {
  const made = new FormData();
  for (const [name, value] of Object.entries(values)) {
    for (const one of [value].flat()) made.append(name, one);
  }
  return made;
};
/** What the browser sends for a form */
const typed = (form: PolicyForm, more: Record<string, string | string[]> = {}) =>
  send({ ...draftOf(form), way: "form", mode: "silent", note: NOTE, ...more });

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

describe("what a policy does", () => {
  it.each([
    ["block", null, "Stops it"],
    ["ask", "self", "Asks the person"],
    ["ask", "security", "Asks the security team"],
    ["ask", null, "Asks the security team"],
    ["ask", "finance", "Asks the group finance"],
    ["clean", null, "Cleans it"],
    ["allow", null, "Allows it"],
    ["notice", null, "Allows it, with a message"],
  ] as const)("%s by %s is: %s", (what, approver, words) => {
    expect(happens({ result: what, approver }).words).toBe(words);
    expect(wouldHappen({ result: what, approver })).toMatch(/^Would (stop|ask|clean|allow) /);
  });

  it("is honest about something unknown", () => {
    const strange = { result: "constructor" as "block", approver: null };
    expect(happens(strange).words).toBe("Pharos does not know what it does");
    expect(statusOf("toString").word).toBe("toString");
    expect(effectName("teleport")).toBe("teleport");
  });

  it("is one sentence", () => {
    expect(formSentence(FORM)).toBe(
      "When an agent sends data outside the company, and the target is not *.example.com, and the task has used confidential data or personal data: Pharos asks the security team first.",
    );
    expect(
      formSentence({
        ...FORM,
        effects: ["delete"],
        labels: [],
        targets: null,
        agents: { match: "in", names: ["claude_code", "codex"] },
        groups: { match: "in", names: ["finance"] },
        more_than: 20,
        approver: "self",
      }),
    ).toBe(
      "When Claude Code or OpenAI Codex of somebody in finance deletes something, and it is more than 20 in 10 minutes: Pharos asks the person first.",
    );
    expect(
      formSentence({
        ...FORM,
        about: "messages",
        targets: null,
        labels: ["secret"],
        result: "clean",
      }),
    ).toBe(
      "When somebody writes a message to an agent, and it holds passwords or keys: Pharos takes the passwords and keys out.",
    );
    // While somebody fills it in
    expect(formSentence(formOf(draftOf(null)))).toContain("When an agent does something");
  });

  it("cuts a long list", () => {
    expect(either(["a", "b", "c", "d", "e"])).toBe("a, b, c, d or e");
    expect(either(["a", "b", "c", "d", "e", "f"])).toBe("a, b, c, d or 2 more");
    expect(either([])).toBe("");
  });

  it("offers what the contract names", () => {
    const contract = readFileSync("../docs/contracts.md", "utf8");
    for (const one of [...CHOICES.effects, ...CHOICES.labels])
      expect(contract).toContain(`\`${one}\``);
    expect(CHOICES.effects).toHaveLength(10);
    expect(contract).toContain(
      `\`what\` has at most ${LIMITS.what} characters, \`why\` ${LIMITS.why} and \`next\` ${LIMITS.next}`,
    );
    expect(contract).toContain(`at most ${LIMITS.title} characters`);
  });
});

describe("the form", () => {
  it("comes back as it was", () => {
    const full: PolicyForm = {
      ...FORM,
      tools: { match: "in", names: ["github/*"] },
      agents: { match: "not_in", names: ["codex"] },
      groups: { match: "in", names: ["finance", "sales"] },
      more_than: 5,
    };
    expect(formOf(readDraft(typed(full)))).toEqual(full);
    expect(formOf(readDraft(typed(FORM)))).toEqual(FORM);
    expect(wrongWith(full)).toEqual([]);
  });

  it("leaves out what does not belong to it", () => {
    const message = formOf(draftOf({ ...FORM, about: "messages", more_than: 5, result: "block" }));
    expect(message).toMatchObject({
      effects: [],
      targets: null,
      tools: null,
      more_than: null,
      approver: null,
    });
  });

  it("spells a domain in small letters, and nothing else", () => {
    const draft = draftOf(FORM);
    draft.targets = " Files.Example.COM\n\n/home/sam/Pay.csv\nfiles.example.com";
    expect(formOf(draft).targets?.patterns).toEqual(["files.example.com", "/home/sam/Pay.csv"]);
  });

  it.each([
    [{ effects: [] }, "effects"],
    [{ effects: ["fly"] }, "effects"],
    [{ targets: { match: "in", patterns: [] } }, "targets"],
    [{ targets: { match: "in", patterns: ["https://example.com/a"] } }, "targets"],
    [{ groups: { match: "in", names: ["a\u202Eb"] } }, "groups"],
    [{ agents: { match: "in", names: Array.from({ length: 51 }, (_, at) => `a${at}`) } }, "agents"],
    [{ tools: { match: "in", names: ["x".repeat(201)] } }, "tools"],
    [{ more_than: 0 }, "more_than"],
    [{ more_than: 1001 }, "more_than"],
    [{ more_than: Number.NaN }, "more_than"],
    [{ result: "clean", approver: null }, "result"],
    [{ approver: null }, "approver"],
    [{ title: "" }, "title"],
    [{ what: "x".repeat(161) }, "what"],
    [{ why: "x".repeat(171) }, "why"],
    [{ next: "a\u200Bb" }, "next"],
  ] as [Partial<PolicyForm>, string][])("says what is wrong: %o", (more, field) => {
    const wrong = wrongWith({ ...FORM, ...more });
    expect(wrong.map((one) => one.field)).toEqual([field]);
    expect(Object.hasOwn(FIELDS, field)).toBe(true);
  });

  it("says which blank of a template is empty", () => {
    const open = draftOf({ ...FORM, targets: null, labels: [] }, ["targets", "labels", "effects"]);
    expect(open.targets_match).toBe("in"); // it cannot be overlooked
    const wrong = wrongWith(formOf(open), ["targets", "labels", "effects"]);
    expect(wrong.map((one) => one.field)).toEqual(["targets", "labels"]);
    // Also when somebody chooses "Anywhere"
    const anywhere = formOf({ ...open, targets_match: "any", labels: ["secret"] });
    expect(wrongWith(anywhere, ["targets"])[0]?.text).toContain("still empty");
  });
});

describe("saving", () => {
  it("makes a draft from a form, and opens it", async () => {
    answers(201, { change_id: CHANGE });
    await expect(saveChange(null, typed(FORM))).rejects.toThrow(`to /policies/changes/${CHANGE}`);
    expect(asked()).toEqual({
      to: "POST /api/v1/policy-changes",
      body: {
        kind: "set",
        policy_id: null,
        mode: "silent",
        form: FORM,
        cedar: null,
        restore_version: null,
        note: NOTE,
      },
    });
  });

  it("changes the own draft", async () => {
    answers(200, { change_id: CHANGE });
    await expect(saveChange(null, typed(FORM, { change: CHANGE }))).rejects.toThrow("to ");
    expect(asked().to).toBe(`PUT /api/v1/policy-changes/${CHANGE}`);
  });

  it.each([
    [
      { way: "text", cedar: '@id("company.x")\r\nforbid (principal, action, resource);' },
      {
        kind: "set",
        policy_id: "company.x",
        cedar: '@id("company.x")\nforbid (principal, action, resource);',
      },
    ],
    [
      { way: "mode", policy: "base.allow", mode: "enforce" },
      { kind: "set", policy_id: "base.allow", mode: "enforce", cedar: null, form: null },
    ],
    [
      { way: "remove", policy: "base.allow", mode: "enforce" },
      { kind: "remove", policy_id: "base.allow", mode: null },
    ],
    [
      { way: "restore", version: "6", policy: "x" },
      { kind: "restore", policy_id: null, mode: null, restore_version: 6 },
    ],
  ])("sends only what belongs to it: %o", async (values, body) => {
    answers(201, { change_id: "strange" });
    // An ID that is not one never gets into an address.
    await expect(saveChange(null, send({ note: NOTE, ...values }))).rejects.toThrow(
      /to \/policies$/,
    );
    expect(asked().body).toMatchObject(body);
  });

  it.each([
    [{ way: "text", cedar: "" }, "cedar"],
    [{ way: "text", cedar: "forbid (principal, action, resource);" }, "cedar"],
    [{ way: "text", cedar: `@id("a")${"x".repeat(65_536)}` }, "cedar"],
    [{ way: "mode" }, null],
    [{ way: "restore", version: "-1" }, null],
    [{ way: "restore", version: "" }, null],
    [{ way: "everything" }, null],
    [{ way: "mode", policy: "base.allow", note: "short" }, "note"],
    [{ way: "mode", policy: "base.allow", change: "../me" }, null],
  ] as [Record<string, string>, string | null][])(
    "does not leave the dashboard when it is wrong: %o",
    async (values, field) => {
      const saved = await saveChange(null, send({ note: NOTE, ...values }));
      expect(saved.problems.map((one) => one.field)).toEqual([field]);
      expect(api).not.toHaveBeenCalled();
    },
  );

  it("keeps what was typed, and shows the reasons of the check", async () => {
    answers(422, { title: "x", status: 422, problems: ["unknown label <b>", 7, "x".repeat(900)] });
    const saved = await saveChange(null, typed(FORM));
    expect(saved.draft).toEqual({ ...draftOf(FORM) });
    expect(saved.note).toBe(NOTE);
    expect(saved.problems.map((one) => one.text)).toEqual(["unknown label <b>", "x".repeat(600)]);
    for (const status of [403, 404, 409, 422, 429, 500]) {
      answers(status);
      const failed = await saveChange(null, typed(FORM));
      expect(failed.problems).toEqual([{ field: null, text: saveProblem(status) }]);
    }
  });

  it("finds the ID in a text", () => {
    expect(idIn('@id ( "flow.private_data_out" )')).toBe("flow.private_data_out");
    expect(idIn('@id("Not Good")')).toBeNull();
  });
});

describe("a change", () => {
  it("is one sentence", () => {
    const old = policy();
    const name = "the policy “Customer data stays inside”";
    expect(changeSentence(change())).toBe(`Add ${name}, silent at first.`);
    expect(changeSentence(change({ mode: "enforce" }))).toBe(`Add ${name}, and enforce it.`);
    expect(changeSentence(change({ before: [old] }))).toBe(
      "Make the policy “Customer data stays inside” silent.",
    );
    expect(changeSentence(change({ before: [{ ...old, cedar: "other" }] }))).toBe(
      `Change ${name}, and make it silent.`,
    );
    expect(
      changeSentence(
        change({ mode: "enforce", before: [{ ...old, mode: "silent" }], after: [old] }),
      ),
    ).toBe("Enforce the policy “Customer data stays inside”.");
    expect(changeSentence(change({ kind: "remove" }))).toBe(`Remove ${name}.`);
    expect(changeSentence(change({ kind: "restore", restore_version: 6 }))).toBe(
      "Go back to version 6 of the policies.",
    );
    // A list does not say what was there before.
    const { before: _, after: __, ...line } = change({ title: null });
    expect(changeSentence(line)).toBe("Set the policy “company.customer_data”, silent.");
  });

  it("has steps", () => {
    const at = (more: Partial<PolicyChange>) =>
      stagesOf(change(more)).map((one) => `${one.name} ${one.at}`);
    expect(at({})).toEqual(["Draft now", "Tested later", "Waiting later", "Published later"]);
    expect(at({ test: result() })[1]).toBe("Tested now");
    expect(at({ test: result(), status: "waiting" })[2]).toBe("Waiting now");
    expect(at({ kind: "restore", status: "waiting" })[1]).toBe("No test needed done");
    expect(at({ status: "withdrawn" })).toEqual(["Draft done", "Taken back now"]);
    expect(at({ status: "refused", test: result(), sent_at: "2026-12-27T09:15:00Z" })).toEqual([
      "Draft done",
      "Tested done",
      "Waiting done",
      "Refused now",
    ]);
  });

  it("shows only what is different", () => {
    const [one] = differences([policy()], [policy({ result: "block", approver: null })], new Map());
    expect(one?.rows).toEqual([
      { name: "What happens", before: "Asks the security team", after: "Stops it" },
    ]);
    const cedar = "new";
    const [added] = differences([], [policy({ cedar })], new Map([[cedar, FORM]]));
    expect(added?.before).toBeNull();
    expect(added?.rows.find((row) => row.name === "When")?.after).toBe(formSentence(FORM));
    const [gone] = differences([policy({ message: null })], [], new Map());
    expect(gone?.after).toBeNull();
    expect(one?.read).toBe(false);
  });

  it("never hides a change of when a policy fits", () => {
    // Only the text says when a hand-written policy fits, so the reader is sent there.
    const [other] = differences([policy()], [policy({ cedar: "x" })], new Map());
    expect(other).toMatchObject({
      read: true,
      rows: [{ name: "When", before: null, after: null }],
    });
    expect(differences([], [policy()], new Map())[0]?.read).toBe(true);
    // The last entry of a long list
    const places = ["a.com", "b.com", "c.com", "d.com", "e.com"];
    const list = (last: string): PolicyForm => ({
      ...FORM,
      targets: { match: "not_in", patterns: [...places, last] },
    });
    const [long] = differences(
      [policy({ cedar: "old" })],
      [policy({ cedar: "new" })],
      new Map([
        ["old", list("ourcompany.com")],
        ["new", list("*")],
      ]),
    );
    expect(long?.read).toBe(false);
    expect(long?.rows).toHaveLength(1);
    expect(long?.rows[0]?.before).toContain("e.com or ourcompany.com");
    expect(long?.rows[0]?.after).toContain("e.com or *");
  });

  it("shows the difference of the texts", () => {
    const signs = (a: string, b: string) => textDifference(a, b).map((one) => one.sign + one.text);
    expect(signs("a\nb\nc\nd", "a\nx\nc\ny\nd")).toEqual([" a", "-b", "+x", " c", "+y", " d"]);
    expect(signs("", "a\nb\n")).toEqual(["+a", "+b"]);
    expect(signs("a\r\nb", "")).toEqual(["-a", "-b"]);
    expect(signs("a", "a")).toEqual([" a"]);
    expect(signs("a\na", "a")).toEqual([" a", "-a"]);
    // A very long text does not stop the server.
    const many = (letter: string) =>
      Array.from({ length: 5000 }, (_, at) => letter + at).join("\n");
    expect(signs(many("a"), many("b"))).toHaveLength(10_000);
  });
});

describe("a test", () => {
  it("starts with the number", () => {
    expect(testSentence(result())).toBe("This would have changed 23 of 4,310 actions in 14 days.");
    expect(testSentence(result({ changed: 0 }))).toBe(
      "This would have changed none of 4,310 actions in 14 days.",
    );
    expect(testSentence(result({ asked: 0, changed: 0 }))).toBe(
      "No action in 14 days could be tested.",
    );
    expect(testSentence({} as PolicyTest)).toBe("The result of the test could not be read.");
  });

  it("says from what to what", () => {
    const words = (before: string, after: string, count: number) =>
      outcomeWords({ before, after, count });
    expect(words("allow", "block", 12)).toBe("were allowed and would be stopped");
    expect(words("allow", "ask_person", 1)).toBe(
      "was allowed and would need a yes from the person",
    );
    expect(words("ask_others", "ask_others", 2)).toContain("another group");
    expect(words("new_thing", "block", 2)).toBe("new_thing and would be stopped");
  });

  it("says what it cannot say", () => {
    expect(testLimits(result(), 7)).toEqual([
      "A change of who is asked, from one group to another, is not in this number.",
      "Each action is decided by itself. After a stop, the agent could have gone on in another way. Pharos does not guess that.",
    ]);
    const all = testLimits(
      result({ complete: false, unknown: 1, fixed: 3, few_people: true }),
      8,
    ).join("\n");
    for (const words of [
      "did not get to all actions",
      "1 action is not in this number",
      "3 actions are not in this number",
      "Fewer than 5 people",
      "have changed since this test",
    ]) {
      expect(all).toContain(words);
    }
  });

  it("warns about a misspelling only when that can be the reason", () => {
    const none = result({ changed: 0 });
    expect(careWith(change(), none)).toContain("misspelling");
    expect(careWith(change(), result())).toBeNull();
    expect(careWith(change(), result({ changed: 0, asked: 0 }))).toBeNull();
    expect(careWith(change({ kind: "remove" }), none)).toBeNull();
    expect(careWith(change({ kind: "restore" }), none)).toBeNull();
  });

  it("says what silent mode does to a policy that counts now", () => {
    const silent = change({ mode: "silent", before: [policy()] });
    expect(careWith(silent, result())).toContain("stops nothing any more");
    expect(asIfEnforced(silent)).toBe(false);
    expect(asIfEnforced(change({ mode: "silent", before: [] }))).toBe(true);
    expect(asIfEnforced(change({ mode: "silent", before: [policy({ mode: "silent" })] }))).toBe(
      true,
    );
    expect(asIfEnforced(change({ mode: "enforce", before: [] }))).toBe(false);
  });

  it("has words for a silent policy", () => {
    expect(silentWords({ changed: 14, sessions: 9 })).toBe(
      "It would have changed 14 actions in 30 days, in 9 sessions.",
    );
    expect(silentWords({ changed: 0, sessions: 0 })).toBe(
      "It would have changed nothing in 30 days.",
    );
    expect(silentWords({} as { changed: number; sessions: number })).toContain("could not be read");
  });
});

describe("working on a change", () => {
  const work = (values: Record<string, string>) =>
    workOnChange(null, send({ change: CHANGE, ...values }));

  it("tests, sends and takes back", async () => {
    answers(200, result());
    expect(await work({ do: "test", days: "30" })).toMatchObject({ problem: null, days: 30 });
    expect(asked()).toEqual({
      to: `POST /api/v1/policy-changes/${CHANGE}/test`,
      body: { days: 30 },
    });
    answers(200);
    await work({ do: "test", days: "9000" });
    expect(asked(1).body).toEqual({ days: 14 });
    for (const [at, to] of ["send", "withdraw"].entries()) {
      answers(200);
      expect((await work({ do: to })).done).not.toBeNull();
      expect(asked(2 + at).to).toBe(`POST /api/v1/policy-changes/${CHANGE}/${to}`);
    }
  });

  it("publishes what was on the screen", async () => {
    answers(200);
    await work({ do: "published", seen: "7", answer: " " });
    expect(asked()).toEqual({
      to: `POST /api/v1/policy-changes/${CHANGE}/decision`,
      body: { decision: "published", answer: null, seen_version: 7 },
    });
    answers(200);
    await work({ do: "refused", seen: "", answer: "It stops the sales team" });
    expect(asked(1).body).toEqual({
      decision: "refused",
      answer: "It stops the sales team",
      seen_version: null,
    });
    expect(revalidatePath).toHaveBeenCalledTimes(2);
  });

  it("says plainly that the policies have changed", async () => {
    answers(409);
    answers(200, change({ status: "waiting" }));
    const late = await work({ do: "published", seen: "7" });
    expect(late.problem).toContain("Nothing was published.");
    expect(revalidatePath).toHaveBeenCalledWith("/", "layout");
    answers(409);
    answers(200, change({ status: "refused" }));
    const second = await work({ do: "published", seen: "7" });
    expect(second.problem).toContain("Somebody else has already decided");
  });

  it.each([
    [{ do: "delete" }, "Press one of the buttons."],
    [{ do: "refused", seen: "7", answer: "no" }, "Write 10 to 500 letters."],
    [{ do: "published", seen: "7", answer: "x".repeat(501) }, "Write at most 500 letters."],
    [{ do: "published", seen: "newest" }, deedProblem("published", 422)],
    [{ do: "send", change: "../x" }, deedProblem("send", 404)],
  ])("is not sent when it is wrong: %o", async (values, words) => {
    expect((await work(values as Record<string, string>)).problem).toBe(words);
    expect(api).not.toHaveBeenCalled();
  });

  it("keeps the answer when it did not count", async () => {
    for (const status of [403, 404, 422, 500]) {
      answers(status);
      const sent = await work({ do: "refused", seen: "7", answer: "It stops the sales team" });
      expect(sent).toMatchObject({
        done: null,
        problem: deedProblem("refused", status),
        answer: "It stops the sales team",
      });
    }
    answers(429);
    expect((await work({ do: "test" })).problem).toContain("Another test is running.");
  });
});

it("counts what waits, and says none when nobody knows it", async () => {
  answers(200, { waiting: 2 });
  expect(await countChanges()).toBe(2);
  answers(500);
  expect(await countChanges()).toBe(0);
});

it("does not take problems from another answer", async () => {
  answers(403, { problems: ["x"] });
  expect(await getTemplates()).toEqual({ ok: false, status: 403 });
});
