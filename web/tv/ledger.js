"use strict";
// Ledger: a neutral, dashboard look for offices that want the board to look like a tool
// rather than a game. No pixel art, characters, scenery or weather: smooth lines with
// rounded corners, commit dots, a real font (Inter, bundled: fonts/), flat chips, and
// people as their initials on a disc in their colour.
//
// It reads the same scene as the other styles (adapter.js). Its lanes run in any of the
// four directions, as the scene engine's (engine.js, lines.js frames):
//   right, left: lanes are cards one above another on Branch Line's 960x540 grid (540x960
//     in portrait), with the same lane height and slot width, so the adapter's rows and
//     paging hold; left is mirrored, its name column on the right.
//   up, down: lanes are columns side by side, the trunk up (or down) the middle, one row of
//     branches each side, names beside the lines; the repo's name in a strip at the foot
//     (up) or head (down) of the column. Always pages.
// It draws with vectors and fillText at the screen's own resolution: renderer.detail is
// the device pixels per scene pixel, rounded up (app.js scales the canvas and the
// transform by it, as for a detail-level scene pack), so lines and text are anti-aliased
// and sharp on any screen from 720p to 8K.
//
// ?style=ledger (or display.style "ledger") picks it, ?direction= (or display.direction)
// its direction; ?theme=light (the quick settings, display.theme) the light colours for
// bright rooms. Dark is the default: a TV in a dim office glows less.
window.RENDERERS = window.RENDERERS || {};

// The bundled font (index.html @font-face "Inter Ledger"): fetched when Ledger is first
// made, and nothing is drawn until it has loaded or 3 s have passed (then the system's
// sans-serif). Once it is in, the scene is laid out again with its real widths.
window.BWLedgerFont = window.BWLedgerFont || (() => {
  const F = { started: false, ready: false, failed: false };
  F.start = () => {
    if (F.started) return;
    F.started = true;
    const done = ok => {
      if (F.ready) return;
      F.ready = true; F.failed = !ok;
      if (window.BWTV) BWTV.refresh();
    };
    if (!document.fonts || !document.fonts.load) { done(false); return; }
    Promise.all([500, 600, 700].map(w => document.fonts.load(w + ' 12px "Inter Ledger"')))
      .then(l => done(l.every(x => x && x.length)), () => done(false));
    setTimeout(() => done(false), 3000);
  };
  return F;
})();

RENDERERS.ledger = function (cw, ch, o) {
const DIRS = ["right", "up", "down", "left"];
const DIR = DIRS.includes(o && o.direction) ? o.direction : "right", VERT = DIR === "up" || DIR === "down", FLIP = DIR === "left";
const PORT = !!(o && o.portrait), WL = 960, HL = 540;
const W0 = PORT ? HL : WL, H0 = PORT ? WL : HL, W = cw || W0, H = ch || H0;
let SC = { lanes: [], events: [], oddjobs: [], stats: { people: [], st: {} } };
let LANES = [], FOOT = 0, STATIC = null, DYN = [], DET = 2, BUILT = "", KEY = null;
BWLedgerFont.start();

// ---------------------------------------------------------------- geometry
// In scene pixels. Bands: Branch Line's lane height and slot width.
const HEADER = PORT ? 52 : 32, LANE_H = 100, X0 = PORT ? 112 : 150, SEG = 12;
const PAGE_U0 = PORT ? 7.12 : 4.12;
const MAIN_Y = 76, LVL = { 1: 52, 2: 28 }, ROW_STEP0 = 24, VSTEP = 5, CORNER = 7;
// Columns: at least COL_MIN wide, rows ROW_V each side of the trunk, the repo's name in a
// TITLE_H strip; TIP_ROOM past the furthest tip holds a session's disc and words.
const COL_MIN = 230, ROW_V0 = 30, TITLE_H = 66, TIP_ROOM = 34, X0V = 14, FOOT0V = PORT ? 220 : 100;
let ROW_STEP = ROW_STEP0, VGAP = 0, ROW_V = ROW_V0;
const LVL0 = Object.assign({}, LVL);
const vgapOf = sc => VSTEP * Math.max(0, Math.min(4, Math.round(Number(sc && sc.rowGap) || 0)));
function setGap(sc) { VGAP = vgapOf(sc); ROW_STEP = ROW_STEP0 + VGAP; LVL[1] = LVL0[1] - VGAP; LVL[2] = LVL0[2] - 2 * VGAP; ROW_V = ROW_V0 + VGAP; }
const laneExtra = i => (LANES[i] && LANES[i].extra) || 0;
const laneH = i => LANE_H + 2 * VGAP + laneExtra(i) * ROW_STEP;
function laneStart(i) { let y = HEADER; for (let j = 0; j < i; j++) y += laneH(j); return y; }
const laneTop = i => laneStart(i) + 2 * VGAP + laneExtra(i) * ROW_STEP;
const lvl = k => (k <= 2 ? LVL[k] : LVL[2] - (k - 2) * ROW_STEP);
function footFor(sc) {
  if (VERT) return H - FOOT0V;
  const L = sc.lanes || LANES;
  const shapes = sc.pages > 1 && sc.shapes ? sc.shapes : [{ lanes: L.length || 4, extra: L.reduce((s, l) => s + (l.extra || 0), 0) }];
  const v = vgapOf(sc);
  return HEADER + Math.max(...shapes.map(p => p.lanes * (LANE_H + 2 * v) + p.extra * (ROW_STEP0 + v)));
}
// Columns: as wide as the page's lanes allow, every one the same width.
const colW = () => Math.floor(W / Math.max(1, LANES.length));
const colX = i => i * colW() + Math.floor((W - colW() * Math.max(1, LANES.length)) / 2);
const groundY = () => (DIR === "up" ? FOOT - TITLE_H - 10 : HEADER + TITLE_H + 10);
// Along (a) and across (c) the trunk, mapped to the screen by the lane's frame (lines.js):
// a from the lane's start, c from the trunk (+: bands up, columns right).
const at = k => (VERT ? X0V : X0) + k * SEG;
function frameOf(i) {
  if (VERT) return BWLines.frame(DIR, groundY(), colX(i) + Math.floor(colW() / 2));
  return BWLines.frame(DIR, FLIP ? W : 0, laneTop(i) + MAIN_Y);
}
const rowC = level => (VERT ? (level % 2 ? ROW_V : -ROW_V) * Math.ceil(level / 2) : MAIN_Y - lvl(level));
const devC = () => (VERT ? ROW_V : MAIN_Y - LVL[1]);
// Along: where a lane's lines may go to (the dashed "future" of the trunk ends there).
const alongEnd = () => (VERT ? (DIR === "up" ? groundY() - HEADER - 8 : FOOT - groundY() - 8) : W - 18);
// A branch's points: the frame, its parent's and its row's across, fork and tip.
function pointsOf(F, r, b) {
  const cp = b.parent === "develop" && r.develop ? devC() : 0, cr = rowC(b.level);
  const af = at(b.from), aT = at(b.to);
  return { F, cp, cr, af, at: aT, side: VERT ? (cr >= 0 ? 1 : -1) : 1, fork: F.pt(af, cp), tip: F.pt(aT, cr) };
}
// Room for text beside a column's row, outward from x to the column's edge.
function sideRoom(i, x, side) { return side > 0 ? colX(i) + colW() - 8 - x : x - colX(i) - 8; }

// ---------------------------------------------------------------- themes
// Warm graphite and stone, to sit beside the settings app (Foundry). Text pairs are
// at least 4.5:1 on the surface they sit on (WCAG AA); status colours are also told
// apart by their words and shapes, never by colour alone.
const THEMES = {
  dark: {
    bg: "#121110", card: "#1c1a17", cardLine: "#2c2824", head: "#0e0d0c", headLine: "#2c2824",
    text: "#f2ebe1", muted: "#b5a898", dim: "#8f8374", faint: "#4a433b",
    trunk: "#d9cfc2", line: "#9c9080", dev: "#7fb8e6", local: "#8fd0f0",
    ok: "#7fd99c", bad: "#ff8a78", warn: "#ffc35a", info: "#8cc4ec", accent: "#ffb22e", accentInk: "#1c1203",
    chip: "#26231f", chipLine: "#3d3730", okBg: "#1b3324", badBg: "#43211b", warnBg: "#3d2c10", infoBg: "#172b3b",
    ring: "#1c1a17", rowHi: "#2a2117", shadow: "rgba(0,0,0,0.45)",
  },
  light: {
    bg: "#ebe5db", card: "#fffdf9", cardLine: "#ddd3c5", head: "#fffdf9", headLine: "#ddd3c5",
    text: "#1f1a15", muted: "#574c41", dim: "#6c6052", faint: "#cfc4b5",
    trunk: "#3b342d", line: "#8a7d6d", dev: "#2a6aa3", local: "#236f99",
    ok: "#1d7443", bad: "#b0261d", warn: "#8a5600", info: "#1d5f99", accent: "#f5a524", accentInk: "#1f1300",
    chip: "#f4efe7", chipLine: "#d6cbbb", okBg: "#e2f2e6", badBg: "#fae4e0", warnBg: "#fcefd3", infoBg: "#e1edf8",
    ring: "#fffdf9", rowHi: "#fcefd3", shadow: "rgba(60,40,20,0.18)",
  },
};
// The scene's theme (app.js puts display.theme, ?theme= or this screen's choice in it);
// without a scene (view=states) the address or this screen's choice.
function themeName() {
  if (SC && SC.theme) return SC.theme === "light" ? "light" : "dark";
  let v = Q.get("theme");
  if (v == null) try { v = localStorage.getItem("branchwall.tv.theme"); } catch (e) { v = null; }
  return v === "light" ? "light" : "dark";
}
let TH = THEMES[themeName()];
const isLight = () => TH === THEMES.light;

// ---------------------------------------------------------------- drawing helpers
const FONT = '"Inter Ledger", "Inter", "Aptos", "Segoe UI", "Helvetica Neue", "Liberation Sans", Roboto, Arial, sans-serif';
const font = (size, weight) => (weight || 500) + " " + size + "px " + FONT;
// The adapter and markers.js cut long names for the pixel font, with "..": a real ellipsis here.
const ell = s => String(s).replace(/([^.])\.\.$/, "$1\u2026");
function tw(s, size, weight) { s = ell(s); g.font = font(size, weight); return g.measureText(s).width; }
// Text with its vertical centre on yc. align: "left" | "right" | "center". Returns its
// width. mark: it is a project marker (the layout tests check markers land on no text).
function text(s, x, yc, size, weight, color, align, mark) {
  s = ell(s);
  g.font = font(size, weight); g.fillStyle = color; g.textAlign = align || "left"; g.textBaseline = "middle";
  g.fillText(s, x, yc + size * 0.06);
  const w = g.measureText(s).width;
  // tools/uitest: where text is drawn, as for common.js's T (an em tall).
  if (window.__bwText && s.trim() && !NOTE_OFF) __bwText(s, align === "right" ? x - w : align === "center" ? x - w / 2 : x, yc - size / 2, w, size, !!mark);
  return w;
}
// Initials on a disc and the count on its shoulder are marks, the name written beside
// them: not reported as text to tools/uitest (it checks text is big enough to read).
let NOTE_OFF = false;
const mark = f => { NOTE_OFF = true; try { f(); } finally { NOTE_OFF = false; } };
// Shorten s with an ellipsis until it is at most maxW wide.
function fit(s, maxW, size, weight) {
  s = String(s == null ? "" : s);
  if (tw(s, size, weight) <= maxW) return s;
  const ch = Array.from(ell(s).replace(/\u2026$/, ""));
  while (ch.length > 1 && tw(ch.join("") + "\u2026", size, weight) > maxW) ch.pop();
  return ch.length > 1 ? ch.join("") + "\u2026" : "";
}
function rr(x, y, w, h, r) {
  r = Math.max(0, Math.min(r, w / 2, h / 2));
  g.beginPath(); g.moveTo(x + r, y); g.arcTo(x + w, y, x + w, y + h, r); g.arcTo(x + w, y + h, x, y + h, r);
  g.arcTo(x, y + h, x, y, r); g.arcTo(x, y, x + w, y, r); g.closePath();
}
function fillRR(x, y, w, h, r, c) { rr(x, y, w, h, r); g.fillStyle = c; g.fill(); }
function strokeRR(x, y, w, h, r, c, lw, dash) { rr(x, y, w, h, r); g.strokeStyle = c; g.lineWidth = lw || 1; g.setLineDash(dash || []); g.stroke(); g.setLineDash([]); }
function dot(x, y, r, c) { g.beginPath(); g.arc(x, y, r, 0, Math.PI * 2); g.fillStyle = c; g.fill(); }
function ring(x, y, r, c, lw) { g.beginPath(); g.arc(x, y, r, 0, Math.PI * 2); g.strokeStyle = c; g.lineWidth = lw || 1; g.stroke(); }
function mix(a, b, f) { const A = hex(a), B = hex(b); return rgb(A.map((v, i) => v + (B[i] - v) * f)); }
function lum(c) { const [r, gg, b] = hex(c).map(v => { v /= 255; return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); }); return 0.2126 * r + 0.7152 * gg + 0.0722 * b; }
// A person's colour as text on this theme: the bright helmet colours are fine on the
// dark cards, too pale on the light ones, so they are darkened there until they read.
function personInk(c) {
  if (!isLight()) return lum(c) < 0.12 ? shade(c, 0.45) : c;
  let x = c; for (let k = 0; k < 6 && lum(x) > 0.16; k++) x = shade(x, -0.18);
  return x;
}
// A person's colour as a line: on the light theme, darkened until it stands out from the card (3:1).
function personLine(c) { if (!isLight()) return c; let x = c; for (let k = 0; k < 6 && lum(x) > 0.3; k++) x = shade(x, -0.12); return x; }
const discInk = c => (lum(c) > 0.32 ? "#15120f" : "#ffffff");
function initials(name) {
  const parts = String(name || "").trim().split(/[\s._-]+/).filter(Boolean);
  if (!parts.length) return "";
  if (parts.length === 1) return Array.from(parts[0])[0].toUpperCase();
  return (Array.from(parts[0])[0] + Array.from(parts[1])[0]).toUpperCase();
}
// A person's disc: their colour, their initial(s). Anonymous: the colour alone.
function disc(cx, cy, r, color, name, anon) {
  dot(cx, cy, r + 1.2, TH.card);
  dot(cx, cy, r, color);
  if (!anon) { const s = initials(name); if (s) mark(() => text(s, cx, cy, r * (s.length > 1 ? 0.95 : 1.15), 700, discInk(color), "center")); }
}
// A flat chip: rounded rectangle, optional leading dot or glyph, its text. o: { size, fg,
// bg, line, dashed, dot (colour), glyph (fn(x, yc, size) -> width), weight, h, mark }.
// (x, yc): its left edge and vertical centre. Returns its width.
function chip(x, yc, s, o) {
  o = o || {};
  const size = o.size || 9, h = o.h || Math.round(size + 6), pad = o.pad != null ? o.pad : 5, wt = o.weight || 600;
  const lead = o.dot ? size * 0.55 + 4.5 : o.glyph ? size + 3 : 0;
  const w = pad * 2 + lead + (s ? tw(s, size, wt) : 0) - (s ? 0 : 3);
  if (o.measure) return w;
  if (o.kind && window.__bwMark) __bwMark(o.kind, x, yc - h / 2, w, h); // tools/uitest: a project marker, with or without words
  if (o.bg) fillRR(x, yc - h / 2, w, h, o.r != null ? o.r : 3.5, o.bg);
  if (o.line) strokeRR(x + 0.5, yc - h / 2 + 0.5, w - 1, h - 1, o.r != null ? o.r : 3.5, o.line, 1, o.dashed ? [2.5, 2] : null);
  let cx = x + pad;
  if (o.dot) { dot(cx + size * 0.27, yc, size * 0.27, o.dot); cx += size * 0.55 + 4.5; }
  if (o.glyph) { o.glyph(cx, yc, size); cx += size + 3; }
  if (s) text(s, cx, yc, size, wt, o.fg || TH.text, "left", o.mark);
  return w;
}
const chipW = (s, o) => chip(0, 0, s, Object.assign({}, o, { measure: true }));

// A run of items (text, chips, glyphs) from an anchor x on the line yc: to the right of it
// ("left"), or ending at it ("right", mirrored lanes and the left side of a column), the
// first item next to the anchor either way. An item: { w, draw(x, yc), gap }. Returns its width.
const GAP = 5;
const gapOf = it => (it.gap != null ? it.gap : GAP);
function run(items, x, yc, align) {
  items = items.filter(Boolean);
  let cx = x;
  for (const it of items) {
    if (align === "right") { cx -= it.w; it.draw(cx, yc); cx -= gapOf(it); }
    else { it.draw(cx, yc); cx += it.w + gapOf(it); }
  }
  return runW(items);
}
function runW(items) { items = items.filter(Boolean); return items.reduce((s, it, k) => s + it.w + (k < items.length - 1 ? gapOf(it) : 0), 0); }
const tItem = (s, size, weight, color, mark) => (s ? { w: tw(s, size, weight), draw: (x, y) => text(s, x, y, size, weight, color, "left", mark) } : null);
const chipItem = (s, o) => ({ w: chipW(s, o), draw: (x, y) => chip(x, y, s, o) });
const glyphItem = (w, fn) => ({ w, draw: fn, gap: 4 });

// ---------------------------------------------------------------- glyphs (vector)
function gCheck(x, yc, s, c) { g.beginPath(); g.moveTo(x + s * 0.18, yc); g.lineTo(x + s * 0.42, yc + s * 0.24); g.lineTo(x + s * 0.84, yc - s * 0.26); g.strokeStyle = c; g.lineWidth = s * 0.16; g.lineCap = "round"; g.lineJoin = "round"; g.stroke(); g.lineCap = "butt"; }
function gCross(x, yc, s, c) { const a = s * 0.26, m = x + s / 2; g.beginPath(); g.moveTo(m - a, yc - a); g.lineTo(m + a, yc + a); g.moveTo(m + a, yc - a); g.lineTo(m - a, yc + a); g.strokeStyle = c; g.lineWidth = s * 0.16; g.lineCap = "round"; g.stroke(); g.lineCap = "butt"; }
function gTag(x, yc, s, c) { // a luggage-tag outline: the usual "tag" sign
  const h = s * 0.7, w = s * 0.86, y = yc - h / 2;
  g.beginPath(); g.moveTo(x, y + h * 0.5); g.lineTo(x + w * 0.32, y); g.lineTo(x + w, y); g.lineTo(x + w, y + h); g.lineTo(x + w * 0.32, y + h); g.closePath();
  g.fillStyle = c; g.fill(); dot(x + w * 0.36, yc, s * 0.09, TH.card);
}
function gClock(x, yc, s, c) { const cx = x + s / 2, r = s * 0.36; ring(cx, yc, r, c, s * 0.12); g.beginPath(); g.moveTo(cx, yc - r * 0.6); g.lineTo(cx, yc); g.lineTo(cx + r * 0.5, yc); g.strokeStyle = c; g.lineWidth = s * 0.11; g.stroke(); }
function gBang(x, yc, s, c, bg) { const cx = x + s / 2; dot(cx, yc, s * 0.42, c); g.fillStyle = bg || TH.card; g.fillRect(cx - s * 0.06, yc - s * 0.24, s * 0.12, s * 0.28); dot(cx, yc + s * 0.18, s * 0.065, bg || TH.card); }
function gStop(x, yc, s, c, bg) { const cx = x + s / 2; dot(cx, yc, s * 0.42, c); g.fillStyle = bg || TH.card; g.fillRect(cx - s * 0.24, yc - s * 0.07, s * 0.48, s * 0.14); } // a no-entry sign
function gPencil(x, yc, s, c) { // a pencil, its point bottom left
  const at = (a, b) => [x + s * (0.5 + a), yc + s * b];
  g.beginPath(); g.moveTo(...at(0.2, -0.42)); g.lineTo(...at(0.42, -0.2)); g.lineTo(...at(-0.14, 0.36)); g.lineTo(...at(-0.42, 0.42)); g.lineTo(...at(-0.36, 0.14)); g.closePath(); g.fillStyle = c; g.fill();
}
function gMerge(x, yc, s, c) { const a = x + s * 0.25, b = x + s * 0.75; g.beginPath(); g.moveTo(a, yc - s * 0.35); g.lineTo(a, yc + s * 0.35); g.moveTo(a, yc - s * 0.15); g.quadraticCurveTo(a, yc + s * 0.1, b, yc + s * 0.1); g.strokeStyle = c; g.lineWidth = s * 0.13; g.stroke(); dot(b, yc + s * 0.1, s * 0.13, c); }
function gZ(x, yc, s, c) { mark(() => text("z", x + s / 2, yc, s * 0.95, 700, c, "center")); }
// Where a session runs: Linux a terminal prompt, Windows an app window, macOS a command-key
// loop; a remote session a cloud. Neutral marks, not the makers' logos.
function gOS(x, yc, s, os, c) {
  const y = yc - s / 2;
  g.save(); g.strokeStyle = c; g.fillStyle = c; g.lineWidth = Math.max(1, s * 0.11); g.lineCap = "round"; g.lineJoin = "round";
  if (os === "windows") { // an app window: an outline with a solid title bar, square corners
    const t = y + s * 0.1, h = s * 0.8, bar = s * 0.26;
    g.lineCap = "butt"; g.lineJoin = "miter";
    g.strokeRect(x + 0.5, t, s - 1, h); g.fillRect(x + 0.5, t, s - 1, bar);
  }
  else if (os === "macos") {
    const r = s * 0.15, a = x + s * 0.32, b = x + s * 0.68, t = y + s * 0.32, u = y + s * 0.68;
    g.beginPath(); g.moveTo(a, t); g.lineTo(b, t); g.lineTo(b, u); g.lineTo(a, u); g.closePath(); g.stroke();
    for (const [px1, py1] of [[a - r, t - r], [b + r, t - r], [a - r, u + r], [b + r, u + r]]) { g.beginPath(); g.arc(px1, py1, r, 0, Math.PI * 2); g.stroke(); }
  } else { // linux and anything else: a prompt in a rounded box
    rr(x + 0.5, y + 0.5, s - 1, s - 1, s * 0.2); g.stroke();
    g.beginPath(); g.moveTo(x + s * 0.24, y + s * 0.32); g.lineTo(x + s * 0.44, y + s * 0.5); g.lineTo(x + s * 0.24, y + s * 0.68); g.moveTo(x + s * 0.52, y + s * 0.7); g.lineTo(x + s * 0.76, y + s * 0.7); g.stroke();
  }
  g.restore();
}
function gCloud(x, yc, s, c) {
  const y = yc + s * 0.18;
  g.beginPath(); g.arc(x + s * 0.3, y, s * 0.22, Math.PI * 0.5, Math.PI * 1.5); g.arc(x + s * 0.5, y - s * 0.2, s * 0.26, Math.PI, Math.PI * 1.95);
  g.arc(x + s * 0.74, y - s * 0.02, s * 0.2, Math.PI * 1.4, Math.PI * 0.5); g.closePath(); g.fillStyle = c; g.fill();
}
const OS_NAME = { linux: "Linux", windows: "Windows", macos: "macOS" };
// As display.os_marks says (common.js OS_MARKS): the marks above, a word on a small flat chip
// (its widths: adapter.js LEDGER_OS), or nothing.
const osChipLook = () => ({ size: 9, h: 13, pad: 4, fg: TH.muted, bg: TH.chip });
const osItem = os => (!os || OS_MARKS === "none" ? null
  : OS_MARKS === "text" ? chipItem(OS_WORDS[os] || os, osChipLook())
  : glyphItem(10, (x, y) => gOS(x, y, 10, os, TH.muted)));
const cloudItem = on => (on ? glyphItem(12, (x, y) => gCloud(x, y, 12, TH.muted)) : null);

// CI badge: a filled circle with a check or cross; running is a ring (its sweep drawn every frame).
function ciBadge(x, yc, st, r) {
  r = r || 5;
  if (window.__bwMark) __bwMark("ci-" + st, x, yc - r, r * 2, r * 2);
  if (st === "pass") { dot(x + r, yc, r, TH.ok); gCheck(x + r - r * 0.75, yc, r * 1.5, isLight() ? "#fff" : "#0f2416"); }
  else if (st === "fail") { dot(x + r, yc, r, TH.bad); gCross(x + r - r * 0.75, yc, r * 1.5, isLight() ? "#fff" : "#2a0d08"); }
  else if (st === "running") { ring(x + r, yc, r - 1, TH.faint, 2); DYN.push({ k: "spin", x: x + r, y: yc, r: r - 1 }); }
  else return 0;
  return r * 2;
}
const ciItem = (st, r) => (st === "pass" || st === "fail" || st === "running" ? { w: 2 * (r || 4.5), draw: (x, y) => ciBadge(x, y, st, r || 4.5) } : null);

// ---------------------------------------------------------------- the key (view=guide)
// Where each kind of thing was first drawn, in scene pixels, for the numbered key.
// Two kinds first drawn at the same spot: the later badge moves along until it is clear.
function key(kind, x, y) {
  if (!KEY || KEY.has(kind) || !isFinite(x) || !isFinite(y)) return;
  for (let k = 0; k < 8 && [...KEY.values()].some(([a, b]) => Math.abs(a - x) < 17 && Math.abs(b - y) < 13); k++) x += 18;
  KEY.set(kind, [x, y]);
}
const keyText = k => (typeof KEY_TEXT[k] === "function" ? KEY_TEXT[k]() : KEY_TEXT[k]);
const KEY_TEXT = {
  repo: "card = a repo", trunk: "thick line = main or master", commit: "dot = a commit", branch: "line = a branch",
  merged: "arch = merged (dashed: squashed or rebased)", develop: "blue line = develop", local: "dashed blue = only on a computer",
  session: "disc = a session: initials, the person's colour", working: "green = working", thinking: "blue = thinking",
  waiting: "amber, filled = needs approval", idle: "amber outline = your turn", asleep: "dimmed = asleep",
  none: "open ring = no session (dotted: for a while)", ci: "\u2713 / \u2715 = CI passed / failed", ciRun: "turning ring = CI running",
  os: () => (OS_MARKS === "text" ? "linux / win / mac = where it runs" : "mark = where it runs (Linux, Windows, macOS)"), remote: "cloud = remote session", helpers: "count on the disc = sub-agents",
  tag: "tag = a release tag (amber: new)", review: "chips = review state", label: "chip with a dot = a label",
  milestone: "bar = milestone progress", wip: "red chip = more open PRs than the limit",
};

// ---------------------------------------------------------------- states
// What each session state is called on this board, its colour and how loud it is.
const STATE = {
  working: { word: "working", c: () => TH.ok },
  thinking: { word: "thinking", c: () => TH.info },
  waiting: { word: "needs approval", c: () => TH.warn, loud: true },
  idle: { word: "your turn", c: () => TH.warn },
  asleep: { word: "asleep", c: () => TH.dim },
};
// The chip for a session state: (x, yc) as chip(). Returns its width (o.measure: only measure).
function stateChip(x, yc, state, word, o) {
  const s = STATE[state] || STATE.idle, c = s.c();
  const base = { size: 9, h: 14 };
  const look = state === "waiting" ? { fg: TH.accentInk, bg: TH.accent, glyph: (gx, gy, sz) => gBang(gx, gy, sz, TH.accentInk, TH.accent) }
    : state === "working" ? { fg: c, bg: TH.okBg, dot: c }
    : state === "thinking" ? { fg: c, bg: TH.infoBg, dot: c }
    : state === "idle" ? { fg: c, line: c }
    : { fg: c, bg: TH.chip };
  return chip(x, yc, word || s.word, Object.assign(base, look, o || {}));
}

// ---------------------------------------------------------------- markers as chips
const REVIEW = {
  conflict: m => ({ s: "conflict", fg: TH.bad, bg: TH.badBg, glyph: (x, y, s) => gBang(x, y, s, TH.bad, TH.badBg) }),
  blocked: m => ({ s: "blocked", fg: TH.bad, bg: TH.badBg, glyph: (x, y, s) => gStop(x, y, s, TH.bad, TH.badBg) }),
  changes: m => ({ s: "changes requested", fg: TH.bad, bg: TH.badBg, glyph: (x, y, s) => gPencil(x, y, s, TH.bad) }),
  review: m => ({ s: m.text ? "review " + m.text : "review", fg: TH.warn, bg: TH.warnBg, glyph: (x, y, s) => gClock(x, y, s, TH.warn) }),
  approved: m => ({ s: "approved", fg: TH.ok, bg: TH.okBg, glyph: (x, y, s) => gCheck(x, y, s, TH.ok) }),
  draft: m => ({ s: "draft", fg: TH.muted, line: TH.chipLine, dashed: true }),
  stale: m => ({ s: "stale " + (m.text || ""), fg: TH.muted, bg: TH.chip }),
};
function markChip(m) {
  if (m.k === "label") {
    const c = m.col || BWMarkers.LABEL_PAL.grey;
    return { s: m.text, fg: TH.text, bg: TH.chip, line: TH.chipLine, dot: isLight() ? c.bg : c.edge, label: true, mark: true };
  }
  const f = REVIEW[m.k];
  return f ? Object.assign(f(m), { mark: true, kind: m.k }, m.short ? { s: "", pad: 3 } : null) : null; // short (fitBranch): the icon alone
}
// Fit the name and its markers into room, giving way in the order every style shares
// (BWMarkers.fitBranch): problem markers are always there, as an icon when their words do
// not fit. locW: the local chip's width. Returns { name, loc (draw the local chip), chips }.
const markLook = m => Object.assign({ size: 9 }, markChip(m));
function fitLabel(label, marks, room, minName, size, locW) {
  const f = BWMarkers.fitBranch(marks, tw(label, size, 600), minName, room, { gap: GAP, w: m => { const c = markLook(m); return chipW(c.s, c); }, chip: locW ? locW + GAP : 0 });
  return { name: fit(label, f.nameMax, size, 600), loc: f.chip, chips: f.marks.map(markLook) };
}

// ---------------------------------------------------------------- lanes: cards and titles
function laneRect(i) {
  if (VERT) return { x: colX(i) + 3, y: HEADER + 3, w: colW() - 6, h: FOOT - HEADER - 6 };
  return { x: 6, y: laneStart(i) + 3, w: W - 12, h: laneH(i) - 6 };
}
function laneCard(i) {
  const r = laneRect(i);
  fillRR(r.x, r.y, r.w, r.h, 6, TH.card);
  strokeRR(r.x + 0.5, r.y + 0.5, r.w - 1, r.h - 1, 6, TH.cardLine, 1);
  key("repo", r.x + 10, r.y + 6);
}
// A band's own column (left; right when mirrored): its name, repo and live count, WIP, milestone.
function laneHead(i, r) {
  const top = laneStart(i), colW1 = X0 - 28, mk = r.markers || {};
  const x = FLIP ? W - 16 : 16, al = FLIP ? "right" : "left";
  const title = r.nick || r.name, wipW = mk.wip ? chipW(mk.wip.text, { size: 9 }) + GAP : 0;
  const wipBeside = mk.wip && tw(title, 15, 700) + wipW <= colW1;
  const items1 = [tItem(fit(title, colW1 - (wipBeside ? wipW : 0), 15, 700), 15, 700, TH.text)];
  if (wipBeside) items1.push(chipItem(mk.wip.text, { size: 9, fg: TH.bad, bg: TH.badBg, mark: true }));
  run(items1, x, top + 18, al);
  if (mk.wip) key("wip", x + (FLIP ? -30 : 30), top + 18);
  // The repo's own name, how many sessions are live, how many are not shown: the name goes first when it is tight.
  let list = [r.nick ? r.name : "", r.live ? r.live + " live" : "", r.hidden ? "+" + r.hidden + " not shown" : ""].filter(Boolean);
  const join = l => l.join("  \u00b7  ");
  const wip2 = mk.wip && !wipBeside ? chipItem(mk.wip.text, { size: 9, fg: TH.bad, bg: TH.badBg, mark: true }) : null;
  const room2 = colW1 - (wip2 ? wip2.w + GAP : 0);
  if (list.length > 1 && tw(join(list), 9.5, 500) > room2 && r.nick) list = list.slice(1);
  const parts = join(list);
  run([wip2, parts ? tItem(fit(parts, room2, 9.5, 500), 9.5, 500, TH.muted) : null], x, top + 34, al);
  if (mk.milestone) milestone(mk.milestone, FLIP ? W - 16 - colW1 : 16, top + 50, colW1, FLIP);
}
// A milestone: its title, a slim progress bar with closed/total and when it is due.
// right: aligned to the right edge of its room (mirrored lanes).
function milestone(m, x, y, w, right) {
  const cnt = m.total ? m.closed + "/" + m.total : "", cntW = cnt ? tw(cnt, 9, 600) + 5 : 0;
  // The bar gives way to the count and the due date, down to 30 px.
  const bw = Math.max(30, Math.min(70, w * 0.55, w - 5 - cntW - (m.due ? tw(m.due, 9, 600) : 0)));
  text(fit(m.title, w, 9, 600), right ? x + w : x, y, 9, 600, TH.muted, right ? "right" : "left", true);
  const by = y + 10;
  const due = m.due ? fit(m.due, Math.max(0, w - bw - 5 - cntW), 9, 600) : "";
  const total = bw + 5 + cntW + (due ? tw(due, 9, 600) : 0);
  const bx = right ? x + w - total : x;
  fillRR(bx, by - 2, bw, 4, 2, TH.faint);
  const f = Math.max(0, Math.min(1, m.frac));
  if (f > 0) fillRR(bx, by - 2, Math.max(4, bw * f), 4, 2, m.done ? TH.ok : m.late ? TH.bad : TH.info);
  let cx = bx + bw + 5;
  if (cnt) cx += text(cnt, cx, by, 9, 600, TH.muted, "left", true) + 5;
  if (due) text(due, cx, by, 9, 600, m.late ? TH.bad : m.done ? TH.ok : TH.muted, "left", true);
  key("milestone", bx + bw / 2, by);
}
// A column's title strip: the repo's name, its trunk with CI, live count and WIP, the milestone.
function columnTitle(i, r) {
  const x = colX(i) + 12, w = colW() - 24, mk = r.markers || {};
  const y0 = DIR === "up" ? FOOT - TITLE_H - 3 : HEADER + 5;
  g.fillStyle = TH.cardLine; g.fillRect(colX(i) + 8, DIR === "up" ? y0 - 2 : y0 + TITLE_H - 1, colW() - 16, 1);
  text(fit(r.nick || r.name, w, 14, 700), x, y0 + 11, 14, 700, TH.text);
  const meta = [tItem(fit(r.trunk, 70, 9.5, 700), 9.5, 700, TH.text), ciItem(r.mainCI, 4.5)];
  const live = [r.live ? r.live + " live" : "", r.hidden ? "+" + r.hidden + " not shown" : ""].filter(Boolean).join("  \u00b7  ");
  const wip = mk.wip ? chipItem(mk.wip.text, { size: 9, fg: TH.bad, bg: TH.badBg, mark: true }) : null;
  const used = runW(meta) + GAP + (wip ? wip.w + GAP : 0);
  if (live && w - used > 24) meta.push(tItem(fit(live, w - used, 9.5, 500), 9.5, 500, TH.muted));
  if (wip && runW(meta) + GAP + wip.w <= w) meta.push(wip);
  run(meta, x, y0 + 28, "left");
  key("trunk", x + 8, y0 + 28);
  if (mk.wip) key("wip", x + w - 10, y0 + 28);
  if (mk.milestone) milestone(mk.milestone, x, y0 + 44, w, false);
}

// ---------------------------------------------------------------- lines
// A polyline through (a, c) points of frame F with rounded corners, as one path.
// Returns the screen points.
function poly(F, pts, rad) {
  const P = pts.map(p => F.pt(p[0], p[1]));
  g.beginPath(); g.moveTo(P[0][0], P[0][1]);
  for (let k = 1; k < P.length - 1; k++) {
    const a = P[k - 1], b = P[k], c = P[k + 1];
    const r = Math.min(rad || CORNER, Math.hypot(b[0] - a[0], b[1] - a[1]) / 2, Math.hypot(c[0] - b[0], c[1] - b[1]) / 2);
    g.arcTo(b[0], b[1], c[0], c[1], Math.max(0.01, r));
  }
  g.lineTo(P[P.length - 1][0], P[P.length - 1][1]);
  return P;
}
function strokeLine(c, w, dash, alpha) {
  g.save(); if (alpha != null) g.globalAlpha = alpha;
  g.strokeStyle = c; g.lineWidth = w; g.lineJoin = "round"; g.lineCap = "round"; g.setLineDash(dash || []); g.stroke(); g.restore();
}
function commitDot(p, c, r) { dot(p[0], p[1], (r || 2.3) + 1.3, TH.card); dot(p[0], p[1], r || 2.3, c); }
const branchPts = P => [[P.af, P.cp], [P.af, P.cr], [P.at, P.cr]];

function drawLane(i, r) {
  const F = frameOf(i);
  laneCard(i);
  if (VERT) columnTitle(i, r); else laneHead(i, r);
  const a0 = VERT ? 0 : X0 - 14, tEnd = at(r.commits);
  // Trunk name (bands), before the line, with its CI.
  if (!VERT) {
    const p = F.pt(a0 - 6, 0);
    run([tItem(fit(r.trunk, X0 - 60, 10, 700), 10, 700, TH.text), ciItem(r.mainCI, 5)], p[0], p[1], FLIP ? "left" : "right");
    key("trunk", p[0] + (FLIP ? 12 : -12), p[1]);
  }
  // Where the trunk goes next: a faint dashed line to the lane's end.
  if (alongEnd() > tEnd + 12) { poly(F, [[tEnd + 6, 0], [alongEnd(), 0]]); strokeLine(TH.faint, 1.5, [2, 4]); }
  // Merged branches first: they are history, drawn quietly behind.
  const merged = r.branches.filter(b => b.merged), open = r.branches.filter(b => !b.merged);
  for (const b of merged) drawMergedLine(F, r, b);
  if (r.develop) drawDevelop(F, r);
  // The trunk.
  poly(F, [[a0, 0], [tEnd, 0]]); strokeLine(TH.trunk, 3.2);
  for (let k = 1; k < r.commits; k++) { const p = F.pt(at(k), 0); dot(p[0], p[1], 2.25, TH.trunk); if (k === 6) key("commit", p[0], p[1]); } // commits: beads on the line, quiet
  commitDot(F.pt(tEnd, 0), TH.trunk, 3.6);
  for (const b of open) drawOpenLine(F, r, b);
  // Commits a rebase copied onto the trunk: its beads in the merged colour.
  for (const b of merged) if (b.style === "rebase") {
    const n = b.n || (b.to - b.from), c = b.parent === "develop" && r.develop ? devC() : 0;
    for (let k = b.to - n + 1; k < b.to; k++) { const p = F.pt(at(k), c); dot(p[0], p[1], 2.4, TH.ok); }
  }
  // Joins over the lines.
  for (const b of merged) {
    const P = pointsOf(F, r, b), j = F.pt(P.at, P.cp);
    commitDot(P.fork, b.parent === "develop" ? TH.dev : TH.trunk, 2.2);
    commitDot(j, TH.ok, 3);
    const m = (SC.merging || []).find(m => m.repo === r.id && m.name === b.name);
    if (m || b.mergingNow) {
      const pts = [P.fork, F.pt(P.af, P.cr), P.tip, j].map(p => [p[0], p[1]]);
      DYN.push({ k: "merge", x: j[0], y: j[1], at: m ? m.at : Date.now(), pts, flow: !!m });
    }
  }
  // Tags on the trunk.
  for (const tg of r.tags || []) tagChip(F, tg, r.train === tg.at);
  if (r.train != null && !(r.tags || []).some(tg => tg.at === r.train)) tagChip(F, { at: r.train, label: "release", release: true }, true);
  // Labels and session tags last, over every line.
  if (r.develop) developLabel(i, F, r);
  for (const b of merged) mergedLabel(i, F, r, b);
  for (const b of open) openLabel(i, F, r, b);
}

function lineStyle(b) {
  if (b.local) return { c: TH.local, w: b.who ? 2.6 : 2.4, dash: [5, 3.5] };
  if (b.who) return { c: personLine(b.color), w: 2.6 };
  if (b.state === "none") return { c: TH.line, w: 2.2, dash: b.cobweb ? [1, 4.5] : null };
  return { c: TH.line, w: 2.4 };
}
function drawOpenLine(F, r, b) {
  const P = pointsOf(F, r, b), st = lineStyle(b);
  poly(F, branchPts(P));
  strokeLine(st.c, st.w, st.dash);
  // Its newest commits that are only on someone's computer (unpushed): that end dashed in the local blue.
  if (!b.local && b.unpushed > 0) {
    const a1 = Math.max(P.af + CORNER + 2, at(Math.max(b.from + 1, b.to - b.unpushed)));
    if (a1 < P.at) { poly(F, [[a1, P.cr], [P.at, P.cr]]); strokeLine(TH.card, st.w + 1.2); poly(F, [[a1, P.cr], [P.at, P.cr]]); strokeLine(TH.local, st.w, [5, 3.5]); key("local", ...F.pt((a1 + P.at) / 2, P.cr)); }
  }
  commitDot(P.fork, b.parent === "develop" ? TH.dev : TH.trunk, 2.4);
  const k = F.pt(Math.min(P.at - 10, P.af + 40), P.cr);
  key(b.local ? "local" : "branch", k[0], k[1]);
  // The tip: an open ring where nobody works on it (sessionTag puts the person's disc there).
  if (!b.who) { dot(P.tip[0], P.tip[1], 4.6, TH.card); ring(P.tip[0], P.tip[1], 3.2, st.c, 1.8); key("none", P.tip[0], P.tip[1]); }
  if (b.helpers && b.who && b.state === "working") DYN.push({ k: "helpers", F, a1: P.af + CORNER + 24, a2: Math.max(P.af + CORNER + 40, P.at - 16), c: P.cr, n: b.helpers, col: personLine(b.color) });
}
function drawMergedLine(F, r, b) {
  const P = pointsOf(F, r, b);
  poly(F, [[P.af, P.cp], [P.af, P.cr], [P.at, P.cr], [P.at, P.cp]], 11);
  strokeLine(TH.line, 2, b.style === "merge" ? null : [4, 3.5], isLight() ? 0.75 : 0.6);
  const k = F.pt(P.at - 12, P.cr); key("merged", k[0], k[1]);
}
function drawDevelop(F, r) {
  const d = r.develop, dc = devC();
  for (const rel of r.releases || []) { poly(F, [[at(rel.at) - CORNER - 4, dc], [at(rel.at), dc], [at(rel.at), 0]]); strokeLine(TH.dev, 2.4); }
  poly(F, [[at(d.from), 0], [at(d.from), dc], [at(d.to), dc]]); strokeLine(TH.dev, 3);
  for (let k = d.from + 1; k < d.to; k++) if (at(k) > at(d.from) + CORNER + 2) { const p = F.pt(at(k), dc); dot(p[0], p[1], 2.3, TH.dev); }
  commitDot(F.pt(at(d.to), dc), TH.dev, 3.2);
  for (const rel of r.releases || []) commitDot(F.pt(at(rel.at), 0), TH.dev, 3);
  const k = F.pt(at(d.to) - 20, dc); key("develop", k[0], k[1]);
}
// Develop's name, CI and how far ahead it is: above its line after the corner (bands),
// beside it (columns).
function developLabel(i, F, r) {
  const d = r.develop, dc = devC(), A = labelSpot(i, F, at(d.from), dc, at(d.to), 1);
  const name = tItem(fit(d.name, Math.max(30, A.room - 10), 10, 700), 10, 700, TH.dev), ci = ciItem(d.ci, 4.5);
  const long = String(d.aheadLong || "").replace(new RegExp("^" + d.name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + ":\\s*"), ""); // the name is already there
  const room = A.room - runW([name, ci]) - GAP;
  const sign = long && tw(long, 9, 600) + 12 <= room ? long : d.ahead;
  const signItem = sign && room > 30 ? chipItem(fit(sign, room - 12, 9, 600), { size: 9, fg: TH.dev, bg: TH.infoBg }) : null;
  run([name, ci, signItem], A.x, A.y, A.align);
}
// Where a branch's label goes: bands above its row just after the corner, running
// towards the tip; columns beside the row, outward. Returns { x, y, align, room }.
function labelSpot(i, F, af, cr, aT, side) {
  if (VERT) { // a second line (markers) under the first, both clear of the corner
    const p = F.pt(af + CORNER + 9 + (DIR === "up" ? 15 : 0), cr), x = p[0] + side * 8;
    return { x, y: p[1], y2: p[1] + 15, align: side > 0 ? "left" : "right", room: sideRoom(i, x, side) };
  }
  const p = F.pt(af + CORNER + 5, cr), q = F.pt(aT, cr);
  return { x: p[0], y: p[1] - 9.5, align: FLIP ? "right" : "left", room: Math.abs(q[0] - p[0]) - 2 };
}
function tagChip(F, tg, fresh) {
  const s = tg.label, o = { size: 9, h: 13, pad: 4, weight: 600 };
  if (fresh) Object.assign(o, { fg: TH.accentInk, bg: TH.accent, glyph: (gx, gy, sz) => gTag(gx, gy, sz, TH.accentInk) });
  else if (tg.release) Object.assign(o, { fg: TH.text, bg: TH.chip, line: tg.pre ? TH.chipLine : TH.muted, dashed: tg.pre, glyph: (gx, gy, sz) => gTag(gx, gy, sz, TH.muted) });
  else Object.assign(o, { fg: TH.muted, bg: TH.card, line: TH.chipLine, glyph: (gx, gy, sz) => gTag(gx, gy, sz, TH.dim) });
  const p = F.pt(at(tg.at), 0);
  if (VERT) { // on the trunk at its commit, over the lines beside it
    const maxW = 2 * ROW_V + 8, label = fit(s, maxW - 22, 9, 600), w = chipW(label, o);
    chip(p[0] - w / 2, p[1], label, Object.assign(o, { line: o.line || TH.chipLine }));
    key("tag", p[0], p[1]);
    return;
  }
  const w = chipW(s, o), lo = FLIP ? 14 : X0 - 10, hi = FLIP ? W - X0 + 10 : W - 14;
  const cx = Math.max(lo, Math.min(hi - w, p[0] - w / 2)), cy = p[1] + 13.5;
  g.beginPath(); g.moveTo(p[0], p[1] + 3); g.lineTo(p[0], cy - 6); strokeLine(fresh ? TH.accent : TH.chipLine, 1.2);
  chip(cx, cy, s, o);
  key("tag", cx + w / 2, cy);
}

// The branch's label: name, CI, local, markers; then at the tip who is on it.
function openLabel(i, F, r, b) {
  const P = pointsOf(F, r, b), size = 10.5;
  const A = labelSpot(i, F, P.af, P.cr, P.at, P.side);
  const ci = ciItem(b.ci, 4.5), loc = localText(b), locItem = loc ? chipItem(loc, { size: 9, fg: TH.local, line: TH.local }) : null;
  if (VERT) { // columns: the name and CI, and under them the markers, as room allows
    const name = tItem(fit(b.label, A.room - (ci ? ci.w + GAP : 0), size, 600), size, 600, b.state === "none" ? TH.muted : TH.text);
    run([name, ci], A.x, A.y, A.align);
    const f = fitLabel("", b.marks, A.room + GAP, 0, size, locItem ? locItem.w : 0);
    run([f.loc ? locItem : null].concat(f.chips.map(c => chipItem(c.s, c))), A.x, A.y2, A.align);
    const kx = A.x + (A.align === "right" ? -20 : 20);
    if (b.ci === "running") key("ciRun", kx, A.y); else if (b.ci) key("ci", kx, A.y);
    for (const c of f.chips) key(c.label ? "label" : "review", kx, A.y2);
    if (b.who) sessionTag(i, P, b); else idleNote(i, P, b);
    return;
  }
  // display.branch_label "end": the name is after the person's, the rest takes its place here.
  const f = fitLabel(SC.labelEnd ? "" : b.label, b.marks, A.room - (ci ? ci.w + GAP : 0) - (SC.labelEnd ? 0 : GAP), 60, size, locItem ? locItem.w : 0);
  const items = [tItem(f.name, size, 600, b.state === "none" ? TH.muted : TH.text), ci, f.loc ? locItem : null].concat(f.chips.map(c => chipItem(c.s, c)));
  run(items, A.x, A.y, A.align);
  const kx = A.x + (A.align === "right" ? -20 : 20);
  if (b.ci === "running") key("ciRun", kx, A.y); else if (b.ci) key("ci", kx, A.y);
  for (const c of f.chips) key(c.label ? "label" : "review", kx, A.y);
  if (b.who) sessionTag(i, P, b);
  else idleNote(i, P, b);
}
function mergedLabel(i, F, r, b) {
  const P = pointsOf(F, r, b), A = labelSpot(i, F, P.af, P.cr, P.at, P.side);
  const how = b.style === "squash" ? "squashed" : b.style === "rebase" ? "rebased" : "merged";
  let word = tItem(b.mergingNow ? how + " just now" : how, 9, 600, TH.ok);
  if (VERT && A.room - 14 - word.w - GAP < 60) word = A.room - 14 - tw(how, 9, 600) - GAP >= 60 ? tItem(how, 9, 600, TH.ok) : null; // a narrow column: the name first
  // Bands: up to 170 px of name, less where the lane ends first.
  const room = VERT ? A.room - 14 - (word ? word.w + GAP : 0) : Math.min(170, (FLIP ? A.x : W - A.x) - 12 - 10 - 4 - GAP - word.w);
  run([tItem(fit(b.label, Math.max(20, room), 10, 500), 10, 500, TH.dim), glyphItem(10, (x, y) => gMerge(x, y, 10, TH.ok)), word], A.x, A.y, A.align);
}
// Where a session's disc and words go. Bands: the disc on the tip, the name after it, then
// the state in a chip; on the lowest row (nothing under it but the trunk), and for your
// turn and asleep, which carry a time, the chip goes under the name. Columns: the disc just past the tip, the name beside
// it outward and the state under the name.
function tagSpot(i, P) {
  if (VERT) {
    const d = P.F.pt(P.at + 11, P.cr), x = d[0] + P.side * 11;
    return { dx: d[0], dy: d[1], x, y: d[1] - 7, y2: d[1] + 7.5, align: P.side > 0 ? "left" : "right", room: sideRoom(i, x, P.side), two: true };
  }
  const x = P.tip[0] + (FLIP ? -12 : 12);
  return { dx: P.tip[0], dy: P.tip[1], x, y: P.tip[1], y2: P.tip[1] + 14.5, align: FLIP ? "right" : "left", room: 400, two: false };
}
function sessionTag(i, P, b) {
  const s = STATE[b.state] || STATE.idle, asleep = b.state === "asleep", T0 = tagSpot(i, P);
  const color = asleep ? mix(b.color, TH.card, 0.45) : b.color;
  disc(T0.dx, T0.dy, 7.5, color, b.who, b.anon);
  key("session", T0.dx, T0.dy);
  if (b.helpers && b.state === "working") { // the number of sub-agents, on the disc's shoulder
    const bx = T0.dx + (T0.align === "right" ? 6.5 : -6.5), by = T0.dy - 6.5; // on the side away from the words
    dot(bx, by, 4.8, TH.card); dot(bx, by, 4, TH.info);
    mark(() => text(String(Math.min(9, b.helpers)), bx, by, 6.5, 700, isLight() ? "#fff" : "#0c1a26", "center"));
    key("helpers", bx + 4, by - 4);
  }
  const extra = b.extra ? chipItem("+" + b.extra, { size: 9, fg: TH.muted, bg: TH.chip }) : null;
  let os = osItem(b.os), cl = cloudItem(b.remote);
  // In a column the word shares a narrow line: the name gives way to it down to 24 px, and
  // where even that does not fit the word goes (as in engine.js).
  const word = OS_MARKS === "text" && T0.two;
  if (word && os && T0.room < (b.anon ? 0 : Math.min(24, tw(b.who, 10.5, 700)) + GAP) + runW([os, cl, extra])) os = null;
  if (os) key("os", T0.x + 30, T0.y); if (b.remote) key("remote", T0.x + 44, T0.y);
  const fixedW = runW([os, cl, extra]) + (os || cl || extra ? GAP : 0);
  const nameS = b.anon ? "" : T0.two ? fit(b.who, Math.max(16, T0.room - fixedW), 10.5, 700) : b.who;
  const line1 = [tItem(nameS, 10.5, 700, asleep ? TH.muted : personInk(b.color)), os, cl, extra];
  let stateItem;
  if (b.state === "idle" || b.state === "asleep") {
    let word = s.word + (b.since ? " " + b.since : "");
    if (T0.two && stateChip(0, 0, "idle", word, { measure: true, h: 13, pad: 4 }) > T0.room) word = s.word; // a narrow column: drop the time
    stateItem = asleep ? tItem(word, 9, 600, TH.dim) : { w: stateChip(0, 0, "idle", word, { measure: true, h: 13, pad: 4 }), draw: (x, y) => stateChip(x, y, "idle", word, { h: 13, pad: 4 }) };
  } else {
    // A narrow column: "needs approval" shortened to "approve?" rather than past the card's edge.
    const word = T0.two && stateChip(0, 0, b.state, null, { measure: true }) > T0.room && b.state === "waiting" ? "approve?" : null;
    const w = stateChip(0, 0, b.state, word, { measure: true });
    stateItem = { w, draw: (x, y) => {
      stateChip(x, y, b.state, word);
      if (s.loud) DYN.push({ k: "glow", x, y, w, h: 14 });
      if (b.state === "working") DYN.push({ k: "breathe", x: x + 5 + 9 * 0.27, y, r: 9 * 0.27, c: s.c() }); // chip(): pad 5, then the dot
    } };
  }
  key(b.state, T0.x + 40, T0.y2);
  // Bands: the state after the name, except on the lowest row and for your turn and asleep (adapter.js tagSlots).
  const after = !T0.two && b.level !== 1 && b.state !== "idle" && b.state !== "asleep";
  if (SC.labelEnd && !VERT) line1.push(tItem(fit(b.label, (FLIP ? T0.x : W - T0.x) - 12 - runW(line1) - GAP - (after ? stateItem.w + GAP : 0), 10, 500), 10, 500, TH.muted));
  if (after) { run(line1.concat([stateItem]), T0.x, T0.y, T0.align); return; }
  const oneLine = [os, cl, extra, stateItem];
  if (b.anon && T0.two && !(word && os && runW(oneLine) > T0.room)) { run(oneLine, T0.x, T0.dy, T0.align); return; }
  run(line1, T0.x, T0.y, T0.align);
  run([stateItem], T0.two ? T0.x : T0.x + (FLIP ? 4 : -4), T0.y2, T0.align);
}
// A branch nobody is on: how long, after the open ring (display.idle_text).
function idleNote(i, P, b) {
  if (VERT) {
    if (!b.idleText) return;
    const p = P.F.pt(P.at + 9, P.cr), x = p[0] + P.side * 8, room = sideRoom(i, x, P.side);
    run([tItem(fit(b.idleText, Math.max(16, room), 9.5, 500), 9.5, 500, TH.dim)], x, p[1], P.side > 0 ? "left" : "right");
    return;
  }
  const note = b.idleText ? tItem(b.idleText, 9.5, 500, TH.dim) : null, x = P.tip[0] + (FLIP ? -9 : 9);
  const items = [SC.labelEnd ? tItem(fit(b.label, (FLIP ? x : W - x) - 12 - (note ? note.w + GAP : 0), 10.5, 600), 10.5, 600, TH.muted) : null, note];
  run(items, x, P.tip[1], FLIP ? "right" : "left");
}

// ---------------------------------------------------------------- header
function drawLogo(x, yc) {
  // Three commits on a line, one branching up: the board in one glyph.
  g.beginPath(); g.moveTo(x, yc + 4); g.lineTo(x + 18, yc + 4); g.moveTo(x + 6, yc + 4); g.lineTo(x + 6, yc - 1); g.arcTo(x + 6, yc - 4, x + 9, yc - 4, 3); g.lineTo(x + 16, yc - 4);
  strokeLine(TH.accent, 2);
  for (const [px1, py1] of [[x + 1, yc + 4], [x + 12, yc + 4], [x + 16, yc - 4]]) { dot(px1, py1, 2.6, TH.head); dot(px1, py1, 1.8, TH.accent); }
}
function drawHeader(t, sc) {
  const h1 = PORT ? 30 : HEADER, yc = h1 / 2;
  g.fillStyle = TH.head; g.fillRect(0, 0, W, HEADER);
  g.fillStyle = TH.headLine; g.fillRect(0, HEADER - 1, W, 1);
  drawLogo(12, yc);
  let x = 38;
  x += text("Branchwall", x, yc, 13, 700, TH.text) + 10;
  if (sc.view) x += text(fit(sc.view, 140, 11, 500), x, yc, 11, 500, TH.muted) + 12;
  if (sc.title) { text(sc.title, x, yc, 11, 500, TH.muted); return; }
  // Right: clock, page, then the state counts.
  let rx = W - 12;
  rx -= text(sc.clock || "", rx, yc, 13, 700, TH.text, "right") + 12;
  if (sc.pages > 1) rx -= text((sc.page + 1) + "/" + sc.pages, rx, yc, 10, 600, TH.muted, "right") + 12;
  let y2 = yc;
  if (PORT) { g.fillStyle = TH.headLine; g.fillRect(10, h1, W - 20, 1); y2 = h1 + (HEADER - h1) / 2; rx = W - 12; x = 12; }
  const st = (sc.stats && sc.stats.st) || {};
  const counts = [["asleep", st.asleep, TH.dim], ["idle", st.idle, TH.warn], ["thinking", st.thinking, TH.info], ["working", st.working, TH.ok]];
  for (const [k, n, c] of counts) {
    if (!n) continue;
    const word = n + " " + (k === "idle" ? "your turn" : k), w = chipW(word, { size: 9.5, dot: c });
    rx -= w; chip(rx, y2, word, { size: 9.5, dot: c, fg: TH.text, bg: TH.chip }); rx -= 5;
  }
  if (st.waiting) {
    const word = st.waiting + " needs approval", w = chipW(word, { size: 9.5, glyph: () => 0 });
    rx -= w;
    const on = 0.5 + 0.5 * Math.sin(t * Math.PI); // a slow pulse: the one count that wants a person
    g.save(); g.globalAlpha = 0.25 + 0.35 * on; fillRR(rx - 2.5, y2 - 10, w + 5, 20, 6, TH.accent); g.restore();
    chip(rx, y2, word, { size: 9.5, fg: TH.accentInk, bg: TH.accent, glyph: (gx, gy, sz) => gBang(gx, gy, sz, TH.accentInk, TH.accent) });
    rx -= 5;
  }
  // People: a disc and name each, then their count (display.header_people), or the total.
  const people = (sc.stats && sc.stats.people) || [];
  if (sc.stats && sc.stats.total > 0) { const s = sc.stats.total + (sc.stats.total === 1 ? " session" : " sessions"); if (x + tw(s, 10, 600) < rx - 12) text(s, x, y2, 10, 600, TH.muted); }
  x += 2;
  for (let k = 0; k < people.length; k++) {
    const p = people[k], nw = p.anon ? 0 : tw(p.name, 10, 600) + 4, w = 16 + nw + tw(String(p.n), 10, 600) + 12;
    if (x + w > rx - 12) { text("+" + (people.length - k), x, y2, 10, 600, TH.muted); break; }
    disc(x + 6, y2, 6, p.color, p.name, p.anon);
    x += 16;
    if (!p.anon) x += text(p.name, x, y2, 10, 600, TH.text) + 4;
    x += text(String(p.n), x, y2, 10, 600, TH.muted) + 12;
  }
}

// ---------------------------------------------------------------- footer
const EVENT = {
  warn: () => [gBang, TH.warn], ok: () => [gCheck, TH.ok], fail: () => [gCross, TH.bad], pr: () => [gMerge, TH.info],
  tag: () => [gTag, TH.accent], start: () => [(x, y, s, k) => dot(x + s / 2, y, s * 0.22, k), TH.ok], sleep: () => [gZ, TH.dim],
  ci: () => [(x, y, s, k) => ring(x + s / 2, y, s * 0.3, k, s * 0.13), TH.info], idle: () => [(x, y, s, k) => dot(x + s / 2, y, s * 0.24, k), TH.warn],
  end: () => [(x, y, s, k) => { g.fillStyle = k; g.fillRect(x + s * 0.25, y - s * 0.06, s * 0.5, s * 0.12); }, TH.dim], info: () => [(x, y, s, k) => dot(x + s / 2, y, s * 0.2, k), TH.info],
};
function drawFooter() {
  const hasOdd = !!(SC.oddjobs && SC.oddjobs.length);
  // Each card is as tall as what it holds (the space left under them stays background).
  const y0 = FOOT + 3, h0 = H - y0 - 6;
  const oddW = hasOdd && !PORT ? Math.round(W * 0.34) : 0;
  const oddN = hasOdd ? Math.min(3, SC.oddjobs.length) + (SC.oddMore ? 1 : 0) : 0;
  const oddH = hasOdd && PORT ? 26 + 22 * oddN : 0;
  const evNeed = 30 + 13.5 * Math.max(1, (SC.events || []).length);
  const h = Math.min(h0, Math.max(oddW ? 30 + 22 * oddN : 0, evNeed));
  const evX = 6, evW = W - 12 - (oddW ? oddW + 6 : 0), evH = PORT ? Math.min(evNeed, h0 - (oddH ? oddH + 6 : 0)) : h;
  if (evH > 20) {
    fillRR(evX, y0, evW, evH, 6, TH.card); strokeRR(evX + 0.5, y0 + 0.5, evW - 1, evH - 1, 6, TH.cardLine, 1);
    text("RECENT", evX + 10, y0 + 11, 9, 700, TH.dim);
    const rows = Math.max(0, Math.floor((evH - 22) / 13.5));
    (SC.events || []).slice(0, rows).forEach((e, k) => {
      const y = y0 + 27 + k * 13.5, [time, kind, msg] = e;
      if (k === 0) fillRR(evX + 4, y - 6.75, evW - 8, 13.5, 3, TH.rowHi);
      const tx = text(time, evX + 10, y, 9.5, 500, TH.dim);
      const ic = (EVENT[kind] || EVENT.info)();
      ic[0](evX + 16 + tx, y, 9, ic[1]);
      const mx = evX + 30 + tx;
      text(fit(msg, evX + evW - 10 - mx, 10, k === 0 ? 600 : 500), mx, y, 10, k === 0 ? 600 : 500, TH.text);
    });
    if (!(SC.events || []).length && rows > 0) text("Nothing yet.", evX + 10, y0 + 27, 10, 500, TH.dim);
  }
  if (hasOdd) {
    const ox = oddW ? W - 6 - oddW : 6, oy = oddW ? y0 : y0 + evH + 6, ow = oddW || W - 12, oh = oddW ? h : Math.min(oddH, H - 6 - oy);
    if (oh < 24) return;
    fillRR(ox, oy, ow, oh, 6, TH.card); strokeRR(ox + 0.5, oy + 0.5, ow - 1, oh - 1, 6, TH.cardLine, 1);
    text("ELSEWHERE", ox + 10, oy + 11, 9, 700, TH.dim);
    text(fit("outside the listed repos", ow - 30 - tw("ELSEWHERE", 9, 700), 9, 500), ox + 10 + tw("ELSEWHERE", 9, 700) + 8, oy + 11, 9, 500, TH.dim);
    const nRows = Math.min(3, SC.oddjobs.length) + (SC.oddMore ? 1 : 0);
    const rowH = Math.min(22, (oh - 22) / Math.max(1, nRows));
    const fitRows = Math.max(0, Math.floor((oh - 22) / rowH + 1e-6));
    SC.oddjobs.slice(0, Math.min(3, fitRows)).forEach((s, k) => {
      const y = oy + 30 + k * rowH;
      disc(ox + 17, y, 7, s.state === "asleep" ? mix(s.color, TH.card, 0.45) : s.color, s.who, s.anon);
      const w = stateChip(0, 0, s.state, null, { measure: true });
      const items = [s.anon ? null : tItem(fit(s.who, 80, 10.5, 700), 10.5, 700, personInk(s.color)), osItem(s.os)];
      const used = runW(items) + GAP, room = ow - 38 - used - w - 10;
      items.push(room > 20 ? tItem(fit("in " + s.where, room, 9.5, 500), 9.5, 500, TH.muted) : null);
      const cx = ox + 30 + run(items, ox + 30, y, "left") + GAP;
      if (cx + w < ox + ow - 8) stateChip(ox + ow - 8 - w, y, s.state);
    });
    if (SC.oddMore && fitRows > Math.min(3, SC.oddjobs.length)) text("+" + SC.oddMore + " more", ox + 30, oy + 30 + Math.min(3, SC.oddjobs.length) * rowH, 9, 500, TH.dim);
  }
}

// ---------------------------------------------------------------- static layer
// Everything that does not move, drawn once per scene at the screen's resolution.
function buildStatic() {
  const cv = document.createElement("canvas");
  cv.width = Math.round(W * DET); cv.height = Math.round(H * DET);
  const c = cv.getContext("2d");
  c.setTransform(DET, 0, 0, DET, 0, 0);
  DYN = []; KEY = new Map();
  withCtx(c, () => {
    g.fillStyle = TH.bg; g.fillRect(0, 0, W, H);
    if (!LANES.length) emptyCard();
    LANES.forEach((r, i) => drawLane(i, r));
    drawFooter();
  });
  return cv;
}
function emptyCard() {
  const lines = emptyMessage(SC, ["No repos on the board yet.", "Add repos on the settings page and they appear here, one lane per repo."]);
  const w = Math.min(W - 24, Math.max(...lines.map((l, k) => tw(l, k ? 11 : 15, k ? 500 : 700))) + 48), h = 30 + lines.length * 20;
  const x = (W - w) / 2, y = HEADER + (FOOT - HEADER - h) / 2;
  fillRR(x, y, w, h, 8, TH.card); strokeRR(x + 0.5, y + 0.5, w - 1, h - 1, 8, TH.cardLine, 1);
  lines.forEach((l, k) => text(fit(l, w - 24, k ? 11 : 15, k ? 500 : 700), W / 2, y + 24 + k * 22, k ? 11 : 15, k ? 500 : 700, k ? TH.muted : TH.text, "center"));
}

// ---------------------------------------------------------------- per frame
function drawDyn(t) {
  for (const d of DYN) {
    if (d.k === "spin") { // CI running: a quarter arc going round, slowly
      const a = t * Math.PI * 1.2;
      g.beginPath(); g.arc(d.x, d.y, d.r, a, a + Math.PI * 0.6); g.strokeStyle = TH.warn; g.lineWidth = 2; g.lineCap = "round"; g.stroke(); g.lineCap = "butt";
    } else if (d.k === "glow") { // needs approval: a soft halo breathing round the chip
      const on = 0.5 + 0.5 * Math.sin(t * Math.PI);
      g.save(); g.globalAlpha = 0.18 + 0.3 * on; strokeRR(d.x - 2, d.y - d.h / 2 - 2, d.w + 4, d.h + 4, 5, TH.accent, 2); g.restore();
    } else if (d.k === "breathe") {
      const on = 0.5 + 0.5 * Math.sin(t * 2);
      g.save(); g.globalAlpha = 0.55 * on; ring(d.x, d.y, d.r + 1 + on, d.c, 0.8); g.restore();
    } else if (d.k === "helpers") { // sub-agents: small hollow dots pacing along the branch
      const L = Math.max(8, d.a2 - d.a1);
      for (let h = 0; h < Math.min(4, d.n); h++) {
        const s = (t * 10 + h * L / Math.max(1, d.n)) % (2 * L), a = d.a1 + (s < L ? s : 2 * L - s), p = d.F.pt(a, d.c);
        dot(p[0], p[1], 3.4, TH.card); ring(p[0], p[1], 2.4, d.col, 1.4);
      }
    } else if (d.k === "merge") { // just merged: a light runs along the branch into its parent, then calm rings
      const age = (Date.now() - d.at) / 1000;
      if (age < 0 || age > 8 || SC.mergeAnim === "none") continue;
      if (d.flow && !SC.mergeAnim && age < 2.4) {
        const q = pathAt(d.pts, Math.min(1, age / 2.4) * pathLen(d.pts));
        g.save(); g.globalAlpha = 0.35; dot(q.x, q.y, 6, TH.ok); g.restore(); dot(q.x, q.y, 3, TH.ok);
      }
      for (let k = 0; k < 2; k++) {
        const p = ((age + k * 0.9) % 1.8) / 1.8;
        g.save(); g.globalAlpha = (1 - p) * 0.8 * (1 - age / 8); ring(d.x, d.y, 4 + p * 14, TH.ok, 2); g.restore();
      }
    }
  }
}

// ---------------------------------------------------------------- status (status.js's model)
// The board's own status in Ledger's look: drawn by app.js over the finished frame in place
// of BWStatus.draw, from the same model (offline chip, health chips, the notice strip, the
// info chip, the "Board paused" panel and the dimming).
function drawStatus(ctx, Wv, Hv, top, t, m) {
  withCtx(ctx, () => {
    TH = THEMES[themeName()];
    if (m.dim > 0.004) {
      g.save();
      g.globalCompositeOperation = "saturation"; g.globalAlpha = 0.85 * m.dim; g.fillStyle = "#808080"; g.fillRect(0, 0, Wv, Hv);
      g.globalCompositeOperation = "source-over"; g.globalAlpha = (isLight() ? 0.35 : 0.5) * m.dim; g.fillStyle = TH.bg; g.fillRect(0, 0, Wv, Hv);
      g.restore();
    }
    let ry = top + 6;
    if (m.offline) { statusChip(Wv, ry, m.offline, TH.bad, TH.badBg); ry += 21; }
    for (const c of m.chips) { statusChip(Wv, ry, c.text, c.level === "down" ? TH.bad : TH.warn, c.level === "down" ? TH.badBg : TH.warnBg); ry += 21; }
    let by = Hv - 6;
    if (m.notice) { by -= 24; noticeStrip(Wv, by, m.notice, t); by -= 5; }
    if (m.info) infoChip(by - 10, m.info.text, Wv, t);
    if (m.banner) pausedPanel(Wv, Hv, top, m.banner);
  });
}
function statusChip(Wv, y, s, c, bg) {
  s = fit(s, Wv * 0.5, 9.5, 600);
  const o = { size: 9.5, dot: c, pad: 7, h: 18, fg: TH.text }, w = chipW(s, o), x = Wv - 8 - w;
  g.save(); g.shadowColor = TH.shadow; g.shadowBlur = 6; fillRR(x, y, w, 18, 5, bg); g.restore();
  strokeRR(x + 0.5, y + 0.5, w - 1, 17, 5, c, 1);
  chip(x, y + 9, s, o);
}
// Text in a box w wide at x: as it is when it fits, else scrolled sideways, resting
// HOLD at the start of each pass so it can be read from the beginning.
function scrollText(s, x, yc, w, size, weight, c, t) {
  const tw1 = tw(s, size, weight);
  if (tw1 <= w) { text(s, x, yc, size, weight, c); return; }
  const gap = 48, span = tw1 + gap, SPEED = 22, HOLD = 2.5, phase = t % (HOLD + span / SPEED), off = Math.max(0, phase - HOLD) * SPEED;
  g.save(); g.beginPath(); g.rect(x, yc - size, w, size * 2); g.clip();
  const hook = window.__bwText; window.__bwText = null; // tools/uitest: the visible part is the box, not the whole line
  text(s, x - off, yc, size, weight, c); text(s, x - off + span, yc, size, weight, c);
  window.__bwText = hook;
  g.restore();
  if (hook) hook(s, x, yc - size / 2, w, size, false);
}
function noticeStrip(Wv, y, n, t) {
  const out = n.severity === "outage", c = out ? TH.bad : TH.warn, bg = out ? TH.badBg : TH.warnBg, x = 6, w = Wv - 12, h = 24;
  g.save(); g.shadowColor = TH.shadow; g.shadowBlur = 8; fillRR(x, y, w, h, 6, bg); g.restore();
  strokeRR(x + 0.5, y + 0.5, w - 1, h - 1, 6, c, 1);
  gBang(x + 9, y + h / 2, 13, c, bg);
  let right = x + w - 10;
  if (n.more) right -= text(n.more, right, y + h / 2, 9.5, 600, TH.muted, "right") + 10;
  const lx = x + 30 + text(out ? "Outage" : "Notice", x + 30, y + h / 2, 10.5, 700, c) + 10;
  scrollText(n.text, lx, y + h / 2, right - lx, 10.5, 500, TH.text, t);
}
function infoChip(yc, s, Wv, t) {
  const x = 6, max = Math.max(120, Math.floor(Wv * 0.45)), tw1 = Math.min(tw(s, 9.5, 500), max), w = tw1 + 32, h = 19;
  g.save(); g.shadowColor = TH.shadow; g.shadowBlur = 6; fillRR(x, yc - h / 2, w, h, 5, TH.infoBg); g.restore();
  strokeRR(x + 0.5, yc - h / 2 + 0.5, w - 1, h - 1, 5, TH.info, 1);
  dot(x + 12, yc, 5.5, TH.info); mark(() => text("i", x + 12, yc, 9, 700, isLight() ? "#fff" : "#0c1a26", "center"));
  scrollText(s, x + 23, yc, tw1, 9.5, 500, TH.text, t);
}
function pausedPanel(Wv, Hv, top, b) {
  const lines = [[b.title, 13, 700, TH.text], [b.sub, 11, 500, TH.text], [b.note, 10, 500, TH.muted]];
  const lw = Math.max(...lines.map(l => tw(l[0], l[1], l[2])));
  const w = Math.min(Wv - 24, lw + 80), h = 80, x = Math.round((Wv - w) / 2), y = Math.round(top + (Hv - top - h) / 2);
  g.save(); g.shadowColor = TH.shadow; g.shadowBlur = 18; fillRR(x, y, w, h, 10, TH.card); g.restore();
  strokeRR(x + 0.5, y + 0.5, w - 1, h - 1, 10, TH.cardLine, 1);
  const cx = x + 32, cy = y + h / 2; // the pause sign
  dot(cx, cy, 15, TH.chip); fillRR(cx - 6, cy - 7, 4, 14, 1.5, TH.text); fillRR(cx + 2, cy - 7, 4, 14, 1.5, TH.text);
  const tx = x + 60, room = w - 72;
  lines.forEach(([s, size, wt, c], k) => text(fit(s, room, size, wt), tx, y + 21 + k * 19, size, wt, c));
}

// ---------------------------------------------------------------- view=states
// The states sheet in Ledger's look: each session state, CI, sub-agents, where a session
// runs, releases and the PR markers, each on a small card with a line as on the board.
const DEMO = { alex: "#4fb3ff", sam: "#7bdc6a", priya: "#c27bff", jo: "#ffd447", mei: "#ff7fb0" };
const STATE_CARDS = [
  { title: "Working", lines: ["busy: editing files, running tools"], b: { who: "alex", state: "working", os: "linux" } },
  { title: "Thinking", lines: ["planning its next step"], b: { who: "mei", state: "thinking", os: "macos" } },
  { title: "Needs approval", lines: ["a tool needs someone's OK; the chip", "glows until it is answered"], b: { who: "sam", state: "waiting", os: "windows" } },
  { title: "Your turn", lines: ["finished; waiting for its person's", "next message"], b: { who: "alex", state: "idle", since: "12m", os: "linux" } },
  { title: "Asleep", lines: ["chat inactive, or a remote session", "that needs re-entering"], b: { who: "jo", state: "asleep", since: "2h", os: "linux", remote: true } },
  { title: "No session", lines: ["nobody is on this branch: an open", "ring; dotted after a while"], b: { state: "none", idleText: "no session 6d", cobweb: true } },
  { title: "Sub-agents", lines: ["their number on the disc; small", "dots pace along the branch"], b: { who: "priya", state: "working", helpers: 2, os: "windows" } },
  { title: "CI running", lines: ["a ring turns beside the name"], b: { who: "sam", state: "working", ci: "running", os: "linux" } },
  { title: "CI finished", lines: ["\u2713 passed, \u2715 failed, beside the name"], ci: true },
];
function drawStates(t) {
  const save = SC;
  SC = { labelEnd: false, merging: [] };
  g.fillStyle = TH.bg; g.fillRect(0, 0, W, H);
  DYN = []; KEY = null;
  STATE_CARDS.forEach((c, k) => {
    const cx = 8 + (k % 3) * 316, cy = HEADER + 8 + Math.floor(k / 3) * 122, w = 308, h = 114;
    fillRR(cx, cy, w, h, 6, TH.card); strokeRR(cx + 0.5, cy + 0.5, w - 1, h - 1, 6, TH.cardLine, 1);
    text(c.title, cx + 12, cy + 16, 12, 700, TH.text);
    c.lines.forEach((l, j) => text(l, cx + 12, cy + 33 + j * 13, 9.5, 500, TH.muted));
    if (c.ci) {
      for (const [yo, st, word] of [[74, "pass", "passed"], [102, "fail", "failed"]]) {
        const F2 = BWLines.frame("right", cx + 12, cy + yo);
        poly(F2, [[0, 0], [150, 0]]); strokeLine(TH.line, 2.4);
        const x = cx + 20 + text("fix/login", cx + 20, cy + yo - 9.5, 10.5, 600, TH.text) + 5;
        ciBadge(x, cy + yo - 9.5, st, 4.5);
        text(word, cx + 172, cy + yo, 10, 600, st === "pass" ? TH.ok : TH.bad);
      }
      return;
    }
    const F = BWLines.frame("right", cx + 12, cy + 92);
    const b = Object.assign({ label: "feat/" + c.title.toLowerCase().replace(/[^a-z]+/g, "-") }, c.b, { color: DEMO[c.b.who] || TH.line });
    const len = OS_MARKS === "text" ? 130 : 150; // room for the wider words after the tip
    const P = { F, cp: 0, cr: 0, af: 0, at: len, side: 1, fork: F.pt(0, 0), tip: F.pt(len, 0) };
    const st = lineStyle(b);
    poly(F, [[0, 0], [len, 0]]); strokeLine(st.c, st.w, st.dash);
    if (!b.who) { dot(P.tip[0], P.tip[1], 4.6, TH.card); ring(P.tip[0], P.tip[1], 3.2, st.c, 1.8); }
    run([tItem(b.label, 10.5, 600, b.who ? TH.text : TH.muted), ciItem(b.ci, 4.5)], cx + 20, cy + 82.5, "left");
    if (b.helpers) DYN.push({ k: "helpers", F, a1: 20, a2: len - 20, c: 0, n: b.helpers, col: personLine(b.color) });
    if (b.who) sessionTag(0, P, b); else idleNote(0, P, b);
  });
  // Releases, where sessions run, whose they are, and the PR markers.
  const y0 = HEADER + 8 + 3 * 122, h = H - y0 - 8;
  fillRR(8, y0, W - 16, h, 6, TH.card); strokeRR(8.5, y0 + 0.5, W - 17, h - 1, 6, TH.cardLine, 1);
  text("Releases", 20, y0 + 16, 12, 700, TH.text);
  text("a tag hangs under the trunk; a new release is amber", 20, y0 + 33, 9.5, 500, TH.muted);
  { const F = BWLines.frame("right", 20, y0 + 58);
    poly(F, [[0, 0], [380, 0]]); strokeLine(TH.trunk, 3.2);
    for (let k = 1; k < 32; k++) { const p = F.pt(k * 12, 0); dot(p[0], p[1], 2.25, TH.trunk); }
    for (const [a, label, fresh] of [[150, "v2.3.0", false], [300, "v2.4.0", true]]) tagChip(F, { at: (a - X0) / SEG, label, release: true }, fresh); }
  const rx = 430;
  let x = rx + text("Where it runs:", rx, y0 + 16, 9.5, 600, TH.muted) + 10;
  if (OS_MARKS === "text") { for (const os of ["linux", "windows", "macos"]) x += chip(x, y0 + 16, OS_WORDS[os], osChipLook()) + 6; x += 6; }
  else if (OS_MARKS !== "none") for (const os of ["linux", "windows", "macos"]) { gOS(x, y0 + 16, 10, os, TH.text); x += 14; x += text(OS_NAME[os], x, y0 + 16, 10, 600, TH.text) + 12; }
  gCloud(x, y0 + 16, 12, TH.text); x += 16; text("remote", x, y0 + 16, 10, 600, TH.text);
  x = rx + text("Whose it is:", rx, y0 + 38, 9.5, 600, TH.muted) + 10;
  for (const [name, c] of Object.entries(DEMO)) { disc(x + 7, y0 + 38, 7, c, name, false); x += 18; x += text(name, x, y0 + 38, 10, 600, personInk(c)) + 10; }
  x = rx + text("Pull requests:", rx, y0 + 60, 9.5, 600, TH.muted) + 10;
  for (const m of [{ k: "review", text: "2d" }, { k: "approved" }, { k: "changes" }, { k: "conflict" }, { k: "draft" }]) { const c = markChip(m); x += chip(x, y0 + 60, c.s, Object.assign({ size: 9 }, c)) + 4; }
  x = rx + text("Labels:", rx, y0 + 82, 9.5, 600, TH.muted) + 10;
  for (const [s, col] of [["bug", "red"], ["design", "purple"], ["p1", "amber"]]) { const c = markChip({ k: "label", text: s, col: BWMarkers.LABEL_PAL[col] }); x += chip(x, y0 + 82, c.s, Object.assign({ size: 9 }, c)) + 4; }
  x += 8; x += chip(x, y0 + 82, "WIP 7/5", { size: 9, fg: TH.bad, bg: TH.badBg }) + 6;
  text("open PRs over the limit", x, y0 + 82, 9.5, 500, TH.muted);
  drawDyn(t);
  drawHeader(t, { title: "session states \u00b7 what each one looks like" });
  SC = save;
}

// ---------------------------------------------------------------- view=guide
// A numbered key over the live scene: badges where each kind of thing was first drawn,
// and what they mean in a panel over the footer.
function drawGuide() {
  if (!KEY || !KEY.size) return;
  const items = [...KEY.entries()].filter(([k]) => KEY_TEXT[k]);
  items.forEach(([, [x, y]], n) => {
    const s = String(n + 1), w = Math.max(14, tw(s, 9, 700) + 8);
    g.save(); g.shadowColor = TH.shadow; g.shadowBlur = 4; fillRR(x - w / 2, y - 7, w, 14, 7, TH.accent); g.restore();
    text(s, x, y, 9, 700, TH.accentInk, "center");
  });
  const y0 = FOOT + 3, h = H - y0 - 6;
  if (h < 30) return;
  fillRR(6, y0, W - 12, h, 6, TH.card); strokeRR(6.5, y0 + 0.5, W - 13, h - 1, 6, TH.cardLine, 1);
  const rowH = 13, rows = Math.max(1, Math.floor((h - 10) / rowH)), cols = Math.ceil(items.length / rows), colW1 = (W - 24) / Math.max(1, cols);
  items.forEach(([k], n) => {
    const c = Math.floor(n / rows), rI = n % rows, x = 14 + c * colW1, y = y0 + 11 + rI * rowH;
    const nw = text(String(n + 1), x, y, 9, 700, TH.warn) + 6;
    text(fit(keyText(k), colW1 - nw - 10, 9.5, 500), x + nw, y, 9.5, 500, TH.text);
  });
}

// ---------------------------------------------------------------- deleted branches
// Where the branches in scene.gone were drawn in the scene being replaced, for a calm fade
// (demolish.js "fade"; never falling pieces in Ledger).
function goneBoxes(gone) {
  const out = { rects: [], tipX: -Infinity };
  LANES.forEach((r, i) => (r.branches || []).forEach(b => {
    if (b.merged || !gone.some(x => x.repo === r.id && x.name === b.name)) return;
    const F = frameOf(i), P = pointsOf(F, r, b), pts = [P.fork, F.pt(P.af, P.cr), P.tip, F.pt(P.at + (VERT ? 36 : 0), P.cr)];
    const xs = pts.map(p => p[0]), ys = pts.map(p => p[1]);
    let x1 = Math.min(...xs) - 8, x2 = Math.max(...xs) + 8;
    const y1 = Math.min(...ys) - 18, y2 = Math.max(...ys) + 22;
    if (!VERT) { const w = OS_MARKS === "text" ? 245 : 220; if (FLIP) x1 -= w; else x2 += w; } // the words after the tip
    else { const R = laneRect(i); if (P.side > 0) x2 = R.x + R.w; else x1 = R.x; }
    out.rects.push({ x: x1, y: y1, w: x2 - x1, h: y2 - y1 });
    out.tipX = Math.max(out.tipX, P.tip[0]);
  }));
  return out.rects.length ? out : null;
}

// ---------------------------------------------------------------- public
const builtKey = () => themeName() + "|" + DET + "|" + BWLedgerFont.ready + "|" + OS_MARKS;
function setScene(sc) {
  const prev = STATIC, boxes = prev && sc.deleteAnim !== "none" && sc.gone && sc.gone.length && window.BWDemolish && BUILT === builtKey() ? goneBoxes(sc.gone) : null;
  setGap(sc);
  SC = sc;
  const out = (r, b) => sc.gone && sc.gone.some(x => x.repo === r.id && x.name === b.name);
  LANES = (sc.lanes || []).map(r => sc.gone && sc.gone.length ? Object.assign({}, r, { branches: r.branches.filter(b => !out(r, b)) }) : r);
  FOOT = footFor(sc);
  TH = THEMES[themeName()];
  if (!BWLedgerFont.ready) { STATIC = null; BUILT = ""; return; } // drawn once the font is in
  STATIC = buildStatic(); BUILT = builtKey();
  if (boxes) BWDemolish.start(prev, STATIC, boxes.rects.map(b => ({ x: b.x * DET, y: b.y * DET, w: b.w * DET, h: b.h * DET })), { fade: true, tipX: boxes.tipX * DET, scale: 1.5 * DET });
}
let HAS_SCENE = false;
function render(ctx, t, overlay) {
  g = ctx;
  TH = THEMES[themeName()];
  if (document.body.style.background !== TH.bg) document.body.style.background = TH.bg;
  if (!BWLedgerFont.ready) { g.fillStyle = TH.bg; g.fillRect(0, 0, W, H); return; } // a moment, while the font loads
  if (VIEW === "states") { drawStates(t); return; }
  if (!STATIC && HAS_SCENE) { STATIC = buildStatic(); BUILT = builtKey(); }
  if (!STATIC) {
    g.fillStyle = TH.bg; g.fillRect(0, 0, W, H); drawHeader(t, { title: " " });
    const lines = overlay.waiting || ["Connecting..."];
    lines.forEach((l, k) => text(fit(l, W - 24, k ? 11 : 14, k ? 500 : 700), W / 2, H / 2 + k * 20, k ? 11 : 14, k ? 500 : 700, k ? TH.muted : TH.text, "center"));
    return;
  }
  if (BUILT !== builtKey()) { STATIC = buildStatic(); BUILT = builtKey(); }
  g.save(); g.imageSmoothingEnabled = true; g.drawImage(STATIC, 0, 0, W, H); g.restore();
  drawDyn(t);
  if (window.BWDemolish && BWDemolish.active()) { g.save(); g.setTransform(1, 0, 0, 1, 0, 0); BWDemolish.draw(g); g.restore(); } // in the static layer's own pixels
  if (SC.evening) { g.fillStyle = "rgba(0,0,0,0.28)"; g.fillRect(0, HEADER, W, H - HEADER); }
  drawHeader(t, SC);
  if (VIEW === "guide") drawGuide();
}
// The screen's device pixels per scene pixel (app.js, from the zoom): the canvas is drawn
// that many times the scene's size, rounded up to a whole number (then shrunk smoothly).
// MAX_DETAIL caps it: 8 is an 8K screen's own resolution, and a 16K canvas would cost
// four times the memory for detail nobody can see; past it the canvas is scaled up smoothly.
const MAX_DETAIL = 8;
function setScale(s) {
  const d = Math.max(1, Math.min(MAX_DETAIL, Math.ceil((Number(s) || 1) - 1e-6)));
  if (d === DET) return false;
  DET = d; if (STATIC) { STATIC = buildStatic(); BUILT = builtKey(); }
  return true;
}
// What a W x H canvas holds, for the adapter. Bands: Branch Line's slots (56 on the usual
// canvas); portrait as many as fit beside the narrower name column with room for a
// session's words right of the tip. Columns: slots up the column's height, one lane unit
// per COL_MIN px of width, names beside the lines (adapter opts.side).
function layoutFor(w, h) {
  if (!VERT) { // tip: px a slot, and the room right of the last slot for a session's words, for the adapter
    const slots = PORT ? Math.floor((w - X0 - 130) / SEG) : 56 + Math.floor((w - WL) / SEG);
    return { slots, pageUnits: PAGE_U0 + (h - H0) / LANE_H, tip: { step: SEG, room: w - at(slots) - 10, dx: 0 } };
  }
  const along = h - HEADER - FOOT0V - TITLE_H - 6 - TIP_ROOM - X0V - 8;
  return {
    slots: Math.max(16, Math.floor(along / SEG) - 1), pageUnits: Math.max(1, w / COL_MIN), pageUnitsMin: 1,
    side: { label: (CORNER + 9 + 15 + 8) / SEG, tag: 30 / SEG, tag2: 30 / SEG },
  };
}
return {
  W, H, W0, H0, portrait: PORT, direction: DIR, vertical: VERT, scale: 2, layoutFor, header: HEADER, footFor,
  foot0: VERT ? FOOT0V : H0 - Math.round(HEADER + PAGE_U0 * LANE_H),
  setScene: sc => { HAS_SCENE = true; setScene(sc); }, render, setScale, drawStatus, smooth: true, get detail() { return DET; }, maxDetail: MAX_DETAIL,
  // The board's own background, for app.js: in the scroll layout it fills the room under
  // the last lane with it when the lanes are shorter than the screen.
  get background() { return TH.bg; },
};
};
// One renderer per direction, so app.js can switch between them as styles ("ledger" is right).
for (const d of ["right", "up", "down", "left"]) RENDERERS["ledger-" + d] = (w, h, o) => RENDERERS.ledger(w, h, Object.assign({}, o, { direction: d }));
