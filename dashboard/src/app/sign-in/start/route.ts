import { type NextRequest, NextResponse } from "next/server";
import { cookieOptions, seal } from "@/server/cookies";
import { begin, NoSuchCompany, safeNext } from "@/server/login";
import { settings } from "@/server/settings";

/** Send the person to the login service of the company. */
export async function GET(request: NextRequest): Promise<NextResponse> {
  const asked = request.nextUrl.searchParams;
  const company = (asked.get("company") ?? "").trim();
  const next = safeNext(asked.get("next"));
  try {
    const { to, flow } = await begin(company, next);
    const answer = NextResponse.redirect(to, 303);
    for (const one of await seal("flow", flow)) {
      answer.cookies.set(one.name, one.value, cookieOptions(one.seconds));
    }
    return answer;
  } catch (problem) {
    const back = new URL("/sign-in", settings().address);
    back.searchParams.set("problem", problem instanceof NoSuchCompany ? "company" : "away");
    if (next !== "/") back.searchParams.set("next", next);
    return NextResponse.redirect(back, 303);
  }
}
