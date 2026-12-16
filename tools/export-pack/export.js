#!/usr/bin/env node
"use strict";
// Exports the built-in Peg worker and the built-in scenery to an art pack
// (docs/packs.md): PNG sheets plus pack.json, and the same folder zipped.
// It runs the real web/tv drawing code in headless Chromium, so the pack
// matches whatever the code draws today. See README.md.
//
//   node tools/export-pack/export.js [--out DIR] [--zip FILE] [--chromium PATH]
//
// Needs playwright-core (npm i playwright-core) and a Chromium build.

const fs = require("fs");
const path = require("path");
const zlib = require("zlib");

const ROOT = path.resolve(__dirname, "..", "..");
const args = process.argv.slice(2);
const arg = (name, def) => { const i = args.indexOf(name); return i >= 0 && args[i + 1] ? args[i + 1] : def; };
const OUT = path.resolve(arg("--out", path.join(ROOT, "examples", "packs", "peg-pixel")));
const ZIP = arg("--zip", path.join(ROOT, "web", "settings", "pack-template.zip"));
const CHROMIUM = arg("--chromium", process.env.CHROMIUM_PATH || "");
// --design: which built-in worker (workers-<design>.js, drawn over Peg's helpers);
// --shades: the shade() offsets that design derives from the person colour (its recolour keys);
// --no-scene: workers only. The defaults make the template pack.
const DESIGN = arg("--design", "peg");
const ID = arg("--id", "peg-pixel"), NAME = arg("--name", "Peg (pixel template)");
const SHADES = arg("--shades", "0,0.5,0.22,-0.22").split(",").map(Number);
const SCENE = !args.includes("--no-scene");
const DESCRIPTION = DESIGN === "peg" && SCENE
  ? "The built-in Peg worker and scenery as PNGs. Edit the pictures, change id and name, zip, upload."
  : `The ${DESIGN} worker as PNGs${SCENE ? ", with the built-in scenery" : ""}.`;

let chromium;
try { ({ chromium } = require("playwright-core")); }
catch (e) { console.error("export-pack: needs playwright-core: npm i playwright-core (see tools/export-pack/README.md)"); process.exit(1); }

// ---------------------------------------------------------------- what to export
// [pose, fps, frames]: each pose sampled over one loop of the code's animation,
// at frame midpoints ((k + 0.5) / fps), with seed 0.
const POSES = [
  ["hammer", 12, 8],  // swing: 1.5 per second
  ["think", 5, 16],   // eyes up / to the side, 3.2 s, with a blink
  ["flag", 6, 4],     // hop + flutter: 3 per second
  ["wave", 6, 4],
  ["sit", 6, 30],     // 5 s: a sip, then steam (1.25 s) four times
  ["asleep", 7, 20],  // breathing and Z z: 2.857 s
  ["pat", 5, 4],      // 2.5 per second
  ["wrench", 12, 10], // 1.2 per second
  ["walk", 6, 2],     // legs alternate 6 times a second, facing right
  ["carry", 6, 2],
  ["stroll", 8, 4],   // the full-size walk (pose "walk" in the code): 4 steps, 8 a second, facing right
];
const STATION_ANIM = { pipes: [7, 20], rail: null }; // pipes: chimney smoke, 2.857 s; rail: still

// Runs in the page, after common.js, workers-peg.js, pipes.js and rail.js.
function inPage(spec) {
  const HC = "#ff00ff", ALT = "#00ff00";
  const out = { sheets: {}, json: null, report: [] };
  // Draw with fn on a fresh w x h canvas; returns its ImageData. noAlpha: globalAlpha is ignored
  // (asleep is dimmed by the TV for packs, so the key colours stay exact).
  function stage(w, h, fn, noAlpha) {
    const c = document.createElement("canvas"); c.width = w; c.height = h;
    const ctx = c.getContext("2d", { willReadFrequently: true });
    if (noAlpha) Object.defineProperty(ctx, "globalAlpha", { get: () => 1, set: () => {} });
    withCtx(ctx, fn);
    return ctx.getImageData(0, 0, w, h);
  }
  // The box around every drawn pixel of every frame, grown to take in keep = [x, y, w, h]
  // (the worker's box, or the prop's anchor pixel), so the origin always lies inside the cell.
  function bbox(imgs, keep) {
    let x0 = keep[0], y0 = keep[1], x1 = keep[0] + keep[2] - 1, y1 = keep[1] + keep[3] - 1;
    for (const d of imgs) for (let y = 0; y < d.height; y++) for (let x = 0; x < d.width; x++) {
      if (!d.data[(y * d.width + x) * 4 + 3]) continue;
      if (x < x0) x0 = x; if (x > x1) x1 = x; if (y < y0) y0 = y; if (y > y1) y1 = y;
    }
    return { x: x0, y: y0, w: x1 - x0 + 1, h: y1 - y0 + 1 };
  }
  // Rows of frames -> one sheet. rows: [{ name, imgs, box, ox, oy, fps }]. Returns pack.json entries.
  function sheet(file, rows) {
    const W = Math.max(...rows.map(r => r.box.w * r.imgs.length)), H = rows.reduce((s, r) => s + r.box.h, 0);
    const c = document.createElement("canvas"); c.width = W; c.height = H;
    const ctx = c.getContext("2d");
    const entries = {};
    let y = 0;
    for (const r of rows) {
      r.imgs.forEach((d, k) => ctx.putImageData(d, k * r.box.w - r.box.x, y - r.box.y, r.box.x, r.box.y, r.box.w, r.box.h));
      const e = { sheet: file, at: [0, y], cell: [r.box.w, r.box.h] };
      if (r.imgs.length > 1) { e.frames = r.imgs.length; e.fps = r.fps; }
      e.origin = [r.ox - r.box.x, r.oy - r.box.y];
      entries[r.name] = e;
      y += r.box.h;
    }
    out.sheets[file] = c.toDataURL("image/png");
    return entries;
  }

  // ---- workers
  const keys = spec.shades.map(v => [v, v === 0 ? HC : shade(HC, v)]);
  const keySet = new Set(keys.map(k => k[1]));
  const hexOf = (d, i) => "#" + [d.data[i], d.data[i + 1], d.data[i + 2]].map(v => v.toString(16).padStart(2, "0")).join("");
  let collisions = 0, missed = 0;
  // A frame drawn in magenta and again in green: pixels that differ are the person colour.
  function checkKeys(a, b) {
    for (let i = 0; i < a.data.length; i += 4) {
      if (!a.data[i + 3]) continue;
      const h = hexOf(a, i), same = a.data[i] === b.data[i] && a.data[i + 1] === b.data[i + 1] && a.data[i + 2] === b.data[i + 2];
      if (same && keySet.has(h)) collisions++;
      if (!same && !keySet.has(h)) missed++;
    }
  }
  // O = drawing point on the staging canvas C; pet / walk = the boxes from docs/packs.md.
  const SIZES = {
    pipes: { pet: window.drawPet, mini: window.drawMini, O: [24, 24], C: [64, 56], box: { pet: [15, 12], walk: [9, 8] } },
    rail: { pet: window.drawPetL, mini: window.drawMiniL, O: [32, 32], C: [80, 72], box: { pet: [19, 16], walk: [11, 10] } },
  };
  const workers = {};
  for (const [size, S] of Object.entries(SIZES)) {
    const rows = [];
    for (const [pose, fps, n] of spec.poses) {
      const imgs = [];
      for (let k = 0; k < n; k++) {
        const t = (k + 0.5) / fps;
        const draw = hc => () => {
          if (pose === "walk" || pose === "carry") S.mini(S.O[0], S.O[1], hc, t, 0, pose === "carry", 1);
          else S.pet(S.O[0], S.O[1], hc, pose === "stroll" ? "walk" : pose, t, 0);
        };
        const a = stage(S.C[0], S.C[1], draw(HC), pose === "asleep");
        checkKeys(a, stage(S.C[0], S.C[1], draw(ALT), pose === "asleep"));
        imgs.push(a);
      }
      const bx = S.box[pose === "walk" || pose === "carry" ? "walk" : "pet"];
      rows.push({ name: pose, imgs, box: bbox(imgs, [S.O[0], S.O[1], bx[0], bx[1]]), ox: S.O[0], oy: S.O[1], fps });
    }
    workers[size] = sheet("workers-" + size + ".png", rows);
  }
  {
    const a = stage(7, 7, () => wkPersonChip(0, 0, HC)), b = stage(7, 7, () => wkPersonChip(0, 0, ALT));
    checkKeys(a, b);
    const c = document.createElement("canvas"); c.width = 7; c.height = 7; c.getContext("2d").putImageData(a, 0, 0);
    out.sheets["chip.png"] = c.toDataURL("image/png");
    workers.chip = { sheet: "chip.png", at: [0, 0] };
  }
  out.report.push("key collisions (non-person pixels in a key colour): " + collisions);
  out.report.push("person-colour pixels not in a key colour: " + missed);

  // ---- scene props, drawn at their anchors by each renderer's builtin hooks
  const scene = {};
  for (const style of spec.scene ? ["pipes", "rail"] : []) {
    const r = RENDERERS[style](), B = r.builtin, rows = [];
    const A = [24, 120], C = [160, 128];
    const anim = spec.station[style];
    {
      const n = anim ? anim[1] : 1, imgs = [];
      for (let k = 0; k < n; k++) imgs.push(stage(C[0], C[1], () => B.station(A[0], A[1], anim ? (k + 0.5) / anim[0] : undefined)));
      rows.push({ name: "station", imgs, box: bbox(imgs, [A[0], A[1], 1, 1]), ox: A[0], oy: A[1], fps: anim ? anim[0] : 6 });
    }
    for (const kind of ["snowman", "birdhouse", "rocket"]) {
      const imgs = [stage(C[0], C[1], () => B[kind](A[0], A[1]))];
      rows.push({ name: kind, imgs, box: bbox(imgs, [A[0], A[1], 1, 1]), ox: A[0], oy: A[1] }); // cell starts at the slot's left edge
    }
    {
      const d = stage(r.W, r.H, () => B.ground());
      for (const [name, [gx, gy, gw, gh]] of [["ground", B.groundRect], ["edge", B.edgeRect]])
        rows.push({ name, imgs: [d], box: { x: gx, y: gy, w: gw, h: gh }, ox: gx, oy: gy });
    }
    scene[style] = sheet("scene-" + style + ".png", rows);
  }

  out.json = {
    format: 1, id: spec.id, name: spec.name, author: "Branchwall",
    description: spec.description,
    recolor: keys.map(([s, k]) => ({ key: k, shade: s })),
    workers, ...(spec.scene ? { scene } : {}),
  };
  return out;
}

// pack.json with one animation per line.
function packJSON(j) {
  const anim = a => JSON.stringify(a).replace(/,/g, ", ").replace(/:/g, ": ");
  const table = (o, ind) => "{\n" + Object.entries(o).map(([k, v]) => ind + "  " + JSON.stringify(k) + ": " + anim(v)).join(",\n") + "\n" + ind + "}";
  const L = [];
  L.push("{");
  L.push('  "format": 1,');
  for (const k of ["id", "name", "author", "description"]) L.push("  " + JSON.stringify(k) + ": " + JSON.stringify(j[k]) + ",");
  L.push('  "recolor": [\n' + j.recolor.map(r => "    " + anim(r)).join(",\n") + "\n  ],");
  L.push('  "workers": {');
  L.push('    "pipes": ' + table(j.workers.pipes, "    ") + ",");
  L.push('    "rail": ' + table(j.workers.rail, "    ") + ",");
  L.push('    "chip": ' + anim(j.workers.chip));
  if (!j.scene) { L.push("  }"); L.push("}"); return L.join("\n") + "\n"; }
  L.push("  },");
  L.push('  "scene": {');
  L.push('    "pipes": ' + table(j.scene.pipes, "    ") + ",");
  L.push('    "rail": ' + table(j.scene.rail, "    "));
  L.push("  }");
  L.push("}");
  return L.join("\n") + "\n";
}

const README = `# Peg (pixel template)

The built-in Peg worker and the built-in Branch Line and Pipeworks scenery,
exported to PNG by tools/export-pack. Start your own pack from here:

1. Edit the PNGs in any pixel editor. Keep each animation's frames the same
   size, side by side, where pack.json says they are (or change pack.json).
2. Magenta pixels (#ff00ff, #ff80ff, #ff38ff, #c700c7) become each person's
   colour; use them only where you want that.
3. Change "id" and "name" in pack.json, zip the folder and upload it on the
   settings page (Packs). The format is described in docs/packs.md.
`;

// ---------------------------------------------------------------- zip (deflate, no dependencies)
function zip(files) { // files: [{ name, data: Buffer }]
  const local = [], central = [];
  let off = 0;
  const DOS_TIME = 0, DOS_DATE = ((2026 - 1980) << 9) | (1 << 5) | 1; // fixed: 2026-01-01, reproducible
  for (const f of files) {
    const name = Buffer.from(f.name, "utf8"), raw = f.data, def = zlib.deflateRawSync(raw, { level: 9 });
    const useDef = def.length < raw.length, body = useDef ? def : raw, crc = zlib.crc32(raw);
    const h = Buffer.alloc(30);
    h.writeUInt32LE(0x04034b50, 0); h.writeUInt16LE(20, 4); h.writeUInt16LE(0x0800, 6); h.writeUInt16LE(useDef ? 8 : 0, 8);
    h.writeUInt16LE(DOS_TIME, 10); h.writeUInt16LE(DOS_DATE, 12); h.writeUInt32LE(crc, 14);
    h.writeUInt32LE(body.length, 18); h.writeUInt32LE(raw.length, 22); h.writeUInt16LE(name.length, 26); h.writeUInt16LE(0, 28);
    local.push(h, name, body);
    const c = Buffer.alloc(46);
    c.writeUInt32LE(0x02014b50, 0); c.writeUInt16LE(20, 4); c.writeUInt16LE(20, 6); c.writeUInt16LE(0x0800, 8); c.writeUInt16LE(useDef ? 8 : 0, 10);
    c.writeUInt16LE(DOS_TIME, 12); c.writeUInt16LE(DOS_DATE, 14); c.writeUInt32LE(crc, 16);
    c.writeUInt32LE(body.length, 20); c.writeUInt32LE(raw.length, 24); c.writeUInt16LE(name.length, 28);
    c.writeUInt32LE(f.name.endsWith("/") ? 0x10 : 0, 38); c.writeUInt32LE(off, 42);
    central.push(c, name);
    off += h.length + name.length + body.length;
  }
  const cd = Buffer.concat(central), e = Buffer.alloc(22);
  e.writeUInt32LE(0x06054b50, 0); e.writeUInt16LE(files.length, 8); e.writeUInt16LE(files.length, 10);
  e.writeUInt32LE(cd.length, 12); e.writeUInt32LE(off, 16);
  return Buffer.concat([...local, cd, e]);
}

(async () => {
  const opts = { args: ["--no-sandbox"] };
  if (CHROMIUM) opts.executablePath = CHROMIUM;
  const browser = await chromium.launch(opts);
  try {
    const page = await browser.newPage();
    const errors = [];
    page.on("pageerror", e => errors.push(e.message));
    page.on("console", m => { if (m.type() === "error" || m.type() === "warning") errors.push(m.text()); });
    await page.goto("about:blank");
    const design = DESIGN === "peg" ? [] : [DESIGN.includes("/") ? path.resolve(DESIGN) : path.join(ROOT, "web", "tv", "workers-" + DESIGN + ".js")];
    for (const f of ["common.js", "workers-peg.js", ...design, "pipes.js", "rail.js"]) await page.addScriptTag({ path: path.isAbsolute(f) ? f : path.join(ROOT, "web", "tv", f) });
    const res = await page.evaluate(inPage, { poses: POSES, station: STATION_ANIM, id: ID, name: NAME, shades: SHADES, scene: SCENE, description: DESCRIPTION });
    if (errors.length) throw new Error("page errors:\n" + errors.join("\n"));
    fs.mkdirSync(OUT, { recursive: true });
    const files = [];
    const put = (name, data) => { fs.writeFileSync(path.join(OUT, name), data); files.push({ name: ID + "/" + name, data }); };
    put("pack.json", Buffer.from(packJSON(res.json)));
    put("README.md", Buffer.from(DESIGN === "peg" && SCENE ? README : `# ${NAME}\n\n${DESCRIPTION} Made with tools/export-pack.\n`));
    for (const [name, url] of Object.entries(res.sheets)) put(name, Buffer.from(url.split(",")[1], "base64"));
    for (const line of res.report) console.log(line);
    if (ZIP && ZIP !== "-") {
      fs.writeFileSync(ZIP, zip([{ name: ID + "/", data: Buffer.alloc(0) }, ...files]));
      console.log("wrote " + path.relative(process.cwd(), path.resolve(ZIP)));
    }
    console.log("wrote " + path.relative(process.cwd(), OUT) + "/ (" + files.map(f => path.basename(f.name) + " " + f.data.length + " B").join(", ") + ")");
  } finally { await browser.close(); }
})().catch(e => { console.error("export-pack: " + (e && e.stack || e)); process.exit(1); });
