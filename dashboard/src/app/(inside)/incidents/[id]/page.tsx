import type { Metadata } from "next";
import Link from "next/link";
import {
  asStep,
  course,
  didWords,
  evidenceWords,
  historyWords,
  isUnchecked,
  sessionsOf,
  statusWords,
  stepTitle,
  type Target,
} from "@/incident";
import {
  type EvidenceEntry,
  getIncident,
  getMe,
  getStops,
  type Incident,
  type IncidentStep,
  type Me,
  type Stop,
} from "@/server/api";
import { zone } from "@/server/person";
import { plain } from "@/text";
import { clock, day, exact, near } from "@/time";
import { Hostile } from "@/ui/hostile";
import { NoAccess, Problem } from "@/ui/message";
import { Sentence } from "@/ui/sentence";
import { Severity } from "@/ui/severity";
import { Sign } from "@/ui/signs";
import { StepEffects } from "@/ui/story-entry";
import line from "@/ui/story-entry.module.css";
import { agentName, count, isId, stateOf } from "@/words";
import { StopSwitch } from "../../stops/switch";
import css from "./page.module.css";
import { FullText, Note, Work } from "./work";

export const metadata: Metadata = { title: "Incident" };

const MOST = 20; // lines of the course that are seen at once
const FEW = 8; // the same for the full texts and for what can be stopped

export default async function IncidentPage({ params }: PageProps<"/incidents/[id]">) {
  const { id } = await params;
  if (!isId(id, "inc")) return <NoAccess of="incident" />;
  const [me, zoneName] = await Promise.all([getMe(), zone()]);
  const again = `/incidents/${id}`;
  if (!me.ok) return <Problem status={me.status} again={again} of="incident" />;
  if (!me.value.roles.includes("pharos-security")) return <NoAccess of="incident" />;
  const [found, stops] = await Promise.all([getIncident(id), getStops()]);
  if (!found.ok) return <Problem status={found.status} again={again} of="incident" />;

  const incident = found.value;
  const { title, severity, person, owner, first_at, last_at, rules } = incident;
  const reader = me.value.user.id;
  const own = person?.id === reader;
  const who = own ? "You" : (person?.name ?? "The person");
  const shared = { incident, who, own, zoneName };
  const unchecked = rules.every((rule) => isUnchecked(rule.id));
  // The page of the stops knows all of them, also those from other places.
  const all = stops.ok ? stops.value : incident.stops;
  return (
    <article className={css.page}>
      <div className={css.main}>
        <header className={css.head}>
          <div className={css.where}>
            <nav aria-label="Where you are" className="small quiet">
              <Link href="/incidents" prefetch={false}>
                Incidents
              </Link>{" "}
              / {day(first_at, zoneName)}, {clock(first_at, zoneName)}
            </nav>
            <a href="#work" className={`small ${css.jump}`}>
              Work on it
            </a>
          </div>
          <Sentence parts={[{ text: title, mark: null }]} />
          <dl className={css.large}>
            <div>
              <dt>How bad</dt>
              <dd>
                <Severity of={severity} />
              </dd>
            </div>
            <div>
              <dt>Since</dt>
              <dd>
                <time dateTime={first_at} title={exact(first_at, zoneName)}>
                  {near(first_at, zoneName)}
                </time>
              </dd>
            </div>
          </dl>
          <dl className={css.facts}>
            <div>
              <dt>Person</dt>
              <dd>
                {person ? (
                  <Hostile>{own ? "You" : person.name}</Hostile>
                ) : (
                  `Nobody. It is about a ${unchecked ? "connection to a vendor cloud" : "computer"}`
                )}
              </dd>
            </div>
            <div>
              <dt>Last step</dt>
              <dd>
                <time dateTime={last_at} title={exact(last_at, zoneName)}>
                  {near(last_at, zoneName)}
                </time>
              </dd>
            </div>
            <div>
              <dt>Status</dt>
              <dd>{statusWords(incident)}</dd>
            </div>
            <div>
              <dt>Works on it</dt>
              <dd>
                <Hostile>{owner ? (owner.id === reader ? "You" : owner.name) : "Nobody"}</Hostile>
              </dd>
            </div>
          </dl>
        </header>

        <section>
          <h2>Why this is an incident</h2>
          <ul className={css.rules}>
            {rules.map((rule) => (
              <li key={`${rule.id}@${rule.version}`}>
                {rules.length > 1 && (
                  <p>
                    <strong>
                      <Hostile>{rule.title}</Hostile>
                    </strong>
                  </p>
                )}
                <p>
                  <Hostile>{rule.why}</Hostile>
                </p>
                <p className="small quiet">
                  Rule: <Hostile>{rule.id}</Hostile>
                </p>
              </li>
            ))}
          </ul>
        </section>

        {unchecked && (
          <section>
            <h2>What to do now</h2>
            <ol className={css.next}>
              <li>
                <Link href="/agents#clouds" prefetch={false}>
                  Look at the connection
                </Link>
                . It says when the vendor asked last, and what went wrong.
              </li>
              <li>
                Look at the setting for failures in the settings of the hook at the vendor. With
                “allow”, requests go on without a check while Pharos does not answer. Pharos cannot
                see this choice.
              </li>
              <li>
                If somebody changed or stopped the hook, ask the admins of the vendor account.
              </li>
            </ol>
          </section>
        )}
        {(incident.steps.length > 0 || !unchecked) && <Course {...shared} />}
        {(incident.evidence.length > 0 || !unchecked) && <Evidence {...shared} />}
      </div>

      <div className={css.side}>
        <section aria-labelledby="work">
          <h2 id="work" tabIndex={-1}>
            Work on it
          </h2>
          {own ? (
            <p>
              This incident is about you, so only somebody else can change it. You can read all of
              it.
            </p>
          ) : (
            <Work
              id={id}
              seen={incident.updated_at}
              status={incident.status}
              mine={owner?.id === reader}
              owned={owner !== null}
            />
          )}
        </section>
        {person && !own && <StopIt {...shared} stops={all} me={me.value} />}
      </div>

      <section>
        <h2>Notes and history</h2>
        {!own && <Note id={id} />}
        <History incident={incident} zoneName={zoneName} />
      </section>
    </article>
  );
}

interface Shared {
  incident: Incident;
  /** The name of the person, or "You" */
  who: string;
  own: boolean;
  zoneName: string;
}

/** What happened, over all sessions. It holds no text: the story asks for a reason first. */
function Course({ incident, who, own, zoneName }: Shared) {
  const { steps, person, first_at } = incident;
  const groups = course(steps);
  const sessions = sessionsOf(steps);
  const list = (some: IncidentStep[][]) => (
    <ol>
      {some.map((group) => {
        const [step] = group;
        const last = group.at(-1);
        if (!step || !last) return null;
        const state = stateOf(asStep(step));
        const did = didWords(step);
        const number = sessions.findIndex((one) => one.id === step.session_id) + 1;
        const query = own || !person ? "" : `?${new URLSearchParams({ user: person.id })}`;
        const when = clock(step.at, zoneName);
        return (
          <li key={step.event_id} className={line.entry} data-state={state}>
            <time
              className={`${line.time} small quiet`}
              dateTime={step.at}
              title={exact(step.at, zoneName)}
            >
              {when}
            </time>
            <span className={line.sign}>
              <Sign of={state} />
            </span>
            <div className={line.body}>
              <p className={line.head}>
                <span className={line.title}>
                  <Hostile>{stepTitle(step, who)}</Hostile>
                  {group.length > 1 && (
                    <span>
                      , {count(group.length, "time")} until {clock(last.at, zoneName)}
                    </span>
                  )}
                </span>
                {did && (
                  <span className={line.result} data-state={state}>
                    {did}
                  </span>
                )}
              </p>
              <StepEffects step={asStep(step)} />
              <p className="small quiet">
                {day(step.at, zoneName) !== day(first_at, zoneName) &&
                  `${day(step.at, zoneName)}. `}
                {step.session_id && (
                  <>
                    <Link
                      href={`/sessions/${encodeURIComponent(step.session_id)}${query}`}
                      prefetch={false}
                    >
                      Session {number}
                      <span className="unseen">, open the story</span>
                    </Link>
                    {step.agent && ", "}
                  </>
                )}
                {step.agent && <Hostile>{agentName(step.agent)}</Hostile>}
              </p>
            </div>
          </li>
        );
      })}
    </ol>
  );
  return (
    <section aria-labelledby="course">
      <h2 id="course">What happened</h2>
      <p className="small quiet">
        {steps.length === 0
          ? "The steps are not there any more."
          : own
            ? "What was asked and written is only in the story of each session."
            : "What was asked and written is only in the story of each session. Opening it needs a reason."}
      </p>
      {list(groups.slice(0, MOST))}
      {groups.length > MOST && (
        <details className={css.more}>
          <summary>Show {count(groups.length - MOST, "more line")}</summary>
          {list(groups.slice(MOST))}
        </details>
      )}
    </section>
  );
}

function Evidence({ incident, who, zoneName }: Shared) {
  const { incident_id, evidence, steps } = incident;
  if (evidence.length === 0) {
    return (
      <section>
        <h2>The full text</h2>
        <p>
          There is none. Your company has not switched this on, or it did so after this happened.
        </p>
      </section>
    );
  }
  const of = new Map(steps.map((step) => [step.event_id, step]));
  // What can be read comes first.
  const sorted = [
    ...evidence.filter((one) => one.status === "stored"),
    ...evidence.filter((one) => one.status !== "stored"),
  ];
  const list = (some: EvidenceEntry[]) => (
    <ul className={css.evidence}>
      {some.map((entry) => {
        const step = of.get(entry.event_id);
        const name = step
          ? `${stepTitle(step, who)}, ${clock(step.at, zoneName)}`
          : "A step of this incident";
        const state = <p className="small quiet">{evidenceWords(entry)}</p>;
        return (
          <li key={entry.evidence_id}>
            <p>
              <Hostile>{name}</Hostile>
            </p>
            {entry.status === "stored" ? (
              <FullText incident={incident_id} evidence={entry.evidence_id} step={plain(name)}>
                {state}
              </FullText>
            ) : (
              state
            )}
          </li>
        );
      })}
    </ul>
  );
  return (
    <section aria-labelledby="evidence">
      <h2 id="evidence">The full text</h2>
      <p className="small quiet">
        What was really sent or answered, without passwords. Opening one needs a reason.
      </p>
      {list(sorted.slice(0, FEW))}
      {sorted.length > FEW && (
        <details className={css.more}>
          <summary>Show {count(sorted.length - FEW, "more text")}</summary>
          {list(sorted.slice(FEW))}
        </details>
      )}
    </section>
  );
}

/** The switch for each session and each agent of the person. */
function StopIt({ incident, zoneName, stops, me }: Shared & { stops: Stop[]; me: Me }) {
  const { person, steps, incident_id } = incident;
  if (!person) return null;
  const sessions = sessionsOf(steps);
  const agents = new Set(steps.flatMap((step) => step.agent ?? []));
  const targets: { about: string | null; target: Target }[] = [
    ...[...agents].map((agent) => ({
      about: null,
      target: { kind: "agent" as const, agent, user: person.id },
    })),
    ...sessions.map(({ id, agent }, at) => ({
      about: `Session ${at + 1}${agent ? `, ${agentName(agent)}` : ""}`,
      target: { kind: "session" as const, session: id, user: person.id },
    })),
  ];
  if (targets.length === 0) return null;
  const list = (some: typeof targets) => (
    <ul className={css.targets}>
      {some.map(({ about, target }) => (
        <li key={target.kind === "agent" ? target.agent : target.session}>
          {about && (
            <p className="small quiet">
              <Hostile>{about}</Hostile>
            </p>
          )}
          <StopSwitch
            target={target}
            name={person.name}
            {...(about && { about: plain(about) })}
            stops={stops}
            me={me}
            zoneName={zoneName}
            incident={incident_id}
          />
        </li>
      ))}
    </ul>
  );
  return (
    <section aria-labelledby="stop">
      <h2 id="stop">Stop it</h2>
      {list(targets.slice(0, FEW))}
      {targets.length > FEW && (
        <details className={css.more}>
          <summary>Show {count(targets.length - FEW, "more session")}</summary>
          {list(targets.slice(FEW))}
        </details>
      )}
    </section>
  );
}

/** Everything that was done here, the newest first. */
function History({ incident, zoneName }: { incident: Incident; zoneName: string }) {
  const lines = incident.history
    .map((one, at) => ({ ...one, place: at }))
    .sort((one, other) => Date.parse(other.at) - Date.parse(one.at) || other.place - one.place);
  return (
    <ol className={css.history}>
      {lines.map((one) => {
        const { did, quote } = historyWords(one);
        return (
          <li key={one.place}>
            <p className="small">
              <strong>
                <Hostile>{one.by?.name ?? "Pharos"}</Hostile>
              </strong>{" "}
              <Hostile>{did}</Hostile>,{" "}
              <time dateTime={one.at} title={exact(one.at, zoneName)} className="quiet">
                {near(one.at, zoneName)}
              </time>
            </p>
            {quote && (
              <blockquote className={css.quote}>
                <Hostile>{quote}</Hostile>
              </blockquote>
            )}
          </li>
        );
      })}
    </ol>
  );
}
