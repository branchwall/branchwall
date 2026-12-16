"use strict";
// Settling snow: display.snow "on", or "" with a scene pack whose style has
// "weather": "snow" (docs/packs.md). Flakes fall from the top of each region (a
// repo's lane, the odd-jobs yard) and come to rest on any pixel the static scene
// draws over its background (a roof, a pipe, a sign, a label) or on the region's
// floor. Snow piles up to MAX_DEPTH pixels, slides off peaks and slowly melts
// from the top, so it settles into a light covering instead of filling the scene.
// Workers and other moving things are not obstacles: snow falls past them.
//
//   BWSnow.setScene(solid, bg, regions, scale)
//       solid: a canvas of the static scene; bg: the same size with only the
//       backgrounds drawn; a pixel that differs is something snow can rest on.
//       regions: [{ x, y, w, h }], each region's floor is its bottom edge.
//       scale: flake speed and sway in scene px (1 for Pipeworks, 1.5 for Branch Line).
//       Call it again whenever the static layer is rebuilt; settled snow that
//       still has something under it stays.
//   BWSnow.step(t)    advance the flakes to time t (seconds)
//   BWSnow.draw(ctx)  the settled snow, then the falling flakes
window.BWSnow = (() => {
  const DENSITY = 1 / 240;  // flakes per scene px² of region
  const MAX_DEPTH = 3;      // settled snow is at most this many px deep
  const MELT = 0.012;       // share of the top pixels that melt each second
  const COLORS = ["#f4f8fc", "#e4edf7", "#c8d8ea"];

  let W = 0, H = 0, S = 1, solid = null, snow = null, regions = [], flakes = [], settled = [];
  let layer = null, lctx = null, lastT = null, meltDebt = 0;

  const rnd = Math.random;
  const free = (x, y) => x >= 0 && x < W && y >= 0 && y < H && !solid[y * W + x] && !snow[y * W + x];

  function spawn(ri, anywhere) {
    const r = regions[ri];
    return { r: ri, x: r.x + rnd() * r.w, y: r.y + (anywhere ? rnd() * r.h : -rnd() * 6),
      v: (7 + rnd() * 12) * S, sway: (0.5 + rnd()) * S, w: 0.6 + rnd(), ph: rnd() * 7, big: rnd() < 0.15 };
  }

  function paint(i, on) {
    const x = i % W, y = (i / W) | 0;
    if (!on) { lctx.clearRect(x, y, 1, 1); return; }
    lctx.fillStyle = COLORS[(x * 7 + y * 13) % 11 === 0 ? 2 : (x * 3 + y) % 5 === 0 ? 1 : 0];
    lctx.fillRect(x, y, 1, 1);
  }

  function setScene(solidC, bgC, regs, scale) {
    const w = solidC.width, h = solidC.height, keep = w === W && h === H && snow;
    W = w; H = h; S = scale || 1;
    const a = solidC.getContext("2d").getImageData(0, 0, w, h).data, b = bgC.getContext("2d").getImageData(0, 0, w, h).data;
    solid = new Uint8Array(w * h);
    for (let i = 0, j = 0; i < solid.length; i++, j += 4) if (a[j] !== b[j] || a[j + 1] !== b[j + 1] || a[j + 2] !== b[j + 2]) solid[i] = 1;
    regions = regs.map(r => ({ x: Math.round(r.x), y: Math.round(r.y), w: Math.round(r.w), h: Math.round(r.h) })).filter(r => r.w > 0 && r.h > 0);
    for (const r of regions) { const fy = r.y + r.h; if (fy < H) for (let x = Math.max(0, r.x); x < Math.min(W, r.x + r.w); x++) solid[fy * W + x] = 1; } // each region's floor
    if (!layer || layer.width !== w || layer.height !== h) { layer = document.createElement("canvas"); layer.width = w; layer.height = h; lctx = layer.getContext("2d"); }
    lctx.clearRect(0, 0, w, h);
    const old = keep ? settled : [];
    snow = new Uint8Array(w * h); settled = [];
    // Keep settled snow that still rests on something, bottom up so stacks keep their support.
    old.sort((p, q) => q - p);
    for (const i of old) if (!solid[i] && i + W < W * H && (solid[i + W] || snow[i + W])) { snow[i] = 1; settled.push(i); paint(i, true); }
    flakes = [];
    regions.forEach((r, ri) => { const n = Math.max(1, Math.round(r.w * r.h * DENSITY)); for (let k = 0; k < n; k++) flakes.push(spawn(ri, true)); });
    lastT = null;
  }

  // Rest a flake at (x, y), unless the snow under it is already deep enough.
  function settle(x, y) {
    if (!free(x, y)) return;
    let d = 0;
    while (d < MAX_DEPTH && y + 1 + d < H && snow[(y + 1 + d) * W + x]) d++;
    if (d >= MAX_DEPTH) return;
    const i = y * W + x;
    snow[i] = 1; settled.push(i); paint(i, true);
  }

  function step(t) {
    if (!solid) return;
    const dt = lastT == null ? 0 : Math.max(0, Math.min(0.1, t - lastT));
    lastT = t;
    if (!dt) return;
    for (let k = 0; k < flakes.length; k++) {
      const f = flakes[k], r = regions[f.r];
      // Sideways first, only into air.
      const nx = f.x + Math.cos(t * f.w + f.ph) * f.sway * dt * 3;
      const wx = r.x + ((((nx - r.x) % r.w) + r.w) % r.w);
      if (Math.floor(wx) === Math.floor(f.x) || f.y < r.y || free(Math.floor(wx), Math.floor(f.y))) f.x = wx;
      // Then down, a pixel at a time, sliding off anything with air diagonally below.
      const target = f.y + f.v * dt;
      let cx = Math.floor(f.x), cy = Math.floor(f.y), landed = false;
      while (cy < Math.floor(target)) {
        if (cy + 1 < r.y || free(cx, cy + 1)) { cy++; continue; }
        if (cy < r.y) { landed = true; break; } // something above the region's top: start again
        const dir = rnd() < 0.5 ? -1 : 1;
        if (free(cx + dir, cy) && free(cx + dir, cy + 1)) { cx += dir; cy++; continue; }
        if (free(cx - dir, cy) && free(cx - dir, cy + 1)) { cx -= dir; cy++; continue; }
        settle(cx, cy); landed = true; break;
      }
      if (landed || cy >= r.y + r.h) { flakes[k] = spawn(f.r, false); continue; }
      f.y = cy === Math.floor(target) ? target : cy; if (cx !== Math.floor(f.x)) f.x = cx + 0.5;
    }
    // Melt from the top: only pixels with nothing settled on them.
    meltDebt += settled.length * MELT * dt;
    for (let n = 0; n < 4 * meltDebt && meltDebt >= 1 && settled.length; n++) {
      const k = (rnd() * settled.length) | 0, i = settled[k];
      if (i >= W && snow[i - W]) continue;
      snow[i] = 0; settled[k] = settled[settled.length - 1]; settled.pop(); paint(i, false); meltDebt--;
    }
  }

  function draw(ctx) {
    if (!solid) return;
    ctx.drawImage(layer, 0, 0);
    for (const f of flakes) {
      if (f.y < regions[f.r].y) continue;
      const sz = f.big ? 2 : 1;
      ctx.fillStyle = f.big ? "rgba(244,248,252,0.95)" : "rgba(220,232,248,0.8)";
      ctx.fillRect(Math.floor(f.x), Math.floor(f.y) - sz + 1, sz, sz);
    }
  }

  return { setScene, step, draw };
})();
