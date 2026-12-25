"use client";

import Link, { useLinkStatus } from "next/link";
import { usePathname } from "next/navigation";
import type { ReactNode } from "react";
import css from "./frame.module.css";

const PLACES = [
  { to: "/", name: "Overview" },
  // The stops belong to the incidents.
  { to: "/incidents", name: "Incidents", also: "/stops", security: true },
  { to: "/sessions", name: "Sessions" },
  { to: "/approvals", name: "Approvals" },
  { to: "/agents", name: "Agents" },
  { to: "/reports", name: "Reports", security: true },
];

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
  numbers,
}: {
  className: string | undefined;
  /** The person is in the security team */
  security: boolean;
  /** What stands beside a name, by its address */
  numbers: Record<string, ReactNode>;
}) {
  const path = usePathname();
  const shown = PLACES.filter((place) => security || !place.security);
  return shown.map(({ to, name, also }) => (
    <Link
      key={to}
      href={to}
      prefetch={false}
      className={className}
      aria-current={
        (to === "/" ? path === "/" : path.startsWith(to) || (also && path.startsWith(also)))
          ? "page"
          : undefined
      }
    >
      {name}
      {/* The pages of the approvals and of the incidents say it themselves. */}
      {!path.startsWith(to) && numbers[to]}
      <Busy />
    </Link>
  ));
}
