import { redirect } from "next/navigation";
import { type NextRequest, NextResponse } from "next/server";
import { getCopy } from "@/server/api";
import { onlyComplete } from "@/server/complete";
import { settings } from "@/server/settings";
import { readReason } from "@/text";
import { isId } from "@/words";

const MOST = 20_000; // bytes of a form with one reason

/** Save a copy of the data of the reader, or of one person with a reason, as a file. */
export async function POST(request: NextRequest): Promise<Response> {
  const { address } = settings();
  // Another site cannot make somebody save a file, or use up the copies of today.
  if (request.headers.get("origin") !== address) return new NextResponse(null, { status: 403 });
  const length = Number(request.headers.get("content-length") ?? Number.NaN);
  if (!(length <= MOST)) return new NextResponse(null, { status: 413 });
  const form = await request.formData().catch(() => null);
  const read = (name: string) => {
    const value = form?.get(name);
    return typeof value === "string" ? value.trim() : "";
  };
  const person = read("person");
  // The page then says why there is no file. This also works without a script.
  const back = (code: string) =>
    NextResponse.redirect(
      `${address}${person ? "/privacy" : "/activity"}?copy=${code}#${person ? "person" : "copy"}`,
      303,
    );
  if (!form) return back("away");
  if (person && !isId(person, "usr")) return back("404");
  const { text: reason, problem } = readReason(read("reason"));
  if (person && problem) return back("reason");
  const found = person ? await getCopy(person, reason) : await getCopy(null);
  if (typeof found === "number") {
    if (found === 401) return NextResponse.redirect(`${address}/sign-in?again=1`, 303);
    return back([403, 404, 429].includes(found) ? String(found) : "away");
  }
  const today = new Date().toISOString().slice(0, 10);
  const name = person ? `pharos-${person}-${today}` : `pharos-my-data-${today}`;
  return new Response(found.body?.pipeThrough(onlyComplete()) ?? null, {
    headers: {
      "Content-Type": "application/x-ndjson; charset=utf-8",
      "Content-Disposition": `attachment; filename="${name}.txt"`,
      "Cache-Control": "no-store",
    },
  });
}

/** Coming back from the sign-in, or a typed address. A file is only made for a form. */
export function GET(): never {
  redirect("/activity");
}
