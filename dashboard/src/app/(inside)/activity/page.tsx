import type { Metadata } from "next";
import Link from "next/link";
import { mapSentence, placeName } from "@/map";
import {
  amountWords,
  copyProblem,
  GOES,
  keptSentence,
  lookDays,
  ownErasure,
  ownKind,
  STAYS,
} from "@/privacy";
import {
  type Activity,
  type Answer,
  type DataMap,
  type Erasure,
  getActivity,
  getLooks,
  type LookList,
} from "@/server/api";
import { one, zone } from "@/server/person";
import { day, exact } from "@/time";
import { CopyForm } from "@/ui/copy";
import { Hostile } from "@/ui/hostile";
import { Problem } from "@/ui/message";
import { Busy } from "@/ui/places";
import { agentName, count } from "@/words";
import large from "../overview.module.css";
import { Erase } from "./erase";
import css from "./page.module.css";

export const metadata: Metadata = { title: "My activity" };

const FEW = 5; // computers before the list is folded

export default async function ActivityPage({ searchParams }: PageProps<"/activity">) {
  const asked = await searchParams;
  const cursor = one(asked, "looks");
  const [found, looks, zoneName] = await Promise.all([getActivity(), getLooks({ cursor }), zone()]);
  if (!found.ok) return <Problem status={found.status} again="/activity" />;
  const { company, devices, kept, map, erasure, notice_url } = found.value;
  const told = erasure && ["waiting", "refused", "approved"].includes(erasure.status);

  return (
    <div className={css.page}>
      <header>
        <h1>My activity</h1>
        <p className="small quiet">
          What Pharos records about you at <Hostile>{company.name}</Hostile>, and who can see it.
        </p>
        <p className={large.headline}>{keptSentence(kept)}</p>
        {kept.some((one) => one.count === null) && (
          <p>The numbers could not be loaded right now. Load the page again in a minute.</p>
        )}
        <p className="small quiet">
          An event is one thing that happened, such as a question of yours or a step of an agent.
        </p>
        {told && (
          <p>
            <a href="#delete">
              <Hostile>{ownErasure(erasure, zoneName)}</Hostile>
            </a>
          </p>
        )}
      </header>

      <section aria-labelledby="not">
        <h2 id="not">What is not recorded</h2>
        <ul className={css.plain}>
          <li>
            The full text of what you ask, and of what agents read, write and answer. Pharos keeps
            at most 500 letters of each step.
          </li>
          <li>
            Passwords, keys and personal data that Pharos recognises. They are taken out of these
            texts before something leaves your computer.
          </li>
          <li>
            What you do without an agent. Pharos does not see your screen, your keyboard, your mail
            or your other programs.
          </li>
          <li>Marks for people. Pharos never scores, ranks or compares anybody.</li>
        </ul>
        <p>
          There is one exception. A company can switch on that the full text of a step stays on your
          computer for some hours, encrypted. It is sent only when the step belongs to an incident,
          and without passwords and keys that Pharos recognises.
        </p>
      </section>

      <section aria-labelledby="long">
        <h2 id="long">For how long</h2>
        <ul className={css.lines}>
          {kept.map((one) => (
            <li key={one.kind}>
              <p>
                <Hostile>{ownKind(one.kind)}</Hostile>
              </p>
              <p className="small quiet">
                <strong>{count(one.days, "day")}</strong>
                {" · "}
                {amountWords(one, zoneName)}
              </p>
            </li>
          ))}
        </ul>
        <p className="small quiet">After this time it is deleted, at most a day later.</p>
      </section>

      <section aria-labelledby="who">
        <h2 id="who">Who can see it</h2>
        <dl className={css.who}>
          <div>
            <dt>You</dt>
            <dd>
              <Link href="/sessions" prefetch={false}>
                All of your own sessions
              </Link>
            </dd>
          </div>
          <div>
            <dt>The security team</dt>
            <dd>
              The list of all sessions. To open one of yours, they have to write a reason, and it is
              kept.
            </dd>
          </div>
          <div>
            <dt>Who decides about your approvals</dt>
            <dd>The one request that they decide, and not the session</dd>
          </div>
          <div>
            <dt>Who is responsible for privacy</dt>
            <dd>
              Who looked at your data. With a reason also a copy of your data, for example when you
              ask for it. They cannot open your sessions here.
            </dd>
          </div>
          <div>
            <dt>Who manages Pharos</dt>
            <dd>How well the agents on each computer are protected, and not your sessions</dd>
          </div>
        </dl>
        <p>
          The security team can also keep incidents. They are not on this page, and this page never
          says whether one is open. If you want to know more, ask the people who are responsible for
          privacy in your company.
        </p>
      </section>

      <Looks found={looks} later={Boolean(cursor)} zoneName={zoneName} />

      <section aria-labelledby="computers">
        <h2 id="computers">My computers</h2>
        {devices.length === 0 ? (
          <p>No computer of yours is enrolled.</p>
        ) : (
          <>
            <Computers of={devices.slice(0, FEW)} zoneName={zoneName} />
            {devices.length > FEW && (
              <details className={css.more}>
                <summary>Show {count(devices.length - FEW, "more computer")}</summary>
                <Computers of={devices.slice(FEW)} zoneName={zoneName} />
              </details>
            )}
          </>
        )}
      </section>

      <section aria-labelledby="where">
        <h2 id="where">Where the data of my agents went</h2>
        {map ? <Went map={map} /> : <p>This could not be loaded right now.</p>}
        <p>
          <Link href="/data-map?days=30" prefetch={false}>
            Show the whole data map
            <Busy />
          </Link>
        </p>
      </section>

      {notice_url?.startsWith("https://") && (
        <section aria-labelledby="notice">
          <h2 id="notice">What your company says about it</h2>
          <p>
            <a href={notice_url} rel="noreferrer">
              Read the notice of <Hostile>{company.name}</Hostile>
            </a>
          </p>
        </section>
      )}

      <section aria-labelledby="copy">
        <h2 id="copy">Save a copy of my data</h2>
        <p>
          The file holds what you can see about yourself in Pharos, with one record on each line. It
          can hold private things, so keep it in a safe place. You can save 5 copies in 24 hours.
        </p>
        <p className="small quiet">
          If your browser says that the download failed, the file is not complete. Then start it
          again.
        </p>
        <CopyForm label="Save a copy of my data" problem={copyProblem(one(asked, "copy"))} />
      </section>

      <section aria-labelledby="delete">
        <h2 id="delete">Delete my data</h2>
        <Erase
          open={!erasure || !["waiting", "approved"].includes(erasure.status)}
          waiting={erasure?.status === "waiting"}
          explains={
            <>
              <p>
                <strong>What goes:</strong> {GOES}
              </p>
              <p>
                <strong>What stays:</strong> {STAYS} Your name and your login stay too, because you
                still use Pharos.
              </p>
              <p>
                Somebody else decides, and you read the answer here. What was deleted cannot be
                brought back. What your agents do after that is recorded as new.
              </p>
            </>
          }
        >
          {erasure ? (
            <Stands erasure={erasure} zoneName={zoneName} />
          ) : (
            <p>You can ask for it at any time. Somebody else decides, and tells you why.</p>
          )}
        </Erase>
      </section>
    </div>
  );
}

const Day = ({ at, zoneName }: { at: string; zoneName: string }) => (
  <time dateTime={at} title={exact(at, zoneName)}>
    {day(at, zoneName)}
  </time>
);

/** The computers, the newest first. */
function Computers({ of, zoneName }: { of: Activity["devices"]; zoneName: string }) {
  return (
    <ul className={css.lines}>
      {of.map((one) => (
        <li key={one.device_id}>
          <p className={css.id}>{one.device_id}</p>
          <p className="small quiet">
            Enrolled on <Day at={one.enrolled_at} zoneName={zoneName} />
            {one.last_seen_at && (
              <>
                , last heard on <Day at={one.last_seen_at} zoneName={zoneName} />
              </>
            )}
            {one.revoked_at && (
              <>
                , taken out on <Day at={one.revoked_at} zoneName={zoneName} />
              </>
            )}
          </p>
        </li>
      ))}
    </ul>
  );
}

/** Who looked. The same sentence is always there, so it gives nothing away. */
function Looks(given: { found: Answer<LookList>; later: boolean; zoneName: string }) {
  const { found, later, zoneName } = given;
  const next = found.ok ? found.value.next_cursor : null;
  return (
    <section aria-labelledby="looks">
      <h2 id="looks">Who looked at it</h2>
      <p>
        A look appears here after {count(found.ok ? found.value.days : 7, "day")}, and later while
        an incident about you is open. So there can be more than you see here. Names and reasons are
        in the access log, which the people who are responsible for privacy can read.
      </p>
      {!found.ok && <p>The list could not be loaded. Try again in a minute.</p>}
      {found.ok && found.value.looks.length === 0 && (
        <p>{later ? "There are no older ones." : "Nothing is here yet."}</p>
      )}
      {found.ok && found.value.looks.length > 0 && (
        <ul className={css.lines}>
          {lookDays(found.value.looks, zoneName).map((one) => (
            <li key={one.at}>
              <p className="small quiet">{one.day}</p>
              {one.looks.map(({ words, times }) => (
                <p key={words}>
                  {words}
                  {times > 1 && <span className="quiet"> {count(times, "time")}</span>}
                </p>
              ))}
            </li>
          ))}
        </ul>
      )}
      {next && (
        <p>
          <Link href={`/activity?${new URLSearchParams({ looks: next })}#looks`} prefetch={false}>
            Show older ones
          </Link>
        </p>
      )}
    </section>
  );
}

/** The first places in words. The data map has all of them. */
function Went({ map }: { map: DataMap }) {
  const shown = map.places.slice(0, 5);
  const more = map.places.length - shown.length + map.more_places;
  return (
    <>
      <p>{mapSentence(map, true, 30)}</p>
      <ul className={css.lines}>
        {shown.map((one) => (
          <li key={`${one.agent} ${one.place}`}>
            <p>
              <Hostile>{placeName(one.place)}</Hostile>
            </p>
            <p className="small quiet">
              <Hostile>{agentName(one.agent)}</Hostile>
              {one.sent > 0 && `, sent ${count(one.sent, "time")}`}
              {one.stopped > 0 && `, stopped ${count(one.stopped, "time")}`}
            </p>
          </li>
        ))}
      </ul>
      {more > 0 && <p className="small quiet">And {count(more, "more entry", "more entries")}.</p>}
    </>
  );
}

/** How the last request to delete the data stands. */
function Stands({ erasure, zoneName }: { erasure: Erasure; zoneName: string }) {
  return (
    <>
      <p>
        <strong>
          <Hostile>{ownErasure(erasure, zoneName)}</Hostile>
        </strong>
      </p>
      {erasure.note && (
        <>
          <p className="small quiet">The note:</p>
          <blockquote className={css.quote}>
            <Hostile>{erasure.note}</Hostile>
          </blockquote>
        </>
      )}
      {erasure.answer && (
        <>
          <p className="small quiet">The answer:</p>
          <blockquote className={css.quote}>
            <Hostile>{erasure.answer}</Hostile>
          </blockquote>
        </>
      )}
    </>
  );
}
