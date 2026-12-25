import Link from "next/link";
import type { Me, SessionSummary } from "@/server/api";
import { clock, day, exact, length, weekday } from "@/time";
import { agentName, labelName } from "@/words";
import { Hostile } from "./hostile";
import { Busy } from "./places";
import css from "./session-line.module.css";
import { Sign } from "./signs";

/** One session in a list. The whole line opens the story. */
export function SessionLine({
  session,
  zone,
  me,
  withDay = false,
}: {
  session: SessionSummary;
  zone: string;
  me: Me | null;
  withDay?: boolean;
}) {
  const own = session.user.id === me?.user.id;
  const { started_at, last_event_at } = session;
  return (
    <li className={css.line} data-day={withDay || undefined}>
      <time dateTime={started_at} title={exact(started_at, zone)} className="small quiet">
        {(withDay || day(started_at, zone) !== day(last_event_at, zone)) &&
          `${withDay ? weekday(started_at, zone) : day(started_at, zone)}, `}
        {clock(started_at, zone)}
      </time>
      <p>
        <Link
          href={own ? `/sessions/${session.id}` : `/sessions/${session.id}?user=${session.user.id}`}
          prefetch={false}
        >
          {own ? "You" : <Hostile>{session.user.name}</Hostile>} with{" "}
          <Hostile>{agentName(session.agent)}</Hostile>
          <Busy />
        </Link>
      </p>
      <p className="small quiet">
        {length(started_at, last_event_at)}
        {session.labels.length > 0 && (
          <>
            {" · "}
            <Hostile>{session.labels.map(labelName).join(", ")}</Hostile>
          </>
        )}
      </p>
      {session.stopped && (
        <p className={css.state} data-state="stopped">
          <Sign of="stopped" /> Stopped
        </p>
      )}
    </li>
  );
}
