#!/usr/bin/env node
"use strict";
// Browser check of the settings page's Display → Markers section: defaults, saving
// every kind of field, what PUT display stores, and the kinds a server does not offer
// (server.Limits.Markers) greyed out. Run by TestSettingsMarkersUI (pkg/server) when
// BW_UI_TEST=1; it starts the server.
//
//   NODE_PATH=<dir with playwright-core> node tools/uitest/markers.js \
//     --base http://127.0.0.1:18611 --chrome <chrome> --password <pw> [--shots <dir>]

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
  try {
    await page.goto(BASE + "/settings/");
    await page.fill("#password", PASSWORD);
    await page.click("#signin-btn");
    await page.waitForSelector("#tabs:not([hidden])");

    await page.goto(BASE + "/settings/#display/markers");
    await page.waitForSelector('#marker-kinds input[name="mk_review"]', { state: "visible" });
    // Defaults: every kind on, the menus on their defaults, nothing to save.
    for (const k of ["review", "draft", "conflict", "blocked", "stale", "labels", "milestone", "release", "wip"])
      check(await page.isChecked(`input[name="mk_${k}"]`), k + " on by default");
    check(await page.inputValue("#mk-max") === "0" && await page.inputValue("#mk-stale") === "0" && await page.inputValue("#mk-wip") === "0", "menu defaults");
    check(await page.isDisabled("#display-save"), "nothing to save at first");
    // This server offers only some kinds (the Go test sets Limits.Markers).
    check(await page.isVisible("#markers-limited"), "the limited note shows");
    check(await page.isDisabled('input[name="mk_wip"]') && await page.isDisabled('input[name="mk_conflict"]'), "kinds not offered are disabled");
    check(!(await page.isDisabled('input[name="mk_labels"]')), "offered kinds stay enabled");
    if (SHOTS) await page.screenshot({ path: SHOTS + "/settings-markers-1-default.png", fullPage: true });

    // Change one of each field and save.
    await page.click('label[data-kind="draft"] .track');
    await page.fill("#mk-show", "priority:*\nrelease-blocker\n");
    await page.fill("#mk-hide", "dependencies");
    await page.fill("#mk-blocking", "blocked\nwaiting-on-*");
    await page.selectOption("#mk-max", "3");
    await page.selectOption("#mk-milestone", "next");
    await page.selectOption("#mk-stale", "7");
    await page.selectOption("#mk-wip", "5");
    check(!(await page.isDisabled("#display-save")), "dirty after a change");
    await page.click("#display-save");
    await page.waitForFunction(() => document.querySelector("#display-dirty").hidden);
    const d = await display();
    const want = { off: ["draft"], labels: ["priority:*", "release-blocker"], hide_labels: ["dependencies"], max_labels: 3, blocked_labels: ["blocked", "waiting-on-*"], milestone: "next", stale_days: 7, wip_limit: 5 };
    check(JSON.stringify(d.markers) === JSON.stringify(want), "saved markers: " + JSON.stringify(d.markers));

    // Reload: the form shows what was saved and is clean.
    await page.reload();
    await page.waitForSelector('#marker-kinds input[name="mk_review"]', { state: "visible" });
    await page.waitForFunction(() => document.querySelector("#mk-show").value !== "");
    check(!(await page.isChecked('input[name="mk_draft"]')), "draft off after reload");
    check(await page.inputValue("#mk-show") === "priority:*\nrelease-blocker", "include list after reload");
    check(await page.inputValue("#mk-wip") === "5" && await page.inputValue("#mk-milestone") === "next", "menus after reload");
    check(await page.isDisabled("#display-save"), "clean after reload");
    if (SHOTS) await page.screenshot({ path: SHOTS + "/settings-markers-2-saved.png", fullPage: true });

    // Back to the defaults: markers leaves the display settings altogether.
    await page.click('label[data-kind="draft"] .track');
    for (const id of ["#mk-show", "#mk-hide", "#mk-blocking"]) await page.fill(id, "");
    for (const id of ["#mk-max", "#mk-stale", "#mk-wip"]) await page.selectOption(id, "0");
    await page.selectOption("#mk-milestone", "");
    await page.click("#display-save");
    await page.waitForFunction(() => document.querySelector("#display-dirty").hidden);
    check((await display()).markers === undefined, "defaults store no markers");

    // A value set through the API that the menus lack gets its own entry.
    await page.evaluate(async () => {
      const d = await (await fetch("/admin/api/display", { cache: "no-store" })).json();
      d.markers = { stale_days: 21, wip_limit: 12 };
      const r = await fetch("/admin/api/display", { method: "PUT", headers: { "Content-Type": "application/json", "X-Branchwall": "1" }, body: JSON.stringify(d) });
      if (!r.ok) throw new Error("PUT display " + r.status);
    });
    await page.reload();
    await page.waitForSelector('#marker-kinds input[name="mk_review"]', { state: "visible" });
    await page.waitForFunction(() => document.querySelector("#mk-stale").value === "21");
    check(await page.inputValue("#mk-wip") === "12", "API value kept in the menu");
    check(await page.isDisabled("#display-save"), "clean with API values");

    // Phone width: the section still fits.
    await page.setViewportSize({ width: 390, height: 844 });
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
    check(!overflow, "no sideways scroll on a phone");
    if (SHOTS) await page.screenshot({ path: SHOTS + "/settings-markers-3-phone.png", fullPage: true });

    check(errors.length === 0, "page errors: " + errors.join("; "));
    console.log("ui ok");
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e.message || e); process.exit(1); });
