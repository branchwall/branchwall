"use strict";
// motion.js: workers walk to their work. Each frame the renderers tell BWMotion.at()
// where every drawn worker belongs; it answers whether that worker is on the move.
// Walkers are drawn by BWMotion.end(), after everything else in the lanes, together
// with their name tags. Each session (by id) remembers where it was last drawn, in the
// style's logical pixels, and at which repo and branch it stood:
//
// - a new session walks out of its lane's station door (or the odd-jobs yard's house)
//   to the tip of its branch (or its odd job);
// - a session that moves to another branch or repo on the same page walks there;
//   between the lanes and the yard (spots in different areas) it walks into the house
//   it is leaving by, is out of sight a moment, and comes out of the other one's;
// - a session that ends walks back to the station it came from and is gone.
//
// Walks follow the track. The renderer gives each spot a route: from the spot along
// its branch, down the riser to the line it forks from (develop, then the trunk) and
// along the trunk to the lane's hub, a point on the trunk just right of the station.
// The station door has a route to the hub too. A walk from A to B goes along A's route
// until it meets B's (within a lane), or to A's hub, up or down to B's hub (another
// lane) and then out along B's route.
//
// Nobody walks on the first frame, when the page of lanes rotates, after the page was
// hidden (a gap between frames), with prefers-reduced-motion, or with ?t= (frozen
// time): workers just appear where they belong. When the style or the canvas size
// changes (zoom), positions are forgotten but a session that is new still walks out of
// its station. A session that is live but not drawn (another page, "n not shown",
// sharing a branch with a more urgent one) keeps no position, so when it shows up
// again it appears in place.
//
// While walking, the design's "walk" pet pose is drawn, mirrored when going left, with
// the worker's name tag beside it; on arrival the renderer draws the usual state pose
// and tag again. Bubbles and glows are left out while a worker walks.
window.BWMotion = (() => {
  const SPEED = { pipes: 60, rail: 90 }; // logical px per second
  const MAX_S = 4;                       // longer walks are sped up to take this long...
  const MAX_LONG_S = 6;                  // ...or this long, for walks with more than one corner
  const MIN_PX = 3;                      // shorter moves just snap
  const GAP_MS = 1500;                   // a longer gap between frames: the page was hidden
  const OFF_TRACK = 3;                   // rejoining the track: a straight leg costs this many times its length
  const JUMP_PX = 40;                    // inside the houses, between two areas: as long as walking this far
  const BOX = { pipes: 15, rail: 19 };   // pet box width, to mirror in place
  const mq = window.matchMedia ? matchMedia("(prefers-reduced-motion: reduce)") : null;

  const recs = new Map(); // sid -> { key, x, y, route, home, shown, look, walk, ghost }
  const seen = new Set();
  let style = null, dims = "", page = null, live = new Set(), prevLive = null;
  let lastWall = -1e9, now = 0, snap = true, T = 0;

  // ---------------------------------------------------------------- paths
  const same = (a, b) => a.x === b.x && a.y === b.y;
  const last = a => a[a.length - 1];
  const dist = (a, b) => Math.hypot(b.x - a.x, b.y - a.y);
  // A point with jump: true ends a leg walked out of sight, inside the houses: from the
  // door of one area to the door of another.
  const legLen = (a, b) => (b.jump ? JUMP_PX : dist(a, b));
  function pathLen(pts) { let n = 0; for (let i = 1; i < pts.length; i++) n += legLen(pts[i - 1], pts[i]); return n; }
  // Drop repeated points and middle points on a straight line (also where the path
  // would double back along it: walking straight there is the same track). Doors at
  // either end of a jump stay.
  function simplify(pts) {
    const out = [];
    for (const p of pts) {
      if (p.jump) { out.push(p); continue; }
      if (out.length && same(last(out), p)) continue;
      while (out.length >= 2) {
        const a = out[out.length - 2], b = last(out);
        if (b.jump) break;
        if ((b.x - a.x) * (p.y - b.y) - (b.y - a.y) * (p.x - b.x) !== 0) break;
        out.pop();
      }
      if (!out.length || !same(last(out), p)) out.push(p);
    }
    return out;
  }
  // From the start of route a to the start of route b. Routes end at their lane's hub;
  // routes in the same lane share their last points, which the walk skips.
  function join(a, b) {
    a = a.slice(); b = b.slice();
    let mid;
    if (same(last(a), last(b))) { while (a.length && b.length && same(last(a), last(b))) { mid = a.pop(); b.pop(); } mid = [mid]; }
    else mid = [{ x: last(a).x, y: last(b).y }]; // between lanes: up or down at the hub, then across
    return simplify(a.concat(mid, b.reverse()));
  }
  // From place A to place B ({ route, home, area }): along the track in the same area;
  // else in at A's door, out of B's (home[0]) and on to B.
  function way(A, B) {
    if ((A.area || "") === (B.area || "") || !A.home || !B.home) return join(A.route, B.route);
    const out = join(A.route, A.home), into = join(B.home, B.route);
    return simplify(out.concat([Object.assign({}, into[0], { jump: true })], into.slice(1)));
  }
  // From cur (off the path, e.g. mid-walk) onto pts at its nearest point, then along it.
  function rejoin(cur, pts) {
    if (pts.length < 2) return { pts: simplify([cur].concat(pts)), cost: pts.length ? OFF_TRACK * dist(cur, pts[0]) : 0 };
    let best = null;
    for (let i = 1; i < pts.length; i++) {
      if (pts[i].jump) continue; // nobody rejoins inside a house
      const a = pts[i - 1], b = pts[i], L2 = (b.x - a.x) ** 2 + (b.y - a.y) ** 2;
      const k = L2 ? Math.max(0, Math.min(1, ((cur.x - a.x) * (b.x - a.x) + (cur.y - a.y) * (b.y - a.y)) / L2)) : 0;
      const p = { x: a.x + k * (b.x - a.x), y: a.y + k * (b.y - a.y) }, d = dist(cur, p);
      if (!best || d < best.d) best = { d, p, i };
    }
    const out = simplify([cur, best.p].concat(pts.slice(best.i)));
    return { pts: out, cost: OFF_TRACK * best.d + pathLen(out) - best.d };
  }
  // The cheaper of several ways from cur onto a path.
  function rejoinBest(cur, paths) {
    let best = null;
    for (const p of paths) { if (!p) continue; const r = rejoin(cur, p); if (!best || r.cost < best.cost) best = r; }
    return best ? best.pts : null;
  }

  // A walk along a polyline of points, taking len / speed seconds (capped). from: the
  // route it set out from, to find the track again if it is interrupted.
  function walkAlong(pts, from) {
    if (!pts || pts.length < 2) return null;
    const segs = [];
    let len = 0, dir = 0;
    for (let i = 1; i < pts.length; i++) {
      const a = pts[i - 1], b = pts[i], d = legLen(a, b);
      if (d > 0) { segs.push({ a, b, d, at: len, dir: 0, hide: !!b.jump }); len += d; }
    }
    if (len < MIN_PX) return null;
    // Facing: left or right along the walk; straight up or down keeps the last facing
    // (or, at the start, the next one).
    for (const s of segs) if (!s.hide && s.b.x !== s.a.x) { dir = s.b.x < s.a.x ? -1 : 1; break; }
    for (const s of segs) { if (!s.hide && s.b.x !== s.a.x) dir = s.b.x < s.a.x ? -1 : 1; s.dir = dir || 1; }
    const cap = (segs.length > 2 ? MAX_LONG_S : MAX_S) * 1000;
    const dur = Math.min(cap, len / SPEED[style] * 1000);
    return { segs, len, t0: now, end: now + dur, from };
  }
  // Where a walk is now: { x, y, dir, hide }. Inside the houses: at the door it comes out of.
  function posOf(w) {
    const k = Math.max(0, Math.min(1, (now - w.t0) / Math.max(1, w.end - w.t0))), at = k * w.len;
    let s = w.segs[w.segs.length - 1];
    for (const c of w.segs) if (at <= c.at + c.d) { s = c; break; }
    if (s.hide) return { x: s.b.x, y: s.b.y, dir: s.dir, hide: true };
    const f = Math.max(0, Math.min(1, (at - s.at) / s.d));
    return { x: s.a.x + (s.b.x - s.a.x) * f, y: s.a.y + (s.b.y - s.a.y) * f, dir: s.dir };
  }
  const placeOf = r => ({ route: r.route, home: r.home, area: r.area || "" });
  // A route that starts at the spot (x, y); without one, the spot alone.
  const routeOf = sp => (Array.isArray(sp.route) && sp.route.length ? sp.route : [{ x: sp.x, y: sp.y }]);

  // ---------------------------------------------------------------- drawing
  function drawWalker(p, look, st) {
    if (p.hide) return; // inside the houses
    st = st || style;
    BWWorkers.forSession(look.worker, look.agent);
    const fn = st === "rail" ? window.drawPetL : window.drawPet;
    if (typeof fn !== "function") return;
    const x = Math.round(p.x), y = Math.round(p.y);
    if (p.dir < 0) {
      g.save(); g.translate(2 * x + BOX[st], 0); g.scale(-1, 1);
      fn(x, y, look.hc, "walk", T, look.seed || 0);
      g.restore();
    } else fn(x, y, look.hc, "walk", T, look.seed || 0);
    if (typeof look.tag === "function") look.tag(x, y); // the name tag walks along
  }

  // begin(style, scene, W, H): once per frame, before the workers.
  function begin(st, sc, W, H) {
    const wall = performance.now();
    snap = false;
    // A new style or canvas size (zoom): old positions mean nothing in the new layout, but
    // who was live is still known, so a session that is new walks out of its station.
    if (st !== style || W + "x" + H !== dims) { recs.clear(); style = st; dims = W + "x" + H; }
    const pg = sc ? (sc.page || 0) + "/" + (sc.pages || 1) : "";
    if (pg !== page) { snap = true; page = pg; }
    if (!prevLive || wall - lastWall > GAP_MS) snap = true;
    if (FIXED_T != null || (mq && mq.matches)) snap = true;
    lastWall = wall; now = wall;
    live = new Set(sc && Array.isArray(sc.sids) ? sc.sids : []);
    seen.clear();
  }

  // at(sid, spot, look, t): a worker that belongs at spot = { key, x, y, route, home, area }:
  // (x, y) is the top-left of its pet box, key its repo and branch, route the way from
  // there along the track to its lane's hub (route[0] is (x, y)), home the way from the
  // station door to the same hub (home[0] is where it walks out from and back to; null:
  // no walking out), area which part of the scene it is in ("" the lanes, "yard" the
  // odd-jobs yard: walks between areas go through both doors). look = { hc, worker, agent, seed, tag(x, y) }, tag drawing its name
  // tag for the pet at (x, y). Returns true when it is walking: the caller skips its pose,
  // bubble, glow and name tag, and end() draws the walker.
  function at(sid, spot, look, t) {
    if (!sid || !style || !spot) return false;
    T = t; seen.add(sid);
    const { key, x, y } = spot, route = routeOf(spot), home = Array.isArray(spot.home) && spot.home.length ? spot.home : null;
    const here = { route, home, area: spot.area || "" };
    let r = recs.get(sid);
    if (r && r.ghost) { recs.delete(sid); r = null; } // came back while walking off
    if (!r) {
      r = { key, x, y, walk: null };
      recs.set(sid, r);
      if (!snap && home && prevLive && !prevLive.has(sid)) r.walk = walkAlong(join(home, route), { route: home, home, area: here.area });
    } else if (r.key !== key || (r.walk && (r.x !== x || r.y !== y))) {
      // New work, or the layout shifted under a walker: walk (on) to the new spot.
      if (snap || !r.shown) r.walk = null;
      else if (!r.walk) r.walk = walkAlong(way(r, here), placeOf(r));
      else {
        const cur = posOf(r.walk), from = r.walk.from;
        r.walk = walkAlong(rejoinBest(cur, [from && way(from, here), way(r, here)]), from || placeOf(r));
      }
    } else if (snap || !r.shown) r.walk = null;
    Object.assign(r, { key, x, y, route, home, area: here.area, shown: true, look });
    if (r.walk && now >= r.walk.end) r.walk = null;
    return !!r.walk;
  }

  // end(t): once per frame, after the workers: draws the walkers, and sessions that
  // ended walk home.
  function end(t) {
    T = t;
    for (const [sid, r] of recs) {
      if (seen.has(sid)) { if (r.walk) drawWalker(posOf(r.walk), r.look); continue; }
      if (r.ghost) {
        if (now >= r.walk.end || snap) recs.delete(sid);
        else drawWalker(posOf(r.walk), r.look);
        continue;
      }
      if (!live.has(sid)) {
        let w = null;
        if (!snap && r.shown && r.home) {
          const door = { route: r.home, home: r.home, area: r.area };
          if (!r.walk) w = walkAlong(join(r.route, r.home), placeOf(r));
          else { const cur = posOf(r.walk), from = r.walk.from; w = walkAlong(rejoinBest(cur, [from && way(from, door), join(r.route, r.home)]), placeOf(r)); }
        }
        if (!w) { recs.delete(sid); continue; }
        r.ghost = true; r.walk = w;
        drawWalker(posOf(w), r.look);
      } else { r.shown = false; r.walk = null; } // live elsewhere: appears in place later
    }
    prevLive = live;
  }

  // Is anyone walking? (for tests)
  function walking() { let n = 0; for (const r of recs.values()) if (r.walk && now < r.walk.end) n++; return n; }

  // draw(style, x, y, dir, look, t): one walker, for the pet-states sheet ("On the move").
  function draw(st, x, y, dir, look, t) { T = t; drawWalker({ x, y, dir }, look, st); }

  // pace(a, z, speed, t): the pet-states sheet's demo of a move: x walks from a to z,
  // stops there a moment (working, as a worker that has arrived does) and walks back.
  const REST_S = 1.6;
  function pace(a, z, speed, t) {
    const leg = (z - a) / speed, c = t % (2 * (leg + REST_S)), back = c >= leg + REST_S, k = back ? c - leg - REST_S : c;
    const p = Math.min(1, k / leg);
    return { x: Math.round(back ? z - p * (z - a) : a + p * (z - a)), dir: back ? -1 : 1, walking: p < 1 };
  }

  // The demo itself, at height y; tag(x, y) draws the name tag beside the worker.
  function demo(st, o, t) {
    const p = pace(o.a, o.z, o.speed, t);
    if (p.walking) { draw(st, p.x, o.y, p.dir, { hc: o.hc, seed: 0, tag: o.tag }, t); return; }
    BWWorkers.forSession();
    (st === "rail" ? window.drawPetL : window.drawPet)(p.x, o.y, o.hc, "hammer", t, 0);
    o.tag(p.x, o.y);
  }

  return { begin, at, end, draw, demo, walking, SPEED, MAX_S, MAX_LONG_S };
})();
