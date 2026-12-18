"use strict";
// lines.js: the scene engine's line layout, shared by every scene style.
//
// A lane's lines (the trunk, develop, each branch and how it leaves and rejoins its
// parent) are laid out once in direction-free terms: "along" the trunk (a, in the
// scene's pixels from the lane's start) and "across" it (c, from the trunk; + is the
// side the rows go to, and with rows on both sides of the trunk, odd rows on + and
// even rows on -). The result is a list of pieces, each one kind of line part:
//
//   straight  a run along a line: the trunk, develop or a branch's row
//   riser     a run across, between a parent line and a branch's row (slanted: diagonal)
//   fork      where a branch leaves its parent, on the parent
//   bend      where a branch's riser turns to run along its row
//   rejoin    where a merged branch's row turns back towards its parent
//   join      where a merged branch (or a release from develop) meets its parent
//   end       a line's open tip
//   joint     a commit on a line
//   fill      after a merge ("fill" mode): the area the merged branch covered
//
// Each piece says which line it belongs to (trunk, develop, branch, release) and the
// branch's state: open, working (its session is building), stale (no session),
// local (only on someone's computer), merged, lifted (merged by squash or rebase);
// a stale or working branch that is also local says so (local: true). A branch merged
// moments ago (geo.merging) is "merging" while the pack's .merging tiles play once.
//
// A scene draws pieces with a kit: Branch Line and Pipeworks have code kits (rail.js,
// pipes.js); an art pack with "lines" has a tile kit (tileKit below) that stamps PNG
// tiles. frame() maps along/across to the screen for a direction: right (as Branch
// Line and Pipeworks), left, up or down. Text is never turned: renderers place
// labels with the frame's points and draw them upright.
window.BWLines = (() => {
  const DIRS = ["right", "up", "down", "left"];
  const KINDS = ["straight", "riser", "fork", "bend", "rejoin", "join", "end", "joint", "fill"];
  // Tile variants (name "end.working"): a variant missing from a pack falls back to the plain tile.
  // State variants come first, then line variants ("straight.trunk": the trunk's own tile;
  // "develop" is also used for releases), then the plain tile.
  // "merging": a merge that just happened; its tiles play once (see mergeFrame), then the
  // branch is drawn "merged". Without a .merging tile a piece falls back to .merged.
  const VARIANTS = ["merging", "stale", "working", "merged", "local", "trunk", "develop"];
  const LINE_VARIANT = { trunk: "trunk", develop: "develop", release: "develop" };
  const AFTER = ["keep", "fade", "fill"];
  const vertical = dir => dir === "up" || dir === "down";

  // ---------------------------------------------------------------- frames
  // Screen pixel of the cell (a, c), a0 and c0 being the screen coordinates of a = 0
  // and c = 0. right: x = a0 + a, y = c0 - c (rows above the trunk); left: mirrored;
  // up: x = c0 + c, y = a0 - a (rows right of the trunk); down: y = a0 + a.
  function frame(dir, a0, c0) {
    const v = vertical(dir), sa = dir === "left" || dir === "up" ? -1 : 1, sc = v ? 1 : -1;
    const pt = (a, c) => (v ? [c0 + sc * c, a0 + sa * a] : [a0 + sa * a, c0 + sc * c]);
    return {
      dir, vertical: v, sa, sc, a0, c0, pt,
      // The screen rectangle holding cells a in [a1, a2), c in [c1, c2).
      rect(a1, a2, c1, c2) {
        const p = pt(a1, c1), q = pt(a2 - 1, c2 - 1);
        const x = Math.min(p[0], q[0]), y = Math.min(p[1], q[1]);
        return { x, y, w: Math.abs(q[0] - p[0]) + 1, h: Math.abs(q[1] - p[1]) + 1 };
      },
      // Unit vectors on the screen.
      along: v ? [0, sa] : [sa, 0], across: v ? [sc, 0] : [0, sc],
    };
  }

  // ---------------------------------------------------------------- layout
  // pieces(lane, geo): the lane's line pieces, back to front.
  //   geo.at(k)        along px of slot k
  //   geo.trunkFrom    along px where the trunk starts (default at(0))
  //   geo.row(level)   across px of a branch row (from the trunk)
  //   geo.dev          across px of develop
  //   geo.slant        risers climb diagonally (Branch Line): a row is reached rise px further along
  //   geo.after        "keep" (default), "fade" or "fill": how merged branches are drawn
  //   geo.merging(b)   for a merged branch: when its merge animation started (Date.now() ms),
  //                    or null when it is not playing; its pieces are then "merging"
  // A piece: { kind, line, state, a1, a2, c1, c2 (runs) or a, c (points), b (the branch),
  //   level, depth (higher = further back), side (+1 / -1: which side of the trunk);
  //   merging pieces also mergeAt (ms) and fromA (the fork's along px, where the sweep starts) }.
  function pieces(lane, geo) {
    const out = [], at = geo.at, after = AFTER.includes(geo.after) ? geo.after : "keep";
    const trunkEnd = at(lane.commits), push = p => { out.push(p); return p; };
    const devC = geo.dev != null ? geo.dev : geo.row(1);
    // Trunk.
    push({ kind: "straight", line: "trunk", state: "open", a1: geo.trunkFrom != null ? geo.trunkFrom : at(0), a2: trunkEnd, c1: 0, c2: 0, depth: 0 });
    for (let k = 1; k < lane.commits; k++) push({ kind: "joint", line: "trunk", state: "open", a: at(k), c: 0, k, depth: 0 });
    push({ kind: "end", line: "trunk", state: "open", a: trunkEnd, c: 0, depth: 0 });
    // Develop: forks off the trunk and runs on; releases drop back into the trunk.
    if (lane.develop) {
      const d = lane.develop, af = at(d.from), rise = geo.slant ? Math.abs(devC) : 0;
      push({ kind: "fork", line: "develop", state: "open", a: af, c: 0, depth: -0.5 });
      push({ kind: "riser", line: "develop", state: "open", a1: af, a2: af + rise, c1: 0, c2: devC, depth: 1 });
      push({ kind: "straight", line: "develop", state: "open", a1: af + rise, a2: at(d.to), c1: devC, c2: devC, depth: 1 });
      push({ kind: "bend", line: "develop", state: "open", a: af + rise, c: devC, depth: 1 }); // over the row's first tile
      for (let k = d.from + 1; k < d.to; k++) push({ kind: "joint", line: "develop", state: "open", a: at(k), c: devC, k, depth: 1 });
      push({ kind: "end", line: "develop", state: "open", a: at(d.to), c: devC, depth: 1 });
      for (const rel of lane.releases || []) {
        const ar = at(rel.at);
        push({ kind: "rejoin", line: "release", state: "open", a: ar - rise, c: devC, depth: 1 });
        push({ kind: "riser", line: "release", state: "open", a1: ar - rise, a2: ar, c1: devC, c2: 0, depth: 1 });
        push({ kind: "join", line: "release", state: "open", a: ar, c: 0, depth: -0.5 });
      }
    }
    // Branches.
    for (const b of lane.branches || []) {
      const cp = b.parent === "develop" && lane.develop ? devC : 0, cr = geo.row(b.level), rise = geo.slant ? Math.abs(cr - cp) : 0;
      const af = at(b.from), ab = af + rise, ate = at(b.to), side = cr >= 0 ? 1 : -1;
      // The state, most telling first: merged, stale (no session), working (its session is
      // building), local (only on someone's computer), open. A local branch that is stale or
      // working is also local: its tiles fall back to the ".local" ones (see tileKit's pick).
      const st = b.merged ? (b.style === "squash" || b.style === "rebase" ? "lifted" : "merged")
        : b.state === "none" ? "stale" : b.who && b.state === "working" ? "working" : b.local ? "local" : "open";
      const local = !b.merged && !!b.local && st !== "local";
      const mergeAt = b.merged && geo.merging ? geo.merging(b) : null;
      // Merged branches go furthest back in "fill" mode (their line is background), higher rows behind lower ones.
      const depth = (st === "merged" || st === "lifted") && after === "fill" ? 10 + b.level : 1 + b.level;
      const base = { line: "branch", state: mergeAt != null ? "merging" : st, local, b, level: b.level, depth, side, fade: (st === "merged" || st === "lifted") && after === "fade" };
      if (mergeAt != null) Object.assign(base, { mergeAt, fromA: af });
      const P = o => push(Object.assign({}, base, o));
      if (b.merged && after === "fill") P({ kind: "fill", a1: af, a2: ate + 1, c1: Math.min(cp, cr), c2: Math.max(cp, cr) + 1, depth: 20 });
      const onParent = cp ? 0.5 : -0.5; // junctions go over the parent line: develop (depth 1) or the trunk (0)
      P({ kind: "fork", a: af, c: cp, depth: onParent });
      P({ kind: "riser", a1: af, a2: ab, c1: cp, c2: cr });
      P({ kind: "straight", a1: ab, a2: b.merged ? ate - rise : ate, c1: cr, c2: cr });
      P({ kind: "bend", a: ab, c: cr }); // over the row's first tile, as the rejoin is over its last
      for (let k = b.from + 1; k < b.to; k++) { const a = at(k); if (a > ab && a < (b.merged ? ate - rise : ate)) P({ kind: "joint", a, c: cr, k }); }
      if (b.merged) {
        P({ kind: "rejoin", a: ate - rise, c: cr });
        P({ kind: "riser", a1: ate - rise, a2: ate, c1: cr, c2: cp });
        P({ kind: "join", a: ate, c: cp, depth: onParent });
      } else P({ kind: "end", a: ate, c: cr });
    }
    // Back to front; in emission order within a depth.
    out.forEach((p, i) => { p.seq = i; });
    return out.sort((x, y) => y.depth - x.depth || x.seq - y.seq);
  }

  // ---------------------------------------------------------------- tile kit
  // A pack's tiles (scene.lines.tiles.<direction>.<kind>), as loaded by workers-loader.js:
  // { img, sx, sy, w, h, ox, oy, frames, fps }. Tiles are drawn as seen on the screen in
  // their direction; a direction the pack has no tiles for gets another direction's,
  // turned and mirrored to fit. A tile drawn on the - side of the trunk is mirrored across.

  // The 2x2 matrix that takes direction s's along/across to direction d's.
  function turn(s, d) {
    const fs = frame(s, 0, 0), fd = frame(d, 0, 0);
    // M * [along_s across_s] = [along_d across_d]; along_s, across_s are orthonormal, so M = D * S^T.
    const S = [[fs.along[0], fs.across[0]], [fs.along[1], fs.across[1]]], D = [[fd.along[0], fd.across[0]], [fd.along[1], fd.across[1]]];
    return [[D[0][0] * S[0][0] + D[0][1] * S[0][1], D[0][0] * S[1][0] + D[0][1] * S[1][1]],
            [D[1][0] * S[0][0] + D[1][1] * S[0][1], D[1][0] * S[1][0] + D[1][1] * S[1][1]]];
  }
  // A copy of tile t with every frame transformed by M (entries 0 / ±1), origin and all.
  function orient(t, M) {
    if (M[0][0] === 1 && M[1][1] === 1 && !M[0][1] && !M[1][0]) return t;
    const swap = M[0][0] === 0, w = swap ? t.h : t.w, h = swap ? t.w : t.h;
    const k = t.k || 1; // a detail level's sheet: k image pixels per scene pixel, kept in the copy
    const cv = document.createElement("canvas"); cv.width = w * t.frames * k; cv.height = h * k;
    const cx = cv.getContext("2d"); cx.imageSmoothingEnabled = false;
    // Pixel (x, y) of the source cell goes to M * (x + 0.5, y + 0.5) shifted into the new cell.
    const map = (x, y) => [M[0][0] * x + M[0][1] * y, M[1][0] * x + M[1][1] * y];
    const corners = [map(0, 0), map(t.w, 0), map(0, t.h), map(t.w, t.h)];
    const mx = Math.min(...corners.map(p => p[0])), my = Math.min(...corners.map(p => p[1]));
    for (let f = 0; f < t.frames; f++) {
      cx.save();
      cx.setTransform(M[0][0] * k, M[1][0] * k, M[0][1] * k, M[1][1] * k, (f * w - mx) * k, -my * k);
      cx.drawImage(t.img, (t.sx + f * t.w) * k, t.sy * k, t.w * k, t.h * k, 0, 0, t.w, t.h);
      cx.restore();
    }
    const o = map(t.ox + 0.5, t.oy + 0.5);
    return Object.assign({}, t, { img: cv, sx: 0, sy: 0, w, h, ox: Math.floor(o[0] - mx), oy: Math.floor(o[1] - my) });
  }
  const frameAt = (t, time, seed) => (t.frames < 2 ? 0 : ((Math.floor((time + (seed || 0)) * t.fps) % t.frames) + t.frames) % t.frames);
  // A .merging tile plays once, from the merge: its frames start sweep ms per commit
  // (step px along) after the fork, so a chain of tiles goes over one after another
  // from the fork towards the join, and the last frame stays.
  const isMergeTile = t => !!(t && t.name && /\.merging$/.test(t.name));
  function mergeFrame(t, p, a, m) {
    if (t.frames < 2) return 0;
    const delay = Math.max(0, a - p.fromA) / (m.step || 12) * (m.sweep || 0);
    return Math.max(0, Math.min(t.frames - 1, Math.floor((m.now - p.mergeAt - delay) / 1000 * t.fps)));
  }
  // The frame of tile t for piece p at along px a: a .merging tile's from the merge (opts.merge:
  // { now, sweep, step }), any other tile's from the scene time, looping.
  const frameFor = (t, p, a, time, seed, m) => (p.mergeAt != null && m && isMergeTile(t) ? mergeFrame(t, p, a, m) : frameAt(t, time || 0, seed));
  // Draw frame f of tile t with its origin on screen pixel (x, y).
  // A tile from a detail level's sheet (t.k image pixels per scene pixel) is taken k times larger.
  function stamp(t, f, x, y) { const k = t.k || 1; g.drawImage(t.img, (t.sx + f * t.w) * k, t.sy * k, t.w * k, t.h * k, Math.round(x) - t.ox, Math.round(y) - t.oy, t.w, t.h); }

  // tileKit(sets, dir): sets = { <direction>: { <tile name>: tile } }. Returns null without tiles.
  function tileKit(sets, dir) {
    if (!sets) return null;
    const have = DIRS.filter(d => sets[d] && sets[d].straight);
    if (!have.length) return null;
    // The source set: the direction itself, else one along the same axis (a mirror), else any.
    const src = have.includes(dir) ? dir : have.find(d => vertical(d) === vertical(dir)) || have[0];
    const M = turn(src, dir), across = frame(dir, 0, 0).across;
    // Mirror across (for the - side): flip the axis the across vector lies on.
    const MX = across[0] ? [[-1, 0], [0, 1]] : [[1, 0], [0, -1]];
    const mul = (A, B) => [[A[0][0] * B[0][0] + A[0][1] * B[1][0], A[0][0] * B[0][1] + A[0][1] * B[1][1]], [A[1][0] * B[0][0] + A[1][1] * B[1][0], A[1][0] * B[0][1] + A[1][1] * B[1][1]]];
    const cache = {};
    function tile(name, side) {
      const k = name + (side < 0 ? "-" : "+");
      if (!(k in cache)) {
        const t = sets[src][name];
        cache[k] = t ? orient(t, side < 0 ? mul(MX, M) : M) : null;
      }
      return cache[k];
    }
    // The tile for a piece: "<kind>.<state>" if the pack has it, else "<kind>.local" for a
    // local branch that is stale or working, else "<kind>.<line>" (trunk, develop), else "<kind>".
    function pick(kind, state, side, line, local) {
      if (state === "merging") { const t = tile(kind + ".merging", side); if (t) return t; state = "merged"; }
      if (state && VARIANTS.includes(state)) { const t = tile(kind + "." + state, side); if (t) return t; }
      if (state === "lifted") { const t = tile(kind + ".merged", side); if (t) return t; }
      if (local) { const t = tile(kind + ".local", side); if (t) return t; }
      if (LINE_VARIANT[line]) { const t = tile(kind + "." + LINE_VARIANT[line], side); if (t) return t; }
      if (kind === "riser" && !sets[src].riser) return null; // no riser tile: the run across is left out
      return tile(kind, side);
    }
    return { dir, src, pick, has: (name) => !!sets[src][name], tile };
  }

  // Along a run from a1 to a2 at across c (or across from c1 to c2 at along a, for risers),
  // stamp the tile every cell, clipped to the run.
  // m: opts.merge (frameFor). A merging run's stamps each take their frame from where they start.
  function drawRun(F, t, p, time, seed, m) {
    if (!t) return;
    const fa = a => frameFor(t, p, a, time, seed, m);
    const acrossRun = p.kind === "riser";
    if (acrossRun && p.a1 !== p.a2) { // slanted: stamp at every pixel of the diagonal (a tile drawn as a diagonal band joins up seamlessly)
      const n = Math.abs(p.c2 - p.c1), sgA = Math.sign(p.a2 - p.a1), sgC = Math.sign(p.c2 - p.c1);
      for (let s = 0; s <= n; s++) { const q = F.pt(p.a1 + sgA * s, p.c1 + sgC * s); stamp(t, fa(p.a1 + sgA * s), q[0], q[1]); }
      return;
    }
    const lo = acrossRun ? Math.min(p.c1, p.c2) : Math.min(p.a1, p.a2), hi = acrossRun ? Math.max(p.c1, p.c2) : Math.max(p.a1, p.a2);
    if (hi <= lo) return;
    // The tile's extent along the run, on the screen.
    const runV = acrossRun ? F.across : F.along, len = runV[0] ? t.w : t.h;
    const at = s => (acrossRun ? F.pt(p.a1, s) : F.pt(s, p.c1));
    // Clip: the run's cells, across the tile's whole width.
    const q0 = at(lo), q1 = at(hi - 1), box = { x: Math.min(q0[0], q1[0]), y: Math.min(q0[1], q1[1]) };
    box.w = Math.abs(q1[0] - q0[0]) + 1; box.h = Math.abs(q1[1] - q0[1]) + 1;
    if (runV[0]) { box.y = q0[1] - t.oy; box.h = t.h; } else { box.x = q0[0] - t.ox; box.w = t.w; }
    g.save(); g.beginPath(); g.rect(box.x, box.y, box.w, box.h); g.clip();
    // Stamps run from the start of the run outwards; a stamp's origin is its first cell
    // along the run when the run goes the screen's way, else its last.
    const sgn = runV[0] || runV[1];
    for (let s = lo; s < hi; s += len) {
      const q = at(s);
      // A tile covers [origin - o, origin - o + len) on the screen axis; shift so it starts at s's cell going with the run.
      const ax = runV[0] ? 0 : 1, o = ax ? t.oy : t.ox;
      const start = sgn > 0 ? q[ax] : q[ax] - len + 1;
      const pos = ax ? [q[0], start + o] : [start + o, q[1]];
      stamp(t, fa(acrossRun ? p.a1 : s), pos[0], pos[1]);
    }
    g.restore();
  }
  // Fill a piece's area (after a merge, "fill" mode) with the tile, repeated both ways from
  // the area's trunk-side corner.
  function drawFill(F, t, p, time, m) {
    if (!t) return;
    const r = F.rect(p.a1, p.a2, p.c1, p.c2), f = frameFor(t, p, p.a1, time, 0, m);
    g.save(); g.beginPath(); g.rect(r.x, r.y, r.w, r.h); g.clip();
    const k = t.k || 1;
    for (let y = r.y; y < r.y + r.h; y += t.h) for (let x = r.x; x < r.x + r.w; x += t.w) g.drawImage(t.img, (t.sx + f * t.w) * k, t.sy * k, t.w * k, t.h * k, x, y, t.w, t.h);
    g.restore();
  }
  // Draw pieces with a tile kit in frame F. opts.fade: alpha for faded merged lines;
  // opts.merge: { now (Date.now() ms), sweep (ms per commit), step (px per commit) } for
  // the .merging tiles of branches merged moments ago.
  function drawTiles(kit, F, list, time, opts) {
    opts = opts || {};
    for (const p of list) {
      // A slanted riser leans the way it runs: across increasing as along increases is the
      // + side's tile, the other way the - side's (mirrored). That covers a merge's return
      // towards the trunk and a return that crosses the trunk (from develop to a row on the
      // other side), where the across distances are equal.
      const lean = p.kind === "riser" && p.a1 !== p.a2 ? Math.sign(p.c2 - p.c1) * Math.sign(p.a2 - p.a1) : 0;
      const side = lean || (p.side || 1);
      const t = p.kind === "riser" && !kit.has("riser") ? null : kit.pick(p.kind, p.state, side, p.line, p.local);
      if (!t && p.kind === "fill") continue;
      const merged = p.state === "merged" || p.state === "lifted" || p.state === "merging";
      const faded = (p.fade || (p.kind !== "fill" && merged && opts.fillFaded)) && !kit.has(p.kind + ".merged") && !isMergeTile(t);
      if (faded) { g.save(); g.globalAlpha *= opts.fade || 0.35; }
      const seed = p.b ? hashSeed(p.b.name) : 0;
      if (p.kind === "fill") drawFill(F, t, p, time, opts.merge);
      else if (p.a1 != null) drawRun(F, t, p, time, seed, opts.merge);
      else if (t) { const q = F.pt(p.a, p.c); stamp(t, frameFor(t, p, p.a, time, seed, opts.merge), q[0], q[1]); }
      if (faded) g.restore();
    }
  }
  function hashSeed(s) { let h = 0; for (const ch of String(s || "")) h = (h * 31 + ch.charCodeAt(0)) | 0; return (h >>> 0) % 997 / 97; }
  // Animated tiles (more than one frame) are drawn every frame; the rest go in the static layer.
  const animated = (kit, p) => { const t = kit.pick(p.kind, p.state, p.side || 1, p.line, p.local); return !!(t && t.frames > 1); };
  // The pieces of a list (back to front) to draw every frame: the animated ones, and every
  // later piece of the same line (the same branch; or the trunk, develop), so that what is
  // drawn over an animated tile (a bend over a moving row's first tile, joints, the end)
  // stays over it. Returns a Set.
  function moving(kit, list) {
    const out = new Set(), hot = new Set();
    for (const p of list) {
      const key = p.b || p.line;
      if (animated(kit, p)) { out.add(p); hot.add(key); } else if (hot.has(key)) out.add(p);
    }
    return out;
  }

  // How long the kit's longest .merging tile plays once, in ms (0: the pack has none).
  function mergePlayMs(kit) {
    if (!kit) return 0;
    let ms = 0;
    for (const k of KINDS) { const t = kit.tile(k + ".merging", 1); if (t) ms = Math.max(ms, t.frames / t.fps * 1000); }
    return ms;
  }

  return { DIRS, KINDS, VARIANTS, AFTER, vertical, frame, pieces, tileKit, drawTiles, animated, moving, turn, orient, mergePlayMs };
})();
