"use client";

import { type ReactNode, useActionState, useEffect, useRef, useState } from "react";
import { Button, TextArea } from "@/ui/astryx";
import { changeStop } from "./actions";
import css from "./stops.module.css";

/**
 * The switch: how it stands, and one form that changes it. It is a normal form, so it
 * works without a script too. The same form stays when the state changes, so the answer
 * and the focus are not lost.
 */
export function StopForm({
  label,
  about,
  hidden,
  lift = false,
  explains,
  agents,
  after,
  children,
}: {
  /** What the button does. Null when the reader may not do it */
  label: string | null;
  /** What it is about, for people who only hear the button */
  about?: string | undefined;
  /** What the form sends besides the reason */
  hidden: Record<string, string>;
  lift?: boolean;
  /** What happens, before somebody presses */
  explains: ReactNode;
  /** The agents to choose from. The form then sends which one */
  agents?: { id: string; name: string }[];
  /** The ID of what gets the focus when this goes away after it was used */
  after?: string;
  children?: ReactNode;
}) {
  const [state, act, busy] = useActionState(changeStop, null);
  const [reason, setReason] = useState(state?.reason ?? "");
  const [agent, setAgent] = useState(state?.agent ?? "");
  const box = useRef<HTMLDivElement>(null);
  const details = useRef<HTMLDetailsElement>(null);
  const chosen = useRef<HTMLSelectElement>(null);
  const sent = useRef(false);

  useEffect(() => {
    sent.current = false;
    // React empties a form after each answer, and does not put back what was chosen.
    if (state && chosen.current) chosen.current.value = state.agent;
    if (!state?.done) return;
    setReason("");
    setAgent("");
    if (details.current) details.current.open = false;
    box.current?.focus();
  }, [state]);
  useEffect(
    () => () => {
      if (sent.current && after) document.getElementById(after)?.focus();
    },
    [after],
  );

  return (
    <div ref={box} tabIndex={-1} className={css.switch} aria-busy={busy}>
      {children}
      <p role="status" className={`small ${css.told}`}>
        {busy ? "Sending it." : state?.done}
      </p>
      {label && (
        <details ref={details} open={Boolean(state?.problem)} data-no-print>
          <summary>
            {label}
            {about && <span className="unseen">: {about}</span>}
          </summary>
          <form
            action={act}
            onSubmit={(event) => {
              if (sent.current) event.preventDefault(); // pressed twice
              sent.current = true;
            }}
          >
            {explains}
            {Object.entries(hidden).map(([name, value]) => (
              <input key={name} type="hidden" name={name} value={value} />
            ))}
            {agents && (
              <label className={css.choice}>
                Which agent
                <select
                  ref={chosen}
                  name="agent"
                  required
                  value={agent}
                  onChange={(event) => setAgent(event.target.value)}
                >
                  <option value="" disabled>
                    Choose an agent
                  </option>
                  {agents.map(({ id, name }) => (
                    <option key={id} value={id}>
                      {name}
                    </option>
                  ))}
                </select>
              </label>
            )}
            <TextArea
              label="Reason"
              description="10 to 300 letters. The security team reads it. Do not write passwords."
              value={reason}
              onChange={setReason}
              htmlName="reason"
              rows={2}
              maxLength={300}
              status={state?.problem ? { type: "error", message: state.problem } : undefined}
            />
            <div className={lift ? undefined : css.serious}>
              <Button type="submit" label={label} />
            </div>
          </form>
        </details>
      )}
    </div>
  );
}
