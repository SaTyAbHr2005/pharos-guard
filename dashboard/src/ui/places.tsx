"use client";

import Link, { useLinkStatus } from "next/link";
import { usePathname } from "next/navigation";
import type { ReactNode } from "react";
import css from "./frame.module.css";

const PLACES = [
  ["/", "Overview"],
  ["/sessions", "Sessions"],
  ["/approvals", "Approvals"],
  ["/agents", "Agents"],
] as const;
const REPORTS = ["/reports", "Reports"] as const;

/** A light that passes along the top while the next page is on its way. */
export function Busy() {
  const { pending } = useLinkStatus();
  return pending ? (
    <span className={css.busy} role="status">
      <span className="unseen">Loading</span>
    </span>
  ) : null;
}

export function Places({
  className,
  security,
  waiting,
}: {
  className: string | undefined;
  /** The person is in the security team */
  security: boolean;
  /** How many requests wait for the person */
  waiting: ReactNode;
}) {
  const path = usePathname();
  return [...PLACES, ...(security ? [REPORTS] : [])].map(([to, name]) => (
    <Link
      key={to}
      href={to}
      prefetch={false}
      className={className}
      aria-current={(to === "/" ? path === "/" : path.startsWith(to)) ? "page" : undefined}
    >
      {name}
      {/* The pages of the approvals say it themselves. */}
      {to === "/approvals" && !path.startsWith(to) && waiting}
      <Busy />
    </Link>
  ));
}
