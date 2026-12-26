"use server";

import { revalidatePath } from "next/cache";
import { askProblem, readNote, withdrawProblem } from "@/privacy";
import { askErasure, withdrawErasure } from "@/server/api";

export interface Asked {
  done: string | null;
  problem: string | null;
  /** What was typed, so that it is not lost when something went wrong */
  note: string;
}

/** Ask that the own data is deleted, or take that back. The button says which. */
export async function changeErasure(_: Asked | null, form: FormData): Promise<Asked> {
  const read = (name: string) => {
    const value = form.get(name);
    return typeof value === "string" ? value : "";
  };
  const wish = read("do");
  const { text: note, problem } = readNote(read("note"), 0);
  const failed = (words: string): Asked => ({ done: null, problem: words, note });
  if (wish === "back") {
    const sent = await withdrawErasure();
    // It may be decided by now. Then the page has to show it.
    if (sent.ok || sent.status === 404 || sent.status === 409) revalidatePath("/activity");
    return sent.ok
      ? { done: "You took your request back. Nothing was deleted.", problem: null, note: "" }
      : failed(withdrawProblem(sent.status));
  }
  if (wish !== "ask") return failed("Press one of the buttons.");
  if (problem) return failed(problem);
  const sent = await askErasure(note || null);
  if (!sent.ok) return failed(askProblem(sent.status));
  revalidatePath("/activity");
  return { done: "Your request was sent.", problem: null, note: "" };
}
