"use client";

import Link, { useLinkStatus } from "next/link";
import { usePathname } from "next/navigation";
import type { ReactNode } from "react";
import css from "./frame.module.css";

const PLACES: { to: string; name: string; also?: string; roles?: string[] }[] = [
  // The data map belongs to the overview.
  { to: "/", name: "Overview", also: "/data-map" },
  // The stops belong to the incidents.
  { to: "/incidents", name: "Incidents", also: "/stops", roles: ["pharos-security"] },
  { to: "/sessions", name: "Sessions" },
  { to: "/approvals", name: "Approvals" },
  { to: "/agents", name: "Agents" },
  { to: "/policies", name: "Policies", roles: ["pharos-security", "pharos-admin"] },
  { to: "/reports", name: "Reports", roles: ["pharos-security"] },
  { to: "/privacy", name: "Privacy", roles: ["pharos-privacy", "pharos-admin"] },
  { to: "/activity", name: "My activity" },
];

/** The places for a person with these roles. */
export const placesFor = (mine: string[]) =>
  PLACES.filter(({ roles }) => !roles || roles.some((role) => mine.includes(role)));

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
  roles,
  numbers,
}: {
  className: string | undefined;
  /** What the person may see depends on them */
  roles: string[];
  /** What stands beside a name, by its address */
  numbers: Record<string, ReactNode>;
}) {
  const path = usePathname();
  return placesFor(roles).map(({ to, name, also }) => (
    <Link
      key={to}
      href={to}
      prefetch={false}
      className={className}
      aria-current={
        (to === "/" ? path === "/" : path.startsWith(to)) || (also && path.startsWith(also))
          ? "page"
          : undefined
      }
    >
      {name}
      {/* The pages of the approvals, the incidents and the policies say it themselves. */}
      {!path.startsWith(to) && numbers[to]}
      <Busy />
    </Link>
  ));
}
