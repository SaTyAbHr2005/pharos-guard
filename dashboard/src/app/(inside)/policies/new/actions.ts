"use server";

import { revalidatePath } from "next/cache";
import { redirect } from "next/navigation";
import {
  type Draft,
  FIELDS,
  formOf,
  idIn,
  readDraft,
  saveProblem,
  type Wrong,
  wrongWith,
} from "@/policy";
import { readNote } from "@/privacy";
import { editChange, makeChange, type NewChange, type PolicyMode } from "@/server/api";
import { start } from "@/text";
import { isId } from "@/words";

export interface Saved {
  problems: Wrong[];
  /** What was typed, so that it is not lost when something went wrong */
  draft: Draft | null;
  cedar: string;
  mode: PolicyMode;
  note: string;
}

const LONGEST = 65_536; // letters of one policy

/** Make a draft, or change the own one. Then the page of the change opens. */
export async function saveChange(_: Saved | null, sent: FormData): Promise<Saved> {
  const read = (name: string) => {
    const value = sent.get(name);
    return typeof value === "string" ? value : "";
  };
  const [way, change, policy, version] = ["way", "change", "policy", "version"].map(read);
  const mode: PolicyMode = read("mode") === "enforce" ? "enforce" : "silent";
  const draft = way === "form" ? readDraft(sent) : null;
  // A form sends every line end as two letters.
  const cedar = read("cedar").replaceAll("\r\n", "\n").trim();
  const { text: note, problem } = readNote(read("note"), 10);
  const failed = (problems: Wrong[]): Saved => ({ problems, draft, cedar, mode, note });
  const problems: Wrong[] = [];
  const body: NewChange = {
    kind: "set",
    policy_id: policy || null,
    mode,
    form: null,
    cedar: null,
    restore_version: null,
    note,
  };
  if (way === "form" && draft) {
    body.form = formOf(draft);
    const blanks = read("blanks").split(",");
    problems.push(
      ...wrongWith(
        body.form,
        blanks.filter((one) => Object.hasOwn(FIELDS, one)),
      ),
    );
  } else if (way === "text") {
    body.cedar = cedar;
    body.policy_id ??= idIn(cedar);
    if (!cedar) problems.push({ field: "cedar", text: "Write the policy." });
    else if ([...cedar].length > LONGEST) {
      problems.push({ field: "cedar", text: "The text is too long for one policy." });
    } else if (!body.policy_id) {
      problems.push({
        field: "cedar",
        text: 'The text needs an ID in small letters, such as @id("company.my_policy").',
      });
    }
  } else if (way === "restore" && /^[1-9]\d{0,8}$/.test(version ?? "")) {
    Object.assign(body, { kind: "restore", mode: null, policy_id: null });
    body.restore_version = Number(version);
  } else if (way === "remove" && policy) {
    Object.assign(body, { kind: "remove", mode: null });
  } else if (way !== "mode" || !policy) {
    return failed([{ field: null, text: "A part of this form is missing. Load the page again." }]);
  }
  if (problem) problems.push({ field: "note", text: problem });
  if (change && !isId(change, "chg")) problems.push({ field: null, text: saveProblem(404) });
  if (problems.length > 0) return failed(problems);

  const saved = change ? await editChange(change, body) : await makeChange(body);
  if (!saved.ok) {
    const said = (saved.problems ?? []).map((text) => ({ field: null, text: start(text, 600) }));
    return failed(said.length > 0 ? said : [{ field: null, text: saveProblem(saved.status) }]);
  }
  revalidatePath("/policies", "layout");
  const id = saved.value?.change_id ?? "";
  return redirect(isId(id, "chg") ? `/policies/changes/${id}` : "/policies");
}
