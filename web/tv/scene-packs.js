"use strict";
// Scene packs: replacement stations, odd-job props and lane backgrounds from an
// art pack (docs/packs.md, "Scene"). The packs themselves are loaded by
// BWWorkers.loadPacks; this file only picks the active one and hands the
// renderers something to draw.
//
//   BWScene.use(packId)       pick the scene pack ("" or unknown = built-in scene)
//   BWScene.key()             changes when the active pack or its content changes (rebuild STATIC)
//   BWScene.weather(style)    the active pack's weather for the style: "" or "snow" (snow.js draws it)
//   BWScene.prop(style, name) a drawable, or null to draw the built-in prop:
//     { w, h, frames, animated,
//       door                    station only: [x, y] from the anchor to the doorway, or null
//       draw(ax, ay, t, seed)   the frame's origin lands on the anchor (ax, ay)
//       tile(x, y, w, h) }      repeat frame 0 over a rectangle, aligned to its bottom-left
//
// Single-frame props are drawn into the static layer; animated ones (frames > 1)
// every frame. `ground` (fills the lane) and `edge` (a strip along its bottom) use their first frame.
window.BWScene = (() => {
  let want = "", cache = {}, cacheKey = "";

  function use(id) { want = typeof id === "string" ? id : ""; }
  function activePack() {
    const pk = want && window.BWWorkers && BWWorkers.pack(want);
    return pk && pk.scene ? pk : null;
  }
  function key() { const pk = activePack(); return pk ? pk.id + "|" + pk.hash : want ? want + "|-" : ""; }

  function drawable(a) {
    return {
      w: a.w, h: a.h, frames: a.frames, animated: a.frames > 1, door: a.door || null,
      draw(ax, ay, t, seed) { BWWorkers.drawFrame(a.img, a, BWWorkers.frameOf(a, t || 0, seed || 0), ax, ay, 0, null); },
      tile(x, y, w, h) {
        x = Math.round(x); y = Math.round(y);
        g.save();
        g.beginPath(); g.rect(x, y, w, h); g.clip();
        g.imageSmoothingEnabled = false;
        for (let ty = y + h - a.h; ty > y - a.h; ty -= a.h)
          for (let tx = x; tx < x + w; tx += a.w) g.drawImage(a.img, a.sx, a.sy, a.w, a.h, tx, ty, a.w, a.h);
        g.restore();
      },
    };
  }

  function prop(style, name) {
    const pk = activePack();
    if (!pk) return null;
    const k = key();
    if (k !== cacheKey) { cache = {}; cacheKey = k; }
    const ck = style + "." + name;
    if (!(ck in cache)) {
      const a = pk.scene[style] && pk.scene[style][name];
      cache[ck] = a ? drawable(a) : null;
    }
    return cache[ck];
  }

  // The active pack's weather for a style ("" or "snow").
  function weather(style) { const pk = activePack(); return (pk && pk.weather && pk.weather[style]) || ""; }

  return { use, key, prop, weather, active: () => (activePack() ? want : "") };
})();
