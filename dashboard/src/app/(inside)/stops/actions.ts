"use server";

import { revalidatePath } from "next/cache";
import { stopProblem } from "@/incident";
import { liftStop, makeStop, type NewStop } from "@/server/api";
import { readReason } from "@/text";
import { isId } from "@/words";

export interface Changed {
  done: string | null;
  problem: string | null;
  /** What was typed, so that it is not lost when something went wrong */
  reason: string;
  agent: string;
}

/** Stop a session or an agent, or let it go on. The form says which. */
export async function changeStop(_: Changed | null, form: FormData): Promise<Changed> {
  const read = (name: string) => {
    const value = form.get(name);
    return typeof value === "string" ? value.trim() : "";
  };
  const typed = read("reason").replaceAll("\r\n", "\n");
  const failed = (problem: string): Changed => ({
    done: null,
    problem,
    reason: typed,
    agent: read("agent"),
  });
  const lifted = read("stop");
  const made = lifted ? null : wanted(read);
  if (lifted ? !isId(lifted, "stp") : !made) return failed(stopProblem(422, Boolean(lifted)));
  const { text: reason, problem } = readReason(typed);
  if (problem) return failed(problem);
  const sent = made ? await makeStop({ ...made, reason }) : await liftStop(lifted, reason);
  // It may already be so. Then the page has to show it.
  if (sent.ok || sent.status === 404 || sent.status === 409) revalidatePath("/", "layout");
  const done = (words: string): Changed => ({ done: words, problem: null, reason: "", agent: "" });
  if (sent.ok) {
    return done(
      made
        ? "It is stopped. It takes up to 15 seconds until the computer knows it."
        : "It can go on as soon as the computer knows it.",
    );
  }
  // Somebody was faster, or this person has pressed twice.
  const already = sent.status === 409 || (lifted !== "" && sent.status === 404);
  const words = stopProblem(sent.status, Boolean(lifted));
  return already ? done(words) : failed(words);
}

function wanted(read: (name: string) => string): Omit<NewStop, "reason"> | null {
  const [kind, session, user, agent] = ["kind", "session", "user", "agent"].map(read);
  const incident = read("incident");
  if (incident && !isId(incident, "inc")) return null;
  const incident_id = incident || null;
  if (kind === "session" && session && user && isId(session, "ses") && isId(user, "usr")) {
    return { kind, session_id: session, user_id: user, agent: null, incident_id };
  }
  // Without a person it would hit everybody, so the form has to say that in words.
  const all = user === "everybody";
  if (kind === "agent" && agent && user && (all || isId(user, "usr"))) {
    return { kind, session_id: null, user_id: all ? null : user, agent, incident_id };
  }
  return null;
}
