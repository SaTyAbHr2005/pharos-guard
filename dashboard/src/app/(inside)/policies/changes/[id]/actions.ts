"use server";

import { revalidatePath } from "next/cache";
import { type Deed, deedProblem, isDeed } from "@/policy";
import { readNote } from "@/privacy";
import { decideChange, getChange, moveChange, testChange } from "@/server/api";
import { isId } from "@/words";

export interface Worked {
  deed: Deed | null;
  done: string | null;
  problem: string | null;
  /** What was typed, so that it is not lost when something went wrong */
  answer: string;
  days: number;
}

const DONE: Record<Deed, string> = {
  test: "The test is done.",
  send: "It was sent. Now somebody else has to decide.",
  withdraw: "You took it back. Nothing was changed.",
  published: "It is published. Computers that are on get it within about a minute.",
  refused: "It was refused. Nothing was changed.",
};

/** Test, send, take back or decide. The button that was pressed says which. */
export async function workOnChange(_: Worked | null, form: FormData): Promise<Worked> {
  const read = (name: string) => {
    const value = form.get(name);
    return typeof value === "string" ? value.trim() : "";
  };
  const [id, deed, seen] = [read("change"), read("do"), read("seen")];
  const days = [7, 14, 30].find((one) => one === Number(read("days"))) ?? 14;
  const refuses = deed === "refused";
  // Only who refuses has to say why.
  const { text: answer, problem } = readNote(read("answer"), refuses ? 10 : 0);
  const state: Worked = {
    deed: isDeed(deed) ? deed : null,
    done: null,
    problem: null,
    answer,
    days,
  };
  const failed = (words: string): Worked => ({ ...state, problem: words });
  if (!isDeed(deed)) return failed("Press one of the buttons.");
  if (!isId(id, "chg")) return failed(deedProblem(deed, 404));
  const decides = deed === "published" || refuses;
  if (decides && problem) return failed(problem);
  if (decides && seen !== "" && !/^\d{1,9}$/.test(seen)) return failed(deedProblem(deed, 422));

  const sent =
    deed === "test"
      ? await testChange(id, days)
      : decides
        ? await decideChange(id, {
            decision: deed,
            answer: answer || null,
            seen_version: seen === "" ? null : Number(seen),
          })
        : await moveChange(id, deed);
  // It may stand in another way now. Then the page and the number beside its name show it.
  if (sent.ok || [403, 404, 409].includes(sent.status)) revalidatePath("/", "layout");
  if (sent.ok) return { ...state, done: DONE[deed], answer: "" };
  if (decides && sent.status === 409) {
    const now = await getChange(id);
    if (now.ok && now.value.status !== "waiting") {
      return failed("Somebody else has already decided, so your answer did not count.");
    }
  }
  return failed(deedProblem(deed, sent.status));
}
