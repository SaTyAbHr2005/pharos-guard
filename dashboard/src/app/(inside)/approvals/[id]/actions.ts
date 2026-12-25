"use server";

import { revalidatePath } from "next/cache";
import { type Decision, getApproval, getMe, sendDecision } from "@/server/api";
import { hasHidden } from "@/text";
import { decisionProblem, isId } from "@/words";

export interface Decided {
  /** The answer counts, or the request is closed. The page then shows how it stands */
  over: boolean;
  problem: string | null;
  /** What was typed, so that it is not lost when something went wrong */
  reason: string;
}

/** Approve or reject a request. The button that was pressed says which. */
export async function decide(_: Decided | null, form: FormData): Promise<Decided> {
  const read = (name: string) => {
    const value = form.get(name);
    return typeof value === "string" ? value.trim() : "";
  };
  const [id, decision] = [read("approval"), read("decision")];
  // A form sends every line end as two letters.
  const reason = read("reason").replaceAll("\r\n", "\n");
  const failed = (problem: string): Decided => ({ over: false, problem, reason });
  if (!isId(id, "apr")) return failed(decisionProblem(404));
  if (!isDecision(decision)) return failed("Press one of the two buttons.");
  if (hasHidden(reason)) {
    return failed("The reason holds letters that nobody can see. Type it again.");
  }
  if ([...reason].length > 500) return failed("Write at most 500 letters.");
  const sent = await sendDecision(id, decision, reason || null);
  if (!sent.ok && sent.status !== 409) return failed(decisionProblem(sent.status));
  // The number in the navigation changes too.
  revalidatePath("/", "layout");
  if (sent.ok) return { over: true, problem: null, reason: "" };
  // Somebody was faster, or this person has pressed twice.
  const [me, now] = await Promise.all([getMe(), getApproval(id)]);
  const mine =
    me.ok && now.ok ? now.value.decisions.filter((one) => one.person.id === me.value.user.id) : [];
  if (mine.some((one) => one.decision === decision)) {
    return { over: true, problem: null, reason: "" };
  }
  const problem =
    mine.length > 0
      ? "You have already decided, so this second answer did not count."
      : decisionProblem(409);
  return { over: true, problem, reason: "" };
}

const isDecision = (value: string): value is Decision =>
  value === "approved" || value === "rejected";
