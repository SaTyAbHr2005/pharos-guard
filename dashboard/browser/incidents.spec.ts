/** The security team works on an incident, and stops what an agent does. */

import AxeBuilder from "@axe-core/playwright";
import { type Browser, expect, type Page, test } from "@playwright/test";
import { demo, stateOf } from "./people";

const TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa", "best-practice"];
const TITLE = "Private data was packed and then something was sent outside";
const tooWide = () => document.documentElement.scrollWidth - document.documentElement.clientWidth;

async function checkPage(page: Page) {
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
    const { violations } = await new AxeBuilder({ page }).withTags(TAGS).analyze();
    expect(violations.map(({ id, nodes }) => `${id}: ${nodes.map((one) => one.html)}`)).toEqual([]);
  }
  expect(await page.evaluate(tooWide)).toBe(0);
}

async function pageOf(browser: Browser, name: "priya" | "sam" | "ada", more = {}) {
  const context = await browser.newContext({ storageState: stateOf(name), ...more });
  return context.newPage();
}

test("an incident is taken over, noted and closed", async ({ browser }) => {
  const { id } = demo().incidents.open;
  const note = `Called the auditor <b>${Date.now()}`;
  const page = await pageOf(browser, "sam");
  await page.goto("/");
  await expect(page.getByRole("link", { name: /^\d+ incidents? (is|are) open\.$/ })).toBeVisible();
  await page.getByRole("link", { name: /^Incidents \(\d+ open\)$/ }).click();
  await expect(page.locator("h1")).toHaveText("Incidents");
  const line = page.getByRole("listitem").filter({
    has: page.locator(`a[href="/incidents/${id}"]`),
  });
  await expect(line).toContainText("Priya Test");
  await expect(line).toContainText("High");
  await expect(line).toContainText("Nobody works on it");
  await line.getByRole("link").click();

  await expect(page.locator("h1")).toHaveText(TITLE);
  await expect(page.getByText("Packing or encoding hides what a file holds")).toBeVisible();
  const course = page.getByRole("region", { name: "What happened" });
  await expect(course).toContainText("Send data to files.example.net");
  await expect(course).toContainText("Stopped");
  await expect(page.locator("main")).not.toContainText("curl -T"); // no text of a session
  await checkPage(page);

  const work = page.getByRole("region", { name: "Work on it" });
  await work.getByRole("button", { name: "Take it over" }).dblclick();
  await expect(work.getByText("You work on it now.")).toBeFocused();
  await expect(work.getByRole("button", { name: "Take it over" })).toHaveCount(0);

  const field = page.getByLabel("Add a note");
  await field.fill("a\u200Bb");
  await page.getByRole("button", { name: "Add the note" }).click();
  await expect(page.getByText("letters that nobody can see").first()).toBeVisible();
  await expect(field).toHaveValue("a\u200Bb");
  await field.fill(note);
  await page.getByRole("button", { name: "Add the note" }).dblclick();
  await expect(page.locator("blockquote", { hasText: note })).toHaveCount(1);
  await expect(field).toHaveValue("");
  await page.goto("/incidents?show=mine");
  await expect(page.locator(`a[href="/incidents/${id}"]`)).toBeVisible();

  await page.goto(`/incidents/${id}`);
  await work.getByRole("button", { name: "A false alarm" }).click();
  await expect(work.getByRole("button", { name: "Open it again" })).toBeVisible();
  await expect(page.getByText("Closed: a false alarm")).toBeVisible();
  await checkPage(page);
  await page.goto("/incidents?show=closed");
  await expect(page.locator(`a[href="/incidents/${id}"]`)).toBeVisible();
  await page.context().close();
});

test("a session is stopped from its incident, and goes on again", async ({ browser }) => {
  const { id, session } = demo().incidents.open;
  const page = await pageOf(browser, "sam");
  await page.goto(`/incidents/${id}`);
  const box = page.getByRole("region", { name: "Stop it" });
  const open = box.locator("summary", { hasText: "Stop this session" });
  await open.focus();
  await page.keyboard.press("Enter");
  await expect(
    box.getByText("A command that runs already goes on.").filter({ visible: true }),
  ).toBeVisible();
  await checkPage(page);
  const press = box.getByRole("button", { name: "Stop this session" });
  await box.locator("form:visible").getByLabel("Reason").fill("short");
  await press.click();
  await expect(box.getByText("Write 10 to 300 letters.").filter({ visible: true })).toBeVisible();
  await box.locator("form:visible").getByLabel("Reason").fill("It tried to send the salary list");
  await press.dblclick();
  await expect(box.getByText("It is stopped.")).toBeVisible();
  await expect(box.getByText("It tried to send the salary list")).toHaveCount(1);
  await checkPage(page);

  // The same stop without a script, on the page with all of them.
  const plain = await pageOf(browser, "sam", { javaScriptEnabled: false });
  await plain.goto("/stops");
  const line = plain
    .getByRole("listitem")
    .filter({ has: plain.locator(`a[href*="/sessions/${session}"]`) });
  await line.locator("summary", { hasText: "Let it go on" }).click();
  await line.getByLabel("Reason").fill("The auditor may have it");
  await line.getByRole("button", { name: "Let it go on" }).click();
  await expect(line.locator("summary")).toHaveCount(0);
  await plain.context().close();
  await page.reload();
  await expect(open).toBeVisible();
  await page.context().close();
});

test("an incident about the reader is read only", async ({ browser }) => {
  const page = await pageOf(browser, "sam");
  await page.goto(`/incidents/${demo().incidents.own.id}`);
  await expect(page.getByText("This incident is about you")).toBeVisible();
  for (const name of ["Take it over", "An attack", "Add the note"]) {
    await expect(page.getByRole("button", { name })).toHaveCount(0);
  }
  await checkPage(page);
  await page.context().close();
});

test("a security person can stop a session that they opened", async ({ browser }) => {
  const page = await pageOf(browser, "sam");
  await page.goto(`/sessions/${demo().team_stop}?user=${demo().priya}`);
  await expect(page.locator("summary", { hasText: "Stop this session" })).toHaveCount(0);
  await page.getByLabel("Why do you open it?").fill("Looking at a stopped session");
  await page.getByRole("button", { name: "Open the story" }).click();
  await expect(page.locator("summary", { hasText: "Stop this session" })).toBeVisible();
  await expect(
    page.locator("summary", { hasText: "Stop Claude Code for Priya Test" }),
  ).toBeVisible();
  await checkPage(page);
  await page.context().close();
});

test("the person sees that the security team stopped the session", async ({ browser }) => {
  const page = await pageOf(browser, "priya");
  await page.goto(`/sessions/${demo().team_stop}`);
  await expect(page.getByText("The security team stopped this session.")).toBeVisible();
  await expect(page.getByText("The security team has stopped this task")).toBeVisible();
  await expect(page.locator("summary", { hasText: "Stop this session" })).toHaveCount(0);
  await checkPage(page);
  await page.context().close();
});

test("incidents and stops are only for the security team", async ({ browser }) => {
  for (const name of ["priya", "ada"] as const) {
    const page = await pageOf(browser, name);
    for (const path of ["/incidents", `/incidents/${demo().incidents.open.id}`, "/stops"]) {
      await page.goto(path);
      await expect(page.locator("h1")).toHaveText("There is nothing here for you.");
      await expect(page.getByRole("link", { name: /^Incidents/ })).toHaveCount(0);
    }
    await page.context().close();
  }
  const sam = await pageOf(browser, "sam");
  for (const id of ["inc_01MAH2YB6B9JZAATB9Z45T92ZG", "x"]) {
    await sam.goto(`/incidents/${id}`);
    await expect(sam.locator("h1")).toHaveText("There is nothing here for you.");
  }
  await sam.context().close();
});

test("the incidents say when the server is away", async ({ browser }) => {
  const page = await pageOf(browser, "sam");
  for (const path of ["/incidents", `/incidents/${demo().incidents.open.id}`, "/stops"]) {
    await page.goto(`http://127.0.0.1:47619${path}`);
    await expect(page.locator("h1")).toHaveText("The server does not answer.");
  }
  await page.context().close();
});

test.describe("each page", () => {
  test.use({ storageState: stateOf("sam") });
  const PAGES: Record<string, () => string> = {
    open: () => "/incidents",
    mine: () => "/incidents?show=mine",
    closed: () => "/incidents?show=closed",
    "one incident": () => `/incidents/${demo().incidents.own.id}`,
    stops: () => "/stops",
  };
  for (const [name, path] of Object.entries(PAGES)) {
    test(`fits and can be used: ${name} @phone`, async ({ page }) => {
      await page.goto(path());
      await expect(page.locator("h1")).toHaveCount(1);
      await checkPage(page);
      for (const size of ["100%", "200%"]) {
        await page.evaluate((one) => {
          document.documentElement.style.fontSize = one;
        }, size);
        expect(await page.evaluate(tooWide)).toBe(0);
        const places = page.getByRole("navigation", { name: "Pages" }).getByRole("link");
        for (const place of await places.all()) {
          if (await place.isVisible()) await expect(place).toBeInViewport({ ratio: 0.99 });
        }
      }
    });
  }
});
