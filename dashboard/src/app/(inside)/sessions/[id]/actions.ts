"use server";

import { revalidatePath } from "next/cache";
import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import { getMe, type OwnReport, sendReport } from "@/server/api";
import { cookieOptions, seal } from "@/server/cookies";
import { hasHidden } from "@/text";
import { isId, reportProblem } from "@/words";

/** Remember for some minutes why this session is opened. The API writes it down. */
export async function giveReason(_: string | null, form: FormData): Promise<string | null> {
  const read = (name: string) => {
    const value = form.get(name);
    return typeof value === "string" ? value.trim() : "";
  };
  const [session, user, cursor, text] = ["session", "user", "cursor", "reason"].map(read);
  if (!session || !user || !isId(session, "ses") || !isId(user, "usr")) {
    return "This session does not exist.";
  }
  const clean = (text ?? "").replace(/\s+/g, " ");
  if (hasHidden(clean)) return "The reason holds letters that nobody can see. Type it again.";
  const letters = [...clean].length;
  if (letters < 10 || letters > 300) return "Write 10 to 300 letters.";
  const me = await getMe();
  if (!me.ok) return "The server does not answer. Try again in a minute.";
  const jar = await cookies();
  const made = await seal("reason", { reader: me.value.user.id, session, user, text: clean });
  for (const one of made) jar.set(one.name, one.value, cookieOptions(one.seconds));
  redirect(`/sessions/${session}?${new URLSearchParams({ user, ...(cursor && { cursor }) })}`);
}

export interface Sent {
  report: OwnReport | null;
  problem: string | null;
  /** What was typed, so that it is not lost when something went wrong */
  note: string;
}

/** Tell the security team that a stop was wrong. It changes nothing by itself. */
export async function reportStop(_: Sent | null, form: FormData): Promise<Sent> {
  const read = (name: string) => {
    const value = form.get(name);
    return typeof value === "string" ? value.trim() : "";
  };
  const [session, action] = [read("session"), read("action")];
  // A form sends every line end as two letters.
  const note = read("note").replaceAll("\r\n", "\n");
  const failed = (problem: string): Sent => ({ report: null, problem, note });
  if (!isId(session, "ses") || !isId(action, "act")) return failed(reportProblem(404));
  if (hasHidden(note)) return failed("The note holds letters that nobody can see. Type it again.");
  if ([...note].length > 500) return failed("Write at most 500 letters.");
  const sent = await sendReport(session, action, note || null);
  if (!sent.ok) return failed(reportProblem(sent.status));
  revalidatePath(`/sessions/${session}`);
  return { report: sent.value, problem: null, note: "" };
}
