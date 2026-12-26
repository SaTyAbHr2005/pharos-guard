import type { Metadata } from "next";
import Link from "next/link";
import { mapSentence, picture, placeName } from "@/map";
import { type DataPlace, getDataMap, getMe } from "@/server/api";
import { one, zone } from "@/server/person";
import { day, exact } from "@/time";
import { Hostile } from "@/ui/hostile";
import { Problem } from "@/ui/message";
import { Busy } from "@/ui/places";
import row from "@/ui/session-line.module.css";
import { Sign } from "@/ui/signs";
import { agentName, count, labelName } from "@/words";
import large from "../overview.module.css";
import css from "./page.module.css";
import { Picture } from "./picture";

export const metadata: Metadata = { title: "Data map" };

const PERIODS = [7, 30, 90];

const FEW = 20; // places before the list is folded

export default async function DataMapPage({ searchParams }: PageProps<"/data-map">) {
  const wanted = Number(one(await searchParams, "days"));
  const days = PERIODS.includes(wanted) ? wanted : 30;
  const [me, found, zoneName] = await Promise.all([getMe(), getDataMap(days), zone()]);
  if (!found.ok) return <Problem status={found.status} again="/data-map" />;
  const { scope, agents, places, more_places } = found.value;
  const own = scope !== "company";
  const shown = picture(found.value);

  return (
    <div className={css.page}>
      <header>
        <nav aria-label="Where you are" className="small quiet">
          <Link href="/" prefetch={false}>
            Overview
          </Link>{" "}
          / Data map
        </nav>
        <h1>Data map</h1>
        <p className="small quiet">
          {!own && me.ok ? (
            <>
              All sessions of <Hostile>{me.value.company.name}</Hostile>. No person is named here.
            </>
          ) : (
            "Your own sessions."
          )}
        </p>
        <p className={large.headline}>{mapSentence(found.value, own, days)}</p>
        <nav className={large.periods} aria-label="Time">
          {PERIODS.map((number) => (
            <Link
              key={number}
              href={number === 30 ? "/data-map" : `/data-map?days=${number}`}
              prefetch={false}
              aria-current={number === days ? "true" : undefined}
            >
              {number} days
              <Busy />
            </Link>
          ))}
        </nav>
      </header>

      {shown && <Picture shown={shown} />}
      <p className="small quiet">
        Pharos knows what a session had touched before it sent something. It does not know whether
        that was inside. An action that nobody agreed to counts as stopped.
      </p>

      <section aria-labelledby="agents">
        <h2 id="agents">What the agents touched</h2>
        {agents.length === 0 && <p>No agent worked in this time.</p>}
        <ul className={css.lines}>
          {agents.map(({ agent, sessions, labels }) => (
            <li key={agent}>
              <h3>
                <Hostile>{agentName(agent)}</Hostile>
                <span className="quiet"> {count(sessions, "session")}</span>
              </h3>
              {labels.length === 0 ? (
                <p className="small quiet">Nothing marked as private</p>
              ) : (
                <ul className={css.labels}>
                  {labels.map(({ label, sessions }) => (
                    <li key={label}>
                      <Hostile>{labelName(label)}</Hostile>
                      <span className="quiet"> in {count(sessions, "session")}</span>
                    </li>
                  ))}
                </ul>
              )}
            </li>
          ))}
        </ul>
      </section>

      <section aria-labelledby="places">
        <h2 id="places">Where data went, or would have gone</h2>
        {places.length === 0 && <p>No agent sent something outside in this time.</p>}
        <Places of={places.slice(0, FEW)} zoneName={zoneName} />
        {places.length > FEW && (
          <details className={css.more}>
            <summary>Show {count(places.length - FEW, "more entry", "more entries")}</summary>
            <Places of={places.slice(FEW)} zoneName={zoneName} />
          </details>
        )}
        {more_places > 0 && (
          <p className="small quiet">
            {count(more_places, "more entry is", "more entries are")} not shown here.
          </p>
        )}
      </section>
    </div>
  );
}

const Places = ({ of, zoneName }: { of: DataPlace[]; zoneName: string }) => (
  <ul>
    {of.map((one) => (
      <Place key={`${one.agent} ${one.place}`} of={one} zoneName={zoneName} />
    ))}
  </ul>
);

function Place({ of, zoneName }: { of: DataPlace; zoneName: string }) {
  const { agent, place, labels, sent, stopped, last_at } = of;
  return (
    <li className={row.line} data-day="short">
      <time dateTime={last_at} title={exact(last_at, zoneName)} className="small quiet">
        <span className="unseen">Last on </span>
        {day(last_at, zoneName)}
      </time>
      <h3 className={css.place}>
        <Hostile>{placeName(place)}</Hostile>
      </h3>
      <p className="small">
        <Hostile>{agentName(agent)}</Hostile>
        <span className="quiet">
          {" · "}
          {sent > 0 ? `sent ${count(sent, "time")}` : "nothing was sent"}
        </span>
      </p>
      <p className="small quiet">
        {labels.length === 0 ? (
          "Nothing marked as private before that"
        ) : (
          <>
            Touched before that: <Hostile>{labels.map(labelName).join(", ")}</Hostile>
          </>
        )}
      </p>
      {stopped > 0 && (
        <p className={row.state} data-state="stopped">
          <Sign of="stopped" /> Stopped {count(stopped, "time")}
        </p>
      )}
    </li>
  );
}
