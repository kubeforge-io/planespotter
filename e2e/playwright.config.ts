import { defineConfig } from "@playwright/test";

// The browser tests run the real binary against a fake API server that
// serves one fixed Crossplane installation (fakeapi/fixture.go). Both are
// started here. `make e2e` builds the binary first.
const API = 18443, APP = 18081;

export default defineConfig({
  testDir: "tests",
  // One worker: the last file changes the fixture, and the suite takes
  // seconds either way.
  workers: 1,
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [["github"], ["html", { open: "never" }]] : "list",
  timeout: 20_000,
  expect: { timeout: 6_000 },
  use: {
    baseURL: `http://127.0.0.1:${APP}`,
    viewport: { width: 1440, height: 900 },
    trace: process.env.CI ? "retain-on-failure" : "off",
    screenshot: "only-on-failure",
    launchOptions: {
      // PW_CHROMIUM names a Chromium to use where Playwright's own is not installed.
      executablePath: process.env.PW_CHROMIUM || undefined,
      args: ["--no-proxy-server"],
    },
  },
  webServer: [
    {
      command: `go run ./e2e/fakeapi --port ${API} --kubeconfig-out e2e/.kubeconfig`,
      cwd: "..",
      url: `http://127.0.0.1:${API}/readyz`,
      reuseExistingServer: !process.env.CI,
      timeout: 120_000,
    },
    {
      command: `bin/planespotter local --kubeconfig e2e/.kubeconfig --port ${APP}`,
      cwd: "..",
      url: `http://127.0.0.1:${APP}/api/v1/status`,
      reuseExistingServer: !process.env.CI,
      timeout: 30_000,
    },
  ],
  metadata: { fake: `http://127.0.0.1:${API}` },
});
