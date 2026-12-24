"use server";

import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import { cookieOptions, seal } from "@/server/cookies";
import { plain } from "@/text";
import { isId } from "@/words";

/** Remember for some minutes why this session is opened. The API writes it down. */
export async function giveReason(_: string | null, form: FormData): Promise<string | null> {
  const read = (name: string) => {
    const value = form.get(name);
    return typeof value === "string" ? value.trim() : "";
  };
  const [session, user, text] = [read("session"), read("user"), read("reason")];
  if (!isId(session, "ses") || !isId(user, "usr")) return "This session does not exist.";
  const clean = plain(text.replace(/\s+/g, " "));
  const letters = [...clean].length;
  if (letters < 10 || letters > 300) return "Write 10 to 300 letters.";
  const jar = await cookies();
  for (const one of await seal("reason", { session, user, text: clean })) {
    jar.set(one.name, one.value, cookieOptions(one.seconds));
  }
  redirect(`/sessions/${session}?user=${user}`);
}
