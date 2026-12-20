"use strict";
// Loads every worker design and switches between them while drawing.
//
// A design is a plain script (workers-<name>.js) that defines the sprite
// functions as globals: drawPet, drawAsleep, drawMini, drawPetL, drawAsleepL,
// drawMiniL, plus a person chip (personChip, or wkPersonChip in Peg's file).
// After each script loads, its functions are copied into a set, so several
// designs live on one page. use(name) puts a set back into the globals; the
// renderers call forSession(worker, agent) before each worker, so every
// session is drawn with the design the server resolved for it.
//
// Art packs (docs/packs.md): loadPacks(state.packs, base) fetches each pack's
// pack.json and PNG sheets from <base>packs/<id>/. A pack with workers becomes
// one more design, named by its id, with the same six functions drawn from
// the sheets. Scene props are read from the same loaded packs by scene-packs.js
// (BWWorkers.pack(id)).
//
// Used by the TV page and by the settings page's previews.
window.BWWorkers = (() => {
  const DESIGNS = [ // first = default; keep in step with protocol.Workers
    { name: "peg", file: "workers-peg.js", label: "Peg", hint: "original branchwall crew member" },
    { name: "bolt", file: "workers-bolt.js", label: "Bolt", hint: "a boxy site robot" },
    { name: "digby", file: "workers-digby.js", label: "Digby", hint: "a compact digger with a face" },
  ];
  const DEFAULT = DESIGNS[0].name;
  // Each agent's design unless settings say otherwise; keep in step with protocol.DefaultWorkers.
  const AGENT_DEFAULTS = { "claude-code": "peg", codex: "bolt", copilot: "digby", other: "peg" };
  const FNS = ["drawPet", "drawAsleep", "drawMini", "drawPetL", "drawAsleepL", "drawMiniL"];
  const sets = {};
  let map = {}, override = null, active = null;

  function loadScript(src) {
    return new Promise(ok => {
      const s = document.createElement("script");
      s.src = src;
      s.onload = () => ok(true);
      s.onerror = () => ok(false);
      document.head.appendChild(s);
    });
  }

  // load(base) loads every design from base ("" on the TV, "../tv/" in settings).
  async function load(base) {
    for (const d of DESIGNS) {
      window.personChip = undefined;
      if (!(await loadScript(base + d.file))) { console.warn("branchwall: could not load " + d.file); continue; }
      const set = {};
      for (const f of FNS) set[f] = window[f];
      set.personChip = window.personChip || window.wkPersonChip;
      if (FNS.every(f => typeof set[f] === "function")) sets[d.name] = set;
      else console.warn("branchwall: " + d.file + " is missing sprite functions");
    }
    use(DEFAULT);
    return Object.keys(sets);
  }

  function use(name) {
    const set = sets[name] || sets[DEFAULT] || sets[Object.keys(sets)[0]];
    if (!set || set === active) return;
    for (const k in set) window[k] = set[k];
    active = set;
  }

  // configure(display.workers, override): override (from ?workers=) wins for every agent.
  function configure(workers, over) {
    map = workers && typeof workers === "object" ? workers : {};
    override = over && sets[over] ? over : null;
  }

  // A session's design: ?workers= override, then the server's resolved
  // session.worker, then display.workers for its agent, then the agent's default.
  function designFor(worker, agent) {
    const a = agent || "claude-code";
    return override || (worker && sets[worker] ? worker : "") || map[a] || AGENT_DEFAULTS[a] || DEFAULT;
  }
  function forSession(worker, agent) { use(designFor(worker, agent)); }
  function forAgent(agent) { use(designFor("", agent)); }

  // "original" is the old name for Peg.
  function fromQuery(q) { return q === "original" ? "peg" : q; }

  // ================================================================ art packs
  const BUILTIN = new Set(DESIGNS.map(d => d.name));
  const ID_RE = /^[a-z][a-z0-9-]{1,31}$/;
  const SHEET_RE = /^[A-Za-z0-9][A-Za-z0-9._ -]*\.png$/i;
  const PROPS = ["station", "snowman", "birdhouse", "rocket", "ground", "edge"];
  const WEATHERS = ["snow"]; // scene.<style>.weather
  const STYLES = ["pipes", "rail"];
  const LINE_DIRS = ["right", "up", "down", "left"]; // scene.lines.tiles.<direction>, pack.json directions
  const packs = {}; // id -> { id, name, hash, description, json, imgs, recolor, workers, scene, chip, level, levels }
  let loading = Promise.resolve();

  // Detail levels (docs/packs.md, "Detail levels"): a lines pack may add sheets drawn at 2,
  // 3 or 4 image pixels per scene pixel (scene.lines.detail). The TV fetches only the level
  // it will draw: the highest that the screen shows at least 1:1, preferring one it shows at
  // a whole number of device pixels per image pixel. setDetail(k): the screen's device pixels
  // per scene pixel (app.js; it reloads the packs when the level that gives changes).
  let detailWant = 1;
  const LEVELS = [2, 3, 4];
  function levelsOf(json) {
    const d = json && json.scene && json.scene.lines && json.scene.lines.detail;
    return d && typeof d === "object" ? Object.keys(d).map(Number).filter(n => LEVELS.includes(n)).sort((a, b) => a - b) : [];
  }
  function pickLevel(levels, k) {
    const ok = [1].concat(levels || []).filter(L => L <= k + 1e-6);
    const whole = ok.filter(L => Math.abs(k / L - Math.round(k / L)) < 1e-6);
    return Math.max(...(whole.length ? whole : ok));
  }

  const warn = (id, msg) => console.warn("branchwall: art pack " + JSON.stringify(id) + ": " + msg);

  // An image file from a pack, decoded. createImageBitmap where available, else <img>.
  async function fetchImage(url) {
    const r = await fetch(url, { cache: "no-cache" });
    if (!r.ok) throw new Error(url + ": HTTP " + r.status);
    const blob = await r.blob();
    if (window.createImageBitmap) return createImageBitmap(blob);
    return new Promise((ok, fail) => {
      const img = new Image(), u = URL.createObjectURL(blob);
      img.onload = () => { URL.revokeObjectURL(u); ok(img); };
      img.onerror = () => { URL.revokeObjectURL(u); fail(new Error(url + ": not a PNG")); };
      img.src = u;
    });
  }

  const int = v => (typeof v === "number" && Number.isInteger(v) ? v : NaN);
  const pair = (v, def) => (v == null ? def : Array.isArray(v) && v.length === 2 ? [int(v[0]), int(v[1])] : [NaN, NaN]);

  // An animation from pack.json, checked against its sheet. Returns null (with a warning) if broken.
  // A sheet loaded at a detail level has k image pixels per scene pixel (img.bwK); at, cell
  // and origin stay in scene pixels, and drawing takes the source rectangle k times larger.
  function anim(id, where, a, imgs) {
    if (!a || typeof a !== "object") { warn(id, where + " is not an object"); return null; }
    const img = imgs[a.sheet];
    if (!img) { warn(id, where + ": no sheet " + JSON.stringify(a.sheet)); return null; }
    const k = img.bwK || 1, iw = img.width / k, ih = img.height / k;
    const [sx, sy] = pair(a.at, [0, 0]), [w, h] = pair(a.cell, null) || [NaN, NaN], [ox, oy] = pair(a.origin, [0, 0]);
    const frames = a.frames == null ? 1 : int(a.frames), fps = a.fps == null ? 6 : Number(a.fps);
    if (![sx, sy, w, h, ox, oy, frames].every(Number.isFinite) || w < 1 || h < 1 || frames < 1 || !(fps > 0 && fps <= 60)) { warn(id, where + ": bad at/cell/frames/fps/origin"); return null; }
    if (sx < 0 || sy < 0 || sx + w * frames > iw || sy + h > ih) { warn(id, where + ": frames fall outside " + a.sheet); return null; }
    // A scene station's door ([x, y] from the origin): where workers walk out. Bad: the built-in spot.
    let door = a.door == null ? null : pair(a.door, null);
    if (door && !door.every(Number.isFinite)) { warn(id, where + ": bad door, using the built-in one"); door = null; }
    return { sheet: a.sheet, img, k, sx, sy, w, h, ox, oy, frames, fps, door };
  }
  function animTable(id, where, obj, imgs) {
    if (!obj || typeof obj !== "object") return null;
    const out = {};
    for (const k of Object.keys(obj)) { const a = anim(id, where + "." + k, obj[k], imgs); if (a) { a.name = k; out[k] = a; } }
    return Object.keys(out).length ? out : null;
  }

  // Fetch and check one pack. Throws on anything that makes the whole pack unusable.
  async function fetchPack(p, base) {
    const dir = base + "packs/" + encodeURIComponent(p.id) + "/", q = "?h=" + encodeURIComponent(p.hash || "");
    const r = await fetch(dir + "pack.json" + q, { cache: "no-cache" });
    if (!r.ok) throw new Error("pack.json: HTTP " + r.status);
    const json = await r.json();
    if (!json || typeof json !== "object") throw new Error("pack.json is not an object");
    if (json.format !== 1) throw new Error("unknown format " + JSON.stringify(json.format));
    // Every sheet named anywhere in the pack, loaded once.
    const names = new Set();
    const collect = o => { if (o && typeof o === "object") for (const v of Object.values(o)) { if (v && typeof v.sheet === "string") names.add(v.sheet); else collect(v); } };
    collect(json.workers); collect(json.scene);
    const imgs = {};
    // A detail level: the sheets it lists are fetched in place of the base ones they stand for.
    const levels = levelsOf(json), level = pickLevel(levels, detailWant);
    const swap = level > 1 ? json.scene.lines.detail[String(level)] || {} : {};
    await Promise.all([...names].map(async n => {
      if (!SHEET_RE.test(n)) { warn(p.id, "bad sheet name " + JSON.stringify(n)); return; }
      const hi = typeof swap[n] === "string" && SHEET_RE.test(swap[n]) ? swap[n] : null;
      try {
        if (hi) {
          const img = await fetchImage(dir + encodeURIComponent(hi) + q);
          if (img.width % level || img.height % level) throw new Error(hi + " is not " + level + " times a sheet's size");
          img.bwK = level; imgs[n] = img; return;
        }
        imgs[n] = await fetchImage(dir + encodeURIComponent(n) + q);
      } catch (e) { warn(p.id, e.message); if (hi) try { imgs[n] = await fetchImage(dir + encodeURIComponent(n) + q); } catch (e2) { /* warned */ } }
    }));
    const recolor = [];
    for (const k of Array.isArray(json.recolor) ? json.recolor.slice(0, 8) : []) {
      if (k && /^#[0-9a-fA-F]{6}$/.test(k.key) && typeof k.shade === "number" && k.shade >= -1 && k.shade <= 1) recolor.push({ rgb: parseInt(k.key.slice(1), 16), shade: k.shade });
      else warn(p.id, "skipping bad recolor key " + JSON.stringify(k));
    }
    const pk = { id: p.id, name: String(json.name || p.name || p.id), hash: p.hash || "", description: typeof json.description === "string" ? json.description : "", json, imgs, recolor, workers: null, scene: null, chip: null, level, levels };
    const w = json.workers;
    if (w && typeof w === "object") {
      const pipes = animTable(p.id, "workers.pipes", w.pipes, imgs), rail = animTable(p.id, "workers.rail", w.rail, imgs);
      if (pipes || rail) pk.workers = { pipes, rail };
      if (w.chip) {
        const c = Object.assign({ cell: [7, 7] }, w.chip);
        pk.chip = anim(p.id, "workers.chip", c, imgs);
      }
    }
    const sc = json.scene;
    if (sc && typeof sc === "object") {
      const out = {};
      const weather = {};
      for (const st of STYLES) {
        let src = sc[st];
        if (src && typeof src === "object" && "weather" in src) { // an effect next to the props
          src = Object.assign({}, src);
          if (WEATHERS.includes(src.weather)) weather[st] = src.weather; else warn(p.id, "unknown scene." + st + ".weather " + JSON.stringify(src.weather));
          delete src.weather;
        }
        const t = animTable(p.id, "scene." + st, src, imgs) || (weather[st] ? {} : null);
        if (!t) continue;
        for (const k of Object.keys(t)) if (!PROPS.includes(k)) { warn(p.id, "unknown prop scene." + st + "." + k); delete t[k]; }
        if (Object.keys(t).length || weather[st]) out[st] = t;
      }
      if (Object.keys(out).length) { pk.scene = out; pk.weather = weather; }
      // scene.lines (docs/packs.md, "Lines"): the pack draws the lines too, with tiles per
      // direction, drawn by the scene engine (lines.js, engine.js) in any direction it declares.
      const L = sc.lines;
      if (L && typeof L === "object") {
        const tiles = {};
        for (const d of LINE_DIRS) {
          const t = L.tiles && animTable(p.id, "scene.lines.tiles." + d, L.tiles[d], imgs);
          if (t && t.straight) tiles[d] = t; else if (t) warn(p.id, "scene.lines.tiles." + d + " has no straight tile, skipped");
        }
        let lw = "";
        let src = L.props;
        if (L.weather != null) { if (WEATHERS.includes(L.weather)) lw = L.weather; else warn(p.id, "unknown scene.lines.weather " + JSON.stringify(L.weather)); }
        const props = animTable(p.id, "scene.lines.props", src, imgs) || {};
        for (const k of Object.keys(props)) if (!PROPS.includes(k)) { warn(p.id, "unknown prop scene.lines.props." + k); delete props[k]; }
        const dirs = (Array.isArray(json.directions) ? json.directions : []).filter(d => LINE_DIRS.includes(d));
        if (Object.keys(tiles).length) {
          const step = Number.isInteger(L.step) && L.step >= 6 && L.step <= 32 ? L.step : 12;
          // scene.lines.lamp: shift the CI lamp (along: + towards the tip; across: + away from the line).
          const shift = k => { const v = L.lamp && L.lamp[k]; if (v == null) return 0; if (Number.isInteger(v) && Math.abs(v) <= 64) return v; warn(p.id, "scene.lines.lamp." + k + " must be a whole number from -64 to 64"); return 0; };
          // scene.lines.merge.sweep: ms per commit between the .merging tiles starting, fork to join.
          let sweep = 0;
          if (L.merge && L.merge.sweep != null) { if (Number.isInteger(L.merge.sweep) && L.merge.sweep >= 0 && L.merge.sweep <= 1000) sweep = L.merge.sweep; else warn(p.id, "scene.lines.merge.sweep must be a whole number of ms from 0 to 1000"); }
          pk.lines = { tiles, props, step, after: ["keep", "fade", "fill"].includes(L.after_merge) ? L.after_merge : "keep",
            slant: L.slant === true, directions: dirs.length ? dirs : ["right"], lamp: { along: shift("along"), across: shift("across") }, merge: { sweep },
            detail: level, levels };
          pk.scene = pk.scene || {}; pk.scene.lines = props; pk.weather = Object.assign(pk.weather || {}, lw ? { lines: lw } : {});
        } else warn(p.id, "scene.lines has no usable tiles");
      }
    }
    if (!pk.workers && !pk.scene) throw new Error("no usable workers or scene");
    if (pk.workers && !(pk.workers.pipes && pk.workers.pipes.hammer) && !(pk.workers.rail && pk.workers.rail.hammer)) warn(p.id, "no hammer pose; poses without their own frames are not drawn");
    return pk;
  }

  // ---------------------------------------------------------------- recolouring
  // One recoloured copy of a sheet per (pack, sheet, colour), made once with
  // getImageData and kept in a small LRU cache. Never per frame.
  const RECOLOUR_MAX = 64, recoloured = new Map();
  const HEX_RE = /^#[0-9a-fA-F]{6}$/;
  function sheetFor(pk, a, hc) {
    if (!pk.recolor.length) return a.img;
    const c = HEX_RE.test(hc || "") ? hc.toLowerCase() : "#9aa3b5";
    const key = pk.id + "|" + pk.hash + "|" + a.sheet + "|" + c;
    let cv = recoloured.get(key);
    if (cv) { recoloured.delete(key); recoloured.set(key, cv); return cv; }
    cv = document.createElement("canvas");
    cv.width = a.img.width; cv.height = a.img.height;
    const cx = cv.getContext("2d", { willReadFrequently: true });
    cx.drawImage(a.img, 0, 0);
    try {
      const d = cx.getImageData(0, 0, cv.width, cv.height), px = d.data;
      const to = new Map(pk.recolor.map(k => [k.rgb, hex(shade(c, k.shade))]));
      for (let i = 0; i < px.length; i += 4) {
        if (!px[i + 3]) continue;
        let rep = to.get(px[i] << 16 | px[i + 1] << 8 | px[i + 2]);
        // A part-transparent pixel can come back a step off after premultiplying; allow 2.
        if (!rep && px[i + 3] < 255) for (const [k, v] of to) if (Math.abs((k >> 16) - px[i]) <= 2 && Math.abs((k >> 8 & 255) - px[i + 1]) <= 2 && Math.abs((k & 255) - px[i + 2]) <= 2) { rep = v; break; }
        if (rep) { px[i] = rep[0]; px[i + 1] = rep[1]; px[i + 2] = rep[2]; }
      }
      cx.putImageData(d, 0, 0);
    } catch (e) { warn(pk.id, "could not recolour " + a.sheet + ": " + e.message); }
    recoloured.set(key, cv);
    while (recoloured.size > RECOLOUR_MAX) recoloured.delete(recoloured.keys().next().value);
    return cv;
  }
  function dropRecoloured(id) { for (const k of [...recoloured.keys()]) if (k.startsWith(id + "|")) recoloured.delete(k); }

  // ---------------------------------------------------------------- drawing
  // frame = floor((t + seed) * fps) mod frames. (x, y) is the drawing point; the
  // frame's origin lands on it. flipW > 0 mirrors the frame inside a box flipW
  // wide whose left edge is x, so a flipped helper stays in the same place.
  function frameOf(a, t, seed) {
    if (a.frames < 2) return 0;
    const f = Math.floor((t + (seed || 0)) * a.fps) % a.frames;
    return f < 0 ? f + a.frames : f;
  }
  function drawFrame(src, a, f, x, y, flipW, alpha) {
    const k = a.k || 1, sx = (a.sx + f * a.w) * k, sy = a.sy * k, sw = a.w * k, sh = a.h * k;
    x = Math.round(x); y = Math.round(y);
    g.imageSmoothingEnabled = false;
    if (!flipW && alpha == null) { g.drawImage(src, sx, sy, sw, sh, x - a.ox, y - a.oy, a.w, a.h); return; }
    g.save();
    if (alpha != null) g.globalAlpha *= alpha;
    if (flipW) { g.translate(x + flipW, 0); g.scale(-1, 1); g.drawImage(src, sx, sy, sw, sh, -a.ox, y - a.oy, a.w, a.h); }
    else g.drawImage(src, sx, sy, sw, sh, x - a.ox, y - a.oy, a.w, a.h);
    g.restore();
  }

  // Pose fallbacks (docs/packs.md): flag<->wave, pat/wrench -> hammer, asleep -> sit,
  // carry -> walk, anything else -> hammer. Without walk, helpers are not drawn.
  // stroll (the worker walking to new work) -> hammer, drawn with a hop (pet() below).
  const FALLBACK = { flag: ["wave"], wave: ["flag"], asleep: ["sit"], carry: ["walk"], walk: [] };
  function pick(tab, pose) {
    if (!tab) return null;
    if (tab[pose]) return tab[pose];
    for (const f of FALLBACK[pose] || []) if (tab[f]) return tab[f];
    return pose === "walk" || pose === "carry" ? null : tab.hammer || null;
  }
  // Boxes the built-in workers fit in: pet poses and walk/carry, per size.
  const BOX = { pipes: { pet: [15, 12], walk: [9, 8] }, rail: { pet: [19, 16], walk: [11, 10] } };
  // Without rail frames, pipes frames stand on the rail feet row, centred in the rail box.
  const P2R = { pet: [2, 4], walk: [1, 2] };

  // A set of the six sprite functions (plus personChip) drawn from a pack.
  function packSet(pk) {
    const W = pk.workers;
    // The animation for a pose at a size, and the offset/box to draw it with.
    function resolve(size, pose, kind) {
      if (size === "rail") {
        const a = pick(W.rail, pose);
        if (a) return { a, dx: 0, dy: 0, bw: BOX.rail[kind][0] };
        const b = pick(W.pipes, pose);
        return b ? { a: b, dx: P2R[kind][0], dy: P2R[kind][1], bw: BOX.pipes[kind][0] } : null;
      }
      const a = pick(W.pipes, pose);
      return a ? { a, dx: 0, dy: 0, bw: BOX.pipes[kind][0] } : null;
    }
    const pet = size => (x, y, hc, pose, t, seed) => {
      // The renderers' pet-size "walk" pose is "stroll" in a pack, where "walk" is the helper's.
      if (pose === "walk") pose = "stroll";
      const r = resolve(size, pose, "pet");
      if (!r) return;
      // Without stroll frames, the fallback (hammer) hops along: up a pixel every other eighth of a second.
      const hop = pose === "stroll" && r.a.name !== "stroll" ? -(Math.floor((t + (seed || 0)) * 8) & 1) : 0;
      drawFrame(sheetFor(pk, r.a, hc), r.a, frameOf(r.a, t, seed), x + r.dx, y + r.dy + hop, 0, pose === "asleep" ? 0.78 : null);
    };
    const mini = size => (x, y, hc, t, seed, carrying, dir) => {
      const r = resolve(size, carrying ? "carry" : "walk", "walk");
      if (!r) return;
      drawFrame(sheetFor(pk, r.a, hc), r.a, frameOf(r.a, t, seed), x + r.dx, y + r.dy, dir < 0 ? r.bw : 0, null);
    };
    const drawPet = pet("pipes"), drawPetL = pet("rail");
    return {
      drawPet, drawPetL,
      drawAsleep: (x, y, hc, t, seed) => drawPet(x, y, hc, "asleep", t, seed),
      drawAsleepL: (x, y, hc, t, seed) => drawPetL(x, y, hc, "asleep", t, seed),
      drawMini: mini("pipes"), drawMiniL: mini("rail"),
      personChip: (x, y, c) => {
        if (pk.chip) drawFrame(sheetFor(pk, pk.chip, c), pk.chip, 0, x, y, 0, null);
        else R(x, y, 7, 7, c);
      },
      pack: pk.id,
    };
  }

  // loadPacks(state.packs, base): fetch new and changed packs, drop ones no longer
  // listed. base is the site root relative to the page ("../" on /tv/ and /settings/).
  // Never throws; calls run one after another. Resolves to designs().
  function loadPacks(list, base) {
    const run = loading.then(() => syncPacks(list, base || "")).catch(e => { console.warn("branchwall: loading art packs failed", e); return designs(); });
    loading = run;
    return run;
  }
  async function syncPacks(list, base) {
    const want = new Map();
    for (const p of Array.isArray(list) ? list : []) {
      if (!p || typeof p.id !== "string" || !ID_RE.test(p.id) || BUILTIN.has(p.id)) { if (p) warn(p && p.id, "bad or built-in id, skipped"); continue; }
      want.set(p.id, p);
    }
    const drop = id => {
      delete packs[id]; dropRecoloured(id);
      if (sets[id] && sets[id].pack) { if (active === sets[id]) active = null; delete sets[id]; }
    };
    for (const id of Object.keys(packs)) if (!want.has(id)) drop(id);
    await Promise.all([...want.values()].map(async p => {
      const old = packs[p.id];
      if (old && old.hash === (p.hash || "") && old.hash && pickLevel(old.levels, detailWant) === old.level) return;
      try {
        const pk = await fetchPack(p, base);
        drop(p.id);
        packs[p.id] = pk;
        if (pk.workers) sets[p.id] = packSet(pk);
      } catch (e) { warn(p.id, (e && e.message) || String(e)); drop(p.id); }
    }));
    active = null; // a replaced set may have been the one in the globals
    return designs();
  }

  // Built-in designs (pack: false), then loaded worker packs, for pickers and previews.
  function designs() {
    const out = DESIGNS.filter(d => sets[d.name]).map(d => ({ name: d.name, label: d.label, hint: d.hint, pack: false }));
    for (const id of Object.keys(packs).sort()) {
      const pk = packs[id];
      if (pk.workers && sets[id]) out.push({ name: id, label: pk.name, hint: pk.description || "uploaded pack", pack: true });
    }
    return out;
  }

  return {
    DESIGNS, DEFAULT, AGENT_DEFAULTS, load, use, configure, designFor, forSession, forAgent, fromQuery, has: n => !!sets[n],
    loadPacks, designs, pickLevel,
    setDetail(k) { detailWant = k > 0 ? k : 1; },
    // For scene-packs.js: a loaded pack record, the shared frame helpers.
    pack: id => packs[id] || null,
    frameOf, drawFrame,
  };
})();
