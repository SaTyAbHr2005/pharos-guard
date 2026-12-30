import type { Metadata } from "next";
import { getAgents, getMe, getVendors, type Level } from "@/server/api";
import { zone } from "@/server/person";
import { exact, weekday } from "@/time";
import { Command, Message, Problem } from "@/ui/message";
import { Sign } from "@/ui/signs";
import { agentName, count, LEVELS } from "@/words";
import { Clouds } from "./clouds";
import css from "./page.module.css";

export const metadata: Metadata = { title: "Agents" };

const ORDER: Level[] = ["protected", "partly_protected", "monitor_only"];

export default async function AgentsPage() {
  const [found, me, zoneName] = await Promise.all([getAgents(), getMe(), zone()]);
  if (!found.ok) return <Problem status={found.status} again="/agents" />;
  const { connectors, scope } = found.value;
  const may =
    me.ok && me.value.roles.some((role) => role === "pharos-admin" || role === "pharos-security");
  const clouds = may ? await getVendors() : null;
  return (
    <div className={css.page}>
      <header>
        <h1>Agents</h1>
        <p className="small quiet">
          {scope === "company" ? "On all enrolled computers." : "On your own computers."} Only
          agents that are connected to Pharos are here. Pharos cannot see the others.
        </p>
      </header>
      {connectors.length === 0 && (
        <Message inside title="No agent is connected yet.">
          <p>This command connects the agents on a computer:</p>
          <Command>{"pharos-edge install <connector>"}</Command>
        </Message>
      )}
      <ul className={css.list}>
        {connectors.map(({ connector, devices, last_seen_at }) => {
          const inCloud = connector === "claude_enterprise" || connector === "copilot_studio";
          const total = ORDER.reduce((sum, level) => sum + devices[level], 0);
          return (
            <li key={connector}>
              <h2>{agentName(connector)}</h2>
              <p className="small quiet">
                {inCloud ? "In the cloud of the vendor" : count(total, "computer")}
                {last_seen_at && (
                  <>
                    , last heard{" "}
                    <time dateTime={last_seen_at} title={exact(last_seen_at, zoneName)}>
                      {weekday(last_seen_at, zoneName)}
                    </time>
                  </>
                )}
              </p>
              <div className={css.bar} aria-hidden="true">
                {ORDER.map((level) => (
                  <i key={level} data-level={level} style={{ flexGrow: devices[level] }} />
                ))}
              </div>
              <dl>
                {ORDER.filter((level) => devices[level] > 0).map((level) => (
                  <div key={level} data-level={level}>
                    <dt>
                      <Sign of={level} /> {LEVELS[level].name}
                      {!inCloud && (
                        <span className="quiet"> · {count(devices[level], "computer")}</span>
                      )}
                    </dt>
                    <dd>{LEVELS[level].means}</dd>
                  </div>
                ))}
              </dl>
            </li>
          );
        })}
      </ul>
      {clouds && <Clouds found={clouds} zoneName={zoneName} />}
    </div>
  );
}
