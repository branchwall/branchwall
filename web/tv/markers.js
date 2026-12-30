"use strict";
// markers.js: project markers over the git picture (protocol/markers.go): milestone
// signposts and release stations on the trunk, label badges and review states on
// branches, a WIP sign per lane.
//
// Two halves, so another scene engine can take them over as they are:
// - data (used by adapter.js): which markers a branch or lane has, with their text and
//   colours and how wide they draw. Nothing here knows a style's geometry.
// - glyphs (used by pipes.js and rail.js): small drawing functions that take a position
//   and, where it matters, the room there is, and return how wide they drew. The styles
//   only decide where each one goes. See "Drawing contract" in README.md.
//
// Uses common.js (R, px, T, textW, fitText, sprite, shade).

const BWMarkers = (() => {
  const KINDS = ["milestone", "release", "labels", "review", "draft", "conflict", "blocked", "stale", "wip"];
  const str = v => (typeof v === "string" ? v : "");
  const num = v => (typeof v === "number" && isFinite(v) ? v : 0);
  const ms = s => { const v = Date.parse(s); return isFinite(v) ? v : NaN; };
  const DAY = 864e5;

  // display.markers, with the defaults filled in. off lists kinds the TV does not draw
  // (the server adds the kinds it does not allow).
  function settings(display) {
    const m = display && typeof display.markers === "object" && display.markers ? display.markers : {};
    const off = new Set(Array.isArray(m.off) ? m.off.map(str) : []);
    const stale = Math.round(num(m.stale_days));
    return {
      on: k => !off.has(k),
      staleDays: stale >= 1 && stale <= 365 ? stale : 14,
      wip: Math.max(0, Math.min(99, Math.round(num(m.wip_limit)))),
      milestone: m.milestone === "next" ? "next" : "",
    };
  }

  // "3d", "5h", "40m": a duration in the units the scene uses elsewhere.
  function span(d) {
    const m = Math.max(0, Math.floor(d / 60000));
    if (m < 60) return m + "m";
    const h = Math.floor(m / 60); if (h < 48) return h + "h";
    return Math.floor(h / 24) + "d";
  }

  // ------------------------------------------------------------ label colours
  // A GitHub label colour matched to the scene's palette: grey, near-white and near-black
  // by brightness, every other colour by hue. The palette keeps badges readable on the
  // dark lanes, and two labels a designer told apart by hue stay apart.
  const LABEL_PAL = {
    red: { bg: "#b8322a", ink: "#ffe6e0", edge: "#e0675c" },
    orange: { bg: "#c4621e", ink: "#fff0e0", edge: "#f0904a" },
    amber: { bg: "#d9a521", ink: "#2a1c00", edge: "#ffd35a" },
    green: { bg: "#3a8f45", ink: "#eaffea", edge: "#6ed17a" },
    teal: { bg: "#2b8577", ink: "#e0fff8", edge: "#5fc4b0" },
    blue: { bg: "#3769bd", ink: "#e8f2ff", edge: "#6f9ce8" },
    purple: { bg: "#7148b5", ink: "#f2e8ff", edge: "#a27ce8" },
    pink: { bg: "#b5487f", ink: "#ffe8f4", edge: "#e47cb0" },
    grey: { bg: "#4f576b", ink: "#eef1f6", edge: "#7c86a0" },
    light: { bg: "#c8ced8", ink: "#1a1e28", edge: "#eef1f6" },
    dark: { bg: "#1e2230", ink: "#c8d0de", edge: "#5c6478" },
  };
  const HUES = [["red", 0], ["orange", 25], ["amber", 48], ["green", 120], ["teal", 172], ["blue", 215], ["purple", 268], ["pink", 322], ["red", 360]];
  function labelColour(c) {
    if (!/^#[0-9a-fA-F]{6}$/.test(str(c))) return Object.assign({ name: "grey" }, LABEL_PAL.grey);
    const n = parseInt(c.slice(1), 16), r = (n >> 16 & 255) / 255, g = (n >> 8 & 255) / 255, b = (n & 255) / 255;
    const mx = Math.max(r, g, b), mn = Math.min(r, g, b), d = mx - mn, sat = mx ? d / mx : 0;
    let name;
    if (sat < 0.22 || d < 0.12) name = mx > 0.8 ? "light" : mx < 0.25 ? "dark" : "grey";
    else {
      let h = mx === r ? ((g - b) / d) % 6 : mx === g ? (b - r) / d + 2 : (r - g) / d + 4;
      h = (h * 60 + 360) % 360;
      let best = 999;
      for (const [k, hh] of HUES) { const e = Math.abs(h - hh); if (e < best) { best = e; name = k; } }
    }
    return Object.assign({ name }, LABEL_PAL[name]);
  }

  // ------------------------------------------------------------ branch markers
  // The markers of one open branch, most important first: conflict, blocked, changes
  // requested, waiting for review (with how long), approved, draft, stale, then labels.
  // b: the state's branch; o: { now, set (settings), session: a session is on it }.
  // Each marker: { k, text?, col? } (k: the kind of glyph; col: a label's colours).
  const LABEL_TEXT_W = 44; // a label badge's text is cut at this many pixels
  function branchMarks(b, o) {
    const out = [], set = o.set, pr = b && typeof b.pr === "object" && b.pr ? b.pr : null;
    if (!b || b.merged) return out;
    if (pr) {
      if (set.on("conflict") && pr.conflict) out.push({ k: "conflict" });
      if (set.on("blocked") && pr.blocked) out.push({ k: "blocked" });
      const rv = str(pr.review);
      if (set.on("review") && !pr.draft) {
        if (rv === "changes") out.push({ k: "changes" });
        else if (rv === "requested" || rv === "none") {
          const w = ms(pr.waiting_since);
          out.push({ k: "review", text: isFinite(w) ? span(o.now - w) : "" });
        } else if (rv === "approved") out.push({ k: "approved" });
      }
      if (set.on("draft") && pr.draft) out.push({ k: "draft", text: "draft" });
    }
    // Stale: open, pushed, nobody on it, and no commit or PR activity for stale_days.
    if (set.on("stale") && !o.session && b.pushed !== false) {
      const last = Math.max(ms(b.last_at) || 0, pr ? ms(pr.updated) || 0 : 0);
      if (last && o.now - last >= set.staleDays * DAY) out.push({ k: "stale", text: span(o.now - last) });
    }
    if (pr && set.on("labels")) for (const l of Array.isArray(pr.labels) ? pr.labels : []) {
      const name = str(l && l.name).trim();
      if (name) out.push({ k: "label", text: fitText(name, LABEL_TEXT_W), col: labelColour(l.color) });
    }
    return out;
  }

  // How wide one marker draws, in pixels (the same in both styles). m.short (fitBranch):
  // its icon alone.
  const GAP = 3;
  function markW(m) {
    if (m.k === "label" || m.k === "draft") return textW(m.text) + 4;
    return 7 + (m.text && !m.short ? 2 + textW(m.text) : 0);
  }
  // How wide a run of markers draws, with the gap before the first.
  function marksW(marks) { let w = 0; for (const m of marks || []) w += GAP + markW(m); return w; }

  // ------------------------------------------------------------ lane markers
  // The lane's milestone (display.markers.milestone: "" the open one due soonest, overdue
  // included; "next" the soonest due from now on; undated ones after dated ones, the one
  // with most open PRs first) and its WIP count when over the limit.
  function laneMarks(repo, o) {
    const set = o.set, out = { milestone: null, wip: null };
    const branches = (Array.isArray(repo.branches) ? repo.branches : []).filter(b => b && !b.merged && b.pr && typeof b.pr === "object");
    if (set.on("milestone")) {
      const prs = new Map();
      for (const b of branches) { const n = num(b.pr.milestone); if (n) prs.set(n, (prs.get(n) || 0) + 1); }
      let list = (Array.isArray(repo.milestones) ? repo.milestones : []).filter(m => m && str(m.state) !== "closed" && num(m.number))
        .map(m => ({ m, due: ms(m.due), prs: prs.get(num(m.number)) || 0 }));
      if (set.milestone === "next") list = list.filter(x => !isFinite(x.due) || x.due >= o.now);
      list.sort((a, b) => (isFinite(b.due) - isFinite(a.due)) || (isFinite(a.due) ? a.due - b.due : 0) || b.prs - a.prs || num(a.m.number) - num(b.m.number));
      const x = list[0];
      if (x) {
        const open = Math.max(0, num(x.m.open)), closed = Math.max(0, num(x.m.closed)), total = open + closed;
        const left = isFinite(x.due) ? x.due - o.now : NaN;
        out.milestone = {
          title: str(x.m.title) || "milestone", number: num(x.m.number), open, closed, total,
          frac: total ? closed / total : 0,
          due: !isFinite(left) ? "" : left < 0 ? "late " + span(-left) : left < DAY ? "today" : span(left),
          late: isFinite(left) && left < 0, done: total > 0 && open === 0, prs: x.prs,
        };
      }
    }
    if (set.on("wip") && set.wip > 0 && branches.length > set.wip) out.wip = { open: branches.length, limit: set.wip, text: "WIP " + branches.length + "/" + set.wip };
    return out;
  }

  // ------------------------------------------------------------ glyphs
  // Every glyph is 7x7 and sits on a text line: (x, y) is the text's top-left, as for T.
  const ICONS = {
    review: { rows: ["fffffff", ".f...f.", "..fsf..", "...s...", "..f.f..", ".fsssf.", "fffffff"], pal: { f: "#ffd84a", s: "#c8902a" }, ink: "#ffe58a" },
    approved: { rows: ["ggggggg", "gggggwg", "ggggwwg", "gwgwwgg", "gwwwggg", "ggwgggg", "ggggggg"], pal: { g: "#2f8a3e", w: "#eaffea" }, ink: "#8ff09a" },
    changes: { rows: ["....oo.", "...oyyo", "..oyyo.", ".oyyo..", "oyyo...", "wwo....", "ww....."], pal: { o: "#ff7a3a", y: "#ffc08a", w: "#fff0e0" }, ink: "#ffb080" },
    conflict: { rows: ["...rr..", "..rr...", ".rr....", "rrrrrr.", "...rr..", "..rr...", ".rr...."], pal: { r: "#ff5a52" }, ink: "#ffb3ad" },
    blocked: { rows: [".rrrrr.", "rrrrrrr", "rrrrrrr", "rwwwwwr", "rrrrrrr", "rrrrrrr", ".rrrrr."], pal: { r: "#d8352a", w: "#ffffff" }, ink: "#ffb3ad" },
    stale: { rows: [".ggggg.", "g..w..g", "g..w..g", "g..www.", "g.....g", "g.....g", ".ggggg."], pal: { g: "#8d97ad", w: "#c8d0de" }, ink: "#9aa3b8" },
  };
  function icon(k, x, y) { const ic = ICONS[k]; if (ic) sprite(ic.rows, x, y + 1, ic.pal); }
  // A badge: a label (its colours) or "draft" (grey, dashed edge). Returns its width.
  function badge(x, y, text, col, dashed) {
    const w = textW(text) + 4;
    R(x, y - 1, w, 9, col.edge); R(x + 1, y, w - 2, 7, col.bg);
    if (dashed) for (let k = 1; k < w - 1; k += 2) { px(x + k, y - 1, col.bg); px(x + k + 1, y + 7, col.bg); }
    T(text, x + 2, y, col.ink, false);
    return w;
  }
  const DRAFT = { bg: "#2a2f3e", ink: "#b8c0d0", edge: "#6c7488" };
  // One marker at (x, y); returns its width.
  function drawMark(m, x, y) {
    if (m.k === "label") return badge(x, y, m.text, m.col, false);
    if (m.k === "draft") return badge(x, y, m.text, DRAFT, true);
    icon(m.k, x, y);
    if (!m.text || m.short) return 7;
    return 9 + T(m.text, x + 9, y, ICONS[m.k].ink);
  }
  // A run of markers from x on the text line y, each GAP after the last, stopping before
  // one that would end past maxX. Returns where the last one drawn ends (x if none).
  function drawMarks(marks, x, y, maxX) {
    for (const m of marks || []) {
      const w = markW(m);
      if (x + GAP + w > maxX) break;
      drawMark(m, x + GAP, y);
      x += GAP + w;
    }
    return x;
  }

  // Which of a branch's markers go on its label line, and how wide its name may be. Every
  // style asks here, so they all give way in the same order. What the line keeps, first to
  // last (needs approval and CI are not in it: they have their own places, the tip and the
  // lamp or badge, and are always drawn):
  //   1. the markers that say something is wrong or waits for a person (URGENT), in the
  //      order conflict, blocked, changes requested, waiting for review: never left out,
  //      at least as an icon, even if the name has to shrink to a letter or go
  //   2. the first letters of the name (LEAST px)
  //   3. the "local" chip (the line itself is drawn differently too)
  //   4. more of the name, up to minName px
  //   5. the words beside the icons of 1 ("17m", Ledger's "conflict"), in the same order
  //   6. the other state markers: approved, draft, stale
  //   7. the rest of the name
  //   8. label badges
  // A time is measured as the widest one of two digits ("44m"), so a marker does not change
  // its form, nor the name its length, as the minutes go by.
  // room: the width for all of it; nameW: the name's full width (0: no name on this line).
  // o: { chip: the local chip's width with its gap, w(m): a marker's width (default markW), gap }.
  // Returns { nameMax, chip (draw the local chip), marks (to draw, in order; short: icon only) }.
  const URGENT = new Set(["conflict", "blocked", "changes", "review"]), LEAST = 20;
  function fitBranch(marks, nameW, minName, room, o) {
    const gap = o && o.gap != null ? o.gap : GAP, width = (o && o.w) || markW, chipW = (o && o.chip) || 0;
    const steady = m => gap + width(/^\d\d?[mhd]$/.test(m.text || "") && m.k !== "label" ? Object.assign({}, m, { text: "44m" }) : m);
    const urgent = [], state = [], labels = [];
    for (const m of marks || []) (m.k === "label" ? labels : URGENT.has(m.k) ? urgent : state).push(m);
    const out = urgent.map(m => Object.assign({}, m, { short: true }));
    let used = out.reduce((s, m) => s + gap + width(m), 0);
    const chip = chipW > 0 && used + chipW + Math.min(nameW, LEAST) <= room;
    if (chip) used += chipW;
    const left = room - Math.min(nameW, minName);
    let all = true; // so far everything is drawn in full: what comes later may have what is left
    urgent.forEach((m, i) => {
      const more = steady(m) - gap - width(out[i]);
      if (all && used + more <= left) { out[i] = m; used += more; } else all = false;
    });
    const take = (list, max) => { for (const m of list) { if (!all || used + steady(m) > max) { all = false; return; } out.push(m); used += steady(m); } };
    take(state, left);
    const nameMax = Math.max(0, room - used);
    take(labels, room - Math.min(nameW, nameMax));
    return { nameMax, chip, marks: out };
  }
  // The branch's name cut to fitBranch's nameMax: "" when not even a letter fits.
  function fitName(name, max) { const s = fitText(name, max); return textW(s) <= max ? s : ""; }

  // The milestone signpost's parts for at most maxW pixels: a pennant, the title (cut
  // down to 24 px before anything else goes), a progress bar, "6/10" and the due text;
  // the count goes first, then the title. null when not even the pennant, bar and due
  // text fit. { w, title, count, due } (the strings to draw, "" for none).
  const BAR_W = 15;
  function milestoneFit(m, maxW) {
    if (!m) return null;
    const count = m.total ? m.closed + "/" + m.total : "", due = m.due;
    const base = 3 + 8 + BAR_W + (due ? 4 + textW(due) : 0) + 3; // padding, pennant, bar, due, padding
    const cw = count ? 3 + textW(count) : 0;
    for (const withCount of [true, false]) {
      const rest = maxW - base - (withCount ? cw : 0) - 4; // the title and its gap
      if (rest < 24) continue;
      const title = fitText(m.title, rest);
      return { w: base + (withCount ? cw : 0) + 4 + textW(title), title, count: withCount ? count : "", due };
    }
    return maxW >= base ? { w: base, title: "", count: "", due } : null;
  }
  // Draws the signpost at (x, y), the plate's top-left, h px tall (default 11, at least
  // 10), from milestoneFit's parts. pal: { plate, edge, ink, dim } for the style; the due
  // text is red when late, green when everything is closed.
  function drawMilestone(m, f, x, y, pal, h) {
    h = Math.max(10, h || 11);
    R(x, y, f.w, h, pal.edge); R(x + 1, y + 1, f.w - 2, h - 2, pal.plate);
    const flag = m.late ? "#ff5a52" : m.done ? "#6ee07a" : "#ffd84a", ty = y + 1, my = y + Math.floor((h - 7) / 2);
    let cx = x + 3;
    R(cx, my, 1, 7, "#c9a64a"); R(cx + 1, my, 4, 1, flag); R(cx + 1, my + 1, 5, 1, flag); R(cx + 1, my + 2, 4, 1, flag); px(cx + 1, my + 3, flag);
    cx += 8;
    if (f.title) cx += T(f.title, cx, ty, pal.ink, false) + 4;
    R(cx, my + 1, BAR_W, 5, "#0a0d16"); R(cx + 1, my + 2, BAR_W - 2, 3, "#2a3042");
    const fill = Math.round((BAR_W - 2) * Math.max(0, Math.min(1, m.frac)));
    if (fill) { R(cx + 1, my + 2, fill, 3, m.done ? "#6ee07a" : "#4fb3ff"); R(cx + 1, my + 2, fill, 1, m.done ? "#b8f5c0" : "#a9dcff"); }
    cx += BAR_W;
    if (f.count) cx += 3 + T(f.count, cx + 3, ty, pal.dim || pal.ink, false);
    if (f.due) T(f.due, cx + 4, ty, m.late ? "#ff8a80" : m.done ? "#8ff09a" : "#ffe58a", false);
  }

  // The WIP sign: "WIP 9/6" in red. Returns its width.
  const WIP = { bg: "#4a1714", ink: "#ffb3ad", edge: "#c8463c" };
  function drawWip(w, x, y) { return badge(x, y, w.text, WIP, false); }
  function wipW(w) { return w ? textW(w.text) + 4 : 0; }

  return { KINDS, settings, span, labelColour, LABEL_PAL, branchMarks, markW, marksW, fitBranch, fitName, laneMarks, drawMark, drawMarks, milestoneFit, drawMilestone, drawWip, wipW, icon, GAP };
})();
