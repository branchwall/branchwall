"use strict";
// Railway style. Drawn on a 960x540 pixel canvas (2x on a 1080p TV), so there is room for trains;
// zoomed out (app.js), on a bigger canvas (W x H) at a smaller scale, with more slots and lanes.
// Portrait (o.portrait, a TV on its side): a 540x960 canvas, the same art at the same scale,
// so lanes are shorter and more of them stack up; the footer puts the recent events above
// the odd-jobs yard instead of beside it.
// Seen from above at a slant: tracks run left to right, branch lines curve off upwards.
// The scene comes from adapter.js.
window.RENDERERS = window.RENDERERS || {};
RENDERERS.rail = function (cw, ch, o) {
const PORT = !!(o && o.portrait), WL = 960, HL = 540; // WL x HL: the landscape canvas the slot grid is counted from
const W0 = PORT ? HL : WL, H0 = PORT ? WL : HL, W = cw || W0, H = ch || H0;
let SC = { lanes: [], events: [], oddjobs: [], stats: { people: [], st: {} } };
let LANES = [], HAS_YARD = false, TICKER_W = W - 12, FOOT = 0, STATIC = null;

const HEADER = PORT ? 44 : 28, HEADER_ROW2 = PORT ? 16 : 0, LANE_H = 100, X0 = 150, SEG = 12;
// Lanes a page holds on the style's own canvas: 4 and a bit in landscape, 7 and a bit in
// portrait (what is left is the footer: 100 px, or 220 for the events above the yard).
const PAGE_U0 = PORT ? 7.12 : 4.12, YARD_H = 100;
const LVL = { 1: 58, 2: 32 }, MAIN_Y = 82, NAME_DX = 31;
const ROW_STEP0 = 26, VSTEP = 5; // VSTEP: one display.row_gap step, in px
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

// ---------------------------------------------------------------- palette
const GRASS = ["#1a2f24", "#1c3327"];
const RAIL = ["#e9eff6", "#7f8996"];
const P_MAIN = { b: "#4a4844", bs: "#5f5b55", bd: "#2f2d29", s: ["#8e9198", "#c2c5cc", "#5f6168"], r: RAIL };
const P_BRANCH = { b: "#45413b", bs: "#5a554d", bd: "#2c2925", s: ["#6e4a2e", "#946642", "#47301d"], r: RAIL };
const P_DEV = { b: "#2d4843", bs: "#3e605a", bd: "#1f332e", s: ["#2f7a68", "#5fbfa2", "#1d4b40"], r: RAIL };
const LOCAL_S = ["#7fc4e6", "#d4f1ff", "#3f86ab"]; // sleepers only on someone's computer (common.js LOCAL_*)
const P_LOCAL = { b: "#2f4450", bs: "#41606e", bd: "#1f2e36", s: LOCAL_S, r: RAIL };
const P_RUST = { b: "#3a3833", bs: "#4a463e", bd: "#2b2925", s: ["#54402f", "#6b5340", "#3b2d22"], r: ["#a77c5d", "#5e3f2c"] };
const WOOD = ["#b8692e", "#e08e4a", "#6e3a16"], NEWWOOD = ["#b98a50", "#e2b878", "#7a5a30"];
const WELD = ["#fff4c8", "#d9b45a"];
const BRASS = "#e8c15a";

// ---------------------------------------------------------------- track pieces
function railsH(x1, x2, yc, r) { R(x1, yc - 3, x2 - x1, 1, r[0]); R(x1, yc - 2, x2 - x1, 1, r[1]); R(x1, yc + 2, x2 - x1, 1, r[0]); R(x1, yc + 3, x2 - x1, 1, r[1]); }
function joint(x, yc) { R(x - 1, yc - 4, 3, 3, "#262a33"); R(x - 1, yc + 1, 3, 3, "#262a33"); px(x, yc - 3, "#b9c3d0"); px(x, yc + 2, "#b9c3d0"); }
function bedH(s) {
  const { x1, x2, y, P } = s;
  R(x1, y - 6, x2 - x1, 13, P.b); R(x1, y - 6, x2 - x1, 1, P.bs); R(x1, y + 6, x2 - x1, 1, P.bd);
  for (let x = x1; x < x2; x += 2) { const v = (x * 37 + y * 11) % 13; if (v < 4) px(x, y - 5 + v * 3, P.bs); else if (v > 10) px(x, y - 4 + (v - 10) * 3, P.bd); }
  for (let x = x1 + 1; x < x2 - 1; x += 4) {
    const k = Math.ceil((x - X0) / SEG); let sp = P.s;
    if (s.rebased && s.rebased.has(k)) sp = WOOD;
    if (s.squashed && s.squashed.has(k)) sp = NEWWOOD;
    if (s.local && s.local.has(k)) sp = LOCAL_S;
    R(x, y - 5, 2, 11, sp[0]); px(x, y - 5, sp[1]); px(x + 1, y + 5, sp[2]);
  }
}
function bedD(s) {
  const { x1, y1, x2, y2, P } = s, n = x2 - x1, sg = Math.sign(y2 - y1);
  for (let t = 0; t <= n; t++) { const x = x1 + t, y = y1 + sg * t; R(x, y - 6, 1, 13, P.b); px(x, y - 6, P.bs); px(x, y + 6, P.bd); }
  for (let t = 2; t < n - 1; t += 4) { const x = x1 + t, y = y1 + sg * t; R(x, y - 5, 2, 11, P.s[0]); px(x, y - 5, P.s[1]); }
}
function railsD(s) {
  const { x1, y1, x2, y2, P } = s, n = x2 - x1, sg = Math.sign(y2 - y1);
  for (let t = 0; t <= n; t++) { const x = x1 + t, y = y1 + sg * t; px(x, y - 3, P.r[0]); px(x, y - 2, P.r[1]); px(x, y + 2, P.r[0]); px(x, y + 3, P.r[1]); }
}
// A lifted branch line (after squash or rebase): bare ground with a dotted edge.
function scarH(x1, x2, yc) { R(x1, yc - 5, x2 - x1, 11, "#152419"); for (let x = x1; x < x2; x += 3) { px(x, yc - 6, "#4b6a52"); px(x + 1, yc + 6, "#4b6a52"); } }
function scarD(xa, ya, xb, yb) { const n = xb - xa, s = Math.sign(yb - ya); for (let t = 0; t <= n; t++) { const x = xa + t, y = ya + s * t; R(x, y - 5, 1, 11, "#152419"); if (t % 3 === 0) { px(x, y - 6, "#4b6a52"); px(x, y + 6, "#4b6a52"); } } }
function bedSeg(s) { if (s.k === "h") bedH(s); else if (s.k === "d") bedD(s); else if (s.k === "scar") { scarD(s.G.xr, s.G.py, s.G.xh, s.G.yb); scarH(s.G.xh, s.G.xt - s.G.rise, s.G.yb); scarD(s.G.xt - s.G.rise, s.G.yb, s.G.xt, s.G.py); } }
function railSeg(s) {
  if (s.k === "d") { railsD(s); return; }
  if (s.k !== "h") return;
  const xe = s.railEnd != null ? s.railEnd : s.x2;
  railsH(s.x1, xe, s.y, s.P.r);
  const J = [];
  if (s.main) for (let k = 1; k < s.commits; k++) J.push(xAt(k));
  else if (s.b && s.b.n) for (let j = 1; j < s.b.n; j++) J.push(Math.round(s.x1 + j * (s.x2 - s.x1) / s.b.n));
  else if (s.card) for (let x = s.x1 + SEG; x < s.x2; x += SEG) J.push(x);
  else if (s.b) for (let k = s.b.from + 1; k < s.b.to; k++) J.push(xAt(k));
  if (s.dev) for (let k = s.from + 1; k < s.to; k++) J.push(xAt(k));
  for (const x of J) if (x > s.x1 + 3 && x < xe - 3) joint(x, s.y);
}
// Junction plates: steel where a line leaves, brass where a branch was merged back.
function plate(x, yc, brass) {
  const c = brass ? BRASS : "#9aa3b2", d = brass ? "#7a5a14" : "#3e4450";
  R(x - 4, yc - 2, 9, 5, d); R(x - 3, yc - 1, 7, 3, c); R(x - 3, yc - 1, 7, 1, brass ? "#fff1b0" : "#d2d8e2");
}
function weld(x1, x2, yc) {
  railsH(x1, x2, yc, WELD);
  for (const x of [x1, x2 - 1]) { px(x, yc - 4, "#ffd75a"); px(x, yc + 4, "#ffd75a"); }
}
function bufferStop(x, yc) { R(x, yc - 4, 2, 9, "#3a3530"); R(x + 2, yc - 6, 3, 13, "#d23a2a"); R(x + 2, yc - 2, 3, 2, "#f4f4f4"); R(x + 2, yc + 2, 3, 1, "#f4f4f4"); R(x + 5, yc - 5, 2, 11, "#221f1c"); }
function weeds(x1, x2, yc, seed) {
  for (let x = x1 + 3; x < x2 - 2; x += 6) {
    const h = 2 + Math.floor(hr(x + seed) * 4), yy = yc - 3 + Math.floor(hr(x * 3 + seed) * 8);
    R(x, yy - h, 1, h, "#4f8a3a"); px(x - 1, yy - h + 1, "#6aa84c"); px(x + 1, yy - h + 2, "#3d6e2c");
  }
}
function barrier(x, yc) { R(x, yc - 8, 1, 12, "#d8d8d8"); R(x + 9, yc - 8, 1, 12, "#d8d8d8"); for (let k = 0; k < 10; k++) R(x + k, yc - 10, 1, 3, (k >> 1) % 2 ? "#f4f4f4" : "#e0473a"); }

// ---------------------------------------------------------------- lane geometry
function geom(i, r, b) {
  const top = laneTop(i), yb = top + lvl(b.level), py = b.parent === "develop" ? top + LVL[1] : top + MAIN_Y;
  const rise = py - yb, xr = xAt(b.from), xh = xr + rise, xt = xAt(b.to);
  return { top, yb, py, rise, xr, xh, xt, labelEnd: b._labelEnd };
}
function rebasedSets(r) {
  const trunk = new Set(), dev = new Set();
  for (const b of r.branches) if (b.merged && b.style === "rebase") { const n = b.n || (b.to - b.from), s = b.parent === "develop" ? dev : trunk; for (let k = b.to - n + 1; k <= b.to; k++) s.add(k); }
  return { trunk, dev };
}
function squashSets(r) {
  const trunk = new Set(), dev = new Set();
  for (const b of r.branches) if (b.merged && b.style === "squash") (b.parent === "develop" ? dev : trunk).add(b.to);
  return { trunk, dev };
}
// The lane's lines come from the scene engine (lines.js), laid out along and across the
// trunk; this is Branch Line's kit for them: beds and rails, diagonal where a line climbs
// (slant), scarred ground where a branch was lifted by a squash or rebase.
const lineGeo = () => ({ at: xAt, trunkFrom: 8, row: l => MAIN_Y - lvl(l), dev: MAIN_Y - LVL[1], slant: true, after: "keep" });
const lanePieces = r => BWLines.pieces(r, lineGeo()).sort((a, b) => a.seq - b.seq); // in the order they were laid out
function laneSegs(i, r) {
  const top = laneTop(i), F = BWLines.frame("right", 0, top + MAIN_Y), y = c => F.pt(0, c)[1];
  const segs = [], rb = rebasedSets(r), sq = squashSets(r), scarred = new Set();
  for (const p of lanePieces(r)) {
    if (p.kind !== "straight" && p.kind !== "riser") continue;
    if (p.line === "trunk") { segs.push({ k: "h", x1: p.a1, x2: p.a2, y: y(0), P: P_MAIN, main: true, commits: r.commits, layer: 3, rebased: rb.trunk, squashed: sq.trunk }); continue; }
    if (p.line === "develop" || p.line === "release") {
      const d = r.develop;
      if (p.kind === "riser") segs.push({ k: "d", x1: p.a1, y1: y(p.c1), x2: p.a2, y2: y(p.c2), P: P_DEV, layer: 2 });
      else segs.push({ k: "h", x1: p.a1, x2: p.a2, y: y(p.c1), P: P_DEV, layer: 2, dev: true, from: d.from + 2, to: d.to, rebased: rb.dev, squashed: sq.dev });
      continue;
    }
    const b = p.b;
    if (p.state === "lifted") { if (!scarred.has(b)) { scarred.add(b); segs.push({ k: "scar", G: geom(i, r, b), layer: -1 }); } continue; }
    // Pale blue: a branch only on someone's computer, or the sleepers of commits not pushed yet.
    const P = !b.merged && b.local ? P_LOCAL : b.state === "none" ? P_RUST : P_BRANCH, layer = b.level === 1 ? 1 : -0.01 * (b.level - 2); // higher rows further back
    if (p.kind === "riser") { segs.push({ k: "d", x1: p.a1, y1: y(p.c1), x2: p.a2, y2: y(p.c2), P, layer }); continue; }
    const working = b.who && !b.merged && b.state === "working";
    let local = null;
    if (!b.merged && !b.local && b.unpushed > 0) { local = new Set(); for (let k = Math.max(b.from + 1, b.to - b.unpushed + 1); k <= b.to; k++) local.add(k); }
    segs.push({ k: "h", x1: p.a1, x2: p.a2, y: y(p.c1), P, layer, b, railEnd: working ? xAt(b.to) - SEG : null, local });
  }
  return segs;
}
// Junction plates from the same layout: steel where a line forks off, brass where a branch
// (or a release from develop) joins back by a merge.
function lanePlates(i, r) {
  const F = BWLines.frame("right", 0, laneTop(i) + MAIN_Y);
  for (const p of lanePieces(r)) {
    if (p.kind !== "fork" && p.kind !== "join") continue;
    if (p.state === "lifted") continue;
    if (p.kind === "join" && p.line === "branch" && (p.b.style || "merge") !== "merge") continue;
    const [x, y] = F.pt(p.a, p.c);
    plate(x, y, p.kind === "join");
  }
}

// ---------------------------------------------------------------- static scene
// Scene packs (scene-packs.js): a pack prop for this style, or null for the built-in drawing.
const SP = name => (window.BWScene ? BWScene.prop("rail", name) : null);

function drawLaneBackground(i) {
  const top = laneTop(i), y0 = laneStart(i), h = laneH(i), gc = GRASS[i % 2];
  const gp = SP("ground"), ep = SP("edge");
  if (gp) { gp.tile(0, y0, W, h); if (ep) ep.tile(0, y0 + h - ep.h, W, ep.h); return; }
  if (ep) { drawLaneBackgroundBuiltin(i, top, y0, h, gc); ep.tile(0, y0 + h - ep.h, W, ep.h); return; }
  drawLaneBackgroundBuiltin(i, top, y0, h, gc);
}
function drawLaneBackgroundBuiltin(i, top, y0, h, gc) {
  R(0, y0, W, h, gc);
  for (let n = 0; n < 220 * h / LANE_H * (W / W0); n++) { const x = Math.floor(hr(n + i * 300) * W), y = y0 + Math.floor(hr(n * 7 + i * 31) * (h - 6)); px(x, y, n % 3 ? shade(gc, 0.12) : shade(gc, -0.25)); }
  R(0, top + 97, W, 1, "#3c4a3c");
  for (let x = 4; x < W; x += 24) { R(x, top + 94, 2, 6, "#5a4a36"); px(x, top + 94, "#7a6650"); }
  R(0, top + 99, W, 1, "#0e1812");
}

// Pack anchor: (10, top + 76), the left end of the building's wall on its base line (the bottom row).
// An animated pack station is drawn every frame instead (drawLaneDyn); empty = draw frame 0 anyway.
function drawDepot(top, empty) {
  const sp = SP("station");
  if (sp) { if (!sp.animated || empty) sp.draw(10, top + 76, 0, 0); return; }
  drawDepotBuiltin(10, top + 76);
}
function drawDepotBuiltin(ax, ay) {
  const x = ax, y = ay - 35, w = 96, h = 35;
  R(x, y, w, h, "#7a3e34");
  for (let r = 2; r < h; r += 3) for (let c = ((r / 3) % 2) * 3; c < w; c += 6) R(x + c, y + r, 4, 1, "#6a352c");
  R(x + w - 1, y, 1, h, "#5a2c24");
  for (let k = 0; k < 6; k++) R(x - 3 + k, y - 1 - k, w + 6 - 2 * k, 1, k % 2 ? "#3c4252" : "#4a5266");
  for (const wx of [x + 7, x + 23, x + 63, x + 79]) { R(wx, y + 9, 10, 13, "#2a1c18"); R(wx + 1, y + 10, 8, 12, "#ffcf6e"); R(wx + 5, y + 10, 1, 12, "#d9a24a"); R(wx + 1, y + 15, 8, 1, "#d9a24a"); R(wx + 1, y + 10, 8, 1, "#fff0c0"); }
  R(x + 41, y + 13, 14, 22, "#2a1c18"); R(x + 42, y + 14, 12, 21, "#5a3a2a"); R(x + 47, y + 14, 1, 21, "#3e281c"); px(x + 45, y + 25, BRASS); px(x + 50, y + 25, BRASS);
  circle(x + 48, y + 5, 3, "#2a1c18"); circle(x + 48, y + 5, 2, "#f0e6c8"); px(x + 48, y + 4, "#222"); px(x + 49, y + 5, "#222");
  R(x - 2, y + h, w + 4, 1, "#2a2420");
}

function drawRepoTitle(i, r) {
  const top = laneStart(i), nick = r.nick;
  T2(fitText(nick || r.name, 110), 8, top + 4, "#f4f7fb");
  let x = 8;
  if (nick) x += T(fitText(r.name, 180), x, top + 25, "#7b86a2") + 8;
  x += T(r.live + " live" + (r.hidden ? ", " + r.hidden + " not shown" : ""), x, top + 25, "#8d97ad");
  const wip = r.markers && r.markers.wip; // markers.js: more open PRs than display.markers.wip_limit
  // Only where it stays clear of the rows above the first (their curves and labels).
  if (wip) {
    const clear = Math.min(W - 4, ...r.branches.filter(b => b.level >= 2).map(b => { const G = geom(i, r, b); return G.xh - 4; }));
    if (x + 8 + BWMarkers.wipW(wip) <= clear) BWMarkers.drawWip(wip, x + 8, top + 25);
  }
}

function stationGeom(i, tg) { const label = tg.release ? tg.label : "⚑ " + tg.label, pw = textW(label) + 12 + (tg.release ? 9 : 0), x2 = xAt(tg.at) + 8; return { label, x1: x2 - pw, x2, pw, y: laneTop(i) + 89 }; }
function drawStation(i, tg) {
  const s = stationGeom(i, tg);
  if (tg.release) { drawReleaseStation(s, tg); return; }
  R(s.x1, s.y, s.pw, 11, "#8f897c"); R(s.x1, s.y, s.pw, 1, BRASS); R(s.x1, s.y + 1, s.pw, 1, "#b9b2a3"); R(s.x1, s.y + 10, s.pw, 1, "#5f5a50");
  R(s.x1, s.y, 1, 11, "#6f695d"); R(s.x2 - 1, s.y, 1, 11, "#6f695d");
  T(s.label, s.x1 + 6, s.y + 2, "#2a2010");
}
// Markers (markers.js): a tag with a published release gets a proper station: the
// platform in cream with a red canopy edge and a little station lamp (pre-release: a
// teal canopy and a dark lamp).
function drawReleaseStation(s, tg) {
  const canopy = tg.pre ? "#2f7262" : "#b8322a", hi = tg.pre ? "#5fbfa2" : "#e0675c";
  R(s.x1, s.y, s.pw, 11, "#d8cfb8"); R(s.x1, s.y + 10, s.pw, 1, "#7a6f58");
  R(s.x1, s.y, 1, 11, "#8f8470"); R(s.x2 - 1, s.y, 1, 11, "#8f8470");
  for (let x = s.x1; x < s.x2; x += 4) { R(x, s.y, 2, 2, canopy); R(x + 2, s.y, 2, 2, hi); }
  const lx = s.x1 + 5;
  R(lx, s.y + 3, 1, 7, "#3a3530"); R(lx - 1, s.y + 2, 3, 2, tg.pre ? "#4a5266" : "#ffcf6e");
  T(s.label, s.x1 + 10, s.y + 2, tg.pre ? "#1d4b40" : "#5a1e14");
}
// The lane's milestone (markers.js): a signboard on the platform strip at the far
// (future) end of the line, right of the stations: pennant, title, progress, "6/10", due.
function drawMilestoneSign(i, r) {
  const m = r.markers && r.markers.milestone; if (!m) return;
  const right = W - 16;
  let left = X0;
  for (const tg of r.tags || []) left = Math.max(left, stationGeom(i, tg).x2 + 8);
  const f = BWMarkers.milestoneFit(m, right - left); if (!f) return;
  const x = right - f.w, y = laneTop(i) + 89;
  R(x + 4, y + 11, 1, 2, "#5a4a36"); R(x + f.w - 5, y + 11, 1, 2, "#5a4a36");
  BWMarkers.drawMilestone(m, f, x, y, { plate: "#2a2216", edge: "#7a5a30", ink: "#f0e6c8", dim: "#c8b890" }, 11);
}

function drawStakes(i, r) {
  const top = laneTop(i), yM = top + MAIN_Y, xe = xAt(r.commits);
  for (let x = xe + 6; x < W - 14; x += 3) px(x, yM, "#55705a");
  for (let x = xe + 12; x < W - 14; x += 24) { R(x, yM - 4, 1, 6, "#9a7a50"); px(x, yM - 5, "#ff8a2a"); px(x + 1, yM - 5, "#ff8a2a"); }
  for (let k = 0; k < 4; k++) { px(W - 13 + k, yM - 3 + k, "#6f8a72"); px(W - 13 + k, yM + 3 - k, "#6f8a72"); }
}

function drawAheadSign(i, r) {
  if (!r.develop.ahead && !r.develop.aheadLong) return; // display.ahead_text "none"
  const top = laneTop(i), yM = top + MAIN_Y, yd = top + LVL[1], xm = xAt(r.commits) + 4, xdv = xAt(r.develop.to), c = "#4fa58b";
  if (xdv - xm < 24) return;
  R(xm + 2, yM, xdv - xm - 2, 1, c); R(xdv, yd + 8, 1, yM - yd - 7, c); R(xm + 2, yM - 2, 1, 5, c);
  px(xm + 3, yM - 1, c); px(xm + 3, yM + 1, c); px(xdv - 1, yM - 1, c); px(xdv - 1, yM + 1, c);
  const room = xdv - xm - 16;
  let s = r.develop.aheadLong && textW(r.develop.aheadLong) + 12 <= room ? r.develop.aheadLong : r.develop.ahead;
  s = fitText(s, room - 12);
  const w = textW(s) + 12, sx = Math.round((xm + xdv) / 2 - w / 2);
  R(sx + 6, yM + 6, 1, 5, "#5a4a36"); R(sx + w - 7, yM + 6, 1, 5, "#5a4a36");
  R(sx - 1, yM - 8, w + 2, 15, "#0a221d"); R(sx, yM - 7, w, 13, "#11352d"); R(sx, yM - 7, w, 1, "#2f7262");
  T(s, sx + 6, yM - 4, "#b5f3dd");
}

function drawBranchLabel(G, b, mergedWord) {
  let x = G.xh + 4; const y = G.yb - 19, name = b.label || b.name || "";
  if (b.merged) {
    const st = b.style || "merge";
    const suffix = b.mergingNow ? "✓ merged" : st === "squash" ? "✓ squashed" : st === "rebase" ? "✓ rebased" : (mergedWord ? "✓ merged" : "✓");
    x += T(fitText(name, W - 2 - x - 5 - textW(suffix)), x, y, b.mergingNow ? "#d6dceb" : "#7c879f") + 5; // up to the lane's end
    T(suffix, x, y, b.mergingNow ? "#6ee07a" : "#5fa070"); return;
  }
  // Markers (markers.js) follow the name and its chip; they stop short of the CI signal.
  const hasMarks = !!(b.marks && b.marks.length), marksTo = G.xt - (b.ci ? 18 : 0);
  const chipW = localText(b) ? textW(localText(b)) + 9 : 0;
  if (SC && SC.labelEnd) { // display.branch_label "end": the name is drawn right of the tip
    const fit = BWMarkers.fitBranch(b.marks, 0, 0, marksTo - x + BWMarkers.GAP, { chip: chipW }), cw = fit.chip ? localChip(x, y + 1, b) : 0;
    b._labelEnd = hasMarks ? BWMarkers.drawMarks(fit.marks, cw ? x + cw + 1 : x - BWMarkers.GAP, y + 1, Infinity) : x;
    return;
  }
  // An open branch's label stops at its tip, where the worker and name tag stand. The name
  // keeps at least 50 px unless problem markers need them (the order: BWMarkers.fitBranch).
  const fit = BWMarkers.fitBranch(b.marks, textW(name), 50, hasMarks ? marksTo - x - 1 : G.xt - x + 4, { chip: chipW });
  x += T(BWMarkers.fitName(name, fit.nameMax), x, y, b.state === "none" ? "#a3acc0" : "#f0f3f8");
  if (fit.chip) x += 4 + localChip(x + 4, y + 1, b);
  if (hasMarks) x = BWMarkers.drawMarks(fit.marks, x + 1, y + 1, Infinity);
  b._labelEnd = x;
}
// Name, OS and remote marker beside the pet; a second line for "asleep" / "your turn".
// walking: the first line only, for a worker on its way (motion.js moves it along).
function drawNameTag(G, b, short, walking) {
  if (!b.who || b.merged || b.state === "none") return;
  const x0 = G.xt + NAME_DX, y = G.yb - 9;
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
  let x2 = x0; const y2 = G.yb + 3;
  if (b.state === "asleep") x2 = plug(x2, y2 + 2) + 3;
  x2 += T(short || !b.since ? st : st + " " + b.since, x2, y2, "#97a1b7");
  b._line2End = x2;
}
// Right of an idle branch's tip: its name (display.branch_label "end"), then the idle note
// (display.idle_text: "no session 2d", "2d" or nothing; the adapter writes it).
function idleNote(x, y, b, nameColor, color) {
  const s = b.idleText != null ? b.idleText : "no session" + (b.since ? " " + b.since : "");
  if (SC && SC.labelEnd) x += T(fitText(b.label || b.name || "", W - 2 - x - (s ? 6 + textW(s) : 0)), x, y, nameColor) + 6;
  if (s) T(s, x, y, color);
}
function drawNoSession(G, b) {
  bufferStop(G.xt, G.yb);
  weeds(G.xh, G.xt, G.yb, G.xt);
  idleNote(G.xt + 12, G.yb - 9, b, "#a3acc0", "#8d97ad");
}

function drawLaneStatic(i, r) {
  const top = laneTop(i), segs = laneSegs(i, r);
  drawDepot(top);
  for (const L of [...new Set(segs.map(s => s.layer))].sort((a, b) => a - b)) for (const s of segs) if (s.layer === L) bedSeg(s);
  bufferStop(2, top + MAIN_Y);
  for (const s of segs) railSeg(s);
  const sq = squashSets(r), yM = top + MAIN_Y;
  for (const k of sq.trunk) weld(xAt(k - 1) + 1, xAt(k), yM);
  for (const k of sq.dev) weld(xAt(k - 1) + 1, xAt(k), top + LVL[1]);
  lanePlates(i, r);
  (r.tags || []).forEach(tg => drawStation(i, tg));
  drawMilestoneSign(i, r);
  if (r.develop) drawAheadSign(i, r); else drawStakes(i, r);
  drawRepoTitle(i, r);
  T(fitText(r.trunk, 100), 114, top + 64, "#9aa5bd");
  if (r.develop) { const xd = xAt(r.develop.from) + (MAIN_Y - LVL[1]); T(fitText(r.develop.name || "develop", 90), xd + 4, top + LVL[1] - 19, "#8fe3c6"); }
  r.branches.forEach(b => {
    const G = geom(i, r, b);
    drawBranchLabel(G, b, false);
    if (!b.merged && b.state === "none") drawNoSession(G, b);
    if (b.ci === "fail" && !b.merged) barrier(G.xt - SEG - 4, G.yb);
    // Name tags are drawn each frame (drawLaneTags): they walk along with their worker.
  });
}

const YX = PORT ? 6 : W - 356, YW = W - YX - 6; // the odd-jobs yard, bottom right (portrait: full width, at the top of the footer)
// The yard's top and bottom, its ground, and the top of the recent events: in landscape the yard
// fills the footer's height beside the events; in portrait it is YARD_H tall, the events below it.
let YT = 0, YB = H, YGROUND = H - 34, TK = 0;
const YHOUSE_X = YX + 4; // the yard's house, left of the odd jobs: workers come and go through its door
function slotX(n) { return YX + 38 + n * 104; }
function drawTicker(sc, width) {
  T("RECENT", 8, TK + 6, "#7c87a3");
  R(8, TK + 17, width - 10, 1, "#1d2642");
  const rows = Math.max(0, Math.floor((H - TK - 30) / 13) + 1);
  if (!(sc.events || []).length) T("nothing yet", 8, TK + 21, "#68738f");
  (sc.events || []).slice(0, rows).forEach((e, n) => {
    const y = TK + 21 + n * 13;
    T(e[0], 8, y, "#68738f"); drawEventIcon(e[1], 46, y); T(fitText(e[2], width - 64), 60, y, n === 0 ? "#ffe58a" : "#c8d0de");
  });
}
// Odd-job props stand on the snow: anchor (sx, G - 1), the slot's left edge on the row above the ground line.
function drawOddProp(kind, sx, G) {
  if (kind === "snowman") {
    circle(sx + 23, G - 9, 9, "#a9b8ca"); circle(sx + 22, G - 10, 8, "#f4f8fc");
    circle(sx + 23, G - 24, 6, "#a9b8ca"); circle(sx + 22, G - 25, 5, "#f4f8fc");
    circle(sx + 23, G - 35, 4, "#a9b8ca"); circle(sx + 22, G - 36, 3, "#f4f8fc");
    R(sx + 20, G - 37, 1, 2, "#111"); R(sx + 24, G - 37, 1, 2, "#111"); R(sx + 25, G - 35, 4, 1, "#ff8a3d"); R(sx + 25, G - 34, 2, 1, "#e06a1d");
    px(sx + 22, G - 26, "#333"); px(sx + 22, G - 23, "#333"); px(sx + 22, G - 13, "#333");
    R(sx + 17, G - 41, 11, 1, "#222"); R(sx + 19, G - 47, 7, 6, "#222"); R(sx + 19, G - 43, 7, 1, "#b33");
    for (let k = 0; k < 6; k++) px(sx + 15 - k, G - 27 - Math.floor(k / 2), "#6b4a2f");
  } else if (kind === "birdhouse") {
    R(sx + 20, G - 9, 3, 9, "#6b4a2f");
    R(sx + 11, G - 25, 21, 17, "#5a3c24"); R(sx + 12, G - 24, 19, 15, "#b07a4a"); R(sx + 12, G - 24, 19, 1, "#c9925e");
    circle(sx + 21, G - 18, 2, "#2a1c12"); R(sx + 20, G - 13, 3, 1, "#6b4a2f");
    for (let k = 0; k < 8; k++) R(sx + 9 + k, G - 26 - k, 25 - 2 * k, 1, k % 2 ? "#c0503a" : "#a33b2b");
  } else if (kind === "rocket") {
    R(sx + 16, G - 30, 11, 26, "#e3e9f0"); R(sx + 26, G - 30, 1, 26, "#aeb8c6"); R(sx + 16, G - 30, 1, 26, "#f7fafd");
    for (let k = 0; k < 6; k++) R(sx + 17 + Math.floor(k / 2), G - 31 - k, 9 - 2 * Math.floor(k / 2), 1, k < 4 ? "#e0473a" : "#ff6a5a");
    circle(sx + 21, G - 21, 2, "#1b2a44"); px(sx + 21, G - 22, "#7fd4ff");
    R(sx + 13, G - 12, 3, 9, "#e0473a"); R(sx + 27, G - 12, 3, 9, "#e0473a"); R(sx + 18, G - 4, 7, 3, "#5a6070");
  }
}

function drawYardSky() { // the yard's background: snow (snow.js) falls through it
  R(YX, YT + 3, YW, YB - YT - 6, "#0e1628");
  for (let n = 0; n < 20; n++) px(YX + 4 + Math.floor(hr(n) * (YW - 8)), YT + 5 + Math.floor(hr(n + 40) * 16), "#3b4870");
}
// The yard's house: a small cottage on the snow, 30 wide, its door's centre at x + 15.
function drawYardHouse(x, G) {
  R(x + 3, G - 19, 24, 19, "#4a3526"); R(x + 4, G - 18, 22, 18, "#8a6242"); // walls
  for (let y = G - 15; y < G; y += 4) R(x + 4, y, 22, 1, "#76523a");       // boards
  for (let k = 0; k < 10; k++) R(x + k * 1.5 | 0, G - 20 - k, 30 - 2 * (k * 1.5 | 0), 1, k % 2 ? "#a33b2b" : "#c0503a"); // roof
  R(x + 21, G - 33, 4, 9, "#5a5f6e"); R(x + 21, G - 34, 4, 1, "#7a8090");  // chimney
  R(x + 11, G - 12, 8, 12, "#2a1c12"); R(x + 12, G - 11, 6, 11, "#5a3c24"); R(x + 16, G - 6, 1, 2, "#e2c070"); // door
  R(x + 5, G - 15, 5, 5, "#ffd970"); R(x + 7, G - 15, 1, 5, "#c99a3a"); R(x + 5, G - 13, 5, 1, "#c99a3a"); // window
}
const YARD_DOOR_X = 15; // the house door's centre, from its left edge

function drawYardStatic(sc) {
  drawYardSky();
  for (let x = YX + 2; x < YX + YW - 2; x += 8) R(x, YT + 22, 2, 12, "#3a3026");
  R(YX, YT + 24, YW, 1, "#4b3e2f"); R(YX, YT + 30, YW, 1, "#4b3e2f");
  const sw = textW("ODD JOBS") + 10;
  R(YX + 5, YT + 5, sw + 2, 14, "#3f2f20"); R(YX + 6, YT + 6, sw, 12, "#7a5c3e"); R(YX + 6, YT + 6, sw, 1, "#93714d");
  T("ODD JOBS", YX + 11, YT + 8, "#f6e7c8");
  T(sc.oddMore ? "+" + sc.oddMore + " more outside the repos" : "outside the listed repos", YX + sw + 14, YT + 8, "#7c87a3");
  R(YX, YGROUND, YW, 1, "#eef4fa"); R(YX, YGROUND + 1, YW, 4, "#c3d0de");
  for (let x = YX + 3; x < YX + YW; x += 11) px(x, YGROUND + 3, "#aebdcf");
  drawYardHouse(YHOUSE_X, YGROUND);
  (sc.oddjobs || []).forEach((j, n) => {
    const sx = slotX(n), G = YGROUND, sp = SP(j.kind);
    if (sp) { if (!sp.animated) sp.draw(sx, G - 1, 0, 0); }
    else drawOddProp(j.kind, sx, G);
    let x = sx + 4;
    if (!j.anon) x += T(fitText(j.who, oddNameW(j.os, 80)), x, G + 8, j.color) + 3;
    osChip(x, G + 7, j.os);
    T(j.where, sx + 4, G + 20, "#8d97ad");
  });
}

// Nothing to draw yet: an empty station and a pointer to the settings page.
function drawEmpty() {
  for (let i = 0; i < 4; i++) drawLaneBackground(i);
  drawDepot(laneTop(1), true);
  const s = { k: "h", x1: 8, x2: 300, y: laneTop(1) + MAIN_Y, P: P_MAIN, card: true }; bedH(s); railSeg(s); bufferStop(300, laneTop(1) + MAIN_Y);
  drawMessage(W, FOOT, HEADER, emptyMessage(SC, ["No repos on the board yet.", "Add repos on the settings page and they appear here, one lane per repo."]));
}

// Snow (snow.js): display.snow "on", or "" (automatic) with a scene pack whose rail scenery has "weather": "snow".
let snowFor = null; // the STATIC the snow's obstacles were taken from
function snowOn() { const m = SC && SC.snow; return m === "on" || (m !== "off" && !!window.BWScene && BWScene.weather("rail") === "snow"); }
// Each lane's air down to its floor, and the yard.
function snowRegions() {
  const out = LANES.map((r, i) => ({ x: 0, y: laneStart(i), w: W, h: laneTop(i) + 96 - laneStart(i) }));
  if (HAS_YARD) out.push({ x: YX, y: YT + 3, w: YW, h: YB - YT - 8 });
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
  });
  return { bg, solid };
}

function buildStatic() {
  const c = document.createElement("canvas"); c.width = W; c.height = H;
  withCtx(c.getContext("2d"), () => {
    R(0, 0, W, H, "#0d1222");
    if (!LANES.length) drawEmpty();
    LANES.forEach((r, i) => drawLaneBackground(i));
    LANES.forEach((r, i) => drawLaneStatic(i, r));
    R(0, FOOT, W, H - FOOT, "#0a0e1a"); R(0, FOOT, W, 1, "#26304c");
    if (TK > FOOT) R(0, TK, W, 1, "#26304c"); // portrait: the line between the yard and the events
    drawTicker(SC, TICKER_W);
    if (HAS_YARD) drawYardStatic(SC);
  });
  return c;
}

// CI robot riding a handcar along the track, scanning the newest sections.
function drawHandcar(x, yc, t, seed, dir) {
  const wf = Math.floor((t + seed) * 8) % 2;
  for (const wx of [x + 2, x + 10]) { R(wx, yc + 1, 4, 4, "#1b1d24"); px(wx + 1 + wf, yc + 2, "#8b93a3"); }
  R(x, yc - 1, 16, 3, "#5a4a3a"); R(x, yc - 1, 16, 1, "#7a6650");
  R(x + 3, yc - 12, 10, 11, "#1c2430"); R(x + 4, yc - 12, 8, 10, "#9aa6b6"); R(x + 4, yc - 12, 8, 1, "#d2dae5");
  R(x + 5, yc - 10, 6, 3, "#121924");
  const e = Math.floor(t * 5 + seed * 3) % 10, ex = e < 5 ? e : 9 - e; R(x + 5 + Math.min(4, ex), yc - 9, 2, 1, "#62f3ff");
  R(x + 6, yc - 5, 4, 1, "#5a6272");
  R(x + 8, yc - 15, 1, 3, "#5a6272"); px(x + 8, yc - 16, Math.floor((t + seed) * 3) % 2 ? "#ffc23d" : "#7a5a14");
  const sw = Math.floor(t * 6) % 3, bx = dir > 0 ? x + 17 + sw : x - 2 - sw;
  g.fillStyle = "rgba(98,243,255,0.55)"; g.fillRect(bx, yc - 4, 1, 9);
  g.fillStyle = "rgba(98,243,255,0.14)"; g.fillRect(dir > 0 ? x + 13 : x - 5, yc - 9, 8, 14);
}
function handcarPatrol(a, z, yc, t, seed) {
  const L = Math.max(1, z - a), d = ((t + seed) * 6) % (2 * L), fwd = d < L;
  drawHandcar(Math.round(fwd ? a + d : z - (d - L)), yc, t, seed, fwd ? 1 : -1);
}
// Railway signal: green = CI passed, red (blinking) = failed.
function signal(x, yc, state, t) {
  const top = yc - 20;
  R(x, top + 8, 1, 6, "#3a404c");
  R(x - 3, top, 7, 9, "#0d1018"); R(x - 2, top + 1, 5, 7, "#1f2530");
  const red = state === "fail", off = red && Math.floor(t * 3) % 2;
  if (red && !off) { g.fillStyle = "rgba(255,90,82,0.25)"; g.fillRect(x - 5, top - 1, 11, 7); }
  if (!red) { g.fillStyle = "rgba(110,224,122,0.25)"; g.fillRect(x - 5, top + 3, 11, 7); }
  R(x - 1, top + 2, 3, 2, red && !off ? "#ff5a52" : "#4a1c1c"); R(x - 1, top + 5, 3, 2, red ? "#173a20" : "#6ee07a");
}
function sigXOf(G) { return Math.min(G.xt - 14, Math.max(G.xt - 34, (G.labelEnd || G.xh) + 10)); }
function bubble(x, y, w, h) {
  R(x, y, w, h, "#0c0f17"); R(x + 1, y + 1, w - 2, h - 2, "#fff8dc");
  R(x + 2, y + h, 2, 1, "#0c0f17"); px(x + 2, y + h - 1, "#fff8dc"); px(x + 3, y + h - 1, "#fff8dc"); px(x + 2, y + h + 1, "#0c0f17");
}

// Release train: two coaches and a little engine, facing right.
function wheelS(cx, yc) { R(cx - 2, yc - 2, 4, 4, "#1b1d24"); px(cx - 1, yc - 1, "#8b93a3"); }
function drawCoach(x, yc) {
  const body = "#8e3b2e", trim = "#e9dcc0";
  R(x + 1, yc - 17, 28, 1, "#2a2d36"); R(x, yc - 16, 30, 2, "#4a4f5c"); R(x + 1, yc - 16, 28, 1, "#6a7080");
  R(x, yc - 14, 30, 11, body); R(x, yc - 14, 30, 1, shade(body, 0.3)); R(x, yc - 4, 30, 1, shade(body, -0.4));
  R(x, yc - 12, 30, 5, trim);
  for (let k = 0; k < 4; k++) { R(x + 3 + k * 7, yc - 11, 4, 3, "#ffd98a"); px(x + 3 + k * 7, yc - 11, "#fff1c4"); }
  R(x + 1, yc - 3, 28, 1, "#1b1d24");
  wheelS(x + 5, yc); wheelS(x + 10, yc); wheelS(x + 20, yc); wheelS(x + 25, yc);
}
function drawLoco(x, yc, t, moving) {
  const boiler = "#2f6f5e", band = BRASS, cab = "#8e3b2e", iron = "#2a2d36";
  R(x, yc - 4, 34, 1, "#3a3f4a"); R(x, yc - 3, 34, 1, "#1b1d24");
  R(x, yc - 19, 13, 2, "#4a4f5c"); R(x + 1, yc - 19, 11, 1, "#6a7080");
  R(x + 1, yc - 17, 11, 13, cab); R(x + 1, yc - 17, 11, 1, shade(cab, 0.3)); R(x + 1, yc - 5, 11, 1, shade(cab, -0.4));
  R(x + 3, yc - 15, 6, 5, "#ffd98a"); px(x + 3, yc - 15, "#fff1c4");
  R(x + 12, yc - 13, 19, 9, boiler); R(x + 12, yc - 13, 19, 1, shade(boiler, 0.4)); R(x + 12, yc - 5, 19, 1, shade(boiler, -0.4));
  R(x + 17, yc - 13, 1, 9, band); R(x + 24, yc - 13, 1, 9, band);
  R(x + 31, yc - 12, 3, 8, iron); px(x + 32, yc - 9, band);
  R(x + 26, yc - 20, 4, 7, iron); R(x + 25, yc - 21, 6, 1, "#4a4f5c");
  R(x + 19, yc - 16, 4, 3, band); px(x + 19, yc - 16, "#fff1b0");
  px(x + 34, yc - 7, "#fff6c0"); g.fillStyle = "rgba(255,246,192,0.25)"; g.fillRect(x + 35, yc - 9, 6, 5);
  for (let k = 0; k < 4; k++) R(x + 33, yc - 3 + k, 2 + k, 1, "#8b93a3");
  for (const cx of [x + 16, x + 24]) { circle(cx, yc - 1, 3, "#1b1d24"); circle(cx, yc - 1, 2, "#5a6272"); px(cx, yc - 1, "#c9d0da"); }
  const ro = moving ? Math.round(Math.sin(t * 14)) : 0; R(x + 16, yc - 1 + ro, 9, 1, "#c9d0da");
  wheelS(x + 5, yc); wheelS(x + 31, yc);
  for (let k = 0; k < 4; k++) {
    const p = (t * (moving ? 1.2 : 0.45) + k / 4) % 1, r = 1 + Math.round(p * 2), sx = x + 28 - (moving ? p * 18 : p * 4), sy = yc - 23 - p * 13;
    g.fillStyle = `rgba(215,222,235,${(0.5 * (1 - p)).toFixed(2)})`; g.fillRect(Math.round(sx - r), Math.round(sy - r), 2 * r + 1, 2 * r + 1);
  }
}
// A merge just happened (scene.merging, from app.js): seconds since, or null.
function mergeAge(r, b) {
  const m = SC && SC.merging && SC.merging.find(m => m.repo === r.id && m.name === b.name);
  return m ? (Date.now() - m.at) / 1000 : null;
}
// The merge animation: a locomotive runs from the fork up onto the branch, along it
// and down onto the line it merged into, and the signal at that junction turns from
// red to green as it arrives. About 5 s; the confetti (mergingNow) carries on after.
function drawMergeTrain(G, b, age, t) {
  const P = [[G.xr, G.py], [G.xh, G.yb], [G.xt - G.rise, G.yb], [G.xt, G.py], [G.xt + 40, G.py]];
  const L = pathLen(P), RUN = 3.2, e = Math.min(1, age / RUN), s = (1 - Math.pow(1 - e, 2)) * L;
  const sx = G.xt + 10, sy = G.py - 6, green = age >= RUN * 0.8;
  if (age < RUN + 2.2) { // the signal
    g.globalAlpha = age < RUN + 1.4 ? 1 : Math.max(0, (RUN + 2.2 - age) / 0.8);
    R(sx, sy - 14, 1, 14, "#5a6272"); R(sx - 2, sy - 20, 5, 7, "#1b1d24");
    R(sx - 1, sy - 19, 3, 2, green ? "#2a3a2a" : "#ff4a3a"); R(sx - 1, sy - 16, 3, 2, green ? "#6ee07a" : "#2a2a2a");
    g.globalAlpha = 1;
  }
  if (age < RUN + 0.6) { // the locomotive, its front at s along the path
    g.globalAlpha = age < RUN ? 1 : Math.max(0, (RUN + 0.6 - age) / 0.6);
    const p = pathAt(P, s);
    drawLoco(Math.round(p.x) - 36, Math.round(p.y), t, age < RUN);
    g.globalAlpha = 1;
  }
}
function drawTrain(xF, yc, t, moving) {
  const x0 = Math.round(xF) - 104;
  drawCoach(x0, yc); R(x0 + 30, yc - 6, 4, 1, "#1b1d24"); drawCoach(x0 + 34, yc); R(x0 + 64, yc - 6, 4, 1, "#1b1d24"); drawLoco(x0 + 68, yc, t, moving);
}
// Arrives from the station building, then waits at the new platform; repeats every 30 s.
function trainState(at, t) {
  const target = xAt(at) + 2, c = (t + 10) % 30;
  if (c < 7) { const p = c / 7, e = 1 - Math.pow(1 - p, 3); return { x: -10 + (target + 10) * e, moving: true }; }
  return { x: target, moving: false };
}


// ---------------------------------------------------------------- dynamic layer
function drawBranchDyn(G, b, t, seed) {
  BWWorkers.forSession(b.worker, b.agent);
  const { xt, yb } = G, hc = b.who ? b.color : null, labelEnd = G.labelEnd || G.xh;
  if (b.ci === "pass" && b.state !== "none") { const p = (t * 0.45 + seed) % 1, gx = Math.round(G.xh + p * (xt - G.xh)); px(gx, yb - 3, "#ffffff"); px(gx - 1, yb - 3, "#cfe6ff"); px(gx, yb + 2, "#ffffff"); px(gx - 1, yb + 2, "#cfe6ff"); }
  if (b.state === "working" && !b.merged) {
    const p = (t * 0.16 + seed) % 1, x1 = xt - SEG, fw = Math.floor(p * SEG);
    if (fw > 0) { railsH(x1, x1 + fw, yb, RAIL); px(x1 + fw, yb - 3, "#fff1a8"); px(x1 + fw, yb + 2, "#fff1a8"); }
  }
  const rA = Math.max(labelEnd + 8, xt - 56), rZ = Math.max(rA + 2, xt - 30), sx = sigXOf(G);
  if (b.ci === "running") handcarPatrol(rA, rZ, yb, t, seed);
  else if (b.ci) signal(sx, yb, b.ci, t + seed);
  if (b.helpers && b.state === "working" && hc) {
    const a = labelEnd + 22;
    let z = xt - SEG - 26;
    if (b.ci === "running") z = Math.min(z, rA - 24);
    if (b.ci === "pass" || b.ci === "fail") z = Math.min(z, sx - 22);
    z = Math.max(z, a + 10);
    for (let k = 0; k < 3; k++) { R(a - 20 + k * 2, yb - 9 - k * 2, 13 - 4 * k, 2, k % 2 ? "#946642" : "#6e4a2e"); }
    for (let h = 0; h < b.helpers; h++) {
      const L = Math.max(8, z - a), d = ((t + h * (L / 12) + seed) * 12) % (2 * L), fwd = d < L;
      drawMiniL(Math.round(fwd ? a + d : z - (d - L)), yb - 12, hc, t, h + seed, fwd, fwd ? 1 : -1);
    }
  }
  if (!hc || b.state === "none" || b.merged) return;
  const pxx = xt + 3, pyy = yb - 10;
  // On its way here (motion.js): the walker is drawn later instead, without bubble or glow.
  if (b._walking) return;
  if (b.state === "waiting") {
    if (Math.floor(t * 2) % 2 === 0) { g.fillStyle = "rgba(255,216,74,0.16)"; g.fillRect(pxx - 9, pyy - 9, 33, 26); g.fillStyle = "rgba(255,216,74,0.10)"; g.fillRect(pxx - 12, pyy - 12, 39, 32); }
    drawPetL(pxx, pyy, hc, "flag", t, seed);
    if (Math.floor(t * 2.5) % 5 !== 4) { bubble(pxx + 6, pyy - 15, 10, 11); T("!", pxx + 9, pyy - 14, "#d8352a", false); }
  } else if (b.state === "thinking") {
    drawPetL(pxx, pyy, hc, "think", t, seed);
    bubble(pxx + 4, pyy - 13, 15, 9);
    const nd = 1 + Math.floor(t * 2.5) % 3; for (let k = 0; k < nd; k++) R(pxx + 7 + k * 3, pyy - 9, 2, 2, "#5a6070");
  } else if (b.state === "idle") drawPetL(pxx, pyy, hc, "sit", t, seed);
  else if (b.state === "asleep") drawPetL(pxx, pyy, hc, "asleep", t, seed);
  else drawPetL(pxx, pyy, hc, "hammer", t, seed);
}

function drawLaneDyn(i, r, t) {
  const top = laneTop(i), yM = top + MAIN_Y, xe = xAt(r.commits);
  { const sp = SP("station"); if (sp && sp.animated) sp.draw(10, top + 76, t, i * 0.6); }
  { const p = (t * 0.12 + i * 0.27) % 1, gx = Math.round(10 + p * (xe - 12)); px(gx, yM - 3, "#ffffff"); px(gx - 1, yM - 3, "#d6e8ff"); px(gx - 2, yM - 3, "#aac4e8"); }
  if (r.mainCI === "running") handcarPatrol(Math.max(X0, xe - 110), Math.max(X0 + 2, xe - 50), yM, t, i * 0.7);
  else if (r.mainCI) signal(xe - 20, yM, r.mainCI, t);
  if (r.develop && r.develop.ci === "running") handcarPatrol(xAt(r.develop.robot[0]), xAt(r.develop.robot[1]), top + LVL[1], t, i + 0.4);
  else if (r.develop && r.develop.ci) signal(xAt(r.develop.to) - 20, top + LVL[1], r.develop.ci, t);
  r.branches.forEach((b, n) => {
    const G = geom(i, r, b), seed = i * 1.7 + n * 0.9;
    if (b.merged) {
      const ma = SC.mergeAnim ? null : mergeAge(r, b); // display.merge_anim "" only
      if (ma != null) drawMergeTrain(G, b, ma, t);
      if (b.mergingNow && SC.mergeAnim !== "none") {
        const p = (t % 2.6) / 2.6;
        if (Math.floor(t * 4) % 2) { R(G.xt - 5, G.py - 3, 11, 7, "#fff6c8"); plate(G.xt, G.py, true); }
        for (let k = 0; k < 22; k++) {
          const vx = (hr(k) - 0.5) * 50, vy = -24 - hr(k + 9) * 30, tau = p * 1.5, cx = G.xt + vx * tau, cy = G.py - 8 + vy * tau + 36 * tau * tau;
          if (cy < top + 95) R(cx, cy, k % 3 ? 1 : 2, k % 3 ? 1 : 2, ["#ffd84a", "#6ee07a", "#4fb3ff", "#ff7fb0", "#c27bff"][k % 5]);
        }
      }
      return;
    }
    drawBranchDyn(G, b, t, seed);
  });
  if (r.train != null) { const s = trainState(r.train, t); drawTrain(s.x, yM, t, s.moving); }
}

// ---------------------------------------------------------------- walking (motion.js)
// Routes along the tracks for walking workers, in pet-box top-left coordinates: a pet
// stands PET_DY above the track it walks along and is centred (PET_CX) on a curve.
// HUB_X is where workers go up and down between lanes: on the main line, right of the
// station building.
const PET_DY = 10, PET_CX = 9, HUB_X = 110;
const STATION_DOOR = [48, -1]; // the built-in station's door, from the station anchor
// The door to walk out of and back to: the scene pack's (station.door) or the built-in one.
function doorRoute(i) {
  const top = laneTop(i), sp = SP("station"), d = (sp && sp.door) || STATION_DOOR;
  const x = 10 + d[0] - PET_CX, y = top + 76 + d[1] - 14, ty = top + MAIN_Y - PET_DY; // pet feet on row 14
  return [{ x, y }, { x, y: ty }, { x: HUB_X, y: ty }];
}
// A branch tip's spot: along the branch, down its curve, along develop and down, to the hub.
function spotOf(i, r, b, G) {
  const x = G.xt + 3, y = G.yb - PET_DY, ty = G.top + MAIN_Y - PET_DY;
  const route = [{ x, y }, { x: G.xh - PET_CX, y }, { x: G.xr - PET_CX, y: G.py - PET_DY }];
  if (b.parent === "develop" && r.develop) {
    const xd = xAt(r.develop.from) - PET_CX, rise = MAIN_Y - LVL[1];
    route.push({ x: xd + rise, y: G.py - PET_DY }, { x: xd, y: ty });
  }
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
    const tag = (x, y) => { g.save(); g.translate(x - sp.x, y - sp.y); drawNameTag(G, b, false, true); g.restore(); };
    b._walking = BWMotion.at(b.sid, sp, { hc: b.color, worker: b.worker, agent: b.agent, seed, tag }, t);
  });
}
function drawLaneTags(i, r) { r.branches.forEach(b => { if (!b._walking) drawNameTag(geom(i, r, b), b); }); }
// Odd jobs walk in from the yard's left edge.
function stepYard(sc, t) {
  const wy = YGROUND - 15;
  (sc.oddjobs || []).forEach((j, n) => {
    j._walking = false;
    if (!window.BWMotion) return;
    const wx = slotX(n) + 44, door = { x: YHOUSE_X + YARD_DOOR_X - PET_CX, y: wy };
    const look = { hc: j.color, worker: j.worker, agent: j.agent, seed: n * 1.1 + 0.3 };
    // Through the yard's house, as in Pipeworks (motion.js, area "yard").
    j._walking = BWMotion.at(j.sid, { key: "odd|" + j.where, x: wx, y: wy, route: [{ x: wx, y: wy }, door], home: [door], area: "yard" }, look, t);
  });
}

function drawYardDyn(sc, t) {
  for (let k = 0; k < 36; k++) {
    const x = YX + 2 + ((hr(k) * YW + Math.sin(t * 0.8 + k) * 3) % (YW - 4)), y = YT + 20 + ((hr(k + 50) * 80 + t * (7 + hr(k + 7) * 6)) % (YGROUND - YT - 20));
    px(x, y, k % 3 ? "#dfe8f3" : "#9fb0c8");
  }
  const poses = { snowman: "pat", birdhouse: "hammer", rocket: "wrench" };
  (sc.oddjobs || []).forEach((j, n) => {
    const sp = SP(j.kind);
    if (sp && sp.animated) sp.draw(slotX(n), YGROUND - 1, t, n * 1.1 + 0.3);
    BWWorkers.forSession(j.worker, j.agent);
    const wx = slotX(n) + 44, wy = YGROUND - 15;
    if (!j._walking) drawPetL(wx, wy, j.color, j.state === "asleep" ? "asleep" : poses[j.kind] || "hammer", t, n * 1.1 + 0.3);
    if (j.kind === "rocket" && j.state !== "asleep") {
      const p = (t * 0.5) % 1;
      if (p < 0.4) for (let k = 0; k < 3; k++) { g.fillStyle = `rgba(200,210,225,${(0.6 - p).toFixed(2)})`; g.fillRect(slotX(n) + 16 + k * 4 - Math.round(p * 8), YGROUND - 3 - Math.round(p * 5), 3, 3); }
    }
  });
}

let HEADER_PEOPLE_X = 140;
function railLogo(x, y) {
  R(x, y + 3, 7, 7, "#8e3b2e"); R(x + 1, y + 4, 4, 3, "#ffd98a");
  R(x + 7, y + 5, 10, 5, "#2f6f5e"); R(x + 7, y + 5, 10, 1, "#5fa894"); R(x + 13, y + 1, 3, 4, "#2a2d36"); R(x, y + 2, 8, 1, "#4a4f5c");
  R(x, y + 10, 18, 1, "#1b1d24"); for (const cx of [x + 3, x + 10, x + 14]) { R(cx - 1, y + 10, 3, 3, "#1b1d24"); px(cx, y + 11, "#8b93a3"); }
}
function drawHeader(t, sc) { HEADER_PEOPLE_X = drawHeaderBar(t, sc, { W, h: HEADER, row2: HEADER_ROW2, name: "BRANCH LINE", big: true, logo: railLogo, logoW: 18 }); }

// ---------------------------------------------------------------- view=states
const DEMO = { alex: "#4fb3ff", sam: "#7bdc6a", priya: "#c27bff", jo: "#ffd447", mei: "#ff7fb0" };
const STATE_CARDS = [
  { title: "Working", lines: ["laying the next length of track", "sparks = it is using tools"], b: { who: "alex", state: "working", os: "linux" } },
  { title: "Thinking", lines: ["planning its next step"], b: { who: "mei", state: "thinking", os: "linux" } },
  { title: "Waiting for approval", lines: ["a tool needs someone's OK;", "flags you down until answered"], b: { who: "sam", state: "waiting", os: "windows" } },
  { title: "Your turn", lines: ["finished; waiting for its", "person's next message"], b: { who: "alex", state: "idle", os: "linux" } },
  { title: "Asleep", lines: ["chat inactive, or a remote", "session that needs re-entering"], b: { who: "jo", state: "asleep", os: "linux", remote: true } },
  { title: "No session", lines: ["nobody is on this branch:", "buffer stop, weeds, rusty rails"], b: { state: "none", since: "6d" } },
  { title: "Sub-agents", lines: ["helpers carry sleepers while", "the session keeps building"], b: { who: "priya", state: "working", helpers: 2, os: "windows" } },
  { title: "CI running", lines: ["a robot on a handcar rolls", "along, testing new sections"], b: { who: "sam", state: "working", ci: "running", os: "linux" } },
  { title: "CI finished", lines: ["green signal: passed", "red signal and barrier: failed"], ci: true },
];
function cardG(cx, cy, yOff) { return { xh: cx + 10, xr: cx + 10, xt: cx + 150, yb: cy + (yOff || 92), rise: 0, labelEnd: cx + 8 }; }
function cardTrack(G, b) {
  const P = b.state === "none" ? P_RUST : P_BRANCH, working = b.who && b.state === "working";
  const s = { k: "h", x1: G.xh, x2: G.xt, y: G.yb, P, card: true, railEnd: working ? G.xt - SEG : null };
  bedH(s); railSeg(s);
}
function drawStates(t) {
  R(0, 28, W, H - 28, "#0d1222");
  STATE_CARDS.forEach((c, k) => {
    const cx = 8 + (k % 3) * 316, cy = 34 + Math.floor(k / 3) * 124, w = 308, h = 118;
    panel(cx, cy, w, h);
    R(cx + 1, cy + 52, w - 2, h - 53, GRASS[0]);
    T(c.title, cx + 8, cy + 6, "#f4f7fb");
    c.lines.forEach((l, j) => T(l, cx + 8, cy + 20 + j * 12, "#8d97ad"));
    if (c.ci) {
      for (const [yo, st, word] of [[70, "pass", "passed"], [100, "fail", "failed"]]) {
        const G = cardG(cx, cy, yo);
        cardTrack(G, { state: "done" });
        if (st === "fail") barrier(G.xt - SEG - 4, G.yb);
        signal(sigXOf(G) - 30, G.yb, st, t);
        T(word, G.xt + 12, G.yb - 4, st === "pass" ? "#6ee07a" : "#ff6a5f");
      }
      return;
    }
    const b = Object.assign({}, c.b, { color: DEMO[c.b.who] }), G = cardG(cx, cy);
    cardTrack(G, b);
    if (b.state === "none") drawNoSession(G, b);
    else drawNameTag(G, b, true);
    drawBranchDyn(G, b, t, k * 0.7);
  });
  // The bottom row, in the cards' three columns: a release, the move and the key.
  const y0 = 406, h = 128, w = 308;
  panel(8, y0, w, h);
  R(9, y0 + 52, w - 2, h - 53, GRASS[1]);
  T("Releases", 16, y0 + 6, "#f4f7fb");
  T("a version is tagged: a train runs from", 16, y0 + 20, "#8d97ad");
  T("the station to a new platform", 16, y0 + 32, "#8d97ad");
  { const yc = y0 + 96, s = { k: "h", x1: 10, x2: 314, y: yc, P: P_MAIN, card: true }; bedH(s); railSeg(s);
    const x2 = 270, label = "⚑ v2.4.0", pw = textW(label) + 12; R(x2 - pw, yc + 7, pw, 11, "#8f897c"); R(x2 - pw, yc + 7, pw, 1, BRASS); T(label, x2 - pw + 6, yc + 9, "#2a2010");
    drawTrain(x2 - 6, yc, t, false); }
  panel(324, y0, w, h);
  R(325, y0 + 52, w - 2, h - 53, GRASS[0]);
  drawMoveCell(324, y0, t);
  panel(640, y0, w, h);
  const rx = 648, ink = "#e4e9f2", dim = "#8d97ad", noOs = OS_MARKS === "none";
  const line = n => y0 + 6 + (noOs && n ? (n - 1) * 17 : n * 15); // without the systems' row the rest spreads out
  let x = rx + T("Where it runs:", rx, line(0), dim) + 8;
  const ix = x;
  osKey(x, line(0));
  const y1 = line(1);
  cloud(x, y1 + 2); x += 11; x += T("remote", x, y1, ink) + 12;
  plug(x, y1 + 1); x += 16; T("asleep", x, y1, ink);
  x = rx + T("Whose it is:", rx, line(2), dim) + 8;
  for (const [name, c] of Object.entries(DEMO)) { headIcon(x, line(2) + 1, c); x += 10; x += T(name, x, line(2), c) + 10; }
  T("helmet colour = person", ix, line(3), dim);
  T("Icons:", rx, line(4), dim);
  [[[iconHammer, "working"], [iconDots, "thinking"], [iconWaiting, "waiting"]], [[iconMug, "your turn"], [iconZ, "asleep"], [iconRobot, "CI running"]], [[iconTrain, "new release"], [iconCone, "no session"]]].forEach((row, n) => {
    x = rx + textW("Icons:") + 8;
    for (const [icon, word] of row) { icon(x, line(4 + n)); x += 11; x += T(word, x, line(4 + n), ink) + 12; }
  });
  T("Dimmed pets are asleep until picked up again.", rx, line(7), "#68738f");
}
// On the move (motion.js): a session that switched branch walks to its new spot, name tag
// and all. Here it goes to and fro between two branches, working a moment at each;
// the tag is raised to stand clear of the track.
function drawMoveCell(cx, cy, t) {
  T("On the move", cx + 8, cy + 6, "#f4f7fb");
  T("the session switched branch or repo:", cx + 8, cy + 20, "#8d97ad");
  T("its worker walks the track to the new spot", cx + 8, cy + 32, "#8d97ad");
  const yb = cy + 96, x1 = cx + 10, x2 = cx + 298, s = { k: "h", x1, x2, y: yb, P: P_BRANCH, card: true };
  bedH(s); railSeg(s);
  T("fix/login", x1, yb + 12, "#c8d0de");
  { const n = "feat/search"; T(n, x2 - textW(n), yb + 12, "#c8d0de"); }
  if (window.BWMotion) BWMotion.demo("rail", { a: x1 + 6, z: x2 - 86, y: yb - PET_DY, speed: 45, hc: DEMO.mei, tag: (x, y) => drawNameTag({ xt: x - 3, yb: y + PET_DY - 7 }, { who: "mei", color: DEMO.mei, os: "macos" }, false, true) }, t);
}

// ---------------------------------------------------------------- view=guide
function findB(pred) {
  for (let i = 0; i < LANES.length; i++) for (const b of LANES[i].branches) if (pred(b, LANES[i])) return Object.assign(geom(i, LANES[i], b), { b, i, r: LANES[i] });
  return null;
}
function drawGuide() {
  if (!LANES.length) return;
  const L = i => laneTop(i), items = [];
  const add = (x, y, text) => { if (x != null && isFinite(x)) items.push([items.length + 1, Math.round(x), Math.round(y), text]); };
  add(100, L(0) + 33, "station building = a repo");
  add(114 + textW(LANES[0].trunk) + 5, L(0) + 63, "main line = main or master");
  if (LANES[0].commits > 11) add(xAt(10) - 4, L(0) + 88, "rail joint = one commit");
  let f;
  if ((f = findB(b => !b.merged && b.level === 1))) add(f.xh + 30, f.yb + 8, "branch line = a branch");
  if ((f = findB(b => b.merged && b.style === "merge"))) add(f.xt + 7, f.top + 88, "brass plate = merged here");
  if ((f = findB(b => b.merged && b.style === "squash"))) add(f.xt + 4, f.top + 89, "gold welded rail = squashed");
  if ((f = findB(b => b.merged && b.style === "rebase"))) add(f.xt + 4, f.top + 89, "wooden sleepers = rebased");
  { const i = LANES.findIndex(r => r.tags && r.tags.length); if (i >= 0) add(stationGeom(i, LANES[i].tags[0]).x2 + 4, L(i) + 89, "platform = release tag"); }
  { const i = LANES.findIndex(r => r.train != null); if (i >= 0) add(xAt(LANES[i].train) - 40, L(i) + 52, "train = a new release"); }
  if ((f = findB(b => b.who && !b.merged))) add(f.xt + 6, f.yb - 25, "pet at the end = a session");
  if (SC.stats.people.length) add(HEADER_PEOPLE_X + 1, PORT ? 34 : 18, "helmet colour = whose");
  if ((f = findB(b => b.who && osMarkW(b.os) && b._chipX))) add(f.b._chipX, f.yb - 21, osGuide());
  if ((f = findB(b => b.remote && b._cloudX))) add(f.b._cloudX + 10, f.yb - 10, "cloud = remote session");
  if ((f = findB(b => b.helpers && b.state === "working"))) add((f.b._labelEnd || f.xh) + 26, f.yb + 8, "helpers + sleepers = sub-agents");
  if ((f = findB(b => !b.merged && b.ci === "running"))) add(f.xt - 46, f.yb - 29, "robot on a handcar = CI running");
  if ((f = findB(b => !b.merged && (b.ci === "pass" || b.ci === "fail") && b.state !== "none"))) add(sigXOf(f) - 16, f.yb - 22, "signal = CI passed / failed");
  if ((f = findB(b => b.state === "waiting"))) add(f.xt + 30, f.yb - 23, "flag + ! = waiting for approval");
  if ((f = findB(b => b.state === "idle" && b._line2End))) add(f.b._line2End + 4, f.yb + 2, "mug = your turn");
  if ((f = findB(b => b.state === "asleep" && b._line2End))) add(f.b._line2End + 4, f.yb + 2, "dim pet, z z, plug = asleep");
  if ((f = findB(b => !b.merged && b.state === "none"))) add(f.xt - 6, f.yb - 21, "buffer stop + weeds = no session");
  { const i = LANES.findIndex(r => !r.develop && r.commits < 50); if (i >= 0) add(xAt(LANES[i].commits) + 22, L(i) + 66, "stakes = track not laid yet"); }
  if ((f = findB(b => b.mergingNow))) add(f.xt + 10, f.yb + 6, "confetti = merged just now");
  for (const [n, x, y] of items) badge(n, x, y);
  panel(2, FOOT + 2, W - 4, H - FOOT - 4);
  const rows = Math.max(1, Math.floor((H - FOOT - 12) / 14));
  items.forEach(([n, , , text], k) => {
    const col = Math.floor(k / rows), row = k % rows, x = 10 + col * 316, y = FOOT + 9 + row * 14;
    T(String(n), x, y, "#ffd84a"); T(text, x + 18, y, "#d6dceb");
  });
}

// ---------------------------------------------------------------- public
// Where the branches in scene.gone were drawn in the scene being replaced (demolish.js).
function goneBoxes(gone) {
  const out = { rects: [], tipX: -Infinity };
  LANES.forEach((r, i) => (r.branches || []).forEach(b => {
    if (b.merged || !gone.some(g => g.repo === r.id && g.name === b.name)) return;
    const G = geom(i, r, b);
    out.rects.push({ x: G.xh - 4, y: G.yb - 22, w: Math.max(0, G.xt - G.xh) + 190, h: 32 }); // the track, its label, the buffer stop and the note
    out.rects.push({ x: G.xr - 6, y: G.yb + 6, w: Math.max(0, G.xh - G.xr) + 12, h: Math.max(0, G.py - G.yb - 6) }); // the climb down to where it forked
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
  TICKER_W = HAS_YARD && !PORT ? YX - 14 : W - 12;
  FOOT = footFor(sc);
  YT = FOOT; YB = PORT ? Math.min(H, FOOT + YARD_H) : H; YGROUND = YB - 34; TK = PORT && HAS_YARD ? YB : FOOT;
  STATIC = buildStatic();
  if (boxes) BWDemolish.start(prev, STATIC, boxes.rects, { fade: sc.deleteAnim === "fade", tipX: boxes.tipX, scale: 1.5 });
}
function render(ctx, t, overlay) {
  g = ctx;
  if (VIEW === "states") { R(0, 0, W, H, "#0d1222"); drawStates(t); drawHeader(t, { title: "pet states · what each session looks like" }); return; }
  if (!STATIC) { R(0, 0, W, H, "#0d1222"); drawHeader(t, { title: " " }); drawMessage(W, H, HEADER, overlay.waiting || ["Connecting..."]); drawOfflineChip(W, 31, overlay.offline); return; }
  g.drawImage(STATIC, 0, 0);
  if (window.BWMotion) BWMotion.begin("rail", SC, W, H);
  LANES.forEach((r, i) => stepLane(i, r, t));
  if (HAS_YARD) stepYard(SC, t);
  LANES.forEach((r, i) => drawLaneTags(i, r));
  LANES.forEach((r, i) => drawLaneDyn(i, r, t));
  if (HAS_YARD) drawYardDyn(SC, t);
  if (window.BWMotion) BWMotion.end(t); // walkers, with their name tags; sessions that ended walk back to their station
  if (window.BWDemolish) BWDemolish.draw(g); // a deleted branch falling apart
  if (window.BWSnow && snowOn()) { // settling snow (snow.js), in front of everything in the lanes and the yard
    if (snowFor !== STATIC) { const m = snowMasks(); BWSnow.setScene(m.solid, m.bg, snowRegions(), 1.5); snowFor = STATIC; }
    BWSnow.step(t); BWSnow.draw(g);
  }
  if (SC.events && SC.events.length && Math.floor(t * 2) % 2 === 0) { g.fillStyle = "rgba(255,216,74,0.10)"; g.fillRect(6, TK + 19, TICKER_W - 8, 12); }
  if (SC.evening) {
    g.fillStyle = "rgba(4,6,22,0.32)"; g.fillRect(0, HEADER, W, FOOT - HEADER);
    if (!SP("station")) LANES.forEach((r, i) => { const y = laneTop(i) + 41; for (const wx of [17, 33, 73, 89]) { R(wx + 1, y + 10, 8, 12, "#ffcf6e"); R(wx + 5, y + 10, 1, 12, "#d9a24a"); R(wx + 1, y + 15, 8, 1, "#d9a24a"); } });
  }
  drawHeader(t, SC);
  if (VIEW === "guide") drawGuide();
  drawOfflineChip(W, 31, overlay.offline);
}
// The built-in props, drawn at their pack anchors, for tools/export-pack (the template pack).
const builtin = {
  station: (ax, ay) => drawDepotBuiltin(ax, ay),
  snowman: (ax, ay) => drawOddProp("snowman", ax, ay + 1),
  birdhouse: (ax, ay) => drawOddProp("birdhouse", ax, ay + 1),
  rocket: (ax, ay) => drawOddProp("rocket", ax, ay + 1),
  ground: () => { const l = LANES; LANES = []; drawLaneBackground(0); LANES = l; }, // lane 0 at y = HEADER
  groundRect: [0, HEADER, 96, 93],     // grass above the fence; repeats both ways
  edgeRect: [0, HEADER + 93, 96, 7],   // the fence strip along the lane's bottom (posts every 24 px)
};
// What a W x H canvas holds, for the adapter (opts.slots, opts.pageUnits): one more slot
// per SEG px of width, one more lane unit per LANE_H px of height.
// Portrait counts slots from the landscape width, so its 540 px hold 21 of them.
// tip: px a slot, the room for a worker and its name tag right of the last slot, and how
// much further right than 22 px (the adapter's tagSlots) the tag starts.
const layoutFor = (w, h) => {
  const slots = 56 + Math.floor((w - WL) / SEG);
  return { slots, pageUnits: PAGE_U0 + (h - H0) / LANE_H, tip: { step: SEG, room: w - 2 - xAt(slots), dx: NAME_DX - 22 } };
};
// For the scroll layout (app.js): the header band's height, where the footer starts for a
// scene, and the usual footer height on the style's own canvas.
return { W, H, W0, H0, portrait: PORT, scale: 2, layoutFor, header: HEADER, footFor, foot0: H0 - Math.round(HEADER + PAGE_U0 * LANE_H), setScene, render, builtin };
};
