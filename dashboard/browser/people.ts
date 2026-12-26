/** Sign in as one of the pretend people, through the real login page. */

import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { expect, type Page } from "@playwright/test";

const local = new URL("../../deploy/local/dev.json", import.meta.url);
const password = JSON.parse(readFileSync(local, "utf8")).PHAROS_DEV_PEOPLE_PASSWORD as string;

/** Cookies of the pretend people. The folder is not committed. */
export const STATE = "test-results/.state";
export const PEOPLE = ["priya", "leo", "sam", "ada", "mira", "omar"] as const;

export const stateOf = (name: (typeof PEOPLE)[number]) => `${STATE}/${name}.json`;
export const demo = (): Demo => JSON.parse(readFileSync(`${STATE}/demo.json`, "utf8"));

export interface Demo {
  company: string;
  priya: string;
  leo: string;
  salaries: string;
  refactoring: string;
  hostile: string;
  password: string;
  short: string;
  leos: string;
  shared: string;
  approvals: {
    /** The session of these requests */
    waiting: string;
    /** Decided by the tests, so they are new in each run */
    upload: string;
    second: string;
    confirm: string;
    /** Nobody decides this one */
    unread: string;
  };
  /** A session of priya that the security team has stopped */
  team_stop: string;
  /** Made by the store worker. New in each run, because the tests change them */
  incidents: Record<"open" | "own", { id: string; session: string }>;
}

export async function signIn(page: Page, company: string, name: string, path = "/sign-in") {
  await page.goto(path);
  await page.getByLabel("ID of your company").fill(company);
  await page.getByRole("button", { name: "Go to the login of my company" }).click();
  await page.locator("#username").fill(name);
  await page.locator("#password").fill(password);
  await page.locator("#kc-login").click();
  await expect(page.locator("#main")).toBeVisible();
}

/** Fill the pretend company, and return the IDs. */
export function fill(): Demo {
  const [program, ...before] = process.platform === "win32" ? ["py", "-3.11"] : ["python"];
  const script = fileURLToPath(new URL("../../scripts/demo.py", import.meta.url));
  return JSON.parse(execFileSync(program as string, [...before, script], { encoding: "utf8" }));
}
