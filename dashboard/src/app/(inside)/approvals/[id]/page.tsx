import type { Metadata } from "next";
import Link from "next/link";
import type { ReactNode } from "react";
import { asking, clarity, outcome, STATES } from "@/approval";
import { type Approval, type Effect, getApproval, getMe, type Me } from "@/server/api";
import { zone } from "@/server/person";
import { plain, short } from "@/text";
import { clock, day, exact, length, near } from "@/time";
import { Button } from "@/ui/astryx";
import { Hostile } from "@/ui/hostile";
import { NoAccess, Problem } from "@/ui/message";
import { Sentence } from "@/ui/sentence";
import { Sign } from "@/ui/signs";
import { Effects, Target } from "@/ui/story-entry";
import { agentName, count, effectWords, groupName, isId, labelName } from "@/words";
import { Decide } from "./decide";
import css from "./page.module.css";

export const metadata: Metadata = { title: "Request for approval" };

export default async function ApprovalPage({ params }: PageProps<"/approvals/[id]">) {
  const { id } = await params;
  if (!isId(id, "apr")) return <NoAccess of="request" />;
  const [me, found, zoneName] = await Promise.all([getMe(), getApproval(id), zone()]);
  const again = `/approvals/${id}`;
  if (!me.ok) return <Problem status={me.status} again={again} of="request" />;
  if (!found.ok) return <Problem status={found.status} again={again} of="request" />;

  const approval = found.value;
  const own = approval.person.id === me.value.user.id;
  const self = approval.approvers.includes("self");
  const { word, state } = STATES[approval.status];
  const closed = <Outcome approval={approval} reader={me.value.user.id} zoneName={zoneName} />;
  const { requested_at, expires_at } = approval;
  return (
    <article className={css.page}>
      <header className={css.head}>
        <div className={css.where}>
          <nav aria-label="Where you are" className="small quiet">
            <Link href="/approvals" prefetch={false}>
              Approvals
            </Link>{" "}
            / {day(requested_at, zoneName)}, {clock(requested_at, zoneName)}
          </nav>
          <p className={css.state} data-state={state}>
            <Sign of={state} /> {word}
          </p>
        </div>
        <Sentence parts={asking(approval, own)} />
      </header>

      {/* Who asked came here for the answer, so it is first. */}
      {own && !self && <section className={css.decide}>{closed}</section>}

      {approval.message && (
        <section>
          <h2>Why Pharos stopped it</h2>
          <p>
            <Hostile>{approval.message.what}</Hostile> <Hostile>{approval.message.why}</Hostile>
          </p>
          {approval.policies.length > 0 && (
            <p className="small quiet">
              {approval.policies.length === 1 ? "Policy" : "Policies"}:{" "}
              <Hostile>{approval.policies.map((one) => one.title || one.id).join(", ")}</Hostile>
            </p>
          )}
        </section>
      )}

      <section>
        <h2>What would happen</h2>
        <Unclear approval={approval} own={own} />
        <div className={css.effects}>
          <Effects effects={approval.effects.filter((one) => one.target.value || !isUnknown(one))}>
            {(effect) => <Line effect={effect} />}
          </Effects>
        </div>
      </section>

      <section>
        <h2>What this session had seen before</h2>
        <p>
          {approval.labels.length === 0 ? (
            "Nothing that is marked as private, and no text from outside."
          ) : (
            <Hostile>{approval.labels.map(labelName).join(", ")}</Hostile>
          )}
        </p>
      </section>

      <Facts approval={approval} me={me.value} own={own} zoneName={zoneName} />

      <section>
        <h2>Who has to agree</h2>
        <Groups approval={approval} own={own} zoneName={zoneName} />
        {approval.status === "pending" && (
          <p className="small">
            This request ends at{" "}
            <time dateTime={expires_at} title={exact(expires_at, zoneName)}>
              {near(expires_at, zoneName)}
            </time>
            , in {length(new Date().toISOString(), expires_at)}.
          </p>
        )}
      </section>

      {(!own || self) && (
        <Decide
          id={id}
          open={approval.may_decide}
          self={self}
          asker={plain(approval.person.name)}
          question={<Question self={self} labels={approval.labels} hours={approval.use_hours} />}
        >
          {closed}
        </Decide>
      )}
    </article>
  );
}

const isUnknown = (effect: Effect) => effect.certainty === "unknown";

/** What Pharos does not know about the action. */
function Unclear({ approval, own }: { approval: Approval; own: boolean }) {
  const known = clarity(approval.effects);
  if (known === "exact") return null;
  return (
    <div className={css.unclear}>
      <p>
        <strong>
          {known === "unknown"
            ? `Pharos could not read all of this. It could do anything that ${own ? "you" : "this person"} may do.`
            : "Pharos could not see all of this. A part of it is hidden."}
        </strong>
      </p>
      <p>What a program loads by itself, such as a part of a script, is not checked.</p>
    </div>
  );
}

function Line({ effect }: { effect: Effect }) {
  const { value } = effect.target;
  return (
    <>
      <strong>
        <Hostile>{effectWords(effect, false)}</Hostile>
      </strong>{" "}
      {value ? <Target effect={effect} /> : "something that Pharos could not find out"}
      {effect.certainty !== "exact" && (
        <span className="quiet">
          {effect.certainty === "partial" ? ", and maybe more" : ", as far as Pharos can tell"}
        </span>
      )}
      {short(value) !== value && (
        <details>
          <summary className="small">Show all of it</summary>
          <p className={css.whole}>
            <Hostile>{value}</Hostile>
          </p>
        </details>
      )}
    </>
  );
}

function Facts(given: { approval: Approval; me: Me; own: boolean; zoneName: string }) {
  const { approval, me, own, zoneName } = given;
  const { agent, tool, requested_at, session_id, person } = approval;
  const query = own ? "" : `?${new URLSearchParams({ user: person.id })}`;
  return (
    <dl className={css.facts}>
      <div>
        <dt>Agent</dt>
        <dd>
          <Hostile>{agentName(agent)}</Hostile>
        </dd>
      </div>
      {tool && (
        <div>
          <dt>Tool</dt>
          <dd>
            <Hostile>
              {tool.mcp_server ? `${tool.name} of ${agentName(tool.mcp_server)}` : tool.name}
            </Hostile>
          </dd>
        </div>
      )}
      <div>
        <dt>Asked</dt>
        <dd>
          <time dateTime={requested_at} title={exact(requested_at, zoneName)}>
            {near(requested_at, zoneName)}
          </time>
        </dd>
      </div>
      {(own || me.roles.includes("pharos-security")) && (
        <div>
          <dt>Session</dt>
          <dd>
            <Link href={`/sessions/${encodeURIComponent(session_id)}${query}`} prefetch={false}>
              {own ? "Open the story" : "Open the story, with a reason"}
            </Link>
          </dd>
        </div>
      )}
    </dl>
  );
}

/** Each group, and what it said. */
function Groups(given: { approval: Approval; own: boolean; zoneName: string }) {
  const { approval, own, zoneName } = given;
  return (
    <ul className={css.groups}>
      {approval.approvers.map((group) => {
        const said = approval.decisions.findLast((one) => one.approver === group);
        const state = !said ? "asked" : said.decision === "approved" ? "confirmed" : "stopped";
        const name = group === "self" ? (own ? "You" : approval.person.name) : groupName(group);
        return (
          <li key={group} data-state={approval.status === "expired" && !said ? "quiet" : state}>
            <Sign of={state} />
            <div>
              <p>
                <strong>
                  <Hostile>{name}</Hostile>
                </strong>
                {": "}
                {said ? (
                  <>
                    {said.decision === "approved" ? "approved" : "rejected"} by{" "}
                    <Hostile>{said.person.name}</Hostile>,{" "}
                    <time dateTime={said.decided_at} title={exact(said.decided_at, zoneName)}>
                      {near(said.decided_at, zoneName)}
                    </time>
                    {said.from === "slack" && ", in Slack"}
                  </>
                ) : (
                  "no answer"
                )}
              </p>
              {said?.reason && (
                <blockquote className={css.reason}>
                  <Hostile>{said.reason}</Hostile>
                </blockquote>
              )}
            </div>
          </li>
        );
      })}
    </ul>
  );
}

/** What a yes means. */
function Question(given: { self: boolean; labels: string[]; hours: number }): ReactNode {
  const { self, labels, hours } = given;
  return (
    <>
      {self &&
        (labels.includes("untrusted_content") ? (
          <p className={css.unclear}>
            Only say yes if you asked for this. An agent can be tricked by a text that it read.
          </p>
        ) : (
          <p>Only say yes if you asked for this.</p>
        ))}
      <p>
        A yes allows exactly this action, once, within {count(hours, "hour")} after the last yes.
        When the action or one of its files changes, the yes does not count.
      </p>
    </>
  );
}

function Outcome(given: { approval: Approval; reader: string; zoneName: string }) {
  const { approval, reader, zoneName } = given;
  const { title, next } = outcome(approval, reader, zoneName);
  return (
    <>
      <h2 id="decision">{title}</h2>
      <p>
        <Hostile>{next}</Hostile>
      </p>
      {approval.status === "approved" && (
        <p className="small quiet">
          Time left: {length(new Date().toISOString(), approval.expires_at)}
        </p>
      )}
      {approval.status === "pending" && (
        <p>
          <Button label="Load again" href={`/approvals/${approval.approval_id}`} />
        </p>
      )}
    </>
  );
}
