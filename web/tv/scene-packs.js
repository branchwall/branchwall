"use strict";
// Scene packs: replacement stations, odd-job props and lane backgrounds from an
// art pack (docs/packs.md, "Scene"). The packs themselves are loaded by
// BWWorkers.loadPacks; this file only picks the active one and hands the
// renderers something to draw.
//
//   BWScene.use(packId)       pick the scene pack ("" or unknown = built-in scene)
//   BWScene.key()             changes when the active pack or its content changes (rebuild STATIC)
//   BWScene.weather(style)    the active pack's weather for the style: "" or "snow" (snow.js draws it)
//   BWScene.lines()           the active pack's own lines (scene.lines), or null: then engine.js draws the lanes
//   BWScene.detailLevels()    the active lines pack's detail levels beyond 1 (scene.lines.detail), e.g. [2]
//   BWScene.detail()          the level its sheets were loaded at (1 = the base sheets)
//   BWScene.direction(asked)  the direction to draw in: asked if the pack declares it, else its first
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
  function key() { const pk = activePack(); return pk ? pk.id + "|" + pk.hash + "|" + (pk.level || 1) : want ? want + "|-" : ""; }

  function drawable(a) {
    return {
      w: a.w, h: a.h, frames: a.frames, animated: a.frames > 1, door: a.door || null,
      draw(ax, ay, t, seed) { BWWorkers.drawFrame(a.img, a, BWWorkers.frameOf(a, t || 0, seed || 0), ax, ay, 0, null); },
      tile(x, y, w, h) {
        x = Math.round(x); y = Math.round(y);
        g.save();
        g.beginPath(); g.rect(x, y, w, h); g.clip();
        g.imageSmoothingEnabled = false;
        const k = a.k || 1; // a detail level's sheet: k image pixels per scene pixel
        for (let ty = y + h - a.h; ty > y - a.h; ty -= a.h)
          for (let tx = x; tx < x + w; tx += a.w) g.drawImage(a.img, a.sx * k, a.sy * k, a.w * k, a.h * k, tx, ty, a.w, a.h);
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

  // The active pack's lines (scene.lines), or null: { tiles, props, step, after, slant, directions, lamp }.
  function lines() { const pk = activePack(); return (pk && pk.lines) || null; }
  // The direction to draw in: the one asked for if the pack declares it, else the pack's
  // first. Packs without lines (and the built-in scenes) only go right.
  function direction(asked) {
    const L = lines();
    if (!L) return "right";
    return L.directions.includes(asked) ? asked : L.directions[0];
  }

  // The active lines pack's detail levels beyond 1 ([] for none), and the one it was loaded at.
  function detailLevels() { const pk = activePack(); return (pk && pk.lines && pk.levels) || []; }
  function detail() { const pk = activePack(); return (pk && pk.lines && pk.level) || 1; }

  // The active lines pack's name, for the header ("TREES"), or "".
  function packName() { const pk = activePack(); return pk && pk.lines ? String(pk.name).toUpperCase().slice(0, 24) : ""; }

  return { use, key, prop, weather, lines, direction, packName, detailLevels, detail, active: () => (activePack() ? want : "") };
})();
