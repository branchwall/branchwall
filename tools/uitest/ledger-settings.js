#!/usr/bin/env node
"use strict";
// Browser check of the settings page's Display → Scene section for the Ledger style:
// picking it shows its theme and the four directions, saving stores style, theme and
// direction, a reload shows them again, and going back to another style hides both.
// Run by TestSettingsLedgerUI (pkg/server) when BW_UI_TEST=1; it starts the server.
//
//   NODE_PATH=<dir with playwright-core> node tools/uitest/ledger-settings.js \
//     --base http://127.0.0.1:18612 --chrome <chrome> --password <pw> [--shots <dir>]

const { chromium } = require("playwright-core");
const args = process.argv.slice(2);
const opt = n => { const i = args.indexOf("--" + n); return i >= 0 ? args[i + 1] : ""; };
const BASE = opt("base"), CHROME = opt("chrome"), PASSWORD = opt("password"), SHOTS = opt("shots");

function check(cond, msg) { if (!cond) throw new Error("check failed: " + msg); }

(async () => {
  const browser = await chromium.launch({ executablePath: CHROME, args: ["--no-sandbox"] });
  const page = await browser.newPage({ viewport: { width: 1200, height: 900 } });
  const errors = [];
  page.on("pageerror", e => errors.push(String(e)));
  const display = () => page.evaluate(async () => (await fetch("/admin/api/display", { cache: "no-store" })).json());
  const visible = sel => page.isVisible(sel);
  const ledgerRadio = 'input[name="style"][value="ledger"]';
  try {
    await page.goto(BASE + "/settings/");
    await page.fill("#password", PASSWORD);
    await page.click("#signin-btn");
    await page.waitForSelector("#tabs:not([hidden])");

    await page.goto(BASE + "/settings/#display/scene");
    await page.waitForSelector(".style-opt img.smooth", { state: "visible" });
    // Ledger by default (nothing saved yet), with its theme and directions.
    check(await page.isChecked(ledgerRadio), "ledger by default");
    check(await visible("#theme-field"), "theme shows for the default ledger");
    check(await visible("#direction-field"), "direction shows for the default ledger");
    check(await page.isDisabled("#display-save"), "clean with the default");
    check(await page.evaluate(() => { const i = document.querySelector(".style-opt img.smooth"); return i.complete && i.naturalWidth === 384; }), "Ledger's preview image loads");

    // Pipes: no theme, and no directions without a pack that draws its own lines.
    await page.click('.style-opt:has(input[name="style"][value="pipes"])');
    check(!(await visible("#theme-field")), "theme hidden for pipes");
    check(!(await visible("#direction-field")), "direction hidden without a lines pack");

    // Ledger again: the theme and the four directions show.
    await page.click(".style-opt:has(" + ledgerRadio + ")");
    check(await page.isChecked(ledgerRadio), "ledger picked");
    check(await visible("#theme-field"), "theme shows for ledger");
    check(await visible("#direction-field"), "direction shows for ledger");
    const dirs = await page.evaluate(() => [...document.querySelectorAll("#direction option")].map(o => o.value));
    check(JSON.stringify(dirs) === JSON.stringify(["", "up", "down", "left"]), "ledger's directions: " + JSON.stringify(dirs));
    await page.selectOption("#theme", "light");
    await page.selectOption("#direction", "up");
    check(!(await page.isDisabled("#display-save")), "dirty after a change");
    if (SHOTS) await page.screenshot({ path: SHOTS + "/settings-ledger-1-picked.png", fullPage: true });
    await page.click("#display-save");
    await page.waitForFunction(() => document.querySelector("#display-dirty").hidden);
    let d = await display();
    check(d.style === "ledger" && d.theme === "light" && d.direction === "up", "saved: " + JSON.stringify({ style: d.style, theme: d.theme, direction: d.direction }));

    // Reload: the form shows what was saved and is clean.
    await page.reload();
    await page.waitForSelector(".style-opt img.smooth", { state: "visible" });
    await page.waitForFunction(sel => document.querySelector(sel).checked, ledgerRadio);
    check(await page.inputValue("#theme") === "light" && await page.inputValue("#direction") === "up", "theme and direction after reload");
    check(await visible("#theme-field") && await visible("#direction-field"), "fields shown after reload");
    check(await page.isDisabled("#display-save"), "clean after reload");

    // The bundled font is served (from 'self', no key needed for it).
    const font = await page.evaluate(async () => { const r = await fetch("/tv/fonts/inter-ledger.woff2"); return [r.status, r.headers.get("content-type")]; });
    check(font[0] === 200 && font[1] === "font/woff2", "font: " + font.join(" "));

    // Back to Railway: theme and direction hide; the direction goes (no pack offers one).
    await page.click('.style-opt:has(input[name="style"][value="rail"])');
    check(!(await visible("#theme-field")) && !(await visible("#direction-field")), "fields hidden for rail");
    await page.click("#display-save");
    await page.waitForFunction(() => document.querySelector("#display-dirty").hidden);
    d = await display();
    check(d.style === "rail" && !d.direction, "saved rail: " + JSON.stringify({ style: d.style, direction: d.direction }));
    check(!errors.length, "page errors: " + errors.join("; "));
    console.log("ledger settings: ok");
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
