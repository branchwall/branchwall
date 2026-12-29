# Art packs

An art pack lets you change how the TV looks without touching code. You draw
PNG images in any pixel editor (Aseprite, Piskel, LibreSprite, Photoshop), list
them in a `pack.json`, zip the folder and upload it on the settings page
(**Packs** page). A pack can hold:

- **a worker**: a character that is chosen like the built-in ones (Peg,
  Bolt, Digby), per AI tool, per person or per machine, and
- **a scene**: replacement buildings, odd-job props and backgrounds for
  Branch Line and/or Pipeworks, chosen on Display → Scene. Ledger, the
  default style, has no scenery and ignores scene packs: pick Branch Line or
  Pipeworks there to use one.

Track, pipes, labels and text are still drawn by Branchwall, so a pack can't
break the layout.

The quickest start is the template: **Packs → Download template** (or
`examples/packs/peg-pixel/` in this repo). It is the built-in Peg worker and
the built-in scenery, exported to PNG, with a `pack.json` that already lists
everything. Change the pictures, change `id` and `name`, zip, upload.

## The folder

```
my-pack/
  pack.json
  workers-pipes.png
  workers-rail.png
  chip.png
  scene-rail.png        (any file names; pack.json says which is which)
```

Zip the folder itself or its contents; both work, but no other folders. Only
`pack.json`, `.png` files and an optional `README.md`, `README.txt` or
`LICENSE*` are allowed. File names may use letters, digits, `.`, `_` and `-`
(no spaces), up to 64 characters. Files that zip tools and file managers add on
their own (`__MACOSX/`, `.DS_Store`, `Thumbs.db`) are ignored.

Limits: zip at most 8 MiB and 64 files; each PNG at most 2048×2048 and 4 MiB,
and all PNGs together at most 16 million pixels; `pack.json`, `README` and
`LICENSE` files at most 64 KiB each; all files of a pack together at most
24 MiB unpacked; at most 32 packs on one server. Uploading
a pack with an `id` that already exists replaces it (the page asks first).

## pack.json

```json
{
  "format": 1,
  "id": "lumberjack",
  "name": "Lumberjack",
  "author": "Sam",
  "description": "A crew member in a plaid shirt.",
  "recolor": [
    { "key": "#ff00ff", "shade": 0 },
    { "key": "#ff80ff", "shade": 0.5 },
    { "key": "#c700c7", "shade": -0.22 }
  ],
  "workers": { "pipes": { ... }, "rail": { ... }, "chip": { ... } },
  "scene":   { "pipes": { ... }, "rail": { ... }, "lines": { ... } },
  "directions": ["right"]
}
```

| Field | |
|---|---|
| `format` | always `1` |
| `id` | 2–32 characters, `a-z`, `0-9` and `-`, starting with a letter. Not a built-in name (`peg`, `bolt`, `digby`). It names the worker in settings and in the API. |
| `name` | shown in settings, up to 40 characters |
| `author`, `description` | optional, up to 80 and 200 characters |
| `recolor` | optional; see below |
| `workers`, `scene` | at least one of them |
| `directions` | optional: which ways the pack's lines may run, `right`, `up`, `down`, `left` (1–4, no repeats). The first is the default. Any direction but `right` needs the pack's own lines (`scene.lines`, see [Lines](#lines-the-scene-engine)). Without it a pack is right only, as before. |

### Person colour (`recolor`)

Each person has a colour (their helmet on the built-in workers). Paint the
parts that should take that colour in **key colours**: exact RGB values you use
nowhere else in the pack. For each key, `shade` says how light or dark the
replacement is: `0` is the person's colour, `0.5` is halfway to white, `-0.22`
is 22% darker. Up to 8 keys. Every pixel that exactly matches a key (alpha is
kept) is replaced when the pack is drawn for a person; nothing else changes.
(A part-transparent key pixel may be up to 2 steps off per channel, as browsers
round them.) The template uses magenta keys because nothing else is magenta:
`#ff00ff`, `#ff80ff`, `#ff38ff` and `#c700c7` are Peg's helmet, highlight,
ridge and brim (`shade` 0, 0.5, 0.22, −0.22). The TV recolours each sheet once
per person colour and keeps the result, so recolouring costs nothing per frame.

### Animations

An animation is a row of equal-sized frames somewhere in a PNG:

```json
"hammer": { "sheet": "workers-pipes.png", "at": [0, 0], "cell": [15, 12], "frames": 8, "fps": 12, "origin": [0, 0] }
```

| Field | |
|---|---|
| `sheet` | PNG file in the pack |
| `at` | top-left pixel of the first frame in the sheet |
| `cell` | frame width and height, 1–512 each |
| `frames` | how many frames, left to right from `at`, 1–64 (default 1) |
| `fps` | frames per second, 0.5–30 (default 6) |
| `origin` | the pixel in the frame that lands on the drawing point, each between −256 and 256 (default `[0, 0]`) |

`at`, `cell` and `origin` are whole pixels. Every frame must lie inside the
sheet; the upload is refused otherwise, with a message such as
`workers.pipes.hammer: frame 3 runs past the right edge of workers-pipes.png (64 px wide)`.

Frames play in a loop: the TV shows frame `floor((t + seed) × fps) mod frames`,
where `t` is the time in seconds. Each worker (and each lane's station) has its
own `seed`, so a crew doesn't move in step. Leave transparent pixels
transparent; draw the shadow into the frames if you want one. Frames are drawn
pixel for pixel, never smoothed.

### Workers

`workers.pipes` (the small Pipeworks size) and `workers.rail` (the larger
Branch Line size) each map pose names to animations. The drawing point and the
box the built-in workers fit in:

| | pet poses | `walk` / `carry` |
|---|---|---|
| `pipes` | 15×12 box, feet on row 10, shadow row 11 | 9×8 box; the drawing point is the box's top-left |
| `rail` | 19×16 box, feet on row 14, shadow row 15 | 11×10 box |

For pet poses the drawing point is the box's top-left. Art can be larger than
the box (a raised hammer, a flag); set `origin` so the feet stay on the right
row.

`walk` and `carry` face right. For a helper walking left, the frame is
mirrored inside the box (9 or 11 px wide from the drawing point), so the helper
stays in the same place; draw it inside the box, or let a carried piece stick
out ahead on the right.

`stroll` is the worker itself walking, at pet size: out of the station to a
new session's branch, from one branch or repo to another, and back to the
station when the session ends. It faces right too, and for walking left it is
mirrored inside the pet box (15 or 19 px wide). (It is not called `walk`
because `walk` already names the helper's animation, and packs made before
`stroll` existed keep working unchanged.) A walk takes at most 4 seconds (6
along a longer route between repos), so a short loop of 2 to 4 steps is
plenty.

`asleep` is drawn at 78% opacity, as the built-in workers are, so draw it
opaque.

The template's cells and origins (each cell is the box, grown to take in
everything the pose draws over its loop):

| Pose | `pipes` cell, origin | `rail` cell, origin | frames × fps |
|---|---|---|---|
| `hammer` | 25×12, [10, 0] | 32×17, [13, 1] | 8 × 12 |
| `think` | 15×12, [0, 0] | 19×16, [0, 0] | 16 × 5 |
| `flag` | 19×18, [4, 6] | 25×24, [6, 8] | 4 × 6 |
| `wave` | 15×13, [0, 1] | 19×17, [0, 1] | 4 × 6 |
| `sit` | 17×12, [0, 0] | 24×16, [0, 0] | 30 × 6 |
| `asleep` | 23×21, [0, 9] | 29×28, [0, 12] | 20 × 7 |
| `pat` | 15×12, [0, 0] | 19×16, [0, 0] | 4 × 5 |
| `wrench` | 19×12, [4, 0] | 25×16, [6, 0] | 10 × 12 |
| `walk` | 9×8, [0, 0] | 11×10, [0, 0] | 2 × 6 |
| `carry` | 12×8, [0, 0] | 15×13, [2, 3] | 2 × 6 |
| `stroll` | 15×13, [0, 1] | 19×17, [0, 1] | 4 × 8 |

| Pose | When |
|---|---|
| `hammer` | working (required) |
| `think` | thinking |
| `flag` | waiting for approval in Branch Line |
| `wave` | waiting for approval in Pipeworks |
| `sit` | your turn |
| `asleep` | asleep |
| `pat`, `wrench` | odd jobs (snowman, rocket) |
| `walk` | a helper (sub-agent) walking, facing right; flipped for left |
| `carry` | a helper carrying something, facing right |
| `stroll` | the worker walking to new work or back to the station, facing right; flipped for left |

A missing pose falls back: `flag`↔`wave`, `pat`/`wrench` → `hammer`,
`asleep` → `sit` (still dimmed), `carry` → `walk`, `stroll` → `hammer`
(hopping a pixel up and down as it slides along), anything else → `hammer`.
If `rail` is missing (or has none of a pose's fallbacks), the `pipes` frames
are used at the same size, standing on the same feet row and centred in the
rail box: 2 px right and 4 px down for pet poses, 1 px right and 2 px down for
`walk`/`carry`. Without `walk`, helpers are not drawn. A pose with nothing to
fall back on (no `hammer`) is not drawn.

`workers.chip` is the 7×7 person chip in the TV header and legends:
`{ "sheet": "chip.png", "at": [0, 0] }` (`cell` defaults to `[7, 7]` here).
Without it, a coloured square is used.

### Scene

`scene.rail` and `scene.pipes` each map prop names to animations (usually a
single frame). Anything left out keeps the built-in drawing. Each prop has an
anchor point on the TV, and the prop's `origin` lands on it. Coordinates are
in the style's own pixels (Pipeworks 640×360, Branch Line 960×540); "lane top"
is the top of a repo's lane below any extra branch rows.

| Style | Prop | Built-in size | Anchor | Template cell, origin |
|---|---|---|---|---|
| `pipes` | `station` | 34×33 (pump house, roof, chimney); 34×48 with the smoke | (4, lane top + 57): the wall's bottom-left pixel, just above the floor line | 34×48, [2, 47], 20 frames × 7 fps (smoke) |
| `pipes` | `snowman` | 23×31 | the slot's left edge, on the row just above the snow (y = 333); slots at x = 410, 486, 562 | 23×31, [0, 30] |
| `pipes` | `birdhouse` | 20×19 | as `snowman` | 20×19, [0, 18] |
| `pipes` | `rocket` | 21×23 | as `snowman` | 21×23, [0, 22] |
| `pipes` | `ground` | the wall, 640×58 per lane (more in taller lanes) | tiled, see below | 192×58 |
| `pipes` | `edge` | the floor strip, 640×8 at each lane's bottom | tiled, see below | 192×8 |
| `rail` | `station` | 102×42 (station building with roof and base line) | (10, lane top + 76): the left end of the wall on the base line, the building's bottom row | 102×42, [3, 41] |
| `rail` | `snowman` | 33×48 | the slot's left edge, on the row just above the snow (y = 505); slots at x = 612, 726, 840 | 33×48, [0, 46] |
| `rail` | `birdhouse` | 34×33 | as `snowman` | 34×33, [0, 32] |
| `rail` | `rocket` | 30×36 | as `snowman` | 30×36, [0, 35] |
| `rail` | `ground` | the grass, 960×93 per lane (more in taller lanes) | tiled, see below | 96×93 |
| `rail` | `edge` | the fence strip, 960×7 at each lane's bottom | tiled, see below | 96×7 |

Props: `station` (the building at the left of each repo), `snowman`,
`birdhouse`, `rocket` (odd jobs), `ground` (a tile repeated over each
repo's lane, behind everything: Branch Line grass or Pipeworks wall) and
`edge` (a strip along the bottom of each lane: the fence or the floor).

- **Odd jobs.** The worker stands to the right of the prop (Pipeworks: 23,
  25 or 27 px right of the slot's left edge; Branch Line: 44 px), so keep the
  prop on the left of its slot. The rocket's exhaust puffs are still drawn by
  Branchwall while its worker is awake.
- **`ground`** is repeated across and up each lane's whole rectangle (the
  full width, 66 or 100 px tall plus 14 or 26 px per extra branch row), with
  the tile's bottom row on the lane's bottom row and the first tile at the left
  edge; `origin` is ignored. Lanes grow taller when they show more branches,
  so make it repeat cleanly upwards too: put anything that belongs only at
  the bottom (a fence, a floor) in `edge` instead. One tile serves every lane,
  so the built-in alternating lane shades are gone.
- **`edge`** is repeated across the bottom of each lane, its bottom row on
  the lane's bottom row, drawn over `ground` (or over the built-in background
  if the pack has no `ground`). Only its first frame is used.
- **`weather`** is not a picture: `"weather": "snow"` next to the props (in
  `scene.pipes` or `scene.rail`) turns snow on while the pack is the scene
  (unless Display → Snow is Off; On snows with any scene). Flakes fall from
  the top of each lane and the odd-jobs yard and settle on anything the
  static scene draws over its background (`ground` and the built-in walls and
  grass are background), and on each lane's floor. Snow is drawn in front of
  the workers but they don't catch it. `snow` is the only value so far. A
  style may have `weather` and no props at all.
- **Animated props** (more than one frame) are drawn every frame on top of the
  scene; one-frame props are drawn once, under everything else. A station's
  frames start 0.6 s apart from lane to lane, odd jobs 1.1 s apart.
- **Station door.** Workers walk out of the station's door to new work and
  back into it when a session ends. A pack `station` may say where its door
  is with `"door": [x, y]`, next to `sheet`, `at` and the rest: the point the
  worker's feet stand on in the middle of the doorway, in pixels from the
  prop's `origin` (so from the anchor on the TV), each between −512 and 512.
  Only `station` takes `door`. Without it, the built-in door is used:
  `[17, 0]` in Pipeworks and `[48, -1]` in Branch Line (in the template's
  frames, pixel (19, 47) and (51, 40)). From the door a worker steps straight
  up or down to the main line and walks along it, so a door anywhere in the
  building works.
- With a pack `station`, the built-in chimney smoke (Pipeworks) and the lit
  windows in the evening are not drawn: put smoke in your frames, as the
  template does.

### Lines: the scene engine

With `scene.lines` a pack draws the lines too, not only the props around them:
the trunk, each branch and how it leaves and rejoins its parent are drawn from
the pack's tiles by the scene engine (`web/tv/lines.js`, `web/tv/engine.js`),
which can run the lanes in any of four directions. The TV uses the engine
whenever the scene pack has lines (unless the address says `?style=pipes` or
`?style=rail`).

```json
"directions": ["up", "right"],
"scene": {
  "lines": {
    "step": 12,
    "slant": false,
    "after_merge": "fill",
    "lamp": { "along": -16, "across": 0 },
    "tiles": {
      "up":    { "straight": { ... }, "riser": { ... }, "end.working": { ... }, ... },
      "right": { "straight": { ... }, ... }
    },
    "props": { "station": { ... }, "ground": { ... }, "edge": { ... }, "birdhouse": { ... } },
    "weather": "snow"
  }
}
```

**Directions.** `right` is the built-in scenes' layout: lanes are bands one
above another, the trunk along the bottom, branch rows above it. `left` is the
same mirrored (the station on the right, names right-aligned). `up` and `down`
make each repo a column, the trunk up (or down) the middle and one row of
branches on each side of it, the repo's name in a strip at the column's foot
(up) or head (down); columns always use the pages layout. Text is never
turned: names stay horizontal. Display → Scene offers a lines pack's declared
directions (Direction); `?direction=up` and the TV's quick settings choose
one for one screen. A direction the pack doesn't declare falls back to its
first.

**Along and across.** The engine lays a lane out once, in two directions-free
measures: *along* the trunk (one `step` per commit) and *across* it (the
rows). Tiles are drawn **as seen on the screen** in their direction. In
`right`, along is to the right and across is up; in `up`, along is up and
across is to the right (rows on the left get the tiles mirrored).

**Tiles** (`scene.lines.tiles.<direction>.<name>`) are animations like any
other (`sheet`, `at`, `cell`, `origin`, optional `frames` and `fps`). Each
direction set needs `straight`; every other tile is optional. A direction
with no set of its own uses another's, turned or mirrored: a set for `right`
serves `left` (mirrored) and `up`/`down` (turned), so one set is enough. The
tile kinds:

| Tile | Drawn | Origin lands on |
|---|---|---|
| `straight` | repeated along a line, one tile every `cell` length, clipped to the line | the line's centre (across); along, tiles start where the line starts |
| `riser` | repeated across, from a parent line to a branch's row (without it the run is left out) | as `straight`, turned. With `slant`, stamped at every pixel of the diagonal: draw a diagonal band whose colours are constant along it |
| `fork` | once where a branch leaves its parent, on top of the parent | the fork point |
| `bend` | once where the riser turns to run along the row, over the row's first `straight` tile | the corner |
| `rejoin` | once where a merged branch's row turns back to its parent, over the row's last `straight` tile | the corner |
| `join` | once where a merged branch (or a release from develop) meets its parent | the join point |
| `end` | once at a line's open tip (a branch, develop, the trunk) | the tip, one pixel past the line's last |
| `joint` | once per commit along a line (not at its ends) | the commit's point on the line |
| `fill` | `after_merge: "fill"`: repeated over the area a merged branch covered, between its row and its parent | ignored: tiled from the area's corner |

**Lining art up with commits.** Each commit shown has a point on its line,
one `step` apart (a branch may be drawn a few steps off its real fork, to keep
rows apart). `straight` tiles are stamped from where their line starts, one
every tile length. What the engine promises about where lines start:

- `joint` tiles always sit on commit points, on every line, with or without
  `slant`.
- The trunk starts within one step of the lane's start, a whole number of
  steps before its first commit: its tiles are in step with the commits.
- Without `slant`, a branch's row (and develop) starts on its fork commit,
  and ends on its tip commit (or, merged, on its merge commit).
- With `slant`, a row starts where its riser reaches it: as many pixels past
  the fork commit as the row is across from its parent. That depends on the
  direction, the row and the row gap, so it is usually not a whole number of
  steps, and a row's `straight` tiles are not in step with its commits.

So without `slant`, a `straight` tile one step long covers exactly one commit
on every line, and a tile `n` steps long starts on every `n`th commit of a
row, counted from its fork commit (on the trunk, which commit is first is not
promised). With `slant`, put art that must sit on commits in `joint` tiles.

A tile may have **variants**, named `<kind>.<variant>`: the state of the
branch first, then the line. The engine takes the first one the pack has,
else the plain tile. A branch has one state, the first of these that applies:
`merging` (for a few seconds as it merges, see [The merge](#the-merge-merging-tiles)),
`merged`, `stale`, `working`, `local`, else none (open). So a local-only
branch that is being worked on shows its `.working` tiles, and a local-only
branch without a session its `.stale` ones; either falls back to its
`.local` tile when the pack has no tile for that state. The order of tries
for a tile is therefore: `<kind>.<state>`, `<kind>.local` (local branches
only), `<kind>.trunk` or `<kind>.develop` (those lines only), `<kind>`.

| Variant | When |
|---|---|
| `stale` | the branch has no session |
| `working` | its session is building (animate this one) |
| `local` | the branch is only on someone's computer |
| `merging` | the branch has just merged: played once, then `merged` takes over (falls back to `.merged`) |
| `merged` | the branch is merged (also by squash or rebase) |
| `trunk` | the trunk's own tile (`straight.trunk`, `end.trunk`…) |
| `develop` | develop's own tile, also used for releases from develop |

**Options.**

| Field | |
|---|---|
| `step` | pixels along a line per commit, 6–32 (default 12). Make `straight` and `joint` a step long to give every commit one tile |
| `slant` | `true`: risers climb diagonally, as Branch Line's track does (a row is reached as far along as it is across) |
| `after_merge` | `keep` (default): a merged branch stays drawn; `fade`: it is drawn faint, except tiles with a `.merged` variant; `fill`: its line goes behind everything and the area between it and its parent fills with the `fill` tile (needs one) |
| `merge` | `{ "sweep": 100 }`: how `.merging` tiles play, see [The merge](#the-merge-merging-tiles). Needs at least one `.merging` tile |
| `lamp` | `{ "along": -16, "across": 4 }`: moves a branch's CI lamp from where the engine puts it, in scene pixels, −64 to 64 each (default 0, 0). The engine's spot is 14 px before the tip, 9 px beside the line (above it in a band, towards the trunk in a column), which is often where a pack's `end.working` art sits. `along`: + towards the tip, − back towards the fork (the lamp never goes closer than 10 px to the fork); `across`: + further from the line, − closer to it |
| `props` | `station`, `ground`, `edge` and the odd-jobs props, as in [Scene](#scene) |
| `weather` | `"snow"`, as in [Scene](#scene) |

#### The merge: `.merging` tiles

When a branch merges, the TV notices (the state changes from open to merged,
or a branch shows up already merged in the last five minutes) and, for a few
seconds, the branch's state is `merging`. A pack with `.merging` tiles can
play a one-off animation there: dominoes toppling, leaves dropping, a road
being rolled. Without them nothing changes: `.merged` tiles (or the plain
ones) are drawn at once, as before.

- **Played once, from the merge.** A `.merging` tile's frames are not looped
  on the scene clock: frame `n` shows `n / fps` seconds after the merge, and
  the last frame stays.
- **The sweep.** `scene.lines.merge.sweep` (0–1000 ms, default 0) delays each
  tile by that much per commit along the branch, counted from the fork. So
  `joint.merging` tiles start one after another from the fork towards the
  join, and each stamp of a repeated tile (`straight.merging`) starts when
  the commit it begins on is reached. A `straight` tile `n` steps long can
  sweep along inside itself too: with `fps = 1000 / sweep`, frame `k` is
  exactly when the stamp's `k`th commit is reached, so draw its `k`th part
  starting at frame `k` (the Dominoes pack does this, 7 tiles per stamp).
- **Then merged.** Once the last tile has played (the join's delay plus the
  longest `.merging` tile), the branch is drawn with its `.merged` tiles
  again, from the static layer. Make a `.merging` tile's last frame the same
  as its `.merged` tile and the switch can't be seen. The whole thing is cut
  to fit in 8 seconds: on a long branch the sweep is quickened.
- **Settings.** It plays only with the full merge animation (Display →
  Merge animation "water or train, then confetti", `merge_anim` empty) and
  not when the screen asks for reduced motion
  (`prefers-reduced-motion`); otherwise the branch is merged at once. The
  confetti still follows. The engine's own spark along the branch is left out
  while a pack's `.merging` tiles play.
- **Cost.** Only the merging branch's pieces are drawn every frame while it
  plays; everything else stays in the cached static layer, which is rebuilt
  once when the merge has played.

#### Detail levels: sharper art for bigger screens

The engine's canvas is 960×540 scene pixels, whatever the screen: a 1080p
TV shows each scene pixel as 2×2 device pixels, a 4K TV as 4×4. A pack's
sheets are drawn at one image pixel per scene pixel, so on those screens the
art is blown up. `scene.lines.detail` adds sheets with more pixels for the
same tiles, for the TVs that can show them:

```json
"lines": {
  "tiles": { "right": { "straight": { "sheet": "lines.png", "at": [0, 0], "cell": [84, 11], ... } } },
  "props": { "ground": { "sheet": "scene.png", ... } },
  "detail": {
    "2": { "lines.png": "lines-2x.png", "scene.png": "scene-2x.png" }
  }
}
```

- **A level** is `"2"`, `"3"` or `"4"`: image pixels per scene pixel. It maps
  sheets the lines' tiles and props use to a PNG **exactly** that many times
  their width and height, drawn in their place. Nothing else changes:
  `at`, `cell`, `origin`, `frames` and `fps` stay as they are, in scene
  pixels, so every level draws the same board and only the detail differs.
  Put each tile where it is in the base sheet, times the level.
- **Which level a TV uses.** The highest one the screen shows at least 1:1:
  a level `L` is used when a scene pixel is `L` or more device pixels
  (preferring a level that divides that number evenly, so pixels stay
  square and even). With the automatic zoom that is 2× on 1080p and 1440p,
  and 2× (or 4× if the pack has it) on 4K; 720p uses the base sheets. Only
  that level's sheets are fetched. `?detail=1` on the TV's address caps it
  (1: the base sheets), for a slow player or to compare.
- **Partial levels.** A level may list only some sheets; the others are
  scaled up from the base sheets as before.
- **Everything else** (text, workers, markers, the board's own drawing)
  is unchanged; on a detail level the canvas simply has more pixels.
- **Limits.** Level sheets are PNGs like any other and count towards the
  pack's limits (2048×2048 and 4 MiB each, 16 million pixels in all): a 2×
  sheet has four times the pixels of its base sheet, a 4× sheet sixteen.
- The validator checks that each listed sheet is used by the lines, that
  each level sheet exists and has exactly the right size, and that no sheet
  is listed twice.

**Props in the engine.** The canvas is Branch Line's (960×540, 540×960 in
portrait). `station` stands at (10, lane top + 76) in a band, mirrored in
`left`; in a column its anchor is the foot of the trunk, and in `down` it is
drawn upside down, hanging from the top. `ground` fills each lane (each
column); `edge` runs along a band's bottom, and in a column fills the name
strip at its foot (head in `down`, upside down), repeated when it is shorter
than 32 px: keep it dark enough for the repo's name to read on.

**Not drawn by the engine (yet):** Branch Line's train and Pipeworks' water,
the view=guide badges, cobwebs and the develop "ahead" sign (its count is
shown next to develop's name). `view=states` uses the built-in styles.

The example pack `examples/packs/lines-example` (made by
`node tools/lines-example/make.js`) is a minimal, plain set for `right` that
the engine turns for every direction.

## The template and the exporter

`examples/packs/peg-pixel/` (and `web/settings/pack-template.zip`, the same
folder zipped) is made by `tools/export-pack/`, which runs the TV's own drawing
code in headless Chromium and samples each pose over one loop of its
animation. Drawn from the pack, Peg and the scenery are nearly identical to
the built-in drawing; the differences are animation phase, the hammer's sparks
(the same pattern every swing), the uniform lane ground, and the asleep pose
dimmed as a whole. Re-run the exporter after changing the built-in art; see
`tools/export-pack/README.md`.

## Choosing a pack

- **Workers**: an uploaded worker appears next to the built-in designs on
  Display → Workers (per AI tool) and in People (per person or token), with
  the same live previews.
- **Scene**: Display → Scene picks one scene pack, or the built-in scene
  (with Branch Line or Pipeworks; Ledger, the default style, ignores it).
- **Preview**: each pack on the Packs page has a Preview button that draws the
  example board with it. Its Screen picker shows the board as a TV of that size
  draws it (720p to 8K, ultrawide, portrait, and 125%, 150% or 200% display
  scaling), shrunk to fit, so you can check how the art scales before using it.

Deleting a pack that is in use is allowed; anything that used it falls back
to the next choice (machine → person → AI tool → the tool's default). A
deleted scene pack falls back to the built-in scene.

## How the server handles packs

Uploaded packs are checked (zip layout, sizes, `pack.json`, that every PNG
decodes and every animation fits inside its sheet), then unpacked into
`<data>/packs/<id>/`. Unknown keys in `pack.json` are refused, not ignored, so
a typo shows up at once. You can also copy a pack folder there yourself (the
folder name must be the pack's `id`) and press **Rescan** on the Packs page; the
server also scans the folder when it starts. A folder that fails the checks is
listed on the Packs page with the reason and is not used until it is fixed or
deleted.

The TV fetches `pack.json` and the PNGs from `/packs/<id>/<file>` (README and
LICENSE files are not served). With a TV key set, those files need it, like the
board itself: the TV has its cookie, and the settings page gets one when you
sign in. The state carries each pack's content hash, so
open TVs reload a pack when it changes. The API is in `docs/protocol.md`.
