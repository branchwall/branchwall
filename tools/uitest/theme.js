#!/usr/bin/env node
"use strict";
// Browser check of the theme switch (web/ui/theme.js): Device / Light / Dark on the
// settings page and its sign-in view. Run by TestThemeSwitchUI (pkg/server) when
// BW_UI_TEST=1, against a server with an admin password and no TV key.
//
//   NODE_PATH=<dir with playwright-core> node tools/uitest/theme.js \
//     --base http://127.0.0.1:18393 --chrome <chrome> --password <pw> [--shots <dir>]
//
// For the device in light and in dark, and each choice, the page's background is
// the scheme it should be; the choice survives a reload and signing in; the buttons
// work from the keyboard; there are no Content-Security-Policy violations; without
// the script the control stays hidden; and the TV page ignores a stored choice.

const { chromium } = require("playwright-core");
const args = process.argv.slice(2);
const opt = n => { const i = args.indexOf("--" + n); return i >= 0 ? args[i + 1] : ""; };
const BASE = opt("base"), CHROME = opt("chrome"), PASSWORD = opt("password"), SHOTS = opt("shots");

function check(cond, msg) { if (!cond) throw new Error("check failed: " + msg); }

// --bg in web/ui/branchwall.css.
const BG = { light: "rgb(243, 239, 232)", dark: "rgb(22, 20, 18)" };
// The TV page in its default style: Ledger's dark --bg (web/tv/ledger.js).
const TV_BG = "rgb(18, 17, 16)";

(async () => {
  const browser = await chromium.launch({ executablePath: CHROME, args: ["--no-sandbox"] });
  const problems = [];
  const watch = (page, label) => {
    page.on("pageerror", e => problems.push(`${label}: ${e}`));
    page.on("console", m => { if (/Content Security Policy|Refused to/i.test(m.text())) problems.push(`${label}: ${m.text()}`); });
    page.on("response", r => { if (r.status() >= 400 && !r.url().includes("/admin/api/")) problems.push(`${label}: HTTP ${r.status()} ${r.url()}`); });
  };
  const csp = async (page, label) => {
    const v = await page.evaluate(() => window.__csp || []);
    for (const x of v) problems.push(`${label}: CSP violation ${x}`);
  };
  const state = page => page.evaluate(() => ({
    attr: document.documentElement.getAttribute("data-theme"),
    bg: getComputedStyle(document.body).backgroundColor,
    head: getComputedStyle(document.querySelector(".top")).backgroundColor,
    stored: localStorage.getItem("branchwall-theme"),
    pressed: [...document.querySelectorAll("[data-theme-switch] [aria-pressed=true]")].map(b => b.dataset.themeChoice),
    visible: !document.querySelector("[data-theme-switch]").hidden,
  }));
  const button = (page, choice) => page.locator(`[data-theme-switch] [data-theme-choice="${choice}"]`);
  const newPage = async (scheme, viewport) => {
    const ctx = await browser.newContext({ colorScheme: scheme, viewport: viewport || { width: 1200, height: 800 } });
    await ctx.addInitScript(() => {
      window.__csp = [];
      document.addEventListener("securitypolicyviolation", e => window.__csp.push(`${e.violatedDirective} ${e.blockedURI}`));
    });
    const page = await ctx.newPage();
    watch(page, scheme);
    return { ctx, page };
  };
  const shot = async (page, name, full) => {
    if (!SHOTS) return;
    await page.mouse.move(0, 700);
    if (full) await page.screenshot({ path: `${SHOTS}/${name}.png` });
    else await page.locator(".top").screenshot({ path: `${SHOTS}/${name}.png` });
  };

  try {
    for (const device of ["light", "dark"]) {
      const other = device === "light" ? "dark" : "light";
      const { ctx, page } = await newPage(device);
      await page.goto(BASE + "/settings/");
      await page.waitForSelector("#view-signin:not([hidden])");
      let s = await state(page);
      check(s.visible, `${device}: the switch shows on the sign-in view`);
      check(s.attr === null && s.stored === null, `${device}: no choice at first: ${JSON.stringify(s)}`);
      check(s.bg === BG[device] && s.head !== s.bg, `${device}: Device follows the device: ${s.bg}`);
      check(JSON.stringify(s.pressed) === '["device"]', `${device}: Device pressed: ${s.pressed}`);
      check(await page.locator("[data-theme-switch]").getAttribute("role") === "group", "a group");
      check(await page.locator("[data-theme-switch]").getAttribute("aria-label") === "Theme", "labelled Theme");
      await shot(page, `signin-${device}-device`, true);

      // Each choice, by mouse; then by keyboard.
      for (const choice of [other, device, "device", other]) {
        await button(page, choice).click();
        s = await state(page);
        const want = choice === "device" ? device : choice;
        check(s.bg === BG[want], `${device} device, ${choice}: background ${s.bg}, want ${BG[want]}`);
        check(s.attr === (choice === "device" ? null : choice), `${device} device, ${choice}: data-theme ${s.attr}`);
        check(s.stored === (choice === "device" ? null : choice), `${device} device, ${choice}: stored ${s.stored}`);
        check(JSON.stringify(s.pressed) === JSON.stringify([choice]), `${device} device, ${choice}: pressed ${s.pressed}`);
      }
      // Keyboard: focus Device, Space; then Tab to the next and Enter.
      await button(page, "device").focus();
      await page.keyboard.press("Space");
      check((await state(page)).bg === BG[device], `${device}: Space on Device`);
      await page.keyboard.press("Tab");
      check(await page.evaluate(() => document.activeElement.dataset.themeChoice) === "light", "Tab moves to Light");
      const ring = await page.evaluate(() => getComputedStyle(document.activeElement).outlineStyle);
      check(ring === "solid", `a visible focus ring: ${ring}`);
      await page.keyboard.press("Enter");
      s = await state(page);
      check(s.bg === BG.light && s.stored === "light", `${device}: Enter on Light: ${JSON.stringify(s)}`);
      await shot(page, `bar-${device}-light-focus`);

      // Survives a reload, and signing in.
      await button(page, other).click();
      await page.reload();
      await page.waitForSelector("#view-signin:not([hidden])");
      s = await state(page);
      check(s.bg === BG[other] && JSON.stringify(s.pressed) === JSON.stringify([other]), `${device}: ${other} after reload: ${JSON.stringify(s)}`);
      await page.fill("#password", PASSWORD);
      await page.click("#signin-btn");
      await page.waitForSelector("#tabs:not([hidden])");
      s = await state(page);
      check(s.bg === BG[other] && s.visible && JSON.stringify(s.pressed) === JSON.stringify([other]), `${device}: ${other} after signing in: ${JSON.stringify(s)}`);
      await page.reload();
      await page.waitForSelector("#tabs:not([hidden])");
      s = await state(page);
      check(s.bg === BG[other], `${device}: ${other} after reloading signed in: ${s.bg}`);
      // Pictures: the bar in every state, signed in.
      for (const choice of ["device", "light", "dark"]) {
        await button(page, choice).click();
        await shot(page, `bar-${device}-device-${choice}`);
      }
      await shot(page, `settings-${device}-device-dark`, true);
      await button(page, "device").click();
      await shot(page, `settings-${device}-device-device`, true);

      // A second tab follows a change made in the first.
      const page2 = await ctx.newPage();
      watch(page2, device + " tab 2");
      await page2.goto(BASE + "/settings/");
      await page2.waitForSelector("#tabs:not([hidden])");
      await button(page, other).click();
      await page2.waitForFunction(o => document.documentElement.getAttribute("data-theme") === o, other);
      await csp(page, device);
      await csp(page2, device + " tab 2");
      await page2.close();

      // The TV page (same origin, a choice stored) ignores it.
      const tv = await ctx.newPage();
      watch(tv, device + " tv");
      let themeJS = false;
      tv.on("request", r => { if (r.url().includes("theme.js")) themeJS = true; });
      await tv.goto(BASE + "/tv/");
      await tv.waitForTimeout(500);
      const t = await tv.evaluate(() => ({ attr: document.documentElement.getAttribute("data-theme"), bg: getComputedStyle(document.body).backgroundColor, stored: localStorage.getItem("branchwall-theme") }));
      check(t.stored === other, "the TV page shares the stored choice's origin");
      check(t.attr === null && t.bg === TV_BG && !themeJS, `${device}: the TV page is untouched: ${JSON.stringify(t)} theme.js ${themeJS}`);
      await csp(tv, device + " tv");
      await tv.close();
      await ctx.close();
    }

    // A page whose <html> fixes data-theme in its markup keeps it (hosted TV screens).
    {
      const { ctx, page } = await newPage("light");
      await page.goto(BASE + "/settings/");
      await page.evaluate(() => localStorage.setItem("branchwall-theme", "light"));
      await page.route("**/settings/", async route => {
        const r = await route.fetch();
        const body = (await r.text()).replace('<html lang="en">', '<html lang="en" data-theme="dark">');
        route.fulfill({ response: r, body });
      });
      await page.reload();
      await page.waitForSelector("#view-signin:not([hidden])");
      const s = await state(page);
      check(s.attr === "dark" && s.bg === BG.dark && !s.visible, `a fixed data-theme="dark" stays: ${JSON.stringify(s)}`);
      await ctx.close();
    }

    // Without the script: no control, and the page follows the device.
    for (const device of ["light", "dark"]) {
      const { ctx, page } = await newPage(device);
      await page.route("**/ui/theme.js", r => r.abort());
      await page.goto(BASE + "/settings/");
      await page.evaluate(c => localStorage.setItem("branchwall-theme", c), device === "light" ? "dark" : "light");
      await page.reload();
      await page.waitForSelector("#view-signin:not([hidden])");
      const s = await state(page);
      check(!s.visible && s.attr === null && s.bg === BG[device], `${device}, no script: ${JSON.stringify(s)}`);
      await ctx.close();
    }

    // Phone: the bar in each state, icons only, on one line beside the sign-out button.
    for (const device of ["light", "dark"]) {
      const { ctx, page } = await newPage(device, { width: 360, height: 780 });
      await page.goto(BASE + "/settings/");
      await page.waitForSelector("#view-signin:not([hidden])");
      await shot(page, `phone-signin-${device}`, true);
      await page.fill("#password", PASSWORD);
      await page.click("#signin-btn");
      await page.waitForSelector("#tabs:not([hidden])");
      const box = await page.locator("[data-theme-switch]").boundingBox();
      const out = await page.locator("#signout").boundingBox();
      check(box && box.x + box.width <= 360 && Math.abs(box.y - out.y) < 24, `phone: the switch fits beside Sign out: ${JSON.stringify(box)} ${JSON.stringify(out)}`);
      const tap = await button(page, "dark").boundingBox();
      check(tap.width >= 30 && tap.height >= 30, `phone: buttons big enough to tap: ${JSON.stringify(tap)}`);
      check(await button(page, "dark").evaluate(b => b.textContent.trim()) === "Dark", "phone: the words stay for screen readers");
      for (const choice of ["device", "light", "dark"]) {
        await button(page, choice).click();
        await shot(page, `phone-bar-${device}-device-${choice}`);
      }
      await shot(page, `phone-settings-${device}-device-dark`, true);
      await csp(page, "phone " + device);
      await ctx.close();
    }
  } catch (e) {
    problems.push(String(e && e.stack || e));
  }
  await browser.close();
  if (problems.length) {
    console.error(problems.join("\n"));
    process.exit(1);
  }
  console.log("theme switch: ok");
})();
