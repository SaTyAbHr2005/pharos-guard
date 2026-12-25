import type { Metadata } from "next";
import Link from "next/link";
import { getMe, getReports, type Report, type ReportResult } from "@/server/api";
import { one, zone } from "@/server/person";
import { clock, day, exact } from "@/time";
import { Button } from "@/ui/astryx";
import { Hostile } from "@/ui/hostile";
import { Message, NoAccess, Problem } from "@/ui/message";
import { Busy } from "@/ui/places";
import { ANSWERS, count, policyName, REASONS, reportWords, toolWords } from "@/words";
import { Answers } from "./answers";
import css from "./page.module.css";

export const metadata: Metadata = { title: "Reports" };

const FILTERS = { open: "Open", closed: "Closed", all: "All" } as const;
type Filter = keyof typeof FILTERS;
const NOTHING: Record<Filter, string> = {
  open: "No report is open.",
  closed: "No report is closed.",
  all: "There are no reports.",
};
const FORM = "close-report";

const addressOf = (status: Filter, cursor?: string | null) => {
  const query = new URLSearchParams({
    ...(status !== "open" && { status }),
    ...(cursor && { cursor }),
  });
  return query.size ? `/reports?${query}` : "/reports";
};

export default async function ReportsPage({ searchParams }: PageProps<"/reports">) {
  const asked = await searchParams;
  const wanted = one(asked, "status") ?? "";
  const status = Object.hasOwn(FILTERS, wanted) ? (wanted as Filter) : "open";
  const cursor = one(asked, "cursor");
  const [me, zoneName] = await Promise.all([getMe(), zone()]);
  if (!me.ok) return <Problem status={me.status} again="/reports" />;
  if (!me.value.roles.includes("pharos-security")) return <NoAccess />;
  const found = await getReports({ status, cursor });
  if (!found.ok) return <Problem status={found.status} again="/reports" />;
  const { reports, policies, next_cursor } = found.value;

  return (
    <div className={css.page}>
      <header>
        <h1>Reports</h1>
        <p className="small quiet">
          What people said about stops that were wrong for them. A report changes nothing by itself.
          Opening the session of somebody else needs a reason.
        </p>
      </header>
      {policies.length > 0 && (
        <section aria-labelledby="policies">
          <h2 id="policies">Policies with open reports</h2>
          <ul className={css.policies}>
            {policies.map(({ policy_id, open }) => (
              <li key={policy_id}>
                <span>
                  <Hostile>{policyName(policy_id)}</Hostile>
                </span>
                <span className="quiet">{count(open, "open report")}</span>
              </li>
            ))}
          </ul>
        </section>
      )}
      <section aria-labelledby="list">
        <h2 id="list" className="unseen">
          {FILTERS[status]} reports
        </h2>
        <nav className={css.filters} aria-label="Which reports">
          {(Object.keys(FILTERS) as Filter[]).map((name) => (
            <Link
              key={name}
              href={addressOf(name)}
              prefetch={false}
              aria-current={name === status ? "true" : undefined}
            >
              {FILTERS[name]}
              <Busy />
            </Link>
          ))}
        </nav>
        <Answers key={`${status} ${cursor}`} id={FORM}>
          {reports.length === 0 ? (
            <Message inside title={cursor ? "There are no more reports." : NOTHING[status]}>
              <p>People can report a stop in the story of their own session.</p>
            </Message>
          ) : (
            <ul>
              {reports.map((report) => (
                <Line
                  key={report.report_id}
                  report={report}
                  own={report.user.id === me.value.user.id}
                  zoneName={zoneName}
                />
              ))}
            </ul>
          )}
        </Answers>
        {next_cursor && (
          <p className={css.more}>
            <Link href={addressOf(status, next_cursor)} prefetch={false}>
              Show older reports
            </Link>
          </p>
        )}
      </section>
    </div>
  );
}

function Line({ report, own, zoneName }: { report: Report; own: boolean; zoneName: string }) {
  const { report_id, at, user, session_id, tool, note, policy_ids, closed_at } = report;
  const when = `${day(at, zoneName)}, ${clock(at, zoneName)}`;
  const query = own ? "" : `?${new URLSearchParams({ user: user.id })}`;
  return (
    <li data-report={report_id} tabIndex={-1} className={css.report}>
      <h3>
        {tool ? `Wanted to ${toolWords(tool.kind).wanted}` : "Sent a message to the agent"}
        {tool && (
          <span className="quiet">
            {" "}
            with <Hostile>{tool.name}</Hostile>
          </span>
        )}
      </h3>
      <p className="small quiet">
        <Hostile>{user.name}</Hostile>,{" "}
        <time dateTime={at} title={exact(at, zoneName)}>
          {when}
        </time>
      </p>
      <p className="small">
        <Policies ids={policy_ids} code={report.reason_code ?? ""} />
      </p>
      {note ? (
        <blockquote className={css.note}>
          <Hostile>{note}</Hostile>
        </blockquote>
      ) : (
        <p className="small quiet">There is no note.</p>
      )}
      <p>
        <Link
          href={`/sessions/${encodeURIComponent(session_id)}${query}`}
          prefetch={false}
          className="small"
        >
          Open the session
          <span className="unseen">
            {" "}
            of <Hostile>{user.name}</Hostile>, {when}
          </span>
          <Busy />
        </Link>
      </p>
      {report.status === "open" ? (
        <fieldset className={css.choices} data-no-print>
          <legend className="small quiet">Close it with an answer:</legend>
          {(Object.keys(ANSWERS) as ReportResult[]).map((result) => (
            <Button
              key={result}
              type="submit"
              form={FORM}
              name="close"
              value={`${report_id} ${result}`}
              label={ANSWERS[result].button}
            />
          ))}
        </fieldset>
      ) : (
        <p className="small">
          <strong>Closed{closed_at && ` on ${day(closed_at, zoneName)}`}.</strong>{" "}
          {reportWords(report)}
        </p>
      )}
    </li>
  );
}

/** Which policies stopped it, or why Pharos did it without one. */
function Policies({ ids, code }: { ids: string[]; code: string }) {
  if (ids.length === 0) {
    const words = Object.hasOwn(REASONS, code) ? REASONS[code] : undefined;
    return (
      <>
        No policy. <Hostile>{words?.why ?? code}</Hostile>
      </>
    );
  }
  return (
    <>
      {ids.length === 1 ? "Policy" : "Policies"}:{" "}
      <Hostile>{ids.map(policyName).join(", ")}</Hostile>
    </>
  );
}
