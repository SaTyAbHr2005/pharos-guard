/** Every page: what it says, whether everybody can use it, and whether it fits. */

import AxeBuilder from "@axe-core/playwright";
import { expect, type Page, test } from "@playwright/test";
import { demo, stateOf } from "./people";

/** Each page, and a text that only the right page shows. */
const PAGES: Record<string, [() => string, string | RegExp]> = {
  overview: [() => "/", "Day by day"],
  "overview of 90 days": [() => "/?days=90", "9 days in each stroke"],
  sessions: [() => "/sessions", "What was asked is only in the story"],
  "no sessions": [() => "/sessions?agent=nobody", "No session fits."],
  agents: [() => "/agents", "Partly protected"],
  story: [() => `/sessions/${demo().salaries}`, "Pharos stopped 1 action"],
  "long story": [() => `/sessions/${demo().refactoring}`, "Pharos asked before 1 action"],
  "unclear story": [() => `/sessions/${demo().shared}`, "Pharos held back 1 answer"],
  "my activity": [() => "/activity", "What is not recorded"],
  "data map": [() => "/data-map", "Where data went, or would have gone"],
  "data map of 90 days": [() => "/data-map?days=90", "What the agents touched"],
  "hostile story": [() => `/sessions/${demo().hostile}`, "<script>"],
  "no access": [() => `/sessions/${demo().leos}`, "There is nothing here for you."],
  "not found": [() => "/nothing/here", "No light here."],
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
  for (const [name, [path, text]] of Object.entries(PAGES)) {
    for (const colorScheme of ["light", "dark"] as const) {
      test(`${name}, ${colorScheme} @phone`, async ({ page }) => {
        const problems = complaints(page);
        await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
        await page.goto(path());
        await expect(page.locator("h1")).toHaveCount(1);
        await expect(page.getByText(text).first()).toBeVisible();
        await checkPage(page);
        expect(problems).toEqual([]);
      });
    }
    test(`${name}, with large text @phone`, async ({ page }) => {
      await page.goto(path());
      await expect(page.getByText(text).first()).toBeVisible();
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
      await expect(
        page.getByRole("main").getByText("There is no company with this ID"),
      ).toBeVisible();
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
    await expect(page.getByText("Wanted to run a command", { exact: true })).toBeVisible();
    await expect(page.getByText("curl -d @hr/salaries.csv").last()).toBeVisible();
    await expect(
      page.getByText("Pharos stopped data from being sent outside the company."),
    ).toBeVisible();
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
    await expect(page.getByText("find_customer of crm")).toBeInViewport();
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

test.describe("what a reader must not miss", () => {
  test.use({ storageState: stateOf("priya") });

  test("answers that were held back, and actions without a result", async ({ page }) => {
    await page.goto(`/sessions/${demo().shared}`);
    await expect(page.locator("h1")).toHaveText(
      "You asked Claude Code for something. It did 1 thing. Pharos allowed 1 more action, and nothing says how it went. Pharos held back 1 answer of a tool.",
    );
    await expect(page.getByText("Pharos held back the answer of a tool.")).toBeVisible();
    await page.getByText("Wanted to run a command").click();
    // The one effect that sends something comes before the 14 that read.
    await expect(page.getByText("Would: Send data to files.example.net")).toBeVisible();
    const last = page.getByText("C:/work/mail/13.txt");
    await expect(last).toBeHidden();
    await page.getByText("and 3 more things").click();
    await expect(last).toBeVisible();
    await page.goto("/sessions?stopped=true");
    const line = page.locator(`a[href="/sessions/${demo().shared}"]`);
    const older = page.getByRole("link", { name: "Show older sessions" });
    // After many other tests on one day, it is not on the first page.
    for (let more = 0; more < 20 && (await line.count()) === 0; more++) {
      const before = page.url();
      await older.click();
      await expect(page).not.toHaveURL(before);
      await expect(page.locator("h1")).toBeVisible();
    }
    await expect(line).toBeVisible();
  });

  test("closed steps are there in print", async ({ page }) => {
    await page.goto(`/sessions/${demo().refactoring}`);
    await page.emulateMedia({ media: "print" });
    const inside = page.locator("pre", { hasText: "src/billing/part0_5.py" });
    await expect(inside).toBeVisible();
    const opacity = () =>
      inside.evaluate((one) => {
        const step = one.closest("details") as HTMLElement;
        return getComputedStyle(step, "::details-content").opacity;
      });
    await expect.poll(opacity).toBe("1");
    await expect(page.getByRole("navigation", { name: "Pages" })).toBeHidden();
  });

  test("nothing moves for somebody who does not want it", async ({ page }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    for (const path of ["/sign-in", "/", `/sessions/${demo().salaries}`]) {
      await page.goto(path);
      const moving = () =>
        document.getAnimations().filter((one) => one.playState === "running").length;
      expect(await page.evaluate(moving), path).toBe(0);
    }
    await page.goto("/sign-in");
    await expect(page.getByText("What was stopped.")).toHaveCSS("color", "rgb(255, 255, 255)");
  });
});

test.describe("the overview and the list", () => {
  test.use({ storageState: stateOf("priya") });

  test("agree, for every period", async ({ page }) => {
    // One page of the list holds at most 50.
    const shown = (sessions?: string) => Math.min(50, Number(sessions));
    for (const days of [7, 30, 90]) {
      await page.goto(`/?days=${days}`);
      const [stopped, sessions] = (await page.locator("mark").innerText()).match(/\d+/g) ?? [];
      const strokes = page.getByRole("link", { name: /with something stopped/ });
      const names = await strokes.evaluateAll((all) => all.map((one) => one.textContent ?? ""));
      const sum = (place: number) =>
        names.reduce(
          (all, name) => all + Number(/: (\d+) sessions?, (\d+) /.exec(name)?.[place]),
          0,
        );
      expect([sum(1), sum(2)]).toEqual([Number(sessions), Number(stopped)]);
      const width = (await strokes.first().boundingBox())?.width ?? 0;
      expect(width).toBeGreaterThan(24);
      await strokes.last().click();
      const last = /: (\d+) sessions?, (\d+) /.exec(names.at(-1) ?? "");
      await expect(page.getByRole("listitem")).toHaveCount(shown(last?.[1]));
      // Another filter keeps the days.
      await page.getByRole("switch").click();
      await expect(page).toHaveURL(/from=.*stopped=true|stopped=true.*from=/);
      await expect(page.getByRole("listitem")).toHaveCount(shown(last?.[2]));
      await page.goBack();
      await expect(page.getByRole("listitem")).toHaveCount(shown(last?.[1]));
    }
  });
});
