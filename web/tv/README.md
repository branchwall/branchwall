# TV page

The full-screen page that draws the scene. It is plain JS with no build step and makes no external requests. It draws from a live `protocol.State`.

| File | What |
|---|---|
| `index.html` | the page; loads the scripts in order (workers file first) |
| `common.js` | drawing helpers, pixel font, icons, header bar |
| `workers-loader.js` | loads every worker design and switches between them; loads art packs (`BWWorkers.loadPacks`) |
| `scene-packs.js` | `BWScene`: the scene pack chosen on Display → Scene, and its props for the renderers |
| `workers-peg.js`, `workers-bolt.js`, `workers-digby.js` | the worker designs, each behind the same six functions (see below) |
| `adapter.js` | `State` → scene: lanes, levels, slot positions, tags, train, ticker, header counts |
| `motion.js` | `BWMotion`: workers walk out of the station to new work, between branches and repos, and back when a session ends |
| `pipes.js`, `rail.js` | the two styles (640×360 ×3 and 960×540 ×2 on a 1080p TV; 360×640 and 540×960 on a portrait one; a bigger canvas when zoomed out); both take where their lines run from `lines.js` |
| `ledger.js` | the Ledger style, the default (`ledger`, `ledger-right`, `ledger-up`, `ledger-down`, `ledger-left`): no pixel art. Smooth lines, commit dots, flat chips, people as initials, in the bundled font (`fonts/`, Inter, OFL-1.1; `tools/fonts/subset-inter.py` makes the subset). Left and right: Branch Line's 960×540 grid of lane bands; up and down: lanes as columns side by side (always pages). It draws at the screen's resolution: `renderer.detail` follows the zoom's device pixels per scene pixel (`setScale`), and the canvas is smoothed, not pixelated. Draws the board's status (`drawStatus`), `view=states` and `view=guide` in its own look; deleted branches fade (`demolish.js`). No workers, scenery, weather or confetti |
| `lines.js` | `BWLines`: the scene engine's line layout (trunk, branches, forks, joins as pieces, along and across the trunk), the frames for the four directions, and the tile kit that draws a pack's tiles |
| `engine.js` | the scene engine's renderer (`lines`, `lines-right`, `lines-up`, `lines-down`, `lines-left`): a scene pack's own lines in any direction it declares (docs/packs.md, "Lines") |
| `stream.js` | SSE from `/api/v1/stream`, falls back to polling `/api/v1/state`; knows when the server last answered and when it next retries |
| `status.js` | `BWStatus`: the board's own status over either style: offline chip and "Board paused" banner, dimming, health chips, notices (see Connection and status below) |
| `app.js` | wires them together; frame loop |
| `sample-state.json`, `samples/*.json` | example states (office, after-hours, gitflow, merge-styles and empty views) |

## Address options

| Option | Effect |
|---|---|
| `style=pipes` / `style=rail` | override `display.style` (and the scene engine, with a scene pack that has its own lines) |
| `style=ledger`, `theme=dark\|light` | the Ledger style (`ledger.js`; also `display.style` "ledger", and the default when the state names no style); `theme` overrides `display.theme` (Ledger's colours, dark by default); also in the quick settings |
| `direction=right\|up\|down\|left` | which way the lines run, overriding `display.direction`: any of the four with Ledger (`style=ledger-up` and so on do the same); with a scene pack that has its own lines, one the pack declares (else its first direction), `style=lines-up` and so on likewise; also in the quick settings |
| `state=<url>` | poll this JSON file every 5 s instead of the server, e.g. `state=samples/quiet.json` |
| `now=<ISO time>` / `now=state` | start the clock at this moment, or at the state's `generated_at` (useful with the samples) |
| `t=<seconds>` | freeze the animation at that moment; the page then redraws only when something changes |
| `fps=<n>` | frame cap, default 20 |
| `view=<name>` | show that view: a named set of repos from the settings page's Repos tab (docs/protocol.md "Views"). The page asks the server for the view's state and stream; the header shows the name after the style's. A display that an embedder assigned a view to shows that view whatever this says, and there is no quick-settings choice: a TV can't switch itself. An unknown name shows nothing but a notice. `tv`, `guide` and `states` are this page's own modes, never a view's name. |
| `view=guide` | numbered key over the live scene |
| `view=states` | the pet-states sheet (needs no server, so it follows `?os=` and this browser's quick settings, not `display.os_marks`) |
| `workers=peg` / `bolt` / `digby` / a pack id | draw every session with one design, whatever `display.workers` says (`original` is an old name for `peg`) |
| `scene=<pack id>` | override `display.scene` with an installed scene pack (`scene=` alone: the built-in scene); with this or a pack in `workers=`, the server's packs load even with `state=` |
| `oddjobs=0`, `nicks=0` | override `display.oddjobs` / `display.nicks` (any other value turns them on; `offrepo=` is an old name for `oddjobs=`) |
| `orientation=portrait` / `orientation=landscape` | use the portrait or the landscape layout whatever the window's shape (default: portrait when the window is taller than wide; see Orientation below); also in the quick settings |
| `layout=pages` / `layout=scroll` | override `display.layout`: rotate screens of lanes every 20 s, or put every lane in one column and scroll it slowly up and down |
| `resume=N` | with the scroll layout: seconds after a manual scroll before the automatic scroll carries on (default 30) |
| `cursor=1` / `cursor=0` | show or hide the mouse pointer, overriding `display.show_cursor` (hidden by default) |
| `header_people=people\|totals\|none` | the header's live-session counts: each person's (the default), one total ("3 sessions") or none, overriding `display.header_people`; also in the quick settings |
| `os=icons\|text\|none` | how a session's operating system is shown after its worker's name: the style's icons (the default), a short word (`linux`, `win`, `mac`) or nothing, overriding `display.os_marks`; also in the quick settings |
| `offline_after=N` | seconds without the server before the "Board paused" banner, overriding `display.offline_after` (default 60); also in the quick settings |
| `branches=1`…`7` | show up to that many branches in every repo, overriding each repo's own setting. 1 or 2 keeps the usual two rows; 3 or more lets lanes grow extra rows to fit them, and repos spill onto more pages. |
| (quick settings) | The cog in the bottom-right corner (it shows while the mouse moves) opens this screen's quick settings: style, theme (Ledger), direction (Ledger, or a scene pack with its own lines and more than one direction), orientation, layout, zoom, snow, mouse pointer, footer height reset (`quick.js`). They are kept in this browser (`localStorage` `branchwall.tv.<name>`) and win over the server's display settings; the address's own `?style=`, `?orientation=`, `?layout=`, `?zoom=`, `?snow=`, `?cursor=` win over both. |
| `zoom=auto` / `zoom=N` | overrides `display.zoom` (Settings → Display → Zoom). `auto` (the default): the largest whole-number scale, down to ×2 on 1080p, at which every lane fits on one page (see Zoom below). `N` (1, 2, 3…): force N device pixels per scene pixel; a bigger N than the usual look gives the usual canvas. |
| `dpr=N` | for the settings page's previews only: the device pixel ratio (0.5 to 4) of the screen the preview stands for, used in place of the browser's by the zoom and `fitCanvas`. Honoured only when the page is in a frame on the same origin; a TV that opens the address on its own keeps its own ratio. See "Animation choices and previews" below. |

Options are read once, when the page loads. `key=<TV key>` is read by the server, not the page: with `--tv-key` set, open the page once with it and a cookie lets the page's own requests through (see [docs/protocol.md](../../docs/protocol.md#server-configuration)).

## Worker sprites

Workers are drawn only through `drawPet`, `drawAsleep`, `drawMini` (pipes), `drawPetL`, `drawAsleepL`, `drawMiniL` (railway), plus `personChip(x, y, colour)` for the head in the header (a file may provide `wkPersonChip` instead). Every design is loaded at start by `workers-loader.js`, which copies each file's functions into a set. Before drawing each worker, the renderers call `BWWorkers.forAgent(agent)`, so a session is drawn with the design that `display.workers` picks for its AI tool (default `peg`). To add a design, write `workers-<name>.js`, add it to `DESIGNS` in `workers-loader.js` and to `protocol.Workers`. A workers file may use `g`, `R`, `px`, `shade` and `hr` from `common.js`. It must not declare global names that the page also uses.

## Art packs

Uploaded art packs (see [docs/packs.md](../../docs/packs.md)) add worker designs and replacement scenery. The state lists them in `packs` (id, name, content hash). `app.js` calls `BWWorkers.loadPacks(state.packs, "../")` whenever the list or a hash changes; packs are fetched from `/packs/<id>/pack.json` and the PNGs it names (`?h=<hash>`, no-cache), with the page's TV key cookie. A worker pack becomes one more design, named by its id, behind the same six functions, so `display.workers` and `session.worker` can name it. `display.scene` picks a scene pack through `BWScene.use(id)`; the renderers ask `BWScene.prop(style, name)` for the station, odd-job props and lane ground, and draw the built-in code when it returns null. A broken pack only logs a console warning. `tools/export-pack/` renders the built-in Peg and scenery into the template pack (`examples/packs/peg-pixel/`).

## How the layout is derived

- **Orientation.** A window taller than wide (a TV hung on its side) gets the portrait layout; any other the landscape one. `?orientation=` or the quick settings fix it either way; there is no server setting, since one board's screens can hang either way. `view=states` is always landscape. Portrait turns each style's canvas on its side, Pipeworks 360×640 and Branch Line 540×960, at the same scale as landscape (×3 and ×2 on a 1080×1920 screen), so the art and text are the same size as on a landscape TV of the same width. The slot grid is counted from the landscape width, so a portrait lane holds 21 slots instead of 56; branch names are cut at 90 px instead of 150. Because the lanes are short, by default (`max_branches` 0) a lane's sessions may climb up to 2 extra rows rather than go unshown (other branches stay in the usual two), and a branch whose fork is older than the first commit shown may start up to 9 slots right of the left edge so that such branches can stand in a staircase. A page holds 7.12 lane units instead of 4.12. The header has two rows: name, page and clock on top; people and state counts under them. The footer puts the odd-jobs yard (full width, 70 or 100 px tall) at its top and the recent events under it, as many as fit. Zoom, pages and the scroll layout work as below, with 9:16 canvases and a zoom floor of at most 540×960. The footer height in the scroll layout is remembered separately for portrait.
- **Zoom.** Each style has its own canvas, Pipeworks 640×360 and Branch Line 960×540, scaled up by a whole number of device pixels when the window allows (×3 and ×2 on 1080p; also with 125% or 150% display scaling, where a whole number of CSS pixels would not be one of device pixels). Zooming out draws a bigger 16:9 canvas at a smaller whole number of device pixels per scene pixel (window size × `devicePixelRatio`): Pipeworks at ×2 on 1080p is 960×540, at ×1 1920×1080. The art stays the same size in scene pixels, so more fits: one more slot per `SEG` px of extra width and one more lane unit per `LANE_H` px of extra height (passed to the adapter as `slots` and `pageUnits`). Auto zoom tries the usual look first, then each smaller scale down to a floor that keeps text readable across a room (a canvas of at most 960×540: ×2 on 1080p, ×3 on 1440p, ×4 on 4K, ×1 below 1080p; `zoom=N` can go lower), and keeps the first at which the lanes fit on one page; if none does, the scale with the fewest pages, the larger one on a tie. It decides again only when the window, the style or the shape of the lanes (how many, how many extra rows per page) changes, not as pages rotate. `view=states` always uses the usual canvas.
- **Lanes.** One lane per repo, in `state.repos` order, up to 4 at a time (more on a taller zoomed-out canvas). With more repos, the lanes are split evenly into pages that rotate every 20 s, and the header shows `1/2`. The header counts cover every page. With the scroll layout (`display.layout: "scroll"`), every lane goes in one column instead: the header stays at the top, the footer (recent events and odd jobs) stays at the bottom, and the lanes scroll between them, from top to bottom and back (about 18 CSS px a second, easing in and out, with a 12 s pause at each end). The scale is the usual auto zoom's when everything fits, else the zoom floor's. Whoever is watching can scroll the lanes with the mouse wheel, by dragging, or with the arrow, Page Up/Down, Home and End keys; the automatic scroll carries on from there 30 s later. Dragging the footer's top edge (or Shift + up/down) changes its height; each browser remembers its own (`localStorage`). A thin bar on the right edge shows where the window is.
- **Slots.** Both styles share one horizontal grid. Slot `k` is at `X0 + k·SEG`, and slots 1 to 56 are usable (more on a wider zoomed-out canvas; call the last one `S`). Trunk commit `i` (oldest on the left) sits at slot `i + 1 − shift`. The shift drops the oldest commits off the left edge until the trunk tip fits by slot `S + 1` and the newest open branch tip fits by slot `S`. The branch and develop length caps below (28 and 33) grow in proportion to `S / 56`.
- **Branches.** `from` is the slot of `fork_sha`. If the fork is older than the commits shown, it is the left edge; if `fork_sha` is missing, it is the trunk tip. An open branch is drawn `clamp(10 + ahead, 12, 28)` slots long. A merged branch ends at its merge commit: `merged.sha`, or else the newest commit whose `branch` field names it. Branches merged more than 7 days ago are dropped.
- **Branches per repo.** Each repo's `max_branches` (0–7, set per repo in settings) caps how many branches its lane shows; `?branches=` overrides it for every repo. 0 is the default: the usual two rows, no cap. 1 or 2: up to that many branches in the usual rows. 3–7: up to that many, the lane growing up to that many rows. A lane is one unit of page height and each extra row adds 0.26; a page holds 4.12 units (more when zoomed out), so tall lanes spill onto more pages rather than squeezing the footer.
- **Levels.** Two levels per lane, or only the upper one when `develop` is present. A small branch-and-bound search places the branches so that no pipe or label overlaps another, using the label and name-tag widths in pixels. Sessions come first, ordered waiting > working > thinking > your turn > asleep, then the 3 newest open branches without a session, then the 3 newest merges. To fit, an open branch may slide left of its true fork or be drawn shorter; near the end of the lane it is drawn shorter, so that what stands right of its tip (name tag, `your turn 17m`) ends before the lane does (`tip` in a renderer's `layoutFor`: the room there). The search stops after a fixed amount of work (about 2 ms for 5 repos of 7 branches on 7 rows); with extra rows it takes sessions right to left by fork, so its first answer is already a staircase that fits. A session branch that still does not fit is left out, and the lane label says "n not shown".
- **Sessions.** A session attaches to the branch with the same name. A session whose branch is not in `branches` gets a short unpushed branch at the trunk tip. A session on the trunk itself gets a branch labelled `main · local`, and one with no branch gets `detached`. When several sessions share a branch, the most urgent is drawn and its name tag shows `+n`.
- **Where a session runs.** After the worker's name comes its `os`, as `display.os_marks` says: a pixel icon on a pale chip (a penguin for Linux, four blue panes for Windows, an apple for macOS; the default), the word `linux`, `win` or `mac` on a dark chip of the same height, or nothing. The words are wider: `osMarkW` in `common.js` measures the mark, and the adapter counts it in the name tag's width, so branches are placed around it (the scene engine, and Ledger's columns, shorten the name first in a narrow column, and leave the word out if there is still no room). Ledger draws its own icons (a terminal prompt, an app window, a command-key loop) and puts the words in its own font on a flat chip; like every style, it draws a branch near the end of a lane a little shorter when the words would not fit (Levels, above). A cloud after it marks a remote session, whatever the setting. A session with no `os` (the person turned it off) has no mark.
- **develop.** Drawn as a second trunk, `clamp(ahead, 8, 33)` slots longer than the trunk. A sign shows how far ahead it is. Trunk commits whose `branch` is `develop` are drawn as release crossovers. Branches based on `develop` have no position on the trunk, so they are placed by time over the last 7 days.
- **Other mappings.** CI `pending` is drawn as running. `trunk_ci` gives the trunk lamp or signal. Tags whose commit is shown become flags or platforms, keeping up to 3 that do not overlap. `release` from the last 24 h, when its tag is shown, brings the train. A merge less than 5 minutes old gets confetti.
- **Time.** Labels such as `12m`, `3h` and `6d` are worked out from `since` (sessions) or `last_at` (no session), and the scene is rebuilt every minute. The header clock and the ticker use `display.timezone`. The scene dims between `dim_from` and `dim_until`. The clock corrects for TV clock skew against `generated_at` when the two are within 5 minutes.
- **Odd jobs.** These are the first 3 of `state.oddjobs`, shown when `display.oddjobs` is on. Each one's snowman, birdhouse or rocket is chosen from an FNV-1a hash of the session id. Its sign shows `folder`, or "elsewhere" when the session has none (the agent's default for work outside the listed repos). Any further odd jobs are counted in the corner's title.
- **Merges.** When a branch goes from open to merged (or first appears already merged within 5 minutes), `app.js` lists it in `scene.merging` for 8 s. Pipeworks runs a pulse of water from the fork along the branch and down into the line it merged into, with a splash and a valve wheel turning shut (`drawMergeFlow`); Branch Line runs a locomotive up onto the branch, along it and down onto the line, past a signal that turns from red to green (`drawMergeTrain`). The confetti (`mergingNow`, 5 minutes) carries on after.
- **Deleted branches.** When a pushed, unmerged branch disappears from the state (deleted on GitHub) while its repo is still there, `app.js` lists it in `scene.gone` for 15 s. The next time the renderer rebuilds its static layer, `demolish.js` takes the pixels that branch had (its pipe or track, label, riser and note: whatever is in those rectangles and missing from the new layer), cuts them into 5 px chunks and drops them with gravity, from the open end back to the fork, with a little dust; they fade out within about 3 s. Merged branches keep their confetti instead.
- **Walking.** Each drawn worker carries its session id (`sid`), and the scene lists every live session id (`sids`). `motion.js` remembers where each session was last drawn and at which repo and branch. Walks follow the track: each renderer gives every spot a route along its branch, down the riser (Branch Line: the curve) to the line it forks from (develop, then the trunk) and along the trunk to the lane's hub, a point on the trunk just right of the station (Pipeworks x = 36, Branch Line x = 110). A new session walks out of its lane's station door, onto the trunk and along the track to its branch tip (odd jobs: in from the yard's left edge); a session that changes branch walks down to where the two routes meet and back up; one that changes repo walks to its hub, up or down the station side to the other lane's hub and along that lane; a session that ends walks back the same way into the station and is gone. The door is the built-in one or the scene pack's `station.door`. Speed is 60 px/s (pipes) or 90 px/s (rail); a walk with at most one corner takes no more than 4 s, a longer one no more than 6 s. While walking, the design's `walk` pose is drawn, mirrored when going left, with no bubble or glow, on top of everything in the lanes, and the first line of its name tag (name, OS, remote, `+n`) walks along beside it; the tag at the destination appears on arrival, and an ended session keeps its tag until it is home. Name tags are therefore drawn every frame rather than in the static layer (in the same order, so a still scene is unchanged). An interrupted walk (new work, or the layout shifting) rejoins the new route at its nearest point. Nobody walks on the first frame, when the page of lanes rotates, after the page was hidden, with `prefers-reduced-motion`, or with `t=`: workers just appear where they belong. When the style or canvas size (zoom) changes, positions are forgotten, but a session that is new still walks out of its station. A session that is live but not drawn (another page, not shown, sharing a branch) appears in place when it shows up.
- **Markers.** See [Markers](#markers) below.
- **Robustness.** Unknown fields are ignored, missing optional fields fall back to defaults, and a colour that is not `#rrggbb` becomes grey. With 0 repos the page shows a pointer to the settings page.

## Markers

Facts from GitHub ([protocol](../../docs/protocol.md#markers)) drawn as small signs, in both styles and in the scene engine (`engine.js`, every direction). Each kind can be turned off in `display.markers.off`; the server also turns off the kinds it does not offer.

| Kind | Where | Pipeworks | Branch Line |
|---|---|---|---|
| `review` | after the branch name | hourglass + time waiting (amber); tick (approved, green); pencil (changes requested, orange) | same glyphs |
| `conflict` | after the branch name | red lightning bolt | same |
| `blocked` | after the branch name | red no-entry sign | same |
| `draft` | after the branch name | grey `draft` badge | same |
| `stale` | after the branch name | clock + age, on a pushed branch with no session not moved for `stale_days` (default 14) | same |
| `labels` | after the branch name | up to `max_labels` badges in the label's colour, matched to an 11-colour palette, cut to 44 px | same |
| `milestone` | right end of the lane, under the trunk | signpost: pennant, title, progress bar, closed/total, days left (`3d`, `today`, red `late 2d`) | same, on the platform strip |
| `release` | the tag | a brass pressure gauge instead of the flag (teal: pre-release) | a station with a red canopy and a lamp instead of the plain platform (teal: pre-release) |
| `wip` | after the lane's title | red `WIP 5/4` when open PRs exceed `wip_limit` | same, after "n live" |

Markers never change the layout: branch markers use only the room between the name and the branch tip, the milestone the floor right of the tags. When the room is short, every style gives way in the same order (`fitBranch` in `markers.js`), and keeps, first to last:

1. The markers that signal a problem or wait for a person: conflict, blocked, changes requested, waiting for review. They are **never left out**; without room for their words (`17m`; Ledger's `conflict`, `review 17m`) they are icons, and the name shrinks as far as it must. (Needs approval, at the tip, and CI, on its lamp or badge, have places of their own and are always drawn.)
2. The first letters of the name.
3. The `local` chip.
4. The name up to 40 px (Pipeworks), 50 px (Branch Line, the scene engine) or 60 px (Ledger).
5. The words of 1, in the same order.
6. Approved, draft, stale.
7. The rest of the name.
8. Label badges.

What does not fit from 6 and 8 is left out, never drawn over something else. Times are measured as the widest with two digits, so a marker does not come, go or change its form as the minutes go by. With `branch_label: "end"` the markers (and Ledger's CI badge) take the name's place. `make tv-sizes` checks this with `samples/markers.json` (the `markers` scenario) and with short branches at the end of their lanes (`short`).

### Drawing contract (`markers.js`)

`markers.js` (global `BWMarkers`, loaded before `adapter.js`) has two halves, so another engine can reuse it as is:

- **Data**, called by the adapter while it builds the scene, with no drawing:
  - `settings(display)` → the board's marker settings, `null`-safe (`set.on(kind)`, `staleDays`, `wip`, `milestone`).
  - `branchMarks(branch, {now, set, session})` → an ordered list of marks for one open branch, each `{k: kind, ...}` (`k` is `review`, `approved`, `changes`, `conflict`, `blocked`, `draft`, `stale` or `label`; `text`, `col` where it has them). The adapter puts it on the scene branch as `marks`.
  - `laneMarks(repo, {now, set})` → `{milestone, wip}` for a lane (either `null`): `milestone` has `title`, `open`, `closed`, `total`, `frac`, `due` (short text), `late`, `done`; `wip` has `open`, `limit`, `text`. On the scene lane as `markers`.
  - Scene tags get `release` and `pre`.
- **Glyphs**, called by a renderer with a position; they draw with `common.js` (`T`, `R`, `textW`, `fitText`) on the current context and never decide where things go:
  - `markW(mark)`, `marksW(marks)`: widths in scene px (with `GAP` 3 between marks). `fitBranch(marks, nameW, minName, room, {chip, w, gap})` → `{nameMax, chip, marks}`: how long the name may be, whether the `local` chip (`chip` px wide) fits, and which marks to draw in `room`, by the priority above; a mark with `short` is drawn as its icon alone. `w(mark)` and `gap` are for a style with its own widths (Ledger). `fitName(name, nameMax)` cuts the name.
  - `drawMarks(marks, x, y, maxX)`: draws marks left to right from `x` on a 9 px text line at `y`, stopping before `maxX`; returns the end x.
  - `milestoneFit(milestone, maxW)` → a fit (`w`, what is shown) or `null`; `drawMilestone(milestone, fit, x, y, pal, h)` draws it in a box `fit.w` × `h` (at least 10). `pal` is the style's sign colours (`edge`, `plate`, `ink`, `dim`).
  - `wipW(wip)`, `drawWip(wip, x, y)`.

A renderer decides only where: the free room on a branch's label line (`fitBranch`), a spot on the lane's floor for the milestone, and the tag drawing for releases. A new engine with lanes in any direction needs the same three: a text line next to each branch's name, a free strip along each trunk, and its own release tag drawing.

The scene engine (`engine.js`) places them like this; labels never turn:

| | right, left (bands) | up, down (columns) |
|---|---|---|
| branch markers | after the name on its label line, up to the CI lamp before the tip; mirrored (left): the name stays at the fork and the markers go before it | after the name beside the row, up to the column's edge; on the left of the trunk the markers go before the name, so they always run outward |
| milestone | on the strip under the trunk at the lane's far end, clear of the tags (left: at the left end) | across the trunk, just past its end, clear of the lines, workers and names beside it; further on if they are in the way, left out when the column has no room |
| release | the tag's plate as a station: cream, red canopy edge, lamp (teal: pre-release) | the same plate across the trunk at the tag's commit, no wider than the gap between the rows' names (the column's title strip still shows the newest tag) |
| wip | after "n live" (left: before it), only short of the first fork of a row above the first | after "n live" in the column's title strip; the newest tag gets what is left |

## Connection and status

The page uses the SSE stream (`event: state`, and `event: ping` every 20 s with the server's time and the newest state's id). If the stream fails, it polls `/api/v1/state` every 5 s (slowing to every 30 s while that fails too) and retries the stream with backoff (1 s, doubling up to 60 s, with jitter). A stream that has pinged before and then says nothing for 65 s is taken as dropped and reconnected.

A stream that ends with `event: replaced` was taken over by another screen showing the same display (servers that allow one screen per display, [docs/embedding.md](../../docs/embedding.md#displays)). The page then does not poll, and retries the stream after about a minute (60 s, give or take 10%): an unattended TV gets its place back by itself once the other screen is closed, and two screens sharing one display link take turns at most once a minute rather than fighting.

`status.js` draws the board's own status over the finished frame, the same way in both styles (and fixed to the visible window in the scroll layout):

| What | When | Looks like |
|---|---|---|
| Offline chip | 30 s after the last contact while the stream is down | small red chip under the header, right: "offline since 10:42" |
| Board paused | `offline_after` seconds (address, then quick settings, then `display.offline_after`; default 60) after the first failed attempt | a panel in the middle: "Board paused: can't reach the server since 10:42." with "Retrying in 12 s..." (the next stream or poll attempt); the scene fades (1.5 s) to grey and dim so old work isn't taken for live work. It replaces the chip. |
| Open on another screen | the stream ended with `event: replaced` | a panel in the middle: "This display is open on another screen." with "Trying again in 52 s..." and "A display link shows on one screen at a time."; the scene dims as when paused, and the offline chip and banner stay away. A state from the retried stream clears it at once. |
| Recovery | the server has answered for 3 s without a failure | the banner goes and the scene fades back, with no reload. A 2 s blip shows nothing: offline time counts from the first failed attempt, not from the last ping. |
| Server degraded | `state.health.components` not `ok` | amber chip under the header, right ("GitHub sync failing since 10:42"), red when `down`; up to three, worst first. Missing `health` means healthy. Hidden while the board is paused. |
| Not updating | pings say a newer state exists than the one shown, for 45 s | amber chip "Board not updating since 10:40" |
| Clock mismatch | the server's time (ping, else `generated_at`) and this screen's differ by 5 min or more | amber chip "Clock mismatch: server 10:30, this screen 10:42" |
| Notice (warning, outage) | `state.notices`, active by this screen's clock | a strip along the bottom edge, amber or red, with a "!" box; the most severe wins, several of the same severity take turns every 10 s ("1/2"); long text rests 2.5 s, then scrolls |
| Notice (info) | the same | a small chip with an "i", bottom left, above the strip; long text scrolls |

The stale checks are off with `?state=` files and `?now=`. `BWStatus.last` (in the browser console) is the latest picture: `{offline, banner, chips, notice, info, dim, paused}`; `Stream.status().replaced` is when the stream was replaced (0: it was not).

## Testing

```
cd web/tv && python3 -m http.server 8000 --bind 127.0.0.1
# http://127.0.0.1:8000/?state=sample-state.json&now=state
# http://127.0.0.1:8000/?state=samples/gitflow.json&now=state&style=rail
go test ./web/   # the samples decode strictly into protocol.State
```

`docs/shots/tv/` holds the verification screenshots (1920×1080, headless Chromium, `t=3.3&now=state`). [tools/shots/README.md](../../tools/shots/README.md) says how to make them again.

`make tv-sizes` opens the page at screen sizes from 720p to 16K, ultrawide, portrait and high DPR, and checks the layout through the page's own scene and drawing calls: no scrollbars, everything inside the window, text big enough to read across a room, whole-number scaling, every repo reachable by pages or scrolling, no marker drawn over other text (`samples/markers.json`), no console errors ([tools/uitest/README.md](../../tools/uitest/README.md)).

### Animation choices and previews

`display.merge_anim` (`""` water or a train, then confetti; `confetti`; `none`) and
`display.delete_anim` (`""` falls apart; `fade`; `none`) pick the animations; each screen can
override them in its quick settings or with `?merge_anim=` / `?delete_anim=`.
`?demo=merge` or `?demo=delete` merges or deletes one open branch of the first repo that has
one every few seconds, then puts it back, so the animation repeats: the settings page's
Display → Animations previews use it on `sample-state.json`. The previews get the TV cookie
from `POST /admin/api/tv-pass` (signed-in only) when a TV key is set.

Every preview on the settings page (animations and art packs) has a **Screen** picker with
the sizes in `web/settings/screens.js`, the same list `make tv-sizes` checks: 720p, 1080p
(also at 125% and 150% display scaling), 1440p, 4K (also at 200%), 8K, two ultrawides and
two portrait screens. The frame is made that screen's size in CSS pixels and shrunk to fit
with a CSS transform, and `?dpr=` tells the page that screen's device pixel ratio, so the
zoom and `fitCanvas` choose exactly what that TV would: the canvas, the zoom and the
whole-number scale in device pixels. `make settings-preview` checks that, screen by screen,
against the TV page in a real window of that size and ratio (tools/uitest/README.md). The
choice is kept in the browser (`localStorage` `branchwall.settings.preview-screen`); 1080p
by default.
