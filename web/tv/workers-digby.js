"use strict";
// Branchwall workers: "Digby", a compact digger with a face (the default for GitHub Copilot sessions).
// Drop-in for the other designs, same signatures and footprints:
//   drawPet(x, y, hc, pose, t, seed)  drawAsleep(x, y, hc, t, seed)  drawMini(x, y, hc, t, seed, carrying, dir)
//   drawPetL / drawAsleepL / drawMiniL  (railway size)    personChip(x, y, hc)  (7x6 head chip)
// Poses: hammer (working: digs and tamps with the bucket), think (bucket scratches the roof),
// wave or flag (waiting for approval), sit (your turn: parked, mug in the bucket), pat, wrench, asleep,
// walk (on the way to new work: Digby turns round to face right and trundles, bucket up, engine smoking;
// motion.js mirrors it again for driving left).
// Relies on the page's globals: g (2D context), R(x, y, w, h, colour), px(x, y, colour), shade(hex, f).
// Everything private lives in this closure and starts with "wkd".
//
// Pipes size: 15x11 box, tracks on rows 8-10, shadow on row 11.  Rail size: 19x15 box, tracks rows 12-14, shadow row 15.
// Digby is seen from the side, facing left (towards the work): crawler tracks, a graphite house with a
// counterweight and exhaust at the back, a cab whose window holds two eyes, a roof in the person's colour,
// and a two-part arm with a bucket that does all the gesturing. The arm reaches out of the box to the left.
(function () {
const wkdC = {
  body: "#737a87", bodyLo: "#4f5561", bodyHi: "#99a1af", boom: "#8e96a4", stick: "#6a717e",   // graphite house and arm
  glass: "#cfe5ee", glassHi: "#f4fbff", glassDim: "#6f8290", eye: "#1a2030", mouth: "#2a2f3a",
  ram: "#c4ccd6",                                           // hydraulic ram
  track: "#26252b", trackHi: "#4d4b55", roller: "#8f949e", slew: "#33353c",
  bucket: "#454a54", bucketHi: "#69707c", teeth: "#d3d9e0",
  lamp: "#fff1a8", lampOff: "#57544a", stack: "#26272c", smoke: "#8f98ad",
  dirt: "#8a6a45", dirtHi: "#b28c5c",
  wood: "#8a5a34", steel: "#a7b3c0", steelHi: "#e3eaf1", steelLo: "#6d7987",
  mug: "#f0f0f0", tea: "#6b3e20", steam: "#8f98ad",
  flag: "#ff5a3d", flagHi: "#ff8a6a",
  spark: "#ffd75a", sparkHi: "#fff6c0",
  z: "#a9c4ff", zLo: "#5d6c8f", shadow: "rgba(0,0,0,0.35)",
};
const wkdCache = new Map();
function wkdRoof(hc) {
  let p = wkdCache.get(hc);
  if (!p) { p = { c: hc, hi: shade(hc, 0.5), brim: shade(hc, -0.25) }; wkdCache.set(hc, p); }
  return p;
}
function wkdHash(n) { const x = Math.sin(n * 57.3 + 101.9) * 43758.5453; return x - Math.floor(x); }
function wkdBlink(s) { return (s * 0.29 + 0.7) % 1 < 0.05; }
function wkdShadow(x, y, w) { g.fillStyle = wkdC.shadow; g.fillRect(x, y, w, 1); }
const wkdLerp = (a, b, k) => [Math.round(a[0] + (b[0] - a[0]) * k), Math.round(a[1] + (b[1] - a[1]) * k)];
// A straight run of pixels from (x0, y0) to (x1, y1); thick adds a row underneath (for the boom).
function wkdSeg(x0, y0, x1, y1, c, thick) {
  const n = Math.max(Math.abs(x1 - x0), Math.abs(y1 - y0), 1);
  for (let i = 0; i <= n; i++) { const X = x0 + (x1 - x0) * i / n, Y = y0 + (y1 - y0) * i / n; px(X, Y, c); if (thick) px(X, Y + 1, c); }
}
function wkdZz(x0, y0, t, seed, big) {
  for (let k = 0; k < 2; k++) {
    const p = (t * 0.35 + k * 0.5 + seed) % 1, zx = Math.round(x0 + p * (big ? 6 : 5)), zy = Math.round(y0 - p * (big ? 12 : 10)), c = p < 0.7 ? wkdC.z : wkdC.zLo;
    const w = big ? (k ? 4 : 6) : (k ? 4 : 5);
    R(zx, zy, w, 1, c); for (let i = 1; i < w - 1; i++) px(zx + w - 1 - i, zy + i, c); R(zx, zy + w - 1, w, 1, c);
  }
}
function wkdMug(x, y, s, big) {
  if (big) { R(x, y, 4, 4, wkdC.mug); R(x, y, 4, 1, wkdC.tea); px(x + 4, y + 1, wkdC.mug); px(x + 4, y + 2, wkdC.mug); }
  else { R(x, y, 3, 3, wkdC.mug); R(x, y, 3, 1, wkdC.tea); px(x + 3, y + 1, wkdC.mug); }
  const p = (s * 0.8) % 1; px(x + 1 + Math.round(Math.sin(p * 6)), y - 2 - Math.round(p * (big ? 4 : 3)), wkdC.steam);
}
// Clods of dirt (and a spark or two) kicked up where the bucket strikes.
function wkdClods(cx, cy, s, k0, p, n, reach) {
  for (let k = 0; k < n; k++) {
    const a = -Math.PI * (0.25 + wkdHash(k0 * 3 + k) * 0.6), v = reach * (0.6 + wkdHash(k0 + k * 7) * 0.5);
    const X = cx - Math.cos(a) * v * p * (k % 2 ? 1 : -0.6), Y = cy + Math.sin(a) * v * p + p * p * reach * 0.8;
    px(X, Y, k === 0 ? wkdC.sparkHi : k % 2 ? wkdC.dirt : wkdC.dirtHi);
  }
}
function wkdSmoke(x, y, s, on) {
  if (!on) return;
  for (let k = 0; k < 2; k++) {
    const p = (s * 0.9 + k * 0.5) % 1;
    g.fillStyle = `rgba(196,204,218,${(0.75 * (1 - p)).toFixed(2)})`;
    g.fillRect(Math.round(x + p * 3), Math.round(y - 1 - p * 5), p > 0.5 ? 2 : 1, p > 0.5 ? 2 : 1);
  }
}

// Shared pose logic. Arm positions are given per size: E = elbow, K = bucket, relative to the box.
// Each pose returns a key into the size's ARM table plus a blend for the dig.
function wkdPose(pose, s) {
  const o = { dy: 0, arm: "rest", k: 0, eyes: wkdBlink(s) ? "closed" : "open", lamp: true, smoke: false, tool: null, phase: 0, mug: null, dig: false, roll: 0 };
  if (pose === "hammer") {
    const p = (s * 0.9) % 1; o.phase = p; o.arm = "dig"; o.smoke = true;
    o.k = p < 0.5 ? p / 0.5 : p < 0.62 ? 1 : p < 0.72 ? 1 - (p - 0.62) / 0.1 : 0; // 1 = raised, 0 = struck
    o.dig = p >= 0.72; o.dy = p >= 0.72 && p < 0.8 ? 1 : 0;
  }
  else if (pose === "wave") { const f = Math.floor(s * 3) % 2; o.arm = f ? "waveA" : "waveB"; o.dy = f ? 0 : -1; o.lamp = !!f; }
  else if (pose === "flag") { const f = Math.floor(s * 3) % 2; o.arm = "flag"; o.dy = f ? 0 : -1; o.tool = f ? "flagA" : "flagB"; o.lamp = !!f; }
  else if (pose === "think") { if (o.eyes === "open") o.eyes = Math.floor(s / 1.6) % 2 ? "right" : "up"; o.arm = Math.floor(s * 2) % 2 ? "thinkA" : "thinkB"; }
  else if (pose === "sit") { const sip = (s % 5.5) < 0.9; o.arm = sip ? "sip" : "rest"; o.mug = sip ? "sip" : "rest"; if (sip) o.eyes = "closed"; o.lamp = false; }
  else if (pose === "pat") { const f = Math.floor(s * 2.5) % 2; o.arm = f ? "patA" : "patB"; o.dy = f ? 1 : 0; }
  else if (pose === "wrench") { o.phase = (s * 1.2) % 1; o.arm = "fwd"; o.tool = o.phase < 0.5 ? "wA" : "wB"; o.smoke = true; }
  else if (pose === "drive") { const f = Math.floor(s * 8) % 4; o.roll = f % 2; o.dy = f === 2 ? 1 : 0; o.arm = "up"; o.smoke = true; }
  return o;
}

// Arm tables: [elbow, bucket] in box coordinates.
const wkdARM = {
  up: [[2, -1], [-1, 0]], down: [[1, 2], [-2, 4]],
  rest: [[1, 2], [-2, 5]], sip: [[0, 1], [2, 6]],
  thinkA: [[1, -2], [3, -1]], thinkB: [[1, -2], [2, -2]],
  waveA: [[1, -2], [-2, -4]], waveB: [[2, -3], [1, -5]],
  flag: [[1, -2], [-1, -3]],
  patA: [[1, 1], [-3, 2]], patB: [[1, 2], [-3, 4]], fwd: [[1, 2], [-2, 4]],
};
const wkdARML = {
  up: [[2, -2], [-2, 0]], down: [[1, 3], [-4, 6]],
  rest: [[1, 3], [-4, 8]], sip: [[1, 1], [3, 8]],
  thinkA: [[2, -3], [4, -2]], thinkB: [[2, -3], [3, -3]],
  waveA: [[1, -3], [-3, -5]], waveB: [[2, -4], [1, -7]],
  flag: [[1, -3], [-1, -4]],
  patA: [[1, 2], [-4, 3]], patB: [[1, 3], [-4, 6]], fwd: [[1, 3], [-3, 6]],
};

// ================================================================ pipes size (15x11)
function wkdTracks(x, y, f) {
  R(x + 3, y + 8, 10, 1, wkdC.track); R(x + 2, y + 9, 12, 1, wkdC.track); R(x + 3, y + 10, 10, 1, wkdC.track);
  for (let i = f; i < 10; i += 2) px(x + 3 + i, y + 8, wkdC.trackHi);
  px(x + 4, y + 9, wkdC.roller); px(x + 7, y + 9, wkdC.roller); px(x + 10, y + 9, wkdC.roller); px(x + 12, y + 9, wkdC.trackHi);
  R(x + 6, y + 7, 6, 1, wkdC.slew);
}
function wkdHouse(x, y, H, eyes, lamp, smoke, s) {
  // counterweight, exhaust and engine deck at the back (right)
  R(x + 11, y + 3, 2, 1, wkdC.body); R(x + 11, y + 4, 3, 1, wkdC.body); px(x + 11, y + 3, wkdC.bodyHi);
  R(x + 12, y + 1, 1, 2, wkdC.stack); wkdSmoke(x + 12, y + 1, s, smoke);
  R(x + 4, y + 5, 10, 2, wkdC.body); R(x + 4, y + 6, 10, 1, wkdC.bodyLo);
  // cab with the face
  R(x + 5, y + 3, 6, 2, wkdC.body); R(x + 6, y + 3, 4, 2, eyes === "sleep" ? wkdC.glassDim : wkdC.glass); px(x + 9, y + 3, eyes === "sleep" ? wkdC.glassDim : wkdC.glassHi);
  if (eyes === "closed" || eyes === "sleep") { px(x + 6, y + 4, wkdC.eye); px(x + 8, y + 4, wkdC.eye); }
  else { const ex = eyes === "right" ? 1 : 0; if (eyes === "up") { px(x + 6, y + 3, wkdC.eye); px(x + 8, y + 3, wkdC.eye); } else { R(x + 6 + ex, y + 3, 1, 2, wkdC.eye); R(x + 8 + ex, y + 3, 1, 2, wkdC.eye); } }
  R(x + 7, y + 5, 2, 1, wkdC.mouth);
  px(x + 4, y + 4, lamp ? wkdC.lamp : wkdC.lampOff);
  // roof in the person's colour
  R(x + 5, y, 6, 1, H.c); R(x + 4, y + 1, 8, 1, H.c); R(x + 3, y + 2, 10, 1, H.brim); R(x + 6, y, 2, 1, H.hi); px(x + 5, y + 1, H.hi);
}
function wkdBucket(kx, ky) {
  R(kx - 1, ky, 3, 2, wkdC.bucket); R(kx - 1, ky, 3, 1, wkdC.bucketHi); px(kx - 2, ky + 1, wkdC.teeth); px(kx - 1, ky + 2, wkdC.teeth);
}
function wkdArm(x, y, sx, sy, E, K) {
  const ex = x + E[0], ey = y + E[1], kx = x + K[0], ky = y + K[1];
  wkdSeg(x + sx, y + sy, ex, ey, wkdC.boom, true);
  wkdSeg(ex, ey, kx, ky, wkdC.stick, false);
  px(ex, ey, wkdC.ram);
  wkdBucket(kx, ky);
}

// "walk" faces right like every design's: Digby, who faces left, is drawn turned round ("drive").
function wkdTurned(fn, x, y, w, hc, t, seed) { g.save(); g.translate(2 * x + w, 0); g.scale(-1, 1); fn(x, y, hc, "drive", t, seed); g.restore(); }
function drawPet(x, y, hc, pose, t, seed) {
  if (pose === "asleep") return drawAsleep(x, y, hc, t, seed);
  if (pose === "walk") return wkdTurned(drawPet, x, y, 15, hc, t, seed);
  const s = t + seed, o = wkdPose(pose, s), H = wkdRoof(hc || "#9aa3b5"), hy = y + o.dy;
  wkdShadow(x + 1, y + 11, 14);
  wkdTracks(x, y, o.roll);
  wkdHouse(x, hy, H, o.eyes, o.lamp, o.smoke, s);
  let E, K;
  if (o.arm === "dig") { E = wkdLerp(wkdARM.down[0], wkdARM.up[0], o.k); K = wkdLerp(wkdARM.down[1], wkdARM.up[1], o.k); }
  else [E, K] = wkdARM[o.arm];
  E = [E[0], E[1] + o.dy]; K = [K[0], K[1] + o.dy];
  wkdArm(x, y, 4, 5 + o.dy, E, K);
  if (o.dig) wkdClods(x + K[0] - 2, y + K[1] + 1, s, Math.floor(s * 0.9), (o.phase - 0.72) / 0.28, 5, 6);
  if (o.mug === "rest") wkdMug(x + K[0] - 1, y + K[1] - 3, s, false);
  else if (o.mug === "sip") wkdMug(x + K[0] - 1, y + K[1] - 3, s, false);
  const tl = o.tool;
  if (tl === "wA" || tl === "wB") {
    R(x - 2, y + 7, 3, 1, wkdC.steel);
    if (tl === "wA") { R(x - 4, y + 6, 2, 1, wkdC.steel); R(x - 4, y + 8, 2, 1, wkdC.steel); px(x - 3, y + 7, wkdC.steelLo); }
    else { R(x - 4, y + 5, 1, 2, wkdC.steel); R(x - 4, y + 8, 1, 2, wkdC.steel); px(x - 3, y + 7, wkdC.steelLo); }
  }
  else if (tl === "flagA" || tl === "flagB") {
    const fx = x + K[0], fy0 = y + K[1], fy = tl === "flagB" ? 1 : 0;
    R(fx, fy0 - 5, 1, 5, wkdC.wood); R(fx - 5, fy0 - 5 + fy, 5, 3, wkdC.flag); R(fx - 5, fy0 - 5 + fy, 5, 1, wkdC.flagHi);
  }
}

// Asleep: engine off. The house settles, the arm lies down with the bucket on the ground,
// the window dims and the eyes shut, no lamp or smoke. Dimmed; Z z drift up to the right.
function drawAsleep(x, y, hc, t, seed) {
  const s = t + seed, br = Math.floor(s * 0.7) % 2, H = wkdRoof(hc || "#9aa3b5");
  g.save(); g.globalAlpha = 0.78;
  wkdShadow(x, y + 11, 15);
  wkdTracks(x, y, 0);
  wkdHouse(x, y + 1, H, "sleep", false, false, s);
  wkdArm(x, y, 4, 6, [1, 4 - br], [-2, 8]);
  g.restore();
  wkdZz(x + 13, y + 1, t, seed, false);
}

// Sub-agent helper: a small Digby, 9x7, trundling along with a pipe piece in the bucket.
// It faces the way it is going (dir: 1 = right, -1 = left).
function drawMini(x, y, hc, t, seed, carrying, dir) {
  const f = Math.floor((t + seed) * 6) % 2, H = wkdRoof(hc || "#9aa3b5"), fl = dir > 0;
  const M = (a, b, w, h, c) => R(fl ? x + 9 - a - w : x + a, y + b, w, h, c);
  wkdShadow(x + 1, y + 7, 8);
  M(2, 5, 7, 2, wkdC.track); for (let i = f; i < 7; i += 2) M(2 + i, 6, 1, 1, wkdC.trackHi);
  M(3, 3, 6, 2, wkdC.body); M(3, 4, 6, 1, wkdC.bodyLo); M(7, 2, 2, 1, wkdC.body);
  M(4, 1, 3, 2, wkdC.body); M(4, 1, 2, 1, wkdC.glass); M(4, 1, 1, 1, wkdC.eye);
  M(3, 0, 5, 1, H.c); M(4, 0, 1, 1, H.hi);
  if (carrying) {
    M(2, 3, 1, 1, wkdC.body); M(1, 2, 1, 1, wkdC.body); M(0, 3, 2, 1, wkdC.bucket);
    const bx = fl ? x + 5 : x - 3;
    R(bx, y + 1, 7, 2, "#d4824f"); R(bx, y + 1, 7, 1, "#f6b98e"); px(bx, y + 2, "#5a2c18"); px(bx + 6, y + 2, "#5a2c18");
  } else { M(2, 3, 1, 1, wkdC.body); M(1, 2, 1, 2, wkdC.body); M(0, 4, 2, 1, wkdC.bucket); M(0, 5, 1, 1, wkdC.teeth); }
}

// ================================================================ rail size (19x15)
function wkdTracksL(x, y, f) {
  R(x + 4, y + 12, 13, 1, wkdC.track); R(x + 3, y + 13, 15, 1, wkdC.track); R(x + 4, y + 14, 13, 1, wkdC.track);
  for (let i = f; i < 13; i += 2) px(x + 4 + i, y + 12, wkdC.trackHi);
  for (const rx of [5, 8, 11, 14]) px(x + rx, y + 13, wkdC.roller);
  px(x + 16, y + 13, wkdC.trackHi);
  R(x + 8, y + 11, 8, 1, wkdC.slew);
}
function wkdHouseL(x, y, H, eyes, lamp, smoke, s) {
  R(x + 14, y + 5, 3, 1, wkdC.body); R(x + 14, y + 6, 4, 2, wkdC.body); R(x + 14, y + 5, 2, 1, wkdC.bodyHi);
  R(x + 16, y + 2, 1, 3, wkdC.stack); wkdSmoke(x + 16, y + 2, s, smoke);
  R(x + 5, y + 8, 13, 3, wkdC.body); R(x + 5, y + 10, 13, 1, wkdC.bodyLo); R(x + 14, y + 8, 4, 1, wkdC.bodyHi);
  const gl = eyes === "sleep" ? wkdC.glassDim : wkdC.glass;
  R(x + 6, y + 4, 8, 4, wkdC.body); R(x + 7, y + 4, 6, 3, gl); if (eyes !== "sleep") R(x + 11, y + 4, 2, 1, wkdC.glassHi);
  if (eyes === "closed" || eyes === "sleep") { R(x + 8, y + 6, 2, 1, wkdC.eye); R(x + 11, y + 6, 2, 1, wkdC.eye); }
  else if (eyes === "up") { R(x + 8, y + 4, 1, 2, wkdC.eye); R(x + 11, y + 4, 1, 2, wkdC.eye); }
  else { const ex = eyes === "right" ? 1 : 0; R(x + 8 + ex, y + 5, 1, 2, wkdC.eye); R(x + 11 + ex, y + 5, 1, 2, wkdC.eye); }
  R(x + 9, y + 8, 3, 1, wkdC.mouth);
  R(x + 5, y + 5, 1, 2, lamp ? wkdC.lamp : wkdC.lampOff);
  R(x + 7, y, 7, 1, H.c); R(x + 6, y + 1, 9, 2, H.c); R(x + 4, y + 3, 12, 1, H.brim); R(x + 8, y, 3, 1, H.hi); px(x + 7, y + 1, H.hi);
}
function wkdBucketL(kx, ky) {
  R(kx - 2, ky, 4, 3, wkdC.bucket); R(kx - 2, ky, 4, 1, wkdC.bucketHi); px(kx - 3, ky + 2, wkdC.teeth); px(kx - 2, ky + 3, wkdC.teeth); px(kx, ky + 3, wkdC.teeth);
}
function wkdArmL(x, y, sx, sy, E, K) {
  const ex = x + E[0], ey = y + E[1], kx = x + K[0], ky = y + K[1];
  wkdSeg(x + sx, y + sy, ex, ey, wkdC.boom, true);
  wkdSeg(x + sx + 1, y + sy - 1, ex + 1, ey, wkdC.ram, false);
  wkdSeg(ex, ey, kx, ky, wkdC.stick, true);
  R(ex, ey, 2, 2, wkdC.boom); px(ex, ey, wkdC.bodyHi);
  wkdBucketL(kx, ky);
}

function drawPetL(x, y, hc, pose, t, seed) {
  if (pose === "asleep") return drawAsleepL(x, y, hc, t, seed);
  if (pose === "walk") return wkdTurned(drawPetL, x, y, 19, hc, t, seed);
  const s = t + seed, o = wkdPose(pose, s), H = wkdRoof(hc || "#9aa3b5"), hy = y + o.dy;
  wkdShadow(x + 2, y + 15, 16);
  wkdTracksL(x, y, o.roll);
  wkdHouseL(x, hy, H, o.eyes, o.lamp, o.smoke, s);
  let E, K;
  if (o.arm === "dig") { E = wkdLerp(wkdARML.down[0], wkdARML.up[0], o.k); K = wkdLerp(wkdARML.down[1], wkdARML.up[1], o.k); }
  else [E, K] = wkdARML[o.arm];
  E = [E[0], E[1] + o.dy]; K = [K[0], K[1] + o.dy];
  wkdArmL(x, y, 5, 8 + o.dy, E, K);
  if (o.dig) wkdClods(x + K[0] - 3, y + K[1] + 2, s, Math.floor(s * 0.9), (o.phase - 0.72) / 0.28, 6, 8);
  if (o.mug) wkdMug(x + K[0] - 2, y + K[1] - 4, s, true);
  const tl = o.tool;
  if (tl === "wA" || tl === "wB") {
    R(x - 4, y + 9, 4, 1, wkdC.steel);
    if (tl === "wA") { R(x - 6, y + 8, 2, 1, wkdC.steel); R(x - 6, y + 10, 2, 1, wkdC.steel); px(x - 5, y + 9, wkdC.steelLo); }
    else { R(x - 6, y + 7, 1, 2, wkdC.steel); R(x - 6, y + 10, 1, 2, wkdC.steel); px(x - 5, y + 9, wkdC.steelLo); }
  }
  else if (tl === "flagA" || tl === "flagB") {
    const fx = x + K[0], fy0 = y + K[1], fy = tl === "flagB" ? 1 : 0;
    R(fx, fy0 - 5, 1, 5, wkdC.wood); R(fx - 6, fy0 - 5 + fy, 6, 4, wkdC.flag); R(fx - 6, fy0 - 5 + fy, 6, 1, wkdC.flagHi);
  }
}

function drawAsleepL(x, y, hc, t, seed) {
  const s = t + seed, br = Math.floor(s * 0.7) % 2, H = wkdRoof(hc || "#9aa3b5");
  g.save(); g.globalAlpha = 0.78;
  wkdShadow(x + 1, y + 15, 17);
  wkdTracksL(x, y, 0);
  wkdHouseL(x, y + 1, H, "sleep", false, false, s);
  wkdArmL(x, y, 5, 9, [1, 5 - br], [-4, 11]);
  g.restore();
  wkdZz(x + 17, y, t, seed, true);
}

// Sub-agent helper, rail size: 11x9, carrying a sleeper on its roof, steadied by the arm.
function drawMiniL(x, y, hc, t, seed, carrying, dir) {
  const f = Math.floor((t + seed) * 6) % 2, H = wkdRoof(hc || "#9aa3b5"), fl = dir > 0;
  const M = (a, b, w, h, c) => R(fl ? x + 11 - a - w : x + a, y + b, w, h, c);
  wkdShadow(x + 1, y + 9, 10);
  M(2, 7, 9, 2, wkdC.track); for (let i = f; i < 9; i += 2) M(2 + i, 7, 1, 1, wkdC.trackHi); M(4, 8, 1, 1, wkdC.roller); M(8, 8, 1, 1, wkdC.roller);
  M(3, 5, 8, 2, wkdC.body); M(3, 6, 8, 1, wkdC.bodyLo); M(8, 3, 3, 2, wkdC.body);
  M(4, 2, 4, 3, wkdC.body); M(4, 2, 3, 2, wkdC.glass); M(5, 2, 1, 2, wkdC.eye);
  M(4, 0, 4, 1, H.c); M(3, 1, 6, 1, H.brim); M(5, 0, 1, 1, H.hi);
  if (carrying) {
    M(2, 4, 1, 2, wkdC.body); M(1, 1, 1, 3, wkdC.body); M(0, -1, 2, 2, wkdC.bucket);
    R(x - 2, y - 3, 15, 2, "#6e4a2e"); R(x - 2, y - 3, 15, 1, "#946642");
  } else { M(2, 5, 1, 1, wkdC.body); M(1, 3, 1, 2, wkdC.body); M(0, 5, 2, 2, wkdC.bucket); M(0, 6, 1, 1, wkdC.teeth); }
}

// 7x6 head chip for the header and legends: the cab, roof and a stub of the arm.
function personChip(x, y, hc) {
  const H = wkdRoof(hc);
  R(x + 2, y, 4, 1, hc); R(x + 1, y + 1, 6, 1, H.brim);
  R(x + 2, y + 2, 4, 2, wkdC.body); R(x + 2, y + 2, 3, 2, wkdC.glass); px(x + 3, y + 2, wkdC.eye); px(x + 3, y + 3, wkdC.eye);
  R(x + 1, y + 4, 6, 1, wkdC.body); R(x + 1, y + 5, 6, 1, wkdC.track); px(x, y + 3, wkdC.body); px(x, y + 4, wkdC.bucket);
}

Object.assign(window, { personChip, drawPet, drawAsleep, drawMini, drawPetL, drawAsleepL, drawMiniL });
})();
