#!/usr/bin/env node
"use strict";
// Browser check of a TV whose display is opened on another screen
// (Limits.OneStreamPerDisplay): the page gets "event: replaced", says so, stops
// polling, and tries the stream again about a minute later. Run by
// TestTVReplacedUI (pkg/server) when BW_UI_TEST=1; it starts the server.
//
//   NODE_PATH=<dir with playwright-core> node tools/uitest/tv-replaced.js \
//     --base http://127.0.0.1:18620 --chrome <chrome> --key <display credential> [--shots <dir>]

const { chromium } = require("playwright-core");
const args = process.argv.slice(2);
const opt = n => { const i = args.indexOf("--" + n); return i >= 0 ? args[i + 1] : ""; };
const BASE = opt("base"), CHROME = opt("chrome"), KEY = opt("key"), SHOTS = opt("shots");

function check(cond, msg) { if (!cond) throw new Error("check failed: " + msg); }
const sleep = ms => new Promise(r => setTimeout(r, ms));

// The other screen: a stream of the same display, held open from here.
function otherScreen() {
  const ac = new AbortController();
  const done = fetch(BASE + "/api/v1/stream?key=" + encodeURIComponent(KEY), { signal: ac.signal })
    .then(async r => { check(r.ok, "other screen's stream: " + r.status); for await (const _ of r.body) { /* keep reading */ } })
    .catch(e => { if (e.name !== "AbortError") throw e; });
  return { close: () => { ac.abort(); return done; } };
}

(async () => {
  const browser = await chromium.launch({ executablePath: CHROME, args: ["--no-sandbox"] });
  const page = await browser.newPage({ viewport: { width: 1280, height: 720 } });
  const errors = [], api = [];
  page.on("pageerror", e => errors.push(String(e)));
  page.on("console", m => { if (m.type() === "error") errors.push(m.text()); });
  page.on("request", r => { const u = new URL(r.url()); if (u.pathname.startsWith("/api/v1/")) api.push([Date.now(), u.pathname]); });
  try {
    await page.clock.install(); // runs at real speed until fastForward
    await page.goto(BASE + "/tv/?key=" + encodeURIComponent(KEY));
    await page.waitForFunction(() => typeof Stream !== "undefined" && Stream.status().connected && BWStatus.last);

    // Another screen opens the same display: this one is replaced.
    const other = otherScreen();
    await page.waitForFunction(() => Stream.status().replaced > 0, null, { timeout: 10000 });
    await page.waitForFunction(() => BWStatus.last && BWStatus.last.banner && /another screen/.test(BWStatus.last.banner.title));
    const st = await page.evaluate(() => { const s = Stream.status(); return { wait: s.nextRetry - Date.now(), off: Stream.offlineSince() }; });
    check(st.wait > 50000 && st.wait <= 66000, "retry in " + st.wait + " ms, want about a minute");
    check(st.off === null, "replaced counted as offline");
    const b = await page.evaluate(() => BWStatus.last.banner);
    check(/^Trying again in \d+ s\.\.\.$/.test(b.sub), "banner: " + JSON.stringify(b));
    if (SHOTS) await page.screenshot({ path: SHOTS + "/tv-replaced.png" });

    // Quiet while replaced: no polling, no stream retries.
    const mark = Date.now();
    await sleep(6000);
    const after = api.filter(([t]) => t >= mark);
    check(after.length === 0, "requests while replaced: " + JSON.stringify(after));

    // The other screen goes away; a minute later this one takes its place back.
    await other.close();
    const back = Date.now();
    await page.clock.fastForward("01:10");
    await page.waitForFunction(() => Stream.status().replaced === 0 && Stream.status().connected, null, { timeout: 10000 });
    await page.waitForFunction(() => BWStatus.last && !BWStatus.last.banner);
    const streams = api.filter(([t, p]) => t >= back && p === "/api/v1/stream");
    const polls = api.filter(([t, p]) => t >= back && p === "/api/v1/state");
    check(streams.length === 1 && polls.length === 0, "after the retry: " + JSON.stringify(api.filter(([t]) => t >= back)));

    check(errors.length === 0, "page errors: " + errors.join("; "));
    console.log("tv-replaced: ok");
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
