"use server";

import { revalidatePath } from "next/cache";
import { type ChatCode, makeChatCode, removeChatAccount } from "@/server/api";
import { chatProblem } from "@/words";

export interface Changed {
  code: ChatCode | null;
  removed: boolean;
  problem: string | null;
}

/** Make a code for Slack, or remove the account. The button that was pressed says which. */
export async function changeChat(_: Changed | null, form: FormData): Promise<Changed> {
  if (form.get("do") === "remove") {
    const gone = await removeChatAccount();
    // 404 means that it was removed before, for example with a second press.
    const removed = gone.ok || gone.status === 404;
    if (removed) revalidatePath("/chat");
    return { code: null, removed, problem: gone.ok || removed ? null : chatProblem(gone.status) };
  }
  const made = await makeChatCode();
  if (!made.ok) return { code: null, removed: false, problem: chatProblem(made.status) };
  return { code: made.value, removed: false, problem: null };
}
