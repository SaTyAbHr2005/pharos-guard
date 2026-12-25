import type { ReactNode } from "react";
import type { Me } from "@/server/api";
import css from "./frame.module.css";
import { Hostile } from "./hostile";
import { Places } from "./places";
import { Mark } from "./signs";

const SignOut = () => (
  <form action="/sign-out" method="post">
    <button type="submit" className={css.out}>
      Sign out
    </button>
  </form>
);

const Logo = () => (
  <a href="/" className={css.logo}>
    <Mark /> Pharos
  </a>
);

/** The frame around every page of a signed-in person. */
export function Frame({ me, children }: { me: Me | null; children: ReactNode }) {
  return (
    <>
      <a href="#main" className={css.skip}>
        Skip the navigation
      </a>
      <div className={css.frame}>
        <header className={css.top}>
          <Logo />
          <SignOut />
        </header>
        <nav className={css.bar} aria-label="Pages">
          <div className={css.brand}>
            <Logo />
          </div>
          <Places className={css.place} security={me?.roles.includes("pharos-security") ?? false} />
          <div className={css.person}>
            {me && (
              <p className="small">
                <Hostile>{me.user.name}</Hostile>
                <br />
                <span className="quiet">
                  <Hostile>{me.company.name}</Hostile>
                </span>
              </p>
            )}
            <SignOut />
          </div>
        </nav>
        <main id="main" className={css.main} tabIndex={-1}>
          {children}
        </main>
      </div>
    </>
  );
}
