"use server";

import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import { getMe } from "@/server/api";
import { cookieOptions, seal } from "@/server/cookies";
import { hasHidden } from "@/text";
import { isId } from "@/words";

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
