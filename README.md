# Branchwall

A live board for the office TV that shows what your team's repos and AI coding sessions are doing right now.

![The Ledger style, the default: four repos, their branches and the people working on them as initials on coloured discs, with recent events and sessions outside the listed repos](docs/shots/tv/ledger-1-office.png)

Each repo is a lane. Its branches, pull requests, CI runs and releases appear along it, and every branch where someone has a Claude Code, Codex CLI or GitHub Copilot CLI session open shows whose it is and whether that session is working or waiting for a person. Anyone walking past can see where work is happening and which sessions need someone.

Branchwall is self-hosted: one Go binary with SQLite, plus a small agent on each machine that runs an AI coding tool. A hosted version is planned.

There are three built-in styles, picked in Settings → Display → Scene:

- **Ledger** (the default, above): no pixel art. Clean lines, people as initials, dark or light, its lanes in any direction ([light, upwards](docs/shots/tv/ledger-2-light-up.png)).
- **Branch Line**: the board in pixel art as a railway, with a small worker at the tip of each branch whose pose shows the session's state ([office view](docs/shots/tv/rail-1-office.gif), [on a TV hung on its side](docs/shots/tv/rail-10-portrait.png)).
- **Pipeworks**: the same in pixel art as a run of pipes ([office view](docs/shots/tv/pipes-1-office.png), [portrait](docs/shots/tv/pipes-10-portrait.png)).

## What it shows

- **One lane per repo.** The trunk runs along the bottom and branches rise above it. A `develop` branch shows as a second trunk with how far ahead it is.
- **Branches and pull requests** from GitHub, including work that exists only on someone's machine (local branches and unpushed commits).
- **CI and releases.** A mark beside each branch shows CI running, passed or failed (in the pixel styles, a robot at work and a lamp or signal). Merges are drawn by method (merge commit, squash or rebase), and tags appear under the trunk.
- **Each live AI session**, with a state: working, thinking, waiting for approval, your turn, or asleep. Ledger shows the person's initials on a disc in their colour; the pixel styles draw a worker whose helmet colour and name tag show whose it is, walking between branches and repos as the session moves.
- **An odd-jobs corner** for sessions outside the listed repos, labelled "elsewhere" (or, for people who opt in, with the folder name only).
- **A ticker of recent events** and a header that counts who is working or waiting.

The page fits itself to the screen; when the repos don't fit, it rotates between pages or scrolls slowly. Art packs can add workers or replace the scenery of the pixel styles.

## Privacy

Branchwall shows metadata about work in progress, not the work itself. It is not a productivity tracker: there are no leaderboards, scores, streaks or rankings, and nothing on the TV or the settings page compares people. There is no session history, no per-person activity log and no export.

**What the agent sends**, per hook event: a salted hash of the session id, which AI tool it is, the kind of event (prompt, tool use, permission prompt, turn end and so on) and when, the repo, its branch and how many commits are unpushed (only if the repo is on the server's list; work anywhere else is sent as "elsewhere", with no repo, folder or branch, unless the person opts in to sharing folder names), the OS, whether the session runs over SSH, and an optional worker name.

**What it never sends:** prompts, the AI's replies, chat titles, code, diffs, file names or paths, commands, tool names, tool input or output. The server rejects any field it does not expect.

**Each person can send less.** `branchwall-agent privacy` turns off the OS, SSH, branch, unpushed count, worker name or event detail on that machine; the agent then leaves it out of every event (and does not read it where it can avoid that), and the server is not told the choice. An admin can turn fields off for every machine on the Privacy page (the team policy).

**What the TV shows** is up to the admin, on the **Privacy** page of the settings. Each person can appear by name, initials, a pseudonym, or as an anonymous worker with no label. People, repos and branch names (for example `security/*`) can be hidden. The server applies these before anything reaches a TV. Anyone can keep their own machine off the board with `branchwall-agent hide`, or stop sending entirely with `branchwall-agent pause`.

You can check all of this yourself: `branchwall-agent log` prints the last 20 event batches exactly as they were sent. The full list of what is collected, how long it is kept and who sees it is in [docs/privacy.md](docs/privacy.md).

## Quick start

### See it with sample data

With Go 1.27 or later and a checkout of this repo:

```sh
go run ./cmd/branchwall-server --state-file web/tv/sample-state.json
```

Open http://localhost:8080/tv/ (Ledger; add `?style=rail` or `?style=pipes` for the pixel styles). This serves a fixed JSON state, with no agents, GitHub or settings page.

### 1. Run the server

Pick one. Each listens on port 8080 and needs an admin password for the settings page.

**Docker:**

```sh
docker run -d --name branchwall -p 8080:8080 -v branchwall-data:/data \
  -e BRANCHWALL_ADMIN_PASSWORD='choose-a-long-password' \
  ghcr.io/branchwall/branchwall:latest
```

**Docker Compose** (with an optional Tailscale sidecar; see the comments in the file):

```sh
cd deploy
cp branchwall.env.example .env   # set BRANCHWALL_ADMIN_PASSWORD at least
docker compose up -d
```

**Binary:** build it with `make build` (or download `branchwall-server_linux_amd64` or `_arm64` from a release), then:

```sh
BRANCHWALL_ADMIN_PASSWORD='choose-a-long-password' bin/branchwall-server
```

Data goes in `./data` by default (`--data`, or `/data` in the container). A systemd unit is in [deploy/](deploy/).

Every machine that runs an AI tool, SSH boxes included, must be able to reach the server. [deploy/README.md](deploy/README.md) compares the options (Tailscale, office LAN, or a public reverse proxy) and covers HTTPS.

### 2. Connect GitHub

GitHub is optional: without it, lanes are built from agent updates only. To show PRs, CI and releases, give the server read-only access in one of two ways:

- **To try it out**, a fine-grained personal access token with read-only Contents, Metadata, Pull requests, Checks and Commit statuses, in `BRANCHWALL_GITHUB_TOKEN` (add `-e BRANCHWALL_GITHUB_TOKEN=…` to the Docker command above).
- **For real use**, a read-only GitHub App: `BRANCHWALL_GITHUB_APP_ID` and `BRANCHWALL_GITHUB_KEY_FILE` (or `--github-app-id` and `--github-key`). Creating the App: [pkg/github/README.md](pkg/github/README.md).

The server polls every 2 minutes. Webhooks (`BRANCHWALL_GITHUB_WEBHOOK_SECRET`) make updates arrive within seconds: see [GitHub webhooks](deploy/README.md#github-webhooks).

### 3. Open the settings page

Go to `http://<server>:8080/settings/` and sign in with the admin password. Under **Repos**, add the repos to show (`owner/name` or a GitHub URL). Under **People**, add each person and pick a helmet colour.

### 4. Add a machine

On **People**, type the machine's name under *New token for a machine* and press **Create token**. The **Add a machine** panel gives one command that installs the agent and joins. On Linux or macOS it looks like this:

```sh
curl -fsSL https://<server>/install.sh | sh -s BWJ-XXXX-XXXX-XXXX
```

The `BWJ-…` part is a one-use join code: it expires after 30 minutes, and the agent's token is never shown. The script served by your server already knows the server's address. The panel also has the PowerShell version for Windows, and a prompt you can paste into an AI chat instead.

The install scripts never need root or admin rights, and they check the download against the release's signed checksums. `join` adds hooks to every supported tool it finds installed on the machine, and lists any it skipped; to choose them yourself, add `--tool claude-code,copilot` to the command (PowerShell: `-Tool claude-code,copilot`). Running the installer again later, to update, keeps the tools the machine already reports from and only tells you about new ones. Run `branchwall-agent status` to check it is connected, and `branchwall-agent leave` to remove the hooks and the saved token. More: [Adding a machine](deploy/README.md#adding-a-machine) and [internal/agent/README.md](internal/agent/README.md).

### 5. Open the TV

Open `http://<server>:8080/tv/` in a full-screen browser on the TV. The scene style (railway or pipes), zoom, layout and other display options are on the **Display** page of the settings. A TV hung on its side gets a portrait layout of its own, with shorter lanes and more of them on a screen. For a Raspberry Pi kiosk and other ways to drive the screen, see [deploy/tv/README.md](deploy/tv/README.md).

One TV per team? Make a **view** (a named set of repos) at the bottom of the **Repos** page of the settings and open that TV with `http://<server>:8080/tv/?view=<name>`. It shows only the view's repos, the sessions in them and their ticker lines.

## How it works

```
 developer machines and SSH boxes                     server                       office TV
┌───────────────────────────────────┐          ┌──────────────────────┐        ┌────────────────┐
│ Claude Code / Codex / Copilot CLI │  HTTPS,  │  branchwall-server  │  live  │ browser on     │
│   └─ hooks ─► branchwall-agent   │ ───────► │  (Go, SQLite)        │ ─────► │ /tv/           │
└───────────────────────────────────┘ outbound │  settings: /settings/│ stream └────────────────┘
                                        only   └──────────────────────┘
                                                          ▲
                                     GitHub App or token: │ API polling and webhooks
```

- **`branchwall-agent`** runs on every machine with an AI coding tool. The tool's hooks call it on each event, it strips the event down to the fields listed under [Privacy](#privacy), and sends it to the server, queueing while offline. It only observes and never blocks the tool. How it hooks into each tool: [internal/agent/TOOLS.md](internal/agent/TOOLS.md).
- **`branchwall-server`** combines session updates with branch, PR, CI and release data from GitHub, applies the privacy settings, and streams the result to every open TV page. It also serves the settings page and the install scripts.
- **The TV page** is a plain JavaScript page with no build step and no external requests. It draws the scene from the server's state.

More detail: [docs/architecture.md](docs/architecture.md).

## Verifying downloads and builds

Every release publishes a `checksums.txt` signed with the Branchwall release key (`checksums.txt.sig`; the public key is in [deploy/release-key.pub](deploy/release-key.pub)), plus GitHub build provenance for each binary and the container image. Builds are reproducible, so you can rebuild a release from source and get the same bytes; `make verify-reproducible` checks this locally. The install scripts and the agent's self-update both check the signature before installing anything, and self-built agents are never replaced automatically. On a machine, `branchwall-agent status` shows the agent's version, whether it is an official or self-built binary, its commit and its SHA-256, and `branchwall-agent log` shows exactly what it has sent. Step-by-step checks: [Verifying a download](docs/releasing.md#verifying-a-download).

## Documentation

| | |
|---|---|
| [docs/privacy.md](docs/privacy.md) | what is collected, kept and shown, and the privacy controls |
| [docs/security.md](docs/security.md) | the security model: what the agent sends, signed releases, how tokens are stored, server hardening |
| [docs/architecture.md](docs/architecture.md) | how the parts fit together |
| [deploy/README.md](deploy/README.md) | where to run the server, Docker, systemd, reverse proxies, adding machines, backups |
| [deploy/tv/README.md](deploy/tv/README.md) | driving the TV |
| [internal/agent/README.md](internal/agent/README.md) | the agent: install, commands, updates, what is sent |
| [internal/agent/TOOLS.md](internal/agent/TOOLS.md), [HOOKS.md](internal/agent/HOOKS.md) | how the agent hooks into each AI tool, and the known gaps |
| [pkg/github/README.md](pkg/github/README.md) | creating the GitHub App, and how GitHub sync works |
| [docs/protocol.md](docs/protocol.md) | wire formats, server flags and environment variables, routes, admin API |
| [web/tv/README.md](web/tv/README.md) | TV page address options and layout rules |
| [docs/packs.md](docs/packs.md) | making an art pack |
| [docs/workers.md](docs/workers.md) | Peg, Bolt and Digby, the built-in workers |
| [docs/embedding.md](docs/embedding.md) | running the server inside another Go program |
| [docs/embedding.md#running-many-servers-in-one-process](docs/embedding.md#running-many-servers-in-one-process) | tuning a process that runs many servers |
| [docs/releasing.md](docs/releasing.md) | cutting a release, the signing key, verifying a download |
| [tools/shots/README.md](tools/shots/README.md) | regenerating the screenshots |
| [CHANGELOG.md](CHANGELOG.md) | what changed in each release |

## Contributing and security

How to build, test and send a change: [CONTRIBUTING.md](CONTRIBUTING.md). Everyone taking part follows the [Code of Conduct](CODE_OF_CONDUCT.md).

Please report vulnerabilities privately, as described in [SECURITY.md](SECURITY.md), not in a public issue. How Branchwall protects your data, and what each part can and cannot see, is in [docs/security.md](docs/security.md).

## Licence

Branchwall is licensed under the Apache License 2.0: see [LICENSE](LICENSE) and [NOTICE](NOTICE).
