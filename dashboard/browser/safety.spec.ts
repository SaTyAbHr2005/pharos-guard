/** What an attacker, a stranger or a colleague could try. */

import { readFileSync } from "node:fs";
import { expect, type Page, test } from "@playwright/test";
import { open, type Reason, type Session, seal } from "../src/server/cookies";
import { demo, signIn, stateOf } from "./people";

const local = JSON.parse(
  readFileSync(new URL("../../deploy/local/dev.json", import.meta.url), "utf8"),
);
process.env.PHAROS_DASHBOARD_KEY = local.PHAROS_DASHBOARD_KEY;
process.env.PHAROS_DASHBOARD_CLIENT_SECRET = local.PHAROS_DASHBOARD_CLIENT_SECRET;
process.env.PHAROS_DASHBOARD_URL = "http://127.0.0.1:47618";
process.env.PHAROS_API_URL = "http://127.0.0.1:47615";

async function sessionOf(page: Page): Promise<Session> {
  const jar = await page.context().cookies();
  const found = await open("session", (name) => jar.find((one) => one.name === name)?.value);
  if (!found) throw new Error("nobody is signed in");
  return found;
}

test.describe("text of an agent", () => {
  test.use({ storageState: stateOf("priya") });

  test("is never a part of the page", async ({ page }) => {
    const asked: string[] = [];
    page.on("dialog", (dialog) => asked.push(dialog.message()));
    page.on("request", (request) => asked.push(request.url()));
    await page.goto(`/sessions/${demo().hostile}`);
    await expect(page.getByText("<script>document.title='broken'</script>")).toBeVisible();
    await expect(page.getByText('{"a":1}</pre></main>')).toBeVisible();
    await expect(page).toHaveTitle("Session · Pharos");
    await expect(page.locator("main img, main script, main iframe")).toHaveCount(0);
    expect(asked.filter((url) => !url.startsWith("http://127.0.0.1:47618/"))).toEqual([]);
    const links = await page
      .locator("a")
      .evaluateAll((all) => all.map((one) => one.getAttribute("href")));
    expect(links.filter((to) => !to?.startsWith("/") && to !== "#main")).toEqual([]);
  });

  test("cannot hide letters", async ({ page }) => {
    await page.goto(`/sessions/${demo().hostile}`);
    await expect(page.getByText("invoiceU+202Efdp.exe").first()).toBeVisible();
    const text = await page.locator("main").innerText();
    for (const letter of ["\u202E", "\u200B", "\u001B"]) expect(text).not.toContain(letter);
  });
});

test.describe("the browser", () => {
  test.use({ storageState: stateOf("priya") });

  test("never gets a token", async ({ page }) => {
    const seen: string[] = [];
    page.on("response", async (answer) => {
      seen.push(await answer.text().catch(() => ""), JSON.stringify(answer.headers()));
    });
    await page.goto("/sessions");
    await page.goto(`/sessions/${demo().salaries}`);
    const { access, refresh, id } = await sessionOf(page);
    // It goes through the browser while signing out. The API does not take it.
    const headers = { Authorization: `Bearer ${id}` };
    const answer = await page.request.get("http://127.0.0.1:47615/api/v1/me", { headers });
    expect(answer.status()).toBe(401);
    for (const token of [access, refresh, id]) {
      expect(token).toBeTruthy();
      expect(seen.join("\n")).not.toContain(token as string);
    }
    expect(await page.evaluate(() => document.cookie)).not.toContain("pharos_session");
    expect(await page.evaluate(() => localStorage.length + sessionStorage.length)).toBe(0);
    for (const cookie of await page.context().cookies("http://127.0.0.1:47618/")) {
      if (/^pharos_(session|flow|reason)/.test(cookie.name)) {
        expect(cookie.httpOnly && cookie.sameSite === "Lax", cookie.name).toBe(true);
      }
    }
  });

  test("gets a strict policy with every page", async ({ page }) => {
    const nonces = new Set<string>();
    for (const path of ["/", "/sign-in", "/nothing", `/sessions/${demo().salaries}`]) {
      const headers = (await page.goto(path))?.headers() ?? {};
      const policy = headers["content-security-policy"] ?? "";
      const scripts = policy.split("; ").find((one) => one.startsWith("script-src")) ?? "";
      expect(scripts, path).not.toMatch(/unsafe|https?:|\*/);
      expect(policy).toContain("default-src 'none'");
      expect(policy).toContain("frame-ancestors 'none'");
      expect(headers["cache-control"]).toContain("no-store");
      nonces.add(/'nonce-([^']+)'/.exec(scripts)?.[1] ?? "");
    }
    expect(nonces.size).toBe(4);
  });
});

test.describe("somebody else's session", () => {
  test("stays closed for colleagues and administrators", async ({ browser }) => {
    const words: string[] = [];
    for (const name of ["priya", "ada"] as const) {
      const context = await browser.newContext({ storageState: stateOf(name) });
      const page = await context.newPage();
      for (const id of [demo().leos, "ses_01AAAAAAAAAAAAAAAAAAAAAAAA"]) {
        await page.goto(`/sessions/${id}?user=${demo().leo}`);
        await expect(page.getByText("There is nothing here for you.")).toBeVisible();
        words.push(await page.locator("main").innerText());
      }
      await context.close();
    }
    expect(new Set(words).size).toBe(1); // "not there" and "not yours" look the same
  });

  test("needs a reason from the security team", async ({ browser }) => {
    const context = await browser.newContext({ storageState: stateOf("sam") });
    const page = await context.newPage();
    await page.goto(`/sessions/${demo().leos}?user=${demo().leo}`);
    await expect(page.locator("h1")).toHaveText("This is a session of Leo Test.");
    expect(await page.content()).not.toContain("salaries");
    const field = page.getByLabel("Why do you open it?");
    await field.fill("short");
    await page.getByRole("button", { name: "Open the story" }).click();
    await expect(page.getByText("Write 10 to 300 letters.").first()).toBeVisible();
    await field.fill("\u200B".repeat(12));
    await page.getByRole("button", { name: "Open the story" }).click();
    await expect(page.getByText("letters that nobody can see").first()).toBeVisible();
    await field.fill("Prüfung: der Alarm von heute – 你好");
    await page.getByRole("button", { name: "Open the story" }).click();
    await expect(page.locator("h1")).toContainText("Leo Test asked Claude Code for something.");
    // Somebody else at the same browser does not get it, and neither does the next sign-in.
    const jar = await context.cookies("http://127.0.0.1:47618/");
    const reason = await open("reason", (name) => jar.find((one) => one.name === name)?.value);
    expect(reason?.text).toBe("Prüfung: der Alarm von heute – 你好");
    const forged = await seal("reason", { ...(reason as Reason), reader: demo().priya });
    const [first] = forged;
    const url = "http://127.0.0.1:47618";
    await context.addCookies([{ name: first?.name ?? "", value: first?.value ?? "", url }]);
    await page.reload();
    await expect(page.locator("h1")).toHaveText("This is a session of Leo Test.");
    // The reason was for this session only.
    await page.goto(`/sessions/${demo().salaries}?user=${demo().priya}`);
    await expect(page.locator("h1")).toHaveText("This is a session of Priya Test.");
    await context.close();
  });
});

test("a session of several people is asked for by name", async ({ browser }) => {
  const context = await browser.newContext({ storageState: stateOf("sam") });
  const page = await context.newPage();
  await page.goto(`/sessions/${demo().shared}`);
  await expect(page.locator("h1")).toHaveText("Several people have this session.");
  await page.getByRole("link", { name: "Leo Test" }).click();
  await expect(page.locator("h1")).toHaveText("This is a session of Leo Test.");
  await context.close();
});

test.describe("a session in the browser", () => {
  test("is needed for every page, and the person comes back to it", async ({ page }) => {
    const path = `/sessions/${demo().salaries}`;
    await page.goto(path);
    await expect(page).toHaveURL(new RegExp(`/sign-in\\?next=${encodeURIComponent(path)}`));
    await signIn(page, demo().company, "priya", page.url());
    await expect(page).toHaveURL(new RegExp(`${path}$`));
  });

  test("renews its token, and ends when that is refused", async ({ browser }) => {
    const context = await browser.newContext();
    const page = await context.newPage();
    await signIn(page, demo().company, "priya");
    const url = "http://127.0.0.1:47618";
    const change = async (what: Partial<Session>) => {
      const sealed = await seal("session", { ...(await sessionOf(page)), ...what });
      await context.clearCookies({ name: /^pharos_session/ });
      await context.addCookies(
        sealed.filter((one) => one.value).map(({ name, value }) => ({ name, value, url })),
      );
    };
    const before = await sessionOf(page);
    await change({ until: 0, access: "old" });
    await page.goto("/sessions");
    await expect(page.locator("h1")).toHaveText("Sessions");
    expect((await sessionOf(page)).access).not.toBe(before.access);
    await change({ until: 0, refresh: "wrong" });
    await page.goto("/sessions");
    await expect(page).toHaveURL(/\/sign-in/);
    await context.close();
  });

  test("ends everywhere after signing out", async ({ browser }) => {
    const context = await browser.newContext();
    const page = await context.newPage();
    await signIn(page, demo().company, "priya");
    const cookies = await context.cookies("http://127.0.0.1:47618/");
    await page.getByRole("button", { name: "Sign out" }).filter({ visible: true }).click();
    await expect(page).toHaveURL(/127\.0\.0\.1:47618\/sign-in/);
    await page.getByRole("button", { name: "Go to the login of my company" }).click();
    await expect(page.locator("#password")).toBeVisible(); // the login service forgot it too
    // A copy of the cookie does not get a new token.
    await context.addCookies(cookies);
    const jar = await context.cookies("http://127.0.0.1:47618/");
    const session = await open("session", (name) => jar.find((one) => one.name === name)?.value);
    const old = await seal("session", { ...(session as Session), until: 0 });
    await context.clearCookies({ name: /^pharos_session/ });
    await context.addCookies(
      old
        .filter((one) => one.value)
        .map(({ name, value }) => ({ name, value, url: "http://127.0.0.1:47618" })),
    );
    await page.goto("/sessions");
    await expect(page).toHaveURL(/\/sign-in/);
    await context.close();
  });

  test("cannot be ended or used by another site", async ({ request }) => {
    for (const origin of ["https://evil.example.com", "null", undefined]) {
      const answer = await request.post("/sign-out", { headers: origin ? { origin } : {} });
      expect(answer.status(), origin).toBe(403);
    }
  });

  test("gives no copy of the data to another site", async ({ browser }) => {
    const context = await browser.newContext({ storageState: stateOf("priya") });
    for (const origin of ["https://evil.example.com", "null", undefined]) {
      const answer = await context.request.post("/copy", {
        headers: origin ? { origin } : {},
        form: { person: "" },
      });
      expect(answer.status(), origin).toBe(403);
    }
    // An address that somebody clicks makes no file either.
    const page = await context.newPage();
    await page.goto("/copy");
    await expect(page).toHaveURL(/\/activity$/);
    await context.close();
  });
});

test("a sign-in goes only to our own pages, and only with our own answer", async ({ page }) => {
  for (const next of [
    "/.//evil.example.com/x",
    "//evil.example.com",
    "https://evil.example.com",
    "/\\evil.example.com",
    "javascript:alert(1)",
  ]) {
    await page.goto(`/sign-in?next=${encodeURIComponent(next)}`);
    await page.getByLabel("ID of your company").fill(demo().company);
    await page.getByRole("button", { name: "Go to the login of my company" }).click();
    await expect(page.locator("#username")).toBeVisible();
    const jar = await page.context().cookies("http://127.0.0.1:47618/");
    const flow = await open("flow", (name) => jar.find((one) => one.name === name)?.value);
    expect(flow?.next, next).toBe("/");
  }
  // An answer that belongs to another sign-in
  await page.goto("/callback?code=stolen&state=wrong");
  await expect(page.getByRole("main").getByText("The sign-in did not work.")).toBeVisible();
  await page.goto("/callback?code=stolen&state=wrong");
  await expect(page.getByRole("main").getByText("The sign-in did not work.")).toBeVisible();
  await page.goto(`/sign-in/start?company=ten_01AAAAAAAAAAAAAAAAAAAAAAAA`);
  await expect(page.getByRole("main").getByText("There is no company with this ID.")).toBeVisible();
});

test("while the server is away, the pages say so", async ({ browser }) => {
  const context = await browser.newContext({ storageState: stateOf("priya") });
  const page = await context.newPage();
  for (const path of [
    "/",
    "/sessions",
    "/agents",
    "/activity",
    "/data-map",
    "/privacy",
    "/privacy/log",
    `/sessions/${demo().salaries}`,
  ]) {
    await page.goto(`http://127.0.0.1:47619${path}`);
    await expect(page.locator("h1")).toHaveText("The server does not answer.");
    await expect(page.getByText("Your agents are still protected.")).toBeVisible();
  }
  await context.close();
});

test("every answer has security headers, also those that are not pages", async ({ request }) => {
  for (const path of ["/iconXsvg", "/icon.svg", "/_next/static/nothing", "/health", "/sign-in"]) {
    const headers = (await request.get(path)).headers();
    expect(headers["content-security-policy"], path).toContain("default-src 'none'");
    expect(headers["x-content-type-options"], path).toBe("nosniff");
  }
});
