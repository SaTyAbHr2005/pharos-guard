"use client";

import { useState } from "react";
import { Button } from "@/ui/astryx";
import css from "./clouds.module.css";

/** One line for the settings, with a button that copies it. */
export function Line({ text, about }: { text: string; about: string }) {
  const [told, setTold] = useState("");
  const copy = () =>
    // Without https there is no clipboard at all.
    Promise.resolve()
      .then(() => navigator.clipboard.writeText(text))
      .then(
        () => setTold("Copied."),
        () => setTold("It could not be copied. Select the line and copy it yourself."),
      );
  return (
    <>
      <code className={css.code}>{text}</code>
      <div className={css.copy} data-no-print>
        <Button label="Copy the line" aria-label={`Copy the line for ${about}`} onClick={copy} />
        <p role="status" className="small">
          {told}
        </p>
      </div>
    </>
  );
}
