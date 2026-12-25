/** Start the built dashboard for the tests: node browser/serve.mjs <port> [<address of the API>] */

import { spawn } from "node:child_process";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const [port, api = "http://127.0.0.1:47615"] = process.argv.slice(2);
const local = JSON.parse(
  readFileSync(new URL("../../deploy/local/dev.json", import.meta.url), "utf8"),
);
const next = new URL("../node_modules/next/dist/bin/next", import.meta.url);
const program = spawn(
  process.execPath,
  [fileURLToPath(next), "start", "-H", "127.0.0.1", "-p", port],
  {
    stdio: "inherit",
    env: {
      ...process.env,
      PHAROS_API_URL: api,
      PHAROS_DASHBOARD_URL: `http://127.0.0.1:${port}`,
      PHAROS_DASHBOARD_KEY: local.PHAROS_DASHBOARD_KEY,
      PHAROS_DASHBOARD_CLIENT_SECRET: local.PHAROS_DASHBOARD_CLIENT_SECRET,
      NEXT_TELEMETRY_DISABLED: "1",
    },
  },
);
program.on("exit", (code) => process.exit(code ?? 1));
for (const signal of ["SIGINT", "SIGTERM"]) process.on(signal, () => program.kill());
