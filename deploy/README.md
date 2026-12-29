# Deploying Branchwall

Three things to set up:

1. **The server**, somewhere every machine that runs an AI coding tool (Claude Code, Codex CLI or Copilot CLI) can reach. That includes every SSH box.
2. **An agent** on each of those machines. See [Adding a machine](#adding-a-machine).
3. **The TV**. See [tv/README.md](tv/README.md).

| File | What |
|---|---|
| [`Dockerfile`](Dockerfile) | server image: static Go binary on distroless, runs as nonroot, data in `/data` |
| [`compose.yaml`](compose.yaml) | server + volume, with an optional Tailscale sidecar |
| [`tailscale-serve.json`](tailscale-serve.json) | HTTPS proxy config for the Tailscale sidecar |
| [`branchwall.env.example`](branchwall.env.example) | the environment variables, for compose or systemd |
| [`branchwall-server.service`](branchwall-server.service) | hardened systemd unit, for running the binary without Docker |
| [`install-agent.sh`](install-agent.sh), [`install-agent.ps1`](install-agent.ps1) | per-user agent install for Linux/macOS and Windows |
| [`tv/`](tv/) | ways to drive the TV, with a Raspberry Pi kiosk script |

## Where to run the server

The server has three kinds of client:

- **agents** send small HTTPS POSTs, outbound only
- **the TV** keeps one long-lived Server-Sent Events stream open
- **GitHub** sends webhooks, if they are set up

GitHub webhooks are optional. Without them, the GitHub source polls every repo every 2 minutes. See [GitHub webhooks](#github-webhooks).

### Recommended: Tailscale

Use Tailscale if any SSH box is outside the office network: a cloud VM, a home machine, a box at a customer site. It is also the safest choice if they are all inside.

- Every agent machine, the TV driver and the server join one tailnet. Nothing is exposed to the internet.
- `tailscale serve` gives the server a real HTTPS address, `https://branchwall.<tailnet>.ts.net`, with no certificates to manage.
- With Tailscale ACLs, agent machines and the TV can reach only the server, on port 443.
- You don't need `--tv-key`: being on the tailnet is the access control. (The server still notes on its Status page that the TV page is open to anyone who can reach it.)
- Tell the server its tailnet name: set `--public-url https://branchwall.<tailnet>.ts.net` (`BRANCHWALL_PUBLIC_URL`) or `--allowed-hosts branchwall.<tailnet>.ts.net` (`BRANCHWALL_ALLOWED_HOSTS`). The TV and settings pages answer only to names the server knows, so that a web page elsewhere cannot point its own name at the server's address and read the board (DNS rebinding). IP addresses, `localhost` and bare hostnames such as `branchwall` always work; anything else gets a 403 that names the flag.

Compose setup: in [`compose.yaml`](compose.yaml), uncomment the `tailscale` service and its volume, remove the server's `ports:` lines, and uncomment `network_mode: "service:tailscale"`. Then create a tagged, reusable auth key in the Tailscale admin console and put it in `deploy/.env` as `TS_AUTHKEY`. On a host that already runs Tailscale without Docker, `tailscale serve --bg 8080` does the same job.

#### Machines outside the tailnet (Funnel)

Some machines may not be able to join the tailnet: a contractor's laptop, a customer's box, or GitHub sending webhooks. Tailscale Funnel can publish one port of the server to the internet for them, without opening anything else.

The server's `--public-listen` (`BRANCHWALL_PUBLIC_LISTEN`) starts a second listener that serves **only**:
- the agent API: `POST /api/v1/events`, `GET /api/v1/repos`, `GET /api/v1/whoami`, `GET /api/v1/agent/update`, each needing a person's token, and the signed agent release files at `GET /api/v1/agent/download/…` (when `--agent-dist` is set)
- `POST /api/v1/join`, which swaps a one-use join code for a token (rate-limited), and the install scripts `GET /install.sh` and `GET /install.ps1`
- `POST /github/webhook`, which needs GitHub's signature
- `GET /healthz`

Everything else on it, including the TV page, its state and stream, and the settings page, returns 404. Funnel forwards public port 8443 to that listener, and port 443 stays tailnet-only.

| Who | Address |
|---|---|
| TV, settings page, agents on the tailnet | `https://branchwall.<tailnet>.ts.net` |
| agents outside the tailnet | `https://branchwall.<tailnet>.ts.net:8443` |
| GitHub App webhook URL | `https://branchwall.<tailnet>.ts.net:8443/github/webhook` |

Setup:

1. In the Tailscale admin console, turn on HTTPS certificates (DNS page) and allow Funnel for the server's tag in the access policy:

   ```json
   "nodeAttrs": [{ "target": ["tag:branchwall"], "attr": ["funnel"] }]
   ```

2. In `deploy/.env`, set `BRANCHWALL_PUBLIC_LISTEN=127.0.0.1:8081`.
3. In `compose.yaml`, mount [`tailscale-serve-funnel.json`](tailscale-serve-funnel.json) in place of `tailscale-serve.json`, then run `docker compose up -d`.
4. On an outside machine: `branchwall-agent join https://branchwall.<tailnet>.ts.net:8443 --token bw_…`

Without Docker, on a host that already runs Tailscale: start the server with `--public-listen 127.0.0.1:8081`, then run `tailscale serve --bg 8080` and `tailscale funnel --bg --https=8443 http://127.0.0.1:8081`.

Things to know:
- Funnel only offers ports 443, 8443 and 10000, and public traffic goes through Tailscale's relays.
- Never funnel port 443 or the main listener. That would publish the TV's state, which has everyone's names, and the settings sign-in.
- Revoking a person's token on the settings page cuts off their agent at once, inside or outside the tailnet.
- `tailscale serve` and Funnel connect to the server from `127.0.0.1`, so by default every client looks like one address and shares the per-address limits (10 join attempts and 5 sign-in attempts a minute; an IPv6 /64 counts as one address, and wrong passwords are also capped at 30 a minute overall). Add `--trusted-proxies 127.0.0.1,::1` (`BRANCHWALL_TRUSTED_PROXIES`) to use the client address Tailscale puts in `X-Forwarded-For`, and to let its `X-Forwarded-Proto` mark the sign-in cookie `Secure` (an `https://` `--public-url` does that too). Only do this when nothing but the proxy can reach the server's ports from that address.
- Without Funnel, GitHub webhooks cannot reach a tailnet-only server. The GitHub source then keeps polling every 2 minutes, so CI lamps and merges show up to 2 minutes late.

### Office LAN

Use the office LAN if every agent machine, the TV and the server share one network, and no SSH box lives elsewhere.

- Run the server on any always-on machine (compose option A, or the systemd unit), and point agents at `http://<host>:8080`.
- Open the TV and settings pages by IP address or bare hostname (`http://branchwall:8080`), or list the dotted names people use, e.g. `--allowed-hosts branchwall.office.example` (`BRANCHWALL_ALLOWED_HOSTS`).
- Agents send their token in a header. On plain HTTP, anyone on the LAN who can sniff traffic can read it. Prefer HTTPS: put Caddy in front with an internal CA (`tls internal`, then install the root on clients), or use a certificate for an internal name.
- Webhooks need a route from the internet, or you rely on polling.
- `--tv-key` is optional.

### Public HTTPS behind a reverse proxy

Use this only if neither of the above works, for example cloud SSH boxes where you can't install Tailscale.

- Put the server behind a TLS reverse proxy on a public name, and set that name with `--public-url https://<name>` (or `--allowed-hosts <name>`). The proxy must pass the browser's `Host` header on (Caddy does; in nginx, `proxy_set_header Host $host;`), or send the upstream address, which is an IP address and always accepted.
- Agents authenticate with per-person tokens, and the settings page with the admin password (rate-limited). Set `--tv-key` so the TV page, state, stream and art pack files need `?key=…`, because without it anyone could watch the board.
- Use a long random admin password. Consider restricting `/settings/` and `/admin/` to office IPs at the proxy.
- Webhooks work directly.

## Reverse proxy (Caddy)

The TV stream `GET /api/v1/stream` is Server-Sent Events. The proxy must not buffer it and must not time it out. The server sends a ping every 20 s, so any idle timeout over 30 s is fine.

```caddyfile
branchwall.example.com {
	# No `encode` here: compressing text/event-stream makes the proxy buffer it.
	# The payloads are small JSON anyway.

	# Optional: settings only from the office.
	# @admin_outside {
	# 	path /settings/* /admin/*
	# 	not remote_ip 203.0.113.0/24
	# }
	# respond @admin_outside 403

	reverse_proxy 127.0.0.1:8080 {
		# Flush every write straight away. Caddy already does this for
		# text/event-stream; being explicit guards against a later `encode`.
		flush_interval -1
	}
}
```

Caddy sets `X-Forwarded-For` and `X-Forwarded-Proto`. The server believes `X-Forwarded-For` only from the addresses in `--trusted-proxies`: set `--trusted-proxies 127.0.0.1,::1` when the proxy runs on the same host, so the request log and the per-address limits (sign-in, join codes, webhook failures) see the real client. Without it every client looks like the proxy and shares those limits.

For nginx, the equivalent for the stream:

```nginx
location /api/v1/stream {
    proxy_pass http://127.0.0.1:8080;
    proxy_http_version 1.1;
    proxy_set_header Connection "";
    proxy_buffering off;
    proxy_cache off;
    proxy_read_timeout 1h;
    gzip off;
}
```

Serve Branchwall at the root of a host name of its own. A sub-path (`/branchwall/`) does not work without rewriting paths at the proxy: the TV page fetches `/api/v1/stream` and `/api/v1/state` by absolute path, and the sign-in cookie is set for `/admin/api/`.

## Running the server

### Docker Compose

```sh
cd deploy
cp branchwall.env.example .env   # set BRANCHWALL_ADMIN_PASSWORD at least
docker compose up -d
docker compose logs -f server
```

Then open `http://<host>:8080/settings/`. To build locally instead of pulling `ghcr.io/branchwall/branchwall`, swap `image:` for the commented `build:` line.

About the image: it is `gcr.io/distroless/static`, nonroot (uid 65532). The binary is static (`CGO_ENABLED=0`; `modernc.org/sqlite` is pure Go), and the web pages and the timezone database are compiled in. The image has no shell, so it has no Docker `HEALTHCHECK`. Probe `GET /healthz` from outside instead (an uptime monitor, Kubernetes `httpGet`, or the reverse proxy's health checks).

### systemd (no Docker)

```sh
sudo install -m 0755 branchwall-server_linux_amd64 /usr/local/bin/branchwall-server
sudo install -d -m 0750 /etc/branchwall
sudo install -m 0600 deploy/branchwall.env.example /etc/branchwall/branchwall.env   # edit it
sudo install -m 0644 deploy/branchwall-server.service /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now branchwall-server
```

The unit runs with `DynamicUser`, a private state directory and a strict sandbox. For the GitHub App key, see the `LoadCredential` note at the top of the unit.

### Configuration

All flags have environment variables. The full table is in [docs/protocol.md](../docs/protocol.md#server-configuration). The ones you set in practice:

| Env | |
|---|---|
| `BRANCHWALL_ADMIN_PASSWORD` | required for the settings page |
| `BRANCHWALL_TV_KEY` | needed only for public deployments: the TV page then needs `?key=…` |
| `BRANCHWALL_GITHUB_APP_ID`, `BRANCHWALL_GITHUB_KEY_FILE` | the GitHub App |
| `BRANCHWALL_GITHUB_TOKEN` | instead of an App, a read-only personal access token for trying it out (environment only) |
| `BRANCHWALL_GITHUB_WEBHOOK_SECRET` | turns on the GitHub webhook (environment only); see [GitHub webhooks](#github-webhooks) |
| `BRANCHWALL_GITHUB_POLL`, `BRANCHWALL_GITHUB_RESYNC` | how often to resync every repo without webhooks (default `2m`) and with them (default `10m`) |
| `BRANCHWALL_PUBLIC_URL` | the address agents use, if not the settings page's own (see [Adding a machine](#adding-a-machine)); its host name is also one the TV and settings pages answer to |
| `BRANCHWALL_ALLOWED_HOSTS` | other host names the TV and settings pages answer to, e.g. `branchwall.<tailnet>.ts.net` (IP addresses, `localhost` and bare hostnames always work) |
| `BRANCHWALL_PUBLIC_LISTEN` | a second listener with only what outside machines need, for [Funnel](#machines-outside-the-tailnet-funnel) |
| `BRANCHWALL_TRUSTED_PROXIES` | the reverse proxies whose `X-Forwarded-For` the server believes, e.g. `127.0.0.1,::1` behind `tailscale serve` |

## GitHub App

Creating the App, its permissions, webhook events and installing it on the repos: see [pkg/github/README.md](../pkg/github/README.md). The webhook URL is `https://<server>/github/webhook`. Without an App the server still works, and lanes are built from agent updates only.

## GitHub webhooks

Webhooks make pushes, PRs, tags and CI show up on the TV within a few seconds instead of at the next poll. They are optional.

**GitHub must be able to reach the server.** Use a public HTTPS name, or on a tailnet-only server [Funnel](#machines-outside-the-tailnet-funnel) with `--public-listen`. If GitHub cannot reach it, nothing breaks: the source keeps polling every 2 minutes (`BRANCHWALL_GITHUB_POLL`).

1. Make a secret, `openssl rand -hex 32`, and set it as `BRANCHWALL_GITHUB_WEBHOOK_SECRET` (environment only; there is no flag, so it does not show in `ps`). Restart the server. Without the secret, `POST /github/webhook` answers 404.
2. Give GitHub the same secret and the URL `https://<server>/github/webhook` (with Funnel: `https://branchwall.<tailnet>.ts.net:8443/github/webhook`):
   - **GitHub App** (`BRANCHWALL_GITHUB_APP_ID`): on the App's settings page, *General → Webhook*: tick *Active*, fill in **Webhook URL** and **Webhook secret**. Then under *Permissions & events → Subscribe to events* tick *Push*, *Create*, *Delete*, *Pull request*, *Check suite*, *Check run*, *Status* and *Release* (and optionally *Workflow run*, which needs *Actions: Read-only*). An App's webhook covers every repo it is installed on.
   - **Personal access token** (`BRANCHWALL_GITHUB_TOKEN`): add a webhook on each repo (*Settings → Webhooks → Add webhook*), or once on the organisation (*Organization settings → Webhooks*, needs an org owner) to cover all its repos. **Payload URL** as above, **Content type `application/json`** (the default form encoding is refused with 415), **Secret** as above, *Let me select individual events* with the same events as for an App.
3. GitHub sends a `ping` straight away. Check *Recent Deliveries* on the webhook's page: it should show `202`. A `401` means the secrets differ; `404` means the server has no secret set; `415` means the content type is not JSON.

What the server does with a delivery: it checks the signature (HMAC-SHA256, constant-time), answers `202` straight away, and marks the repo to be fetched again from the API 2 s later, so a burst of pushes becomes one resync. CI events only recompute that commit's CI. The payload itself is never applied, and repos not on the server's list are ignored. Deliveries are capped at 5 MiB.

Once a signed delivery has arrived (the `ping` counts), the source polls only every 10 minutes (`BRANCHWALL_GITHUB_RESYNC`), as a safety net for missed deliveries. If none arrives for an hour, it goes back to polling every 2 minutes.

## Adding a machine

On each machine that runs Claude Code (or Codex, or Copilot CLI), SSH boxes included:

1. On the settings page, **People**, type the machine's name under *New token for a machine* and press **Create token**. The **Add a machine** panel opens with a one-use **join code** (`BWJ-…`, valid for 30 minutes). The token itself is never shown: the agent gets it by swapping the code.
2. Pick one of:
   - **Install and join**, one line in a terminal on that machine:

     ```sh
     curl -fsSL https://<server>/install.sh | sh -s -- --version vX.Y.Z BWJ-XXXX-XXXX-XXXX
     ```

     ```powershell
     & ([scriptblock]::Create((irm https://<server>/install.ps1))) -Version vX.Y.Z BWJ-XXXX-XXXX-XXXX
     ```

     The script installs the agent, then runs `branchwall-agent join` with the code. To pick the AI tools rather than let `join` find them, add `--tool claude-code,copilot` (PowerShell: `-Tool claude-code,copilot`; the ids are `claude-code`, `codex`, `copilot`); it is passed to `join --tool`. Run on a machine that already reports from some tools (to update it), `join` keeps exactly those and names any new tool it found, with the command to add it. It knows which server to join because the server writes its own address into the script it serves (see [The install scripts](#the-install-scripts)). The agent itself comes from GitHub Releases. Only if that download fails, and the server serves agent releases (`--agent-dist`), does the script say that GitHub could not be reached and use the server's copy instead, with the same checks.

     When the server's address is plain `http://`, the panel shows a warning and, instead of piping the server's script into a shell (anyone on the network could swap it), gets the script from GitHub, downloads the agent from this server with `--from` (which checks the release signature) and names the server with `--server`:

     ```sh
     curl -fsSLo install-agent.sh https://raw.githubusercontent.com/branchwall/branchwall/v0.4.1/deploy/install-agent.sh && sh install-agent.sh --from http://<server>/api/v1/agent/download/v0.4.1 --version v0.4.1 --server http://<server> BWJ-XXXX-XXXX-XXXX
     ```

     The join still travels unencrypted to an http server; put it behind https.

   - **Paste into your AI chat**: a prompt for Claude Code (or a generic one for other AI tools) that has the AI show every command, download the install script and ask before running it, preview the settings change with `join --dry-run`, ask again, join, check `status`, and explain how to undo. It holds a one-use **join code** that expires after 30 minutes, not the token, because chat tools keep transcripts. Leave the AI tool's permission prompts on.
   - **Agent already installed?** The panel also has the plain `join` command with the code.

   A server without join codes (one embedded with a store that has none) shows the token instead, and the commands run `join --token` after installing.
3. Check the machine on the People page: the token's **Agent** column shows the agent version, **official** or **self-built**, whether it is **current**, has an **update available** or is **outdated** (older than the server's minimum), and when it was last seen.

To reconnect a machine later, or to set one up after the panel is closed, press **Join code** on its token: the panel shows the same install commands with a new code. Using the code gives the token a new secret, so a machine still using the old one stops reporting until it joins with the code.

From the server's shell instead: `branchwall-server token --person alex --name Alex --label laptop` prints a token once.

### The address in the commands

The panel uses the settings page's own address. If agents reach the server somewhere else (Tailscale Funnel's `:8443`, a public name), set `--public-url` (`BRANCHWALL_PUBLIC_URL`), e.g. `https://branchwall.<tailnet>.ts.net:8443`. `/install.sh` and `/install.ps1` are served on the `--public-listen` listener too.

### The install scripts

[`install-agent.sh`](install-agent.sh) (Linux, macOS) and [`install-agent.ps1`](install-agent.ps1) (Windows). The server serves them at `/install.sh` and `/install.ps1` with one line filled in: the marker line `SERVED_BY='' SERVED_DIST=''` (PowerShell: `$ServedBy = ''; $ServedDist = ''`) gets the server's address (`--public-url`, else the address the request came to) and whether it serves agent releases (which makes it the fallback when the download from GitHub fails). Every other byte is the file in this folder. To check, compare the served script with the repo's copy of the same version: `diff <(curl -fsSL https://<server>/install.sh) install-agent.sh` shows only that line.

- **One step with a join code.** A `BWJ-…` code as the argument (or `--code` / `-Code`) makes the script run `branchwall-agent join <server> --code <code>` after installing. The server is the one that served the script, or `--server` / `-Server`; run from a file without either, the script stops before installing. Without a code it prints the `join` command to run.

- **Per user, never sudo or admin.** Linux/macOS: `~/.local/bin`; Windows: `%LOCALAPPDATA%\Programs\branchwall`, without changing `PATH` (the hooks `join` writes call the agent by its full path, and the script prints commands with it).
- **Pinned and checked.** `--version vX.Y.Z` (`-Version`) installs that release; the settings page fills in the server's own version when it is a release tag, otherwise the latest release. Every download is checked against the release's `checksums.txt` (SHA-256), and `checksums.txt` against its Ed25519 signature, `checksums.txt.sig`, made by the release workflow. The public key is built into the scripts (the same as [`release-key.pub`](release-key.pub)), so a swapped binary *and* checksum list on a mirror or server is caught too. The check uses `openssl` (OpenSSL 3; on macOS Homebrew's `openssl@3`, on Windows the copy in Git for Windows). A signature is **required** for every source, `--from` included; `--no-require-signature` (`-NoRequireSignature`) is the only way to install without one (an unsigned mirror, or no OpenSSL that can check it), and a signature that is present and wrong always stops the install. The signed `checksums.txt` names its release (`# version: vX.Y.Z`), and the scripts refuse it when that is not the `--version` asked for. Downloads are https only, redirects included (`curl --proto '=https' --proto-redir '=https'`, `wget --https-only`), unless you give `--from` an `http://` URL yourself; then the script warns, and the signature check still applies. Checking by hand: [docs/releasing.md](../docs/releasing.md#verifying-a-download).
- **Non-interactive.** They never prompt, so they work from scripts and AI tools. Errors stop the script with a message and a non-zero exit (the PowerShell script throws instead of exiting, so a failure in the one-liner does not close the window).
- **Where the binary comes from.** GitHub Releases first, anonymously; `GH_TOKEN` or a logged-in `gh` CLI are used when present (for a private fork, or to avoid GitHub's rate limit on a shared address). A script served by a server with agent releases falls back to that server's copy (`<server>/api/v1/agent/download/<version>`, or `latest` without `--version`) only when the GitHub download fails, and says so on stderr. Without `--version` the two "latest" releases may differ; the output names the source and the release it installed. `--from <url>` / `-From <url>` downloads from that URL only (a mirror, or a Branchwall server that serves the release files, `checksums.txt` and `checksums.txt.sig`), with no GitHub and no fallback. Every source gets the same checks, and a download that fails one stops the install rather than trying the other source.
- **Uninstall.** `branchwall-agent leave` removes its hooks and saved token; then delete the binary. Or `sh install-agent.sh --uninstall` / `install-agent.ps1 -Uninstall`, which do both (and on Windows take the folder off the user `PATH` if an install before v0.1.1 put it there).

### Agent versions

Agents send `X-Branchwall-Agent: <version> <os>/<arch>` with every request. The server records it per token and answers with `X-Branchwall-Agent-Min` (and `agent_min` in the repo list). Agents older than the minimum are flagged on the People page, and `branchwall-agent status` on the machine prints a one-line warning. The minimum is `protocol.MinAgentVersion` unless `--min-agent-version` (`BRANCHWALL_MIN_AGENT_VERSION`) sets another. Only `major.minor.patch` is compared; development builds (`dev`, a bare commit) are never flagged. An agent that sends no version shows as *version not reported*.

### Agent updates from the server

Give the server the agent release files and agents can update themselves from it, with no GitHub access:

```sh
mkdir -p /srv/branchwall/agent-dist/v0.5.0
gh release download v0.5.0 --repo branchwall/branchwall --dir /srv/branchwall/agent-dist/v0.5.0 \
  --pattern 'branchwall-agent_*' --pattern checksums.txt --pattern checksums.txt.sig
branchwall-server --agent-dist /srv/branchwall/agent-dist ...     # or BRANCHWALL_AGENT_DIST
```

One folder per version; add new ones while the server runs (it re-reads the folder every minute, or press Rescan on Updates). The server offers a version only when `checksums.txt.sig` is a valid signature by the Branchwall release key and the signed `checksums.txt` names that folder's version, and agents check both again themselves, so a copied or tampered folder can't push a binary the release workflow didn't build. The settings page's **Updates** page sets what agents do (automatic, notify only or off) and can pin a version, for example to roll every machine back. The same folder serves the install scripts: `/install.sh` and `/install.ps1` fall back to it when GitHub cannot be reached, and `install-agent.sh --from https://<server>/api/v1/agent/download/latest` uses only it. `latest` redirects to the pinned version, else the newest release, for every file; if that release has no build for the machine's platform the download fails with a 404 rather than installing an older one (give `--from …/download/v0.4.0` for that). Details: [docs/protocol.md](../docs/protocol.md#agent-updates).

### Server update notice

The server checks the GitHub releases API for a newer Branchwall release twice a day and shows "Branchwall vX is available (you run vY)" on the settings page. It never downloads or installs anything. When the check fails (no internet access, say), it fails quietly (debug log only) and nothing shows. Turn it off with `--update-check=false` (`BRANCHWALL_UPDATE_CHECK=off`), or point `--update-feed` at another URL serving the same JSON.

## Backups

Almost all state worth keeping is in one SQLite file, `branchwall.db`, in the data directory. It holds the repo list, people, token hashes and join-code hashes, display settings, the per-server salt and recent ticker events. Uploaded art packs are folders in `packs/` next to it: copy that folder too, or keep the pack zips. Live sessions are in memory and rebuild themselves from the next hook events. The server keeps the data directory at mode 0700 (when its own user owns it) and the database files at 0600, tightening older copies at start.

Take a consistent copy with SQLite's online backup. It is safe while the server runs:

```sh
# compose (the image has no shell, so use a throwaway container on the volume)
docker run --rm -v branchwall_data:/data -v "$PWD":/backup alpine:3 \
  sh -c 'apk add -q sqlite && sqlite3 /data/branchwall.db ".backup /backup/branchwall-$(date +%F).db"'

# systemd (DynamicUser keeps the state under /var/lib/private)
sudo sqlite3 /var/lib/private/branchwall/branchwall.db ".backup /root/branchwall-$(date +%F).db"
```

Run it nightly from cron or a systemd timer and keep a few copies off the machine. To restore, stop the server, put the file back as `branchwall.db` (owned by the service user), and start it again. If you lose the database, everyone needs a new token.

## Releases

Cutting a release, the signing key and checking a download against its signature: [docs/releasing.md](../docs/releasing.md).

