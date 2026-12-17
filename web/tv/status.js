"use strict";
// status.js: the board's own status, drawn by app.js over either style (pipes, rail)
// after the scene, so the same code serves both and the scroll layout's window.
//
//  - Lost connection. A small chip ("offline since 10:42") after 30 s without contact
//    (stream.js); after offline_after seconds (?offline_after=, this screen's choice, then
//    display.offline_after; default 60) a "Board paused" banner with the retry countdown,
//    and the scene fades to dim and grey so stale work is not taken for live work. Once
//    the server answers again the banner waits RECOVER_MS of steady connection before it
//    goes (hysteresis: a flapping link does not flicker), then the scene fades back.
//  - Replaced: the display is open on another screen (stream.js, "event: replaced"). A
//    banner says so with the retry countdown, and the scene dims as when paused.
//  - Server degraded: state.health components that are not "ok" become amber chips
//    ("GitHub sync failing since 10:42"), red when down. Missing health means healthy.
//  - Stale data: pings say a newer state exists than the one shown for BEHIND_MS
//    ("Board not updating since 10:40"), or the server's clock and this screen's differ
//    by more than CLOCK_MS. Off with ?state= files and ?now=.
//  - Notices: state.notices. The most severe warning or outage is a strip under the
//    header (outage first; several of the same severity take turns every ROTATE_MS); info
//    notices are a small chip with an "i" on the left. Long text scrolls.
// BWStatus.update(o) works out what to show and returns it with a key that changes
// whenever the picture does; BWStatus.draw(ctx, W, H, top, t, m) draws it.

const BWStatus = (() => {
  const RECOVER_MS = 3000, FADE_MS = 1500, BEHIND_MS = 45000, CLOCK_MS = 5 * 60000, ROTATE_MS = 10000;
  const DEFAULT_AFTER = 60;
  let paused = false, dim = 0, lastStep = 0, last = null;

  function offlineAfter(pref, display) {
    const q = Number(pref("offline_after"));
    if (isFinite(q) && q >= 1) return q * 1000; // the address or this screen; small values are for testing
    const d = Number(display && display.offline_after);
    return (isFinite(d) && d > 0 ? d : DEFAULT_AFTER) * 1000;
  }
  const active = (x, at) => {
    const s = Date.parse(x.start), e = x.expires ? Date.parse(x.expires) : Infinity;
    return (!isFinite(s) || at >= s) && !(at >= e);
  };
  const RANK = { info: 0, warning: 1, outage: 2 };
  const str = (v, n) => String(v == null ? "" : v).replace(/[\u0000-\u001f\u007f]/g, " ").trim().slice(0, n);

  // o = { n (the board's clock, ms), state, tz, pref, noChecks (?state= files, ?now=) }
  function update(o) {
    const st = Stream.status(), t = Date.now(), s = o.state;
    const toBoard = x => x + (o.n - t), at = x => Adapter.hhmm(toBoard(x), o.tz);
    // Offline time counts from the first failed attempt, so a blip right after a quiet spell
    // (pings are 20 s apart) is not mistaken for a long outage; the banner names the last contact.
    const offFor = st.downSince ? t - st.downSince : 0;

    // Lost connection, with hysteresis both ways.
    if (!paused && s && !st.static && offFor >= offlineAfter(o.pref, s.display)) paused = true;
    if (paused && st.connected && t - st.upSince >= RECOVER_MS) paused = false;
    const ms = performance.now(), dt = lastStep ? Math.min(250, ms - lastStep) : 0;
    lastStep = ms;
    const dark = paused || !!st.replaced;
    dim = Math.max(0, Math.min(1, dim + (dark ? 1 : -1) * dt / FADE_MS));
    if (FIXED_T != null) dim = dark ? 1 : 0; // a frozen picture: no fade

    const m = { offline: "", banner: null, chips: [], notice: null, info: null, dim };
    const off = Stream.offlineSince();
    if (st.replaced) {
      const wait = st.nextRetry ? Math.ceil((st.nextRetry - t) / 1000) : 0;
      m.banner = {
        title: "This display is open on another screen.",
        sub: wait > 0 ? "Trying again in " + wait + " s..." : "Trying again...",
        note: "A display link shows on one screen at a time.",
      };
    } else if (paused) {
      const wait = st.nextRetry ? Math.ceil((st.nextRetry - t) / 1000) : 0;
      m.banner = {
        title: "Board paused: can't reach the server since " + at(st.lastContact) + ".",
        sub: st.connected ? "Connected again. Catching up..." : wait > 0 ? "Retrying in " + wait + " s..." : "Retrying...",
        note: "What you see is the last update it sent.",
      };
    } else if (off) m.offline = "offline since " + at(off);

    if (!paused && !st.replaced && s) {
      // Server health: anything not ok, worst first.
      const comps = (s.health && Array.isArray(s.health.components) ? s.health.components : [])
        .filter(c => c && (c.status === "degraded" || c.status === "down"))
        .sort((a, b) => (b.status === "down") - (a.status === "down"));
      for (const c of comps.slice(0, 3)) {
        const what = str(c.message, 80) || (str(c.name, 40) || "Server") + (c.status === "down" ? " down" : " degraded");
        const since = Date.parse(c.since);
        m.chips.push({ text: what + (isFinite(since) ? " since " + at(since) : ""), level: c.status });
      }
      // Stale data.
      if (!o.noChecks && !st.static) {
        if (st.connected && st.pingSeen && st.behindSince && t - st.behindSince >= BEHIND_MS)
          m.chips.push({ text: "Board not updating since " + at(st.lastState || st.behindSince), level: "degraded" });
        if (st.clockDiff != null && Math.abs(st.clockDiff) >= CLOCK_MS)
          m.chips.push({ text: "Clock mismatch: server " + Adapter.hhmm(t + st.clockDiff, o.tz) + ", this screen " + Adapter.hhmm(t, o.tz), level: "degraded" });
      }
    }

    // Notices (shown while paused too: they are about the service, and still true).
    const list = (s && Array.isArray(s.notices) ? s.notices : []).filter(x => x && RANK[x.severity] != null && str(x.text, 200) && active(x, o.n));
    const turn = Math.floor((FIXED_T != null ? FIXED_T * 1000 : t) / ROTATE_MS);
    const top = Math.max(0, ...list.map(x => RANK[x.severity]));
    const loud = list.filter(x => RANK[x.severity] === top && top > 0);
    if (loud.length) { const x = loud[turn % loud.length]; m.notice = { severity: x.severity, text: str(x.text, 200), more: loud.length > 1 ? (turn % loud.length + 1) + "/" + loud.length : "" }; }
    const quiet = list.filter(x => x.severity === "info");
    if (quiet.length) m.info = { text: str(quiet[turn % quiet.length].text, 200) };

    m.key = JSON.stringify([m.offline, m.banner, m.chips, m.notice, m.info, Math.round(dim * 50)]);
    m.paused = paused;
    last = m;
    return m;
  }

  // ---------------------------------------------------------------- drawing
  // The scene goes grey and dim (a saturation blend, then a dark wash) as m.dim goes to 1.
  function dimScene(ctx, W, H, k) {
    ctx.save();
    ctx.globalCompositeOperation = "saturation"; ctx.globalAlpha = 0.85 * k;
    ctx.fillStyle = "#808080"; ctx.fillRect(0, 0, W, H);
    ctx.globalCompositeOperation = "source-over"; ctx.globalAlpha = 1;
    ctx.fillStyle = "rgba(5,7,13," + (0.45 * k).toFixed(3) + ")"; ctx.fillRect(0, 0, W, H);
    ctx.restore();
  }
  // Text in a box of width w at x: drawn as is when it fits, else scrolled sideways,
  // resting for HOLD_S at the start of each pass so it can be read from the beginning.
  const SCROLL_PX_S = 22, HOLD_S = 2.5;
  function scrollText(s, x, y, w, c, t) {
    const tw = textW(s);
    if (tw <= w) { T(s, x, y, c, false); return; }
    const gap = 48, span = tw + gap, phase = t % (HOLD_S + span / SCROLL_PX_S);
    const off = Math.floor(Math.max(0, phase - HOLD_S) * SCROLL_PX_S);
    g.save(); g.beginPath(); g.rect(x, y - 1, w, 11); g.clip();
    T(s, x - off, y, c, false); T(s, x - off + span, y, c, false);
    g.restore();
  }
  const CHIP = {
    degraded: { bg: "#2e2408", edge: "#6a5212", dot: "#ffb020", ink: "#ffe0a0" },
    down: { bg: "#2a1214", edge: "#5a2a2c", dot: "#ff5a52", ink: "#ffb3ad" },
  };
  // A chip at the right edge (like the offline chip, in amber or red).
  function healthChip(W, y, text, level) {
    const p = CHIP[level] || CHIP.degraded, s = fitText(text, Math.floor(W * 0.5)), w = textW(s) + 16, x = W - w - 4;
    R(x - 1, y - 1, w + 2, 13, "#04060c"); R(x, y, w, 11, p.bg); R(x, y, w, 1, p.edge);
    R(x + 4, y + 4, 3, 3, p.dot);
    T(s, x + 11, y + 2, p.ink, false);
  }
  const BAR = {
    warning: { bg: "#2f2408", edge: "#ffb020", box: "#ffb020", mark: "#2a1d00", ink: "#ffe6a8" },
    outage: { bg: "#361014", edge: "#ff5a52", box: "#ff5a52", mark: "#2a0606", ink: "#ffd9d6" },
  };
  // The notice strip, across the bottom of the board (over the oldest ticker lines, so the
  // lanes' names and branches stay in view).
  function noticeBar(W, y, n, t) {
    const p = BAR[n.severity] || BAR.warning, x = 4, w = W - 8;
    R(x - 1, y - 1, w + 2, 15, "#04060c"); R(x, y, w, 13, p.bg); R(x, y, w, 1, p.edge); R(x, y + 12, w, 1, shade(p.edge, -0.55));
    R(x + 3, y + 2, 9, 9, p.box); R(x + 7, y + 3, 1, 5, p.mark); px(x + 7, y + 9, p.mark);
    let right = x + w - 4;
    if (n.more) { right -= textW(n.more); T(n.more, right, y + 3, shade(p.ink, -0.35), false); right -= 8; }
    scrollText(n.text, x + 17, y + 3, right - (x + 17), p.ink, t);
  }
  // The info chip: a small "i" and the text, at the bottom left.
  function infoChip(W, y, text, t) {
    const x = 4, max = Math.max(80, Math.floor(W * 0.4)), tw = Math.min(textW(text), max), w = tw + 18;
    R(x - 1, y - 1, w + 2, 13, "#04060c"); R(x, y, w, 11, "#0f1f33"); R(x, y, w, 1, "#2f5f8c");
    R(x + 3, y + 2, 7, 7, "#3f8fd8"); px(x + 6, y + 3, "#e8f4ff"); R(x + 6, y + 5, 1, 3, "#e8f4ff");
    scrollText(text, x + 13, y + 2, tw, "#cfe6ff", t);
  }
  // The "Board paused" panel, in the middle of the board below the header.
  function pausedBanner(W, H, top, b) {
    const lines = [b.title, b.sub, b.note], lw = Math.max(...lines.map(l => textW(l)));
    const w = Math.min(W - 16, lw + 40), h = 52, x = Math.round((W - w) / 2), y = Math.round(top + (H - top - h) / 2);
    panel(x, y, w, h);
    R(x, y, w, 1, "#8fa3cc");
    R(x + 12, y + 11, 3, 9, "#cfd8ea"); R(x + 18, y + 11, 3, 9, "#cfd8ea"); // the pause sign
    const tx = x + 28, room = w - 40;
    T(fitText(b.title, room), tx, y + 11, "#f4f7fb", false);
    T(fitText(b.sub, room), tx, y + 24, "#c6d0e2", false);
    T(fitText(b.note, room), tx, y + 37, "#7c87a3", false);
  }
  function draw(ctx, W, H, top, t, m) {
    withCtx(ctx, () => {
      if (m.dim > 0.004) dimScene(ctx, W, H, m.dim);
      // Chips at the top right under the header, as the offline chip always was.
      let ry = top + 2;
      if (m.offline) { drawOfflineChip(W, ry, m.offline); ry += 14; }
      for (const c of m.chips) { healthChip(W, ry, c.text, c.level); ry += 14; }
      // Notices along the bottom edge: the strip, and the info chip just above it.
      let by = H - 3;
      if (m.notice) { by -= 13; noticeBar(W, by, m.notice, t); by -= 3; }
      if (m.info) infoChip(W, by - 11, m.info.text, t);
      if (m.banner) pausedBanner(W, H, top, m.banner);
    });
  }
  // last: the latest model, for tests and the browser console.
  return { update, draw, get paused() { return paused; }, get last() { return last; } };
})();
