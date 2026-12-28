import Link from "next/link";
import { forAll, stopOf, type Target } from "@/incident";
import type { Me, Stop } from "@/server/api";
import { plain } from "@/text";
import { exact, near } from "@/time";
import { Hostile } from "@/ui/hostile";
import { Sign } from "@/ui/signs";
import { agentName } from "@/words";
import { StopForm } from "./form";
import css from "./stops.module.css";

/** Stop one session, or one agent of one person, and let it go on again. */
export function StopSwitch({
  target,
  name,
  about,
  stops,
  me,
  zoneName,
  incident,
}: {
  target: Target;
  /** The name of the person */
  name: string;
  about?: string;
  stops: Stop[];
  me: Me;
  zoneName: string;
  /** The stop then appears in its history */
  incident?: string;
}) {
  const stop = stopOf(stops, target);
  if (stop && forAll(stop)) {
    return (
      <div className={css.switch}>
        <p className={css.holds}>
          <Sign of="stopped" />{" "}
          <span>
            <Hostile>{agentName(stop.agent ?? "")}</Hostile> is stopped for everybody.{" "}
            <Link href="/stops" prefetch={false}>
              Show the stops
            </Link>
          </span>
        </p>
      </div>
    );
  }
  if (stop) return <Lift stop={stop} me={me} zoneName={zoneName} about={about} />;
  const session = target.kind === "session";
  const own = target.user === me.user.id;
  const agent = session ? "" : plain(agentName(target.agent));
  return (
    <StopForm
      label={session ? "Stop this session" : `Stop ${agent} for ${own ? "you" : plain(name)}`}
      about={about}
      hidden={{ ...target, ...(incident && { incident }) }}
      explains={
        <>
          <p>
            {session
              ? "Nothing more runs in this session, reading too."
              : `${agent} does nothing more for ${own ? "you" : plain(name)}, not even reading.`}{" "}
            It takes up to 15 seconds, or longer when the computer is offline. In the cloud of a
            vendor it counts from the next message or tool call. A command that runs already goes
            on.
          </p>
          {own && (
            <p>
              <strong>
                This is about you. Only somebody else in the security team can let it go on.
              </strong>
            </p>
          )}
        </>
      }
    />
  );
}

/** A stop that holds, and the way out of it. */
export function Lift(given: {
  stop: Stop;
  me: Me;
  zoneName: string;
  about?: string | undefined;
  after?: string;
  /** The page has said what is stopped */
  quiet?: boolean;
}) {
  const { stop, me, zoneName, about, after, quiet } = given;
  const own = stop.user?.id === me.user.id;
  return (
    <StopForm
      lift
      label={own ? null : "Let it go on"}
      about={about}
      hidden={{ stop: stop.stop_id }}
      {...(after && { after })}
      explains={
        <p>
          {forAll(stop)
            ? "The agent can work again for everybody, as soon as each computer knows it."
            : "It can work again as soon as the computer knows it."}
        </p>
      }
    >
      {!quiet && (
        <p className={css.holds}>
          <Sign of="stopped" /> <strong>Stopped</strong>
        </p>
      )}
      <Said by={stop.by?.name} at={stop.at} zoneName={zoneName} />
      <blockquote className={css.reason}>
        <Hostile>{stop.reason}</Hostile>
      </blockquote>
      {own && (
        <p className="small">This stop is about you, so only somebody else can let it go on.</p>
      )}
    </StopForm>
  );
}

/** Who did it, and when. */
export const Said = (given: { by: string | undefined; at: string; zoneName: string }) => (
  <p className="small quiet">
    By <Hostile>{given.by ?? "somebody"}</Hostile>,{" "}
    <time dateTime={given.at} title={exact(given.at, given.zoneName)}>
      {near(given.at, given.zoneName)}
    </time>
  </p>
);
