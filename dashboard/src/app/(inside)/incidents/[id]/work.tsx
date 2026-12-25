"use client";

import { type ReactNode, useActionState, useEffect, useRef, useState } from "react";
import { RESULTS } from "@/incident";
import type { IncidentResult, IncidentStatus } from "@/server/api";
import { Button, TextArea } from "@/ui/astryx";
import { Hostile } from "@/ui/hostile";
import { addNote, changeWork, showText } from "./actions";
import css from "./page.module.css";

/** Take an incident over, say how it stands, and close it. Every button is a normal form's. */
export function Work({
  id,
  seen,
  status,
  mine,
  owned,
}: {
  id: string;
  /** When something was added last, as this page shows it */
  seen: string;
  status: IncidentStatus;
  /** The reader works on it */
  mine: boolean;
  /** Somebody works on it */
  owned: boolean;
}) {
  const [state, act, busy] = useActionState(changeWork, null);
  const told = useRef<HTMLParagraphElement>(null);
  // The button that was pressed is gone, or is another one then.
  useEffect(() => {
    if (state) told.current?.focus();
  }, [state]);
  const press = (wish: string, label: string) => (
    <Button key={wish} type="submit" name="do" value={wish} label={label} />
  );
  return (
    <form
      action={act}
      className={css.work}
      aria-busy={busy}
      onSubmit={(event) => {
        if (busy) event.preventDefault();
      }}
    >
      <p
        ref={told}
        role="status"
        tabIndex={-1}
        className={`small ${css.told}`}
        data-problem={state?.problem ? true : undefined}
      >
        {busy ? "Sending it." : (state?.problem ?? state?.done)}
      </p>
      <input type="hidden" name="incident" value={id} />
      <input type="hidden" name="seen" value={seen} />
      {status === "closed" ? (
        press("new", "Open it again")
      ) : (
        <>
          <div className={css.buttons}>
            {!mine && press("take", "Take it over")}
            {owned && press("free", "Give it to nobody")}
            {status === "new"
              ? press("working", "Say that work has started")
              : press("new", "Set it back to new")}
          </div>
          <fieldset className={css.choices}>
            <legend className="small quiet">Close it with a result:</legend>
            {(Object.keys(RESULTS) as IncidentResult[]).map((result) =>
              press(`close ${result}`, RESULTS[result]),
            )}
          </fieldset>
        </>
      )}
    </form>
  );
}

export function Note({ id }: { id: string }) {
  const [state, act, busy] = useActionState(addNote, null);
  const [text, setText] = useState(state?.text ?? "");
  const sent = useRef(false);
  useEffect(() => {
    sent.current = false;
    if (state?.done) setText("");
  }, [state]);
  return (
    <form
      action={act}
      className={css.note}
      aria-busy={busy}
      data-no-print
      onSubmit={(event) => {
        if (sent.current) event.preventDefault(); // pressed twice
        sent.current = true;
      }}
    >
      <input type="hidden" name="incident" value={id} />
      <TextArea
        label="Add a note"
        description="The security team reads it, and nobody can change or delete it. Do not write passwords."
        value={text}
        onChange={setText}
        htmlName="note"
        rows={3}
        maxLength={2000}
        status={state?.problem ? { type: "error", message: state.problem } : undefined}
      />
      <div className={css.buttons}>
        <Button type="submit" label="Add the note" />
        <p role="status" className="small">
          {busy ? "Sending it." : state?.done}
        </p>
      </div>
    </form>
  );
}

/** The full text behind one step. It is asked for with a reason, and shown as text only. */
export function FullText({
  incident,
  evidence,
  step,
  children,
}: {
  incident: string;
  evidence: string;
  /** Which step it is, for people who only hear the button */
  step: string;
  /** How much it is */
  children: ReactNode;
}) {
  const [state, act, busy] = useActionState(showText, null);
  const [reason, setReason] = useState(state?.reason ?? "");
  const frame = useRef<HTMLElement>(null);
  const sent = useRef(false);
  useEffect(() => {
    sent.current = false;
    if (typeof state?.text === "string") frame.current?.focus();
  }, [state]);

  if (typeof state?.text === "string") {
    return (
      <>
        <section
          ref={frame}
          // It scrolls, so the keyboard has to reach it.
          // biome-ignore lint/a11y/noNoninteractiveTabindex: see above
          tabIndex={0}
          className={css.frame}
          aria-label={`Full text: ${step}`}
        >
          {state.text === "" ? "There was no text." : <Hostile>{state.text}</Hostile>}
        </section>
        {state.cut && (
          <p className="small">
            It was longer. Pharos keeps only the beginning of a very long text.
          </p>
        )}
        <p className="small quiet">
          This view was written down, with your name, the time and your reason.
        </p>
      </>
    );
  }
  return (
    <>
      {children}
      <details className={css.ask} open={Boolean(state?.problem)} data-no-print>
        <summary>
          Show the text<span className="unseen">: {step}</span>
        </summary>
        <form
          action={act}
          aria-busy={busy}
          onSubmit={(event) => {
            if (sent.current) event.preventDefault(); // pressed twice
            sent.current = true;
          }}
        >
          <input type="hidden" name="incident" value={incident} />
          <input type="hidden" name="evidence" value={evidence} />
          <TextArea
            label="Why do you open it?"
            description="It can hold private things. Your name, the time and this reason are kept. 10 to 300 letters."
            value={reason}
            onChange={setReason}
            htmlName="reason"
            rows={2}
            maxLength={300}
            status={state?.problem ? { type: "error", message: state.problem } : undefined}
          />
          <div>
            <Button type="submit" variant="primary" label="Show the text" isLoading={busy} />
          </div>
        </form>
      </details>
    </>
  );
}
