"use strict";
// Plain style (prototype): a neutral, dashboard look for offices that want the board to
// look like a tool rather than a game. No pixel art, characters, scenery or weather:
// smooth lines with rounded corners, commit dots, a real sans-serif font, flat chips.
//
// It reads the same scene as the other styles (adapter.js) on the same 960x540 grid
// (540x960 in portrait), so lanes, rows and paging come out the same, but it draws with
// vectors and fillText at the screen's own resolution: renderer.detail is the device
// pixels per scene pixel (app.js scales the canvas and the transform by it), so lines
// and text are anti-aliased and sharp on any screen from 720p to 8K.
//
// ?style=plain picks it; ?theme=light (or the quick settings) the light variant for
// bright rooms. Dark is the default: a TV in a dim office glows less.
window.RENDERERS = window.RENDERERS || {};
RENDERERS.plain = function (cw, ch, o) {
const PORT = !!(o && o.portrait), WL = 960, HL = 540;
const W0 = PORT ? HL : WL, H0 = PORT ? WL : HL, W = cw || W0, H = ch || H0;
let SC = { lanes: [], events: [], oddjobs: [], stats: { people: [], st: {} } };
let LANES = [], FOOT = 0, STATIC = null, DYN = [], DET = 2, BUILT = "";

// Geometry, in scene pixels (the same lane height and slot width as Branch Line, so the
// adapter's paging and row allocation hold).
const HEADER = PORT ? 52 : 32, LANE_H = 100, X0 = PORT ? 112 : 150, SEG = 12;
const PAGE_U0 = PORT ? 7.12 : 4.12;
const MAIN_Y = 76, LVL = { 1: 52, 2: 28 }, ROW_STEP0 = 24, VSTEP = 5, CORNER = 7;
let ROW_STEP = ROW_STEP0, VGAP = 0;
const LVL0 = Object.assign({}, LVL);
const vgapOf = sc => VSTEP * Math.max(0, Math.min(4, Math.round(Number(sc && sc.rowGap) || 0)));
function setGap(sc) { VGAP = vgapOf(sc); ROW_STEP = ROW_STEP0 + VGAP; LVL[1] = LVL0[1] - VGAP; LVL[2] = LVL0[2] - 2 * VGAP; }
const laneExtra = i => (LANES[i] && LANES[i].extra) || 0;
const laneH = i => LANE_H + 2 * VGAP + laneExtra(i) * ROW_STEP;
function laneStart(i) { let y = HEADER; for (let j = 0; j < i; j++) y += laneH(j); return y; }
const laneTop = i => laneStart(i) + 2 * VGAP + laneExtra(i) * ROW_STEP;
const lvl = k => (k <= 2 ? LVL[k] : LVL[2] - (k - 2) * ROW_STEP);
const xAt = k => X0 + k * SEG;
function footFor(sc) {
  const L = sc.lanes || LANES;
  const shapes = sc.pages > 1 && sc.shapes ? sc.shapes : [{ lanes: L.length || 4, extra: L.reduce((s, l) => s + (l.extra || 0), 0) }];
  const v = vgapOf(sc);
  return HEADER + Math.max(...shapes.map(p => p.lanes * (LANE_H + 2 * v) + p.extra * (ROW_STEP0 + v)));
}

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
    ring: "#1c1a17", rowHi: "#2a2117",
  },
  light: {
    bg: "#ebe5db", card: "#fffdf9", cardLine: "#ddd3c5", head: "#fffdf9", headLine: "#ddd3c5",
    text: "#1f1a15", muted: "#574c41", dim: "#6c6052", faint: "#cfc4b5",
    trunk: "#3b342d", line: "#8a7d6d", dev: "#2a6aa3", local: "#236f99",
    ok: "#1d7443", bad: "#b0261d", warn: "#8a5600", info: "#1d5f99", accent: "#f5a524", accentInk: "#1f1300",
    chip: "#f4efe7", chipLine: "#d6cbbb", okBg: "#e2f2e6", badBg: "#fae4e0", warnBg: "#fcefd3", infoBg: "#e1edf8",
    ring: "#fffdf9", rowHi: "#fcefd3",
  },
};
const themeName = () => {
  let v = Q.get("theme");
  if (v == null) try { v = localStorage.getItem("branchwall.tv.theme"); } catch (e) { v = null; }
  return v === "light" ? "light" : "dark";
};
let TH = THEMES[themeName()];
const isLight = () => TH === THEMES.light;

// ---------------------------------------------------------------- drawing helpers
const FONT = '"Inter", "Aptos", "Segoe UI", "Helvetica Neue", "Liberation Sans", Roboto, Arial, sans-serif';
const font = (size, weight) => (weight || 500) + " " + size + "px " + FONT;
// The adapter and markers.js cut long names for the pixel font, with "..": a real ellipsis here.
const ell = s => String(s).replace(/([^.])\.\.$/, "$1\u2026");
function tw(s, size, weight) { s = ell(s); g.font = font(size, weight); return g.measureText(s).width; }
// Text with its vertical centre on yc. align: "left" | "right" | "center". Returns its width.
function text(s, x, yc, size, weight, color, align) {
  s = ell(s);
  g.font = font(size, weight); g.fillStyle = color; g.textAlign = align || "left"; g.textBaseline = "middle";
  g.fillText(s, x, yc + size * 0.06);
  return g.measureText(s).width;
}
// Shorten s with an ellipsis until it is at most maxW wide.
function fit(s, maxW, size, weight) {
  s = String(s == null ? "" : s);
  if (tw(s, size, weight) <= maxW) return s;
  const ch = Array.from(s);
  while (ch.length > 1 && tw(ch.join("") + "\u2026", size, weight) > maxW) ch.pop();
  return ch.length > 1 ? ch.join("") + "\u2026" : "";
}
function rr(x, y, w, h, r) {
  r = Math.min(r, w / 2, h / 2);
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
  if (!anon) { const s = initials(name); if (s) text(s, cx, cy, r * (s.length > 1 ? 0.95 : 1.15), 700, discInk(color), "center"); }
}
// A flat chip: rounded rectangle, optional leading dot or glyph, its text. o: { size, fg,
// bg, line, dashed, dot (colour), glyph (fn(x, yc, size) -> width), weight, h }.
// (x, yc): its left edge and vertical centre. Returns its width.
function chip(x, yc, s, o) {
  o = o || {};
  const size = o.size || 9, h = o.h || Math.round(size + 6), pad = o.pad != null ? o.pad : 5, wt = o.weight || 600;
  const lead = o.dot ? size * 0.55 + 4.5 : o.glyph ? size + 3 : 0;
  const w = pad * 2 + lead + (s ? tw(s, size, wt) : 0) - (s ? 0 : 3);
  if (o.measure) return w;
  if (o.bg) fillRR(x, yc - h / 2, w, h, o.r != null ? o.r : 3.5, o.bg);
  if (o.line) strokeRR(x + 0.5, yc - h / 2 + 0.5, w - 1, h - 1, o.r != null ? o.r : 3.5, o.line, 1, o.dashed ? [2.5, 2] : null);
  let cx = x + pad;
  if (o.dot) { dot(cx + size * 0.27, yc, size * 0.27, o.dot); cx += size * 0.55 + 4.5; }
  if (o.glyph) { o.glyph(cx, yc, size); cx += size + 3; }
  if (s) text(s, cx, yc, size, wt, o.fg || TH.text);
  return w;
}
const chipW = (s, o) => chip(0, 0, s, Object.assign({}, o, { measure: true }));

// ---------------------------------------------------------------- glyphs (vector)
function gCheck(x, yc, s, c) { g.beginPath(); g.moveTo(x + s * 0.18, yc); g.lineTo(x + s * 0.42, yc + s * 0.24); g.lineTo(x + s * 0.84, yc - s * 0.26); g.strokeStyle = c; g.lineWidth = s * 0.16; g.lineCap = "round"; g.lineJoin = "round"; g.stroke(); g.lineCap = "butt"; }
function gCross(x, yc, s, c) { const a = s * 0.26, m = x + s / 2; g.beginPath(); g.moveTo(m - a, yc - a); g.lineTo(m + a, yc + a); g.moveTo(m + a, yc - a); g.lineTo(m - a, yc + a); g.strokeStyle = c; g.lineWidth = s * 0.16; g.lineCap = "round"; g.stroke(); g.lineCap = "butt"; }
function gTag(x, yc, s, c) { // a luggage-tag outline: the usual "tag" sign
  const h = s * 0.7, w = s * 0.86, y = yc - h / 2;
  g.beginPath(); g.moveTo(x, y + h * 0.5); g.lineTo(x + w * 0.32, y); g.lineTo(x + w, y); g.lineTo(x + w, y + h); g.lineTo(x + w * 0.32, y + h); g.closePath();
  g.fillStyle = c; g.fill(); dot(x + w * 0.36, yc, s * 0.09, TH.card);
}
function gFlag(x, yc, s, c) { const h = s * 0.8, y = yc - h / 2; g.fillStyle = c; g.fillRect(x + s * 0.12, y, s * 0.1, h); g.beginPath(); g.moveTo(x + s * 0.22, y); g.lineTo(x + s * 0.85, y + h * 0.25); g.lineTo(x + s * 0.22, y + h * 0.5); g.closePath(); g.fill(); }
function gClock(x, yc, s, c) { const cx = x + s / 2, r = s * 0.36; ring(cx, yc, r, c, s * 0.12); g.beginPath(); g.moveTo(cx, yc - r * 0.6); g.lineTo(cx, yc); g.lineTo(cx + r * 0.5, yc); g.strokeStyle = c; g.lineWidth = s * 0.11; g.stroke(); }
function gBang(x, yc, s, c, bg) { const cx = x + s / 2; dot(cx, yc, s * 0.42, c); g.fillStyle = bg || TH.card; g.fillRect(cx - s * 0.06, yc - s * 0.24, s * 0.12, s * 0.28); dot(cx, yc + s * 0.18, s * 0.065, bg || TH.card); }
function gMerge(x, yc, s, c) { const a = x + s * 0.25, b = x + s * 0.75; g.beginPath(); g.moveTo(a, yc - s * 0.35); g.lineTo(a, yc + s * 0.35); g.moveTo(a, yc - s * 0.15); g.quadraticCurveTo(a, yc + s * 0.1, b, yc + s * 0.1); g.strokeStyle = c; g.lineWidth = s * 0.13; g.stroke(); dot(b, yc + s * 0.1, s * 0.13, c); }
function gZ(x, yc, s, c) { text("z", x + s / 2, yc, s * 0.95, 700, c, "center"); }

// CI badge: a filled circle with a check or cross; running is a ring (its sweep drawn every frame).
function ciBadge(x, yc, st, r) {
  r = r || 5;
  if (st === "pass") { dot(x + r, yc, r, TH.ok); gCheck(x + r - r * 0.75, yc, r * 1.5, isLight() ? "#fff" : "#0f2416"); }
  else if (st === "fail") { dot(x + r, yc, r, TH.bad); gCross(x + r - r * 0.75, yc, r * 1.5, isLight() ? "#fff" : "#2a0d08"); }
  else if (st === "running") { ring(x + r, yc, r - 1, TH.faint, 2); DYN.push({ k: "spin", x: x + r, y: yc, r: r - 1 }); }
  else return 0;
  return r * 2;
}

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
  const base = { size: 8.5, h: 14 };
  const look = state === "waiting" ? { fg: TH.accentInk, bg: TH.accent, glyph: (gx, gy, sz) => gBang(gx, gy, sz, TH.accentInk, TH.accent) }
    : state === "working" ? { fg: c, bg: TH.okBg, dot: c }
    : state === "thinking" ? { fg: c, bg: TH.infoBg, dot: c }
    : state === "idle" ? { fg: c, line: c }
    : { fg: c, bg: TH.chip };
  return chip(x, yc, word || s.word, Object.assign(base, look, o || {}));
}

// ---------------------------------------------------------------- markers as chips
const REVIEW = {
  conflict: m => ({ s: "conflict", fg: TH.bad, bg: TH.badBg, glyph: (x, y, s) => gBang(x, y, s, TH.bad) }),
  blocked: m => ({ s: "blocked", fg: TH.bad, bg: TH.badBg }),
  changes: m => ({ s: "changes requested", fg: TH.bad, bg: TH.badBg }),
  review: m => ({ s: m.text ? "review " + m.text : "review", fg: TH.warn, bg: TH.warnBg, glyph: (x, y, s) => gClock(x, y, s, TH.warn) }),
  approved: m => ({ s: "approved", fg: TH.ok, bg: TH.okBg, glyph: (x, y, s) => gCheck(x, y, s, TH.ok) }),
  draft: m => ({ s: "draft", fg: TH.muted, line: TH.chipLine, dashed: true }),
  stale: m => ({ s: "stale " + (m.text || ""), fg: TH.muted, bg: TH.chip }),
};
function markChip(m) {
  if (m.k === "label") {
    const c = m.col || BWMarkers.LABEL_PAL.grey;
    return { s: m.text, fg: TH.text, bg: TH.chip, line: TH.chipLine, dot: isLight() ? c.bg : c.edge, label: true };
  }
  const f = REVIEW[m.k];
  return f ? f(m) : null;
}
// Fit the name and its markers into room: state markers first, then the name (at least
// minName), then labels with what is left. Returns { name, chips }.
function fitLabel(label, marks, room, minName, size) {
  const list = (marks || []).map(markChip).filter(Boolean), status = list.filter(c => !c.label), labels = list.filter(c => c.label);
  const cw = c => chipW(c.s, Object.assign({ size: 8.5 }, c)) + 4;
  const nameW = tw(label, size, 600);
  let used = 0; const out = [];
  for (const c of status) { if (used + cw(c) > room - Math.min(nameW, minName) - 6) break; out.push(c); used += cw(c); }
  const name = fit(label, Math.max(minName, room - used - 6), size, 600), nw = tw(name, size, 600);
  if (out.length === status.length) for (const c of labels) { if (nw + 6 + used + cw(c) > room) break; out.push(c); used += cw(c); }
  return { name, chips: out };
}

// ---------------------------------------------------------------- lanes
function laneCard(i) {
  const y = laneStart(i), h = laneH(i);
  fillRR(6, y + 3, W - 12, h - 6, 6, TH.card);
  strokeRR(6.5, y + 3.5, W - 13, h - 7, 6, TH.cardLine, 1);
}
// The lane's own column on the left: its name, repo and live count, WIP, milestone.
function laneHead(i, r) {
  const top = laneStart(i), x = 16, colW = X0 - 28, mk = r.markers || {};
  const title = r.nick || r.name, wipW = mk.wip ? chipW(mk.wip.text, { size: 8.5 }) + 6 : 0;
  const tw1 = text(fit(title, colW - (wipW && tw(title, 15, 700) + wipW <= colW ? wipW : 0), 15, 700), x, top + 18, 15, 700, TH.text);
  let wipDone = false;
  if (mk.wip && tw1 + wipW <= colW) { chip(x + tw1 + 6, top + 18, mk.wip.text, { size: 8.5, fg: TH.bad, bg: TH.badBg }); wipDone = true; }
  let sx = x;
  if (mk.wip && !wipDone) sx += chip(x, top + 34, mk.wip.text, { size: 8.5, fg: TH.bad, bg: TH.badBg }) + 6;
  // The repo's own name, how many sessions are live, how many are not shown: the name goes first when it is tight.
  let list = [r.nick ? r.name : "", r.live ? r.live + " live" : "", r.hidden ? "+" + r.hidden + " not shown" : ""].filter(Boolean);
  const join = l => l.join("  \u00b7  ");
  if (list.length > 1 && tw(join(list), 9.5, 500) > colW - (sx - x) && r.nick) list = list.slice(1);
  const parts = join(list);
  if (parts) text(fit(parts, colW - (sx - x), 9.5, 500), sx, top + 34, 9.5, 500, TH.muted);
  if (mk.milestone) milestone(mk.milestone, x, top + 50, colW);
}
// A milestone: its title, a slim progress bar with closed/total and when it is due.
function milestone(m, x, y, w) {
  const bw = Math.min(70, w * 0.55), right = (m.total ? m.closed + "/" + m.total : "") + (m.due ? "  " + m.due : "");
  text(fit(m.title, w, 9, 600), x, y, 9, 600, TH.muted);
  const by = y + 10;
  fillRR(x, by - 2, bw, 4, 2, TH.faint);
  const f = Math.max(0, Math.min(1, m.frac));
  if (f > 0) fillRR(x, by - 2, Math.max(4, bw * f), 4, 2, m.done ? TH.ok : m.late ? TH.bad : TH.info);
  if (right) {
    const cnt = m.total ? m.closed + "/" + m.total : "";
    let cx = x + bw + 5;
    if (cnt) cx += text(cnt, cx, by, 8.5, 600, TH.muted) + 5;
    if (m.due) text(fit(m.due, x + w - cx, 8.5, 600), cx, by, 8.5, 600, m.late ? TH.bad : m.done ? TH.ok : TH.muted);
  }
}

// One line's path: from (x1, y1) up or down to the row y2 with a rounded corner, along
// to x2; if back is set, round again and down to y3 at x2 (a merge).
function branchPath(xf, yp, yb, xt, back, rad) {
  const r = Math.min(rad || CORNER, Math.abs(yp - yb) / 2, Math.max(2, (xt - xf) / 3));
  g.beginPath(); g.moveTo(xf, yp);
  const sg = Math.sign(yb - yp) || -1;
  g.lineTo(xf, yb - sg * r); g.arcTo(xf, yb, xf + r, yb, r);
  if (back) { g.lineTo(xt - r, yb); g.arcTo(xt, yb, xt, yb - sg * r, r); g.lineTo(xt, yp); }
  else g.lineTo(xt, yb);
}
function strokeLine(c, w, dash, alpha) {
  g.save(); if (alpha != null) g.globalAlpha = alpha;
  g.strokeStyle = c; g.lineWidth = w; g.lineJoin = "round"; g.lineCap = "round"; g.setLineDash(dash || []); g.stroke(); g.restore();
}
function commitDot(x, y, c, r) { dot(x, y, (r || 2.3) + 1.3, TH.card); dot(x, y, r || 2.3, c); }

function drawLane(i, r) {
  laneCard(i);
  laneHead(i, r);
  const top = laneTop(i), ty = top + MAIN_Y, tx0 = X0 - 14, tx1 = xAt(r.commits);
  const devY = top + LVL[1];
  // Trunk name, right-aligned before the line, with its CI.
  {
    let x = tx0 - 6;
    if (r.mainCI) { x -= 10; ciBadge(x, ty, r.mainCI, 5); x -= 5; }
    text(fit(r.trunk, X0 - 60, 10, 700), x, ty, 10, 700, TH.text, "right");
  }
  // Where the trunk goes next: a faint dashed line to the right edge.
  g.beginPath(); g.moveTo(tx1 + 6, ty); g.lineTo(W - 18, ty); strokeLine(TH.faint, 1.5, [2, 4]);
  // Merged branches first: they are history, drawn quietly behind.
  const merged = r.branches.filter(b => b.merged), open = r.branches.filter(b => !b.merged);
  for (const b of merged) drawMergedLine(i, r, b);
  // Develop and its releases.
  if (r.develop) drawDevelop(i, r);
  // The trunk.
  g.beginPath(); g.moveTo(tx0, ty); g.lineTo(tx1, ty); strokeLine(TH.trunk, 3.2);
  for (let k = 1; k < r.commits; k++) dot(xAt(k), ty, 2.25, TH.trunk); // commits: beads on the line, quiet
  commitDot(tx1, ty, TH.trunk, 3.6);
  for (const b of open) drawOpenLine(i, r, b);
  // Commits a rebase copied onto the trunk: its beads in the merged colour.
  for (const b of merged) if (b.style === "rebase") { const n = b.n || (b.to - b.from); for (let k = b.to - n + 1; k < b.to; k++) dot(xAt(k), b.parent === "develop" ? devY : ty, 2.4, TH.ok); }
  // Joins on the trunk over the lines.
  for (const b of merged) {
    const py = b.parent === "develop" ? devY : ty;
    commitDot(xAt(b.from), py, b.parent === "develop" ? TH.dev : TH.trunk, 2.2);
    commitDot(xAt(b.to), py, TH.ok, 3);
    if (b.mergingNow || (SC.merging || []).some(m => m.repo === r.id && m.name === b.name)) DYN.push({ k: "merge", x: xAt(b.to), y: py, at: mergeAt(r, b) });
  }
  // Tags under the trunk.
  for (const tg of r.tags || []) tagChip(xAt(tg.at), ty, tg, r.train === tg.at);
  if (r.train != null && !(r.tags || []).some(tg => tg.at === r.train)) tagChip(xAt(r.train), ty, { label: "release", release: true }, true);
  // Labels and session tags last, over every line.
  for (const b of merged) mergedLabel(i, r, b);
  for (const b of open) openLabel(i, r, b);
}
function mergeAt(r, b) { const m = (SC.merging || []).find(m => m.repo === r.id && m.name === b.name); return m ? m.at : Date.now(); }

function lineStyle(b) {
  if (b.who) return { c: personLine(b.color), w: 2.6 };
  if (b.state === "none") return { c: TH.line, w: 2.2, dash: b.cobweb ? [1, 4.5] : null };
  return { c: TH.line, w: 2.4 };
}
function drawOpenLine(i, r, b) {
  const top = laneTop(i), yb = top + lvl(b.level), py = b.parent === "develop" ? top + LVL[1] : top + MAIN_Y;
  const xf = xAt(b.from), xt = xAt(b.to), st = lineStyle(b);
  let c = st.c;
  if (b.local) c = TH.local;
  branchPath(xf, py, yb, xt, false);
  strokeLine(c, st.w, b.local ? [5, 3.5] : st.dash);
  commitDot(xf, py, b.parent === "develop" ? TH.dev : TH.trunk, 2.4);
  // The tip: filled where someone works on it, an open ring where nobody does.
  // (sessionTag puts the person's disc on the tip.)
  if (!b.who) { dot(xt, yb, 4.6, TH.card); ring(xt, yb, 3.2, c, 1.8); }
}
function drawMergedLine(i, r, b) {
  const top = laneTop(i), yb = top + lvl(b.level), py = b.parent === "develop" ? top + LVL[1] : top + MAIN_Y;
  const xf = xAt(b.from), xt = xAt(b.to);
  branchPath(xf, py, yb, xt, true, 11);
  strokeLine(TH.line, 2, b.style === "merge" ? null : [4, 3.5], isLight() ? 0.75 : 0.6);
}
function drawDevelop(i, r) {
  const d = r.develop, top = laneTop(i), ty = top + MAIN_Y, dy = top + LVL[1];
  const xf = xAt(d.from), xt = xAt(d.to);
  for (const rel of r.releases || []) { const x = xAt(rel.at); g.beginPath(); g.moveTo(x - CORNER - 4, dy); g.arcTo(x, dy, x, dy + CORNER, CORNER); g.lineTo(x, ty); strokeLine(TH.dev, 2.4); }
  branchPath(xf, ty, dy, xt, false); strokeLine(TH.dev, 3);
  for (let k = d.from + 1; k < d.to; k++) { const x = xAt(k); if (x > xf + CORNER + 2) dot(x, dy, 2.3, TH.dev); }
  commitDot(xt, dy, TH.dev, 3.2);
  for (const rel of r.releases || []) commitDot(xAt(rel.at), ty, TH.dev, 3);
  // Its name and how far ahead it is, above the line just after the corner.
  const x = xf + CORNER + 6, ly = dy - 9;
  let cx = x + text(d.name, x, ly, 10, 700, TH.dev) + 5;
  if (d.ci) cx += ciBadge(cx, ly, d.ci, 4.5) + 5;
  const long = String(d.aheadLong || "").replace(new RegExp("^" + d.name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + ":\\s*"), ""); // the name is already there
  const sign = long && tw(long, 8.5, 600) + 12 < xt - cx - 8 ? long : d.ahead;
  if (sign) chip(cx, ly, fit(sign, Math.max(30, xt - cx - 18), 8.5, 600), { size: 8.5, fg: TH.dev, bg: TH.infoBg });
}
function tagChip(x, ty, tg, fresh) {
  const s = tg.label, o = { size: 8.5, h: 13, pad: 4, weight: 600 };
  if (fresh) Object.assign(o, { fg: TH.accentInk, bg: TH.accent, glyph: (gx, gy, sz) => gTag(gx, gy, sz, TH.accentInk) });
  else if (tg.release) Object.assign(o, { fg: TH.text, bg: TH.chip, line: tg.pre ? TH.chipLine : TH.muted, dashed: tg.pre, glyph: (gx, gy, sz) => gTag(gx, gy, sz, TH.muted) });
  else Object.assign(o, { fg: TH.muted, bg: TH.card, line: TH.chipLine, glyph: (gx, gy, sz) => gTag(gx, gy, sz, TH.dim) });
  const w = chipW(s, o), cx = Math.max(X0 - 10, Math.min(W - 14 - w, x - w / 2)), cy = ty + 15;
  g.beginPath(); g.moveTo(x, ty + 3); g.lineTo(x, cy - 6); strokeLine(fresh ? TH.accent : TH.chipLine, 1.2);
  chip(cx, cy, s, o);
}

// The branch's label row, above its line: name, CI, markers, local.
function openLabel(i, r, b) {
  const top = laneTop(i), yb = top + lvl(b.level), xf = xAt(b.from), xt = xAt(b.to);
  const x = xf + CORNER + 5, ly = yb - 9.5, size = 10.5;
  const ciW = b.ci ? 14 : 0, loc = localText(b), locW = loc ? chipW(loc, { size: 8.5 }) + 4 : 0;
  const room = xt - x - ciW - locW - 2;
  const f = fitLabel(b.label, b.marks, room, Math.min(60, tw(b.label, size, 600)), size);
  let cx = x + text(f.name, x, ly, size, 600, TH.text) + 5;
  if (b.ci) cx += ciBadge(cx, ly, b.ci, 4.5) + 5;
  if (loc) cx += chip(cx, ly, loc, { size: 8.5, fg: TH.local, line: TH.local }) + 4;
  for (const c of f.chips) cx += chip(cx, ly, c.s, Object.assign({ size: 8.5 }, c)) + 4;
  // At the tip: who is on it and what it is doing; or how long nobody has been.
  if (b.who) sessionTag(xt - 7, yb, b);
  else if (b.idleText) text(b.idleText, xt + 9, yb, 9.5, 500, TH.dim);
}
function mergedLabel(i, r, b) {
  const top = laneTop(i), yb = top + lvl(b.level), xf = xAt(b.from);
  const x = xf + CORNER + 5, ly = yb - 9.5;
  const how = b.style === "squash" ? "squashed" : b.style === "rebase" ? "rebased" : "merged";
  const name = fit(b.label, 170, 10, 500);
  let cx = x + text(name, x, ly, 10, 500, TH.dim) + 5;
  gMerge(cx, ly, 10, TH.ok); cx += 12;
  text(b.mergingNow ? how + " just now" : how, cx, ly, 9, 600, TH.ok);
}
// disc + name, then the state: on the same line for working, thinking and waiting, under
// it (as Branch Line does) for your turn and asleep, which carry a time.
function sessionTag(x, yc, b) {
  const s = STATE[b.state] || STATE.idle, asleep = b.state === "asleep";
  const color = asleep ? mix(b.color, TH.card, 0.45) : b.color;
  disc(x + 7, yc, 7.5, color, b.who, b.anon);
  let cx = x + 19;
  if (!b.anon) cx += text(b.who, cx, yc, 10.5, 700, asleep ? TH.muted : personInk(b.color)) + 5;
  if (b.extra) cx += chip(cx, yc, "+" + b.extra, { size: 8.5, fg: TH.muted, bg: TH.chip }) + 4;
  if (b.state === "idle" || b.state === "asleep") {
    const word = s.word + (b.since ? " " + b.since : "");
    if (asleep) text(word, x + 19, yc + 13.5, 9, 600, TH.dim);
    else stateChip(x + 15, yc + 14.5, "idle", word, { h: 13, pad: 4 });
    return;
  }
  const w = stateChip(cx, yc, b.state);
  if (s.loud) DYN.push({ k: "glow", x: cx, y: yc, w, h: 14 });
  if (b.state === "working") DYN.push({ k: "breathe", x: cx + 5 + 8.5 * 0.27, y: yc, r: 8.5 * 0.27, c: s.c() }); // chip(): pad 5, then the dot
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
  if (sc.pages > 1) rx -= text((sc.page + 1) + " / " + sc.pages, rx, yc, 10, 600, TH.muted, "right") + 12;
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
  // People: a disc and name each, then their count.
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
  warn: c => [gBang, TH.warn], ok: c => [gCheck, TH.ok], fail: c => [gCross, TH.bad], pr: c => [gMerge, TH.info],
  tag: c => [gTag, TH.accent], start: c => [(x, y, s, k) => dot(x + s / 2, y, s * 0.22, k), TH.ok], sleep: c => [gZ, TH.dim],
  ci: c => [(x, y, s, k) => ring(x + s / 2, y, s * 0.3, k, s * 0.13), TH.info], idle: c => [(x, y, s, k) => dot(x + s / 2, y, s * 0.24, k), TH.warn],
  end: c => [(x, y, s, k) => { g.fillStyle = k; g.fillRect(x + s * 0.25, y - s * 0.06, s * 0.5, s * 0.12); }, TH.dim], info: c => [(x, y, s, k) => dot(x + s / 2, y, s * 0.2, k), TH.info],
};
function drawFooter() {
  const hasOdd = !!(SC.oddjobs && SC.oddjobs.length);
  // Each card is as tall as what it holds (the space left under them stays background).
  const y0 = FOOT + 3, h0 = H - y0 - 6;
  const oddW = hasOdd && !PORT ? Math.round(W * 0.34) : 0;
  const oddN = hasOdd ? Math.min(3, SC.oddjobs.length) + (SC.oddMore ? 1 : 0) : 0;
  const oddH = hasOdd && PORT ? 26 + 22 * oddN : 0;
  const evNeed = 30 + 13.5 * Math.max(1, (SC.events || []).length);
  const h = Math.min(h0, Math.max(oddW ? 30 + 22 * oddN : 0, PORT ? 0 : 0, evNeed));
  const evX = 6, evW = W - 12 - (oddW ? oddW + 6 : 0), evH = PORT ? Math.min(evNeed, h0 - (oddH ? oddH + 6 : 0)) : h;
  if (evH > 20) {
    fillRR(evX, y0, evW, evH, 6, TH.card); strokeRR(evX + 0.5, y0 + 0.5, evW - 1, evH - 1, 6, TH.cardLine, 1);
    text("RECENT", evX + 10, y0 + 11, 8.5, 700, TH.dim);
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
    if (!(SC.events || []).length) text("Nothing yet.", evX + 10, y0 + 27, 10, 500, TH.dim);
  }
  if (hasOdd) {
    const ox = oddW ? W - 6 - oddW : 6, oy = oddW ? y0 : y0 + evH + 6, ow = oddW || W - 12, oh = oddW ? h : oddH;
    fillRR(ox, oy, ow, oh, 6, TH.card); strokeRR(ox + 0.5, oy + 0.5, ow - 1, oh - 1, 6, TH.cardLine, 1);
    text("ELSEWHERE", ox + 10, oy + 11, 8.5, 700, TH.dim);
    const lw = text("outside the listed repos", ox + 10 + tw("ELSEWHERE", 8.5, 700) + 8, oy + 11, 8.5, 500, TH.dim);
    void lw;
    const rowH = oddW ? Math.min(22, (oh - 22) / Math.max(1, Math.min(3, SC.oddjobs.length) + (SC.oddMore ? 1 : 0))) : 22;
    SC.oddjobs.slice(0, 3).forEach((s, k) => {
      const y = oy + 30 + k * rowH, st = STATE[s.state] || STATE.idle;
      disc(ox + 17, y, 7, s.state === "asleep" ? mix(s.color, TH.card, 0.45) : s.color, s.who, s.anon);
      let cx = ox + 30;
      if (!s.anon) cx += text(fit(s.who, 80, 10.5, 700), cx, y, 10.5, 700, personInk(s.color)) + 6;
      cx += text("in " + s.where, cx, y, 9.5, 500, TH.muted) + 6;
      const w = stateChip(0, 0, s.state, null, { measure: true });
      if (cx + w < ox + ow - 8) stateChip(ox + ow - 8 - w, y, s.state);
    });
    if (SC.oddMore) text("+" + SC.oddMore + " more", ox + 30, oy + 30 + Math.min(3, SC.oddjobs.length) * rowH, 9, 500, TH.dim);
  }
}

// ---------------------------------------------------------------- static layer
// Everything that does not move, drawn once per scene at the screen's resolution.
function buildStatic() {
  const cv = document.createElement("canvas");
  cv.width = Math.round(W * DET); cv.height = Math.round(H * DET);
  const c = cv.getContext("2d");
  c.setTransform(DET, 0, 0, DET, 0, 0);
  DYN = [];
  withCtx(c, () => {
    g.fillStyle = TH.bg; g.fillRect(0, 0, W, H);
    if (!LANES.length) { emptyCard(); return; }
    LANES.forEach((r, i) => drawLane(i, r));
    drawFooter();
  });
  return cv;
}
function emptyCard() {
  const lines = emptyMessage(SC, ["No repos on the board yet.", "Add repos on the settings page and they appear here, one lane per repo."]);
  const w = Math.max(...lines.map((l, k) => tw(l, k ? 11 : 15, k ? 500 : 700))) + 48, h = 30 + lines.length * 20;
  const x = (W - w) / 2, y = HEADER + (H - HEADER - h) / 2;
  fillRR(x, y, w, h, 8, TH.card); strokeRR(x + 0.5, y + 0.5, w - 1, h - 1, 8, TH.cardLine, 1);
  lines.forEach((l, k) => text(l, W / 2, y + 24 + k * 22, k ? 11 : 15, k ? 500 : 700, k ? TH.muted : TH.text, "center"));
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
    } else if (d.k === "merge") { // just merged: a few calm rings from the join point
      const age = (Date.now() - d.at) / 1000;
      if (age < 0 || age > 8) continue;
      for (let k = 0; k < 2; k++) {
        const p = ((age + k * 0.9) % 1.8) / 1.8;
        g.save(); g.globalAlpha = (1 - p) * 0.8 * (1 - age / 8); ring(d.x, d.y, 4 + p * 14, TH.ok, 2); g.restore();
      }
    }
  }
}

// ---------------------------------------------------------------- public
function setScene(sc) {
  setGap(sc);
  SC = sc;
  const out = (r, b) => sc.gone && sc.gone.some(x => x.repo === r.id && x.name === b.name);
  LANES = (sc.lanes || []).map(r => sc.gone && sc.gone.length ? Object.assign({}, r, { branches: r.branches.filter(b => !out(r, b)) }) : r);
  FOOT = footFor(sc);
  TH = THEMES[themeName()];
  STATIC = buildStatic(); BUILT = themeName() + "|" + DET;
}
function render(ctx, t, overlay) {
  g = ctx;
  if (document.body.style.background !== TH.bg) document.body.style.background = TH.bg;
  if (!STATIC) {
    g.fillStyle = TH.bg; g.fillRect(0, 0, W, H); drawHeader(t, { title: " " });
    const lines = overlay.waiting || ["Connecting..."];
    lines.forEach((l, k) => text(l, W / 2, H / 2 + k * 20, k ? 11 : 14, k ? 500 : 700, k ? TH.muted : TH.text, "center"));
    return;
  }
  if (BUILT !== themeName() + "|" + DET) { TH = THEMES[themeName()]; STATIC = buildStatic(); BUILT = themeName() + "|" + DET; }
  g.save(); g.imageSmoothingEnabled = true; g.drawImage(STATIC, 0, 0, W, H); g.restore();
  drawDyn(t);
  if (SC.evening) { g.fillStyle = "rgba(0,0,0,0.28)"; g.fillRect(0, HEADER, W, H - HEADER); }
  drawHeader(t, SC);
}
// The screen's device pixels per scene pixel (app.js, from the zoom): the canvas is drawn
// that many times the scene's size, rounded up to a whole number (then shrunk smoothly).
function setScale(s) {
  const d = Math.max(1, Math.min(8, Math.ceil((Number(s) || 1) - 1e-6)));
  if (d === DET) return false;
  DET = d; if (STATIC) { STATIC = buildStatic(); BUILT = themeName() + "|" + DET; }
  return true;
}
// Landscape: Branch Line's slots (56 on the usual canvas). Portrait: as many as fit with
// the narrower name column and room for a session's tag right of the tip (24, not 21).
const layoutFor = (w, h) => ({ slots: PORT ? Math.floor((w - X0 - 130) / SEG) : 56 + Math.floor((w - WL) / SEG), pageUnits: PAGE_U0 + (h - H0) / LANE_H });
return {
  W, H, W0, H0, portrait: PORT, scale: 2, layoutFor, header: HEADER, footFor, foot0: H0 - Math.round(HEADER + PAGE_U0 * LANE_H),
  setScene, render, setScale, smooth: true, get detail() { return DET; },
};
};
