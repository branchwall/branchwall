#!/usr/bin/env node
"use strict";
// Re-makes the screenshots in docs/shots/ from the current code and the
// sample states. See tools/shots/README.md.
//
//   go build -o /tmp/bw-server ./cmd/branchwall-server
//   NODE_PATH=<dir with playwright-core> node tools/shots/shots.js \
//     --server /tmp/bw-server --chrome <path to chrome> [--port 18350] [--only tv,crops,sheets,settings] [--out <repo root>]
//
// It starts its own server (twice: once without an admin password for the
// first settings shot) with a throw-away data directory, seeds it through the
// admin and agent APIs, and kills it at the end. Nothing else is touched.

const { chromium } = require("playwright-core");
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const args = process.argv.slice(2);
const opt = (name, def) => { const i = args.indexOf("--" + name); return i >= 0 ? args[i + 1] : def; };
const ROOT = path.resolve(opt("out", path.join(__dirname, "..", "..")));
const SERVER = opt("server", "");
const CHROME = opt("chrome", "");
const PORT = Number(opt("port", "18350"));
const ONLY = new Set((opt("only", "tv,crops,sheets,settings")).split(","));
const BASE = `http://127.0.0.1:${PORT}`;
const PASSWORD = "branchwall-shots";
const TV = path.join(ROOT, "docs/shots/tv"), SET = path.join(ROOT, "docs/shots/settings");
if (!SERVER || !CHROME) { console.error("usage: shots.js --server <branchwall-server binary> --chrome <chrome binary> [--port N] [--only groups]"); process.exit(2); }

const sleep = ms => new Promise(r => setTimeout(r, ms));
const clone = o => JSON.parse(JSON.stringify(o));
const sample = name => JSON.parse(fs.readFileSync(path.join(ROOT, "web/tv", name), "utf8"));

// ---------------------------------------------------------------- server
let srv = null, dataDir = null;
async function startServer(withPassword) {
  dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "bw-shots-"));
  const env = Object.assign({}, process.env, { BRANCHWALL_ADMIN_PASSWORD: withPassword ? PASSWORD : "" });
  for (const k of Object.keys(env)) if (k.startsWith("BRANCHWALL_") && k !== "BRANCHWALL_ADMIN_PASSWORD") delete env[k];
  srv = spawn(SERVER, ["--listen", `127.0.0.1:${PORT}`, "--data", dataDir], { env, stdio: ["ignore", "ignore", "pipe"] });
  srv.stderr.on("data", () => {});
  for (let i = 0; i < 100; i++) {
    try { if ((await fetch(BASE + "/healthz")).ok) return; } catch (e) { /* not up yet */ }
    await sleep(100);
  }
  throw new Error("server did not start on " + BASE);
}
async function stopServer() {
  if (!srv) return;
  srv.kill("SIGTERM");
  await new Promise(r => srv.once("exit", r));
  srv = null;
  fs.rmSync(dataDir, { recursive: true, force: true });
}

// Admin API through Node's fetch, with the session cookie.
let cookie = "";
async function api(method, p, body, type) {
  const headers = { Accept: "application/json", Cookie: cookie };
  if (method !== "GET") headers["X-Branchwall"] = "1";
  if (body !== undefined) headers["Content-Type"] = type || "application/json";
  const r = await fetch(BASE + "/admin/api/" + p, { method, headers, body: body === undefined ? undefined : (type ? body : JSON.stringify(body)) });
  const set = r.headers.get("set-cookie");
  if (set) cookie = set.split(";")[0];
  const text = await r.text();
  if (!r.ok) throw new Error(`${method} ${p}: ${r.status} ${text}`);
  return text ? JSON.parse(text) : null;
}
async function events(token, evs) {
  const r = await fetch(BASE + "/api/v1/events", {
    method: "POST", headers: { Authorization: "Bearer " + token, "Content-Type": "application/json" },
    body: JSON.stringify({ v: 1, events: evs }),
  });
  if (r.status !== 202) throw new Error("events: " + r.status + " " + await r.text());
}

// ---------------------------------------------------------------- browser helpers
let browser = null;
async function newPage(viewport, scale) {
  const ctx = await browser.newContext({ viewport, deviceScaleFactor: scale || 1 });
  const page = await ctx.newPage();
  page.on("pageerror", e => console.warn("  pageerror:", e.message));
  return page;
}
const done = f => console.log("  " + path.relative(ROOT, f));

// compose draws PNG buffers onto one canvas in the browser and returns a PNG buffer.
// parts: [{ png, x, y }], labels: [{ text, x, y, color, size }].
async function compose(W, H, bg, parts, labels) {
  const page = await newPage({ width: 800, height: 600 });
  const out = await page.evaluate(async ({ W, H, bg, parts, labels }) => {
    const c = document.createElement("canvas"); c.width = W; c.height = H;
    const g = c.getContext("2d"); g.imageSmoothingEnabled = false;
    g.fillStyle = bg; g.fillRect(0, 0, W, H);
    for (const p of parts) {
      const img = new Image(); img.src = "data:image/png;base64," + p.png; await img.decode();
      if (p.w) { g.imageSmoothingEnabled = true; g.imageSmoothingQuality = "high"; g.drawImage(img, p.x, p.y, p.w, p.h); g.imageSmoothingEnabled = false; }
      else g.drawImage(img, p.x, p.y);
    }
    for (const l of labels || []) { g.fillStyle = l.color || "#c8d0de"; g.font = (l.size || 13) + "px sans-serif"; g.textBaseline = "top"; g.fillText(l.text, l.x, l.y); }
    return c.toDataURL("image/png").split(",")[1];
  }, { W, H, bg, parts: parts.map(p => ({ png: p.png.toString("base64"), x: p.x, y: p.y, w: p.w, h: p.h })), labels });
  await page.context().close();
  return Buffer.from(out, "base64");
}

// ---------------------------------------------------------------- states
// The crowded state: a long repo name, sessions on main and detached, more
// sessions than fit, an empty repo, more people than the header shows and
// more odd jobs than the corner holds. Two pages of lanes.
function crowdedState() {
  const s = sample("sample-state.json");
  const [front, api, mobile, firmware] = s.repos;
  const at = s.generated_at, ago = m => new Date(Date.parse(at) - m * 60000).toISOString().replace(".000", "");
  const id = "github.com/acme/a-repository-with-a-really-quite-long-name";
  const commits = front.commits.slice(-30);
  const br = (name, k, ahead) => ({ name, base: "main", fork_sha: commits[k].sha, ahead, behind: 0, ci: "", pushed: true, last_at: ago(5) });
  let n = 0;
  const ses = (person, branch, state, extra) => Object.assign({ id: "c0ffee" + String(++n).padStart(6, "0"), person, repo: id, branch, state, since: ago(4 + n), last_event: ago(1), os: "linux", remote: false, subagents: 0 }, extra || {});
  const long = {
    id, name: "a-repository-with-a-really-quite-long-name", nick: "", trunk: "main", trunk_ci: "", updated: at,
    commits, tags: [],
    branches: [br("feat/x", 20, 9), br("feat/y", 10, 7), br("feat/z", 14, 4), br("feat/w", 6, 3)],
    sessions: [
      ses("alex", "", "working"), ses("priya", "feat/y", "working", { os: "macos" }), ses("mei", "main", "working", { os: "macos" }),
      ses("sam", "feat/x", "waiting", { os: "macos" }), ses("sam", "feat/x", "working"), ses("jo", "feat/z", "working"), ses("alex", "feat/w", "thinking"),
    ],
  };
  const bare = { id: "github.com/acme/bare", name: "bare", nick: "", trunk: "main", trunk_ci: "", updated: at, commits: commits.slice(-2), tags: [], branches: [], sessions: [] };
  s.repos = [long, api, bare, front, mobile, firmware];
  s.people.bartholomew = { name: "bartholomew", color: "#3fe0c8" };
  s.people.nobody = { name: "nobody", color: "#ff9a3c" };
  s.people.kim = { name: "kim", color: "#eef2f8" };
  s.oddjobs[0] = Object.assign({}, s.oddjobs[0], { person: "bartholomew", os: "linux" });
  s.oddjobs.push(Object.assign({}, s.oddjobs[1], { id: "0dd0000000a1", person: "nobody", folder: "tmp" }));
  s.oddjobs.push(Object.assign({}, s.oddjobs[1], { id: "0dd0000000a2", person: "kim", folder: "sandbox" }));
  return s;
}
// ---------------------------------------------------------------- TV shots (1920x1080; opts.viewport for others)
async function tvShot(file, q, opts) {
  opts = opts || {};
  const page = await newPage(opts.viewport || { width: 1920, height: 1080 });
  if (opts.state) {
    const body = JSON.stringify(opts.state);
    await page.route("**/tv/__state.json*", r => r.fulfill({ contentType: "application/json", body }));
    q = q.replace("STATE", "__state.json");
  }
  if (opts.offline) {
    await page.clock.install({ time: new Date(opts.offline) });
  }
  await page.goto(`${BASE}/tv/?${q}`);
  await page.waitForTimeout(1500);
  if (opts.offline) {
    // The state stops coming: after 30 s the page shows "offline since".
    await page.route("**/tv/*.json*", r => r.abort());
    await page.clock.runFor(36000);
    await page.waitForTimeout(500);
  }
  const png = await page.screenshot(opts.clip ? { clip: opts.clip } : {});
  await page.context().close();
  if (file) { fs.writeFileSync(file, png); done(file); }
  return png;
}
const OFFICE = "state=sample-state.json&now=state&t=3.3";

async function tvShots() {
  console.log("tv:");
  const generated = sample("sample-state.json").generated_at;
  for (const style of ["pipes", "rail"]) {
    const s = `style=${style}&`;
    const office = await tvShot(`${TV}/${style}-1-office.png`, s + OFFICE);
    // The settings page's scene-style pictures (web/settings/img/), a fifth of the size.
    const thumb = path.join(ROOT, "web/settings/img", style + ".png");
    fs.writeFileSync(thumb, await compose(384, 216, "#000000", [{ png: office, x: 0, y: 0, w: 384, h: 216 }])); done(thumb);
    await tvShot(`${TV}/${style}-2-after-hours.png`, s + "state=samples/quiet.json&now=state&t=3.3");
    await tvShot(`${TV}/${style}-4-develop-ahead.png`, s + "state=samples/gitflow.json&now=state&t=3.3");
    await tvShot(`${TV}/${style}-6-how-to-read-it.png`, s + OFFICE + "&view=guide");
    // The usual zoom, so the lanes spill onto a second page.
    await tvShot(`${TV}/${style}-8-crowded-paged.png`, s + `state=STATE&now=state&t=3.3&zoom=${style === "pipes" ? 3 : 2}`, { state: crowdedState() });
    // A TV hung on its side: the portrait layout (web/tv/README.md, Orientation).
    await tvShot(`${TV}/${style}-10-portrait.png`, s + OFFICE, { viewport: { width: 1080, height: 1920 } });
    for (const w of ["bolt", "digby"]) {
      const k = style === "rail" ? 3 : 4;
      await tvShot(`${TV}/workers-${w}-${k}-${style}-office.png`, s + OFFICE + "&workers=" + w);
    }
  }
  // Ledger, the default style: dark, and light with its lanes going up. Its settings picture
  // is scaled smoothly, as it is drawn.
  const ledger = await tvShot(`${TV}/ledger-1-office.png`, "style=ledger&" + OFFICE);
  const lthumb = path.join(ROOT, "web/settings/img/ledger.png");
  fs.writeFileSync(lthumb, await compose(384, 216, "#000000", [{ png: ledger, x: 0, y: 0, w: 384, h: 216 }])); done(lthumb);
  await tvShot(`${TV}/ledger-2-light-up.png`, "style=ledger&theme=light&direction=up&" + OFFICE);
  await tvShot(`${TV}/pipes-9-offline.png`, "style=pipes&state=sample-state.json&now=state", { offline: generated });
  await tvShot(`${TV}/rail-9-workers-original.png`, "style=rail&" + OFFICE + "&workers=peg");
}

// ---------------------------------------------------------------- crops: built-in scene vs the template pack
async function installPacks() {
  const zip = Buffer.from(await (await fetch(BASE + "/settings/pack-template.zip")).arrayBuffer());
  await api("POST", "packs", zip, "application/zip");
  // An edited copy of the template: the pump house roof painted blue.
  const dir = path.join(dataDir, "packs");
  const src = fs.readdirSync(dir).find(d => d.startsWith("peg-pixel"));
  const dst = path.join(dir, "blue-roof");
  fs.mkdirSync(dst, { recursive: true });
  for (const f of fs.readdirSync(path.join(dir, src))) fs.copyFileSync(path.join(dir, src, f), path.join(dst, f));
  const pj = JSON.parse(fs.readFileSync(path.join(dst, "pack.json"), "utf8"));
  pj.id = "blue-roof"; pj.name = "Blue roof"; delete pj.workers;
  fs.writeFileSync(path.join(dst, "pack.json"), JSON.stringify(pj, null, 2));
  const page = await newPage({ width: 400, height: 300 });
  const png = await page.evaluate(async b64 => {
    const img = new Image(); img.src = "data:image/png;base64," + b64; await img.decode();
    const c = document.createElement("canvas"); c.width = img.width; c.height = img.height;
    const g = c.getContext("2d"); g.drawImage(img, 0, 0);
    const d = g.getImageData(0, 0, c.width, 48);
    const map = { "4a2e30": [31, 63, 122], "7a4a44": [61, 123, 224], "6c4240": [47, 99, 192] };
    for (let i = 0; i < d.data.length; i += 4) {
      const k = [0, 1, 2].map(j => d.data[i + j].toString(16).padStart(2, "0")).join("");
      if (map[k]) [d.data[i], d.data[i + 1], d.data[i + 2]] = map[k];
    }
    g.putImageData(d, 0, 0);
    return c.toDataURL("image/png").split(",")[1];
  }, fs.readFileSync(path.join(dst, "scene-pipes.png")).toString("base64"));
  await page.context().close();
  fs.writeFileSync(path.join(dst, "scene-pipes.png"), Buffer.from(png, "base64"));
  await api("POST", "packs/rescan");
}
async function crops() {
  console.log("crops:");
  await installPacks();
  const pair = async (file, style, clip, packA, packB) => {
    const a = await tvShot(null, `style=${style}&${OFFICE}&scene=${packA}`, { clip });
    const b = await tvShot(null, `style=${style}&${OFFICE}&scene=${packB}`, { clip });
    fs.writeFileSync(file, await compose(clip.width * 2 + 8, clip.height, "#000000", [{ png: a, x: 0, y: 0 }, { png: b, x: clip.width + 8, y: 0 }]));
    done(file);
  };
  await pair(`${TV}/packs-1-pipes-compare.png`, "pipes", { x: 0, y: 50, width: 960, height: 380 }, "", "peg-pixel");
  await pair(`${TV}/packs-2-rail-compare.png`, "rail", { x: 0, y: 250, width: 960, height: 400 }, "", "peg-pixel");
  await pair(`${TV}/packs-4-pipes-edited.png`, "pipes", { x: 0, y: 250, width: 960, height: 200 }, "peg-pixel", "blue-roof");
}

// ---------------------------------------------------------------- pose sheets
// Each row is one design at one size; each panel is one state, drawn with the
// design's own functions from web/tv/ and scaled up.
async function sheet(file, rows, k) {
  const page = await newPage({ width: 800, height: 600 });
  await page.goto(BASE + "/tv/?view=states&t=1");
  await page.waitForTimeout(800);
  const png = await page.evaluate(async ({ rows, k }) => {
    // view=states has already loaded every design through BWWorkers.
    for (let i = 0; i < 50 && typeof drawPetL !== "function"; i++) await new Promise(r => setTimeout(r, 100));
    const panels = [["working", 56], ["thinking", 56], ["waiting", 56], ["your turn", 56], ["asleep", 56], ["sub-agents", 174]];
    const PH = 44, GAP = 4, TOP = 30, ROWH = PH * k + 56;
    const W = 20 + panels.reduce((a, p) => a + p[1] * k + GAP * k, 0), H = TOP + rows.length * ROWH;
    const big = document.createElement("canvas"); big.width = W; big.height = H;
    const bg = big.getContext("2d"); bg.imageSmoothingEnabled = false;
    bg.fillStyle = "#0a0e18"; bg.fillRect(0, 0, W, H);
    const t = 1.3;
    rows.forEach((row, ri) => {
      BWWorkers.use(row.design);
      const rail = row.size === "rail";
      const P = rail ? { pet: drawPetL, mini: drawMiniL, w: 19, h: 15, wait: "flag" } : { pet: drawPet, mini: drawMini, w: 15, h: 11, wait: "wave" };
      const y0 = TOP + ri * ROWH;
      bg.fillStyle = "#ffe58a"; bg.font = "13px sans-serif"; bg.textBaseline = "top"; bg.fillText(row.label, 20, y0 - 14);
      let x0 = 20;
      panels.forEach(([name, pw], pi) => {
        const c = document.createElement("canvas"); c.width = pw; c.height = PH;
        withCtx(c.getContext("2d"), () => {
          R(0, 0, pw, PH, "#1b2b22");
          const gy = PH - 8; // ground line: feet stand on gy
          // a short length of track (rail) or pipe (pipes) under everything
          if (rail) { for (let x = 1; x < pw; x += 4) R(x, gy + 1, 2, 4, "#5b3a24"); R(0, gy + 1, pw, 1, "#c7ccd6"); R(0, gy + 4, pw, 1, "#c7ccd6"); }
          else { R(0, gy + 1, pw, 3, "#9aa6b6"); R(0, gy + 1, pw, 1, "#d8e0ea"); for (let x = 3; x < pw; x += 8) R(x, gy, 1, 5, "#6d7987"); }
          const col = row.colors[pi % row.colors.length];
          const x = Math.round((pw - P.w) / 2) + 2, y = gy - P.h + 1;
          if (name === "working") P.pet(x, y, col, "hammer", t, 0.3);
          else if (name === "thinking") {
            P.pet(x, y, col, "think", t, 0.3);
            R(x + 3, y - 12, 13, 9, "#0c0f17"); R(x + 4, y - 11, 11, 7, "#fff8dc"); for (let d = 0; d < 3; d++) R(x + 6 + d * 3, y - 8, 2, 2, "#5a6070");
          } else if (name === "waiting") {
            g.fillStyle = "rgba(255,216,74,0.16)"; g.fillRect(x - 8, y - 8, P.w + 16, P.h + 12);
            P.pet(x, y, col, P.wait, t, 0.3);
            R(x + 7, y - 16, 7, 11, "#0c0f17"); R(x + 8, y - 15, 5, 9, "#fff8dc"); R(x + 10, y - 14, 1, 5, "#d8352a"); R(x + 10, y - 8, 1, 1, "#d8352a");
          } else if (name === "your turn") P.pet(x, y, col, "sit", t, 0.3);
          else if (name === "asleep") P.pet(x, y, col, "asleep", t, 0.3);
          else {
            const my = gy - (rail ? 8 : 6);
            P.mini(30, my, col, t, 0, true, 1); P.mini(90, my, col, t, 0.4, false, -1);
            P.pet(pw - P.w - 14, y, col, "hammer", t, 0.6);
          }
        });
        bg.fillStyle = "#c8d0de"; bg.font = "11px sans-serif"; bg.fillText(name, x0, y0 + 2);
        bg.drawImage(c, x0, y0 + 16, pw * k, PH * k);
        x0 += pw * k + GAP * k;
      });
    });
    return big.toDataURL("image/png").split(",")[1];
  }, { rows, k });
  await page.context().close();
  fs.writeFileSync(file, Buffer.from(png, "base64"));
  done(file);
}
async function sheets() {
  console.log("sheets:");
  const colors = ["#4fb3ff", "#ff7fb0", "#7bdc6a", "#4fb3ff", "#ffd447", "#c27bff"];
  await sheet(`${TV}/workers-all-compare.png`, [
    { label: "Peg (Claude Code and other tools)", design: "peg", size: "rail", colors },
    { label: "Bolt (OpenAI Codex)", design: "bolt", size: "rail", colors },
    { label: "Digby (GitHub Copilot)", design: "digby", size: "rail", colors },
  ], 4);
  await sheet(`${TV}/workers-original-1-compare.png`, [
    { label: "Peg, railway size", design: "peg", size: "rail", colors },
    { label: "Peg, pipes size", design: "peg", size: "pipes", colors },
  ], 5);
}

// ---------------------------------------------------------------- settings page
async function signIn(page) {
  await page.goto(BASE + "/settings/");
  await page.fill("#password", PASSWORD);
  await page.press("#password", "Enter");
  await page.waitForSelector("#tabs:not([hidden])");
}
async function settingsShots() {
  console.log("settings:");
  // 0: no admin password set.
  await stopServer(); await startServer(false);
  {
    const page = await newPage({ width: 1280, height: 800 });
    await page.goto(BASE + "/settings/"); await page.waitForTimeout(600);
    await page.screenshot({ path: `${SET}/desktop-0-no-password.png` }); done(`${SET}/desktop-0-no-password.png`);
    await page.context().close();
  }
  await stopServer(); await startServer(true);
  await api("POST", "login", { password: PASSWORD });

  const views = [["desktop", { width: 1280, height: 800 }], ["phone", { width: 390, height: 844 }]];
  // 1: wrong password.
  for (const [v, vp] of views) {
    const page = await newPage(vp);
    await page.goto(BASE + "/settings/");
    await page.fill("#password", "hunter2"); await page.press("#password", "Enter");
    await page.waitForSelector("#signin-error:not([hidden])"); await page.waitForTimeout(300);
    await page.screenshot({ path: `${SET}/${v}-1-signin-error.png` }); done(`${SET}/${v}-1-signin-error.png`);
    await page.context().close();
  }

  // Seed: repos, people, tokens, some live sessions.
  await api("PUT", "repos", [
    { id: "github.com/acme/orders_api", nick: "Orders API", trunk: "" },
    { id: "github.com/acme/storefront", nick: "Frontend", trunk: "" },
    { id: "github.com/acme/mobile_app", nick: "Mobile App", trunk: "" },
    { id: "github.com/acme/infra", nick: "Infra", trunk: "" },
    { id: "github.com/acme/fleet_firmware", nick: "Firmware", trunk: "" },
  ]);
  await api("PUT", "people/alex", { name: "Alex", color: "#4fb3ff" });
  await api("PUT", "people/sam", { name: "Sam", color: "#7bdc6a" });
  await api("PUT", "people/priya", { name: "Priya", color: "#c27bff" });
  const tok = {};
  tok.laptop = (await api("POST", "people/alex/tokens", { label: "laptop" })).token;
  tok.ssh = (await api("POST", "people/alex/tokens", { label: "ssh-box-1" })).token;
  tok.desktop = (await api("POST", "people/sam/tokens", { label: "desktop" })).token;
  const now = new Date().toISOString().replace(/\.\d+Z$/, "Z");
  const sid = k => k.repeat(64).slice(0, 64);
  await events(tok.laptop, [
    { session: sid("a1"), kind: "tool", repo: "github.com/acme/storefront", branch: "feat/product-list", os: "linux", remote: false, at: now },
    { session: sid("a2"), kind: "prompt", repo: "github.com/acme/mobile_app", branch: "spike/3d-viewer", os: "linux", remote: false, at: now },
  ]);
  await events(tok.ssh, [{ session: sid("a3"), kind: "tool", repo: "github.com/acme/orders_api", branch: "chore/node-24", os: "linux", remote: true, at: now }]);
  await events(tok.desktop, [
    { session: sid("b1"), kind: "permission", repo: "github.com/acme/storefront", branch: "fix/chart-overflow", os: "windows", remote: false, at: now },
    { session: sid("b2"), kind: "tool", repo: "github.com/acme/fleet_firmware", branch: "feat/imu-driver", os: "windows", remote: false, at: now },
    { session: sid("b3"), kind: "stop", folder: "scratch", os: "windows", remote: false, at: now },
  ]);

  for (const [v, vp] of views) {
    // Full-page shots from the top (a sticky header would otherwise be drawn
    // where the page was scrolled to); toasts hidden unless asked for.
    const shot = async (page, name, toast) => {
      const f = `${SET}/${v}-${name}.png`;
      await page.evaluate(toast => {
        document.documentElement.classList.toggle("shots-no-toast", !toast);
        if (!document.getElementById("shots-style")) document.head.insertAdjacentHTML("beforeend", "<style id=shots-style>.shots-no-toast .toast { visibility: hidden !important; }</style>");
        window.scrollTo(0, 0);
      }, !!toast);
      // Grow the window to the whole page, so sticky bars and dialogs sit
      // where they would on a tall screen.
      const h = await page.evaluate(() => document.documentElement.scrollHeight);
      await page.setViewportSize({ width: vp.width, height: Math.max(vp.height, h) });
      await page.waitForTimeout(250);
      await page.screenshot({ path: f }); done(f);
      await page.setViewportSize(vp);
    };
    const page = await newPage(vp);
    await signIn(page);
    // 2, 3: repos, being edited, then saved.
    await page.goto(BASE + "/settings/#repos"); await page.waitForSelector("#repo-list li");
    await page.fill("#repo-input", "acme/fleet_firmware"); await page.click("#repo-add button[type=submit]");
    await page.waitForSelector("#repo-add-error:not([hidden])");
    const trunk = page.locator("#repo-list li").first().locator(".trunk input");
    await trunk.fill("develop"); await trunk.focus(); await page.waitForTimeout(200);
    await shot(page, "2-repos-editing");
    await page.click("#repos-save"); await page.waitForSelector("#repos-dirty", { state: "hidden" }); await page.waitForTimeout(300);
    await page.locator("#repos-save").evaluate(b => b.blur());
    await shot(page, "3-repos-saved", true);
    await api("PUT", "repos", (await api("GET", "repos")).map(r => Object.assign(r, { trunk: "" })));

    // 4: adding a person.
    await page.goto(BASE + "/settings/#people"); await page.reload(); await page.waitForSelector(".person");
    await page.locator("#person-add-box summary").click();
    await page.fill("#new-name", "Mei Ling"); await page.fill("#new-id", "mei-ling");
    await page.locator('#person-add [aria-label^="Pink"]').click();
    await shot(page, "4-people-add");
    await page.locator("#person-add button[type=submit]").click();
    await page.waitForSelector("#person-mei-ling");
    // 5: a token just created, copied.
    const mei = page.locator("#person-mei-ling");
    await mei.locator("form.token-create input").fill("work laptop");
    await mei.locator("form.token-create button").click();
    await page.waitForSelector("#token-dialog[open]");
    await page.locator("#token-dialog button", { hasText: "Copy" }).last().click().catch(() => {});
    await page.waitForTimeout(300);
    await shot(page, "5-token-created");
    await page.locator("#token-dialog button.primary").click();
    await page.waitForSelector("#token-dialog:not([open])", { state: "attached" });
    // 6: confirm before revoking.
    await page.locator('[aria-label="Revoke token ssh-box-1"]').click();
    await page.waitForSelector("#confirm[open]"); await page.waitForTimeout(200);
    await shot(page, "6-confirm-revoke");
    await page.click("#confirm-ok"); await page.waitForSelector("#confirm:not([open])", { state: "attached" }); await page.waitForTimeout(400);
    // 7: the people list afterwards.
    await page.evaluate(() => window.scrollTo(0, 0)); await page.waitForTimeout(200);
    await shot(page, "7-people");
    // 8: display, with unsaved changes.
    await page.goto(BASE + "/settings/#display"); await page.waitForSelector("#workers-by-agent fieldset", { state: "attached" }); await page.waitForTimeout(800);
    // The time zone and dimming are in the Display page's Screen section.
    await page.click('a[data-sub="screen"]:visible'); await page.waitForSelector("#tz", { state: "visible" });
    await page.selectOption("#tz", "America/New_York");
    if (!(await page.isChecked("#dim-on"))) await page.check("#dim-on");
    await page.fill("#dim-from", "19:00"); await page.fill("#dim-until", "08:00");
    await page.locator("#display-save").focus(); await page.locator("#display-save").evaluate(b => b.blur());
    await page.waitForTimeout(300);
    await shot(page, "8-display");
    if (v === "desktop") {
      const f = `${SET}/display-workers.png`;
      // The Claude Code choices (Workers section), with the window grown so the sticky header stays out of the way.
      await page.click('a[data-sub="workers"]:visible'); await page.waitForSelector("#workers-by-agent fieldset", { state: "visible" });
      const h = await page.evaluate(() => document.documentElement.scrollHeight);
      await page.setViewportSize({ width: vp.width, height: h });
      await page.evaluate(() => window.scrollTo(0, 0));
      await page.locator("#workers-by-agent fieldset").first().screenshot({ path: f }); done(f);
      await page.setViewportSize(vp);
    }
    if (v === "desktop") {
      // The merge animation preview on a 3440x1440 screen (the Screen picker).
      const f = `${SET}/display-preview-screen.png`;
      await page.click('a[data-sub="animations"]:visible');
      const box = page.locator('.anim-preview[data-demo="merge"]');
      await box.locator("button", { hasText: "Preview" }).click();
      await box.locator("select").selectOption("ultrawide-3440");
      const frame = await (await box.locator('.tv-screen[data-screen="ultrawide-3440"] iframe').elementHandle()).contentFrame();
      await frame.waitForFunction(() => window.BWTV && BWTV.zoomNow() > 0);
      await box.locator("select").evaluate(el => el.blur());
      await page.waitForTimeout(1500);
      const h = await page.evaluate(() => document.documentElement.scrollHeight);
      await page.setViewportSize({ width: vp.width, height: h });
      await page.evaluate(() => window.scrollTo(0, 0));
      await box.locator("xpath=ancestor::div[contains(@class,'field')]").screenshot({ path: f }); done(f);
      await page.setViewportSize(vp);
      await box.locator("button", { hasText: "Hide preview" }).click();
    }
    await page.click("#display-revert");
    // 9: status.
    await page.goto(BASE + "/settings/#status"); await page.waitForTimeout(1200);
    await shot(page, "9-status");
    // A person's worker and a token's worker.
    if (v === "desktop") {
      await page.goto(BASE + "/settings/#people"); await page.waitForSelector("#person-alex");
      const sel = page.locator('[aria-label="Worker for token laptop"]');
      // The worker picker is a button that opens a list of the designs.
      await sel.click(); await page.locator("ul.design-list li[role=option]", { hasText: "Bolt" }).click(); await page.waitForTimeout(600);
      await page.locator("body").click({ position: { x: 5, y: 300 } });
      const f = `${SET}/people-worker.png`;
      await page.locator("#person-alex").screenshot({ path: f }); done(f);
    }
    await page.context().close();
    // Reset people for the next viewport.
    for (const p of await api("GET", "people")) if (p.id === "mei-ling") await api("DELETE", "people/mei-ling");
    for (const p of await api("GET", "people")) if (p.id === "alex") {
      if (!p.tokens.some(t => t.label === "ssh-box-1")) tok.ssh = (await api("POST", "people/alex/tokens", { label: "ssh-box-1" })).token;
      for (const t of p.tokens) await api("PUT", "tokens/" + t.id, { worker: "" });
    }
  }
}

(async () => {
  browser = await chromium.launch({ executablePath: CHROME, args: ["--no-sandbox"] });
  try {
    await startServer(true);
    await api("POST", "login", { password: PASSWORD });
    if (ONLY.has("tv")) await tvShots();
    if (ONLY.has("crops")) await crops();
    if (ONLY.has("sheets")) await sheets();
    if (ONLY.has("settings")) await settingsShots();
  } finally {
    await stopServer().catch(() => {});
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
