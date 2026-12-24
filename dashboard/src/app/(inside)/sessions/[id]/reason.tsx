"use client";

import { useActionState, useState } from "react";
import { Button, TextArea } from "@/ui/astryx";
import { giveReason } from "./actions";
import css from "./page.module.css";

export function ReasonForm(given: { session: string; user: string; cursor: string }) {
  const [problem, act, busy] = useActionState(giveReason, null);
  const [text, setText] = useState("");
  return (
    <form action={act} className={css.why}>
      {Object.entries(given).map(([name, value]) => (
        <input key={name} type="hidden" name={name} value={value} />
      ))}
      <TextArea
        label="Why do you open it?"
        value={text}
        onChange={setText}
        htmlName="reason"
        rows={3}
        maxLength={300}
        placeholder="For example: checking the alert of this morning"
        status={problem ? { type: "error", message: problem } : undefined}
      />
      <Button type="submit" variant="primary" label="Open the story" isLoading={busy} />
    </form>
  );
}
