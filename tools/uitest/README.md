# Browser checks

Checks that run the real pages in headless Chromium. None is part of
`go test ./...` on its own; all need Node and a Chromium.

| Script | What | How it runs |
|---|---|---|
| [`tv-resolutions.js`](tv-resolutions.js) | the TV page at screen sizes from 720p to 16K | `make tv-sizes`; the `tv-sizes-part` and `tv-ledger-8k` CI jobs, and the release workflow's `tv-heavy` job |
| [`settings-preview.js`](settings-preview.js) | the settings page's TV previews at every screen they offer | `make settings-preview`; the `tv-sizes` CI job |
| [`updates.js`](updates.js) | the settings page's agent update parts and an embedder's links | `TestSettingsUpdatesUI` in `pkg/server`, with `BW_UI_TEST=1` |
| [`views.js`](views.js) | the settings page's views (Repos page: make, rename, delete, tick repos) and the TV page with `?view=`, an unknown view included | `TestSettingsViewsUI` in `pkg/server`, with `BW_UI_TEST=1` |
| [`nav.js`](nav.js) | the settings page's sidebar, breadcrumbs, links to a page or section, unsaved changes, and its layout from 1920 px to a phone, with an embedder's links | `TestSettingsNavUI` in `pkg/server`, with `BW_UI_TEST=1` |
| [`os-marks.js`](os-marks.js) | Display → Workers → the operating system after a worker's name (`display.os_marks`): saved, and drawn by the TV page as icons, text or nothing, in Pipeworks, Branch Line and Ledger (every direction, its guide and states sheet); `?os=` and the quick settings; a display saved without it | `TestOSMarksUI` in `pkg/server`, with `BW_UI_TEST=1` |
| [`theme.js`](theme.js) | the theme switch (`web/ui/theme.js`): Device / Light / Dark with the device in light and in dark, kept across a reload and signing in, by keyboard, no CSP violations, hidden without the script, on a phone; the TV page ignores a stored choice | `TestThemeSwitchUI` in `pkg/server`, with `BW_UI_TEST=1` |
| [`tv-replaced.js`](tv-replaced.js) | a TV whose display is opened on another screen (`Limits.OneStreamPerDisplay`): its message, no polling, the retry a minute later | `TestTVReplacedUI` in `pkg/server`, with `BW_UI_TEST=1` |

## Setup (once)

```
npm ci --prefix tools/uitest                                # playwright-core, pinned in package-lock.json
npx --prefix tools/uitest playwright-core install chromium  # the Chromium build that version expects
```

Any other Chromium or Chrome works too: pass `CHROME=/path/to/chrome` (or
`--chrome`). On Linux without a desktop, `install --with-deps chromium` also
installs the system libraries it needs.

## TV page at many screen sizes

The sizes are the list in [`web/settings/screens.js`](../../web/settings/screens.js),
which the settings page's previews offer too (all but 16K); this script adds which
are `fast` and which runs are heavy.

```
make tv-sizes                  # SIZES=all: every size and style but the heavy runs (about 25 minutes on one CI machine)
make tv-sizes SIZES=fast       # 720p, 1080p, 4K, 3440x1440, portrait 1080, 4K at DPR 2, 1080p at DPR 1.5
make tv-sizes SIZES=heavy      # the heavy runs alone: 16K in every style, and Ledger at 8K
make tv-sizes SIZES=every      # every size in every style (all + heavy)
make tv-sizes SIZES=1440p,8k   # by name, every style (the list is SIZES in the script)
make tv-sizes PART=2/4          # the second of four parts of the chosen runs (below)
make tv-sizes SIZES=8k STYLES=ledger-up,ledger-down   # only these styles
```

`--styles` (`STYLES=` with make) limits a run to some
styles, for example `--styles ledger-right,ledger-up`. The names are `pipes`,
`rail`, `lines-right` … `lines-left` and `ledger-right` … `ledger-left`.

**Heavy runs** are a size in a style that costs far more than the rest
(`isHeavy` in the script): 16K in every style, and Ledger at 8K. `SIZES=all`
leaves them out and prints which it left; `SIZES=heavy` runs only them.
Ledger draws at the screen's own resolution, so in software rendering its time
grows with the pixel count: in CI its four directions take about 3 minutes at
4K and about 25 minutes at 8K, more than every other size and style together.
Ledger at 720p to 4K, ultrawide (up to 5120×1440) and portrait (up to 4K)
stays in `all`, in every direction and scenario; Pipeworks, Branch Line and
the scene engine (`lines-*`) run at 8K in `all` as before.

**Parts.** `--part k/n` (`PART=k/n` with make) runs one of `n` parts of the
chosen runs, so CI can run the parts side by side on separate machines. Each
size in each style is one unit; the script shares the units out by a rough
guess at their time, and the split depends only on `--sizes`, `--styles` and
`n`, so the `n` processes together run everything exactly once. `--plan`
prints which sizes and styles a command would run, and stops.

Where they run in CI (`.github/workflows/`):

| Job | Runs | When |
|---|---|---|
| `ci.yml` `tv-sizes-part` (four machines) | `SIZES=all PART=k/4`; part 1 then runs `make settings-preview SIZES=all` | every pull request and push to `main` |
| `ci.yml` `tv-sizes` | nothing itself: passes when all four parts passed | with them (the required check) |
| `ci.yml` `tv-ledger-8k` | `SIZES=8k`, the four Ledger styles | pushes to `main` (after a merge) |
| `release.yml` `tv-heavy` (four machines) | `SIZES=heavy PART=k/4` | every `v*` tag; the image push and the publish wait for it |

So a pull request that touches the TV page is checked at every size but the
heavy runs, Ledger at 8K is checked after each merge, and a release cannot be
published until every heavy run passes on its commit: 16K runs only there (no
real screen is 16K; it is the margin beyond 8K). Run
`make tv-sizes SIZES=heavy` locally before merging a change that could matter
only at 8K or 16K.

`make tv-sizes` builds `bin/branchwall-server`, and the script starts it on
`127.0.0.1:18370` with `--state-file web/tv/sample-state.json` and a throw-away
data directory, then stops it. Without make:

```
go build -o /tmp/bw-server ./cmd/branchwall-server
node tools/uitest/tv-resolutions.js --server /tmp/bw-server [--chrome <chrome>] [--sizes all] [--port 18370] [--json out.json]
```

At each size (CSS viewport and device pixel ratio) and in both styles, and in
the scene engine's four directions (`style=lines-right` … `lines-left` with
`examples/packs/lines-example`, copied into the server's packs folder), it opens
`/tv/` seven ways (up and down have no scroll layout, so six):

- **office**: the server's sample state, frozen (`now=state&t=3.3`).
- **pages**: twelve repos (the sample's four, three times), the pages layout. The
  page clock is faked and moved on 20 s per page until every page has shown.
- **scroll**: the same twelve repos with `layout=scroll`; the clock runs through
  the automatic scroll from the top to the bottom.
- **markers**: `web/tv/samples/markers.json` (milestones, release tags, labels,
  review states, a WIP limit), frozen; no marker text may sit on other text.
- **os**: the sample with every session's operating system as a word (`os=text`),
  frozen; no word may sit on other text
  or, in Ledger, run past its card.
- **short**: short branches at the end of their lanes, with every problem marker
  (alone and several at once), sessions that need approval and long name tags,
  frozen, on every page; with lanes left or right in Pipeworks, Branch Line and
  Ledger also with branch names after the tip (`branch_label=end`).
- **view**: a view's state (three of the twelve repos, `"view":"platform"`) with
  every layout check; then `/tv/?view=nope` against the server, which has no views
  in state-file mode, so it answers with the unknown-view notice.

It checks the page's own layout, not pixels. An init script records where the
page draws text (common.js `T` and `T2`), follows those boxes through every
`drawImage` onto the visible canvas, and keeps each renderer's scene; nothing is
drawn differently. For every view:

| Check | Passes when |
|---|---|
| scroll, viewport, centre | the page has no scrollbars; the canvas is inside the window and centred |
| orientation | a window taller than wide gets the portrait layout (a 9:16 canvas), any other the landscape one |
| fill | the canvas fills at least 82% of the window in its limiting direction (a 16:9 scene, or 9:16 in portrait, cannot fill an ultrawide screen both ways; 82% is fitCanvas's own limit for keeping a whole-number scale) |
| crisp | `image-rendering` is pixelated, scene pixels are square, and the device pixels per scene pixel are a whole number whenever the window allows one (a whole-number scale that fills at least 82%, counted in device pixels) or the canvas is zoomed out. Ledger, which is not pixel art, must instead draw at the screen's resolution or finer, up to its cap of 8 canvas pixels per scene pixel (an 8K screen); at 16K it draws at the cap and is scaled up smoothly |
| text | the smallest text line is at least 1/75 of the screen's short side (1/80 below 1080 device pixels), see below |
| labels | every text box is inside the visible canvas and not cut off (in the scroll layout the window's edges may cut lane text: that is the scrolling) |
| header, ticker | there is text in the header band and in the footer below the lanes |
| lanes | the page's lanes end inside the canvas, and the footer keeps at least its usual height |
| overlap | the scene engine, Ledger, and every style in **short**: no two texts in the lanes overlap (branch names, tags, notes, titles), in any direction; in **short** also no marker on a text or another marker |
| dropped, edge, flicker | **short**: every conflict, blocked, changes requested and waiting-for-review marker, and every needs approval, in the state is drawn, as words or an icon (in Ledger failed CI too); nothing in the lanes passes the lane's end (Ledger: its card's edge); a marker keeps its form and the name its length whatever the minutes say |
| pages | the sample's four repos fit on one page (up and down in portrait: two columns a page, so two pages); with twelve, every repo shows on exactly one page and the header shows `1/n` |
| view | the view's three lanes and its name in the header; with `?view=nope` the page's state and stream requests carry `?view=nope`, it draws no lanes and says the view does not exist |
| scroll | in the scroll layout every lane is in the column, and the automatic scroll reaches both ends, so every lane comes into view |
| paint | a strip of the screen is not one flat colour (the browser really composited a frame at that size). Ledger in bands: in the scroll layout with its light theme, no dark band under lanes shorter than the screen |
| console | no console error, page error or failed request |

**Why 1/75.** The design keeps the 9-pixel font on a canvas at most 540 scene
pixels tall, 1/60 of the screen (in portrait, at most 540 wide: 1/60 of the
short side too). Whole-number scaling may leave up to 18% of
the screen empty, so the floor is 1/60 × 0.82 ≈ 1/75. HFES 100 gives 16 minutes
of arc as the minimum character height; 1/75 of the screen meets it from about
2.9 screen heights away: 2 m from a 55" TV, 2.7 m from a 75", 3 m from an 85".
Smaller screens (under 1080 device pixels) zoom out to ×1 by design, so text
there may be 1/80.

**Known gaps** (`KNOWN` in the script) are failures the run expects at some
sizes, each with its reason. They print as `known` and do not fail the run; a
listed gap that no longer happens prints a note, so the list can be trimmed.

**Cost.** In CI, a size takes 1 to 5 minutes in `all` (4K about 5) and the
browser stays under about 950 MB; with Ledger, 8K took about 28 minutes (Ledger
26 of them) and 1.4 GB, which is why Ledger's 8K is a heavy run. 16K
(15360×8640) takes 1.1 to 1.5 GB of browser memory.

## Settings page previews at each screen

```
make settings-preview                 # every screen the previews offer (about 20 seconds)
make settings-preview SIZES=fast      # 1080p, 1080p at 125%, 4K, 3440x1440, portrait 1080
make settings-preview SIZES=4k,8k     # by name (web/settings/screens.js)
```

It starts the server with an admin password and a throw-away data directory
(port 18371), signs in to the settings page, opens the merge animation preview
on Display → Animations and picks each screen in turn. For each it checks that
the framed TV page has the screen's CSS size and device pixel ratio, that the
frame is shrunk to fit inside the preview with the screen's shape, and then opens
the same TV address (without `dpr=`) in a real browser window of that size and
ratio: the canvas size, the zoom and the canvas's CSS size must be exactly the
same in both. So the preview runs the TV's own zoom and `fitCanvas` for that
screen. It also checks that a TV page opened on its own ignores `?dpr=`, and that
the settings page logs no errors. `--shot <png>` saves the preview at 3440×1440.
