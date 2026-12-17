"use strict";
// Animated previews of the worker designs for the Display screen, and small
// icons of each design for the worker pickers on the People page.
// Loads the TV page's drawing helpers and every design from ../tv/ (and
// worker packs from ../packs/), then
// draws each design's actions into small canvases, about 12 times a second,
// only while they are on screen.
window.BWPreview = (() => {
  const ACTIONS = [ // [label, pose]; "mini" = a sub-agent helper
    ["working", "hammer"], ["thinking", "think"], ["approval", "flag"],
    ["your turn", "sit"], ["asleep", "asleep"], ["helper", "mini"], ["walking", "walk"],
  ];
  const COLOURS = ["#4fb3ff", "#ff7fb0", "#7bdc6a", "#ffd447", "#c27bff", "#4fb3ff", "#7bdc6a"];
  const CELL = 40, H = 28, W = CELL * ACTIONS.length;
  const items = []; // { canvas, design }
  let ready = null;

  function loadScript(src) {
    return new Promise((ok, fail) => {
      const s = document.createElement("script");
      s.src = src; s.onload = ok; s.onerror = () => fail(new Error("could not load " + src));
      document.head.appendChild(s);
    });
  }

  // init() loads the drawing code and the built-in designs once.
  function init() {
    if (!ready) ready = (async () => {
      await loadScript("../tv/common.js");
      await loadScript("../tv/workers-loader.js");
      await window.BWWorkers.load("../tv/");
      requestAnimationFrame(tick);
    })();
    return ready;
  }

  // designs(packs) loads the worker packs in packs (the admin API's valid
  // packs) and returns every design that can be drawn: [{ name, label, hint, pack }].
  // Pack files come from ../packs/<id>/, behind the TV key: the caller gets
  // the TV cookie first (POST /admin/api/tv-pass). With a TV page that predates
  // packs, only the built-in designs are returned.
  async function designs(packs) {
    await init();
    const G = window.BWWorkers;
    const workerPacks = (packs || []).filter(p => p.workers);
    if (typeof G.loadPacks === "function") {
      try { await G.loadPacks(packs || [], "../"); } catch (e) { console.warn("branchwall: loading packs", e); }
    }
    if (typeof G.designs !== "function") {
      return G.DESIGNS.filter(d => G.has(d.name)).map(d => ({ name: d.name, label: d.label, hint: d.hint, pack: false }));
    }
    // Only packs still installed: a deleted pack may linger in the loader.
    const ids = new Set(workerPacks.map(p => p.id));
    return G.designs().filter(d => !d.pack || ids.has(d.name));
  }

  // preview(design) returns the design's animated actions with a label under each.
  function preview(design) {
    const c = document.createElement("canvas");
    c.width = W; c.height = H;
    c.className = "worker-preview";
    c.setAttribute("aria-hidden", "true");
    items.push({ canvas: c, design });
    draw(c, design, performance.now() / 1000);
    const labels = document.createElement("span");
    labels.className = "worker-actions";
    for (const [label] of ACTIONS) {
      const s = document.createElement("span");
      s.textContent = label;
      labels.append(s);
    }
    const box = document.createElement("span");
    box.className = "worker-preview-box";
    box.append(c, labels);
    return box;
  }

  // icon(design) returns a small canvas of the design at work, for pickers (the People page).
  function icon(design) {
    const c = document.createElement("canvas");
    c.width = 22; c.height = 18;
    c.className = "worker-icon";
    c.setAttribute("aria-hidden", "true");
    items.push({ canvas: c, design, icon: true });
    if (window.BWWorkers && window.withCtx) drawIcon(c, design, performance.now() / 1000);
    return c;
  }
  function drawIcon(c, design, t) {
    const ctx = c.getContext("2d");
    ctx.clearRect(0, 0, c.width, c.height);
    window.withCtx(ctx, () => { window.BWWorkers.use(design); window.drawPetL(5, 1, "#4fb3ff", "hammer", t, 0.4); });
  }

  function draw(c, design, t) {
    const ctx = c.getContext("2d");
    window.withCtx(ctx, () => {
      window.BWWorkers.use(design);
      window.R(0, 0, W, H, "#1b2e22");
      window.R(0, 24, W, 4, "#2b4a34");
      ACTIONS.forEach(([, pose], i) => {
        const x0 = i * CELL, hc = COLOURS[i], seed = i * 1.37;
        if (pose === "mini") window.drawMiniL(x0 + 15, 14, hc, t, seed, true, 1);
        else window.drawPetL(x0 + 11, 8, hc, pose, t, seed);
      });
    });
  }

  let last = 0;
  function tick(ms) {
    requestAnimationFrame(tick);
    if (document.hidden || ms - last < 80) return;
    last = ms;
    const still = window.matchMedia && matchMedia("(prefers-reduced-motion: reduce)").matches;
    const t = still ? 1.3 : ms / 1000;
    for (let i = items.length - 1; i >= 0; i--) {
      const it = items[i];
      if (!it.canvas.isConnected) { items.splice(i, 1); continue; } // replaced after a pack change
      if (it.canvas.offsetParent || it.canvas.getClientRects().length) (it.icon ? drawIcon : draw)(it.canvas, it.design, t);
    }
  }

  return { init, designs, preview, icon };
})();
