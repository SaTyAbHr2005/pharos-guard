"use client";

import { type ReactNode, useActionState, useEffect, useRef, useState } from "react";
import { Button, TextArea } from "@/ui/astryx";
import switches from "../stops/stops.module.css";
import { changeErasure } from "./actions";
import css from "./page.module.css";

/** Ask that the own data is deleted, and take it back. It works without a script too. */
export function Erase({
  open,
  waiting,
  explains,
  children,
}: {
  /** A new request can be made */
  open: boolean;
  /** The request can be taken back */
  waiting: boolean;
  /** What goes and what stays, before somebody presses */
  explains: ReactNode;
  /** How the last request stands */
  children: ReactNode;
}) {
  const [state, act, busy] = useActionState(changeErasure, null);
  const [note, setNote] = useState(state?.note ?? "");
  const box = useRef<HTMLDivElement>(null);
  const sent = useRef(false);
  useEffect(() => {
    sent.current = false;
    if (!state) return;
    if (state.done) setNote("");
    box.current?.focus(); // what happened is the first thing in it
  }, [state]);
  const once = {
    action: act,
    onSubmit: (event: { preventDefault(): void }) => {
      if (sent.current) event.preventDefault(); // pressed twice
      sent.current = true;
    },
  };

  return (
    <div ref={box} tabIndex={-1} className={switches.switch} aria-busy={busy}>
      {children}
      <p role="status" className={css.told} data-problem={state?.problem ? true : undefined}>
        {busy ? "Sending it." : (state?.problem ?? state?.done)}
      </p>
      {waiting && (
        <form {...once} data-no-print>
          <div>
            <Button type="submit" name="do" value="back" label="Take it back" />
          </div>
        </form>
      )}
      {open && (
        <details open={Boolean(state?.problem)} data-no-print>
          <summary>Ask to delete my data</summary>
          <form {...once}>
            {explains}
            <TextArea
              label="Note"
              isOptional
              description="Whoever decides reads it. Do not write passwords."
              value={note}
              onChange={setNote}
              htmlName="note"
              rows={3}
              maxLength={500}
              htmlMaxLength={500}
            />
            <div>
              <Button type="submit" name="do" value="ask" label="Send the request" />
            </div>
          </form>
        </details>
      )}
    </div>
  );
}
