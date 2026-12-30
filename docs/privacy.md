# Privacy

Branchwall shows *metadata about work in progress* on a shared screen: which AI coding sessions are running, in which repo and on which branch, and what state each is in. It never collects the work itself. It has no leaderboards, scores, streaks or rankings, and nothing on the TV or the settings page compares people.

This page lists exactly what is collected, what is never collected, how long things are kept, who can see what, and the controls that limit what the TV shows. The settings page's **Privacy** page has a short version of it. Wire formats are in [protocol.md](protocol.md).

## What is collected

### From each agent, per hook event

One event per hook firing (`protocol.Event`). The server rejects any other field. Each person can turn the optional fields off on their own machine: see [Choosing what your machine sends](#choosing-what-your-machine-sends).

| Field | What it is |
|---|---|
| `session` | SHA-256 of a random per-machine salt plus the AI tool's session id. The id itself never leaves the machine. |
| `agent` | the tool: `claude-code`, `codex` or `copilot` |
| `kind` | what happened: `session_start`, `prompt`, `tool`, `permission`, `stop`, `subagent_start`, `subagent_stop`, `session_end` |
| `repo` | the `origin` remote as `github.com/owner/name`, only if the repo is on the server's list |
| `branch` | the current git branch, only with `repo` (or with `folder`, below) |
| `unpushed` | how many commits on the branch are not on `origin` yet (0 to 99), only with `branch` |
| `folder` | off by default. Only if the person opted in on their machine (`branchwall-agent folders share`), and only for work outside the listed repos: the last part of the folder's path (`notes`), or `~`, instead of `repo` |
| `os`, `remote` | linux, windows or macos (left out when the person turned it off); whether the session runs over SSH |
| `at` | when the hook fired |
| `name` | the worker's name, if one is set on the machine (`branchwall-agent name`) or, only when the admin turned chat names on, the text in `[...]` in the chat title. Never the title. |
| `hidden` | `true` when the person ran `branchwall-agent hide` |

For work anywhere other than a listed repo (a repo not on the list, or a folder that is not a repo), the event carries none of `repo`, `folder`, `branch` and `unpushed` by default: the server learns only that the person has a session running somewhere else, and the TV shows it in the odd-jobs corner as *elsewhere*. A person who wants the corner to say more can opt in on their own machine with `branchwall-agent folders share`, which adds the folder's last path part and its branch; `branchwall-agent folders private` turns it off again. Agents up to v0.1.3 always send the folder name and branch.

Each request also carries the agent's version and platform (`X-Branchwall-Agent: v0.4.1 linux/amd64`; the version alone when the person turned `os` off), whether it is an official or a self-built binary and its commit (`X-Branchwall-Agent-Build: official 3f9c2a1b7d0e`), and its token. The person is never in the event: the server knows it from the token. `branchwall-agent log` prints the last 20 event batches exactly as sent, `hidden` included. The agent's other requests carry no event data: on `join` it checks its token (`GET /api/v1/whoami`), about once an hour it fetches the repo list (`GET /api/v1/repos`, whose reply also carries the team policy below), and the daily update check sends its version, build source (`official` or `self-built`), OS and architecture as query parameters.

### Choosing what your machine sends

`branchwall-agent privacy` lists the optional fields and turns them off or on, for that machine only. The choice is saved in the agent's `config.json` (`privacy_off`) and kept across `join` and updates. The server is never told the choice; it only receives smaller events. A field that is off is not even read where that can be avoided, is never queued, and is stripped from anything queued before it was turned off, so `branchwall-agent log` shows exactly what went out.

| Setting | When off, the agent… | The TV shows… |
|---|---|---|
| `remote` | sends `remote: false` for every session and does not look at `SSH_CONNECTION` or `SSH_TTY` | no cloud over the worker |
| `os` | leaves `os` out of events and the platform out of `X-Branchwall-Agent` (the daily update check still sends OS and architecture in its query, to pick the right download; the server does not store them) | no OS chip |
| `branch` | does not read `.git/HEAD`; sends no branch, and so no unpushed count | the session on the repo's trunk, as for a detached checkout |
| `unpushed` | does not count commits that are not pushed | no `↑3` tag and no pale "local" commits |
| `worker` | sends no name and never reads chat titles, even when the admin turned chat names on | the token's name from the settings page, or the person's name |
| `detail` | sends `prompt` as `tool`, and no `subagent_start` or `subagent_stop`; `permission` is kept | busy instead of thinking vs. working, and no helpers |
| `folder` | off by default; the same switch as `folders share` / `folders private` (above) | *elsewhere* for work outside the listed repos |

Always sent: the hashed session id, the AI tool, the hook kind, the time, `hidden` when set, and the repo when it is on the server's list (a session needs a lane; `hide` and `pause` cover not appearing at all).

- `branchwall-agent privacy off remote os`, `privacy on branch`, `privacy minimal` (every field off) and `privacy all` (every field on except folder names, which stay as `folders` set them). `branchwall-agent status` shows a `Fields:` line.
- `join --privacy minimal` or `join --privacy-off remote,os` sets the choice while joining; `join` also saves `BRANCHWALL_PRIVACY_OFF` when it is set, so an install script run with it does too.
- `BRANCHWALL_PRIVACY_OFF=remote,os` (or `none`, or `minimal`) in the environment the hooks run in replaces the saved list there, for a container or a shared machine. It can turn folder names off but never on.
- **Servers older than this feature require `os`** and answer 400 to an event without it. A new agent learns from the repo list (`accepts: ["no_os"]`) whether the server takes such events; when it does not and `os` is off, the agent sends nothing to that server (as if paused), and `privacy` and `status` say so. Every other field has always been optional on the wire, so old servers accept the smaller events.
- An admin can turn fields off for every machine with the team policy ([below](#what-agents-may-send)). It adds to what each person turned off and never turns anything back on; `privacy` shows such a field as `off  team policy`.
- Nobody is told that someone shares less: the TV and the settings page show the same placeholders as for any session without that detail. Still inferable: a worker with no OS chip among workers with one, and on the settings page a token with an agent version but no platform.

### From GitHub

Only when a GitHub App or token is configured, and only for listed repos that are not hidden: branch names, the trunk's recent commit hashes and times, pull request numbers and draft state, CI status, merges, tags and releases. Commit messages and authors come with the commit lists the server reads. They are used only to work out which branch a merge brought in and how a PR was merged. The server's commit cache, in memory only and bounded in size, keeps for each commit its first line, a SHA-256 of the whole message (never the rest of it), and the author's and committer's names, emails and dates. None of it is written to the data store or logged. The TV is sent none of it except the branch name a merge commit's first line names (`Merge pull request #12 from acme/feat-x` shows as a merge of `feat-x`). No code, file names or diffs.

For the TV's markers it also reads the open pull requests' labels (name and colour), milestones (title, due date, open and closed counts), review state (approved, changes requested or waiting for review, and since when) and whether they have merge conflicts. Reviewers' and requested reviewers' logins are used only to work out the review state: they stay in the in-memory request cache with the rest of the decoded answer, and are never written to the data store, logged or sent to the TV. The labels and milestones of a pull request on a hidden branch are left out of the TV's state, like its number.

### Kept by the server

People (id, name, helmet colour, chosen worker design, when they were added), their tokens (stored only as SHA-256 hashes, with a label, a worker name and design, when each was made, last use and the last reported agent version, platform and build), one-use join codes (only as SHA-256 hashes, for 30 minutes or until used), each person's agent last-seen time, the repo list (with nicknames and trunk overrides), the display, privacy and agent-update settings, notices, installed art packs, and the ticker (each line's time, kind, repo, text and the person it is about; the text names the person, as they were named when it was written, and the repo and branch). The last use, last-seen times and ticker are history, subject to the [retention limit](#the-retention-limit).

## What is never collected

Code, diffs, prompts, the AI's replies, chat titles, file contents, file names, full paths (at most the last part of the working folder's path, as `folder` above), commands, tool names, tool input or output, notification text and transcripts. The agent decodes only the few hook fields it needs (see [internal/agent/README.md](../internal/agent/README.md#what-is-sent)) and skips the rest without keeping it. To fill in the fields above it also reads, on the machine only, the files under the repo's `.git` (the `origin` URL, the current branch, and refs and objects to count unpushed commits) and, only when the admin turned chat names on, the chat's title from the tool's transcript file, of which only the `[Name]` is sent.

## How long it is kept

| What | Where | How long |
|---|---|---|
| Live sessions | server memory only | until 8 hours after their last event, a `session_end`, the token that reported it being revoked, or a server restart. After a `session_end` the session's hashed id is remembered for 10 minutes, so a late event cannot bring it back. |
| Ticker lines | the data store | the newest 200, and none older than the retention limit (below); the TV shows the newest 30 |
| Branches, commits, PRs, CI | server memory (from GitHub) | what GitHub has now; merged branches show for 7 days. Besides that, a bounded cache of commits and compares already fetched (see [From GitHub](#from-github)) until it is full or the server restarts. Nothing is written to the data store. |
| Agent queue | the person's machine | until sent; `branchwall-agent leave` deletes it |
| Each person's agent last-seen time; each token's last use and last reported agent version, platform and build | the data store | until the retention limit (below), or until an admin deletes the person or token |
| People, tokens, settings | the data store | until an admin deletes them; deleting a person deletes their tokens (with any join code), last-seen time and privacy setting. Ticker lines about them stay until they age out (the newest 200, and the retention limit). |
| Server log | wherever the server's output goes | each request's method, path (without the query), status, duration and client address (`--request-log`), and admin actions such as creating or revoking a token, by person and token id; for as long as the operator keeps the log |

There is no history of sessions, no per-person activity log and no export.

That is what `branchwall-server` does. A program that embeds the server can set a recorder ([embedding.md](embedding.md#recording-the-wall)), which is given the state the TV gets, after the privacy settings below, and may keep it. Whoever runs that program decides whether it does, and for how long.

### The retention limit

`--retention` (`BRANCHWALL_RETENTION`) caps how long the server keeps the history above: ticker lines, agents' last-seen times, and tokens' last use with the agent version, platform and build they last reported. It takes days (`30d`), weeks (`2w`) or a duration (`36h`), at least `1h`; `0` means no time limit. A server embedded in another program can set it per workspace ([embedding.md](embedding.md#retention)).

- **Default: no time limit.** A default limit would delete data that admins have not chosen to delete; the ticker is already capped at 200 lines, and the rest is one timestamp per person and per token. Privacy-minded installs should set one (`--retention 30d`, say).
- The server prunes when it starts, every hour, and within seconds of the limit changing. It deletes in batches of 500 with a short pause between them, so agents' writes are never held up for long. Ticker lines past the limit leave the TV at once, and a line that is already older than the limit (an old event from GitHub) is never stored.
- A token whose last use is past the limit is kept and keeps working; only its last-use time and the agent version, platform and build it reported are cleared, so the settings page shows it as not used yet until the agent next reports. People, tokens, repos and settings are configuration, not history, and are never pruned.
- Live sessions are not affected: they already end 8 hours after their last event.
- The settings page shows the limit in force on the **Status** page (*History kept*) and in the **Privacy** page's statement. It is read-only there.
- An embedder's data store prunes only if it implements `RetentionStore` ([embedding](embedding.md#optional-store-extensions)); without it the limit still applies to the TV's ticker, and the Status page says the store does not delete old records.

## Who can see what

| Who | Sees |
|---|---|
| The TV, and anyone who can open it (with the TV key, when one is set) | live sessions, branches and the ticker, after the privacy settings below, and the installed art packs' files |
| Admins, on the settings page | real names, tokens (labels, last use, agent versions), each person's agent last-seen time, the number of live sessions, and all settings |
| Each person | their own machine's state: `branchwall-agent status` |
| The public listener (`--public-listen`) | no names and no settings: it serves only the agent API (with a token), join codes, install scripts, signed agent release files, the GitHub webhook and `/healthz` |

## Privacy controls

Set on the **Privacy** page of the settings (`GET/PUT /admin/api/privacy`). The server applies them while it builds the TV's state, so the state, the live stream and the ticker never contain what they hide, whatever TV page or script reads them. The settings page keeps showing real names.

### How each person is named on the TV

A workspace default, and a choice per person:

- **Name**: as on the People page. Worker names (chat titles, the machine's name, the token's name) replace it on the worker's tag. This is the default.
- **Initials**: "Ada Lovelace" shows as `AL` (the first letter of up to three words).
- **Pseudonym**: an alias the admin types, agreed with the person. Without one, the person is shown anonymously.
- **Anonymous**: the worker only, with no name tag, a neutral grey helmet and the tool's usual design. Everyone anonymous looks alike; the header shows only how many anonymous sessions are live. Ticker lines say "A worker's session …".

Outside Name, the TV gets an opaque id instead of the person's id, and no worker name.

### What agents may send

The team policy: unticking a field under **What agents may send** stops every machine sending it (`collect_off` in `PUT /admin/api/privacy`). The fields are the ones each person can turn off themselves (above): SSH, OS, branch names (and with them unpushed counts), unpushed counts, worker names, detailed activity and odd jobs' folder names.

- **Agents** learn the policy with the repo list, about once an hour and on `join`, and from then on neither read nor send those fields, whatever their person chose. A person cannot turn on what the policy turns off (`BRANCHWALL_PRIVACY_OFF=none` included); they can turn more off.
- **The server** also clears those fields from every event it receives, from the moment the policy is saved, and from the sessions already on the TV. So nothing it keeps or shows has them, whatever agent version is reporting. Agents too old to know the policy, or that have not fetched it yet, still **send** the fields until they update: the server drops them on arrival, after they have crossed the network.
- A policy can only turn fields off. It cannot make an agent send what its person turned off, and the server is never told what each person chose, so this page cannot show it.
- The statement at the bottom of the Privacy page lists what the policy turns off.

### Hiding a person

**Hide** on the Privacy page keeps a person off the TV completely: none of their sessions, no ticker lines (they are not even kept), and they are not in the TV's data. Their agents keep reporting, so the admin's Status page still counts their sessions, and un-hiding shows them again at once.

A person can hide their own machine without asking an admin: `branchwall-agent hide` (and `branchwall-agent show` to undo it). Every event then carries `hidden: true`; the server accepts it but keeps that session and its ticker lines off the TV. A server too old to know about hiding rejects those events, so nothing shows there either. `branchwall-agent pause` stops sending anything at all.

### Hiding repos

A hidden repo has no lane. Sessions in it, odd jobs in a folder with its name, and ticker lines about it are left out, and it is no longer fetched from GitHub. It stays on the agents' repo list on purpose: that way agents report it as a repo (which the server can hide) rather than as a folder name.

### Hiding branch names

Patterns, one per line: `*` matches any run of characters, including `/`; `?` matches one character; case is ignored. `security/*` hides `security/cve-12` and `Security/a/b`; `*-embargo` hides `release-embargo`. A matching branch still appears, so the picture stays true, but its name is replaced by `private branch` and a short code everywhere: the branch, its merges, the sessions on it, odd jobs, and the ticker. The code is the same for the same branch while the server runs, and cannot be turned back into the name. Its PR number, its PR's labels and milestone, the commit it forked from and the commit it was merged as are left out too, since on a public repo any of them leads to the name (the trunk's own commits are still listed, as for every repo). A repo's trunk is never hidden.

### Session counts in the header

By default the TV's header lists each person with a helmet and their number of live sessions ("Alex 1 · IL 1"). Even with no names that can read as a comparison between people. **Live sessions in the header** (settings, Display → Screen; `display.header_people`) changes it: *Each person and their count* (`people`, the default), *Just the total* (`totals`: "3 sessions") or *Nothing* (`none`). The working, thinking, waiting, idle and asleep counts on the right show either way. A TV can override it for itself (`?header_people=` in its address, or its quick settings). It changes what the header draws, not what the TV is sent: the sessions themselves still carry their person (or an opaque id), so use the naming modes above to hide who is who.

### Service status and notices

The TV's status chips (`health` in the state) carry no person data and no names: pkg/github reports fixed phrases such as "GitHub App not installed on a repo", and hidden repos are not fetched, so they never count. A message from an embedder's own health check that names a hidden repo (its id, `owner/name`, name or nickname) or a hidden branch is replaced with a neutral "GitHub sync failing" before it reaches a TV. Notices are written by admins (or by the program embedding the server) and shown as written.

## What these controls do not cover

- **The admin.** Admins always see real names, tokens and last-seen times. Choose admins accordingly.
- **What people can infer.** In initials or pseudonym mode a colleague may still recognise someone from their helmet colour, chosen worker design, which repos and branches they work on, or when. Anonymous mode removes colour and design but not the where and when. Hiding the person removes everything.
- **GitHub data.** Branches, PRs and merges come from GitHub and are not tied to a person in Branchwall, so hiding a person does not hide their pushed branches. Hide the branch names or the repo for that.
- **Branch names in an unhidden repo.** Only names that match a pattern are hidden.
- **Ticker lines without a recorded person** (from a data store that does not keep it) are recognised by the person's current name at the start of the line. A line about someone renamed or deleted since is left out when the default mode hides names, and shown as it was saved otherwise. Lines also keep the person's name as it was in the data store: the privacy settings change what the TV is sent, not what is stored.
- **State-file mode** (`--state-file`) serves a JSON file as it is; the privacy settings do not apply there.
- **Views are not a privacy control.** A view (a TV showing a named set of repos, [protocol.md](protocol.md#views)) applies on top of the settings above: hidden repos and people stay hidden in every view. But on a self-hosted server any TV, or anyone with the TV key, can ask for any view or for all repos with `?view=`; to keep a repo off every TV, hide it. The state a view's TV is sent still lists the whole team (`people`: names, or what the naming mode shows, and colours), though its header shows only people with sessions in the view.
- **The TV key.** Without one, anyone who can reach the server's main address can open the TV, its state and the art pack files.
