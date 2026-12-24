/** Fill the pretend company, and sign everybody in one time. */

import { mkdirSync, writeFileSync } from "node:fs";
import { chromium, type FullConfig } from "@playwright/test";
import { fill, PEOPLE, STATE, signIn } from "./people";

export default async function setup(config: FullConfig) {
  mkdirSync(STATE, { recursive: true });
  const demo = fill();
  writeFileSync(`${STATE}/demo.json`, JSON.stringify(demo));
  const { baseURL, channel, timezoneId } = config.projects[0]?.use ?? {};
  const browser = await chromium.launch({ channel });
  await Promise.all(
    PEOPLE.map(async (name) => {
      const context = await browser.newContext({ baseURL, timezoneId });
      await signIn(await context.newPage(), demo.company, name);
      await context.storageState({ path: `${STATE}/${name}.json` });
    }),
  );
  await browser.close();
}
