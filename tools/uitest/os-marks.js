#!/usr/bin/env node
"use strict";
// Browser check of display.os_marks, how the TV shows a session's operating system:
// the choice on the settings page (Display → Workers) is saved and shown again, and the TV
// page draws icons, words or nothing from the saved display, with ?os= and the quick
// settings winning over it. A display saved without the field draws the icons.
// Run by TestOSMarksUI (pkg/server) when BW_UI_TEST=1; it starts the server.
//
//   NODE_PATH=<dir with playwright-core> node tools/uitest/os-marks.js \
//     --base http://127.0.0.1:18613 --chrome <chrome> --password <pw> [--shots <dir>]

const { chromium } = require("playwright-core");
const fs = require("fs"), path = require("path");
const args = process.argv.slice(2);
const opt = n => { const i = args.indexOf("--" + n); return i >= 0 ? args[i + 1] : ""; };
const BASE = opt("base"), CHROME = opt("chrome"), PASSWORD = opt("password"), SHOTS = opt("shots");
const sample = JSON.parse(fs.readFileSync(path.join(__dirname, "../../web/tv/sample-state.json"), "utf8"));

function check(cond, msg) { if (!cond) throw new Error("check failed: " + msg); }

(async () => {
  const browser = await chromium.launch({ executablePath: CHROME, args: ["--no-sandbox"] });
  const page = await browser.newPage({ viewport: { width: 1280, height: 900 } });
  const errors = [];
  page.on("pageerror", e => errors.push(String(e)));
  const saved = () => page.evaluate(async () => (await fetch("/admin/api/display", { cache: "no-store" })).json());
  let display = {}; // what the TV page's state carries: the sample with the server's saved display
  await page.route("**/tv/__state.json*", r => r.fulfill({ contentType: "application/json", body: JSON.stringify(Object.assign({}, sample, { display })) }));
  // Every text and OS mark the TV page draws, wrapped as soon as common.js has loaded.
  // Ledger (ledger.js) has its own font and marks: it reports its text to __bwText, and
  // strokeRect draws nothing but its Windows mark.
  await page.addInitScript(() => document.addEventListener("load", e => {
    if (!e.target || !/\/tv\/common\.js$/.test(e.target.src || "")) return;
    const T0 = window.T, chip0 = window.osChip;
    window.__words = []; window.__chips = 0;
    window.T = function (s) { window.__words.push(String(s)); return T0.apply(this, arguments); };
    window.osChip = function (x) { const to = chip0.apply(this, arguments); if (to > x) window.__chips++; return to; };
    window.__bwText = s => { window.__words.push(String(s)); if (["linux", "win", "mac"].includes(s)) window.__chips++; };
    const P = CanvasRenderingContext2D.prototype, rect0 = P.strokeRect;
    P.strokeRect = function () { window.__chips++; return rect0.apply(this, arguments); };
  }, true));
  const tv = async q => {
    await page.goto(`${BASE}/tv/?state=__state.json&now=state&t=3.3&${q}`);
    await page.waitForFunction(() => window.BWTV && BWTV.zoomNow() > 0 && window.__words.includes("RECENT"));
    return drawn();
  };
  const drawn = async () => {
    const r = await page.evaluate(() => ({ words: ["linux", "win"].every(w => window.__words.includes(w)), chips: window.__chips }));
    return !r.chips ? "none" : r.words ? "text" : "icons";
  };
  const STYLES = ["rail", "pipes", "ledger", "ledger-left", "ledger-up", "ledger-down"];
  const openWorkers = async () => {
    await page.goto(BASE + "/settings/#display/workers");
    await page.waitForSelector("#os-marks", { state: "visible" });
    await page.waitForSelector("#workers-by-agent fieldset");
  };
  try {
    await page.goto(BASE + "/settings/");
    await page.fill("#password", PASSWORD);
    await page.click("#signin-btn");
    await page.waitForSelector("#tabs:not([hidden])");

    // The default: icons, nothing written into the display, nothing to save.
    await openWorkers();
    check(await page.inputValue("#os-marks") === "", "icons by default");
    check(await page.isDisabled("#display-save"), "nothing to save at first");
    display = await saved();
    check(!("os_marks" in display), "the default is left out: " + JSON.stringify(display));
    for (const style of STYLES) check(await tv("style=" + style) === "icons", style + ": a display without os_marks draws the icons");

    for (const v of ["text", "none"]) {
      await openWorkers();
      await page.selectOption("#os-marks", v);
      if (SHOTS) await page.locator("fieldset:has(#os-marks)").screenshot({ path: `${SHOTS}/settings-os-marks-${v}.png` });
      await page.click("#display-save");
      await page.waitForFunction(() => document.querySelector("#display-dirty").hidden);
      display = await saved();
      check(display.os_marks === v, "saved " + v + ": " + JSON.stringify(display));
      await page.reload();
      await page.waitForFunction(v => document.querySelector("#os-marks").value === v, v);
      check(await page.isDisabled("#display-save"), v + ": clean after reload");
      for (const style of STYLES) check(await tv("style=" + style) === v, style + ": saved " + v + " is drawn");
    }

    // The address wins over the saved "none"; a value it does not know is ignored.
    for (const style of ["rail", "ledger"]) {
      check(await tv(`style=${style}&os=icons`) === "icons" && await tv(`style=${style}&os=text`) === "text", style + ": ?os= wins over the display");
      check(await tv(`style=${style}&os=penguins`) === "none", style + ": an unknown ?os= is ignored");
    }
    // Ledger's guide and states sheet follow the choice too.
    for (const [v, line] of [["icons", "mark = where it runs (Linux, Windows, macOS)"], ["text", "linux / win / mac = where it runs"], ["none", ""]]) {
      check(await tv(`style=ledger&view=guide&os=${v}`) === v, "ledger's guide: " + v);
      const lines = await page.evaluate(() => window.__words.filter(w => / = where it runs/.test(w)));
      check(line ? lines.length > 0 && lines.every(l => l === line) : !lines.length, `ledger's guide, ${v}: ${lines[0]}`);
      await page.goto(`${BASE}/tv/?style=ledger&view=states&t=3.3&os=${v}`);
      await page.waitForFunction(() => window.__words && window.__words.includes("remote"));
      check(await drawn() === v, "ledger's states sheet: " + v);
      check(await page.evaluate(() => window.__words.includes("Windows")) === (v === "icons"), "ledger's states sheet, the key: " + v);
    }
    // The quick settings, applied without a reload.
    for (const style of ["rail", "ledger"]) {
      await page.mouse.move(100, 100);
      await tv("style=" + style);
      await page.mouse.move(200, 200);
      await page.click("#gear");
      check((await page.locator("#quick-os option").first().textContent()).includes("not shown"), style + ": the quick settings name the server's choice");
      await page.evaluate(() => { window.__words = []; window.__chips = 0; });
      await page.selectOption("#quick-os", "text");
      await page.waitForFunction(() => window.__chips > 0);
      check(await drawn() === "text", style + ": the quick settings win over the display");
      await page.evaluate(() => localStorage.removeItem("branchwall.tv.os"));
    }
    check(errors.length === 0, "page errors: " + errors.join("; "));
    console.log("os marks: ok");
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e.message); process.exit(1); });
