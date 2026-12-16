"use strict";
// Branchwall workers: "Peg", the original crew member.
// Sprite functions, same signatures and footprints:
//   drawPet(x, y, hc, pose, t, seed)  drawAsleep(x, y, hc, t, seed)  drawMini(x, y, hc, t, seed, carrying, dir)
//   drawPetL / drawAsleepL / drawMiniL  (railway size)
// Poses: hammer (working), think, wave or flag (waiting for approval), sit (your turn, with mug),
// pat, wrench (odd jobs), asleep, walk (on the way to new work: 4 steps a cycle, facing right;
// motion.js mirrors it for walking left).
// Relies on the page's globals: g (2D context), R(x, y, w, h, colour), px(x, y, colour), shade(hex, f).
// Everything private here starts with "wk".
//
// Pipes size: 15x11 box, feet on row 10, shadow on row 11.  Rail size: 19x15 box, feet row 14, shadow row 15.
// Helmet = person colour; the rest of Peg is the same for everyone so the helmet always stands out.

const wkC = {
  suit: "#97a4bb", suitLo: "#6c7891", suitHi: "#b6c1d4", // slate work overalls
  band: "#f4f8e0",                                       // reflective tape
  face: "#2e2739", eye: "#fff3cf",                       // shade under the brim, bright eyes
  glove: "#ecd6a4", boot: "#2a2421", bootHi: "#4a3f38",
  wood: "#8a5a34", steel: "#a7b3c0", steelHi: "#e3eaf1", steelLo: "#6d7987",
  mug: "#f0f0f0", tea: "#6b3e20", steam: "#8f98ad",
  flag: "#ff5a3d", flagHi: "#ff8a6a",
  crate: "#7a5532", crateHi: "#9c7246", crateLo: "#4b331f",
  spark: "#ffd75a", sparkHi: "#fff6c0",
  z: "#a9c4ff", zLo: "#5d6c8f", shut: "#8f98b8", shadow: "rgba(0,0,0,0.35)",
};
const wkShadeCache = new Map();
function wkHelmet(hc) {
  let p = wkShadeCache.get(hc);
  if (!p) { p = { c: hc, hi: shade(hc, 0.5), mid: shade(hc, 0.22), brim: shade(hc, -0.22) }; wkShadeCache.set(hc, p); }
  return p;
}
function wkHash(n) { const x = Math.sin(n * 127.1 + 311.7) * 43758.5453; return x - Math.floor(x); }
// A short blink every few seconds, desynced by seed.
function wkBlink(s) { return (s * 0.31 + 0.5) % 1 < 0.045; }
function wkShadow(x, y, w) { g.fillStyle = wkC.shadow; g.fillRect(x, y, w, 1); }

// ================================================================ pipes size (15x11)
function drawPet(x, y, hc, pose, t, seed) {
  if (pose === "asleep") return drawAsleep(x, y, hc, t, seed);
  const s = t + seed;
  let dy = 0, la = "side", ra = "side", eyes = wkBlink(s) ? "closed" : "open", tool = null, phase = 0, sit = false, step = -1;
  if (pose === "hammer") { phase = (s * 1.5) % 1; const down = phase > 0.55 && phase < 0.82; dy = down ? 1 : 0; la = down ? "fwd" : "raised"; tool = down ? "hDown" : "hUp"; }
  else if (pose === "walk") { step = Math.floor(s * 8) % 4; dy = step % 2 ? -1 : 0; la = ra = step % 2 ? "side" : "swing"; if (eyes === "open") eyes = "right"; }
  else if (pose === "wave") { const f = Math.floor(s * 3) % 2; la = f ? "up" : "raised"; ra = f ? "raised" : "up"; dy = f ? 0 : -1; }
  else if (pose === "flag") { const f = Math.floor(s * 3) % 2; la = "up"; ra = f ? "raised" : "side"; dy = f ? 0 : -1; tool = f ? "flagA" : "flagB"; }
  else if (pose === "think") { if (eyes === "open") eyes = Math.floor(s / 1.6) % 2 ? "right" : "up"; ra = "chin"; }
  else if (pose === "sit") { sit = true; dy = 1; ra = (s % 5.5) < 0.9 ? "sip" : "mug"; if (ra === "sip") eyes = "closed"; }
  else if (pose === "pat") { const f = Math.floor(s * 2.5) % 2; la = f ? "fwd" : "side"; dy = f ? 1 : 0; }
  else if (pose === "wrench") { phase = (s * 1.2) % 1; la = "fwd"; tool = phase < 0.5 ? "wA" : "wB"; }
  const H = wkHelmet(hc || "#9aa3b5");
  const r = (a, b, w, h, c) => R(x + a, y + b + dy, w, h, c);
  wkShadow(x + 3, y + 11, 9);
  // legs and boots
  if (sit) {
    R(x + 3, y + 8, 9, 3, wkC.crate); R(x + 3, y + 8, 9, 1, wkC.crateHi); R(x + 3, y + 10, 9, 1, wkC.crateLo);
    R(x + 4, y + 10, 3, 1, wkC.boot); R(x + 8, y + 10, 3, 1, wkC.boot);
  } else if (step >= 0) {
    // walking: stride, pass (body up, one boot lifted), stride, pass with the other boot
    if (step % 2 === 0) { R(x + 4, y + 9, 2, 1, wkC.suitLo); R(x + 9, y + 9, 2, 1, wkC.suitLo); R(x + 3, y + 10, 3, 1, wkC.boot); R(x + 9, y + 10, 3, 1, wkC.boot); px(x + 1, y + 10, wkC.steam); }
    else { const up = step === 1; R(x + 5, y + 8, 2, up ? 2 : 1, wkC.suitLo); R(x + 8, y + 8, 2, up ? 1 : 2, wkC.suitLo); R(x + 4, y + (up ? 10 : 9), 3, 1, wkC.boot); R(x + 8, y + (up ? 9 : 10), 3, 1, wkC.boot); }
  } else if (dy > 0) {
    R(x + 4, y + 10, 3, 1, wkC.boot); R(x + 8, y + 10, 3, 1, wkC.boot);
  } else {
    r(5, 9, 2, 1, wkC.suitLo); r(8, 9, 2, 1, wkC.suitLo);
    r(4, 10, 3, 1, wkC.boot); r(8, 10, 3, 1, wkC.boot);
  }
  // torso: overalls with reflective band
  r(4, 6, 7, 3, wkC.suit); r(4, 7, 7, 1, wkC.band); r(4, 8, 7, 1, wkC.suitLo); px(x + 4, y + 6 + dy, wkC.suitHi);
  // face in the brim's shade
  r(4, 4, 7, 2, wkC.face);
  if (eyes === "closed") { r(5, 5, 2, 1, wkC.eye); r(8, 5, 2, 1, wkC.eye); }
  else { const ex = eyes === "right" ? 1 : 0, ey = eyes === "up" ? -1 : 0; r(5 + ex, 5 + ey, 1, 1, wkC.eye); r(9 + ex, 5 + ey, 1, 1, wkC.eye); }
  // helmet: tall dome, ridge, wide brim
  r(5, 0, 5, 1, H.c); r(4, 1, 7, 2, H.c); r(6, 0, 2, 1, H.hi); px(x + 5, y + 1 + dy, H.hi); r(7, 1, 1, 2, H.mid);
  r(2, 3, 11, 1, H.brim);
  // arms (written for the left side, mirrored for the right)
  const arm = (left, mode) => {
    const P = (a, b, c) => px(left ? x + a : x + 14 - a, y + b + dy, c);
    if (mode === "side") { P(3, 6, wkC.suit); P(3, 7, wkC.suit); P(3, 8, wkC.glove); }
    else if (mode === "swing") { P(3, 6, wkC.suit); P(2, 7, wkC.suit); P(2, 8, wkC.glove); }
    else if (mode === "raised") { P(3, 6, wkC.suit); P(2, 5, wkC.suit); P(2, 4, wkC.glove); }
    else if (mode === "up") { P(3, 6, wkC.suit); P(2, 5, wkC.suit); P(1, 4, wkC.suit); P(1, 3, wkC.suit); P(1, 2, wkC.suit); P(1, 1, wkC.glove); P(0, 1, wkC.glove); }
    else if (mode === "fwd") { P(3, 6, wkC.suit); P(3, 7, wkC.suit); P(2, 7, wkC.suit); P(1, 7, wkC.glove); }
    else if (mode === "chin") { P(3, 7, wkC.suit); P(3, 6, wkC.suit); P(4, 5, wkC.glove); }
    else if (mode === "mug") {
      P(3, 7, wkC.suit); P(2, 7, wkC.glove);
      r(13, 5, 3, 3, wkC.mug); r(13, 5, 3, 1, wkC.tea); px(x + 16, y + 6 + dy, wkC.mug);
      const p = (s * 0.8) % 1; px(x + 14 + Math.round(Math.sin(p * 6)), y + 3 + dy - Math.round(p * 3), wkC.steam);
    }
    else if (mode === "sip") { P(3, 7, wkC.suit); P(3, 6, wkC.glove); r(9, 4, 3, 3, wkC.mug); r(9, 4, 3, 1, wkC.tea); }
  };
  arm(true, la); arm(false, ra);
  // tools in the left hand
  if (tool === "hUp") { r(1, 3, 1, 1, wkC.wood); r(0, 2, 1, 1, wkC.wood); r(-3, 0, 3, 2, wkC.steel); r(-3, 0, 3, 1, wkC.steelHi); }
  else if (tool === "hDown") {
    r(-2, 7, 3, 1, wkC.wood); r(-4, 5, 2, 4, wkC.steel); r(-4, 5, 1, 4, wkC.steelHi);
    const n = Math.floor(s * 1.5);
    for (let k = 0; k < 4; k++) { const a = wkHash(n * 7 + k) * Math.PI - Math.PI, d = 2 + (phase - 0.55) * 12 + wkHash(n + k) * 2; px(x - 5 + Math.cos(a) * d, y + 9 + Math.sin(a) * d, k % 2 ? wkC.spark : wkC.sparkHi); }
  }
  else if (tool === "wA" || tool === "wB") {
    R(x - 2, y + 7, 3, 1, wkC.steel);
    if (tool === "wA") { R(x - 4, y + 6, 2, 1, wkC.steel); R(x - 4, y + 8, 2, 1, wkC.steel); px(x - 3, y + 7, wkC.steelLo); }
    else { R(x - 4, y + 5, 1, 2, wkC.steel); R(x - 4, y + 8, 1, 2, wkC.steel); px(x - 3, y + 7, wkC.steelLo); }
  }
  else if (tool === "flagA" || tool === "flagB") {
    r(1, -5, 1, 9, wkC.wood); const fy = tool === "flagB" ? 1 : 0;
    r(-4, -5 + fy, 5, 3, wkC.flag); r(-4, -5 + fy, 5, 1, wkC.flagHi);
    px(x + 1, y + 2 + dy, wkC.glove);
  }
}

// Asleep: sat on the ground, helmet tipped down over the eyes, dimmed. Z z drift up to the right.
// Asleep: sat on the ground, slumped, helmet slid down and tipped to one side, eyes shut. Dimmed.
// Breathing lifts the head a pixel. Z z drift up to the right.
function drawAsleep(x, y, hc, t, seed) {
  const s = t + seed, br = Math.floor(s * 0.7) % 2, H = wkHelmet(hc || "#9aa3b5"), hx = x + 1, hy = y + 2 - br;
  g.save(); g.globalAlpha = 0.78;
  wkShadow(x + 2, y + 11, 11);
  R(x + 3, y + 10, 4, 1, wkC.boot); R(x + 8, y + 10, 4, 1, wkC.boot);
  R(x + 4, y + 7, 7, 3, wkC.suit); R(x + 4, y + 8, 7, 1, wkC.band); R(x + 4, y + 9, 7, 1, wkC.suitLo);
  px(x + 3, y + 8, wkC.suit); px(x + 11, y + 8, wkC.suit); px(x + 3, y + 9, wkC.glove); px(x + 11, y + 9, wkC.glove);
  R(hx + 4, hy + 4, 7, 1 + br, wkC.face); R(hx + 5, y + 6, 2, 1, wkC.shut); R(hx + 8, y + 6, 2, 1, wkC.shut);
  R(hx + 5, hy, 5, 1, H.c); R(hx + 4, hy + 1, 7, 2, H.c); R(hx + 6, hy, 2, 1, H.hi); R(hx + 7, hy + 1, 1, 2, H.mid);
  R(hx + 2, hy + 3, 11, 1, H.brim);
  g.restore();
  wkZz(x + 13, y + 1, t, seed, false);
}
function wkZz(x0, y0, t, seed, big) {
  for (let k = 0; k < 2; k++) {
    const p = (t * 0.35 + k * 0.5 + seed) % 1, zx = Math.round(x0 + p * (big ? 6 : 5)), zy = Math.round(y0 - p * (big ? 12 : 10)), c = p < 0.7 ? wkC.z : wkC.zLo;
    const w = big ? (k ? 4 : 6) : (k ? 4 : 5);
    R(zx, zy, w, 1, c); for (let i = 1; i < w - 1; i++) px(zx + w - 1 - i, zy + i, c); R(zx, zy + w - 1, w, 1, c);
  }
}

// Sub-agent helper: a smaller Peg, 9x7, carrying a pipe piece in front.
function drawMini(x, y, hc, t, seed, carrying, dir) {
  const f = Math.floor((t + seed) * 6) % 2, H = wkHelmet(hc || "#9aa3b5");
  wkShadow(x + 1, y + 7, 7);
  if (f) { R(x + 2, y + 5, 2, 1, wkC.suitLo); R(x + 5, y + 5, 2, 1, wkC.suitLo); R(x + 1, y + 6, 3, 1, wkC.boot); R(x + 5, y + 6, 3, 1, wkC.boot); }
  else { R(x + 3, y + 5, 3, 1, wkC.suitLo); R(x + 2, y + 6, 2, 1, wkC.boot); R(x + 5, y + 6, 2, 1, wkC.boot); }
  R(x + 2, y + 3, 5, 2, wkC.suit); R(x + 2, y + 4, 5, 1, wkC.band);
  R(x + 2, y + 2, 5, 1, wkC.face);
  const ex = dir > 0 ? 1 : 0; px(x + 3 + ex, y + 2, wkC.eye); px(x + 5 + ex, y + 2, wkC.eye);
  R(x + 2, y, 5, 1, H.c); px(x + 3, y, H.hi); R(x + 1, y + 1, 7, 1, H.c); px(x + 1, y + 1, H.brim); px(x + 7, y + 1, H.brim);
  if (carrying) {
    const bx = dir > 0 ? x + 5 : x - 3, gx = dir > 0 ? x + 6 : x + 2;
    R(bx, y + 3, 7, 2, "#d4824f"); R(bx, y + 3, 7, 1, "#f6b98e"); px(bx, y + 4, "#5a2c18"); px(bx + 6, y + 4, "#5a2c18");
    px(gx, y + 4, wkC.glove);
  } else { px(x + 1, y + 4, wkC.glove); px(x + 7, y + 4, wkC.glove); }
}

// ================================================================ rail size (19x15)
function drawPetL(x, y, hc, pose, t, seed) {
  if (pose === "asleep") return drawAsleepL(x, y, hc, t, seed);
  const s = t + seed;
  let dy = 0, la = "side", ra = "side", eyes = wkBlink(s) ? "closed" : "open", tool = null, phase = 0, sit = false, step = -1;
  if (pose === "hammer") { phase = (s * 1.5) % 1; const down = phase > 0.55 && phase < 0.82; dy = down ? 1 : 0; la = down ? "fwd" : "raised"; tool = down ? "hDown" : "hUp"; }
  else if (pose === "walk") { step = Math.floor(s * 8) % 4; dy = step % 2 ? -1 : 0; la = ra = step % 2 ? "side" : "swing"; if (eyes === "open") eyes = "right"; }
  else if (pose === "flag") { const f = Math.floor(s * 3) % 2; la = "up"; ra = f ? "raised" : "side"; dy = f ? 0 : -1; tool = f ? "flagA" : "flagB"; }
  else if (pose === "wave") { const f = Math.floor(s * 3) % 2; la = f ? "up" : "raised"; ra = f ? "raised" : "up"; dy = f ? 0 : -1; }
  else if (pose === "think") { if (eyes === "open") eyes = Math.floor(s / 1.6) % 2 ? "right" : "up"; ra = "chin"; }
  else if (pose === "sit") { sit = true; dy = 2; ra = (s % 5.5) < 0.9 ? "sip" : "mug"; if (ra === "sip") eyes = "closed"; }
  else if (pose === "pat") { const f = Math.floor(s * 2.5) % 2; la = f ? "fwd" : "side"; dy = f ? 1 : 0; }
  else if (pose === "wrench") { phase = (s * 1.2) % 1; la = "fwd"; tool = phase < 0.5 ? "wA" : "wB"; }
  const H = wkHelmet(hc || "#9aa3b5");
  const r = (a, b, w, h, c) => R(x + a, y + b + dy, w, h, c);
  wkShadow(x + 2, y + 15, 15);
  if (sit) {
    R(x + 3, y + 11, 13, 4, wkC.crate); R(x + 3, y + 11, 13, 1, wkC.crateHi); R(x + 3, y + 14, 13, 1, wkC.crateLo); R(x + 9, y + 12, 1, 2, wkC.crateLo);
    R(x + 5, y + 14, 4, 1, wkC.boot); R(x + 10, y + 14, 4, 1, wkC.boot); R(x + 5, y + 14, 1, 1, wkC.bootHi); R(x + 13, y + 14, 1, 1, wkC.bootHi);
  } else if (step >= 0) {
    // walking: stride, pass (body up, one boot lifted), stride, pass with the other boot
    if (step % 2 === 0) {
      R(x + 5, y + 12, 2, 2, wkC.suitLo); R(x + 12, y + 12, 2, 2, wkC.suitLo);
      R(x + 3, y + 14, 4, 1, wkC.boot); R(x + 12, y + 14, 4, 1, wkC.boot); px(x + 15, y + 14, wkC.bootHi);
      px(x + 1, y + 14, wkC.steam); px(x, y + 13, wkC.steam);
    } else {
      const up = step === 1;
      R(x + 7, y + 11, 2, up ? 3 : 2, wkC.suitLo); R(x + 11, y + 11, 2, up ? 2 : 3, wkC.suitLo);
      R(x + 6, y + (up ? 14 : 13), 4, 1, wkC.boot); R(x + 11, y + (up ? 13 : 14), 4, 1, wkC.boot); px(x + 14, y + (up ? 13 : 14), wkC.bootHi);
    }
  } else if (dy > 0) {
    R(x + 6, y + 13, 2, 1, wkC.suitLo); R(x + 11, y + 13, 2, 1, wkC.suitLo);
    R(x + 5, y + 14, 4, 1, wkC.boot); R(x + 10, y + 14, 4, 1, wkC.boot);
  } else {
    r(6, 12, 2, 2, wkC.suitLo); r(11, 12, 2, 2, wkC.suitLo);
    r(5, 14, 4, 1, wkC.boot); r(10, 14, 4, 1, wkC.boot); px(x + 5, y + 14 + dy, wkC.bootHi); px(x + 13, y + 14 + dy, wkC.bootHi);
  }
  r(5, 8, 9, 4, wkC.suit); r(5, 10, 9, 1, wkC.band); r(5, 11, 9, 1, wkC.suitLo); r(5, 8, 1, 2, wkC.suitHi);
  r(5, 5, 9, 3, wkC.face);
  if (eyes === "closed") { r(6, 7, 3, 1, wkC.eye); r(10, 7, 3, 1, wkC.eye); }
  else { const ex = eyes === "right" ? 1 : 0, ey = eyes === "up" ? -1 : 0; r(7 + ex, 6 + ey, 1, 2, wkC.eye); r(11 + ex, 6 + ey, 1, 2, wkC.eye); }
  r(7, 0, 5, 1, H.c); r(6, 1, 7, 1, H.c); r(5, 2, 9, 2, H.c);
  r(8, 0, 2, 1, H.hi); r(7, 1, 1, 1, H.hi); r(6, 2, 1, 1, H.hi); r(9, 1, 1, 3, H.mid);
  r(2, 4, 15, 1, H.brim);
  const arm = (left, mode) => {
    const B = (a, b, w, h, c) => R(left ? x + a : x + 19 - a - w, y + b + dy, w, h, c);
    if (mode === "side") { B(3, 8, 2, 3, wkC.suit); B(3, 11, 2, 1, wkC.glove); }
    else if (mode === "swing") { B(3, 8, 2, 2, wkC.suit); B(2, 10, 2, 1, wkC.suit); B(1, 11, 2, 1, wkC.glove); }
    else if (mode === "raised") { B(3, 8, 2, 1, wkC.suit); B(2, 6, 2, 2, wkC.suit); B(2, 5, 2, 1, wkC.glove); }
    else if (mode === "up") { B(3, 8, 2, 1, wkC.suit); B(2, 6, 2, 2, wkC.suit); B(0, 3, 2, 3, wkC.suit); B(1, 5, 1, 1, wkC.suit); B(0, 2, 2, 1, wkC.glove); }
    else if (mode === "fwd") { B(3, 8, 2, 2, wkC.suit); B(1, 9, 2, 2, wkC.suit); B(0, 9, 1, 2, wkC.glove); }
    else if (mode === "chin") { B(3, 8, 2, 3, wkC.suit); B(5, 7, 2, 1, wkC.glove); B(4, 7, 1, 1, wkC.suit); }
    else if (mode === "mug") {
      B(3, 8, 2, 2, wkC.suit); B(1, 9, 2, 2, wkC.glove);
      r(18, 6, 4, 5, wkC.mug); r(18, 6, 4, 1, wkC.tea); px(x + 22, y + 7 + dy, wkC.mug); px(x + 23, y + 8 + dy, wkC.mug); px(x + 22, y + 9 + dy, wkC.mug);
      const p = (s * 0.8) % 1; px(x + 19 + Math.round(Math.sin(p * 6)), y + 4 + dy - Math.round(p * 4), wkC.steam);
    }
    else if (mode === "sip") { B(3, 8, 2, 2, wkC.suit); B(4, 7, 2, 1, wkC.glove); r(11, 5, 4, 4, wkC.mug); r(11, 5, 4, 1, wkC.tea); }
  };
  arm(true, la); arm(false, ra);
  if (tool === "hUp") { r(1, 4, 1, 1, wkC.wood); r(0, 3, 1, 1, wkC.wood); r(-1, 2, 1, 1, wkC.wood); r(-5, -1, 4, 3, wkC.steel); r(-5, -1, 4, 1, wkC.steelHi); }
  else if (tool === "hDown") {
    r(-4, 9, 4, 1, wkC.wood); r(-7, 7, 3, 5, wkC.steel); r(-7, 7, 1, 5, wkC.steelHi);
    const n = Math.floor(s * 1.5);
    for (let k = 0; k < 5; k++) { const a = wkHash(n * 7 + k) * Math.PI - Math.PI, d = 2 + (phase - 0.55) * 14 + wkHash(n + k) * 2; px(x - 7 + Math.cos(a) * d, y + 13 + Math.sin(a) * d, k % 2 ? wkC.spark : wkC.sparkHi); }
  }
  else if (tool === "wA" || tool === "wB") {
    R(x - 4, y + 9, 4, 1, wkC.steel);
    if (tool === "wA") { R(x - 6, y + 8, 2, 1, wkC.steel); R(x - 6, y + 10, 2, 1, wkC.steel); px(x - 5, y + 9, wkC.steelLo); }
    else { R(x - 6, y + 7, 1, 2, wkC.steel); R(x - 6, y + 10, 1, 2, wkC.steel); px(x - 5, y + 9, wkC.steelLo); }
  }
  else if (tool === "flagA" || tool === "flagB") {
    r(0, -7, 1, 10, wkC.wood); const fy = tool === "flagB" ? 1 : 0;
    r(-6, -7 + fy, 6, 4, wkC.flag); r(-6, -7 + fy, 6, 1, wkC.flagHi);
    r(0, 2, 2, 1, wkC.glove);
  }
}

function drawAsleepL(x, y, hc, t, seed) {
  const s = t + seed, br = Math.floor(s * 0.7) % 2, H = wkHelmet(hc || "#9aa3b5"), hx = x + 1, hy = y + 3 - br;
  g.save(); g.globalAlpha = 0.78;
  wkShadow(x + 1, y + 15, 17);
  R(x + 3, y + 14, 5, 1, wkC.boot); R(x + 11, y + 14, 5, 1, wkC.boot);
  R(x + 5, y + 10, 9, 4, wkC.suit); R(x + 5, y + 12, 9, 1, wkC.band); R(x + 5, y + 13, 9, 1, wkC.suitLo);
  R(x + 3, y + 11, 2, 2, wkC.suit); R(x + 14, y + 11, 2, 2, wkC.suit); R(x + 3, y + 13, 2, 1, wkC.glove); R(x + 14, y + 13, 2, 1, wkC.glove);
  R(hx + 5, hy + 5, 9, 2 + br, wkC.face); R(hx + 6, y + 9, 3, 1, wkC.shut); R(hx + 10, y + 9, 3, 1, wkC.shut);
  R(hx + 7, hy, 5, 1, H.c); R(hx + 6, hy + 1, 7, 1, H.c); R(hx + 5, hy + 2, 9, 2, H.c); R(hx + 8, hy, 2, 1, H.hi); R(hx + 7, hy + 1, 1, 1, H.hi); R(hx + 9, hy + 1, 1, 3, H.mid);
  R(hx + 2, hy + 4, 15, 1, H.brim);
  g.restore();
  wkZz(x + 17, y, t, seed, true);
}

// Sub-agent helper, rail size: 11x9, carrying a sleeper over its head.
function drawMiniL(x, y, hc, t, seed, carrying, dir) {
  const f = Math.floor((t + seed) * 6) % 2, H = wkHelmet(hc || "#9aa3b5");
  wkShadow(x + 1, y + 9, 9);
  if (f) { R(x + 2, y + 7, 2, 1, wkC.suitLo); R(x + 7, y + 7, 2, 1, wkC.suitLo); R(x + 1, y + 8, 3, 1, wkC.boot); R(x + 7, y + 8, 3, 1, wkC.boot); }
  else { R(x + 3, y + 7, 2, 1, wkC.suitLo); R(x + 6, y + 7, 2, 1, wkC.suitLo); R(x + 3, y + 8, 2, 1, wkC.boot); R(x + 6, y + 8, 2, 1, wkC.boot); }
  R(x + 2, y + 5, 7, 2, wkC.suit); R(x + 2, y + 6, 7, 1, wkC.band);
  R(x + 2, y + 3, 7, 2, wkC.face);
  const ex = dir > 0 ? 1 : 0; R(x + 3 + ex, y + 3, 1, 2, wkC.eye); R(x + 6 + ex, y + 3, 1, 2, wkC.eye);
  R(x + 3, y, 5, 1, H.c); R(x + 2, y + 1, 7, 1, H.c); px(x + 4, y, H.hi); px(x + 3, y + 1, H.hi); R(x + 1, y + 2, 9, 1, H.brim);
  if (carrying) { R(x, y - 1, 1, 6, wkC.suit); R(x + 10, y - 1, 1, 6, wkC.suit); px(x, y - 1, wkC.glove); px(x + 10, y - 1, wkC.glove); R(x - 2, y - 3, 15, 2, "#6e4a2e"); R(x - 2, y - 3, 15, 1, "#946642"); }
  else { R(x + 1, y + 5, 1, 1, wkC.suit); R(x + 9, y + 5, 1, 1, wkC.suit); px(x + 1, y + 6, wkC.glove); px(x + 9, y + 6, wkC.glove); }
}

// Optional: a 7x7 person chip for legends and the header (replaces the BODY-coloured chip).
function wkPersonChip(x, y, hc) {
  const H = wkHelmet(hc);
  R(x + 2, y, 3, 1, hc); R(x + 1, y + 1, 5, 1, hc); R(x, y + 2, 7, 1, H.brim);
  R(x + 1, y + 3, 5, 1, wkC.face); px(x + 2, y + 3, wkC.eye); px(x + 4, y + 3, wkC.eye);
  R(x + 1, y + 4, 5, 2, wkC.suit); R(x + 1, y + 5, 5, 1, wkC.band);
}
