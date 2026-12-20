# branchwall-agent

`branchwall-agent` puts your AI coding sessions on the office Branchwall TV. It is a single binary with nothing else to install. It hooks into the AI tools on the machine where they run and sends a few facts about each session to the Branchwall server.

Supported tools (details, sources and gaps in [TOOLS.md](TOOLS.md)):

| Tool | `--tool` | Hooks file the agent edits |
|---|---|---|
| Claude Code | `claude-code` | `~/.claude/settings.json` (`$CLAUDE_CONFIG_DIR/settings.json`) |
| OpenAI Codex CLI | `codex` | `~/.codex/hooks.json` (`$CODEX_HOME/hooks.json`) |
| GitHub Copilot CLI | `copilot` | `~/.copilot/hooks/branchwall.json` (`$COPILOT_HOME/hooks/`), a file of its own |

Install it on every machine where you run these tools, SSH boxes included. A session inside an SSH terminal is only visible to an agent on that box.

## Install

The easy way is the install script, which picks the build for your platform, downloads it from GitHub Releases (or, if GitHub cannot be reached, from the Branchwall server that served the script, when it has agent releases), checks its SHA-256 against the release's signed `checksums.txt` and installs it for your user only (no sudo or admin). A Branchwall server serves it at `/install.sh` and `/install.ps1`; the settings page shows the exact one-line command with the server's address and a pinned version (see [deploy/README.md, "Adding a machine"](../../deploy/README.md#adding-a-machine)).

```
# macOS / Linux, into ~/.local/bin; installs, then joins with the code
curl -fsSL https://branchwall.example.com/install.sh | sh -s -- --version v0.4.1 BWJ-XXXX-XXXX-XXXX

# Windows (PowerShell), into %LOCALAPPDATA%\Programs\branchwall
& ([scriptblock]::Create((irm https://branchwall.example.com/install.ps1))) -Version v0.4.1 BWJ-XXXX-XXXX-XXXX
```

Without a join code the script only installs, and prints the `join` command to run.

To choose the tools, add `--tool` (PowerShell: `-Tool`) with a comma list of `claude-code`, `codex`, `copilot`; the script passes it to `join --tool` and refuses any other name. Without it, `join` picks as described under [Join](#join): every tool it finds on a first join, and the same tools again when you run the installer to update.

```
curl -fsSL https://branchwall.example.com/install.sh | sh -s -- --version v0.4.1 --tool claude-code,copilot BWJ-XXXX-XXXX-XXXX
& ([scriptblock]::Create((irm https://branchwall.example.com/install.ps1))) -Version v0.4.1 -Tool claude-code,copilot BWJ-XXXX-XXXX-XXXX
```

By hand: download the binary for your platform (linux/amd64, linux/arm64, darwin/arm64, darwin/amd64, windows/amd64) and put it somewhere permanent. The hooks point at the binary's absolute path, so if you move it, run `join` again.

```
# macOS / Linux
install -m 755 branchwall-agent ~/.local/bin/

# Windows (PowerShell)
mkdir $env:LOCALAPPDATA\Programs\branchwall; copy branchwall-agent.exe $env:LOCALAPPDATA\Programs\branchwall\
```

To build it from source, use Go 1.27 or later; it has no dependencies outside the standard library. From the repo root, `make build` puts `branchwall-agent` in `bin/`, with the version and commit set (`pkg/buildinfo`) so `version`, `status` and the server can tell which build it is. A plain `go build ./cmd/branchwall-agent` works too, but reports its version as `dev`. Either way the binary counts as self-built, so it is never replaced by an automatic update.

Requirements: an AI tool with hooks support. For Claude Code on Windows, 2.1.139 or later, because the hooks use exec form there. Codex CLI needs hooks turned on (the default in recent versions) and asks you to trust new hooks once with `/hooks`. Copilot CLI needs a version that reads `~/.copilot/hooks/`. See [TOOLS.md](TOOLS.md).

## Join

Ask whoever runs the server for a token (settings page → People → *New token for a machine*; the **Add a machine** panel that opens has the commands ready), then:

```
branchwall-agent join https://branchwall.example.com --token bw_xxxxxxxx
```

To keep the token out of your shell history, you can set `BRANCHWALL_TOKEN` instead of passing `--token`.

Or use a **join code** instead of the token: `BWJ-XXXX-XXXX-XXXX`, from the settings page (it comes with every new token, and People → a token → *Join code* makes one for an existing token). It is what the settings page's paste-into-your-AI-chat prompt uses, because chat tools keep transcripts and a code is worthless once used.

```
branchwall-agent join https://branchwall.example.com --code BWJ-7KQ2-M4XP-3RTV --dry-run   # checks the code, does not use it
branchwall-agent join https://branchwall.example.com --code BWJ-7KQ2-M4XP-3RTV
```

A code works once and expires after 30 minutes. `join` swaps it for the token (`POST /api/v1/join`) and saves the token in its config file like `--token` does; the token is never printed. Using a code gives the token a new secret, so the token shown on the settings page, or a machine that already used it, stops working. Case, dashes and spaces in the code don't matter.

`join` does four things:

1. Checks the token with the server (`GET /api/v1/whoami`) and fetches the list of repos the TV shows.
2. Saves the server address, the token, a random per-machine salt and the repo list in `branchwall/config.json` in your user config folder. The file has mode 0600 in a 0700 folder. The folder is `~/.config/branchwall` on Linux, `~/Library/Application Support/branchwall` on macOS and `%AppData%\branchwall` on Windows. On Windows the file modes are mostly ignored; your user profile's permissions keep the file private.
3. On a first join, adds hook entries for every supported tool it finds installed on the machine (its config-folder variable is set, its folder is in your home directory, or its command is on `PATH`; Claude Code if it finds none). For Copilot CLI the folder alone is not enough: `~/.copilot` must hold `config.json` or `session-state/`, which the CLI writes itself, or a hook file of your own in `hooks/`. When the machine already has Branchwall hooks in some tools (joined to this server or another), `join` without `--tool` updates exactly those tools and adds no others, so running the installer again to update never hooks a tool you didn't choose; for each tool it finds but leaves out it prints one line with the command that adds it (`branchwall-agent join <server> --tool copilot`). It prints why it picked each tool (e.g. `Claude Code (found ~/.claude)`) and lists the tools it skipped, so it never creates a folder such as `~/.codex` for a tool you don't have. For Claude Code that is the user settings (`~/.claude/settings.json`, or `$CLAUDE_CONFIG_DIR/settings.json` when that is set); for the other tools see the table above. It keeps every other setting and hook, makes a one-time backup next to the file (`<file>.branchwall-bak`), and writes the file atomically. If any file is not valid JSON, `join` stops and changes nothing. For Copilot CLI it writes a file of its own and never touches yours.
4. Can be repeated safely: running it again replaces its own entries and never duplicates them.

Options:

- `--name <name>` gives this machine's workers a name on the TV (see [Worker names](#worker-names)). Running `join` again without `--name` keeps the name you had.
- `--tool <tools>` hooks only these tools, a comma list such as `--tool codex` or `--tool claude-code,copilot`, installed or not, and always wins over what `join` would pick. Tools hooked by an earlier `join` stay hooked. On a machine already joined to that server, `join <server-url> --tool codex` needs no token or code: it reuses the saved token and keeps the offline queue.
- `--privacy minimal` or `--privacy-off remote,os` chooses which optional fields this machine sends (see [Choosing what is sent](#choosing-what-is-sent)). Without either, `join` saves `BRANCHWALL_PRIVACY_OFF` when it is set, and a re-join keeps the choice you had.
- `--settings <path>` uses a different Claude Code settings file.
- `--dry-run` checks the token (or the join code, without using it) and prints which tools it would hook and why, the tools it would leave out, and the change it would make to each file, without writing anything.

New sessions show up on the TV right away. Running Claude Code sessions pick up the hooks when Claude Code reloads its settings; Codex and Copilot CLI read their hooks when a session starts, so restart those.

## Everyday commands

| Command | What it does |
|---|---|
| `branchwall-agent status` | server, who you are, the version and build (official or self-built, commit), the binary's path and sha256, how updates work here and the last update check, the worker name, whether chat names are on, whether sharing is on, whether folder names are shared, which optional fields are not sent (`Fields:`), queued events, last send result, repo list age, whether the hooks are installed, and each supported tool as hooked, found but not hooked (with why and the command that adds it) or not found |
| `branchwall-agent log` | print exactly what this machine sent: the last 20 request bodies, byte for byte (`-n 5` for fewer, `--json` for the raw lines, `--queue` for events still waiting) |
| `branchwall-agent update` | install the agent release the server's admin chose (asks first; `--yes` doesn't). `--check` only says what it would do; `--version v0.5.0` asks for a given release |
| `branchwall-agent update --rollback` | put back the binary the last update replaced (run it again to go forward) |
| `branchwall-agent name <name>` | set this machine's worker name, e.g. `branchwall-agent name Bret` (several words are fine: `name Mary Jo`) |
| `branchwall-agent name` | print the name |
| `branchwall-agent name --clear` | remove it; the TV shows your name again |
| `branchwall-agent pause` | stop sending. Hooks stay installed but do nothing. Your sessions fall asleep on the TV after 30 minutes. |
| `branchwall-agent resume` | start sending again |
| `branchwall-agent hide` | keep sending, but ask the server to keep this machine's sessions off the TV and out of its ticker. Takes effect with the next hook. The admin's Status page still counts the sessions. |
| `branchwall-agent show` | appear on the TV again |
| `branchwall-agent folders` | say what is sent for work outside the board's repos: `private` (the default) or `share` |
| `branchwall-agent folders share` / `private` | opt in to, or out of, sending the folder name and branch for work outside the board's repos ([below](#work-outside-the-boards-repos)) |
| `branchwall-agent privacy` | list the optional fields this machine sends, each on or off and why ([below](#choosing-what-is-sent)) |
| `branchwall-agent privacy off remote os` / `on branch` | stop sending fields, or start again: `remote`, `os`, `branch`, `unpushed`, `worker`, `detail`, `folder` |
| `branchwall-agent privacy minimal` / `all` | every optional field off; or every one on except folder names, which stay as `folders` set them |
| `branchwall-agent leave` | remove exactly the agent's hooks from every tool (your other hooks stay), the saved token, the queue and the state |
| `branchwall-agent leave --tool codex` | remove one tool's hooks only; the others keep reporting. A folder `join` made for the hooks (such as `~/.copilot/hooks`) goes too once it is empty; a folder that holds anything else stays |
| `branchwall-agent version` | print the version |

`status` also prints the agent's version. When the server says it wants a newer agent (`Version: … is OUTDATED`), run `branchwall-agent update`, or the install command again: either replaces the binary in place and the hooks keep working. The agent learns the server's minimum with the repo list, about once an hour.

## Updates

A server started with `--agent-dist` hands out agent releases, and its admin picks on the settings page (Updates) what agents do: **Automatic**, **Notify only** or **Off**, optionally pinned to one version.

`branchwall-agent update` (by hand, or the daily automatic check) installs a release only when all of these hold:

1. `checksums.txt` carries a valid Ed25519 signature from the Branchwall release key, which is built into the agent (`pkg/buildinfo`). The server cannot hand out a binary the release workflow did not sign.
2. The version signed in `checksums.txt` (its `# version:` line) is the version the server named. An old release cannot be passed off as another.
3. The download's sha256 matches that signed `checksums.txt`.
4. The new binary runs, and `branchwall-agent version` says the expected version and platform.

It then swaps the binary in place and keeps the old one as `branchwall-agent.previous` next to it; `branchwall-agent update --rollback` swaps them back. On macOS and Linux the swap is one atomic rename, so a hook starting at that moment runs either the old or the new binary. On Windows a running `.exe` cannot be replaced, so the agent renames it to `branchwall-agent.exe.previous` and moves the new one in (undoing the first step if the second fails); hooks that are already running finish with the old one.

**Automatic checks.** A hook never contacts the server about updates and never waits. It reads a small state file (`update.json`) and, about once a day (24 hours plus up to 4 random hours, so a team's machines don't all ask at once; the first check is 10 minutes plus up to 4 random hours after `join`), starts `branchwall-agent update --auto` in the background. That runs one at a time (`update.lock`) and:

- installs only when the server's policy is Automatic, the binary is an **official** build, and this machine has not opted out;
- never replaces a **self-built** binary (one you compiled yourself): it only notes "update available" in `status` and the log;
- never moves to an older version on its own. Versions are ordered by [semver](https://semver.org/) precedence, so `v0.5.0-rc.1` is older than `v0.5.0`, and a version that cannot be ordered is left for you to install. When the admin pins an older version, the automatic check only notes it: run `branchwall-agent update` to follow the pin, or set `"auto_downgrade": true` in `config.json` to let this machine follow older pins on its own. The server alone cannot move agents back;
- logs a warning when the server address is plain `http://`. What is installed is still checked against the release signature, but the token and the update check travel in the clear: use `https://`;
- writes what it did to `update.log` in the config folder (at most 128 KiB, one older file kept).

To stop automatic installs on one machine, set `"auto_update": false` in `config.json` (it survives `join`), or `BRANCHWALL_AUTO_UPDATE=off` in the environment the AI tool runs in. The daily check still happens, and `status` says when an update is available.

## Worker names

By default the TV labels your workers with your name. A worker can have its own name instead ("Bret"). The first of these that gives one wins:

1. **The chat title**, only if the server's admin turned on *Name workers from chat titles*. A Claude Code chat titled `Fix login [Bret]` shows its worker as Bret. The name is the text inside the first `[...]`; a title without brackets, or with something that is not a valid name in them, gives none.
2. **This machine's name**, from `join --name Bret` or `branchwall-agent name Bret`.
3. **The token's name**, set by the admin on the settings page (People → the token's Name).

A name is 1 to 24 letters, digits, spaces, `.`, `-`, `_` and `'`. Extra spaces are removed.

How chat titles are read, and what stays private:

- While the setting is off, the agent opens none of Claude Code's files. It learns the setting with the repo list, so a change reaches your machine within about an hour, or at once if you run `join` again.
- When it is on, each hook reads at most the last 256 KiB of the session's transcript to find the newest title, or, if there is none, the session's file in `~/.claude/sessions/` (`$CLAUDE_CONFIG_DIR/sessions/` when set). It reads only what was added since the last hook, so it stays fast on very long chats.
- **The title never leaves your machine** and is never logged or saved. Only the name in the brackets is sent, as `name`.
- To avoid rescanning, the agent keeps `names.json` in its folder (mode 0600): per session hash, the transcript's size, modification time and read offset, and the extracted name. Never the title. `leave` deletes it.
- Claude Code's files are an internal format that may change. If reading them fails for any reason, there is simply no chat name.

## What is sent

Each time a hook fires, one event like this is sent:

```json
{"session":"7f3a…64 hex…","agent":"claude-code","kind":"tool","repo":"github.com/acme/storefront",
 "branch":"feat/product-list","os":"linux","remote":true,"at":"2026-12-10T14:32:05Z"}
```

- **session:** SHA-256 of a random per-machine salt plus the tool's session id (prefixed with the tool's name for tools other than Claude Code, so two tools never share a worker). The raw id never leaves the machine, and the server can't link it to anything.
- **agent:** the tool: `claude-code`, `codex` or `copilot`. The TV draws each tool with its own worker.
- **kind:** what happened: `session_start`, `prompt`, `tool`, `permission`, `stop`, `subagent_start`, `subagent_stop` or `session_end`.
- **repo:** the `origin` remote of the folder the tool is working in, normalised to `github.com/owner/name`. It is sent only if the repo is on the server's list.
- **Anywhere else** (a repo not on the list, or a folder that is not a repo), nothing about where you are working is sent: no repo, no folder, no branch, no unpushed count. The TV shows the session as busy *elsewhere*.
- **folder:** only if you opted in with `branchwall-agent folders share` (see [Work outside the board's repos](#work-outside-the-boards-repos)), sent instead of `repo` for work anywhere else. It is only the last part of the folder's path (for example `notes`), or `~` for your home folder.
- **branch:** the current git branch, only with `repo` (or with `folder` when you opted in).
- **os** and **remote:** your OS, and whether you are connected over SSH (`SSH_CONNECTION` or `SSH_TTY` is set).
- **name:** the worker name, if one is set (see [Worker names](#worker-names)). Left out otherwise.
- **hidden:** `true` after `branchwall-agent hide`: the server accepts the event but keeps the session off the TV. Left out otherwise. A server too old to know it rejects such events, so they do not show there either.
- Your name is not in the event. The server knows it from your token.
- **unpushed:** how many commits on the branch are not on the `origin` remote as last fetched (0 to 99; left out when 0). Only the count, and only with a branch.
- **at:** when the hook fired, by your machine's clock.
- Every request also carries the headers `X-Branchwall-Agent: <version> <os>/<arch>` (for example `v0.4.1 linux/amd64`; the version alone when you turned `os` off) and `X-Branchwall-Agent-Build: <official|self-built> <commit>` (the first 12 hex digits of the commit the agent was built from), so the settings page can show which agent each machine runs and flag old ones.

A complete request body, as `branchwall-agent log` prints it:

```json
{
  "v": 1,
  "events": [
    {
      "session": "3b1f0c9e5a7d…64 hex…",
      "kind": "tool",
      "repo": "github.com/acme/storefront",
      "branch": "feat/product-list",
      "agent": "claude-code",
      "os": "linux",
      "remote": false,
      "at": "2026-12-11T09:14:05.123Z",
      "name": "Bret",
      "unpushed": 2
    }
  ]
}
```

**See it for yourself.** `branchwall-agent log` prints the last 20 request bodies exactly as they were sent (they are kept in `sent.jsonl` in the config folder; `leave` deletes it). `branchwall-agent log --queue` prints events still waiting. With `BRANCHWALL_AGENT_ECHO=1` the sender also writes each body to stderr as it sends it, and with `BRANCHWALL_AGENT_ECHO=/path/to/file` it appends them to that file, which is the useful form for hooks, whose sender runs in the background with no terminal.

Never sent: prompts, the AI's replies, chat titles, code, file contents, file paths, commands, tool names, tool output, notification text and transcript paths. No code and no prompt text ever leaves the machine. The agent reads only `session_id`, `cwd`, `hook_event_name`, `notification_type`, `agent_type`, `transcript_path` and Codex's `parent_thread_id` from the hook input (and Copilot's camelCase spellings of the same), and skips the rest without keeping it. It uses `transcript_path` only on your machine, and only when chat names are on. The server also rejects any field it does not expect.

Git details are read straight from the files under `.git` (worktrees and submodules included). The agent never runs `git`.

### Work outside the board's repos

When the tool works in a repo that is not on the server's list, or in a folder that is not a repo at all, the event carries no `repo`, `folder`, `branch` or `unpushed`. The server shows the session in the TV's odd-jobs corner as busy *elsewhere*, and a permission prompt there reads "Alex's session needs approval elsewhere". That is the default for every machine.

Some people like the corner to say what they are on (`notes`, `dotfiles`). `branchwall-agent folders share` opts this machine in: such work then also carries `folder`, the last part of the working folder's path (or `~`), and, in a git repo, its `branch` and `unpushed` count. Never the rest of the path. `branchwall-agent folders private` goes back to the default; `branchwall-agent folders` says which is on, and so does `status`. The choice is stored as `"share_folders": true` in `config.json` and kept when you `join` again. Agents up to v0.1.3 always sent the folder name and branch.

### Choosing what is sent

Each optional field can be turned off on this machine with `branchwall-agent privacy off <field>…`, and back on with `privacy on <field>…`. Run `branchwall-agent privacy` on its own to see each field and who turned it off:

```
What this machine sends to https://branchwall.example.com:
  always    session id (hashed), AI tool, time, repo and its branch status only for repos on the board's list
  off       remote           you turned it off
  off       os               you turned it off
  on        branch
  on        unpushed
  on        worker
  on        detail
  off       folder           off by default (branchwall-agent folders share to send)
Change with: branchwall-agent privacy on|off <field>…   (or: minimal, all)
```

| Field | When off, the agent… | The TV shows… |
|---|---|---|
| `remote` | sends every session as local, without looking at `SSH_CONNECTION` or `SSH_TTY` | no cloud |
| `os` | leaves `os` out, and the platform out of `X-Branchwall-Agent` | no OS chip |
| `branch` | doesn't read `.git/HEAD`; sends no branch and so no unpushed count | the worker on the trunk |
| `unpushed` | doesn't count unpushed commits | no `↑3` tag |
| `worker` | sends no name and never opens the chat transcript | the machine's name from the settings page, or yours |
| `detail` | sends `prompt` as `tool` and no helper events; `permission` stays | busy rather than thinking or working, no helpers |
| `folder` | the `folders` switch: off by default | *elsewhere* |

The session id, tool, hook kind, time, `hidden` and the repo (only when it's on the server's list) are always sent: without the repo a session has no lane. To send nothing, `pause`; to stay off the TV, `hide`.

- The choice is saved as `"privacy_off": ["remote","os"]` in `config.json`, and kept when you `join` again or update. The server never sees it: it only gets smaller events. What is off is not read where that can be avoided and never queued, and anything queued before you turned a field off has it removed before it is sent, so `branchwall-agent log` shows exactly what left the machine.
- `BRANCHWALL_PRIVACY_OFF=remote,os` (or `none`, or `minimal`) in the environment the hooks run in replaces the saved list there: for a container, a CI box or a shared machine. It can turn `folder` off but never on. Names this agent doesn't know are ignored, and `status` lists them.
- **Team policy.** The server's admin can turn fields off for every machine (settings page, Privacy, *What agents may send*). The agent gets the policy with the repo list, saves it as `policy_off`, and treats those fields as off whatever you chose; `privacy` shows them as `off  team policy`. You can turn more off, never less. When the policy changes back, your own choice applies again.
- **Older servers and `os`.** Servers from before this setting require `os` and would answer 400 (and the batch would be lost). The agent learns from the repo list whether the server takes events without it; if not, it sends nothing to that server while `os` is off, and `privacy` and `status` say so. Every other field was always optional, so older servers take those events as they are.

## How it stays out of the way

- Every hook exits 0 and prints nothing, whatever happens.
- Hooks never approve or deny anything: when the tool asks for permission, the hook only notes that it is waiting, and you get the tool's normal prompt. For Claude Code they are registered as `async`, so Claude Code never waits for them and could not take a decision from them anyway. Codex and Copilot CLI hooks are synchronous with a short timeout (5 s; 2 s for Codex `SessionEnd` and `Interrupt`), but return in milliseconds. Copilot's `preToolUse` is not hooked at all, because a failing `preToolUse` hook blocks the tool call.
- The hook only queues the event and starts a detached background sender, so it takes a few milliseconds. The sender gives up after 2 seconds.
- If the server can't be reached, events wait in a small queue (`queue.jsonl`, at most 500 events or 1 MiB; the oldest are dropped first) and go out with the next event. When many hooks fire at once and one cannot get the queue's lock within a quarter of a second, its event waits in its own file in `queue.d/` instead, and the next write moves it into the queue: a busy moment slows no hook and loses no event.

## Troubleshooting

- **My sessions are not on the TV.** Run `branchwall-agent status`.
  - `Hooks: MISSING`: run `join` again. Something rewrote your settings, or you moved the binary.
  - `Sharing: paused`: run `resume`.
  - `STOPPED, the server rejected the token`: the token was revoked. Get a new one and `join` again. Until then the agent sends nothing and queues nothing.
  - `Last send: … offline` with a growing queue: the server is unreachable from this machine. Check the URL, VPN or Tailscale. The queue is sent when the server is back.
- **My repo shows as an odd job ("elsewhere", or the folder name).** The repo is not on the server's list, or its `origin` is not a plain `host/owner/name` URL. The list refreshes about once an hour; running `join` again refreshes it at once.
- **To see what the agent does,** run a hook by hand with debug output:
  ```
  echo '{"session_id":"test","cwd":"'"$PWD"'"}' | BRANCHWALL_DEBUG=1 BRANCHWALL_NO_DETACH=1 branchwall-agent hook Stop
  ```
  Debug output goes to stderr only. Claude Code never shows it.
- **To check that Claude Code runs the hooks,** start `claude --debug-file /tmp/claude-debug.txt` and search the file for `branchwall-agent hook`.
- **Codex sessions don't show up.** Codex runs new hooks only after you trust them: type `/hooks` in Codex once after `join`, then restart the session.
- **Claude Code shows a "Settings Error".** The agent writes only fields from Claude Code's settings schema, so check what else changed in the file. `settings.json.branchwall-bak` holds your settings as they were before the first `join`.
- **Uninstall:** run `branchwall-agent leave`, then delete the binary. The install scripts do both with `--uninstall` (`-Uninstall` on Windows).
- **`join --code` says the code is unknown.** It was used already, it is more than 30 minutes old, or it was mistyped. Make a new one on the settings page (People → the token → *Join code*).

Environment variables:

- `BRANCHWALL_CONFIG_DIR` moves the agent's folder.
- `BRANCHWALL_DEBUG=1` prints errors on stderr.
- `BRANCHWALL_NO_DETACH=1` sends from the hook process itself, for debugging.
- `BRANCHWALL_TOKEN` gives the token to `join` instead of `--token`.
- `BRANCHWALL_AUTO_UPDATE=off` (or `0`, `false`, `no`) stops automatic installs on this machine ([Updates](#updates)).
- `BRANCHWALL_AGENT_ECHO=1` (or `stderr`) also writes every request body to stderr as it is sent; any other value is a file to append them to. The sender usually runs detached with no stderr, so for hooks the file form is the useful one.
