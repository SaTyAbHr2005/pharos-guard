/**
 * How a policy is changed: ada drafts and tests it, and sam publishes it.
 *
 * The pretend people: ada has pharos-admin, sam has pharos-security, priya has no role and mira
 * has pharos-privacy. There has to be a published set of policies, and the server needs a
 * pharos-decision that answers. The tests change the policies of the pretend company, always
 * silent, and take away what they made.
 */

import AxeBuilder from "@axe-core/playwright";
import { type Browser, expect, type Page, test } from "@playwright/test";
import { type PEOPLE, stateOf } from "./people";

const TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa", "best-practice"];
const tooWide = () => document.documentElement.scrollWidth - document.documentElement.clientWidth;
// Each published change makes the page of another one old.
test.describe.configure({ mode: "serial" });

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

const box = (page: Page) => page.locator('section[aria-labelledby="next"]');

/** Test the change that is open, and send it. */
async function testAndSend(page: Page) {
  await page.getByRole("button", { name: "Test on past events" }).click();
  await expect(page.getByText("The test is done.")).toBeVisible({ timeout: 65_000 });
  await box(page).getByRole("button", { name: "Send to a second person" }).click();
  await expect(box(page).getByText("It was sent.")).toBeVisible();
}

/** Remove a policy again, with two people. */
async function remove(ada: Page, sam: Page, title: string) {
  await ada.goto("/policies");
  await ada.locator("summary", { hasText: title }).click();
  await ada.getByRole("link", { name: new RegExp(`^Change this policy.*${title}`) }).click();
  const part = ada.getByRole("region", { name: "Remove it" });
  await part.getByLabel("Why do you want this?").fill("The browser test is over");
  await part.getByRole("button", { name: "Save a draft that removes it" }).click();
  await expect(ada).toHaveURL(/\/policies\/changes\/chg_/);
  await testAndSend(ada);
  await sam.goto(ada.url());
  await sam.getByRole("button", { name: "Publish" }).click();
  await expect(box(sam).getByRole("heading", { name: "Published" })).toBeVisible();
}

test("a policy is made from a template, tested, and published by a second person", async ({
  browser,
}) => {
  test.setTimeout(180_000);
  const title = `Browser test ${Date.now()}`;
  const reason = `Customers <b>asked</b> for this ${Date.now()}`;
  const ada = await pageOf(browser, "ada");
  await ada.goto("/");
  await ada.getByRole("link", { name: /^Policies/ }).click();
  await expect(ada.locator("h1")).toHaveText("Policies");
  await checkPage(ada);
  await ada.getByRole("link", { name: "Make a change" }).click();
  await expect(ada.locator("h1")).toHaveText("Make a change");
  await checkPage(ada);
  await ada.goto("/policies/new?template=unknown_websites");
  await expect(ada.getByRole("radio", { name: /^Silent/ })).toBeChecked();
  await checkPage(ada);

  // What is wrong is said, and nothing that was typed is lost.
  await ada.getByLabel("Title").fill(title);
  await ada.getByLabel("Why", { exact: true }).fill("");
  await ada.getByRole("button", { name: "Save the draft" }).click();
  const wrong = ada.getByRole("alert").filter({ hasText: "Nothing was saved yet" });
  await expect(wrong).toBeFocused();
  await expect(ada.getByLabel("Title")).toHaveValue(title);
  await checkPage(ada);

  await ada.getByRole("radio", { name: "Everywhere except these places" }).check();
  await ada.getByRole("textbox", { name: "Places" }).fill("*.example.com");
  await ada.getByLabel("Why", { exact: true }).fill("It goes to an <i>unknown</i> place.");
  await expect(ada.getByText("It goes to an <i>unknown</i> place.").last()).toBeVisible();
  await ada.getByLabel("Why do you want this?").fill(reason);
  await ada.getByRole("button", { name: "Save the draft" }).click();
  await expect(ada).toHaveURL(/\/policies\/changes\/chg_/);
  await expect(ada.locator("h1")).toHaveText(`Add the policy “${title}”, silent at first.`);
  await expect(ada.getByRole("button", { name: "Send to a second person" })).toHaveCount(0);
  await expect(ada.getByRole("button", { name: "Publish" })).toHaveCount(0);

  // Nobody else sees a draft.
  const sam = await pageOf(browser, "sam");
  await sam.goto(ada.url());
  await expect(sam.locator("h1")).toHaveText("There is nothing here for you.");

  await testAndSend(ada);
  await expect(ada.getByText(/^(This would have changed|No action in 14 days)/)).toBeVisible();
  await expect(ada.getByText("Each action is decided by itself.")).toBeVisible();
  await expect(ada.getByRole("heading", { name: "Somebody else has to decide" })).toBeVisible();
  await expect(ada.getByRole("button", { name: "Publish" })).toHaveCount(0);
  await checkPage(ada);

  await sam.goto("/policies");
  const entry = sam.getByRole("listitem").filter({ hasText: title });
  await expect(entry).toContainText("Waits for you");
  await entry.getByRole("link").click();
  await expect(sam.locator("blockquote", { hasText: reason })).toBeVisible();
  const [no, yes] = [
    sam.getByRole("button", { name: "Refuse" }),
    sam.getByRole("button", { name: "Publish" }),
  ];
  await expect(yes).not.toBeFocused();
  await checkPage(sam);
  await no.click(); // without an answer
  await expect(sam.getByText("Write 10 to 500 letters.", { exact: true })).toBeVisible();
  await yes.dblclick();
  await expect(box(sam).getByRole("heading", { name: "Published" })).toBeVisible();
  await expect(sam.getByText("did not count")).toHaveCount(0);
  await checkPage(sam);

  await ada.goto("/policies");
  const silent = ada.getByRole("region", { name: "Silent policies" });
  await expect(silent.locator("summary", { hasText: title })).toBeVisible();
  await remove(ada, sam, title);
  await ada.context().close();
  await sam.context().close();
});

test("a refused change says why, and can be made again", async ({ browser }) => {
  test.setTimeout(120_000);
  const answer = `Too early <b>${Date.now()}`;
  const ada = await pageOf(browser, "ada");
  await ada.goto("/policies/new?policy=limit.many_deletes");
  const part = ada.getByRole("region", { name: "Make it silent" });
  await part.getByLabel("Why do you want this?").fill("The support team deletes many files");
  await part.getByRole("button", { name: "Save a draft that makes it silent" }).click();
  await expect(ada).toHaveURL(/\/policies\/changes\/chg_/);
  await testAndSend(ada);
  await expect(ada.getByText("With this change it stops nothing any more")).toBeVisible();
  await expect(ada.getByText("It was tested as if it was enforced.")).toHaveCount(0);
  // Without a script too
  const sam = await pageOf(browser, "sam", { javaScriptEnabled: false });
  await sam.goto(ada.url());
  await sam.getByLabel("Your answer").fill(answer);
  await sam.getByRole("button", { name: "Refuse" }).click();
  await expect(sam.locator("blockquote", { hasText: answer })).toBeVisible();
  await ada.reload();
  await expect(ada.locator("blockquote", { hasText: answer })).toBeVisible();
  await checkPage(ada);
  await ada.getByRole("link", { name: "Make a new change from this" }).click();
  await expect(ada.getByLabel("Why do you want this?")).toHaveValue(
    "The support team deletes many files",
  );
  await ada.context().close();
  await sam.context().close();
});

test("a page that is too old publishes nothing", async ({ browser }) => {
  test.setTimeout(180_000);
  const title = `Old page ${Date.now()}`;
  const [ada, sam, old] = [
    await pageOf(browser, "ada"),
    await pageOf(browser, "sam"),
    await pageOf(browser, "sam"),
  ];
  // Two changes wait. One is published while the page of the other one is open.
  await ada.goto("/policies/new?policy=package.suspicious");
  const part = ada.getByRole("region", { name: "Make it silent" });
  await part.getByLabel("Why do you want this?").fill("Only to have a second change");
  await part.getByRole("button", { name: "Save a draft that makes it silent" }).click();
  await expect(ada).toHaveURL(/\/policies\/changes\/chg_/);
  await testAndSend(ada);
  const second = ada.url();
  await old.goto(second);

  await ada.goto("/policies/new?way=form");
  await ada.getByRole("checkbox", { name: "Pay" }).check();
  await ada.getByRole("radio", { name: "Stops it" }).check();
  for (const [name, text] of [
    ["Title", title],
    ["What happened", "Pharos stopped a payment."],
    ["Why", "Agents do not pay here."],
    ["What to do next", "Pay it yourself."],
    ["Why do you want this?", "Only for a browser test"],
  ] as const) {
    await ada.getByLabel(name, { exact: true }).fill(text);
  }
  await ada.getByRole("button", { name: "Save the draft" }).click();
  await expect(ada).toHaveURL(/\/policies\/changes\/chg_/);
  await testAndSend(ada);
  await sam.goto(ada.url());
  await sam.getByRole("button", { name: "Publish" }).click();
  await expect(box(sam).getByRole("heading", { name: "Published" })).toBeVisible();

  await old.getByRole("button", { name: "Publish" }).click();
  await expect(
    old.getByText("The policies have changed since you opened this page."),
  ).toBeVisible();
  await expect(old.getByText("Nothing was published.")).toBeVisible();
  await old.getByLabel("Your answer").fill("Only a browser test");
  await old.getByRole("button", { name: "Refuse" }).click();
  await expect(box(old).getByRole("heading", { name: "Refused" })).toBeVisible();
  await remove(ada, sam, title);
  for (const page of [ada, sam, old]) await page.context().close();
});

test("going back to an older version needs a second person, and can be taken back", async ({
  browser,
}) => {
  const ada = await pageOf(browser, "ada");
  await ada.goto("/policies");
  const link = ada.getByRole("link", { name: /^Go back to this version/ }).first();
  test.skip((await link.count()) === 0, "there is no older version");
  await link.click();
  await ada.getByLabel("Why do you want this?").fill("Only to look at the page");
  await checkPage(ada);
  await ada.getByRole("button", { name: /^Save a draft that goes back/ }).click();
  await expect(ada.locator("h1")).toHaveText(/^Go back to version \d+ of the policies\.$/);
  // It can be urgent, so it needs no test.
  await expect(ada.getByRole("button", { name: "Send to a second person" })).toBeVisible();
  await checkPage(ada);
  await ada.getByRole("button", { name: "Take it back" }).click();
  await expect(box(ada).getByRole("heading", { name: "Taken back" })).toBeVisible();
  await ada.context().close();
});

test("a Cedar text that is wrong is not saved", async ({ browser }) => {
  const ada = await pageOf(browser, "ada");
  await ada.goto("/policies/new?way=text");
  const field = ada.getByLabel("The policy in Cedar");
  await field.fill('@id("company.browser_test") forbid nonsense <b>');
  await ada.getByLabel("Why do you want this?").fill("Only for a browser test");
  await ada.getByRole("button", { name: "Save the draft" }).click();
  await expect(ada.getByText("Nothing was saved yet")).toBeVisible();
  await expect(field).toHaveValue('@id("company.browser_test") forbid nonsense <b>');
  await checkPage(ada);
  await ada.context().close();
});

test("who has no such role sees nothing of it", async ({ browser }) => {
  for (const name of ["priya", "mira"] as const) {
    const page = await pageOf(browser, name);
    await page.goto("/");
    await expect(page.getByRole("link", { name: /^Policies/ })).toHaveCount(0);
    for (const path of ["/policies", "/policies/new", "/policies/changes/x"]) {
      await page.goto(path);
      await expect(page.locator("h1")).toHaveText("There is nothing here for you.");
    }
    await page.context().close();
  }
  // The security team decides and tests, but makes no change.
  const sam = await pageOf(browser, "sam");
  await sam.goto("/policies");
  await expect(sam.getByRole("link", { name: "Make a change" })).toHaveCount(0);
  await sam.goto("/policies/new");
  await expect(sam.locator("h1")).toHaveText("There is nothing here for you.");
  await sam.context().close();
});

test("the policies on a phone @phone", async ({ browser }) => {
  const page = await pageOf(browser, "ada", { viewport: { width: 360, height: 740 } });
  for (const path of [
    "/policies",
    "/policies?changes=decided",
    "/policies/new",
    "/policies/new?way=form",
    "/policies/new?policy=base.allow",
  ]) {
    await page.goto(path);
    await expect(page.locator("h1")).toHaveCount(1);
    await checkPage(page);
  }
  await page.context().close();
});
