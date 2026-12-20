#!/usr/bin/env node
"use strict";
// Browser check of the settings page's views (Repos page) and of the TV page with
// ?view=. Run by TestSettingsViewsUI (pkg/server) when BW_UI_TEST=1; it starts the
// server with three repos, the views platform and mobile, and some sessions.
//
//   NODE_PATH=<dir with playwright-core> node tools/uitest/views.js \
//     --base http://127.0.0.1:18390 --chrome <chrome> --password <pw> [--shots <dir>]

const { chromium } = require("playwright-core");
const args = process.argv.slice(2);
const opt = n => { const i = args.indexOf("--" + n); return i >= 0 ? args[i + 1] : ""; };
const BASE = opt("base"), CHROME = opt("chrome"), PASSWORD = opt("password"), SHOTS = opt("shots");

function check(cond, msg) { if (!cond) throw new Error("check failed: " + msg); }
const sleep = ms => new Promise(r => setTimeout(r, ms));

(async () => {
  const browser = await chromium.launch({ executablePath: CHROME, args: ["--no-sandbox"] });
  const page = await browser.newPage({ viewport: { width: 1200, height: 900 } });
  const errors = [];
  page.on("pageerror", e => errors.push(String(e)));
  page.on("response", r => { if (r.status() >= 500) errors.push(`HTTP ${r.status()} ${r.url()}`); });
  // The page in both colour schemes (web/ui/branchwall.css: dark, or light by the system's choice).
  const shots = async name => {
    if (!SHOTS) return;
    for (const scheme of ["dark", "light"]) {
      await page.emulateMedia({ colorScheme: scheme });
      await page.screenshot({ path: `${SHOTS}/${name}-${scheme}.png`, fullPage: true });
      await page.locator("#views-card").screenshot({ path: `${SHOTS}/${name}-${scheme}-card.png` });
    }
    await page.emulateMedia({ colorScheme: "dark" });
  };
  try {
    await page.goto(BASE + "/settings/");
    await page.fill("#password", PASSWORD);
    await page.click("#signin-btn");
    await page.waitForSelector("#tabs:not([hidden])");

    // Repos page: the saved views, each with its repos ticked.
    await page.waitForSelector("#views-card:not([hidden]) .view-item");
    const names = await page.locator("#view-list input[type=text]").evaluateAll(es => es.map(e => e.value));
    check(JSON.stringify(names) === JSON.stringify(["mobile", "platform"]), "saved views: " + names);
    const ticked = await page.locator("#view-list .view-item").nth(1).locator("input[type=checkbox]:checked").evaluateAll(es => es.map(e => e.value));
    check(JSON.stringify(ticked) === JSON.stringify(["github.com/acme/app", "github.com/acme/infra"]), "platform's repos: " + ticked);
    check(await page.isDisabled("#views-save"), "save disabled before a change");
    await page.locator("#views-card").scrollIntoViewIfNeeded();
    await shots("views-1-settings");

    // A bad name is caught before saving.
    await page.click("#view-add");
    const fresh = page.locator("#view-list .view-item").last();
    await fresh.locator("input[type=text]").fill("All");
    check((await fresh.locator(".error").innerText()).includes("reserved"), "reserved name error");
    await fresh.locator("input[type=text]").fill("web--team");
    check((await fresh.locator(".error").innerText()).includes("single dashes"), "double dash error");
    // New view "web" with the app; rename mobile to phones; delete platform.
    await fresh.locator("input[type=text]").fill("web");
    check(await fresh.locator(".error").isHidden(), "good name clears the error");
    await fresh.locator('input[value="github.com/acme/app"]').check();
    await page.locator("#view-list .view-item").first().locator("input[type=text]").fill("phones");
    page.once("dialog", d => d.accept());
    await page.locator("#view-list .view-item").nth(1).getByRole("button", { name: /Delete view/ }).click();
    await page.click("#confirm-ok");
    check(!(await page.isDisabled("#views-save")), "save enabled after changes");
    await shots("views-2-editing");
    const put = page.waitForResponse(r => r.url().endsWith("/admin/api/views") && r.request().method() === "PUT");
    await page.click("#views-save");
    const sent = JSON.parse((await put).request().postData());
    check(JSON.stringify(sent.renamed) === JSON.stringify({ mobile: "phones" }), "rename sent: " + JSON.stringify(sent.renamed));
    await page.waitForFunction(() => document.querySelector("#views-dirty").hidden);

    await page.reload();
    await page.waitForSelector("#views-card:not([hidden]) .view-item");
    const after = await page.locator("#view-list input[type=text]").evaluateAll(es => es.map(e => e.value));
    check(JSON.stringify(after) === JSON.stringify(["phones", "web"]), "views after saving: " + after);
    const href = await page.locator("#view-list .view-item").nth(1).getByRole("link", { name: "Open TV" }).getAttribute("href");
    check(href === "../tv/?view=web", "open link: " + href);

    // Phone width: the views still fit.
    await page.setViewportSize({ width: 390, height: 844 });
    await sleep(200);
    check(!(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1)), "no sideways scroll on a phone");
    if (SHOTS) {
      await page.locator("#views-card").scrollIntoViewIfNeeded();
      await page.screenshot({ path: SHOTS + "/views-3-phone.png" });
    }

    // The TV with ?view=web: its lanes only, the view's name in the header.
    const tv = await browser.newPage({ viewport: { width: 1280, height: 720 } });
    tv.on("pageerror", e => errors.push("tv: " + String(e)));
    const asked = [];
    tv.on("request", r => { if (/\/api\/v1\/(stream|state)/.test(r.url())) asked.push(r.url()); });
    for (const [q, shot] of [["view=web&style=rail", "views-4-tv-web.png"], ["style=rail", "views-5-tv-all.png"], ["view=gone&style=rail", "views-6-tv-unknown.png"]]) {
      await tv.goto(BASE + "/tv/?" + q);
      await sleep(2500);
      if (SHOTS) await tv.screenshot({ path: SHOTS + "/" + shot });
    }
    check(asked.some(u => u.endsWith("/api/v1/stream?view=web")) && asked.some(u => u.endsWith("/api/v1/stream?view=gone")), "TV asked for its view: " + asked.join(" "));
    const web = await (await fetch(BASE + "/api/v1/state?view=web")).json();
    check(web.view === "web" && web.repos.length === 1 && web.repos[0].id === "github.com/acme/app" && web.oddjobs.length === 0, "state of web: " + JSON.stringify(web.repos.map(r => r.id)));

    check(errors.length === 0, "page errors: " + errors.join("; "));
    console.log("ui ok");
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e.message || e); process.exit(1); });
