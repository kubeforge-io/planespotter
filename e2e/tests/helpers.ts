import { test as base, expect, type Page } from "@playwright/test";

// The fake API server, for the few tests that change the "cluster" or ask
// what was requested of it.
export const FAKE = "http://127.0.0.1:18443";

// Every test fails on an error in the browser's console or an exception in
// the page, unless it says it expects them (a test that cuts the
// connection does). A page that renders but logs errors is broken.
export const test = base.extend<{ allowErrors: boolean; noErrors: void }>({
  allowErrors: [false, { option: true }],
  noErrors: [
    async ({ page, allowErrors }, use) => {
      const seen: string[] = [];
      page.on("console", (m) => m.type() === "error" && seen.push(m.text()));
      page.on("pageerror", (e) => seen.push(String(e)));
      await use();
      if (!allowErrors) expect(seen, "errors in the browser console").toEqual([]);
    },
    { auto: true },
  ],
});
export { expect };

// Planespotter answers before it has read the cluster; the tests wait.
test.beforeEach(async ({ request }) => {
  await expect
    .poll(async () => (await (await request.get("/api/v1/status")).json()).state, { timeout: 15_000, message: "Planespotter to finish its first sync" })
    .toBe("ready");
});

export const q = (page: Page) => decodeURIComponent(new URL(page.url()).searchParams.get("q") ?? "");
export const total = (page: Page) => page.locator(".strip .big");
export const rows = (page: Page) => page.locator("main .t tbody tr");
// One sidebar section, by its heading.
export const section = (page: Page, title: string) => page.locator(".facets section").filter({ has: page.locator("h3", { hasText: title }) });
// A sidebar option: a category, a kind, a state or a value.
export const option = (page: Page, name: string | RegExp) => page.locator(".facets li button:not(.twisty)").filter({ hasText: name }).first();
// Nothing on the page is wider than the window, and no table scrolls sideways.
export async function expectNoOverflow(page: Page) {
  const wide = await page.evaluate(() => ({
    page: document.documentElement.scrollWidth - innerWidth,
    tables: [...document.querySelectorAll(".tw")].map((e) => e.scrollWidth - e.clientWidth).filter((d) => d > 1),
  }));
  expect(wide.page, "the page is wider than the window").toBeLessThanOrEqual(1);
  expect(wide.tables, "tables that scroll sideways").toEqual([]);
}
