import { type ReactNode, Suspense } from "react";
import { countWaiting, type Me } from "@/server/api";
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

/** The number of requests that wait for this person. The page does not wait for it. */
async function Waiting() {
  const number = await countWaiting();
  if (number < 1) return null;
  return (
    <>
      <span className={css.number} aria-hidden="true">
        {number > 99 ? "99+" : number}
      </span>
      <span className="unseen">
        {" "}
        ({number.toLocaleString("en")} {number === 1 ? "waits" : "wait"} for you)
      </span>
    </>
  );
}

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
          <Places
            className={css.place}
            security={me?.roles.includes("pharos-security") ?? false}
            waiting={
              me && (
                <Suspense fallback={null}>
                  <Waiting />
                </Suspense>
              )
            }
          />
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
