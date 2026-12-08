import { expect, expectNoOverflow, option, q, rows, section, test, total } from "./helpers";

test.describe("resources", () => {
  test("lists everything, name first after state", async ({ page }) => {
    await page.goto("/resources");
    await expect(total(page)).toHaveText("54");
    await expect(page.locator("main .t thead th")).toHaveText(["State", "Name", "Namespace", "Kind", "Synced", "Ready", "Since", "Message", "Age"]);
    await expect(rows(page)).toHaveCount(54);
    await expectNoOverflow(page);
  });

  test("the sidebar groups by what a thing is in Crossplane", async ({ page }) => {
    await page.goto("/resources");
    const cats = section(page, "In Crossplane").locator(".cat");
    await expect(cats).toHaveCount(6);
    await expect(cats.filter({ hasText: "Composite resources" })).toContainText("9");
    await expect(cats.filter({ hasText: "Managed resources" })).toContainText("22");
    await expect(cats.filter({ hasText: "Packages" })).toContainText("12");
    // Beside the total, how many are not ready: four that fail and one
    // still being created. The one being deleted is neither.
    await expect(cats.filter({ hasText: "Managed resources" }).locator(".n b")).toHaveText("5");
  });

  test("choosing narrows the list and leaves every option where it was", async ({ page }) => {
    await page.goto("/resources");
    const names = () => section(page, "In Crossplane").locator(".cat > button:last-child > span:first-child").allInnerTexts();
    await expect(section(page, "In Crossplane").locator(".cat")).toHaveCount(6);
    const before = await names();
    expect(before).toEqual(["Composite resources", "Managed resources", "Provider configs", "Packages", "APIs", "Other Crossplane"]);
    await option(page, "Packages").click();
    expect(q(page)).toBe("category:package");
    await expect(total(page)).toHaveText("12");
    // Same options, same order; what the choice leaves empty is greyed, not gone.
    expect(await names()).toEqual(before);
    await expect(section(page, "Namespace").locator("li")).toHaveCount(3);
    await expect(option(page, "team-a")).toHaveClass(/zero/);
    // Its own section still counts as if nothing in it were chosen.
    await expect(section(page, "In Crossplane").locator(".cat").filter({ hasText: "Managed resources" })).toContainText("22");
    await section(page, "In Crossplane").getByRole("button", { name: "clear" }).click();
    await expect(total(page)).toHaveText("54");
  });

  test("values of one section add up, sections narrow each other", async ({ page }) => {
    await page.goto("/resources");
    await option(page, "team-a").click();
    await expect(total(page)).toHaveText("8");
    await option(page, "team-b").click();
    expect(q(page)).toBe("ns:team-a ns:team-b");
    await expect(total(page)).toHaveText("15");
    await option(page, "Composite resources").click();
    await expect(total(page)).toHaveText("4");
  });

  test("a kind and a category replace each other", async ({ page }) => {
    await page.goto("/resources");
    const composites = section(page, "In Crossplane").locator("li").filter({ hasText: "Composite resources" }).first();
    await composites.locator(".twisty").click();
    await composites.locator("ul.kinds button", { hasText: "XDatabase" }).click();
    expect(q(page)).toBe("kind:XDatabase.platform.example.org");
    await expect(total(page)).toHaveText("9");
    // Opened by its arrow, it stays open when something in it is chosen.
    await expect(composites.locator("ul.kinds")).toBeVisible();
    await option(page, "Managed resources").click();
    expect(q(page)).toBe("category:managed");
  });

  test("kinds of one name in two groups are two kinds", async ({ page }) => {
    await page.goto("/resources");
    const managed = section(page, "In Crossplane").locator("li").filter({ hasText: "Managed resources" }).first();
    await managed.locator(".twisty").click();
    const buckets = managed.locator("ul.kinds button", { hasText: "Bucket" });
    await expect(buckets).toHaveCount(2);
    await expect(buckets.nth(0)).toContainText("s3.aws.m.example.org");
    await buckets.filter({ hasText: "storage.gcp" }).click();
    expect(q(page)).toBe("kind:Bucket.storage.gcp.m.example.org");
    await expect(total(page)).toHaveText("1");
    // The bare kind still means both.
    await page.goto("/resources?q=kind:Bucket");
    await expect(total(page)).toHaveText("14");
  });

  test("a provider config that does not exist is listed as not found", async ({ page }) => {
    await page.goto("/resources?q=category:managed");
    const configs = section(page, "Provider config");
    await configs.locator("h3 .fold").click();
    await expect(configs.locator("li")).toHaveCount(2);
    await expect(configs.locator("li").filter({ hasText: "not found" })).toContainText("1");
    await expect(configs.locator("li").filter({ hasText: "aws.m.example.org" })).toContainText("21");
  });

  test("composites can be cut by the revision they are on", async ({ page }) => {
    await page.goto("/resources?q=composition:xdatabase-aws");
    const revisions = section(page, "Composition revision");
    await revisions.locator("h3 .fold").click();
    // Every revision composites are on, in the whole cluster; the one of
    // another composition is greyed, since nothing here is on it.
    await expect(revisions.locator("li")).toHaveCount(4);
    await expect(option(page, "xdatabase-gcp-rev1")).toHaveClass(/zero/);
    await option(page, "xdatabase-aws-rev1").click();
    expect(q(page)).toBe("composition:xdatabase-aws revision:xdatabase-aws-rev1");
    await expect(total(page)).toHaveText("2");
    // The other revisions are still there to switch to.
    await expect(revisions.locator("li")).toHaveCount(4);
    await expect(option(page, "xdatabase-aws-rev2")).not.toHaveClass(/zero/);
  });

  test("the filter offers keys, then values with counts", async ({ page }) => {
    await page.goto("/resources");
    const input = page.getByRole("textbox", { name: "Filter resources" });
    await input.fill("nam");
    const offered = page.locator(".suggest [role=option]");
    await expect(offered).toHaveCount(2);
    await expect(offered.nth(0)).toContainText("name:");
    await expect(offered.nth(1)).toContainText("namespace:");
    await expect(offered.nth(1)).toContainText("or ns:");
    await input.press("ArrowDown");
    await input.press("ArrowDown");
    await input.press("Tab");
    await expect(input).toHaveValue("namespace:");
    await expect(offered.first()).toContainText("team-c");
    await expect(offered.first()).toContainText("16");
    await input.pressSequentially("team-");
    await expect(offered).toHaveCount(3);
    await input.pressSequentially("a");
    // Typed in full there is nothing left to suggest, and Enter applies it.
    await expect(offered).toHaveCount(0);
    await input.press("Enter");
    expect(q(page)).toBe("namespace:team-a");
    await expect(total(page)).toHaveText("8");
    await expect(option(page, "team-a")).toHaveClass(/on/);
  });

  test("a bare word looks in names, and / reaches the filter", async ({ page }) => {
    await page.goto("/resources");
    await page.locator("body").press("/");
    const input = page.getByRole("textbox", { name: "Filter resources" });
    await expect(input).toBeFocused();
    await input.fill("billing");
    await input.press("Enter");
    await expect(total(page)).toHaveText("4");
    for (const name of await rows(page).locator("td.name").allInnerTexts()) expect(name).toContain("billing");
  });

  test("one click from everything to what is not ready", async ({ page }) => {
    await page.goto("/resources");
    await page.locator(".strip .seg").getByRole("button", { name: "Not ready" }).click();
    expect(q(page)).toBe("state:unhealthy state:unknown");
    await expect(total(page)).toHaveText("9");
    await expect(page.locator(".strip .seg button.on")).toHaveText("Not ready");
    // The same filter built in the sidebar, in the other order, is the same filter.
    await page.goto("/resources");
    await option(page, "unknown").click();
    await option(page, "unhealthy").click();
    await expect(page.locator(".strip .seg button.on")).toHaveText("Not ready");
  });

  test("a row leads to its object, and back returns to the same place", async ({ page }) => {
    await page.goto("/resources");
    const last = rows(page).last();
    await last.scrollIntoViewIfNeeded();
    const name = await last.locator("td.name").innerText();
    const y = await page.evaluate(() => scrollY);
    expect(y).toBeGreaterThan(200);
    await last.locator("td").nth(2).click(); // anywhere on the row, not only the name
    await expect(page).toHaveURL(/\/o\//);
    await expect(page.locator(".hero h2")).toContainText(name);
    expect(await page.evaluate(() => scrollY)).toBe(0);
    await page.goBack();
    await expect(rows(page)).toHaveCount(54);
    await expect.poll(() => page.evaluate(() => scrollY)).toBe(y);
  });

  test("orders by how long ago something changed, and back", async ({ page }) => {
    await page.goto("/resources?q=category:managed");
    const since = page.locator("main .t thead th").filter({ hasText: "Since" });
    const first = rows(page).first().locator("td.name");
    await expect(since).toHaveAttribute("aria-sort", "none");
    await expect(first).toHaveText("billing-access"); // by namespace and name
    await since.getByRole("button").click();
    await expect(page).toHaveURL(/sort=since/);
    await expect(since).toHaveAttribute("aria-sort", "ascending");
    await expect(first).toHaveText("staging-data"); // synced minutes ago
    await since.getByRole("button").click();
    await expect(page).toHaveURL(/sort=-since/);
    await expect(first).toHaveText("staging-frozen"); // ready, and paused, for days
    await since.getByRole("button").click();
    await expect(page).not.toHaveURL(/sort=/);
    await expect(first).toHaveText("billing-access");
    // The filter is kept through all of it, and the order is in the address.
    expect(q(page)).toBe("category:managed");
    await page.goto("/resources?sort=-age&q=category:composite");
    await expect(page.getByRole("columnheader", { name: "Age", exact: true })).toHaveAttribute("aria-sort", "descending");
    await expect(first).toHaveText("reports"); // the oldest composite
  });

  test("filters by how long ago something changed", async ({ page }) => {
    await page.goto("/resources");
    const input = page.getByRole("textbox", { name: "Filter resources" });
    await input.fill("since:");
    await expect(page.locator(".suggest [role=option]").first()).toContainText("<15m");
    await input.fill("since:<1h");
    await input.press("Enter");
    await expect(total(page)).toHaveText("1");
    await expect(rows(page).first().locator("td.name")).toHaveText("staging-data");
    await input.fill("category:managed since:>2d");
    await input.press("Enter");
    await expect(total(page)).toHaveText("1");
    await expect(rows(page).first().locator("td.name")).toHaveText("staging-frozen");
  });

  test("fits a laptop", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto("/resources?q=state:unhealthy");
    await expect(rows(page)).not.toHaveCount(0);
    await expectNoOverflow(page);
  });
});

// The server answers a filter it cannot read with a 400, which the browser
// logs; that is the one error this page is expected to cause.
test.describe("resources, with a bad filter", () => {
  test.use({ allowErrors: true });

  test("a filter that cannot be read says so and can be cleared", async ({ page }) => {
    await page.goto("/resources?q=owner:me");
    await expect(page.getByRole("alert")).toContainText('unknown filter "owner"');
    await expect(page.getByText("Loading")).toHaveCount(0);
    await expect(page.locator(".facets section")).not.toHaveCount(0);
    await page.getByRole("button", { name: "Clear the filter" }).click();
    await expect(total(page)).toHaveText("54");
    await expect(page.getByRole("alert")).toHaveCount(0);
  });
});
