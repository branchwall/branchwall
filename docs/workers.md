# Workers: Peg, Bolt and Digby

The TV draws each AI session as a worker. There are three built-in designs, all original: Peg, Bolt and Digby ([Choosing one](#choosing-one)). Art packs can add more.

## Peg

Peg is the default worker for Claude Code and any other AI tool. Peg is drawn in `web/tv/workers-peg.js`.

![Peg's states at railway size (top) and pipes size (bottom)](shots/tv/workers-original-1-compare.png)

### Concept

Peg is a branchwall crew member, named after the setting-out pegs that mark where a pipe or track goes next. Peg is small and upright: a tall hard hat with a wide brim, a face in the brim's shadow with two bright eyes, slate overalls with one strip of reflective tape, work gloves and dark boots.

Only the helmet changes from person to person. Everything else is the same for everyone and kept neutral, so the helmet is the brightest and most saturated thing on the figure. The dark face sits right under the brim, which puts the helmet colour against the strongest contrast on the sprite. That keeps it readable across the room and when the screen is dimmed at night.

Peg does not copy any existing game sprite or mascot. The parts are generic site-worker gear: hard hat, overalls, hi-vis tape, gloves and boots.

### Palette

| Part | Hex | Notes |
|---|---|---|
| Helmet | person colour (`hc`) | dome; highlight `shade(hc, 0.5)`, ridge `shade(hc, 0.22)`, brim `shade(hc, -0.22)` |
| Overalls | `#97a4bb` | shade `#6c7891`, highlight `#b6c1d4` |
| Reflective tape | `#f4f8e0` | one row across the chest |
| Face (under the brim) | `#2e2739` | |
| Eyes | `#fff3cf` | shut eyes when asleep: `#8f98b8` |
| Gloves | `#ecd6a4` | marks where the hands are in every pose |
| Boots | `#2a2421` | toe highlight `#4a3f38` (rail size) |
| Crate (sitting) | `#7a5532` / `#9c7246` / `#4b331f` | |
| Tools | wood `#8a5a34`, steel `#a7b3c0` / `#e3eaf1` / `#6d7987` | |
| Flag | `#ff5a3d` / `#ff8a6a` | |
| Mug | `#f0f0f0`, tea `#6b3e20`, steam `#8f98ad` | |
| Sparks | `#ffd75a` / `#fff6c0` | |
| Z z | `#a9c4ff` fading to `#5d6c8f` | |

The palette uses no orange or salmon, apart from the copper pipe piece a pipes helper carries, which is the scene's own pipe colour.

### Sizes

Every design keeps to these boxes, so the renderers' call sites are the same for all of them.

| Function | Box | Feet / shadow | Reaches outside the box |
|---|---|---|---|
| `drawPet` (pipes) | 15×11 at (x, y) | feet row 10, shadow row 11 | hammer and wrench to x−6, flag to y−5, mug to x+16, Z z up and right |
| `drawMini` (pipes) | 9×7 | shadow row 7 | carried pipe 3 px past the leading side |
| `drawPetL` (rail) | 19×15 | feet row 14, shadow row 15 | hammer to x−7, flag to y−7, mug to x+23 |
| `drawMiniL` (rail) | 11×9 | shadow row 9 | sleeper from x−2 to x+12 at y−3 |

Body layout, pipes size: helmet rows 0–3 (dome 5/7/7 px wide, brim 11), face rows 4–5, overalls rows 6–8 (tape on row 7), legs row 9, boots row 10. Rail size: helmet rows 0–4 (brim 15 px), face 5–7, overalls 8–11 (tape on row 10), legs 12–13, boots 14.

### Poses

The animation runs on `t` (seconds), and `seed` offsets each worker so no two move in step. Every pose blinks briefly every few seconds.

| State | Pose | What it looks like |
|---|---|---|
| working | `hammer` | Lifts a hammer over the left shoulder and strikes forward, squatting a pixel. Sparks fly. |
| thinking | `think` | A glove at the chin while the eyes look up, then to the side. |
| waiting (pipes) | `wave` | Both arms overhead in turn, hopping. Reads as "over here!" |
| waiting (rail) | `flag` | Holds a red flag high and waves the other arm, hopping. The flag flutters. |
| your turn | `sit` | Sits on a crate with a mug of tea. Steam rises, and every 5.5 s Peg takes a sip with eyes shut. |
| asleep | `asleep` | Sits slumped with the helmet slid down and tipped to one side, eyes shut, dimmed to 78%. Breathing lifts the head a pixel, and Z z drift up and to the right. |
| odd jobs | `pat`, `wrench` | Pats a snowman, or turns a wrench on a rocket. |
| on the move | `walk` | Walks to new work (a new session, or one moved to another branch or repo) and back to the station when the session ends: 4 steps a cycle at 8 a second, the body bobbing up on the passing steps, one boot lifted, the arms swinging out on the strides, eyes to the right and a puff of dust behind. Faces right; `web/tv/motion.js` mirrors it for walking left. |
| sub-agent | `drawMini*` | A small Peg that walks with the legs alternating. On pipes it carries a pipe piece and looks the way it walks. On rail it carries a sleeper overhead. |

Seen at 1×, each pose has its own outline. The hammer sticks out to the upper left, or there are sparks at the lower left. The flag is a red block on a pole. Waving puts both arms above the brim. The mug is a white block on the right. Asleep is a low, wide lump with Z z.

## Choosing one

There are three designs, all drop-ins with the same six global functions and a person chip:

| Design | File | Default for |
|---|---|---|
| Bolt | `web/tv/workers-bolt.js` | OpenAI Codex |
| Digby | `web/tv/workers-digby.js` | GitHub Copilot |
| Peg | `web/tv/workers-peg.js` | Claude Code and any other AI tool |

An art pack can add more designs ([below](#art-packs)).

`web/tv/workers-loader.js` loads them all, and the server resolves each session's design (`docs/protocol.md`, "Worker sprites"). On the settings page:
- **Display → Workers** picks a design per AI tool, with a live preview of every action.
- **People** lets a person, or one of their tokens (one machine), override it. The most specific choice wins.

![Workers on the settings page](shots/settings/display-workers.png)
![A person's worker and a token's worker](shots/settings/people-worker.png)

### Preview

- The settings page shows every action of each design under Display → Workers.
- On the TV page, `/tv/?view=states&style=rail&workers=peg&t=2.1` shows the pose sheet. Use `workers=bolt` or `digby` for the others.

Renders in `docs/shots/tv/`:
- `workers-original-1-compare.png`: close-up of Peg in each state, railway size above, pipes size below
- `workers-original-2-rail-states.png`, `workers-original-3-pipes-states.png`: the pose sheets with Peg
- `rail-9-workers-original.png`: Peg in the railway office scene

## Bolt

Bolt is the default worker for OpenAI Codex sessions. It is drawn in `web/tv/workers-bolt.js`.

![Bolt's poses, both sizes](shots/tv/workers-bolt-5-poses.png)

### Concept

Bolt is a small, boxy site robot. It faces the viewer: a flat-topped hard hat in the person's colour with an amber beacon on top, a square putty-grey shell with a dark visor and two bar-shaped LED eyes, a yellow-and-black hazard belt, thin piston arms ending in steel claws, and a crawler base (a tread block each side of a low chassis) instead of legs.

At work it welds the joint with a rivet gun: the gun goes up, then forward onto the pipe or rail end, with sparks. While thinking, the LEDs look up and to the side and a claw scratches the hard hat, with the beacon ticking slowly. To wave someone over, both arms go up, the body bobs on its suspension and the beacon flashes. On "your turn" it parks with the beacon off and a mug of tea; every 5.5 s it lifts the mug to the visor and the LEDs turn to happy bars. Asleep, it powers down: the body sinks onto the treads, the hat slides forward and tips, the visor goes dark with dim eye bars, the arms hang to the ground and Z z rise. Helpers are small Bolts rolling on treads that alternate, with a blinking beacon.

### Palette

| Part | Hex | Notes |
|---|---|---|
| Hard hat | person colour (`hc`) | highlight `shade(hc, 0.5)`, brim `shade(hc, -0.25)` |
| Shell | `#c4bdae` | shade `#8f887a`, highlight `#e6e1d5` |
| Visor | `#1b2030` | |
| LED eyes | `#a6f0ff` | dim / blink / powered down `#4c5a72` |
| Arms, claws | `#77726a`, `#e9edf2` | the claws mark the hands, like Peg's gloves |
| Treads | `#2b2930`, ridges `#5a5661`, chassis `#4a4650` | |
| Hazard belt | `#f2b233` / `#2d2b33` | two-pixel stripes |
| Beacon | `#ff8c1a`, glint `#ffe1a8`, off `#5e4636` | |
| Rivet gun | `#6f7a88` / `#c6cfd9`, hot tip `#ffb15c` | |
| Mug, flag, sparks, Z z, wrench | as Peg | |

### Why it is distinct

- From Peg: Peg is a narrow figure with a dark face under a wide brim. Bolt is a light, square box with a bright visor, standing on a crawler base that is wider than its body, with a beacon on top. At 1× Bolt reads as a light block with a cyan stripe; Peg reads as a dark band under the helmet.
- From Digby: Bolt faces the viewer and is symmetric and upright. Digby is seen from the side, low and long, with an arm.
- From the CI robot on the handcar or patrol: that robot is a plain grey box with no hard hat. Bolt always wears the person's hard hat and has hazard stripes and treads.
- Bolt is not based on any existing robot mascot or game sprite. It does not use any company's logo, mark or brand colours.

## Digby

Digby is the default worker for GitHub Copilot sessions. It is drawn in `web/tv/workers-digby.js`.

![Digby's poses, both sizes](shots/tv/workers-digby-5-poses.png)

### Concept

Digby is a compact mini-excavator with a face. It is seen from the side, facing left towards the work, on crawler tracks. It has a graphite house with a counterweight and exhaust stack at the back, a cab whose window holds two eyes, a small mouth below it, a headlamp, and a roof in the person's colour. A two-part arm (boom and stick) ends in a bucket, and the arm does all the gesturing. It reaches out of the box to the left, where Peg's hammer goes.

At work the bucket rises, then strikes the pipe or rail end. Clods of dirt and a spark fly, the house jolts and the exhaust puffs. While thinking, the arm curls up so the bucket scratches the front of the roof, and the eyes look up and to the side. To wave someone over (pipes), the arm swings high, the house bounces and the headlamp flashes. On rail it holds a red flag in the bucket instead. On "your turn" it parks with the lamp off and a mug of tea in the bucket; every 5.5 s it lifts the mug to the cab with its eyes shut. Asleep, the engine is off: the house settles, the arm lies flat with the bucket on the ground, the window dims, the eyes shut and Z z rise. Helpers are small Digbys that face the way they drive. On pipes they carry a pipe piece in the bucket. On rail they carry a sleeper on the roof, steadied by the arm.

### Palette

| Part | Hex | Notes |
|---|---|---|
| Roof | person colour (`hc`) | highlight `shade(hc, 0.5)`, brim `shade(hc, -0.25)` |
| House | `#737a87` | shade `#4f5561`, highlight `#99a1af` |
| Boom, stick | `#8e96a4`, `#6a717e` | rail size adds a ram line `#c4ccd6` |
| Window | `#cfe5ee`, glint `#f4fbff`, asleep `#6f8290` | |
| Eyes, mouth | `#1a2030`, `#2a2f3a` | |
| Bucket | `#454a54` / `#69707c`, teeth `#d3d9e0` | |
| Tracks | `#26252b`, cleats `#4d4b55`, rollers `#8f949e`, slew ring `#33353c` | |
| Headlamp | `#fff1a8`, off `#57544a` | |
| Exhaust | stack `#26272c`, smoke `rgba(196,204,218,…)` fading | |
| Dirt | `#8a6a45` / `#b28c5c` | |
| Mug, flag, sparks, Z z, wrench | as Peg | |

The body is deliberately not construction yellow. A yellow digger would compete with jo's `#ffd447` hard hat, and the person colour has to stay the brightest thing on the sprite.

### Why it is distinct

- From Peg and Bolt: it is the only side-view design. Its outline is low and long (13–15 px of track) with an asymmetric arm sticking out to the left, so it reads as "a machine with an arm" even as a few pixels across the room. The others are upright figures facing the viewer.
- Its face is a light window in a dark body, the reverse of Peg's dark face and Bolt's dark visor.
- Digby is not based on any toy, game or brand mascot. It has no ears, goggles or pilot gear, and no company's logo or brand colours.

## All three side by side

![Peg, Bolt and Digby, same states, 4×](shots/tv/workers-all-compare.png)

Renders in `docs/shots/tv/` for Bolt and Digby (`<name>` = `bolt` or `digby`):
- `workers-<name>-1-rail-states.png`, `workers-<name>-2-pipes-states.png`: the pose sheets (`?view=states&workers=<name>`)
- `workers-<name>-3-rail-office.png`, `workers-<name>-4-pipes-office.png`: the sample office scene with every session drawn in that design
- `workers-<name>-5-poses.png`: every pose in both sizes at 5×, plus helpers and head chips
- `workers-all-compare.png`: the same six states for all three designs (rail size, 4×)

Both files follow Peg's rules. They have the same six global functions and footprints, and they set `window.personChip` (a 7×6 head) when they load. They use only `g`, `R`, `px` and `shade` from `common.js`, and all their private names sit inside an IIFE with a `wkb` or `wkd` prefix.

## Art packs

Workers can also come from an uploaded art pack instead of code: PNG sheets plus a `pack.json` (see [packs.md](packs.md)). A worker pack is loaded by `BWWorkers.loadPacks` and becomes one more design, named by its id, behind the same six functions. The person colour is applied by swapping exact key colours, so a pack can copy Peg's rule that only the helmet changes. The template pack (`examples/packs/peg-pixel/`, also the settings page's **Download template**) is Peg exported by `tools/export-pack/`, with the helmet painted in magenta keys for Peg's four helmet shades. Drawn from the pack, it is almost pixel-identical to Peg drawn by code: the differences are animation phase (frames are sampled at fixed rates), the hammer's sparks (the same pattern every swing), and the asleep pose, which the TV dims as a whole instead of dimming each shape.

![Peg from code (left) and from the template pack (right)](shots/tv/packs-1-pipes-compare.png)
