"use client";

import { type ReactNode, useActionState, useEffect, useRef } from "react";
import { ANSWERS } from "@/words";
import { closeReport } from "./actions";
import css from "./page.module.css";

/**
 * One form for all reports. Their buttons name it, so the reports themselves need no
 * script. After closing one, the focus goes to the report that takes its place.
 */
export function Answers({ id, children }: { id: string; children: ReactNode }) {
  const [state, act, busy] = useActionState(closeReport, null);
  const form = useRef<HTMLFormElement>(null);
  const place = useRef(-1);
  const reports = () => [...(form.current?.parentElement?.querySelectorAll("[data-report]") ?? [])];

  // biome-ignore lint/correctness/useExhaustiveDependencies: only after an answer
  useEffect(() => {
    // When it did not work, the focus is still on the button.
    if (!state?.result || place.current < 0) return;
    const all = reports();
    const same = all.find((one) => one.getAttribute("data-report") === state.report);
    const next = same ?? all[Math.min(place.current, all.length - 1)] ?? form.current;
    (next as HTMLElement | null)?.focus({ preventScroll: next === form.current });
    place.current = -1;
  }, [state]);

  return (
    <div className={css.answers} aria-busy={busy}>
      <form
        id={id}
        ref={form}
        action={act}
        tabIndex={-1}
        className={css.told}
        onSubmit={(event) => {
          const button = (event.nativeEvent as SubmitEvent).submitter;
          place.current = reports().findIndex((one) => one.contains(button));
        }}
      >
        <p role="status" className="small" data-problem={state?.problem ? true : undefined}>
          {state?.problem ??
            (state?.result
              ? `Closed. The person now reads: ${ANSWERS[state.result].told}`
              : "The person sees your answer in the story. It does not change a policy.")}
        </p>
      </form>
      {children}
    </div>
  );
}
