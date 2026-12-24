"use client";

import { useActionState, useState } from "react";
import { Button, TextArea } from "@/ui/astryx";
import { giveReason } from "./actions";
import css from "./page.module.css";

export function ReasonForm({ session, user }: { session: string; user: string }) {
  const [problem, act, busy] = useActionState(giveReason, null);
  const [text, setText] = useState("");
  return (
    <form action={act} className={css.why}>
      <input type="hidden" name="session" value={session} />
      <input type="hidden" name="user" value={user} />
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
