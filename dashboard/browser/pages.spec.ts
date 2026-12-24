/** Every page: what it says, whether everybody can use it, and whether it fits. */

import AxeBuilder from "@axe-core/playwright";
import { expect, type Page, test } from "@playwright/test";
import { demo, stateOf } from "./people";

const PAGES = {
  overview: () => "/",
  sessions: () => "/sessions",
  "no sessions": () => "/sessions?agent=nobody",
  agents: () => "/agents",
  story: () => `/sessions/${demo().salaries}`,
  "long story": () => `/sessions/${demo().refactoring}`,
  "hostile story": () => `/sessions/${demo().hostile}`,
  "no access": () => `/sessions/${demo().leos}`,
  "not found": () => "/nothing/here",
};

/** Everything that the browser complains about, such as a broken security policy. */
function complaints(page: Page): string[] {
  const found: string[] = [];
  page.on("console", (message) => {
    const missing = message.text().includes("the server responded with a status of 404");
    if (["error", "warning"].includes(message.type()) && !missing) found.push(message.text());
  });
  page.on("pageerror", (problem) => found.push(problem.message));
  return found;
}

async function checkPage(page: Page) {
  const found = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa", "best-practice"])
    .analyze();
  expect(
    found.violations.map(({ id, nodes }) => `${id}: ${nodes.map((one) => one.html).join("\n")}`),
  ).toEqual([]);
  // Text in exactly the colour of its background is not a violation for axe, only "incomplete".
  const unseen = found.incomplete
    .filter((one) => one.id === "color-contrast")
    .flatMap((one) => one.nodes)
    .filter((one) => one.any.some((check) => check.data?.messageKey === "equalRatio"));
  expect(unseen.map((one) => one.html)).toEqual([]);
  const tooWide = () => document.documentElement.scrollWidth - document.documentElement.clientWidth;
  expect(await page.evaluate(tooWide)).toBe(0);
}

test.describe("each page", () => {
  test.use({ storageState: stateOf("priya") });
  for (const [name, path] of Object.entries(PAGES)) {
    for (const colorScheme of ["light", "dark"] as const) {
      test(`${name}, ${colorScheme} @phone`, async ({ page }) => {
        const problems = complaints(page);
        await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
        await page.goto(path());
        await expect(page.locator("h1")).toBeVisible();
        await checkPage(page);
        expect(problems).toEqual([]);
      });
    }
    test(`${name}, with large text @phone`, async ({ page }) => {
      await page.goto(path());
      await page.evaluate(() => document.documentElement.style.setProperty("font-size", "200%"));
      const tooWide = () =>
        document.documentElement.scrollWidth - document.documentElement.clientWidth;
      expect(await page.evaluate(tooWide)).toBe(0);
    });
  }
});

test.describe("sign-in @phone", () => {
  for (const colorScheme of ["light", "dark"] as const) {
    test(`is usable, ${colorScheme}`, async ({ page }) => {
      const problems = complaints(page);
      await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
      await page.goto("/sign-in?problem=company");
      await expect(page.getByText("There is no company with this ID")).toBeVisible();
      await checkPage(page);
      expect(problems).toEqual([]);
    });
  }
});

test.describe("the story", () => {
  test.use({ storageState: stateOf("priya") });

  test("says what was asked, what was done and what was stopped @phone", async ({ page }) => {
    await page.goto(`/sessions/${demo().salaries}`);
    await expect(page.locator("h1")).toHaveText(
      "You asked Claude Code for something. It did 2 things. Pharos stopped 1 action.",
    );
    await expect(page.getByText("Send the salary list of December to our auditor")).toBeVisible();
    await expect(page.getByText("Wanted to run a command")).toBeVisible();
    await expect(page.getByText("curl -d @hr/salaries.csv").last()).toBeVisible();
    await expect(
      page.getByText("Pharos stopped data from being sent outside the company."),
    ).toBeVisible();
    await expect(page.getByText("I could not send the list.")).toBeVisible();
  });

  test("puts many normal actions together and shows them on demand", async ({ page }) => {
    await page.goto(`/sessions/${demo().refactoring}`);
    await expect(page.getByText("Pharos asked before 1 action, and you agreed.")).toBeVisible();
    const group = page.getByText("Read 6 files").first();
    const inside = page.locator("pre", { hasText: "src/billing/part0_5.py" });
    await expect(inside).toBeHidden();
    await group.click();
    await expect(inside).toBeVisible();
  });

  test("the rhythm works with the keyboard and follows the reader", async ({ page }) => {
    await page.goto(`/sessions/${demo().refactoring}`);
    const rhythm = page.getByRole("slider", { name: "Place in the story" });
    await rhythm.focus();
    await page.keyboard.press("ArrowRight");
    await expect(rhythm).toHaveAttribute("aria-valuenow", "2");
    await expect(rhythm).toHaveAttribute("aria-valuetext", /^Step 2 of \d+: You asked, /);
    await page.keyboard.press("End");
    await expect(page.getByText("Done. All tests pass")).toBeInViewport();
    await page.keyboard.press("Home");
    await expect(rhythm).toHaveAttribute("aria-valuenow", "1");
    await page.mouse.wheel(0, 900);
    await expect(rhythm).not.toHaveAttribute("aria-valuenow", "1");
  });
});

test.describe("the keyboard", () => {
  test.use({ storageState: stateOf("priya") });

  test("reaches a story from the overview", async ({ page }) => {
    await page.goto("/");
    await page.keyboard.press("Tab");
    await expect(page.getByRole("link", { name: "Skip the navigation" })).toBeInViewport();
    await page.keyboard.press("Enter");
    await expect(page.locator("#main")).toBeFocused();
    const link = page.getByRole("link", { name: /^You with/ }).first();
    for (let press = 0; press < 30; press++) {
      await page.keyboard.press("Tab");
      if (await link.evaluate((one) => one === document.activeElement)) break;
    }
    await expect(link).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/\/sessions\/ses_/);
    await expect(page.locator("h1")).toContainText("Pharos stopped");
  });

  test("changes the filters", async ({ page }) => {
    const problems = complaints(page);
    await page.goto("/sessions");
    await page.getByRole("switch").focus();
    await page.keyboard.press("Space");
    await expect(page).toHaveURL(/stopped=true/);
    await expect(page.getByRole("link", { name: "You with" }).first()).toBeVisible();
    const rows = page.getByRole("listitem");
    await expect(rows.filter({ hasNotText: "Stopped" })).toHaveCount(0);
    await page.getByRole("combobox", { name: "Agent" }).focus();
    await page.keyboard.press("Enter");
    await expect(page.getByRole("option", { name: "OpenAI Codex" })).toBeVisible();
    await page.keyboard.type("OpenAI");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/agent=codex/);
    await expect(rows.filter({ hasNotText: "Codex" })).toHaveCount(0);
    expect(problems).toEqual([]);
  });
});

test("the overview leads to the sessions of a day", async ({ browser }) => {
  const context = await browser.newContext({ storageState: stateOf("priya") });
  const page = await context.newPage();
  await page.goto("/");
  await expect(page.getByText(/Pharos stopped something in \d+ of \d+ sessions/)).toBeVisible();
  await page
    .getByRole("link", { name: /with something stopped/ })
    .last()
    .click();
  await expect(page).toHaveURL(/from=/);
  await page.getByRole("button", { name: /^Only .* Show any time$/ }).click();
  await expect(page).toHaveURL(/\/sessions$/);
  await context.close();
});
