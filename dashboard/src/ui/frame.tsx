import { type ReactNode, Suspense } from "react";
import { countChanges, countIncidents, countWaiting, type Me } from "@/server/api";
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

/** What waits for this person, such as requests. The page does not wait for the number. */
async function Waiting({ ask }: { ask: () => Promise<number> }) {
  const number = await ask();
  return <Count number={number} words={`${number === 1 ? "waits" : "wait"} for you`} />;
}

/** The number of incidents that are not closed. */
const Incidents = async () => <Count number={(await countIncidents()) ?? 0} words="open" />;

function Count({ number, words }: { number: number; words: string }) {
  if (number < 1) return null;
  return (
    <>
      <span className={css.number} aria-hidden="true">
        {number > 99 ? "99+" : number}
      </span>
      <span className="unseen">
        {" "}
        ({number.toLocaleString("en")} {words})
      </span>
    </>
  );
}

/** The frame around every page of a signed-in person. */
export function Frame({ me, children }: { me: Me | null; children: ReactNode }) {
  const roles = me?.roles ?? [];
  const security = roles.includes("pharos-security");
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
        <nav className={css.bar} aria-label="Pages" data-many={roles.length > 0 || undefined}>
          <div className={css.brand}>
            <Logo />
          </div>
          <Places
            className={css.place}
            roles={roles}
            numbers={{
              "/approvals": me && (
                <Suspense fallback={null}>
                  <Waiting ask={countWaiting} />
                </Suspense>
              ),
              "/incidents": security && (
                <Suspense fallback={null}>
                  <Incidents />
                </Suspense>
              ),
              "/policies": (security || roles.includes("pharos-admin")) && (
                <Suspense fallback={null}>
                  <Waiting ask={countChanges} />
                </Suspense>
              ),
            }}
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
