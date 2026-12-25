"use server";

import { revalidatePath } from "next/cache";
import { evidenceProblem, incidentProblem, isResult } from "@/incident";
import { changeIncident, getEvidence, getMe, sendNote } from "@/server/api";
import { hasHidden, readReason } from "@/text";
import { isId } from "@/words";

const reader = (form: FormData) => (name: string) => {
  const value = form.get(name);
  // A form sends every line end as two letters.
  return typeof value === "string" ? value.trim().replaceAll("\r\n", "\n") : "";
};

export interface Changed {
  done: string | null;
  problem: string | null;
}

/**
 * Change an incident. The button that was pressed says what it should be afterwards, and
 * not what to turn around, so pressing twice changes nothing more.
 */
export async function changeWork(_: Changed | null, form: FormData): Promise<Changed> {
  const read = reader(form);
  const [id, wish] = [read("incident"), read("do")];
  const failed = (problem: string): Changed => ({ done: null, problem });
  if (!isId(id, "inc")) return failed(incidentProblem(404));
  const [what = "", result = ""] = wish.split(" ");
  let change: Parameters<typeof changeIncident>[1];
  let done: string;
  if (wish === "take") {
    const me = await getMe();
    if (!me.ok) return failed(incidentProblem(0));
    change = { owner_id: me.value.user.id, status: "working" };
    done = "You work on it now.";
  } else if (wish === "free") {
    change = { owner_id: null };
    done = "Nobody works on it now.";
  } else if (wish === "working") {
    change = { status: "working" };
    done = "It now says that work has started.";
  } else if (wish === "new") {
    change = { status: "new" };
    done = "It is new again.";
  } else if (what === "close" && isResult(result)) {
    // Nobody closes what they have not seen.
    change = { status: "closed", result, updated_at: read("seen") };
    done = "It is closed.";
  } else return failed("Press one of the buttons.");
  const sent = await changeIncident(id, change);
  if (!sent.ok) return failed(incidentProblem(sent.status));
  // The number in the navigation changes too.
  revalidatePath("/", "layout");
  return { done, problem: null };
}

export interface Noted extends Changed {
  /** What was typed, so that it is not lost when something went wrong */
  text: string;
}

export async function addNote(_: Noted | null, form: FormData): Promise<Noted> {
  const read = reader(form);
  const [id, text] = [read("incident"), read("note")];
  const failed = (problem: string): Noted => ({ done: null, problem, text });
  if (!isId(id, "inc")) return failed(incidentProblem(404));
  if (!text) return failed("Write something first.");
  if (hasHidden(text)) return failed("The note holds letters that nobody can see. Type it again.");
  if ([...text].length > 2000) return failed("Write at most 2,000 letters.");
  const sent = await sendNote(id, text);
  if (!sent.ok) return failed(incidentProblem(sent.status));
  revalidatePath(`/incidents/${id}`);
  return { done: "The note was added.", problem: null, text: "" };
}

export interface Shown {
  /** The full text. It is only in this answer, and gone when the page is loaded again */
  text: string | null;
  cut: boolean;
  problem: string | null;
  reason: string;
}

/** Show the full text behind one event. The API writes the reason down before it reads it. */
export async function showText(_: Shown | null, form: FormData): Promise<Shown> {
  const read = reader(form);
  const [incident, id, typed] = [read("incident"), read("evidence"), read("reason")];
  const failed = (problem: string): Shown => ({ text: null, cut: false, problem, reason: typed });
  if (!isId(incident, "inc") || !isId(id, "evd")) return failed(evidenceProblem(404));
  const { text: reason, problem } = readReason(typed);
  if (problem) return failed(problem);
  const found = await getEvidence(incident, id, reason);
  if (!found.ok) return failed(evidenceProblem(found.status));
  revalidatePath(`/incidents/${incident}`); // the view is a line in the history
  return { text: found.value.text, cut: found.value.cut, problem: null, reason: "" };
}
