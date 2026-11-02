import { fileURLToPath } from "node:url";
import { defineConfig } from "@playwright/test";
import { E2E_TOKEN } from "./e2e/env";

// Browser end-to-end tests of the web UI (scripts/e2e.sh builds and runs them).
// Each run starts a throwaway DockGate (temp/dockgate-e2e, built by the script)
// with fresh data under temp/e2e and a fixed admin token. It talks to the local
// Docker daemon, but the specs only read containers and images and create
// agents / grants in the throwaway database: they never start, stop, recreate
// or delete anything in Docker. Browsers live in temp/ms-playwright (gitignored).
process.env.PLAYWRIGHT_BROWSERS_PATH ??= fileURLToPath(new URL("../temp/ms-playwright", import.meta.url));

const PORT = Number(process.env.E2E_PORT ?? 27190);

export default defineConfig({
  testDir: "e2e",
  outputDir: "../temp/e2e/results",
  workers: 1,
  timeout: 45_000,
  expect: { timeout: 8_000 },
  reporter: [["list"]],
  use: {
    baseURL: `http://127.0.0.1:${PORT}`,
    viewport: { width: 1440, height: 900 },
    locale: "zh-CN",
    screenshot: "only-on-failure",
    trace: "retain-on-failure",
  },
  projects: [{ name: "chromium", use: { browserName: "chromium" } }],
  webServer: {
    command: "rm -rf ../temp/e2e/data && mkdir -p ../temp/e2e/data && exec ../temp/dockgate-e2e",
    url: `http://127.0.0.1:${PORT}/api/health`,
    reuseExistingServer: false,
    timeout: 30_000,
    env: {
      DOCKGATE_LISTEN: `127.0.0.1:${PORT}`,
      DOCKGATE_DATA_DIR: "../temp/e2e/data",
      DOCKGATE_PUBLIC_URL: `http://127.0.0.1:${PORT}`,
      DOCKGATE_ADMIN_TOKEN: E2E_TOKEN,
    },
  },
});
