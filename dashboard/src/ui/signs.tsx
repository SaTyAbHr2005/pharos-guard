/** One set of signs (DESIGN.md, section 7). They always stand beside a word. */

import type { Level } from "@/server/api";
import type { State } from "@/words";

const DRAWN = {
  stopped: (
    <>
      <circle cx="10" cy="10" r="7.25" />
      <path d="M5.5 10h9" />
    </>
  ),
  asked: (
    <>
      <circle cx="10" cy="10" r="7.25" />
      <path d="M7.9 8a2.1 2.1 0 1 1 3 1.9c-.6.3-.9.7-.9 1.4M10 13.9v.1" />
    </>
  ),
  confirmed: <path d="m4 10.5 4 4 8-9" />,
  failed: <path d="m5.5 5.5 9 9m0-9-9 9" />,
  quiet: <circle cx="10" cy="10" r="1.6" fill="currentColor" stroke="none" />,
  talk: <path d="M3.5 4.5h13v9h-7l-3.5 3v-3h-2.5z" />,
  full: (
    <>
      <path d="M10 2.5 16.5 5v5c0 4-2.7 6.6-6.5 7.7C6.2 16.6 3.5 14 3.5 10V5z" />
      <path d="m7 10 2.2 2.2L13 8" />
    </>
  ),
  half: (
    <>
      <path d="M10 2.5 16.5 5v5c0 4-2.7 6.6-6.5 7.7C6.2 16.6 3.5 14 3.5 10V5z" />
      <path d="M10 2.5v15.2C6.2 16.6 3.5 14 3.5 10V5z" fill="currentColor" />
    </>
  ),
  eye: (
    <>
      <path d="M1.8 10S4.8 4.5 10 4.5 18.2 10 18.2 10 15.2 15.5 10 15.5 1.8 10 1.8 10z" />
      <circle cx="10" cy="10" r="2.4" />
    </>
  ),
} as const;

const SHIELDS: Record<Level, keyof typeof DRAWN> = {
  protected: "full",
  partly_protected: "half",
  monitor_only: "eye",
};

export function Sign({ of }: { of: State | Level }) {
  const name = of in SHIELDS ? SHIELDS[of as Level] : (of as State);
  return (
    <svg
      viewBox="0 0 20 20"
      width="20"
      height="20"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      {DRAWN[name]}
    </svg>
  );
}

/** The logo: a tower of three strokes and its beam. */
export function Mark({ size = 28 }: { size?: number }) {
  return (
    <svg viewBox="0 0 28 28" width={size} height={size} aria-hidden="true" fill="currentColor">
      <path d="M8 9.5h4v3H8zM7 14h6v5H7zM5.5 20.5h9V26h-9z" />
      <path d="M13.5 9.2 27 3.5v12.3l-13.5-3.5z" opacity=".55" />
    </svg>
  );
}
