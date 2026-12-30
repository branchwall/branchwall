"use strict";
// Pipes style. Drawn on a 640x360 pixel canvas, scaled 3x on a 1080p TV; zoomed out
// (app.js), on a bigger canvas (W x H) at a smaller scale, with more slots and lanes.
// Portrait (o.portrait, a TV on its side): a 360x640 canvas, the same art at the same
// scale, so lanes are shorter and more of them stack up; the footer puts the recent
// events above the odd-jobs yard instead of beside it. The scene comes from adapter.js.
window.RENDERERS = window.RENDERERS || {};
RENDERERS.pipes = function (cw, ch, o) {
const PORT = !!(o && o.portrait), WL = 640, HL = 360; // WL x HL: the landscape canvas the slot grid is counted from
const W0 = PORT ? HL : WL, H0 = PORT ? WL : HL, W = cw || W0, H = ch || H0;
let SC = { lanes: [], events: [], oddjobs: [], stats: { people: [], st: {} } };
let LANES = [], HAS_YARD = false, TICKER_W = W - 8, FOOT = 0, STATIC = null;

// ---------------------------------------------------------------- layout + palette
const HEADER = PORT ? 32 : 18, HEADER_ROW2 = PORT ? 14 : 0, LANE_H = 66, X0 = 92, SEG = 8;
// Lanes a page holds on the style's own canvas: 4 and a bit in landscape, 7 and a bit in
// portrait (what is left is the footer: 70 px, or 152 for the events above the yard).
const PAGE_U0 = PORT ? 7.12 : 4.12, YARD_H = 70;
const LVL = { 1: 36, 2: 22 }, MAIN_DY = 51, FLOOR_DY = 58, NAME_DX = 22;
const ROW_STEP0 = 14, VSTEP = 3; // VSTEP: one display.row_gap step, in px
const LVL0 = Object.assign({}, LVL);
// display.row_gap (scene.rowGap): VGAP more px between the trunk and the first row and between
// rows; the lane grows by 2 * VGAP above its usual content (and by VGAP per extra row).
let ROW_STEP = ROW_STEP0, VGAP = 0;
const vgapOf = sc => VSTEP * Math.max(0, Math.min(4, Math.round(Number(sc && sc.rowGap) || 0)));
function setGap(sc) { VGAP = vgapOf(sc); ROW_STEP = ROW_STEP0 + VGAP; LVL[1] = LVL0[1] - VGAP; LVL[2] = LVL0[2] - 2 * VGAP; }
// Lanes grow by ROW_STEP for each branch row beyond the usual two (scene lane.extra).
// laneStart is the lane's real top; laneTop is where its usual content starts, below
// the extra rows, so every offset from laneTop keeps working.
const laneExtra = i => (LANES[i] && LANES[i].extra) || 0;
const laneH = i => LANE_H + 2 * VGAP + laneExtra(i) * ROW_STEP;
function laneStart(i) { let y = HEADER; for (let j = 0; j < i; j++) y += laneH(j); return y; }
const laneTop = i => laneStart(i) + 2 * VGAP + laneExtra(i) * ROW_STEP;
const lvl = k => (k <= 2 ? LVL[k] : LVL[2] - (k - 2) * ROW_STEP);
function footFor(sc) {
  const L = sc.lanes || LANES;
  const shapes = sc.pages > 1 && sc.shapes ? sc.shapes : [{ lanes: L.length || 4, extra: L.reduce((s, l) => s + (l.extra || 0), 0) }];
  const v = vgapOf(sc);
  return HEADER + Math.max(...shapes.map(p => p.lanes * (LANE_H + 2 * v) + p.extra * (ROW_STEP0 + v))); // steady footer while pages rotate
}
const xAt = k => X0 + k * SEG;
const wallColor = i => (i % 2 ? "#111830" : "#131b35");

const STEEL = ["#2c353e", "#c9d4de", "#97a7b5", "#8a9aa8", "#7d8d9b", "#58676f", "#2c353e"];
const COPPER = ["#5a2c18", "#f6b98e", "#d4824f", "#a95c33", "#5a2c18"];
const COPPER7 = ["#5a2c18", "#f6b98e", "#e09060", "#d4824f", "#c47444", "#a95c33", "#5a2c18"];
const COLD = ["#33251f", "#a88a7c", "#86685a", "#684e43", "#33251f"];
const BRASS = ["#5a4518", "#ffe39a", "#e8c15a", "#b38a2e", "#5a4518"];
const LOCALP = ["#163548", "#eaf8ff", "#a9def5", "#78bfe0", "#163548"]; // pipe only on someone's computer (common.js LOCAL_*)
const TEAL = ["#143430", "#a6efd6", "#5fbfa2", "#51ab8f", "#46997f", "#2f7262", "#143430"];
const GHOST = "#8a5e48";

// ---------------------------------------------------------------- pipes
function pipeH(x1, x2, yc, pal) { const h = pal.length >> 1; for (let i = 0; i < pal.length; i++) R(x1, yc - h + i, x2 - x1, 1, pal[i]); }
function pipeV(xc, y1, y2, pal) { const h = pal.length >> 1; for (let i = 0; i < pal.length; i++) R(xc - h + i, y1, 1, y2 - y1, pal[i]); }
function flangeH(x, yc, pal) { const h = (pal.length >> 1) + 1; R(x, yc - h, 2, 2 * h + 1, pal[0]); R(x, yc - h + 1, 1, 2 * h - 1, pal[1]); R(x + 1, yc - h + 1, 1, 2 * h - 1, pal[pal.length - 2]); }
function elbow(xc, yc, pal) {
  const h = (pal.length >> 1) + 1;
  R(xc - h, yc - h, 2 * h + 1, 2 * h + 1, pal[0]); R(xc - h + 1, yc - h + 1, 2 * h - 1, 2 * h - 1, pal[pal.length - 2]);
  R(xc - h + 1, yc - h + 1, 2 * h - 2, 2 * h - 2, pal[2]); R(xc - h + 1, yc - h + 1, 2 * h - 2, 1, pal[1]); R(xc - h + 1, yc - h + 1, 1, 2 * h - 2, pal[1]);
}
function collar(xc, yc, pal) {
  R(xc - 4, yc - 5, 9, 11, pal[0]); R(xc - 3, yc - 4, 7, 9, pal[2]);
  R(xc - 3, yc - 4, 7, 1, pal[1]); R(xc - 3, yc - 4, 1, 9, pal[1]); R(xc - 3, yc + 4, 7, 1, pal[3]);
  px(xc - 2, yc - 3, shade(pal[1], 0.5)); px(xc + 2, yc + 2, pal[0]);
}
function squashBand(x1, x2, yc) {
  R(x1, yc - 5, x2 - x1, 11, COPPER[0]); R(x1 + 1, yc - 4, x2 - x1 - 2, 9, COPPER[2]);
  R(x1 + 1, yc - 4, x2 - x1 - 2, 1, COPPER[1]); R(x1 + 1, yc + 3, x2 - x1 - 2, 1, COPPER[3]); R(x1 + 1, yc + 4, x2 - x1 - 2, 1, COPPER[3]);
  px(x1 + 2, yc - 2, "#ffe6cf"); px(x2 - 3, yc - 2, "#ffe6cf"); px(x1 + 2, yc + 2, COPPER[0]); px(x2 - 3, yc + 2, COPPER[0]);
}
function ghostH(x1, x2, yc) { for (let x = x1; x < x2; x += 2) { px(x, yc - 2, "#6b5a52"); px(x + 1, yc + 2, "#6b5a52"); } px(x2 - 1, yc - 1, "#6b5a52"); px(x2 - 1, yc + 1, "#6b5a52"); }
function ghostPipeH(x1, x2, yc) { for (let x = x1; x < x2; x += 2) { px(x, yc - 2, GHOST); px(x + 1, yc + 2, GHOST); } }
function ghostPipeV(xc, y1, y2) { for (let y = y1; y < y2; y += 2) { px(xc - 2, y, GHOST); px(xc + 2, y + 1, GHOST); } }
function cobweb(x, y) {
  const c = "#7d869c";
  for (let k = 1; k <= 6; k++) px(x + k, y + k, c);
  for (let k = 1; k <= 7; k++) { px(x + k, y, c); px(x, y + k, c); }
  px(x + 6, y + 2, c); px(x + 5, y + 4, c); px(x + 4, y + 5, c); px(x + 2, y + 6, c);
  px(x + 4, y + 1, c); px(x + 3, y + 2, c); px(x + 2, y + 3, c); px(x + 1, y + 4, c);
}

// ---------------------------------------------------------------- static scene
function geom(i, r, b) {
  const top = laneTop(i), yb = top + lvl(b.level), parentY = b.parent === "develop" ? top + LVL[1] : top + MAIN_DY;
  return { top, yb, parentY, parentTop: parentY - 3, xr: xAt(b.from) + 3, xt: xAt(b.to), labelEnd: b._labelEnd };
}

// Scene packs (scene-packs.js): a pack prop for this style, or null for the built-in drawing.
const SP = name => (window.BWScene ? BWScene.prop("pipes", name) : null);

function drawLaneBackground(i) {
  const y = laneTop(i), y0 = laneStart(i), up = y - y0, wall = wallColor(i);
  const gp = SP("ground"), ep = SP("edge"), h = laneH(i);
  if (gp) { gp.tile(0, y0, W, h); if (ep) ep.tile(0, y0 + h - ep.h, W, ep.h); return; }
  drawLaneBackgroundBuiltin(i, y, y0, up, wall);
  if (ep) ep.tile(0, y0 + h - ep.h, W, ep.h);
}
function drawLaneBackgroundBuiltin(i, y, y0, up, wall) {
  R(0, y0, W, FLOOR_DY + up, wall);
  for (let x = 16; x < W; x += 32) R(x, y0, 1, FLOOR_DY + up, shade(wall, -0.18));
  for (let x = 104; x < W - 10; x += 48) R(x, y0 + 12, 1, FLOOR_DY + up - 12, shade(wall, 0.10));
  R(96, y + 30, W - 106, 1, shade(wall, 0.07)); R(96, y + 44, W - 106, 1, shade(wall, 0.07));
  R(0, y + FLOOR_DY, W, 1, "#3a4263"); R(0, y + FLOOR_DY + 1, W, LANE_H - FLOOR_DY - 1, "#20263d");
  for (let x = (i * 13) % 9; x < W; x += 9) px(x, y + FLOOR_DY + 3 + ((x >> 3) % 3), "#191e31");
}

// Pack anchor: (bx, gy - 1), the bottom-left pixel of the wall, just above the floor line.
// An animated pack station is drawn every frame instead (drawLaneDynamic); empty = draw frame 0 anyway.
function drawPumpHouse(bx, top, empty) {
  const gy = top + FLOOR_DY;
  const sp = SP("station");
  if (sp) { if (!sp.animated || empty) sp.draw(bx, gy - 1, 0, 0); return; }
  drawPumpHouseBuiltin(bx, gy);
}
function drawPumpHouseBuiltin(bx, gy) {
  const bw = 30, bh = 22, by = gy - bh;
  R(bx, by, bw, bh, "#3a4766");
  for (let r = 2; r < bh; r += 3) for (let c = ((r / 3) % 2) * 3; c < bw; c += 6) R(bx + c, by + r, 2, 1, "#334060");
  R(bx, by, bw, 1, "#4d5c80"); R(bx + bw - 1, by, 1, bh, "#2c3650");
  for (let i = 0; i < 5; i++) R(bx - 2 + i, by - 1 - i, bw + 4 - 2 * i, 1, i === 0 ? "#4a2e30" : (i % 2 ? "#7a4a44" : "#6c4240"));
  R(bx + 21, by - 10, 5, 7, "#5b4a52"); R(bx + 20, by - 11, 7, 1, "#6d5a63");
  R(bx + 4, by + 5, 8, 7, "#161b2a"); R(bx + 5, by + 6, 6, 5, "#ffcf6e"); R(bx + 7, by + 6, 1, 5, "#d9a24a"); R(bx + 5, by + 8, 6, 1, "#d9a24a");
  R(bx + 16, by + 10, 8, 12, "#1d2232"); R(bx + 17, by + 11, 6, 11, "#3b3030"); px(bx + 21, by + 16, "#e8c15a");
}

function rebasedSets(r) {
  const trunk = new Set(), dev = new Set();
  for (const b of r.branches) if (b.merged && b.style === "rebase") { const n = b.n || (b.to - b.from), s = b.parent === "develop" ? dev : trunk; for (let k = b.to - n + 1; k <= b.to; k++) s.add(k); }
  return { trunk, dev };
}

function drawTrunk(i, r, run) { // run: the trunk's straight piece (lines.js)
  const top = laneTop(i), yc = top + MAIN_DY, xs = run ? run.a1 : 33, xe = run ? run.a2 : xAt(r.commits);
  const tagX = (r.tags || []).map(t => xAt(t.at) - 1);
  for (let x = 44; x < xe; x += 40) {
    if (tagX.some(tx => Math.abs(tx - x) < 6)) continue;
    R(x, yc + 4, 1, FLOOR_DY - MAIN_DY - 4, "#3b4360"); R(x - 2, top + FLOOR_DY - 1, 5, 1, "#3b4360");
  }
  pipeH(xs, xe, yc, STEEL);
  for (let k = 0; k < 7; k++) R(62 + (k >> 1), yc - 3 + k, 2, 1, wallColor(i));
  const rb = rebasedSets(r).trunk;
  for (let k = 1; k < r.commits; k++) flangeH(xAt(k) - 1, yc, rb.has(k) ? COPPER7 : STEEL);
  R(xe, yc - 4, 2, 9, STEEL[0]); R(xe, yc - 3, 1, 7, STEEL[1]);
  for (let x = xe + 4; x < W - 10; x += 2) { px(x, yc - 3, "#36426a"); px(x + 1, yc + 3, "#36426a"); }
  for (let k = 0; k < 4; k++) { px(W - 9 + k, yc - 3 + k, "#4a5884"); px(W - 9 + k, yc + 3 - k, "#4a5884"); }
  T(fitText(r.trunk, 54), 38, top + 39, "#8590a8");
}

function drawDevelop(i, r, fork, run) { // fork, run: develop's fork and straight pieces (lines.js)
  const d = r.develop, top = laneTop(i), yd = top + LVL[1], ycM = top + MAIN_DY, xd = (fork ? fork.a : xAt(d.from)) + 3, xe = run ? run.a2 : xAt(d.to);
  pipeV(xd, yd, ycM - 3, TEAL);
  for (const rel of r.releases || []) pipeV(xAt(rel.at) - 3, yd + 3, ycM - 3, TEAL);
  pipeH(xd, xe, yd, TEAL);
  const rb = rebasedSets(r).dev;
  for (let k = d.from + 1; k < d.to; k++) { const x = xAt(k) - 1; if (x > xd + 5) flangeH(x, yd, rb.has(k) ? COPPER7 : TEAL); }
  R(xe, yd - 4, 2, 9, TEAL[0]); R(xe, yd - 3, 1, 7, TEAL[1]);
  elbow(xd, yd, TEAL);
  for (const rel of r.releases || []) collar(xAt(rel.at) - 3, yd, TEAL);
  const dn = fitText(d.name || "develop", 54);
  T(dn, Math.max(38, xd - 8 - textW(dn)), yd - 6, "#8fe3c6");
}

function drawAheadSign(i, r) {
  if (!r.develop.ahead && !r.develop.aheadLong) return; // display.ahead_text "none"
  const top = laneTop(i), yc = top + MAIN_DY, yd = top + LVL[1], xm = xAt(r.commits) + 3, xdv = xAt(r.develop.to);
  if (xdv - xm < 20) return;
  const c = "#4fa58b";
  R(xm + 2, yc, xdv - xm - 2, 1, c);
  R(xdv, yd + 5, 1, yc - yd - 4, c); R(xm + 2, yc - 2, 1, 5, c);
  px(xm + 3, yc - 1, c); px(xm + 3, yc + 1, c); px(xdv - 1, yc - 1, c); px(xdv - 1, yc + 1, c);
  const room = xdv - xm - 14;
  let s = r.develop.aheadLong && textW(r.develop.aheadLong) + 10 <= room ? r.develop.aheadLong : r.develop.ahead;
  s = fitText(s, room - 10);
  const w = textW(s) + 10, sx = Math.round((xm + xdv) / 2 - w / 2);
  R(sx - 1, yc - 6, w + 2, 13, "#0a221d"); R(sx, yc - 5, w, 11, "#11352d"); R(sx, yc - 5, w, 1, "#2f7262");
  T(s, sx + 5, yc - 3, "#b5f3dd");
}

function drawBranchPipeG(G, b) {
  const { xr, xt, yb, parentTop } = G;
  const st = b.merged ? (b.style || "merge") : null;
  if (st === "squash" || st === "rebase") {
    if (!G.noRiser) ghostPipeV(xr, yb + 3, parentTop);
    ghostPipeH(xr - 2, xt - 3, yb);
    for (let y = yb + 4; y < parentTop - 3; y += 2) px(xt - 3, y, GHOST);
    px(xt - 4, parentTop - 4, GHOST); px(xt - 2, parentTop - 4, GHOST); px(xt - 3, parentTop - 3, GHOST);
    if (!G.noRiser) { R(xr - 2, yb - 2, 5, 1, GHOST); R(xr - 2, yb - 2, 1, 5, GHOST); }
    return;
  }
  const pal = b.state === "none" ? COLD : COPPER;
  const working = b.who && !b.merged && b.state === "working";
  if (!G.noRiser) pipeV(xr, yb, parentTop, pal);
  const xEnd = b.merged ? xt - 3 : working ? xt - SEG : xt;
  pipeH(G.noRiser ? xr - 4 : xr, xEnd, yb, pal);
  if (b.n) { for (let k = 1; k < b.n; k++) { const x = xr + Math.round(k * (xEnd - xr) / b.n) - 1; if (x > xr + 4 && x < xEnd - 4) flangeH(x, yb, pal); } }
  else for (let k = b.from + 1; k < b.to; k++) { const x = xAt(k) - 1; if (x > xr + 4 && x < xEnd - (b.merged ? 4 : 0)) flangeH(x, yb, pal); }
  if (b.merged) { pipeV(xt - 3, yb, parentTop, pal); elbow(xt - 3, yb, pal); }
  else if (working) ghostH(xEnd + 1, xt, yb);
  else { R(xt - 1, yb - 3, 2, 7, pal[0]); R(xt - 1, yb - 2, 1, 5, pal[1]); }
  if (!G.noRiser) elbow(xr, yb, pal);
  if (!b.merged) drawLocalPipe(G, b, xEnd);
}
// The lane's lines come from the scene engine (lines.js), laid out along and across the
// trunk, back to front (higher rows first); this is Pipeworks' kit for them: a whole pipe
// run per line, its riser 3 px right of the commit it forks from, its drop 3 px left of
// the one it merges into.
const lineGeo = () => ({ at: xAt, trunkFrom: 33, row: l => MAIN_DY - lvl(l), dev: MAIN_DY - LVL[1], slant: false, after: "keep" });
function drawLanePipes(i, r) {
  const F = BWLines.frame("right", 0, laneTop(i) + MAIN_DY), y = c => F.pt(0, c)[1], lines = new Map();
  for (const p of BWLines.pieces(r, lineGeo())) {
    const k = p.line === "branch" ? p.b : p.line === "release" ? "develop" : p.line;
    if (!lines.has(k)) lines.set(k, []);
    lines.get(k).push(p);
  }
  for (const [k, ps] of lines) {
    if (k === "trunk") drawTrunk(i, r, ps.find(p => p.kind === "straight"));
    else if (k === "develop") drawDevelop(i, r, ps.find(p => p.kind === "fork" && p.line === "develop"), ps.find(p => p.kind === "straight"));
    else {
      const fork = ps.find(p => p.kind === "fork"), tip = ps.find(p => p.kind === "end" || p.kind === "join"), row = ps.find(p => p.kind === "straight");
      const parentY = y(fork.c);
      drawBranchPipeG({ top: laneTop(i), yb: y(row.c1), parentY, parentTop: parentY - 3, xr: fork.a + 3, xt: tip.a, labelEnd: k._labelEnd }, k);
    }
  }
}
// Work only on someone's computer, in pale blue: a whole branch GitHub does not have, or
// the sections of its newest commits that are not pushed yet (one section per commit).
function drawLocalPipe(G, b, xEnd) {
  const { xr, xt, yb, parentTop } = G, open = xEnd < xt; // open: the section being built (ghosted)
  let x0;
  if (b.local) x0 = G.noRiser ? xr - 4 : xr;
  else if (b.unpushed > 0 && b.from != null) x0 = Math.max(xr + 3, xAt(Math.max(b.from, b.to - b.unpushed)) - 1);
  else return;
  if (x0 >= xEnd) return;
  if (b.local && !G.noRiser) pipeV(xr, yb, parentTop, LOCALP);
  pipeH(x0, xEnd, yb, LOCALP);
  for (let k = b.from + 1; k < b.to; k++) { const x = xAt(k) - 1; if (x > x0 + 2 && x < xEnd - 2) flangeH(x, yb, LOCALP); }
  if (!open) { R(xt - 1, yb - 3, 2, 7, LOCALP[0]); R(xt - 1, yb - 2, 1, 5, LOCALP[1]); }
  if (b.local && !G.noRiser) elbow(xr, yb, LOCALP);
}
// A merge just happened (scene.merging, from app.js): seconds since, or null.
function mergeAge(r, b) {
  const m = SC && SC.merging && SC.merging.find(m => m.repo === r.id && m.name === b.name);
  return m ? (Date.now() - m.at) / 1000 : null;
}
// The merge animation: a pulse of water runs from the fork up the riser, along the
// branch and down into the line it merged into; it splashes there, and a valve wheel
// on the branch turns shut. About 4.5 s; the confetti (mergingNow) carries on after.
function drawMergeFlow(G, b, age) {
  const xd = G.xt - 3, P = [[G.xr + 1, G.parentY], [G.xr + 1, G.yb + 1], [xd + 1, G.yb + 1], [xd + 1, G.parentY]];
  if (G.noRiser) P.splice(0, 2, [G.xr - 4, G.yb + 1]);
  const L = pathLen(P), RUN = 2.0, head = Math.min(1, age / RUN) * L;
  if (age < RUN + 0.2) {
    const WATER = ["#e8fbff", "#9fe6ff", "#4fb3ff", "#2a78d0", "#1d4f9a"];
    for (let k = 0; k < 16; k++) {
      const p = pathAt(P, head - k);
      if (head - k < 0) break;
      R(Math.round(p.x) - 1, Math.round(p.y) - 1, 2, 2, WATER[Math.min(4, k >> 2)]);
    }
  }
  if (age >= RUN && age < RUN + 1.0) { // the splash where it joins
    const k = (age - RUN) / 1.0;
    for (let n = 0; n < 14; n++) {
      const vx = (hr(n + 5) - 0.5) * 40, vy = -20 - hr(n + 31) * 26, x = xd + vx * k, y = G.parentY - 3 + vy * k + 60 * k * k;
      R(Math.round(x), Math.round(y), 1, 1, n % 3 ? "#9fe6ff" : "#e8fbff");
    }
    g.globalAlpha = 1 - k; R(xd - 4 - Math.round(4 * k), G.parentY + 4, 10 + Math.round(8 * k), 1, "#9fe6ff"); g.globalAlpha = 1;
  }
  if (age >= RUN && age < RUN + 2.5) { // the valve: turns shut, then fades
    const k = age - RUN, turn = Math.min(1, k / 0.9) * Math.PI * 1.5, cx = xd - 6, cy = G.yb - 4;
    g.globalAlpha = k < 1.8 ? 1 : Math.max(0, (2.5 - k) / 0.7);
    R(cx, cy + 2, 1, 3, "#8a6a3a");
    for (let a = 0; a < 16; a++) { const an = a / 16 * Math.PI * 2; px(Math.round(cx + Math.cos(an) * 3), Math.round(cy + Math.sin(an) * 3), "#d94a3a"); }
    for (let s = 0; s < 3; s++) { const an = turn + s * Math.PI * 2 / 3; for (let d = 1; d <= 2; d++) px(Math.round(cx + Math.cos(an) * d), Math.round(cy + Math.sin(an) * d), "#f0a090"); }
    px(cx, cy, "#ffe0c0");
    g.globalAlpha = 1;
  }
}
function drawPlankG(G) { const { xt, yb } = G; R(xt + 1, yb + 4, 15, 1, "#9a7650"); R(xt + 1, yb + 5, 15, 1, "#5e4630"); px(xt + 2, yb + 6, "#5e4630"); px(xt + 14, yb + 6, "#5e4630"); }
// Right of an idle branch's tip: its name (display.branch_label "end"), then the idle note
// (display.idle_text: "no session 2d", "2d" or nothing; the adapter writes it).
function idleNote(x, y, b, nameColor, color) {
  const s = b.idleText != null ? b.idleText : "no session" + (b.since ? " " + b.since : "");
  if (SC && SC.labelEnd) x += T(fitText(b.label || b.name || "", W - 2 - x - (s ? 6 + textW(s) : 0)), x, y, nameColor) + 6;
  if (s) T(s, x, y, color);
}
// No session: a cone at the open end, a cobweb in the elbow, and how long it has been.
function drawNoSessionG(G, b) {
  const x = G.xt + 2, y = G.yb;
  R(x, y + 4, 9, 1, "#4a4f5c"); R(x, y + 5, 9, 1, "#2e323c");
  iconCone(x + 1, y - 3);
  if (b.cobweb !== false) { if (!G.noRiser) cobweb(G.xr + 4, G.yb + 4); else cobweb(G.xt - 16, G.yb + 3); } // display.cobweb_hours, via the adapter
  idleNote(G.xt + 14, G.yb - 6, b, "#9aa3b8", "#7c87a3");
}

function drawCollars(i, r, b) {
  const G = geom(i, r, b), pal = b.parent === "develop" ? TEAL : STEEL, st = b.merged ? (b.style || "merge") : null;
  if (st !== "squash" && st !== "rebase") collar(G.xr, G.parentY, pal);
  if (st === "merge") collar(G.xt - 3, G.parentY, BRASS);
  if (st === "squash") squashBand(xAt(b.to - 1) - 1, xAt(b.to) + 2, G.parentY);
}

function drawTag(i, t) {
  const top = laneTop(i), x = xAt(t.at) - 1, y = top + FLOOR_DY - 1;
  if (t.release) { drawReleaseGauge(x, y, t); T(t.label, x + 9, top + FLOOR_DY + 1, t.pre ? "#a6efd6" : "#ffe39a"); return; }
  R(x, y, 1, 8, "#c9a64a"); R(x + 1, y, 6, 4, "#e8c15a"); R(x + 1, y, 6, 1, "#ffe39a"); R(x + 1, y + 3, 6, 1, "#a8862e");
  T(t.label, x + 9, top + FLOOR_DY + 1, "#e8c15a");
}
// Markers (markers.js): a tag with a published release is a brass pressure gauge on a
// stand: a dial with its needle up (a pre-release: a teal dial, needle half way).
function drawReleaseGauge(x, y, t) {
  const rim = t.pre ? "#2f7262" : "#b38a2e", face = t.pre ? "#d4fff0" : "#fff4c8", ink = t.pre ? "#2f7262" : "#a8362f";
  R(x, y + 4, 1, 4, "#8a6a3a"); R(x - 2, y + 7, 5, 1, "#5e4630");
  circle(x + 3, y + 1, 3, rim); circle(x + 3, y + 1, 2, face);
  if (t.pre) { px(x + 3, y + 1, ink); px(x + 4, y, ink); } else { px(x + 3, y + 1, ink); px(x + 3, y, ink); px(x + 3, y - 1, ink); }
}
// The lane's milestone (markers.js), a plate on the floor right of the tags, at the
// trunk's far (future) end: pennant, title, progress, "6/10", due.
function drawMilestoneSign(i, r) {
  const m = r.markers && r.markers.milestone; if (!m) return;
  const top = laneTop(i), right = W - 14;
  let left = X0;
  for (const t of r.tags || []) left = Math.max(left, xAt(t.at) - 1 + 9 + textW(t.label) + 6);
  const f = BWMarkers.milestoneFit(m, right - left); if (!f) return;
  BWMarkers.drawMilestone(m, f, right - f.w, top + FLOOR_DY - 2, { plate: "#161c30", edge: "#3a4670", ink: "#d6dceb", dim: "#8d97ad" }, 10);
}

function drawBranchLabelG(G, b, mergedWord) {
  let x = G.xr + 7; const y = G.yb - 11, name = b.label || b.name || "";
  if (b.merged) {
    const st = b.style || "merge";
    const suffix = b.mergingNow ? "✓ merged" : st === "squash" ? "✓ squashed" : st === "rebase" ? "✓ rebased" : (mergedWord ? "✓ merged" : "✓");
    x += T(fitText(name, W - 2 - x - 4 - textW(suffix)), x, y, b.mergingNow ? "#d6dceb" : "#68738f") + 4; // up to the lane's end
    T(suffix, x, y, b.mergingNow ? "#6ee07a" : "#4c8a5e"); return;
  }
  // Markers (markers.js) follow the name and its chip; they stop short of the CI lamp.
  const hasMarks = !!(b.marks && b.marks.length), marksTo = G.xt - (b.ci ? 12 : 0);
  const chipW = localText(b) ? textW(localText(b)) + 8 : 0;
  if (SC && SC.labelEnd) { // display.branch_label "end": the name is drawn right of the tip
    const fit = BWMarkers.fitBranch(b.marks, 0, 0, marksTo - x + BWMarkers.GAP, { chip: chipW }), cw = fit.chip ? localChip(x, y, b) : 0;
    b._labelEnd = hasMarks ? BWMarkers.drawMarks(fit.marks, cw ? x + cw : x - BWMarkers.GAP, y, Infinity) : x;
    return;
  }
  // An open branch's label stops at its tip, where the worker and name tag stand. The name
  // keeps at least 40 px unless problem markers need them (the order: BWMarkers.fitBranch).
  const fit = BWMarkers.fitBranch(b.marks, textW(name), 40, hasMarks ? marksTo - x : G.xt - x + 2, { chip: chipW });
  x += T(BWMarkers.fitName(name, fit.nameMax), x, y, b.state === "none" ? "#9aa3b8" : "#e4e9f2");
  if (fit.chip) x += 3 + localChip(x + 3, y, b);
  if (hasMarks) x = BWMarkers.drawMarks(fit.marks, x, y, Infinity);
  b._labelEnd = x;
}

// Name, OS and remote marker beside the pet; a second line for "asleep" / "your turn".
// walking: the first line only, for a worker on its way (motion.js moves it along).
function drawNameTagG(G, b, short, walking) {
  if (!b.who || b.merged || b.state === "none") return;
  const x0 = G.xt + NAME_DX, y = G.yb - 6;
  let x = b.anon ? x0 : x0 + T(b.who, x0, y, b.color) + 3; // anonymous: the worker only
  const chipX = x; x = osChip(x, y - 1, b.os);
  let cloudX = null;
  if (b.remote) { x += 3; cloudX = x; x = cloud(x, y + 1); }
  if (b.extra) { x += 4; x += T("+" + b.extra, x, y, "#9aa5bb"); }
  if (walking) return;
  if (SC && SC.labelEnd) { x += 6; x += T(fitText(b.label || b.name || "", W - 2 - x), x, y, "#9aa3b8"); } // display.branch_label "end"
  b._chipX = chipX; if (cloudX != null) b._cloudX = cloudX;
  b._tagEnd = x; b._line2End = null;
  const st = b.state === "asleep" ? "asleep" : b.state === "idle" ? "your turn" : null;
  if (!st) return;
  let x2 = x0; const y2 = G.yb + 4;
  if (b.state === "asleep") x2 = plug(x2, y2 + 2) + 3;
  x2 += T(short || !b.since ? st : st + " " + b.since, x2, y2, "#8a94ab");
  b._line2End = x2;
}

function drawRepoLabel(i, r) {
  const top = laneStart(i); let x = 5;
  const nick = r.nick;
  const lw = PORT ? Math.max(60, Math.floor((W - 90) / (nick ? 2 : 1))) : 300; // portrait: the name and "n live" fit across
  x += T(fitText(nick || r.name, lw), x, top + 2, "#f4f7fb") + 6;
  if (nick) x += T(fitText(r.name, lw), x, top + 2, "#5f6a86") + 7;
  x += T(r.live + " live" + (r.hidden ? ", " + r.hidden + " not shown" : ""), x, top + 2, "#7c87a3");
  // markers.js: more open PRs than display.markers.wip_limit. The top row's workers put
  // their speech bubbles up on this line: the sign moves right past them, or is left out.
  const wip = r.markers && r.markers.wip;
  if (!wip) return;
  const top2 = Math.max(0, ...r.branches.map(b => b.level)), w = BWMarkers.wipW(wip);
  const busy = r.branches.filter(b => b.level === top2 && b.who && !b.merged && (b.state === "waiting" || b.state === "thinking")).map(b => [xAt(b.to) - 2, xAt(b.to) + 18]);
  let wx = x + 8;
  for (let moved = true; moved;) { moved = false; for (const [a, z] of busy) if (wx < z && wx + w > a) { wx = z + 4; moved = true; } }
  if (wx + w <= W - 4) BWMarkers.drawWip(wip, wx, top + 2);
}

const YX = PORT ? 4 : W - 236, YW = W - YX - 4; // the odd-jobs yard, bottom right (portrait: full width, at the top of the footer)
// The yard's top and bottom, its ground, and the top of the recent events: in landscape the yard
// fills the footer's height beside the events; in portrait it is YARD_H tall, the events below it.
let YT = 0, YB = H, YGROUND = H - 26, TK = 0;
const YHOUSE_X = YX + 3; // the yard's house, left of the odd jobs: workers come and go through its door
function slotX(n) { return YX + 26 + n * 68; }
function drawTicker(sc, width) {
  T("RECENT", 6, TK + 4, "#7c87a3");
  R(6, TK + 14, width - 8, 1, "#1d2642");
  const rows = Math.max(0, Math.floor((H - TK - 25) / 10) + 1);
  if (!(sc.events || []).length) T("nothing yet", 6, TK + 17, "#68738f");
  (sc.events || []).slice(0, rows).forEach((e, n) => {
    const y = TK + 17 + n * 10;
    T(e[0], 6, y, "#68738f"); drawEventIcon(e[1], 42, y); T(fitText(e[2], width - 58), 54, y, n === 0 ? "#ffe58a" : "#c8d0de");
  });
}

// Odd-job props stand on the snow: anchor (sx, G - 1), the slot's left edge on the row above the ground line.
function drawOddProp(kind, sx, G) {
  if (kind === "snowman") {
    circle(sx + 16, G - 7, 6, "#a9b8ca"); circle(sx + 15, G - 8, 5, "#f4f8fc");
    circle(sx + 16, G - 16, 4, "#a9b8ca"); circle(sx + 15, G - 17, 3, "#f4f8fc");
    circle(sx + 16, G - 23, 3, "#a9b8ca"); circle(sx + 15, G - 24, 2, "#f4f8fc");
    px(sx + 15, G - 24, "#111"); px(sx + 17, G - 24, "#111"); R(sx + 18, G - 23, 2, 1, "#ff8a3d");
    px(sx + 16, G - 17, "#333"); px(sx + 16, G - 15, "#333");
    R(sx + 13, G - 28, 6, 1, "#222"); R(sx + 14, G - 31, 4, 3, "#222"); R(sx + 14, G - 29, 4, 1, "#b33");
    px(sx + 10, G - 18, "#6b4a2f"); px(sx + 9, G - 19, "#6b4a2f"); px(sx + 8, G - 20, "#6b4a2f");
  } else if (kind === "birdhouse") {
    R(sx + 12, G - 5, 2, 5, "#6b4a2f");
    R(sx + 7, G - 14, 12, 10, "#5a3c24"); R(sx + 8, G - 13, 10, 8, "#b07a4a"); R(sx + 8, G - 13, 10, 1, "#c9925e");
    R(sx + 12, G - 11, 2, 2, "#2a1c12"); px(sx + 12, G - 8, "#6b4a2f"); px(sx + 13, G - 8, "#6b4a2f");
    for (let k = 0; k < 5; k++) R(sx + 6 + k, G - 15 - k, 14 - 2 * k, 1, k % 2 ? "#c0503a" : "#a33b2b");
  } else if (kind === "rocket") {
    R(sx + 12, G - 18, 7, 16, "#e3e9f0"); R(sx + 18, G - 18, 1, 16, "#aeb8c6"); R(sx + 12, G - 18, 1, 16, "#f7fafd");
    R(sx + 13, G - 19, 5, 1, "#e0473a"); R(sx + 13, G - 20, 5, 1, "#e0473a"); R(sx + 14, G - 21, 3, 1, "#e0473a"); R(sx + 14, G - 22, 3, 1, "#ff6a5a"); px(sx + 15, G - 23, "#ff6a5a");
    R(sx + 14, G - 15, 3, 3, "#1b2a44"); px(sx + 15, G - 14, "#7fd4ff");
    R(sx + 10, G - 8, 2, 6, "#e0473a"); R(sx + 19, G - 8, 2, 6, "#e0473a"); R(sx + 13, G - 2, 5, 2, "#5a6070");
  }
}

// The yard's house: a small cottage on the snow, 20 wide, its door's centre at x + 10.
function drawYardHouse(x, G) {
  R(x + 2, G - 13, 16, 13, "#4a3526"); R(x + 3, G - 12, 14, 12, "#8a6242"); // walls
  for (let y = G - 10; y < G; y += 3) R(x + 3, y, 14, 1, "#76523a");     // boards
  for (let k = 0; k < 7; k++) R(x + k, G - 14 - k, 20 - 2 * k, 1, k % 2 ? "#a33b2b" : "#c0503a"); // roof
  R(x + 14, G - 22, 3, 6, "#5a5f6e"); R(x + 14, G - 23, 3, 1, "#7a8090");  // chimney
  R(x + 8, G - 8, 5, 8, "#2a1c12"); R(x + 9, G - 7, 3, 7, "#5a3c24"); px(x + 11, G - 4, "#e2c070"); // door
  R(x + 4, G - 10, 3, 3, "#ffd970"); px(x + 5, G - 9, "#c99a3a");           // window
}
const YARD_DOOR_X = 10; // the house door's centre, from its left edge

function drawYardSky() { // the yard's background: snow (snow.js) falls through it
  R(YX, YT + 2, YW, YB - YT - 4, "#0e1628");
  for (let n = 0; n < 14; n++) px(YX + 4 + Math.floor(hr(n) * (YW - 8)), YT + 4 + Math.floor(hr(n + 40) * 14), "#3b4870");
}
function drawYardStatic(sc) {
  drawYardSky();
  for (let x = YX + 2; x < YX + YW - 2; x += 7) R(x, YT + 18, 2, 10, "#3a3026");
  R(YX, YT + 20, YW, 1, "#4b3e2f"); R(YX, YT + 25, YW, 1, "#4b3e2f");
  const sw = textW("ODD JOBS") + 8;
  R(YX + 4, YT + 3, sw + 2, 13, "#3f2f20"); R(YX + 5, YT + 4, sw, 11, "#7a5c3e"); R(YX + 5, YT + 4, sw, 1, "#93714d");
  T("ODD JOBS", YX + 9, YT + 5, "#f6e7c8");
  T(sc.oddMore ? "+" + sc.oddMore + " more outside the repos" : "outside the listed repos", YX + sw + 12, YT + 5, "#7c87a3");
  R(YX, YGROUND, YW, 1, "#eef4fa"); R(YX, YGROUND + 1, YW, 3, "#c3d0de");
  for (let x = YX + 3; x < YX + YW; x += 11) px(x, YGROUND + 2, "#aebdcf");
  drawYardHouse(YHOUSE_X, YGROUND);
  (sc.oddjobs || []).forEach((j, n) => {
    const sx = slotX(n), G = YGROUND, sp = SP(j.kind);
    if (sp) { if (!sp.animated) sp.draw(sx, G - 1, 0, 0); }
    else drawOddProp(j.kind, sx, G);
    let x = sx + 2;
    if (!j.anon) x += T(fitText(j.who, oddNameW(j.os, 56)), x, G + 6, j.color) + 3;
    osChip(x, G + 5, j.os);
    T(j.where, sx + 2, G + 16, "#8d97ad");
  });
}

// Nothing to draw yet: an empty pump house and a pointer to the settings page.
function drawEmpty() {
  for (let i = 0; i < 4; i++) drawLaneBackground(i);
  drawPumpHouse(4, laneTop(1), true);
  pipeH(33, 140, laneTop(1) + MAIN_DY, STEEL);
  R(140, laneTop(1) + MAIN_DY - 4, 2, 9, STEEL[0]);
  drawMessage(W, FOOT, HEADER, emptyMessage(SC, ["No repos on the board yet.", "Add repos on the settings page and they appear here,", "one lane per repo."]));
}

// Snow (snow.js): display.snow "on", or "" (automatic) with a scene pack whose pipes scenery has "weather": "snow".
let snowFor = null; // the STATIC the snow's obstacles were taken from
function snowOn() { const m = SC && SC.snow; return m === "on" || (m !== "off" && !!window.BWScene && BWScene.weather("pipes") === "snow"); }
// Each lane's air down to its floor, and the yard.
function snowRegions() {
  const out = LANES.map((r, i) => ({ x: 0, y: laneStart(i), w: W, h: laneTop(i) + FLOOR_DY - laneStart(i) }));
  if (HAS_YARD) out.push({ x: YX, y: YT + 2, w: YW, h: YB - YT - 6 });
  return out;
}
// What snow can rest on: everything the static layer draws over the backgrounds.
function snowMasks() {
  const mk = () => { const c = document.createElement("canvas"); c.width = STATIC.width; c.height = STATIC.height; return c; };
  const bg = mk(), solid = mk();
  withCtx(bg.getContext("2d"), () => {
    R(0, 0, W, H, "#0d1222");
    LANES.forEach((r, i) => drawLaneBackground(i));
    R(0, FOOT, W, H - FOOT, "#0a0e1a");
    if (HAS_YARD) drawYardSky();
  });
  withCtx(solid.getContext("2d"), () => {
    g.drawImage(STATIC, 0, 0);
      LANES.forEach((r, i) => { if (SP("station") && SP("station").animated) drawPumpHouse(4, laneTop(i), true); }); // an animated pack station is drawn each frame, not in STATIC
  });
  return { bg, solid };
}

function buildStatic() {
  const c = document.createElement("canvas"); c.width = W; c.height = H;
  withCtx(c.getContext("2d"), () => {
    R(0, 0, W, H, "#0d1222");
    if (!LANES.length) drawEmpty();
    LANES.forEach((r, i) => drawLaneBackground(i));
    LANES.forEach((r, i) => {
      drawPumpHouse(4, laneTop(i));
      drawRepoLabel(i, r);
      drawLanePipes(i, r);
      if (r.develop) { collar(xAt(r.develop.from) + 3, laneTop(i) + MAIN_DY, STEEL); for (const rel of r.releases || []) collar(xAt(rel.at) - 3, laneTop(i) + MAIN_DY, BRASS); drawAheadSign(i, r); }
      r.branches.forEach(b => drawCollars(i, r, b));
      (r.tags || []).forEach(t => drawTag(i, t));
      drawMilestoneSign(i, r);
      r.branches.forEach(b => {
        const G = geom(i, r, b);
        drawBranchLabelG(G, b, false);
        if (!b.merged && b.who && b.state !== "none") drawPlankG(G);
        if (!b.merged && b.state === "none") drawNoSessionG(G, b);
        // Name tags are drawn each frame (drawLaneTags): they walk along with their worker.
      });
    });
    R(0, FOOT, W, H - FOOT, "#0a0e1a"); R(0, FOOT, W, 1, "#26304c");
    if (TK > FOOT) R(0, TK, W, 1, "#26304c"); // portrait: the line between the yard and the events
    drawTicker(SC, TICKER_W);
    if (HAS_YARD) drawYardStatic(SC);
  });
  return c;
}

// ---------------------------------------------------------------- CI robot, lamp, bubble
// CI robot: rolls along the pipe wherever CI is running, scanning the newest sections.
function drawRobot(x, yTop, t, seed, dir) {
  const y = yTop - 1;
  R(x, y - 1, 9, 2, "#2c313b"); const wf = Math.floor((t + seed) * 8) % 2; for (let k = 0; k < 3; k++) px(x + 1 + k * 3 + wf, y, "#8b93a3");
  R(x, y - 6, 9, 5, "#1c2430"); R(x + 1, y - 6, 7, 4, "#9aa6b6"); R(x + 1, y - 6, 7, 1, "#d2dae5");
  R(x + 2, y - 5, 5, 2, "#121924");
  const e = Math.floor(t * 5 + seed * 3) % 8, ex = Math.min(4, e < 4 ? e : 7 - e); px(x + 2 + ex, y - 5, "#62f3ff"); px(x + 2 + ex, y - 4, "#2aa7c0");
  px(x + 4, y - 7, "#5a6272"); px(x + 4, y - 8, Math.floor((t + seed) * 3) % 2 ? "#ffc23d" : "#7a5a14");
  const sw = Math.floor(t * 6) % 3, bx = dir > 0 ? x + 10 + sw : x - 2 - sw;
  g.fillStyle = "rgba(98,243,255,0.55)"; g.fillRect(bx, yTop + 1, 1, 3);
  g.fillStyle = "rgba(98,243,255,0.16)"; g.fillRect(dir > 0 ? x + 9 : x - 4, y - 4, 4, 7);
}
function robotPatrol(a, z, yTop, t, seed) {
  const L = Math.max(1, z - a), d = ((t + seed) * 6) % (2 * L), fwd = d < L;
  drawRobot(Math.round(fwd ? a + d : z - (d - L)), yTop, t, seed, fwd ? 1 : -1);
}

function bubble(x, y, w, h) {
  R(x, y, w, h, "#0c0f17"); R(x + 1, y + 1, w - 2, h - 2, "#fff8dc");
  R(x + 2, y + h, 2, 1, "#0c0f17"); px(x + 2, y + h - 1, "#fff8dc"); px(x + 3, y + h - 1, "#fff8dc"); px(x + 2, y + h + 1, "#0c0f17");
}
function lamp(x, yTop, state, t) {
  R(x, yTop - 4, 1, 4, "#2b3140"); R(x - 2, yTop - 9, 5, 5, "#141822");
  let c = state === "pass" ? "#6ee07a" : "#ff5a52";
  if (state === "fail" && Math.floor(t * 3) % 2) c = "#a8362f";
  if (c !== "#a8362f") { g.fillStyle = c + "33"; g.fillRect(x - 4, yTop - 11, 9, 9); }
  R(x - 1, yTop - 8, 3, 3, c); px(x - 1, yTop - 8, shade(c, 0.6));
}
function lampXOf(G) { return Math.min(G.xt - 8, Math.max(G.xt - 20, (G.labelEnd || G.xr) + 7)); }

// ---------------------------------------------------------------- dynamic layer
function drawBranchDynamic(G, b, t, seed) {
  BWWorkers.forSession(b.worker, b.agent);
  const { xt, yb } = G, hc = b.who ? b.color : null, labelEnd = G.labelEnd || G.xr;
  if (b.ci === "pass" && b.state !== "none") {
    for (let x = G.xr + 5; x < xt - 2; x++) { if (((x - X0 + 1) % SEG + SEG) % SEG <= 1) continue; const m = ((x - t * 14 - seed * 3) % 17 + 17) % 17; if (m < 1) px(x, yb - 1, "#ffe9d6"); }
  }
  if (b.state === "working") {
    const p = (t * 0.16 + seed) % 1, x1 = xt - SEG + 1, fw = Math.floor(p * (SEG - 1));
    if (fw > 0) { pipeH(x1, x1 + fw, yb, COPPER); px(x1 + fw, yb - 1, "#fff1a8"); px(x1 + fw, yb, "#ffd75a"); }
  }
  if (b.ci === "running") { const a = Math.max(labelEnd + 6, xt - 34), z = Math.max(a + 2, xt - 20); robotPatrol(a, z, yb - 2, t, seed); }
  else if (b.ci) lamp(lampXOf(G), yb - 2, b.ci, t + seed);
  if (b.ci === "fail") {
    const xd = G.xDrip || (xt - SEG - 1), bottom = G.parentTop - 2;
    for (let k = 0; k < 2; k++) {
      const p = (t * 0.9 + k * 0.5) % 1, y = yb + 3 + p * (bottom - yb - 3);
      px(xd, y, "#7fd4ff"); if (p < 0.9) px(xd, y - 1, "#4aa8e0");
      if (p > 0.85) { px(xd - 2, bottom, "#7fd4ff"); px(xd + 2, bottom, "#7fd4ff"); }
    }
    R(xd - 3, bottom + 1, 7, 1, "#3c8fc8");
  }
  if (b.helpers && b.state === "working" && hc) {
    const a = labelEnd + 14;
    let z = b.ci === "running" ? xt - 48 : xt - SEG - 20;
    if (b.ci === "pass" || b.ci === "fail") z = Math.min(z, lampXOf(G) - 16);
    z = Math.max(z, a + 8);
    R(a - 11, yb - 4, 8, 2, COPPER[2]); R(a - 11, yb - 4, 8, 1, COPPER[1]); R(a - 10, yb - 6, 6, 2, COPPER[2]); R(a - 10, yb - 6, 6, 1, COPPER[1]);
    for (let h = 0; h < b.helpers; h++) {
      const L = Math.max(8, z - a), d = ((t + h * (L / 12) + seed) * 12) % (2 * L), fwd = d < L;
      drawMini(Math.round(fwd ? a + d : z - (d - L)), yb - 10, hc, t, h + seed, fwd, fwd ? 1 : -1);
    }
  }
  if (!hc || b.state === "none" || b.merged) return;
  const pxx = xt + 1, pyy = yb - 7;
  // On its way here (motion.js): the walker is drawn later instead, without bubble or glow.
  if (b._walking) return;
  if (b.state === "waiting") {
    if (Math.floor(t * 2) % 2 === 0) { g.fillStyle = "rgba(255,216,74,0.16)"; g.fillRect(pxx - 3, pyy - 3, 21, 17); g.fillStyle = "rgba(255,216,74,0.12)"; g.fillRect(pxx - 5, pyy - 5, 25, 21); }
    drawPet(pxx, pyy, hc, "wave", t, seed);
    if (Math.floor(t * 2.5) % 5 !== 4) { bubble(pxx + 3, pyy - 12, 9, 9); T("!", pxx + 6, pyy - 11, "#d8352a", false); }
  } else if (b.state === "thinking") {
    drawPet(pxx, pyy, hc, "think", t, seed);
    bubble(pxx + 2, pyy - 10, 13, 7);
    const nd = 1 + Math.floor(t * 2.5) % 3; for (let k = 0; k < nd; k++) R(pxx + 5 + k * 3, pyy - 7, 2, 1, "#5a6070");
  } else if (b.state === "idle") drawPet(pxx, pyy, hc, "sit", t, seed);
  else if (b.state === "asleep") drawPet(pxx, pyy, hc, "asleep", t, seed);
  else drawPet(pxx, pyy, hc, "hammer", t, seed);
}

// Smoke from the pump house chimney (bx = the house's left edge, gy = the floor line).
function drawSmoke(bx, gy, t, ph) {
  for (let k = 0; k < 3; k++) {
    const p = (t * 0.35 + k / 3 + ph) % 1, sx = bx + 23 + Math.sin(p * 5 + k) * 2, sy = gy - 34 - p * 14;
    g.fillStyle = `rgba(120,132,160,${(0.55 * (1 - p)).toFixed(2)})`; g.fillRect(Math.round(sx), Math.round(sy), p > 0.5 ? 3 : 2, p > 0.5 ? 3 : 2);
  }
}

function drawLaneDynamic(i, r, t) {
  const top = laneTop(i), ycM = top + MAIN_DY, xe = xAt(r.commits);
  for (let x = 35; x < xe - 1; x++) {
    if (x >= 60 && x <= 68) continue;
    if (x >= X0 - 1 && ((x - X0 + 1) % SEG + SEG) % SEG <= 1) continue;
    const m = ((x - t * 18 - i * 5) % 15 + 15) % 15;
    if (m < 1) px(x, ycM - 1, "#e4f6ff"); else if (m < 3) px(x, ycM - 1, "#acd7ee");
  }
  const sp = SP("station");
  if (!sp) drawSmoke(4, top + FLOOR_DY, t, i * 0.21);
  else if (sp.animated) sp.draw(4, top + FLOOR_DY - 1, t, i * 0.6); // same phase per lane as the built-in smoke
  if (r.mainCI === "running") robotPatrol(Math.max(X0, xe - 64), Math.max(X0 + 2, xe - 22), ycM - 3, t, i * 0.7);
  else if (r.mainCI) lamp(xe - 12, ycM - 3, r.mainCI, t);
  if (r.develop && r.develop.ci === "running") robotPatrol(xAt(r.develop.robot[0]), xAt(r.develop.robot[1]), top + LVL[1] - 3, t, i + 0.4);
  else if (r.develop && r.develop.ci) lamp(xAt(r.develop.to) - 12, top + LVL[1] - 3, r.develop.ci, t);
  r.branches.forEach((b, n) => {
    const G = geom(i, r, b), seed = i * 1.7 + n * 0.9;
    if (b.merged) {
      const ma = SC.mergeAnim ? null : mergeAge(r, b); // display.merge_anim "" only
      if (ma != null) drawMergeFlow(G, b, ma);
      if (b.mergingNow && SC.mergeAnim !== "none") {
        const xd = G.xt - 3, p = (t % 2.6) / 2.6;
        if (Math.floor(t * 4) % 2) collar(xd, G.parentY, ["#5a4518", "#fff6c8", "#ffe07a", "#d4a840", "#5a4518"]);
        for (let k = 0; k < 18; k++) {
          const vx = (hr(k) - 0.5) * 34, vy = -18 - hr(k + 9) * 22, tau = p * 1.5, cx = xd + vx * tau, cy = G.parentY - 6 + vy * tau + 26 * tau * tau;
          if (cy < top + FLOOR_DY) R(cx, cy, k % 3 ? 1 : 2, 1, ["#ffd84a", "#6ee07a", "#4fb3ff", "#ff7fb0", "#c27bff"][k % 5]);
        }
      }
      return;
    }
    drawBranchDynamic(G, b, t, seed);
  });
}

// ---------------------------------------------------------------- walking (motion.js)
// Routes along the pipes for walking workers, in pet-box top-left coordinates: a pet
// stands PET_DY above the pipe it walks along and is centred (PET_CX) on a riser.
// HUB_X is where workers go up and down between lanes: on the trunk, right of the
// pump house.
const PET_DY = 7, PET_CX = 7, HUB_X = 36;
const STATION_DOOR = [17, 0]; // the built-in pump house's door, from the station anchor
// The door to walk out of and back to: the scene pack's (station.door) or the built-in one.
function doorRoute(i) {
  const top = laneTop(i), sp = SP("station"), d = (sp && sp.door) || STATION_DOOR;
  const x = 4 + d[0] - PET_CX, y = top + FLOOR_DY - 1 + d[1] - 10, ty = top + MAIN_DY - PET_DY; // pet feet on row 10
  return [{ x, y }, { x, y: ty }, { x: HUB_X, y: ty }];
}
// A branch tip's spot: along the branch, down its riser, along develop and down, to the hub.
function spotOf(i, r, b, G) {
  const x = G.xt + 1, y = G.yb - PET_DY, ty = G.top + MAIN_DY - PET_DY, xr = G.xr - PET_CX, py = G.parentY - PET_DY;
  const route = [{ x, y }, { x: xr, y }, { x: xr, y: py }];
  if (b.parent === "develop" && r.develop) { const xd = xAt(r.develop.from) + 3 - PET_CX; route.push({ x: xd, y: py }, { x: xd, y: ty }); }
  route.push({ x: HUB_X, y: ty });
  return { key: r.id + "|" + b.name, x, y, route, home: doorRoute(i) };
}
const hasWorker = b => !!(b.who && b.state !== "none" && !b.merged);
// Ask motion.js who is walking (b._walking) before anything is drawn, so a walker's name
// tag can be left out where it is going.
function stepLane(i, r, t) {
  r.branches.forEach((b, n) => {
    b._walking = false;
    if (!hasWorker(b) || !window.BWMotion) return;
    const G = geom(i, r, b), sp = spotOf(i, r, b, G), seed = i * 1.7 + n * 0.9;
    const tag = (x, y) => { g.save(); g.translate(x - sp.x, y - sp.y); drawNameTagG(G, b, false, true); g.restore(); };
    b._walking = BWMotion.at(b.sid, sp, { hc: b.color, worker: b.worker, agent: b.agent, seed, tag }, t);
  });
}
function drawLaneTags(i, r) { r.branches.forEach(b => { if (!b._walking) drawNameTagG(geom(i, r, b), b); }); }

// Each odd job's pose, and how far right of its slot the worker stands.
const ODD_POSES = { snowman: ["pat", 23], birdhouse: ["hammer", 25], rocket: ["wrench", 27] };
// Odd jobs come and go through the yard's house: a worker moving between the yard and a
// lane goes in at one house and comes out of the other (motion.js, area "yard").
function stepYard(sc, t) {
  const py = YGROUND - 11;
  (sc.oddjobs || []).forEach((j, n) => {
    j._walking = false;
    if (!window.BWMotion) return;
    const x = slotX(n) + (ODD_POSES[j.kind] || ODD_POSES.birdhouse)[1], door = { x: YHOUSE_X + YARD_DOOR_X - PET_CX, y: py };
    const look = { hc: j.color, worker: j.worker, agent: j.agent, seed: n * 1.1 + 0.3 };
    j._walking = BWMotion.at(j.sid, { key: "odd|" + j.where, x, y: py, route: [{ x, y: py }, door], home: [door], area: "yard" }, look, t);
  });
}

function drawYardDynamic(sc, t) {
  for (let k = 0; k < 26; k++) {
    const x = YX + 2 + ((hr(k) * YW + Math.sin(t * 0.8 + k) * 3) % (YW - 4)), y = YT + 16 + ((hr(k + 50) * 60 + t * (6 + hr(k + 7) * 5)) % (YGROUND - YT - 16));
    px(x, y, k % 3 ? "#dfe8f3" : "#9fb0c8");
  }
  const py = YGROUND - 11, poses = ODD_POSES;
  (sc.oddjobs || []).forEach((j, n) => {
    const [pose, dx] = poses[j.kind] || poses.birdhouse, sp = SP(j.kind);
    if (sp && sp.animated) sp.draw(slotX(n), YGROUND - 1, t, n * 1.1 + 0.3);
    BWWorkers.forSession(j.worker, j.agent);
    if (!j._walking) drawPet(slotX(n) + dx, py, j.color, j.state === "asleep" ? "asleep" : pose, t, n * 1.1 + 0.3);
    if (j.kind === "rocket" && j.state !== "asleep") {
      const p = (t * 0.5) % 1;
      if (p < 0.4) for (let k = 0; k < 3; k++) { g.fillStyle = `rgba(200,210,225,${(0.6 - p).toFixed(2)})`; g.fillRect(slotX(n) + 12 + k * 3 - Math.round(p * 6) + k, YGROUND - 2 - Math.round(p * 4), 2, 2); }
    }
  });
}

let HEADER_PEOPLE_X = 100;
function pipeLogo(x, y) {
  R(x, y + 7, 7, 5, COPPER[0]); R(x + 1, y + 8, 6, 3, COPPER[2]); R(x + 1, y + 8, 6, 1, COPPER[1]);
  R(x + 3, y + 1, 5, 8, COPPER[0]); R(x + 4, y + 1, 3, 7, COPPER[2]); R(x + 4, y + 1, 1, 7, COPPER[1]); R(x + 2, y, 7, 2, STEEL[5]);
}
function drawHeader(t, sc) { HEADER_PEOPLE_X = drawHeaderBar(t, sc, { W, h: HEADER, row2: HEADER_ROW2, name: "PIPEWORKS", logo: pipeLogo, logoW: 10 }); }

// ---------------------------------------------------------------- view=states
const DEMO = { alex: "#4fb3ff", sam: "#7bdc6a", priya: "#c27bff", jo: "#ffd447", mei: "#ff7fb0" };
const STATE_CARDS = [
  { title: "Working", lines: ["building the next section", "sparks = it is using tools"], b: { who: "alex", state: "working", os: "linux" } },
  { title: "Thinking", lines: ["planning its next step"], b: { who: "mei", state: "thinking", os: "linux" } },
  { title: "Waiting for approval", lines: ["a tool needs someone's OK", "flashes until answered"], b: { who: "sam", state: "waiting", os: "windows" } },
  { title: "Your turn", lines: ["finished; waiting for its", "person's next message"], b: { who: "alex", state: "idle", os: "linux" } },
  { title: "Asleep", lines: ["chat inactive, or a remote", "session that needs re-entering"], b: { who: "jo", state: "asleep", os: "linux", remote: true } },
  { title: "No session", lines: ["nobody is on this branch", "the label says for how long"], b: { state: "none", since: "6d" } },
  { title: "Sub-agents", lines: ["helpers fetch parts while", "the session keeps building"], b: { who: "priya", state: "working", helpers: 2, os: "windows" } },
  { title: "CI running", lines: ["a robot rolls along the", "branch, testing new sections"], b: { who: "sam", state: "working", ci: "running", os: "linux" } },
  { title: "CI finished", lines: ["green lamp: passed", "red lamp and drips: failed"], ci: true },
];
function cardGeom(cx, cy, yOff) { return { xr: cx + 8, xt: cx + 70, yb: cy + (yOff || 64), parentTop: cy + 82, noRiser: true, labelEnd: cx + 6 }; }
function drawStates(t) {
  R(0, 18, W, H - 18, "#0d1222");
  STATE_CARDS.forEach((c, k) => {
    const cx = 6 + (k % 3) * 212, cy = 22 + Math.floor(k / 3) * 88, w = 204, h = 84;
    panel(cx, cy, w, h);
    T(c.title, cx + 6, cy + 4, "#f4f7fb");
    c.lines.forEach((l, j) => T(l, cx + 6, cy + 15 + j * 10, "#8d97ad"));
    if (c.ci) {
      for (const [yo, st, word] of [[52, "pass", "passed"], [70, "fail", "failed"]]) {
        const G = cardGeom(cx, cy, yo); G.xDrip = G.xt - 8;
        drawBranchPipeG(G, { n: 7, state: "done" }); drawBranchDynamic(G, { ci: st, state: "done" }, t, k);
        T(word, G.xt + 6, G.yb - 4, st === "pass" ? "#6ee07a" : "#ff6a5f");
      }
      return;
    }
    const b = Object.assign({ n: 7 }, c.b, { color: DEMO[c.b.who] }), G = cardGeom(cx, cy);
    drawBranchPipeG(G, b);
    if (b.state === "none") drawNoSessionG(G, b);
    else { drawPlankG(G); drawNameTagG(G, b, true); }
    drawBranchDynamic(G, b, t, k * 0.7);
  });
  // The bottom row: a cell for the move, as wide as the cards above it, and the key.
  const y0 = 286, h = 70;
  panel(6, y0, 204, h);
  drawMoveCell(6, y0, t);
  panel(218, y0, 416, h);
  const rx = 226, ink = "#e4e9f2", dim = "#8d97ad", line = n => y0 + 5 + n * 13;
  let x = rx + T("Where it runs:", rx, line(0), dim) + 8;
  x = osKey(x, line(0), 8);
  cloud(x, line(0) + 2); x += 11; x += T("remote", x, line(0), ink) + 8;
  plug(x, line(0) + 1); x += 16; T("asleep", x, line(0), ink);
  x = rx + T("Whose it is:", rx, line(1), dim) + 8;
  for (const [name, c] of Object.entries(DEMO)) { headIcon(x, line(1) + 1, c); x += 10; x += T(name, x, line(1), c) + 10; }
  T("helmet = person", x + 2, line(1), dim);
  const ix = rx + T("Icons:", rx, line(2), dim) + 8;
  [[[iconHammer, "working"], [iconDots, "thinking"], [iconWaiting, "waiting"], [iconMug, "your turn"]], [[iconZ, "asleep"], [iconRobot, "CI running"], [iconCone, "no session"]]].forEach((row, n) => {
    x = ix;
    for (const [icon, word] of row) { icon(x, line(2 + n)); x += 10; x += T(word, x, line(2 + n), ink) + 12; }
  });
  T("Asleep pets are dimmed: they need someone to pick them up.", rx, line(4), "#68738f");
}
// On the move (motion.js): a session that switched branch walks to its new spot, name tag
// and all. Here it goes to and fro between two branches, working a moment at each;
// the tag is raised to stand clear of the pipe.
function drawMoveCell(cx, cy, t) {
  T("On the move", cx + 6, cy + 4, "#f4f7fb");
  T("switched branch or repo:", cx + 6, cy + 15, "#8d97ad");
  T("its worker walks the pipes", cx + 6, cy + 25, "#8d97ad");
  const yb = cy + 52, x1 = cx + 8, x2 = cx + 196, a = x1 + 4, z = x2 - 72;
  drawBranchPipeG({ xr: x1, xt: x2, yb, parentTop: yb + 18, noRiser: true }, { n: 20, state: "thinking" });
  T("fix/login", x1, yb + 7, "#9aa3b8");
  { const s = "feat/search"; T(s, x2 - textW(s), yb + 7, "#9aa3b8"); }
  if (window.BWMotion) BWMotion.demo("pipes", { a, z, y: yb - PET_DY, speed: 30, hc: DEMO.mei, tag: (x, y) => drawNameTagG({ xt: x - 1, yb: y + PET_DY - 6 }, { who: "mei", color: DEMO.mei, os: "macos" }, false, true) }, t);
}

// ---------------------------------------------------------------- view=guide
// Numbered key over the live scene. Each item points at the first thing of its kind;
// items with nothing to point at are left out.
function findB(pred) {
  for (let i = 0; i < LANES.length; i++) for (const b of LANES[i].branches) if (pred(b, LANES[i])) return Object.assign(geom(i, LANES[i], b), { b, i, r: LANES[i] });
  return null;
}
function drawGuide() {
  if (!LANES.length) return;
  const L = i => laneTop(i), items = [];
  const add = (x, y, text) => { if (x != null && isFinite(x)) items.push([items.length + 1, Math.round(x), Math.round(y), text]); };
  add(30, L(0) + 22, "pump house = a repo");
  add(70, L(0) + 37, "steel pipe = main or master");
  if (LANES[0].commits > 11) add(xAt(10) - 5, L(0) + 57, "flange = one commit");
  let f;
  if ((f = findB(b => !b.merged && b.level === 2) || findB(b => !b.merged))) add(f.xr + 30, f.yb - 4, "copper pipe = a branch");
  if ((f = findB(b => b.merged && b.style === "merge"))) add(f.xt - 8, f.top + 57, "brass collar = merged");
  if ((f = findB(b => b.merged && b.style === "squash"))) add(f.xt - 8, f.top + 57, "copper band = squash-merged");
  if ((f = findB(b => b.merged && b.style === "rebase"))) add(f.xt - 8, f.top + 57, "copper flanges = rebased");
  { const i = LANES.findIndex(r => r.tags && r.tags.length); if (i >= 0) { const tg = LANES[i].tags[0]; add(xAt(tg.at) + 9 + textW(tg.label) + 3, L(i) + 57, "flag = release tag"); } }
  if ((f = findB(b => b.who && !b.merged))) add(f.xt + 3, f.yb - 19, "pet at a tip = a session");
  if (SC.stats.people.length) add(HEADER_PEOPLE_X - 11, PORT ? 20 : 4, "helmet colour = whose");
  if ((f = findB(b => b.who && osMarkW(b.os) && b._chipX))) add(f.b._chipX, f.yb - 18, osGuide());
  if ((f = findB(b => b.remote && b._cloudX))) add(f.b._cloudX + 10, f.yb - 6, "cloud = remote session");
  if ((f = findB(b => b.helpers && b.state === "working"))) add((f.b._labelEnd || f.xr) + 18, f.yb + 5, "small helpers = sub-agents");
  if ((f = findB(b => !b.merged && b.ci === "running"))) add(f.xt - 30, f.yb - 21, "robot = CI running here");
  if ((f = findB(b => !b.merged && (b.ci === "pass" || b.ci === "fail") && b.state !== "none"))) add(lampXOf(f) - 14, f.yb - 19, "lamp = CI passed / failed");
  if ((f = findB(b => b.state === "waiting"))) add(f.xt + 15, f.yb - 19, "! = waiting for approval");
  if ((f = findB(b => b.state === "idle" && b._line2End))) add(f.b._line2End + 3, f.yb + 3, "mug = your turn");
  if ((f = findB(b => b.state === "asleep" && b._line2End))) add(f.b._line2End + 3, f.yb + 3, "dim pet, z z, plug = asleep");
  if ((f = findB(b => !b.merged && b.state === "none"))) add(f.xt + 9, f.yb - 16, "cone = no session");
  if ((f = findB(b => b.mergingNow))) add(f.xt + 4, f.yb + 2, "confetti = merged just now");
  for (const [n, x, y] of items) badge(n, x, y);
  panel(2, FOOT + 1, W - 4, H - FOOT - 2);
  const rows = Math.max(1, Math.floor((H - FOOT - 8) / 10));
  items.forEach(([n, , , text], k) => {
    const col = Math.floor(k / rows), row = k % rows, x = 8 + col * 212, y = FOOT + 5 + row * 10;
    T(String(n), x, y, "#ffd84a"); T(text, x + 15, y, "#d6dceb");
  });
}

// ---------------------------------------------------------------- public
// Where the branches in scene.gone were drawn in the scene being replaced (demolish.js).
function goneBoxes(gone) {
  const out = { rects: [], tipX: -Infinity };
  LANES.forEach((r, i) => (r.branches || []).forEach(b => {
    if (b.merged || !gone.some(g => g.repo === r.id && g.name === b.name)) return;
    const G = geom(i, r, b), py = G.parentY;
    out.rects.push({ x: G.xr - 4, y: G.yb - 13, w: Math.max(0, G.xt - G.xr) + 150, h: 22 }); // the pipe, its label, the cone and the note
    out.rects.push({ x: G.xr - 4, y: G.yb + 6, w: 16, h: Math.max(0, py - G.yb - 2) }); // the riser down to where it forked
    out.tipX = Math.max(out.tipX, G.xt);
  }));
  return out.rects.length ? out : null;
}
function setScene(sc) {
  const prev = STATIC, boxes = prev && sc.deleteAnim !== "none" && sc.gone && sc.gone.length && window.BWDemolish ? goneBoxes(sc.gone) : null;
  setGap(sc);
  SC = sc;
  // Branches being deleted are left out where they were; the others keep their places
  // (app.js holds back the new layout until the pieces have landed).
  const out = (r, b) => sc.gone && sc.gone.some(g => g.repo === r.id && g.name === b.name);
  LANES = (sc.lanes || []).map(r => sc.gone && sc.gone.length && (r.branches || []).some(b => out(r, b)) ? Object.assign({}, r, { branches: r.branches.filter(b => !out(r, b)) }) : r);
  HAS_YARD = !!(sc.oddjobs && sc.oddjobs.length);
  TICKER_W = HAS_YARD && !PORT ? YX - 6 : W - 8;
  FOOT = footFor(sc);
  YT = FOOT; YB = PORT ? Math.min(H, FOOT + YARD_H) : H; YGROUND = YB - 26; TK = PORT && HAS_YARD ? YB : FOOT;
  STATIC = buildStatic();
  if (boxes) BWDemolish.start(prev, STATIC, boxes.rects, { fade: sc.deleteAnim === "fade", tipX: boxes.tipX, scale: 1 });
}
function render(ctx, t, overlay) {
  g = ctx;
  if (VIEW === "states") { R(0, 0, W, H, "#0d1222"); drawStates(t); drawHeader(t, { title: "pet states · what each session looks like" }); return; }
  if (!STATIC) { R(0, 0, W, H, "#0d1222"); drawHeader(t, { title: " " }); drawMessage(W, H, HEADER, overlay.waiting || ["Connecting..."]); drawOfflineChip(W, 20, overlay.offline); return; }
  g.drawImage(STATIC, 0, 0);
  if (window.BWMotion) BWMotion.begin("pipes", SC, W, H);
  LANES.forEach((r, i) => stepLane(i, r, t));
  if (HAS_YARD) stepYard(SC, t);
  LANES.forEach((r, i) => drawLaneTags(i, r));
  LANES.forEach((r, i) => drawLaneDynamic(i, r, t));
  if (HAS_YARD) drawYardDynamic(SC, t);
  if (window.BWMotion) BWMotion.end(t); // walkers, with their name tags; sessions that ended walk back to their station
  if (window.BWDemolish) BWDemolish.draw(g); // a deleted branch falling apart
  if (window.BWSnow && snowOn()) { // settling snow (snow.js), in front of everything in the lanes and the yard
    if (snowFor !== STATIC) { const m = snowMasks(); BWSnow.setScene(m.solid, m.bg, snowRegions(), 1); snowFor = STATIC; }
    BWSnow.step(t); BWSnow.draw(g);
  }
  if (SC.events && SC.events.length && Math.floor(t * 2) % 2 === 0) { g.fillStyle = "rgba(255,216,74,0.10)"; g.fillRect(4, TK + 16, TICKER_W - 6, 10); }
  if (SC.evening) {
    g.fillStyle = "rgba(4,6,22,0.30)"; g.fillRect(0, HEADER, W, FOOT - HEADER);
    if (!SP("station")) LANES.forEach((r, i) => { const by = laneTop(i) + FLOOR_DY - 22; R(9, by + 6, 6, 5, "#ffcf6e"); R(11, by + 6, 1, 5, "#d9a24a"); R(9, by + 8, 6, 1, "#d9a24a"); });
  }
  drawHeader(t, SC);
  if (VIEW === "guide") drawGuide();
  drawOfflineChip(W, 20, overlay.offline);
}
// The built-in props, drawn at their pack anchors, for tools/export-pack (the template pack).
const builtin = {
  station: (ax, ay, t) => { drawPumpHouseBuiltin(ax, ay + 1); if (t != null) drawSmoke(ax, ay + 1, t, 0); },
  snowman: (ax, ay) => drawOddProp("snowman", ax, ay + 1),
  birdhouse: (ax, ay) => drawOddProp("birdhouse", ax, ay + 1),
  rocket: (ax, ay) => drawOddProp("rocket", ax, ay + 1),
  ground: () => { const l = LANES; LANES = []; drawLaneBackground(0); LANES = l; }, // lane 0 at y = HEADER
  groundRect: [96, HEADER, 192, FLOOR_DY], // the wall above the floor; repeats both ways (stripes every 32 and 48 px)
  edgeRect: [96, HEADER + FLOOR_DY, 192, LANE_H - FLOOR_DY], // the floor strip along the lane's bottom
};
// What a W x H canvas holds, for the adapter (opts.slots, opts.pageUnits): one more slot
// per SEG px of width, one more lane unit per LANE_H px of height.
// Portrait counts slots from the landscape width, so its 360 px hold 21 of them.
// tip: px a slot, the room for a worker and its name tag right of the last slot, and how
// much further right than 22 px (the adapter's tagSlots) the tag starts.
const layoutFor = (w, h) => {
  const slots = 56 + Math.floor((w - WL) / SEG);
  return { slots, pageUnits: PAGE_U0 + (h - H0) / LANE_H, tip: { step: SEG, room: w - 2 - xAt(slots), dx: NAME_DX - 22 } };
};
// For the scroll layout (app.js): the header band's height, where the footer starts for a
// scene, and the usual footer height on the style's own canvas.
return { W, H, W0, H0, portrait: PORT, scale: 3, layoutFor, header: HEADER, footFor, foot0: H0 - Math.round(HEADER + PAGE_U0 * LANE_H), setScene, render, builtin };
};
