import { expect, test } from "./helpers";

// UIDs in the fixture are "uid-" and the name, with the namespace before
// the name for a namespaced object.
const at = (uid: string, tab = "") => `/o/${uid}${tab ? `?tab=${tab}` : ""}`;

test.describe("a composite resource", () => {
  test("says how it is doing and what it is made of", async ({ page }) => {
    await page.goto(at("uid-team-a-billing"));
    await expect(page.locator(".hero h2")).toHaveText("XDatabase team-a/billing");
    await expect(page.locator(".hero .aside .st")).toHaveText("unhealthy");
    await expect(page.locator(".hero .composed")).toContainText("3 not ready of 3");
    await expect(page.locator(".crumbs")).toHaveText(/Resources\s*\/\s*XDatabase billing/);
    const related = page.locator(".kv");
    await expect(related).toContainText("xdatabases.platform.example.org");
    await expect(related).toContainText("xdatabase-aws");
  });

  test("goes straight to the first resource that is failing", async ({ page }) => {
    await page.goto(at("uid-team-a-billing"));
    await page.getByRole("button", { name: "Show the first one" }).click();
    await expect(page.locator(".canvas .t tr.sel")).toContainText("billing-data");
    const panel = page.locator(".inspect");
    await expect(panel).toContainText("Bucket");
    await expect(panel).toContainText("AccessDenied");
    await panel.getByRole("button", { name: "Open" }).click();
    await expect(page.locator(".hero h2")).toHaveText("Bucket team-a/billing-data");
  });

  test("says why it is not ready, one line per cause", async ({ page }) => {
    await page.goto(at("uid-team-a-billing"));
    const why = page.locator("section").filter({ has: page.locator("h3", { hasText: "Why it is not ready" }) });
    const causes = why.locator(".causes li");
    await expect(causes).toHaveCount(2);
    // Two buckets are denied for the same reason; their request IDs differ.
    await expect(causes.nth(0)).toContainText("2 ×");
    await expect(causes.nth(0)).toContainText("not authorized to perform: s3:CreateBucket");
    await expect(causes.nth(0)).not.toContainText("IJ95552FJSH8ET8D");
    await expect(causes.nth(0)).toContainText("first: Bucket billing-data");
    // The role only says it is not ready: it waits on the buckets.
    await expect(causes.nth(1)).toContainText("1 ×");
    await expect(causes.nth(1)).toContainText("gives no reason");
    await causes.nth(0).getByRole("button", { name: "Show" }).click();
    await expect(page.locator(".canvas .t tr.sel")).toContainText("billing-data");
    await expect(page.locator(".inspect")).toContainText("AccessDenied");
    await causes.nth(0).getByRole("link", { name: "Everywhere" }).click();
    await expect(page.locator(".strip .big")).toHaveText("2");
  });

  test("a cause it shares with nothing else is still a cause", async ({ page }) => {
    await page.goto(at("uid-team-b-search"));
    const causes = page.locator(".causes li");
    await expect(causes).toHaveCount(1);
    await expect(causes).toContainText("Quota exceeded");
  });

  test("the graph steps through what is not ready, and zooms", async ({ page }) => {
    await page.goto(at("uid-team-a-billing"));
    const next = page.getByRole("button", { name: /Next not ready/ });
    await expect(next).toContainText("3");
    await next.click();
    await expect(next).toContainText("1 of 3");
    await expect(page.locator(".inspect")).toContainText("billing-");
    await expect(page.locator(".viewport .node")).toHaveCount(4);
    const pct = page.locator(".vp-tools .pct");
    await expect(pct).toHaveText("100%");
    await page.getByRole("button", { name: "Zoom in" }).click();
    await expect(pct).toHaveText("125%");
    await page.locator(".viewport").focus();
    await page.keyboard.press("1");
    await expect(pct).toHaveText("100%");
    // A node is chosen by clicking it.
    await page.locator(".viewport .node", { hasText: "billing-access" }).click();
    await expect(page.locator(".inspect")).toContainText("Role");
  });

  test("a healthy one says so", async ({ page }) => {
    await page.goto(at("uid-team-a-orders"));
    await expect(page.locator(".hero .aside .st")).toHaveText("healthy");
    await expect(page.locator(".hero .composed")).toContainText("all 3 ready");
    await expect(page.getByText("Why it is not ready")).toHaveCount(0);
    await expect(page.getByRole("button", { name: /Next not ready/ })).toHaveCount(0);
  });
});

test.describe("a managed resource", () => {
  test("shows why it fails, where it belongs and what it uses", async ({ page }) => {
    await page.goto(at("uid-team-a-billing-data"));
    await expect(page.locator(".crumbs")).toHaveText(/Resources\s*\/\s*XDatabase team-a\/billing\s*\/\s*Bucket billing-data/);
    await expect(page.locator(".hero .aside .st")).toHaveText("unhealthy");
    const conditions = page.locator(".summary section").first();
    await expect(conditions.locator("tr", { hasText: "Synced" }).first()).toContainText("False");
    await expect(conditions).toContainText("not authorized to perform: s3:CreateBucket");
    const related = page.locator(".kv");
    await expect(related).toContainText("provider-aws");
    await expect(related.getByRole("link", { name: /default/ })).toBeVisible();
    await page.getByRole("link", { name: "Every resource failing this way" }).click();
    // The two buckets denied for the same reason, whatever their request IDs.
    await expect(page.locator(".strip .big")).toHaveText("2");
  });

  test("its YAML is the live object, with what is noise left out", async ({ page }) => {
    await page.goto(at("uid-team-a-billing-data", "yaml"));
    const yaml = page.locator(".yaml pre");
    await expect(yaml).toContainText("kind: Bucket");
    await expect(yaml).toContainText("region: eu-west-1");
    await expect(yaml).toContainText("crossplane.io/external-name");
    await expect(page.locator(".yaml")).toContainText("kubectl get buckets.s3.aws.m.example.org billing-data -n team-a -o yaml");
  });

  test("its events are those of its own namespace", async ({ page }) => {
    await page.goto(at("uid-team-a-billing-data", "events"));
    const events = page.locator(".tabs ~ .tw tbody tr");
    await expect(events).toHaveCount(2);
    await expect(events.filter({ hasText: "CannotCreateExternalResource" })).toContainText("41");
    await expect(events.filter({ hasText: "CannotCreateExternalResource" })).toContainText("Warning");
  });

  test("a config that does not exist is said to be not found", async ({ page }) => {
    await page.goto(at("uid-team-b-search-index"));
    await expect(page.locator(".kv")).toContainText("default");
    await expect(page.locator(".kv")).toContainText("(not found)");
  });

  test("paused and being deleted are said in words", async ({ page }) => {
    await page.goto(at("uid-team-c-staging-frozen"));
    await expect(page.locator(".banner")).toContainText("Paused.");
    // Synced is False because it is paused, which is not a failure.
    await expect(page.locator(".hero .aside .st")).toContainText("healthy");
    await page.goto(at("uid-team-c-staging-old"));
    await expect(page.locator(".banner")).toContainText("Being deleted.");
    await expect(page.locator(".banner")).toContainText("finalizer.managedresource.crossplane.io");
  });

  test("one still being created is not ready, and not failing", async ({ page }) => {
    await page.goto(at("uid-team-c-staging-data"));
    await expect(page.locator(".hero .aside .st")).toHaveText("unknown");
  });
});

test.describe("Crossplane's own objects", () => {
  test("a composition opens on its pipeline, and a missing function is marked", async ({ page }) => {
    await page.goto(at("uid-xdatabase-gcp"));
    await expect(page.locator(".tabs button.on")).toHaveText("Pipeline");
    const steps = page.locator(".pipeline li");
    await expect(steps).toHaveCount(2);
    await expect(steps.nth(0)).toContainText("render");
    await expect(steps.nth(0).getByRole("link", { name: /function-go-templating/ })).toBeVisible();
    await expect(steps.nth(1)).toHaveClass(/broken/);
    await expect(steps.nth(1)).toContainText("function-auto-redy, which is not installed");
    await expect(page.locator(".pipeline > p")).toContainText("One calls a function that is missing or not healthy");
    await steps.nth(0).locator("summary").click();
    await expect(steps.nth(0).locator("pre")).toContainText("kind: GoTemplate");
  });

  test("a composition says which revision its composites are on", async ({ page }) => {
    await page.goto(at("uid-xdatabase-aws"));
    const row = (label: string) => page.locator(".kv dt", { hasText: label }).locator("xpath=following-sibling::dd[1]");
    await expect(row("Composites rendered from it")).toContainText("8");
    // Five have moved to the new revision; two have not, one of them failing;
    // one names a revision that was removed.
    await expect(row("On xdatabase-aws-rev2, the current revision")).toContainText("5");
    await expect(row("On xdatabase-aws-rev1, an older revision")).toContainText("2");
    await expect(row("On xdatabase-aws-rev1, an older revision")).toContainText("1 not ready");
    await expect(row("On xdatabase-aws-rev0, a revision that no longer exists")).toContainText("1");
    await row("On xdatabase-aws-rev1, an older revision").getByRole("link").first().click();
    await expect(page.locator(".strip .big")).toHaveText("2");
  });

  test("a composite says whether it is on the current revision, and whether it will move", async ({ page }) => {
    await page.goto(at("uid-team-a-orders"));
    await expect(page.locator(".kv")).toContainText("the current one");
    await page.goto(at("uid-team-a-billing"));
    await expect(page.locator(".kv")).toContainText("not the current one, xdatabase-aws-rev2");
    await page.goto(at("uid-team-b-reports"));
    await expect(page.locator(".kv")).toContainText("it stays until it is moved by hand");
    await expect(page.locator(".hero .facts")).toContainText("Manual");
  });

  test("a healthy pipeline says so", async ({ page }) => {
    await page.goto(at("uid-xdatabase-aws"));
    await expect(page.locator(".pipeline > p")).toContainText("Every function they call is installed and healthy");
    await expect(page.locator(".pipeline li.broken")).toHaveCount(0);
  });

  test("each kind is judged by its own conditions", async ({ page }) => {
    const state = page.locator(".hero .aside .st");
    // An old revision is switched off on purpose.
    await page.goto(at("uid-provider-aws-000old"));
    await expect(state).toHaveText("inactive");
    // The active revision reports RevisionHealthy and RuntimeHealthy, not Ready.
    await page.goto(at("uid-provider-aws-abc123"));
    await expect(state).toHaveText("healthy");
    await page.goto(at("uid-provider-gcp-def456"));
    await expect(state).toHaveText("unhealthy");
    // The Lock reports Resolved.
    await page.goto(at("uid-lock"));
    await expect(state).toHaveText("healthy");
    // A definition nobody activated is Established=False on purpose.
    await page.goto(at("uid-objects.s3.aws.m.example.org"));
    await expect(state).toHaveText("inactive");
  });

  test("a provider config counts the resources that use it", async ({ page }) => {
    await page.goto(at("uid-default"));
    const users = page.locator(".kv").locator("dt", { hasText: "Managed resources using this config" }).locator("xpath=following-sibling::dd[1]");
    await expect(users).toContainText("21");
  });

  test("a usage is shown from both ends", async ({ page }) => {
    await page.goto(at("uid-team-a-orders-data"));
    await expect(page.locator(".kv")).toContainText("the orders database still reads from it");
  });
});

// Asking for an object that is not there is answered with a 404, which the
// browser logs.
test.describe("an object that is gone", () => {
  test.use({ allowErrors: true });

  test("says so", async ({ page }) => {
    await page.goto(at("uid-does-not-exist"));
    await expect(page.locator(".error")).toContainText("no such object");
  });
});
