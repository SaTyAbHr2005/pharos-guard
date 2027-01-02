/** Connections to vendor clouds, and sessions in them. The API is made up: see cloud.ts. */

import AxeBuilder from "@axe-core/playwright";
import { type Browser, expect, type Page, test } from "@playwright/test";
import { type Cloud, ID, start } from "./cloud";

const TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa", "best-practice"];
const tooWide = () => document.documentElement.scrollWidth - document.documentElement.clientWidth;

// One dashboard for all tests of a worker
test.describe.configure({ mode: "default" });
let cloud: Cloud;
test.beforeAll(async () => {
  cloud = await start(47630 + test.info().parallelIndex);
});
test.afterAll(async () => cloud?.close());

async function pageOf(browser: Browser, name: string, more = {}): Promise<Page> {
  const { viewport, userAgent, isMobile, hasTouch } = test.info().project.use;
  const own = { viewport, userAgent, isMobile, hasTouch, ...more };
  const given = Object.fromEntries(Object.entries(own).filter(([, value]) => value !== undefined));
  return (await cloud.open(browser, name, given)).newPage();
}

/** Light, dark, and then text at 200%. */
async function checkPage(page: Page) {
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
    const { violations } = await new AxeBuilder({ page }).withTags(TAGS).analyze();
    expect(violations.map(({ id, nodes }) => `${id}: ${nodes.map((one) => one.html)}`)).toEqual([]);
    await test.info().attach(colorScheme, {
      body: await page.screenshot({ fullPage: true }),
      contentType: "image/png",
    });
  }
  expect(await page.evaluate(tooWide)).toBe(0);
  await page.evaluate(() => document.documentElement.style.setProperty("font-size", "200%"));
  expect(await page.evaluate(tooWide)).toBe(0);
  await page.evaluate(() => document.documentElement.style.removeProperty("font-size"));
}

test("a connection that works has nothing to look at @phone", async ({ browser }) => {
  cloud.say("good");
  const page = await pageOf(browser, "ada");
  await page.goto("/agents");
  const part = page.getByRole("region", { name: "Connections to vendor clouds" });
  await expect(part.getByText("Requests arrive.")).toBeVisible();
  await expect(part.getByText("The last answer took 42 ms.")).toBeVisible();
  await expect(part.getByText("1,204")).toBeVisible();
  await expect(part.getByText("Today is the day in UTC.")).toBeVisible();
  await expect(part.getByText("What Pharos cannot see")).toBeVisible();
  await expect(part.getByText("What to look at")).toHaveCount(0);
  await expect(part.getByText("Tools without a description")).toHaveCount(0);
  await expect(part).not.toContainText(/protected/i);
  await checkPage(page);
  await page.context().close();
});

test("a connection with problems says what to do @phone", async ({ browser }) => {
  cloud.say("bad");
  const page = await pageOf(browser, "sam");
  await page.goto("/agents");
  const part = page.getByRole("region", { name: "Connections to vendor clouds" });
  for (const text of [
    /^Nothing has come for 14 hours\./,
    "Maybe nobody worked",
    "2 requests were refused today.",
    "1 request today was of a kind that Pharos does not know.",
    "The last answer took 2.4 seconds.",
    "The history could not be read: no access <i>",
  ]) {
    await expect(part.getByText(text).first()).toBeVisible();
  }
  await expect(part.getByText("U+202E").first()).toBeVisible();
  await expect(part.locator("i, b")).toHaveCount(0); // a name never becomes a page
  await expect(part.getByText("Show 3 more tools")).toBeVisible();

  const tool = part.locator("details", { hasText: "unverified:crm" }).last();
  await tool.locator("summary").focus();
  await page.keyboard.press("Enter");
  await expect(tool.getByText("anybody can use it")).toBeVisible();
  await expect(tool.locator("code")).toHaveText(
    '{ "server": "unverified:crm", "tool": "<b>send\\u202eliam</b>", "effects": ["FILL THIS IN"], "labels": [] }',
  );
  await checkPage(page);
  await page.context().close();
});

test("Copilot Studio has its own words @phone", async ({ browser }) => {
  cloud.say("studio");
  const page = await pageOf(browser, "ada");
  await page.goto("/agents");
  const part = page.getByRole("region", { name: "Connections to vendor clouds" });
  await expect(part.getByRole("heading", { name: "Microsoft Copilot Studio" })).toBeVisible();
  await expect(part.getByText("2 answers came too late today.")).toBeVisible();
  await expect(part.getByText("does not answer within a second")).toBeVisible();
  await expect(part.getByText("Send email [tool-1]").first()).toBeVisible();
  await expect(part).not.toContainText(/hook|history/i);
  await checkPage(page);
  await page.context().close();
});

test("an agent that Pharos only watches never looks as if it could be stopped @phone", async ({
  browser,
}) => {
  cloud.say("logs");
  const page = await pageOf(browser, "sam");
  await page.goto("/agents");
  const part = page.getByRole("region", { name: "Connections to vendor clouds" });
  await expect(part.getByRole("heading", { name: "ChatGPT Enterprise" })).toBeVisible();
  await expect(part.getByText("Pharos can see actions and cannot stop them.")).toBeVisible();
  await expect(part.getByText("Not everything could be read: 2 files")).toBeVisible();
  await expect(part).not.toContainText(/never asked|stopped today|protect|requests/i);
  await checkPage(page);

  await page.goto(`/sessions/${ID.watched}`);
  await expect(page.getByText("Pharos can only watch this agent.")).toBeVisible();
  await expect(page.getByText(/^Stop (this session|ChatGPT)/)).toHaveCount(0);
  await expect(page.getByText("what Pharos decided")).toHaveCount(0);
  await checkPage(page);

  await page.goto("/stops");
  await expect(page.locator("main")).toContainText("Claude Cowork");
  await expect(page.locator("main")).not.toContainText("ChatGPT");
  await page.context().close();
});

test("the line for a tool can be copied", async ({ browser }) => {
  cloud.say("bad");
  const page = await pageOf(browser, "ada", { permissions: ["clipboard-read", "clipboard-write"] });
  await page.goto("/agents");
  const tool = page.locator("details", { hasText: "mcp.crm.example.com" }).last();
  await tool.locator("summary").click();
  await tool.getByRole("button", { name: /^Copy the line/ }).click();
  await expect(tool.locator("p[role=status]")).toHaveText("Copied.");
  const copied = await page.evaluate(() => navigator.clipboard.readText());
  expect(JSON.parse(copied)).toMatchObject({
    server: "mcp.crm.example.com",
    effects: ["FILL THIS IN"],
  });
  await page.evaluate(() => {
    navigator.clipboard.writeText = () => Promise.reject(new Error("no"));
  });
  await tool.getByRole("button", { name: /^Copy the line/ }).click();
  await expect(tool.locator("p[role=status]")).toContainText("copy it yourself");
  await page.context().close();
});

for (const [state, text] of [
  ["never", "Nothing has come yet."],
  ["none", "No vendor cloud has asked Pharos yet."],
  ["away", "The connections could not be loaded right now."],
] as const) {
  test(`the connections, ${state} @phone`, async ({ browser }) => {
    cloud.say(state);
    const page = await pageOf(browser, "ada");
    await page.goto("/agents");
    await expect(page.getByText(text).first()).toBeVisible();
    await expect(page.getByRole("heading", { name: "Claude Code" })).toBeVisible();
    await checkPage(page);
    await page.context().close();
  });
}

test("nobody else sees the connections, and nothing is asked for", async ({ browser }) => {
  cloud.say("bad");
  cloud.asked.length = 0;
  for (const name of ["priya", "mira"]) {
    const page = await pageOf(browser, name);
    await page.goto("/agents");
    await expect(page.locator("h1")).toHaveText("Agents");
    await expect(page.getByText("Connections to vendor clouds")).toHaveCount(0);
    await page.context().close();
  }
  expect(cloud.asked).toContain("/agents");
  expect(cloud.asked).not.toContain("/vendors");
});

test("a stopped call and a stopped message in the cloud @phone", async ({ browser }) => {
  const page = await pageOf(browser, "priya");
  await page.goto(`/sessions/${ID.checked}`);
  await expect(page.locator("h1")).toHaveText(
    "You asked claude.ai 2 times. Pharos stopped 1 message before the agent got it. Pharos stopped 1 action. 1 more action did not run because of that.",
  );
  await expect(page.getByText("until the person edits it")).toBeVisible();
  await expect(page.getByText("So no other one of this answer ran.")).toHaveCount(1);
  await expect(page.getByText("Did not run", { exact: true })).toBeVisible();
  await expect(page.getByText("This was wrong")).toHaveCount(2);
  const facts = page.getByRole("complementary", { name: "Facts" });
  await expect(facts).toContainText("In the cloud of the vendor");
  await expect(facts).not.toContainText("Computer");
  await expect(page.getByText("of this person in the cloud are missing")).toBeVisible();
  await checkPage(page);
  await page.context().close();
});

test("what was read afterwards says it once, or at each step @phone", async ({ browser }) => {
  const page = await pageOf(browser, "priya");
  await page.goto(`/sessions/${ID.imported}`);
  await expect(page.locator("h1")).toHaveText(
    "You asked Claude Cowork for something. It did 1 thing. Nothing says how 1 more action went.",
  );
  await expect(page.getByText("This session was read afterwards")).toBeVisible();
  await expect(page.getByText("Read afterwards. Nobody could stop it")).toHaveCount(0);
  await expect(page.locator("main")).not.toContainText(/No stop is recorded|protected|Allowed/);
  await checkPage(page);

  await page.goto(`/sessions/${ID.mixed}`);
  await expect(page.locator("h1")).toContainText("claude slides");
  await expect(page.getByText("This session was read afterwards")).toHaveCount(0);
  await expect(page.getByText("Read afterwards. Nobody could stop it")).toHaveCount(2);
  await checkPage(page);
  await page.context().close();
});

test("an incident about a vendor leads to its connection @phone", async ({ browser }) => {
  cloud.say("bad");
  const page = await pageOf(browser, "sam");
  await page.goto("/incidents");
  await expect(page.getByText("A connection to a vendor cloud")).toBeVisible();
  await expect(page.getByText("A computer", { exact: true })).toHaveCount(0);
  await page.goto(`/incidents/${ID.incident}`);
  await expect(page.getByText("Nobody. It is about a connection to a vendor cloud")).toBeVisible();
  await expect(page.getByRole("heading", { name: "What happened" })).toHaveCount(0);
  await checkPage(page);
  await page.getByRole("link", { name: "Look at the connection" }).click();
  await expect(page).toHaveURL(/\/agents#clouds$/);
  await expect(page.getByText("What to look at")).toBeVisible();
  await page.context().close();
});
