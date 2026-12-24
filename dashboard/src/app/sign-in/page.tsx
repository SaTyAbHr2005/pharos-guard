import type { Metadata } from "next";
import { cookies } from "next/headers";
import { safeNext } from "@/server/login";
import { one } from "@/server/person";
import { Scene } from "@/ui/scene";
import { Mark } from "@/ui/signs";
import { SignInForm } from "./form";
import css from "./page.module.css";

export const metadata: Metadata = { title: "Sign in" };

const PROBLEMS: Record<string, string> = {
  company: "There is no company with this ID. Check it, or ask the person who manages Pharos.",
  away: "The login of this company does not answer right now. Try again in a minute.",
  refused: "The sign-in did not work. Try it one more time.",
};

export default async function SignIn({ searchParams }: PageProps<"/sign-in">) {
  const asked = await searchParams;
  const company = one(asked, "company") ?? (await cookies()).get("pharos_company")?.value ?? "";
  const problem = one(asked, "problem") ?? "";
  return (
    <Scene>
      <main className={css.page}>
        <p className={css.logo}>
          <Mark /> Pharos
        </p>
        <div className={css.words}>
          <h1 className="unseen">Sign in to Pharos</h1>
          <p>What was asked.</p>
          <p>What the agent did.</p>
          <p>What was stopped.</p>
        </div>
        <SignInForm
          company={company.slice(0, 40)}
          next={safeNext(one(asked, "next"))}
          problem={Object.hasOwn(PROBLEMS, problem) ? PROBLEMS[problem] : undefined}
          note={
            one(asked, "again") ? "You were signed out, because it was a while ago." : undefined
          }
        />
      </main>
    </Scene>
  );
}
