#!/usr/bin/env node
"use strict";
// Browser check of the settings page's navigation: the sidebar, the breadcrumbs
// and the narrow layout. Run by TestSettingsNavUI (pkg/server) when BW_UI_TEST=1,
// against a server whose embedder adds the most links it may (Options.SettingsLinks).
//
//   NODE_PATH=<dir with playwright-core> node tools/uitest/nav.js \
//     --base http://127.0.0.1:18394 --chrome <chrome> --password <pw> [--shots <dir>]
//
// Every sidebar item opens its page or section and is the one marked current; the
// breadcrumbs follow; links straight to a page or section open it, unknown ones
// fall back; Back works; leaving unsaved changes can be refused; at each width the
// top bar is one row with the theme switch at its right edge and nothing scrolls
// sideways; on a phone the menu opens and closes by mouse and keyboard.

const { chromium } = require("playwright-core");
const args = process.argv.slice(2);
const opt = n => { const i = args.indexOf("--" + n); return i >= 0 ? args[i + 1] : ""; };
const BASE = opt("base"), CHROME = opt("chrome"), PASSWORD = opt("password"), SHOTS = opt("shots");

function check(cond, msg) { if (!cond) throw new Error("check failed: " + msg); }

const PAGES = ["repos", "people", "display", "packs", "privacy", "updates", "status"];
const SECTIONS = ["scene", "workers", "lanes", "markers", "screen", "animations"];

(async () => {
  const browser = await chromium.launch({ executablePath: CHROME, args: ["--no-sandbox"] });
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 } });
  await ctx.addInitScript(() => {
    window.__csp = [];
    document.addEventListener("securitypolicyviolation", e => window.__csp.push(`${e.violatedDirective} ${e.blockedURI}`));
  });
  const page = await ctx.newPage();
  const errors = [];
  page.on("pageerror", e => errors.push(String(e)));

  const state = () => page.evaluate(() => ({
    hash: location.hash,
    view: [...document.querySelectorAll(".view")].filter(v => !v.hidden).map(v => v.id.replace("view-", "")).join(),
    current: [...document.querySelectorAll('#tabs a[aria-current="page"]')].map(a => a.getAttribute("href")).join(),
    parent: [...document.querySelectorAll('#tabs a[aria-current="true"]')].map(a => a.getAttribute("href")).join(),
    crumbs: [...document.querySelectorAll("#crumbs li")].map(li => li.textContent).join(" / "),
    crumbNow: document.querySelector('#crumbs [aria-current="page"]').textContent,
    fields: [...new Set([...document.querySelectorAll("#display-form fieldset[data-sub]")].filter(f => !f.hidden).map(f => f.dataset.sub))].join(),
  }));
  // at waits for a page (and section) to be the open one, then checks every mark of it.
  const at = async (tab, sub, what) => {
    const href = sub ? `#${tab}/${sub}` : "#" + tab;
    await page.waitForFunction(h => document.querySelector('#tabs a[aria-current="page"]')?.getAttribute("href") === h, href, { timeout: 5000 })
      .catch(async () => { throw new Error(`check failed: ${what}: ${href} is not current: ${JSON.stringify(await state())}`); });
    const s = await state(), trail = ["settings", tab, sub].filter(Boolean);
    check(s.view === tab && s.current === href, `${what}: one page open and marked: ${JSON.stringify(s)}`);
    check(s.parent === (sub ? "#" + tab : ""), `${what}: a section's page is marked as its parent: ${JSON.stringify(s)}`);
    check(s.crumbs === trail.join(" / ") && s.crumbNow === trail[trail.length - 1], `${what}: breadcrumbs: ${JSON.stringify(s)}`);
    if (sub) check(s.fields === sub, `${what}: only its fields show: ${JSON.stringify(s)}`);
  };
  const shot = async name => { if (SHOTS) await page.screenshot({ path: `${SHOTS}/nav-${name}.png` }); };

  try {
    // Signed out: no sidebar.
    await page.goto(BASE + "/settings/#display/lanes");
    await page.waitForSelector("#view-signin:not([hidden])");
    check(await page.locator("#tabs").isHidden() && await page.locator("#crumbs").innerText() === "settings", "signed out: no sidebar, plain breadcrumbs");
    // Signing in opens the page the link asked for.
    await page.fill("#password", PASSWORD);
    await page.click("#signin-btn");
    await page.waitForSelector("#tabs:not([hidden])");
    await at("display", "lanes", "a link to a section, through signing in");

    // Landmarks, and the embedder's links in the sidebar.
    check(await page.locator("nav#tabs").count() === 1 && await page.locator("main#main").count() === 1 && await page.locator("main nav#tabs").count() === 0, "landmarks");
    await page.waitForSelector("#header-links a");
    const links = await page.locator("#tabs #header-links a").allInnerTexts();
    check(links.length === 6 && links[0] === "Displays" && await page.locator("#side-more").isVisible(), "the embedder's links: " + links);

    // Every item of the sidebar.
    for (const p of PAGES) {
      await page.click(`#tabs a[data-tab="${p}"]`);
      await at(p, p === "display" ? "scene" : "", "click " + p);
      if (p !== "display") continue;
      for (const s of SECTIONS) {
        await page.click(`#tabs a[data-sub="${s}"]`);
        await at("display", s, "click " + s);
      }
    }
    // Back, the breadcrumb of a section's page, and links (old ones too).
    await page.goBack();
    await at("updates", "", "back");
    await page.goto(BASE + "/settings/#display/markers");
    await at("display", "markers", "a link to a section");
    await page.click('#crumbs a[href="#display"]');
    await at("display", "scene", "the page's breadcrumb");
    for (const [hash, tab, sub] of [["#people", "people", ""], ["#display", "display", "scene"], ["#display/nope", "display", "scene"], ["#nope", "repos", ""], ["", "repos", ""]]) {
      await page.goto("about:blank");
      await page.goto(BASE + "/settings/" + hash);
      await page.waitForSelector("#tabs:not([hidden])");
      await at(tab, sub, "link " + (hash || "without a page"));
    }

    // Unsaved edits: they stay between sections, and refusing to leave stays put.
    await page.goto(BASE + "/settings/#display/lanes");
    await at("display", "lanes", "lanes");
    await page.waitForFunction(() => document.querySelector("#display-save").disabled);
    await page.waitForLoadState("networkidle");
    await page.selectOption("#idle-text", "none");
    await page.click('#tabs a[data-sub="screen"]');
    await at("display", "screen", "another section with unsaved changes");
    check(await page.locator("#display-dirty").isVisible(), "still unsaved");
    page.once("dialog", d => d.dismiss());
    await page.click('#tabs a[data-tab="privacy"]');
    await page.waitForFunction(() => location.hash === "#display/screen");
    await at("display", "screen", "refused to leave");
    page.once("dialog", d => d.accept());
    await page.click('#tabs a[data-tab="privacy"]');
    await at("privacy", "", "left without saving");

    // Keyboard: the skip link goes to the content and stays on the page; a
    // sidebar link has a visible ring and opens with Enter.
    await page.locator(".skip").focus();
    await page.keyboard.press("Enter");
    check(await page.evaluate(() => document.activeElement.id) === "main", "the skip link focuses the content");
    await at("privacy", "", "after the skip link");
    await page.locator('#tabs a[data-tab="updates"]').focus();
    await page.keyboard.press("Tab");
    const ring = await page.evaluate(() => [document.activeElement.dataset.tab, getComputedStyle(document.activeElement).outlineStyle].join());
    check(ring === "status,solid", "a ring on the next link: " + ring);
    await page.keyboard.press("Enter");
    await at("status", "", "Enter on a link");

    // Widths, with the embedder's links: one row, the switch at the right edge.
    for (const w of [1920, 1280, 1024, 768, 390, 360]) {
      await page.setViewportSize({ width: w, height: 800 });
      await page.waitForFunction(open => document.querySelector("#side-box").open === open, w > 760); // folds on the next frame
      for (const hash of ["#repos", "#people", "#display/animations", "#privacy", "#status"]) {
        await page.goto(BASE + "/settings/" + hash);
        const [tab, sub] = hash.slice(1).split("/");
        await at(tab, sub || "", `${w} ${hash}`);
        await page.waitForLoadState("networkidle");
        const m = await page.evaluate(() => {
          const box = s => { const r = document.querySelector(s).getBoundingClientRect(); return { l: r.left, r: r.right, t: r.top, b: r.bottom, h: r.height, w: r.width }; };
          return { over: document.documentElement.scrollWidth - document.documentElement.clientWidth, vw: document.documentElement.clientWidth,
            top: box(".top"), sw: box("[data-theme-switch]"), out: box("#signout"), brand: box(".brand"), side: box("#tabs"), main: box("#main") };
        });
        const where = `${w} px ${hash}: ${JSON.stringify(m)}`;
        check(m.over <= 0, "no sideways scroll, " + where);
        check(m.top.h <= 56 && m.sw.t >= m.top.t && m.sw.b <= m.top.b && m.out.t >= m.top.t && m.out.b <= m.top.b, "the bar is one row, " + where);
        check(m.vw - m.sw.r <= 24 && m.out.r <= m.sw.l && m.brand.r <= m.out.l, "the switch is at the right edge, " + where);
        if (w > 760) check(m.main.l >= m.side.r - 1 && m.side.w < 260, "the sidebar is beside the page, " + where);
        else check(m.main.t >= m.side.b - 1 && m.side.w === m.vw && m.side.h < 60, "the menu bar is above the page, " + where);
      }
      await shot(String(w));
    }

    // Phone: the menu.
    await page.setViewportSize({ width: 390, height: 844 });
    const box = page.locator("#side-box"), summary = page.locator("#side-box summary");
    check(await box.getAttribute("open") === null && await page.locator('#tabs a[data-tab="people"]').isHidden(), "phone: the menu starts closed");
    check((await page.innerText("#side-here")) === "status", "phone: it says where this is");
    await summary.click();
    await shot("390-menu");
    await page.click('#tabs a[data-sub="lanes"]');
    await at("display", "lanes", "phone: a section from the menu");
    check(await box.getAttribute("open") === null, "phone: following a link closes the menu");
    check((await page.innerText("#side-here")) === "display / lanes", "phone: the bar follows");
    await page.click('.subnav a[data-sub="workers"]');
    await at("display", "workers", "phone: the page's own row of sections");
    await summary.focus();
    await page.keyboard.press("Enter");
    check(await page.locator('#tabs a[data-tab="people"]').isVisible(), "phone: Enter opens the menu");
    await page.keyboard.press("Tab");
    await page.keyboard.press("Escape");
    check(await box.getAttribute("open") === null && await page.evaluate(() => document.activeElement.tagName) === "SUMMARY", "phone: Escape closes it, focus back on the bar");
    // The last link can be reached in a short window, and widening brings the sidebar back.
    await page.setViewportSize({ width: 390, height: 500 });
    await summary.click();
    await page.locator("#header-links a").last().scrollIntoViewIfNeeded();
    const last = await page.locator("#header-links a").last().boundingBox();
    check(last.y >= 0 && last.y + last.height <= 500, "phone: the menu scrolls to its last link: " + JSON.stringify(last));
    await page.keyboard.press("Escape");
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.locator('#tabs a[data-tab="people"]').waitFor({ state: "visible" });
    check(await summary.isHidden(), "wide again: the sidebar, no menu bar");

    const csp = await page.evaluate(() => window.__csp);
    check(csp.length === 0, "CSP violations: " + csp.join("; "));
    check(errors.length === 0, "page errors: " + errors.join("; "));
    console.log("settings navigation: ok");
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e.message || e); process.exit(1); });
