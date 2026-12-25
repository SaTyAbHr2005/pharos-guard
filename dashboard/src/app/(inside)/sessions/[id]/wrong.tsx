"use client";

import { useActionState, useEffect, useRef, useState } from "react";
import type { OwnReport } from "@/server/api";
import { Button, TextArea } from "@/ui/astryx";
import { reportWords } from "@/words";
import { reportStop } from "./actions";
import css from "./wrong.module.css";

/** Say that a stop was wrong. It is a normal form, so it works without a script too. */
export function WrongForm({
  session,
  action,
  step,
  known,
}: {
  session: string;
  action: string;
  /** Which step it is, for people who only hear the button */
  step: string;
  known: OwnReport | null;
}) {
  const [state, act, busy] = useActionState(reportStop, null);
  const [note, setNote] = useState(state?.note ?? "");
  const box = useRef<HTMLDetailsElement>(null);
  const report = state?.report ?? known;

  function close() {
    setNote("");
    if (!box.current) return;
    box.current.open = false;
    box.current.querySelector("summary")?.focus();
  }

  // biome-ignore lint/correctness/useExhaustiveDependencies: only after an answer
  useEffect(() => {
    if (state?.report) close();
  }, [state]);

  return (
    <div className={css.wrong}>
      <p role="status" className="small">
        {report && (
          <>
            <strong>You reported this.</strong> {reportWords(report)}
          </>
        )}
      </p>
      <details ref={box} open={Boolean(state?.problem)} data-no-print>
        <summary>
          {report ? "Report it again" : "This was wrong"}
          <span className="unseen">: {step}</span>
        </summary>
        <form action={act}>
          <input type="hidden" name="session" value={session} />
          <input type="hidden" name="action" value={action} />
          <TextArea
            label="What was wrong?"
            isOptional
            description={`The security team reads this. Do not write passwords. Nothing changes by itself.${report ? " A new note replaces the old one." : ""}`}
            value={note}
            onChange={setNote}
            htmlName="note"
            rows={3}
            maxLength={500}
            htmlMaxLength={500}
            status={state?.problem ? { type: "error", message: state.problem } : undefined}
          />
          <div className={css.buttons}>
            <Button type="submit" variant="primary" label="Send the report" isLoading={busy} />
            {/* Without a script it empties the field, and the button above closes the form. */}
            <Button type="reset" label="Cancel" onClick={close} />
          </div>
        </form>
      </details>
    </div>
  );
}
