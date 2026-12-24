import { defineConfig, devices } from "@playwright/test";

/**
 * Tests in a real browser. Start the services and the server first:
 *   py -3.11 scripts/dev.py up
 *   py -3.11 scripts/dev.py serve    (in another window)
 *   py -3.11 scripts/dev.py publish
 * and build the dashboard: npm run build
 */
const channel = process.env.CI ? undefined : "msedge"; // it is on every Windows computer

export default defineConfig({
  testDir: "browser",
  globalSetup: "./browser/setup.ts",
  fullyParallel: true,
  workers: 4,
  timeout: 45_000,
  forbidOnly: Boolean(process.env.CI),
  reporter: [["list"]],
  use: {
    baseURL: "http://127.0.0.1:47618",
    channel,
    timezoneId: "Asia/Kolkata",
    trace: "off", // a trace holds cookies
  },
  projects: [
    { name: "wide", use: { viewport: { width: 1280, height: 860 } } },
    {
      name: "phone",
      grep: /@phone/,
      use: { ...devices["Pixel 7"], channel, viewport: { width: 360, height: 740 } },
    },
  ],
  webServer: [
    {
      command: "node browser/serve.mjs 47618",
      url: "http://127.0.0.1:47618/health",
      reuseExistingServer: !process.env.CI,
    },
    {
      // The same dashboard while the API is away. Nothing listens on port 47609.
      command: "node browser/serve.mjs 47619 http://127.0.0.1:47609",
      url: "http://127.0.0.1:47619/health",
      reuseExistingServer: false,
    },
  ],
});
