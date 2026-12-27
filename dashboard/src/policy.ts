/** The words about policies: what they do, how a change stands, and what a test says. */

import type {
  ChangeSummary,
  Match,
  PolicyChange,
  PolicyForm,
  PolicyTest,
  ShownPolicy,
  SilentPolicy,
} from "./server/api";
import { hasHidden } from "./text";
import { agentName, count, EFFECT_NAMES, groupName, labelName, type State } from "./words";

const known = <T>(words: Record<string, T>, id: string | null | undefined): T | undefined =>
  id && Object.hasOwn(words, id) ? words[id] : undefined;

/** A list from the server. When it is missing, it is empty. */
export const listOf = <T>(value: T[] | null | undefined): T[] =>
  Array.isArray(value) ? value : [];

/** Names in a row, such as "a, b or c". Many are cut. */
export function either(names: string[], most = 4): string {
  const shown = names.length > most + 1 ? names.slice(0, most) : names;
  if (shown.length < names.length) return `${shown.join(", ")} or ${names.length - most} more`;
  return shown.length < 2 ? shown.join("") : `${shown.slice(0, -1).join(", ")} or ${shown.at(-1)}`;
}

/** Who has to say yes, inside of a sentence. */
const whoAgrees = (approver: string | null): string =>
  approver === "self"
    ? "the person"
    : approver === null || approver === "security"
      ? "the security team"
      : `the group ${groupName(approver)}`;

type Outcome = Pick<ShownPolicy, "result" | "approver">;

/** What happens when a policy fits. */
export function happens({ result, approver }: Outcome): { words: string; state: State } {
  switch (result) {
    case "block":
      return { words: "Stops it", state: "stopped" };
    case "ask":
      return { words: `Asks ${whoAgrees(approver)}`, state: "asked" };
    case "clean":
      return { words: "Cleans it", state: "asked" };
    case "notice":
      return { words: "Allows it, with a message", state: "confirmed" };
    case "allow":
      return { words: "Allows it", state: "confirmed" };
    default:
      return { words: "Pharos does not know what it does", state: "quiet" };
  }
}

/** The same for a silent policy, which only would do it. */
export const wouldHappen = (one: Outcome): string =>
  happens(one).words.replace(
    /^([A-Z])([a-z]+)s\b/,
    (_, first: string, rest: string) => `Would ${first.toLowerCase()}${rest}`,
  );

export const modeName = (mode: string | null): string =>
  mode === "silent" ? "Silent" : mode === "enforce" ? "Enforced" : (mode ?? "Not known");

/** What an agent does, after its name. */
const DOES: Record<string, string> = {
  read: "reads something",
  fetch_external: "gets something from outside",
  write: "changes something",
  delete: "deletes something",
  execute: "runs a program that Pharos cannot see into",
  send_external: "sends data outside the company",
  install_package: "installs a package",
  change_permissions: "changes who may use something",
  change_persistence: "makes something start by itself",
  spend: "pays",
};

/** The whole form as one sentence. Parts that are not filled in are left out. */
export function formSentence(form: PolicyForm, most?: number): string {
  const names = (all: string[]) => either(all, most);
  const { about, effects, labels, targets, tools, agents, groups, more_than, result } = form;
  const agent = !agents?.names.length
    ? "an agent"
    : agents.match === "in"
      ? names(agents.names.map(agentName))
      : `an agent other than ${names(agents.names.map(agentName))}`;
  const inside = groups?.names.length
    ? groups.match === "in"
      ? ` in ${names(groups.names)}`
      : ` who is not in ${names(groups.names)}`
    : "";
  const whose = inside ? ` of somebody${inside}` : "";
  const parts = [
    about === "messages"
      ? `When somebody${inside} writes a message to ${agent}`
      : about === "answers"
        ? `When a tool sends an answer to ${agent}${whose}`
        : `When ${agent}${whose} ${
            either(
              effects.map((one) => known(DOES, one) ?? one),
              10,
            ) || "does something"
          }`,
  ];
  if (tools?.names.length) {
    parts.push(`the tool is ${tools.match === "in" ? "" : "not "}${names(tools.names)}`);
  }
  if (targets?.patterns.length) {
    parts.push(`the target is ${targets.match === "in" ? "" : "not "}${names(targets.patterns)}`);
  }
  if (more_than) parts.push(`it is more than ${more_than.toLocaleString("en")} in 10 minutes`);
  if (labels.length > 0) {
    const kinds = names(labels.map((one) => labelName(one).toLowerCase()));
    parts.push(about === "actions" ? `the task has used ${kinds}` : `it holds ${kinds}`);
  }
  const then =
    result === "block"
      ? "Pharos stops it"
      : result === "clean"
        ? "Pharos takes the passwords and keys out"
        : `Pharos asks ${whoAgrees(form.approver)} first`;
  return `${parts.join(", and ")}: ${then}.`;
}

// The form while somebody fills it in

type Choice = "any" | Match;

/** What is in the fields. Lists that people type have one entry on each line. */
export interface Draft {
  about: PolicyForm["about"];
  effects: string[];
  labels: string[];
  targets_match: Choice;
  targets: string;
  tools_match: Choice;
  tools: string;
  agents_match: Choice;
  agents: string[];
  agents_more: string;
  groups_match: Choice;
  groups: string[];
  groups_more: string;
  more_than: string;
  result: PolicyForm["result"];
  approver: string;
  title: string;
  what: string;
  why: string;
  next: string;
}

export const LIMITS = { title: 100, what: 160, why: 170, next: 168 } as const;
const ABOUT = ["actions", "messages", "answers"] as const;
const RESULTS = ["block", "ask", "clean"] as const;

/** The names of the fields, as they stand in the form. */
export const FIELDS: Record<string, string> = {
  effects: "What the agent does",
  labels: "With which data",
  targets: "To where",
  tools: "Which tools",
  agents: "Which agents",
  groups: "Whose agents",
  more_than: "How many",
  result: "What happens",
  approver: "Who is asked",
  title: "Title",
  what: "What happened",
  why: "Why",
  next: "What to do next",
  cedar: "The policy in Cedar",
  note: "Why you want this",
};

/** Fill the fields. A blank of a template is open, so that it cannot be overlooked. */
export function draftOf(form: PolicyForm | null, blanks: string[] = []): Draft {
  const choice = (name: string, value: { match: Match } | null | undefined): Choice =>
    value?.match ?? (blanks.includes(name) ? "in" : "any");
  return {
    about: form?.about ?? "actions",
    effects: listOf(form?.effects),
    labels: listOf(form?.labels),
    targets_match: choice("targets", form?.targets),
    targets: listOf(form?.targets?.patterns).join("\n"),
    tools_match: choice("tools", form?.tools),
    tools: listOf(form?.tools?.names).join("\n"),
    agents_match: choice("agents", form?.agents),
    agents: listOf(form?.agents?.names),
    agents_more: "",
    groups_match: choice("groups", form?.groups),
    groups: listOf(form?.groups?.names),
    groups_more: "",
    more_than: form?.more_than ? String(form.more_than) : "",
    result: form?.result ?? "ask",
    approver: form?.approver ?? (form?.result === "ask" ? "" : "security"),
    title: form?.title ?? "",
    what: form?.what ?? "",
    why: form?.why ?? "",
    next: form?.next ?? "",
  };
}

/** Read the fields from what a browser sent. */
export function readDraft(sent: FormData): Draft {
  const text = (name: string) => {
    const value = sent.get(name);
    return typeof value === "string" ? value.replaceAll("\r\n", "\n") : "";
  };
  const many = (name: string) =>
    sent.getAll(name).filter((one): one is string => typeof one === "string");
  const pick = <T extends string>(name: string, from: readonly T[], otherwise: T): T =>
    from.find((one) => one === text(name)) ?? otherwise;
  const choice = (name: string) => pick(`${name}_match`, ["any", "in", "not_in"], "any");
  return {
    about: pick("about", ABOUT, "actions"),
    effects: many("effects"),
    labels: many("labels"),
    targets_match: choice("targets"),
    targets: text("targets"),
    tools_match: choice("tools"),
    tools: text("tools"),
    agents_match: choice("agents"),
    agents: many("agents"),
    agents_more: text("agents_more"),
    groups_match: choice("groups"),
    groups: many("groups"),
    groups_more: text("groups_more"),
    more_than: text("more_than"),
    result: pick("result", RESULTS, "ask"),
    approver: text("approver"),
    title: text("title"),
    what: text("what"),
    why: text("why"),
    next: text("next"),
  };
}

export interface Wrong {
  /** The field that it is about, or null */
  field: string | null;
  text: string;
}

const lines = (text: string) => text.split("\n").map((one) => one.trim());
const unique = (all: string[]) => [...new Set(all.filter(Boolean))];
const oneLine = (text: string) => text.trim().replace(/\s+/g, " ");
/** Domains reach the policies in small letters. Paths stay as they were typed. */
const spelled = (target: string) =>
  /^[*a-z0-9.-]+\.[*a-z0-9-]+$/i.test(target) ? target.toLowerCase() : target;

/** Turn the fields into the form that the server takes, and say what is wrong with them. */
export function formOf(draft: Draft): PolicyForm {
  const { about, result } = draft;
  const actions = about === "actions";
  const names = (match: Choice, all: string[]) =>
    match === "any" ? null : { match, names: unique(all) };
  const patterns = unique(lines(draft.targets).map(spelled));
  return {
    about,
    effects: actions ? unique(draft.effects) : [],
    labels: unique(draft.labels),
    targets:
      actions && draft.targets_match !== "any" ? { match: draft.targets_match, patterns } : null,
    tools: about === "messages" ? null : names(draft.tools_match, lines(draft.tools)),
    agents: names(draft.agents_match, [...draft.agents, ...lines(draft.agents_more)]),
    groups: names(draft.groups_match, [...draft.groups, ...lines(draft.groups_more)]),
    more_than: actions && draft.more_than.trim() ? Number(draft.more_than) : null,
    result,
    approver: result === "ask" ? draft.approver.trim() || null : null,
    title: oneLine(draft.title),
    what: oneLine(draft.what),
    why: oneLine(draft.why),
    next: oneLine(draft.next),
  };
}

/** What has to be changed before the server gets the form. It checks everything again. */
export function wrongWith(form: PolicyForm, blanks: string[] = []): Wrong[] {
  const wrong: Wrong[] = [];
  const say = (field: string, text: string) => {
    if (!wrong.some((one) => one.field === field)) wrong.push({ field, text });
  };
  if (form.about === "actions") {
    if (form.effects.length === 0) say("effects", "Choose at least one thing that the agent does.");
    if (form.effects.some((one) => !known(DOES, one))) {
      say("effects", "Pharos does not know one of the things that the agent does.");
    }
  }
  const lists = [
    ["groups", form.groups?.names, "one group"],
    ["agents", form.agents?.names, "one agent"],
    ["tools", form.tools?.names, "one tool"],
    ["targets", form.targets?.patterns, "one place"],
  ] as const;
  for (const [field, all, least] of lists) {
    if (!all) continue;
    if (all.length === 0) say(field, `Name at least ${least}, or choose the first answer.`);
    if (all.length > 50) say(field, "Write at most 50 entries.");
    if (all.some((one) => [...one].length > 200)) say(field, "An entry has at most 200 letters.");
    if (all.some(hasHidden)) say(field, "An entry holds letters that nobody can see.");
  }
  if (form.targets?.patterns.some((one) => /^https?:/i.test(one))) {
    say("targets", "Write a website without https:// and without a path, such as *.example.com.");
  }
  const { more_than } = form;
  if (more_than !== null && !(Number.isInteger(more_than) && more_than > 0 && more_than <= 1000)) {
    say("more_than", "Write a whole number from 1 to 1000, or nothing.");
  }
  if (form.result === "clean" && form.about === "actions") {
    say("result", "Only a message or an answer can be cleaned. Choose something else.");
  }
  if (form.result === "clean" && String(form.labels) !== "secret") {
    say("result", "Pharos can only clean passwords and keys. Choose only these as the data.");
  }
  if (form.result === "ask" && !form.approver) say("approver", "Choose who is asked.");
  for (const [field, most] of Object.entries(LIMITS)) {
    const text = form[field as keyof typeof LIMITS];
    if (hasHidden(text)) say(field, "It holds letters that nobody can see. Type it again.");
    const letters = [...text].length;
    if (letters === 0) say(field, "Write something here. The person reads it.");
    if (letters > most) say(field, `Write at most ${most} letters.`);
  }
  // The blanks of a template that nobody has filled in
  const empty: Record<string, boolean> = {
    labels: form.labels.length === 0,
    more_than: more_than === null,
    ...Object.fromEntries(lists.map(([field, all]) => [field, !all?.length])),
  };
  for (const field of blanks) {
    if (known(empty, field))
      say(field, "This is still empty. Fill it in, so that the policy fits your company.");
  }
  return wrong;
}

/** The ID that a Cedar text has. */
export const idIn = (cedar: string): string | null =>
  /@id\s*\(\s*"([a-z0-9_.]{1,128})"\s*\)/.exec(cedar)?.[1] ?? null;

/** The kinds that a form can choose from. */
export const CHOICES = {
  effects: Object.keys(EFFECT_NAMES).filter((one) => known(DOES, one)),
  labels: ["confidential", "personal_data", "secret", "untrusted_content"],
};

// Changes

const quoted = (title: string | null, id: string | null) => `“${title || id || "without a name"}”`;

/** What a change does, in one sentence. A list does not know what was there before. */
export function changeSentence(
  change: ChangeSummary & Partial<Pick<PolicyChange, "before" | "after">>,
): string {
  const { kind, mode } = change;
  const name = `the policy ${quoted(change.title, change.policy_id)}`;
  if (kind === "restore") {
    return change.restore_version === null
      ? "Go back to an older set of policies."
      : `Go back to version ${change.restore_version} of the policies.`;
  }
  if (kind === "remove") return `Remove ${name}.`;
  if (kind !== "set") return `Change ${name}.`;
  const { before, after } = change;
  if (!before || !after) {
    return `Set ${name}, ${mode === "silent" ? "silent" : "enforced"}.`;
  }
  const [old, now] = [before[0], after[0]];
  if (!old) return `Add ${name}, ${mode === "silent" ? "silent at first" : "and enforce it"}.`;
  const moved = now && old.mode !== now.mode;
  if (moved && old.cedar === now.cedar) {
    return mode === "silent" ? `Make ${name} silent.` : `Enforce ${name}.`;
  }
  return moved
    ? `Change ${name}, and ${mode === "silent" ? "make it silent" : "enforce it"}.`
    : `Change ${name}.`;
}

export const STATUS: Record<string, { word: string; state: State }> = {
  draft: { word: "Draft", state: "quiet" },
  waiting: { word: "Waiting", state: "asked" },
  withdrawn: { word: "Taken back", state: "quiet" },
  refused: { word: "Refused", state: "stopped" },
  published: { word: "Published", state: "confirmed" },
};
export const statusOf = (status: string): { word: string; state: State } =>
  known(STATUS, status) ?? { word: status || "Not known", state: "quiet" };

export interface Stage {
  name: string;
  at: "done" | "now" | "later";
}

/** The steps of a change, up to where it is. */
export function stagesOf(
  change: Pick<PolicyChange, "status" | "test" | "sent_at" | "kind">,
): Stage[] {
  const { status, test, sent_at, kind } = change;
  const tested = test ? "Tested" : kind === "restore" ? "No test needed" : "Tested";
  if (status === "withdrawn" || status === "refused") {
    return [
      { name: "Draft", at: "done" },
      ...(test ? [{ name: "Tested", at: "done" as const }] : []),
      ...(sent_at ? [{ name: "Waiting", at: "done" as const }] : []),
      { name: statusOf(status).word, at: "now" },
    ];
  }
  const now = status === "published" ? 3 : status === "waiting" ? 2 : test ? 1 : 0;
  return ["Draft", tested, "Waiting", "Published"].map((name, at) => ({
    name,
    at: at < now ? "done" : at === now ? "now" : "later",
  }));
}

export interface Difference {
  id: string;
  title: string;
  before: ShownPolicy | null;
  after: ShownPolicy | null;
  /** Only what differs. Null when it is not there on this side */
  rows: { name: string; before: string | null; after: string | null }[];
  /** The text is another one, and the rows cannot say everything about it */
  read: boolean;
}

/** What a change does to each policy, in words. `forms` knows the forms by their text. */
export function differences(
  before: ShownPolicy[],
  after: ShownPolicy[],
  forms: Map<string, PolicyForm>,
): Difference[] {
  const words = (one: ShownPolicy): [string, string | null][] => {
    const form = forms.get(one.cedar);
    const { message } = one;
    return [
      ["Title", one.title],
      // Nothing is cut here, otherwise a change at the end of a long list would not be seen.
      ["When", form ? formSentence(form, Number.POSITIVE_INFINITY) : null],
      ["What happens", happens(one).words],
      ["How it counts", modeName(one.mode)],
      [
        "What the person reads",
        message && [message.what, message.why, message.next].filter(Boolean).join(" "),
      ],
    ];
  };
  const ids = [...new Set([...before, ...after].map((one) => one.id))];
  return ids.map((id) => {
    const old = before.find((one) => one.id === id) ?? null;
    const now = after.find((one) => one.id === id) ?? null;
    const [left, right] = [old && words(old), now && words(now)];
    const rows = (left ?? right ?? []).map(([name], at) => ({
      name,
      before: left?.[at]?.[1] ?? null,
      after: right?.[at]?.[1] ?? null,
    }));
    // Without a form, only the text says when a policy fits.
    const read =
      old?.cedar !== now?.cedar && [old, now].some((one) => one && !forms.has(one.cedar));
    return {
      id,
      title: (now ?? old)?.title || id,
      before: old,
      after: now,
      rows: rows.filter((row) => row.before !== row.after || (read && row.name === "When")),
      read,
    };
  });
}

export interface TextLine {
  sign: "+" | "-" | " ";
  text: string;
}

const MOST_CELLS = 1_000_000; // of the table below. A larger text is shown as old and new

/** The difference between two texts, line by line. */
export function textDifference(before: string, after: string): TextLine[] {
  const split = (text: string) => (text ? text.replaceAll("\r\n", "\n").trimEnd().split("\n") : []);
  const [old, now] = [split(before), split(after)];
  let start = 0;
  while (start < old.length && start < now.length && old[start] === now[start]) start++;
  let end = 0;
  const shorter = Math.min(old.length, now.length) - start;
  while (end < shorter && old.at(-1 - end) === now.at(-1 - end)) end++;
  const line = (sign: TextLine["sign"]) => (text: string) => ({ sign, text });
  const [a, b] = [old.slice(start, old.length - end), now.slice(start, now.length - end)];
  const middle: TextLine[] = [];
  if (a.length * b.length > MOST_CELLS) middle.push(...a.map(line("-")), ...b.map(line("+")));
  else {
    // The longest row of equal lines from each place on
    const same = Array.from({ length: a.length + 1 }, () => new Uint32Array(b.length + 1));
    const at = (i: number, j: number) => same[i]?.[j] ?? 0;
    for (let i = a.length - 1; i >= 0; i--) {
      for (let j = b.length - 1; j >= 0; j--) {
        const row = same[i] as Uint32Array;
        row[j] = a[i] === b[j] ? at(i + 1, j + 1) + 1 : Math.max(at(i + 1, j), at(i, j + 1));
      }
    }
    let [i, j] = [0, 0];
    while (i < a.length || j < b.length) {
      if (i < a.length && j < b.length && a[i] === b[j]) {
        middle.push({ sign: " ", text: a[i] ?? "" });
        i++;
        j++;
      } else if (j >= b.length || (i < a.length && at(i + 1, j) >= at(i, j + 1))) {
        middle.push({ sign: "-", text: a[i++] ?? "" });
      } else middle.push({ sign: "+", text: b[j++] ?? "" });
    }
  }
  return [
    ...old.slice(0, start).map(line(" ")),
    ...middle,
    ...(end > 0 ? old.slice(-end).map(line(" ")) : []),
  ];
}

// Tests

const number = (value: unknown): value is number =>
  typeof value === "number" && Number.isFinite(value);

export function testSentence(test: PolicyTest): string {
  const { asked, changed, days } = test;
  if (!number(asked) || !number(changed)) return "The result of the test could not be read.";
  const time = `in ${count(days, "day")}`;
  if (asked === 0) return `No action ${time} could be tested.`;
  if (changed === 0) return `This would have changed none of ${count(asked, "action")} ${time}.`;
  return `This would have changed ${changed.toLocaleString("en")} of ${count(asked, "action")} ${time}.`;
}

const WAS: Record<string, [one: string, many: string]> = {
  allow: ["was allowed", "were allowed"],
  clean: ["was cleaned", "were cleaned"],
  ask_person: ["needed a yes from the person", "needed a yes from the person"],
  ask_others: ["needed a yes from a group", "needed a yes from a group"],
  block: ["was stopped", "were stopped"],
};
const WOULD: Record<string, string> = {
  allow: "would be allowed",
  clean: "would be cleaned",
  ask_person: "would need a yes from the person",
  ask_others: "would need a yes from a group",
  block: "would be stopped",
};

/** From what to what, after the number. */
export function outcomeWords(one: { before: string; after: string; count: number }): string {
  const was = known(WAS, one.before)?.[one.count === 1 ? 0 : 1] ?? one.before;
  if (one.before === one.after && one.before === "ask_others") {
    return `${was} and would need one from another group`;
  }
  return `${was} and ${known(WOULD, one.after) ?? one.after}`;
}

/** What the test cannot say. The first ones matter most. */
export function testLimits(test: PolicyTest, now: number | null): string[] {
  const many = (value: number, rest: string) =>
    `${count(value, "action")} ${value === 1 ? "is" : "are"} not in this number, because ${rest}`;
  return [
    test.complete === false &&
      "The test did not get to all actions of this time. It took the newest ones, so the real number can be higher.",
    number(test.unknown) &&
      test.unknown > 0 &&
      many(test.unknown, "the computers did not record enough to decide again."),
    number(test.fixed) &&
      test.fixed > 0 &&
      many(
        test.fixed,
        "no policy can change them. Pharos protected itself, or the security team had stopped them.",
      ),
    test.few_people &&
      "Fewer than 5 people did this, so only the totals are here. Otherwise it would say what somebody did.",
    test.bundle_version !== now &&
      now !== null &&
      "The policies have changed since this test. Test it again to be sure.",
    "A change of who is asked, from one group to another, is not in this number.",
    "Each action is decided by itself. After a stop, the agent could have gone on in another way. Pharos does not guess that.",
  ].filter((one): one is string => typeof one === "string");
}

/** The policy counts now, and with this change it would stop nothing any more. */
const goesSilent = (change: Pick<PolicyChange, "mode" | "before">): boolean =>
  change.mode === "silent" && listOf(change.before)[0]?.mode === "enforce";

/** A silent policy is tested as if it was enforced, but not when it is enforced now. */
export const asIfEnforced = (change: Pick<PolicyChange, "mode" | "before">): boolean =>
  change.mode === "silent" && !goesSilent(change);

/** What to think about before the number of a test is used, or null. */
export function careWith(
  change: Pick<PolicyChange, "kind" | "mode" | "before">,
  test: PolicyTest,
): string | null {
  if (change.kind !== "set") return null;
  if (goesSilent(change)) {
    return "This policy counts now. With this change it stops nothing any more, it only writes down what it would have done.";
  }
  if (test.changed !== 0 || !test.asked) return null;
  return "Nothing changed at all. Maybe nothing like this happened. But the policy may also hold a misspelling, such as a wrong website or name. Pharos cannot notice that, so read it again.";
}

export function silentWords(one: Pick<SilentPolicy, "changed" | "sessions">, days = 30): string {
  if (!number(one.changed)) return "The numbers could not be read.";
  const time = `in ${days} days`;
  if (one.changed === 0) return `It would have changed nothing ${time}.`;
  const inside = number(one.sessions) ? `, in ${count(one.sessions, "session")}` : "";
  return `It would have changed ${count(one.changed, "action")} ${time}${inside}.`;
}

// Problems

const AWAY = "The server does not answer, so nothing may have changed. Try again in a minute.";
const GONE = "This change is not there for you any more.";

/** Why a draft was not saved. */
export function saveProblem(status: number): string {
  switch (status) {
    case 403:
      return "You may not make changes of policies. Nothing was saved.";
    case 404:
      return "This draft or this policy is not there any more. Nothing was saved.";
    case 409:
      return "The policies have changed, or this is not a draft any more. Nothing was saved. Copy what you typed and start again from the list of policies.";
    case 422:
      return "The server did not take this. Look at each part again.";
    case 429:
      return "You have 20 drafts already. Take one back first.";
    default:
      return "The server does not answer, so this may not be saved. Look at the list of changes before you try again.";
  }
}

export type Deed = "test" | "send" | "withdraw" | "published" | "refused";
export const isDeed = (value: string): value is Deed =>
  ["test", "send", "withdraw", "published", "refused"].includes(value);

/** Why something did not happen to a change. */
export function deedProblem(deed: Deed, status: number): string {
  if (status === 404) return GONE;
  if (deed === "test") {
    if (status === 409) return "This change cannot be tested any more. This is how it stands now.";
    if (status === 422) {
      return "This cannot be tested, because the policy names one person. So it cannot be published here. An operator can change such a policy, or two people can go back to an older version.";
    }
    if (status === 429) return "Another test is running. Try again in a minute.";
    if (status === 403) return "You may not test this change.";
    return "The test did not come to an end. Try it with fewer days, or again in a minute.";
  }
  if (status === 403) {
    return deed === "send" || deed === "withdraw"
      ? "Only the person who made this change can do that."
      : "You cannot decide about this change. Somebody else has to.";
  }
  if (status === 409) {
    if (deed === "send") {
      return "It was not sent. Either it needs a new test, or the policies have changed. This is how it stands now.";
    }
    if (deed === "withdraw") return "It was already decided. This is how it stands now.";
    return "The policies have changed since you opened this page. Nothing was published. Look at the new state below, then decide again.";
  }
  if (status === 422) return "The server did not take this. Look at your answer again.";
  return AWAY;
}
