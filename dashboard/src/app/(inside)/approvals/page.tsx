import type { Metadata } from "next";
import Link from "next/link";
import { asking, STATES } from "@/approval";
import { type Approval, getApprovals, getMe } from "@/server/api";
import { one, zone } from "@/server/person";
import { clock, day, exact, length } from "@/time";
import { Hostile } from "@/ui/hostile";
import { Message, Problem } from "@/ui/message";
import { Busy } from "@/ui/places";
import row from "@/ui/session-line.module.css";
import { Sign } from "@/ui/signs";
import { labelName } from "@/words";
import list from "../reports/page.module.css";

export const metadata: Metadata = { title: "Approvals" };

const BOXES = {
  to_decide: { name: "Waiting for you", none: "Nothing waits for you." },
  mine: { name: "Your requests", none: "You have no requests." },
  decided: { name: "Decided by you", none: "You have not decided anything yet." },
} as const;
type Box = keyof typeof BOXES;

const addressOf = (box: Box, cursor?: string | null) => {
  const query = new URLSearchParams({
    ...(box !== "to_decide" && { box }),
    ...(cursor && { cursor }),
  });
  return query.size ? `/approvals?${query}` : "/approvals";
};

export default async function ApprovalsPage({ searchParams }: PageProps<"/approvals">) {
  const asked = await searchParams;
  const wanted = one(asked, "box") ?? "";
  const box = Object.hasOwn(BOXES, wanted) ? (wanted as Box) : "to_decide";
  const cursor = one(asked, "cursor");
  const [me, found, zoneName] = await Promise.all([getMe(), getApprovals({ box, cursor }), zone()]);
  if (!me.ok) return <Problem status={me.status} again="/approvals" />;
  if (!found.ok) return <Problem status={found.status} again="/approvals" />;
  const { approvals, open, next_cursor } = found.value;

  return (
    <div className={list.page}>
      <header>
        <h1>Approvals</h1>
        <p className="small quiet">
          Agents wait here for a yes before they do something risky. A yes counts for one exact
          action, once. You can also{" "}
          <Link href="/chat" prefetch={false}>
            decide in Slack
          </Link>
          .
        </p>
      </header>
      <section aria-labelledby="list">
        <h2 id="list" className="unseen">
          {BOXES[box].name}
        </h2>
        <nav className={list.filters} aria-label="Which requests">
          {(Object.keys(BOXES) as Box[]).map((name) => (
            <Link
              key={name}
              href={addressOf(name)}
              prefetch={false}
              aria-current={name === box ? "true" : undefined}
            >
              {BOXES[name].name}
              {name === "to_decide" && open > 0 && ` (${open.toLocaleString("en")})`}
              <Busy />
            </Link>
          ))}
        </nav>
        {approvals.length === 0 ? (
          <Message inside title={cursor ? "There are no more requests." : BOXES[box].none}>
            <p>A request comes from an agent, when it wants to do something that needs a yes.</p>
          </Message>
        ) : (
          <ul>
            {approvals.map((approval) => (
              <Line
                key={approval.approval_id}
                approval={approval}
                own={approval.person.id === me.value.user.id}
                box={box}
                zoneName={zoneName}
              />
            ))}
          </ul>
        )}
        {next_cursor && (
          <p className={list.more}>
            <Link href={addressOf(box, next_cursor)} prefetch={false}>
              Show older requests
            </Link>
          </p>
        )}
      </section>
    </div>
  );
}

/** One request. The whole line opens it. */
function Line({
  approval,
  own,
  box,
  zoneName,
}: {
  approval: Approval;
  own: boolean;
  box: Box;
  zoneName: string;
}) {
  const { approval_id, status, requested_at, expires_at, labels } = approval;
  const { word, state } = STATES[status];
  const waits = status === "pending" || status === "approved";
  return (
    <li className={row.line} data-day="short">
      <time dateTime={requested_at} title={exact(requested_at, zoneName)} className="small quiet">
        {day(requested_at, zoneName)}, {clock(requested_at, zoneName)}
      </time>
      <p>
        <Link href={`/approvals/${encodeURIComponent(approval_id)}`} prefetch={false}>
          <Hostile>
            {asking(approval, own)
              .map((part) => part.text)
              .join("")}
          </Hostile>
          <Busy />
        </Link>
      </p>
      <p className="small quiet">
        <Hostile>
          {[
            labels.length > 0 ? `Seen before: ${labels.map(labelName).join(", ")}` : "",
            waits ? `${length(new Date().toISOString(), expires_at)} left` : "",
          ]
            .filter(Boolean)
            .join(" · ")}
        </Hostile>
      </p>
      {box !== "to_decide" && (
        <p className={row.state} data-state={state}>
          <Sign of={state} /> {word}
        </p>
      )}
    </li>
  );
}
