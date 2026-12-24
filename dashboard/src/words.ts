/** Plain words for everything that has a technical name. */

import type { Effect, Level, Result, Step } from "./server/api";

const AGENTS: Record<string, string> = {
  claude_code: "Claude Code",
  codex: "OpenAI Codex",
  mcp_gateway: "MCP gateway",
  python_sdk: "Python kit",
  langchain: "LangChain",
  claude_enterprise: "Claude for Enterprise",
  copilot_studio: "Microsoft Copilot Studio",
  github_copilot: "GitHub Copilot",
  cursor: "Cursor",
  openai_agents: "OpenAI Agents SDK",
  browser: "AI chat websites",
};

/** The name of an agent or a connector. An unknown one keeps its own name. */
export const agentName = (id: string): string =>
  (Object.hasOwn(AGENTS, id) ? AGENTS[id] : id) ?? id;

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

/** What a step looks like. Everything that is not special is "quiet". */
export type State = "quiet" | "stopped" | "asked" | "confirmed" | "failed" | "talk";

export function stateOf(step: Step): State {
  if (step.answer === "held_back") return "stopped";
  if (step.answer === "cleaned") return "asked";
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

export function resultWords(step: Step): string | null {
  if (step.kind === "prompt" && step.decision === "deny") return "Stopped";
  if (step.answer === "held_back") return "Ran. The agent did not get the answer";
  if (step.answer === "cleaned") return "Ran. The answer was cleaned";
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
