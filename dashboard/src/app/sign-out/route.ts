import { type NextRequest, NextResponse } from "next/server";
import { cookieOptions, nothing, open } from "@/server/cookies";
import { end } from "@/server/login";
import { settings } from "@/server/settings";

/** End the session here and at the login service. */
export async function POST(request: NextRequest): Promise<NextResponse> {
  const { address } = settings();
  if (request.headers.get("origin") !== address) {
    return new NextResponse(null, { status: 403 }); // another site cannot sign somebody out
  }
  const session = await open("session", (name) => request.cookies.get(name)?.value);
  const answer = NextResponse.redirect(session ? await end(session) : `${address}/sign-in`, 303);
  for (const one of [...nothing("session"), ...nothing("reason")]) {
    answer.cookies.set(one.name, one.value, cookieOptions(one.seconds));
  }
  return answer;
}
