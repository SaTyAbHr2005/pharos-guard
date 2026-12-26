import type { Metadata } from "next";
import Link from "next/link";
import { Fragment } from "react";
import { ACTIONS, actionName, thingsOf } from "@/privacy";
import { type AccessLine, getAccessLog, getMe } from "@/server/api";
import { one, zone } from "@/server/person";
import { clock, exact, inDays, startOf } from "@/time";
import { Button } from "@/ui/astryx";
import { Hostile } from "@/ui/hostile";
import { Message, NoAccess, Problem } from "@/ui/message";
import { count, isId } from "@/words";
import list from "../../reports/page.module.css";
import days from "../../sessions/page.module.css";
import css from "../page.module.css";

export const metadata: Metadata = { title: "Access log" };

interface Wanted {
  by?: string | undefined;
  about?: string | undefined;
  action?: string | undefined;
  from?: string | undefined;
  to?: string | undefined;
  cursor?: string | undefined;
}

/** The address of the log with these filters. It holds IDs, and never a name. */
const addressOf = (wanted: Wanted) => {
  const query = new URLSearchParams(
    Object.entries(wanted).flatMap(([name, value]) => (value ? [[name, value]] : [])),
  );
  return query.size ? `/privacy/log?${query}` : "/privacy/log";
};

export default async function AccessLogPage({ searchParams }: PageProps<"/privacy/log">) {
  const [asked, me, zoneName] = await Promise.all([searchParams, getMe(), zone()]);
  if (!me.ok) return <Problem status={me.status} again="/privacy/log" />;
  if (!me.value.roles.includes("pharos-privacy")) return <NoAccess />;
  const person = (name: string) => {
    const id = one(asked, name);
    return id && isId(id, "usr") ? id : undefined;
  };
  const date = (name: string) => {
    const value = one(asked, name);
    return value && startOf(value, zoneName) ? value : undefined;
  };
  const action = one(asked, "action");
  const wanted: Wanted = {
    by: person("by"),
    about: person("about"),
    action: action && Object.hasOwn(ACTIONS, action) ? action : undefined,
    from: date("from"),
    to: date("to"),
  };
  const cursor = one(asked, "cursor");
  const found = await getAccessLog({
    ...wanted,
    from: wanted.from && startOf(wanted.from, zoneName),
    // The last day counts too.
    to: wanted.to && startOf(wanted.to, zoneName, 1),
    cursor,
  });
  if (!found.ok) return <Problem status={found.status} again="/privacy/log" />;
  const { lines, next_cursor } = found.value;
  const everybody = lines.flatMap((line) => [line.by, ...line.about]);
  // Nobody has to be in these lines, and an address only has the ID.
  const nameOf = (id: string) => everybody.find((one) => one.id === id)?.name ?? "one person";
  const filtered = Object.values(wanted).some(Boolean);

  return (
    <div className={list.page}>
      <header>
        <nav aria-label="Where you are" className="small quiet">
          <Link href="/privacy" prefetch={false}>
            Privacy
          </Link>{" "}
          / Access log
        </nav>
        <h1>Access log</h1>
        <p className="small quiet">
          Who looked at data of somebody else, or changed it. Nobody can change a line. Reading this
          log is a line in it too. What others did with your own data is never shown here. Another
          privacy officer can see it, and <Link href="/activity#looks">My activity</Link> shows some
          of it.
        </p>
      </header>

      {/* A normal form that changes the address. It needs no script. */}
      <form action="/privacy/log" className={css.filters} aria-label="Filters" data-no-print>
        {wanted.by && <input type="hidden" name="by" value={wanted.by} />}
        {wanted.about && <input type="hidden" name="about" value={wanted.about} />}
        <label>
          What was done
          <select name="action" defaultValue={wanted.action ?? ""} key={wanted.action}>
            <option value="">Everything</option>
            {Object.entries(ACTIONS).map(([id, name]) => (
              <option key={id} value={id}>
                {name}
              </option>
            ))}
          </select>
        </label>
        <label>
          From
          <input type="date" name="from" defaultValue={wanted.from} key={`from ${wanted.from}`} />
        </label>
        <label>
          To
          <input type="date" name="to" defaultValue={wanted.to} key={`to ${wanted.to}`} />
        </label>
        <Button type="submit" label="Show" />
      </form>

      {(wanted.by || wanted.about) && (
        <ul className={css.only}>
          {wanted.by && (
            <li>
              Only what <Hostile>{nameOf(wanted.by)}</Hostile> did.{" "}
              <Link href={addressOf({ ...wanted, by: undefined })} prefetch={false}>
                Show what everybody did
              </Link>
            </li>
          )}
          {wanted.about && (
            <li>
              Only about the data of <Hostile>{nameOf(wanted.about)}</Hostile>.{" "}
              <Link href={addressOf({ ...wanted, about: undefined })} prefetch={false}>
                Show it about everybody
              </Link>
            </li>
          )}
        </ul>
      )}

      {lines.length === 0 && (
        <Message
          inside
          title={cursor ? "There are no older lines." : "No line fits."}
          next={filtered && <Button label="Show everything" href="/privacy/log" />}
        >
          <p>
            {cursor
              ? "This is the end of the log."
              : "No line that you may read fits these filters."}
          </p>
        </Message>
      )}
      {inDays(lines, (line) => line.at, zoneName).map(([name, group]) => (
        <section key={name} aria-label={name}>
          <h2 className={days.day}>{name}</h2>
          <ul>
            {group.map((line) => (
              <Entry
                reader={me.value.user.id}
                key={`${line.at} ${line.by.id} ${line.action} ${thingsOf(line)}`}
                line={line}
                wanted={wanted}
                zoneName={zoneName}
              />
            ))}
          </ul>
        </section>
      ))}
      {next_cursor && (
        <p>
          <Link href={addressOf({ ...wanted, cursor: next_cursor })} prefetch={false}>
            Show older lines
          </Link>
        </p>
      )}
    </div>
  );
}

/** One line. The names lead to a filter, and the things cannot be opened from here. */
function Entry(given: { line: AccessLine; wanted: Wanted; zoneName: string; reader: string }) {
  const { line, wanted, zoneName, reader } = given;
  const { at, by, action, about, about_more, reason } = line;
  const things = thingsOf(line);
  return (
    <li className={list.report}>
      <h3>{actionName(action)}</h3>
      <p className="small">
        <time dateTime={at} title={exact(at, zoneName)} className="quiet">
          {clock(at, zoneName)}
        </time>
        {" · "}
        <span className="unseen">Done by </span>
        <Link href={addressOf({ ...wanted, by: by.id })} prefetch={false}>
          <Hostile>{by.name}</Hostile>
        </Link>
      </p>
      {about.length > 0 && (
        <p className="small">
          Data of{" "}
          {about.map((person, at) => (
            <Fragment key={person.id}>
              {at > 0 && ", "}
              {person.id === reader ? (
                "yourself"
              ) : (
                <Link href={addressOf({ ...wanted, about: person.id })} prefetch={false}>
                  <Hostile>{person.name}</Hostile>
                </Link>
              )}
            </Fragment>
          ))}
          {about_more > 0 && ` and ${count(about_more, "other person", "other people")}`}
        </p>
      )}
      {reason && (
        <blockquote className={list.note}>
          <Hostile>{reason}</Hostile>
        </blockquote>
      )}
      {things.length > 0 && (
        <p className={`${css.id} small quiet`}>
          <Hostile>{things.join(", ")}</Hostile>
        </p>
      )}
    </li>
  );
}
