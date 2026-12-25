"use server";

import { revalidatePath } from "next/cache";
import { answerReport, type ReportResult } from "@/server/api";
import { answerProblem, isAnswer } from "@/words";

export interface Closed {
  report: string;
  result: ReportResult | null;
  problem: string | null;
}

/** Close a report. The button that was pressed says which one, and with which answer. */
export async function closeReport(_: Closed | null, form: FormData): Promise<Closed> {
  const value = form.get("close");
  const [report = "", result = ""] = typeof value === "string" ? value.split(" ") : [];
  const failed = (status: number) => ({ report, result: null, problem: answerProblem(status) });
  if (!/^[a-z]+_[0-9A-Z]{26}$/.test(report)) return failed(404);
  if (!isAnswer(result)) return failed(422);
  const closed = await answerReport(report, result);
  if (!closed.ok) return failed(closed.status);
  revalidatePath("/reports");
  return { report, result, problem: null };
}
