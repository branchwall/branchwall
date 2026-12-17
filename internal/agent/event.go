package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// HookInput holds the only stdin fields the agent reads. Everything else in
// the hook JSON (prompt, tool_name, tool_input, message,
// last_assistant_message, …) is never decoded into memory we keep.
// TranscriptPath is used only locally, to find a "[Name]" in the chat title
// when the server enabled chat names; it is never sent.
type HookInput struct {
	SessionID        string `json:"session_id"`
	Cwd              string `json:"cwd"`
	HookEventName    string `json:"hook_event_name"`
	NotificationType string `json:"notification_type"`
	AgentType        string `json:"agent_type"`
	TranscriptPath   string `json:"transcript_path"`
	// ParentThreadID is set by Codex on a sub-agent's own thread.
	ParentThreadID string `json:"parent_thread_id"`
}

// HookEvent is one hook event the agent registers, with its matcher
// ("" = omitted, which matches everything).
type HookEvent struct {
	Name    string
	Matcher string
}

// HookEvents is the list of Claude Code hook events the agent registers.
var HookEvents = []HookEvent{
	{"SessionStart", ""},
	{"UserPromptSubmit", ""},
	{"PreToolUse", ""},
	{"PostToolUse", ""},
	{"PostToolUseFailure", ""},
	{"PermissionRequest", ""},
	{"Notification", "permission_prompt|idle_prompt"},
	{"Stop", ""},
	{"StopFailure", ""},
	{"SubagentStart", ""},
	{"SubagentStop", ""},
	{"SessionEnd", ""},
}

// MapKind maps a hook event to the protocol kind; ok=false means drop it.
func MapKind(event string, in *HookInput) (protocol.Kind, bool) {
	switch event {
	case "SessionStart":
		return protocol.KindSessionStart, true
	case "UserPromptSubmit":
		return protocol.KindPrompt, true
	case "PreToolUse", "PostToolUse", "PostToolUseFailure":
		return protocol.KindTool, true
	case "PermissionRequest":
		return protocol.KindPermission, true
	case "Notification":
		switch in.NotificationType {
		case "permission_prompt":
			return protocol.KindPermission, true
		case "idle_prompt":
			return protocol.KindStop, true
		}
		return "", false
	case "Stop", "StopFailure":
		return protocol.KindStop, true
	case "SubagentStart":
		return protocol.KindSubagentStart, true
	case "SubagentStop":
		// Claude Code also fires SubagentStop for its own internal agents
		// (prompt suggestions, /btw) with an empty agent_type and no matching
		// SubagentStart. Real subagents always have a type.
		if in.AgentType == "" {
			return "", false
		}
		return protocol.KindSubagentStop, true
	case "SessionEnd":
		return protocol.KindSessionEnd, true
	}
	return "", false
}

// Env is the environment the event is built in; tests replace it.
type Env struct {
	GOOS   string
	Home   string
	Getenv func(string) string
	// ReadGit reads the repository at dir: always the origin, and the
	// branch and unpushed count only when want asks for them.
	ReadGit func(dir string, want GitWant) (GitInfo, bool)
	Now     func() time.Time
	// Open and ReadDir read Claude Code's files for chat names.
	Open    func(name string) (*os.File, error)
	ReadDir func(name string) ([]os.DirEntry, error)
}

func DefaultEnv() Env {
	home, _ := userHome()
	return Env{GOOS: runtime.GOOS, Home: home, Getenv: getenv, ReadGit: ReadGitWant, Now: time.Now,
		Open: openRegular, ReadDir: os.ReadDir}
}

func sessionKey(agent protocol.Agent, id string) string {
	if agent == protocol.AgentClaudeCode {
		return id
	}
	return string(agent) + ":" + id
}

func SessionHash(salt, sessionID string) string {
	h := sha256.New()
	h.Write([]byte(salt))
	h.Write([]byte(sessionID))
	return hex.EncodeToString(h.Sum(nil))
}

// BuildEvent turns one Claude Code hook firing into an Event, or ok=false
// to drop it.
func BuildEvent(hookName string, in *HookInput, cfg *Config, env Env) (protocol.Event, bool) {
	return BuildToolEvent(claudeTool, hookName, in, cfg, env)
}

// BuildToolEvent turns one hook firing of tool t into an Event, or ok=false
// to drop it. The machine's privacy settings (PrivacyFor) apply here: a
// field that is off is not read where that can be avoided, and is never in
// the event.
func BuildToolEvent(t *Tool, hookName string, in *HookInput, cfg *Config, env Env) (protocol.Event, bool) {
	kind, ok := t.Map(hookName, in)
	if !ok || in.SessionID == "" {
		return protocol.Event{}, false
	}
	priv := PrivacyFor(cfg, env.Getenv)
	if osHeld(priv, cfg) {
		// os is off and the server cannot take events without it.
		return protocol.Event{}, false
	}
	if priv.Off(FieldDetail) {
		if kind, ok = basicKind(kind); !ok {
			return protocol.Event{}, false
		}
	}
	e := protocol.Event{
		// The tool is part of the hash, so two tools can never share a
		// session (Claude Code keeps its original hash).
		Session: SessionHash(cfg.Salt, sessionKey(t.Agent, in.SessionID)),
		Kind:    kind,
		Agent:   t.Agent,
		At:      env.Now().UTC(),
	}
	if !priv.Off(FieldOS) {
		e.OS = mapOS(env.GOOS)
	}
	if !priv.Off(FieldRemote) {
		e.Remote = env.Getenv("SSH_CONNECTION") != "" || env.Getenv("SSH_TTY") != ""
	}
	if in.Cwd != "" {
		// Only work in a repo on the server's list is described: its repo,
		// branch and unpushed count. Anything else is a session "elsewhere"
		// with no repo, folder or branch, unless this machine opted in to
		// sharing folder names (ShareFolders, the "folder" field).
		want := GitWant{Branch: !priv.Off(FieldBranch)}
		want.Unpushed = want.Branch && !priv.Off(FieldUnpushed)
		gi, isRepo := env.ReadGit(in.Cwd, want)
		onList := false
		if isRepo {
			if id := NormalizeRemote(gi.Origin); id != "" && contains(cfg.Repos, id) {
				e.Repo, onList = id, true
			}
		}
		if onList || !priv.Off(FieldFolder) {
			if isRepo && protocol.ValidBranch(gi.Branch) {
				e.Branch = gi.Branch
				e.Unpushed = min(max(gi.Unpushed, 0), protocol.MaxUnpushed)
			}
			if !onList {
				e.Folder = folderName(in.Cwd, env)
			}
		}
	}
	// Whatever was read, nothing that is off leaves the function.
	priv.apply(&e)
	if e.Validate() != nil {
		// Last resort: drop the optional fields rather than the event.
		e.Repo, e.Folder, e.Branch, e.Unpushed = "", "", "", 0
		if e.Validate() != nil {
			return protocol.Event{}, false
		}
	}
	return e, true
}

func mapOS(goos string) protocol.OS {
	switch goos {
	case "windows":
		return protocol.OSWindows
	case "darwin":
		return protocol.OSMacOS
	}
	return protocol.OSLinux
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// folderName is the last element of cwd, sanitised to the protocol's folder
// pattern; "~" for the home directory.
func folderName(cwd string, env Env) string {
	clean := cleanPath(cwd, env.GOOS)
	if env.Home != "" {
		home := cleanPath(env.Home, env.GOOS)
		same := clean == home
		if env.GOOS == "windows" || env.GOOS == "darwin" {
			same = strings.EqualFold(clean, home)
		}
		if same {
			return "~"
		}
	}
	// Take the last element by hand so a Windows cwd is handled on any OS.
	trimmed := strings.TrimRight(clean, `/\`)
	if i := strings.LastIndexAny(trimmed, `/\`); i >= 0 {
		trimmed = trimmed[i+1:]
	}
	if env.GOOS == "windows" && len(trimmed) == 2 && trimmed[1] == ':' {
		trimmed = "" // "C:" alone
	}
	var b strings.Builder
	n := 0
	for _, r := range strings.ToValidUTF8(trimmed, "_") {
		if n == 64 {
			break
		}
		if r < 0x20 || r == '/' || r == '\\' || r == utf8.RuneError {
			r = '_'
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

func cleanPath(p, goos string) string {
	if goos == "windows" {
		p = strings.ReplaceAll(p, "/", `\`)
		return strings.TrimRight(p, `\`)
	}
	if goos == runtime.GOOS {
		return filepath.Clean(p)
	}
	return strings.TrimRight(p, "/")
}

// decodeHookInput reads the top-level keys we need and skips the rest. It
// tolerates truncated input (stdin capped at 1 MiB): fields read before the
// cut are kept, and the input is usable if session_id was found.
func decodeHookInput(b []byte) (*HookInput, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var in HookInput
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			break
		}
		key, _ := t.(string)
		var dst *string
		switch key {
		case "session_id":
			dst = &in.SessionID
		case "sessionId": // Copilot CLI uses camelCase
			if in.SessionID == "" {
				dst = &in.SessionID
			}
		case "cwd":
			dst = &in.Cwd
		case "hook_event_name", "hookEventName":
			dst = &in.HookEventName
		case "notification_type", "notificationType":
			dst = &in.NotificationType
		case "agent_type":
			dst = &in.AgentType
		case "transcript_path":
			dst = &in.TranscriptPath
		case "parent_thread_id":
			dst = &in.ParentThreadID
		}
		if dst != nil {
			var v any
			if dec.Decode(&v) != nil {
				break
			}
			if s, ok := v.(string); ok {
				*dst = s
			}
			continue
		}
		if skipValue(dec) != nil {
			break
		}
	}
	if in.SessionID == "" {
		return nil, errors.New("no session_id")
	}
	return &in, nil
}

// skipValue consumes one JSON value token by token, without keeping it.
func skipValue(dec *json.Decoder) error {
	depth := 0
	for {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		switch t {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth == 0 {
			return nil
		}
	}
}
