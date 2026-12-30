"use strict";
// app.js: wires stream -> adapter -> renderer and runs the frame loop.

(() => {
  const cv = document.getElementById("c");
  const ctx = cv.getContext("2d");
  const FPS = Math.max(1, Math.min(60, parseFloat(Q.get("fps")) || 20));
  const qBool = k => (Q.has(k) ? Q.get(k) !== "0" : null);
  // A look option for this screen: the address (?k=) wins, then this browser's choice from
  // the quick settings (quick.js, localStorage "branchwall.tv.<k>"), then the server's display.
  const pref = k => { if (Q.has(k)) return Q.get(k); try { return localStorage.getItem("branchwall.tv." + k); } catch (e) { return null; } };
  const OPTS = { oddjobs: qBool("oddjobs") ?? qBool("offrepo"), nicks: qBool("nicks"), branches: Number(Q.get("branches")) || 0 };

  // ---------------------------------------------------------------- clock
  // ?now=<ISO time> starts the clock at that moment; ?now=state uses the state's generated_at.
  // Otherwise the local clock, corrected for skew against generated_at when the two are
  // within 5 minutes (a TV or Pi with a drifting clock). A stale file is not "corrected".
  const t0 = performance.now(), nowQ = Q.get("now");
  let fixedStart = nowQ && nowQ !== "state" && isFinite(Date.parse(nowQ)) ? Date.parse(nowQ) : null;
  let skew = 0;
  const now = () => (fixedStart != null ? fixedStart + (performance.now() - t0) : Date.now() + skew);

  // ---------------------------------------------------------------- state
  let state = null, stateSeq = 0, builtSeq = -1, builtMinute = -1, builtPage = -1;
  let scene = null, sceneKey = "", renderer = null, rendererStyle = null, dirty = true;

  function onState(s) {
    const gen = Date.parse(s.generated_at);
    if (isFinite(gen)) {
      if (nowQ === "state" && fixedStart == null) fixedStart = gen - (performance.now() - t0);
      const d = gen - Date.now();
      skew = Math.abs(d) < 5 * 60000 ? d : 0;
    }
    if (held) { noteGone(held, s); held = s; return; } // a deletion is still falling: wait with the rest
    const fresh = noteGone(state, s);
    if (fresh.length && deleteAnim() !== "none") {
      // Two steps, so nothing else moves while it falls: first the old layout with only the
      // deleted branches taken out (scene.gone; the renderer knocks them down), then, once
      // the pieces have landed, the new state with the other branches in their new places.
      gone = fresh; held = s; heldAt = performance.now(); stateSeq++;
      const wait = setInterval(() => {
        const k = performance.now() - heldAt, busy = window.BWDemolish && BWDemolish.active();
        if (k < 400 || (busy && k < 8000)) return; // 400 ms: time for the next frame to start it
        clearInterval(wait);
        state = held; held = null; gone = []; stateSeq++;
      }, 100);
      return;
    }
    state = s; stateSeq++;
  }
  const deleteAnim = () => { const v = pref("delete_anim"); return v && v !== "full" ? v : (state && state.display && state.display.delete_anim) || ""; };

  // Deleted branches (demolish.js): a pushed, unmerged branch that is in the old state
  // and missing from the new one, in a repo that is still there. While it falls, gone
  // lists it (as scene.gone) and held keeps the new state back.
  let gone = [], merging = [], held = null, heldAt = 0;
  const MERGE_MS = 8000; // how long scene.merging lists a merge
  function noteGone(prev, next) {
    const t = Date.now(), fresh = [];
    if (!prev || !next) return fresh;
    const now = new Map();
    for (const r of next.repos || []) if (r && r.id) now.set(r.id, new Set((r.branches || []).map(b => b && b.name)));
    for (const r of prev.repos || []) {
      const names = r && now.get(r.id);
      if (!names) continue;
      for (const b of r.branches || []) if (b && b.pushed && !b.merged && !names.has(b.name)) fresh.push({ repo: r.id, name: b.name, at: t });
    }
    // Merges (pipes.js, rail.js): a branch that was open and is now merged, or that first
    // shows up already merged in the last 5 minutes (made and merged between two syncs).
    merging = merging.filter(m => t - m.at < MERGE_MS);
    const before = new Map();
    for (const r of prev.repos || []) if (r && r.id) before.set(r.id, new Map((r.branches || []).filter(Boolean).map(b => [b.name, b])));
    for (const r of next.repos || []) {
      const old = r && before.get(r.id);
      if (!old) continue;
      for (const b of r.branches || []) {
        if (!b || !b.merged) continue;
        const o = old.get(b.name), mt = Date.parse(b.merged.at);
        if (o ? !o.merged : t - mt < 5 * 60000) merging.push({ repo: r.id, name: b.name, at: t });
      }
    }
    return fresh;
  }

  // Layout (display.layout, ?layout= to override): "pages" rotates screens of lanes,
  // "scroll" draws every lane in one tall column and pans it slowly up and down.
  function pickLayout() {
    if (renderer && renderer.vertical) return "pages"; // lanes side by side (engine.js, up and down): nothing to scroll
    const q = pref("layout");
    if (q === "pages" || q === "scroll") return q;
    return state && state.display && state.display.layout === "scroll" ? "scroll" : "pages";
  }

  // The mouse pointer: hidden unless display.show_cursor (?cursor=1 / ?cursor=0 override).
  let cursorShown = null;
  function applyCursor() {
    const q = pref("cursor");
    const show = q != null ? q !== "0" : !!(state && state.display && state.display.show_cursor);
    if (show === cursorShown) return;
    cursorShown = show;
    document.documentElement.style.cursor = document.body.style.cursor = show ? "default" : "none";
  }

  // The operating-system mark after a worker's name (display.os_marks; ?os= or the quick
  // settings override): common.js draws and measures it, so a change lays the lanes out again.
  function applyOsMarks() {
    const ok = v => (v === "icons" || v === "text" || v === "none" ? v : "");
    const want = ok(pref("os")) || ok(state && state.display && state.display.os_marks) || "icons";
    if (want !== OS_MARKS) { setOsMarks(want); zoomView = ""; rebuild(); }
  }

  // Orientation: a portrait screen (taller than wide) gets each style's portrait canvas,
  // 9:16, where lanes are shorter and more of them stack up (pipes.js, rail.js).
  // ?orientation=portrait|landscape (or the quick settings) fixes it; auto (the default)
  // goes by the window's shape. view=states is laid out for the landscape canvas.
  function pickOrient() {
    if (VIEW === "states") return "landscape";
    const q = pref("orientation");
    if (q === "portrait" || q === "landscape") return q;
    return innerHeight > innerWidth ? "portrait" : "landscape";
  }

  // A scene pack that draws its own lines (scene.lines) is drawn by the scene engine
  // (engine.js), in a direction it declares: ?direction= (or the quick settings), else
  // display.direction, else the pack's first (BWScene.direction). ?style= still wins.
  // Ledger is the default: display.style "ledger", or a state that names no style.
  function pickStyle() {
    const q = pref("style");
    if (q === "pipes" || q === "rail") return q;
    const ds = state && state.display && state.display.style;
    const pixel = ds === "pipes" || ds === "rail";
    // Ledger (ledger.js) draws its own lines in any direction, and a scene pack does not
    // apply to it: ?style=ledger or ledger-up (or display.style "ledger"), its direction
    // from the address, the quick settings or display.direction. view=states: left to right.
    const ql = /^ledger(?:-(right|up|down|left))?$/.exec(q || "");
    const ledger = () => {
      const d = VIEW === "states" ? "right" : (ql && ql[1]) || pref("direction") || (state && state.display && state.display.direction) || "";
      return "ledger-" + (["right", "up", "down", "left"].includes(d) ? d : "right");
    };
    if (ql || (!q && !pixel)) return ledger();
    // The scene engine, for a scene pack with its own lines: ?style=lines-up (or
    // ?direction=up, quick settings, display.direction) picks one of the pack's directions.
    const qd = /^lines-(right|up|down|left)$/.exec(q || "");
    if (VIEW !== "states" && window.BWScene && BWScene.lines()) return "lines-" + BWScene.direction((qd && qd[1]) || pref("direction") || (state && state.display && state.display.direction) || "");
    // ?style=lines-up before its pack has loaded: Pipeworks for that moment, as before.
    return pixel ? ds : qd ? "pipes" : ledger();
  }

  // ---------------------------------------------------------------- zoom
  // Each style has its own canvas (Pipeworks 640x360, Branch Line 960x540), drawn at a
  // whole-number scale when the window allows (fitCanvas). Zooming out draws a bigger
  // canvas at a smaller whole number of device pixels per scene pixel: the art keeps its
  // size in scene pixels and more fits (more slots across, more lanes per page). A zoomed
  // canvas is 16:9, the largest that fits the window at that scale.
  // ?zoom=N forces N device pixels per scene pixel (0.25 to 8 in quarter steps) (never a canvas smaller than the style's
  // own). ?zoom=auto (the default) tries the usual look, then each smaller scale down to the
  // floor (a canvas of at most 960x540: x2 on 1080p, x3 on 1440p, x4 on 4K, x1 on smaller screens),
  // and takes the first whose lanes fit on one page; if none does, the one with the
  // fewest pages (the larger scale on a tie). It decides again only when the window, the
  // style or the shape of the lanes (count, extra rows per page) changes.
  // ?zoom= wins over display.zoom (set on the settings page); 0 = automatic.
  // Zoom goes in quarter steps (0.25 to 8). Below 1 a scene pixel is smaller than a device
  // pixel: much more fits, and the canvas is smoothed as it is shrunk (sizeCanvas) so thin
  // lines do not drop out. Between whole numbers the pixels stay sharp but uneven.
  const zoomOf = v => { const x = Math.round(Number(v) * 4) / 4; return x >= 0.25 ? Math.min(8, x) : 0; };
  const zoomPick = () => { const v = pref("zoom"); return zoomOf(v != null ? v : state && state.display && state.display.zoom); };
  const BASE = {}; // style (+ "|p" in portrait) -> a renderer at the style's own size, for W0, H0 and layoutFor
  // The portrait canvas is the landscape one turned on its side: 360x640, 540x960.
  function baseOf(st, port) {
    const k = st + (port ? "|p" : "");
    if (!BASE[k]) { const l = port ? baseOf(st, false) : null; BASE[k] = port ? RENDERERS[st](l.H0, l.W0, { portrait: true }) : RENDERERS[st](); }
    return BASE[k];
  }
  const curBase = () => baseOf(rendererStyle, !!(zoom && zoom.portrait));
  let zoom = null, zoomView = "", zoomShape = "";
  // The canvas sizes to try, largest scale first: { W, H, css (null: fitCanvas), scale, slots, pageUnits, portrait }.
  // In portrait the same, turned: 9:16 canvases, and a floor of at most 540x960.
  function zoomOptions(st) {
    const port = pickOrient() === "portrait", b = baseOf(st, port), W0 = b.W0 || b.W, H0 = b.H0 || b.H;
    const AW = port ? 9 : 16, AH = port ? 16 : 9;
    const dpr = screenDPR(), dw = innerWidth * dpr, dh = innerHeight * dpr;
    const fit = Math.min(innerWidth / W0, innerHeight / H0);
    const lay = (W, H) => (b.layoutFor ? b.layoutFor(W, H) : {});
    const native = Object.assign({ W: W0, H: H0, css: null, scale: fitScale(W0, H0), portrait: port }, lay(W0, H0)); // as fitCanvas
    const at = n => {
      const m = Math.floor(Math.min(dw / n / AW, dh / n / AH)), W = AW * m, H = AH * m;
      return W > W0 && H > H0 ? Object.assign({ W, H, css: n / dpr, scale: n, portrait: port }, lay(W, H)) : null;
    };
    if (VIEW === "states") return [native]; // the pet-states sheet is laid out for the usual canvas
    const ZQ = zoomPick();
    if (ZQ) return [at(ZQ) || (ZQ / dpr <= fit ? Object.assign({}, native, { css: ZQ / dpr, scale: ZQ }) : native)];
    // Auto never goes below the scale that keeps the canvas at most 960x540 scene pixels
    // (x2 on 1080p, x3 on 1440p, x4 on 4K), so text stays the same size on any TV; ?zoom=
    // can go lower. Rounded up: rounding down gave x2 on 1440p, a 1280x720 canvas and
    // text two thirds the size. Screens below 1080p (r < 2) go down to x1, as before.
    const r = port ? Math.min(dw / 540, dh / 960) : Math.min(dw / 960, dh / 540), floor = r < 2 ? 1 : Math.ceil(r - 1e-9);
    const out = [native];
    for (let n = Math.ceil(native.scale - 1e-9) - 1; n >= floor; n--) { const z = at(n); if (z) out.push(z); }
    return out;
  }
  const viewKey = () => [rendererStyle, innerWidth, innerHeight, screenDPR(), VIEW, pickLayout(), zoomPick(), pickOrient()].join(",");
  const shapeOf = sc => JSON.stringify([sc.repoCount, sc.shapes]);
  const buildAt = (z, n) => {
    // This screen's lane options (quick.js) over the server's; "full"/"start" pick the server's default wording.
    const over = {};
    for (const k of ["branch_label", "idle_text", "ahead_text", "history_days", "merge_anim", "delete_anim", "row_gap", "branch_gap", "header_people", "theme"]) {
      const v = pref(k);
      if (v != null && v !== "") over[k] = ["history_days", "row_gap", "branch_gap"].includes(k) ? Number(v) : v === "full" || v === "start" ? "" : v;
    }
    if (/^lines|^ledger-(up|down)/.test(rendererStyle || "")) over.branch_label = ""; // the scene engine (and Ledger's columns) put names where its direction has room
    const st = Object.keys(over).length ? Object.assign({}, state, { display: Object.assign({}, state.display, over) }) : state;
    const sc = Adapter.build(st, n, Object.assign({ style: rendererStyle, slots: z.slots, pageUnits: z.pageUnits, pageUnitsMin: z.pageUnitsMin, side: z.side, tip: z.tip }, OPTS));
    const sn = pref("snow"); if (sn === "on" || sn === "off") sc.snow = sn; // this screen's snow choice
    sc.gone = gone; // being deleted: the renderer leaves them out and knocks them down
    sc.merging = merging; // the renderers time the animation from each entry's at (Date.now() ms)
    return sc;
  };
  function sizeCanvas() {
    cv.style.imageRendering = (zoom && zoom.scale < 1) || (renderer && renderer.smooth) ? "auto" : ""; // ledger.js: smooth vector art, never pixelated // shrunk below a device pixel: smooth, not every other pixel
    if (zoom && zoom.composite) { cv.style.width = renderer.W * zoom.css + "px"; cv.style.height = zoom.Hv * zoom.css + "px"; }
    else if (!zoom || zoom.css == null) fitCanvas(cv, renderer.W, renderer.H);
    else { cv.style.width = renderer.W * zoom.css + "px"; cv.style.height = renderer.H * zoom.css + "px"; }
  }
  // A new size means a new renderer (its layout constants follow W and H) and so a new
  // static layer; the caller sets the scene. In the scroll layout the renderer draws into
  // an off-screen canvas holding every lane, and frame() copies the header, a window of
  // lanes and the footer onto the visible canvas (see "Scroll layout" below).
  // A scene pack with detail levels (the scene engine, docs/packs.md "Detail levels") draws
  // with renderer.detail image pixels per scene pixel: the canvases are that many times the
  // scene's size and drawn with that transform (frame()); their CSS size is unchanged.
  let off = null, offCtx = null;
  const det = () => (renderer && renderer.detail > 1 ? renderer.detail : 1);
  function useZoom(st, z) {
    if (!renderer || st !== rendererStyle || z.W !== renderer.W || z.H !== renderer.H || !!renderer.portrait !== !!z.portrait) {
      renderer = RENDERERS[st](z.W, z.H, { portrait: !!z.portrait });
      sceneKey = ""; dirty = true;
      if (!renderer.smooth) document.body.style.background = ""; // ledger.js sets its theme's
    }
    // A renderer that draws at the screen's resolution (ledger.js) is told the zoom's scale:
    // its detail (canvas pixels per scene pixel) follows it.
    if (renderer.setScale && renderer.setScale(z.scale)) dirty = true;
    const d = det(), RW = renderer.W * d;
    if (z.composite) {
      if (!off) { off = document.createElement("canvas"); offCtx = off.getContext("2d"); }
      if (off.width !== RW || off.height !== renderer.H * d) { off.width = RW; off.height = renderer.H * d; }
      if (cv.width !== RW || cv.height !== z.Hv * d) { cv.width = RW; cv.height = z.Hv * d; dirty = true; }
    } else if (cv.width !== RW || cv.height !== renderer.H * d) { cv.width = RW; cv.height = renderer.H * d; dirty = true; }
    rendererStyle = st; zoom = z;
    sizeCanvas();
  }
  // Scroll layout. The scale is the usual auto zoom's when every lane fits on one screen,
  // else the auto zoom floor's (as many slots across as the usual look ends on). The
  // visible canvas is the window's height in scene pixels: the header at the top, the
  // footer (its height chosen by whoever is watching, kept per browser) at the bottom,
  // and between them a window onto the lanes. The renderer's canvas is as tall as every
  // lane plus that footer; pages shrink as the canvas grows, so a binary search finds the
  // page size (pageUnits) that holds every lane at once.
  const footKey = port => "branchwall.footer." + rendererStyle + (port ? ".portrait" : "");
  function footerFor(Hv, b) {
    const lo = Math.max(12, Math.round(b.foot0 * 0.4));
    const hi = Math.max(lo, Math.floor((Hv - b.header) * 0.7));
    let want = NaN;
    try { want = parseInt(localStorage.getItem(footKey(b.portrait)), 10); } catch (e) { /* storage off */ }
    return Math.max(lo, Math.min(hi, isFinite(want) ? want : b.foot0));
  }
  function scrollZoom(n, z) {
    const b = baseOf(rendererStyle, !!z.portrait);
    const css = z.css != null ? z.css : z.scale / screenDPR();
    const Hv = Math.max(b.header + 40, Math.floor(innerHeight / css + 1e-6));
    const at = H => Object.assign({}, z, { css }, b.layoutFor ? b.layoutFor(z.W, H) : {});
    let H = Hv;
    if (buildAt(at(H), n).pages > 1) {
      let lo = Hv, hi = Hv * 16;
      if (buildAt(at(hi), n).pages <= 1) while (hi - lo > 4) { const mid = Math.floor((lo + hi) / 2); if (buildAt(at(mid), n).pages <= 1) hi = mid; else lo = mid; }
      H = hi;
    }
    const t = at(H), sc = buildAt(t, n);
    const fh = footerFor(Hv, b), foot = b.footFor(sc);
    return { z: Object.assign(t, { H: foot + fh, Hv, fh, foot, composite: true }), sc };
  }
  function chooseZoom(n) {
    const list = zoomOptions(rendererStyle);
    let best = list[0], bestSc = null;
    for (const z of list) {
      const sc = buildAt(z, n);
      if (!bestSc || sc.pages < bestSc.pages) { best = z; bestSc = sc; }
      if (sc.pages <= 1) break;
    }
    if (pickLayout() === "scroll" && VIEW !== "states") {
      const r = scrollZoom(n, bestSc.pages <= 1 ? best : list[list.length - 1]);
      best = r.z; bestSc = r.sc;
    }
    zoomView = viewKey(); zoomShape = shapeOf(bestSc);
    if (best !== zoom) dirty = true;
    useZoom(rendererStyle, best);
  }

  function ensureRenderer() {
    const st = pickStyle();
    if (st === rendererStyle) return;
    useZoom(st, zoomOptions(st)[0]); // the usual look until there is a state to fit
    zoomView = ""; builtSeq = -1; sceneKey = ""; dirty = true;
  }
  addEventListener("resize", () => { if (renderer) sizeCanvas(); });

  // Rebuild the scene when the state changes, every minute (the "12m" labels, dimming)
  // and when the page of lanes rotates. Redraw the static layer only if it really changed.
  function refreshScene(n) {
    if (!state) return;
    const minute = Math.floor(n / 60000), page = Math.floor(n / Adapter.PAGE_MS);
    const view = viewKey();
    if (builtSeq === stateSeq && minute === builtMinute && page === builtPage && view === zoomView) return;
    builtSeq = stateSeq; builtMinute = minute; builtPage = page;
    let sc;
    try {
      // Zoom: decided again when the window or style changed, or the lanes changed shape.
      if (view !== zoomView) chooseZoom(n);
      sc = buildAt(zoom, n);
      if (shapeOf(sc) !== zoomShape) { chooseZoom(n); sc = buildAt(zoom, n); }
    }
    catch (e) { console.error("branchwall: could not lay out the state", e); return; }
    const key = JSON.stringify(sc);
    if (key === sceneKey) return;
    sceneKey = key; scene = sc;
    renderer.setScene(sc);
    dirty = true;
  }

  // Worker design per agent: display.workers, or ?workers= for every session.
  const workersQ = BWWorkers.fromQuery(Q.get("workers"));
  let workersKey = null;
  function applyWorkers() {
    const map = state && state.display && state.display.workers;
    const key = JSON.stringify([map || null, workersQ]);
    BWWorkers.configure(map, workersQ);
    BWWorkers.forAgent(null); // header chips and anything not tied to a session
    if (key !== workersKey) { workersKey = key; builtSeq = -1; sceneKey = ""; dirty = true; }
  }

  // Art packs (docs/packs.md): load state.packs when the list or a hash changes, then
  // rebuild. The TV is served at /tv/ and packs at /packs/<id>/, hence "../".
  let packsKey = null, sceneKeyPack = null;
  function rebuild() { builtSeq = -1; sceneKey = ""; dirty = true; }
  // ?scene=<pack id> overrides display.scene (scene= alone: the built-in scene). With
  // ?scene= or a pack in ?workers=, the server's packs are loaded too, so a sample state
  // (?state=) can preview an installed pack: the settings page's pack preview does this.
  const sceneQ = Q.has("scene") ? Q.get("scene") : null;
  let serverPacks = [];
  if (sceneQ || (workersQ && !BWWorkers.DESIGNS.some(d => d.name === workersQ))) {
    // The view's state, like the stream's: a view's TV never fetches all repos.
    fetch("../api/v1/state" + Stream.viewQuery, { cache: "no-store" }).then(r => r.ok ? r.json() : null)
      .then(s => { if (s && Array.isArray(s.packs)) { serverPacks = s.packs; packsKey = null; } })
      .catch(() => {});
  }
  // Detail levels: the scene pack's sheets at the level this screen shows best (device
  // pixels per scene pixel, from the zoom; ?detail=N caps it, 1 = the base sheets). When
  // that is not the level loaded, the pack is fetched again at it (only that level's sheets).
  let detailAsked = 0;
  const detailCap = () => { const v = Number(pref("detail")); return v >= 1 ? v : Infinity; };
  const devPerScene = () => Math.min(detailCap(), zoom ? zoom.scale : fitScale(pickOrient() === "portrait" ? 540 : 960, pickOrient() === "portrait" ? 960 : 540));
  BWWorkers.setDetail(devPerScene());
  function applyDetail() {
    const lv = BWScene.detailLevels();
    if (!lv.length) return;
    const k = devPerScene(), L = BWWorkers.pickLevel(lv, k);
    if (L === BWScene.detail() || L === detailAsked) return;
    detailAsked = L; BWWorkers.setDetail(k); packsKey = null;
  }
  function applyPacks() {
    applyDetail();
    const own = (state && Array.isArray(state.packs)) ? state.packs : [];
    const list = own.concat(serverPacks.filter(p => p && !own.some(o => o && o.id === p.id)));
    const key = JSON.stringify(list.map(p => [p && p.id, p && p.hash]));
    if (key !== packsKey) {
      packsKey = key;
      BWWorkers.loadPacks(list, "../").then(() => { workersKey = null; rebuild(); });
    }
    // Scene pack from display.scene; the static layer is rebuilt when it or its content changes.
    BWScene.use(sceneQ != null ? sceneQ : state && state.display && typeof state.display.scene === "string" ? state.display.scene : "");
    const sk = BWScene.key();
    if (sk !== sceneKeyPack) {
      sceneKeyPack = sk; rebuild();
      // The scene engine's renderers read the pack's lines when they are made: make them again.
      for (const k of Object.keys(BASE)) if (/^lines/.test(k)) delete BASE[k];
      if (/^lines/.test(rendererStyle || "")) { renderer = null; useZoom(rendererStyle, zoomOptions(rendererStyle)[0]); zoomView = ""; }
    }
  }

  // ---------------------------------------------------------------- scroll layout
  // The lanes window pans from the top to the bottom and back, easing in and out, with a
  // pause at each end (frozen at the top with ?t=). Whoever is watching can scroll it with
  // the mouse wheel, by dragging, or with the arrow, Page Up/Down, Home and End keys; the
  // automatic scroll carries on from there after RESUME_S seconds (?resume= to change).
  // Dragging the footer's top edge (or Shift + up/down) sets its height, kept per browser.
  const SCROLL_PX_S = 18, SCROLL_PAUSE_S = 12;
  const RESUME_S = (() => { const v = Number(Q.get("resume")); return v > 0 ? v : 30; })();
  let sy = 0, manualUntil = 0, resizeTo = null;
  let auto = { phase: "pause", until: performance.now() + SCROLL_PAUSE_S * 1000, dir: 1 };
  const composite = () => !!(zoom && zoom.composite && renderer && off);
  const lanesWin = () => zoom.Hv - renderer.header - zoom.fh;
  const travel = () => (composite() ? Math.max(0, zoom.foot - renderer.header - lanesWin()) : 0);
  function stepScroll(ms) {
    const tr = travel();
    if (tr <= 0 || FIXED_T != null) { sy = 0; return; }
    sy = Math.max(0, Math.min(tr, sy));
    if (ms < manualUntil) return;
    const speed = SCROLL_PX_S / zoom.css; // scene px per second
    if (auto.phase === "pause") {
      if (ms < auto.until) return;
      let target = auto.dir > 0 ? tr : 0;
      if (Math.abs(target - sy) < 1) { auto.dir = -auto.dir; target = auto.dir > 0 ? tr : 0; }
      auto = { phase: "move", dir: auto.dir, y0: sy, target, t0: ms, dur: Math.max(0.5, Math.abs(target - sy) / speed) * 1000 };
    }
    if (auto.target !== (auto.dir > 0 ? tr : 0)) { // the lanes changed height mid-move
      auto = { phase: "move", dir: auto.dir, y0: sy, target: auto.dir > 0 ? tr : 0, t0: ms, dur: Math.max(0.5, Math.abs((auto.dir > 0 ? tr : 0) - sy) / speed) * 1000 };
    }
    const f = Math.min(1, (ms - auto.t0) / auto.dur);
    sy = auto.y0 + (auto.target - auto.y0) * (0.5 - 0.5 * Math.cos(Math.PI * f));
    if (f >= 1) auto = { phase: "pause", until: ms + SCROLL_PAUSE_S * 1000, dir: -auto.dir };
  }
  function scrollBy(dy) {
    if (!composite()) return;
    sy = Math.max(0, Math.min(travel(), sy + dy));
    manualUntil = performance.now() + RESUME_S * 1000;
    auto = { phase: "pause", until: manualUntil, dir: auto.dir };
  }
  // For quick.js: this screen's look options changed (or the footer was reset).
  window.BWTV = {
    refresh() { cursorShown = null; zoomView = ""; builtSeq = -1; sceneKey = ""; dirty = true; },
    resetFooter() { try { for (const s of ["pipes", "rail", "ledger-right", "ledger-left"]) for (const p of ["", ".portrait"]) localStorage.removeItem("branchwall.footer." + s + p); } catch (e) { /* storage off */ } this.refresh(); },
    display: () => (state && state.display) || {},
    zoomNow: () => (zoom ? zoom.scale : 0), // device pixels per scene pixel in use (automatic's choice too)
  };
  function setFooter(fh) {
    try { localStorage.setItem(footKey(!!(zoom && zoom.portrait)), String(Math.round(fh))); } catch (e) { /* storage off */ }
    zoomView = ""; builtSeq = -1; dirty = true; // chooseZoom again with the new footer
  }
  function blit() {
    const W = renderer.W, hdr = renderer.header, Hv = zoom.Hv, fh = zoom.fh, win = lanesWin();
    const content = zoom.foot - hdr, y = Math.round(sy), d = det(); // off is d times the scene's size
    // Under the last lane, when the lanes are shorter than the window: the style's own
    // background (Ledger's, light or dark), or the pixel styles' night sky.
    ctx.fillStyle = renderer.background || "#05070d"; ctx.fillRect(0, 0, W, Hv);
    ctx.drawImage(off, 0, 0, W * d, hdr * d, 0, 0, W, hdr);
    const h = Math.min(win, content - y);
    if (h > 0) ctx.drawImage(off, 0, (hdr + y) * d, W * d, h * d, 0, hdr, W, h);
    // ... and as the lanes' last row looks just now (a stale board's lanes are greyed), so
    // the room under them is one surface with them: that row is background from edge to edge.
    if (renderer.background && h > 0 && h < win) ctx.drawImage(off, 0, Math.round((zoom.foot - 1) * d), W * d, 1, 0, hdr + h, W, win - h);
    ctx.drawImage(off, 0, zoom.foot * d, W * d, fh * d, 0, Hv - fh, W, fh);
    const tr = travel();
    if (tr > 0) { // where the window is: a thin bar down the right edge
      const len = Math.max(8, Math.round(win * win / content)), top = hdr + Math.round((win - len) * (sy / tr));
      ctx.fillStyle = "rgba(124,135,163,0.25)"; ctx.fillRect(W - 3, hdr + 1, 2, win - 2);
      ctx.fillStyle = "rgba(255,216,74,0.55)"; ctx.fillRect(W - 3, top, 2, len);
    }
    if (resizeTo != null) { ctx.fillStyle = "#ffd84a"; ctx.fillRect(0, Math.round(Hv - resizeTo), W, 1); }
  }
  // Input: only in the scroll layout.
  const sceneY = e => { const r = cv.getBoundingClientRect(); return (e.clientY - r.top) / zoom.css; };
  const nearEdge = e => composite() && Math.abs(sceneY(e) - (zoom.Hv - zoom.fh)) * zoom.css <= 6;
  const clampFoot = fh => { const b = curBase(), lo = Math.max(12, Math.round(b.foot0 * 0.4)); return Math.max(lo, Math.min(Math.max(lo, Math.floor((zoom.Hv - b.header) * 0.7)), fh)); };
  addEventListener("wheel", e => {
    if (!composite() || inQuick(e)) return;
    const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? innerHeight : 1;
    scrollBy(e.deltaY * unit / zoom.css);
  }, { passive: true });
  const inQuick = e => !!(e.target && e.target.closest && e.target.closest("#quick, #gear")); // quick.js's dialog
  addEventListener("keydown", e => {
    if (!composite() || inQuick(e)) return;
    const win = lanesWin(), row = Math.max(4, Math.round(curBase().foot0 / 7));
    if (e.shiftKey && (e.key === "ArrowUp" || e.key === "ArrowDown")) { e.preventDefault(); setFooter(clampFoot(zoom.fh + (e.key === "ArrowUp" ? row : -row))); return; }
    const d = { ArrowDown: win * 0.15, ArrowUp: -win * 0.15, PageDown: win * 0.9, PageUp: -win * 0.9, " ": win * 0.9, Home: -1e9, End: 1e9 }[e.key];
    if (d != null) { e.preventDefault(); scrollBy(d); }
  });
  let drag = null;
  cv.style.touchAction = "none";
  cv.addEventListener("pointerdown", e => {
    if (!composite()) return;
    drag = { resize: nearEdge(e), y: e.clientY };
    if (drag.resize) resizeTo = zoom.fh;
    cv.setPointerCapture(e.pointerId);
  });
  cv.addEventListener("pointermove", e => {
    if (!drag) { if (cursorShown) cv.style.cursor = nearEdge(e) ? "ns-resize" : ""; return; }
    if (drag.resize) { resizeTo = clampFoot(zoom.Hv - sceneY(e)); dirty = true; }
    else { scrollBy(-(e.clientY - drag.y) / zoom.css); drag.y = e.clientY; }
  });
  const endDrag = () => {
    if (drag && drag.resize && resizeTo != null && Math.round(resizeTo) !== zoom.fh) setFooter(resizeTo);
    drag = null; resizeTo = null;
  };
  cv.addEventListener("pointerup", endDrag);
  cv.addEventListener("pointercancel", endDrag);

  // The board's own status (status.js): offline chip and banner, dimming, health chips,
  // notices. Drawn over the finished frame, so it stays put in the scroll layout.
  const noChecks = nowQ != null || Q.has("state");
  let lastClock = "", lastStatus = "";
  function frame(t) {
    const n = now();
    ensureRenderer();
    applyPacks();
    applyWorkers();
    applyOsMarks();
    refreshScene(n);
    applyCursor();
    stepScroll(performance.now());
    const sm = VIEW === "states" ? null : BWStatus.update({ n, state, tz: scene && scene.timezone, pref, noChecks });
    let waiting = null;
    if (!state) {
      const st = Stream.status(), wait = st.nextRetry ? Math.ceil((st.nextRetry - Date.now()) / 1000) : 0;
      waiting = ["Connecting to the Branchwall server...", st.connected || Date.now() - st.started < 5000 ? "The board appears as soon as it answers."
        : wait > 0 ? "No answer yet. Retrying in " + wait + " s..." : "No answer yet. Retrying..."];
    }
    const overlay = { offline: "", waiting }; // the renderers' own offline chip is drawn by status.js instead
    if (scene) scene.clock = Adapter.hhmm(n, scene.timezone);
    const clock = scene ? scene.clock : "";
    const statusKey = (sm ? sm.key : "") + "|" + (waiting ? waiting[1] : "");
    if (FIXED_T != null && !dirty && clock === lastClock && statusKey === lastStatus) return;
    lastClock = clock; lastStatus = statusKey; dirty = false;
    const d = det();
    if (d > 1) for (const c of composite() ? [offCtx, ctx] : [ctx]) { c.setTransform(d, 0, 0, d, 0, 0); c.imageSmoothingEnabled = false; }
    else if (ctx.getTransform().a !== 1) { ctx.setTransform(1, 0, 0, 1, 0, 0); ctx.imageSmoothingEnabled = true; } // was on a detail level: as before
    if (composite()) { renderer.render(offCtx, t, overlay); blit(); }
    else renderer.render(ctx, t, overlay);
    if (sm) (renderer.drawStatus || BWStatus.draw)(ctx, cv.width / d, cv.height / d, renderer.header, t, sm); // ledger.js draws it in its own look
  }

  // ---------------------------------------------------------------- loop
  // About 20 fps by default (?fps= to change), nothing while the page is hidden,
  // and with ?t= the animation is frozen at that moment (redrawn only on change).
  let lastFrame = -1e9;
  function tick(ms) {
    requestAnimationFrame(tick);
    if (document.hidden) return;
    if (ms - lastFrame < 1000 / FPS - 2) return;
    lastFrame = ms;
    frame(FIXED_T != null ? FIXED_T : ms / 1000);
  }
  document.addEventListener("visibilitychange", () => { if (!document.hidden) dirty = true; });
  requestAnimationFrame(tick);

  // ?demo=merge or ?demo=delete (the settings page's animation previews): every few
  // seconds one open branch of the first repo that has one is merged or deleted, then
  // put back, so the animation plays over and over on whatever state is shown.
  const DEMO = Q.get("demo") === "merge" || Q.get("demo") === "delete" ? Q.get("demo") : "";
  let demoRaw = null, demoOn = false;
  function demoView(s) {
    if (!demoOn || !s) return s;
    const c = JSON.parse(JSON.stringify(s));
    for (const r of c.repos || []) {
      const k = (r.branches || []).findIndex(b => b && b.pushed && !b.merged);
      if (k < 0) continue;
      if (DEMO === "delete") r.branches.splice(k, 1);
      else r.branches[k].merged = { method: "merge", at: new Date(now()).toISOString(), sha: (r.commits || []).length ? r.commits[r.commits.length - 1].sha : "" };
      break;
    }
    return c;
  }
  const onStateDemo = s => { demoRaw = s; onState(demoView(s)); };
  if (DEMO) setInterval(() => { demoOn = !demoOn; if (demoRaw) onState(demoView(demoRaw)); }, DEMO === "merge" ? 7000 : 5000);
  if (VIEW !== "states") Stream.start(DEMO ? onStateDemo : onState, Q.get("state"));
})();
