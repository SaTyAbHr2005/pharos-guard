import type { Metadata } from "next";
import Link from "next/link";
import {
  changeSentence,
  happens,
  listOf,
  modeName,
  silentWords,
  statusOf,
  wouldHappen,
} from "@/policy";
import {
  type ChangeSummary,
  getChanges,
  getMe,
  getPolicies,
  getSilent,
  getVersions,
  type Policy,
  type PolicyVersion,
  type SilentPolicy,
} from "@/server/api";
import { one, zone } from "@/server/person";
import { Button } from "@/ui/astryx";
import { Hostile } from "@/ui/hostile";
import { Message, NoAccess, Problem } from "@/ui/message";
import { Busy } from "@/ui/places";
import { Sign } from "@/ui/signs";
import { When } from "@/ui/when";
import { agentName, count, effectName } from "@/words";
import list from "../reports/page.module.css";
import css from "./page.module.css";

export const metadata: Metadata = { title: "Policies" };

const FILTERS = {
  open: { name: "Open", none: "No change is open." },
  decided: { name: "Decided", none: "No change was decided." },
} as const;
type Filter = keyof typeof FILTERS;

const addressOf = (values: Record<string, string | null | undefined>) => {
  const query = new URLSearchParams();
  for (const [name, value] of Object.entries(values)) if (value) query.set(name, value);
  return query.size ? `/policies?${query}` : "/policies";
};

export default async function PoliciesPage({ searchParams }: PageProps<"/policies">) {
  const asked = await searchParams;
  const me = await getMe();
  if (!me.ok) return <Problem status={me.status} again="/policies" />;
  const admin = me.value.roles.includes("pharos-admin");
  if (!admin && !me.value.roles.includes("pharos-security")) return <NoAccess of="page" />;
  const filter: Filter = one(asked, "changes") === "decided" ? "decided" : "open";
  const cursor = one(asked, "cursor");
  const older = Number(one(asked, "before"));
  const before = Number.isSafeInteger(older) && older > 0 ? older : undefined;
  const [found, changes, silent, versions, zoneName] = await Promise.all([
    getPolicies(),
    getChanges({ status: filter, cursor }),
    getSilent(),
    getVersions({ before }),
    zone(),
  ]);
  if (!found.ok) return <Problem status={found.status} again="/policies" />;
  const { bundle_version, published_at } = found.value;
  const policies = listOf(found.value.policies);
  const [quiet, active] = [
    policies.filter((some) => some.mode === "silent"),
    policies.filter((some) => some.mode !== "silent"),
  ];

  return (
    <div className={css.page}>
      <header>
        <h1>Policies</h1>
        <p className="small quiet">
          They say what agents may do in <Hostile>{me.value.company.name}</Hostile>.{" "}
          {bundle_version !== null && (
            <>
              Version {bundle_version}, published at <When at={published_at} zoneName={zoneName} />.
            </>
          )}{" "}
          {quiet.length > 0 && (
            <a href="#silent">{count(quiet.length, "policy is", "policies are")} silent.</a>
          )}
        </p>
        {admin && bundle_version !== null && (
          <div className={css.buttons}>
            <Button label="Make a change" href="/policies/new" variant="primary" />
          </div>
        )}
      </header>

      <section aria-labelledby="changes">
        <h2 id="changes">Changes</h2>
        <nav className={list.filters} aria-label="Which changes">
          {(Object.keys(FILTERS) as Filter[]).map((name) => (
            <Link
              key={name}
              href={addressOf({ changes: name === "open" ? null : name })}
              prefetch={false}
              aria-current={name === filter ? "true" : undefined}
            >
              {FILTERS[name].name}
              <Busy />
            </Link>
          ))}
        </nav>
        {changes.ok ? (
          <Changes
            all={listOf(changes.value.changes)}
            reader={me.value.user.id}
            none={cursor ? "There are no more changes." : FILTERS[filter].none}
            zoneName={zoneName}
          />
        ) : (
          <p>The changes could not be loaded right now. Try again in a minute.</p>
        )}
        {changes.ok && changes.value.next_cursor && (
          <p className={css.more}>
            <Link
              href={addressOf({
                changes: filter === "open" ? null : filter,
                cursor: changes.value.next_cursor,
              })}
              prefetch={false}
            >
              Show older changes
            </Link>
          </p>
        )}
      </section>

      {bundle_version === null ? (
        <Message inside title="There is no set of policies yet.">
          <p>The first one comes from the operator of the server.</p>
        </Message>
      ) : (
        <section aria-labelledby="now">
          <h2 id="now">What counts now</h2>
          <p className="small quiet">When more than one fits, the strictest counts.</p>
          {active.length === 0 && <p>No policy is enforced.</p>}
          <ul className={css.policies}>
            {active.map((policy) => (
              <Line key={policy.id} policy={policy} admin={admin} />
            ))}
          </ul>
        </section>
      )}

      {quiet.length > 0 && (
        <section aria-labelledby="silent">
          <h2 id="silent">Silent policies</h2>
          <p className="small quiet">
            They stop nothing. This is what they would have done in the last 30 days.
          </p>
          {!silent.ok && <p>The numbers of the silent policies could not be loaded right now.</p>}
          <ul className={css.policies}>
            {quiet.map((policy) => (
              <Line
                key={policy.id}
                policy={policy}
                admin={admin}
                {...(silent.ok && {
                  silent:
                    listOf(silent.value.policies).find((some) => some.id === policy.id) ?? null,
                })}
                zoneName={zoneName}
              />
            ))}
          </ul>
        </section>
      )}

      <section aria-labelledby="versions">
        <h2 id="versions">Older versions</h2>
        {versions.ok ? (
          <Versions
            all={listOf(versions.value.versions)}
            now={bundle_version}
            admin={admin}
            zoneName={zoneName}
          />
        ) : (
          <p>The older versions could not be loaded right now. Try again in a minute.</p>
        )}
        {versions.ok && versions.value.next_before && (
          <p className={css.more}>
            <Link
              href={`${addressOf({ before: String(versions.value.next_before) })}#versions`}
              prefetch={false}
            >
              Show older versions
            </Link>
          </p>
        )}
      </section>
    </div>
  );
}

/** What waits for the reader comes first, and is marked. */
function Changes(given: { all: ChangeSummary[]; reader: string; none: string; zoneName: string }) {
  const { all, reader, none, zoneName } = given;
  if (all.length === 0) return <p>{none}</p>;
  const sorted = [
    ...all.filter((some) => some.may_decide),
    ...all.filter((some) => !some.may_decide),
  ];
  return (
    <ul className={css.changes}>
      {sorted.map((change) => {
        const { word, state } = statusOf(change.status);
        const own = change.made_by?.id === reader;
        return (
          <li key={change.change_id} data-mine={change.may_decide || undefined}>
            <p>
              <Link
                href={`/policies/changes/${encodeURIComponent(change.change_id)}`}
                prefetch={false}
              >
                <Hostile>{changeSentence(change)}</Hostile>
                <Busy />
              </Link>
            </p>
            <p className="small quiet">
              {own ? (
                "Made by you"
              ) : (
                <>
                  Made by <Hostile>{change.made_by?.name ?? "somebody"}</Hostile>
                </>
              )}
              , <When at={change.sent_at ?? change.made_at} zoneName={zoneName} />
              {change.stale && ". The policies have changed since then"}
            </p>
            <p className={css.state} data-state={state}>
              <Sign of={state} /> {change.may_decide ? "Waits for you" : word}
            </p>
          </li>
        );
      })}
    </ul>
  );
}

function Line(given: {
  policy: Policy;
  admin: boolean;
  /** Null when the server has no numbers for it, and missing when they did not come */
  silent?: SilentPolicy | null;
  zoneName?: string;
}) {
  const { policy, admin, silent, zoneName = "UTC" } = given;
  const { id, title, message, cedar, built_in } = policy;
  const { words, state } = happens(policy);
  return (
    <li>
      <details>
        <summary>
          <span className={css.title}>
            <Hostile>{title || id}</Hostile>
          </span>
          <span className={css.does}>
            <Sign of={state} />{" "}
            <span>
              <Hostile>{policy.mode === "silent" ? wouldHappen(policy) : words}</Hostile>
            </span>
          </span>
        </summary>
        <div className={css.inside}>
          {message && (
            <p>
              <Hostile>
                {[message.what, message.why, message.next].filter(Boolean).join(" ")}
              </Hostile>
            </p>
          )}
          <p className="small quiet">
            {modeName(policy.mode)}. <code className={css.id}>{id}</code>
            {built_in ? ". It comes with Pharos." : ". Your company made or changed it."}
          </p>
          <details>
            <summary className="small">Show the Cedar text</summary>
            {/* biome-ignore lint/a11y/noNoninteractiveTabindex: it scrolls, so the keyboard has to reach it */}
            <pre className={css.cedar} tabIndex={0}>
              <Hostile>{cedar ?? ""}</Hostile>
            </pre>
          </details>
          {admin && (
            <p>
              <Link href={`/policies/new?${new URLSearchParams({ policy: id })}`} prefetch={false}>
                Change this policy
                <span className="unseen">: {title || id}</span>
              </Link>
            </p>
          )}
        </div>
      </details>
      {silent !== undefined && <Silent of={silent} zoneName={zoneName} />}
    </li>
  );
}

function Silent({ of, zoneName }: { of: SilentPolicy | null; zoneName: string }) {
  if (!of) return <p className="small">There are no numbers for it yet.</p>;
  const parts = [
    {
      name: "Agents",
      all: listOf(of.agents).map((some) => ({ ...some, name: agentName(some.name) })),
    },
    {
      name: "Kinds of action",
      all: listOf(of.effects).map((some) => ({ ...some, name: effectName(some.name) })),
    },
  ].filter((part) => part.all.length > 0);
  return (
    <div className={css.silent}>
      <p>
        {silentWords(of)}
        {of.since && (
          <span className="small quiet">
            {" "}
            Silent since <When at={of.since} zoneName={zoneName} />.
          </span>
        )}
      </p>
      {of.few_people && (
        <p className="small quiet">Fewer than 5 people did this, so only the numbers are here.</p>
      )}
      {parts.map((part) => (
        <p key={part.name} className="small">
          <span className="quiet">{part.name}: </span>
          <Hostile>
            {part.all
              .map((some) => `${some.name} (${Number(some.count).toLocaleString("en")})`)
              .join(", ")}
          </Hostile>
        </p>
      ))}
    </div>
  );
}

function Versions(given: {
  all: PolicyVersion[];
  now: number | null;
  admin: boolean;
  zoneName: string;
}) {
  const { all, now, admin, zoneName } = given;
  if (all.length === 0) return <p>There is no older version.</p>;
  return (
    <ul className={css.versions}>
      {all.map(({ bundle_version, published_at, policies, change }) => (
        <li key={bundle_version}>
          <p>
            <strong>Version {bundle_version}</strong>
            {bundle_version === now && " counts now"}
          </p>
          <p className="small quiet">
            <When at={published_at} zoneName={zoneName} />, {count(policies, "policy", "policies")}.{" "}
            {change ? (
              <Link
                href={`/policies/changes/${encodeURIComponent(change.change_id)}`}
                prefetch={false}
              >
                <Hostile>{madeBy(change)}</Hostile>
              </Link>
            ) : (
              "Published by an operator."
            )}
          </p>
          {admin && bundle_version !== now && (
            <p className="small">
              <Link href={`/policies/new?restore=${bundle_version}`} prefetch={false}>
                Go back to this version<span className="unseen">: {bundle_version}</span>
              </Link>
            </p>
          )}
        </li>
      ))}
    </ul>
  );
}

function madeBy({ kind, title, policy_id }: NonNullable<PolicyVersion["change"]>): string {
  if (kind === "restore") return "Went back to an older version";
  return `${kind === "remove" ? "Removed" : "Set"} “${title || policy_id || "a policy"}”`;
}
