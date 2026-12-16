package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// OpenAI Codex CLI: hooks live in $CODEX_HOME/hooks.json (default
// ~/.codex/hooks.json) in the same three-level shape as Claude Code's
// settings: {"hooks": {"<Event>": [{"matcher": …, "hooks": [handler]}]}}.
// See TOOLS.md.

// codexEvents are the Codex hook events the agent registers.
var codexEvents = []HookEvent{
	{"SessionStart", ""},
	{"UserPromptSubmit", ""},
	{"PreToolUse", ""},
	{"PostToolUse", ""},
	{"PermissionRequest", ""},
	{"Stop", ""},
	{"Interrupt", ""},
	{"SubagentStart", ""},
	{"SubagentStop", ""},
	{"SessionEnd", ""},
}

var codexGrouped = groupedFormat{events: codexEvents, handler: codexHook}

var codexTool = &Tool{
	Agent:       protocol.AgentCodex,
	Label:       "Codex",
	Events:      codexEvents,
	DefaultPath: func() (string, error) { return codexHomeFile("hooks.json") },
	Detect: func() bool {
		if os.Getenv("CODEX_HOME") != "" {
			return true
		}
		return homeDirExists(".codex") || onPath("codex")
	},
	Merge: func(orig []byte, exe, goos string) ([]byte, error) {
		return mergeGrouped(orig, exe, goos, codexGrouped)
	},
	Count:  countGrouped,
	Map:    mapCodex,
	Reload: "Codex asks you to review new hooks: run /hooks in Codex once and trust the branchwall-agent entries, then restart running sessions.",
}

// codexHomeFile is $CODEX_HOME/<name>, or ~/.codex/<name>.
func codexHomeFile(name string) (string, error) {
	if d := os.Getenv("CODEX_HOME"); d != "" {
		return filepath.Join(d, name), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codex", name), nil
}

// codexHook is one handler. Codex runs `command` through the shell: sh -c on
// macOS and Linux, PowerShell on Windows, where a quoted path needs the call
// operator. The timeout is in seconds; the hook itself takes milliseconds.
// SessionEnd and Interrupt are capped by Codex at 3 s, so they get 2.
// No "async": the hook returns in milliseconds anyway, and Codex caps
// background hooks per session.
func codexHook(exe, event, goos string) json.RawMessage {
	var cmd string
	if goos == "windows" {
		cmd = powershellCommand(exe, hookArgs(protocol.AgentCodex, event))
	} else {
		cmd = hookCommandLine(exe, protocol.AgentCodex, event)
	}
	var b bytes.Buffer
	c, _ := json.Marshal(cmd)
	timeout := hookTimeout
	if event == "SessionEnd" || event == "Interrupt" {
		timeout = sessionEndTime
	}
	fmt.Fprintf(&b, `{"type":"command","command":%s,"timeout":%d}`, c, timeout)
	return b.Bytes()
}

// mapCodex maps Codex's hook events onto the protocol kinds.
func mapCodex(event string, in *HookInput) (protocol.Kind, bool) {
	if in.ParentThreadID != "" && event != "SubagentStart" && event != "SubagentStop" {
		// A sub-agent's own thread. The parent session already counts it
		// through SubagentStart/SubagentStop; drawing it as a worker of its
		// own would double it.
		return "", false
	}
	switch event {
	case "SessionStart":
		return protocol.KindSessionStart, true
	case "UserPromptSubmit":
		return protocol.KindPrompt, true
	case "PreToolUse", "PostToolUse":
		return protocol.KindTool, true
	case "PermissionRequest":
		return protocol.KindPermission, true
	case "Stop", "Interrupt":
		// Interrupt: the user stopped the turn (Esc), so it is their turn.
		return protocol.KindStop, true
	case "SubagentStart":
		return protocol.KindSubagentStart, true
	case "SubagentStop":
		return protocol.KindSubagentStop, true
	case "SessionEnd":
		return protocol.KindSessionEnd, true
	}
	return "", false
}

// countGrouped counts our handlers in a Claude-shaped hooks document.
func countGrouped(doc []byte) int { return CountOurHooks(doc) }
