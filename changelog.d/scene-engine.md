### Added
- Scene packs can draw the lines too: with `scene.lines` a pack supplies tiles for
  the trunk, branches, forks, merges, tips and commits, and the TV draws the lanes
  from them (docs/packs.md, "Lines").
- Lanes in any direction: a pack with its own lines declares `directions` (right, up,
  down, left). Display → Scene → Direction offers only those, the TV's quick
  settings and `?direction=` choose one per screen, and the TV falls back to the
  pack's first. Up and down draw each repo as a column. Names stay horizontal.
- After a merge, a lines pack can keep the branch, fade it, or fill the space
  between it and its parent (`after_merge`: keep, fade, fill).
- A lines pack can move the CI lamp off its own tip art (`scene.lines.lamp`).
- `examples/packs/lines-example`: a small lines pack to start from.

### Changed
- Pack validation knows `directions` and `scene.lines`; packs without them work
  exactly as before (right only).
