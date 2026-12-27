import { placeName } from "@/map";
import { asIfEnforced, careWith, listOf, outcomeWords, testLimits, testSentence } from "@/policy";
import type { PolicyChange, PolicyTest } from "@/server/api";
import { day } from "@/time";
import { Hostile } from "@/ui/hostile";
import { When } from "@/ui/when";
import { agentName, count, effectName } from "@/words";
import css from "./page.module.css";

const amount = (value: number) => (Number.isFinite(value) ? value.toLocaleString("en") : "?");
const dayName = (value: string) =>
  Number.isNaN(Date.parse(`${value}T12:00:00Z`)) ? value : day(`${value}T12:00:00Z`, "UTC");

/** What a test found. The number is first, and what it cannot say belongs to it. */
export function Result(given: {
  test: PolicyTest;
  change: PolicyChange;
  /** The number of the newest set */
  now: number | null;
  zoneName: string;
}) {
  const { test, change, now, zoneName } = given;
  const careful = careWith(change, test);
  const lists = [
    { name: "Agents", all: named(test.agents, agentName) },
    { name: "Kinds of action", all: named(test.effects, effectName) },
    { name: "Places", all: named(test.places, placeName) },
    {
      name: "Days",
      all: listOf(test.by_day).map((one) => ({ name: dayName(one.day), count: one.count })),
    },
  ].filter((one) => one.all.length > 0);
  const outcomes = listOf(test.outcomes);
  return (
    <div className={css.result}>
      <p className={css.number}>{testSentence(test)}</p>
      <p className="small quiet">
        {test.changed > 0 &&
          test.sessions > 0 &&
          `They belong to ${count(test.sessions, "session")}. `}
        Tested at <When at={test.at} zoneName={zoneName} />.
        {asIfEnforced(change) && " It was tested as if it was enforced."}
      </p>
      {careful && <p className={css.careful}>{careful}</p>}
      {outcomes.length > 0 && (
        <ul className={css.outcomes} aria-label="From what to what">
          {outcomes.map((one) => (
            <li key={`${one.before} ${one.after}`}>
              <strong>{amount(one.count)}</strong> <Hostile>{outcomeWords(one)}</Hostile>
            </li>
          ))}
        </ul>
      )}
      {lists.length > 0 && (
        <div className={css.lists}>
          {lists.map(({ name, all }) => (
            <section key={name} aria-label={name}>
              <h3>{name}</h3>
              <ul>
                {all.map((one) => (
                  <li key={one.name}>
                    <Hostile>{one.name}</Hostile>
                    <span className="quiet">{amount(one.count)}</span>
                  </li>
                ))}
              </ul>
            </section>
          ))}
        </div>
      )}
      <h3>What this cannot say</h3>
      <ul className={css.limits}>
        {testLimits(test, now).map((words) => (
          <li key={words}>{words}</li>
        ))}
      </ul>
    </div>
  );
}

function named<T>(all: { name: T; count: number }[] | null | undefined, name: (id: T) => string) {
  return listOf(all).map((one) => ({ name: name(one.name), count: one.count }));
}
