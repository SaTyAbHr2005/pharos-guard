"use client";

import Link, { useLinkStatus } from "next/link";
import { usePathname } from "next/navigation";
import css from "./frame.module.css";

const PLACES = [
  ["/", "Overview"],
  ["/sessions", "Sessions"],
  ["/agents", "Agents"],
] as const;

/** A light that passes along the top while the next page is on its way. */
export function Busy() {
  const { pending } = useLinkStatus();
  return pending ? (
    <span className={css.busy} role="status">
      <span className="unseen">Loading</span>
    </span>
  ) : null;
}

export function Places({ className }: { className: string | undefined }) {
  const path = usePathname();
  return PLACES.map(([to, name]) => (
    <Link
      key={to}
      href={to}
      prefetch={false}
      className={className}
      aria-current={(to === "/" ? path === "/" : path.startsWith(to)) ? "page" : undefined}
    >
      {name}
      <Busy />
    </Link>
  ));
}
