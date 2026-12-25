import type { Metadata } from "next";
import Link from "next/link";
import { getChatAccount } from "@/server/api";
import { zone } from "@/server/person";
import { clock, day, exact } from "@/time";
import { Hostile } from "@/ui/hostile";
import { Problem } from "@/ui/message";
import { Account } from "./account";
import css from "./page.module.css";

export const metadata: Metadata = { title: "Decide in Slack" };

export default async function ChatPage() {
  const [found, zoneName] = await Promise.all([getChatAccount(), zone()]);
  if (!found.ok) return <Problem status={found.status} again="/chat" of="page" />;
  const { available, slack } = found.value;
  return (
    <div className={css.page}>
      <header>
        <nav aria-label="Where you are" className="small quiet">
          <Link href="/approvals" prefetch={false}>
            Approvals
          </Link>{" "}
          / Slack
        </nav>
        <h1>Decide in Slack</h1>
      </header>
      {!available && (
        <p>
          Your company has not set up deciding in Slack. You can decide every request on{" "}
          <Link href="/approvals" prefetch={false}>
            the page of the approvals
          </Link>
          .
        </p>
      )}
      {available && !slack && (
        <ol className={css.steps}>
          <li>
            In Slack, press Approve or Reject in a message of Pharos. A window asks for a code.
          </li>
          <li>Come back to this page and make the code.</li>
          <li>Type it into that window. From then on, Slack knows that it is you.</li>
        </ol>
      )}
      {(available || slack) && (
        <Account connected={slack !== null} zone={zoneName}>
          {slack && (
            <p>
              Connected with{" "}
              <strong>
                <Hostile>{slack.name}</Hostile>
              </strong>{" "}
              since{" "}
              <time dateTime={slack.connected_at} title={exact(slack.connected_at, zoneName)}>
                {day(slack.connected_at, zoneName)}, {clock(slack.connected_at, zoneName)}
              </time>
              . Whoever uses this account in Slack can decide for you. Remove it when it is not
              yours any more.
            </p>
          )}
        </Account>
      )}
    </div>
  );
}
