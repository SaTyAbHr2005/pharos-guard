import type { Metadata } from "next";
import Link from "next/link";
import type { ReactNode } from "react";
import { changeSentence, draftOf, formSentence, happens, listOf, modeName } from "@/policy";
import {
  getChange,
  getMe,
  getPolicies,
  getTemplates,
  type Policy,
  type PolicyChange,
  type PolicyTemplates,
} from "@/server/api";
import { one } from "@/server/person";
import { Button } from "@/ui/astryx";
import { Hostile } from "@/ui/hostile";
import { Message, NoAccess, Problem } from "@/ui/message";
import { Busy } from "@/ui/places";
import { isId } from "@/words";
import css from "../page.module.css";
import { FormEditor, Short, TextEditor } from "./editor";

export const metadata: Metadata = { title: "Make a change" };

const EXAMPLE = `@id("company.my_policy")
@title("")
@on_deny("block")
@what("")
@why("")
@next("")
forbid (principal, action == Pharos::Action::"send_external", resource)
when { true };
`;
const WAYS = "/policies/new";

/** Everything that starts a change, by what is in the address. */
export default async function NewChangePage({ searchParams }: PageProps<"/policies/new">) {
  const asked = await searchParams;
  const me = await getMe();
  if (!me.ok) return <Problem status={me.status} again={WAYS} />;
  if (!me.value.roles.includes("pharos-admin")) return <NoAccess of="page" />;
  const [draft, from] = [one(asked, "draft"), one(asked, "from")];
  const old = draft ?? from;
  if (old && !isId(old, "chg")) return <NoAccess of="change" />;
  const [found, given, before] = await Promise.all([
    getPolicies(),
    getTemplates(),
    old ? getChange(old) : null,
  ]);
  if (!found.ok) return <Problem status={found.status} again={WAYS} />;
  if (!given.ok) return <Problem status={given.status} again={WAYS} />;
  if (before && !before.ok) return <Problem status={before.status} again={WAYS} of="change" />;
  if (found.value.bundle_version === null) {
    return (
      <Message title="There is no set of policies yet.">
        <p>The first one comes from the operator of the server. Then you can change it here.</p>
      </Message>
    );
  }
  const policies = listOf(found.value.policies);
  const all = given.value;
  const known = { agents: listOf(all.agents), groups: listOf(all.groups) };

  if (before) {
    const change = before.value;
    if (draft && (change.status !== "draft" || change.made_by.id !== me.value.user.id)) {
      return <NoAccess of="draft" />;
    }
    return <Again change={change} own={Boolean(draft)} policies={policies} known={known} />;
  }

  const version = Number(one(asked, "restore"));
  if (Number.isSafeInteger(version) && version > 0) {
    return (
      <Page title={`Go back to version ${version}`}>
        <Back version={version} change={null} note="" />
      </Page>
    );
  }

  const way = one(asked, "way");
  const policy = policies.find((some) => some.id === one(asked, "policy"));
  if (one(asked, "policy") !== undefined && !policy) return <NoAccess of="policy" />;
  if (policy && way === "form" && policy.form) {
    return (
      <Page title={policy.title || policy.id} lead="Change what this policy does.">
        <FormEditor
          change={null}
          note=""
          policy={policy.id}
          start={draftOf(policy.form)}
          startMode={policy.mode}
          blanks={[]}
          known={known}
          cedar={policy.cedar}
        />
      </Page>
    );
  }
  if (policy && way === "text") {
    return (
      <Page title={policy.title || policy.id} lead="Change the text of this policy.">
        <TextEditor
          change={null}
          note=""
          policy={policy.id}
          start={policy.cedar}
          startMode={policy.mode}
        />
      </Page>
    );
  }
  if (policy) return <Existing policy={policy} />;

  const template = listOf(all.templates).find((some) => some.id === one(asked, "template"));
  if (template || way === "form") {
    return (
      <Page
        title={template?.title ?? "A new policy"}
        lead={
          template?.about ?? "Fill in the parts that you need. All of them have to fit together."
        }
      >
        <FormEditor
          change={null}
          note=""
          policy={null}
          start={draftOf(template?.form ?? null, listOf(template?.blanks))}
          startMode="silent"
          blanks={listOf(template?.blanks)}
          known={known}
          cedar={null}
        />
      </Page>
    );
  }
  const builtIn = listOf(all.built_in).find((some) => some.id === one(asked, "built_in"));
  if (builtIn || way === "text") {
    return (
      <Page
        title={builtIn ? builtIn.title || builtIn.id : "A new policy in Cedar"}
        lead={
          builtIn
            ? "This policy comes with Pharos and is not in use. You can take it as it is."
            : "For people who know Cedar. Pharos checks the text before it saves it."
        }
      >
        <TextEditor
          change={null}
          note=""
          policy={builtIn?.id ?? null}
          start={builtIn?.cedar ?? EXAMPLE}
          startMode="silent"
        />
      </Page>
    );
  }
  return <Ways all={all} />;
}

function Page({ title, lead, children }: { title: string; lead?: string; children: ReactNode }) {
  return (
    <div className={css.page}>
      <header>
        <nav aria-label="Where you are" className="small quiet">
          <Link href="/policies" prefetch={false}>
            Policies
          </Link>{" "}
          /{" "}
          <Link href={WAYS} prefetch={false}>
            Make a change
          </Link>
        </nav>
        <h1>
          <Hostile>{title}</Hostile>
        </h1>
        {lead && (
          <p>
            <Hostile>{lead}</Hostile>
          </p>
        )}
      </header>
      {children}
    </div>
  );
}

/** The first choice: what to start from. */
function Ways({ all }: { all: PolicyTemplates }) {
  const [templates, builtIn] = [listOf(all.templates), listOf(all.built_in)];
  return (
    <div className={css.page}>
      <header>
        <nav aria-label="Where you are" className="small quiet">
          <Link href="/policies" prefetch={false}>
            Policies
          </Link>{" "}
          / Make a change
        </nav>
        <h1>Make a change</h1>
        <p className="small quiet">
          This makes a draft. You test it on past events, and a second person publishes it. To
          change a policy that counts now, open it in the{" "}
          <Link href="/policies" prefetch={false}>
            list of policies
          </Link>
          .
        </p>
      </header>
      <section aria-labelledby="templates">
        <h2 id="templates">Start from a template</h2>
        {templates.length === 0 && <p>There is no template.</p>}
        <ul className={css.ways}>
          {templates.map(({ id, title, about }) => (
            <Way key={id} to={{ template: id }} title={title} about={about} />
          ))}
        </ul>
      </section>
      {builtIn.length > 0 && (
        <section aria-labelledby="built-in">
          <h2 id="built-in">Policies of Pharos that are not in use</h2>
          <ul className={css.ways}>
            {builtIn.map(({ id, title }) => (
              <Way key={id} to={{ built_in: id }} title={title || id} about={id} />
            ))}
          </ul>
        </section>
      )}
      <section aria-labelledby="own">
        <h2 id="own">Start from nothing</h2>
        <ul className={css.ways}>
          <Way to={{ way: "form" }} title="An empty form" about="You choose each part yourself." />
          <Way
            to={{ way: "text" }}
            title="Cedar text"
            about="For people who know Cedar, the language of the policies."
          />
        </ul>
      </section>
    </div>
  );
}

const Way = (given: { to: Record<string, string>; title: string; about: string }) => (
  <li>
    <Link href={`${WAYS}?${new URLSearchParams(given.to)}`} prefetch={false}>
      <Hostile>{given.title}</Hostile>
      <Busy />
    </Link>
    <p className="small quiet">
      <Hostile>{given.about}</Hostile>
    </p>
  </li>
);

/** What can be done with a policy that counts now. */
function Existing({ policy }: { policy: Policy }) {
  const { id, form, mode } = policy;
  const other = mode === "silent" ? "enforce" : "silent";
  const edit = (way: string) => `${WAYS}?${new URLSearchParams({ policy: id, way })}`;
  return (
    <Page title={policy.title || id}>
      <section aria-labelledby="now">
        <h2 id="now">Now</h2>
        <p>
          {happens(policy).words}. {modeName(mode)}.
        </p>
        {form && (
          <p>
            <Hostile>{formSentence(form)}</Hostile>
          </p>
        )}
      </section>
      <section aria-labelledby="what">
        <h2 id="what">Change what it does</h2>
        <div className={css.buttons}>
          {form && <Button label="Change the form" href={edit("form")} />}
          <Button label="Change the Cedar text" href={edit("text")} />
        </div>
        {form && (
          <p className="small quiet">After a change of the text, it has no form any more.</p>
        )}
      </section>
      <section aria-labelledby="switch">
        <h2 id="switch">{other === "silent" ? "Make it silent" : "Enforce it"}</h2>
        <Switch policy={policy} change={null} note="" />
      </section>
      <section aria-labelledby="remove">
        <h2 id="remove">Remove it</h2>
        <Remove policy={policy} change={null} note="" />
      </section>
    </Page>
  );
}

const allows = (policy: Pick<Policy, "result"> | undefined) =>
  policy?.result === "allow" || policy?.result === "notice";

interface Old {
  change: string | null;
  note: string;
}

function Switch({ policy, change, note }: Old & { policy: Policy }) {
  const to = policy.mode === "silent" ? "enforce" : "silent";
  return (
    <Short
      change={change}
      note={note}
      hidden={{ way: "mode", policy: policy.id, mode: to }}
      label={
        to === "silent" ? "Save a draft that makes it silent" : "Save a draft that enforces it"
      }
    >
      <p>
        {to === "enforce"
          ? "Then it counts for everybody. Look at its silent results first."
          : allows(policy)
            ? "Then it allows nothing any more. What no other policy allows then needs a yes from the security team."
            : "Then it stops nobody any more. It only writes down what it would have done."}
      </p>
    </Short>
  );
}

const Remove = ({ policy, change, note }: Old & { policy: Policy }) => (
  <Short
    change={change}
    note={note}
    hidden={{ way: "remove", policy: policy.id }}
    label="Save a draft that removes it"
  >
    <p>
      {allows(policy)
        ? "Then it allows nothing any more. What no other policy allows then needs a yes from the security team."
        : "Then it stops nothing any more, and nothing is written down about it. Silent keeps the numbers."}
    </p>
  </Short>
);

const Back = ({ version, change, note }: Old & { version: number }) => (
  <Short
    change={change}
    note={note}
    hidden={{ way: "restore", version: String(version) }}
    label={`Save a draft that goes back to version ${version}`}
  >
    <p>
      All policies are then as they were in version {version}. The set gets a new number. The next
      page shows what is different. A second person has to publish it, but no test is needed.
    </p>
  </Short>
);

/** Go on with a draft, or start again from a change that was closed. */
function Again(given: {
  change: PolicyChange;
  /** It is a draft that is changed, not copied */
  own: boolean;
  policies: Policy[];
  known: { agents: string[]; groups: string[] };
}) {
  const { change, own, policies, known } = given;
  const old = { change: own ? change.change_id : null, note: change.note ?? "" };
  const policy = policies.find((some) => some.id === change.policy_id);
  const title = changeSentence(change);
  if (change.kind === "restore" && change.restore_version) {
    return (
      <Page title={title}>
        <Back version={change.restore_version} {...old} />
      </Page>
    );
  }
  const gone = (
    <Page title={title}>
      <p>This policy is not in use any more, so there is nothing to change.</p>
    </Page>
  );
  if (change.kind === "remove") {
    if (!policy) return gone;
    return (
      <Page title={title}>
        <Remove policy={policy} {...old} />
      </Page>
    );
  }
  const startMode = change.mode ?? "silent";
  if (change.form) {
    return (
      <Page title={title}>
        <FormEditor
          {...old}
          policy={policy?.id ?? null}
          start={draftOf(change.form)}
          startMode={startMode}
          blanks={[]}
          known={known}
          cedar={change.cedar}
        />
      </Page>
    );
  }
  // Only the mode, when the text is the one from before
  if (!change.cedar || listOf(change.before)[0]?.cedar === change.cedar) {
    if (!policy) return gone;
    if (policy.mode === change.mode) {
      return (
        <Page title={title}>
          <p>This policy is {modeName(policy.mode).toLowerCase()} already.</p>
        </Page>
      );
    }
    return (
      <Page title={title}>
        <Switch policy={policy} {...old} />
      </Page>
    );
  }
  return (
    <Page title={title}>
      <TextEditor
        {...old}
        policy={policy?.id ?? change.policy_id}
        start={change.cedar}
        startMode={startMode}
      />
    </Page>
  );
}
