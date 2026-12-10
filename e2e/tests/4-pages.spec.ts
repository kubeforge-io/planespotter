import { expect, expectNoOverflow, q, test, total } from "./helpers";

test.describe("APIs", () => {
  test("says which APIs can be served, and why one cannot", async ({ page }) => {
    await page.goto("/apis");
    await expect(page.locator(".hero h2")).toHaveText("1 of 2 APIs cannot be served");
    const api = (kind: string) => page.locator(".t tbody tr").filter({ hasText: kind });
    await expect(api("XCache")).toContainText("no composition");
    await expect(api("XDatabase")).toContainText("xdatabase-aws");
    await expect(api("XDatabase")).toContainText("xdatabase-gcp");
    await expect(api("XDatabase")).toContainText("platform");
    await expectNoOverflow(page);
  });

  test("its filter offers the table's own columns", async ({ page }) => {
    await page.goto("/apis");
    const input = page.getByRole("textbox", { name: "Filter APIs" });
    await input.fill("kind:");
    await expect(page.locator(".suggest [role=option]")).toHaveText([/XCache/, /XDatabase/]);
    await input.fill("kind:XCache");
    await input.press("Enter");
    await expect(page.locator(".t tbody tr")).toHaveCount(1);
  });

  test("a count of composites leads to them", async ({ page }) => {
    await page.goto("/apis");
    await page.locator(".t tbody tr").filter({ hasText: "XDatabase" }).locator(".meter a").first().click();
    expect(q(page)).toContain("kind:XDatabase");
    await expect(total(page)).toHaveText("9");
  });
});

test.describe("packages", () => {
  test("says which packages are healthy, with the reason for the one that is not", async ({ page }) => {
    await page.goto("/packages");
    await expect(page.locator(".hero h2")).toHaveText("1 of 5 packages not healthy");
    await expect(page.locator("tr.sub.bad")).toContainText("Deployment does not have minimum availability");
    const aws = page.locator(".t tbody tr.go").filter({ hasText: "provider-aws" });
    await expect(aws).toContainText("v2.1.0");
    // The kinds it installed, and the resources it reconciles.
    await expect(aws.locator("td.num").first()).toHaveText("3");
    await expect(aws.locator(".meter")).toContainText("21");
    await expectNoOverflow(page);
  });

  test("filters by what a package is", async ({ page }) => {
    await page.goto("/packages");
    const input = page.getByRole("textbox", { name: "Filter packages" });
    await input.fill("type:Function");
    await input.press("Enter");
    await expect(page.locator(".t tbody tr.go")).toHaveCount(2);
  });

  test("a package row leads to the package", async ({ page }) => {
    await page.goto("/packages");
    await page.locator(".t tbody tr.go").filter({ hasText: "function-auto-ready" }).locator("td").nth(2).click();
    await expect(page.locator(".hero h2")).toHaveText("Function function-auto-ready");
    await expect(page.locator(".kv")).toContainText("xdatabase-aws");
  });
});

test.describe("errors", () => {
  test("one row per cause, whatever identifiers the messages carry", async ({ page }) => {
    await page.goto("/errors");
    const denied = page.locator(".t tbody tr").filter({ hasText: "AccessDenied" });
    await expect(denied).toHaveCount(1);
    await expect(denied.locator("td.num a")).toHaveText("2");
    // The request IDs that made the two messages differ are gone.
    await expect(denied).not.toContainText("IJ95552FJSH8ET8D");
    await denied.locator("td.num a").click();
    expect(q(page)).toMatch(/^error:/);
    await expect(total(page)).toHaveText("2");
  });

  test("filters by what is reported and by the kind that reports it", async ({ page }) => {
    await page.goto("/errors");
    const input = page.getByRole("textbox", { name: "Filter errors" });
    await input.fill("message:quota");
    await input.press("Enter");
    await expect(page.locator(".t tbody tr")).toHaveCount(1);
    await input.fill("kind:Role");
    await input.press("Enter");
    await expect(page.locator(".t tbody tr")).toHaveCount(1);
    await expect(page.locator(".t tbody tr")).toContainText("Ready=False: Unavailable");
  });
});

test.describe("getting around", () => {
  test("every page is reachable from the header and says where you are", async ({ page }) => {
    await page.goto("/");
    for (const [link, path] of [["Resources", "/resources"], ["APIs", "/apis"], ["Packages", "/packages"], ["Errors", "/errors"], ["Overview", "/"]]) {
      await page.locator("header nav").getByRole("link", { name: link, exact: true }).click();
      await expect(page).toHaveURL(new RegExp(`${path}$`));
      await expect(page.locator("header nav a.on")).toHaveText(link);
    }
    await expect(page.locator("header .cluster")).toHaveText("e2e-cluster");
    await expect(page.locator(".sync")).toContainText("live · 54 objects · 18 kinds");
  });

  test("a deep link opens what it names", async ({ page }) => {
    await page.goto("/o/uid-team-a-billing-data?tab=yaml");
    await expect(page.locator(".tabs button.on")).toHaveText("YAML");
    await expect(page.locator("header nav a.on")).toHaveText("Resources");
  });

  test("only GET is answered, and only the UI's own paths serve the UI", async ({ request }) => {
    for (const method of ["post", "put", "patch", "delete"] as const) {
      expect((await request[method]("/api/v1/objects", { data: {} })).status(), method).toBe(405);
    }
    expect((await request.get("/admin")).status()).toBe(404);
    const metrics = await request.get("/metrics");
    expect(metrics.headers()["content-type"]).toContain("text/plain");
    expect(await metrics.text()).toMatch(/^planespotter_resources\{category="managed",.*\} \d+$/m);
    const headers = (await request.get("/")).headers();
    expect(headers["content-security-policy"]).toContain("default-src 'self'");
  });
});
