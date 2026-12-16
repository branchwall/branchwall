# Claude Code hooks: what the agent relies on

What `branchwall-agent` relies on in Claude Code's hooks, and where the docs say so. This page covers Claude Code only. The agent also hooks OpenAI Codex CLI and GitHub Copilot CLI; their events, files and gaps are in [TOOLS.md](TOOLS.md). The detached sender, the queue and the locks described at the end are shared by all three tools.

Sources:

- Hooks reference: https://code.claude.com/docs/en/hooks (raw: https://code.claude.com/docs/en/hooks.md)
- Hooks guide: https://code.claude.com/docs/en/hooks-guide
- Settings: https://code.claude.com/docs/en/settings
- Environment variables: https://code.claude.com/docs/en/env-vars
- Changelog: https://code.claude.com/docs/en/changelog
- Settings JSON schema: https://json.schemastore.org/claude-code-settings.json

## Settings schema

User settings live in `~/.claude/settings.json`, or in `$CLAUDE_CONFIG_DIR/settings.json` when that variable is set ("Claude Code then stores your settings, session history, and plugins there instead", settings page and env-vars page). On Windows `~` means `%USERPROFILE%`. `join` uses `$CLAUDE_CONFIG_DIR` when it is set in the environment. Claude Code also honours `CLAUDE_CONFIG_DIR` set in the `env` block of user settings. The agent can't see that value, so in that case pass `--settings`.

There are three levels: event, then matcher groups, then handlers.

```json
{"hooks": {"PreToolUse": [ {"matcher": "Bash", "hooks": [ {"type": "command", "command": "...", "timeout": 5, "async": true} ]} ]}}
```

- **Matcher:** `"*"`, `""` or an omitted matcher matches everything. A matcher made only of letters, digits, `_`, `-`, spaces, `,` and `|` is an exact string or a list of exact strings. Anything else is an unanchored JS regex. On events with no matcher support (`UserPromptSubmit`, `Stop`, `PostToolBatch`, …), "it is silently ignored". The agent leaves the matcher out everywhere except `Notification`, where it uses `permission_prompt|idle_prompt`. That way Claude Code doesn't even start the agent for other notification types.
- **Command handler fields:** `type` (required), `command` (required), `args`, `async`, `asyncRewake`, `shell`, `onFailure`, `if`, `timeout`, `statusMessage`, `once`. Timeouts are in **seconds**. The default is 600 for command hooks, lowered to 30 on `UserPromptSubmit`.
- **Extra keys are not tolerated.** In the published schema, the hook object, the matcher group and `hooks` itself all have `additionalProperties: false`. The settings page says "a value the schema rejects" causes a *Settings Error* dialog, and Claude Code then skips the file or the entry. **So the agent adds no marker key.** It recognises its own handlers by their command: the binary's base name starts with `branchwall-agent` (`branchwall-agent.exe`, the release asset name `branchwall-agent_linux_amd64`, …) and it is followed by `hook <Event>`, either in the shell string or as `args: ["hook", "<Event>"]`. `join` refuses to run from a binary named otherwise, since `leave` could not find its hooks again.
- **Duplicates:** "If you define the same handler in more than one settings file, it runs once." Matching hooks for one event run in parallel.
- Direct edits to settings files are normally picked up by Claude Code's file watcher, so running sessions see `join` and `leave`.

### Exec form and shell form

When `args` is present, `command` is spawned directly with no shell ("exec form"). That needs v2.1.139 or later (changelog: "Added hook `args: string[]` field (exec form)"). Without `args`, the command string runs in `sh -c` on macOS and Linux. On Windows it runs in Git Bash, or in PowerShell when Git Bash isn't installed. Those shells quote differently: in PowerShell a quoted path on its own is a string expression, not a call ("PowerShell started no program").

**What the agent writes:**

- **Windows:** exec form, `{"command": "C:\\…\\branchwall-agent.exe", "args": ["hook", "<Event>"]}`. No quoting problem in either shell. Needs Claude Code 2.1.139 or later.
- **macOS and Linux:** shell form, `'/path with space/branchwall-agent' hook <Event>`. The path is single-quoted only when it holds characters outside `[A-Za-z0-9_./+:@%-]`. This works on every Claude Code version.

## Events

The agent registers these hooks (the hooks reference lists every event):

| Hook | stdin fields used | Kind sent | Notes |
|---|---|---|---|
| `SessionStart` | session_id, cwd | `session_start` | `source` is startup/resume/clear/compact/fork; all map to session_start |
| `UserPromptSubmit` | session_id, cwd | `prompt` | the `prompt` field is never read |
| `PreToolUse` | session_id, cwd | `tool` | fires inside subagents too (with `agent_id`) |
| `PostToolUse` | session_id, cwd | `tool` | moves the worker back to working after an approval |
| `PostToolUseFailure` | session_id, cwd | `tool` | **addition:** a failed tool is still work in progress |
| `PermissionRequest` | session_id, cwd | `permission` | fires the moment the dialog would show |
| `Notification` | session_id, cwd, notification_type | `permission` for `permission_prompt`, `stop` for `idle_prompt`; others dropped | `message` is never read |
| `Stop` | session_id, cwd | `stop` | not fired on user interrupt |
| `StopFailure` | session_id, cwd | `stop` | **addition:** the turn ended on an API error, so it is your turn |
| `SubagentStart` | session_id, cwd | `subagent_start` | |
| `SubagentStop` | session_id, cwd, agent_type | `subagent_stop`; dropped when `agent_type` is empty | see below |
| `SessionEnd` | session_id, cwd | `session_end` | `reason` is ignored |

The common stdin fields are `session_id`, `prompt_id`, `transcript_path`, `cwd`, `scratchpad_dir`, `permission_mode`, `effort` and `hook_event_name`. Subagent context adds `agent_id` and `agent_type`. Notification adds `message`, `title` (optional) and `notification_type`. SubagentStart adds `agent_id` and `agent_type`. SubagentStop adds `stop_hook_active`, `agent_id`, `agent_type`, `agent_transcript_path` and `last_assistant_message`. SessionEnd adds `reason`. The agent decodes seven fields: `session_id`, `cwd`, `hook_event_name`, `notification_type` and `agent_type` from the table above, `parent_thread_id` (set by Codex on a sub-agent's thread, [TOOLS.md](TOOLS.md)), and `transcript_path`, which every hook uses only when the server turned on chat names: the agent reads the transcript's tail for the newest `custom-title` line and keeps only the `[Name]` in it (see README, "Worker names"). It walks the JSON token by token and skips every other value without keeping it.

A few event details from the docs affect what the TV shows:

- **`Notification`/`permission_prompt`** fires only after the prompt has waited about 6 s with no typing. `PermissionRequest` fires at once, so both are registered. The notification also covers sandbox network prompts, which do not fire `PermissionRequest`.
- **`idle_prompt`** fires about 60 s after Claude finishes, if you haven't typed since.
- **`SubagentStop`** also fires for Claude Code's internal agents (prompt suggestions, `/btw`). For those, `agent_type` is empty when the session runs without `--agent`, and no `SubagentStart` came first. Real subagents always have a type, so an empty `agent_type` is dropped. `SubagentStart` also fires again when a subagent is resumed, and for each message an agent-team teammate handles. The server floors the count at 0, but the count can still drift high in team sessions. This is a known gap.
- **`Stop` does not fire when you interrupt**, including when you reject a permission prompt with Esc. A session then stays "waiting" until the next prompt or event, or until it goes to sleep after 30 minutes.

## Exit codes, stdout, and PermissionRequest being observe-only

From "Exit code output":

- **Exit 0** is success. If stdout is a single JSON object, its fields apply. Plain text or nothing is simply success. Plain-text stdout is added to Claude's context on `UserPromptSubmit`, `UserPromptExpansion`, `SessionStart` and `PostModelSwitch`, and becomes compaction instructions on `PreCompact`. **That is why the agent must print nothing.**
- **Exit 2** is a blocking error on events that can block: stderr becomes the reason and the action stops. On `PermissionRequest`, exit 2 "is not read as a decision".
- **Any other exit code** is a non-blocking error. The action proceeds unless `onFailure: "block"` is set. One exception: on Windows without Git Bash, a failing shell-form `PreToolUse` or `PermissionRequest` hook with `onFailure` unset *blocks*. The agent always exits 0, uses exec form on Windows, and runs async (see below), so none of this applies to it.
- **PreToolUse**, quoting the docs: "Exit code 0 with no output means the hook has no decision to report, so the tool call continues through the normal permission flow… staying silent doesn't approve it."
- **PermissionRequest:** a hook can only allow or deny by returning `hookSpecificOutput.decision.behavior`. No output means no decision, and Claude Code goes on with its normal dialog.
- **Async hooks cannot decide anything at all:** "Async hooks can't block or control Claude's behavior: response fields like `decision`, `permissionDecision`, and `continue` have no effect". Registering `PermissionRequest` and `PreToolUse` with `async: true` makes observe-only structural, not just a promise. The docs also say `onFailure` "has no effect" on background hooks.

## async and timeouts

- `async: true` (command hooks only): "runs in the background without blocking". Claude Code doesn't enforce `timeout` on async hooks. Their output is delivered on the next turn, and completion notices are hidden unless `--verbose` is on. In `-p` mode, async hooks still running at teardown are killed. The debug log shows our hooks as `moved to the background (2ms)`.
- **SessionEnd** has its own budget: 1.5 s shared by all SessionEnd hooks, raised to the largest per-hook `timeout` up to 60 s. It runs at exit, `/clear` and interactive `/resume`.
- **Background processes:** if a hook starts a child that inherits stdout or stderr, a non-async hook "takes up to 10 seconds to finish after its own process exits". The agent's sender child gets null stdio for this reason.

**What the agent writes:** every event gets `"timeout": 5, "async": true`, except `SessionEnd`. `SessionEnd` is synchronous with `"timeout": 2`, so its event is queued before Claude Code tears down. The hook itself takes milliseconds, and the 2 s budget only matters if something is badly wrong.

## Where the network send happens: a detached child

`hook <Event>` reads stdin (capped at 1 MiB; the rest is drained in the background), builds the event, appends it to the queue file under a lock, starts `branchwall-agent flush` fully detached and exits 0. The live debug log shows hook runs of 2–10 ms.

- **Unix:** the child is started with `setsid`, with stdin, stdout and stderr on `/dev/null`, and `Release()`d. Claude Code runs hooks in their own session with no controlling terminal and may kill the hook's process group. A new session takes the sender out of that group, and null stdio means Claude Code doesn't wait for the child's pipes.
- **Windows:** `DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP`, plus `CREATE_BREAKAWAY_FROM_JOB` when the job object allows it (if starting with it fails, the agent retries without it). Stdio goes to NUL and no console window appears.
- **Sender:** one sender runs at a time, using `flush.lock` with a 3 s wait. It re-reads the queue before finishing, so events appended meanwhile ride along. It is bounded to 2 s for events plus 2 s for an hourly repo-list refresh.
- **If the child can't be started,** the hook sends inline, within an overall 2.4 s budget.

The sender is detached even though `async: true` already stops Claude Code waiting, because `SessionEnd` is synchronous and `-p` teardown kills async hooks. It also means a burst of events from parallel sessions goes out in one POST.

Locks are files created with `O_EXCL`. A lock older than 15 s is treated as stale and broken. This needs nothing outside the stdlib, so there is no `flock` or `LockFileEx`, and it behaves the same on every OS. The queue file is replaced by rename, so a reader never sees a partial line.

## Debugging

Run `claude --debug-file /tmp/d.txt` and look for `Hooks: <Event> [<command>] moved to the background`. Running the agent with `BRANCHWALL_DEBUG=1` prints its reasons on stderr. Claude Code never shows a hook's stderr when the hook exits 0, so you will only see it when running `branchwall-agent hook <Event>` by hand.
