"use client";

import {
  type FormEvent,
  type ReactNode,
  startTransition,
  useActionState,
  useEffect,
  useRef,
  useState,
} from "react";
import {
  CHOICES,
  type Draft,
  FIELDS,
  formOf,
  formSentence,
  happens,
  LIMITS,
  type Wrong,
} from "@/policy";
import type { PolicyMode } from "@/server/api";
import { Button, TextArea, TextInput } from "@/ui/astryx";
import { Hostile } from "@/ui/hostile";
import { Sign } from "@/ui/signs";
import { agentName, effectName, groupName, labelName } from "@/words";
import { type Saved, saveChange } from "./actions";
import css from "./editor.module.css";

/** What every form of a change needs. */
interface Common {
  /** The draft that is changed. Without one, a new draft is made */
  change: string | null;
  note: string;
}

/** One form that saves a change. It keeps what was typed and says what is wrong. */
function useSave() {
  const [state, act, busy] = useActionState(saveChange, null);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (state?.problems.length) box.current?.focus();
  }, [state]);
  // React empties a form after its action. Sent like this, everything stays as it is.
  const onSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const sent = new FormData(event.currentTarget);
    startTransition(() => act(sent));
  };
  return { state, busy, form: { action: act, onSubmit, "aria-busy": busy }, box };
}

/** What is wrong, in one place, with the way to each field. */
function Problems({ of, box }: { of: Saved | null; box: React.RefObject<HTMLDivElement | null> }) {
  const all = of?.problems ?? [];
  return (
    <div ref={box} tabIndex={-1} role="alert" className={css.problems}>
      {all.length > 0 && (
        <>
          <h2>Nothing was saved yet</h2>
          <ul>
            {all.map(({ field, text }) => (
              <li key={`${field} ${text}`}>
                {field && field in FIELDS ? (
                  <>
                    <a href={`#field-${field}`}>{FIELDS[field]}</a>: {text}
                  </>
                ) : (
                  <Hostile>{text}</Hostile>
                )}
              </li>
            ))}
          </ul>
        </>
      )}
    </div>
  );
}

function Why({ start, problems }: { start: string; problems: Wrong[] }) {
  const [note, setNote] = useState(start);
  const wrong = problems.find((one) => one.field === "note");
  return (
    <div id="field-note" tabIndex={-1} className={css.text}>
      <TextArea
        label="Why do you want this?"
        description="10 to 500 letters. The second person reads it. Do not write passwords."
        value={note}
        onChange={setNote}
        htmlName="note"
        rows={3}
        maxLength={500}
        status={wrong ? { type: "error", message: wrong.text } : undefined}
      />
    </div>
  );
}

/** A change that needs nothing but a reason: switch, remove, or go back. */
export function Short({
  change,
  note,
  hidden,
  label,
  children,
}: Common & { hidden: Record<string, string>; label: string; children: ReactNode }) {
  const { state, busy, form, box } = useSave();
  return (
    <form {...form} className={css.short}>
      <Problems of={state} box={box} />
      {children}
      {Object.entries(hidden).map(([name, value]) => (
        <input key={name} type="hidden" name={name} value={value} />
      ))}
      <input type="hidden" name="change" value={change ?? ""} />
      <Why start={state?.note ?? note} problems={state?.problems ?? []} />
      <Save label={label} busy={busy} />
    </form>
  );
}

const Save = ({ label, busy }: { label: string; busy: boolean }) => (
  <div className={css.save}>
    <Button type="submit" size="lg" variant="primary" label={label} />
    <p role="status" className="small quiet">
      {busy ? "Saving it, and checking the policy." : "This saves a draft. It changes nothing yet."}
    </p>
  </div>
);

/** One part of the sentence. */
function Part(given: { name: string; title: string; hint?: string; children: ReactNode }) {
  const { name, title, hint, children } = given;
  return (
    <section className={css.part} aria-labelledby={`part-${name}`}>
      <h2 id={`part-${name}`}>{title}</h2>
      {hint && <p className="small quiet">{hint}</p>}
      {children}
    </section>
  );
}

/** One question. An empty blank of a template is marked. */
function Field(given: {
  name: string;
  title?: string;
  hint?: string;
  blank?: boolean;
  problems: Wrong[];
  children: ReactNode;
}) {
  const { name, title = FIELDS[name] ?? name, hint, blank, problems, children } = given;
  const wrong = problems.find((one) => one.field === name);
  return (
    <fieldset
      id={`field-${name}`}
      tabIndex={-1}
      className={css.field}
      data-blank={blank || undefined}
      aria-describedby={wrong ? `wrong-${name}` : undefined}
    >
      <legend>
        {title}
        {blank && <strong className={css.fill}> Fill this in</strong>}
      </legend>
      {hint && <p className="small quiet">{hint}</p>}
      {children}
      {wrong && (
        <p id={`wrong-${name}`} className={css.wrong}>
          {wrong.text}
        </p>
      )}
    </fieldset>
  );
}

/** A choice with one answer or with many. */
function Pick(given: {
  type: "radio" | "checkbox";
  name: string;
  options: { id: string; name: string; hint?: string }[];
  chosen: string[];
  change: (chosen: string[]) => void;
}) {
  const { type, name, options, chosen, change } = given;
  return (
    <div className={css.options} data-many={options.length > 12 || undefined}>
      {options.map((one) => (
        <label key={one.id}>
          <input
            type={type}
            name={name}
            value={one.id}
            checked={chosen.includes(one.id)}
            onChange={(event) => {
              if (type === "radio") change([one.id]);
              else if (event.target.checked) change([...chosen, one.id]);
              else change(chosen.filter((other) => other !== one.id));
            }}
          />
          <span>
            <Hostile>{one.name}</Hostile>
            {one.hint && <span className="small quiet">{one.hint}</span>}
          </span>
        </label>
      ))}
    </div>
  );
}

const ABOUT = [
  { id: "actions", name: "An agent does something" },
  { id: "messages", name: "A person writes a message to an agent" },
  { id: "answers", name: "A tool sends an answer back to an agent" },
];
const MODES = [
  {
    id: "silent",
    name: "Silent",
    hint: "It stops nobody. It writes down what it would have done, so you see a mistake before it hits somebody.",
  },
  { id: "enforce", name: "Enforced", hint: "It counts for everybody as soon as it is published." },
];

function Mode(given: {
  mode: PolicyMode;
  /** For something new */
  suggest: boolean;
  change: (mode: PolicyMode) => void;
}) {
  const { mode, suggest, change } = given;
  return (
    <Pick
      type="radio"
      name="mode"
      options={MODES.map((one) =>
        suggest && one.id === "silent" ? { ...one, name: `${one.name} (suggested)` } : one,
      )}
      chosen={[mode]}
      change={([one]) => change(one === "enforce" ? "enforce" : "silent")}
    />
  );
}

/** The form of a policy, in the order of a sentence. */
export function FormEditor({
  change,
  note,
  policy,
  start,
  startMode,
  blanks,
  known,
  cedar,
}: Common & {
  /** The policy that gets this form, or null for a new one */
  policy: string | null;
  start: Draft;
  startMode: PolicyMode;
  /** What the company has to fill in */
  blanks: string[];
  /** Names that the company has seen */
  known: { agents: string[]; groups: string[] };
  /** The text of the last form that was saved */
  cedar: string | null;
}) {
  const { state, busy, form, box } = useSave();
  const [draft, setDraft] = useState(state?.draft ?? start);
  const [mode, setMode] = useState(state?.mode ?? startMode);
  const problems = state?.problems ?? [];
  const set = (more: Partial<Draft>) => setDraft((before) => ({ ...before, ...more }));
  const made = formOf(draft);
  const { about } = draft;
  const actions = about === "actions";

  /** Any, only these, or all except these. The names are boxes, lines, or both. */
  const names = (given: {
    name: "groups" | "agents" | "tools" | "targets";
    choices: [any: string, only: string, except: string];
    hint?: string;
    boxes?: { id: string; name: string }[];
    label: string;
    typed: "groups_more" | "agents_more" | "tools" | "targets";
    example: string;
  }) => {
    const { name, choices, hint, boxes = [], label, typed, example } = given;
    const match = draft[`${name}_match`];
    const list = name === "targets" ? made.targets?.patterns : made[name]?.names;
    return (
      <Field
        name={name}
        problems={problems}
        blank={blanks.includes(name) && !list?.length}
        {...(hint && { hint })}
      >
        <Pick
          type="radio"
          name={`${name}_match`}
          options={[
            { id: "any", name: choices[0] },
            { id: "in", name: choices[1] },
            { id: "not_in", name: choices[2] },
          ]}
          chosen={[match]}
          change={([one]) => set({ [`${name}_match`]: one })}
        />
        {match !== "any" && (
          <div className={css.names}>
            {(name === "groups" || name === "agents") && boxes.length > 0 && (
              <Pick
                type="checkbox"
                name={name}
                options={boxes}
                chosen={draft[name]}
                change={(chosen) => set({ [name]: chosen })}
              />
            )}
            <TextArea
              label={label}
              description={`One on each line, such as ${example}`}
              value={draft[typed]}
              onChange={(value) => set({ [typed]: value })}
              htmlName={typed}
              rows={3}
              hasSpellCheck={false}
            />
          </div>
        )}
      </Field>
    );
  };
  const boxes = (seen: string[], chosen: string[], name: (id: string) => string) =>
    [...new Set([...seen, ...chosen])].map((id) => ({ id, name: name(id) }));
  const askable = [
    ...new Set(["self", "security", ...known.groups, ...(draft.approver ? [draft.approver] : [])]),
  ];
  const text = (name: keyof typeof LIMITS, hint: string) => {
    const wrong = problems.find((one) => one.field === name);
    const given = {
      label: FIELDS[name] ?? name,
      description: `${hint} At most ${LIMITS[name]} letters.`,
      value: draft[name],
      onChange: (value: string) => set({ [name]: value }),
      htmlName: name,
      status: wrong ? ({ type: "error", message: wrong.text } as const) : undefined,
    };
    return (
      <div id={`field-${name}`} tabIndex={-1} className={css.text}>
        {name === "title" ? (
          <TextInput {...given} />
        ) : (
          <TextArea {...given} rows={2} maxLength={LIMITS[name]} />
        )}
      </div>
    );
  };

  return (
    <form {...form} className={css.form}>
      <Problems of={state} box={box} />
      <input type="hidden" name="way" value="form" />
      <input type="hidden" name="change" value={change ?? ""} />
      <input type="hidden" name="policy" value={policy ?? ""} />
      <input type="hidden" name="blanks" value={blanks.join(",")} />

      <Part name="who" title="1. Who and which agent">
        {names({
          name: "groups",
          choices: ["Everybody", "Only people in these groups", "Everybody except these groups"],
          boxes: boxes(known.groups, draft.groups, groupName),
          label: "Other groups",
          typed: "groups_more",
          example: "finance",
        })}
        {names({
          name: "agents",
          choices: ["Every agent", "Only these agents", "Every agent except these"],
          boxes: boxes(known.agents, draft.agents, agentName),
          label: "Other agents, by their technical name",
          typed: "agents_more",
          example: "claude_code",
        })}
      </Part>

      <Part name="does" title="2. Does what">
        <Field name="about" title="What is it about?" problems={problems}>
          <Pick
            type="radio"
            name="about"
            options={ABOUT}
            chosen={[about]}
            change={([one]) => set({ about: one as Draft["about"] })}
          />
        </Field>
        {actions && (
          <Field
            name="effects"
            hint="It counts when one of these fits."
            problems={problems}
            blank={blanks.includes("effects") && draft.effects.length === 0}
          >
            <Pick
              type="checkbox"
              name="effects"
              options={[...new Set([...CHOICES.effects, ...draft.effects])].map((id) => ({
                id,
                name: effectName(id),
              }))}
              chosen={draft.effects}
              change={(effects) => set({ effects })}
            />
          </Field>
        )}
        {about !== "messages" &&
          names({
            name: "tools",
            choices: ["Every tool", "Only these tools", "Every tool except these"],
            label: "Tools",
            typed: "tools",
            example: "github/create_issue, or github/* for a whole server",
          })}
        {actions && (
          <Field
            name="more_than"
            hint="Only when an agent does it often. Leave it empty when each time counts."
            problems={problems}
            blank={blanks.includes("more_than") && !draft.more_than.trim()}
          >
            <label className={css.number}>
              <span>More than</span>
              <input
                type="text"
                inputMode="numeric"
                name="more_than"
                value={draft.more_than}
                onChange={(event) => set({ more_than: event.target.value })}
              />
              <span>times in 10 minutes</span>
            </label>
          </Field>
        )}
      </Part>

      <Part name="data" title="3. With which data">
        <Field
          name="labels"
          title={actions ? "The task has used" : "It holds"}
          hint="It counts when one of these fits. When you choose nothing, it always counts."
          problems={problems}
          blank={blanks.includes("labels") && draft.labels.length === 0}
        >
          <Pick
            type="checkbox"
            name="labels"
            options={[...new Set([...CHOICES.labels, ...draft.labels])].map((id) => ({
              id,
              name: labelName(id),
            }))}
            chosen={draft.labels}
            change={(labels) => set({ labels })}
          />
        </Field>
      </Part>

      {actions && (
        <Part name="where" title="4. To where">
          {names({
            name: "targets",
            choices: ["Anywhere", "Only these places", "Everywhere except these places"],
            hint: "A website, a path or another target. A * stands for any letters. With “except”, a place that Pharos could not see counts too.",
            label: "Places",
            typed: "targets",
            example: "*.example.com or C:/work/*",
          })}
        </Part>
      )}

      <Part name="then" title={`${actions ? 5 : 4}. Then what happens`}>
        <Field name="result" title="Pharos" problems={problems}>
          <Pick
            type="radio"
            name="result"
            options={[
              { id: "ask", name: "Asks somebody first" },
              {
                id: "block",
                name: "Stops it",
                hint: "Nobody can allow it while this policy counts.",
              },
              ...(actions
                ? []
                : [
                    {
                      id: "clean",
                      name: "Cleans it",
                      hint: "Only for passwords and keys. It takes them out.",
                    },
                  ]),
            ]}
            chosen={[draft.result]}
            change={([one]) => set({ result: one as Draft["result"] })}
          />
        </Field>
        {draft.result === "ask" && (
          <Field
            name="approver"
            problems={problems}
            blank={blanks.includes("approver") && !draft.approver}
          >
            <select
              name="approver"
              aria-label="Who is asked"
              value={draft.approver}
              onChange={(event) => set({ approver: event.target.value })}
            >
              <option value="" disabled>
                Choose who is asked
              </option>
              {askable.map((id) => (
                <option key={id} value={id}>
                  {id === "self" ? "The person who uses the agent" : groupName(id)}
                </option>
              ))}
            </select>
          </Field>
        )}
      </Part>

      <Part
        name="words"
        title={`${actions ? 6 : 5}. What the person sees`}
        hint="Write it for somebody who does not know this policy. Never name a file, an address or a person."
      >
        {text("title", "A short name for the list of policies.")}
        {text("what", "What Pharos did, such as “Pharos stopped data from being sent”.")}
        {text("why", "The reason.")}
        {text("next", "What the person can do now.")}
        <div className={css.preview}>
          <h3>This is what the person sees</h3>
          <Preview draft={draft} />
          <h3>This is what the policy says</h3>
          <p>
            <Hostile>{formSentence(made)}</Hostile>
          </p>
        </div>
      </Part>

      <Part name="mode" title={`${actions ? 7 : 6}. How it starts`}>
        <Field name="mode" title="It is" problems={problems}>
          <Mode mode={mode} suggest={startMode === "silent"} change={setMode} />
        </Field>
      </Part>

      <Part name="why" title={`${actions ? 8 : 7}. Why you want this`}>
        <Why start={state?.note ?? note} problems={problems} />
      </Part>

      <details className={css.cedar}>
        <summary>Show the Cedar text</summary>
        {cedar ? (
          <>
            <p className="small quiet">
              This is the text as it was saved last. Pharos writes it again when you save.
            </p>
            {/* biome-ignore lint/a11y/noNoninteractiveTabindex: it scrolls, so the keyboard has to reach it */}
            <pre tabIndex={0}>
              <Hostile>{cedar}</Hostile>
            </pre>
          </>
        ) : (
          <p className="small quiet">
            Pharos writes the text from this form when you save. You can read it on the next page.
          </p>
        )}
      </details>
      <Save label="Save the draft" busy={busy} />
    </form>
  );
}

const SEEN = { block: "Stopped", ask: "Waits for a yes", clean: "Cleaned" } as const;

/** The message, as it stands in the agent and in the story. */
function Preview({ draft }: { draft: Draft }) {
  const { state } = happens({ result: draft.result, approver: draft.approver || null });
  const missing = (words: string) => <span className="quiet">({words})</span>;
  return (
    <div className={css.message} data-state={state}>
      <p>
        <Sign of={state} /> <strong>{SEEN[draft.result]}</strong>
      </p>
      <p>
        {draft.what.trim() ? <Hostile>{draft.what}</Hostile> : missing("what happened")}{" "}
        {draft.why.trim() ? <Hostile>{draft.why}</Hostile> : missing("why")}
      </p>
      <p>{draft.next.trim() ? <Hostile>{draft.next}</Hostile> : missing("what to do next")}</p>
    </div>
  );
}

/** For people who know Cedar. */
export function TextEditor({
  change,
  note,
  policy,
  start,
  startMode,
}: Common & { policy: string | null; start: string; startMode: PolicyMode }) {
  const { state, busy, form, box } = useSave();
  const [cedar, setCedar] = useState(state?.cedar ?? start);
  const [mode, setMode] = useState(state?.mode ?? startMode);
  const problems = state?.problems ?? [];
  const wrong = problems.find((one) => one.field === "cedar");
  return (
    <form {...form} className={css.form}>
      <Problems of={state} box={box} />
      <input type="hidden" name="way" value="text" />
      <input type="hidden" name="change" value={change ?? ""} />
      <input type="hidden" name="policy" value={policy ?? ""} />
      <div id="field-cedar" tabIndex={-1} className={css.code}>
        <TextArea
          label="The policy in Cedar"
          description="Exactly one policy, with @id, @title, and for a forbid also @what, @why and @next."
          value={cedar}
          onChange={setCedar}
          htmlName="cedar"
          rows={16}
          hasSpellCheck={false}
          status={wrong ? { type: "error", message: wrong.text } : undefined}
        />
      </div>
      <Field name="mode" title="It is" problems={problems}>
        <Mode mode={mode} suggest={startMode === "silent"} change={setMode} />
      </Field>
      <Why start={state?.note ?? note} problems={problems} />
      <Save label="Save the draft" busy={busy} />
    </form>
  );
}
