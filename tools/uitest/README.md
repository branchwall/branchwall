# Browser checks

Checks that run the real pages in headless Chromium. None is part of
`go test ./...` on its own; all need Node and a Chromium.

| Script | What | How it runs |
|---|---|---|
| [`tv-resolutions.js`](tv-resolutions.js) | the TV page at screen sizes from 720p to 16K | `make tv-sizes`; the `tv-sizes` and `tv-16k` CI jobs |
| [`settings-preview.js`](settings-preview.js) | the settings page's TV previews at every screen they offer | `make settings-preview`; the `tv-sizes` CI job |
| [`updates.js`](updates.js) | the settings page's agent update parts and an embedder's header links | `TestSettingsUpdatesUI` in `pkg/server`, with `BW_UI_TEST=1` |
| [`views.js`](views.js) | the settings page's views (Repos tab: make, rename, delete, tick repos) and the TV page with `?view=`, an unknown view included | `TestSettingsViewsUI` in `pkg/server`, with `BW_UI_TEST=1` |
| [`os-marks.js`](os-marks.js) | Display → Workers → the operating system after a worker's name (`display.os_marks`): saved, and drawn by the TV page as icons, text or nothing; `?os=` and the quick settings; a display saved without it | `TestOSMarksUI` in `pkg/server`, with `BW_UI_TEST=1` |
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
are `fast` and that 16K is heavy.

```
make tv-sizes                  # every size but 16K, both styles (about 4 minutes)
make tv-sizes SIZES=fast       # 720p, 1080p, 4K, 3440x1440, portrait 1080, 4K at DPR 2, 1080p at DPR 1.5
make tv-sizes SIZES=16k        # 15360x8640 alone
make tv-sizes SIZES=every      # all of them
make tv-sizes SIZES=1440p,8k   # by name (the list is SIZES in the script)
```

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
`/tv/` six ways (up and down have no scroll layout, so five):

- **office**: the server's sample state, frozen (`now=state&t=3.3`).
- **pages**: twelve repos (the sample's four, three times), the pages layout. The
  page clock is faked and moved on 20 s per page until every page has shown.
- **scroll**: the same twelve repos with `layout=scroll`; the clock runs through
  the automatic scroll from the top to the bottom.
- **markers**: `web/tv/samples/markers.json` (milestones, release tags, labels,
  review states, a WIP limit), frozen; no marker text may sit on other text.
- **os**: the sample with every session's operating system as a word (`os=text`),
  frozen; no word may sit on other text.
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
| crisp | `image-rendering` is pixelated, scene pixels are square, and the device pixels per scene pixel are a whole number whenever the window allows one (a whole-number scale that fills at least 82%, counted in device pixels) or the canvas is zoomed out |
| text | the smallest text line is at least 1/75 of the screen's short side (1/80 below 1080 device pixels), see below |
| labels | every text box is inside the visible canvas and not cut off (in the scroll layout the window's edges may cut lane text: that is the scrolling) |
| header, ticker | there is text in the header band and in the footer below the lanes |
| lanes | the page's lanes end inside the canvas, and the footer keeps at least its usual height |
| overlap | the scene engine only: no two texts in the lanes overlap (branch names, tags, notes, titles), in any direction |
| pages | the sample's four repos fit on one page (up and down in portrait: two columns a page, so two pages); with twelve, every repo shows on exactly one page and the header shows `1/n` |
| view | the view's three lanes and its name in the header; with `?view=nope` the page's state and stream requests carry `?view=nope`, it draws no lanes and says the view does not exist |
| scroll | in the scroll layout every lane is in the column, and the automatic scroll reaches both ends, so every lane comes into view |
| paint | a strip of the screen is not one flat colour (the browser really composited a frame at that size) |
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

**Cost.** Each size takes 10 to 60 s (8K about 60 s) and the browser stays
under about 750 MB. 16K (15360×8640) takes about 2 minutes and 1.1 GB, which is
why it is its own CI job, run only on pushes to `main`.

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
