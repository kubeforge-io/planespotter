import { expect, FAKE, rows, test, total } from "./helpers";

// These run last: the first changes the "cluster" and puts it back.
test.describe("staying current", () => {
  test("a change in the cluster shows without reloading", async ({ page, request }) => {
    const uid = "uid-team-b-search-logs";
    await page.goto("/resources?q=name:search-logs");
    const row = rows(page).first();
    await expect(row.locator(".st")).toHaveText("healthy");
    try {
      expect((await request.get(`${FAKE}/__e2e/set-ready?uid=${uid}&ready=False`)).ok()).toBe(true);
      await expect(row.locator(".st")).toHaveText("unhealthy", { timeout: 8_000 });
      // The counts follow too.
      await page.locator(".strip .seg").getByRole("button", { name: "Not ready" }).click();
      await expect(total(page)).toHaveText("1");
    } finally {
      await request.get(`${FAKE}/__e2e/set-ready?uid=${uid}&ready=True`);
    }
    await page.goto("/resources?q=name:search-logs");
    await expect(rows(page).first().locator(".st")).toHaveText("healthy", { timeout: 8_000 });
  });

  test("nothing was written to the cluster by any of this", async ({ request }) => {
    const asked: Record<string, number> = await (await request.get(`${FAKE}/__e2e/asked`)).json();
    expect(asked.writes ?? 0).toBe(0);
  });
});

test.describe("when the server stops answering", () => {
  test.use({ allowErrors: true });

  test("the header says so, and says when it is back", async ({ page }) => {
    await page.goto("/resources");
    await expect(page.locator(".sync")).toContainText("live");
    await page.route("**/api/**", (r) => r.abort());
    await expect(page.locator(".sync")).toContainText("not connected", { timeout: 8_000 });
    await page.unroute("**/api/**");
    await expect(page.locator(".sync")).toContainText("live", { timeout: 8_000 });
  });
});
