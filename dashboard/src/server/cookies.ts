/**
 * Encrypted cookies. The browser keeps them and cannot read or change them.
 *
 * This file is also used by the proxy, so it only works with names and values.
 */

import { EncryptJWT, jwtDecrypt } from "jose";
import { settings } from "./settings";

/** What a signed-in person has. */
export interface Session {
  company: string;
  issuer: string;
  access: string;
  refresh: string | null;
  /** Only used to sign out */
  id: string | null;
  /** When the access token ends, in seconds */
  until: number;
}

/** What has to be remembered while the person is at the login service. */
export interface Flow {
  company: string;
  issuer: string;
  state: string;
  verifier: string;
  next: string;
}

/** Why somebody opens the session of somebody else. */
export interface Reason {
  /** Who gave it. Nobody else may use it */
  reader: string;
  session: string;
  user: string;
  text: string;
}

interface Kinds {
  session: Session;
  flow: Flow;
  reason: Reason;
}

const SECONDS: Record<keyof Kinds, number> = { session: 12 * 3600, flow: 600, reason: 900 };
const PIECE = 3800; // letters. A browser keeps at most 4096 bytes in one cookie
const MOST_PIECES = 3; // Node.js refuses a request with more than 16 KB of headers

export interface Cookie {
  name: string;
  value: string;
  /** 0 removes it */
  seconds: number;
}

export function cookieOptions(seconds: number) {
  return {
    httpOnly: true,
    // The answer of the login service comes from another site, so it cannot be "strict".
    sameSite: "lax" as const,
    secure: settings().address.startsWith("https:"),
    path: "/",
    maxAge: seconds,
  };
}

function nameOf(kind: keyof Kinds, piece: number): string {
  const name = `pharos_${kind}${piece === 0 ? "" : `_${piece}`}`;
  return settings().address.startsWith("https:") ? `__Host-${name}` : name;
}

/** Encrypt a value. The answer names every piece, so that old ones go away. */
export async function seal<K extends keyof Kinds>(kind: K, value: Kinds[K]): Promise<Cookie[]> {
  const text = await new EncryptJWT({ value })
    .setProtectedHeader({ alg: "dir", enc: "A256GCM" })
    .setAudience(kind) // a cookie of one kind is never taken for another one
    .setIssuedAt()
    .setExpirationTime(`${SECONDS[kind]}s`)
    .encrypt(settings().key);
  if (text.length > PIECE * MOST_PIECES) {
    // The ID token only makes signing out smoother.
    if ("id" in value && value.id) return seal(kind, { ...value, id: null });
    throw new Error(`the ${kind} is too large for a cookie`);
  }
  return Array.from({ length: MOST_PIECES }, (_, piece) => {
    const part = text.slice(piece * PIECE, (piece + 1) * PIECE);
    return { name: nameOf(kind, piece), value: part, seconds: part ? SECONDS[kind] : 0 };
  });
}

/** Every cookie of a kind, removed. */
export function nothing(kind: keyof Kinds): Cookie[] {
  return Array.from({ length: MOST_PIECES }, (_, piece) => ({
    name: nameOf(kind, piece),
    value: "",
    seconds: 0,
  }));
}

/** Read a value, or nothing when it is missing, too old or not ours. */
export async function open<K extends keyof Kinds>(
  kind: K,
  get: (name: string) => string | undefined,
): Promise<Kinds[K] | null> {
  let text = "";
  for (let piece = 0; piece < MOST_PIECES; piece++) {
    const part = get(nameOf(kind, piece));
    if (!part) break;
    text += part;
  }
  if (!text) return null;
  try {
    const found = await jwtDecrypt(text, settings().key, {
      audience: kind,
      keyManagementAlgorithms: ["dir"],
      contentEncryptionAlgorithms: ["A256GCM"],
    });
    return found.payload.value as Kinds[K];
  } catch {
    return null;
  }
}
