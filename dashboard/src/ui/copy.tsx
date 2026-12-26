"use client";

import { type FormEvent, useEffect, useRef, useState } from "react";
import { readReason } from "@/text";
import { Button, TextArea } from "./astryx";
import css from "./copy.module.css";

const REST = 10_000; // milliseconds. Pressed twice makes one file

/**
 * Save a copy of the data as a file. It is a normal form, and the browser saves the
 * answer while it arrives. So it works without a script, and nothing is kept here.
 */
export function CopyForm({
  label,
  about,
  person,
  problem = null,
}: {
  label: string;
  /** Whose data it is, for people who only hear the button */
  about?: string;
  /** The ID of somebody else. Then a reason is needed */
  person?: string;
  /** Why the last try made no file */
  problem?: string | null;
}) {
  const [reason, setReason] = useState("");
  const [wrong, setWrong] = useState<string | null>(null);
  const [sent, setSent] = useState(false);
  const clock = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(clock.current), []);

  function check(event: FormEvent) {
    if (sent) return event.preventDefault();
    const found = person ? readReason(reason).problem : null;
    setWrong(found);
    if (found) return event.preventDefault();
    setSent(true);
    clock.current = setTimeout(() => setSent(false), REST);
  }

  return (
    <form action="/copy" method="post" className={css.copy} onSubmit={check} data-no-print>
      {person && (
        <>
          <input type="hidden" name="person" value={person} />
          <TextArea
            label="Why do you need it?"
            description="10 to 300 letters. Your name, the time and this reason are kept in the access log."
            value={reason}
            onChange={setReason}
            htmlName="reason"
            rows={2}
            maxLength={300}
            status={wrong ? { type: "error", message: wrong } : undefined}
          />
        </>
      )}
      <div>
        <Button
          type="submit"
          label={label}
          {...(about && { "aria-label": `${label}: ${about}` })}
        />
      </div>
      <p role="status" className="small" data-problem={problem && !sent ? true : undefined}>
        {sent ? "The file is on its way. Your browser saves it." : problem}
      </p>
    </form>
  );
}
