"use client";

import { type ReactNode, useActionState, useEffect, useRef, useState } from "react";
import { GOES, STAYS } from "@/privacy";
import { Button, TextArea } from "@/ui/astryx";
import box from "../approvals/[id]/page.module.css";
import list from "../reports/page.module.css";
import { type Decided, decideRequest } from "./actions";
import css from "./page.module.css";

/**
 * The requests to delete data. All of them share one answer, because a request leaves the
 * list with the decision. Each one is a normal form, so it works without a script too.
 */
export function Requests({
  all,
}: {
  all: { id: string; name: string; open: boolean; body: ReactNode }[];
}) {
  const [state, act, busy] = useActionState(decideRequest, null);
  const told = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    if (state) told.current?.focus();
  }, [state]);
  return (
    <div aria-busy={busy}>
      <p
        ref={told}
        role="status"
        tabIndex={-1}
        className={css.told}
        data-problem={state?.problem ? true : undefined}
      >
        {busy ? "Sending your answer." : (state?.problem ?? state?.done)}
      </p>
      <ul>
        {all.map(({ id, name, open, body }) => (
          <li key={id} className={list.report}>
            {body}
            {open && (
              <Decide
                id={id}
                name={name}
                act={act}
                busy={busy}
                last={state?.request === id ? state : null}
              />
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}

function Decide(given: {
  id: string;
  name: string;
  act: (form: FormData) => void;
  busy: boolean;
  /** What came back for this request */
  last: Decided | null;
}) {
  const { id, name, act, busy, last } = given;
  const [answer, setAnswer] = useState(last?.answer ?? "");
  return (
    <form
      action={act}
      className={`${box.decide} ${css.decide}`}
      aria-label={`Your decision about the data of ${name}`}
      aria-busy={busy}
      data-no-print
      onSubmit={(event) => {
        if (busy) event.preventDefault();
      }}
    >
      <p>
        <strong>What goes:</strong> {GOES}
      </p>
      <p>
        <strong>What stays:</strong> {STAYS} The name and the login stay too, when the person is
        still in the company.
      </p>
      <p>Nobody can bring back what was deleted.</p>
      <input type="hidden" name="request" value={id} />
      <TextArea
        label="Your answer"
        description="10 to 500 letters. The person reads this, but not your name."
        value={answer}
        onChange={setAnswer}
        htmlName="answer"
        rows={3}
        maxLength={500}
        htmlMaxLength={500}
        status={last?.problem ? { type: "error", message: last.problem } : undefined}
      />
      <label className={css.left}>
        {/* React sets a form back after each answer, and then this is what was chosen. */}
        <input type="checkbox" name="left" value="yes" defaultChecked={last?.left ?? false} />
        <span>
          This person left the company
          <span className="small quiet">
            Then the name, the email, the groups and the login go too, and the computers are taken
            out. It only counts together with “Delete the data”.
          </span>
        </span>
      </label>
      <div className={box.buttons}>
        <Button type="submit" size="lg" name="decision" value="refused" label="Refuse" />
        <Button type="submit" size="lg" name="decision" value="approved" label="Delete the data" />
      </div>
    </form>
  );
}
