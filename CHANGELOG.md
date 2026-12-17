# Changelog

All notable changes to Branchwall. Versions follow [semantic versioning](https://semver.org/);
each release's entry becomes its GitHub release notes (see [docs/releasing.md](docs/releasing.md)).

## Unreleased

Changes waiting for the next release are in [changelog.d/](changelog.d/), one file per pull request; `make changelog` gathers them here when a release is cut.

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
