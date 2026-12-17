#!/usr/bin/env node
"use strict";
// Draws examples/packs/lines-example/: a plain, neutral scene pack for the scene engine
// (docs/packs.md, "Lines"), used by the tests and as a starting point. Every tile is
// drawn for the right direction only; the TV turns and mirrors them for up, down and
// left, so the pack declares all four. Run: node tools/lines-example/make.js
const fs = require("fs"), path = require("path"), zlib = require("zlib");
const OUT = path.join(__dirname, "..", "..", "examples", "packs", "lines-example");

// ---------------------------------------------------------------- tiny PNG writer
const CRC = (() => { const t = new Int32Array(256); for (let n = 0; n < 256; n++) { let c = n; for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1; t[n] = c; } return t; })();
const crc32 = b => { let c = -1; for (const x of b) c = CRC[(c ^ x) & 255] ^ (c >>> 8); return (c ^ -1) >>> 0; };
function png(w, h, rgba) {
  const chunk = (type, data) => { const len = Buffer.alloc(4); len.writeUInt32BE(data.length); const td = Buffer.concat([Buffer.from(type), data]); const c = Buffer.alloc(4); c.writeUInt32BE(crc32(td)); return Buffer.concat([len, td, c]); };
  const ihdr = Buffer.alloc(13); ihdr.writeUInt32BE(w, 0); ihdr.writeUInt32BE(h, 4); ihdr[8] = 8; ihdr[9] = 6;
  const raw = Buffer.alloc((w * 4 + 1) * h);
  for (let y = 0; y < h; y++) { raw[y * (w * 4 + 1)] = 0; rgba.copy(raw, y * (w * 4 + 1) + 1, y * w * 4, (y + 1) * w * 4); }
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk("IHDR", ihdr), chunk("IDAT", zlib.deflateSync(raw, { level: 9 })), chunk("IEND", Buffer.alloc(0))]);
}
function sheet(w, h) {
  const buf = Buffer.alloc(w * h * 4);
  const hex = c => [parseInt(c.slice(1, 3), 16), parseInt(c.slice(3, 5), 16), parseInt(c.slice(5, 7), 16), c.length > 7 ? parseInt(c.slice(7, 9), 16) : 255];
  return {
    w, h, buf,
    px(x, y, c) { if (x < 0 || y < 0 || x >= w || y >= h || !c) return; const [r, g, b, a] = hex(c); const i = (y * w + x) * 4; buf[i] = r; buf[i + 1] = g; buf[i + 2] = b; buf[i + 3] = a; },
    rect(x, y, rw, rh, c) { for (let j = 0; j < rh; j++) for (let i = 0; i < rw; i++) this.px(x + i, y + j, c); },
    rows(x, y, rows, pal) { rows.forEach((r, j) => [...r].forEach((ch, i) => this.px(x + i, y + j, pal[ch]))); },
  };
}

// ---------------------------------------------------------------- the tiles (right direction)
// A line is 5 px thick: outline, highlight, body, shade, outline (rows 2..6 of a 9 px cell).
const PAL = { o: "#1b2132", l: "#c9d1de", b: "#8d97ab", d: "#5d6679", w: "#fff1a8", y: "#ffd75a", s: "#5a5f6b", t: "#3e434e", p: "#a9def5", q: "#6fb3d6", r: "#2f6f8f", f: "#26344c", g: "#31435f" };
const S = sheet(160, 30), anims = {};
let cx = 0;
function put(name, rows, origin, frames) {
  const fr = frames || [rows], w = fr[0][0].length, h = fr[0].length;
  fr.forEach((f, k) => S.rows(cx + k * w, 0 + (name.startsWith("fill") ? 20 : 0), f, PAL));
  anims[name] = { sheet: "lines.png", at: [cx, name.startsWith("fill") ? 20 : 0], cell: [w, h], origin };
  if (fr.length > 1) Object.assign(anims[name], { frames: fr.length, fps: 6 });
  cx += w * fr.length + 1;
  if (name === "end.working") cx = 0; // the fill tile starts a new row
}
const strip = (len, mid) => ["", "", "o", "l", "b", "d", "o", "", ""].map((c, i) => (i >= 2 && i <= 6 ? (mid && i >= 3 && i <= 5 ? mid[i - 3] : c).repeat(len) : ".".repeat(len)));
put("straight", strip(12), [0, 4]);
put("straight.stale", ["............", "............", "oooooo......", "tttttt......", "ssssss......", "tttttt......", "oooooo......", "............", "............"], [0, 4]);
put("straight.local", strip(12, ["p", "q", "r"]), [0, 4]);
put("riser", Array.from({ length: 12 }, () => "..olbdo.."), [4, 0]);
put("joint", ["...", ".o.", "olo", "olo", "olo", "olo", "olo", ".o.", "..."], [1, 4]);
put("fork", ["..ooooo..", ".olllllo.", "olbbbbblo", "olbllbblo", "olbllbblo", "olbbbbblo", "odbbbbbdo", ".odddddo.", "..ooooo.."], [4, 4]);
put("join", ["..ooooo..", ".olllllo.", "olbbbbblo", "olbwwbblo", "olbwwbblo", "olbbbbblo", "odbbbbbdo", ".odddddo.", "..ooooo.."], [4, 4]);
// bend: from below (the riser) to the right (the row); rejoin: from the left (the row) down.
put("bend", [".........", ".........", "..ooooooo", "..olllll", "..olbbbbb", "..olbdddd", "..olbdooo", "..olbdo..", "..olbdo.."], [4, 4]);
put("rejoin", [".........", ".........", "ooooooo..", "llllllo..", "bbbbbdlo.", "ddddbdo..", "oooobdo..", "..olbdo..", "..olbdo.."], [4, 4]);
put("end", [".......", ".ooooo.", "ollllbo", "olbbbdo", "olbbbdo", "olbbbdo", "odddddo", ".ooooo.", "......."], [0, 4]);
put("end.stale", [".......", ".ooooo.", "ottttso", "otsssto", "otsosso", "otsssto", "ossssso", ".ooooo.", "......."], [0, 4]);
const glow = c => [".......", ".ooooo.", "o" + c + c + c + c + "bo", "o" + c + "bbbdo", "o" + c + "bbbdo", "o" + c + "bbbdo", "odddddo", ".ooooo.", "......."];
put("end.working", null, [0, 4], [glow("w"), glow("y"), glow("l"), glow("y")]);
put("fill", ["ffffffff", "fgffffff", "ffffffff", "ffffgfff", "ffffffff", "ffffffff", "ffgfffff", "ffffffff"], [0, 0]);

// The lane ground: a dark field with a few specks, 32 x 32, repeated.
const G = sheet(32, 32);
G.rect(0, 0, 32, 32, "#141c2c");
for (const [x, y] of [[3, 5], [17, 2], [26, 11], [9, 19], [22, 24], [5, 28], [29, 30], [14, 13]]) G.px(x, y, "#1d2840");

fs.mkdirSync(OUT, { recursive: true });
fs.writeFileSync(path.join(OUT, "lines.png"), png(S.w, S.h, S.buf));
fs.writeFileSync(path.join(OUT, "ground.png"), png(G.w, G.h, G.buf));
const pack = {
  format: 1, id: "lines-example", name: "Lines example", author: "Branchwall",
  description: "A plain scene for the scene engine: grey lines with round ends, drawn for the right direction and turned for the others.",
  directions: ["right", "up", "down", "left"],
  scene: { lines: { after_merge: "fade", tiles: { right: anims }, props: { ground: { sheet: "ground.png", at: [0, 0], cell: [32, 32] } } } },
};
fs.writeFileSync(path.join(OUT, "pack.json"), JSON.stringify(pack, null, 2) + "\n");
console.log("wrote " + OUT);
