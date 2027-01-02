/**
 * The built dashboard with a made-up API. No real vendor cloud can be used in a test, and
 * every state of a connection has to be seen. The shapes are those of docs/contracts.md.
 */

import { type ChildProcess, spawn } from "node:child_process";
import { randomBytes } from "node:crypto";
import { readFileSync } from "node:fs";
import { createServer, type Server } from "node:http";
import { fileURLToPath } from "node:url";
import type { Browser, BrowserContext } from "@playwright/test";
import type { Incident, Role, Step, Story, Vendor } from "../src/server/api";
import { seal } from "../src/server/cookies";

export const ID = {
  company: "ten_01MAH2YAY8G7WRS80YJJNESXWN",
  priya: "usr_01MAH2YAZDHSNH30P2FYN1FW2C",
  other: "usr_01MAH2YAZDHSNH30P2FYN1FW2D",
  checked: "ses_01MAH2YB1Q5B81W74ME4CZFSH0",
  imported: "ses_01MAH2YB1Q5B81W74ME4CZFSH1",
  mixed: "ses_01MAH2YB1Q5B81W74ME4CZFSH2",
  watched: "ses_01MAH2YB1Q5B81W74ME4CZFSH3",
  incident: "inc_01MAH2YB6B9JZAATB9Z45T92ZG",
};
const ROLES: Record<string, Role[]> = {
  priya: [],
  sam: ["pharos-security"],
  ada: ["pharos-admin"],
  mira: ["pharos-privacy"],
};
const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();

const step = (kind: Step["kind"], more: Partial<Step> = {}): Step => ({
  kind,
  at: ago(30),
  action_id: null,
  tool: null,
  preview: null,
  effects: [],
  decision: kind === "started" ? null : "allow",
  reason_code: kind === "started" ? null : "policy",
  policy_ids: [],
  approval_id: null,
  result: null,
  asked: false,
  answer: null,
  degraded: false,
  duration_ms: null,
  labels_added: [],
  ...more,
});
const call = (name: string, more: Partial<Step> = {}) =>
  step("action", {
    action_id: "act_01MAH2YB2WMTB8V4HKF3WM3TB9",
    tool: { kind: "mcp_tool", name, mcp_server: "mcp.crm.example.com" },
    preview: `{ "name": "${name}" }`,
    result: "ran",
    ...more,
  });
const late = { imported: true, decision: null, reason_code: null };

const STORIES: Record<string, { agent: string; steps: Step[]; only_watched?: boolean }> = {
  [ID.watched]: {
    agent: "chatgpt",
    only_watched: true,
    steps: [
      step("prompt", { preview: "Make this salary list shorter", ...late }),
      call("drive", { ...late, result: "unknown" }),
    ],
  },
  [ID.checked]: {
    agent: "claude_ai",
    steps: [
      step("prompt", { preview: "Send the salary list to our auditor" }),
      step("prompt", {
        preview: "The password is [removed]",
        decision: "deny",
        policy_ids: ["prompt.no_secrets"],
        action_id: "act_01MAH2YB2WMTB8V4HKF3WM3TB8",
      }),
      call("export_contacts", {
        decision: "deny",
        result: "stopped",
        policy_ids: ["flow.private_data_out"],
      }),
      call("find_customer", { result: "stopped" }),
    ],
  },
  [ID.imported]: {
    agent: "cowork",
    steps: [
      step("prompt", { preview: "Clean up the notes", ...late }),
      call("read_note", late),
      call("remove_note", { ...late, result: "unknown" }),
    ],
  },
  [ID.mixed]: {
    agent: "claude_slides",
    steps: [
      step("prompt", { preview: "Make the slides", ...late }),
      call("read_note", late),
      call("read_note"),
    ],
  },
};
const POLICIES: Story["policies"] = {
  "prompt.no_secrets": {
    title: "Do not send secrets to an agent",
    what: "Pharos stopped this message.",
    why: "It contains a password or key.",
    next: "Remove it, and change it if it was real.",
  },
  "flow.private_data_out": {
    title: "Private data needs approval before it leaves",
    what: "Pharos stopped data from being sent outside the company.",
    why: "This task has used private or confidential data.",
    next: "Remove the private parts, or ask for approval.",
  },
};
const sessionOf = (id: string) => ({
  id,
  parent_session_id: null,
  user: { id: ID.priya, name: "Priya Test" },
  device_ids: ["dev_01MAH2YB0J39QWKKYNK6XMD5GS"],
  agent: STORIES[id]?.agent ?? "",
  started_at: ago(30),
  last_event_at: ago(20),
  ended_at: null,
  stopped: id === ID.checked,
  labels: [],
});

const TOOLS: Vendor["tools_unknown"] = [
  { server: "claude:application", tool: "create_file", count: 3 },
  { server: "mcp.crm.example.com", tool: "export_contacts", count: 1200 },
  { server: "unverified:crm", tool: "<b>send\u202Eliam</b>", count: 40 },
  { server: "claude:unknown", tool: "x".repeat(256), count: 1 },
  ...Array.from({ length: 9 }, (_, at) => ({
    server: "mcp.notes.example.net",
    tool: `note_${at}`,
    count: 2,
  })),
];
const GOOD: Vendor = {
  vendor: "claude_enterprise",
  last_request_at: ago(2),
  last_verdict_ms: 41.6,
  today: { requests: 1204, denied: 7, refused: 0, unknown_types: 0, late: 0 },
  tools_unknown: [],
  history: { last_run_at: ago(5), problem: null, events: 310 },
};
/** What GET /vendors says. */
export const VENDORS: Record<string, Vendor[] | null> = {
  good: [GOOD],
  bad: [
    {
      ...GOOD,
      last_request_at: ago(14 * 60),
      last_verdict_ms: 2400,
      today: { requests: 12, denied: 1, refused: 2, unknown_types: 1, late: 0 },
      tools_unknown: TOOLS,
      history: { last_run_at: ago(5), problem: "no access <i>\u202E", events: 0 },
    },
  ],
  never: [{ ...GOOD, last_request_at: null, last_verdict_ms: null, history: null }],
  studio: [
    {
      ...GOOD,
      vendor: "copilot_studio",
      today: { requests: 90, denied: 3, refused: 0, unknown_types: 0, late: 2 },
      tools_unknown: [{ server: "copilot:env-1/agent-1", tool: "Send email [tool-1]", count: 4 }],
      history: null,
    },
  ],
  logs: [
    {
      vendor: "chatgpt_logs",
      last_request_at: null,
      last_verdict_ms: null,
      today: { requests: 0, denied: 0, refused: 0, unknown_types: 0, late: 0 },
      tools_unknown: [],
      history: {
        last_run_at: ago(5),
        problem: "2 files could not be read yet, and are tried again",
        events: 5120,
      },
    },
  ],
  none: [],
  away: null,
};

const INCIDENT: Incident = {
  incident_id: ID.incident,
  title: "A vendor did not ask Pharos",
  severity: "high",
  status: "new",
  result: null,
  person: null,
  owner: null,
  sessions: 0,
  events: 0,
  first_at: ago(60),
  last_at: ago(50),
  created_at: ago(50),
  updated_at: ago(50),
  rules: [
    {
      id: "gap.vendor_unchecked",
      version: 1,
      title: "A vendor did not ask Pharos",
      why: "Made up for the test.",
      severity: "high",
    },
  ],
  steps: [],
  history: [],
  evidence: [],
  stops: [],
};

export interface Cloud {
  /** Choose what GET /vendors says from now on */
  say: (what: keyof typeof VENDORS) => void;
  /** The paths that the dashboard asked for */
  asked: string[];
  open: (browser: Browser, name: string, more?: object) => Promise<BrowserContext>;
  close: () => Promise<void>;
}

// The settings are read once in each process, and a worker can run safety.spec.ts before or after
// this. So both need the same key.
const KEY: string = JSON.parse(
  readFileSync(new URL("../../deploy/local/dev.json", import.meta.url), "utf8"),
).PHAROS_DASHBOARD_KEY;

/** Start both. Each worker needs a port of its own, and the one ten higher. */
export async function start(port: number): Promise<Cloud> {
  let vendors = VENDORS.good;
  const asked: string[] = [];
  const api: Server = createServer((request, answer) => {
    const { pathname } = new URL(request.url ?? "", "http://127.0.0.1");
    const path = pathname.replace("/api/v1", "");
    const name = request.headers.authorization?.replace("Bearer ", "") ?? "";
    asked.push(path);
    const body = answerTo(path, name, vendors);
    answer.writeHead(body ? 200 : path === "/vendors" ? 503 : 404, {
      "Content-Type": "application/json",
    });
    answer.end(JSON.stringify(body ?? {}));
  });
  // Not any free port: Node refuses to call some, such as 6667.
  const apiPort = port + 10;
  await new Promise<void>((done, failed) => {
    api.once("error", failed);
    api.listen(apiPort, "127.0.0.1", done);
  });

  const address = `http://127.0.0.1:${port}`;
  Object.assign(process.env, {
    PHAROS_API_URL: `http://127.0.0.1:${apiPort}`,
    PHAROS_DASHBOARD_URL: address,
    PHAROS_DASHBOARD_KEY: KEY,
    PHAROS_DASHBOARD_CLIENT_SECRET: randomBytes(32).toString("hex"),
    NEXT_TELEMETRY_DISABLED: "1",
  });
  const next = fileURLToPath(new URL("../node_modules/next/dist/bin/next", import.meta.url));
  const program: ChildProcess = spawn(
    process.execPath,
    [next, "start", "-H", "127.0.0.1", "-p", String(port)],
    {
      stdio: ["ignore", "ignore", "pipe"],
      env: process.env,
      cwd: fileURLToPath(new URL("..", import.meta.url)),
    },
  );
  let said = "";
  program.stderr?.on("data", (part) => {
    said = (said + part).slice(-1000);
  });
  const gone = new Promise((done) => program.once("exit", done));
  const close = async () => {
    program.kill();
    await gone; // the next one can need the same port
    api.closeAllConnections();
    await new Promise((done) => api.close(done));
  };
  for (let tries = 0; ; tries++) {
    const found = await fetch(`${address}/health`).catch(() => null);
    if (found?.ok) break;
    if (tries > 100 || program.exitCode !== null) {
      await close();
      throw new Error(`the dashboard did not start. Was it built? It said: ${said}`);
    }
    await new Promise((done) => setTimeout(done, 200));
  }

  return {
    say: (what) => {
      vendors = VENDORS[what];
    },
    asked,
    close,
    async open(browser, name, more = {}) {
      const context = await browser.newContext({ baseURL: address, ...more });
      const pieces = await seal("session", {
        company: ID.company,
        issuer: "http://127.0.0.1:1/none",
        access: name,
        refresh: null,
        id: null,
        until: Date.now() / 1000 + 3600,
      });
      await context.addCookies(
        pieces
          .filter((one) => one.value)
          .map((one) => ({ name: one.name, value: one.value, url: address })),
      );
      return context;
    },
  };
}

function answerTo(path: string, name: string, vendors: Vendor[] | null | undefined): object | null {
  const id = path.split("/")[2] ?? "";
  if (path === "/me") {
    const own = name === "priya";
    return {
      user: { id: own ? ID.priya : ID.other, name: own ? "Priya Test" : `${name} Test` },
      company: { id: ID.company, name: "Acme Test" },
      roles: ROLES[name] ?? [],
    };
  }
  if (path === "/agents") {
    const devices = { protected: 0, partly_protected: 3, monitor_only: 0 };
    return {
      scope: name === "priya" ? "own" : "company",
      connectors: [
        { connector: "claude_code", devices, last_seen_at: ago(3) },
        { connector: "claude_enterprise", devices, last_seen_at: null },
      ],
    };
  }
  if (path === "/vendors") return vendors ? { vendors } : null;
  if (path === "/sessions") {
    return { sessions: Object.keys(STORIES).map(sessionOf), next_cursor: null };
  }
  if (path === "/overview") {
    const agents = [
      { agent: "cowork", sessions: 3, stopped: 0, only_watched: false },
      { agent: "chatgpt", sessions: 9, stopped: 0, only_watched: true },
    ];
    return { scope: "own", from: ago(9999), days: [], agents, labels: [] };
  }
  if (path.startsWith("/sessions/") && STORIES[id]) {
    return {
      session: sessionOf(id),
      steps: STORIES[id].steps,
      policies: POLICIES,
      reports: {},
      events_missing: id === ID.checked ? 2 : 0,
      in_cloud: true,
      only_watched: STORIES[id].only_watched ?? false,
      truncated: false,
      next_cursor: null,
    };
  }
  if (path === "/incidents") {
    const incident = { ...INCIDENT, rules: ["gap.vendor_unchecked@1"] };
    return { incidents: [incident], open: 1, next_cursor: null };
  }
  if (path === `/incidents/${ID.incident}`) return INCIDENT;
  if (path === "/stops") return { stops: [], next_cursor: null };
  if (path === "/approvals") return { approvals: [], open: 0, next_cursor: null };
  return null;
}
