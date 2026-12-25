"use client";

import { type ReactNode, useActionState, useEffect, useRef, useState } from "react";
import { Button, TextArea } from "@/ui/astryx";
import { decide } from "./actions";
import css from "./page.module.css";

/**
 * The question, and later its answer in the same place. It is a normal form, so it works
 * without a script too. Reject is first, because a form sends its first button by itself.
 */
export function Decide({
  id,
  open,
  self,
  asker,
  question,
  children,
}: {
  id: string;
  /** This person can decide now */
  open: boolean;
  /** The person confirms the own action */
  self: boolean;
  asker: string;
  /** What a yes means */
  question: ReactNode;
  /** How the request stands, when there is nothing to decide */
  children: ReactNode;
}) {
  const [state, act, busy] = useActionState(decide, null);
  const [reason, setReason] = useState(state?.reason ?? "");
  const box = useRef<HTMLElement>(null);
  const told = useRef<HTMLParagraphElement>(null);

  useEffect(() => {
    // The buttons are gone then, so the focus goes to what they led to.
    if (state?.over) box.current?.focus();
    else if (state?.problem) told.current?.scrollIntoView({ block: "nearest" });
  }, [state]);

  return (
    <section
      ref={box}
      tabIndex={-1}
      className={css.decide}
      aria-labelledby="decision"
      aria-busy={busy}
    >
      <p ref={told} role="status" className={busy ? "unseen" : css.told}>
        {busy ? "Sending your answer." : state?.problem}
      </p>
      {open ? (
        <form
          action={act}
          onSubmit={(event) => {
            if (busy) event.preventDefault();
          }}
        >
          <h2 id="decision">{self ? "Did you ask for this?" : "Your decision"}</h2>
          {question}
          <input type="hidden" name="approval" value={id} />
          {!self && (
            <TextArea
              label="Reason"
              isOptional
              description={`${asker} can read this and your name. Do not write passwords.`}
              value={reason}
              onChange={setReason}
              htmlName="reason"
              rows={2}
              maxLength={500}
              htmlMaxLength={500}
            />
          )}
          <div className={css.buttons}>
            <Button
              type="submit"
              size="lg"
              name="decision"
              value="rejected"
              label={self ? "No, do not allow it" : "Reject"}
            />
            <Button
              type="submit"
              size="lg"
              name="decision"
              value="approved"
              label={self ? "Yes, allow it once" : "Approve"}
            />
          </div>
        </form>
      ) : (
        children
      )}
    </section>
  );
}
