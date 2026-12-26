/** What everybody sees about themself, and what the people who are responsible for privacy do. */

import { readFileSync } from "node:fs";
import AxeBuilder from "@axe-core/playwright";
import { type Browser, expect, type Page, test } from "@playwright/test";
import { type PEOPLE, stateOf } from "./people";

const TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa", "best-practice"];
const LATER = "A look appears here after 7 days, and later while an incident about you is open.";
const tooWide = () => document.documentElement.scrollWidth - document.documentElement.clientWidth;

async function checkPage(page: Page) {
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
    const { violations } = await new AxeBuilder({ page }).withTags(TAGS).analyze();
    expect(violations.map(({ id, nodes }) => `${id}: ${nodes.map((one) => one.html)}`)).toEqual([]);
  }
  expect(await page.evaluate(tooWide)).toBe(0);
}

async function pageOf(browser: Browser, name: (typeof PEOPLE)[number], more = {}) {
  const context = await browser.newContext({ storageState: stateOf(name), ...more });
  return context.newPage();
}

/** Find a person on the page about privacy, and return the entry. */
async function find(page: Page, name: string) {
  await page.getByLabel("Name or email").fill(name);
  await page.getByRole("button", { name: "Find", exact: true }).click();
  const entry = page.getByRole("listitem").filter({
    has: page.getByRole("heading", { name, exact: true }),
  });
  await expect(entry).toBeVisible();
  return entry;
}

test("everybody reads what is recorded, for how long and who can see it", async ({ browser }) => {
  const page = await pageOf(browser, "priya");
  await page.goto("/");
  await page.getByRole("link", { name: "My activity", exact: true }).click();
  await expect(page.locator("h1")).toHaveText("My activity");
  await expect(
    page.getByText(/^Pharos keeps [\d,]+ sessions and [\d,]+ events of you\.$/),
  ).toBeVisible();
  for (const name of ["For how long", "Who can see it", "My computers", "Delete my data"]) {
    await expect(page.getByRole("region", { name, exact: true })).toBeVisible();
  }
  // The demo has an open incident about priya. The page has the same words for everybody.
  await expect(page.getByText(LATER)).toBeVisible();
  await expect(page.getByText("never says whether one is open")).toBeVisible();
  const leo = await pageOf(browser, "leo");
  await leo.goto("/activity");
  await expect(leo.getByText(LATER)).toBeVisible();
  await expect(leo.getByText("never says whether one is open")).toBeVisible();
  await leo.context().close();
  await page.getByRole("link", { name: "Show the whole data map" }).click();
  await expect(page.locator("h1")).toHaveText("Data map");
  await page.context().close();
});

test("a person saves a copy of the own data", async ({ browser }) => {
  const page = await pageOf(browser, "ada");
  await page.goto("/activity");
  const button = page.getByRole("button", { name: "Save a copy of my data" });
  const refused = page.getByText("there were 5 in 24 hours");
  const saved = page.waitForEvent("download").catch(() => null);
  await button.focus();
  await page.keyboard.press("Enter");
  const file = await Promise.race([saved, refused.waitFor().then(() => null)]);
  // After many runs on one day, the server makes no more of them.
  test.skip(file === null, "there were 5 copies in 24 hours");
  expect(file?.suggestedFilename()).toMatch(/^pharos-my-data-\d{4}-\d\d-\d\d\.txt$/);
  expect(await file?.failure()).toBeNull();
  const lines = readFileSync((await file?.path()) ?? "", "utf8")
    .trim()
    .split("\n");
  expect(JSON.parse(lines.at(-1) ?? "")).toEqual({ type: "end", complete: true });
  const types = new Set(lines.map((line) => JSON.parse(line).type));
  expect(types).toContain("about");
  expect(types).not.toContain("incident");
  await expect(page).toHaveURL(/\/activity$/);
  await page.context().close();
});

test("a person asks to delete the own data, and takes it back", async ({ browser }) => {
  // ada: no other test asks for her.
  const page = await pageOf(browser, "ada");
  await page.goto("/activity");
  const part = page.getByRole("region", { name: "Delete my data" });
  const back = part.getByRole("button", { name: "Take it back" });
  if (await back.isVisible()) await back.click(); // a run before this one was stopped
  const open = part.locator("summary", { hasText: "Ask to delete my data" });
  await open.focus();
  await page.keyboard.press("Enter");
  await expect(part.getByText("What goes:")).toBeVisible();
  await expect(part.getByText("What stays:")).toBeVisible();
  await checkPage(page);
  const note = part.getByLabel("Note");
  await note.fill("a\u200Bb");
  await part.getByRole("button", { name: "Send the request" }).click();
  await expect(part.getByText("letters that nobody can see")).toBeVisible();
  await expect(note).toHaveValue("a\u200Bb");
  await note.fill("I change to <b>another</b> team");
  await part.getByRole("button", { name: "Send the request" }).dblclick();
  const many = part.getByText("You asked 3 times in 30 days.");
  await expect(back.or(many)).toBeVisible();
  test.skip(await many.isVisible(), "there were 3 requests in 30 days");
  await expect(part.getByText("Nobody has decided yet.")).toBeVisible();
  await checkPage(page);

  // Taking it back works without a script too.
  const plain = await pageOf(browser, "ada", { javaScriptEnabled: false });
  await plain.goto("/activity");
  await plain.getByRole("button", { name: "Take it back" }).click();
  await expect(plain.getByText("Nothing was deleted.")).toBeVisible();
  await plain.context().close();
  await page.reload();
  await expect(open).toBeVisible();
  await page.context().close();
});

test("a request for somebody else needs a second person", async ({ browser }) => {
  const note = `He cannot sign in <b>${Date.now()}`;
  const answer = `He still works here ${Date.now()}`;
  const mira = await pageOf(browser, "mira");
  await mira.goto("/privacy");
  // A run before this one may have left a request open.
  const omar = await pageOf(browser, "omar");
  await omar.goto("/privacy");
  const old = omar.getByRole("form", { name: "Your decision about the data of Leo Test" });
  if (await old.isVisible()) {
    await old.getByLabel("Your answer").fill("Left over from another test");
    await old.getByRole("button", { name: "Refuse" }).click();
    await expect(old).toHaveCount(0);
  }

  const leo = await find(mira, "Leo Test");
  await leo.locator("summary", { hasText: "Ask to delete the data" }).click();
  await leo.getByLabel("Note").fill("short");
  await leo.getByRole("button", { name: "Make the request" }).click();
  await expect(leo.getByText("Write 10 to 500 letters.")).toBeVisible();
  await checkPage(mira);
  await leo.getByLabel("Note").fill(note);
  await leo.getByRole("button", { name: "Make the request" }).click();
  await expect(mira.getByText("The request was made.")).toBeFocused();
  const own = mira
    .getByRole("listitem")
    .filter({ has: mira.locator("blockquote", { hasText: note }) });
  await expect(own.getByText("You asked for this, so somebody else has to decide.")).toBeVisible();
  await expect(own.getByRole("button")).toHaveCount(0);

  await omar.reload();
  const box = omar.getByRole("form", { name: "Your decision about the data of Leo Test" });
  await box.getByRole("button", { name: "Refuse" }).focus();
  await omar.keyboard.press("Enter");
  await expect(box.getByText("Write 10 to 500 letters.")).toBeVisible();
  await box.getByLabel("Your answer").fill(answer);
  await checkPage(omar);
  await box.getByRole("button", { name: "Refuse" }).dblclick();
  await expect(
    omar.getByText("Nothing was deleted. The person can read your answer."),
  ).toBeFocused();
  await expect(box).toHaveCount(0);
  await omar.goto("/privacy?status=decided");
  const decided = omar
    .getByRole("listitem")
    .filter({ has: omar.locator("blockquote", { hasText: answer }) });
  await expect(decided).toContainText("Refused");

  const person = await pageOf(browser, "leo");
  await person.goto("/activity");
  await expect(person.locator("blockquote", { hasText: answer })).toBeVisible();
  await expect(person.locator("main")).not.toContainText("Omar"); // not who decided
  for (const page of [person, omar, mira]) await page.context().close();
});

test("data is not deleted while an incident is open", async ({ browser }) => {
  // The demo makes an incident about sam that no test closes.
  const mira = await pageOf(browser, "mira");
  await mira.goto("/privacy");
  const entry = await find(mira, "Sam Test");
  await entry.locator("summary", { hasText: "Ask to delete the data" }).click();
  await entry.getByLabel("Note").fill("Checking that nothing goes");
  await entry.getByRole("button", { name: "Make the request" }).click();
  // A run before this one may have left a request open.
  await expect(
    mira.getByText(/The request was made|There is a request about/).first(),
  ).toBeVisible();
  await mira.context().close();

  const omar = await pageOf(browser, "omar");
  await omar.goto("/privacy");
  const box = omar.getByRole("form", { name: "Your decision about the data of Sam Test" });
  const answer = box.getByLabel("Your answer");
  await answer.fill("Checking that this is refused");
  await box.getByRole("checkbox", { name: "This person left the company" }).check();
  await box.getByRole("button", { name: "Delete the data" }).click();
  await expect(omar.getByText("is still open, or somebody else has decided").first()).toBeVisible();
  await expect(answer).toHaveValue("Checking that this is refused");
  await expect(box.getByRole("checkbox")).toBeChecked();
  await box.getByRole("button", { name: "Refuse" }).click();
  await expect(box).toHaveCount(0);
  await omar.context().close();
});

test("the copy of one person needs a reason", async ({ browser }) => {
  const page = await pageOf(browser, "omar");
  await page.goto("/privacy");
  const entry = await find(page, "Leo Test");
  await entry.locator("summary", { hasText: "Save a copy of the data" }).click();
  await entry.getByLabel("Why do you need it?").fill("short");
  await entry.getByRole("button", { name: /^Save a copy of the data/ }).click();
  await expect(entry.getByText("Write 10 to 300 letters.")).toBeVisible();
  await expect(page).toHaveURL(/\/privacy$/);
  await checkPage(page);
  // The reader is told to use My activity.
  const own = await find(page, "Omar Test");
  await expect(own.getByRole("link", { name: "Use My activity" })).toBeVisible();
  await expect(own.locator("summary")).toHaveCount(0);
  await page.context().close();
});

test("the access log is read and filtered without a script", async ({ browser }) => {
  const page = await pageOf(browser, "mira", { javaScriptEnabled: false });
  await page.goto("/privacy/log");
  await page.goto("/privacy/log"); // the first time is a line now
  await page.getByLabel("What was done").selectOption("show_access_log");
  await page.getByRole("button", { name: "Show", exact: true }).click();
  await expect(page).toHaveURL(/action=show_access_log/);
  const lines = page.getByRole("heading", { name: "Read the access log", level: 3 });
  await expect(lines.first()).toBeVisible();
  await expect(
    page.getByRole("heading", { level: 3 }).filter({ hasNotText: "Read the" }),
  ).toHaveCount(0);
  await page.getByRole("link", { name: "Mira Test" }).first().click();
  await expect(page).toHaveURL(/by=usr_/);
  await expect(page.getByText("Only what Mira Test did.")).toBeVisible();
  await page.getByRole("link", { name: "Show what everybody did" }).click();
  await expect(page).not.toHaveURL(/by=/);
  await page.context().close();
});

test("privacy is not for the security team, and only partly for administrators", async ({
  browser,
}) => {
  for (const name of ["priya", "sam"] as const) {
    const page = await pageOf(browser, name);
    for (const path of ["/privacy", "/privacy/log"]) {
      await page.goto(path);
      await expect(page.locator("h1")).toHaveText("There is nothing here for you.");
      await expect(page.getByRole("link", { name: "Privacy", exact: true })).toHaveCount(0);
    }
    await page.context().close();
  }
  const ada = await pageOf(browser, "ada");
  await ada.goto("/privacy");
  await expect(ada.getByRole("region", { name: "What is kept" })).toBeVisible();
  await expect(ada.getByRole("region", { name: "Requests to delete data" })).toHaveCount(0);
  await expect(ada.getByLabel("Name or email")).toHaveCount(0);
  await ada.goto("/privacy/log");
  await expect(ada.locator("h1")).toHaveText("There is nothing here for you.");
  await ada.context().close();
  const mira = await pageOf(browser, "mira");
  for (const path of ["/incidents", "/reports", "/stops"]) {
    await mira.goto(path);
    await expect(mira.locator("h1")).toHaveText("There is nothing here for you.");
  }
  await mira.context().close();
});

test("the data map says in words what the picture shows, and names nobody", async ({ browser }) => {
  const page = await pageOf(browser, "sam");
  await page.goto("/");
  await page.getByRole("link", { name: "Show where data went" }).click();
  await expect(page.locator("h1")).toHaveText("Data map");
  const places = page.getByRole("region", { name: "Where data went, or would have gone" });
  const line = places.getByRole("listitem").filter({ hasText: "files.example.net" }).first();
  await expect(line).toContainText("Stopped");
  await expect(line).toContainText("Confidential data");
  for (const name of ["Priya", "Leo", "Ada"]) {
    await expect(page.locator("main")).not.toContainText(name);
  }
  await page.getByRole("link", { name: "7 days", exact: true }).focus();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/days=7$/);
  await page.context().close();
});

test.describe("each page about privacy", () => {
  test.use({ storageState: stateOf("mira") });
  const PAGES = {
    waiting: "/privacy",
    decided: "/privacy?status=decided",
    all: "/privacy?status=all",
    log: "/privacy/log",
    "log without a line": "/privacy/log?action=open_evidence&from=2020-01-01&to=2020-01-02",
    "why there is no copy": "/activity?copy=429",
    "data map": "/data-map",
  };
  for (const [name, path] of Object.entries(PAGES)) {
    test(`fits and can be used: ${name} @phone`, async ({ page }) => {
      await page.goto(path);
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
