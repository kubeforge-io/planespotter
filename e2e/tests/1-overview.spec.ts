import type { Page } from "@playwright/test";
import { expect, expectNoOverflow, FAKE, q, test, total } from "./helpers";

test.describe("overview", () => {
  const check = (page: Page, label: string) => page.locator(".checks > li").filter({ has: page.locator(".what", { hasText: new RegExp(`^${label}$`) }) });

  test("opens with a verdict and the same six checks, well or not", async ({ page }) => {
    await page.goto("/");
    // provider-gcp is not healthy, XCache has no composition, a composition
    // calls a function that is not there, and two references lead nowhere.
    // The kind that may not be read is not a platform problem.
    await expect(page.locator(".hero h2")).toHaveText("4 platform checks fail");
    // The verdict counts what Crossplane makes, not what it is made of: the
    // header's 54 objects include 23 of the platform's own.
    await expect(page.locator(".hero .sub")).toHaveText("7 of 31 resources are not ready");
    // So the figures for what is made add up to that total.
    const made = page.locator(".hero .figure").filter({ has: page.locator(".label", { hasText: /^(Composites|Managed resources|Claims|Other composed)$/ }) });
    const values = await made.locator(".value").allTextContents();
    expect(values.reduce((n, v) => n + Number(v.replace(/\D/g, "")), 0)).toBe(31);
    await expect(page.locator(".checks > li .what")).toHaveText(["Providers", "Functions", "Configurations", "APIs", "Compositions", "References"]);
    await expect(check(page, "Providers")).toContainText("provider-gcp is not healthy");
    await expect(check(page, "Functions")).toContainText("2 healthy");
    await expect(check(page, "Configurations")).toContainText("1 healthy");
    await expect(check(page, "APIs")).toContainText("XCache has no composition");
    await expectNoOverflow(page);
  });

  test("the platform says which Crossplane and which Kubernetes it runs on", async ({ page }) => {
    await page.goto("/");
    // Crossplane's is the image of its Deployment; Kubernetes' is what the API server says.
    await expect(page.locator(".platform .sechead .runs")).toHaveText("Crossplane v2.2.0 on Kubernetes v1.35.1");
    await expectNoOverflow(page);
  });

  test("what resources point at and does not exist fails a check", async ({ page }) => {
    await page.goto("/");
    await expect(check(page, "Compositions")).toContainText("function-auto-redy is not installed");
    // provider-gcp has no kind of config, so its one bucket points at nothing.
    const refs = check(page, "References");
    await expect(refs).toContainText("Provider config default does not exist");
    await expect(refs.locator(".hit").first()).toHaveText("1");
    // The others are one step away, so the panel stays six lines.
    await expect(refs).not.toContainText("xdatabase-aws-rev0");
    await refs.getByRole("button", { name: "and 1 more" }).click();
    await expect(refs).toContainText("Composition revision xdatabase-aws-rev0 does not exist");
    // Each leads to what points at it.
    await refs.getByRole("link", { name: "default" }).click();
    await expect(total(page)).toHaveText("1");
    expect(q(page)).toContain("config:?ClusterProviderConfig/default");
    await page.goBack();
    await check(page, "Compositions").getByRole("link", { name: "function-auto-redy" }).click();
    await expect(page.locator(".hero h2")).toHaveText("Composition xdatabase-gcp");
  });

  test("counts what there is", async ({ page }) => {
    await page.goto("/");
    const figure = (label: string) => page.locator(".figure").filter({ hasText: label });
    await expect(figure("Managed resources").locator(".value")).toHaveText("22");
    await expect(figure("Composites").locator(".value")).toHaveText("9");
    await expect(figure("Packages").locator(".value")).toHaveText("5");
    await expect(figure("Packages")).toContainText("1 not healthy");
    // There are no claims, so nothing is said of them.
    await expect(figure("Claims")).toHaveCount(0);
  });

  test("a count of what is not ready leads to exactly those", async ({ page }) => {
    await page.goto("/");
    const figure = page.locator(".figure").filter({ hasText: "Managed resources" });
    const said = Number((await figure.locator(".foot b").innerText()).split(" ")[0]);
    await figure.click();
    await expect(page).toHaveURL(/\/resources\?q=/);
    expect(q(page)).toContain("state:unhealthy state:unknown");
    await expect(total(page)).toHaveText(String(said));
  });

  test("a failing check leads to its object", async ({ page }) => {
    await page.goto("/");
    await check(page, "Providers").getByRole("link", { name: "provider-gcp" }).click();
    await expect(page.locator(".hero h2")).toContainText("provider-gcp");
  });

  test("the map has a tile for each provider, and a tile lists what is behind it", async ({ page }) => {
    await page.goto("/");
    const tiles = page.locator(".tilemap .cell");
    await expect(tiles).toHaveCount(2);
    // Every tile is large enough to hold its name.
    for (const box of await tiles.evaluateAll((els) => els.map((e) => e.getBoundingClientRect())))
      expect(Math.min(box.width, box.height)).toBeGreaterThan(40);
    const gcp = tiles.filter({ hasText: "gcp" });
    await gcp.hover();
    await expect(page.locator(".tilemap .tip")).toContainText("provider-gcp");
    await expect(page.locator(".tilemap .tip")).toContainText("1 not ready");
    await gcp.click();
    expect(q(page)).toContain("provider:provider-gcp");
    expect(q(page)).toContain("state:unhealthy state:unknown");
    await expect(total(page)).toHaveText("1");
  });

  test("the map groups by kind, API or namespace, and the address remembers which", async ({ page }) => {
    await page.goto("/");
    await page.getByRole("button", { name: "Namespace", exact: true }).click();
    await expect(page).toHaveURL(/\?by=namespace$/);
    const tiles = page.locator(".tilemap .cell");
    await expect(tiles).toHaveCount(3);
    await page.reload();
    await expect(page.getByRole("button", { name: "Namespace", exact: true })).toHaveAttribute("aria-pressed", "true");
    const team = tiles.filter({ hasText: "team-a" });
    const said = Number((await team.locator(".c b").innerText()).split(" ")[0]);
    await team.click();
    expect(q(page)).toContain("ns:team-a");
    await expect(total(page)).toHaveText(String(said));
    await page.goBack();
    await page.getByRole("button", { name: "API", exact: true }).click();
    await expect(tiles).toHaveCount(1);
    await expect(tiles).toContainText("XDatabase");
    await page.getByRole("button", { name: "Kind", exact: true }).click();
    await expect(tiles.filter({ hasText: "Bucket" })).toHaveCount(2);
    await expectNoOverflow(page);
  });

  test("the last day is drawn by the hour", async ({ page }) => {
    await page.goto("/");
    const day = page.locator(".day svg");
    await expect(day.locator("rect.slot")).toHaveCount(24);
    await expect(day).toHaveAttribute("aria-label", /became unhealthy in the last 24 hours/);
    expect(await day.locator("rect.down").count()).toBeGreaterThan(0);
  });

  test("the most common errors lead to the resources that report them", async ({ page }) => {
    await page.goto("/");
    const first = page.locator(".errs li").first();
    const said = await first.locator(".n").innerText();
    await first.locator(".n").click();
    expect(q(page)).toContain("error:");
    await expect(total(page)).toHaveText(said);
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
