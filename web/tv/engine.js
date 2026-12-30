"use strict";
// The scene engine's renderer: lanes drawn from an art pack's own lines (scene.lines,
// docs/packs.md "Lines"), in any of four directions. lines.js lays the lines out
// along and across the trunk and stamps the pack's tiles; this file places the lanes
// on the screen, and draws the names, workers and everything else upright.
//
//   right, left: lanes are bands one above another, as in Branch Line (and on the same
//     960x540 canvas, 2x on a 1080p TV), branch rows above the trunk; left is mirrored,
//     with the station on the right and names right-aligned.
//   up, down: lanes are columns side by side, the trunk up (or down) the middle and one
//     row of branches on each side of it; names stand beside the lines, outward.
//
// Portrait, zoom, pages, the header, recent events and odd jobs work as in Branch Line.
// The scroll layout is for lanes stacked up: up and down always use pages.
window.RENDERERS = window.RENDERERS || {};
RENDERERS.lines = function (cw, ch, o) {
const DIR = BWLines.DIRS.includes(o && o.direction) ? o.direction : "right", VERT = BWLines.vertical(DIR), FLIP = DIR === "left";
const PORT = !!(o && o.portrait), WL = 960, HL = 540;
const W0 = PORT ? HL : WL, H0 = PORT ? WL : HL, W = cw || W0, H = ch || H0;
const PACK = (window.BWScene && BWScene.lines()) || { tiles: {}, props: {}, step: 12, after: "keep", directions: ["right"] };
const KIT = BWLines.tileKit(PACK.tiles, DIR);
// The pack's detail level (docs/packs.md, "Detail levels"): its sheets have D image pixels
// per scene pixel, so the canvas (app.js) and the static layer are D times the scene's size,
// drawn with a D-times transform. Everything is laid out in scene pixels as usual.
const D = PACK.detail > 1 ? PACK.detail : 1;
let SC = { lanes: [], events: [], oddjobs: [], stats: { people: [], st: {} } };
let LANES = [], HAS_YARD = false, TICKER_W = W - 12, FOOT = 0, STATIC = null, PIECES = [];

const HEADER = PORT ? 44 : 28, HEADER_ROW2 = PORT ? 16 : 0, SEG = PACK.step;
// Bands (right, left): Branch Line's lane, 100 px with the trunk 82 px down and rows at 58 and 32.
const LANE_H = 100, MAIN_Y = 82, X0 = 150, LVL = { 1: 58, 2: 32 }, LVL0 = { 1: 58, 2: 32 }, ROW_STEP0 = 26, VSTEP = 5;
const PAGE_U0 = PORT ? 7.12 : 4.12, YARD_H = 100;
const FOOT0 = PORT ? 220 : 100; // the footer's usual height (recent events, odd jobs)
// Columns (up, down): at least COL_MIN px wide; the trunk in the middle, rows ROW_V px each side.
// The repo's name is in a TITLE_H strip at the column's foot; TIP_ROOM past the furthest tip holds a worker.
const COL_MIN = 200, ROW_V0 = 26, TITLE_H = 32, TIP_ROOM = 40, X0V = 14;
let ROW_STEP = ROW_STEP0, VGAP = 0, ROW_V = ROW_V0;
const vgapOf = sc => VSTEP * Math.max(0, Math.min(4, Math.round(Number(sc && sc.rowGap) || 0)));
function setGap(sc) { VGAP = vgapOf(sc); ROW_STEP = ROW_STEP0 + VGAP; LVL[1] = LVL0[1] - VGAP; LVL[2] = LVL0[2] - 2 * VGAP; ROW_V = ROW_V0 + VGAP; }
const laneExtra = i => (LANES[i] && LANES[i].extra) || 0;
const laneH = i => LANE_H + 2 * VGAP + laneExtra(i) * ROW_STEP;
function laneStart(i) { let y = HEADER; for (let j = 0; j < i; j++) y += laneH(j); return y; }
const laneTop = i => laneStart(i) + 2 * VGAP + laneExtra(i) * ROW_STEP;
const lvl = k => (k <= 2 ? LVL[k] : LVL[2] - (k - 2) * ROW_STEP);
function footFor(sc) {
  if (VERT) return H - FOOT0;
  const L = sc.lanes || LANES;
  const shapes = sc.pages > 1 && sc.shapes ? sc.shapes : [{ lanes: L.length || 4, extra: L.reduce((s, l) => s + (l.extra || 0), 0) }];
  const v = vgapOf(sc);
  return HEADER + Math.max(...shapes.map(p => p.lanes * (LANE_H + 2 * v) + p.extra * (ROW_STEP0 + v)));
}
// Columns: as wide as the page's lanes allow (every column the same width).
const colW = () => Math.floor(W / Math.max(1, LANES.length));
const colX = i => i * colW() + Math.floor((W - colW() * Math.max(1, LANES.length)) / 2);
// The ground line of a column (along 0): above the title strip (up), below it (down).
const groundY = () => (DIR === "up" ? FOOT - TITLE_H : HEADER + TITLE_H);
const at = k => (VERT ? X0V : X0) + k * SEG;

// The lane's frame (lines.js): where along and across land on the screen.
function frameOf(i) {
  if (VERT) return BWLines.frame(DIR, groundY(), colX(i) + Math.floor(colW() / 2));
  return BWLines.frame(DIR, FLIP ? W - 1 : 0, laneTop(i) + MAIN_Y);
}
const rowC = level => (VERT ? (level % 2 ? ROW_V : -ROW_V) * Math.ceil(level / 2) : MAIN_Y - lvl(level));
// The trunk starts within a step of the lane's start, in step with the commits, so tiles
// along it line up with the branches' (a tile a step long covers one commit on every line).
const geo = { at, trunkFrom: (VERT ? X0V : X0) % SEG, row: rowC, dev: VERT ? ROW_V : MAIN_Y - LVL[1], slant: !!PACK.slant, after: PACK.after };
function laneGeo() { return Object.assign({}, geo, { dev: VERT ? ROW_V : MAIN_Y - LVL[1] }); }

// Text placed by the frame: left-aligned at x, or ending at x (right-aligned) when the
// direction is mirrored. Returns the box [x1, x2).
function textAt(s, x, y, c, right) { const w = textW(s); const x1 = right ? x - w + 1 : x; T(s, x1, y, c); return [x1, x1 + w]; }

// ---------------------------------------------------------------- scene props
const SP = name => (window.BWScene ? BWScene.prop("lines", name) : null);
function drawLaneBackground(i) {
  const r = laneRect(i), gp = SP("ground"), ep = SP("edge");
  if (gp) gp.tile(r.x, r.y, r.w, r.h);
  else {
    const gc = ["#1a2f24", "#1c3327"][i % 2];
    R(r.x, r.y, r.w, r.h, gc);
    for (let n = 0; n < r.w * r.h / 400; n++) px(r.x + Math.floor(hr(n + i * 300) * r.w), r.y + Math.floor(hr(n * 7 + i * 31) * r.h), n % 3 ? shade(gc, 0.12) : shade(gc, -0.25));
  }
  if (ep) {
    // Bands: a strip along the lane's bottom. Columns: the strip under the repo's name at
    // the column's foot (up) or head (down, upside down), repeated to fill it when shorter.
    const eh = VERT ? Math.max(ep.h, TITLE_H) : ep.h;
    if (!VERT) ep.tile(r.x, r.y + r.h - ep.h, r.w, ep.h);
    else if (DIR === "up") ep.tile(r.x, FOOT - eh, r.w, eh);
    else { g.save(); g.translate(0, 2 * HEADER + eh); g.scale(1, -1); ep.tile(r.x, HEADER, r.w, eh); g.restore(); }
  } else if (VERT) R(r.x, DIR === "up" ? FOOT - TITLE_H : HEADER + TITLE_H - 1, r.w, 1, "#3c4a3c");
}
function laneRect(i) {
  if (VERT) return { x: colX(i), y: HEADER, w: colW(), h: FOOT - HEADER };
  return { x: 0, y: laneStart(i), w: W, h: laneH(i) };
}
// The station (the repo's building, a tree's roots...): anchor (10, lane top + 76) in a
// band, as Branch Line's; the trunk's foot (along 0) in a column. Mirrored when the lane is (left),
// upside down when it hangs from the top (down).
function stationAnchor(i) {
  if (VERT) return frameOf(i).pt(0, 0);
  return [FLIP ? W - 1 - 10 : 10, laneTop(i) + 76];
}
function drawStation(i, t, seed) {
  const sp = SP("station"), [ax, ay] = stationAnchor(i);
  if (!sp) { drawStationBuiltin(i, ax, ay); return; }
  if (FLIP) { g.save(); g.translate(2 * ax + 1, 0); g.scale(-1, 1); sp.draw(ax, ay, t, seed); g.restore(); }
  else if (DIR === "down") { g.save(); g.translate(0, 2 * ay + 1); g.scale(1, -1); sp.draw(ax, ay, t, seed); g.restore(); } // hangs from the top, like the edge
  else sp.draw(ax, ay, t, seed);
}
// Without a pack station: a plain post with a sign.
function drawStationBuiltin(i, ax, ay) {
  if (VERT) { const y = DIR === "down" ? ay + 1 : ay - 6; R(ax - 8, y, 17, 6, "#5a4a36"); R(ax - 8, DIR === "down" ? y + 5 : y, 17, 1, "#7a6650"); return; }
  const x = FLIP ? ax - 40 : ax; R(x, ay - 20, 40, 20, "#4a3a2c"); R(x, ay - 20, 40, 2, "#7a6650");
}

// ---------------------------------------------------------------- lines
// A merge as it happens (scene.merging, from app.js): a pack with .merging tiles plays
// them once along the branch, from the fork towards the join (scene.lines.merge.sweep ms
// per commit), then the branch is drawn merged. Only with display.merge_anim "" (the full
// animation) and without prefers-reduced-motion; otherwise it is merged at once.
const MERGE_PLAY = BWLines.mergePlayMs(KIT), SWEEP = (PACK.merge && PACK.merge.sweep) || 0;
const MERGE_MS = 8000; // as app.js: how long scene.merging lists a merge; the sweep is quickened to end by then
const REDUCED = !!(window.matchMedia && matchMedia("(prefers-reduced-motion: reduce)").matches);
let MERGE_NEXT = Infinity; // Date.now() ms when a merge being played ends: the lines are laid out again then
// ms per commit for branch b: the pack's sweep, or less, so the last tile has played by MERGE_MS.
function sweepOf(b) { const n = Math.max(1, b.to - b.from); return Math.min(SWEEP, Math.max(0, MERGE_MS - 500 - MERGE_PLAY) / n); }
function mergingFor(r) {
  if (!MERGE_PLAY || !SC.merging || !SC.merging.length || SC.mergeAnim || REDUCED) return null;
  return b => {
    const m = SC.merging.find(m => m.repo === r.id && m.name === b.name);
    if (!m) return null;
    const end = m.at + (b.to - b.from) * sweepOf(b) + MERGE_PLAY;
    if (Date.now() >= end) return null;
    MERGE_NEXT = Math.min(MERGE_NEXT, end);
    return m.at;
  };
}
function lanePieces(i, r) {
  const list = BWLines.pieces(r, Object.assign(laneGeo(), { merging: mergingFor(r) }));
  if (KIT) { const mv = BWLines.moving(KIT, list); for (const p of list) p.moving = mv.has(p); } // drawn every frame
  return list;
}
let PLAYING = new Set(); // branches whose .merging tiles are playing (no spark over them)
function layoutLines() {
  MERGE_NEXT = Infinity; PIECES = LANES.map((r, i) => lanePieces(i, r));
  PLAYING = new Set(); for (const l of PIECES) for (const p of l) if (p.mergeAt != null) PLAYING.add(p.b);
}
function drawLines(i, r, t, animatedOnly) {
  if (!KIT) return;
  const F = frameOf(i), list = PIECES[i].filter(p => !!p.moving === !!animatedOnly);
  const merge = animatedOnly && MERGE_NEXT < Infinity ? { now: Date.now(), step: SEG, sweep: 0 } : null;
  if (!merge) { BWLines.drawTiles(KIT, F, list, t, {}); return; }
  // Each merging branch at its own sweep (quickened for a long branch).
  for (const p of list) { merge.sweep = p.b ? sweepOf(p.b) : 0; BWLines.drawTiles(KIT, F, [p], t, { merge }); }
}

// ---------------------------------------------------------------- names
function branchPoints(i, r, b) {
  const F = frameOf(i), cp = b.parent === "develop" && r.develop ? laneGeo().dev : 0, cr = rowC(b.level);
  const rise = PACK.slant ? Math.abs(cr - cp) : 0; // slanted risers reach the row this much further along
  return { F, cp, cr, af: at(b.from), bendA: at(b.from) + rise, at: at(b.to), side: cr >= 0 ? 1 : -1, tip: F.pt(at(b.to), cr), fork: F.pt(at(b.from), cp), bend: F.pt(at(b.from) + rise, cr) };
}
// Room for text beside a column's row, outward: from x to the column's edge.
function sideRoom(i, x, side) { return side > 0 ? colX(i) + colW() - 3 - x : x - colX(i) - 3; }

function drawRepoTitle(i, r) {
  const nick = r.nick, live = r.live + " live" + (r.hidden ? ", " + r.hidden + " not shown" : "");
  if (VERT) { // the column's foot (up) or head (down): the name in large letters when it fits, then how many are live
    const x = colX(i) + 4, w = colW() - 8, y = DIR === "up" ? FOOT - TITLE_H + 2 : HEADER + 2;
    const name = nick || r.name, big = textW(name) * 2 <= w;
    if (big) T2(name, x, y, "#f4f7fb"); else T(fitText(name, w), x, y + 4, "#f4f7fb");
    const tag = r.tags && r.tags.length ? "  \u2691 " + r.tags[r.tags.length - 1].label : "";
    // markers.js: more open PRs than display.markers.wip_limit: the WIP sign follows the
    // live count, and the newest tag gets what is left.
    const wip = r.markers && r.markers.wip, ww = wip ? BWMarkers.wipW(wip) : 0;
    if (wip && textW(live) + 6 + ww <= w) {
      let x2 = x + T(live, x, y + 19, "#8d97ad") + 6;
      BWMarkers.drawWip(wip, x2, y + 19); x2 += ww;
      if (tag && x + w - x2 >= textW("  \u2691 v1..")) T(fitText(tag, x + w - x2), x2, y + 19, "#8d97ad");
    } else T(fitText(live + tag, w), x, y + 19, "#8d97ad");
    return;
  }
  const top = laneStart(i), xL = FLIP ? W - 9 : 8;
  // Large letters up to 110 px of text, and short of the first top-row branch name (its
  // label is at the title's height when the branch leaves the trunk early).
  let room = 110;
  for (const b of r.branches) if (b.level >= 2) room = Math.min(room, Math.floor((at(b.from) + 4 - 8 - 6) / 2));
  const name = fitText(nick || r.name, Math.max(30, room)), nw = textW(name) * 2;
  T2(name, FLIP ? xL - nw + 1 : xL, top + 4, "#f4f7fb");
  // The second line reads left to right either way: right-aligned as a whole when mirrored.
  const s1 = nick ? fitText(r.name, 180) : "", w = (s1 ? textW(s1) + 8 : 0) + textW(live);
  let x = FLIP ? xL - w + 1 : xL;
  const x1 = x;
  if (s1) x += T(s1, x, top + 25, "#7b86a2") + 8;
  x += T(live, x, top + 25, "#8d97ad");
  // markers.js: more open PRs than display.markers.wip_limit. The sign follows the line
  // (mirrored: goes before it), only where it stays clear of the rows above the first,
  // whose risers cross this line's height.
  const wip = r.markers && r.markers.wip;
  if (!wip) return;
  const ww = BWMarkers.wipW(wip), forks = r.branches.filter(b => b.level >= 2).map(b => frameOf(i).pt(at(b.from), 0)[0]);
  if (!FLIP) { if (x + 8 + ww <= Math.min(W - 4, ...forks.map(f => f - 4))) BWMarkers.drawWip(wip, x + 8, top + 25); }
  else if (x1 - 8 - ww >= Math.max(4, ...forks.map(f => f + 4))) BWMarkers.drawWip(wip, x1 - 8 - ww, top + 25);
}
function drawTrunkName(i, r) {
  if (VERT) return; // a column's trunk is named by its repo
  const F = frameOf(i), p = F.pt(114, MAIN_Y - 64);
  textAt(fitText(r.trunk, 100), p[0], p[1], "#9aa5bd", FLIP);
}
// A tag's plate on the strip under the trunk (bands): { x1, w, y, label }. A tag with a
// published release (markers.js) is a little station: no flag, room for its lamp.
function tagBox(i, tg) {
  const label = tg.release ? tg.label : "\u2691 " + tg.label, w = textW(label) + 12 + (tg.release ? 9 : 0), p = frameOf(i).pt(at(tg.at), 0);
  return { x1: FLIP ? p[0] - 8 : p[0] + 8 - w, w, y: p[1] + 7, label };
}
function drawTags(i, r) {
  if (VERT) { // the newest tag is in the column's title strip; releases also stand on the trunk
    for (const tg of r.tags || []) if (tg.release) drawReleaseOnTrunk(i, r, tg);
    return;
  }
  for (const tg of r.tags || []) {
    const b = tagBox(i, tg);
    if (tg.release) { drawReleasePlate(b.x1, b.y, b.w, b.label, tg, FLIP); continue; }
    R(b.x1, b.y, b.w, 11, "#8f897c"); R(b.x1, b.y, b.w, 1, "#e8c15a"); R(b.x1, b.y + 10, b.w, 1, "#5f5a50");
    T(b.label, b.x1 + 6, b.y + 2, "#2a2010");
  }
}
// markers.js: a release's plate, as Branch Line's release station: cream, with a red
// canopy edge and a station lamp at the end away from the trunk point (pre-release: a teal
// canopy and a dark lamp). lampRight: the lamp at the right end (mirrored lanes).
function drawReleasePlate(x1, y, w, label, tg, lampRight) {
  const canopy = tg.pre ? "#2f7262" : "#b8322a", hi = tg.pre ? "#5fbfa2" : "#e0675c", x2 = x1 + w;
  R(x1, y, w, 11, "#d8cfb8"); R(x1, y + 10, w, 1, "#7a6f58");
  R(x1, y, 1, 11, "#8f8470"); R(x2 - 1, y, 1, 11, "#8f8470");
  for (let x = x1; x < x2; x += 4) { R(x, y, Math.min(2, x2 - x), 2, canopy); if (x + 2 < x2) R(x + 2, y, Math.min(2, x2 - x - 2), 2, hi); }
  const lx = lampRight ? x2 - 6 : x1 + 5;
  R(lx, y + 3, 1, 7, "#3a3530"); R(lx - 1, y + 2, 3, 2, tg.pre ? "#4a5266" : "#ffcf6e");
  T(label, lampRight ? x1 + 5 : x1 + 10, y + 2, tg.pre ? "#1d4b40" : "#5a1e14");
}
// Columns: a release's plate on the trunk at its commit. It reaches out over a side of
// the trunk with no line, worker or name at that height; with both sides taken it is
// centred, over the rows' lines but short of their names, its label cut to fit.
function drawReleaseOnTrunk(i, r, tg) {
  const F = frameOf(i), a = at(tg.at), q = F.pt(a, 0), cx = q[0];
  const taken = { 1: false, "-1": false }, near = (a1, a2) => a2 >= a - 8 && a1 <= a + 8;
  if (r.develop && near(at(r.develop.from), at(r.develop.to) + 8)) taken[1] = true;
  for (const b of r.branches) {
    const P = branchPoints(i, r, b), open = !b.merged && (b.who || b.state === "none");
    if (near(P.af - 2, P.at + (open ? 34 : 8))) taken[P.side] = true;
  }
  const lo = colX(i) + 4, hi = colX(i) + colW() - 4;
  let x1, maxW;
  if (!taken[1]) { x1 = cx - 4; maxW = hi - x1; }
  else if (!taken[-1]) { x1 = null; maxW = cx + 5 - lo; }
  else maxW = 2 * (ROW_V + 4);
  const label = fitText(tg.label, Math.max(12, maxW - 21)), w = textW(label) + 21;
  if (x1 == null) x1 = taken[1] && taken[-1] ? cx - Math.floor(w / 2) : cx + 5 - w;
  drawReleasePlate(x1, q[1] - 5, w, label, tg, !taken[1]); // the lamp at the end away from the trunk
}
// markers.js: the lane's milestone signpost, at the trunk's far (future) end.
// Bands: on the strip under the trunk, at the lane's far end, clear of the tags.
// Columns: just past the trunk's end, across it, clear of the workers, names and lines
// beside it; left out when there is no room.
const MS_PAL = { plate: "#2a2216", edge: "#7a5a30", ink: "#f0e6c8", dim: "#c8b890" };
function drawMilestoneSign(i, r) {
  const m = r.markers && r.markers.milestone; if (!m) return;
  if (VERT) { drawMilestoneColumn(i, r, m); return; }
  const y = frameOf(i).pt(0, 0)[1] + 7, far = FLIP ? 16 : W - 16;
  let near = FLIP ? W - 1 - X0 : X0;
  for (const tg of r.tags || []) { const b = tagBox(i, tg); near = FLIP ? Math.min(near, b.x1 - 8) : Math.max(near, b.x1 + b.w + 8); }
  const f = BWMarkers.milestoneFit(m, FLIP ? near - far : far - near); if (!f) return;
  const x = FLIP ? far : far - f.w;
  R(x + 4, y + 11, 1, 2, "#5a4a36"); R(x + f.w - 5, y + 11, 1, 2, "#5a4a36");
  BWMarkers.drawMilestone(m, f, x, y, MS_PAL, 11);
}
function drawMilestoneColumn(i, r, m) {
  const F = frameOf(i), cx = F.pt(0, 0)[0], H = 11, te = at(r.commits);
  // What stands beside the trunk: each line (with its end tile), each worker past its
  // tip (pet, speech bubble, name tag) and each name, as along ranges each blocking its
  // side of the column outward from just short of its row.
  const blocks = [], side = c => (c >= 0 ? 1 : -1);
  const block = (a1, a2, c) => blocks.push({ a1, a2, s: side(c), x: cx + c - side(c) * 10 });
  if (r.develop) block(at(r.develop.from), at(r.develop.to) + 8, laneGeo().dev);
  for (const b of r.branches) {
    const P = branchPoints(i, r, b), open = !b.merged && (b.who || b.state === "none");
    block(P.af - 2, P.at + (open ? 34 : 8), P.cr);
  }
  const lim = DIR === "up" ? F.pt(0, 0)[1] - HEADER - 2 : FOOT - 2 - F.pt(0, 0)[1]; // the most along the column allows
  let a1 = te + 10;
  for (let tries = 0; tries < 6 && a1 + H <= lim; tries++) {
    let L = colX(i) + 4, Rr = colX(i) + colW() - 4, past = -1;
    for (const k of blocks) {
      if (k.a2 < a1 || k.a1 > a1 + H) continue;
      if (k.s > 0) Rr = Math.min(Rr, k.x - 2); else L = Math.max(L, k.x + 2);
      past = Math.max(past, k.a2 + 2);
    }
    const f = L < cx && Rr > cx ? BWMarkers.milestoneFit(m, Rr - L) : null;
    if (f) {
      const x = Math.max(L, Math.min(Rr - f.w, cx - Math.floor(f.w / 2)));
      const ya = F.pt(a1, 0)[1], yb = F.pt(a1 + H - 1, 0)[1];
      BWMarkers.drawMilestone(m, f, x, Math.min(ya, yb), MS_PAL, H);
      return;
    }
    if (past <= a1) return;
    a1 = past;
  }
}
function drawDevelopName(i, r) {
  const d = r.develop, F = frameOf(i), c = laneGeo().dev, s = (d.name || "develop") + (d.ahead ? " \u00b7 " + d.ahead : "");
  if (VERT) {
    const p = F.pt(at(d.from) + (PACK.slant ? Math.abs(c) : 0) + 4, c), x = p[0] + 6, y = DIR === "up" ? p[1] - 9 : p[1];
    T(fitText(s, sideRoom(i, x, 1)), x, y, "#8fe3c6");
    return;
  }
  const p = F.pt(at(d.from) + 4, c);
  textAt(fitText(s, 160), p[0], p[1] - 19, "#8fe3c6", FLIP);
}
// A branch's name, beside its line near where it leaves its parent.
function drawBranchLabel(i, r, b) {
  const P = branchPoints(i, r, b), name = b.label || b.name || "";
  const merged = b.merged ? (b.mergingNow ? "\u2713 merged" : b.style === "squash" ? "\u2713 squashed" : b.style === "rebase" ? "\u2713 rebased" : "\u2713") : "";
  const col = b.merged ? (b.mergingNow ? "#d6dceb" : "#7c879f") : b.state === "none" ? "#a3acc0" : "#f0f3f8";
  let s = merged ? name + " " + merged : name;
  if (!b.merged && localText(b)) s += " " + localText(b);
  // markers.js: an open branch's markers follow its name, in the room the name leaves.
  const marks = !b.merged && b.marks && b.marks.length ? b.marks : null;
  if (VERT) {
    // Beside the row where it starts running along the column: past a slanted riser's bend.
    const p = P.F.pt(P.bendA + 4, P.cr), x0 = P.side > 0 ? p[0] + 7 : p[0] - 7, y = DIR === "up" ? p[1] - 9 : p[1];
    const room = sideRoom(i, x0, P.side);
    if (marks) { const fit = BWMarkers.fitBranch(marks, textW(s), Math.min(40, Math.max(20, room)), room); nameMarks(BWMarkers.fitName(s, fit.nameMax), fit.marks, x0, y, col, P.side < 0); return; }
    s = fitText(s, Math.max(20, room));
    const b0 = textAt(s, x0, y, col, P.side < 0);
    b._labelEnd = b0;
    return;
  }
  const p = P.F.pt(P.af + 4, P.cr), room = Math.max(50, Math.abs(P.tip[0] - p[0]) + 4);
  if (marks) {
    // The markers stop short of the CI lamp (drawBranchDyn), which stands a little before the tip
    // (or where the pack's scene.lines.lamp moves it).
    const lampA = b.ci && b.state !== "none" ? Math.min(P.at, Math.max(P.af + 10, P.at - 14 + ((PACK.lamp || {}).along || 0)) - 4) : P.at;
    const fit = BWMarkers.fitBranch(marks, textW(s), 50, lampA - (P.af + 4));
    nameMarks(BWMarkers.fitName(s, fit.nameMax), fit.marks, p[0], p[1] - 19, col, FLIP);
    return;
  }
  if (merged) s = fitText(name, (FLIP ? p[0] : W - p[0]) - 6 - textW(merged)) + " " + merged; // up to the lane's end
  else s = fitText(s, room);
  textAt(s, p[0], p[1] - 19, col, FLIP);
}
// A branch's name and its markers on one text line, running outward from the fork: from
// x to the right, or (right) the name ending at x and the markers before it, the most
// important next to the name.
function nameMarks(s, marks, x, y, col, right) {
  if (!right) { BWMarkers.drawMarks(marks, x + T(s, x, y, col), y, Infinity); return; }
  const x1 = x - textW(s) + 1;
  T(s, x1, y, col);
  BWMarkers.drawMarks(marks.slice().reverse(), x1 - BWMarkers.GAP - BWMarkers.marksW(marks), y, Infinity);
}
// Name, OS and remote marker beside the worker; a second line for asleep / your turn.
function tagSpot(i, r, b) {
  const P = branchPoints(i, r, b), [xt, yt] = P.tip;
  if (VERT) {
    const right = P.side > 0, x = right ? xt + 12 : xt - 12, y = DIR === "up" ? yt - 15 : yt + 4;
    return { x, y, y2: y + 10, right: !right, room: sideRoom(i, x, P.side) };
  }
  return { x: FLIP ? xt - 31 : xt + 31, y: yt - 9, y2: yt + 3, right: FLIP, room: 400 };
}
function drawNameTag(i, r, b, walking) {
  if (!b.who || b.merged || b.state === "none") return;
  const s = tagSpot(i, r, b);
  // The OS as a word (display.os_marks "text") is wider than the icon: the name gives way
  // to it, and in a column too narrow for both the word goes.
  const plus = b.extra ? 4 + textW("+" + b.extra) : 0;
  let os = b.os, osW = osMarkW(os);
  if (osW > 9 && s.room < 24 + 3 + osW + (b.remote ? 10 : 0) + plus) { os = null; osW = 0; }
  let line = b.anon ? "" : fitText(b.who, Math.max(24, s.room - (osW > 9 ? 15 + osW + plus : 24)));
  // Drawn as one run: name, OS chip, cloud, +n. Right-aligned runs are measured first.
  const w = (line ? textW(line) + 3 : 0) + osW + (b.remote ? 10 : 0) + plus;
  let x = s.right ? s.x - w + 1 : s.x;
  if (line) x += T(line, x, s.y, b.color) + 3;
  x = osChip(x, s.y - 1, os);
  if (b.remote) { x += 3; x = cloud(x, s.y + 1); }
  if (b.extra) { x += 4; x += T("+" + b.extra, x, s.y, "#9aa5bb"); }
  if (walking) return;
  const st = b.state === "asleep" ? "asleep" : b.state === "idle" ? "your turn" : null;
  if (!st) return;
  const plugW = b.state === "asleep" ? 15 : 0;
  let txt = !b.since ? st : st + " " + b.since;
  if (textW(txt) + plugW > s.room) txt = textW(st) + plugW <= s.room ? st : fitText(txt, Math.max(20, s.room - plugW)); // a narrow column: drop the time first
  const w2 = textW(txt) + plugW;
  let x2 = s.right ? s.x - w2 + 1 : s.x;
  if (b.state === "asleep") x2 = plug(x2, s.y2 + 2) + 3;
  T(txt, x2, s.y2, "#97a1b7");
}
function drawIdleNote(i, r, b) {
  const s = tagSpot(i, r, b), txt = b.idleText != null ? b.idleText : "no session" + (b.since ? " " + b.since : "");
  if (!txt) return;
  const P = branchPoints(i, r, b);
  if (VERT) { const x = P.side > 0 ? P.tip[0] + 6 : P.tip[0] - 6; textAt(fitText(txt, Math.max(20, sideRoom(i, x, P.side))), x, s.y + 6, "#8d97ad", P.side < 0); return; }
  textAt(txt, FLIP ? P.tip[0] - 12 : P.tip[0] + 12, P.tip[1] - 9, "#8d97ad", FLIP);
}

// ---------------------------------------------------------------- workers
// The pet box's top-left for a worker at a branch's tip.
function petAt(i, r, b) {
  const [xt, yt] = branchPoints(i, r, b).tip;
  if (VERT) return [xt - 9, DIR === "up" ? yt - 17 : yt + 3];
  return [FLIP ? xt - 21 : xt + 3, yt - 10];
}
function bubble(x, y, w, h) {
  R(x, y, w, h, "#0c0f17"); R(x + 1, y + 1, w - 2, h - 2, "#fff8dc");
  R(x + 2, y + h, 2, 1, "#0c0f17"); px(x + 2, y + h - 1, "#fff8dc"); px(x + 3, y + h - 1, "#fff8dc"); px(x + 2, y + h + 1, "#0c0f17");
}
function lamp(x, y, state, t) {
  R(x - 2, y - 3, 5, 7, "#141822");
  let c = state === "pass" ? "#6ee07a" : state === "running" ? "#ffc23d" : "#ff5a52";
  if (state !== "pass" && Math.floor(t * 3) % 2) c = shade(c, -0.45);
  R(x - 1, y - 2, 3, 3, c); px(x - 1, y - 2, shade(c, 0.6));
}
function drawBranchDyn(i, r, b, t, seed) {
  BWWorkers.forSession(b.worker, b.agent);
  const P = branchPoints(i, r, b), hc = b.who ? b.color : null;
  if (b.ci && !b.merged && b.state !== "none") { // a lamp beside the line, a little before the tip
    // The pack may shift it (scene.lines.lamp) off its own tip art: along + is towards the tip, across + away from the line.
    const ls = PACK.lamp || {}, out = (VERT ? 8 : 9) + (ls.across || 0);
    const p = P.F.pt(Math.max(P.af + 10, P.at - 14 + (ls.along || 0)), P.cr), off = VERT ? [P.side * -out, 0] : [0, -out];
    lamp(p[0] + off[0], p[1] + off[1], b.ci, t + seed);
  }
  if (b.state === "working" && !b.merged && !(KIT && KIT.has("end.working"))) { // sparks at the tip
    const k = Math.floor((t + seed) * 6) % 4, [x, y] = P.tip;
    px(x + [1, -1, 2, 0][k], y + [-2, 1, 0, 2][k], "#fff1a8"); px(x + [-2, 2, 0, 1][k], y + [0, -1, 2, -2][k], "#ffd75a");
  }
  if (b.helpers && b.state === "working" && hc) { // sub-agents pace along the branch
    const a1 = P.af + (VERT ? 22 : 40), a2 = Math.max(a1 + 8, P.at - 26);
    for (let h = 0; h < b.helpers; h++) {
      const L = a2 - a1, d = ((t + h * (L / 12) + seed) * 12) % (2 * L), fwd = d < L, p = P.F.pt(Math.round(fwd ? a1 + d : a2 - (d - L)), P.cr);
      const dir = VERT ? 1 : (fwd ? 1 : -1) * P.F.sa;
      drawMiniL(p[0] - 5, p[1] - (VERT ? 5 : 12), hc, t, h + seed, fwd, dir);
    }
  }
  if (!hc || b.state === "none" || b.merged || b._walking) return;
  const [pxx, pyy] = petAt(i, r, b);
  // Going left, the worker faces its work: drawn mirrored inside its 19 px box.
  const drawPetL = FLIP ? (x, y, c, pose, tt, sd) => { g.save(); g.translate(2 * x + 19, 0); g.scale(-1, 1); window.drawPetL(x, y, c, pose, tt, sd); g.restore(); } : window.drawPetL;
  if (b.state === "waiting") {
    if (Math.floor(t * 2) % 2 === 0) { g.fillStyle = "rgba(255,216,74,0.16)"; g.fillRect(pxx - 9, pyy - 9, 33, 26); }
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
function mergeAge(r, b) {
  const m = SC && SC.merging && SC.merging.find(m => m.repo === r.id && m.name === b.name);
  return m ? (Date.now() - m.at) / 1000 : null;
}
function drawMergeDyn(i, r, b, t) {
  const P = branchPoints(i, r, b), j = P.F.pt(P.at, P.cp);
  const age = SC.mergeAnim || PLAYING.has(b) ? null : mergeAge(r, b); // the pack's own .merging tiles replace the spark
  if (age != null && age < 3) { // a spark runs from the fork, along the branch and back into its parent
    const pts = [P.fork, P.bend, P.tip, j], L = pathLen(pts), q = pathAt(pts, Math.min(1, age / 2.4) * L);
    R(q.x - 1, q.y - 1, 3, 3, "#fff6c8"); px(q.x, q.y, "#ffffff");
  }
  if (b.mergingNow && SC.mergeAnim !== "none") {
    const p = (t % 2.6) / 2.6, rr = laneRect(i);
    for (let k = 0; k < 22; k++) {
      const vx = (hr(k) - 0.5) * 50, vy = -24 - hr(k + 9) * 30, tau = p * 1.5, cx = j[0] + vx * tau, cy = j[1] - 8 + vy * tau + 36 * tau * tau;
      if (cx > rr.x && cx < rr.x + rr.w && cy > rr.y && cy < rr.y + rr.h) R(cx, cy, k % 3 ? 1 : 2, k % 3 ? 1 : 2, ["#ffd84a", "#6ee07a", "#4fb3ff", "#ff7fb0", "#c27bff"][k % 5]);
    }
  }
}

// ---------------------------------------------------------------- walking (motion.js)
// Routes along the lines, in pet-box top-left coordinates.
const PET_CX = 9;
const petOn = p => (VERT ? { x: p[0] - PET_CX, y: p[1] - 15 } : { x: p[0] - PET_CX, y: p[1] - 10 });
function hub(i) { return petOn(frameOf(i).pt(VERT ? 4 : 110, 0)); }
function doorRoute(i) {
  const sp = SP("station"), [ax, ay] = stationAnchor(i), d = sp && sp.door ? sp.door : [0, 0];
  const door = { x: ax + (FLIP ? -d[0] : d[0]) - PET_CX, y: ay + d[1] - 14 };
  return [door, hub(i)];
}
function spotOf(i, r, b) {
  const P = branchPoints(i, r, b), [x, y] = petAt(i, r, b), route = [{ x, y }, petOn(P.bend), petOn(P.fork)];
  if (b.parent === "develop" && r.develop) route.push(petOn(P.F.pt(at(r.develop.from), laneGeo().dev)), petOn(P.F.pt(at(r.develop.from), 0)));
  route.push(hub(i));
  return { key: r.id + "|" + b.name, x, y, route, home: doorRoute(i) };
}
const hasWorker = b => !!(b.who && b.state !== "none" && !b.merged);
function stepLane(i, r, t) {
  r.branches.forEach((b, n) => {
    b._walking = false;
    if (!hasWorker(b) || !window.BWMotion) return;
    const sp = spotOf(i, r, b), seed = i * 1.7 + n * 0.9;
    const tag = (x, y) => { g.save(); g.translate(x - sp.x, y - sp.y); drawNameTag(i, r, b, true); g.restore(); };
    b._walking = BWMotion.at(b.sid, sp, { hc: b.color, worker: b.worker, agent: b.agent, seed, tag }, t);
  });
}

// ---------------------------------------------------------------- footer: recent events and odd jobs
const YX = PORT ? 6 : W - 356, YW = W - YX - 6;
let YT = 0, YB = H, YGROUND = H - 34, TK = 0;
const YHOUSE_X = YX + 4, YARD_DOOR_X = 15;
const slotX = n => YX + 38 + n * 104;
let RAILB = null; // Branch Line's built-in odd-job props (its exported drawing), when the pack has none
function railBuiltin() { if (!RAILB && RENDERERS.rail) RAILB = RENDERERS.rail(W0, H0, { portrait: PORT }).builtin; return RAILB; }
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
function drawYardSky() {
  R(YX, YT + 3, YW, YB - YT - 6, "#0e1628");
  for (let n = 0; n < 20; n++) px(YX + 4 + Math.floor(hr(n) * (YW - 8)), YT + 5 + Math.floor(hr(n + 40) * 16), "#3b4870");
}
function drawYardHouse(x, G) {
  R(x + 3, G - 19, 24, 19, "#4a3526"); R(x + 4, G - 18, 22, 18, "#8a6242");
  for (let y = G - 15; y < G; y += 4) R(x + 4, y, 22, 1, "#76523a");
  for (let k = 0; k < 10; k++) R(x + k * 1.5 | 0, G - 20 - k, 30 - 2 * (k * 1.5 | 0), 1, k % 2 ? "#a33b2b" : "#c0503a");
  R(x + 11, G - 12, 8, 12, "#2a1c12"); R(x + 12, G - 11, 6, 11, "#5a3c24"); R(x + 16, G - 6, 1, 2, "#e2c070");
  R(x + 5, G - 15, 5, 5, "#ffd970"); R(x + 7, G - 15, 1, 5, "#c99a3a"); R(x + 5, G - 13, 5, 1, "#c99a3a");
}
function drawYardStatic(sc) {
  drawYardSky();
  const sw = textW("ODD JOBS") + 10;
  R(YX + 5, YT + 5, sw + 2, 14, "#3f2f20"); R(YX + 6, YT + 6, sw, 12, "#7a5c3e"); R(YX + 6, YT + 6, sw, 1, "#93714d");
  T("ODD JOBS", YX + 11, YT + 8, "#f6e7c8");
  T(sc.oddMore ? "+" + sc.oddMore + " more outside the repos" : "outside the listed repos", YX + sw + 14, YT + 8, "#7c87a3");
  R(YX, YGROUND, YW, 1, "#eef4fa"); R(YX, YGROUND + 1, YW, 4, "#c3d0de");
  drawYardHouse(YHOUSE_X, YGROUND);
  (sc.oddjobs || []).forEach((j, n) => {
    const sx = slotX(n), G = YGROUND, sp = SP(j.kind), rb = railBuiltin();
    if (sp) { if (!sp.animated) sp.draw(sx, G - 1, 0, 0); }
    else if (rb && rb[j.kind]) rb[j.kind](sx, G - 1);
    let x = sx + 4;
    if (!j.anon) x += T(fitText(j.who, oddNameW(j.os, 80)), x, G + 8, j.color) + 3;
    osChip(x, G + 7, j.os);
    T(j.where, sx + 4, G + 20, "#8d97ad");
  });
}
function stepYard(sc, t) {
  const wy = YGROUND - 15;
  (sc.oddjobs || []).forEach((j, n) => {
    j._walking = false;
    if (!window.BWMotion) return;
    const wx = slotX(n) + 44, door = { x: YHOUSE_X + YARD_DOOR_X - PET_CX, y: wy };
    j._walking = BWMotion.at(j.sid, { key: "odd|" + j.where, x: wx, y: wy, route: [{ x: wx, y: wy }, door], home: [door], area: "yard" }, { hc: j.color, worker: j.worker, agent: j.agent, seed: n * 1.1 + 0.3 }, t);
  });
}
function drawYardDyn(sc, t) {
  const poses = { snowman: "pat", birdhouse: "hammer", rocket: "wrench" };
  (sc.oddjobs || []).forEach((j, n) => {
    const sp = SP(j.kind);
    if (sp && sp.animated) sp.draw(slotX(n), YGROUND - 1, t, n * 1.1 + 0.3);
    BWWorkers.forSession(j.worker, j.agent);
    if (!j._walking) drawPetL(slotX(n) + 44, YGROUND - 15, j.color, j.state === "asleep" ? "asleep" : poses[j.kind] || "hammer", t, n * 1.1 + 0.3);
  });
}

// ---------------------------------------------------------------- static layer
function drawLaneStatic(i, r) {
  const anim = SP("station") && SP("station").animated; // animated: drawn every frame instead
  if (!VERT && !anim) drawStation(i, 0, 0);
  drawLines(i, r, 0, false);
  if (VERT && !anim) drawStation(i, 0, 0);
  drawTags(i, r);
  drawMilestoneSign(i, r);
  drawRepoTitle(i, r);
  drawTrunkName(i, r);
  if (r.develop) drawDevelopName(i, r);
  r.branches.forEach(b => {
    drawBranchLabel(i, r, b);
    if (!b.merged && b.state === "none") drawIdleNote(i, r, b);
  });
}
function drawEmpty() {
  drawMessage(W, FOOT, HEADER, emptyMessage(SC, ["No repos on the board yet.", "Add repos on the settings page and they appear here, one lane per repo."]));
}
let snowFor = null;
function snowOn() { const m = SC && SC.snow; return m === "on" || (m !== "off" && !!window.BWScene && BWScene.weather("lines") === "snow"); }
function snowRegions() {
  const out = LANES.map((r, i) => laneRect(i));
  if (HAS_YARD) out.push({ x: YX, y: YT + 3, w: YW, h: YB - YT - 8 });
  return out;
}
function snowMasks() {
  // In scene pixels, whatever the detail level: snow falls on scene pixels.
  const mk = () => { const c = document.createElement("canvas"); c.width = W; c.height = H; return c; };
  const bg = mk(), solid = mk();
  withCtx(bg.getContext("2d"), () => { g.imageSmoothingEnabled = false; R(0, 0, W, H, "#0d1222"); LANES.forEach((r, i) => drawLaneBackground(i)); R(0, FOOT, W, H - FOOT, "#0a0e1a"); if (HAS_YARD) drawYardSky(); });
  withCtx(solid.getContext("2d"), () => { g.imageSmoothingEnabled = false; g.drawImage(STATIC, 0, 0, W, H); });
  return { bg, solid };
}
function buildStatic() {
  const c = document.createElement("canvas"); c.width = W * D; c.height = H * D;
  withCtx(c.getContext("2d"), () => {
    g.setTransform(D, 0, 0, D, 0, 0); g.imageSmoothingEnabled = false;
    R(0, 0, W, H, "#0d1222");
    if (!LANES.length) drawEmpty();
    LANES.forEach((r, i) => drawLaneBackground(i));
    LANES.forEach((r, i) => drawLaneStatic(i, r));
    R(0, FOOT, W, H - FOOT, "#0a0e1a"); R(0, FOOT, W, 1, "#26304c");
    if (TK > FOOT) R(0, TK, W, 1, "#26304c");
    drawTicker(SC, TICKER_W);
    if (HAS_YARD) drawYardStatic(SC);
  });
  return c;
}

// ---------------------------------------------------------------- public
let HEADER_PEOPLE_X = 140;
function logo(x, y) { // a little fork: a line with a branch leaving it
  R(x, y + 10, 18, 3, "#8e6a3e"); R(x + 7, y + 3, 3, 8, "#8e6a3e"); R(x + 7, y + 3, 9, 3, "#8e6a3e"); R(x + 15, y + 1, 3, 3, "#6ee07a"); R(x + 16, y + 9, 3, 3, "#6ee07a");
}
function drawHeader(t, sc) { HEADER_PEOPLE_X = drawHeaderBar(t, sc, { W, h: HEADER, row2: HEADER_ROW2, name: (window.BWScene && BWScene.packName && BWScene.packName()) || "BRANCHWALL", big: true, logo, logoW: 18 }); }

function setScene(sc) {
  setGap(sc);
  SC = sc;
  LANES = sc.lanes || [];
  HAS_YARD = !!(sc.oddjobs && sc.oddjobs.length);
  TICKER_W = HAS_YARD && !PORT ? YX - 14 : W - 12;
  FOOT = footFor(sc);
  YT = FOOT; YB = PORT ? Math.min(H, FOOT + YARD_H) : H; YGROUND = YB - 34; TK = PORT && HAS_YARD ? YB : FOOT;
  layoutLines();
  STATIC = buildStatic();
}
function render(ctx, t, overlay) {
  g = ctx;
  if (!STATIC) { R(0, 0, W, H, "#0d1222"); drawHeader(t, { title: " " }); drawMessage(W, H, HEADER, overlay.waiting || ["Connecting..."]); drawOfflineChip(W, 31, overlay.offline); return; }
  if (Date.now() >= MERGE_NEXT) { layoutLines(); STATIC = buildStatic(); } // a merge has played: it is merged now
  g.drawImage(STATIC, 0, 0, W, H);
  LANES.forEach((r, i) => {
    drawLines(i, r, t, true);
    const sp = SP("station");
    if (sp && sp.animated) drawStation(i, t, i * 0.6);
  });
  if (window.BWMotion) BWMotion.begin("rail", SC, W, H);
  LANES.forEach((r, i) => stepLane(i, r, t));
  if (HAS_YARD) stepYard(SC, t);
  LANES.forEach((r, i) => r.branches.forEach(b => { if (!b._walking) drawNameTag(i, r, b); }));
  LANES.forEach((r, i) => r.branches.forEach((b, n) => { if (b.merged) drawMergeDyn(i, r, b, t); else drawBranchDyn(i, r, b, t, i * 1.7 + n * 0.9); }));
  if (HAS_YARD) drawYardDyn(SC, t);
  if (window.BWMotion) BWMotion.end(t);
  if (window.BWSnow && snowOn()) {
    if (snowFor !== STATIC) { const m = snowMasks(); BWSnow.setScene(m.solid, m.bg, snowRegions(), 1.5); snowFor = STATIC; }
    BWSnow.step(t); BWSnow.draw(g);
  }
  if (SC.events && SC.events.length && Math.floor(t * 2) % 2 === 0) { g.fillStyle = "rgba(255,216,74,0.10)"; g.fillRect(6, TK + 19, TICKER_W - 8, 12); }
  if (SC.evening) { g.fillStyle = "rgba(4,6,22,0.32)"; g.fillRect(0, HEADER, W, FOOT - HEADER); }
  drawHeader(t, SC);
  drawOfflineChip(W, 31, overlay.offline);
}
// What a W x H canvas holds, for the adapter. Bands: one slot per SEG px of width, one
// lane unit per LANE_H px of height, as Branch Line. Columns: slots up the column's height,
// one lane unit per COL_MIN px of width; names beside the lines (adapter opts.side).
const FOOT_H = FOOT0;
function layoutFor(w, h) {
  if (!VERT) { // tip: px a slot, the room right of the last slot and where the name tag starts, for the adapter
    const slots = Math.floor((w - X0 - 138) / SEG);
    return { slots, pageUnits: PAGE_U0 + (h - H0) / LANE_H, tip: { step: SEG, room: w - 2 - at(slots), dx: 9 } };
  }
  const along = h - HEADER - FOOT_H - TITLE_H - TIP_ROOM - X0V;
  return {
    slots: Math.max(16, Math.floor(along / SEG) - 1), pageUnits: Math.max(1, w / COL_MIN), pageUnitsMin: 1,
    side: { label: 16 / SEG, tag: 26 / SEG, tag2: 26 / SEG },
  };
}
return { W, H, W0, H0, portrait: PORT, direction: DIR, vertical: VERT, scale: 2, detail: D, layoutFor, header: HEADER, footFor, foot0: FOOT0, setScene, render };
};
// One renderer per direction, so app.js can switch between them as styles.
for (const d of ["right", "up", "down", "left"]) RENDERERS["lines-" + d] = (w, h, o) => RENDERERS.lines(w, h, Object.assign({}, o, { direction: d }));
