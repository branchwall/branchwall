#!/usr/bin/env node
"use strict";
// Opens the TV page (web/tv/) in headless Chromium at many screen sizes and
// device pixel ratios, from 720p to a 16K-class panel, and checks the layout
// through the page's own scene and drawing calls (no pixel comparison).
// See tools/uitest/README.md.
//
//   go build -o /tmp/bw-server ./cmd/branchwall-server
//   npm ci --prefix tools/uitest && npx --prefix tools/uitest playwright-core install chromium   # once
//   node tools/uitest/tv-resolutions.js --server /tmp/bw-server [--chrome <chrome>] \
//     [--sizes fast|all|heavy|every|name,name] [--styles rail,ledger-up,...] [--part k/n] [--plan]
//     [--port 18370] [--json <file>]
// or: make tv-sizes [SIZES=...] [STYLES=...] [PART=k/n] [CHROME=...]
//
// It starts its own server (--state-file web/tv/sample-state.json, a throw-away
// data directory, the example lines pack in its packs folder) and stops it at the end.
// Exit status 1 if any check fails.

const { chromium } = require("playwright-core");
const { spawn, execFileSync } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const args = process.argv.slice(2);
const opt = (name, def) => { const i = args.indexOf("--" + name); return i >= 0 ? args[i + 1] : def; };
const ROOT = path.join(__dirname, "..", "..");
// --chrome: any Chromium or Chrome; by default the one `npx playwright-core install
// chromium` downloads for the pinned playwright-core (tools/uitest/package.json).
const SERVER = opt("server", ""), CHROME = opt("chrome", "") || (() => { try { const p = chromium.executablePath(); return fs.existsSync(p) ? p : ""; } catch (e) { return ""; } })();
const PORT = Number(opt("port", "18370"));
const BASE = `http://127.0.0.1:${PORT}`;
const JSON_OUT = opt("json", "");
const PLAN = args.includes("--plan"); // print which size runs which styles (in this part) and stop
if (!PLAN && (!SERVER || !CHROME)) { console.error("usage: tv-resolutions.js --server <branchwall-server binary> --chrome <chrome binary> [--sizes fast|all|heavy|every|names] [--styles a,b] [--part k/n] [--plan] [--port N] [--json file]"); process.exit(2); }

// ---------------------------------------------------------------- what is checked
// Screens: CSS viewport and device pixel ratio, from web/settings/screens.js (the
// settings page's previews offer the same list). "fast" is a quick subset; "all" is
// every size but the heavy runs; "heavy" is those runs alone (see isHeavy and README).
const FAST = new Set(["720p", "1080p", "4k", "ultrawide-3440", "portrait-1080", "4k-dpr2", "1080p-dpr1.5"]);
const SIZES = require(path.join(ROOT, "web/settings/screens.js")).map(s =>
  ({ name: s.name, w: s.w, h: s.h, dpr: s.dpr, fast: FAST.has(s.name) }));
// The scene engine (web/tv/engine.js) in each direction, with the example lines pack
// (examples/packs/lines-example, copied into the server's packs folder). Up and down
// always use pages, so they have no scroll scenario.
const ENGINE = ["right", "up", "down", "left"].map(d => "lines-" + d);
// Ledger (web/tv/ledger.js) in each direction: no pack, its own lines and the bundled
// font; drawn smooth at the screen's resolution rather than in whole-number pixels.
const LEDGER = ["right", "up", "down", "left"].map(d => "ledger-" + d);
// --styles a,b: only these (by default every one).
const STYLES = ((all, want) => (want ? all.filter(s => want.split(",").includes(s)) : all))(["pipes", "rail", ...ENGINE, ...LEDGER], opt("styles", ""));
const LINES_PACK = "lines-example";
const isEngine = style => ENGINE.includes(style);
const isLedger = style => LEDGER.includes(style);
const columns = style => /-(up|down)$/.test(style); // lanes side by side: always pages
const checkOverlap = style => isEngine(style) || isLedger(style);
// Heavy runs: a size in a style that takes far longer than the rest, so --sizes all
// leaves it out and --sizes heavy runs only these (CI: the tv-heavy job, on main and
// before a release; see README). 16K in every style (over 1 GB of browser memory),
// and Ledger at 8K: it draws at the screen's own resolution, and in software
// rendering its four directions at 8K take about 25 minutes, longer than every other
// size and style together. Ledger at 4K and below stays in "all" and "fast".
const isHeavy = (size, style) => size.name === "16k" || (size.name === "8k" && isLedger(style));

// Text must be at least this fraction of the screen's short side (its height on a
// landscape TV). The page's design target is the 9-pixel font on a canvas at most
// 540 scene pixels tall (1/60); whole-number scaling may leave up to 18% of the
// screen empty (fitCanvas's 0.82 rule), so the floor is 1/60 x 0.82, about 1/75.
// At 16 minutes of arc (the HFES 100 minimum character height) that is readable from
// about 2.9 screen heights: 2 m from a 55" TV, 2.7 m from a 75", 3 m from an 85".
// Screens under 1080 device pixels are monitors read up close, and the zoom goes to
// x1 on them by design (web/tv/README.md, Zoom): there the floor is 1/80, x1 on 720p.
const MIN_TEXT = 1 / 75, MIN_TEXT_SMALL = 1 / 80;

// Known gaps: failures expected at some sizes, with the reason. They are reported
// as "known" and do not fail the run; one that no longer happens is reported too,
// so it can be taken off the list. size, style: names or "*"; match: the message.
const KNOWN = [
  // Gaps the test knows about, each with the PR that fixes it:
  // { size: "1440p|4k" or "*", style: "pipes" | "rail" | "*", check: "crisp" | "text" | "console" | ..., why: "... (fix: #N)" },
];
const isKnown = (size, style, check, msg) => KNOWN.find(k => (k.size === "*" || k.size.split("|").includes(size)) &&
  (k.style === "*" || k.style === style) && k.check === check && (!k.match || k.match.test(msg)));

// The sizes to open, and which styles run at a size: "all" skips the heavy runs,
// "heavy" runs nothing else; "fast", "every" and names run every style at each size.
const SIZES_OPT = opt("sizes", "all");
const inSet = (size, style) => SIZES_OPT === "all" ? !isHeavy(size, style) : SIZES_OPT === "heavy" ? isHeavy(size, style) : true;
function pickSizes(v) {
  if (v === "all" || v === "heavy" || v === "every") return SIZES;
  if (v === "fast") return SIZES.filter(s => s.fast);
  const want = v.split(",");
  const out = SIZES.filter(s => want.includes(s.name));
  if (out.length !== want.length) { console.error("unknown size in --sizes; known: fast, all, heavy, every, " + SIZES.map(s => s.name).join(", ")); process.exit(2); }
  return out;
}
// --part k/n: this process runs one of n parts of the chosen runs, so CI can run the
// parts side by side on separate machines (ci.yml and release.yml). Every size in every
// style it runs at is one unit; the units are shared out by a rough guess at their time
// (seconds in CI's software rendering, from past runs: it grows with the screen's device
// pixels, far faster for Ledger, which draws at the screen's resolution), heaviest
// first, each to the lightest part so far. The split depends only on --sizes, --styles
// and n, so the n processes agree on it and together run everything exactly once.
const PART = (v => {
  if (!v) return null;
  const m = /^(\d+)\/(\d+)$/.exec(v), k = m && Number(m[1]), n = m && Number(m[2]);
  if (!m || n < 1 || k < 1 || k > n) { console.error("--part is k/n, for example 2/4"); process.exit(2); }
  return { k, n };
})(opt("part", ""));
const guess = (size, style) => 8 + (columns(style) ? 0 : 40) /* the scroll scenario waits for the scroll */ + size.w * size.h * size.dpr * size.dpr / 1e6 * (isLedger(style) ? 8 : 0.75);
const PART_OF = (() => {
  const of = new Map();
  if (!PART) return of;
  const units = [];
  for (const size of pickSizes(SIZES_OPT)) for (const style of STYLES) if (inSet(size, style)) units.push({ key: size.name + "|" + style, t: guess(size, style) });
  const load = new Array(PART.n).fill(0);
  units.map((u, i) => ({ ...u, i })).sort((x, y) => y.t - x.t || x.i - y.i).forEach(u => {
    const to = load.indexOf(Math.min(...load));
    load[to] += u.t; of.set(u.key, to + 1);
  });
  of.total = units.length;
  return of;
})();
const runs = (size, style) => inSet(size, style) && (!PART || PART_OF.get(size.name + "|" + style) === PART.k);
const sizes = pickSizes(SIZES_OPT).filter(s => STYLES.some(st => runs(s, st)));
if (PLAN) {
  for (const size of sizes) console.log(size.name + ": " + STYLES.filter(st => runs(size, st)).join(" "));
  process.exit(0);
}

// ---------------------------------------------------------------- states
const sample = JSON.parse(fs.readFileSync(path.join(ROOT, "web/tv/sample-state.json"), "utf8"));
// Twelve repos: the sample's four, three times over under other names. More than
// fit on one page at any size, so pages rotate (or the scroll layout pans).
function manyState() {
  const s = JSON.parse(JSON.stringify(sample));
  const out = [];
  for (let k = 0; k < 3; k++) for (const r of sample.repos) {
    const c = JSON.parse(JSON.stringify(r));
    if (k) {
      c.id = r.id + "-" + k; c.name = r.name + "-" + k; c.nick = "";
      for (const x of c.sessions || []) { x.repo = c.id; x.id = x.id + "-" + k; }
    }
    out.push(c);
  }
  s.repos = out;
  return s;
}
const MANY = manyState();
// A state with the example lines pack in its packs list (state-file mode lists none).
const withPack = st => Object.assign({}, st, { packs: [{ id: LINES_PACK, name: "Lines example", hash: "test", scene: ["lines"], directions: ["right", "up", "down", "left"] }] });
const SAMPLE_P = withPack(sample), MANY_P = withPack(MANY);
// Markers (web/tv/markers.js): milestones, release tags, labels, review states, a WIP
// limit, on the sample's lanes.
const MARKERS = JSON.parse(fs.readFileSync(path.join(ROOT, "web/tv/samples/markers.json"), "utf8"));
// The sample with every session on Linux, the longest of the words ?os=text draws.
const OSTEXT = JSON.parse(JSON.stringify(sample));
for (const s of OSTEXT.repos.flatMap(r => r.sessions || []).concat(OSTEXT.oddjobs || [])) s.os = "linux";
// A view's state (docs/protocol.md "Views"): three of the twelve repos, no odd jobs,
// and the view's name, which the header shows after the style's name.
function viewState() {
  const s = JSON.parse(JSON.stringify(MANY));
  s.repos = s.repos.slice(0, 3); s.oddjobs = []; s.view = "platform";
  return s;
}
const VIEWED = viewState();
// Short branches near the end of their lane, with what wants a person's attention: every
// problem marker (alone and several at once), failed CI, a session that needs approval,
// and the widest words after a tip ("your turn 17m", "asleep 55m", a long remote name).
function shortState() {
  const now = Date.parse("2026-12-10T14:32:00Z"), ago = m => new Date(now - m * 60000).toISOString();
  const REPOS = [
    ["storefront", [
      { name: "fix/cart-badge", ci: "pass", pr: { conflict: true, review: "requested" }, s: ["priya", "yourturn", 17] },
      { name: "fix/tax-rounding", back: 28, pr: { review: "requested" } }]],
    ["orders_api", [
      { name: "fix/runner-cache", ci: "fail", unpushed: 12, pr: { review: "requested" }, s: ["maximilian", "asleep", 55, true] },
      { name: "feat/refunds", back: 28, ci: "pending", pr: { review: "changes" }, s: ["alex", "waiting", 1] }]],
    ["mobile_app", [
      { name: "fix/push-tokens", ci: "pending", pr: { conflict: true, blocked: true, review: "requested" }, s: ["maximilian", "waiting", 2, true] },
      { name: "chore/node-24", back: 28, ci: "fail", pr: { blocked: true, review: "changes" } }]],
    ["infra", [
      { name: "spike/local-only-work", local: true, unpushed: 12, s: ["mei", "yourturn", 17] },
      { name: "feat/canary-deploys", back: 14, ci: "pass", pr: { conflict: true, review: "changes" }, s: ["jo", "waiting", 4] },
      { name: "fix/a-merged-branch-name", back: 4, merged: true }]],
  ];
  const people = {};
  ["#4fb3ff", "#7bdc6a", "#c27bff", "#ffd447", "#ff7fb0"].forEach((color, k) => { const n = ["alex", "maximilian", "priya", "jo", "mei"][k]; people[n] = { name: n, color }; });
  const repos = REPOS.map(([name, list], k) => {
    const id = "github.com/acme/" + name, sha = i => (k + 1) + String(i).padStart(6, "0");
    const commits = Array.from({ length: 56 }, (_, i) => ({ sha: sha(i), at: ago(60 + (55 - i) * 120) })), sessions = [];
    const branches = list.map((b, n) => {
      if (b.s) sessions.push({ id: name + n, person: b.s[0], repo: id, branch: b.name, state: b.s[1], since: ago(b.s[2]), last_event: ago(1), os: "linux", remote: !!b.s[3], subagents: 0, unpushed: b.unpushed || 0 });
      const out = { name: b.name, base: "main", fork_sha: sha(55 - (b.back || 0)), ahead: 1, behind: b.back || 0, ci: b.ci || "", pushed: !b.local, last_at: ago(40) };
      if (b.pr) out.pr = Object.assign({ number: 100 + n, draft: false, opened: ago(300), updated: ago(30), waiting_since: ago(17), labels: [{ name: "bug", color: "#d73a4a" }] }, b.pr);
      if (b.merged) out.merged = { method: "squash", at: ago(60), sha: sha(55) };
      return out;
    });
    return { id, name, trunk: "main", trunk_ci: "pass", commits, tags: [], branches, sessions };
  });
  return { v: 1, generated_at: new Date(now).toISOString(), display: { style: "ledger", oddjobs: true, nicks: true, timezone: "UTC", markers: {} }, people, repos, oddjobs: [], events: [{ at: ago(1), kind: "pr", text: "priya opened #100" }] };
}
const SHORT = shortState();

// ---------------------------------------------------------------- page instrumentation
// Runs in the page before its scripts. Records, per canvas, where text is drawn
// (common.js T and T2) and follows those boxes through drawImage onto the visible
// canvas; keeps each renderer's scene; counts frames. Nothing is drawn differently.
function instrument() {
  const lists = new WeakMap();
  const B = window.__bw = { frames: 0, active: null, blits: [], lists };
  const list = c => { let l = lists.get(c); if (!l) { l = []; lists.set(c, l); } return l; };
  const map = (m, x, y) => [m.a * x + m.c * y + m.e, m.b * x + m.d * y + m.f];
  const box = (m, x, y, w, h) => {
    const p = [map(m, x, y), map(m, x + w, y), map(m, x, y + h), map(m, x + w, y + h)];
    const xs = p.map(q => q[0]), ys = p.map(q => q[1]);
    return { x: Math.min(...xs), y: Math.min(...ys), w: Math.max(...xs) - Math.min(...xs), h: Math.max(...ys) - Math.min(...ys) };
  };
  const covers = (c, b) => b.x <= 0 && b.y <= 0 && b.x + b.w >= c.width && b.y + b.h >= c.height;
  const P = CanvasRenderingContext2D.prototype, fillRect = P.fillRect, drawImage = P.drawImage;
  P.fillRect = function (x, y, w, h) {
    if (covers(this.canvas, box(this.getTransform(), x, y, w, h))) lists.set(this.canvas, []);
    return fillRect.apply(this, arguments);
  };
  P.drawImage = function (src) {
    const a = Array.prototype.slice.call(arguments, 1);
    let sx = 0, sy = 0, sw = src.width, sh = src.height, dx, dy, dw, dh;
    if (a.length === 2) { dx = a[0]; dy = a[1]; dw = sw; dh = sh; }
    else if (a.length === 4) { dx = a[0]; dy = a[1]; dw = a[2]; dh = a[3]; }
    else { sx = a[0]; sy = a[1]; sw = a[2]; sh = a[3]; dx = a[4]; dy = a[5]; dw = a[6]; dh = a[7]; }
    const m = this.getTransform(), dest = box(m, dx, dy, dw, dh), c = this.canvas;
    if (covers(c, dest) && !(src === c)) lists.set(c, []);
    const from = src instanceof HTMLCanvasElement ? lists.get(src) : null;
    if (from && from.length && sw > 0 && sh > 0) {
      const to = list(c), kx = dw / sw, ky = dh / sh;
      for (const t of from) {
        if (t.x + t.w <= sx || t.x >= sx + sw || t.y + t.h <= sy || t.y >= sy + sh) continue; // not in the copied part
        const clipped = t.clipped || t.x < sx || t.y < sy || t.x + t.w > sx + sw || t.y + t.h > sy + sh;
        const b = box(m, dx + (t.x - sx) * kx, dy + (t.y - sy) * ky, t.w * kx, t.h * ky);
        to.push(Object.assign(b, { s: t.s, clipped, m: t.m, kind: t.kind }));
      }
    }
    if (c.id === "c" && src instanceof HTMLCanvasElement && src.width === c.width && src.height !== c.height && B.blits.length < 100000) B.blits.push(sy);
    return drawImage.apply(this, arguments);
  };
  // common.js's text functions, wrapped as soon as it has loaded (before any other script).
  document.addEventListener("load", e => { // capture: a script's load does not reach window
    if (!e.target || !/\/common\.js$/.test(e.target.src || "")) return;
    const T0 = window.T, T20 = window.T2;
    /* global g, FONT */
    const rec = (s, x, y, w, h) => { if (w > 0 && g) list(g.canvas).push(Object.assign(box(g.getTransform(), Math.round(x), Math.round(y), w, h), { s })); };
    window.T = function (s, x, y) { const w = T0.apply(this, arguments); rec(String(s), x, y, w, FONT.h); return w; };
    window.T2 = function (s, x, y) { const w = T20.apply(this, arguments); rec(String(s), x, y, w, FONT.h * 2); return w; };
  }, true);
  // ledger.js draws its text with fillText in the bundled font and reports each box
  // (x, y: its top left; h: an em) here, with m set for a project marker.
  // A project marker or CI badge it draws, words or not: its kind and box, as a mark with no text.
  window.__bwMark = (kind, x, y, w, h) => { if (g) list(g.canvas).push(Object.assign(box(g.getTransform(), x, y, w, h), { s: "", kind })); };
  window.__bwText = (s, x, y, w, h, m) => { if (w > 0 && g) list(g.canvas).push(Object.assign(box(g.getTransform(), x, y, w, h), { s: String(s), m: !!m })); };
  // markers.js: text drawn by its glyph functions is marked (m), so the markers scenario
  // can check that markers never land on other text. The renderers call these through
  // the BWMarkers object, so wrapping its properties catches every marker they draw.
  document.addEventListener("load", e => {
    if (!e.target || !/\/markers\.js$/.test(e.target.src || "")) return;
    /* global BWMarkers */
    if (typeof BWMarkers === "undefined") return;
    // The pixel styles' marker icons, by the art they pass to common.js's sprite.
    const sprite0 = window.sprite, KIND = new Map();
    for (const k of ["conflict", "blocked", "changes", "review"]) { window.sprite = rows => KIND.set(rows, k); BWMarkers.icon(k, 0, 0); }
    window.sprite = function (rows, x, y) {
      if (KIND.has(rows) && g) list(g.canvas).push(Object.assign(box(g.getTransform(), x, y, 7, 7), { s: "", kind: KIND.get(rows) }));
      return sprite0.apply(this, arguments);
    };
    for (const k of ["drawMarks", "drawMilestone", "drawWip"]) {
      const f = BWMarkers[k];
      BWMarkers[k] = function () {
        const T0 = window.T;
        window.T = function (s, x, y) { const w = T0.apply(this, arguments); const l = lists.get(g.canvas); if (l && l.length) l[l.length - 1].m = true; return w; };
        try { return f.apply(this, arguments); } finally { window.T = T0; }
      };
    }
  }, true);
  // Each renderer (pipes.js, rail.js): its scene, and which one drew last.
  window.RENDERERS = new Proxy({}, {
    set(t, k, make) {
      t[k] = function () {
        const r = make.apply(this, arguments), set = r.setScene, render = r.render;
        r.lines = !!(window.BWScene && BWScene.lines()); // the scene engine: made with the pack's lines
        r.setScene = sc => { r.sc = sc; return set(sc); };
        r.render = function (ctx) { B.frames++; B.active = r; return render.apply(this, arguments); };
        return r;
      };
      return true;
    },
  });
  B.detail = () => (B.active && B.active.smooth && B.active.detail) || 1;
  B.blitsAt = () => B.blits.map(y => y / B.detail());
  B.inspect = () => {
    const cv = document.getElementById("c"), r = B.active, sc = r && r.sc, de = document.documentElement;
    // A smooth renderer (Ledger) draws at detail canvas pixels per scene pixel: everything
    // below is in scene pixels, as for the pixel-art styles.
    const D = B.detail();
    const rect = cv.getBoundingClientRect(), off = r && r.W * D === cv.width && r.H * D !== cv.height;
    return {
      inner: [innerWidth, innerHeight], dpr: devicePixelRatio,
      scroll: [de.scrollWidth, de.scrollHeight, document.body.scrollWidth, document.body.scrollHeight],
      rect: { x: rect.x, y: rect.y, w: rect.width, h: rect.height }, cv: [cv.width / D, cv.height / D],
      rendering: getComputedStyle(cv).imageRendering,
      r: r && { W: r.W, H: r.H, W0: r.W0, H0: r.H0, portrait: !!r.portrait, header: r.header, foot0: r.foot0, foot: sc ? r.footFor(sc) : null, smooth: !!r.smooth, detail: r.detail || 1, maxDetail: r.maxDetail || Infinity },
      composite: !!off,
      sc: sc && { page: sc.page, pages: sc.pages, repoCount: sc.repoCount, lanes: sc.lanes.map(l => l.id), hidden: sc.lanes.reduce((n, l) => n + (l.hidden || 0), 0) },
      texts: (lists.get(cv) || []).map(t => ({ s: t.s, x: t.x / D, y: t.y / D, w: t.w / D, h: t.h / D, clipped: !!t.clipped, m: !!t.m, kind: t.kind || "" })),
      branches: sc ? sc.lanes.flatMap(l => l.branches.filter(b => !b.merged).map(b => ({ lane: l.id, name: b.name, state: b.state }))) : [],
      fontH: typeof FONT !== "undefined" ? FONT.h : 0, frames: B.frames, zoom: window.BWTV ? BWTV.zoomNow() : 0,
    };
  };
}

// ---------------------------------------------------------------- checks
const EPS = 0.51; // half a CSS pixel: layout rounding
function layoutChecks(v, size, fail, opts) {
  const [iw, ih] = v.inner, dpr = v.dpr;
  if (!v.r || !v.sc) { fail("page", "no scene drawn"); return {}; }
  // No scrollbars, nothing outside the window.
  if (Math.max(v.scroll[0], v.scroll[2]) > iw || Math.max(v.scroll[1], v.scroll[3]) > ih) fail("scroll", `page scrolls: ${v.scroll} in ${iw}x${ih}`);
  // A screen taller than wide gets the portrait layout (9:16 canvas), any other the landscape one.
  if ((ih > iw) !== v.r.portrait) fail("orientation", `${v.r.portrait ? "portrait" : "landscape"} layout on a ${iw}x${ih} window`);
  const R = v.rect;
  if (R.x < -EPS || R.y < -EPS || R.x + R.w > iw + EPS || R.y + R.h > ih + EPS) fail("viewport", `canvas ${JSON.stringify(R)} outside ${iw}x${ih}`);
  // Fills the screen in its limiting direction (a 16:9 scene, or 9:16 on a portrait
  // screen, cannot fill an ultrawide both ways). fitCanvas keeps a whole-number scale while it fills at least 82%.
  const fill = Math.max(R.w / iw, R.h / ih);
  if (fill < 0.82 - 1e-6) fail("fill", `canvas fills ${(fill * 100).toFixed(1)}% of the screen`);
  // Centred.
  if (Math.abs(R.x + R.w / 2 - iw / 2) > 1 || Math.abs(R.y + R.h / 2 - ih / 2) > 1) fail("centre", `canvas not centred: ${JSON.stringify(R)}`);
  // Device pixels per scene pixel. Crisp: image-rendering pixelated, the same scale
  // both ways, and a whole number whenever the window allows one (the zoom's own
  // rule: a whole-number scale that fills at least 82% of the window, in device pixels).
  const kx = R.w * dpr / v.cv[0], ky = R.h * dpr / v.cv[1], k = kx;
  if (Math.abs(kx - ky) > 0.02) fail("aspect", `scene pixels not square: ${kx.toFixed(3)} x ${ky.toFixed(3)}`);
  // A smooth renderer (Ledger) draws at the screen's resolution or finer instead: at
  // most one device pixel per canvas pixel, so lines and text are never blown up.
  // Past the renderer's own cap (maxDetail: 8, an 8K screen's resolution, so only at
  // 16K) it draws at the cap and the browser scales the canvas up smoothly: accepted.
  if (v.r.smooth) { if (k / v.r.detail > 1.01 && v.r.detail < v.r.maxDetail) fail("crisp", `canvas drawn at 1/${(k / v.r.detail).toFixed(2)} of the screen's resolution (detail ${v.r.detail}, cap ${v.r.maxDetail})`); }
  else if (k >= 1 && !/pixelated|crisp-edges/.test(v.rendering)) fail("crisp", `image-rendering is ${v.rendering}`);
  const fitD = Math.min(iw * dpr / v.r.W0, ih * dpr / v.r.H0), whole = Math.floor(fitD) >= 1 && Math.floor(fitD) / fitD > 0.82;
  const intended = whole || v.r.W !== v.r.W0; // a zoomed-out canvas is always at a whole number
  const isWhole = Math.abs(k - Math.round(k)) < 0.01;
  if (intended && !isWhole && !v.r.smooth) fail("crisp", `${k.toFixed(3)} device pixels per scene pixel, not a whole number (the window allows ${Math.floor(fitD)})`);
  // Text size against the screen's short side, in device pixels.
  const texts = v.texts.filter(t => t.s.trim());
  if (!texts.length) fail("text", "no text drawn");
  const short = Math.min(iw, ih) * dpr, cell = Math.min(...texts.map(t => t.h)) * k;
  const frac = cell / short, min = short < 1080 ? MIN_TEXT_SMALL : MIN_TEXT;
  if (frac < min - 1e-9) { const t = texts.reduce((a, b) => (b.h < a.h ? b : a)); fail("text", `text ${cell.toFixed(1)} px is 1/${Math.round(1 / frac)} of the screen (minimum 1/${Math.round(1 / min)}): ${JSON.stringify(t.s)}`); }
  // Every label inside the canvas (so inside the window), none cut off. In the scroll
  // layout lane labels may be cut by the window's edge: that is what scrolling shows.
  const W = v.cv[0], H = v.cv[1];
  const out = texts.filter(t => t.x < -0.01 || t.y < -0.01 || t.x + t.w > W + 0.01 || t.y + t.h > H + 0.01 || (!opts.scroll && t.clipped));
  if (out.length) fail("labels", `${out.length} labels outside the screen or cut: ${out.slice(0, 4).map(t => JSON.stringify(t.s) + "@" + Math.round(t.x) + "," + Math.round(t.y)).join(" ")}`);
  // The scene engine: no two names, tags or notes in the lanes overlap (in any direction).
  if (opts.overlap) {
    const lane = texts.filter(t => t.y >= v.r.header && t.y + t.h <= (opts.scroll ? H : v.r.foot) && !t.clipped);
    const hit = [];
    for (let a = 0; a < lane.length && hit.length < 4; a++) for (let b = a + 1; b < lane.length; b++) {
      const A = lane[a], Bx = lane[b];
      const ox = Math.min(A.x + A.w, Bx.x + Bx.w) - Math.max(A.x, Bx.x), oy = Math.min(A.y + A.h, Bx.y + Bx.h) - Math.max(A.y, Bx.y);
      if (ox > 1 && oy > 1) { hit.push(`${JSON.stringify(A.s)}@${Math.round(A.x)},${Math.round(A.y)} / ${JSON.stringify(Bx.s)}@${Math.round(Bx.x)},${Math.round(Bx.y)}`); break; }
    }
    if (hit.length) fail("overlap", `labels overlap: ${hit.join("; ")}`);
  }
  // Header and ticker: text in the header band, and in the footer below the lanes.
  const foot = opts.scroll ? H - (v.r.H - v.r.foot) : v.r.foot;
  if (!texts.some(t => t.y + t.h <= v.r.header + 1)) fail("header", "no header text");
  if (!texts.some(t => t.y >= foot)) fail("ticker", "no ticker text below the lanes");
  // Lanes: all of the page's lanes end above the footer, and the footer keeps at least
  // its usual height (pages: the lanes end within the canvas).
  if (!opts.scroll) {
    if (v.r.foot > H) fail("lanes", `lanes end at ${v.r.foot}, below the canvas (${H})`);
    if (H - v.r.foot < v.r.foot0 - 1) fail("lanes", `footer squeezed to ${H - v.r.foot} px (usual ${v.r.foot0})`);
  }
  return { k, frac, fill };
}

// ---------------------------------------------------------------- server and browser
let srv = null, dataDir = null;
const sleep = ms => new Promise(r => setTimeout(r, ms));
async function startServer() {
  dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "bw-tvres-"));
  fs.cpSync(path.join(ROOT, "examples/packs", LINES_PACK), path.join(dataDir, "packs", LINES_PACK), { recursive: true });
  const env = Object.assign({}, process.env);
  for (const k of Object.keys(env)) if (k.startsWith("BRANCHWALL_")) delete env[k];
  srv = spawn(SERVER, ["--listen", `127.0.0.1:${PORT}`, "--data", dataDir, "--state-file", path.join(ROOT, "web/tv/sample-state.json"), "--update-check=false"], { env, stdio: ["ignore", "ignore", "pipe"] });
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

// Resident memory of the browser and its children, in MB: every process under this
// one except the server (Linux and macOS ps; 0 where ps is missing).
function browserRSS() {
  try {
    const out = execFileSync("ps", ["-e", "-o", "pid=,ppid=,rss="], { encoding: "utf8" });
    const rows = out.trim().split("\n").map(l => l.trim().split(/\s+/).map(Number));
    const kids = new Map(); for (const [p, pp] of rows) { if (!kids.has(pp)) kids.set(pp, []); kids.get(pp).push(p); }
    const rss = new Map(rows.map(r => [r[0], r[2]]));
    let sum = 0; const stack = (kids.get(process.pid) || []).filter(p => !srv || p !== srv.pid);
    while (stack.length) { const p = stack.pop(); sum += rss.get(p) || 0; for (const c of kids.get(p) || []) stack.push(c); }
    return Math.round(sum / 1024);
  } catch (e) { return 0; }
}

async function openTV(browser, size, query, opts) {
  opts = opts || {};
  const ctx = await browser.newContext({ viewport: { width: size.w, height: size.h }, deviceScaleFactor: size.dpr });
  const page = await ctx.newPage();
  const errors = [];
  page.on("console", m => { if (m.type() === "error") errors.push(`console: ${m.text()} (${m.location().url || "?"})`); });
  page.on("pageerror", e => errors.push("pageerror: " + e.message));
  page.on("response", r => { if (r.status() >= 400) errors.push(`HTTP ${r.status()} ${r.url()}`); });
  await page.addInitScript(instrument);
  if (opts.onRequest) page.on("request", opts.onRequest);
  if (opts.state) {
    const body = JSON.stringify(opts.state);
    await page.route("**/tv/__state.json*", r => r.fulfill({ contentType: "application/json", body }));
  }
  if (opts.clock) await page.clock.install({ time: new Date(opts.clock) });
  await page.goto(`${BASE}/tv/?${query}`);
  return { ctx, page, errors };
}
const settle = async (page, clock) => {
  // Wait until the scene is drawn: a renderer has a scene and has drawn at least once
  // (the scene engine: once the lines pack has loaded and the engine was made again).
  for (let i = 0; i < 200; i++) {
    if (clock) await page.clock.runFor(100); else await sleep(50);
    // (Ledger: once its font has loaded, or the 3 s fallback has passed, and a frame has
    // been drawn with it: the font's arrival only asks for that frame, so wait for its text.)
    const ok = await page.evaluate(() => !!(window.__bw && __bw.active && __bw.active.sc && __bw.frames > 1 &&
      (!/^lines/.test(new URLSearchParams(location.search).get("style") || "") || (BWScene.lines() && __bw.active.lines)) &&
      (!window.BWLedgerFont || !BWLedgerFont.started || (BWLedgerFont.ready && (__bw.lists.get(document.getElementById("c")) || []).length > 0))));
    if (ok) return;
  }
  throw new Error("the TV page never drew a scene");
};

// ---------------------------------------------------------------- scenarios
// office: the server's own state (--state-file), frozen at t=3.3: every layout check.
async function office(browser, size, style, fail, note) {
  const eng = isEngine(style);
  const { ctx, page, errors } = await openTV(browser, size, eng ? `style=${style}&scene=${LINES_PACK}&state=__state.json&now=state&t=3.3` : `style=${style}&now=state&t=3.3`, eng ? { state: SAMPLE_P } : {});
  try {
    await settle(page);
    await sleep(300);
    const v = await page.evaluate(() => __bw.inspect());
    const r = layoutChecks(v, size, fail, { overlap: checkOverlap(style) });
    // (Columns, up and down, are at least 200 scene px wide: a portrait screen holds two
    // a page, so the sample's four repos take two pages there.)
    const cols = columns(style) && v.r.portrait;
    if (cols ? v.sc.lanes.length !== 2 || v.sc.pages !== 2 : v.sc.pages !== 1 || v.sc.lanes.length !== sample.repos.length) fail("pages", `sample state: ${v.sc.lanes.length} of ${v.sc.repoCount} lanes on page 1 of ${v.sc.pages}`);
    // The browser really paints at this size: a strip of the header is not all one colour.
    const R = v.rect, h = Math.max(4, Math.floor(R.h * 0.04));
    const png = await page.screenshot({ clip: { x: Math.max(0, Math.floor(R.x)), y: Math.max(0, Math.floor(R.y)), width: Math.min(400, Math.floor(R.w)), height: h }, scale: "css" });
    const painted = await page.evaluate(async b64 => {
      const img = new Image(); img.src = "data:image/png;base64," + b64; await img.decode();
      const c = document.createElement("canvas"); c.width = img.width; c.height = img.height;
      const x = c.getContext("2d"); x.drawImage(img, 0, 0);
      const d = x.getImageData(0, 0, c.width, c.height).data, seen = new Set();
      for (let i = 0; i < d.length && seen.size < 3; i += 4) seen.add(d[i] << 16 | d[i + 1] << 8 | d[i + 2]);
      return seen.size;
    }, png.toString("base64"));
    if (painted < 2) fail("paint", "the screen shows one flat colour: nothing painted");
    note(`k=${r.k != null ? +r.k.toFixed(3) : "?"} canvas=${v.cv.join("x")} fill=${r.fill ? Math.round(r.fill * 100) : "?"}% text=1/${r.frac ? Math.round(1 / r.frac) : "?"}`);
  } finally {
    for (const e of errors) fail("console", e);
    await ctx.close();
  }
}

// Ledger in bands, the scroll layout with lanes shorter than the screen (the sample's four
// repos), in its light theme: the room under the last lane is the board's own background,
// not the pixel styles' night sky (a black band across a light board).
async function scrollGap(browser, size, style, fail) {
  const { ctx, page, errors } = await openTV(browser, size, `style=${style}&theme=light&layout=scroll&now=state&t=3.3`, {});
  try {
    await settle(page);
    await sleep(300);
    const R = (await page.evaluate(() => __bw.inspect())).rect;
    const png = await page.screenshot({ clip: { x: Math.max(0, Math.floor(R.x)) + 1, y: Math.max(0, Math.floor(R.y)), width: 2, height: Math.floor(R.h) }, scale: "css" });
    const dark = await page.evaluate(async b64 => {
      const img = new Image(); img.src = "data:image/png;base64," + b64; await img.decode();
      const c = document.createElement("canvas"); c.width = img.width; c.height = img.height;
      const x = c.getContext("2d"); x.drawImage(img, 0, 0);
      const d = x.getImageData(0, 0, c.width, c.height).data;
      let n = 0;
      for (let i = 0; i < d.length; i += 4) if (d[i] < 40 && d[i + 1] < 40 && d[i + 2] < 40) n++;
      return n;
    }, png.toString("base64"));
    if (dark > 0) fail("paint", `scroll layout, light theme: ${dark} dark pixels down the left edge (a band under the lanes)`);
  } finally {
    for (const e of errors) fail("console", e);
    await ctx.close();
  }
}

// pages: twelve repos, the pages layout. Pages rotate every 20 s; across them every
// repo appears exactly once, and every page passes the layout checks.
async function pages(browser, size, style, fail, note) {
  const at = Date.parse(MANY.generated_at);
  const eng = isEngine(style);
  const { ctx, page, errors } = await openTV(browser, size, `style=${style}${eng ? "&scene=" + LINES_PACK : ""}&state=__state.json&now=state&t=3.3`, { state: eng ? MANY_P : MANY, clock: at });
  try {
    await settle(page, true);
    const first = await page.evaluate(() => __bw.inspect());
    const n = first.sc.pages, seen = [];
    if (first.sc.repoCount !== MANY.repos.length) fail("pages", `repoCount ${first.sc.repoCount}`);
    for (let p = 0; p < n; p++) {
      const v = p === 0 ? first : await page.evaluate(() => __bw.inspect());
      layoutChecks(v, size, (k, m) => fail(k, `page ${v.sc.page + 1}/${n}: ${m}`), { overlap: checkOverlap(style) });
      seen.push(...v.sc.lanes);
      await page.clock.runFor(20000);
      await page.clock.runFor(200);
    }
    const want = MANY.repos.map(r => r.id);
    if (JSON.stringify(seen.slice().sort()) !== JSON.stringify(want.slice().sort())) fail("pages", `repos seen across ${n} pages: ${seen.length} of ${want.length}`);
    if (n > 1 && !first.texts.some(t => t.s.includes("1/" + n))) fail("pages", `no "1/${n}" page counter in the header`);
    note(`${n} page${n > 1 ? "s" : ""}, ${first.sc.lanes.length} lanes on the first`);
  } finally {
    for (const e of errors) fail("console", e);
    await ctx.close();
  }
}

// scroll: twelve repos, the scroll layout. Every lane is in the one column; the
// automatic scroll pans from the top to the bottom, so every lane comes into view.
async function scroll(browser, size, style, fail, note) {
  const at = Date.parse(MANY.generated_at);
  const eng = isEngine(style);
  const { ctx, page, errors } = await openTV(browser, size, `style=${style}${eng ? "&scene=" + LINES_PACK : ""}&layout=scroll&state=__state.json&now=state`, { state: eng ? MANY_P : MANY, clock: at });
  try {
    await settle(page, true);
    const v = await page.evaluate(() => __bw.inspect());
    layoutChecks(v, size, fail, { scroll: true, overlap: checkOverlap(style) });
    if (!v.composite) fail("scroll", "not drawn as a scrolling column");
    if (v.sc.lanes.length !== MANY.repos.length) fail("scroll", `${v.sc.lanes.length} of ${MANY.repos.length} lanes in the column`);
    const hdr = v.r.header, fh = v.r.H - v.r.foot, win = v.cv[1] - hdr - fh, travel = Math.max(0, v.r.foot - hdr - win);
    if (win < 40) fail("scroll", `lanes window only ${win} scene px tall`);
    // 12 s pause, then the pan (18 CSS px a second), then 12 s at the bottom.
    const css = v.rect.h / v.cv[1], secs = 12 + travel * css / 18 + 3;
    await page.evaluate(() => { __bw.blits = []; });
    for (let s = 0; s < secs; s += 5) await page.clock.runFor(5000);
    const ys = (await page.evaluate(() => __bw.blitsAt())).filter(y => y >= hdr && y < v.r.foot); // the lanes part of each frame (not the header or footer)
    const lo = Math.min(...ys) - hdr, hi = Math.max(...ys) - hdr;
    if (travel > 0 && (lo > 0.5 || hi < travel - 0.5)) fail("scroll", `scrolled ${lo.toFixed(0)}..${hi.toFixed(0)} of 0..${travel}: some lanes never shown`);
    if (travel === 0 && hi > 0.5) fail("scroll", "scrolls although everything fits");
    note(`column ${v.r.foot - hdr} px, window ${win} px, travel ${travel} px`);
  } finally {
    for (const e of errors) fail("console", e);
    await ctx.close();
  }
}

// view: a view's state passes every layout check and the header names the view; and
// against the server (state-file mode has no views) ?view= on the page goes on to the
// state and stream requests, which answer with the unknown-view notice: no lanes, the
// empty board's message saying so.
async function view(browser, size, style, fail, note) {
  const at = Date.parse(VIEWED.generated_at);
  const scene = isEngine(style) ? "&scene=" + LINES_PACK : "";
  let { ctx, page, errors } = await openTV(browser, size, `style=${style}${scene}&state=__state.json&now=state&t=3.3`, { state: isEngine(style) ? withPack(VIEWED) : VIEWED, clock: at });
  try {
    await settle(page, true);
    const v = await page.evaluate(() => __bw.inspect());
    layoutChecks(v, size, fail, {});
    if (v.sc.repoCount !== 3) fail("view", `${v.sc.repoCount} lanes, want the view's 3`);
    if (!v.texts.some(t => t.s === "platform" && t.y + t.h <= v.r.header + 1)) fail("view", "the header does not name the view");
  } finally {
    for (const e of errors) fail("console", e);
    await ctx.close();
  }
  const asked = [];
  ({ ctx, page, errors } = await openTV(browser, size, `style=${style}${scene}&view=nope&t=3.3`, {
    onRequest: r => { if (/\/api\/v1\/(stream|state)/.test(r.url())) asked.push(new URL(r.url()).pathname + new URL(r.url()).search); },
  }));
  try {
    await settle(page);
    // The first frame may be drawn before the stream's state (with the unknown-view
    // notice) arrives, and at 16K a Ledger frame takes seconds in software rendering:
    // wait for the frame that has the message, up to 60 s, not a fixed 300 ms.
    let v = null;
    for (let i = 0; i < 200; i++) {
      await sleep(300);
      v = await page.evaluate(() => __bw.inspect());
      if (v.sc.repoCount === 0 && v.texts.some(t => t.s.includes("view does not exist"))) break;
    }
    if (v.sc.repoCount !== 0) fail("view", `unknown view shows ${v.sc.repoCount} lanes`);
    if (!v.texts.some(t => t.s.includes("view does not exist"))) fail("view", "no unknown-view message");
    if (!asked.length || asked.some(u => !u.endsWith("?view=nope"))) fail("view", `requests without the view: ${asked.join(" ")}`);
    note(`asked ${asked.join(" ")}`);
  } finally {
    for (const e of errors) fail("console", e);
    await ctx.close();
  }
}

// markers: the markers sample, frozen: every layout check, and no marker text on top of
// other text (or another marker's). Text boxes are a whole font cell tall, so two lines
// that merely touch are allowed (up to 2 scene px of overlap in height).
async function markers(browser, size, style, fail, note) {
  const at = Date.parse(MARKERS.generated_at);
  const eng = isEngine(style);
  const { ctx, page, errors } = await openTV(browser, size, `style=${style}${eng ? "&scene=" + LINES_PACK : ""}&state=__state.json&now=state&t=3.3`, { state: eng ? withPack(MARKERS) : MARKERS, clock: at });
  try {
    await settle(page, true);
    const v = await page.evaluate(() => __bw.inspect());
    const r = layoutChecks(v, size, fail, {});
    const k = r.k || 1, texts = v.texts.filter(t => t.s.trim()), marks = texts.filter(t => t.m);
    if (!marks.length) fail("markers", "no marker drawn");
    const hit = (a, b) => Math.min(a.x + a.w, b.x + b.w) - Math.max(a.x, b.x) > 0.5 * k && Math.min(a.y + a.h, b.y + b.h) - Math.max(a.y, b.y) > 2 * k;
    const bad = [];
    for (const a of marks) for (const b of texts) if (a !== b && !(b.m && texts.indexOf(b) < texts.indexOf(a)) && hit(a, b)) bad.push(`${JSON.stringify(a.s)} on ${JSON.stringify(b.s)}`);
    if (bad.length) fail("markers", `${bad.length} marker texts overlap other text: ${bad.slice(0, 4).join(", ")}`);
    note(`${marks.length} marker texts`);
  } finally {
    for (const e of errors) fail("console", e);
    await ctx.close();
  }
}

// os: every session's operating system as a word (?os=text), the widest of the three
// words on each name tag, frozen: every layout check, and no word on top of other text.
async function osText(browser, size, style, fail, note) {
  const at = Date.parse(OSTEXT.generated_at), eng = isEngine(style);
  const { ctx, page, errors } = await openTV(browser, size, `style=${style}${eng ? "&scene=" + LINES_PACK : ""}&os=text&state=__state.json&now=state&t=3.3`, { state: eng ? withPack(OSTEXT) : OSTEXT, clock: at });
  try {
    await settle(page, true);
    const v = await page.evaluate(() => __bw.inspect());
    const r = layoutChecks(v, size, fail, { overlap: checkOverlap(style) });
    const k = r.k || 1, texts = v.texts.filter(t => t.s.trim()), words = texts.filter(t => t.s === "linux");
    if (!words.length) fail("os", "no operating system drawn as a word");
    const bad = [];
    for (const a of words) for (const b of texts) if (a !== b && Math.min(a.x + a.w, b.x + b.w) - Math.max(a.x, b.x) > 0.5 * k && Math.min(a.y + a.h, b.y + b.h) - Math.max(a.y, b.y) > 2 * k) bad.push(JSON.stringify(b.s));
    if (bad.length) fail("os", `the word overlaps ${bad.slice(0, 4).join(", ")}`);
    // Ledger: nothing in the lanes runs past the cards' edges (6 scene pixels in).
    if (isLedger(style)) {
      const past = texts.filter(t => t.y >= v.r.header && t.y < v.r.foot && (t.x < 6 || t.x + t.w > v.cv[0] - 6));
      if (past.length) fail("os", `past the card's edge: ${past.slice(0, 4).map(t => JSON.stringify(t.s)).join(", ")}`);
    }
    note(`${words.length} words`);
  } finally {
    for (const e of errors) fail("console", e);
    await ctx.close();
  }
}

// short: short branches at the end of their lanes (SHORT), on every page. Every marker that
// signals a problem or an action needed is drawn, as words or as an icon; no name, marker
// or session words are cut by the edge or on top of each other. In Pipeworks, Branch Line
// and Ledger's bands also with branch names after the tip (branch_label "end"). And a
// marker keeps its form as its minutes go by.
async function short(browser, size, style, fail, note) {
  const eng = isEngine(style), at = Date.parse(SHORT.generated_at), PROBLEMS = ["conflict", "blocked", "changes", "review"];
  const WORDS = { conflict: /^conflict$/, blocked: /^blocked$/, changes: /^changes requested$/, review: /^review/ };
  let seen = 0;
  for (const end of eng || columns(style) ? [false] : [false, true]) {
    const { ctx, page, errors } = await openTV(browser, size, `style=${style}${eng ? "&scene=" + LINES_PACK : ""}${end ? "&branch_label=end" : ""}&state=__state.json&now=state&t=3.3`, { state: eng ? withPack(SHORT) : SHORT, clock: at });
    const bad = (check, msg) => fail(check, (end ? "names after the tip: " : "") + msg);
    try {
      await settle(page, true);
      let v = await page.evaluate(() => __bw.inspect());
      for (let p = 0, n = v.sc.pages; p < n; p++) {
        if (p) { await page.clock.runFor(20000); await page.clock.runFor(200); v = await page.evaluate(() => __bw.inspect()); }
        layoutChecks(v, size, bad, { overlap: true });
        const inLane = v.texts.filter(t => t.y >= v.r.header && t.y < v.r.foot), W = v.cv[0];
        // What should be there, from the state itself, for the branches this page draws.
        const want = {};
        const need = k => { want[k] = (want[k] || 0) + 1; };
        for (const b of v.branches) {
          const s = SHORT.repos.find(r => r.id === b.lane).branches.find(x => x.name === b.name), pr = s.pr || {};
          if (pr.conflict) need("conflict");
          if (pr.blocked) need("blocked");
          if (pr.review === "changes") need("changes");
          if (pr.review === "requested") need("review");
          if (s.ci === "fail" && isLedger(style)) need("ci-fail"); // (the pixel styles' lamp is not text or a sprite)
          if (b.state === "waiting") need("waiting");
        }
        const icons = inLane.filter(t => t.kind), byIcon = icons.some(t => PROBLEMS.includes(t.kind));
        for (const [k, w] of Object.entries(want)) {
          const got = k === "waiting" ? inLane.filter(t => /^(!|needs approval|approve\?)$/.test(t.s)).length
            : byIcon || !WORDS[k] ? icons.filter(t => t.kind === k).length : inLane.filter(t => t.m && WORDS[k].test(t.s)).length;
          if (got < w) bad("dropped", `${got} of ${w} "${k}" markers drawn`);
          seen += got;
        }
        // Icons: inside the screen, and on no text but their own.
        const edge = isLedger(style) ? 6 : 0; // Ledger: the card's edge
        const out = inLane.filter(t => (t.s.trim() || t.kind) && (t.x < edge - 0.01 || t.x + t.w > W - edge + 0.01));
        if (out.length) bad("edge", `past the lane's end: ${out.slice(0, 4).map(t => JSON.stringify(t.s || t.kind)).join(", ")}`);
        for (const a of icons) {
          const b = inLane.find(b => b !== a && !(b.m && !b.kind) && (b.kind || b.s.trim()) && Math.min(a.x + a.w, b.x + b.w) - Math.max(a.x, b.x) > 1 && Math.min(a.y + a.h, b.y + b.h) - Math.max(a.y, b.y) > 1);
          if (b) bad("overlap", `the ${a.kind} marker is on ${JSON.stringify(b.s || b.kind)}`);
        }
      }
      // The same choice whatever the minutes say, for any room.
      const flicker = await page.evaluate(() => {
        for (let room = 20; room < 200; room++) {
          const f = ["0m", "1m", "9m", "10m", "11m", "17m", "44m", "59m", "1h", "26h", "3d"].map(text => BWMarkers.fitBranch([{ k: "conflict" }, { k: "review", text }], 90, 40, room)).map(f => f.marks.map(m => m.k + !!m.short) + "/" + f.nameMax);
          if (f.some(x => x !== f[0])) return `in ${room} px: ${f.join(" ")}`;
        }
        return "";
      });
      if (flicker) bad("flicker", `markers change as the minutes go by, ${flicker}`);
    } finally {
      for (const e of errors) bad("console", e);
      await ctx.close();
    }
  }
  note(`${seen} problem markers`);
}

// ---------------------------------------------------------------- run
const SCENARIOS = [["office", async (b, size, style, fail, note) => { await office(b, size, style, fail, note); if (isLedger(style) && !columns(style)) await scrollGap(b, size, style, fail); }], ["pages", pages], ["scroll", scroll], ["markers", markers], ["view", view], ["os", osText], ["short", short]];
(async () => {
  const results = [];
  let failed = 0, known = 0, gone = 0, ran = 0;
  const skipped = [];
  const t0 = Date.now();
  await startServer();
  const browser = await chromium.launch({ executablePath: CHROME, args: ["--no-sandbox"] });
  try {
    for (const size of sizes) {
      const ts = Date.now(), hit = new Set();
      let peak = 0;
      const styles = STYLES.filter(st => runs(size, st));
      const left = STYLES.filter(st => !inSet(size, st)); // heavy runs; another part's are not listed
      console.log(`${size.name}: ${size.w}x${size.h} @${size.dpr} (${Math.round(size.w * size.dpr)}x${Math.round(size.h * size.dpr)} device px)` +
        (left.length ? `; not here: ${left.join(", ")} (heavy: --sizes heavy)` : ""));
      for (const st of left) skipped.push(`${st}@${size.name}`);
      for (const style of styles) for (const [name, fn] of SCENARIOS) {
        if (name === "scroll" && columns(style)) continue; // always pages
        ran++;
        const msgs = [], notes = [];
        const fail = (check, msg) => msgs.push({ check, msg });
        try { await fn(browser, size, style, fail, s => notes.push(s)); }
        catch (e) { fail("run", e.message.split("\n")[0]); }
        peak = Math.max(peak, browserRSS());
        let bad = 0;
        for (const m of msgs) {
          const k = isKnown(size.name, style, m.check, m.msg);
          if (k) { known++; hit.add(k); m.known = k.why; console.log(`  known  ${style} ${name} ${m.check}: ${m.msg} [${k.why}]`); }
          else { failed++; bad++; console.log(`  FAIL   ${style} ${name} ${m.check}: ${m.msg}`); }
        }
        if (!bad) console.log(`  ok     ${style} ${name}  ${notes.join(" ")}`);
        results.push({ size: size.name, style, scenario: name, fails: msgs, notes });
      }
      for (const k of KNOWN) if (k.size !== "*" && k.size.split("|").includes(size.name) && !hit.has(k)) { gone++; console.log(`  note   known gap "${k.why}" did not happen at ${size.name}: take it off KNOWN once it is fixed everywhere`); }
      console.log(`  ${((Date.now() - ts) / 1000).toFixed(1)} s, browser peak ${peak} MB`);
      results.push({ size: size.name, seconds: (Date.now() - ts) / 1000, peakMB: peak });
    }
  } finally {
    await browser.close();
    await stopServer();
  }
  if (JSON_OUT) fs.writeFileSync(JSON_OUT, JSON.stringify(results, null, 2));
  console.log(`\n${PART ? `part ${PART.k} of ${PART.n}: ` : ""}${sizes.length} sizes x ${STYLES.length} styles x ${SCENARIOS.length} scenarios (up and down: ${SCENARIOS.length - 1}), ${ran} runs` +
    (skipped.length ? ` (heavy, left for --sizes heavy: ${skipped.join(", ")})` : "") +
    ` in ${((Date.now() - t0) / 1000).toFixed(0)} s: ${failed} failed, ${known} known${gone ? `, ${gone} known gaps did not happen` : ""}`);
  process.exit(failed ? 1 : 0);
})().catch(async e => { console.error(e); await stopServer(); process.exit(1); });
