"use strict";
// Deleted branches fall apart. When a pushed, unmerged branch disappears from the
// state (deleted on GitHub), app.js lists it in scene.gone; the renderer passes the
// static layer from before and after, and the rectangles where that branch was drawn.
// Every pixel there that is gone from the new layer becomes part of a small chunk;
// the chunks drop with gravity, starting at the branch's open end and running back
// to where it forked, kick up a little dust, and fade. Works with any scene pack:
// it only moves pixels that were already drawn.
//
//   BWDemolish.start(before, after, rects, { tipX, scale, fade })
//       before, after: canvases of the same size. rects: [{ x, y, w, h }].
//       tipX: where the collapse starts. scale: 1 for Pipeworks, 1.5 for Branch Line.
//       fade: the pieces fade where they are instead of falling (display.delete_anim "fade").
//   BWDemolish.draw(ctx)   the falling chunks and dust; nothing once they are done
//   BWDemolish.active()    whether anything is still falling
window.BWDemolish = (() => {
  const CELL = 5, LIFE = 2.6, GRAV = 260;
  let pieces = [], dust = [];
  const now = () => performance.now() / 1000;

  function start(before, after, rects, opt) {
    if (!before || !after || before.width !== after.width || before.height !== after.height) return;
    const W = before.width, H = before.height, s = (opt && opt.scale) || 1, t0 = now();
    const tipX = opt && opt.tipX != null ? opt.tipX : Infinity;
    for (const r0 of rects) {
      const x0 = Math.max(0, Math.floor(r0.x)), y0 = Math.max(0, Math.floor(r0.y));
      const x1 = Math.min(W, Math.ceil(r0.x + r0.w)), y1 = Math.min(H, Math.ceil(r0.y + r0.h));
      if (x1 <= x0 || y1 <= y0) continue;
      const w = x1 - x0, h = y1 - y0;
      const a = before.getContext("2d").getImageData(x0, y0, w, h), b = after.getContext("2d").getImageData(x0, y0, w, h).data;
      // Keep only the pixels that went away; the rest of the rectangle is transparent.
      const gone = new ImageData(w, h);
      let any = false;
      for (let i = 0; i < w * h * 4; i += 4) {
        if (a.data[i] !== b[i] || a.data[i + 1] !== b[i + 1] || a.data[i + 2] !== b[i + 2]) {
          gone.data[i] = a.data[i]; gone.data[i + 1] = a.data[i + 1]; gone.data[i + 2] = a.data[i + 2]; gone.data[i + 3] = 255; any = true;
        }
      }
      if (!any) continue;
      const src = document.createElement("canvas"); src.width = w; src.height = h;
      src.getContext("2d").putImageData(gone, 0, 0);
      for (let cy = 0; cy < h; cy += CELL) for (let cx = 0; cx < w; cx += CELL) {
        const cw = Math.min(CELL, w - cx), ch = Math.min(CELL, h - cy);
        let filled = false;
        for (let y = cy; y < cy + ch && !filled; y++) for (let x = cx; x < cx + cw; x++) if (gone.data[(y * w + x) * 4 + 3]) { filled = true; break; }
        if (!filled) continue;
        const px = x0 + cx, py = y0 + cy;
        const delay = Math.max(0, Math.min(1.2, (tipX - px) / (160 * s))) + Math.random() * 0.08;
        if (opt && opt.fade) { pieces.push({ src, sx: cx, sy: cy, w: cw, h: ch, x: px, y: py, vx: 0, vy: 0, g: 0, t0: t0 + delay * 0.4, spin: false, fade: true }); continue; }
        pieces.push({ src, sx: cx, sy: cy, w: cw, h: ch, x: px, y: py, vx: (Math.random() - 0.5) * 30 * s, vy: -Math.random() * 35 * s, g: GRAV * s, t0: t0 + delay, spin: Math.random() < 0.5 });
        if (Math.random() < 0.18) dust.push({ x: px + cw / 2, y: py + ch / 2, t0: t0 + delay, r: (2 + Math.random() * 3) * s });
      }
    }
  }

  function draw(ctx) {
    if (!pieces.length && !dust.length) return;
    const t = now();
    ctx.save();
    ctx.imageSmoothingEnabled = false;
    for (const d of dust) {
      const k = (t - d.t0) / 0.9;
      if (k < 0 || k > 1) continue;
      ctx.globalAlpha = 0.45 * (1 - k);
      ctx.fillStyle = "#9aa3b8";
      const r = d.r * (1 + 1.6 * k);
      ctx.fillRect(Math.round(d.x - r), Math.round(d.y - r - 6 * k), Math.round(2 * r), Math.round(2 * r));
    }
    for (const p of pieces) {
      const k = t - p.t0;
      if (k > LIFE) continue;
      if (k < 0) { ctx.globalAlpha = 1; ctx.drawImage(p.src, p.sx, p.sy, p.w, p.h, p.x, p.y, p.w, p.h); continue; } // still standing
      ctx.globalAlpha = p.fade ? Math.max(0, 1 - k / 1.2) : k < LIFE - 0.8 ? 1 : Math.max(0, (LIFE - k) / 0.8); // fade: in place, over 1.2 s
      const x = Math.round(p.x + p.vx * k), y = Math.round(p.y + p.vy * k + 0.5 * p.g * k * k);
      if (p.spin && Math.floor(k * 8) % 2) { // tumbling: every other eighth of a second, turned a quarter
        ctx.save(); ctx.translate(x + p.w / 2, y + p.h / 2); ctx.rotate(Math.PI / 2);
        ctx.drawImage(p.src, p.sx, p.sy, p.w, p.h, -p.w / 2, -p.h / 2, p.w, p.h); ctx.restore();
      }
      else ctx.drawImage(p.src, p.sx, p.sy, p.w, p.h, x, y, p.w, p.h);
    }
    ctx.restore();
    pieces = pieces.filter(p => t - p.t0 <= LIFE);
    dust = dust.filter(d => t - d.t0 <= 0.9);
  }

  return { start, draw, active: () => pieces.length > 0 || dust.length > 0 };
})();
