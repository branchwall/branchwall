# Security model

What Branchwall's agent sends and keeps to itself, how releases are signed and checked, how secrets are stored, and how the server protects itself. Every claim here can be checked in the code; the links point to it. To report a vulnerability, see [SECURITY.md](../SECURITY.md).

- [The agent](#the-agent)
- [Releases and installs](#releases-and-installs)
- [Tokens, join codes and passwords](#tokens-join-codes-and-passwords)
- [The server](#the-server)
- [What this does not protect against](#what-this-does-not-protect-against)

## The agent

The agent runs on each developer's machine, inside the hooks of Claude Code, Codex CLI and Copilot CLI. It sees more than anything else in Branchwall, so it is built to send as little as possible.

**What it sends**, once per hook event: a salted hash of the session id, which AI tool it is, the kind of event, when it happened, the repo (only if the repo is on the server's list) or else the last part of the folder name, the branch, how many commits are unpushed, the OS, whether the session runs over SSH, an optional worker name, and whether the person has hidden their machine. Each request also carries the agent's version, build and its token. The full list is in [privacy.md](privacy.md#from-each-agent-per-hook-event) and the wire format in [`protocol.Event`](../pkg/protocol/protocol.go).

**What it never sends:** prompts, the AI's replies, chat titles, code, diffs, file names or paths, commands, tool names, tool input or output. The agent reads only the hook fields it needs (the session id, the working folder and the event name; see [`event.go`](../internal/agent/event.go)) and skips the rest of the hook's input unread.

- **The session id never leaves the machine.** The agent sends SHA-256 of a random per-machine salt plus the id. The salt is never sent, so the server cannot link the hash to anything.
- **The server rejects any field it does not expect.** Batches are decoded strictly (unknown fields and trailing data are a 400), and each field is checked against a pattern (`protocol.DecodeBatch`). An agent that tried to send more would be refused, not quietly accepted.
- **You can see exactly what was sent.** `branchwall-agent log` prints the last 20 requests as they went out. `branchwall-agent hide` keeps your machine off the TV, and `branchwall-agent pause` stops sending entirely.
- **Its files are private to you.** The token, salt and offline queue live under your user config folder, files mode `0600` in a `0700` folder (on Windows, the user profile's permissions).

## Releases and installs

- **Signed checksums.** Every release has a `checksums.txt` (SHA-256 of every binary, and a line naming the version) signed with the project's Ed25519 release key. The public key is in [`deploy/release-key.pub`](../deploy/release-key.pub) and is built into the binaries and the install scripts.
- **The install scripts check before installing.** [`install-agent.sh`](../deploy/install-agent.sh) and [`install-agent.ps1`](../deploy/install-agent.ps1) check the download's SHA-256 against `checksums.txt`, then the signature with the built-in key, then, when you ask for a version, that the signed version is that one. A signature that is present and wrong always stops the install. The shell script's downloads are https-only, redirects included, unless you point it at an `http://` URL yourself. They install per user, never with sudo or as admin.
- **Self-update checks the same things.** The agent installs an update only if the signature verifies with the key built into it, the signed version is the one offered, and the download's SHA-256 matches ([`update.go`](../internal/agent/update.go)). A server, a mirror or anyone between them cannot hand out a binary the project did not sign. Only official builds update themselves automatically.
- **Signing is separated from building.** In the [release workflow](../.github/workflows/release.yml), the jobs that run tests and builds (and so run code from every dependency) hold no secrets. The job that holds the signing key runs only the small `tools/sign` program on the files the build produced.
- **Build provenance.** Each binary and the container image get a GitHub build provenance attestation, which `gh attestation verify` checks.
- **Reproducible builds.** The same source and Go version give byte-for-byte the same binaries on any machine, and CI checks this on every pull request. You can rebuild a release and compare hashes yourself.
- **Pinned base images.** The container's base images are pinned by digest, not just by tag.

How to check a download by hand, and how the signing key is kept and rotated: [releasing.md](releasing.md#verifying-a-download).

## Tokens, join codes and passwords

- **Agent tokens** are 256 random bits (`bw_…`). The server stores only their SHA-256 and shows the token once, when it is made ([`sqlitestore`](../pkg/server/sqlitestore/store.go)). A stolen database does not give working tokens. Each person can have several tokens (one per machine), and an admin can revoke one on its own; its sessions leave the TV at once.
- **Join codes** let a machine join without anyone copying a token. A code is used once, expires after 30 minutes, and is stored only as a hash. Redeeming it gives the token a new secret in the same transaction, so the code cannot be used twice. Join attempts are rate-limited per address and failed ones across all addresses.
- **The admin password** is never stored in the database; it comes from a flag or environment variable. Sign-in compares it in constant time and is limited to 5 tries a minute per address and 30 wrong passwords a minute overall. Sessions are random, held in memory for 12 hours (a restart signs everyone out), in an `HttpOnly`, `SameSite=Strict` cookie scoped to the admin API, marked `Secure` over HTTPS.
- **The TV key** (`--tv-key`), when set, guards the TV page, its state, its stream and the art pack files. It is compared in constant time, kept in an `HttpOnly` cookie after the first visit, and wrong keys are rate-limited. The server warns on its Status page when there is no TV key, or when it or the admin password is shorter than 12 characters.
- **The database** is created mode `0600` in a `0700` data folder, readable only by the server's own user.

## The server

These are in [`pkg/server`](../pkg/server/) and covered by its tests.

- **Security headers on every response:** `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer` (so a `?key=` in the TV's address never leaks), and framing only by the same origin (`X-Frame-Options: SAMEORIGIN`, CSP `frame-ancestors 'self'`). The settings page has a strict Content Security Policy: its own scripts and styles only, no inline scripts, no plugins.
- **Art packs** (uploaded by admins) are served as images and JSON only, with `Content-Security-Policy: default-src 'none'; sandbox`, and only to someone with the TV credential.
- **CSRF guard.** Every admin write needs an `X-Branchwall: 1` header, which a page on another site cannot send without the server's permission, plus the `SameSite=Strict` cookie.
- **DNS rebinding guard.** The pages and APIs a browser uses answer only to host names the server knows ([`hostcheck.go`](../pkg/server/hostcheck.go)), so a page on another site cannot point its own name at your server and read the board.
- **Rate limits** on sign-in, join codes, wrong TV keys, failed GitHub webhook signatures, agent requests per token, and agent downloads per address. An IPv6 `/64` counts as one address, so a host cannot get a fresh limit by changing addresses. `X-Forwarded-For` is believed only from proxies listed in `--trusted-proxies`.
- **Size limits** on request bodies (agent batches, admin API, join codes, art packs, webhooks), on the number of open TV streams (overall and per address), on repos and on art packs.
- **Strict input.** Agent batches and admin API bodies reject unknown fields. Worker names may use only letters, digits and a few marks, and the server removes invisible and bidirectional control characters from branch, folder, person and repo names, so they cannot reorder or hide what the TV shows.
- **GitHub webhooks** need a valid `X-Hub-Signature-256`; a delivery without a well-formed one is refused before its body is read.
- **A public listener that shows nothing.** `--public-listen` serves only what machines outside your network need (the agent API, join codes, install scripts, downloads and the GitHub webhook), never the TV, its state or the settings page.
- **Request logs** record the method, path, status, time and client address, never the query string (which may hold the TV key), headers or bodies.
- **Privacy settings are applied on the server**, before anything reaches a TV, so the state and stream never contain what the settings hide, whatever page or script reads them ([privacy.md](privacy.md#privacy-controls)).
- **Read-only GitHub access.** The GitHub App the server uses asks only for read-only permissions, and the server never reads code or diffs ([pkg/github/README.md](../pkg/github/README.md)).

## What this does not protect against

- **The admin.** Admins see real names and can change what the TV shows. Choose them accordingly.
- **A server reached over plain HTTP.** Tokens, join codes and the TV key travel in the clear. Put the server on Tailscale, a private network or behind HTTPS ([deploy/README.md](../deploy/README.md)). Releases are still checked against the signature, so an attacker on the network cannot swap the agent binary on an update, but the install script itself should then come from GitHub; the settings page shows the command for that.
- **A server with no TV key** is open to anyone who can reach its main address. That is fine on a private network you trust; the Status page says so either way.
- **A compromised developer machine.** Anyone who controls the machine can read its token and send events as that person. Revoke the token from the settings page.
