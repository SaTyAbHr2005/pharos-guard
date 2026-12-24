"use client";

import { useRouter } from "next/navigation";
import { useTransition } from "react";
import { Button, Selector, Switch } from "@/ui/astryx";
import css from "./page.module.css";

interface Values {
  stopped: boolean;
  agent: string;
  days: string;
  from: string;
  to: string;
}

const PERIODS = [
  { value: "", label: "Any time" },
  { value: "1", label: "Last 24 hours" },
  { value: "7", label: "Last 7 days" },
  { value: "30", label: "Last 30 days" },
];

export function Filters({
  agents,
  name,
  ...values
}: Values & { agents: { value: string; label: string }[]; name: string | null }) {
  const router = useRouter();
  const [busy, start] = useTransition();

  function change(what: Partial<Values>) {
    const { stopped, agent, days, from, to } = { ...values, ...what };
    const query = new URLSearchParams();
    if (stopped) query.set("stopped", "true");
    if (agent) query.set("agent", agent);
    if (days) query.set("days", days);
    if (from) query.set("from", from);
    if (to) query.set("to", to);
    start(() => router.push(query.size ? `/sessions?${query}` : "/sessions"));
  }

  return (
    <search className={css.filters} aria-label="Filters" aria-busy={busy}>
      <Switch
        label="Only where something was stopped"
        value={values.stopped}
        onChange={(stopped) => change({ stopped })}
      />
      <Selector
        label="Agent"
        isLabelHidden
        value={values.agent}
        options={[{ value: "", label: "All agents" }, ...agents]}
        onChange={(agent) => change({ agent: agent ?? "" })}
      />
      {name ? (
        <Button
          label={`Only ${name}. Show any time`}
          onClick={() => change({ days: "", from: "", to: "" })}
        />
      ) : (
        <Selector
          label="Time"
          isLabelHidden
          value={values.days}
          options={PERIODS}
          onChange={(days) => change({ days: days ?? "" })}
        />
      )}
    </search>
  );
}
