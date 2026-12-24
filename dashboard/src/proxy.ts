/** Runs before every page: security headers, and a session that is still good. */

import { type NextRequest, NextResponse } from "next/server";
import { type Cookie, cookieOptions, nothing, open, type Session, seal } from "./server/cookies";
import { LoginAway, renew } from "./server/login";
import { isHere } from "./server/settings";

const PUBLIC = new Set(["/sign-in", "/sign-in/start", "/callback", "/sign-out", "/health"]);
// One fixed rule that the lists of Astryx add while they open. Only this exact text
// is allowed. After a new version of Astryx, the browser tests say when it changes.
const LIST_STYLE = "'sha256-MnwGIBrRXVQHgpLhAt8k0XQB8sY3iNsE7GsoIbc1iaw='";
const EARLY = 30; // seconds before the end of a token

export async function proxy(request: NextRequest): Promise<NextResponse> {
  const { pathname, search } = request.nextUrl;
  const changes: Cookie[] = [];
  let away = false;
  let session = await open("session", (name) => request.cookies.get(name)?.value);
  const before = session !== null;
  if (session && session.until - EARLY < Date.now() / 1000 && pathname !== "/sign-out") {
    try {
      session = await renew(session);
      changes.push(...(session ? await seal("session", session) : nothing("session")));
    } catch (problem) {
      // The page then says that the server does not answer.
      if (!(problem instanceof LoginAway)) throw problem;
      away = true;
    }
  }
  if (!session && !PUBLIC.has(pathname)) {
    const to = new URL("/sign-in", request.nextUrl);
    if (before) to.searchParams.set("again", "1");
    if (pathname !== "/") to.searchParams.set("next", pathname + search);
    return finished(NextResponse.redirect(to), changes, null);
  }
  const nonce = btoa(crypto.randomUUID());
  const policy = policyFor(nonce, session);
  for (const { name, value, seconds } of changes) {
    // The page of this request has to see the new session too.
    if (seconds) request.cookies.set(name, value);
    else request.cookies.delete(name);
  }
  const headers = new Headers(request.headers);
  headers.set("Content-Security-Policy", policy); // Next.js finds the nonce here
  // For the pages. They are set for every request, so nobody else can choose them.
  headers.set("x-pharos-path", pathname + search);
  headers.set("x-pharos-login", away ? "away" : "here");
  return finished(NextResponse.next({ request: { headers } }), changes, policy);
}

function finished(answer: NextResponse, changes: Cookie[], policy: string | null): NextResponse {
  for (const { name, value, seconds } of changes) {
    answer.cookies.set(name, value, cookieOptions(seconds));
  }
  answer.headers.set("Content-Security-Policy", policy ?? "default-src 'none'");
  answer.headers.set("Cache-Control", "no-store");
  // Other sites learn nothing. With "no-referrer", our own forms would not say either
  // where they come from, and signing out checks that.
  answer.headers.set("Referrer-Policy", "same-origin");
  answer.headers.set("X-Content-Type-Options", "nosniff");
  answer.headers.set("Cross-Origin-Opener-Policy", "same-origin");
  answer.headers.set("Cross-Origin-Resource-Policy", "same-origin");
  answer.headers.set("Permissions-Policy", "camera=(), geolocation=(), microphone=()");
  return answer;
}

function policyFor(nonce: string, session: Session | null): string {
  const development = process.env.NODE_ENV === "development" ? " 'unsafe-eval'" : "";
  // Signing out goes on to the login service.
  const login = session ? new URL(session.issuer) : null;
  const allowed = login && (login.protocol === "https:" || isHere(login)) ? ` ${login.origin}` : "";
  return [
    "default-src 'none'",
    `script-src 'self' 'nonce-${nonce}' 'strict-dynamic'${development}`,
    `style-src 'self' 'nonce-${nonce}' ${LIST_STYLE}`,
    "style-src-attr 'unsafe-inline'", // sizes of strokes and bars. Nothing from an event gets there
    "img-src 'self'",
    "font-src 'self'",
    "connect-src 'self'",
    "manifest-src 'self'",
    `form-action 'self'${allowed}`,
    "frame-ancestors 'none'",
    "base-uri 'none'",
  ].join("; ");
}

export const config = { matcher: ["/((?!_next/static/|icon\\.svg$).*)"] };
