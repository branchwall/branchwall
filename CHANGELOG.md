# Changelog

All notable changes to Branchwall. Versions follow [semantic versioning](https://semver.org/);
each release's entry becomes its GitHub release notes (see [docs/releasing.md](docs/releasing.md)).

## Unreleased

Changes waiting for the next release are in [changelog.d/](changelog.d/), one file per pull request; `make changelog` gathers them here when a release is cut.

## v0.4.1 (2026-12-30)

A fix for the TV: problem markers and labels stay in view on short branches and near the screen's edge.

### Fixed
- TV: a marker that signals a problem or waits for someone (conflict, blocked, changes requested, waiting for review) is no longer left out on a short branch, and no longer comes and goes as its time changes. Where its words do not fit it is drawn as an icon, and the branch name gets shorter instead. Ledger's up and down directions left out most of them.
- TV, Ledger: with branch names after the tip (`branch_label` "end"), a branch's CI badge and markers are drawn; they were missing.
- TV: "your turn 17m", "asleep 15m" and branch names no longer run past the edge of the screen when a branch ends near the end of its lane.

## v0.4.0 (2026-12-30)

One addition for programs that embed the server: a recorder for the wall's state. Nothing changes for a self-hosted server.

### Added
- For programs that embed the server: `Options.Recorder` is given the wall's state as it changes, with the privacy settings applied, so an embedder can record it, for example to show it later ([docs/embedding.md](docs/embedding.md#recording-the-wall)). Without a recorder nothing is recorded, and `branchwall-server` does not set one.

## v0.3.1 (2026-12-29)

### Changed
- Settings: the page has a new layout. A sidebar replaces the row of tabs: Repos, People, Display (with its Scene, Workers, Lanes, Markers, Screen and Animations sections one click away) and Packs, then Privacy, Updates and Status. The top bar says where you are, as in `BRANCHWALL / settings / display / lanes`. On a phone the sidebar folds into a menu under the top bar. Existing links to a page or section (`/settings/#display/lanes`) still work.
- Settings: when Branchwall is embedded in another service, that service's links (`SettingsLinks`) are in the sidebar, under **More**. The top bar stays on one row, with the theme switch at its right edge, at every width.

### Fixed
- TV: in Ledger with the scroll layout, when the lanes were shorter than the screen a dark band showed between the last lane and the footer, black across the light theme. The room under the lanes now has the board's own background.
- Settings: "Skip to content" moves to the content of the page you are on, instead of opening Repos.
- Settings: if you choose to stay on Display because of unsaved changes, the address keeps the section you were in.
- Shared style sheet (`/ui/branchwall.css`): on phones the theme switch is at the right edge of the top bar on pages with a row of links there, not beside the page's name.

## v0.3.0 (2026-12-26)

A new default TV style, Ledger, with no pixel art; a new look for the settings page with a Device / Light / Dark switch; and a choice of how the TV shows each session's operating system. Servers that never saved their Display settings move from Pipeworks to Ledger (see Changed).

### Added
- Settings page: a Device / Light / Dark switch in the top bar, on the sign-in screen too. Device follows the browser or system, as before; Light and Dark stick. The choice is kept in this browser only (each browser and device chooses for itself), not on the server. TV screens are not affected.
- TV: a third built-in style, Ledger, for offices that want the board to look like a tool
  rather than a game: no pixel art, smooth lines with rounded corners, commit dots, people
  as their initials on a disc in their colour, states, CI and pull request markers as flat
  chips, and a calm fade when a branch is deleted. Its lanes run in any direction (left to
  right, right to left, up or down), in landscape and portrait. It draws at the screen's
  own resolution with a bundled font (Inter, SIL Open Font License 1.1), so every TV looks
  the same. Dark by default, with a light theme for bright rooms. Pick it in Settings →
  Display → Scene (with its theme and direction), with `?style=ledger` (`&theme=light`,
  `&direction=up`), or from a TV's quick settings.
  It follows the setting for the operating system after a person's name: its own icons, the
  words `linux`, `win` and `mac` on a flat chip, or nothing.
- Display setting for how the TV shows the operating system each session runs on, after the worker's name: the icons as before (the default), a short word (`linux`, `win`, `mac`), or nothing. On the settings page under Display → Workers, per screen in the TV's quick settings, or with `?os=icons`, `text` or `none` in its address. The cloud on a remote session is not affected.

### Changed
- Settings page: a new look, warm stone and amber in light and graphite and amber in dark, with square status lights, denser ruled tables and small mono section labels. Light is now the default; the page turns dark when the browser or system asks for dark. The brand bar is light in the light scheme too. TV screens are unchanged.
- TV: Ledger is now the default style, dark, with its lanes left to right. A server whose
  display settings were saved at least once (any save on Settings → Display) keeps the style
  it saved, Pipeworks included. A server where Display was never saved was showing Pipeworks
  by default and shows Ledger after the upgrade. To go back, pick Pipes or Railway in
  Settings → Display → Scene and save, or add `?style=pipes` (or `?style=rail`) to one TV's
  address, or choose it in that TV's quick settings. Scene packs apply to Pipeworks and
  Branch Line only, so a board that uses one needs one of those styles.

### Fixed
- TV: on the states sheet (`?view=states`), the walking worker has a cell of its own, "On the move", with a track to walk on and what it means, instead of pacing over the key.

## v0.2.0 (2026-12-20)

Per-field privacy settings and a team policy, views for TVs that show only some repos, markers for the PR facts teams track, and scene packs that draw their own lines in any direction. The agent sends nothing about work outside the board's repos, and the server reads GitHub through a fixed list of calls.

### Added
- **Agent privacy settings.** `branchwall-agent privacy` chooses, per machine, which optional fields are sent: `remote` (SSH), `os`, `branch`, `unpushed`, `worker` (name), `detail` (thinking vs. working and helpers) and `folder`. `privacy minimal` turns them all off and `privacy all` turns them back on; `status` shows a `Fields:` line. The choice is kept across `join`, which also takes `--privacy minimal` or `--privacy-off <fields>`, and `BRANCHWALL_PRIVACY_OFF` sets it for install scripts. What is off is not read, not queued and not sent.
- **Team privacy policy.** Settings → Privacy → "What agents may send": unticking a field stops every machine in the team sending it. Agents pick it up with the repo list, and the server also drops the field from every event it receives, so older agents are covered. People can turn more off on their own machine, never less.
- **Views.** A TV can show a named set of repos instead of all of them, for example one TV per team. Make views on the settings page's Repos tab and open a TV with `/tv/?view=<name>`. Privacy settings apply in every view, and an unknown view shows a notice, never all repos. Embedders can assign a view to each display (`DisplayLooker`) and limit them with `Limits.MaxViews`.
- **Markers.** The TV shows the everyday facts of managing a project, in every style and direction: pull request labels as coloured badges; waiting for review (and for how long), approved, changes requested, merge conflicts, blocked, drafts and stale branches; a milestone signpost with progress and days left; release tags as stations or gauges; and a WIP sign when a repo has more open pull requests than its limit. Markers only use free room, so the layout does not change. Settings → Display → Markers chooses which show and which labels count. With the GitHub App subscribed to the *Pull request review*, *Label* and *Milestone* events they update straight away; no new permissions are needed. Embedders choose the kinds a server offers with `Limits.Markers`.
- **Scene packs that draw the lines.** With `scene.lines` a pack supplies the tiles for the trunk, branches, forks, merges and tips, and the TV lays the lanes out from them (docs/packs.md, "Lines"). `examples/packs/lines-example` is a small pack to start from.
  - **Any direction:** a pack declares its `directions` (right, up, down, left), and Display → Scene → Direction, the TV's quick settings or `?direction=` pick one. Up and down draw each repo as a column; names stay upright.
  - **Merges:** `.merging` tiles animate a merge, sweeping from the fork to the join, unless the screen asks for reduced motion. After a merge a pack can keep, fade or fill the branch (`after_merge`).
  - **Detail levels:** a pack can add sheets at 2, 3 or 4 image pixels per scene pixel (`scene.lines.detail`). A TV draws the highest level its screen shows at least 1:1 and fetches only that level; `?detail=1` caps it.
  - A pack can move the CI lamp off its own tip art (`scene.lines.lamp`).
- **Installers choose the AI tools:** `install-agent.sh --tool` and `install-agent.ps1 -Tool` take a comma list of `claude-code`, `codex` and `copilot`, passed to `join --tool`.
- **Server:** events may leave out `os` (the TV then draws no OS chip), and the agents' repo list says so (`"accepts":["no_os"]`). A new agent with `os` off sends nothing to an older server, and says why in `privacy` and `status`.
- **Security policy:** [SECURITY.md](https://github.com/branchwall/branchwall/blob/main/SECURITY.md) explains how to report a vulnerability, which versions get fixes and the safe harbour for good-faith research. [docs/security.md](https://github.com/branchwall/branchwall/blob/main/docs/security.md) describes what the agent sends, how releases are signed and how the server protects itself.

### Changed
- **Agent: work outside the board's repos is sent with no repo, folder name or branch**, as the install prompt promises. The TV shows such a session in the odd-jobs corner as "elsewhere". To keep showing the folder name and branch on a machine, run `branchwall-agent folders share` there (`folders private` undoes it).
- **Agent: running `join` again keeps the tools already hooked.** It updates exactly those and no longer adds newly found ones; for each one it leaves out it prints the command that adds it. A first join still hooks every tool it finds, and `--tool` always wins. `status` lists each tool as hooked, found but not hooked, or not found.
- **Agent: GitHub Copilot CLI counts as installed** only when `COPILOT_HOME` is set, `copilot` is on `PATH`, or `~/.copilot` holds `config.json` or `session-state/` (or a hook file of your own). A `~/.copilot` folder holding only `logs/` no longer does.
- **One shared look for every Branchwall page** (`web/ui/branchwall.css`, served at `/ui/branchwall.css`). The settings page follows the device's light or dark setting and gains a footer with links to what Branchwall sees, privacy and terms; dark looks as before.
- **Install scripts download the agent from GitHub Releases first.** Only if that fails do they use the server's own copy, and they say so. Both sources get the same checks (SHA-256, release signature, version). `--from` / `-From` still uses only the URL given.
- **GitHub: no more diffs.** Ahead/behind counts come from a GraphQL query that returns only counts and commit ids, and a branch head's date from the commit list, instead of endpoints whose answers carried file patches.
- Pack validation knows `directions` and `scene.lines`; packs without them work exactly as before.

### Fixed
- Agent: after a reinstall or a manual swap, `status` no longer shows the replaced binary's last update check. Joining a different server also clears the last server's update check and policy.
- Agent: `leave --tool copilot` also removes the `~/.copilot/hooks` folder when `join` created it and it is empty, and the agent no longer keeps a backup of its own Copilot hooks file.
- Privacy: the privacy page and the settings page's privacy statement now say exactly what the server keeps from GitHub, what the agent reads on the machine without sending, what the public listener serves and what the server log records.

### Security
- GitHub: the server calls only a fixed list of GitHub API endpoints and refuses any other request before it is sent, so it can never read file contents, trees, blobs, archives or diffs. The list, with the reason for each call, is in `pkg/github/README.md`.

## v0.1.3 (2026-12-17)

Portrait TVs, a screen-size picker for the settings page's previews, and one live stream per display for servers that embed Branchwall.

### Added
- TV: a portrait layout for screens hung on their side, in both styles. Lanes are shorter
  and more of them fit on a screen (7 instead of 4), sessions in a lane can climb up to two
  extra rows instead of going unshown, the header takes two rows, and the odd-jobs yard sits
  above the recent events. It is chosen by the screen's shape; `?orientation=portrait` or
  `landscape`, or the screen's quick settings, fix it. Text on a portrait 1080p or 4K TV is
  now as big as on a landscape TV of the same width (before, it was about a third to a half of that).
- Embedding: `Limits.OneStreamPerDisplay`. With per-display credentials (`Options.Displays`),
  each display holds one live TV stream: a newer stream from the same display ends the older
  one, so a reloading TV takes its own place and one display link cannot run several screens.
  The replaced stream gets `event: replaced`. Off by default; self-hosted servers are unchanged.
- TV: a stream replaced that way shows "This display is open on another screen", stops polling
  and tries again about a minute later instead of reconnecting at once.
- Settings: every TV preview (animations and art packs) has a Screen picker: 720p, 1080p
  (also at 125% and 150% display scaling), 1440p, 4K (also at 200%), 8K, ultrawide and
  portrait. The preview draws the board as a TV of that size and scaling would, with the
  same zoom and whole-number pixel scale, shrunk to fit.
- Embedding: `Options.SettingsLinks` adds links to the settings page's header, next to
  Sign out (for example a hosted service's billing and display pages); `GET /admin/api/me`
  carries them as `links`. See docs/embedding.md, "Settings page links".

### Build
- The screen-size test (`make tv-sizes`) and the new settings preview check (`make settings-preview`)
  run in CI with no known gaps left: every tested size, both styles and both orientations pass.

## v0.1.2 (2026-12-17)

Art pack files now need the TV key, the TV looks right on 1440p and scaled screens, and two new hooks for servers that embed Branchwall.

### Added
- `Options.Displays`: an embedder can give every TV its own credential instead of the one TV key. `Displays.Display` says which display a `?key=` or `bw_tv` cookie belongs to (asked on every TV request and every minute for an open stream), `Server.DisconnectDisplay` ends a revoked display's open streams, `SetTVCookie` sets the TV cookie from the embedder's own routes (display links, device-code pairing), and an optional `DisplayPairer` sends an unpaired TV page to a pairing page. Without `Displays` the TV key works as before. See docs/embedding.md, "Displays".
- `server.Authorizer`, an optional `Auth` extension for per-route authorisation: after `Check`, the server asks it about every admin route (except `me` and `logout`) with the route's pattern, whether it writes, and the person it acts on, including the owner of a token for `/admin/api/tokens/{id}` routes. An embedder can let team members manage their own machines' tokens and nothing else. Without it, `Check` alone decides, as before. See [docs/embedding.md](docs/embedding.md#auth).

### Changed
- **Art pack files need the TV key.** With `--tv-key` set, `GET /packs/<id>/<file>` (a pack's `pack.json` and pictures) now needs the key, like the TV page and its state: the `bw_tv` cookie the TV page gets on its first load with `?key=`, or `?key=` itself. Before, anyone who could reach the server and guess a pack id could read the pack, including its name. A request without the key, or with a wrong one, gets 401 whether the pack exists or not. TVs opened with the key and the settings page (which gets the TV cookie when you sign in) keep working with no change; a script or page of your own that fetches pack files must now send the key. Pack files also answer only to the host names in `--allowed-hosts` (and the other known names), like the TV page, and are sent `Cache-Control: private, no-cache` so shared caches do not keep them. Without a TV key nothing changes: the pack files are as open as the board. With `Options.Displays`, pack files take the same display credential as the state.
- TV: on 1440p screens (2560×1440, and ultrawides 1440 pixels tall) automatic zoom stops at ×3, as its description says, instead of ×2. Text there is half as big again when the board is zoomed out to fit more repos; a busy board may need one more page. Zoom 2 (Settings → Display → Zoom) keeps the smaller text and more lanes per page.

### Fixed
- TV: the page has an icon (the settings page's), so browsers no longer ask for `/favicon.ico` and log a 404 console error on every TV.
- TV: with display scaling such as 125%, the scene is drawn at a whole number of screen pixels per scene pixel, so the pixel art stays even and fills the screen (Pipeworks on a 1080p screen at 125% was 2.5 pixels per scene pixel and left a border).

## v0.1.1 (2026-12-16)

Fixes and small changes after the first release.

### Changed
- The Windows install script no longer adds the agent's folder to the user `PATH`. Nothing needs it there: hooks call the agent by its full path, and the script prints commands with that path. `-Uninstall` still removes the folder from `PATH` for installs that added it.
- `branchwall-agent join` says why it hooks each tool (for example "found ~/.claude") and lists the supported tools it skipped as not installed. `join <server> --tool codex` on a machine already joined to that server adds the tool with the saved token, without a new token or code, and keeps queued events. ([#12](https://github.com/branchwall/branchwall/issues/12))

### Fixed
- `branchwall-agent update` moves a pre-release or development build to its release (`v0.1.0-dev.…` → `v0.1.0`), and `update --version vX.Y.Z` replaces a self-built binary with the official build of the same version. The settings page and the server's own update notice use the same order. ([#17](https://github.com/branchwall/branchwall/issues/17))

### Build
- Built with Go 1.27.5 (was 1.26.0). Building from source needs Go 1.27 or later.

## v0.1.0 (2026-12-16)

The first release.

### Server and TV board
- `branchwall-server`: one Go binary that serves the TV page and the settings page, keeps its data in SQLite, and streams live state to TVs.
- Two scene styles, Pipeworks and Branch Line: one lane per repo with its branches, pull requests, CI status and the people working on them.
- Workers walk between the odd-jobs yard and the lanes; merged branches get a water or train animation, deleted branches fall apart or fade, idle ones gather cobwebs.
- Display settings for layout (rotating pages or a slow scroll), zoom in quarter steps, snow, lane text, history and animations, with per-screen quick settings on the TV.
- Art packs: upload worker and scenery sheets, including a Christmas Pipeworks pack with snow.
- Repos can be disabled without removing them.
- Privacy controls: show each person as a name, initials, a pseudonym or an anonymous worker; hide people, repos and branch names; a Privacy tab that says plainly what Branchwall collects. The server applies them before anything reaches a TV.
- The TV header can show each person's session count, just the total, or nothing.
- Service status on the TV: an offline banner that pauses and dims the board, GitHub health chips, "board not updating" and clock-mismatch warnings, and notices from the admin or the hosting provider.
- History retention: `--retention 30d` deletes older ticker lines and last-seen data. No limit by default.
- Self-hosted servers show when a newer release exists; they never install anything.

### GitHub
- Sync through a GitHub App or a read-only token, driven by verified webhooks with polling as a fallback.
- About 4× less memory per workspace: answers are cached decoded, unchanged repos skip the rebuild, polls are spread out, and one HTTP client is shared.
- Embedders serving many customers from one GitHub App can scope each source to its customer's installations (required for multi-tenant use).

### Agent
- `branchwall-agent` hooks Claude Code, Codex CLI and GitHub Copilot CLI and sends session events to the server; observe only, with an offline queue.
- Shows work that exists only on someone's computer: local branches and unpushed commits.
- Join a server with a one-use code; `status`, `name`, `pause`/`resume` and `leave` commands.
- Install scripts for Linux, macOS and Windows that check the download's SHA-256 and its release signature. Served by the server, one command installs and joins: `curl -fsSL https://<server>/install.sh | sh -s BWJ-…`, with a one-use join code from the "Add a machine" panel, so the token is never shown.
- Auto-update: the agent checks about daily and replaces itself only after the release signature, the checksum and a test run pass, keeping the previous binary for `update --rollback`. Self-built agents are never replaced automatically. Admins choose auto, notify or off, and can pin a version.
- Transparency: `branchwall-agent log` shows the exact data sent; `status` shows the build, commit and binary checksum; the settings page shows each agent's version and whether it is an official build.
- `branchwall-agent hide` / `show` to leave the board while still running.

### Running it
- Docker image, systemd unit, compose file with Tailscale, and a public listener that serves only the agent endpoints.
- Embedding API (`pkg/server`) with Store, Auth and PackStore interfaces.

### Releases
- Reproducible builds, signed `checksums.txt` (`checksums.txt.sig`) and GitHub build provenance for every binary and the image.
- Apache License 2.0. Every release and the image include `LICENSE`, `NOTICE` and `THIRD_PARTY_LICENSES.txt` (the licences of everything built into the binaries).
