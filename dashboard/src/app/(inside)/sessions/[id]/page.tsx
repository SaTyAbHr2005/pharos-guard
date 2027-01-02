import type { Metadata } from "next";
import { cookies } from "next/headers";
import Link from "next/link";
import {
  type Answer,
  getMe,
  getSessions,
  getStops,
  getStory,
  type Me,
  type Step,
  type Story,
} from "@/server/api";
import { open } from "@/server/cookies";
import { one, zone } from "@/server/person";
import { allImported, entries, placeOf, sentence, stoppedByTeam } from "@/story";
import { plain } from "@/text";
import { clock, exact, length, weekday } from "@/time";
import { Hostile } from "@/ui/hostile";
import { Message, NoAccess, Problem } from "@/ui/message";
import { Rhythm } from "@/ui/rhythm";
import { Sentence } from "@/ui/sentence";
import large from "@/ui/sentence.module.css";
import { StoryEntry } from "@/ui/story-entry";
import {
  AFTERWARDS,
  agentName,
  canReport,
  count,
  labelName,
  resultWords,
  stateOf,
  stoppedWithOthers,
  titleOf,
  WATCHED,
} from "@/words";
import { StopSwitch } from "../../stops/switch";
import css from "./page.module.css";
import { ReasonForm } from "./reason";
import { WrongForm } from "./wrong";

export const metadata: Metadata = { title: "Session" };

const PART = 1000; // events on one page

export default async function StoryPage({ params, searchParams }: PageProps<"/sessions/[id]">) {
  const [{ id }, asked, me, zoneName] = await Promise.all([params, searchParams, getMe(), zone()]);
  if (!me.ok) return <Problem status={me.status} again="/sessions" />;
  const user = one(asked, "user");
  const cursor = one(asked, "cursor");
  const again = `/sessions/${encodeURIComponent(id)}`;
  const jar = await cookies();
  const reason = await open("reason", (name) => jar.get(name)?.value);
  const fits = reason?.reader === me.value.user.id && reason.session === id && reason.user === user;
  const given = fits ? reason.text : undefined;
  const found: Answer<Story> = await getStory(id, { user_id: user, cursor, limit: PART }, given);
  if (!found.ok) {
    if (found.status === 403 || found.status === 409) {
      return <Gate id={id} user={user} cursor={cursor} me={me.value} zoneName={zoneName} />;
    }
    return <Problem status={found.status} again={again} />;
  }

  const story = found.value;
  const { session, steps } = story;
  const own = session.user.id === me.value.user.id;
  const who = own ? "You" : session.user.name;
  const late = allImported(steps);
  const place = placeOf(story);
  const strokes = steps.map((step) => {
    const words = [titleOf(step, who), resultWords(step), !late && step.imported && AFTERWARDS]
      .filter(Boolean)
      .join(". ");
    return { state: stateOf(step), words: `${plain(words)}, ${clock(step.at, zoneName)}` };
  });
  // Only for an own stop: nobody reports for somebody else.
  const wrong = (step: Step) =>
    own && step.action_id && canReport(step) ? (
      <WrongForm
        session={session.id}
        action={step.action_id}
        step={`${titleOf(step, who)}, ${clock(step.at, zoneName)}`}
        known={
          Object.hasOwn(story.reports, step.action_id)
            ? (story.reports[step.action_id] ?? null)
            : null
        }
      />
    ) : null;
  // Who may see the request is decided by the API. Others cannot open this story at all.
  const after = (step: Step) => (
    <>
      {(place === "cloud" || steps.some(stoppedWithOthers)) && <InCloud step={step} />}
      {step.approval_id && (
        <p className="small">
          <Link href={`/approvals/${encodeURIComponent(step.approval_id)}`} prefetch={false}>
            Show the request for approval
          </Link>
        </p>
      )}
      {wrong(step)}
    </>
  );
  const security = me.value.roles.includes("pharos-security");
  const watched = story.only_watched === true;
  const stops = security && !watched ? await getStops() : null;
  const { user: person, agent } = session;
  const told = own && !story.truncated && stoppedByTeam(steps);
  const more = new URLSearchParams({
    ...(user && { user }),
    ...(story.next_cursor && { cursor: story.next_cursor }),
  });

  return (
    <article className={css.page}>
      <header className={css.head}>
        <nav aria-label="Where you are" className="small quiet">
          <Link href="/sessions" prefetch={false}>
            Sessions
          </Link>{" "}
          / {weekday(session.started_at, zoneName)}, {clock(session.started_at, zoneName)}
          {cursor && ", a later part"}
        </nav>
        <Sentence parts={sentence(story, who, story.truncated || Boolean(cursor))} />
        {told && (
          <div className={css.stopped}>
            <p>
              <strong>The security team stopped this session.</strong>
            </p>
            <p>Nothing more runs in it. Ask the security team. Only they can let it go on.</p>
          </div>
        )}
        {late && (
          <div className={css.late}>
            <p>
              <strong>
                {story.truncated || cursor ? "This part" : "This session"} was read afterwards from
                the records of the vendor.
              </strong>{" "}
              {watched ? WATCHED : "Nobody could stop anything in it."}
            </p>
            {!watched && (
              <p>
                The same conversation can also be here as another session, with what Pharos decided
                while it went on.
              </p>
            )}
          </div>
        )}
        {stops?.ok && (
          <section className={css.switches} aria-label="Stop it">
            {[
              { kind: "session" as const, session: session.id, user: person.id },
              { kind: "agent" as const, agent, user: person.id },
            ].map((target) => (
              <StopSwitch
                key={target.kind}
                target={target}
                name={person.name}
                stops={stops.value}
                me={me.value}
                zoneName={zoneName}
              />
            ))}
          </section>
        )}
        {stops && !stops.ok && (
          <p className="small quiet">
            The stops could not be loaded, so nothing can be stopped here right now. Load the page
            again.
          </p>
        )}
      </header>

      <div className={css.story}>
        {steps.length > 1 && <Rhythm strokes={strokes} />}
        {story.events_missing > 0 && (
          <p className={css.gap}>
            {count(story.events_missing, "event")} of{" "}
            {place === "cloud" ? "this person in the cloud" : `this ${place ?? "device"}`}{" "}
            {story.events_missing === 1 ? "is" : "are"} missing between the first and the last step,
            or still on the way. They may belong to this session or to another one at the same time.
          </p>
        )}
        {steps.length === 0 && <p>Nothing has arrived from this session yet.</p>}
        <ol className={css.steps}>
          {entries(steps, story.policies).map((entry) => (
            <StoryEntry
              key={entry.first}
              entry={entry}
              who={who}
              zone={zoneName}
              policies={story.policies}
              started={session.started_at}
              mixed={!late}
              after={after}
            />
          ))}
        </ol>
        {story.truncated && (
          <p>
            <Link href={`${again}?${more}`} prefetch={false}>
              This session goes on. Show the next part
            </Link>
          </p>
        )}
      </div>

      <Facts story={story} place={place} zoneName={zoneName} />
    </article>
  );
}

/** What is different in the cloud of a vendor when something was stopped. */
function InCloud({ step }: { step: Step }) {
  if (step.decision !== "deny") return null;
  if (step.kind === "prompt") {
    return (
      <p className="small">
        The app sends the whole conversation each time. So this is stopped again with each new
        message, until the person edits it or starts a new conversation.
      </p>
    );
  }
  if (step.kind !== "action" || step.result !== "stopped") return null;
  return (
    <p className="small">
      The app runs all tool calls of an answer or none. So no other one of this answer ran.
    </p>
  );
}

function Facts(given: { story: Story; place: ReturnType<typeof placeOf>; zoneName: string }) {
  const { story, place, zoneName } = given;
  const { session } = story;
  const used = new Set(story.steps.flatMap((step) => step.policy_ids));
  const policies = Object.entries(story.policies).filter(
    ([id, words]) => used.has(id) && words.what,
  );
  return (
    <aside className={css.facts} aria-label="Facts">
      <h2>Facts</h2>
      <dl>
        <dt>Person</dt>
        <dd>
          <Hostile>{session.user.name}</Hostile>
        </dd>
        <dt>Agent</dt>
        <dd>
          <Hostile>{agentName(session.agent)}</Hostile>
        </dd>
        <dt>Started</dt>
        <dd>
          <time dateTime={session.started_at} title={exact(session.started_at, zoneName)}>
            {weekday(session.started_at, zoneName)}, {clock(session.started_at, zoneName)}
          </time>
        </dd>
        <dt>Length</dt>
        <dd>
          {length(session.started_at, session.last_event_at)}
          {!session.ended_at && <span className="quiet">, no end seen</span>}
        </dd>
        <dt>Touched</dt>
        <dd>
          {session.labels.length === 0 ? (
            "Nothing marked as private"
          ) : (
            <Hostile>{session.labels.map(labelName).join(", ")}</Hostile>
          )}
        </dd>
        {policies.length > 0 && (
          <>
            <dt>{policies.length === 1 ? "Policy" : "Policies"}</dt>
            {policies.map(([id, words]) => (
              <dd key={id}>
                <Hostile>{words.title}</Hostile>
              </dd>
            ))}
          </>
        )}
        {place === "cloud" ? (
          <>
            <dt>Device</dt>
            <dd>In the cloud of the vendor</dd>
          </>
        ) : (
          <>
            <dt>
              {place ? "Computer" : "Device"}
              {session.device_ids.length === 1 ? "" : "s"}
            </dt>
            {session.device_ids.map((device) => (
              <dd key={device} className={css.id}>
                {device}
              </dd>
            ))}
          </>
        )}
      </dl>
    </aside>
  );
}

/** Whose session it is, and the question why. Nothing of the story was loaded before. */
async function Gate(given: {
  id: string;
  user: string | undefined;
  cursor: string | undefined;
  me: Me;
  zoneName: string;
}) {
  const { id, user, cursor, me, zoneName } = given;
  if (!me.roles.includes("pharos-security")) return <NoAccess />;
  const listed = await getSessions({ session_id: id, user_id: user });
  if (!listed.ok) return <Problem status={listed.status} again={`/sessions/${id}`} />;
  const { sessions } = listed.value;
  const [session] = sessions;
  if (!session) return <NoAccess />;
  if (sessions.length > 1) {
    return (
      <Message title="Several people have this session.">
        <p>Choose the one you want to open.</p>
        <ul>
          {sessions.map((row) => (
            <li key={row.user.id}>
              <Link href={`/sessions/${id}?user=${row.user.id}`} prefetch={false}>
                <Hostile>{row.user.name}</Hostile>
              </Link>
            </li>
          ))}
        </ul>
      </Message>
    );
  }
  return (
    <section className={css.gate}>
      <p className="small quiet">
        <Hostile>{agentName(session.agent)}</Hostile>, {weekday(session.started_at, zoneName)},{" "}
        {clock(session.started_at, zoneName)}
      </p>
      <h1 className={large.sentence}>
        This is a session of <Hostile>{session.user.name}</Hostile>.
      </h1>
      <p>
        It can hold private things. Say why you need to read it. Your name, the time and this reason
        are kept.
      </p>
      <ReasonForm session={id} user={session.user.id} cursor={cursor ?? ""} />
    </section>
  );
}
