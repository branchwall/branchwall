// Records the animated README picture: docs/shots/tv/rail-1-office.gif.
//
// Needs playwright-core, a Chrome or Chromium, and ffmpeg. It serves web/
// itself, so no Branchwall server is needed:
//
//   CHROME=/path/to/chrome node tools/shots/gif.js [--style rail] [--seconds 6]
//
// The page's clock is driven by Playwright, so the motion is the same on
// every run (the file's bytes may differ slightly).
"use strict";
const { chromium } = require("playwright-core");
const { execFileSync } = require("child_process");
const fs = require("fs");
const http = require("http");
const os = require("os");
const path = require("path");

const arg = (name, def) => { const i = process.argv.indexOf("--" + name); return i > 0 ? process.argv[i + 1] : def; };
const STYLE = arg("style", "rail"), SECONDS = +arg("seconds", 6), FPS = 10, WIDTH = 960;
const ROOT = path.resolve(__dirname, "..", "..");
const WEB = path.join(ROOT, "web");
const OUT = path.join(ROOT, "docs/shots/tv", `${STYLE}-1-office.gif`);
const TYPES = { ".html": "text/html", ".js": "text/javascript", ".json": "application/json", ".png": "image/png", ".css": "text/css" };

(async () => {
  // A small static server for web/, on a free port.
  const server = http.createServer((req, res) => {
    const p = path.normalize(decodeURIComponent(new URL(req.url, "http://x").pathname));
    let f = path.join(WEB, p);
    if (!f.startsWith(WEB)) { res.writeHead(403); return res.end(); }
    if (fs.existsSync(f) && fs.statSync(f).isDirectory()) f = path.join(f, "index.html");
    fs.readFile(f, (err, data) => {
      if (err) { res.writeHead(404); return res.end(); }
      res.writeHead(200, { "Content-Type": TYPES[path.extname(f)] || "application/octet-stream" }); res.end(data);
    });
  });
  await new Promise(r => server.listen(0, "127.0.0.1", r));
  const base = `http://127.0.0.1:${server.address().port}`;

  const frames = fs.mkdtempSync(path.join(os.tmpdir(), "bw-gif-"));
  const browser = await chromium.launch({ executablePath: process.env.CHROME, args: ["--no-sandbox"] });
  const page = await (await browser.newContext({ viewport: { width: 1920, height: 1080 } })).newPage();
  page.on("pageerror", e => console.warn("  pageerror:", e.message));
  await page.clock.install({ time: new Date("2026-12-10T03:00:00Z") });
  await page.goto(`${base}/tv/?style=${STYLE}&state=sample-state.json&now=state`);
  await page.clock.runFor(2000); await page.waitForTimeout(800);
  for (let i = 0; i < SECONDS * FPS; i++) {
    await page.clock.runFor(1000 / FPS);
    await page.screenshot({ path: path.join(frames, `f${String(i).padStart(3, "0")}.png`) });
  }
  await browser.close(); server.close();

  // Half size with nearest-neighbour scaling keeps the pixel art sharp; one
  // palette for the whole loop, no dithering, only changed rectangles stored.
  execFileSync("ffmpeg", ["-loglevel", "error", "-y", "-framerate", String(FPS), "-i", path.join(frames, "f%03d.png"),
    "-vf", `scale=${WIDTH}:-1:flags=neighbor,split[a][b];[a]palettegen=max_colors=128:stats_mode=diff[p];[b][p]paletteuse=dither=none:diff_mode=rectangle`,
    "-loop", "0", OUT], { stdio: "inherit" });
  fs.rmSync(frames, { recursive: true });
  console.log("  " + path.relative(ROOT, OUT), fs.statSync(OUT).size, "bytes");
})().catch(e => { console.error(e); process.exit(1); });
