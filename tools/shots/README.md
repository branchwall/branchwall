# Screenshots

The PNGs in `docs/shots/tv/` and `docs/shots/settings/`, and the settings
page's scene-style pictures in `web/settings/img/`, are made by
[`shots.js`](shots.js) from the current code and the sample states in
`web/tv/`. Re-make them with the script after a visible change rather than
adding pictures by hand:

```
go build -o /tmp/bw-server ./cmd/branchwall-server
npm install --prefix /tmp/pw playwright-core          # once
NODE_PATH=/tmp/pw/node_modules node tools/shots/shots.js \
  --server /tmp/bw-server --chrome /path/to/chrome [--port 18350] [--only tv,crops,sheets,settings]
```

`--chrome` is any Chromium or Chrome binary (for example the one
`npx playwright install chromium` downloads). The script starts its own server
on `--port` with a throw-away data directory, seeds it through the admin and
agent APIs, and stops it at the end. It overwrites the PNGs in place.

| Group | Files | How |
|---|---|---|
| `tv` | `web/settings/img/{pipes,rail}.png` (the office view at a fifth of the size), `tv/{pipes,rail}-{1-office,2-after-hours,4-develop-ahead,6-how-to-read-it,8-crowded-paged,10-portrait}.png`, `tv/pipes-9-offline.png`, `tv/rail-9-workers-original.png`, `tv/workers-{bolt,digby}-{3-rail,4-pipes}-office.png` | the TV page at 1920×1080 (the portrait views at 1080×1920) with `?state=…&now=state&t=3.3`. The crowded view uses a state built in the script (a long repo name, a detached and a trunk session, an empty repo, two pages); the offline view stops the state after the first load and moves the page clock on 36 s. |
| `crops` | `tv/packs-1-pipes-compare.png`, `tv/packs-2-rail-compare.png`, `tv/packs-4-pipes-edited.png` | the office scene cropped, built-in scenery on the left, the template pack (`scene=peg-pixel`) on the right; for `packs-4`, the template pack on the left and a copy with a blue pump-house roof on the right |
| `sheets` | `tv/workers-all-compare.png`, `tv/workers-original-1-compare.png` | every state of each design, drawn with the design's own functions and scaled up |
| `settings` | everything in `settings/` | the settings page at 1280×800 (desktop) and 390×844 (phone), grown to the page's full height; `display-preview-screen.png` is the merge animation preview with the Screen picker on 3440×1440 |

Not made by the script yet: the pose sheets `tv/workers-{bolt,digby}-{1-rail,2-pipes}-states.png`
and `tv/workers-original-{2-rail,3-pipes}-states.png`, which are screenshots of
`/tv/?view=states&style=<style>&workers=<design>&t=2.1`, and
`tv/workers-{bolt,digby}-5-poses.png`. [docs/workers.md](../../docs/workers.md)
shows them. They come from the drawing code, but until the script makes them,
re-take them by hand from those addresses when a design changes.

All names in the screenshots are made up: the `acme` repos `storefront`,
`orders_api`, `mobile_app`, `infra` and `fleet_firmware`, and the people alex,
sam, priya, jo and mei.
