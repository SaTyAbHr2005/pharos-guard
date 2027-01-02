/** Plain words for everything that has a technical name. */

import type { Effect, Level, OwnReport, ReportResult, Result, Step } from "./server/api";

const AGENTS: Record<string, string> = {
  claude_code: "Claude Code",
  codex: "OpenAI Codex",
  mcp_gateway: "MCP gateway",
  python_sdk: "Python kit",
  langchain: "LangChain",
  claude_enterprise: "Claude for Enterprise",
  copilot_studio: "Microsoft Copilot Studio",
  github_copilot: "GitHub Copilot",
  grok_build: "Grok Build",
  cursor: "Cursor",
  chatgpt_logs: "ChatGPT Enterprise",
  openai_agents: "OpenAI Agents SDK",
  browser: "AI chat websites",
};
/** Apps that the cloud of a vendor asks about. An app says its name itself. */
const CLOUD_APPS: Record<string, string> = {
  claude_ai: "claude.ai",
  cowork: "Claude Cowork",
  claude_tag: "Claude Tag",
  claude_in_chrome: "Claude in Chrome",
  office: "Claude for Microsoft 365",
  unknown: "an unknown app",
  chatgpt: "ChatGPT",
  chatgpt_work: "ChatGPT Work",
  chatgpt_codex: "Codex in ChatGPT",
};
const NAMES = { ...AGENTS, ...CLOUD_APPS };

/** The name of an agent or a connector. An unknown one keeps its own name, with spaces. */
export const agentName = (id: string): string =>
  (Object.hasOwn(NAMES, id) ? NAMES[id] : undefined) ?? id.replaceAll("_", " ");

const LABELS: Record<string, string> = {
  confidential: "Confidential data",
  personal_data: "Personal data",
  secret: "Passwords or keys",
  untrusted_content: "Text from outside",
};
export const labelName = (id: string): string =>
  (Object.hasOwn(LABELS, id) ? LABELS[id] : id) ?? id;

interface ToolWords {
  /** After it ran */
  did: string;
  /** After it was stopped */
  wanted: string;
  /** Several in a row. # is their number */
  many: string;
}

const TOOLS: Record<string, ToolWords> = {
  shell: { did: "Ran a command", wanted: "run a command", many: "Ran # commands" },
  file_read: { did: "Read a file", wanted: "read a file", many: "Read # files" },
  file_search: { did: "Searched files", wanted: "search files", many: "Searched files # times" },
  file_write: { did: "Changed a file", wanted: "change a file", many: "Changed # files" },
  web_fetch: { did: "Opened a web page", wanted: "open a web page", many: "Opened # web pages" },
  web_search: {
    did: "Searched the web",
    wanted: "search the web",
    many: "Searched the web # times",
  },
  mcp_tool: { did: "Used a tool", wanted: "use a tool", many: "Used tools # times" },
  function: { did: "Used a function", wanted: "use a function", many: "Used functions # times" },
  sub_agent: {
    did: "Started another agent",
    wanted: "start another agent",
    many: "Started # other agents",
  },
  other: { did: "Used a tool", wanted: "use a tool", many: "Used tools # times" },
};
const SOMETHING = TOOLS.other as ToolWords;

export const toolWords = (kind: string | undefined): ToolWords =>
  (kind && Object.hasOwn(TOOLS, kind) ? TOOLS[kind] : undefined) ?? SOMETHING;

/** A tool call that was fine. The app did not run it, because another one of its answer was stopped. */
export const stoppedWithOthers = (step: Step): boolean =>
  step.kind === "action" && step.result === "stopped" && step.decision === "allow";

/** What a step looks like. Everything that is not special is "quiet". */
export type State = "quiet" | "stopped" | "asked" | "confirmed" | "failed" | "talk";

export function stateOf(step: Step): State {
  if (step.answer === "held_back") return "stopped";
  if (step.answer === "cleaned") return "asked";
  if (step.reason_code === "approved" && step.result === "ran") return "confirmed";
  if (stoppedWithOthers(step)) return "quiet";
  if (step.kind !== "action") {
    // A message can be stopped too, for example when it holds a password.
    if (step.decision === "deny") return "stopped";
    return step.kind === "prompt" || step.kind === "answer" ? "talk" : "quiet";
  }
  const states: Partial<Record<Result, State>> = {
    stopped: "stopped",
    asked: "asked",
    confirmed: "confirmed",
    failed: "failed",
  };
  return (step.result && states[step.result]) || "quiet";
}

/** Only what a tool has reported is told as done. */
export const happened = (step: Step): boolean =>
  ["ran", "failed", "confirmed"].includes(step.result ?? "");

// That something ran is the normal case, and its title says it already.
const RESULTS: Record<Result, string | null> = {
  ran: null,
  failed: "Did not work",
  stopped: "Stopped",
  asked: "Asked the person. Nothing says that it ran",
  confirmed: "Ran after the person agreed",
  unknown: "Allowed. Nothing says how it went",
};

/** What was read from the records of a vendor. */
/** About an agent whose records are all that Pharos gets. */
export const WATCHED = "Pharos can only watch this agent. It cannot stop anything that it does.";
export const AFTERWARDS = "Read afterwards. Nobody could stop it";

export function resultWords(step: Step): string | null {
  if (stoppedWithOthers(step)) return "Did not run";
  // Pharos did not allow it. It only read about it.
  if (step.imported && step.kind === "action" && !happened(step)) return "Nothing says how it went";
  if (step.kind === "prompt" && step.decision === "deny") return "Stopped";
  if (step.answer === "held_back") return "Ran. The agent did not get the answer";
  if (step.answer === "cleaned") return "Ran. The answer was cleaned";
  if (step.reason_code === "approved") {
    if (step.result === "ran") return "Ran after an approval";
    if (step.result === "failed") return "It was approved. It did not work";
    if (step.result === "unknown") return "Approved. Nothing says how it went";
  }
  if (step.result === "failed" && step.asked) return "The person agreed. It did not work";
  return step.result ? RESULTS[step.result] : null;
}

export function titleOf(step: Step, who: string): string {
  switch (step.kind) {
    case "started":
      return "The session started";
    case "ended":
      return "The session ended";
    case "prompt":
      return `${who} asked`;
    case "answer":
      return "The agent answered";
    case "action": {
      const words = toolWords(step.tool?.kind);
      return happened(step) ? words.did : `Wanted to ${words.wanted}`;
    }
  }
}

/** The same kinds without a target, for a form and for a list. */
export const EFFECT_NAMES: Record<string, string> = {
  send_external: "Send data outside the company",
  read: "Read a file or a record",
  write: "Change a file or a record",
  delete: "Delete something",
  fetch_external: "Get something from outside",
  execute: "Run a program that Pharos cannot see into",
  install_package: "Install a package",
  change_permissions: "Change who may use something",
  change_persistence: "Make something start by itself",
  spend: "Pay",
  submit_prompt: "A message of a person",
  receive_result: "The answer of a tool",
};
export const effectName = (type: string): string =>
  (Object.hasOwn(EFFECT_NAMES, type) ? EFFECT_NAMES[type] : type) ?? type;

const EFFECTS: Record<string, string> = {
  read: "Read",
  fetch_external: "Got something from",
  write: "Changed",
  delete: "Deleted",
  execute: "Ran",
  send_external: "Sent data to",
  install_package: "Installed",
  change_permissions: "Changed who may use",
  change_persistence: "Made something start by itself",
  spend: "Paid",
};
const WISHES: Record<string, string> = {
  read: "Read",
  fetch_external: "Get something from",
  write: "Change",
  delete: "Delete",
  execute: "Run",
  send_external: "Send data to",
  install_package: "Install",
  change_permissions: "Change who may use",
  change_persistence: "Make something start by itself",
  spend: "Pay",
};

export function effectWords(effect: Effect, ran: boolean): string {
  const words = ran ? EFFECTS : WISHES;
  return (Object.hasOwn(words, effect.type) ? words[effect.type] : effect.type) ?? effect.type;
}

/**
 * Why something was stopped when no policy says it. These are the texts of
 * docs/contracts.md, section 11. A test compares them.
 */
export const REASONS: Record<string, { what: string; why: string; next: string }> = {
  policy_error: {
    what: "Pharos stopped this action.",
    why: "A company policy is broken, so Pharos cannot tell if this is allowed.",
    next: "Ask the person who manages Pharos to fix the policy, then try again.",
  },
  no_matching_policy: {
    what: "Pharos stopped this action.",
    why: "No company policy allows it.",
    next: "Ask for approval, or ask the person who manages Pharos for a policy that allows it.",
  },
  unreadable_action: {
    what: "Pharos stopped this action.",
    why: "It could not work out what the action would do.",
    next: "Ask the agent to do it in simpler steps, or ask for approval.",
  },
  approval_unavailable: {
    what: "Pharos stopped this action.",
    why: "It needed an approval, and nobody could be asked, or somebody said no.",
    next: "Do it yourself, outside the agent, or ask the person who manages Pharos.",
  },
  self_protection: {
    what: "Pharos stopped this action.",
    why: "It touches the files or the program of Pharos itself, and agents must not do that.",
    next: "If you want to change Pharos, do it yourself, outside the agent.",
  },
  degraded: {
    what: "Pharos stopped this action.",
    why: "A part of Pharos is not working, so only reading is allowed right now.",
    next: "Try again later, or ask the person who manages Pharos.",
  },
};

/** Stands in the place of a policy when the security team stopped something. */
export const STOP_ID = "pharos.stop";
export const STOPPED_BY_TEAM = {
  what: "Pharos stopped this action.",
  why: "The security team has stopped this task or this agent.",
  next: "Ask the security team. Only they can let it go on.",
};

/** The same for an answer that was held back, and for a check that was not complete. */
export const HELD_BACK = {
  what: "Pharos held back the answer of a tool.",
  why: "It could not be checked for passwords and keys. The tool has already run.",
  next: "Ask the agent for a smaller part of the answer.",
};
export const FEWER_CHECKS = {
  what: "Pharos let this action through with fewer checks.",
  why: "A part of Pharos is not working right now.",
  next: "If you see this again, tell the person who manages Pharos.",
};

/** Why a tool call did not run that no policy stops. */
export const WITH_OTHERS = {
  what: "This tool call did not run.",
  why: "Pharos stopped another one of the same answer, and the app runs all of them or none.",
  next: "Look at the one that was stopped. Without it, the agent can try the others again.",
};

/** Why an action ran that a policy stops. */
export const APPROVED = {
  what: "An approval allowed this action.",
  why: "It counted for exactly this action, and only once.",
  next: "To do it again, the agent has to ask for a new one.",
};

/**
 * Say whether a person can report a step as wrong: it was stopped, it needed a yes, or
 * its answer was held back. The API decides in the end.
 */
export function canReport(step: Step): boolean {
  if (step.action_id === null || stoppedWithOthers(step)) return false;
  if (step.kind === "prompt") return step.decision === "deny";
  return (
    step.kind === "action" &&
    (step.asked ||
      step.result === "stopped" ||
      step.result === "asked" ||
      step.answer === "held_back")
  );
}

/** What the security team can answer, on its button and in the story of the person. */
export const ANSWERS: Record<ReportResult, { button: string; told: string }> = {
  policy_changed: { button: "The policy was changed", told: "The policy was changed." },
  stop_was_right: { button: "The stop was right", told: "The stop was right." },
  other: { button: "Something else", told: "The team looked at it." },
};
export const isAnswer = (value: string): value is ReportResult => Object.hasOwn(ANSWERS, value);

/** How a report stands. An answer that is not known here is still an answer. */
export function reportWords({ status, result }: Pick<OwnReport, "status" | "result">): string {
  if (status === "open") return "The security team has not answered yet.";
  return ANSWERS[result && isAnswer(result) ? result : "other"].told;
}

/** Why a report did not arrive. `status` is 0 when there was no answer. */
export function reportProblem(status: number): string {
  switch (status) {
    case 403:
    case 404:
      return "Pharos does not find this step in your own sessions, so it cannot be reported.";
    case 409:
      return "This action ran without a question, so there is no stop to report.";
    case 422:
      return "The server did not take this note. Write at most 500 letters, and send it again.";
    case 429:
      return "You sent many reports in the last 24 hours. Try again tomorrow.";
    default:
      return "The server does not answer, so your report may not have arrived. Try again in a minute.";
  }
}

/** The same for closing a report. */
export function answerProblem(status: number): string {
  if (status === 403 || status === 404) return "This report is not there any more.";
  if (status === 422) return "The server did not take this answer. Load the page again.";
  return "The server does not answer, so the report may still be open. Try again in a minute.";
}

/** Why a decision did not arrive. */
export function decisionProblem(status: number): string {
  switch (status) {
    case 403:
    case 404:
      return "This request is not there for you any more, so your answer did not count.";
    case 409:
      return "This request was already closed, so your answer did not count. This is how it stands:";
    case 422:
      return "The server did not take this answer. Write at most 500 letters, and send it again.";
    default:
      return "The server does not answer, so your answer may not have arrived. Press the button again. Twice counts once.";
  }
}

/** Why the account in Slack could not be connected or removed. */
export function chatProblem(status: number): string {
  if (status === 409) return "Your company has not set this up, so there is no code.";
  if (status === 429) return "You made many codes in a short time. Try again later.";
  return "The server does not answer, so nothing may have changed. Try again in a minute.";
}

/** Who has to agree. */
export const groupName = (group: string): string =>
  group === "security" ? "Security team" : group;

/**
 * The titles of the policies that come with Pharos. A report holds only their IDs.
 * A test compares them with the policies.
 */
const POLICY_TITLES: Record<string, string> = {
  "base.allow": "Allow what no other policy stops",
  "base.unreadable": "Unreadable actions need approval",
  "flow.lasting_after_untrusted": "Payments and jobs after reading outside content need approval",
  "flow.private_data_out": "Private data needs approval before it leaves",
  "flow.private_data_out_after_untrusted":
    "Block private data leaving after outside content was read",
  "flow.risky_after_orders": "Confirm risky actions after a text that seems to give orders",
  "flow.risky_after_untrusted": "Risky changes after reading outside content need approval",
  "limit.many_deletes": "Ask before an agent deletes many files",
  "limit.many_deletes_by_tool": "Ask before a tool deletes many things",
  "package.suspicious": "Ask before installing a suspicious package",
  "persist.powershell_profile": "Do not change a PowerShell profile",
  "prompt.no_secrets": "Do not send secrets to an agent",
  "result.no_secrets": "Do not show secrets to an agent",
  [STOP_ID]: "The security team stopped it",
};
/** The title of a policy, or its ID when the title is not known here. */
export const policyName = (id: string): string =>
  (Object.hasOwn(POLICY_TITLES, id) ? POLICY_TITLES[id] : id) ?? id;

export const LEVELS: Record<Level, { name: string; means: string }> = {
  protected: {
    name: "Protected",
    means:
      "Pharos can stop every action of the agent, also when Pharos itself fails, and nobody without admin rights can switch it off.",
  },
  partly_protected: {
    name: "Partly protected",
    means:
      "Pharos can stop actions. But some may not reach it, may run when Pharos fails, or the person can switch it off.",
  },
  monitor_only: { name: "Only watched", means: "Pharos can see actions and cannot stop them." },
};

export const count = (number: number, one: string, many = `${one}s`): string =>
  `${number.toLocaleString("en")} ${number === 1 ? one : many}`;

/** Say whether this is an ID of Pharos, such as ses_01MAH2YB1Q5B81W74ME4CZFSH0. */
export const isId = (value: string, kind: string): boolean =>
  new RegExp(`^${kind}_[0-7][0-9A-HJKMNP-TV-Z]{25}$`).test(value);
