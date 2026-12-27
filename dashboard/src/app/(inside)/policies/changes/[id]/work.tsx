"use client";

import { type ReactNode, useActionState, useEffect, useRef, useState } from "react";
import { Button, TextArea } from "@/ui/astryx";
import box from "../../../approvals/[id]/page.module.css";
import { workOnChange } from "./actions";
import css from "./page.module.css";

/**
 * The test and what can be done now. Both share one answer, because each of them changes
 * the other. They are normal forms, so they work without a script too.
 */
export function Work({
  id,
  may,
  maker,
  seen,
  result,
  children,
}: {
  id: string;
  may: {
    test: boolean;
    send: boolean;
    withdraw: boolean;
    decide: boolean;
    publish: boolean;
    edit: string | null;
  };
  /** Who made it, for the hint of the answer */
  maker: string;
  /** The number of the newest set on this page */
  seen: number | null;
  /** The result of the newest test */
  result: ReactNode;
  /** How it stands, and what a decision means */
  children: ReactNode;
}) {
  const [state, act, busy] = useActionState(workOnChange, null);
  const [answer, setAnswer] = useState(state?.answer ?? "");
  const test = useRef<HTMLElement>(null);
  const next = useRef<HTMLElement>(null);
  const tested = state?.deed === "test";
  useEffect(() => {
    // The buttons may be gone then, so the focus goes to what they led to.
    if (state) (state.deed === "test" ? test : next).current?.focus();
  }, [state]);
  const form = {
    action: act,
    onSubmit: (event: { preventDefault: () => void }) => {
      if (busy) event.preventDefault();
    },
  };
  const told = (mine: boolean, sending: string) => (
    <p
      role="status"
      className={css.told}
      data-problem={!busy && mine && state?.problem ? true : undefined}
    >
      {busy ? sending : mine ? (state?.problem ?? state?.done) : null}
    </p>
  );
  return (
    <>
      <section
        ref={test}
        tabIndex={-1}
        className={css.test}
        aria-labelledby="test"
        aria-busy={busy}
      >
        <h2 id="test">Test on past events</h2>
        {may.test && (
          <form {...form} data-no-print>
            <p className="small quiet">
              Pharos decides again what agents did, once with the policies of now and once with this
              change. Nobody notices it. It takes up to a minute.
            </p>
            <input type="hidden" name="change" value={id} />
            <fieldset className={css.days}>
              <legend>How far back</legend>
              {[7, 14, 30].map((days) => (
                <label key={days}>
                  <input
                    type="radio"
                    name="days"
                    value={days}
                    defaultChecked={days === (state?.days ?? 14)}
                  />{" "}
                  {days} days
                </label>
              ))}
            </fieldset>
            <Button type="submit" name="do" value="test" label="Test on past events" />
          </form>
        )}
        {told(tested, "Please wait. A test takes up to a minute.")}
        {result}
      </section>

      <section
        ref={next}
        tabIndex={-1}
        className={box.decide}
        aria-labelledby="next"
        aria-busy={busy}
      >
        {told(!tested, "Sending it.")}
        {children}
        {(may.send || may.withdraw || may.edit) && (
          <form {...form} className={css.actions} data-no-print>
            <input type="hidden" name="change" value={id} />
            {may.send && (
              <Button type="submit" name="do" value="send" label="Send to a second person" />
            )}
            {may.edit && <Button label="Change the draft" href={may.edit} />}
            {may.withdraw && (
              <Button type="submit" name="do" value="withdraw" label="Take it back" />
            )}
          </form>
        )}
        {may.decide && (
          <form {...form} data-no-print>
            <input type="hidden" name="change" value={id} />
            <input type="hidden" name="seen" value={seen ?? ""} />
            <TextArea
              label="Your answer"
              description={`${maker} reads it. To refuse, write 10 to 500 letters. To publish, it can stay empty.`}
              value={answer}
              onChange={setAnswer}
              htmlName="answer"
              rows={3}
              maxLength={500}
            />
            <div className={box.buttons}>
              <Button type="submit" size="lg" name="do" value="refused" label="Refuse" />
              {may.publish && (
                <Button type="submit" size="lg" name="do" value="published" label="Publish" />
              )}
            </div>
          </form>
        )}
      </section>
    </>
  );
}
