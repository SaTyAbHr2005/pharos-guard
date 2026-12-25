import type { Step, Story } from "@/server/api";

export const POLICIES = {
  "base.allow": { title: "Allow the rest", what: null, why: null, next: null },
  "flow.private_data_out": {
    title: "Private data needs approval before it leaves",
    what: "Pharos stopped data from being sent outside the company.",
    why: "This task has used private or confidential data.",
    next: "Remove the private parts, or ask for approval.",
  },
};

export function step(kind: Step["kind"], more: Partial<Step> = {}): Step {
  return {
    kind,
    at: "2026-12-23T09:15:30.268Z",
    action_id: null,
    tool: kind === "action" ? { kind: "shell", name: "Bash", mcp_server: null } : null,
    preview: null,
    effects: [],
    decision: kind === "action" ? "allow" : null,
    reason_code: kind === "action" ? "policy" : null,
    policy_ids: [],
    approval_id: null,
    result: kind === "action" ? "ran" : null,
    asked: false,
    answer: null,
    degraded: false,
    duration_ms: null,
    labels_added: [],
    ...more,
  };
}

export const stopped = (more: Partial<Step> = {}) =>
  step("action", {
    decision: "deny",
    result: "stopped",
    policy_ids: ["flow.private_data_out"],
    ...more,
  });

export function story(steps: Step[], more: Partial<Story> = {}): Story {
  return {
    session: {
      id: "ses_01MAH2YB1Q5B81W74ME4CZFSH0",
      parent_session_id: null,
      user: { id: "usr_01MAH2YAZDHSNH30P2FYN1FW2C", name: "Priya Test" },
      device_ids: ["dev_01MAH2YB0J39QWKKYNK6XMD5GS"],
      agent: "claude_code",
      started_at: "2026-12-23T09:15:00.000Z",
      last_event_at: "2026-12-23T09:19:00.000Z",
      ended_at: null,
      stopped: false,
      labels: [],
    },
    steps,
    policies: POLICIES,
    reports: {},
    events_missing: 0,
    truncated: false,
    next_cursor: null,
    ...more,
  };
}
