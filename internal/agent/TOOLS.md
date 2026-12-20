# Hook mechanisms in AI coding tools

How `branchwall-agent` hooks into OpenAI Codex CLI and GitHub Copilot CLI: which events exist, how a command is registered, where the config lives, what each event reports and what the payload carries. Claude Code is covered in [HOOKS.md](HOOKS.md).

"(docs)" marks what comes from the tool's official documentation, "(observed)" what was seen in other tools' hook installers that register the same files, and "(inferred)" neither. The Codex and Copilot mappings have not yet been checked against running CLIs, so recheck the docs before relying on an edge case.

## Summary

| Tool | Mechanism | working | waiting | your turn | sub-agents | session end |
|---|---|---|---|---|---|---|
| Claude Code | `~/.claude/settings.json` hooks | yes | yes | yes | yes | yes |
| OpenAI Codex CLI | `$CODEX_HOME/hooks.json` | yes | yes (`PermissionRequest`) | yes (`Stop`, `Interrupt`) | yes | yes |
| GitHub Copilot CLI | `$COPILOT_HOME/hooks/branchwall.json` | yes | yes (`permissionRequest`, `notification`) | yes (`agentStop`) | yes | yes |

`join` installs hooks for each of these it finds. Sessions carry the tool as `agent` (`claude-code`, `codex`, `copilot`), and each has a default worker (Peg, Bolt and Digby).

---

## OpenAI Codex CLI: supported

Sources (docs): https://learn.chatgpt.com/docs/hooks (developers.openai.com/codex/hooks redirects there), https://learn.chatgpt.com/docs/config-file/config-advanced.md, https://developers.openai.com/codex/config-sample.

### Two mechanisms

- **`notify`** (legacy): `notify = ["cmd", "arg"]` in `$CODEX_HOME/config.toml`, user level only. Codex appends one JSON string as the last argv entry, with `type: "agent-turn-complete"`, `thread-id`, `turn-id`, `cwd`, `input-messages` and `last-assistant-message`. It only reports turn end, so the agent doesn't use it. It is also a single command, so writing to it could clobber the user's own.
- **Hooks**, which the agent uses. They are on by default; `[features] hooks = false` in `config.toml` turns them off (`codex_hooks` is a deprecated alias).

### Where hooks live (docs)

User: `$CODEX_HOME/hooks.json` (default `~/.codex/hooks.json`), or inline `[hooks]` tables in `config.toml`. Project: `<repo>/.codex/hooks.json`, loaded only for trusted projects. System: `/etc/codex/hooks.json`. Also plugins and managed `requirements.toml`. If one layer has both `hooks.json` and `[hooks]`, Codex loads both and warns. **The agent writes `hooks.json` only and never edits `config.toml`.**

**Trust (docs):** Codex makes the user review non-managed hooks before they run: `/hooks` in the TUI. `--dangerously-bypass-hook-trust` skips the review for one run. So after `join`, Codex hooks may do nothing until the user trusts them once. `join` says so.

### Format (docs)

It has the same three levels as Claude Code:

```json
{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "/path/branchwall-agent hook --tool codex Stop", "timeout": 5}]}]}}
```

- `matcher` is a regex. `"*"`, `""` or an omitted matcher matches everything, and it is ignored on `UserPromptSubmit`, `Stop` and `Interrupt`. The agent leaves it out.
- Handler types: `command`, `mcp_tool`.
- `timeout` is in seconds, default 600. `SessionEnd` and `Interrupt` default to 1 s, max 3 s.
- `async: true` exists, with at most 8 per session; `SessionEnd` is always synchronous. The agent doesn't set `async`: the hook returns in milliseconds, and it would use up the per-session background slots.
- **Windows** (observed, not in the docs page we read): Codex runs `command` through PowerShell, and newer versions prefer an optional `commandWindows` field (openai/codex#22159, 2026-05). The agent writes a single `command` that works in PowerShell: the bare path, or `& '<path>' hook …` when the path needs quoting. **Not tested on Windows.**

### Events (docs)

`SessionStart`, `SessionEnd`, `UserPromptSubmit`, `PreToolUse`, `PermissionRequest`, `PostToolUse`, `PreModelRequest`, `PostModelRequest`, `PreCompact`, `PostCompact`, `SubagentStart`, `SubagentStop`, `Stop`, `Interrupt`. There is no `Notification` event.

| Codex event | Kind sent | Notes |
|---|---|---|
| `SessionStart` | `session_start` | `source`: startup/resume/clear/compact/fork |
| `UserPromptSubmit` | `prompt` | |
| `PreToolUse`, `PostToolUse` | `tool` | |
| `PermissionRequest` | `permission` | fires when approval is needed |
| `Stop` | `stop` | |
| `Interrupt` | `stop` | **better than Claude Code**: the user pressing Esc also ends the turn on the TV |
| `SubagentStart` / `SubagentStop` | `subagent_start` / `subagent_stop` | `agent_id`, `agent_type` |
| `SessionEnd` | `session_end` | `reason` is always "other" today |

### Payload (docs)

One JSON object on stdin. Common fields: `session_id`, `transcript_path` (string or null, format not stable), `cwd`, `hook_event_name`, `model`. Turn events add `turn_id`. The agent reads only `session_id`, `cwd` and `hook_event_name`, plus `parent_thread_id` (see below).

```json
{"session_id":"thr_123","transcript_path":"/workspace/.codex/rollout.jsonl","cwd":"/workspace","hook_event_name":"SessionEnd","reason":"other"}
```

The branch comes from `.git` under `cwd`, as for Claude Code.

### Never blocking (docs)

- Exit 0 with no stdout means no decision.
- Exit 2 blocks on PreToolUse, PostToolUse, UserPromptSubmit, Stop and SubagentStop.
- Plain stdout is added to the model's context on SessionStart, UserPromptSubmit and SubagentStart, and is invalid on Stop and Interrupt.

The agent always exits 0, prints nothing and never decides `PermissionRequest`, so Codex shows its normal approval prompt.

### Gaps and guesses

- **Sub-agent threads (observed, inferred):** Other tools' Codex installers suggest that a Codex sub-agent's own thread also fires hooks under its own `session_id`, marked with `parent_thread_id`, and that internal workers (memory consolidation, title refresh) can fire hooks too. The agent drops every event except SubagentStart/SubagentStop when `parent_thread_id` is set, so a sub-agent doesn't show up as a second worker. Memory-worker threads are not filtered. They would show as a short-lived extra worker in the folder `memories` under `~/.codex`.
- The chat-title worker name is Claude Code only. Codex sessions use the machine's worker name.
- Older Codex versions may not know `Interrupt` or `SubagentStart`; we have not checked whether they reject the file or ignore unknown events.
- Running sessions: we assume hooks are read at session start, so restart sessions after `join`.

---

## GitHub Copilot CLI: supported

Sources (docs): https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-hooks-reference, https://docs.github.com/en/copilot/reference/hooks-reference, https://docs.github.com/en/copilot/reference/hooks-configuration, https://code.visualstudio.com/docs/copilot/customization/hooks. The release status and the version that added hooks are not stated.

### Where hooks live (docs)

- User: **every `*.json` in `~/.copilot/hooks/`** (`$COPILOT_HOME/hooks/`), or a top-level `hooks` key in `~/.copilot/settings.json`.
- Repo: `.github/hooks/*.json`, `hooks` in `.github/copilot/settings{,.local}.json`, and also `.claude/settings{,.local}.json`.
- Policy: `/etc/github-copilot/policy.d/*.json`.
- `~/.copilot/config.json` is no longer read for hooks.

Because the folder is globbed, **the agent writes a file of its own, `branchwall.json`**, and never edits the user's `hooks.json`. `leave` deletes that file. If `join` created the `hooks/` folder for it, `leave` removes the folder too once it is empty.

### How join tells it is installed

`COPILOT_HOME` set, `copilot` on `PATH`, or a file in `~/.copilot` that the CLI itself writes: `config.json` (application state: sign-in, installed plugins) or `session-state/` (one folder per session), both listed as managed by the CLI in https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-config-dir-reference. A hook file of the user's own in `~/.copilot/hooks/` counts too. A bare `~/.copilot` does not: a Windows machine without Copilot CLI had one holding only `logs/`, left by another GitHub tool.

The Copilot **cloud** agent reads only repo `.github/hooks/*.json`, so the agent can't hook it (it runs on GitHub's machines anyway). **VS Code** agent hooks (Preview) use the same file locations and events. Whether VS Code's agent mode loads `~/.copilot/hooks/` is not confirmed; if it does, its sessions would also report as `copilot`.

### Format (docs; also observed)

```json
{"version": 1, "hooks": {"agentStop": [{"type": "command", "bash": "/path/branchwall-agent hook --tool copilot agentStop", "powershell": "& 'C:\\…\\branchwall-agent.exe' hook --tool copilot agentStop", "timeoutSec": 5}]}}
```

- Entry fields: `bash`, `powershell`, `command` (cross-platform fallback), `exec` + `args`, `cwd`, `env`, `timeoutSec` (alias `timeout`), `matcher`. `type: "http"` also exists.
- There are no matcher groups: one flat list per event.
- The default timeout is 30 s.
- `"disableAllHooks": true` turns hooks off.

### Events (docs)

The camelCase names have PascalCase aliases. **The spelling picks the payload style:** camelCase keys get `sessionId` and `timestamp` (Unix ms); PascalCase keys get `session_id` and `hook_event_name`. The agent uses camelCase and reads both spellings.

| Copilot event | Kind sent | Notes |
|---|---|---|
| `sessionStart` | `session_start` | |
| `userPromptSubmitted` | `prompt` | |
| `postToolUse`, `postToolUseFailure` | `tool` | |
| `permissionRequest` | `permission` | CLI only |
| `notification` / `permission_prompt`, `elicitation_dialog` | `permission` | CLI only, fire-and-forget |
| `notification` / `agent_idle` | `stop` | other types (`shell_completed`, `agent_completed`, …) are dropped |
| `agentStop` | `stop` | `stopReason: "end_turn"` |
| `subagentStart` / `subagentStop` | `subagent_start` / `subagent_stop` | |
| `sessionEnd` | `session_end` | |
| `preToolUse` | **not registered** | see below |
| `errorOccurred`, `preCompact`, `userPromptTransformed` | not registered | |

### Never blocking (docs)

- Exit 0 means stdout is parsed as JSON; empty means no decision. Exit 2 is a deny on `preToolUse` and `permissionRequest`, and a warning elsewhere.
- **Other non-zero exits fail open everywhere except `preToolUse`, which fails closed.** If the binary were moved or deleted, the shell's exit 127 would block every tool call, so the agent does not register `preToolUse`. `postToolUse` covers "working". The cost is that the worker turns to working when the first tool finishes, not when it starts.
- Timeouts fail open.
- `agentStop` returning `block` would force another turn. The agent prints nothing.
- Observed (in another tool's notes): Copilot 1.0.54 could hang its prompt UI when it had to kill a `permissionRequest` hook on timeout. The agent's hook returns in milliseconds and detaches the network send, so it never gets near the timeout.

### Gaps

- Chat-title worker names are Claude Code only.
- `COPILOT_HOME` must be set in `join`'s environment for a custom home to be used.

---

## Adding another tool

Adding a tool needs a new `protocol.Agent` value (with server validation, a TV/worker default, a settings-page label and docs), a `Tool` in `internal/agent`, and fixture tests.
