import type { Metadata } from "next";
import Link from "next/link";
import { cannotDecide, copyProblem, erasureStatus, kindName, untidy } from "@/privacy";
import {
  type Answer,
  type Erasure,
  type ErasureList,
  getErasures,
  getMe,
  getRetention,
  type Kept,
} from "@/server/api";
import { one, zone } from "@/server/person";
import { plain } from "@/text";
import { exact, near } from "@/time";
import { Hostile } from "@/ui/hostile";
import { NoAccess, Problem } from "@/ui/message";
import { Busy } from "@/ui/places";
import { count } from "@/words";
import list from "../reports/page.module.css";
import css from "./page.module.css";
import { FindPerson } from "./people";
import { Requests } from "./requests";

export const metadata: Metadata = { title: "Privacy" };

const FILTERS = {
  waiting: { name: "Waiting", none: "No request is waiting." },
  decided: { name: "Decided", none: "No request was decided." },
  all: { name: "All", none: "There are no requests." },
} as const;
type Filter = keyof typeof FILTERS;

const addressOf = (status: Filter, cursor?: string | null) => {
  const query = new URLSearchParams({
    ...(status !== "waiting" && { status }),
    ...(cursor && { cursor }),
  });
  return query.size ? `/privacy?${query}` : "/privacy";
};

export default async function PrivacyPage({ searchParams }: PageProps<"/privacy">) {
  const asked = await searchParams;
  const wanted = one(asked, "status") ?? "";
  const status = Object.hasOwn(FILTERS, wanted) ? (wanted as Filter) : "waiting";
  const cursor = one(asked, "cursor");
  const [me, zoneName] = await Promise.all([getMe(), zone()]);
  if (!me.ok) return <Problem status={me.status} again="/privacy" />;
  const { roles, user } = me.value;
  const officer = roles.includes("pharos-privacy");
  if (!officer && !roles.includes("pharos-admin")) return <NoAccess />;
  const [requests, retention] = await Promise.all([
    officer ? getErasures({ status, cursor }) : null,
    getRetention(),
  ]);
  // Only when nothing at all came. Otherwise the parts say it themselves.
  if (!retention.ok && !requests?.ok) return <Problem status={retention.status} again="/privacy" />;

  return (
    <div className={list.page}>
      <header>
        <h1>Privacy</h1>
        {officer ? (
          <>
            <p className="small quiet">
              Here you decide about requests to delete data, and see who looked at what. You cannot
              open sessions, incidents or evidence.
            </p>
            <p className="small">
              <Link href="/privacy/log" prefetch={false}>
                Open the access log
                <Busy />
              </Link>
            </p>
          </>
        ) : (
          <p className="small quiet">
            What is kept for how long. Requests to delete data and the access log are only for the
            people who are responsible for privacy.
          </p>
        )}
      </header>

      {requests && (
        <Asked
          found={requests}
          status={status}
          cursor={cursor}
          reader={user.id}
          zoneName={zoneName}
        />
      )}
      {officer && (
        <section aria-labelledby="person">
          <h2 id="person">One person</h2>
          <p className="small quiet">
            Save a copy of the data of one person, or ask that it is deleted.
          </p>
          <FindPerson
            reader={user.id}
            zoneName={zoneName}
            problem={copyProblem(one(asked, "copy"))}
          />
        </section>
      )}
      <WhatIsKept found={retention} zoneName={zoneName} />
    </div>
  );
}

function Asked(given: {
  found: Answer<ErasureList>;
  status: Filter;
  cursor: string | undefined;
  reader: string;
  zoneName: string;
}) {
  const { found, status, cursor, reader, zoneName } = given;
  const erasures = found.ok ? found.value.erasures : [];
  return (
    <section aria-labelledby="requests">
      <h2 id="requests">Requests to delete data</h2>
      <nav className={list.filters} aria-label="Which requests">
        {(Object.keys(FILTERS) as Filter[]).map((name) => (
          <Link
            key={name}
            href={addressOf(name)}
            prefetch={false}
            aria-current={name === status ? "true" : undefined}
          >
            {FILTERS[name].name}
            {name === "waiting" &&
              found.ok &&
              found.value.waiting > 0 &&
              ` (${found.value.waiting.toLocaleString("en")})`}
            <Busy />
          </Link>
        ))}
      </nav>
      {/* It is always there, because what happened is told in it when the last one has left. */}
      <Requests
        key={`${status} ${cursor}`}
        all={erasures.map((erasure) => ({
          id: erasure.erasure_id,
          name: plain(erasure.user.name),
          open: erasure.status === "waiting" && cannotDecide(erasure, reader) === null,
          body: <Request erasure={erasure} reader={reader} zoneName={zoneName} />,
        }))}
      />
      {!found.ok && <p>The requests could not be loaded. Try again in a minute.</p>}
      {found.ok && erasures.length === 0 && (
        <p>{cursor ? "There are no more requests." : FILTERS[status].none}</p>
      )}
      {found.ok && found.value.next_cursor && (
        <p className={list.more}>
          <Link href={addressOf(status, found.value.next_cursor)} prefetch={false}>
            Show older requests
          </Link>
        </p>
      )}
    </section>
  );
}

const When = ({ at, zoneName }: { at: string; zoneName: string }) => (
  <time dateTime={at} title={exact(at, zoneName)}>
    {near(at, zoneName)}
  </time>
);

/** One request: whose data, who asked and why, and how it stands. */
function Request(given: { erasure: Erasure; reader: string; zoneName: string }) {
  const { erasure, reader, zoneName } = given;
  const { user, asked_by, asked_at, note, status, answer, decided_by, decided_at } = erasure;
  const why = status === "waiting" ? cannotDecide(erasure, reader) : null;
  return (
    <>
      <h3>
        The data of <Hostile>{user.name}</Hostile>
      </h3>
      <p className="small quiet">
        {asked_by.id === user.id ? (
          "Asked by the person"
        ) : (
          <>
            Asked by <Hostile>{asked_by.name}</Hostile>
          </>
        )}
        , <When at={asked_at} zoneName={zoneName} />
      </p>
      {note ? (
        <blockquote className={list.note}>
          <Hostile>{note}</Hostile>
        </blockquote>
      ) : (
        <p className="small quiet">There is no note.</p>
      )}
      <p className="small">
        <strong>{erasureStatus(status)}</strong>
        {decided_by && decided_at && (
          <span className="quiet">
            {" · decided by "}
            <Hostile>{decided_by.name}</Hostile>, <When at={decided_at} zoneName={zoneName} />
          </span>
        )}
      </p>
      {answer && (
        <blockquote className={list.note}>
          <Hostile>{answer}</Hostile>
        </blockquote>
      )}
      {erasure.person_left && (
        <p className="small">The person left the company, so the name goes too.</p>
      )}
      {why && <p>{why}</p>}
    </>
  );
}

function WhatIsKept({ found, zoneName }: { found: Answer<{ kept: Kept[] }>; zoneName: string }) {
  const kept = found.ok ? found.value.kept : [];
  const { never, since } = untidy(kept);
  return (
    <section aria-labelledby="kept">
      <h2 id="kept">What is kept</h2>
      {!found.ok && <p>This could not be loaded. Try again in a minute.</p>}
      {(never || since) && (
        <div className={css.careful}>
          <p>
            <strong>Old data may still be there.</strong>{" "}
            {since ? (
              <>
                Some of it was tidied up last at <When at={since} zoneName={zoneName} />, more than
                a day ago.
              </>
            ) : (
              "Some of it was never tidied up."
            )}
          </p>
          <p>
            The program that deletes has to run all the time. Ask the person who runs the server of
            Pharos to look at <code>pharos_server.workers.cleaner</code>.
          </p>
        </div>
      )}
      <ul className={css.kept}>
        {kept.map(({ kind, days, ran_at, deleted }) => (
          <li key={kind}>
            <span>
              <Hostile>{kindName(kind)}</Hostile>
            </span>
            <strong>{count(days, "day")}</strong>
            <span className="small quiet">
              {ran_at ? (
                <>
                  Tidied up at <When at={ran_at} zoneName={zoneName} />
                  {deleted !== null &&
                    `, ${deleted === 0 ? "nothing" : deleted.toLocaleString("en")} deleted`}
                </>
              ) : (
                "Never tidied up"
              )}
            </span>
          </li>
        ))}
      </ul>
      <p className="small quiet">
        Only the person who runs the server of Pharos can change the days. Fewer days delete data,
        and nobody can bring it back.
      </p>
    </section>
  );
}
