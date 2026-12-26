"use server";

import { revalidatePath } from "next/cache";
import { askForProblem, eraseProblem, readNote } from "@/privacy";
import { askErasureOf, decideErasure, type FoundPerson, findPeople, getMe } from "@/server/api";
import { hasHidden } from "@/text";
import { isId } from "@/words";

const reader = (form: FormData) => (name: string) => {
  const value = form.get(name);
  return typeof value === "string" ? value.trim() : "";
};

export interface Decided {
  /** Which request it was about */
  request: string;
  done: string | null;
  problem: string | null;
  /** What was typed, so that it is not lost when something went wrong */
  answer: string;
  left: boolean;
}

/** Decide about a request to delete data. The API checks who may do it. */
export async function decideRequest(_: Decided | null, form: FormData): Promise<Decided> {
  const read = reader(form);
  const [request, decision] = [read("request"), read("decision")];
  const left = read("left") === "yes";
  const { text: answer, problem } = readNote(read("answer"), 10);
  const failed = (words: string): Decided => ({
    request,
    done: null,
    problem: words,
    answer,
    left,
  });
  if (!isId(request, "ers")) return failed(eraseProblem(404));
  if (decision !== "approved" && decision !== "refused") return failed("Press one of the buttons.");
  if (problem) return failed(problem);
  const approved = decision === "approved";
  // Who refuses deletes nothing, also when the choice was made.
  const sent = await decideErasure(request, { decision, answer, person_left: approved && left });
  // Somebody else may have decided. Then the page has to show it.
  if (sent.ok || sent.status === 404 || sent.status === 409) revalidatePath("/privacy");
  if (!sent.ok) return failed(eraseProblem(sent.status));
  const done = approved
    ? "The data is being deleted. It takes at least 10 minutes. The person can read your answer."
    : "Nothing was deleted. The person can read your answer.";
  return { request, done, problem: null, answer: "", left: false };
}

export interface People {
  /** Null before the first search */
  found: FoundPerson[] | null;
  /** What was searched */
  typed: string;
  /** The person that a request was made for, or null when it is about the search */
  about: string | null;
  done: string | null;
  problem: string | null;
  note: string;
}

/**
 * Find a person, or ask that the data of one of them is deleted. It is one action, so that
 * the people that were found stay on the page without a script too.
 */
export async function workOnPerson(before: People | null, form: FormData): Promise<People> {
  const read = reader(form);
  const about = read("person");
  const typed = about ? (before?.typed ?? "") : read("name");
  const state: People = {
    found: before?.found ?? null,
    typed,
    about: about || null,
    done: null,
    problem: null,
    note: "",
  };
  if (!about) {
    const letters = [...typed].length;
    if (hasHidden(typed)) {
      return { ...state, problem: "The name holds letters that nobody can see. Type it again." };
    }
    if (letters < 2 || letters > 100) return { ...state, problem: "Write 2 to 100 letters." };
    const answer = await findPeople(typed);
    if (answer.ok) return { ...state, found: answer.value.people };
    const problem =
      answer.status === 403 || answer.status === 422
        ? "The server did not take this. Write another name."
        : "The server does not answer. Try again in a minute.";
    return { ...state, problem };
  }
  const { text: note, problem } = readNote(read("note"), 10);
  const failed = (words: string): People => ({ ...state, problem: words, note });
  if (!isId(about, "usr")) return failed(askForProblem(404));
  if (problem) return failed(problem);
  const me = await getMe();
  if (!me.ok) return failed(askForProblem(0));
  if (me.value.user.id === about) return failed("For your own data, use My activity.");
  const sent = await askErasureOf(about, note);
  if (!sent.ok) return failed(askForProblem(sent.status));
  revalidatePath("/privacy");
  return { ...state, done: "The request was made. Now somebody else has to decide." };
}
