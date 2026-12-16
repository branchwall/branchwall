"use strict";
// Branchwall workers: "Bolt", a boxy site robot (the default for OpenAI Codex sessions).
// Drop-in for the other designs, same signatures and footprints:
//   drawPet(x, y, hc, pose, t, seed)  drawAsleep(x, y, hc, t, seed)  drawMini(x, y, hc, t, seed, carrying, dir)
//   drawPetL / drawAsleepL / drawMiniL  (railway size)    personChip(x, y, hc)  (7x6 head chip)
// Poses: hammer (working: welds the joint with a rivet gun), think, wave or flag (waiting for approval),
// sit (your turn: parked with a mug), pat, wrench (odd jobs), asleep (powered down),
// walk (on the way to new work: treads rolling, a puff of dust behind; faces right, motion.js mirrors it).
// Relies on the page's globals: g (2D context), R(x, y, w, h, colour), px(x, y, colour), shade(hex, f).
// Everything private lives in this closure and starts with "wkb".
//
// Pipes size: 15x11 box, treads on rows 8-10, shadow on row 11.  Rail size: 19x15 box, treads rows 11-14, shadow row 15.
// Bolt faces the viewer: a flat-topped hard hat (person colour) with an amber beacon on top, a square putty-grey
// body with a dark visor and two bar-shaped LED eyes, a hazard-stripe belt, thin piston arms with steel claws,
// and two tread blocks instead of legs.
(function () {
const wkbC = {
  body: "#c4bdae", bodyLo: "#8f887a", bodyHi: "#e6e1d5",  // putty-grey shell
  visor: "#1b2030", led: "#a6f0ff", ledDim: "#4c5a72",     // dark visor, LED eyes
  arm: "#77726a", claw: "#e9edf2",
  tread: "#2b2930", treadHi: "#5a5661", axle: "#4a4650",
  haz: "#f2b233", hazLo: "#2d2b33",                         // hazard belt
  bcn: "#ff8c1a", bcnHi: "#ffe1a8", bcnOff: "#5e4636",      // beacon
  gun: "#6f7a88", gunHi: "#c6cfd9", tip: "#ffb15c",
  wood: "#8a5a34", steel: "#a7b3c0", steelHi: "#e3eaf1", steelLo: "#6d7987",
  mug: "#f0f0f0", tea: "#6b3e20", steam: "#8f98ad",
  flag: "#ff5a3d", flagHi: "#ff8a6a",
  spark: "#ffd75a", sparkHi: "#fff6c0",
  z: "#a9c4ff", zLo: "#5d6c8f", shadow: "rgba(0,0,0,0.35)",
};
const wkbCache = new Map();
function wkbHelmet(hc) {
  let p = wkbCache.get(hc);
  if (!p) { p = { c: hc, hi: shade(hc, 0.5), brim: shade(hc, -0.25) }; wkbCache.set(hc, p); }
  return p;
}
function wkbHash(n) { const x = Math.sin(n * 91.7 + 17.3) * 43758.5453; return x - Math.floor(x); }
function wkbBlink(s) { return (s * 0.27 + 0.3) % 1 < 0.05; }
function wkbShadow(x, y, w) { g.fillStyle = wkbC.shadow; g.fillRect(x, y, w, 1); }
function wkbSparks(cx, cy, s, phase, n, reach) {
  const k0 = Math.floor(s * 1.5);
  for (let k = 0; k < n; k++) {
    const a = wkbHash(k0 * 5 + k) * Math.PI * 0.9 - Math.PI * 0.95, d = 1 + phase * reach + wkbHash(k0 + k * 3) * 2;
    px(cx + Math.cos(a) * d, cy + Math.sin(a) * d, k % 2 ? wkbC.spark : wkbC.sparkHi);
  }
}
// Beacon: three lamp pixels; "spin" moves the bright one, "flash" lights all of it in turn, "off" is dark.
function wkbBeacon(x, y, w, mode, s) {
  if (mode === "off") { R(x, y, w, 1, wkbC.bcnOff); return; }
  if (mode === "flash") { R(x, y, w, 1, Math.floor(s * 6) % 2 ? wkbC.bcn : wkbC.bcnOff); return; }
  R(x, y, w, 1, wkbC.bcn); px(x + Math.floor(s * 3) % w, y, wkbC.bcnHi);
}
function wkbZz(x0, y0, t, seed, big) {
  for (let k = 0; k < 2; k++) {
    const p = (t * 0.35 + k * 0.5 + seed) % 1, zx = Math.round(x0 + p * (big ? 6 : 5)), zy = Math.round(y0 - p * (big ? 12 : 10)), c = p < 0.7 ? wkbC.z : wkbC.zLo;
    const w = big ? (k ? 4 : 6) : (k ? 4 : 5);
    R(zx, zy, w, 1, c); for (let i = 1; i < w - 1; i++) px(zx + w - 1 - i, zy + i, c); R(zx, zy + w - 1, w, 1, c);
  }
}
// Crawler base: a tread block each side of a low chassis, wider than the body.
function wkbBase(x, y, f) {
  R(x + 5, y + 8, 5, 2, wkbC.axle);
  for (const tx of [2, 10]) { R(x + tx, y + 8, 3, 3, wkbC.tread); R(x + tx, y + 9 - f, 3, 1, wkbC.treadHi); }
}
function wkbBaseL(x, y, f) {
  R(x + 7, y + 11, 5, 3, wkbC.axle); R(x + 7, y + 12, 5, 1, wkbC.tread);
  for (const tx of [3, 12]) { R(x + tx, y + 11, 4, 4, wkbC.tread); R(x + tx, y + 12 - f, 4, 1, wkbC.treadHi); R(x + tx, y + 14 - f, 4, 1, wkbC.treadHi); }
}
// Dust kicked up behind (left of) rolling treads; step = 0..3.
function wkbDust(x, y, step) {
  g.fillStyle = "rgba(190,180,160,0.55)";
  g.fillRect(x - step, y - (step >> 1), 1 + (step >> 1), 1 + (step >> 1));
}
function wkbHazard(x, y, w, off) { for (let i = 0; i < w; i++) px(x + i, y, ((i + off) >> 1) % 2 ? wkbC.hazLo : wkbC.haz); }
function wkbMug(x, y, s, big) {
  if (big) { R(x, y, 4, 5, wkbC.mug); R(x, y, 4, 1, wkbC.tea); px(x + 4, y + 1, wkbC.mug); px(x + 5, y + 2, wkbC.mug); px(x + 4, y + 3, wkbC.mug); }
  else { R(x, y, 3, 3, wkbC.mug); R(x, y, 3, 1, wkbC.tea); px(x + 3, y + 1, wkbC.mug); }
  const p = (s * 0.8) % 1; px(x + 1 + Math.round(Math.sin(p * 6)), y - 2 - Math.round(p * (big ? 4 : 3)), wkbC.steam);
}

// Shared pose logic for both sizes.
function wkbPose(pose, s) {
  const o = { dy: 0, la: "side", ra: "side", eyes: wkbBlink(s) ? "dim" : "open", tool: null, phase: 0, bcn: "spin", roll: -1 };
  if (pose === "hammer") { o.phase = (s * 1.5) % 1; const down = o.phase > 0.55 && o.phase < 0.82; o.dy = down ? 1 : 0; o.la = down ? "fwd" : "raised"; o.tool = down ? "gunDown" : "gunUp"; }
  else if (pose === "wave") { const f = Math.floor(s * 3) % 2; o.la = f ? "up" : "raised"; o.ra = f ? "raised" : "up"; o.dy = f ? 0 : -1; o.bcn = "flash"; }
  else if (pose === "flag") { const f = Math.floor(s * 3) % 2; o.la = "up"; o.ra = f ? "raised" : "side"; o.dy = f ? 0 : -1; o.tool = f ? "flagA" : "flagB"; o.bcn = "flash"; }
  else if (pose === "think") { if (o.eyes === "open") o.eyes = Math.floor(s / 1.6) % 2 ? "right" : "up"; o.ra = Math.floor(s * 2) % 2 ? "head" : "head2"; o.bcn = "slow"; }
  else if (pose === "sit") { o.dy = 1; o.ra = (s % 5.5) < 0.9 ? "sip" : "mug"; if (o.ra === "sip") o.eyes = "happy"; o.bcn = "off"; }
  else if (pose === "pat") { const f = Math.floor(s * 2.5) % 2; o.la = f ? "fwd" : "side"; o.dy = f ? 1 : 0; }
  else if (pose === "wrench") { o.phase = (s * 1.2) % 1; o.la = "fwd"; o.tool = o.phase < 0.5 ? "wA" : "wB"; }
  else if (pose === "walk") { o.roll = Math.floor(s * 8) % 4; o.dy = o.roll === 1 ? -1 : 0; o.ra = "fwd"; o.la = "side"; if (o.eyes === "open") o.eyes = "right"; }
  return o;
}

// ================================================================ pipes size (15x11)
function drawPet(x, y, hc, pose, t, seed) {
  if (pose === "asleep") return drawAsleep(x, y, hc, t, seed);
  const s = t + seed, o = wkbPose(pose, s), dy = o.dy, H = wkbHelmet(hc || "#9aa3b5");
  const r = (a, b, w, h, c) => R(x + a, y + b + dy, w, h, c);
  wkbShadow(x + 2, y + 11, 11);
  // treads stay on the ground; the body rides on them
  wkbBase(x, y, o.roll >= 0 ? o.roll % 2 : 0);
  if (o.roll >= 0) wkbDust(x + 1, y + 9, o.roll);
  if (dy < 0) R(x + 6, y + 7, 3, 1, wkbC.axle);
  // body
  r(3, 3, 9, 5, wkbC.body); r(3, 3, 9, 1, wkbC.bodyHi); r(11, 4, 1, 3, wkbC.bodyLo);
  r(4, 4, 7, 2, wkbC.visor);
  wkbHazard(x + 3, y + 7 + dy, 9, o.roll > 0 ? o.roll : 0);
  const e = o.eyes;
  if (e === "dim") { r(5, 5, 2, 1, wkbC.ledDim); r(8, 5, 2, 1, wkbC.ledDim); }
  else if (e === "happy") { r(5, 4, 2, 1, wkbC.led); r(8, 4, 2, 1, wkbC.led); }
  else { const ex = e === "right" ? 1 : 0, ey = e === "up" ? -1 : 0; r(5 + ex, 5 + ey, 2, 1, wkbC.led); r(8 + ex, 5 + ey, 2, 1, wkbC.led); }
  // flat-topped hard hat with a beacon
  r(4, 0, 7, 1, H.c); r(3, 1, 9, 1, H.c); r(2, 2, 11, 1, H.brim); r(5, 0, 2, 1, H.hi); px(x + 4, y + 1 + dy, H.hi);
  if (o.bcn === "slow") wkbBeacon(x + 6, y - 1 + dy, 3, Math.floor(s * 1.2) % 2 ? "spin" : "off", s);
  else wkbBeacon(x + 6, y - 1 + dy, 3, o.bcn, s);
  // piston arms (written for the left side, mirrored for the right)
  const arm = (left, mode) => {
    const P = (a, b, c) => px(left ? x + a : x + 14 - a, y + b + dy, c);
    if (mode === "side") { P(2, 5, wkbC.arm); P(2, 6, wkbC.arm); P(2, 7, wkbC.claw); P(1, 7, wkbC.claw); }
    else if (mode === "raised") { P(2, 5, wkbC.arm); P(1, 4, wkbC.arm); P(1, 3, wkbC.claw); P(0, 3, wkbC.claw); }
    else if (mode === "up") { P(2, 5, wkbC.arm); P(1, 4, wkbC.arm); P(1, 3, wkbC.arm); P(1, 2, wkbC.arm); P(1, 1, wkbC.claw); P(0, 0, wkbC.claw); P(1, 0, wkbC.claw); }
    else if (mode === "fwd") { P(2, 5, wkbC.arm); P(1, 6, wkbC.arm); P(0, 6, wkbC.claw); P(0, 7, wkbC.claw); }
    else if (mode === "head" || mode === "head2") { P(2, 5, wkbC.arm); P(1, 4, wkbC.arm); P(1, 3, wkbC.arm); P(mode === "head" ? 2 : 1, 1, wkbC.claw); P(1, 2, wkbC.claw); }
    else if (mode === "mug") { P(2, 5, wkbC.arm); P(2, 6, wkbC.arm); wkbMug(x + 13, y + 5 + dy, s, false); P(1, 6, wkbC.claw); }
    else if (mode === "sip") { P(2, 5, wkbC.arm); P(2, 4, wkbC.arm); wkbMug(x + 9, y + 3 + dy, s, false); P(2, 3, wkbC.claw); }
  };
  arm(true, o.la); arm(false, o.ra);
  const tl = o.tool;
  if (tl === "gunUp") { r(-2, 1, 3, 2, wkbC.gun); r(-2, 1, 3, 1, wkbC.gunHi); px(x - 3, y + 2 + dy, wkbC.gun); px(x, y + 3 + dy, wkbC.gun); }
  else if (tl === "gunDown") {
    r(-3, 6, 3, 2, wkbC.gun); r(-3, 6, 3, 1, wkbC.gunHi); px(x - 1, y + 8 + dy, wkbC.gun);
    px(x - 4, y + 7 + dy, wkbC.tip);
    wkbSparks(x - 5, y + 7, s, o.phase - 0.55, 4, 12);
  }
  else if (tl === "wA" || tl === "wB") {
    R(x - 2, y + 7, 3, 1, wkbC.steel);
    if (tl === "wA") { R(x - 4, y + 6, 2, 1, wkbC.steel); R(x - 4, y + 8, 2, 1, wkbC.steel); px(x - 3, y + 7, wkbC.steelLo); }
    else { R(x - 4, y + 5, 1, 2, wkbC.steel); R(x - 4, y + 8, 1, 2, wkbC.steel); px(x - 3, y + 7, wkbC.steelLo); }
  }
  else if (tl === "flagA" || tl === "flagB") {
    r(0, -5, 1, 6, wkbC.wood); const fy = tl === "flagB" ? 1 : 0;
    r(-5, -5 + fy, 5, 3, wkbC.flag); r(-5, -5 + fy, 5, 1, wkbC.flagHi);
  }
}

// Asleep: powered down. The body sinks onto the treads, the hat slides forward and tips,
// the visor goes dark with dim eye bars, the beacon is off. Dimmed; Z z drift up to the right.
function drawAsleep(x, y, hc, t, seed) {
  const s = t + seed, br = Math.floor(s * 0.7) % 2, H = wkbHelmet(hc || "#9aa3b5");
  g.save(); g.globalAlpha = 0.78;
  wkbShadow(x + 1, y + 11, 13);
  wkbBase(x, y, 0);
  R(x + 3, y + 5, 9, 4, wkbC.body); R(x + 3, y + 5, 9, 1, wkbC.bodyHi); R(x + 11, y + 6, 1, 2, wkbC.bodyLo);
  R(x + 4, y + 5, 7, 2, wkbC.visor); R(x + 5, y + 6, 2, 1, wkbC.ledDim); R(x + 8, y + 6, 2, 1, wkbC.ledDim);
  wkbHazard(x + 3, y + 9, 9, 0);
  px(x + 2, y + 6, wkbC.arm); px(x + 1, y + 7, wkbC.arm); R(x, y + 8, 2, 1, wkbC.claw);
  px(x + 12, y + 6, wkbC.arm); px(x + 13, y + 7, wkbC.arm); R(x + 13, y + 8, 2, 1, wkbC.claw);
  const hy = y + 2 + br;
  R(x + 3, hy, 7, 1, H.c); R(x + 2, hy + 1, 9, 1, H.c); R(x + 1, hy + 2, 11, 1, H.brim); px(x + 4, hy, H.hi);
  R(x + 5, hy - 1, 3, 1, wkbC.bcnOff);
  g.restore();
  wkbZz(x + 13, y + 1, t, seed, false);
}

// Sub-agent helper: a small Bolt, 9x7, rolling on its treads with a pipe piece in front.
function drawMini(x, y, hc, t, seed, carrying, dir) {
  const f = Math.floor((t + seed) * 6) % 2, H = wkbHelmet(hc || "#9aa3b5");
  wkbShadow(x + 1, y + 7, 7);
  R(x + 3, y + 5, 3, 1, wkbC.axle);
  for (const tx of [1, 6]) { R(x + tx, y + 5, 2, 2, wkbC.tread); R(x + tx, y + 5 + f, 2, 1, wkbC.treadHi); }
  R(x + 2, y + 2, 5, 3, wkbC.body); R(x + 2, y + 2, 5, 1, wkbC.visor);
  wkbHazard(x + 2, y + 4, 5, f);
  const ex = dir > 0 ? 1 : 0; px(x + 3 + ex, y + 2, wkbC.led); px(x + 5 + ex, y + 2, wkbC.led);
  R(x + 2, y, 5, 1, H.c); px(x + 3, y, H.hi); R(x + 1, y + 1, 7, 1, H.brim); px(x + 4, y - 1, Math.floor((t + seed) * 3) % 2 ? wkbC.bcn : wkbC.bcnOff);
  if (carrying) {
    const bx = dir > 0 ? x + 5 : x - 3, gx = dir > 0 ? x + 7 : x + 1;
    R(bx, y + 3, 7, 2, "#d4824f"); R(bx, y + 3, 7, 1, "#f6b98e"); px(bx, y + 4, "#5a2c18"); px(bx + 6, y + 4, "#5a2c18");
    px(gx, y + 4, wkbC.claw);
  } else { px(x + 1, y + 3, wkbC.arm); px(x + 7, y + 3, wkbC.arm); px(x + 1, y + 4, wkbC.claw); px(x + 7, y + 4, wkbC.claw); }
}

// ================================================================ rail size (19x15)
function drawPetL(x, y, hc, pose, t, seed) {
  if (pose === "asleep") return drawAsleepL(x, y, hc, t, seed);
  const s = t + seed, o = wkbPose(pose, s), dy = o.dy, H = wkbHelmet(hc || "#9aa3b5");
  const r = (a, b, w, h, c) => R(x + a, y + b + dy, w, h, c);
  wkbShadow(x + 2, y + 15, 15);
  wkbBaseL(x, y, o.roll >= 0 ? o.roll % 2 : 0);
  if (o.roll >= 0) wkbDust(x + 2, y + 13, o.roll);
  if (dy < 0) R(x + 7, y + 10, 5, 1, wkbC.axle);
  // body 11 wide, rows 4-10
  r(4, 4, 11, 7, wkbC.body); r(4, 4, 11, 1, wkbC.bodyHi); r(4, 5, 1, 4, wkbC.bodyHi); r(14, 5, 1, 5, wkbC.bodyLo);
  r(5, 5, 9, 3, wkbC.visor);
  r(6, 9, 1, 1, wkbC.bodyLo); r(12, 9, 1, 1, wkbC.bodyLo); // rivets
  wkbHazard(x + 4, y + 10 + dy, 11, o.roll > 0 ? o.roll : 0);
  const e = o.eyes;
  if (e === "dim") { r(6, 7, 2, 1, wkbC.ledDim); r(11, 7, 2, 1, wkbC.ledDim); }
  else if (e === "happy") { r(6, 6, 2, 1, wkbC.led); px(x + 5, y + 7 + dy, wkbC.led); px(x + 8, y + 7 + dy, wkbC.led); r(11, 6, 2, 1, wkbC.led); px(x + 10, y + 7 + dy, wkbC.led); px(x + 13, y + 7 + dy, wkbC.led); }
  else { const ex = e === "right" ? 1 : 0, ey = e === "up" ? -1 : 0; r(6 + ex, 6 + ey, 2, 2, wkbC.led); r(11 + ex, 6 + ey, 2, 2, wkbC.led); }
  // hard hat rows 0-3 (flat top), beacon above
  r(6, 0, 7, 1, H.c); r(5, 1, 9, 2, H.c); r(3, 3, 13, 1, H.brim); r(7, 0, 3, 1, H.hi); r(6, 1, 1, 1, H.hi);
  if (o.bcn === "slow") wkbBeacon(x + 8, y - 1 + dy, 3, Math.floor(s * 1.2) % 2 ? "spin" : "off", s);
  else wkbBeacon(x + 8, y - 1 + dy, 3, o.bcn, s);
  px(x + 9, y - 2 + dy, o.bcn === "off" ? wkbC.bcnOff : wkbC.bcnHi);
  const arm = (left, mode) => {
    const B = (a, b, w, h, c) => R(left ? x + a : x + 19 - a - w, y + b + dy, w, h, c);
    if (mode === "side") { B(3, 6, 1, 3, wkbC.arm); B(2, 9, 1, 1, wkbC.arm); B(1, 10, 2, 2, wkbC.claw); }
    else if (mode === "raised") { B(3, 6, 1, 1, wkbC.arm); B(2, 4, 1, 2, wkbC.arm); B(1, 2, 2, 2, wkbC.claw); }
    else if (mode === "up") { B(3, 6, 1, 1, wkbC.arm); B(2, 3, 1, 3, wkbC.arm); B(1, 1, 1, 2, wkbC.arm); B(0, -1, 2, 2, wkbC.claw); }
    else if (mode === "fwd") { B(3, 7, 1, 1, wkbC.arm); B(1, 8, 2, 1, wkbC.arm); B(-1, 7, 2, 3, wkbC.claw); }
    else if (mode === "head" || mode === "head2") { B(3, 6, 1, 1, wkbC.arm); B(2, 3, 1, 3, wkbC.arm); B(mode === "head" ? 2 : 1, 1, 2, 2, wkbC.claw); }
    else if (mode === "mug") { B(3, 7, 1, 1, wkbC.arm); B(1, 8, 2, 1, wkbC.arm); wkbMug(x + 18, y + 6 + dy, s, true); B(0, 7, 2, 3, wkbC.claw); }
    else if (mode === "sip") { B(3, 6, 1, 1, wkbC.arm); B(2, 4, 1, 2, wkbC.arm); wkbMug(x + 11, y + 4 + dy, s, true); B(2, 5, 2, 2, wkbC.claw); }
  };
  arm(true, o.la); arm(false, o.ra);
  const tl = o.tool;
  if (tl === "gunUp") { r(-3, 0, 4, 2, wkbC.gun); r(-3, 0, 4, 1, wkbC.gunHi); px(x - 4, y + 1 + dy, wkbC.gun); r(0, 2, 1, 1, wkbC.gun); }
  else if (tl === "gunDown") {
    r(-5, 7, 4, 2, wkbC.gun); r(-5, 7, 4, 1, wkbC.gunHi); r(-2, 9, 1, 1, wkbC.gun);
    px(x - 6, y + 8 + dy, wkbC.tip);
    wkbSparks(x - 7, y + 9, s, o.phase - 0.55, 5, 14);
  }
  else if (tl === "wA" || tl === "wB") {
    R(x - 4, y + 9, 4, 1, wkbC.steel);
    if (tl === "wA") { R(x - 6, y + 8, 2, 1, wkbC.steel); R(x - 6, y + 10, 2, 1, wkbC.steel); px(x - 5, y + 9, wkbC.steelLo); }
    else { R(x - 6, y + 7, 1, 2, wkbC.steel); R(x - 6, y + 10, 1, 2, wkbC.steel); px(x - 5, y + 9, wkbC.steelLo); }
  }
  else if (tl === "flagA" || tl === "flagB") {
    r(0, -7, 1, 7, wkbC.wood); const fy = tl === "flagB" ? 1 : 0;
    r(-6, -7 + fy, 6, 4, wkbC.flag); r(-6, -7 + fy, 6, 1, wkbC.flagHi);
  }
}

function drawAsleepL(x, y, hc, t, seed) {
  const s = t + seed, br = Math.floor(s * 0.7) % 2, H = wkbHelmet(hc || "#9aa3b5");
  g.save(); g.globalAlpha = 0.78;
  wkbShadow(x + 1, y + 15, 17);
  wkbBaseL(x, y, 0);
  R(x + 4, y + 6, 11, 6, wkbC.body); R(x + 4, y + 6, 11, 1, wkbC.bodyHi); R(x + 14, y + 7, 1, 4, wkbC.bodyLo);
  R(x + 5, y + 7, 9, 3, wkbC.visor); R(x + 6, y + 9, 2, 1, wkbC.ledDim); R(x + 11, y + 9, 2, 1, wkbC.ledDim);
  wkbHazard(x + 4, y + 12, 11, 0);
  R(x + 3, y + 8, 1, 2, wkbC.arm); R(x + 2, y + 10, 1, 1, wkbC.arm); R(x, y + 11, 2, 1, wkbC.claw);
  R(x + 15, y + 8, 1, 2, wkbC.arm); R(x + 16, y + 10, 1, 1, wkbC.arm); R(x + 17, y + 11, 2, 1, wkbC.claw);
  const hy = y + 2 + br;
  R(x + 4, hy, 7, 1, H.c); R(x + 3, hy + 1, 9, 2, H.c); R(x + 1, hy + 3, 13, 1, H.brim); R(x + 5, hy, 2, 1, H.hi);
  R(x + 6, hy - 1, 3, 1, wkbC.bcnOff);
  g.restore();
  wkbZz(x + 17, y, t, seed, true);
}

// Sub-agent helper, rail size: 11x9, carrying a sleeper over its head.
function drawMiniL(x, y, hc, t, seed, carrying, dir) {
  const f = Math.floor((t + seed) * 6) % 2, H = wkbHelmet(hc || "#9aa3b5");
  wkbShadow(x + 1, y + 9, 9);
  R(x + 4, y + 6, 3, 2, wkbC.axle);
  for (const tx of [1, 7]) { R(x + tx, y + 6, 3, 3, wkbC.tread); R(x + tx, y + 7 - f, 3, 1, wkbC.treadHi); }
  R(x + 2, y + 2, 7, 4, wkbC.body); R(x + 3, y + 3, 5, 1, wkbC.visor);
  wkbHazard(x + 2, y + 5, 7, f);
  const ex = dir > 0 ? 1 : 0; R(x + 3 + ex, y + 3, 2, 1, wkbC.led); R(x + 6 + ex, y + 3, 1, 1, wkbC.led);
  R(x + 3, y, 5, 1, H.c); px(x + 4, y, H.hi); R(x + 1, y + 1, 9, 1, H.brim);
  if (carrying) {
    R(x + 1, y - 1, 1, 4, wkbC.arm); R(x + 9, y - 1, 1, 4, wkbC.arm); px(x + 1, y - 1, wkbC.claw); px(x + 9, y - 1, wkbC.claw);
    R(x - 2, y - 3, 15, 2, "#6e4a2e"); R(x - 2, y - 3, 15, 1, "#946642");
  } else {
    px(x + 5, y - 1, Math.floor((t + seed) * 3) % 2 ? wkbC.bcn : wkbC.bcnOff);
    R(x + 1, y + 3, 1, 2, wkbC.arm); R(x + 9, y + 3, 1, 2, wkbC.arm); px(x + 1, y + 5, wkbC.claw); px(x + 9, y + 5, wkbC.claw);
  }
}

// 7x6 head chip for the header and legends.
function personChip(x, y, hc) {
  const H = wkbHelmet(hc);
  R(x + 1, y, 5, 1, hc); px(x + 3, y, wkbC.bcn); R(x, y + 1, 7, 1, H.brim);
  R(x + 1, y + 2, 5, 4, wkbC.body); R(x + 1, y + 3, 5, 1, wkbC.visor); px(x + 2, y + 3, wkbC.led); px(x + 4, y + 3, wkbC.led);
  wkbHazard(x + 1, y + 5, 5, 0);
}

Object.assign(window, { personChip, drawPet, drawAsleep, drawMini, drawPetL, drawAsleepL, drawMiniL });
})();
