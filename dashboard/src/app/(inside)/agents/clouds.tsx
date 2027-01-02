import type { Answer, Vendor } from "@/server/api";
import { plain, short } from "@/text";
import { Hostile } from "@/ui/hostile";
import { Sign } from "@/ui/signs";
import { When } from "@/ui/when";
import {
  arrives,
  dayWords,
  FILL_IN,
  onlyRead,
  serverWords,
  type Trouble,
  tookWords,
  toolLine,
  troubles,
} from "@/vendor";
import { agentName, count, EFFECT_NAMES, LEVELS } from "@/words";
import css from "./clouds.module.css";
import { Line } from "./line";

const FEW = 10; // tools that are seen at once
const TALK = ["submit_prompt", "receive_result"]; // no effects of a tool

/** How the connections to the clouds of vendors are doing. */
export function Clouds({
  found,
  zoneName,
}: {
  found: Answer<{ vendors: Vendor[] }>;
  zoneName: string;
}) {
  return (
    <section aria-labelledby="clouds" className={css.clouds}>
      <header>
        <h2 id="clouds">Connections to vendor clouds</h2>
        <p className="small quiet">
          Most clouds ask Pharos before a message, a tool call or a file goes on. From the others,
          Pharos can only read afterwards what happened.
        </p>
      </header>
      {!found.ok && <p>The connections could not be loaded right now. Try again in a minute.</p>}
      {found.ok && found.value.vendors.length === 0 && (
        <p>
          No vendor cloud has asked Pharos yet. The person who runs the server of Pharos can connect
          one.
        </p>
      )}
      {found.ok &&
        found.value.vendors.map((vendor) =>
          onlyRead(vendor) ? (
            <Records key={vendor.vendor} vendor={vendor} zoneName={zoneName} />
          ) : (
            <Cloud key={vendor.vendor} vendor={vendor} zoneName={zoneName} />
          ),
        )}
    </section>
  );
}

function Cloud({ vendor, zoneName }: { vendor: Vendor; zoneName: string }) {
  const { last_request_at, last_verdict_ms, today, history, tools_unknown } = vendor;
  const state = arrives(vendor);
  const wrong = troubles(vendor);
  const numbers = [
    ["Asked today", today.requests],
    ["Stopped today", today.denied],
    ["Refused today", today.refused],
  ] as const;
  return (
    <article className={css.cloud}>
      <header>
        <h3>
          <Hostile>{agentName(vendor.vendor)}</Hostile>
        </h3>
        <p className={css.state} data-state={state.good ? "good" : "asked"}>
          <Sign of={state.good ? "quiet" : "asked"} /> {state.words}
        </p>
        {last_request_at && (
          <p className="small quiet">
            The last request came at <When at={last_request_at} zoneName={zoneName} />.
            {last_verdict_ms !== null && ` The last answer took ${tookWords(last_verdict_ms)}.`}
          </p>
        )}
      </header>
      <dl className={css.numbers}>
        {numbers.map(([name, number]) => (
          <div key={name}>
            <dt>{name}</dt>
            <dd>{number.toLocaleString("en")}</dd>
          </div>
        ))}
      </dl>
      <p className="small quiet">{dayWords(zoneName)}</p>
      {history?.last_run_at && (
        <p className="small quiet">
          The history was read last at <When at={history.last_run_at} zoneName={zoneName} />. So far
          it brought {count(history.events, "event")}.
        </p>
      )}
      <Wrong list={wrong} />
      <section>
        <h4>What Pharos cannot see</h4>
        {vendor.vendor === "copilot_studio" ? (
          <p>
            When Pharos does not answer within a second, the vendor lets the tool run or blocks it.
            An admin chose that for each environment. An environment without this setup never asks,
            and neither do classic agents. The requests do not say any of that, so look at it in the
            Power Platform admin center.
          </p>
        ) : (
          <p>
            When Pharos does not answer in time, the vendor lets the request through or blocks it.
            An admin chose that at the vendor. The checks can also be on trial there, and then
            nothing is really stopped. The requests say neither, so look at both in the settings of
            the hook at the vendor.
          </p>
        )}
      </section>
      {tools_unknown.length > 0 && <Tools of={tools_unknown} />}
    </article>
  );
}

/** A vendor that never asks. Nothing here may sound as if Pharos could stop something. */
function Records({ vendor, zoneName }: { vendor: Vendor; zoneName: string }) {
  const { history } = vendor;
  return (
    <article className={css.cloud}>
      <header>
        <h3>
          <Hostile>{agentName(vendor.vendor)}</Hostile>
        </h3>
        <p className={css.state}>
          <Sign of="monitor_only" /> {LEVELS.monitor_only.name}. {LEVELS.monitor_only.means}
        </p>
        {history?.last_run_at && (
          <p className="small quiet">
            The records were read last at <When at={history.last_run_at} zoneName={zoneName} />. So
            far they brought {count(history.events, "event")}.
          </p>
        )}
      </header>
      <Wrong list={troubles(vendor)} />
      <section>
        <h4>What Pharos cannot see</h4>
        <p>
          The vendor writes its records down later, usually within half an hour, and keeps them for
          30 days. The answers of the model are not kept here. What a file holds is not in the
          records, only its name.
        </p>
      </section>
    </article>
  );
}

function Wrong({ list }: { list: Trouble[] }) {
  if (list.length === 0) return null;
  return (
    <section>
      <h4>What to look at</h4>
      <ul className={css.wrong}>
        {list.map(({ id, what, means, next }) => (
          <li key={id}>
            <p>
              <strong>
                <Hostile>{what}</Hostile>
              </strong>{" "}
              {means}
            </p>
            <p>What to do: {next}</p>
          </li>
        ))}
      </ul>
    </section>
  );
}

function Tools({ of }: { of: Vendor["tools_unknown"] }) {
  const sorted = [...of].sort((one, other) => other.count - one.count);
  const list = (some: Vendor["tools_unknown"]) => (
    <ul className={css.tools}>
      {some.map((one) => (
        <li key={JSON.stringify([one.server, one.tool])}>
          <Tool of={one} />
        </li>
      ))}
    </ul>
  );
  const effects = Object.entries(EFFECT_NAMES).filter(([id]) => !TALK.includes(id));
  return (
    <section>
      <h4>Tools without a description</h4>
      <p>
        Pharos does not know what these tools do, so their effect counts as unknown. The person who
        runs the server can add a line for each to <code>mcp_tools</code> in the settings, and
        publish them.
      </p>
      <details className={css.words}>
        <summary>What to write for “{FILL_IN}”</summary>
        <p className="small">One or more of these. Ask somebody who knows the tool.</p>
        <dl>
          {effects.map(([id, name]) => (
            <div key={id}>
              <dt>
                <code>{id}</code>
              </dt>
              <dd>{name}</dd>
            </div>
          ))}
        </dl>
      </details>
      {list(sorted.slice(0, FEW))}
      {sorted.length > FEW && (
        <details className={css.more}>
          <summary>Show {count(sorted.length - FEW, "more tool")}</summary>
          {list(sorted.slice(FEW))}
        </details>
      )}
    </section>
  );
}

function Tool({ of }: { of: Vendor["tools_unknown"][number] }) {
  const { server, tool, count: number } = of;
  const about = serverWords(server);
  return (
    <details>
      <summary>
        <span className={css.name}>
          <Hostile>{short(tool, 80, 20)}</Hostile>
        </span>
        <span className="small quiet">{count(number, "time")}</span>
        <span className={`small quiet ${css.server}`}>
          <Hostile>{short(server, 80, 20)}</Hostile>
        </span>
      </summary>
      {about && <p className="small">{about}</p>}
      <Line text={toolLine(of)} about={plain(short(`${tool} of ${server}`, 80, 20))} />
    </details>
  );
}
