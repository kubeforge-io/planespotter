// Takes the pictures in the README, of Planespotter running against the
// demo cluster the fake API server pretends to be. Run it with
// `make screenshots` after a change to how a page looks; it replaces
// docs/images/*.png.
import { spawn } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { chromium } from "@playwright/test";

const root = join(import.meta.dirname, "..");
const API = 18444, APP = 18082;
const app = `http://127.0.0.1:${APP}`;
const dir = mkdtempSync(join(tmpdir(), "planespotter-shots-"));
const kubeconfig = join(dir, "kubeconfig");
const procs = [];
const run = (cmd, args) => {
  const p = spawn(cmd, args, { cwd: root, stdio: ["ignore", "ignore", "inherit"] });
  procs.push(p);
};
const until = async (what, ok) => {
  for (let i = 0; i < 300; i++) {
    if (await ok().catch(() => false)) return;
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`${what} did not come up`);
};
const json = async (path) => (await fetch(app + path)).json();
const uidOf = async (q) => (await json(`/api/v1/objects?limit=1&q=${encodeURIComponent(q)}`)).rows[0].uid;

try {
  // Both are started as built programs: one started through `go run`
  // would outlive this script.
  run("bin/fakeapi", ["--cluster", "demo", "--port", String(API), "--kubeconfig-out", kubeconfig]);
  await until("the fake API server", async () => (await fetch(`http://127.0.0.1:${API}/readyz`)).ok);
  run("bin/planespotter", ["local", "--kubeconfig", kubeconfig, "--port", String(APP)]);
  await until("Planespotter", async () => (await json("/api/v1/status")).state === "ready");

  const browser = await chromium.launch({ executablePath: process.env.PW_CHROMIUM || undefined, args: ["--no-proxy-server"] });
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2, colorScheme: "light" });
  const shot = async (name) => {
    await page.waitForTimeout(400);
    await page.screenshot({ path: join(root, "docs/images", `${name}.png`) });
    console.log(`docs/images/${name}.png`);
  };

  await page.goto(app + "/");
  await page.waitForSelector(".tilemap .cell");
  await shot("overview");

  // Managed resources, worst first, with the filter offering namespaces.
  await page.goto(app + "/resources?sort=state&q=" + encodeURIComponent("category:managed"));
  await page.waitForSelector("main .t tbody tr");
  await page.getByRole("textbox", { name: "Filter resources" }).pressSequentially(" namespace:");
  await page.waitForSelector(".suggest [role=option]");
  await shot("filter");

  await page.goto(`${app}/o/${await uidOf("kind:XBucket ns:team-data state:unhealthy")}`);
  // A composite that is not ready: why, and its graph with the resource
  // that fails selected. The page is longer than the others, so is this one.
  await page.setViewportSize({ width: 1440, height: 1080 });
  await page.getByRole("button", { name: /^Next not ready/ }).click();
  await page.waitForSelector(".inspect");
  await page.evaluate(() => scrollTo(0, 0));
  await shot("composite");
  await page.setViewportSize({ width: 1440, height: 900 });

  await page.goto(`${app}/o/${await uidOf("kind:Composition name:xbucket-aws")}`);
  await page.waitForSelector(".pipeline li");
  await shot("pipeline");

  await browser.close();
} finally {
  for (const p of procs) p.kill();
  rmSync(dir, { recursive: true, force: true });
}
