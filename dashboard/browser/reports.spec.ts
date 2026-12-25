/** A person says that a stop was wrong, and the security team answers. */

import AxeBuilder from "@axe-core/playwright";
import { type Browser, expect, type Page, test } from "@playwright/test";
import { demo, stateOf } from "./people";

const TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa", "best-practice"];

async function checkPage(page: Page) {
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
    const { violations } = await new AxeBuilder({ page }).withTags(TAGS).analyze();
    expect(violations.map(({ id, nodes }) => `${id}: ${nodes.map((one) => one.html)}`)).toEqual([]);
  }
  const tooWide = () => document.documentElement.scrollWidth - document.documentElement.clientWidth;
  expect(await page.evaluate(tooWide)).toBe(0);
}

async function pageOf(browser: Browser, name: "priya" | "sam", more = {}) {
  const context = await browser.newContext({ storageState: stateOf(name), ...more });
  return context.newPage();
}

test("a stop is reported and answered", async ({ browser }) => {
  const note = `The auditor may have it <b>\u200D${Date.now()}`;
  const priya = await pageOf(browser, "priya");
  await priya.goto(`/sessions/${demo().salaries}`);
  const button = priya.getByText("This was wrong");
  await expect(button).toHaveCount(1); // not at steps that simply ran
  await button.focus();
  await priya.keyboard.press("Enter");
  await expect(priya.getByText("Do not write passwords.")).toBeVisible();
  await checkPage(priya);

  const field = priya.getByLabel("What was wrong?");
  const send = priya.getByRole("button", { name: "Send the report" });
  await field.fill(note);
  await send.click();
  await expect(priya.getByText("letters that nobody can see").first()).toBeVisible();
  await expect(field).toHaveValue(note);
  await field.fill(note.replace("\u200D", ""));
  await send.click();
  await expect(priya.getByText("The security team has not answered yet.")).toBeVisible();
  await expect(field).toBeHidden();
  await expect(priya.locator("summary", { hasText: "Report it again" })).toBeFocused();

  const sam = await pageOf(browser, "sam");
  await sam.goto("/");
  await sam.getByRole("link", { name: "Reports", exact: true }).click();
  await expect(sam.locator("h1")).toHaveText("Reports");
  await expect(sam.getByText("Private data needs approval before it leaves").first()).toBeVisible();
  const report = sam
    .getByRole("listitem")
    .filter({ has: sam.locator("blockquote", { hasText: note.replace("\u200D", "") }) });
  await expect(report).toContainText("Priya Test");
  await expect(report).toContainText("Wanted to run a command");
  await checkPage(sam);
  await report.getByRole("button", { name: "The stop was right" }).click();
  await expect(sam.getByText("Closed. The person now reads: The stop was right.")).toBeVisible();
  await expect(report).toHaveCount(0);
  await sam.getByRole("link", { name: "Closed", exact: true }).click();
  await expect(report).toContainText("The stop was right.");
  await expect(report.getByRole("button")).toHaveCount(0);

  // The session is still closed, and a report cannot be made for somebody else.
  await report.getByRole("link", { name: "Open the session" }).click();
  await expect(sam.locator("h1")).toHaveText("This is a session of Priya Test.");
  await sam.getByLabel("Why do you open it?").fill("Answering the report of this stop");
  await sam.getByRole("button", { name: "Open the story" }).click();
  await expect(sam.locator("h1")).toContainText("Pharos stopped 1 action");
  await expect(sam.getByText("This was wrong")).toHaveCount(0);
  await expect(sam.getByText("You reported this.")).toHaveCount(0);

  await priya.reload();
  await expect(priya.getByText("The stop was right.")).toBeVisible();
  await priya.context().close();
  await sam.context().close();
});

test("a stopped message is reported without a script", async ({ browser }) => {
  const page = await pageOf(browser, "priya", { javaScriptEnabled: false });
  await page.goto(`/sessions/${demo().password}`);
  await page.locator("summary", { hasText: "This was wrong" }).click();
  await page.getByRole("button", { name: "Send the report" }).click();
  await expect(page.getByText("You reported this.")).toBeVisible();
  await page.context().close();
});

test("the reports are only for the security team", async ({ browser }) => {
  for (const name of ["priya", "ada"] as const) {
    const context = await browser.newContext({ storageState: stateOf(name) });
    const page = await context.newPage();
    await page.goto("/reports");
    await expect(page.locator("h1")).toHaveText("There is nothing here for you.");
    await expect(page.getByRole("link", { name: "Reports", exact: true })).toHaveCount(0);
    await context.close();
  }
});

test.describe("the reports", () => {
  test.use({ storageState: stateOf("sam") });

  for (const status of ["open", "closed", "all"]) {
    test(`fit and can be used, ${status} @phone`, async ({ page }) => {
      await page.goto(`/reports?status=${status}`);
      await expect(page.locator("h1")).toHaveText("Reports");
      await checkPage(page);
      await page.evaluate(() => document.documentElement.style.setProperty("font-size", "200%"));
      const link = page.getByRole("link", { name: "Reports", exact: true });
      await expect(link).toBeInViewport({ ratio: 1 });
      const tooWide = () =>
        document.documentElement.scrollWidth - document.documentElement.clientWidth;
      expect(await page.evaluate(tooWide)).toBe(0);
    });
  }
});
