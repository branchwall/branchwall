"use strict";
// Branchwall TV: helpers shared by both scene styles (pipes.js, rail.js).
// Shared drawing helpers for both scene styles.
// Globals defined here (g, R, px, T, shade, hr, circle, sprite, ...) are also
// what a workers file may use. Avoid adding globals a workers file might declare
// (BODY, COPPER, GRASS, ...): keep style palettes inside the style factories.

const Q = new URLSearchParams(location.search);
const VIEW = Q.get("view") || "tv";
const FIXED_T = Q.has("t") ? parseFloat(Q.get("t")) : null;
// ?dpr=: the device pixel ratio of the screen a settings page preview stands for
// (web/settings/screens.js). The preview frames this page at that screen's CSS size
// and scales the frame down to fit; the zoom and fitCanvas then decide in that screen's
// device pixels, as the real TV would. Honoured only inside a frame on the same origin
// (the settings page), so a TV opened with it in the address keeps its own ratio.
const PREVIEW_DPR = (() => {
  const v = parseFloat(Q.get("dpr"));
  if (!(v >= 0.5 && v <= 4)) return 0;
  try { return window.parent !== window && window.parent.location.origin === location.origin ? v : 0; } catch (e) { return 0; }
})();
// The device pixel ratio the layout uses: the preview's, else the screen's.
function screenDPR() { return PREVIEW_DPR || devicePixelRatio || 1; }

let g = null; // the 2D context currently being drawn on
// ---------------------------------------------------------------- helpers
function hex(c) { const n = parseInt(c.slice(1), 16); return [n >> 16 & 255, n >> 8 & 255, n & 255]; }
function rgb(a) { return "#" + a.map(v => Math.max(0, Math.min(255, Math.round(v))).toString(16).padStart(2, "0")).join(""); }
function shade(c, f) { const a = hex(c); return rgb(f >= 0 ? a.map(v => v + (255 - v) * f) : a.map(v => v * (1 + f))); }
function R(x, y, w, h, c) { if (w <= 0 || h <= 0) return; g.fillStyle = c; g.fillRect(Math.round(x), Math.round(y), Math.round(w), Math.round(h)); }
function px(x, y, c) { R(x, y, 1, 1, c); }
function hr(n) { const x = Math.sin(n * 127.1 + 311.7) * 43758.5453; return x - Math.floor(x); }
function withCtx(ctx, fn) { const old = g; g = ctx; fn(); g = old; }
// A path is a list of [x, y] points joined by straight lines (merge animations).
function pathLen(P) { let L = 0; for (let k = 1; k < P.length; k++) L += Math.hypot(P[k][0] - P[k - 1][0], P[k][1] - P[k - 1][1]); return L; }
function pathAt(P, s) { // the point s along the path (clamped to its ends)
  if (s <= 0) return { x: P[0][0], y: P[0][1] };
  for (let k = 1; k < P.length; k++) {
    const dx = P[k][0] - P[k - 1][0], dy = P[k][1] - P[k - 1][1], l = Math.hypot(dx, dy);
    if (s <= l && l > 0) return { x: P[k - 1][0] + dx * s / l, y: P[k - 1][1] + dy * s / l };
    s -= l;
  }
  const e = P[P.length - 1]; return { x: e[0], y: e[1] };
}
function circle(cx, cy, r, c) { for (let dy = -r; dy <= r; dy++) { const w = Math.round(Math.sqrt(r * r - dy * dy)); R(cx - w, cy + dy, 2 * w + 1, 1, c); } }
function sprite(rows, x, y, pal) { for (let j = 0; j < rows.length; j++) for (let i = 0; i < rows[j].length; i++) { const c = pal[rows[j][i]]; if (c) px(x + i, y + j, c); } }
const clone = o => JSON.parse(JSON.stringify(o));

// ---------------------------------------------------------------- pixel fonts
// A = the original font. B = redrawn with real descenders. C = B in bold (default).
const FONT_A_SRC = {
  "A":[".###.","#...#","#...#","#####","#...#","#...#","#...#"], "B":["####.","#...#","#...#","####.","#...#","#...#","####."],
  "C":[".###.","#...#","#....","#....","#....","#...#",".###."], "D":["####.","#...#","#...#","#...#","#...#","#...#","####."],
  "E":["#####","#....","#....","####.","#....","#....","#####"], "F":["#####","#....","#....","####.","#....","#....","#...."],
  "G":[".###.","#...#","#....","#.###","#...#","#...#",".####"], "H":["#...#","#...#","#...#","#####","#...#","#...#","#...#"],
  "I":[".###.","..#..","..#..","..#..","..#..","..#..",".###."], "J":["..###","...#.","...#.","...#.","...#.","#..#.",".##.."],
  "K":["#...#","#..#.","#.#..","##...","#.#..","#..#.","#...#"], "L":["#....","#....","#....","#....","#....","#....","#####"],
  "M":["#...#","##.##","#.#.#","#.#.#","#...#","#...#","#...#"], "N":["#...#","#...#","##..#","#.#.#","#..##","#...#","#...#"],
  "O":[".###.","#...#","#...#","#...#","#...#","#...#",".###."], "P":["####.","#...#","#...#","####.","#....","#....","#...."],
  "Q":[".###.","#...#","#...#","#...#","#.#.#","#..#.",".##.#"], "R":["####.","#...#","#...#","####.","#.#..","#..#.","#...#"],
  "S":[".####","#....","#....",".###.","....#","....#","####."], "T":["#####","..#..","..#..","..#..","..#..","..#..","..#.."],
  "U":["#...#","#...#","#...#","#...#","#...#","#...#",".###."], "V":["#...#","#...#","#...#","#...#","#...#",".#.#.","..#.."],
  "W":["#...#","#...#","#...#","#.#.#","#.#.#","#.#.#",".#.#."], "X":["#...#","#...#",".#.#.","..#..",".#.#.","#...#","#...#"],
  "Y":["#...#","#...#",".#.#.","..#..","..#..","..#..","..#.."], "Z":["#####","....#","...#.","..#..",".#...","#....","#####"],
  "a":[".....",".....",".###.","....#",".####","#...#",".####"], "b":["#....","#....","####.","#...#","#...#","#...#","####."],
  "c":[".....",".....",".###.","#....","#....","#...#",".###."], "d":["....#","....#",".####","#...#","#...#","#...#",".####"],
  "e":[".....",".....",".###.","#...#","#####","#....",".###."], "f":["..##.",".#..#",".#...","###..",".#...",".#...",".#..."],
  "g":[".....",".....",".####","#...#","#...#",".####","....#",".###."], "h":["#....","#....","#.##.","##..#","#...#","#...#","#...#"],
  "i":["..#..",".....",".##..","..#..","..#..","..#..",".###."], "j":["...#.",".....","..##.","...#.","...#.","...#.","#..#.",".##.."],
  "k":["#....","#....","#..#.","#.#..","##...","#.#..","#..#."], "l":[".##..","..#..","..#..","..#..","..#..","..#..",".###."],
  "m":[".....",".....","##.#.","#.#.#","#.#.#","#...#","#...#"], "n":[".....",".....","#.##.","##..#","#...#","#...#","#...#"],
  "o":[".....",".....",".###.","#...#","#...#","#...#",".###."], "p":[".....",".....","####.","#...#","#...#","####.","#....","#...."],
  "q":[".....",".....",".####","#...#","#...#",".####","....#","....#"], "r":[".....",".....","#.##.","##..#","#....","#....","#...."],
  "s":[".....",".....",".####","#....",".###.","....#","####."], "t":[".#...",".#...","###..",".#...",".#...",".#..#","..##."],
  "u":[".....",".....","#...#","#...#","#...#","#..##",".##.#"], "v":[".....",".....","#...#","#...#","#...#",".#.#.","..#.."],
  "w":[".....",".....","#...#","#...#","#.#.#","#.#.#",".#.#."], "x":[".....",".....","#...#",".#.#.","..#..",".#.#.","#...#"],
  "y":[".....",".....","#...#","#...#","#...#",".####","....#",".###."], "z":[".....",".....","#####","...#.","..#..",".#...","#####"],
  "0":[".###.","#...#","#..##","#.#.#","##..#","#...#",".###."], "1":["..#..",".##..","..#..","..#..","..#..","..#..",".###."],
  "2":[".###.","#...#","....#","...#.","..#..",".#...","#####"], "3":["#####","...#.","..#..","...#.","....#","#...#",".###."],
  "4":["...#.","..##.",".#.#.","#..#.","#####","...#.","...#."], "5":["#####","#....","####.","....#","....#","#...#",".###."],
  "6":["..##.",".#...","#....","####.","#...#","#...#",".###."], "7":["#####","....#","...#.","..#..",".#...",".#...",".#..."],
  "8":[".###.","#...#","#...#",".###.","#...#","#...#",".###."], "9":[".###.","#...#","#...#",".####","....#","...#.",".##.."],
  ".":[".....",".....",".....",".....",".....",".....","..#.."], ",":[".....",".....",".....",".....",".....","..#..","..#..",".#..."],
  ":":[".....",".....","..#..",".....",".....","..#..","....."], ";":[".....",".....","..#..",".....",".....","..#..","..#..",".#..."],
  "/":["....#","...#.","...#.","..#..",".#...",".#...","#...."], "-":[".....",".....",".....",".###.",".....",".....","....."],
  "_":[".....",".....",".....",".....",".....",".....","#####"], "·":[".....",".....",".....","..#..",".....",".....","....."],
  "!":["..#..","..#..","..#..","..#..","..#..",".....","..#.."], "?":[".###.","#...#","....#","...#.","..#..",".....","..#.."],
  "(":["...#.","..#..",".#...",".#...",".#...","..#..","...#."], ")":[".#...","..#..","...#.","...#.","...#.","..#..",".#..."],
  "#":[".#.#.",".#.#.","#####",".#.#.","#####",".#.#.",".#.#."], "+":[".....","..#..","..#..","#####","..#..","..#..","....."],
  "'":["..#..","..#..",".....",".....",".....",".....","....."], "~":[".....",".....",".#...","#.#.#","...#.",".....","....."],
  "=":[".....",".....","#####",".....","#####",".....","....."], "→":[".....","..#..","...#.","#####","...#.","..#..","....."],
  "✓":[".....","....#","...##","#.##.","###..",".#...","....."], "↑":["..#..",".###.","#.#.#","..#..","..#..","..#..","....."], "×":[".....","#...#",".#.#.","..#..",".#.#.","#...#","....."],
  "⚑":["##...","####.","#####","###..","#....","#....","#...."], "%":["##...","##..#","...#.","..#..",".#...","#..##","...##"],
  "&":[".##..","#..#.","#.#..",".#...","#.#.#","#..#.",".##.#"], "[":["###","#..","#..","#..","#..","#..","###"], "]":["###","..#","..#","..#","..#","..#","###"],
};
const FONT_B_SRC = Object.assign({}, FONT_A_SRC, {
  "c":[".....",".....",".####","#....","#....","#....",".####"],
  "f":["..##",".#..","####",".#..",".#..",".#..",".#.."],
  "g":[".....",".....",".####","#...#","#...#","#...#",".####","....#",".###."],
  "j":["...#","....","..##","...#","...#","...#","...#","#..#",".##."],
  "m":[".....",".....","##.#.","#.#.#","#.#.#","#.#.#","#.#.#"],
  "p":[".....",".....","####.","#...#","#...#","#...#","####.","#....","#...."],
  "q":[".....",".....",".####","#...#","#...#","#...#",".####","....#","....#"],
  "t":["....",".#..","####",".#..",".#..",".#..","..##"],
  "y":[".....",".....","#...#","#...#","#...#","#...#",".####","....#",".###."],
  ",":["..","..","..","..","..","..",".#",".#","#."],
  ";":["..","..",".#","..","..","..",".#",".#","#."],
  "_":[".....",".....",".....",".....",".....",".....",".....","#####"],
});
// Letters with one-pixel gaps fill in when doubled, so the bold font draws these by hand.
const FONT_C_PRE = {
  "m":["........","........","#######.","##.##.##","##.##.##","##.##.##","##.##.##"],
  "w":["........","........","##.##.##","##.##.##","##.##.##","##.##.##",".######."],
  "M":["##....##","###..###","##.##.##","##.##.##","##....##","##....##","##....##"],
  "W":["##....##","##....##","##....##","##.##.##","##.##.##","###..###","##....##"],
  "N":["##...##","###..##","####.##","##.####","##..###","##...##","##...##"],
  "0":[".####.","##..##","##..##","##..##","##..##","##..##",".####."],
  "k":["##....","##....","##..##","##.##.","####..","##.##.","##..##"],
  "#":[".##.##.",".##.##.","#######",".##.##.","#######",".##.##.",".##.##."],
  "×":["......","##..##",".####.","..##..",".####.","##..##","......"],
};
function buildFont(src, bold, h, shadow, id, pre) {
  const gl = {};
  for (const [ch0, rows0] of Object.entries(Object.assign({}, src, pre || {}))) {
    const hand = !!(pre && pre[ch0]), dbl = bold && !hand, rows = rows0;
    let min = 99, max = -1;
    rows.forEach(s => { for (let i = 0; i < s.length; i++) if (s[i] === "#") { min = Math.min(min, i); max = Math.max(max, i); } });
    const pts = [];
    rows.forEach((s, y) => { for (let i = 0; i < s.length; i++) if (s[i] === "#") { pts.push([i - min, y]); if (dbl) pts.push([i - min + 1, y]); } });
    gl[ch0] = { w: max - min + 1 + (dbl ? 1 : 0), px: pts };
  }
  gl[" "] = { w: bold ? 3 : 2, px: [] };
  return { gl, h, shadow, id };
}
const FONTS = {
  A: buildFont(FONT_A_SRC, false, 8, true, "A"),
  B: buildFont(FONT_B_SRC, false, 9, false, "B"),
  C: buildFont(FONT_B_SRC, true, 9, false, "C", FONT_C_PRE),
};
let FONT = FONTS.C;
function textW(s, f) { f = f || FONT; let w = 0; for (const ch of s) w += (f.gl[ch] || f.gl["?"]).w + 1; return Math.max(0, w - 1); }
const TC = new Map();
function textCanvas(s, c, f) {
  const k = f.id + "|" + s + "|" + c; let t = TC.get(k); if (t) return t;
  if (TC.size > 4000) TC.clear(); // live data: keep the cache from growing forever
  t = document.createElement("canvas"); t.width = Math.max(1, textW(s, f)); t.height = f.h;
  const tg = t.getContext("2d"); tg.fillStyle = c; let x = 0;
  for (const ch of s) { const gg = f.gl[ch] || f.gl["?"]; for (const [a, b] of gg.px) tg.fillRect(x + a, b, 1, 1); x += gg.w + 1; }
  TC.set(k, t); return t;
}
// Draw text; sh = shadow colour, false = none, undefined = the font's default. Returns the width.
function T(s, x, y, c, sh) {
  s = String(s);
  const f = FONT, useSh = sh !== undefined ? sh : (f.shadow ? "#04060c" : false);
  if (useSh) g.drawImage(textCanvas(s, useSh, f), Math.round(x) + 1, Math.round(y) + 1);
  g.drawImage(textCanvas(s, c, f), Math.round(x), Math.round(y));
  return textW(s, f);
}
// Double-size text for titles.
function T2(s, x, y, c) {
  const t = textCanvas(String(s), c, FONT); g.imageSmoothingEnabled = false;
  g.drawImage(t, Math.round(x), Math.round(y), t.width * 2, t.height * 2);
  return t.width * 2;
}
// Shorten s with ".." until it is at most maxW pixels wide.
function fitText(s, maxW) {
  s = String(s == null ? "" : s);
  if (textW(s) <= maxW) return s;
  const chars = Array.from(s);
  while (chars.length > 1 && textW(chars.join("") + "..") > maxW) chars.pop();
  return chars.join("") + "..";
}

// ---------------------------------------------------------------- icons
// How the operating system a session runs on is shown after a worker's name
// (display.os_marks, ?os=, set by app.js): "icons" the pixel icons, "text" a short word on
// a chip as tall as the icon, "none" nothing. The cloud for a remote session is separate.
let OS_MARKS = "icons";
const OS_WORDS = { linux: "linux", windows: "win", macos: "mac" };
function setOsMarks(v) { OS_MARKS = v === "text" || v === "none" ? v : "icons"; }
// Width of osChip's mark for this system: layout code measures it with this.
function osMarkW(os) { return !os || OS_MARKS === "none" ? 0 : OS_MARKS === "text" ? textW(OS_WORDS[os] || os) + 4 : 9; }
function osChip(x, y, os) {
  const w = osMarkW(os);
  if (!w) return x;
  if (OS_MARKS === "text") {
    R(x + 1, y, w - 2, 9, "#26304c"); R(x, y + 1, w, 7, "#26304c");
    T(OS_WORDS[os] || os, x + 2, y + 1, "#c8d0de");
    return x + w;
  }
  R(x + 1, y, 7, 9, "#d5ddea"); R(x, y + 1, 9, 7, "#d5ddea");
  if (os === "linux") sprite([".kkk.", "kwkwk", "kkokk", "kwwwk", "kwwwk", ".kkk.", "o...o"], x + 2, y + 1, { k: "#1b1e26", w: "#ffffff", o: "#f0a020" });
  else if (os === "macos") sprite(["...g.", "..g..", ".k.k.", "kkkkk", "kkkkk", "kkkkk", ".k.k."], x + 2, y + 1, { k: "#1b1e26", g: "#4f9a3a" });
  else sprite(["bb.bb", "bb.bb", ".....", "bb.bb", "bb.bb"], x + 2, y + 2, { b: "#2f86e0" });
  return x + 9;
}
// An odd job's name: max is what it may take beside an icon; a wider mark takes its room.
const oddNameW = (os, max) => max - Math.max(0, osMarkW(os) - 9);
// The states sheet's key: the three marks and what they stand for (nothing with "none").
// y is the text line's top. Returns the next x.
function osKey(x, y, gap = 12) {
  if (OS_MARKS === "none") return x;
  for (const [os, name] of [["linux", "Linux"], ["windows", "Windows"], ["macos", "macOS"]]) {
    x = osChip(x, y - 1, os) + (OS_MARKS === "text" ? 6 : 4);
    if (OS_MARKS !== "text") x += T(name, x, y, "#e4e9f2") + gap;
  }
  return OS_MARKS === "text" ? x + 6 : x;
}
// The guide's line for the mark (view=guide).
const osGuide = () => (OS_MARKS === "text" ? "linux / win / mac = runs on" : "penguin / panes = Linux / Win");
function cloud(x, y) { sprite(["..www..", ".wwwww.", "wwwwwww", ".wwwww."], x, y, { w: "#cfe0ff" }); return x + 7; }
function plug(x, y) {
  R(x, y + 2, 3, 1, "#7d8696"); R(x + 3, y + 1, 3, 3, "#b3bccb"); px(x + 6, y + 1, "#e4e9f0"); px(x + 6, y + 3, "#e4e9f0");
  R(x + 9, y, 3, 5, "#646c7a"); px(x + 9, y + 1, "#1d2129"); px(x + 9, y + 3, "#1d2129"); px(x + 7, y, "#ff6a5f"); px(x + 8, y + 4, "#ff6a5f");
  return x + 12;
}
function iconHammer(x, y) { R(x, y + 1, 4, 2, "#a7b3c0"); px(x, y + 1, "#e3eaf1"); for (let k = 0; k < 4; k++) px(x + 3 + k, y + 3 + k, "#a8743f"); }
function iconDots(x, y) { R(x, y + 1, 7, 5, "#e8eef6"); px(x, y + 1, "#090d19"); px(x + 6, y + 1, "#090d19"); px(x, y + 5, "#090d19"); px(x + 6, y + 5, "#090d19"); px(x + 1, y + 6, "#e8eef6"); [1, 3, 5].forEach(k => px(x + k, y + 3, "#4a5266")); }
function iconMug(x, y) { R(x, y + 2, 5, 5, "#f0f0f0"); R(x + 1, y + 2, 3, 1, "#6b3e20"); px(x + 5, y + 3, "#f0f0f0"); px(x + 6, y + 4, "#f0f0f0"); px(x + 5, y + 5, "#f0f0f0"); px(x + 1, y, "#9aa3b8"); px(x + 3, y + 1, "#9aa3b8"); }
function iconZ(x, y) { R(x, y + 1, 5, 1, "#a9c4ff"); px(x + 3, y + 2, "#a9c4ff"); px(x + 2, y + 3, "#a9c4ff"); px(x + 1, y + 4, "#a9c4ff"); R(x, y + 5, 5, 1, "#a9c4ff"); }
function iconRobot(x, y) { R(x + 1, y + 2, 5, 4, "#9aa6b6"); R(x + 2, y + 3, 3, 1, "#141b26"); px(x + 3, y + 3, "#62f3ff"); px(x + 3, y + 1, "#5a6272"); px(x + 3, y, "#ffc23d"); R(x + 1, y + 6, 5, 1, "#3a404c"); }
function iconCone(x, y) { sprite(["..o..", ".ooo.", ".www.", ".ooo.", "ooooo", "kkkkk"], x + 1, y + 1, { o: "#ff8a2a", w: "#f4f4f4", k: "#6a4420" }); }
function iconWaiting(x, y) { R(x, y + 1, 7, 7, "#ffd84a"); R(x + 3, y + 2, 1, 3, "#3a2a00"); px(x + 3, y + 6, "#3a2a00"); }
function iconTrain(x, y) { R(x, y + 2, 4, 4, "#8e3b2e"); R(x + 4, y + 3, 4, 3, "#2f6f5e"); R(x + 6, y + 1, 1, 2, "#2a2d36"); px(x + 1, y + 3, "#ffd98a"); px(x + 1, y + 7, "#1b1d24"); px(x + 5, y + 7, "#1b1d24"); R(x, y + 6, 8, 1, "#1b1d24"); }
// Work only on someone's computer (pipes.js, rail.js): pale blue. localChip draws the tag
// after a branch's name: "local" for a branch GitHub does not have, "↑3" for 3 commits
// not pushed yet ("local ↑3" for both). Returns its width (0: nothing to say).
const LOCAL_INK = "#bfe9ff", LOCAL_BG = "#123447", LOCAL_EDGE = "#4f9cc4";
function localText(b) { const n = b.unpushed > 0 ? "\u2191" + b.unpushed : ""; return b.local ? (n ? "local " + n : "local") : n; }
function localChip(x, y, b) {
  const s = localText(b);
  if (!s) return 0;
  const w = textW(s) + 4;
  R(x, y - 1, w, 9, LOCAL_EDGE); R(x + 1, y, w - 2, 7, LOCAL_BG);
  T(s, x + 2, y, LOCAL_INK);
  return w;
}
function drawEventIcon(type, x, y) {
  if (type === "warn") T("!", x + 2, y, "#ffd84a"); else if (type === "ok") T("✓", x, y, "#6ee07a"); else if (type === "fail") T("×", x, y, "#ff6a5f");
  else if (type === "pr") T("#", x, y, "#6fb8ff"); else if (type === "tag") T("⚑", x, y, "#e8c15a"); else if (type === "start") T("+", x, y, "#8d97ad");
  else if (type === "sleep") iconZ(x + 1, y); else if (type === "ci") iconRobot(x, y - 1); else if (type === "idle") iconMug(x, y - 1);
  else if (type === "end") T("-", x, y, "#8d97ad"); else if (type === "info") T("→", x, y, "#8fe3c6");
}
// The person chip (a little head, 7x6) used in the header and legends. It is
// drawn by the workers file, so it matches the character in use:
// workers-loader.js sets personChip() to the chip of the design in use.
function headIcon(x, y, c) {
  if (typeof window.personChip === "function") return window.personChip(x, y, c);
  if (typeof window.wkPersonChip === "function") return window.wkPersonChip(x, y, c);
  R(x + 1, y, 5, 1, c); R(x, y + 1, 7, 1, shade(c, -0.38)); R(x, y + 2, 7, 4, "#9aa3b8");
}

// ---------------------------------------------------------------- header bar
// o = { W, h, name, big, logo(x, y), logoW }. Returns the x where the people list starts.
// sc.stats = { people: [{ name, color, anon, n }], st: { working, thinking, waiting, idle, asleep }, total }.
// An anonymous entry (person.anon) shows its helmet and count but no name. With
// display.header_people "totals" people is empty and total is drawn as "3 sessions";
// with "none" both are empty.
// o.row2 (portrait, a narrow screen): a second row that tall under the name, clock and
// page, holding the people and the state chips; o.h is then both rows.
function drawHeaderBar(t, sc, o) {
  const W = o.W, h = o.h, h1 = h - (o.row2 || 0);
  let ty = Math.floor((h1 - 1 - 7) / 2);
  R(0, 0, W, h - 1, "#090d19"); R(0, h - 1, W, 1, "#26304c");
  o.logo(4, Math.floor(h1 / 2) - 7);
  let x = 4 + o.logoW + 4;
  x += (o.big ? T2(o.name, x, Math.floor((h1 - 1 - 14) / 2), "#f4f7fb") : T(o.name, x, ty, "#f4f7fb")) + 12;
  // The view this screen shows (state.view), quietly after the name.
  if (sc.view) x += T(sc.view, x, ty, "#7c87a3") + 12;
  if (sc.title) { T(sc.title, x, ty, "#9aa5bb"); return x; }
  const stats = sc.stats || { people: [], st: {} }, st = stats.st;
  // Right side first (clock, page, state chips), so the people list can stop short of it.
  let rx = W - 6; const clock = sc.clock || ""; rx -= textW(clock); T(clock, rx, ty, "#d6dceb"); rx -= 12;
  if (sc.pages > 1) { const s = (sc.page + 1) + "/" + sc.pages; rx -= textW(s); T(s, rx, ty, "#7c87a3"); rx -= 12; }
  if (o.row2) { R(4, h1 - 1, W - 8, 1, "#151b2e"); ty = h1 + Math.floor((o.row2 - 1 - 7) / 2); rx = W - 6; x = 6; }
  const peopleX = x;
  const chip = (icon, n, word, hot) => {
    n = n || 0;
    const s = word ? n + " " + word : String(n), w = textW(s) + 10; rx -= w;
    if (hot && Math.floor(t * 2) % 2 === 0) R(rx - 3, ty - 3, w + 5, 13, "#4a3d0e");
    icon(rx, ty); T(s, rx + 10, ty, hot ? "#ffe58a" : "#c8d0de"); rx -= 8;
  };
  chip(iconZ, st.asleep); chip(iconMug, st.idle); chip(iconWaiting, st.waiting, "waiting", st.waiting > 0); chip(iconDots, st.thinking); chip(iconHammer, st.working, "working");
  const people = stats.people;
  if (stats.total > 0) { const s = stats.total + (stats.total === 1 ? " session" : " sessions"); if (x + textW(s) <= rx - 14) T(s, x, ty, "#c8d0de"); }
  for (let k = 0; k < people.length; k++) {
    const p = people[k], w = 11 + (p.anon ? 0 : textW(p.name) + 3) + textW(String(p.n)) + 9;
    if (x + w > rx - 14) { T("+" + (people.length - k), x, ty, "#7c87a3"); break; }
    headIcon(x + 1, ty, p.color);
    x += 11; if (!p.anon) x += T(p.name, x, ty, p.color) + 3; x += T(String(p.n), x, ty, "#7c87a3") + 9;
  }
  return peopleX;
}

// ---------------------------------------------------------------- UI bits
function panel(x, y, w, h) {
  R(x - 1, y - 1, w + 2, h + 2, "#04060c"); R(x, y, w, h, "#0c1222");
  R(x, y, w, 1, "#3a4670"); R(x, y + h - 1, w, 1, "#3a4670"); R(x, y, 1, h, "#3a4670"); R(x + w - 1, y, 1, h, "#3a4670");
}
function badge(n, x, y) {
  const s = String(n), w = textW(s) + 4;
  R(x - 1, y - 1, w + 2, 11, "#04060c"); R(x, y, w, 9, "#ffd84a"); px(x, y, "#04060c"); px(x + w - 1, y, "#04060c"); px(x, y + 8, "#04060c"); px(x + w - 1, y + 8, "#04060c");
  T(s, x + 2, y + 1, "#1a1406", false);
}
// Small chip at the top right, just under the header, while the server cannot be reached.
function drawOfflineChip(W, y, text) {
  if (!text) return;
  const w = textW(text) + 16, x = W - w - 4;
  R(x - 1, y - 1, w + 2, 13, "#04060c"); R(x, y, w, 11, "#2a1214"); R(x, y, w, 1, "#5a2a2c");
  R(x + 4, y + 4, 3, 3, "#ff5a52");
  T(text, x + 11, y + 2, "#ffb3ad", false);
}
// The empty board's message: a view's own when the state is a view's (state.view, or
// the server's "view-unknown" notice for a view that does not exist).
function emptyMessage(sc, lines) {
  if (sc && sc.viewMissing) return ["This screen's view does not exist.", "Check the view in its link, or its display in Settings."];
  if (sc && sc.view) return ["No repos in the view " + sc.view + " yet.", "Tick its repos on the settings page, Repos tab."];
  return lines;
}
// A centred message panel, used before the first state arrives.
function drawMessage(W, H, top, lines) {
  const w = Math.max(...lines.map(l => textW(l))) + 24, h = lines.length * 12 + 14, x = Math.round((W - w) / 2), y = Math.round(top + (H - top - h) / 2);
  panel(x, y, w, h);
  lines.forEach((l, k) => T(l, x + 12, y + 8 + k * 12, k === 0 ? "#f4f7fb" : "#8d97ad"));
}

// ---------------------------------------------------------------- page plumbing
// The largest size that fits the window, at a whole number of device pixels per scene
// pixel when that fills at least 82% of it. Counted in device pixels, not CSS pixels:
// at 125% scaling a whole CSS multiple is not a whole device multiple (2 CSS = 2.5).
function fitScale(W, H) {
  const s = Math.min(innerWidth / W, innerHeight / H) * screenDPR();
  return Math.floor(s) >= 1 && Math.floor(s) / s > 0.82 ? Math.floor(s) : s;
}
function fitCanvas(cv, W, H) {
  const k = fitScale(W, H), dpr = screenDPR();
  cv.style.width = Math.round(W * k) / dpr + "px"; cv.style.height = Math.round(H * k) / dpr + "px";
}
