import type { ReactNode } from "react";
import type { Effect, PolicyWords, Step } from "@/server/api";
import { byType, byWeight, type Entry, hasName, manyWords, reasonsOf } from "@/story";
import { short, start } from "@/text";
import { clock, exact } from "@/time";
import {
  AFTERWARDS,
  count,
  effectWords,
  happened,
  labelName,
  REASONS,
  resultWords,
  type State,
  stateOf,
  titleOf,
} from "@/words";
import { Hostile } from "./hostile";
import { Sign } from "./signs";
import css from "./story-entry.module.css";

interface Given {
  entry: Entry;
  who: string;
  zone: string;
  policies: Record<string, PolicyWords>;
  started: string;
  /** Say it at each step that was read afterwards, because others were not */
  mixed: boolean;
  /** What the page adds at the end of a step */
  after: (step: Step) => ReactNode;
}

/** One line of the story. A group of normal actions is one line too. */
export function StoryEntry(given: Given) {
  const { entry, zone, mixed } = given;
  const [step] = entry.steps;
  if (!step) return null;
  const last = entry.first + entry.steps.length - 1;
  if (entry.steps.length === 1) return <OneStep {...given} step={step} at={entry.first} />;
  return (
    <li className={css.entry} data-from={entry.first} data-to={last} data-state="quiet">
      <Time at={step.at} zone={zone} />
      <span className={css.sign}>
        <Sign of="quiet" />
      </span>
      <details className={css.body}>
        <summary>
          <span className={css.title}>
            {manyWords(entry)}
            <Vendor step={step} />
          </span>
          {mixed && step.imported && <Result state="quiet">{AFTERWARDS}</Result>}
          <Peek>{entry.steps.map((one) => one.preview ?? "").join("  ")}</Peek>
        </summary>
        <ul className={css.group}>
          {entry.steps.map((one, at) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: the steps never move
            <li key={at}>
              <Text step={one} />
              <StepEffects step={one} />
            </li>
          ))}
        </ul>
      </details>
    </li>
  );
}

function OneStep(given: Given & { step: Step; at: number }) {
  const { step, at, who, zone, policies, after, mixed } = given;
  const state = stateOf(step);
  const reasons = reasonsOf(step, policies);
  const talk = step.kind === "prompt" || step.kind === "answer";
  const edge = step.kind === "started" || step.kind === "ended";
  const result = resultWords(step);
  const late = mixed && step.imported;
  const head = (
    <>
      <span className={css.title}>
        {step.kind === "prompt" ? (
          <>
            <Hostile>{who}</Hostile> asked
          </>
        ) : (
          titleOf(step, who)
        )}
        <Vendor step={step} />
      </span>
      {!talk && !edge && step.preview && <Peek>{step.preview}</Peek>}
      {result && <Result state={state}>{result}</Result>}
      {late && <Result state="quiet">{AFTERWARDS}</Result>}
    </>
  );
  // What needs attention is open from the start, and so are the words of people.
  const open = talk || state === "stopped" || state === "asked" || reasons.length > 0;
  return (
    <li
      id={`step-${at + 1}`}
      className={css.entry}
      data-from={at}
      data-to={at}
      data-state={state}
      data-talk={talk || undefined}
    >
      <Time at={step.at} zone={zone} />
      <span className={css.sign}>
        <Sign of={state} />
      </span>
      {edge ? (
        <p className={`${css.body} quiet`}>
          {titleOf(step, who)}
          {late && `. ${AFTERWARDS}`}
        </p>
      ) : talk ? (
        <div className={css.body}>
          <p className={css.head}>{head}</p>
          <Text step={step} />
          <Reasons reasons={reasons} />
          {after(step)}
        </div>
      ) : (
        <details className={css.body} open={open}>
          <summary>{head}</summary>
          <Text step={step} />
          <Reasons reasons={reasons} />
          <StepEffects step={step} />
          {step.labels_added.length > 0 && (
            <p className="small">
              From here on, this session has touched:{" "}
              <Hostile>{step.labels_added.map(labelName).join(", ")}</Hostile>
            </p>
          )}
          <p className="small quiet">
            {step.tool && (
              <>
                Tool: <Hostile>{step.tool.name}</Hostile>.{" "}
              </>
            )}
            {step.duration_ms !== null && `It took ${tookWords(step.duration_ms)}.`}
          </p>
          {after(step)}
        </details>
      )}
    </li>
  );
}

const Time = ({ at, zone }: { at: string; zone: string }) => (
  <time className={`${css.time} small quiet`} dateTime={at} title={exact(at, zone)}>
    {clock(at, zone)}
  </time>
);

function Result({ state, children }: { state: State; children: string }) {
  return (
    <span className={css.result} data-state={state}>
      {children}
    </span>
  );
}

/** The name of a tool that has no plain word of its own. */
function Vendor({ step }: { step: Step }) {
  if (!step.tool || !hasName(step)) return null;
  const { name, mcp_server } = step.tool;
  return (
    <span className="quiet">
      {" "}
      <Hostile>{mcp_server ? `${name} of ${mcp_server}` : name}</Hostile>
    </span>
  );
}

/** The beginning of a text, while the step is closed. */
const Peek = ({ children }: { children: string }) => (
  <span className={css.peek}>
    <Hostile>{start(children, 160).replace(/\s+/g, " ")}</Hostile>
  </span>
);

const LONGEST = 500; // letters of a preview

function Text({ step }: { step: Step }) {
  if (step.preview === null)
    return <p className="small quiet">The text was not kept, or it is gone after 30 days.</p>;
  if (step.preview === "") return <p className="small quiet">There was no text.</p>;
  const talk = step.kind === "prompt" || step.kind === "answer";
  return (
    <>
      {talk ? (
        <blockquote className={css.said}>
          <Hostile>{step.preview}</Hostile>
        </blockquote>
      ) : (
        <pre className={css.code}>
          <Hostile>{step.preview}</Hostile>
        </pre>
      )}
      {[...step.preview].length >= LONGEST && (
        <p className="small quiet">
          Pharos keeps only the first {LONGEST} letters, so this text may go on.
        </p>
      )}
    </>
  );
}

function Reasons({ reasons }: { reasons: ReturnType<typeof reasonsOf> }) {
  return reasons.map((one) => (
    <div key={one.id} className={css.reason}>
      <p>
        <strong>
          <Hostile>{one.what}</Hostile>
        </strong>{" "}
        <Hostile>{one.why}</Hostile>
      </p>
      <p>
        <Hostile>{one.next}</Hostile>
      </p>
      {!Object.hasOwn(REASONS, one.id) && one.title && (
        <p className="small quiet">
          Policy: <Hostile>{one.title}</Hostile> (<Hostile>{one.id}</Hostile>)
        </p>
      )}
    </div>
  ));
}

const MOST = 12; // effects that are seen at once
const MORE = 28; // and after opening the list. The others are only counted

export const StepEffects = ({ step }: { step: Step }) => {
  const ran = happened(step);
  return (
    <Effects effects={step.effects}>
      {(effect) => (
        <>
          {ran ? "" : "Would: "}
          {effectWords(effect, ran)} <Target effect={effect} />
          {effect.certainty !== "exact" && (
            <span className="quiet">
              {effect.certainty === "partial" ? ", and maybe more" : ", as far as Pharos can tell"}
            </span>
          )}
        </>
      )}
    </Effects>
  );
};

/** What an action does to what. The page says how one line looks. */
export function Effects({
  effects,
  children,
}: {
  effects: Effect[];
  children: (effect: Effect) => ReactNode;
}) {
  if (effects.length === 0) return null;
  const all = byWeight(effects);
  const rest = all.slice(MOST);
  const left = byType(rest.slice(MORE));
  const list = (some: Effect[]) => (
    <ul className={css.effects}>
      {some.map((effect, at) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: the effects never move
        <li key={at}>{children(effect)}</li>
      ))}
    </ul>
  );
  return (
    <>
      {list(all.slice(0, MOST))}
      {rest.length > 0 && (
        <details>
          <summary className="small">and {count(rest.length, "more thing")}</summary>
          {list(rest.slice(0, MORE))}
          {left.length > 0 && (
            <p className="small">
              And {(rest.length - MORE).toLocaleString("en")} more:{" "}
              <Hostile>
                {left
                  .map(([effect, number]) => `${number} × ${effectWords(effect, false)}`)
                  .join(", ")}
              </Hostile>
            </p>
          )}
        </details>
      )}
    </>
  );
}

/** The target of an effect, and what is known about it. */
export function Target({ effect }: { effect: Effect }) {
  const { value, labels } = effect.target;
  const some = short(value);
  return (
    <>
      <span className={css.target}>
        <Hostile>{some}</Hostile>
        {some !== value && ` (${[...value].length.toLocaleString("en")} letters)`}
      </span>
      {labels.length > 0 && (
        <span className="quiet">
          {" "}
          (<Hostile>{labels.map(labelName).join(", ")}</Hostile>)
        </span>
      )}
    </>
  );
}

function tookWords(milliseconds: number): string {
  if (milliseconds < 1000) return "less than a second";
  const seconds = Math.round(milliseconds / 1000);
  return seconds < 120 ? count(seconds, "second") : count(Math.round(seconds / 60), "minute");
}
