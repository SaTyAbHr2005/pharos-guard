import type { Metadata } from "next";
import Link from "next/link";
import { getMe, getOverview, getSessions } from "@/server/api";
import { one, zone } from "@/server/person";
import { weekday } from "@/time";
import { Hostile } from "@/ui/hostile";
import { Command, Message, Problem } from "@/ui/message";
import { SessionLine } from "@/ui/session-line";
import { agentName, count, labelName } from "@/words";
import css from "./overview.module.css";

export const metadata: Metadata = { title: "Overview" };

const PERIODS = [7, 30, 90];

export default async function OverviewPage({ searchParams }: PageProps<"/">) {
  const wanted = Number(one(await searchParams, "days"));
  const days = PERIODS.includes(wanted) ? wanted : 7;
  const [me, found, zoneName] = await Promise.all([getMe(), getOverview(days), zone()]);
  if (!found.ok) return <Problem status={found.status} again="/" />;
  const { value } = found;
  const latest = await getSessions({ stopped: true, limit: 5, from: value.from });
  const sessions = value.days.reduce((sum, day) => sum + day.sessions, 0);
  const stopped = value.days.reduce((sum, day) => sum + day.stopped, 0);
  const most = Math.max(1, ...value.days.map((day) => day.sessions));
  const whole = value.scope === "company";

  return (
    <div className={css.page}>
      <header>
        <h1 className="unseen">Overview</h1>
        <p className="small quiet">
          {whole && me.ok ? (
            <>
              All sessions of <Hostile>{me.value.company.name}</Hostile>
            </>
          ) : (
            "Your own sessions"
          )}
        </p>
        <Headline sessions={sessions} stopped={stopped} days={days} />
        <nav className={css.periods} aria-label="Time">
          {PERIODS.map((number) => (
            <Link
              key={number}
              href={number === 7 ? "/" : `/?days=${number}`}
              prefetch={false}
              aria-current={number === days ? "true" : undefined}
            >
              {number} days
            </Link>
          ))}
        </nav>
      </header>

      {sessions === 0 ? (
        <Nothing />
      ) : (
        <>
          <section aria-labelledby="days">
            <h2 id="days">Day by day</h2>
            <ol className={css.days} style={{ "--days": days } as React.CSSProperties}>
              {value.days.map((day, at) => {
                const to = value.days[at + 1]?.from;
                const query = new URLSearchParams({ from: day.from, ...(to && { to }) });
                const name = weekday(
                  new Date(Date.parse(day.from) + 86_399_000).toISOString(),
                  zoneName,
                );
                const words = `${name}: ${count(day.sessions, "session")}, ${day.stopped} with something stopped`;
                return (
                  <li key={day.from}>
                    {day.sessions === 0 ? (
                      <span className={css.none} title={words}>
                        <span className="unseen">{words}</span>
                      </span>
                    ) : (
                      <Link href={`/sessions?${query}`} prefetch={false} title={words}>
                        <span className="unseen">{words}</span>
                        <i style={{ height: `${Math.max(4, (day.sessions / most) * 100)}%` }}>
                          <b style={{ height: `${(day.stopped / day.sessions) * 100}%` }} />
                        </i>
                      </Link>
                    )}
                  </li>
                );
              })}
            </ol>
            <p className={`${css.key} small quiet`}>
              <span>{days} days ago</span>
              <span>
                <i className={css.normal} /> sessions <i className={css.special} /> something was
                stopped
              </span>
              <span>now</span>
            </p>
          </section>

          <section aria-labelledby="first">
            <h2 id="first">{stopped > 0 ? "Look at these first" : "Nothing to look at"}</h2>
            {!latest.ok && <p>The list could not be loaded. Try again in a minute.</p>}
            {latest.ok && latest.value.sessions.length === 0 && (
              <p>Pharos stopped nothing in this time.</p>
            )}
            {latest.ok && latest.value.sessions.length > 0 && (
              <ul className={css.lines}>
                {latest.value.sessions.map((session) => (
                  <SessionLine
                    key={session.id + session.user.id}
                    session={session}
                    zone={zoneName}
                    me={me.ok ? me.value : null}
                    withDay
                  />
                ))}
              </ul>
            )}
            {stopped > 5 && (
              <p>
                <Link href="/sessions?stopped=true" prefetch={false}>
                  Show all sessions where something was stopped
                </Link>
              </p>
            )}
          </section>

          <div className={css.pair}>
            <Bars
              title="Agents"
              rows={value.agents.map((one) => [agentName(one.agent), one.sessions])}
              total={sessions}
            />
            {value.labels.length > 0 && (
              <Bars
                title="What they touched"
                rows={value.labels.map((one) => [labelName(one.label), one.sessions])}
                total={sessions}
              />
            )}
          </div>
        </>
      )}
    </div>
  );
}

function Headline({ sessions, stopped, days }: Record<"sessions" | "stopped" | "days", number>) {
  if (sessions === 0)
    return <p className={css.headline}>No agent worked in the last {days} days.</p>;
  if (stopped === 0) {
    return (
      <p className={css.headline}>
        Pharos stopped nothing in {count(sessions, "session")} in the last {days} days.
      </p>
    );
  }
  return (
    <p className={css.headline}>
      <mark>
        Pharos stopped something in {stopped.toLocaleString("en")} of {count(sessions, "session")}
      </mark>{" "}
      in the last {days} days.
    </p>
  );
}

const Nothing = () => (
  <Message inside title="Nothing here yet.">
    <p>
      Sessions show up about a minute after an agent was used on an enrolled computer. This command
      enrols one:
    </p>
    <Command>{"pharos-edge enroll <address of the server> <ID of your company>"}</Command>
  </Message>
);

function Bars({ title, rows, total }: { title: string; rows: [string, number][]; total: number }) {
  return (
    <section>
      <h2>{title}</h2>
      <ul className={css.bars}>
        {rows.map(([name, number]) => (
          <li key={name}>
            <span>
              <Hostile>{name}</Hostile>
            </span>
            <span className="quiet">{count(number, "session")}</span>
            <i>
              <b style={{ width: `${(number / total) * 100}%` }} />
            </i>
          </li>
        ))}
      </ul>
    </section>
  );
}
