# export-pack

A development script that makes the template art pack: the built-in Peg worker
and the built-in Branch Line and Pipeworks scenery, as PNG sheets and a
`pack.json` in the format of [docs/packs.md](../../docs/packs.md).

It loads the real drawing code (`web/tv/common.js`, `workers-peg.js`,
`pipes.js`, `rail.js`) into headless Chromium and renders from it, so re-run it
whenever the built-in art changes.

## Run

```
npm i --prefix /tmp/export-pack playwright-core      # once; any folder will do
NODE_PATH=/tmp/export-pack/node_modules \
CHROMIUM_PATH=/path/to/chrome \
  node tools/export-pack/export.js
```

| Option | Default |
|---|---|
| `--out DIR` | `examples/packs/peg-pixel` |
| `--zip FILE` | `web/settings/pack-template.zip` (`-` for none) |
| `--chromium PATH` or `CHROMIUM_PATH` | the Chromium that playwright-core downloads (`npx playwright-core install chromium`) |
| `--design NAME` | `peg`: which built-in worker to export (`web/tv/workers-<NAME>.js`, drawn over Peg's helpers), or a path to a `workers-*.js` file |
| `--shades LIST` | `0,0.5,0.22,-0.22`: the `shade()` offsets the design derives from the person colour, which become its recolour keys |
| `--id ID` | `peg-pixel`: the pack's `id` |
| `--name NAME` | `Peg (pixel template)`: the pack's `name` |
| `--no-scene` | off: export the workers only, without the scenery |

Chromium runs with `--no-sandbox`. The script prints two checks, and both
should be 0:

- **Key collisions**: pixels that are not the person colour but happen to be
  one of the recolour keys.
- **Person-colour pixels not in a key colour**: pixels that change with the
  person colour but would not be recoloured.

## What it does

- **Workers.** Every pose at both sizes is drawn with the helmet colour
  `#ff00ff`. The recolour keys are the four shades Peg's `wkHelmet` derives
  from it with `shade()` (0, 0.5, 0.22, −0.22). Each pose is sampled over one
  loop of its animation at frame midpoints (`t = (k + 0.5) / fps`, seed 0):
  hammer 8 frames at 12 fps, think 16 at 5, flag and wave 4 at 6, sit 30 at 6,
  asleep 20 at 7, pat 4 at 5, wrench 10 at 12, walk and carry 2 at 6 (facing
  right), stroll 4 at 8 (Peg's full-size `walk` pose, facing right). Asleep is exported opaque; the TV dims it. Each cell is the worker's
  box, grown to take in every pixel the pose draws over its loop, and `origin`
  is the box's top-left inside the cell.
- **Chip.** `wkPersonChip`, 7×7.
- **Scene.** Each renderer returns `builtin`, the built-in props drawn at their
  pack anchors. The Pipeworks station includes its chimney smoke (20 frames at
  7 fps); everything else is one frame. `ground` is a crop of lane 0's
  background that repeats (`builtin.groundRect`).
- **Output.** `pack.json`, `README.md`, `workers-pipes.png`,
  `workers-rail.png`, `chip.png`, `scene-pipes.png`, `scene-rail.png`, plus the
  zip with the folder inside it (fixed timestamps, so re-runs give the same bytes
  when nothing changed).
