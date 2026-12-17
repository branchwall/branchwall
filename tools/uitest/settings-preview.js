#!/usr/bin/env node
"use strict";
// Checks the settings page's TV previews at every screen they offer
// (web/settings/screens.js): the framed TV page must pick the same canvas, zoom and
// CSS size as the TV page opened on its own in a browser window of that size and
// device pixel ratio. So the preview runs the TV's own zoom and fitCanvas for that
// screen, rather than imitating them. See tools/uitest/README.md.
//
//   go build -o /tmp/bw-server ./cmd/branchwall-server
//   node tools/uitest/settings-preview.js --server /tmp/bw-server [--chrome <chrome>] \
//     [--sizes all|fast|name,name] [--port 18371] [--shot <png>]
// or: make settings-preview [SIZES=...] [CHROME=...]
//
// It starts its own server (an admin password, a throw-away data directory) and
// stops it at the end. Exit status 1 if any check fails.

const { chromium } = require("playwright-core");
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const args = process.argv.slice(2);
const opt = (name, def) => { const i = args.indexOf("--" + name); return i >= 0 ? args[i + 1] : def; };
const ROOT = path.join(__dirname, "..", "..");
const SERVER = opt("server", ""), CHROME = opt("chrome", "") || (() => { try { const p = chromium.executablePath(); return fs.existsSync(p) ? p : ""; } catch (e) { return ""; } })();
const PORT = Number(opt("port", "18371"));
const BASE = `http://127.0.0.1:${PORT}`;
const PASSWORD = "settings-preview-check";
if (!SERVER || !CHROME) { console.error("usage: settings-preview.js --server <branchwall-server binary> --chrome <chrome binary> [--sizes all|fast|names] [--port N]"); process.exit(2); }

const FAST = new Set(["1080p", "1080p-dpr1.25", "4k", "ultrawide-3440", "portrait-1080"]);
const ALL = require(path.join(ROOT, "web/settings/screens.js")).filter(s => s.preview !== false);
const sizesArg = opt("sizes", "all");
const SIZES = sizesArg === "all" ? ALL : sizesArg === "fast" ? ALL.filter(s => FAST.has(s.name)) : ALL.filter(s => sizesArg.split(",").includes(s.name));
if (!SIZES.length) { console.error("no such size; known: " + ALL.map(s => s.name).join(", ")); process.exit(2); }

// ---------------------------------------------------------------- server
let srv = null, dataDir = null;
const sleep = ms => new Promise(r => setTimeout(r, ms));
async function startServer() {
  dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "bw-preview-"));
  const env = Object.assign({}, process.env);
  for (const k of Object.keys(env)) if (k.startsWith("BRANCHWALL_")) delete env[k];
  env.BRANCHWALL_ADMIN_PASSWORD = PASSWORD;
  srv = spawn(SERVER, ["--listen", `127.0.0.1:${PORT}`, "--data", dataDir, "--update-check=false"], { env, stdio: ["ignore", "ignore", "pipe"] });
  let errText = ""; srv.stderr.on("data", d => { errText += d; });
  for (let i = 0; i < 100; i++) {
    try { if ((await fetch(BASE + "/healthz")).ok) return; } catch (e) { /* not up yet */ }
    if (srv.exitCode != null) break;
    await sleep(100);
  }
  throw new Error("server did not start on " + BASE + "\n" + errText);
}
async function stopServer() {
  if (!srv) return;
  if (srv.exitCode == null) { srv.kill("SIGTERM"); await new Promise(r => srv.once("exit", r)); }
  srv = null;
  fs.rmSync(dataDir, { recursive: true, force: true });
}

// ---------------------------------------------------------------- the TV's own view of its layout
// Runs in the TV page (the preview's frame or a window of its own). Waits until a
// scene is drawn and the canvas has its size, then reports what the layout decided.
async function tvView(frame) {
  await frame.waitForFunction(() => window.BWTV && BWTV.zoomNow() > 0 && document.getElementById("c").style.width !== "", null, { timeout: 20000 });
  await sleep(400); // a second frame, in case the first state changed the zoom
  return frame.evaluate(() => {
    const cv = document.getElementById("c");
    return {
      inner: [innerWidth, innerHeight], dpr: screenDPR(), zoom: BWTV.zoomNow(),
      canvas: [cv.width, cv.height], css: [parseFloat(cv.style.width), parseFloat(cv.style.height)],
    };
  });
}
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);

(async () => {
  let failed = 0;
  const fail = (size, msg) => { failed++; console.log(`  FAIL   ${size}: ${msg}`); };
  await startServer();
  const browser = await chromium.launch({ executablePath: CHROME, args: ["--no-sandbox"] });
  try {
    const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 }, deviceScaleFactor: 1 });
    const page = await ctx.newPage();
    const errors = [];
    page.on("pageerror", e => errors.push("pageerror: " + e.message));
    await page.goto(BASE + "/settings/");
    await page.fill("#password", PASSWORD);
    await page.click("#signin-btn");
    await page.waitForSelector("#tabs:not([hidden])");
    // From here on (before signing in, GET me's 401 is logged as a failed load).
    page.on("console", m => { if (m.type() === "error") errors.push(`console: ${m.text()} (${m.location().url || "?"})`); });
    await page.goto(BASE + "/settings/#display/animations");
    const wrap = page.locator('.anim-preview[data-demo="merge"]');
    await wrap.locator("button", { hasText: "Preview" }).click();
    const stage = wrap.locator(".pack-preview");
    await stage.locator(".tv-screen iframe").waitFor();

    // The picker offers every preview screen, 1080p first chosen.
    const offered = await stage.locator("select option").evaluateAll(os => os.map(o => o.value));
    if (!same(offered, ALL.map(s => s.name))) fail("picker", `offers ${offered.join(",")}`);
    if (await stage.locator("select").inputValue() !== "1080p") fail("picker", "1080p is not the default");

    for (const size of SIZES) {
      console.log(`${size.name}: ${size.w}x${size.h} @${size.dpr}`);
      await stage.locator("select").selectOption(size.name);
      const iframe = stage.locator(`.tv-screen[data-screen="${size.name}"] iframe`);
      await iframe.waitFor();
      const handle = await iframe.elementHandle();
      const frame = await handle.contentFrame();
      const pv = await tvView(frame);
      const src = await iframe.getAttribute("src");
      // The frame: the screen's CSS size and ratio, scaled to fit inside the stage, whole.
      if (!same(pv.inner, [size.w, size.h])) fail(size.name, `frame is ${pv.inner} CSS px, not ${size.w}x${size.h}`);
      if (pv.dpr !== size.dpr) fail(size.name, `the framed TV uses device pixel ratio ${pv.dpr}, not ${size.dpr}`);
      const fb = await iframe.boundingBox(), sb = await stage.boundingBox();
      if (fb.width > sb.width + 1 || fb.x < sb.x - 1 || fb.x + fb.width > sb.x + sb.width + 1) fail(size.name, `frame ${JSON.stringify(fb)} outside the stage ${JSON.stringify(sb)}`);
      if (Math.abs(fb.width / fb.height - size.w / size.h) > 0.01) fail(size.name, `frame shown at ${fb.width}x${fb.height}, not ${size.w}:${size.h}`);
      if (fb.height > 601) fail(size.name, `frame ${fb.height} px tall`);
      if (!/[?&]dpr=/.test(src)) fail(size.name, "no dpr in the frame's address");
      // The same address in a real window of that size and ratio: the same decisions.
      const tvCtx = await browser.newContext({ viewport: { width: size.w, height: size.h }, deviceScaleFactor: size.dpr });
      await tvCtx.addCookies(await ctx.cookies()); // the preview pass (tv-pass), if any
      const tv = await tvCtx.newPage();
      await tv.goto(new URL(src.replace(/[?&]dpr=[^&]*/, ""), BASE + "/settings/").href);
      const real = await tvView(tv.mainFrame());
      await tvCtx.close();
      if (!same(pv, real)) fail(size.name, `preview ${JSON.stringify(pv)} != real ${JSON.stringify(real)}`);
      const k = pv.css[0] * size.dpr / pv.canvas[0];
      console.log(`  ${same(pv, real) ? "ok" : "--"}     canvas ${pv.canvas.join("x")} at x${pv.zoom}, ${+k.toFixed(3)} device px per scene px, shown at ${Math.round(fb.width / size.w * 1000) / 10}%`);
    }

    // A TV page opened on its own ignores ?dpr= (only a same-origin frame honours it).
    const alone = await browser.newContext({ viewport: { width: 1280, height: 720 }, deviceScaleFactor: 1 });
    await alone.addCookies(await ctx.cookies());
    const tvp = await alone.newPage();
    await tvp.goto(BASE + "/tv/?state=sample-state.json&now=state&t=3.3&dpr=3");
    const v = await tvView(tvp.mainFrame());
    if (v.dpr !== 1) fail("top-level", `a TV page on its own used ?dpr=3 (${v.dpr})`);
    else console.log("top-level: ?dpr=3 ignored");
    await alone.close();

    if (opt("shot", "")) {
      await stage.locator("select").selectOption("ultrawide-3440");
      await tvView(await (await stage.locator('.tv-screen[data-screen="ultrawide-3440"] iframe').elementHandle()).contentFrame());
      await wrap.locator("xpath=ancestor::div[contains(@class,'field')]").screenshot({ path: opt("shot") });
      console.log("shot: " + opt("shot"));
    }
    for (const e of errors) fail("settings page", e);
    await ctx.close();
  } finally {
    await browser.close();
    await stopServer();
  }
  console.log(`\n${SIZES.length} screens: ${failed} failed`);
  process.exit(failed ? 1 : 0);
})().catch(async e => { console.error(e); await stopServer(); process.exit(1); });
