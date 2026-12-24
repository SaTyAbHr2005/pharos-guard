import { type NextRequest, NextResponse } from "next/server";
import { type Cookie, cookieOptions, nothing, open, seal } from "@/server/cookies";
import { finish } from "@/server/login";
import { settings } from "@/server/settings";

const YEAR = 365 * 24 * 3600;

/** The person comes back from the login service. */
export async function GET(request: NextRequest): Promise<NextResponse> {
  const flow = await open("flow", (name) => request.cookies.get(name)?.value);
  let to = "/sign-in?problem=refused";
  // The flow works one time only, and a reason belongs to the person who gave it.
  const changes: Cookie[] = [...nothing("flow"), ...nothing("reason")];
  if (flow) {
    try {
      changes.push(...(await seal("session", await finish(flow, request.nextUrl.search))));
      // It is not a secret, and saves typing it the next time.
      changes.push({ name: "pharos_company", value: flow.company, seconds: YEAR });
      to = flow.next;
    } catch (problem) {
      console.error("a sign-in failed:", problem instanceof Error ? problem.name : "unknown");
    }
  }
  const answer = NextResponse.redirect(new URL(to, settings().address), 303);
  for (const one of changes) answer.cookies.set(one.name, one.value, cookieOptions(one.seconds));
  return answer;
}
