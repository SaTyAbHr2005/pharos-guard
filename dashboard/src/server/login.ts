/** Sign-in at the login service of a company, with OpenID Connect. */

import { createHash } from "node:crypto";
import * as openid from "openid-client";
import type { Flow, Session } from "./cookies";
import { isHere, settings } from "./settings";

const SCOPE = "openid profile email";
const TIME = 10; // seconds
const KEEP = 10 * 60_000; // milliseconds

export class LoginAway extends Error {}
export class NoSuchCompany extends Error {}

/** The address that the login service sends the person back to. */
export const callback = () => `${settings().address}/callback`;

const known = new Map<string, { at: number; config: Promise<openid.Configuration> }>();

/** Ask a login service about itself, once in a while. */
function service(issuer: string): Promise<openid.Configuration> {
  const before = known.get(issuer);
  if (before && Date.now() - before.at < KEEP) return before.config;
  const address = new URL(issuer);
  const { clientId, clientSecret } = settings();
  const secret = openid.ClientSecretPost(clientSecret);
  const config = openid.discovery(address, clientId, undefined, secret, {
    timeout: TIME,
    execute: isHere(address) ? [openid.allowInsecureRequests] : [],
  });
  known.set(issuer, { at: Date.now(), config });
  config.catch(() => known.delete(issuer));
  return config;
}

async function issuerOf(company: string): Promise<string> {
  if (!/^ten_[0-7][0-9A-HJKMNP-TV-Z]{25}$/.test(company)) throw new NoSuchCompany();
  const answer = await fetch(`${settings().api}/api/v1/companies/${company}/sign-in`, {
    cache: "no-store",
    signal: AbortSignal.timeout(TIME * 1000),
  }).catch(() => null);
  if (answer?.status === 404 || answer?.status === 422) throw new NoSuchCompany();
  if (!answer?.ok) throw new LoginAway();
  return (await answer.json()).issuer;
}

/** Return where the person signs in, and what has to be remembered until then. */
export async function begin(company: string, next: string): Promise<{ to: URL; flow: Flow }> {
  const issuer = await issuerOf(company);
  const config = await service(issuer).catch(() => {
    throw new LoginAway();
  });
  const verifier = openid.randomPKCECodeVerifier();
  const state = openid.randomState();
  const to = openid.buildAuthorizationUrl(config, {
    redirect_uri: callback(),
    scope: SCOPE,
    state,
    code_challenge: await openid.calculatePKCECodeChallenge(verifier),
    code_challenge_method: "S256",
  });
  return { to, flow: { company, issuer, state, verifier, next } };
}

/** Exchange the answer of the login service for a session. */
export async function finish(flow: Flow, search: string): Promise<Session> {
  const config = await service(flow.issuer);
  // The address is ours, and not the one of the request, which a proxy can change.
  const tokens = await openid.authorizationCodeGrant(config, new URL(callback() + search), {
    pkceCodeVerifier: flow.verifier,
    expectedState: flow.state,
    idTokenExpected: true,
  });
  return sessionFrom(flow, tokens, null);
}

function sessionFrom(
  who: Pick<Session, "company" | "issuer">,
  tokens: openid.TokenEndpointResponse & openid.TokenEndpointResponseHelpers,
  before: Session | null,
): Session {
  return {
    company: who.company,
    issuer: who.issuer,
    access: tokens.access_token,
    refresh: tokens.refresh_token ?? before?.refresh ?? null,
    id: tokens.id_token ?? before?.id ?? null,
    until: Math.floor(Date.now() / 1000) + (tokens.expiresIn() ?? 60),
  };
}

const running = new Map<string, Promise<Session | null>>();

/**
 * Get a new access token. The answer is null when the person has to sign in again.
 * Pages ask for several things at once, and some login services take a refresh
 * token only one time. So all of them share one answer.
 */
export function renew(session: Session): Promise<Session | null> {
  if (!session.refresh) return Promise.resolve(null);
  const name = createHash("sha256").update(session.refresh).digest("hex");
  const before = running.get(name);
  if (before) return before;
  const work = (async () => {
    try {
      const config = await service(session.issuer);
      const tokens = await openid.refreshTokenGrant(config, session.refresh as string);
      return sessionFrom(session, tokens, session);
    } catch (problem) {
      if (problem instanceof openid.ResponseBodyError) return null; // it was refused
      throw new LoginAway();
    }
  })();
  running.set(name, work);
  const forget = () => running.delete(name);
  work.then(() => setTimeout(forget, 30_000).unref(), forget);
  return work;
}

/** Return the address that also ends the session at the login service. */
export async function end(session: Session): Promise<string> {
  const home = `${settings().address}/sign-in`;
  try {
    const config = await service(session.issuer);
    if (session.refresh) await openid.tokenRevocation(config, session.refresh).catch(() => {});
    if (!session.id || !config.serverMetadata().end_session_endpoint) return home;
    return openid.buildEndSessionUrl(config, {
      id_token_hint: session.id,
      post_logout_redirect_uri: home,
    }).href;
  } catch {
    return home;
  }
}

/** Only a page of the dashboard, never an address that somebody put into a link. */
export function safeNext(value: string | null | undefined): string {
  const home = settings().address;
  if (!value?.startsWith("/") || !URL.canParse(value, home)) return "/";
  const found = new URL(value, home);
  // "/.//evil.example.com" has our origin, and its path would be another address.
  const to = found.pathname + found.search;
  return found.origin === home && new URL(to, home).origin === home ? to : "/";
}
