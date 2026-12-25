/** An agent asks for a yes, and the right person decides. */

import AxeBuilder from "@axe-core/playwright";
import { type Browser, expect, type Page, test } from "@playwright/test";
import { demo, signIn, stateOf } from "./people";

const TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa", "best-practice"];
const tooWide = () => document.documentElement.scrollWidth - document.documentElement.clientWidth;

async function checkPage(page: Page) {
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
    const { violations } = await new AxeBuilder({ page }).withTags(TAGS).analyze();
    expect(violations.map(({ id, nodes }) => `${id}: ${nodes.map((one) => one.html)}`)).toEqual([]);
  }
  expect(await page.evaluate(tooWide)).toBe(0);
}

async function pageOf(browser: Browser, name: "priya" | "leo" | "sam" | "ada", more = {}) {
  const context = await browser.newContext({ storageState: stateOf(name), ...more });
  return context.newPage();
}

test("the security team approves, and the person who asked sees it", async ({ browser }) => {
  const { upload, waiting } = demo().approvals;
  const reason = `The auditor may have it <b>${Date.now()}`;

  const priya = await pageOf(browser, "priya");
  await priya.goto(`/sessions/${waiting}`);
  await priya.locator(`a[href="/approvals/${upload}"]`).click();
  await expect(priya.locator("h1")).toContainText("send data to files.example.net for you");
  await expect(priya.getByText("Nobody has decided yet.")).toBeVisible();
  await expect(priya.getByRole("button", { name: "Approve" })).toHaveCount(0);
  await checkPage(priya);

  const sam = await pageOf(browser, "sam");
  await sam.goto("/");
  await sam.getByRole("link", { name: /^Approvals \(\d+ waits? for you\)$/ }).click();
  await expect(sam.locator("h1")).toHaveText("Approvals");
  await sam.locator(`a[href="/approvals/${upload}"]`).click();
  await expect(sam.locator("h1")).toContainText("for Priya Test");
  await expect(sam.getByText("Pharos stopped data from being sent outside")).toBeVisible();
  await expect(sam.getByText("This request ends at")).toBeVisible();
  const [no, yes] = [
    sam.getByRole("button", { name: "Reject" }),
    sam.getByRole("button", { name: "Approve" }),
  ];
  await expect(yes).not.toBeFocused();
  const look = (button: typeof no) =>
    button.evaluate((one) => {
      const { backgroundColor, color, width, height, fontWeight } = getComputedStyle(one);
      return { backgroundColor, color, width, height, fontWeight };
    });
  expect(await look(yes)).toEqual(await look(no));
  await checkPage(sam);

  const field = sam.getByLabel("Reason");
  await field.fill("a\u200Bb");
  await yes.click();
  await expect(sam.getByText("letters that nobody can see")).toBeVisible();
  await expect(field).toHaveValue("a\u200Bb");
  await field.fill(reason);
  await yes.dblclick();
  await expect(sam.getByText("Tell Priya Test to let the agent try again.")).toBeVisible();
  await expect(sam.getByText("did not count")).toHaveCount(0);
  await expect(sam.getByRole("region", { name: "Approved." })).toBeFocused();
  await expect(yes).toHaveCount(0);
  await checkPage(sam);
  await sam.goto("/approvals?box=decided");
  await expect(
    sam.getByRole("listitem").filter({ has: sam.locator(`a[href="/approvals/${upload}"]`) }),
  ).toContainText("Approved");

  await priya.getByRole("link", { name: "Load again" }).click();
  await expect(priya.getByText("Now ask the agent to run it again.")).toBeVisible();
  await expect(priya.locator("blockquote", { hasText: reason })).toBeVisible();
  await checkPage(priya);
  await priya.context().close();
  await sam.context().close();
});

test("a request is rejected without a script, and an older page says so", async ({ browser }) => {
  const { second } = demo().approvals;
  const old = await pageOf(browser, "sam");
  await old.goto(`/approvals/${second}`);
  const page = await pageOf(browser, "sam", { javaScriptEnabled: false });
  await page.goto(`/approvals/${second}`);
  await page.getByRole("button", { name: "Reject" }).click();
  await expect(page.getByText("The agent did not do it.")).toBeVisible();
  await old.getByRole("button", { name: "Approve" }).click();
  await expect(old.getByText("You have already decided")).toBeVisible();
  await expect(old.getByRole("heading", { name: "Rejected." })).toBeVisible();
  await page.context().close();
  await old.context().close();
});

test("a person confirms the own action", async ({ browser }) => {
  const { confirm } = demo().approvals;
  const sam = await pageOf(browser, "sam");
  await sam.goto(`/approvals/${confirm}`);
  await expect(sam.locator("h1")).toHaveText("There is nothing here for you.");
  await sam.context().close();

  const priya = await pageOf(browser, "priya");
  await priya.goto(`/approvals/${confirm}`);
  await expect(priya.getByRole("heading", { name: "Did you ask for this?" })).toBeVisible();
  await expect(priya.getByText("An agent can be tricked by a text that it read.")).toBeVisible();
  await checkPage(priya);
  await priya.getByRole("button", { name: "Yes, allow it once" }).focus();
  await priya.keyboard.press("Enter");
  await expect(priya.getByText("Now ask the agent to run it again.")).toBeVisible();
  await priya.context().close();
});

test("nobody else sees a request", async ({ browser }) => {
  for (const name of ["leo", "ada"] as const) {
    const page = await pageOf(browser, name);
    for (const id of [demo().approvals.unread, "apr_01MAH2YB6B9JZAATB9Z45T92ZG", "x"]) {
      await page.goto(`/approvals/${id}`);
      await expect(page.locator("h1")).toHaveText("There is nothing here for you.");
    }
    await page.context().close();
  }
});

test("a link from a chat leads to the request after the sign-in", async ({ browser }) => {
  const context = await browser.newContext();
  const page = await context.newPage();
  const path = `/approvals/${demo().approvals.unread}`;
  await signIn(page, demo().company, "sam", path);
  await expect(page).toHaveURL(path);
  await expect(page.locator("h1")).toContainText("Pharos could not read all of it.");
  await context.close();
});

test("the approvals say when the server is away", async ({ browser }) => {
  const page = await pageOf(browser, "priya");
  for (const path of ["/approvals", `/approvals/${demo().approvals.unread}`, "/chat"]) {
    await page.goto(`http://127.0.0.1:47619${path}`);
    await expect(page.locator("h1")).toHaveText("The server does not answer.");
  }
  await page.context().close();
});

test.describe("each page", () => {
  test.use({ storageState: stateOf("sam") });
  const PAGES: Record<string, [() => string, string | RegExp]> = {
    "what waits": [() => "/approvals", "Waiting for you"],
    "own requests": [() => "/approvals?box=mine", "Your requests"],
    decided: [() => "/approvals?box=decided", "Decided by you"],
    "a request that cannot be read": [
      () => `/approvals/${demo().approvals.unread}`,
      "It could do anything that this person may do.",
    ],
    Slack: [() => "/chat", "Decide in Slack"],
  };
  for (const [name, [path, text]] of Object.entries(PAGES)) {
    test(`fits and can be used: ${name} @phone`, async ({ page }) => {
      await page.goto(path());
      await expect(page.locator("h1")).toHaveCount(1);
      await expect(page.getByText(text).first()).toBeVisible();
      await checkPage(page);
      await page.evaluate(() => document.documentElement.style.setProperty("font-size", "200%"));
      expect(await page.evaluate(tooWide)).toBe(0);
      const link = page.getByRole("link", { name: "Approvals", exact: true }).first();
      await expect(link).toBeVisible();
    });
  }
});
