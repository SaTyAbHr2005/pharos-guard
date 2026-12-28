import type { Metadata } from "next";
import Link from "next/link";
import { isUnchecked, statusWords } from "@/incident";
import { getIncidents, getMe, getStops, type IncidentList } from "@/server/api";
import { one, zone } from "@/server/person";
import { clock, day, exact } from "@/time";
import { Hostile } from "@/ui/hostile";
import { Message, NoAccess, Problem } from "@/ui/message";
import { Busy } from "@/ui/places";
import row from "@/ui/session-line.module.css";
import { Severity } from "@/ui/severity";
import { count } from "@/words";
import list from "../reports/page.module.css";

export const metadata: Metadata = { title: "Incidents" };

const FILTERS = {
  open: { name: "Open", none: "No incident is open.", query: {} },
  mine: { name: "Mine", none: "You work on no incident.", query: { mine: true } },
  closed: { name: "Closed", none: "No incident is closed.", query: { status: "closed" } },
} as const;
type Filter = keyof typeof FILTERS;

const addressOf = (show: Filter, cursor?: string | null) => {
  const query = new URLSearchParams({
    ...(show !== "open" && { show }),
    ...(cursor && { cursor }),
  });
  return query.size ? `/incidents?${query}` : "/incidents";
};

export default async function IncidentsPage({ searchParams }: PageProps<"/incidents">) {
  const asked = await searchParams;
  const wanted = one(asked, "show") ?? "";
  const show = Object.hasOwn(FILTERS, wanted) ? (wanted as Filter) : "open";
  const cursor = one(asked, "cursor");
  const [me, zoneName] = await Promise.all([getMe(), zone()]);
  if (!me.ok) return <Problem status={me.status} again="/incidents" />;
  if (!me.value.roles.includes("pharos-security")) return <NoAccess />;
  const [found, stops] = await Promise.all([
    getIncidents({ ...FILTERS[show].query, cursor }),
    getStops(),
  ]);
  if (!found.ok) return <Problem status={found.status} again="/incidents" />;
  const { incidents, open, next_cursor } = found.value;
  const hold = stops.ok ? stops.value.length : 0;

  return (
    <div className={list.page}>
      <header>
        <h1>Incidents</h1>
        <p className="small quiet">
          An incident is one case that somebody should look at. It is made from events that belong
          together, and it holds no text of a session.
        </p>
        <p className="small">
          <Link href="/stops" prefetch={false}>
            {hold > 0 ? `${count(hold, "stop")} ${hold === 1 ? "holds" : "hold"} now` : "All stops"}
          </Link>
        </p>
      </header>
      <section aria-labelledby="list">
        <h2 id="list" className="unseen">
          {FILTERS[show].name}
        </h2>
        <nav className={list.filters} aria-label="Which incidents">
          {(Object.keys(FILTERS) as Filter[]).map((name) => (
            <Link
              key={name}
              href={addressOf(name)}
              prefetch={false}
              aria-current={name === show ? "true" : undefined}
            >
              {FILTERS[name].name}
              {name === "open" && open > 0 && ` (${open.toLocaleString("en")})`}
              <Busy />
            </Link>
          ))}
        </nav>
        {incidents.length === 0 ? (
          <Message inside title={cursor ? "There are no more incidents." : FILTERS[show].none}>
            <p>
              Pharos opens one by itself, when events look like an attack, or when an agent is not
              protected as it should be.
            </p>
          </Message>
        ) : (
          <ul>
            {incidents.map((incident) => (
              <Line
                key={incident.incident_id}
                incident={incident}
                reader={me.value.user.id}
                zoneName={zoneName}
              />
            ))}
          </ul>
        )}
        {next_cursor && (
          <p className={list.more}>
            <Link href={addressOf(show, next_cursor)} prefetch={false}>
              Show more incidents
            </Link>
          </p>
        )}
      </section>
    </div>
  );
}

/** One incident. The whole line opens it. */
function Line(given: {
  incident: IncidentList["incidents"][number];
  reader: string;
  zoneName: string;
}) {
  const { incident, reader, zoneName } = given;
  const { incident_id, title, severity, person, owner, sessions, events, first_at } = incident;
  return (
    <li className={row.line} data-day="short">
      <time dateTime={first_at} title={exact(first_at, zoneName)} className="small quiet">
        {day(first_at, zoneName)}, {clock(first_at, zoneName)}
      </time>
      <p>
        <Link href={`/incidents/${encodeURIComponent(incident_id)}`} prefetch={false}>
          <Hostile>{title}</Hostile>
          <Busy />
        </Link>
      </p>
      <p className="small">
        <Hostile>
          {incident.rules.every(isUnchecked)
            ? "A connection to a vendor cloud"
            : person
              ? person.id === reader
                ? "You"
                : person.name
              : "A computer"}
        </Hostile>
        <span className="quiet">
          {" · "}
          {sessions > 0 && `${count(sessions, "session")}, `}
          {count(events, "event")}
        </span>
      </p>
      <p className="small quiet">
        {statusWords(incident)}
        {" · "}
        <Hostile>
          {owner
            ? owner.id === reader
              ? "You work on it"
              : `${owner.name} works on it`
            : "Nobody works on it"}
        </Hostile>
      </p>
      <p className={row.state} data-state="plain">
        <Severity of={severity} />
      </p>
    </li>
  );
}
