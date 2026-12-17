# Changelog fragments

Each pull request that users will notice adds **one new file here** instead of editing [CHANGELOG.md](../CHANGELOG.md). Pull requests then never touch the same lines, so merging one never leaves the others in conflict.

Name the file after your branch, for example `tv-zoom-floor.md`. Inside, one or more headings with list items under them, written for users rather than as a commit list:

```markdown
### Fixed
- TV: with display scaling such as 125%, the pixel art stays even and fills the screen.
```

The headings are `Added`, `Changed`, `Deprecated`, `Removed`, `Fixed`, `Security` and `Build`. A list item may run onto indented lines. Link an issue the usual way: `([#12](https://github.com/branchwall/branchwall/issues/12))`.

When a release is cut, `make changelog VERSION=vX.Y.Z` gathers every fragment into a dated entry in CHANGELOG.md, grouped by heading, and deletes them (see [docs/releasing.md](../docs/releasing.md)). `make changelog VERSION=vX.Y.Z DRY=1` shows the entry without changing anything.

No fragment is needed for changes users won't notice: tests, CI, refactors, or docs fixes.
