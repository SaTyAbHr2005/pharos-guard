import type { Metadata } from "next";
import Link from "next/link";
import {
  changeSentence,
  type Difference,
  differences,
  listOf,
  type Stage,
  stagesOf,
  statusOf,
  textDifference,
} from "@/policy";
import { getChange, getMe, getPolicies, type PolicyChange, type PolicyForm } from "@/server/api";
import { zone } from "@/server/person";
import { plain } from "@/text";
import { Button } from "@/ui/astryx";
import { Hostile } from "@/ui/hostile";
import { NoAccess, Problem } from "@/ui/message";
import { Sentence } from "@/ui/sentence";
import { Sign } from "@/ui/signs";
import { When } from "@/ui/when";
import { count, isId } from "@/words";
import parent from "../../page.module.css";
import css from "./page.module.css";
import { Result } from "./result";
import { Work } from "./work";

export const metadata: Metadata = { title: "Change of a policy" };

const FEW = 5; // policies before the list is folded

export default async function ChangePage({ params }: PageProps<"/policies/changes/[id]">) {
  const { id } = await params;
  if (!isId(id, "chg")) return <NoAccess of="change" />;
  // First the number of the newest set, then the change. The other way round, a set that is
  // published in between would count as seen, and nobody saw what it changed.
  const [me, newest, zoneName] = await Promise.all([getMe(), getPolicies(), zone()]);
  const again = `/policies/changes/${id}`;
  if (!me.ok) return <Problem status={me.status} again={again} of="change" />;
  const found = await getChange(id);
  if (!found.ok) return <Problem status={found.status} again={again} of="change" />;

  const change = found.value;
  const [before, after] = [listOf(change.before), listOf(change.after)];
  const own = change.made_by?.id === me.value.user.id;
  const admin = me.value.roles.includes("pharos-admin");
  const { status, stale, test, kind, note } = change;
  const { word, state } = statusOf(status);
  const now = newest.ok ? newest.value.bundle_version : null;
  const forms = new Map<string, PolicyForm>();
  for (const policy of newest.ok ? listOf(newest.value.policies) : []) {
    if (policy.form) forms.set(policy.cedar, policy.form);
  }
  if (change.form && change.cedar) forms.set(change.cedar, change.form);
  const different = differences(before, after, forms);
  const draft = status === "draft" && own;
  const maker = plain(change.made_by?.name ?? "Somebody");
  const open = draft || status === "waiting";
  const may = {
    test: (draft || (status === "waiting" && !own)) && !stale,
    send: draft && !stale && (test !== null || kind === "restore"),
    withdraw: own && open,
    decide: change.may_decide && newest.ok,
    publish: !stale,
    edit: draft && !stale && admin ? `/policies/new?draft=${id}` : null,
  };

  return (
    <article className={css.page}>
      <header className={css.head}>
        <div className={css.where}>
          <nav aria-label="Where you are" className="small quiet">
            <Link href="/policies" prefetch={false}>
              Policies
            </Link>{" "}
            / Change
          </nav>
          <p className={parent.state} data-state={state}>
            <Sign of={state} /> {word}
          </p>
        </div>
        <Sentence parts={[{ text: changeSentence({ ...change, before, after }), mark: null }]} />
        <Stages all={stagesOf(change)} />
      </header>

      {stale && open && (
        <p className={css.careful}>
          A policy in it was changed after this was made, so it cannot be published any more.
          {admin && " Make a new change from it, and test that one."}
        </p>
      )}

      <section aria-labelledby="why">
        <h2 id="why">Why</h2>
        <p className="small quiet">
          {own ? "You" : <Hostile>{maker}</Hostile>} made this at{" "}
          <When at={change.made_at} zoneName={zoneName} />
          {change.sent_at && (
            <>
              , and sent it at <When at={change.sent_at} zoneName={zoneName} />
            </>
          )}
          .
        </p>
        <blockquote className={css.note}>
          <Hostile>{note ?? ""}</Hostile>
        </blockquote>
      </section>

      <section aria-labelledby="what">
        <h2 id="what">{open ? "What changes" : "What it was about"}</h2>
        {different.length === 0 && <p>Nothing is different from the policies of now.</p>}
        <Differences all={different.slice(0, FEW)} />
        {different.length > FEW && (
          <details className={css.more}>
            <summary>Show {count(different.length - FEW, "more policy", "more policies")}</summary>
            <Differences all={different.slice(FEW)} />
          </details>
        )}
      </section>

      <Work
        id={id}
        may={may}
        maker={maker}
        seen={now}
        result={
          test ? (
            <Result test={test} change={change} now={open ? now : null} zoneName={zoneName} />
          ) : (
            <p>
              {kind === "restore"
                ? "It was not tested. An older set needs no test, because it can be urgent."
                : open
                  ? "It was not tested yet."
                  : "It was not tested."}
            </p>
          )
        }
      >
        <Standing change={change} own={own} known={newest.ok} zoneName={zoneName} />
        {admin && status !== "published" && (stale || !open) && (
          <p>
            <Button label="Make a new change from this" href={`/policies/new?from=${id}`} />
          </p>
        )}
      </Work>
    </article>
  );
}

/** The end of a change has a sign of its own. */
const signOf = (name: string, at: Stage["at"]) =>
  at === "now" && name === "Published"
    ? "confirmed"
    : at === "now" && name === "Refused"
      ? "stopped"
      : "quiet";

const Stages = ({ all }: { all: Stage[] }) => (
  <ol className={css.stages} aria-label="Steps of a change">
    {all.map(({ name, at }) => (
      <li key={name} data-at={at} aria-current={at === "now" ? "step" : undefined}>
        <Sign of={at === "done" ? "confirmed" : signOf(name, at)} />
        {name}
        <span className="unseen">
          {at === "done" ? ", done" : at === "now" ? ", it is here" : ", not yet"}
        </span>
      </li>
    ))}
  </ol>
);

/** What this means for the reader now. */
function Standing(given: {
  change: PolicyChange;
  own: boolean;
  /** The newest policies are on this page */
  known: boolean;
  zoneName: string;
}) {
  const { change, own, known, zoneName } = given;
  const { status, stale, test, kind, may_decide } = change;
  const title = (words: string) => <h2 id="next">{words}</h2>;
  switch (status) {
    case "draft":
      return (
        <>
          {title("What to do now")}
          <p>
            {stale
              ? "This draft is too old. Take it back, and make a new one."
              : test || kind === "restore"
                ? "Read it again, then send it. Nobody can change it after that, and somebody else has to publish it."
                : "Test it first. Then you can send it to a second person."}
          </p>
          <p className="small quiet">Only you can see this draft. Nothing is changed yet.</p>
        </>
      );
    case "waiting":
      if (!may_decide) {
        return (
          <>
            {title("Somebody else has to decide")}
            <p>
              {own
                ? "You made this change, so you cannot publish it. Ask another person who looks after the policies or the security."
                : "You cannot decide about this change."}
            </p>
          </>
        );
      }
      return (
        <>
          {title("Your decision")}
          {!known && (
            <p>
              The policies of now could not be loaded, so nobody can decide here. Try again in a
              minute.
            </p>
          )}
          {known && stale && <p>It is too old to be published. You can refuse it.</p>}
          {known && !stale && (
            <p>
              Publishing counts for the whole company. Computers that are on get it within about a
              minute.{" "}
              {kind === "set" &&
                change.mode === "silent" &&
                "This policy stays silent, so it stops nobody yet. "}
              You can go back to an older version later, with a second person again.
            </p>
          )}
        </>
      );
    case "withdrawn":
      return (
        <>
          {title("Taken back")}
          <p>
            {own ? "You took it back." : "The person who made it took it back."} Nothing was
            changed.
          </p>
        </>
      );
    case "refused":
    case "published":
      return (
        <>
          {title(status === "refused" ? "Refused" : "Published")}
          <p>
            <Hostile>{change.decided_by?.name ?? "Somebody"}</Hostile> decided this at{" "}
            <When at={change.decided_at} zoneName={zoneName} />.{" "}
            {status === "refused"
              ? "Nothing was changed."
              : change.bundle_version && `It is in version ${change.bundle_version}.`}
          </p>
          {change.answer && (
            <blockquote className={css.note}>
              <Hostile>{change.answer}</Hostile>
            </blockquote>
          )}
        </>
      );
    default:
      return (
        <>
          {title("How it stands")}
          <p>This page does not know this state. Load it again later.</p>
        </>
      );
  }
}

const Differences = ({ all }: { all: Difference[] }) => (
  <ul className={css.differences}>
    {all.map(({ id, title, before, after, rows, read }) => (
      <li key={id}>
        <h3>
          <Hostile>{title}</Hostile>
        </h3>
        <p className="small quiet">
          {!before
            ? "This policy is new."
            : !after
              ? before.result === "allow" || before.result === "notice"
                ? "This policy goes away. What only this one allowed then needs a yes from the security team."
                : "This policy goes away. What only this one stopped is not stopped any more."
              : rows.length === 0
                ? "Only the text is different. Read it below."
                : read
                  ? "The text is different too. Read it below, because only the text says when it fits."
                  : "Only what is different is here."}{" "}
          <code className={parent.id}>
            <Hostile>{id}</Hostile>
          </code>
        </p>
        {rows.length > 0 && (
          <dl className={css.rows} data-two={before && after ? true : undefined}>
            {rows.map((row) => (
              <div key={row.name}>
                <dt>{row.name}</dt>
                {before && (
                  <dd>
                    {after && <span className="small quiet">Now</span>}
                    <Hostile>{row.before ?? "Only the text says it"}</Hostile>
                  </dd>
                )}
                {after && (
                  <dd>
                    {before && <span className="small quiet">With this change</span>}
                    <Hostile>{row.after ?? "Only the text says it"}</Hostile>
                  </dd>
                )}
              </div>
            ))}
          </dl>
        )}
        <Text before={before?.cedar ?? ""} after={after?.cedar ?? ""} open={read} />
      </li>
    ))}
  </ul>
);

/** The texts line by line. A sign says what goes and what comes. */
function Text({ before, after, open }: { before: string; after: string; open: boolean }) {
  if (before === after) return null;
  return (
    <details open={open}>
      <summary className="small">Show the Cedar text</summary>
      {/* biome-ignore lint/a11y/noNoninteractiveTabindex: it scrolls, so the keyboard has to reach it */}
      <pre className={css.text} tabIndex={0}>
        {textDifference(before, after).map(({ sign, text }, at) => {
          const Line = sign === "+" ? "ins" : sign === "-" ? "del" : "span";
          return (
            // biome-ignore lint/suspicious/noArrayIndexKey: the lines never move
            <Line key={at}>
              {sign} <Hostile>{text}</Hostile>
              {"\n"}
            </Line>
          );
        })}
      </pre>
    </details>
  );
}
