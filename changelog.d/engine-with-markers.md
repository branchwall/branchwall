### Added
- TV: markers in the scene engine, in every direction: branch markers after the
  branch name (running outward from the fork, so before the name when mirrored or
  left of a column's trunk), the milestone signpost at the trunk's far end, release
  tags as stations on the trunk, and the WIP sign by the repo's name. Labels stay
  upright and markers are left out rather than drawn over text.
- Scene packs can animate a merge: `.merging` line tiles play once as a branch
  merges, sweeping from the fork towards the join (`scene.lines.merge.sweep`), then
  the branch is drawn merged. Off with Merge animation "confetti only" or "none",
  and for screens that ask for reduced motion (docs/packs.md, "The merge").
