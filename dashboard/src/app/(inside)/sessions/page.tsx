import type { Metadata } from "next";
import Link from "next/link";
import { getMe, getOverview, getSessions } from "@/server/api";
import { one, zone } from "@/server/person";
import { plain } from "@/text";
import { byDay, span } from "@/time";
import { Button } from "@/ui/astryx";
import { Hostile } from "@/ui/hostile";
import { Command, Message, Problem } from "@/ui/message";
import { SessionLine } from "@/ui/session-line";
import { agentName } from "@/words";
import { Filters } from "./filters";
import css from "./page.module.css";

export const metadata: Metadata = { title: "Sessions" };

export default async function SessionsPage({ searchParams }: PageProps<"/sessions">) {
  const asked = await searchParams;
  const stopped = one(asked, "stopped") === "true";
  const agent = one(asked, "agent");
  const days = Math.min(90, Math.max(0, Math.floor(Number(one(asked, "days") ?? 0)) || 0));
  const from = one(asked, "from");
  const to = one(asked, "to");
  const cursor = one(asked, "cursor");
  const since = days ? new Date(Date.now() - days * 86_400_000).toISOString() : from;

  const [me, found, zoneName] = await Promise.all([
    getMe(),
    getSessions({ stopped: stopped || undefined, agent, from: since, to, cursor }),
    zone(),
  ]);
  const known = await getOverview(90, zoneName);
  if (!found.ok) return <Problem status={found.status} again="/sessions" />;
  const { sessions, next_cursor } = found.value;
  const all = me.ok && me.value.roles.includes("pharos-security");
  const agents = known.ok ? known.value.agents.map((row) => row.agent) : [];
  if (agent && !agents.includes(agent)) agents.push(agent);
  const filtered = stopped || Boolean(agent || since || to);
  const kept = Object.entries({ stopped: stopped && "true", agent, days: days || "", from, to });
  const query = new URLSearchParams(
    kept.flatMap(([name, value]) => (value ? [[name, String(value)]] : [])),
  );
  if (next_cursor) query.set("cursor", next_cursor);

  return (
    <div className={css.page}>
      <header>
        <h1>Sessions</h1>
        <p className="small quiet">
          {all && me.ok ? (
            <>
              All sessions of <Hostile>{me.value.company.name}</Hostile>. Opening one of somebody
              else needs a reason.
            </>
          ) : (
            "Your own sessions."
          )}{" "}
          What was asked is only in the story, not in this list.
        </p>
      </header>
      <Filters
        stopped={stopped}
        agent={agent ?? ""}
        days={String(days || "")}
        agents={agents.map((id) => ({ value: id, label: plain(agentName(id)) }))}
        from={days ? "" : (from ?? "")}
        to={days ? "" : (to ?? "")}
        name={from && !days ? spanName(from, to, zoneName) : null}
      />
      {sessions.length === 0 && !filtered && !cursor && (
        <Message inside title="Nothing here yet.">
          <p>
            Sessions show up about a minute after an agent was used on an enrolled computer. This
            command enrols one:
          </p>
          <Command>{"pharos-edge enroll <address of the server> <ID of your company>"}</Command>
        </Message>
      )}
      {sessions.length === 0 && (filtered || cursor) && (
        <Message
          inside
          title="No session fits."
          next={<Button label="Show all sessions" href="/sessions" />}
        >
          <p>Nothing was found with these filters.</p>
        </Message>
      )}
      {byDay(sessions, zoneName).map(([name, group]) => (
        <section key={name} aria-label={name}>
          <h2 className={css.day}>{name}</h2>
          <ul>
            {group.map((session) => (
              <SessionLine
                key={session.id + session.user.id}
                session={session}
                zone={zoneName}
                me={me.ok ? me.value : null}
              />
            ))}
          </ul>
        </section>
      ))}
      {next_cursor && (
        <p>
          <Link href={`/sessions?${query}`} prefetch={false}>
            Show older sessions
          </Link>
        </p>
      )}
    </div>
  );
}

/** The name of the time between two moments, such as "22 to 24 December". */
function spanName(from: string, to: string | undefined, zoneName: string): string | null {
  const [start, end] = [Date.parse(from), to ? Date.parse(to) - 1000 : Date.now()];
  if (Number.isNaN(start) || Number.isNaN(end)) return null;
  return span(new Date(start).toISOString(), new Date(end).toISOString(), zoneName);
}
