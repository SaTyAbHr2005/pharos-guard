"use client";

import { type ReactNode, useActionState, useEffect, useRef, useState } from "react";
import type { ChatCode } from "@/server/api";
import { near } from "@/time";
import { Button } from "@/ui/astryx";
import { changeChat } from "./actions";
import css from "./page.module.css";

/** The button of this page, and what it leads to. It works without a script too. */
export function Account({
  connected,
  zone,
  children,
}: {
  connected: boolean;
  zone: string;
  /** What is known before a button was pressed */
  children: ReactNode;
}) {
  const [state, act, busy] = useActionState(changeChat, null);
  const box = useRef<HTMLFormElement>(null);

  useEffect(() => {
    // The button that was pressed is gone then.
    if (state?.removed) box.current?.focus();
  }, [state]);

  return (
    <form
      ref={box}
      action={act}
      tabIndex={-1}
      className={css.account}
      aria-label="Your account in Slack"
      aria-busy={busy}
      onSubmit={(event) => {
        if (busy) event.preventDefault();
      }}
    >
      {children}
      <div>
        {connected ? (
          <Button type="submit" name="do" value="remove" label="Remove this account" />
        ) : (
          <Button
            type="submit"
            name="do"
            value="code"
            variant="primary"
            label={state?.code ? "Make a new code" : "Make a code"}
          />
        )}
      </div>
      <div role="status">
        {state?.problem && <p className={css.problem}>{state.problem}</p>}
        {state?.removed && !connected && <p>The account was removed.</p>}
        {state?.code && !connected && <Code key={state.code.code} made={state.code} zone={zone} />}
      </div>
    </form>
  );
}

/** The code until its time is over. */
function Code({ made, zone }: { made: ChatCode; zone: string }) {
  const [left, setLeft] = useState<number | null>(null); // seconds. The server does not know it
  useEffect(() => {
    const look = () =>
      setLeft(Math.max(0, Math.ceil((Date.parse(made.expires_at) - Date.now()) / 1000)));
    look();
    const clock = setInterval(look, 1000);
    return () => clearInterval(clock);
  }, [made]);
  if (left === 0) return <p>The time of this code is over. Make a new one.</p>;
  return (
    <div className={css.made}>
      <p className={css.code}>{made.code}</p>
      <p>
        It works once, until {near(made.expires_at, zone)}.{" "}
        <span aria-hidden="true" className="quiet">
          {left !== null &&
            `${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")} minutes left`}
        </span>
      </p>
      <p className={css.careful}>
        Type this code only into the Pharos window in Slack. Never give it to anybody.
      </p>
    </div>
  );
}
