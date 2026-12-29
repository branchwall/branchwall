#!/usr/bin/env node
"use strict";
// Browser check of the settings page's agent update parts: the Updates page,
// the agent badges on People and the server update notice. Run by
// TestSettingsUpdatesUI (pkg/server) when BW_UI_TEST=1; it starts the server.
//
//   NODE_PATH=<dir with playwright-core> node tools/uitest/updates.js \
//     --base http://127.0.0.1:18610 --chrome <chrome> --password <pw> [--shots <dir>]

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
  try {
    await page.goto(BASE + "/settings/");
    await page.fill("#password", PASSWORD);
    await page.click("#signin-btn");
    await page.waitForSelector("#tabs:not([hidden])");

    // The embedder's links in the sidebar (Options.SettingsLinks): the safe one only.
    const links = await page.locator("#header-links a").evaluateAll(as => as.map(a => [a.textContent, a.getAttribute("href")]));
    check(JSON.stringify(links) === JSON.stringify([["Billing and account", BASE + "/account/"]]), "header links: " + JSON.stringify(links));

    // Server update notice, on every page.
    const notice = page.locator("#server-update");
    await notice.waitFor({ state: "visible" });
    const nt = await notice.innerText();
    check(nt.includes("Branchwall v9.1.0 is available (you run v1.0.0)"), "notice text: " + nt);
    check(await notice.locator("a").getAttribute("href") === "https://github.com/branchwall/branchwall/releases/tag/v9.1.0", "notice link");

    // Updates page: defaults, versions, then save notify + a pin.
    await page.click('a[data-tab="updates"]');
    await page.waitForSelector("#au-versions tbody tr");
    check(await page.isChecked('input[name=au-mode][value=auto]'), "auto is the default");
    check(await page.locator("#au-nodist").isHidden(), "no-dist warning hidden");
    const rows = await page.locator("#au-versions tbody tr").allInnerTexts();
    check(rows.length === 2 && rows[0].startsWith("v0.5.0") && rows[1].startsWith("v0.4.0"), "versions: " + JSON.stringify(rows));
    const pinOpts = await page.locator("#au-pin option").allInnerTexts();
    check(pinOpts[0] === "Newest release (now v0.5.0)" && pinOpts.includes("Pin to v0.4.0"), "pin options: " + pinOpts);
    if (SHOTS) await page.screenshot({ path: SHOTS + "/updates-1-default.png", fullPage: true });

    await page.check('input[name=au-mode][value=notify]');
    await page.selectOption("#au-pin", "v0.4.0");
    check((await page.innerText("#au-note")) === "Unsaved changes", "dirty note");
    await page.click("#au-save");
    await page.waitForFunction(() => document.querySelector("#au-note").textContent === "");
    await page.reload();
    await page.waitForSelector("#au-versions tbody tr");
    check(await page.isChecked('input[name=au-mode][value=notify]'), "notify saved");
    check(await page.inputValue("#au-pin") === "v0.4.0", "pin saved");
    if (SHOTS) await page.screenshot({ path: SHOTS + "/updates-2-pinned.png", fullPage: true });

    // People: version, build badge and update state per machine.
    await page.click('a[data-tab="people"]');
    await page.waitForSelector(".agent-cell .agent-ver");
    const cells = await page.locator(".agent-cell").allInnerTexts();
    const joined = cells.join(" | ").toLowerCase();
    check(joined.includes("v0.5.0") && joined.includes("official") && joined.includes("update available"), "laptop cell: " + joined);
    check(joined.includes("v0.4.0") && joined.includes("self-built") && joined.includes("current"), "desktop cell: " + joined);
    if (SHOTS) await page.screenshot({ path: SHOTS + "/updates-3-people.png", fullPage: true });

    // Phone width: the Updates page still fits (the sidebar is a menu there).
    await page.setViewportSize({ width: 390, height: 844 });
    await page.click("#side-box summary");
    await page.click('a[data-tab="updates"]');
    await page.waitForSelector("#au-versions tbody tr");
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
    check(!overflow, "no sideways scroll on a phone");
    if (SHOTS) await page.screenshot({ path: SHOTS + "/updates-4-phone.png", fullPage: true });

    check(errors.length === 0, "page errors: " + errors.join("; "));
    console.log("ui ok");
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e.message || e); process.exit(1); });
