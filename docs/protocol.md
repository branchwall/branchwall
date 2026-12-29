# Protocol and interfaces

The Go types in `pkg/protocol/protocol.go` are the source of truth. This page describes them and the other edges between parts. Change both together.

## Repo layout

| Path | What | Language |
|---|---|---|
| `pkg/protocol` | shared wire types and validation | Go |
| `cmd/branchwall-agent`, `internal/agent` | the agent binary | Go, stdlib only |
| `cmd/branchwall-server`, `pkg/server` | the server | Go, stdlib only |
| `pkg/server/sqlitestore` | the default data store, one SQLite file | Go, stdlib + `modernc.org/sqlite` |
| `pkg/github` | GitHub source (App or personal access token), implements `protocol.RepoSource` | Go, stdlib only |
| `pkg/packs` | art pack validation and the packs folder | Go, stdlib only |
| `web/` | TV page (`web/tv`) and settings page (`web/settings`), embedded in the server by `web/embed.go` | plain JS, no build step |
| `deploy/` | Dockerfile, compose file, systemd unit, install scripts (also embedded in the server) | |
| `examples/packs/` | the template art pack | |
| `tools/` | release tagging and signing, screenshot and pack-export scripts, the Christmas pack generator, publish and reproducibility checks | Go, Node, Python, shell |

Go module: `github.com/branchwall/branchwall`. One `go.mod` at the root. Add no new dependencies without agreement. Packages under `pkg/` may be imported by other modules (see [embedding.md](embedding.md)); `internal/agent` is private to the agent binary.

## Agent → server

`POST /api/v1/events` with `Authorization: Bearer <token>` and an `EventBatch` body:

```json
{"v":1,"events":[{"session":"<64 hex>","kind":"tool","repo":"github.com/acme/storefront",
  "branch":"feat/product-list","os":"linux","remote":true,"at":"2026-12-10T14:32:05Z"}]}
```

- `agent` is the AI tool: `claude-code` (assumed when missing), `codex`, `copilot` or `other`. The session carries it, so the TV can draw each tool with its own worker design.
- `kind` is one of `session_start`, `prompt`, `tool`, `permission`, `stop`, `subagent_start`, `subagent_stop`, `session_end`. The agent maps hook names to these. Tool names and notification text are never sent.
- `repo` is sent only if it is on the list from `GET /api/v1/repos`, and then with `branch` and `unpushed`. For any other working folder the agent by default sends none of `repo`, `folder`, `branch` and `unpushed`: the event says only that a session is active elsewhere, and the server shows it as an odd job with no folder (the TV labels it "elsewhere"). Only when the person opted in on the machine (`branchwall-agent folders share`, config `share_folders`) does the agent send `folder`, the last element of the working folder, with `branch` and `unpushed` when it is a git repo. Never `repo` and `folder` together. Agents up to v0.1.3 always send `folder` and `branch` for other folders; the server accepts both forms, and an older server accepts an event with neither (all three fields are optional).
- At most 64 KiB and 200 events per request. The server rejects unknown fields, bad values and oversized bodies (400 or 413), a bad or revoked token (401) and more than 20 requests a second per token (429). When the server's data store cannot check the token (an outage) the reply is 503 with `Retry-After`, never 401, so the agent keeps its queue and its token. Errors have the body `{"error":"…"}`. Success is 202 `{"accepted":n}`.
- A `repo` that is not, or is no longer, on the server's list is not an error. The server turns it into `folder` (the repo's name) and shows the session as an odd job. This keeps a queued backlog from being rejected after a repo is removed.
- The agent sends its offline queue oldest first, split to fit the limits. On 400 or 413 it drops those events. On 401 or 403 it stops sending until the next `join`. Anything else (429, 5xx, no answer) keeps the queue for the next try.
- `name` is optional: the worker's own name, e.g. `"Bret"`. 1–24 Unicode letters and digits, spaces, `.`, `-`, `_` and `'`, with no leading, trailing or double spaces (`protocol.NormalizeName`; the agent and server share it). Anything else is 400. The agent sends the chat title's `[...]` name when `chat_names` is on and one is found, else the machine's default from `branchwall-agent name`, else nothing. It sends it on every event, so a restarted server (sessions are in memory) learns it again from the next event. The chat title itself is never sent.
- `unpushed` is optional (0 when left out): how many commits on `branch` are not on the `origin` remote as last fetched, 0 to 99 (`protocol.MaxUnpushed`); only with a `branch`. The agent counts them from the files under `.git` (refs, loose objects and packs; it never runs git), giving up after about 60 ms. The newest event's count is the session's `unpushed` in the state, and the TV draws those commits, and branches GitHub does not have, in pale blue with a `↑3` / `local` tag.
- `os` is left out, and `remote` is always `false`, when the person turned those fields off on the machine (`branchwall-agent privacy`, below). The server accepts an event without `os` and the session then has `"os":""`, so the TV draws no OS chip. Servers before this change require `os` (400 without it), so the agent leaves it out only for servers whose repo list says `"accepts":["no_os"]`, and otherwise sends nothing while `os` is off.
- **Per-machine privacy settings** (`branchwall-agent privacy`, config `privacy_off`, env `BRANCHWALL_PRIVACY_OFF`): the person can turn off `remote`, `os`, `branch` (and with it `unpushed`), `unpushed`, `worker` (`name`; chat titles are then never read), `detail` and `folder` (the `folders` switch). With `detail` off the agent sends `prompt` as `tool` and drops `subagent_start` and `subagent_stop`; `permission` is kept. The agent applies the settings when it builds the event and again when it sends the queue. The server is never told the settings. Every field but `os` has always been optional, so these events are accepted by every released server (checked against v0.1.0). See [privacy.md](privacy.md#choosing-what-your-machine-sends).
- `hidden` is optional (left out when false): the person asked to keep this machine's sessions off the TV (`branchwall-agent hide`; `show` undoes it). The server accepts and tracks the event as usual but leaves the session, the branch it would add and its ticker lines out of the state. The newest event decides, so `show` takes effect with the next hook. Admins can hide a person for every machine on the settings page (see Privacy below).
- The agent sets `agent` from the tool whose hook fired (`claude-code`, `codex` or `copilot`; see `internal/agent/TOOLS.md` for the Codex and Copilot CLI mappings). For tools other than Claude Code the hashed id is prefixed with the tool's name, so two tools never share a session.
- Claude Code hook mapping (see `internal/agent/HOOKS.md`): `PostToolUseFailure` also counts as `tool`, and `StopFailure` as `stop`. `Notification` is used only for `permission_prompt` (→ `permission`) and `idle_prompt` (→ `stop`).

`GET /api/v1/repos` → `{"repos":["github.com/acme/storefront", ...],"chat_names":false,"agent_min":"0.1.0","accepts":["no_os"]}`. `accepts` lists what this server's event decoder takes beyond the original protocol (`protocol.AcceptNoOS`: events may leave out `os`); older servers leave it out, and agents save it as `server_accepts`. `collect_off` (left out when empty, and by older servers) is the team policy from the privacy settings: optional fields no agent may send; agents add them to their person's own choice and save them as `policy_off`. `chat_names` mirrors `display.chat_names`: whether the agent may look for a `[Name]` in chat titles. The agent refreshes this reply about once an hour (and on `join`), so turning the setting on or off reaches machines within the hour.
`GET /api/v1/whoami` → `{"person":"alex","name":"Alex"}`, which `join` uses to check the token.

### Agent version

Every agent request carries `X-Branchwall-Agent: <version> <os>/<arch>`, e.g. `v0.4.1 linux/amd64` (`protocol.FormatAgentHeader`/`ParseAgentHeader`; version `[A-Za-z0-9][A-Za-z0-9._+-]{0,39}`, os and arch Go names), or the version alone when the person turned `os` off (every released server accepts that and records no platform). The server records it per token (straight away when it changes, otherwise with the once-a-minute last-seen write) and ignores a missing or malformed value. Every authenticated agent reply carries `X-Branchwall-Agent-Min: <version>`, and `GET /api/v1/repos` repeats it as `agent_min`. The minimum is `protocol.MinAgentVersion` or `--min-agent-version`. Versions compare by `major.minor.patch` only (`protocol.CompareVersions`): `v0.4.1-rc.1` and `v0.4.1-3-gabc` count as `0.4.1`, and `dev` or a bare commit is never outdated.

Agents also send `X-Branchwall-Agent-Build: <source> [<commit>]`, e.g. `official 3f9c2a1b7d0e`: `source` is `official` (built by the release workflow) or `self-built`, `commit` the first 12 hex digits of the commit (`protocol.FormatAgentBuildHeader`/`ParseAgentBuildHeader`). The server stores it with the version (a change is recorded at once) and ignores a missing or malformed value. It is the agent's own claim: a badge on the settings page, not a proof.

### Agent updates

A server started with `--agent-dist DIR` (or given `Options.AgentDist`, any `fs.FS`) hands out agent releases. The layout is one folder per release, named by its version, holding the release assets as published:

```
DIR/v0.5.0/branchwall-agent_linux_amd64
DIR/v0.5.0/branchwall-agent_darwin_arm64
DIR/v0.5.0/branchwall-agent_windows_amd64.exe
DIR/v0.5.0/checksums.txt
DIR/v0.5.0/checksums.txt.sig
```

A folder is used only when `checksums.txt.sig` (base64 of an Ed25519 signature over the exact bytes of `checksums.txt`) verifies with the release key (`buildinfo.VerifyChecksums`) and the version `checksums.txt` names (its `# version: v0.5.0` line, which the signature covers) is the folder's name, and then only the `branchwall-agent_*` binaries whose sha256 matches `checksums.txt`. Unsigned folders, bad signatures, a signed version that is not the folder's, mismatched binaries and folders not named like a version are skipped with a warning in the log. Other files (the server binaries) are ignored. The folder is re-read at most once a minute, and on the settings page's Rescan. "Newest" means the highest `major.minor.patch` without a suffix: `v0.6.0-rc.1` is only used when pinned or asked for.

`GET /api/v1/agent/update?os=linux&arch=amd64&version=v0.4.1&source=official[&want=v0.5.0]` with the agent token (so it gets its workspace's policy; 400 for a malformed `os`, `arch`, `version`, `want` or `source`) → 200:

```json
{"mode":"auto","pinned":"","latest":"v0.5.0","version":"v0.5.0","update":true,
 "reason":"v0.5.0 is available (this agent runs v0.4.1)",
 "asset":"branchwall-agent_linux_amd64","sha256":"<64 hex>",
 "url":"https://branchwall.example/api/v1/agent/download/v0.5.0/branchwall-agent_linux_amd64",
 "checksums":"<checksums.txt, exactly>","signature":"<checksums.txt.sig, base64>"}
```

- `version` is the release the agent should run: `want` when given, else the policy's pin, else `latest` (the newest release with a binary for the platform). The file fields are left out when there is none, and `reason` says why.
- `update` is true when the agent is not on `version` and moving is allowed: `version` is newer, or it was pinned or asked for (then it may be older), or the agent's version is not a release (`dev`). Versions are ordered by semver: a pre-release or development build ranks below its release (`v0.5.0-rc.1` and `v0.5.0-dev.abc` before `v0.5.0`), and a `git describe` build after a tag (`v0.5.0-3-gabc1234`, `v0.5.0-dirty`) above it. Asking for the agent's own version (`want`) gives `update` true unless `source` is `official`, so a self-built binary can be swapped for the official build of the same release. The agent still applies `mode`, its own settings and, for automatic installs, its source; see `internal/agent/README.md#updates`.
- `url` uses `--public-url` when set, else the address the request came to. The agent fetches any `/api/v1/agent/download/…` path from the server address it joined, whatever host `url` names (behind a proxy the server may only know an internal one), and follows other absolute URLs (a mirror) as they are; the signature check makes the source irrelevant to safety.
- A server without `--agent-dist` answers 200 with `"update":false`; a 404 the agent reports as "does not offer agent updates".

`GET /api/v1/agent/download/<version>/<asset>`, no token (release files are not secret, and agents check the signature), serves `checksums.txt`, `checksums.txt.sig` and the verified agent binaries of a loaded release; anything else is 404. `<version>` may be `latest`: the answer is a `302` to the same file under the concrete version (`Location: ../v0.5.0/<asset>`, relative, `Cache-Control: no-store`), resolved the same way for every file: the pin when there is one, else the newest valid release overall (no pre-releases). So a binary and `checksums.txt` fetched through `latest` always come from one release. When that release has no binary for the platform the answer is `404` saying so, not an older release's binary; ask for that older version by name. `latest` with anything but an agent binary, `checksums.txt` or `checksums.txt.sig` is `404`. More than 30 downloads a minute from one client address get 429. So `install-agent.sh --from https://branchwall.example/api/v1/agent/download/latest` (or `/v0.5.0`) installs from the server (curl `-L`, wget and PowerShell's `Invoke-WebRequest` follow the redirect); the script checks the sha256 against `checksums.txt` as it does for GitHub.

The policy (`protocol.AgentUpdatePolicy`) is workspace-wide: `mode` is `auto` (the default), `notify` or `off`, and `pin` an optional version. It is kept by a Store with the optional `AgentUpdateStore` extension (the SQLite store: meta key `agent_update`) and edited through `/admin/api/agent-update`.

| Mode | What agents do |
|---|---|
| `auto` | Official agents install `version` on their own at their daily check. Self-built agents only note "update available". |
| `notify` | Agents check daily and note "update available" in `branchwall-agent status`; people run `branchwall-agent update`. |
| `off` | Agents install nothing on their own; `branchwall-agent update` by hand still works. |

### Server update notice

`branchwall-server` looks for a newer release of itself at most every 12 hours (the first check a minute after start) at `--update-feed` (default `https://api.github.com/repos/branchwall/branchwall/releases/latest`; any URL serving that JSON shape: `tag_name`, `html_url`, `draft`, `prerelease`). Drafts, pre-releases and anything not newer than the running version are ignored, and a server whose version is not a release (`dev`) does not check. Failures, such as the 404 a private repo gives without a token, are logged at debug level and change nothing. A newer release shows on the settings page as "Branchwall vX is available (you run vY)" with a link to `html_url` (https only). Nothing is downloaded or installed. `--update-check=false` (`BRANCHWALL_UPDATE_CHECK=off`) turns it off; servers built through the embedding API leave `Config.UpdateFeed` empty and never check.

### Join codes

`POST /api/v1/join` with no token and `{"code":"BWJ-XXXX-XXXX-XXXX"}` swaps a one-use join code for the agent token: 200 `{"person":"alex","name":"Alex","label":"laptop","token":"bw_…"}`. With `"check":true` it only answers who the code is for, without the token, and leaves the code unused (`join --dry-run`). An unknown, used or expired code is 404, a malformed one 400, more than 10 tries a minute per address (an IPv6 /64 counts as one address), or more than 60 failed tries a minute overall, 429, and a data store outage 503.

- A code is `BWJ-` and 12 characters of Crockford base32 (60 random bits). Case, dashes and spaces are ignored, and O, I and L read as 0, 1 and 1 (`protocol.NormalizeJoinCode`).
- A server embedded in a multi-workspace host may add a route: `BWJ-<ROUTE>-XXXX-XXXX-XXXX`, ROUTE being 1 to 16 of A-Z and 0-9 (`Options.JoinCodePrefix`), so the host can pick the workspace from the code (`protocol.JoinCodeRoute`). The route must stay a separate part when typed; it is not part of the secret. A server answers 404 to a code with another route (or none). Self-hosted servers use no route.
- It belongs to one token, lasts 30 minutes (`protocol.JoinCodeTTL`) and works once. Redeeming it gives the token a new secret in the same transaction, so the old secret stops working. A new code for a token replaces the old code; revoking the token deletes it.
- The store keeps only a SHA-256 of the code. Codes need a store with `JoinCodeStore` (the SQLite store has it); without one the route is 404 and the settings page puts the token in its prompt instead.

### How the server turns events into a session

| kind | state | other effect |
|---|---|---|
| `session_start` | `yourturn` | session appears |
| `prompt` | `thinking` | |
| `tool` | `working` | |
| `permission` | `waiting` | ticker: "<name>'s session needs approval in <nick>", or "… needs approval elsewhere" for a session with no repo or folder (none when `hidden`, when the session ends in the same batch, or past 4 a minute for one person) |
| `stop` | `yourturn` | |
| `subagent_start` / `subagent_stop` | unchanged | subagents +1 / −1, floored at 0 |
| `session_end` | — | session removed |
| no events for 30 min | `asleep` | ticker: "<name>'s session went to sleep" (none when `hidden`) |
| no events for 8 h | — | session removed |

- Events are ordered by `at`; equal times keep arrival order. An event older than the session's last event changes nothing except the sub-agent count (counts are deltas, so order doesn't matter there). A late queue flush never moves a session backwards.
- Repo, folder and branch come from the newest event.
- Bidirectional controls (U+202A–U+202E, U+2066–U+2069, U+200E, U+200F, U+061C) and zero-width characters (U+200B–U+200D, U+2060, U+FEFF) are taken out of folders and branches as they arrive (a folder left empty becomes `?`), out of people's names, repo nicknames and token labels when an admin saves them, and out of GitHub's branch and tag names and ticker lines before they reach the TV (`protocol.StripInvisible`), so no name can be made to read as another.
- The session's name is the newest non-empty `name`. An event without one keeps the name it had (an older event only fills an empty name). So clearing a name on the agent side shows on the TV only for new sessions or after the server restarts.
- A `session_end` leaves a marker for 10 min after the server receives it, so a late flush (an event sent before the end but delivered after it) cannot bring the session back. A newer event can. The server keeps at most 200 markers per person and 5,000 in all, dropping the oldest; deleting a person drops theirs.
- Revoking a token removes the sessions it last reported at once.
- Clock skew: the newest event in a batch is the hook that just fired. If it is more than 5 min from the server's clock, the whole batch is shifted by that amount, keeping order and spacing.

## Server → TV

- `GET /api/v1/state` returns one `State`.
- `GET /api/v1/stream` is Server-Sent Events. It sends `event: state` with a full `State` as `data` on connect and on every change, with `id:` counting the server's state pushes, and every 20 s `event: ping` with `data: {"t":"<server time, RFC 3339>","seq":<the newest state's id>}`. A TV whose last state id is below `seq` for a while missed one; `t` lets it compare clocks. Pages that do not listen for `ping` ignore it. The page reconnects with backoff when the stream drops. At most 50 streams are open at once (503 beyond), and at most 4 from one client address (an IPv6 /64 counts as one): a fifth closes that address's oldest stream, so one client cannot take every slot.
- With per-display credentials and one stream per display (an embedder's choice: `Limits.OneStreamPerDisplay`, [embedding.md](embedding.md#displays)), a newer stream from the same display ends the older one, which is sent `event: replaced` with `data: {}` just before it closes. A TV that gets it should not reconnect at once (that would knock the other screen off in turn): the TV page shows "This display is open on another screen", stops polling and retries the stream once after about a minute. Pages that do not listen for `replaced` see an ordinary dropped stream.
- `health` (left out when the server has no repo source, and in state-file mode) is how the server's own parts are doing: `{"status":"degraded","components":[{"id":"github","name":"GitHub sync","status":"degraded","since":"2026-12-10T10:42:00Z","message":"GitHub sync failing"},{"id":"webhooks","name":"GitHub webhooks","status":"ok"}]}`. `status` (both levels) is `ok`, `degraded` or `down`; the top one is the worst component's. `since` (left out when unknown) is when the component entered that status. `message` is a short fixed phrase safe for a wall screen, never an error body, URL or secret: for GitHub, `GitHub rate limit reached`, `GitHub sign-in refused`, `Can't reach GitHub`, `GitHub is having problems`, `GitHub access denied`, `GitHub App not installed on a repo`, `Repo not found on GitHub`, `GitHub sync failing`, `GitHub sync stalled` (nothing synced for a while, no errors), `GitHub sync stopped`, and `Webhooks not arriving`. A missing `health`, or one a TV does not understand, means healthy. The TV shows each component that is not `ok` as a chip: "GitHub sync failing since 10:42", amber, red when `down`.
- `notices` (left out when none are showing) are messages from whoever runs the server, most severe first, then newest: `[{"id":"maint","severity":"warning","text":"Maintenance at 5pm","link":"https://…","start":"…","expires":"…"}]`. `severity` is `info`, `warning` or `outage`; `text` is 1–140 characters on one line; `link` (optional) is for the settings page, the TV does not show it; `expires` is left out for "until removed". The server sends only notices whose `start` has passed and whose `expires` has not, and pushes a new state when one starts or expires; the TV checks the times again with its own clock. The TV shows the most severe warning or outage as a strip along the bottom (several of the same severity take turns) and info notices as a small chip. Notices come from the embedder (`Server.SetNotices`, [embedding.md](embedding.md#service-status-and-notices)) and from admins (`POST /admin/api/notices`).
- `display.offline_after` (left out when 0, meaning 60) is how many seconds a TV that can't reach the server waits before its "Board paused" banner and dimming (10–3600); a page's `?offline_after=` and its quick settings override it. See [web/tv/README.md](../web/tv/README.md#connection-and-status).
- `State` is semantic, not positional. The TV page works out lanes, branch heights and commit positions itself.
- Each repo in `repos` carries `max_branches` from the repo settings (1–7; left out when 0, meaning the TV's default of two rows). It is not called `branches`, because that is the repo's branch list.
- Each session has `name` (left out when empty): the worker's own name, resolved by the server as the session's event name, else the name set on the token in settings, else empty. The TV shows it in place of the person's name when set; `people[session.person].name` is still there for the helmet colour and ticker.
- `display.chat_names` (left out when false) says whether chat-title names are on.
- `display.layout` (left out when empty, meaning `pages`) is how the TV shows more repos than fit on one screen: `pages` rotates screens every 20 s, `scroll` puts every repo in one column and scrolls it slowly up and down. `display.show_cursor` (left out when false) shows the mouse pointer over the TV page. `display.zoom` (left out when 0, meaning automatic) forces the TV's scale, 0.25 to 8 device pixels per scene pixel in steps of 0.25 (below 1 the art is shrunk and smoothed); a TV page's `?zoom=` overrides it.
- CI values are `""`, `pending`, `pass` and `fail`.
- The privacy settings (below) are already applied: what they hide is not in the state at all.
- `view` (left out for all repos) names the view the state shows (below). Both routes take `?view=<name>`.

### Views

A view is a named subset of the workspace's repos that a TV can show instead of all of them, for example `platform` on the engineering TV and `mobile` by the mobile desks (`server.View`, kept by a store with `ViewStore`, set on the Repos page of the settings, `GET/PUT /admin/api/views`). `GET /api/v1/state?view=platform` and `GET /api/v1/stream?view=platform` give that view's state; the TV page passes its own `?view=` on (`/tv/?view=platform`). Without `?view=`, or with an empty one, a TV gets all repos, as before.

- **What a view shows**: the lanes of its repos (in the repo list's order), the sessions in those repos, and the ticker lines about them (lines with that `repo`). No odd jobs: sessions outside the listed repos, and their ticker lines, show only on TVs with all repos. `people` stays the whole workspace's, so a person keeps their name and colour whichever TV they are on; the TV's header counts only the sessions the state has, so its counts are the view's.
- **Display settings are the workspace's**: `display` (style, scene, direction, markers…) is the same in every view, and a view's lanes carry the same marker facts (`milestones`, `pr.labels`…) as on all repos. A TV's quick settings change only that screen's look and cannot pick a view.
- **Privacy applies in every view.** The view's filter runs on top of the privacy settings, never instead of them: a hidden repo listed in a view has no lane there either, and a hidden person has no sessions on any TV.
- **A repo can be in several views**, and a view may be empty (no lanes, an empty board saying "No repos in the view … yet").
- **Unknown view**: a name that is not a view (never was, was deleted or renamed, or views are off) gets a state with nothing in it, no lanes, sessions, ticker lines or `people`, and a warning notice with id `view-unknown`: "This screen asks for view 'x', which does not exist. Check its link or its display in Settings." (the name is left out when it could not be a view's name at all). Never all repos. The TV shows the notice strip and, on the empty board, "This screen's view does not exist."
- **An embedder's assignment wins.** With an embedder's per-display credentials that carry a view (`DisplayLooker`, [embedding.md](embedding.md#views)), a display shows the view it was assigned (or all repos, when it was assigned none) and its `?view=` is ignored: the person at the TV cannot switch it or widen what it shows. When the assignment changes, its open stream ends (at once with `Server.DisconnectDisplay`, else within a minute) and the TV reconnects to the new view. A settings-page preview pass is not a display: its `?view=` counts.
- **Names**: 1 to 32 of `a-z`, `0-9` and single `-`, starting and ending with a letter or digit (`server.ValidViewName`). `all`, `tv`, `guide` and `states` are reserved: the first is what the settings page calls no view, the others are the TV page's own `?view=` modes (`/tv/?view=guide`, `?view=states`), which keep their meaning.
- **Cost**: the server builds and encodes one state per view that an open stream shows, and sends every stream of that view the same bytes, so the work grows with the number of views in use, not of TVs.
- **Limits**: at most 20 views (`Limits.MaxViews`; an embedder may set fewer, or turn views off). State-file mode has no views.

### Markers

Facts the GitHub source already reads with its read-only permissions, for the TV to draw as markers (milestone signposts, release stations, label badges, review and status signs). Every field is new in protocol 1 and left out when empty, so `v` stays 1: an older TV ignores them, and a newer TV with an older server draws no markers.

- `repos[].git.milestones`: up to 10 open milestones of the repo's open PRs, soonest due first, then undated ones by number: `{"number":12,"title":"Spring launch","due":"2026-12-14T08:00:00Z","open":7,"closed":12,"state":"open"}`. `open` and `closed` count the milestone's issues and PRs together (GitHub's numbers). `due` is left out when it has none.
- `tags[].release` (left out when false): the tag has a published, non-draft GitHub release among the newest 10. `tags[].prerelease`: that release is a pre-release.
- `branches[].pr` gains:
  - `labels`: `[{"name":"priority: high","color":"#d93f0b"}]`, in GitHub's order, after the board's label filter (below).
  - `milestone`: the number of its milestone in `milestones` (0: none).
  - `review`: `requested` (a reviewer or team is asked and none has decided), `approved`, `changes` (changes requested), or left out for none. The latest decision of each reviewer counts (a dismissed review clears it; comments don't count); a reviewer asked again counts as not decided yet; any `changes` wins over approvals.
  - `conflict` (left out when false): GitHub says the PR cannot merge cleanly (`mergeable_state` `dirty`).
  - `blocked` (left out when false): the PR has one of the board's blocking labels. Set by the server, so it works even when labels are not shown.
  - `opened`, `updated`: when the PR was opened and last updated. `waiting_since`: when the PR started waiting for review (the newest of: opened, the last review, the head commit), left out for drafts and approved PRs.
  - Review, conflict and `waiting_since` cost two calls per PR, so the source fetches them only for the 30 most recently updated open PRs of a repo; the others have just labels, milestone, draft and the times.
- `display.markers` (left out when all defaults), set on the settings page's Display → Markers: `{"off":["stale"],"labels":["priority:*"],"hide_labels":["dependencies"],"max_labels":2,"blocked_labels":["blocked"],"milestone":"next","stale_days":14,"wip_limit":5}`.
  - `off`: marker kinds not to draw: `milestone`, `release`, `labels`, `review`, `draft`, `conflict`, `blocked`, `stale`, `wip`. The server also adds the kinds it does not offer (`server.Limits.Markers`) and leaves their facts out of the state.
  - `labels` (show only these; empty: all) and `hide_labels` (never these; wins over `labels`): up to 20 patterns each, `*` any text, `?` one character, case ignored. `max_labels`: badges per branch, 1–4 (0: 2). The server applies these to `pr.labels` before sending them.
  - `blocked_labels`: patterns that make a PR `blocked` (empty: `blocked`, `on hold`, `on-hold`, `do not merge`, `do-not-merge`, `dnm`).
  - `milestone`: which milestone a lane's signpost shows: empty for the current one (the soonest due, overdue included), `next` for the one after it.
  - `stale_days`: a pushed branch with no session that has not moved (no push, no PR update) for this many days is stale, 1–365 (0: 14). `wip_limit`: a lane with more open PRs than this shows a WIP sign, 1–99 (0: none).
- Pull request reviews, milestones and labels change without a push. With webhooks, the `pull_request_review`, `milestone` and `label` events (and `pull_request` `labeled`, `milestoned`, `review_requested` and the like) resync the repo; without them the next poll picks them up.

### Privacy

The server applies the workspace's privacy settings (`server.Privacy`, set on the Privacy page of the settings, `GET/PUT /admin/api/privacy`) while it builds every `State`, so the state, the stream and the ticker all get the same result. The settings page keeps showing real names. With no settings saved, or a store without `PrivacyStore`, nothing changes.

- **Display mode per person**, or the workspace's `default_mode`: `name` (as before), `initials` (`Initials`: the first letter or digit of up to three words, "Ada Lovelace" → `AL`), `alias` (the person's pseudonym; anonymous when none is set) or `anonymous`.
  - Outside `name`, `session.person` and the `people` key are an opaque id (`p` + 10 hex, an HMAC of the person id with a key that is random per server process, so it changes on restart), `session.name` is left out (a worker name could name the person) and ticker lines start with the initials or alias.
  - Every anonymous person's sessions use the one key `anon` (`protocol.AnonPerson`): `{"name":"a worker","color":"#9aa3b8","anon":true}`. Their own worker designs (person or token) are ignored in favour of `display.workers`, so neither colour nor design tells them apart. The TV draws `anon` workers without a name tag (branch, odd-jobs yard and header). Ticker lines say "A worker's session …".
- **Hidden person** (`people.<id>.hidden`): not in `people`, no sessions, no ticker lines; lines about them are not even kept. Their agent's events are still accepted (the Status page counts their sessions).
- **Hidden repo** (`hidden_repos`): no lane, its sessions left out, its ticker lines dropped, and odd jobs whose folder has the repo's name left out (with their ticker lines). It stays on the agents' repo list, so agents report it as a repo rather than a folder name, but it is not fetched from GitHub.
- **Hidden branch names** (`hidden_branches`, up to 50 patterns): `*` matches any run of characters including `/`, `?` one character, case is ignored (`server.MatchBranchPattern`). A matching branch name becomes `private branch <4 hex>` everywhere it occurs: `branches[].name` and `.base`, `develop.name`, `commits[].branch`, `sessions[].branch` (odd jobs too) and the words of the ticker. The code is an HMAC of repo and name, the same for the same branch while the server runs, so sessions, merges and bases still line up; the space in it means it can never be a real branch. A hidden branch also loses `pr.number` (0), `pr.labels`, `pr.milestone`, `fork_sha` and `merged.sha`; the TV then forks it from the trunk tip and finds a merge by the `commits[]` entry with its stand-in name. A repo's trunk is never hidden.
- `TickerEvent.person` is the id of the person a line is about. The server records it (the SQLite store keeps it) to apply that person's setting later, and never sends it to a TV. Lines without it (from a store that does not keep it) are matched by "<name>'s session" at the start.

`State` example: `web/tv/sample-state.json` (written with the TV page). The server's `--state-file` mode serves that file as is, reloading it when it changes.

## GitHub source (`pkg/github`)

```go
type Config struct {
    AppID         int64
    PrivateKeyPEM []byte
    Token         string        // instead of an App: a read-only personal access token
    WebhookSecret string
    APIBase       string        // default "https://api.github.com"
    HTTPClient    *http.Client  // default github.SharedHTTPClient(): one per process, 64 idle connections to GitHub
    PollEvery     time.Duration // default 2 min; full resync while no webhooks arrive (capped at ResyncEvery)
    ResyncEvery   time.Duration // default 10 min; full resync while webhooks arrive, as a safety net
    Logger        *slog.Logger
    Installations func() []int64 // App mode: only these installations; required when one App serves many customers
    MemoEntries   int           // default 20,000 commits and compares kept per source (LRU), at least 1,000
}
func New(cfg Config) (*Source, error)
func (s *Source) Run(ctx context.Context) error   // initial sync, then periodic resync until ctx ends
func (s *Source) WebhookHandler() http.Handler    // mounted at POST /github/webhook
func (s *Source) Deliver(ev Event) bool           // queue the work for a parsed delivery (debounced per repo)
func (s *Source) NotifyRepoChanged(id string) bool // debounced full resync of one repo
func ParseWebhook(w http.ResponseWriter, r *http.Request, secret string) (Event, error) // checks + parse, *WebhookError
func VerifySignature(secret string, body []byte, header string) bool                  // X-Hub-Signature-256, constant time
func ParseEvent(name string, body []byte) (Event, error)
func (s *Source) SetTrunks(map[string]string)     // per-repo trunk overrides from settings
func (s *Source) SetInstallations(ids []int64)   // like Config.Installations, a list set at runtime; resyncs every repo
func (s *Source) Status() string                  // "ok" or "error: <repo>: …", for GET /admin/api/status
func (s *Source) Health() []protocol.HealthComponent // "github" (and "webhooks" when expected), fixed phrases, for State.health
func ErrorPhrase(err error) string                // a sync error as one of those phrases
// *Source implements protocol.RepoSource.
```

The server calls `SetRepos` and `SetTrunks` at start and whenever the repo list changes in settings. It finds `SetTrunks`, `Status` and `Health` with type assertions, so other sources can leave them out. Repos the App is not installed on are logged, skipped and reported by `Status`. An empty `WebhookSecret` answers 404 to every delivery. "Webhooks arrive" means a signed delivery (a `ping` counts) or a `Deliver` call in the last hour.

Field meanings the types don't show:
- A `Branch` with `Merged` set has `CI` empty, `Behind` 0, `Ahead` = the PR's commit count, `ForkSHA` = the parent of the PR's first commit and `LastAt` = the merge time.
- `Tag.At` is the tagged commit's date, not the tagger's.

## Server configuration

Flags (`pkg/server/config.go`), each also settable by an environment variable. A flag on the command line wins over the environment. `branchwall-server -h` lists them.

| Flag | Env | Default | |
|---|---|---|---|
| `--listen` | `BRANCHWALL_LISTEN` | `:8080` | |
| `--data` | `BRANCHWALL_DATA` | `./data` | the SQLite file (`branchwall.db`) and the art packs (`packs/`) live here |
| `--state-file` | `BRANCHWALL_STATE_FILE` | | serve this JSON file as the state, reloading it when it changes; the agent API and GitHub are off (503) |
| `--tls-cert`, `--tls-key` | `BRANCHWALL_TLS_CERT`, `BRANCHWALL_TLS_KEY` | | without them, serve plain HTTP behind a TLS proxy or `tailscale serve` |
| `--admin-password` | `BRANCHWALL_ADMIN_PASSWORD` | | required to use the settings page |
| `--public-listen` | `BRANCHWALL_PUBLIC_LISTEN` | | optional second address serving only the agent API, `POST /api/v1/join`, `GET /install.sh` and `/install.ps1`, `POST /github/webhook` and `/healthz`, for exposing to the internet (e.g. behind Tailscale Funnel). Everything else there returns 404. |
| `--public-url` | `BRANCHWALL_PUBLIC_URL` | | the address agents use to reach the server, for the settings page's install commands; default the page's own address |
| `--trusted-proxies` | `BRANCHWALL_TRUSTED_PROXIES` | | comma-separated addresses or CIDR prefixes of reverse proxies (e.g. `127.0.0.1,::1` behind `tailscale serve` or Funnel). When the TCP peer is one of them, the client address for the per-address rate limits and the request log is the right-most `X-Forwarded-For` entry that is not; otherwise `X-Forwarded-For` is ignored. Default none: the peer is the client. |
| `--allowed-hosts` | `BRANCHWALL_ALLOWED_HOSTS` | | comma-separated host names the TV page, state, stream, pack files, settings page and admin API answer to besides the `--public-url` and `--listen` hosts, `localhost` (and `*.localhost`), IP addresses and single-label names such as `branchwall`. `*.example.com` allows every name under `example.com`; `*` turns the check off. A request for one of those routes under any other `Host` gets 403 naming this flag. This stops DNS rebinding, where a page on another site points its own name at the server and reads the board. The agent API, joins, install scripts, downloads, `/healthz` and the webhook are not checked. Behind `tailscale serve` or a proxy that keeps the browser's `Host`, the public name (`branchwall.<tailnet>.ts.net`) must come through `--public-url` or this flag. |
| `--agent-dist` | `BRANCHWALL_AGENT_DIST` | | a folder of signed agent releases to offer agents, one sub-folder per version ([Agent updates](#agent-updates)) |
| `--update-check` | `BRANCHWALL_UPDATE_CHECK` | `true` | look for a newer server release every 12 hours and mention it on the settings page; `false` / `off` to disable ([Server update notice](#server-update-notice)) |
| `--update-feed` | `BRANCHWALL_UPDATE_FEED` | the GitHub releases API, `releases/latest` | where to look |
| `--request-log` | `BRANCHWALL_REQUEST_LOG` | `all` | how requests are logged (method, path without the query, status, duration, client address). `all` logs every request at Info, which suits one team's server: a few lines a minute per agent, and every agent post is visible while setting up. `quiet` logs successful (2xx) requests faster than a second at Debug, so they are dropped at the server's Info level, and keeps errors, other statuses and slow requests (including closed TV streams) at Info. Embedders running many workspaces set `Config.RequestLog = "quiet"` (see [embedding](embedding.md#running-many-servers-in-one-process)). |
| `--retention` | `BRANCHWALL_RETENTION` | `0` (no time limit) | how long to keep history: ticker lines, agents' last-seen times, and tokens' last use with their reported agent build. Days (`30d`), weeks (`2w`) or a Go duration (`36h`), at least `1h`. The server prunes at start, hourly, in batches of 500. People, tokens and settings are never pruned. See [privacy](privacy.md#the-retention-limit). |
| `--min-agent-version` | `BRANCHWALL_MIN_AGENT_VERSION` | `protocol.MinAgentVersion` (`0.1.0`) | older agents are flagged in settings and warned by `branchwall-agent status` |
| `--tv-key` | `BRANCHWALL_TV_KEY` | | when set, the TV page, state, stream and art pack files need `?key=`. A valid key sets an HttpOnly `bw_tv` cookie so the page's own requests pass; a wrong cookie is cleared. After 10 wrong keys in a minute from one client address (an IPv6 /64 counts as one), requests with a key from there get 429 until the minute is up. Without one the server logs a warning at start and the Status page of the settings lists it; it does the same for a TV key or admin password under 12 characters. |
| `--github-app-id` | `BRANCHWALL_GITHUB_APP_ID` | | the GitHub App's id; needs `--github-key`. With neither this nor a token, the GitHub source is off |
| `--github-key` | `BRANCHWALL_GITHUB_KEY_FILE` | | path to the App's private key PEM |
| (environment only) | `BRANCHWALL_GITHUB_TOKEN` | | a read-only personal access token used instead of an App, for trying it out; ignored when an App id is set |
| (environment only) | `BRANCHWALL_GITHUB_WEBHOOK_SECRET` | | turns on `POST /github/webhook`; without it that route is 404 and the source only polls. A delivery without a well-formed `X-Hub-Signature-256` is refused (401) before its body is read; bodies are capped at 5 MiB (413), and after 10 failed signatures a minute from one client address the route answers 429 without reading anything. See [deploy/README.md](../deploy/README.md#github-webhooks). |
| `--github-poll` | `BRANCHWALL_GITHUB_POLL` | `2m` | resync every repo this often while no webhooks arrive (at least `30s`) |
| `--github-resync` | `BRANCHWALL_GITHUB_RESYNC` | `10m` | resync every repo this often while webhooks arrive (a signed delivery in the last hour), as a safety net (at least `30s`) |

Subcommands: `branchwall-server token --person alex --name Alex --color '#4fb3ff' --label laptop` prints a new token once (creating the person if needed, safe while the server runs; it reads `--data` or `BRANCHWALL_DATA`), and `branchwall-server version`.

Without a GitHub App the server still works. It builds a minimal `RepoGit` for each listed repo from agent updates: trunk `main`, and one unpushed branch per live session.

## Routes

From `pkg/server/routes.go`, `admin.go` and `onboarding.go`. "Public" means also served on `--public-listen`; everything else there is 404.

| Route | Who | Guard | Public |
|---|---|---|---|
| `GET /healthz` | uptime checks | none; answers `ok` | yes |
| `POST /api/v1/events`, `GET /api/v1/repos`, `GET /api/v1/whoami` | agents | agent token; 503 in state-file mode | yes |
| `GET /api/v1/agent/update` | agents | agent token; 503 in state-file mode | yes |
| `GET /api/v1/agent/download/{version}/{asset}` | agents, `install-agent.sh --from` | none; 404 without `--agent-dist`; 30 a minute per address (an IPv6 /64 counts as one) | yes |
| `POST /api/v1/join` | agents | a join code; rate-limited per address | yes |
| `GET /install.sh`, `GET /install.ps1` | people adding a machine | none; only when the server has the install scripts (the binary always does) | yes |
| `POST /github/webhook` | GitHub | signature; 404 without a webhook secret | yes |
| `GET /api/v1/state`, `GET /api/v1/stream` | TV | TV key, when set (an embedder's per-display credential instead, with `Options.Displays`); `?view=<name>` for a view (Views, above) | no |
| `GET /tv/` | TV page | TV key, when set, except `.js` files (with `Options.Displays`, a display credential; an embedder may send an unpaired TV to its pairing page with a 303) | no |
| `GET /settings/` | settings page | none (it holds no data; the admin API does) | no |
| `GET /ui/` | every Branchwall page | none: the shared style sheet and mark (`web/ui/`), no data | no |
| `/admin/api/…` | settings page | admin sign-in (below) | no |
| `GET /packs/{id}/{file}` | TV and settings page | the same as the state: TV key, when set, or a display credential with `Options.Displays` (the settings page gets a pass from `tv-pass`); pictures and `pack.json` of valid packs only | no |
| `GET /` | | redirects to `/tv/`, keeping the query (`?key=`) | no |

`GET /`, the TV page, state and stream, pack files, the settings page and the admin API answer only to known host names (`--allowed-hosts` above); others get 403.

Every response carries `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `X-Frame-Options: SAMEORIGIN` and `Content-Security-Policy: frame-ancestors 'self'`, so no other site can frame a page (the settings page frames `/tv/` for its previews, which is the same origin). `/settings/` gets a full policy instead: `default-src 'self'; img-src 'self' data: blob:; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'` (no inline scripts or style attributes). Pack files keep their own stricter policy.

## Admin API (settings page)

All routes are under `/admin/api/`. Every route except `login` needs the session cookie `bw_admin` (HttpOnly, SameSite=Strict, 12 h, held in memory so a restart signs everyone out). It and the TV key cookie are `Secure` when the request came over TLS, when `--public-url` is `https://…`, or when a `--trusted-proxies` peer sends `X-Forwarded-Proto: https`; that header from anyone else is ignored. So with an https public URL, sign in over HTTPS (browsers also accept Secure cookies on `http://localhost`). Every POST, PUT and DELETE, `login` included, also needs the header `X-Branchwall: 1`, as a CSRF guard. Login is limited to 5 tries a minute per client address (the TCP peer, or behind `--trusted-proxies` the forwarded address; an IPv6 /64 counts as one address), and to 30 wrong passwords a minute from all addresses together; beyond either it answers 429. Without `--admin-password` every route, `me` included, returns 503. A 401 is `{"error":"sign in first"}`; when an embedder's sign-in lives elsewhere (OAuth) it adds `"login_url"` and `"login_label"`, and the settings page then shows a "Sign in with <label>" button linking there instead of the password form. PUT replies 200 with the saved object, DELETE replies 204, errors are `{"error":"…"}`. A write the data store refuses for a reason the user should see (for example a limit on the number of repos) gets that store's 4xx status and message, which the settings page shows; a data store outage is 503 with `Retry-After`; any other store failure is 500 `"<what> failed"`.

| Method and path | Body / reply |
|---|---|
| `POST login` | `{"password":"…"}` → 204 and the cookie, or 401 |
| `POST logout` | 204 |
| `GET me` | 200 with who is signed in, `{"login":"alexd","name":"Alex Doe","role":"owner"}` (`name` and `role` optional), when the server's sign-in can say (an embedder's `Auth` with `Identity`); `{}` with the password sign-in. An embedder's `Options.SettingsLinks` add `"links":[{"label":"Billing and account","url":"/account/"}]` (left out when there are none), which the settings page shows in its sidebar. Or 401. |
| `POST tv-pass` | Signed in, with the `X-Branchwall` header: sets the TV key cookie for 12 hours, so the settings page can show the TV page in its previews and load worker packs for its worker previews (with an embedder's `Options.Displays`, a random 12-hour preview pass instead). 204. |
| `GET display` / `PUT display` | `protocol.Display`; `style` is `pipes` (Pipeworks), `rail` (Branch Line) or `ledger` (Ledger, no pixel art; the default until a display is saved, and the TV's choice for a state with no style); `theme` is `""` or `dark` (the default) or `light`: Ledger's colours, ignored by the other styles. `scene` is `""` or an installed scene pack's id, and `workers` values may be worker pack ids. `chat_names` (bool, default false) lets agents name workers from `[...]` in chat titles. `layout` is `""`, `pages` or `scroll`; `show_cursor` (bool, default false) shows the mouse pointer on the TV. `zoom` is 0 (automatic) or 0.25 to 8 in steps of 0.25. `branch_label` is `""` (above the pipe at its start) or `end` (right of the tip). `idle_text` is `""` ("no session 2d"), `time` ("2d") or `none`. `ahead_text` is `""` ("develop: 5 commits ahead of main"), `ahead` ("5 commits ahead"), `count` ("5 commits") or `none` (no sign). `history_days` is 0 (as far as fits) to 365: older trunk commits, merges and session-less branches with nothing newer are left off. `row_gap` (0–4) adds space between a lane's rows of branches, steps of 3 px (Pipeworks) or 5 px (Branch Line); `branch_gap` (0–8) keeps that many commits' width of extra space between branches on a row. `merge_anim` is `""` (water or a train, then confetti), `confetti` or `none`; `delete_anim` is `""` (the branch falls apart), `fade` or `none`. `sleep_at` is `""` (a sleeping session's worker stays on its branch) or `home` (it walks back to the station). `snow` is `""` (the scene pack decides), `on` or `off`: settling snow with any scene. `offline_after` is 0 (the default, 60 s) or 10 to 3600: seconds a TV without the server waits before it shows "Board paused" and dims. `header_people` is `""` or `people` (the default: each person's helmet and live-session count in the header), `totals` (one total, "3 sessions") or `none`. `os_marks` is how a session's operating system is shown after its worker's name: `""` or `icons` (the default: a small picture), `text` (`linux`, `win`, `mac`) or `none`; the cloud on a remote session shows either way. `cobweb_hours` is how long a branch has no session before Pipeworks draws a cobweb on it: 0 (default) straight away, -1 never, up to 2160. `direction` is `""` (the scene pack's first direction; with Ledger, `right`), `right`, `up`, `down` or `left`: which way Ledger, or a scene pack with its own lines, draws them; a direction the pack doesn't declare falls back to its first. |
| `GET repos` / `PUT repos` | `[{"id":"github.com/acme/x","nick":"Frontend","trunk":"","max_branches":4,"disabled":false}]`; `trunk` overrides the default branch when not empty. `max_branches` is how many branches the TV shows for the repo: 0 or left out = the default (two rows), 1–7 = up to that many; anything else is 400. PUT replaces the whole list. `disabled` (left out when false) keeps a repo and its settings in the list but leaves it out everywhere else: it isn't synced from GitHub, has no lane on the TV and isn't in the agents' repo list, so sessions in it show as odd jobs. |
| `GET people` | `[{"id":"alex","name":"Alex","color":"#4fb3ff","tokens":[{"id":"t_…","label":"laptop","created":"…","last_used":"…","worker":"","name":"Bret","agent":{"version":"v0.4.1","os":"linux","arch":"amd64","source":"official","commit":"3f9c2a1b7d0e"},"agent_outdated":false,"agent_update":"available","agent_target":"v0.5.0"}]}]`. `agent` is left out until the token's agent reports a version; `source` and `commit` are left out for agents too old to send `X-Branchwall-Agent-Build`. `agent_outdated` (left out when false) compares the version with the minimum agent version. `agent_update` is `outdated` (below the minimum), `available` (the update policy gives this platform another version, `agent_target`) or `current`; left out when the server has no release for the agent's platform. |
| `PUT people/{id}` | `{"name":"Alex","color":"#4fb3ff","worker":"bolt"}` creates or updates. Id: `[a-z0-9-]{1,32}`. `worker` is optional: left out keeps the current choice, `""` clears it. |
| `DELETE people/{id}` | removes the person and revokes their tokens |
| `POST people/{id}/tokens` | `{"label":"laptop"}` → `{"id":"t_…","token":"bw_…","code":"BWJ-…","code_expires":"…"}`. The token is shown once; only its SHA-256 is stored. `code` is a join code for the same token (left out when the store has no join codes). |
| `POST tokens/{id}/code` | no body → `{"id":"t_…","code":"BWJ-…","code_expires":"…"}`: a new join code for an existing token, replacing its earlier code. Redeeming it gives the token a new secret. 404 for an unknown token. |
| `PUT tokens/{id}` | `{"worker":"peg","name":"Bret"}`, either field or both. `worker` sets the design for sessions from this token (one machine), `name` the worker name used when events carry none. Left out = unchanged, `""` = cleared. `name` is trimmed, its spaces collapsed, then checked like `Event.name` (400 with the reason). An empty body is 400. Replies with the fields it changed, e.g. `{"id":"t_…","name":"Bret"}`. |
| `DELETE tokens/{id}` | revokes one token |
| `GET privacy` / `PUT privacy` | `collect_off` is the team policy: a list of `remote`, `os`, `branch`, `unpushed`, `worker`, `detail`, `folder` (`protocol.OptionalFields`; anything else is 400), returned in that order, `[]` when none. It is sent to agents as the repo list's `collect_off`, and the server clears those fields from every event it receives (`protocol.Event.StripFields`; with `detail`, helper events are dropped and `prompt` counts as `tool`) and, when it is saved, from live sessions. The rest: `{"default_mode":"","hidden_repos":["github.com/acme/secret"],"hidden_branches":["security/*"],"people":{"ivy":{"mode":"initials"},"gwyn":{"mode":"alias","alias":"Comet"},"kit":{"hidden":true}}}`. `default_mode` and each `mode` are `""` (people: the default; workspace: name), `name`, `initials`, `alias` or `anonymous`. `alias` is checked like `Event.name`. Repo ids are lower-cased and sorted; patterns are trimmed, at most 200 characters, without spaces or backslashes, at most 50. PUT replaces everything and replies with what was saved: empty entries and people who do not exist are dropped. 404 when the store has no `PrivacyStore`. See Privacy under Server → TV. |
| `GET views` / `PUT views` | `{"views":[{"name":"platform","repos":["github.com/acme/api","github.com/acme/infra"]},{"name":"mobile","repos":["github.com/acme/app"]}],"max":20}`. `GET` lists them sorted by name; `max` is how many are allowed (0: views are off here, and `views` is empty). `PUT` takes `{"views":[…],"renamed":{"old-name":"new-name"}}` and replaces every view: names are trimmed and lower-cased and must be valid (see Views), each listed once; each view's repos must be on the repo list (disabled ones count), are deduplicated and put in the list's order. `renamed` (optional) says which new names are renames, so an embedder that assigns views to displays can follow them; entries whose new name is not in `views`, or whose old one still is, are dropped. Replies 200 with what was saved (`renamed` left out). 400 for a bad name, a repo not on the list or more than `max` views; 403 when views are off; 404 when the store has no `ViewStore`. Pushed to the TVs at once. |
| `GET notices` | `{"notices":[{…notice…,"editable":true,"active":true}],"can_edit":true}`: every notice, expired and future ones included. `editable` is false for the embedder's (they can't be removed here); `can_edit` is false when the data store keeps no notices (`NoticeStore`), and the settings page then hides its form. |
| `POST notices` | `{"severity":"warning","text":"Maintenance at 5pm","link":"","start":"…","expires":"…"}` (`link`, `start`, `expires` optional; `start` defaults to now) → 201 with the notice and its new id (`admin-…`). 400 for a bad field, an `expires` in the past, or more than 20 notices; 404 when the store keeps no notices. Pushed to the TVs at once. |
| `DELETE notices/{id}` | removes an admin notice → 204, or 404 |
| `GET status` | `{"github":"ok"|"off"|"error: …","health":{…as in the State, or null…},"notices":[…showing now…],"agents":[{"person":"alex","last_seen":"…"}],"sessions":n,"version":"v0.4.1","agent_release":"v0.4.1","agent_min":"0.1.0","public_url":"","install":true,"join_codes":true,"retention":{"seconds":2592000,"store":true},"security":[{"id":"tv-key-unset","message":"The TV page is open to anyone who can reach this server: …"}]}`. `security` lists settings that leave the server more open than it may look (`tv-key-unset`, `tv-key-short`, `admin-password-short`), `[]` when none; the TVs do not show it. `retention` is the history limit in force (`seconds`: 0 for none; `store`: whether the data store deletes old records, else only the TV's ticker is pruned); it is read-only, set by `--retention` or by the embedder (`Server.SetRetention`). `agent_release` is the release the install commands pin (the server's version when it is a plain `vX.Y.Z` tag, else `""` for the latest); `install` says whether `/install.sh` and `/install.ps1` are served. `server_update`, only when the server found a newer release of itself: `{"version":"v0.6.0","url":"https://github.com/…/releases/tag/v0.6.0"}`. |
| `GET agent-update` | `{"mode":"auto","pin":"","versions":[{"version":"v0.5.0","platforms":["darwin/arm64","linux/amd64"]}],"latest":"v0.5.0","dist":true,"editable":true}`: the policy, the verified releases on the server (newest first), whether the server has `--agent-dist`, and whether the store can save a policy. `?rescan=1` re-reads the releases folder first. |
| `PUT agent-update` | `{"mode":"notify","pin":"v0.4.0"}` → 200 with the same shape as `GET`. `mode` is `auto`, `notify` or `off`; `pin` is `""` or a version among the server's releases (written with or without the `v`), else 400. 501 when the store has no `AgentUpdateStore`. |
| `GET packs` | every folder in `<data>/packs`, sorted by id: `[{"id":"lumberjack","name":"Lumberjack","author":"Sam","description":"…","workers":true,"scene":["rail"],"hash":"<16 hex>","bytes":48213,"files":["pack.json","sheet.png"]}]`. A folder that failed validation has `"error":"…"` (and its folder name as `id`). |
| `POST packs` | body: the pack zip, `Content-Type: application/zip` (or `application/x-zip-compressed`, `application/octet-stream`), at most 8 MiB. → 201 with the pack as in `GET packs`. 400 `{"error":"…"}` names the problem (e.g. `workers.pipes.hammer: frame 3 runs past the right edge of workers-pipes.png (64 px wide)`); 409 `{"error":"…","id":"lumberjack"}` when that id is installed, unless `?replace=1`; 413 when too large; 415 for another content type. |
| `DELETE packs/{id}` | removes the pack folder (valid or not) → 204, or 404 |
| `POST packs/rescan` | re-reads `<data>/packs` → 200 with the list as in `GET packs` |

After any pack change the server pushes a new state, so open TVs pick it up. Pack rules and limits: `docs/packs.md`.

## Art packs

Packs live in `<data>/packs/<id>/` (`pkg/packs`). The server scans that folder at start and on `POST /admin/api/packs/rescan`.

- `state.packs` lists the packs that passed validation: `[{"id":"lumberjack","name":"Lumberjack","hash":"<16 hex>","workers":true,"scene":["pipes","rail"]}]` (left out when there are none). A pack with its own lines has `"lines"` in `scene` and its `directions` (left out when it declares none, meaning right only). `hash` is sha256 over the pack's sorted file names and contents, first 16 hex characters; it changes whenever any file does.
- `GET /packs/{id}/{file}` serves `pack.json` (`application/json`) and the PNGs (`image/png`) of a pack in `state.packs`; anything else is 404. Headers: `X-Content-Type-Options: nosniff`, `Content-Security-Policy: default-src 'none'; sandbox`, `Cache-Control: private, no-cache` and `ETag: "<hash>"` (`If-None-Match` gives 304). It needs the same TV credential as the state: with `--tv-key` set the key (the `bw_tv` cookie or `?key=`), with an embedder's `Options.Displays` a display's credential. Without one, or with a wrong one, every path answers the same 401, before the pack is looked up, so a request cannot tell which packs exist (an unpaired request is never redirected to pairing here). The settings page gets a pass from `POST /admin/api/tv-pass` (the admin cookie is scoped to `/admin/api/`). It answers only to known host names, and is not served on `--public-listen`. Every pack is uploaded or copied in by an admin; the built-in designs and scenery are code in the TV page's `.js` files, not packs, and need no credential.
- A worker pack's id is a design name wherever a worker is chosen (`display.workers`, people, tokens). `display.scene` is `""` (built-in) or the id of a pack with scenery. The server rejects other values (400).
- A choice naming a pack that is deleted later falls back at the next step of the worker order below; in the state, `display.scene` becomes `""` and such entries are dropped from `display.workers`.

## Worker sprites

Each design is a file `web/tv/workers-<name>.js` that defines `drawPet(x, y, helmetColour, pose, t, seed)`, `drawAsleep`, `drawMini` (pipes) and `drawPetL`, `drawAsleepL`, `drawMiniL` (railway), plus a 7×6 person chip. Designs: `peg`, `bolt` and `digby` (`protocol.Workers`, and `DESIGNS` in `web/tv/workers-loader.js`).

The server resolves each session's design into `Session.Worker`. The first of these that is set, and names a built-in design or an installed worker pack, wins:

1. the token the session reports with (one machine): `PUT /admin/api/tokens/{id}`
2. the person: `PUT /admin/api/people/{id}` with `worker`
3. the AI tool: `display.workers`, e.g. `{"claude-code":"bolt"}`
4. the tool's default (`protocol.DefaultWorkers`): Claude Code → `peg`, Codex → `bolt`, Copilot → `digby`, other → `peg`

The TV draws `session.worker`, falling back to steps 3 and 4 for state files without it. `?workers=<name>` on the TV page draws every session with one design, for testing. The server rejects unknown agents and designs (400). The TV page's `.js` files are served without the TV key, because they hold no names and the settings page loads them for its previews.
