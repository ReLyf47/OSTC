"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const path = require("node:path");
const {chromium} = require("playwright-core");

const source = "D:\\SilverPalaceGamesGlobal\\Silver Palace\\SilverPalace\\Saved\\" +
  "PersistentDownloadDir\\Paks\\Normal-1.0.0.1-017\\pakchunk42-Windows.zip";
const destination = "E:\\Backups\\Games\\Silver Palace\\Previous versions\\Weekly snapshots\\" +
  "After update\\Local game data\\Recovered files\\Archive";
const mib = 1024 ** 2;

async function checkLayout(page, controls) {
  const layout = await page.evaluate(async controls => {
    await document.fonts.ready;
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    const failures = [];
    const selectors = ["html", "body", "main", "#live", "#plot", ".controls", "#status",
      "#active", "#rate", "#target", "#counts", "#totalBar", "#toggle", "#volume", ...controls];
    for (const selector of selectors) {
      const el = document.querySelector(selector);
      const box = el.getBoundingClientRect();
      if (!box.width || !box.height || box.left < 0 || box.top < 0 ||
          box.right > innerWidth || box.bottom > innerHeight) {
        failures.push(selector + " outside window: " + JSON.stringify(box));
      }
      // Check contents too, since hiding overflow alone could clip the buttons.
      if (el.scrollWidth > el.clientWidth || el.scrollHeight > el.clientHeight) {
        failures.push(selector + " overflow: " + (el.scrollWidth - el.clientWidth) +
          "px across, " + (el.scrollHeight - el.clientHeight) + "px down");
      }
    }
    for (const [left, right] of [["#active", "#rate"], ["#target", "#counts"]]) {
      if (document.querySelector(left).getBoundingClientRect().right >
          document.querySelector(right).getBoundingClientRect().left) failures.push(left + " overlaps " + right);
    }
    return failures;
  }, controls);
  assert.deepEqual(layout, [], JSON.stringify(page.viewportSize()) + " " + layout.join("\n"));
  for (const [id, full] of [["active", source], ["target", destination]]) {
    const el = page.locator("#" + id);
    assert.equal(await el.getAttribute("title"), full);
    assert.equal(await el.getAttribute("aria-label"), full);
    const displayed = await el.textContent();
    assert.ok(displayed.includes("…") && displayed.endsWith(path.win32.basename(full)), displayed);
  }
}

test("long transfer paths fit during scanning, inspection and the close countdown", async t => {
  const channel = process.env.OSTC_LAYOUT_CHANNEL || (process.platform === "win32" ? "msedge" : "chrome");
  const browser = await chromium.launch({channel, headless: true});
  t.after(() => browser.close());
  const page = await browser.newPage({viewport: {width: 724, height: 256}, colorScheme: "dark"});
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));

  // Serve only the real embedded assets and synthetic transfer state. No disk transfer or listener.
  const init = {windows: true, version: "test", sources: [source], destination, move: true, options: {}};
  const rows = Array.from({length: 40}, () => ({Source: source, Destination: destination, Size: mib, Result: "copied"}));
  const state = {current: source, scanning: true, files: 12345, renamed: 0, failed: 0, skipped: 0,
    total: 34202 * mib, bytes: 25600 * mib, elapsed: 60, currentSize: 5120 * mib, currentBytes: 0,
    written: rows.length, workers: 8};
  const origin = "http://127.0.0.1:32123";
  await page.route("**/*", route => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    if (url.pathname === "/api") {
      const {action} = route.request().postDataJSON();
      if (action === "status" && !state.done) {
        const i = state.files++;
        const delta = (98 + Math.round(45 * Math.sin(i * 0.89) + 39 * Math.sin(i * 2.3))) * mib;
        state.elapsed += 0.25;
        state.bytes += delta;
        state.currentBytes += delta;
        state.processed = state.bytes;
      }
      const json = {init, status: state, rows, closed: true}[action];
      return json ? route.fulfill({json}) : route.abort();
    }
    const file = url.pathname === "/" ? "index.html" : path.basename(url.pathname);
    return route.fulfill({path: path.join(__dirname, "ui", file)});
  });

  await page.goto(origin + "/#test");
  await page.getByRole("heading", {name: "Scanning"}).waitFor();
  const active = ["#pause", "#stop"];
  await checkLayout(page, [...active, "#ring", "#verified"]);
  if (process.env.OSTC_LAYOUT_SCREENSHOT) {
    // Let the synthetic speed graph fill in for the optional preview only.
    while (state.files < 12385) await page.waitForResponse("**/api");
    await page.screenshot({path: process.env.OSTC_LAYOUT_SCREENSHOT});
  }
  for (const [width, height] of [[726, 276], [600, 204]]) {
    await page.setViewportSize({width, height});
    await checkLayout(page, active);
  }
  await page.locator("#toggle").click();
  await page.setViewportSize({width: 974, height: 650});
  await page.locator("#items tr").first().waitFor();
  await checkLayout(page, [...active, "nav", "footer"]);
  await page.locator("#toggle").click();
  await page.setViewportSize({width: 724, height: 256});
  state.scanning = false;
  await page.locator("#percent").getByText(/%/).waitFor();
  await checkLayout(page, [...active, "#eta", "#percent"]);
  state.bytes = state.processed = state.total;
  state.current = "";
  state.done = true;
  await page.locator("#stay").waitFor();
  await checkLayout(page, ["#stay", "#eta", "#percent", "#again", "#reset"]);
  assert.match(await page.locator("#eta").textContent(), /Closing in [1-5] s/);
  assert.deepEqual(errors, []);
});
