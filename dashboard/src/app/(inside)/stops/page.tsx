import type { Metadata } from "next";
import Link from "next/link";
import { forAll, stopWords } from "@/incident";
import { getLiftedStops, getMe, getOverview, getStops, type Me, type Stop } from "@/server/api";
import { zone } from "@/server/person";
import { plain } from "@/text";
import { Hostile } from "@/ui/hostile";
import { NoAccess, Problem } from "@/ui/message";
import { agentName } from "@/words";
import { StopForm } from "./form";
import css from "./stops.module.css";
import { Lift, Said } from "./switch";

export const metadata: Metadata = { title: "Stops" };

export default async function StopsPage() {
  const [me, zoneName] = await Promise.all([getMe(), zone()]);
  if (!me.ok) return <Problem status={me.status} again="/stops" />;
  if (!me.value.roles.includes("pharos-security")) return <NoAccess />;
  const [found, old, known] = await Promise.all([
    getStops(),
    getLiftedStops(),
    getOverview(90, zoneName),
  ]);
  if (!found.ok) return <Problem status={found.status} again="/stops" />;
  const now = found.value;
  // What hits everybody comes first.
  const sorted = [...now.filter(forAll), ...now.filter((stop) => !forAll(stop))];
  const lifted = old.ok ? old.value.stops : [];
  const stopped = new Set(now.filter(forAll).map((stop) => stop.agent));
  const agents = known.ok
    ? known.value.agents
        // A stop would do nothing where Pharos only reads the records.
        .filter((row) => !row.only_watched && !stopped.has(row.agent))
        .map((row) => row.agent)
    : [];

  return (
    <div className={css.page}>
      <header>
        <nav aria-label="Where you are" className="small quiet">
          <Link href="/incidents" prefetch={false}>
            Incidents
          </Link>{" "}
          / Stops
        </nav>
        <h1>Stops</h1>
        <p className="small quiet">
          What is stopped does nothing any more, and an approval does not change that. A stop has no
          end by itself: somebody has to lift it.
        </p>
      </header>

      <section aria-labelledby="now">
        <h2 id="now" tabIndex={-1}>
          Stops that hold now
        </h2>
        {now.length === 0 ? (
          <p>Nothing is stopped.</p>
        ) : (
          <ul>
            {sorted.map((stop) => (
              <li key={stop.stop_id} className={`${css.stop} ${forAll(stop) ? css.all : ""}`}>
                {forAll(stop) && <p className={css.big}>Everybody</p>}
                <h3>
                  <What stop={stop} />
                </h3>
                <Open stop={stop} me={me.value} />
                <Lift
                  stop={stop}
                  me={me.value}
                  zoneName={zoneName}
                  about={plain(stopWords(stop))}
                  after="now"
                  quiet
                />
              </li>
            ))}
          </ul>
        )}
      </section>

      <section aria-labelledby="everybody">
        <h2 id="everybody">Stop an agent for everybody</h2>
        <p className="small quiet">
          To stop one session or one person, open the incident or the session.
        </p>
        {agents.length === 0 ? (
          <p>
            {known.ok
              ? "No other agent worked in the last 90 days."
              : "The list of agents could not be loaded. Try again in a minute."}
          </p>
        ) : (
          <StopForm
            label="Stop an agent for everybody"
            hidden={{ kind: "agent", user: "everybody" }}
            after="now"
            explains={
              <p>
                <strong>
                  This stops it for everybody in <Hostile>{me.value.company.name}</Hostile>, also
                  for you.
                </strong>{" "}
                The agent does nothing more, not even reading. It takes up to 15 seconds, or longer
                when a computer is offline. In the cloud of a vendor it counts from the next message
                or tool call. Commands that run already go on.
              </p>
            }
            agents={agents.map((id) => ({ id, name: plain(agentName(id)) }))}
          />
        )}
      </section>

      {!old.ok && <p>The lifted stops could not be loaded. Try again in a minute.</p>}
      {lifted.length > 0 && (
        <section aria-labelledby="lifted">
          <h2 id="lifted">Lifted</h2>
          <ul>
            {lifted.map((stop) => (
              <li key={stop.stop_id} className={css.stop}>
                <h3>
                  <What stop={stop} />
                </h3>
                <Said by={stop.by?.name} at={stop.at} zoneName={zoneName} />
                <blockquote className={css.reason}>
                  <Hostile>{stop.reason}</Hostile>
                </blockquote>
                {stop.lifted_at && (
                  <div>
                    <p className="small">Lifted</p>
                    <Said by={stop.lifted_by?.name} at={stop.lifted_at} zoneName={zoneName} />
                  </div>
                )}
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  );
}

const What = ({ stop }: { stop: Stop }) => <Hostile>{stopWords(stop)}</Hostile>;

/** The way to a stopped session. */
function Open({ stop, me }: { stop: Stop; me: Me }) {
  if (!stop.session_id || !stop.user) return null;
  const own = stop.user.id === me.user.id;
  const query = own ? "" : `?${new URLSearchParams({ user: stop.user.id })}`;
  return (
    <p className="small">
      <Link href={`/sessions/${encodeURIComponent(stop.session_id)}${query}`} prefetch={false}>
        {own ? "Open the story" : "Open the story, with a reason"}
      </Link>
    </p>
  );
}
