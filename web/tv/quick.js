"use strict";
// Quick settings: the cog in the bottom-right corner (it shows while the mouse moves)
// opens a small dialog with this screen's look: style, theme (Ledger), direction (a scene pack that can turn), orientation, layout, zoom, snow,
// mouse pointer and the footer height. Choices are kept in this browser (localStorage
// "branchwall.tv.<name>", read by app.js) and win over the server's display
// settings; "Server setting" clears one. ?name= in the address still wins over both.
(() => {
  const KEY = k => "branchwall.tv." + k;
  const get = k => { try { return localStorage.getItem(KEY(k)) || ""; } catch (e) { return ""; } };
  const set = (k, v) => { try { if (v) localStorage.setItem(KEY(k), v); else localStorage.removeItem(KEY(k)); } catch (e) { /* storage off */ } };
  const Q = new URLSearchParams(location.search);

  const STYLE = { pipes: "Pipeworks", rail: "Branch Line", ledger: "Ledger (no pixel art)" };
  const isLedger = () => { const s = Q.get("style") || get("style") || d().style || ""; return /^ledger/.test(s) || (s !== "pipes" && s !== "rail" && !/^lines/.test(s)); }; // Ledger is the default
  const THEME = { dark: "Dark", light: "Light (bright rooms)" };
  const LAYOUT = { pages: "Rotate screens", scroll: "One scrolling column" };
  const SNOW = { "": "When the scene has it", on: "On", off: "Off" };
  const HIST = { 0: "As far as fits", 1: "1 day", 3: "3 days", 7: "1 week", 14: "2 weeks", 30: "30 days", 90: "90 days" };
  const d = () => (window.BWTV ? BWTV.display() : {});
  // Direction: only for a scene pack that draws its own lines in more than one direction (engine.js).
  const DIRN = { right: "Left to right", left: "Right to left", up: "Upwards", down: "Downwards" };
  const packDirs = () => { const L = window.BWScene && BWScene.lines(); return L ? L.directions : []; };
  const FIELDS = [
    { k: "style", label: "Style", opts: STYLE, server: () => STYLE[d().style === "pipes" || d().style === "rail" ? d().style : "ledger"] },
    { k: "theme", label: "Theme", when: isLedger, opts: THEME, server: () => (d().theme === "light" ? "light" : "dark"), hint: "Ledger only. Light suits a bright office; dark glows less." },
    { k: "direction", label: "Direction", when: () => isLedger() || packDirs().length > 1, opts: () => (isLedger() ? DIRN : Object.fromEntries(packDirs().map(x => [x, DIRN[x]]))),
      server: () => (isLedger() ? DIRN[DIRN[d().direction] ? d().direction : "right"] : DIRN[BWScene.direction(d().direction || "")]),
      hint: () => (isLedger() ? "Which way Ledger's lines grow. Up and down put the repos side by side." : "Which way the scene pack's lines grow. It offers only the directions it was drawn for.") },
    { k: "orientation", label: "Orientation", first: "Automatic (by the screen's shape)", opts: { landscape: "Landscape", portrait: "Portrait (TV on its side)" }, hint: "Portrait stacks more, shorter lanes on a tall screen." },
    { k: "layout", label: "When repos don't fit", opts: LAYOUT, server: () => LAYOUT[d().layout === "scroll" ? "scroll" : "pages"] },
    { k: "zoom", label: "Zoom", slider: true, hint: "Screen pixels per scene pixel: smaller fits more. Below 1 the art is smoothed." },
    { k: "branch_label", label: "Branch names", opts: { start: "Above the pipe, at its start", end: "Right of the tip" }, server: () => (d().branch_label === "end" ? "right of the tip" : "above the pipe") },
    { k: "idle_text", label: "Branch with no session", opts: { full: "\u201cno session 2d\u201d", time: "\u201c2d\u201d", none: "Nothing" }, server: () => ({ time: "\u201c2d\u201d", none: "nothing" })[d().idle_text] || "\u201cno session 2d\u201d" },
    { k: "os", label: "Operating system by the name", opts: { icons: "Icons", text: "Text: linux, win, mac", none: "Not shown" }, server: () => ({ text: "text", none: "not shown" })[d().os_marks] || "icons" },
    { k: "ahead_text", label: "Develop sign", opts: { full: "\u201cdevelop: 5 commits ahead of main\u201d", ahead: "\u201c5 commits ahead\u201d", count: "\u201c5 commits\u201d", none: "No sign" }, server: () => ({ ahead: "\u201c5 commits ahead\u201d", count: "\u201c5 commits\u201d", none: "no sign" })[d().ahead_text] || "\u201cdevelop: \u2026 ahead of main\u201d" },
    { k: "row_gap", label: "Space between rows", opts: { 0: "Normal", 1: "+1", 2: "+2", 3: "+3", 4: "+4" }, server: () => (d().row_gap ? "+" + d().row_gap : "normal") },
    { k: "branch_gap", label: "Space between branches on a row", opts: { 0: "Normal", 1: "+1 commit", 2: "+2 commits", 3: "+3 commits", 4: "+4 commits", 6: "+6 commits", 8: "+8 commits" }, server: () => (d().branch_gap ? "+" + d().branch_gap + " commits" : "normal"), hint: "More space can mean fewer branches fit." },
    { k: "history_days", label: "History", opts: HIST, server: () => HIST[d().history_days] || (d().history_days ? d().history_days + " days" : "as far as fits") },
    { k: "merge_anim", label: "Merge animation", opts: { full: "Water or train, then confetti", confetti: "Confetti only", none: "None" }, server: () => ({ confetti: "confetti only", none: "none" })[d().merge_anim] || "water or train" },
    { k: "delete_anim", label: "Delete animation", opts: { full: "Falls apart", fade: "Fades away", none: "None" }, server: () => ({ fade: "fades away", none: "none" })[d().delete_anim] || "falls apart" },
    { k: "snow", label: "Snow", opts: { on: "On", off: "Off" }, server: () => SNOW[d().snow === "on" || d().snow === "off" ? d().snow : ""] },
    { k: "offline_after", label: "\u201cBoard paused\u201d after losing the server", opts: { 30: "30 seconds", 60: "1 minute", 120: "2 minutes", 300: "5 minutes", 900: "15 minutes" }, server: () => { const v = d().offline_after || 60; return v % 60 ? v + " seconds" : v === 60 ? "1 minute" : v / 60 + " minutes"; }, hint: "A small \u201coffline\u201d chip shows after 30 s either way." },
    { k: "header_people", label: "Live sessions in the header", opts: { people: "Each person and their count", totals: "Just the total", none: "Nothing" }, server: () => ({ totals: "just the total", none: "nothing" })[d().header_people] || "each person" },
    { k: "cursor", label: "Mouse pointer", opts: { 1: "Show", 0: "Hide" }, server: () => (d().show_cursor ? "Show" : "Hide") },
  ];

  const css = document.createElement("style");
  css.textContent = `
  #gear { position: fixed; right: 10px; bottom: 10px; width: 34px; height: 34px; display: grid; place-items: center; padding: 0;
    border: 0; border-radius: 8px; background: rgba(13,18,34,0.85); color: #c8d2e6; cursor: pointer;
    opacity: 0; pointer-events: none; transition: opacity 0.4s; z-index: 3; }
  #gear.on, #gear[aria-expanded="true"] { opacity: 0.9; pointer-events: auto; }
  #gear:hover, #gear:focus-visible { opacity: 1; color: #fff; outline: 2px solid #4d5c80; }
  #quick { position: fixed; right: 10px; bottom: 52px; width: 290px; max-height: calc(100vh - 70px); overflow: auto; z-index: 3;
    background: #0d1222f2; color: #dfe6f3; border: 1px solid #2c3650; border-radius: 10px; padding: 12px 14px;
    font: 13px/1.35 system-ui, sans-serif; cursor: default; box-shadow: 0 8px 30px #0008; }
  #quick[hidden] { display: none; }
  #quick h2 { font-size: 14px; margin: 0 0 2px; }
  #quick .sub { color: #8f9bb5; margin: 0 0 10px; font-size: 12px; }
  #quick label { display: block; margin: 8px 0 2px; color: #b8c3d9; }
  #quick select, #quick button.btn { width: 100%; font: inherit; color: #e8eef9; background: #161d33; border: 1px solid #3a4766; border-radius: 6px; padding: 5px 6px; }
  #quick .hint { color: #7f8aa5; font-size: 11.5px; margin-top: 2px; }
  #quick .url { color: #ffcf6e; font-size: 11.5px; margin-top: 2px; }
  #quick .row { display: flex; gap: 8px; margin-top: 12px; }
  #quick .row > * { flex: 1; }
  #quick a { color: #9cc3ff; }
  #quick .foot { margin-top: 12px; display: flex; justify-content: space-between; align-items: center; }
  #quick .zhead { display: flex; justify-content: space-between; align-items: baseline; margin: 8px 0 2px; color: #b8c3d9; }
  #quick .zhead output { color: #ffcf6e; font-variant-numeric: tabular-nums; }
  #quick label.tick { display: flex; align-items: center; gap: 6px; margin: 3px 0; color: #dfe6f3; cursor: pointer; }
  #quick label.tick .zs { color: #8f9bb5; }
  #quick input[type=range] { width: 100%; margin: 6px 0 0; accent-color: #ffcf6e; }
  #quick input[type=range]:disabled { opacity: 0.45; }
  #quick .zticks { position: relative; height: 14px; margin: 0 8px; color: #6f7a95; font-size: 11px; }
  #quick .zticks span { position: absolute; top: 0; }
  #quick input:focus-visible { outline: 2px solid #6f8fd0; outline-offset: 1px; }
  #quick select:focus-visible, #quick button:focus-visible, #quick a:focus-visible { outline: 2px solid #6f8fd0; outline-offset: 1px; }`;
  document.head.appendChild(css);

  const gear = document.getElementById("gear");
  const box = document.createElement("div");
  box.id = "quick"; box.hidden = true; box.setAttribute("role", "dialog"); box.setAttribute("aria-label", "Quick settings for this screen");
  box.innerHTML = `<h2>This screen</h2><p class="sub">Kept in this browser only. Other screens and the settings page are not changed.</p>
    <div id="quick-fields"></div>
    <div class="row"><button type="button" class="btn" id="quick-foot">Reset footer height</button><button type="button" class="btn" id="quick-clear">Use server settings</button></div>
    <div class="foot"><a href="../settings/">All settings…</a><button type="button" class="btn" id="quick-close" style="width:auto">Close</button></div>`;
  document.body.appendChild(box);
  const fields = box.querySelector("#quick-fields");

  // Zoom: tick boxes for the server's setting and automatic, and a slider from 0.25 to 4
  // that applies as it moves. Stored: "" the server's, "0" automatic, else the scale.
  const ZMIN = 0.25, ZMAX = 4;
  const q4 = v => Math.min(ZMAX, Math.max(ZMIN, Math.round(v * 4) / 4));
  const zText = v => (Number.isInteger(v) ? v + "" : String(v)) + "\u00d7";
  function zoomField(f) {
    const wrap = document.createElement("div"); wrap.className = "zoom";
    wrap.innerHTML = `<div class="zhead"><span class="zlab" id="quick-zoom-lab">${f.label}</span><output id="quick-zoom-out" for="quick-zoom"></output></div>
      <label class="tick"><input type="checkbox" id="quick-zoom-server"> Same as the server <span class="zs"></span></label>
      <label class="tick"><input type="checkbox" id="quick-zoom-auto"> Automatic</label>
      <input type="range" id="quick-zoom" min="${ZMIN}" max="${ZMAX}" step="0.25" aria-labelledby="quick-zoom-lab">
      <div class="zticks" aria-hidden="true"><span style="left:0.0%;transform:translateX(-0.0%)">0.25</span><span style="left:20.0%;transform:translateX(-20.0%)">1</span><span style="left:46.67%;transform:translateX(-46.67%)">2</span><span style="left:73.33%;transform:translateX(-73.33%)">3</span><span style="left:100.0%;transform:translateX(-100.0%)">4</span></div>`;
    const server = wrap.querySelector("#quick-zoom-server"), auto = wrap.querySelector("#quick-zoom-auto");
    const range = wrap.querySelector("#quick-zoom"), out = wrap.querySelector("output"), zs = wrap.querySelector(".zs");
    const sv = () => { const n = Number(d().zoom); return n > 0 ? n : 0; };
    const now = () => (window.BWTV && BWTV.zoomNow ? BWTV.zoomNow() : 0) || 1;
    function show() {
      const st = get("zoom"), onServer = st === "", v = onServer ? sv() : Number(st) || 0;
      server.checked = onServer; auto.checked = v === 0; auto.disabled = onServer;
      zs.textContent = "(" + (sv() ? zText(sv()) : "automatic") + ")";
      range.disabled = onServer || v === 0;
      range.value = String(q4(v || now()));
      out.textContent = v ? zText(v) : "Automatic, now " + zText(Math.round(now() * 100) / 100);
    }
    const apply = v => { set("zoom", v); if (window.BWTV) BWTV.refresh(); show(); setTimeout(show, 300); }; // again once rebuilt
    server.addEventListener("change", () => apply(server.checked ? "" : String(sv() || 0)));
    auto.addEventListener("change", () => apply(auto.checked ? "0" : String(q4(now()))));
    range.addEventListener("input", () => apply(range.value));
    show();
    setTimeout(show, 300); // automatic's choice, once the screen has been rebuilt
    return wrap;
  }

  function render() {
    fields.textContent = "";
    for (const f of FIELDS) {
      if (f.slider) {
        fields.append(zoomField(f));
        if (f.hint) { const h = document.createElement("div"); h.className = "hint"; h.textContent = typeof f.hint === "function" ? f.hint() : f.hint; fields.append(h); }
        if (Q.has(f.k)) { const u = document.createElement("div"); u.className = "url"; u.textContent = `The address sets ${f.k}=${Q.get(f.k)}, which wins over this.`; fields.append(u); }
        continue;
      }
      if (f.when && !f.when()) continue;
      const id = "quick-" + f.k, lab = document.createElement("label"), sel = document.createElement("select");
      lab.htmlFor = id; lab.textContent = f.label; sel.id = id;
      sel.add(new Option(f.first || `Server setting (${f.server()})`, "")); // first: a choice with no server setting
      for (const [v, t] of Object.entries(typeof f.opts === "function" ? f.opts() : f.opts)) sel.add(new Option(t, v));
      sel.value = get(f.k);
      if (sel.value !== get(f.k)) sel.value = ""; // a stale stored value
      sel.addEventListener("change", () => { set(f.k, sel.value); if (window.BWTV) BWTV.refresh(); if (f.k === "style") render(); }); // style: the theme field comes and goes
      fields.append(lab, sel);
      if (f.hint) { const h = document.createElement("div"); h.className = "hint"; h.textContent = typeof f.hint === "function" ? f.hint() : f.hint; fields.append(h); }
      if (Q.has(f.k)) { const u = document.createElement("div"); u.className = "url"; u.textContent = `The address sets ${f.k}=${Q.get(f.k)}, which wins over this.`; fields.append(u); }
    }
  }

  function open() { render(); box.hidden = false; gear.setAttribute("aria-expanded", "true"); box.querySelector("select, input").focus(); }
  function close(focusGear) { box.hidden = true; gear.setAttribute("aria-expanded", "false"); if (focusGear) gear.focus(); }
  gear.addEventListener("click", () => (box.hidden ? open() : close(false)));
  box.querySelector("#quick-close").addEventListener("click", () => close(true));
  box.querySelector("#quick-foot").addEventListener("click", () => { if (window.BWTV) BWTV.resetFooter(); });
  box.querySelector("#quick-clear").addEventListener("click", () => { for (const f of FIELDS) set(f.k, ""); if (window.BWTV) BWTV.refresh(); render(); });
  addEventListener("keydown", e => { if (e.key === "Escape" && !box.hidden) close(true); });
  addEventListener("pointerdown", e => { if (!box.hidden && !box.contains(e.target) && !gear.contains(e.target)) close(false); });

  // The cog shows for 3 s after the mouse moves, and while it is hovered, focused or open.
  let timer = 0;
  const show = () => {
    gear.classList.add("on"); clearTimeout(timer);
    timer = setTimeout(() => { if (!gear.matches(":hover, :focus-visible")) gear.classList.remove("on"); }, 3000);
  };
  addEventListener("pointermove", e => { if (e.pointerType === "mouse") show(); });
  addEventListener("keydown", e => { if (e.key === "Tab") show(); });
  gear.addEventListener("pointerleave", show);
})();
