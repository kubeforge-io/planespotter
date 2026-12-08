import { expect, expectNoOverflow, FAKE, q, test, total } from "./helpers";

test.describe("overview", () => {
  test("opens with the platform's problems, and only those", async ({ page }) => {
    await page.goto("/");
    // provider-gcp is not healthy, and XCache has no composition. The kind
    // that may not be read is not a platform problem.
    await expect(page.locator(".hero h2")).toHaveText("5 platform problems");
    const health = page.locator(".attention li");
    await expect(health).toHaveCount(5);
    await expect(health.nth(0)).toContainText("Provider not healthy");
    await expect(health.nth(0)).toContainText("provider-gcp");
    await expect(health.nth(1)).toContainText("API without a composition");
    await expectNoOverflow(page);
  });

  test("what resources point at and does not exist is a platform problem", async ({ page }) => {
    await page.goto("/");
    const gone = (what: string) => page.locator(".attention li").filter({ hasText: `${what} does not exist` });
    // provider-gcp has no kind of config, so its one bucket points at nothing.
    await expect(gone("Provider config")).toContainText("default");
    await expect(gone("Provider config")).toContainText("1 managed resource points at it, 1 of them not ready");
    await expect(gone("Composition revision")).toContainText("xdatabase-aws-rev0");
    await expect(gone("Function")).toContainText("function-auto-redy");
    await expect(gone("Function")).toContainText("Called by step ready of xdatabase-gcp");
    // Each leads to what points at it.
    await gone("Provider config").click();
    await expect(total(page)).toHaveText("1");
    expect(q(page)).toContain("config:?ClusterProviderConfig/default");
    await page.goBack();
    await gone("Function").click();
    await expect(page.locator(".hero h2")).toHaveText("Composition xdatabase-gcp");
  });

  test("counts what there is", async ({ page }) => {
    await page.goto("/");
    const tile = (label: string) => page.locator(".tile").filter({ hasText: label });
    await expect(tile("Managed resources").locator(".value")).toHaveText("22");
    await expect(tile("Composites").locator(".value")).toHaveText("9");
    await expect(tile("Packages").locator(".value")).toHaveText("5");
    await expect(tile("Packages")).toContainText("1 not healthy");
  });

  test("a count of what is not ready leads to exactly those", async ({ page }) => {
    await page.goto("/");
    const tile = page.locator(".tile").filter({ hasText: "Managed resources" });
    const said = Number((await tile.locator(".foot b").innerText()).split(" ")[0]);
    await tile.click();
    await expect(page).toHaveURL(/\/resources\?q=/);
    expect(q(page)).toContain("state:unhealthy state:unknown");
    await expect(total(page)).toHaveText(String(said));
  });

  test("a problem leads to its object", async ({ page }) => {
    await page.goto("/");
    await page.locator(".attention li").filter({ hasText: "Provider not healthy" }).click();
    await expect(page.locator(".hero h2")).toContainText("provider-gcp");
  });

  test("what may not be read is said once, quietly, with what would fix it", async ({ page }) => {
    await page.goto("/");
    const notShown = page.locator(".notshown");
    await expect(notShown.locator("summary")).toContainText("1 kind is not shown");
    await expect(notShown.locator("pre")).toBeHidden();
    await notShown.locator("summary").click();
    await expect(notShown.locator("pre")).toContainText('apiGroups: ["tf.example.org"]');
    await expect(notShown.locator("pre")).toContainText('resources: ["workspaces"]');
    await expect(notShown.locator("tbody tr")).toContainText("Workspace");
  });

  test("the schema of a function's input is never asked for", async ({ request }) => {
    const asked: Record<string, number> = await (await request.get(`${FAKE}/__e2e/asked`)).json();
    expect(Object.keys(asked).filter((p) => p.includes("gotemplates"))).toEqual([]);
    // The kind that is refused was asked for, which is how it is known to be refused.
    expect(Object.keys(asked).some((p) => p.includes("workspaces"))).toBe(true);
  });
});
