"use strict";
// adapter.js: turns a protocol.State (semantic) into the scene the renderers
// draw (positional): lanes, branch levels, slot positions, tags, train, ticker.
// Both styles share one slot grid: slot k is at X0 + k * SEG in each style,
// usable slots are 1..56 (more when zoomed out), the trunk may run one slot further.
// See README.md "How the layout is derived".

const Adapter = (() => {
  // A wider canvas (zoomed out, see app.js) has more slots: opts.slots sets SLOT_MAX per
  // build, and the trunk, develop and branch length caps follow it (56 = the usual canvas).
  // A portrait canvas has fewer (21 on the usual one), never fewer than MIN_SLOTS.
  const SLOTS = 56, MIN_SLOTS = 16;
  let SLOT_MAX = SLOTS, TRUNK_MAX = SLOTS + 1, DEV_TO_MAX = SLOTS - 1, WIDE = 1;
  const LANES_PER_PAGE = 4, PAGE_MS = 20000;
  // A lane is one unit of height; each branch row beyond the usual two adds
  // ROW_UNIT (26/100, the rail style's ratio; pipes is 14/66, smaller). A page holds
  // PAGE_UNITS: 4 plain lanes, or fewer taller ones, never so tall that the footer
  // (ticker and odd jobs) gets squeezed. A taller canvas holds more: opts.pageUnits.
  const ROW_UNIT = 0.26, PAGE_UNITS = 4.12, MAX_BRANCHES = 7, PORTRAIT_ROWS = 2;
  let ROWGAP = 0, VUNIT = 0; // display.row_gap, set per build
  const ODD_KINDS = ["snowman", "birdhouse", "rocket"], ODD_SLOTS = 3;
  const STATE_MAP = { yourturn: "idle", thinking: "thinking", working: "working", waiting: "waiting", asleep: "asleep" };
  const URGENCY = { waiting: 5, working: 4, thinking: 3, idle: 2, asleep: 1 };
  const CI_MAP = { pending: "running", pass: "pass", fail: "fail" };
  const OS_OK = { linux: 1, windows: 1, macos: 1 };
  const SEGPX = 8; // pipes pixels per slot; the narrower style, used to size labels

  const arr = v => (Array.isArray(v) ? v : []);
  const str = v => (typeof v === "string" ? v : "");
  const num = v => (typeof v === "number" && isFinite(v) ? v : 0);
  const clamp = (v, a, b) => Math.max(a, Math.min(b, v));
  const ms = s => { const v = Date.parse(s); return isFinite(v) ? v : NaN; };
  const color = c => (/^#[0-9a-fA-F]{6}$/.test(str(c)) ? c : "#9aa3b8");
  const sha7 = s => str(s).toLowerCase().slice(0, 7);
  const pxSlots = w => Math.ceil(w / SEGPX);

  function hash32(s) { let h = 2166136261; for (let i = 0; i < s.length; i++) { h ^= s.charCodeAt(i); h = Math.imul(h, 16777619); } return h >>> 0; }

  // "12m", "3h", "6d" since t.
  function ago(t, now) {
    if (!isFinite(t)) return "";
    const s = Math.max(0, (now - t) / 1000);
    if (s < 60) return "now";
    const m = Math.floor(s / 60); if (m < 60) return m + "m";
    const h = Math.floor(m / 60); if (h < 48) return h + "h";
    return Math.floor(h / 24) + "d";
  }

  const FMT = new Map();
  function hhmm(t, tz) {
    const k = tz || "";
    let f = FMT.get(k);
    if (!f) {
      try { f = new Intl.DateTimeFormat("en-GB", { hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone: tz || undefined }); }
      catch (e) { f = new Intl.DateTimeFormat("en-GB", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }); }
      FMT.set(k, f);
    }
    return isFinite(t) ? f.format(new Date(t)) : "--:--";
  }
  const minutesOf = s => { const m = /^(\d{1,2}):(\d{2})$/.exec(str(s)); return m ? (+m[1]) * 60 + (+m[2]) : null; };
  function dimmed(display, now) {
    const from = minutesOf(display.dim_from); if (from == null) return false;
    let until = minutesOf(display.dim_until); if (until == null) until = 24 * 60;
    const m = minutesOf(hhmm(now, display.timezone));
    if (m == null || from === until) return false;
    return from < until ? m >= from && m < until : m >= from || m < until;
  }

  function person(people, id) {
    const p = people[id];
    const name = (p && str(p.name)) || str(id) || "?";
    // person.anon: an anonymous worker (the server's privacy setting), drawn with no name tag.
    return { name: fitText(name, 60), color: color(p && p.color), anon: !!(p && p.anon) };
  }

  function mapSession(s, people, now) {
    const p = person(people, s.person), state = STATE_MAP[s.state] || "idle";
    // The worker's own name (session.name: from the agent, a [Name] chat title, or the
    // token's name) replaces the person's on its tag; the colour stays the person's.
    const own = str(s.name).trim();
    return {
      id: str(s.id), who: own ? fitText(own, 60) : p.name, named: !!own, anon: !own && p.anon, color: p.color, state, agent: str(s.agent) || "claude-code", worker: str(s.worker),
      os: OS_OK[s.os] ? s.os : null, remote: !!s.remote, helpers: clamp(num(s.subagents), 0, 4),
      since: state === "asleep" || state === "idle" ? ago(ms(s.since), now) : "",
      urgency: URGENCY[state] || 0, sinceMs: ms(s.since), unpushed: clamp(Math.round(num(s.unpushed)), 0, 99),
    };
  }

  // Width in slots taken right of the tip by the worker's name tag, or the no-session note.
  // With display.branch_label "end" (LABEL_END), an open branch's name stands right of its
  // tip instead: after the idle note's place, or after the worker's name.
  let LABEL_END = false;
  // A scene that puts names beside its lines instead of along them (lines.js, the up and
  // down directions) gives fixed extents: SIDE = { label, tag } in slots along the line.
  let SIDE = null;
  // The room right of a lane's last slot, and px a slot (opts.tip: a renderer's layoutFor).
  let TIP = null;
  let MK = null; // display.markers (BWMarkers.settings), set per build
  // level: the row it would go on (ledger.js writes the state under the name on the lowest
  // row, where nothing is below it but the trunk, and after the name on the others).
  function tagSlots(b, level) {
    if (b.merged) return 0;
    if (SIDE) return b.state === "asleep" || b.state === "idle" ? SIDE.tag2 : SIDE.tag;
    const lw = LABEL_END ? 6 + textW(b.label) : 0;
    if (b.state === "none") return (14 + lw + (b.idleText ? 6 + textW(b.idleText) : 0)) / SEGPX;
    let w1 = 22 + (b.anon ? -3 : textW(b.who)) + 3 + (OS_MARKS === "icons" ? 9 : LEDGER && OS_MARKS === "text" ? LEDGER_OS[b.os] || 0 : osMarkW(b.os)) + (b.remote ? 10 : 0) + (b.extra ? 4 + textW("+" + b.extra) : 0) + lw;
    let w2 = 0;
    if (LEDGER && LEDGER_CHIP[b.state] && level !== 1) return (w1 + 5 + LEDGER_CHIP[b.state]) / SEGPX; // the state after the name
    if (LEDGER) w2 = 10 + (LEDGER_CHIP[b.state] || 12 + textW((b.state === "asleep" ? "asleep " : "your turn ") + b.since)); // under it
    else if (b.state === "asleep") w2 = 22 + 15 + textW("asleep " + b.since);
    else if (b.state === "idle") w2 = 22 + textW("your turn " + b.since);
    return Math.max(w1, w2) / SEGPX;
  }
  // An open branch's markers (markers.js) are not counted: they are drawn after its name
  // only in the room left before its tip, so they never change the layout.
  function labelSlots(b) {
    if (SIDE) return SIDE.label;
    if (LABEL_END && !b.merged) return 7 / SEGPX;
    let w = 7 + textW(b.label);
    if (b.merged) w += 4 + textW(b.mergingNow ? "✓ merged" : b.style === "squash" ? "✓ squashed" : b.style === "rebase" ? "✓ rebased" : "✓");
    return w / SEGPX;
  }

  // ------------------------------------------------------------ level allocation
  // Branch levels per lane: 1 = low, 2 = high, 3+ = extra rows above (the lane
  // grows to fit them). Develop takes level 1 when there is one.
  // A small branch-and-bound search places the most important branches without
  // overlaps: sessions first, then open branches, then recent merges.
  // Extents are in slots and may be fractional: tagEnd covers the name tag right of the
  // tip, end also covers the branch label. Labels may run up to a riser.
  // ledger.js writes a session's state in a chip: under the name on the lowest row (every
  // state, not only asleep and your turn), else after it. The chips' widths, in scene pixels.
  let LEDGER = false;
  const LEDGER_CHIP = { working: 58, thinking: 60, waiting: 91 };
  const LEDGER_OS = { linux: 29, windows: 24, macos: 27 }; // its operating-system words (display.os_marks "text"), likewise
  let TIGHT = true; // set per build: false for Branch Line (opts.style === "rail")
  let HGAP = 0;     // set per build: display.branch_gap, extra slots kept between branches
  function conflict(a, b) {
    if (a.level === b.level) return !(a.end - 0.5 + HGAP < b.from || b.end - 0.5 + HGAP < a.from);
    if (SIDE) return false; // rows on opposite sides of the trunk: their lines and names never meet
    const hi = a.level > b.level ? a : b, lo = a.level > b.level ? b : a;
    const d = lo.from - hi.from, loEnd = Math.max(lo.tagEnd, lo.end - 1.5);
    if (d < 0 && hi.from <= loEnd) return true;      // high riser would cross the low branch or its tag
    if (d >= 0 && d < 3 + HGAP) return true;         // risers shared or too close: a rail riser is diagonal and runs on up through the low branch's label
    if (hi.level - lo.level === 1) {
      if (hi.two && !(hi.tagEnd < lo.from - 0.5 || lo.end < hi.to - 0.5)) return true; // a two-line tag runs into the row below
      // Pipeworks rows are 14 px apart: the row below's label, and a worker's bubble at its
      // tip, reach up into this row's tag. Branch Line rows (26 px) have room for both.
      const reach = Math.max(lo.lend, lo.who ? lo.to + 1.5 : lo.to);
      if (TIGHT && !(hi.tagEnd < lo.from - 0.5 || reach < hi.to - 0.5)) return true;
    }
    // Pipeworks again: the "!" over a worker that needs approval reaches the second line of a tag two rows up.
    if (TIGHT && hi.level - lo.level === 2 && hi.two && lo.waiting && !(hi.tagEnd < lo.to || lo.to + 2 < hi.to)) return true;
    if (hi.merged && hi.to >= lo.from - 1 && hi.to <= loEnd + 3) return true; // high branch drops through
    return false;
  }

  // upOnlySessions: rows above the usual two are for sessions only (a portrait lane's own extra rows).
  function allocate(cands, levels, cap, upOnlySessions) {
    cands.sort((a, b) => b.weight - a.weight);
    // With extra rows, take the sessions right to left by fork: lowest row first, each
    // further-left branch a row up, so the first answer is already a staircase that fits.
    if (levels.length > 2) {
      const ss = cands.filter(c => c.session).sort((a, b) => b.variants[0].from - a.variants[0].from || b.weight - a.weight);
      cands = ss.concat(cands.filter(c => !c.session));
      // The lane was asked for this many branches: showing one more is always worth
      // more than drawing the others in better spots (option penalties stay under 200).
      cands = cands.map(c => Object.assign({}, c, { weight: c.weight + 200 }));
    }
    const opts = cands.map(c => {
      const o = [], ls = labelSlots(c.b);
      for (const v0 of c.variants) for (const level of levels) {
        if (upOnlySessions && level > 2 && !c.session) continue;
        // A Branch Line riser climbs diagonally, about 2.2 slots per row above the usual
        // ones: lengthen the branch so 8 slots of it stay level, or drop the option.
        let v = v0;
        const need = TIGHT || c.b.merged || level <= 2 ? 0 : 8 + Math.ceil(2.2 * (level - 2));
        if (v.to - v.from < need) {
          const to = Math.min(SLOT_MAX, v.from + need);
          if (to - v.from < need) continue;
          v = Object.assign({}, v0, { to });
        }
        // What stands right of the tip (the name tag, "your turn 17m", the no-session note)
        // must end before the lane does: near the end of the lane the branch is drawn
        // shorter, and once it is as short as it gets, further left. A time counts as wide
        // as any, so the branch does not move as the minutes go by.
        if (TIP && !SIDE && !c.b.merged) {
          const spare = c.b.since ? Math.max(0, textW("now") - textW(c.b.since)) : 0;
          const last = Math.floor(SLOT_MAX + (TIP.room - TIP.dx - spare - tagSlots(c.b, level) * SEGPX) / TIP.step);
          if (last < v.to) {
            const len = Math.max(8, need), from = Math.max(c.min || 1, Math.min(v.from, last - len));
            v = Object.assign({}, v, { from, to: Math.max(from + len, last), pen: v.pen + 2 * (v.from - from) });
          }
        }
        // Prefer the usual two rows; each extra row costs, so branches share rows when they can.
        // A session's own label should end before its tip, where the worker and name tag stand.
        const ts = tagSlots(c.b, level);
        const under = !c.b.merged && v0.from + ls > v0.to + 0.5 ? (c.b.who ? 30 : 15) : 0; // its label would run under its own tag
        o.push({ level, from: v.from, to: v.to, tagEnd: v.to + ts, end: Math.max(v.to + ts, v.from + ls), merged: c.b.merged, who: !!c.b.who, waiting: c.b.state === "waiting", lend: v.from + ls, two: c.b.state === "asleep" || c.b.state === "idle", pen: v.pen + (level === 2 ? 0.1 : level > 2 ? 6 * (level - 2) : 0) + under });
      }
      return o.sort((a, b) => a.pen - b.pen);
    });
    // Bound: at most cap - placed more branches can be placed, so the best still possible
    // is the sum of the heaviest that many of candidates i.. (top[i][k]).
    const top = cands.map((c, i) => {
      const w = cands.slice(i).map(d => d.weight).sort((a, b) => b - a), sums = [0];
      for (const x of w) sums.push(sums[sums.length - 1] + x);
      return sums;
    });
    top.push([0]);
    const bound = (i, k) => { const t = top[i]; return t[Math.max(0, Math.min(k, t.length - 1))]; };
    // The search stops after a fixed amount of work (overlap checks), so many branches
    // and rows (up to 7 x 7) stay within a millisecond or two per lane; the options are
    // tried best first, so the first answers found are already good ones.
    let best = -1, bestPick = cands.map(() => null), nodes = 0, work = 0;
    const pick = [], placed = [];
    // Start from a greedy answer: each candidate, heaviest first, at its best option
    // that fits. With many rows the search may run out of work before it finds one
    // this good on its own; it then only looks for something better.
    {
      let score = 0;
      const g = cands.map((c, i) => {
        if (placed.length >= cap) return null;
        const o = opts[i].find(o => !placed.some(p => conflict(p, o)));
        if (!o) return null;
        placed.push(o); score += c.weight - o.pen;
        return o;
      });
      placed.length = 0;
      best = score; bestPick = g;
    }
    (function dfs(i, score) {
      if (++nodes > 60000 || work > 100000) return;
      if (i === cands.length) { if (score > best) { best = score; bestPick = pick.slice(); } return; }
      if (score + bound(i, cap - placed.length) <= best) return;
      if (placed.length < cap) for (const o of opts[i]) {
        work += 1 + placed.length;
        if (placed.some(p => conflict(p, o))) continue;
        pick[i] = o; placed.push(o);
        dfs(i + 1, score + cands[i].weight - o.pen);
        placed.pop();
      }
      pick[i] = null;
      dfs(i + 1, score);
    })(0, 0);
    // A session branch that does not fit is left out rather than drawn on top of
    // another; the lane label counts its sessions as "not shown".
    const out = []; let hidden = 0;
    cands.forEach((c, i) => {
      const o = bestPick[i];
      if (!o) { if (c.session) hidden += c.sessions; return; }
      Object.assign(c.b, { level: o.level, from: o.from, to: o.to });
      out.push(c.b);
    });
    return { placed: out, hidden };
  }

  // ------------------------------------------------------------ one repo
  // display.sleep_at "home": a session that falls asleep walks back to its station
  // (motion.js walks a session home when it leaves the scene) instead of sleeping on its branch.
  const goneHome = (display, s) => display.sleep_at === "home" && !!s && s.state === "asleep";

  function layoutRepo(repo, people, display, now, opts) {
    // display.history_days: how far back the lane goes (0 = as far as fits). Older trunk
    // commits are left off (the newest one always stays), and so are branches with no
    // session and nothing newer.
    const hd = clamp(Math.round(num(display.history_days)), 0, 365), since0 = hd ? now - hd * 864e5 : -Infinity;
    let commits = arr(repo.commits).slice(-60);
    if (hd) { const keep = commits.filter(c => ms(c.at) >= since0); commits = keep.length ? keep : commits.slice(-1); }
    const C = commits.length;
    const idx = new Map(); commits.forEach((c, i) => idx.set(sha7(c.sha), i));
    const trunk = str(repo.trunk) || "main";
    const dev = repo.develop && typeof repo.develop === "object" ? repo.develop : null;
    const devName = dev ? str(dev.name) || "develop" : null;
    const nick = display.nicks !== false && str(repo.nick) ? str(repo.nick) : "";
    const name = str(repo.name) || str(repo.id).split("/").pop() || "repo";

    // Sessions, grouped by branch. Sessions on the trunk itself or detached get a local branch.
    const sessions = arr(repo.sessions).filter(s => !goneHome(display, s)).map(s => ({ raw: s, m: mapSession(s, people, now) }));
    const groups = new Map();
    for (const s of sessions) {
      let bn = str(s.raw.branch);
      if (!bn) bn = "detached";
      else if (bn === trunk || bn === devName) bn = bn + " · local";
      if (!groups.has(bn)) groups.set(bn, []);
      groups.get(bn).push(s.m);
    }

    const branches = arr(repo.branches).filter(b => b && str(b.name) && b.name !== trunk && b.name !== devName);
    const known = new Set(branches.map(b => b.name));
    for (const [bn, ss] of groups) if (!known.has(bn)) {
      const last = Math.max(...ss.map(s => s.sinceMs).filter(isFinite), 0);
      branches.push({ name: bn, base: trunk, fork_sha: C ? commits[C - 1].sha : "", ahead: 0, ci: "", pushed: false, last_at: last ? new Date(last).toISOString() : "", synthetic: true });
    }

    // How many branches this lane shows: ?branches= (opts.branches) for every repo when set,
    // else the repo's own max_branches. 0 = the default: the usual two rows, no cap.
    const nb = clamp(Math.round(num(opts.branches)) || Math.round(num(repo.max_branches)) || 0, 0, MAX_BRANCHES);
    // Develop is drawn, not to scale (its sign says how far ahead it is). With extra rows,
    // draw it long enough for every row's fork: each row up forks 3 or more slots further left.
    const devLen = dev ? clamp(Math.max(num(dev.ahead), nb > 2 ? 4 * nb + 6 : 0), 8, Math.round(33 * WIDE)) : 0;
    const onDev = b => !!dev && str(b.base) === devName;

    // Fork index in commits: exact match, else a sensible fallback.
    const forkIdx = b => {
      const f = sha7(b.fork_sha);
      if (f && idx.has(f)) return idx.get(f);
      if (f) return -1;                 // older than the commits we have
      return C - 1;                     // unknown: assume the trunk tip
    };
    const openLen = b => (b.synthetic ? 14 : clamp(10 + num(b.ahead), 12, Math.round(28 * WIDE)));

    // Horizontal shift: drop the oldest trunk commits off the left so the newest work fits.
    const trunkEndV = C + 1;
    let shift;
    if (dev) shift = Math.max(0, trunkEndV - (DEV_TO_MAX - devLen));
    else {
      let maxTip = 0;
      for (const b of branches) if (!b.merged && !onDev(b)) maxTip = Math.max(maxTip, forkIdx(b) + 1 + openLen(b));
      shift = Math.max(0, trunkEndV - TRUNK_MAX, maxTip - SLOT_MAX);
    }
    const slot = i => i + 1 - shift;
    const trunkEnd = Math.max(2, trunkEndV - shift);

    const lane = {
      id: str(repo.id), name, nick, trunk, commits: trunkEnd, tags: [], branches: [],
      mainCI: CI_MAP[repo.trunk_ci] || null, live: sessions.length,
      // Lane markers (markers.js): { milestone, wip }, each null when there is none.
      markers: MK ? BWMarkers.laneMarks(repo, { now, set: MK }) : { milestone: null, wip: null },
    };

    let devFrom = 0, devTo = 0, t0 = now - 14 * 864e5;
    if (dev) {
      devFrom = Math.min(3, trunkEnd - 1); devTo = Math.min(DEV_TO_MAX, trunkEnd + devLen);
      const ahead = Math.max(0, num(dev.ahead)), commitsW = ahead + " commit" + (ahead === 1 ? "" : "s");
      // display.ahead_text: the sign between develop and the trunk. "" names both
      // ("develop: 5 commits ahead of main"), "ahead" ("5 commits ahead"), "count"
      // ("5 commits"), "none" (no sign). ahead is the short form when the long one won't fit.
      const at = display.ahead_text;
      const sign = at === "none" ? { ahead: "", aheadLong: "" }
        : at === "count" ? { ahead: String(ahead), aheadLong: commitsW }
        : at === "ahead" ? { ahead: ahead ? ahead + " ahead" : "level", aheadLong: ahead ? commitsW + " ahead" : "" }
        : { ahead: ahead ? ahead + " ahead of " + trunk : "level with " + trunk, aheadLong: ahead ? devName + ": " + commitsW + " ahead of " + trunk : "" };
      lane.develop = Object.assign({
        name: devName, from: devFrom, to: devTo, ci: CI_MAP[dev.ci] || null,
        robot: [Math.max(devFrom + 2, devTo - 16), Math.max(devFrom + 4, devTo - 10)],
      }, sign);
      lane.releases = [];
      // A release reaches the trunk from develop: a merge of develop itself, or of a
      // git-flow release branch (release/1.2, release_1.2, release-1.2) cut from it.
      const fromDev = c => str(c.branch) === devName || /^releases?[\/_-]/i.test(str(c.branch));
      // Newest first, at most 3, and 4 slots apart so their links don't tangle.
      for (let i = C - 1; i >= 0 && lane.releases.length < 3; i--) {
        const at = slot(i);
        if (at < devFrom + 2) break;
        if (fromDev(commits[i]) && lane.releases.every(r => r.at - at >= 4)) lane.releases.push({ at });
      }
      lane.releases.reverse();
      // Branches on develop are placed by time over the last 7 days (what the server keeps).
      t0 = now - 7 * 864e5;
    }
    if (hd) t0 = Math.max(t0, since0);
    // Develop-based branches have no position on the trunk: place them by time along develop.
    const devSlot = t => (devTo <= devFrom || !isFinite(t) || now <= t0) ? devTo : clamp(Math.round(devFrom + (t - t0) / (now - t0) * (devTo - devFrom)), devFrom + 2, devTo);

    // Tags: newest first, skip any too close to a newer one.
    const tagList = arr(repo.tags).map(t => ({ t, i: idx.get(sha7(t.sha)) })).filter(x => x.i != null && slot(x.i) >= 1)
      .sort((a, b) => b.i - a.i);
    for (const x of tagList) {
      const at = slot(x.i), label = fitText(str(x.t.name), 60);
      if (lane.tags.some(k => Math.abs(k.at - at) < pxSlots(textW(label) + 14))) continue;
      if (lane.tags.length >= 3) break;
      // A tag with a published release (markers: "release") is drawn as a station or gauge.
      const release = !!(MK && MK.on("release") && x.t.release);
      lane.tags.push({ at, label, release, pre: release && !!x.t.prerelease });
    }
    lane.tags.reverse();
    const rel = repo.release;
    if (rel && now - ms(rel.at) < 864e5) {
      const tg = arr(repo.tags).find(t => str(t.name) === str(rel.tag));
      const i = tg ? idx.get(sha7(tg.sha)) : null;
      if (i != null && slot(i) >= 1) lane.train = slot(i);
    }

    // Candidates for the two levels.
    const cands = [];
    const recency = b => { const t = ms(b.merged ? b.merged.at : b.last_at); return isFinite(t) ? 1 - clamp((now - t) / (7 * 864e5), 0, 1) : 0; };
    const ciOf = b => CI_MAP[b.ci] || null;
    for (const b of branches) {
      const parent = onDev(b) ? "develop" : null;
      const label = fitText(str(b.name), WIDE < 1 && !SIDE ? 90 : 150); // portrait: shorter lanes, shorter names (names beside the lines: the renderer fits them)
      if (b.merged && typeof b.merged === "object") {
        const mt = ms(b.merged.at);
        if (isFinite(mt) && (now - mt > 7 * 864e5 || mt < since0)) continue;
        let to, from;
        if (parent) {
          to = devSlot(mt); from = to - clamp(num(b.ahead) + 2, 4, 12);
        } else {
          let mi = idx.get(sha7(b.merged.sha));
          if (mi == null) for (let i = C - 1; i >= 0; i--) if (str(commits[i].branch) === b.name && commits[i].merge) { mi = i; break; }
          if (mi == null) continue;
          to = slot(mi);
          const fi = sha7(b.fork_sha) && idx.has(sha7(b.fork_sha)) ? idx.get(sha7(b.fork_sha)) : null;
          from = fi != null ? slot(fi) : to - clamp(num(b.ahead) + 2, 4, 12);
        }
        from = Math.max(from, to - 16, 1);
        if (to - from < 3) from = to - 3;
        if (from < 1) continue;
        const style = ["merge", "squash", "rebase"].includes(b.merged.method) ? b.merged.method : "merge";
        const out = { name: str(b.name), label, merged: true, style, parent, mergingNow: isFinite(mt) && now - mt < 5 * 60000 && now - mt > -60000 };
        if (style === "rebase") {
          const copied = commits.filter(c => str(c.branch) === b.name && c.merge === "rebase").length;
          out.n = clamp(copied || num(b.ahead) || (to - from), 1, to - from);
        }
        cands.push({ b: out, weight: 20 + (out.mergingNow ? 40 : 0) + 10 * recency(b), variants: [{ from, to, pen: 0 }] });
        continue;
      }
      const ss = groups.get(b.name) || [];
      if (!ss.length && hd && ms(b.last_at) < since0) continue; // older than the history shown
      ss.sort((a, c) => c.urgency - a.urgency);
      const L = openLen(b);
      let from;
      if (parent) from = clamp(devTo - L, devFrom + 2, SLOT_MAX - 8);
      else from = clamp(slot(forkIdx(b)), 1, SLOT_MAX - 8);
      // Work only on someone's computer: a branch GitHub does not have (local), and how many of
      // the newest commits its sessions' agents have not pushed (unpushed; the most any saw).
      const out = { name: str(b.name), label, merged: false, parent, ci: ciOf(b), local: b.pushed === false, unpushed: Math.max(0, ...ss.map(s => s.unpushed || 0)) };
      // Branch markers (markers.js): review state, labels, ... after the name.
      if (MK) out.marks = BWMarkers.branchMarks(b, { now, set: MK, session: ss.length > 0 });
      if (ss.length) {
        const s = ss[0];
        Object.assign(out, { sid: s.id, who: s.who, anon: s.anon, color: s.color, state: s.state, agent: s.agent, worker: s.worker, os: s.os, remote: s.remote, helpers: s.helpers, since: s.since });
        if (ss.length > 1) out.extra = ss.length - 1;
      } else {
        // The cobweb: once the branch has had no session for display.cobweb_hours
        // (0 = straight away, -1 = never; an unknown age counts as old).
        const idle = now - ms(b.last_at), ch = Math.round(num(display.cobweb_hours));
        // display.idle_text: "" "no session 2d", "time" "2d", "none" nothing.
        const sinceS = ago(ms(b.last_at), now), it = display.idle_text;
        out.idleText = it === "none" ? "" : it === "time" ? sinceS : "no session" + (sinceS ? " " + sinceS : "");
        Object.assign(out, { state: "none", since: sinceS, cobweb: ch >= 0 && (ch === 0 || !isFinite(idle) || idle >= ch * 3600e3) });
      }
      const variants = [];
      const lens = [L, Math.max(10, Math.round(L * 0.65))];
      // A short (portrait) lane: a branch that forks before the first commit shown starts at the
      // left edge, and so would every other such branch; it may start a little right of it
      // instead (its fork is off the edge either way), so sessions can climb in a staircase.
      const offLeft = WIDE < 1 && !parent && slot(forkIdx(b)) < 1;
      for (const fs of offLeft ? [0, -3, -6, -9] : [0, 4, 8, 14, 20, 28, 36]) for (const len of lens) {
        const f = from - fs; if (f < (parent ? devFrom + 2 : 1)) continue; // a develop branch forks off develop itself
        const to = Math.min(SLOT_MAX, f + len);
        if (to - f < 8) continue;
        variants.push({ from: f, to, pen: Math.abs(fs) * 2 + (len < L ? 3 : 0) + (to - f < len ? 1 : 0) });
      }
      if (!variants.length) {
        const f = parent ? devFrom + 2 : Math.max(1, SLOT_MAX - 10);
        variants.push({ from: f, to: Math.min(SLOT_MAX, f + Math.max(10, L)), pen: 5 });
      }
      cands.push({ b: out, session: ss.length > 0, sessions: ss.length, weight: ss.length ? 1000 + 10 * ss[0].urgency : 50 + 10 * recency(b), variants, min: parent ? devFrom + 2 : 1 });
    }
    // Keep the search small: every session, the 3 newest other open branches, the 3 newest merges.
    const sess = cands.filter(c => c.session);
    const more = nb > 0 ? nb : 3;
    const open = cands.filter(c => !c.session && !c.b.merged).sort((a, b) => b.weight - a.weight).slice(0, more);
    const merged = cands.filter(c => c.b.merged).sort((a, b) => b.weight - a.weight).slice(0, 3);
    // Default: the usual two rows, no cap. N = 1 or 2: up to N branches in the usual rows.
    // N >= 3: up to N branches, the lane growing up to N rows to fit them.
    // Portrait (fewer slots than the usual 56): a lane is short, so by default its sessions
    // may climb up to PORTRAIT_ROWS extra rows rather than go unshown; the lane grows to fit.
    const levels = [], autoRows = nb === 0 && WIDE < 1 && !SIDE ? PORTRAIT_ROWS : 0;
    if (SIDE) levels.push(...(dev ? [2] : [1, 2])); // one row each side of the trunk, no extra rows
    else if (nb > 2) for (let l = dev ? 2 : 1; l <= (dev ? nb + 1 : nb); l++) levels.push(l);
    else if (autoRows) for (let l = dev ? 2 : 1; l <= 2 + autoRows; l++) levels.push(l);
    else levels.push(...(dev ? [2] : [1, 2]));
    const { placed, hidden } = allocate(sess.concat(open, merged), levels, nb > 0 ? nb : Infinity, autoRows > 0);
    lane.hidden = hidden;
    lane.extra = Math.max(0, ...placed.map(b => b.level - 2));
    // Draw order inside a level does not matter; keep left to right for stable output.
    lane.branches = placed.sort((a, b) => a.from - b.from || a.level - b.level);
    return lane;
  }

  // Pages: as few as fit, then spread evenly (6 plain repos = 3 + 3), in order.
  function paginate(lanes, pageUnits) {
    if (!lanes.length) return [[]];
    const perPage = Math.max(LANES_PER_PAGE, Math.floor(pageUnits + 1e-9));
    const units = l => 1 + VUNIT * 2 + (ROW_UNIT + VUNIT) * l.extra; // display.row_gap makes lanes taller
    const fits = n => {
      const target = lanes.reduce((s, l) => s + units(l), 0) / n, out = [[]];
      let used = 0;
      for (const l of lanes) {
        const u = units(l), cur = out[out.length - 1];
        if (cur.length && (used + u > pageUnits + 1e-9 || cur.length >= perPage || (used >= target - 1e-9 && out.length < n))) { out.push([l]); used = u; }
        else { cur.push(l); used += u; }
      }
      return out.length <= n ? out : null;
    };
    for (let n = 1; ; n++) { const b = fits(n); if (b) return b; }
  }

  // ------------------------------------------------------------ whole state
  // opts: { now (ms), oddjobs (override, bool|null), style, slots, pageUnits, tip (zoom: see app.js) }
  function build(state, now, opts) {
    opts = opts || {};
    LEDGER = /^ledger/.test(opts.style || "");
    TIGHT = opts.style !== "rail" && !LEDGER && !/^lines/.test(opts.style || "");
    // opts.side (lines.js, up and down): names beside the lines, one row each side of the trunk.
    SIDE = opts.side && typeof opts.side === "object" ? { label: num(opts.side.label), tag: num(opts.side.tag), tag2: num(opts.side.tag2) || num(opts.side.tag) } : null;
    TIP = opts.tip && num(opts.tip.step) > 0 ? { step: num(opts.tip.step), room: num(opts.tip.room), dx: num(opts.tip.dx) } : null;
    const disp0 = (state && state.display) || {};
    HGAP = clamp(Math.round(num(disp0.branch_gap)), 0, 8);
    ROWGAP = clamp(Math.round(num(disp0.row_gap)), 0, 4);
    VUNIT = ROWGAP * (TIGHT ? 3 / 66 : 5 / 100); // one row_gap step, in lanes (pipes.js, rail.js: VSTEP / LANE_H)
    SLOT_MAX = Math.max(MIN_SLOTS, Math.floor(num(opts.slots)) || SLOTS);
    LABEL_END = !!(state && state.display && state.display.branch_label === "end");
    MK = typeof BWMarkers !== "undefined" ? BWMarkers.settings(state && state.display) : null;
    TRUNK_MAX = SLOT_MAX + 1; DEV_TO_MAX = SLOT_MAX - 1; WIDE = SLOT_MAX / SLOTS;
    // opts.pageUnitsMin: a scene whose lanes stand side by side (lines.js, up and down) may hold fewer than 4.
    const minUnits = num(opts.pageUnitsMin) > 0 ? num(opts.pageUnitsMin) : PAGE_UNITS;
    const pageUnits = Math.max(minUnits, num(opts.pageUnits) || PAGE_UNITS);
    state = state && typeof state === "object" ? state : {};
    const display = Object.assign({}, state.display && typeof state.display === "object" ? state.display : {});
    const people = state.people && typeof state.people === "object" ? state.people : {};
    const showOdd = opts.oddjobs != null ? opts.oddjobs : display.oddjobs !== false;
    if (opts.nicks != null) display.nicks = opts.nicks;

    const allLanes = arr(state.repos).filter(r => r && typeof r === "object").map(r => layoutRepo(r, people, display, now, opts));
    const book = paginate(allLanes, pageUnits);
    const pages = book.length;
    const page = pages > 1 ? Math.floor(now / PAGE_MS) % pages : 0;
    const lanes = book[page] || [];
    // Each page's shape, so a renderer can keep the footer steady while pages rotate.
    const shapes = book.map(p => ({ lanes: p.length, extra: p.reduce((s, l) => s + l.extra, 0) }));

    const oddAll = showOdd ? arr(state.oddjobs).filter(s => s && typeof s === "object") : [];
    const oddShown = oddAll.filter(s => !goneHome(display, s));
    const oddjobs = oddShown.slice(0, ODD_SLOTS).map(s => {
      const m = mapSession(s, people, now);
      return { sid: m.id, who: m.who, anon: m.anon, color: m.color, agent: m.agent, worker: m.worker, os: m.os, state: m.state, where: fitText(str(s.folder) || "elsewhere", 70), kind: ODD_KINDS[hash32(str(s.id) || m.who) % ODD_KINDS.length] };
    });

    // Header counts: every live session, on every page.
    const count = new Map(), st = { working: 0, thinking: 0, waiting: 0, idle: 0, asleep: 0 };
    const all = [];
    for (const r of arr(state.repos)) for (const s of arr(r && r.sessions)) all.push(s);
    for (const s of oddAll) all.push(s);
    for (const s of all) {
      const k = str(s.person) || "?";
      count.set(k, (count.get(k) || 0) + 1);
      st[STATE_MAP[s.state] || "idle"]++;
    }
    const order = Object.keys(people).concat([...count.keys()].filter(k => !(k in people)));
    // display.header_people: "" / "people" each person's count, "totals" one total, "none" neither.
    const headerMode = display.header_people === "totals" || display.header_people === "none" ? display.header_people : "people";
    const statsPeople = headerMode !== "people" ? [] : order.filter(k => count.get(k)).map(k => Object.assign(person(people, k), { n: count.get(k) }));

    const events = arr(state.events).slice(0, 30).filter(e => e && typeof e === "object")
      .map(e => [hhmm(ms(e.at), display.timezone), str(e.kind), str(e.text)]);

    return {
      style: display.style === "rail" ? "rail" : display.style === "pipes" ? "pipes" : null,
      lanes, page, pages, shapes, repoCount: allLanes.length,
      // The view this state shows (docs/protocol.md "Views"): its name for the header, and
      // whether the server said it does not exist.
      view: fitText(str(state.view), 120),
      viewMissing: arr(state.notices).some(n => n && n.id === "view-unknown"),
      // Every live session id, on every page and in the yard even when it is hidden (motion.js).
      sids: all.concat(showOdd ? [] : arr(state.oddjobs)).filter(s => !goneHome(display, s)).map(s => str(s && s.id)).filter(Boolean),
      oddjobs, oddMore: Math.max(0, oddShown.length - ODD_SLOTS),
      events, stats: { people: statsPeople, st, total: headerMode === "totals" ? all.length : 0 },
      evening: dimmed(display, now),
      mergeAnim: display.merge_anim === "confetti" || display.merge_anim === "none" ? display.merge_anim : "", // "" flow or train, then confetti
      deleteAnim: display.delete_anim === "fade" || display.delete_anim === "none" ? display.delete_anim : "", // "" falls apart
      labelEnd: LABEL_END,
      rowGap: ROWGAP, // display.row_gap: the renderers space the rows (and lanes grow) // display.branch_label "end": branch names right of the tip
      snow: display.snow === "on" || display.snow === "off" ? display.snow : "", // "": the scene pack decides
      timezone: str(display.timezone),
      theme: display.theme === "light" ? "light" : "dark", // display.theme (?theme=, quick settings): ledger.js's colours
    };
  }

  return { build, hhmm, ago, hash32, PAGE_MS };
})();
