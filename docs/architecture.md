# Architecture

How the parts of Branchwall fit together. The exact wire formats, routes and flags are in [protocol.md](protocol.md).

## Components

### Agent: `branchwall-agent`

**Where it runs.** On every machine where an AI coding tool runs: Claude Code, OpenAI Codex CLI or GitHub Copilot CLI ([internal/agent/TOOLS.md](../internal/agent/TOOLS.md)). Hooks fire on the machine running the tool, so a session started in an SSH terminal is only visible to an agent on that SSH box. Each agent sends straight to the server, so a remote session stays visible when the laptop that started it goes offline.

**What it is.** A single Go binary with no runtime to install and no dependencies outside the standard library. Install scripts for Linux, macOS and Windows put it in the user's own folder, with no sudo or admin.

**Commands:**
- `branchwall-agent join <server-url> --token <token>` (or `--code <join code>`) saves the server address and token in a file only the user can read. It then adds hook entries for every supported tool it finds installed (`~/.claude/settings.json`, `~/.codex/hooks.json`, a file of its own in `~/.copilot/hooks/`), merging rather than replacing, and recognises its own entries by their command so that `leave` can remove exactly those.
- `branchwall-agent leave` removes the hooks and the saved token (`--tool` removes one tool's hooks only).
- `branchwall-agent status`, `pause` and `resume` do what their names say.
- `branchwall-agent hide` keeps sending but asks the server to keep this machine's sessions off the TV; `show` undoes it.
- `branchwall-agent name <name>` sets the machine's worker name for the TV (`join --name` does the same); `name --clear` removes it.
- `branchwall-agent log` prints exactly what was sent (the last batches, kept on the machine).
- `branchwall-agent update` installs the agent release the server's admin chose, after checking its signed checksums (`--check`, `--rollback`).
- `branchwall-agent version` prints the version and build.
- `branchwall-agent hook [--tool <tool>] <EventName>` is what each hook runs.

**What each hook run does:**
1. Reads the hook's JSON from stdin.
2. Works out the allowed fields (see below).
3. Appends the event to a small local queue, starts a detached sender and exits 0 within milliseconds.
4. The sender posts the queue with a 2 s timeout. If the server cannot be reached, the events stay queued and go out with the next one.

**Constraints:**
- It must never slow down or block the AI tool.
- It only observes. It never answers permission prompts or changes what the tool does, and its hooks print nothing.

### Server

- A small Go service with these jobs:
  - an HTTP API for agents, plus join codes and the agent install scripts
  - a GitHub source that polls the API, and an optional endpoint for GitHub webhooks
  - a live Server-Sent Events stream to TV pages
  - the settings page and its admin API
- Current state is kept in memory. SQLite holds configuration and recent events; art packs are folders next to it.
- Configuration covers:
  - the repo list, with nicknames and default-branch overrides
  - people, with name, helmet colour and tokens
  - display options such as scene style, odd-jobs corner, dimming hours and which worker each AI tool gets
  - art packs
- The settings page needs a sign-in. The TV page is read-only, and needs a key only when the server is reachable from outside.
- The server can also run inside another Go program, with its own storage and sign-in ([embedding.md](embedding.md)).

### TV page

- A static page in a full-screen browser. It connects to the stream and draws the scene on a canvas, at whole-number pixel scales, zooming out to fit more repos ([web/tv/README.md](../web/tv/README.md)).
- Every style lays its lines out with one layout (`web/tv/lines.js`: along and across the trunk); Pipeworks and Branch Line draw them in code, Ledger (`web/tv/ledger.js`, the default style, no pixel art) draws its own in any of four directions, and a scene pack with its own lines has them drawn from its tiles by the scene engine (`web/tv/engine.js`), in any direction the pack declares ([docs/packs.md](packs.md#lines-the-scene-engine)).
- It needs no input and reconnects on its own.

## What a session update contains

| Field | Example | Where it comes from |
|---|---|---|
| `session` | `7f3a…` | hash of the tool's session id and a per-machine salt |
| `agent` | `claude-code` / `codex` / `copilot` | the tool whose hook fired |
| `repo` | `github.com/<org>/storefront` | normalised `origin` remote of the hook's working folder. Sent **only** if it matches the server's repo list, which the agent fetches on `join` and refreshes now and then. |
| `folder` | `notes` | last part of the working folder's path. Off by default: sent only when `repo` is not and the person opted in (`branchwall-agent folders share`). Without it, work outside the listed repos is a session with no repo, folder or branch, shown as "elsewhere" in the odd-jobs corner. |
| `branch` | `feat/product-list` | current git branch: only with `repo`, or with `folder` |
| `kind` | `tool` | the hook event, normalised (table below). The server works out the state. |
| `os` | `linux` / `windows` / `macos` | the agent's platform |
| `remote` | `true` | the `SSH_CONNECTION` or `SSH_TTY` environment variable is set |
| `at` | timestamp | |
| `name` | `Bret` | optional worker name: the `[...]` part of the Claude Code chat title when the admin turned on chat names, else the machine's default from `branchwall-agent name` |

The person is never sent. The server knows it from the token. The server also counts sub-agents from `subagent_start` and `subagent_stop`, so the agent keeps no per-session state beyond a small cache of chat-title names (below).

### Privacy: worker names

A worker can have its own name on the TV ("Bret"). It comes from, in order: the chat title, the agent's `name` command, or a per-token name set on the settings page. Only the chat title touches private data, so it has extra rules:

- It is **off** by default. The admin turns it on with *Name workers from chat titles* (`display.chat_names`); the agent learns the setting with the repo list (`GET /api/v1/repos`) and reads nothing while it is off.
- Only Claude Code chats are read; other tools use the machine's name.
- When it is on, the hook reads at most the last 256 KiB of the session's transcript (`transcript_path` from the hook input) to find the newest `custom-title` line, or else the session's file in `~/.claude/sessions/`. It keeps only the text inside the title's first `[...]`, and only if it passes the name rules (1–24 letters, digits, spaces, `.`, `-`, `_`, `'`).
- The title itself is **never sent, logged or stored**. The transcript path is never sent either. The agent caches, per session hash, the transcript's size, modification time, read offset and the extracted name (`names.json` in its config folder, mode 0600), so it does not rescan on every hook. `leave` deletes it.
- A title like "Fix login for ACME [Bret]" sends `"name":"Bret"` and nothing else.

## Hooks and TV states

Claude Code's hooks are below. Codex and Copilot CLI map their own hooks to the same kinds ([TOOLS.md](../internal/agent/TOOLS.md)).

| Claude Code hook | What the TV shows |
|---|---|
| `SessionStart` | worker appears, in the your-turn pose |
| `UserPromptSubmit` | thinking |
| `PreToolUse`, `PostToolUse` | working |
| `PermissionRequest`, or `Notification` for a permission prompt | waiting for approval, with a flag and ! |
| `Stop` | your turn, with the mug |
| `SubagentStart`, `SubagentStop` | number of helpers |
| `SessionEnd` | worker leaves |
| no events for 30 minutes (decided by the server) | asleep |
| no events for 8 hours | removed |

The `PermissionRequest` hook is registered observe-only and `async`: it prints nothing, so Claude Code shows its normal prompt, and async hooks cannot return a decision at all. See [HOOKS.md](../internal/agent/HOOKS.md).

## Repos and CI (GitHub)

**Access.** A read-only GitHub App installed on the repos to show, with read access to metadata, contents, pull requests, checks and commit statuses. A read-only personal access token works too, for trying it out. Whatever the permissions allow, the server calls only a fixed list of GitHub endpoints (branches, pull requests, commit lists, tags, releases, CI on a commit, one GraphQL query for ahead/behind counts, and the installation lookups) and refuses any other request before it is sent: never file contents, trees, blobs, archives or diffs. The list, and why each call is made, is in [pkg/github/README.md](../pkg/github/README.md#every-call-it-makes).

**Webhooks:** `push`, `create` and `delete` for branches and tags, `pull_request`, `check_suite`, `check_run`, `status`, `workflow_run` and `release`. Each only marks a repo (or one commit's CI) to fetch again from the API after a 2 s debounce; payloads are not applied directly. Without webhooks the source polls every 2 minutes, with them every 10 as a safety net.

**What the server keeps for each repo:**
- the default branch
- branches, with how far each is ahead of and behind its base (counts only, from a GraphQL query)
- open PRs and recent merges
- tags
- the latest CI result for each branch's newest commit

**Working out the merge method.** GitHub does not report it directly, so it is inferred:
- a merge commit has two parents
- a squash leaves one new commit on the base for the whole PR
- a rebase copies the PR's commits onto the base one by one

**CI systems.** Any CI that reports to GitHub checks or statuses works, including GitHub Actions and self-hosted runners.

**develop.** If a repo has a `develop` branch, it is drawn as a second trunk. "Ahead" means commits on `develop` that are not on the default branch.

**Matching sessions to branches.** Sessions are matched to branches by repo and branch name. A branch that has not been pushed still appears, from the agent's updates, but without CI.

## Security

- The server serves plain HTTP unless `--tls-cert` and `--tls-key` are set; put it behind TLS (its own certificate, a reverse proxy or a VPN) whenever agents reach it over a network you do not trust. Each person has their own token, which can be revoked on the settings page. Tokens are stored on each machine in a file only that user can read.
- The agent sends only the fields above. The server rejects unknown fields and oversized requests.
- Agents only make outbound connections. Nothing listens on client machines.
- The server must be reachable from every machine with an agent. For cloud SSH boxes, prefer a VPN such as Tailscale over exposing the server publicly.

