package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// GitHub Copilot CLI: every *.json file in $COPILOT_HOME/hooks/ (default
// ~/.copilot/hooks/) is loaded and merged, so the agent keeps its hooks in a
// file of its own, branchwall.json, and never edits the user's files. The
// shape is {"version": 1, "hooks": {"<event>": [handler, …]}}, with
// camelCase event names and one flat handler list per event. See TOOLS.md.
//
// preToolUse is deliberately not registered: Copilot treats a non-zero exit
// there as a deny (fail closed), so a moved or missing binary would block
// every tool call. postToolUse and postToolUseFailure show work instead.

const copilotFile = "branchwall.json"

var copilotEvents = []HookEvent{
	{"sessionStart", ""},
	{"userPromptSubmitted", ""},
	{"postToolUse", ""},
	{"postToolUseFailure", ""},
	{"permissionRequest", ""},
	{"notification", ""},
	{"agentStop", ""},
	{"subagentStart", ""},
	{"subagentStop", ""},
	{"sessionEnd", ""},
}

var copilotTool = &Tool{
	Agent:  protocol.AgentCopilot,
	Label:  "GitHub Copilot CLI",
	Events: copilotEvents,
	DefaultPath: func() (string, error) {
		home, err := copilotHome()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "hooks", copilotFile), nil
	},
	Detect: detectCopilot,
	Merge:  mergeCopilot,
	Count:  countFlat,
	Map:    mapCopilot,
	Reload: "Copilot CLI loads hooks when a session starts; restart running sessions.",
}

// copilotMarkers are what Copilot CLI itself writes in ~/.copilot:
// config.json (its application state: sign-in, plugins) and session-state/
// (one folder per session). GitHub's "CLI configuration directory"
// reference lists both as managed by the CLI. A bare ~/.copilot does not
// count: other GitHub tools leave a logs/ folder there on machines that
// never had the CLI.
var copilotMarkers = []string{"config.json", "session-state"}

// detectCopilot is Copilot CLI's Detect: COPILOT_HOME set, a file the CLI
// writes in ~/.copilot, a hook file of the user's own in ~/.copilot/hooks,
// or copilot on PATH.
func detectCopilot() string {
	if os.Getenv("COPILOT_HOME") != "" {
		return "COPILOT_HOME is set"
	}
	if home, err := os.UserHomeDir(); err == nil {
		dir := filepath.Join(home, ".copilot")
		for _, m := range copilotMarkers {
			if _, err := os.Stat(filepath.Join(dir, m)); err == nil {
				return "found ~/.copilot/" + m
			}
		}
		// Hook files the user wrote mean they use the CLI; our own file
		// (and its backup from older agents) does not.
		if ents, err := os.ReadDir(filepath.Join(dir, "hooks")); err == nil {
			for _, e := range ents {
				if n := e.Name(); !e.IsDir() && n != copilotFile && n != copilotFile+backupSuffix {
					return "found ~/.copilot/hooks/" + n
				}
			}
		}
	}
	if p, err := exec.LookPath("copilot"); err == nil {
		return "found " + p
	}
	return ""
}

func copilotHome() (string, error) {
	if d := os.Getenv("COPILOT_HOME"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".copilot"), nil
}

// copilotHook is one handler. Copilot CLI picks `bash` on macOS and Linux
// and `powershell` on Windows; both are written so the file works on either.
func copilotHook(exe, event, goos string) json.RawMessage {
	args := hookArgs(protocol.AgentCopilot, event)
	bash, _ := json.Marshal(hookCommandLine(exe, protocol.AgentCopilot, event))
	ps, _ := json.Marshal(powershellCommand(exe, args))
	var b bytes.Buffer
	fmt.Fprintf(&b, `{"type":"command","bash":%s,"powershell":%s,"timeoutSec":%d}`, bash, ps, hookTimeout)
	return b.Bytes()
}

// mergeCopilot edits a Copilot hooks file: {"version":1,"hooks":{event:[handler]}}.
// Our handlers are removed and, when exe is set, added back. A file left
// with nothing but an empty hooks object (our own branchwall.json after
// leave) comes back as nil, which Apply turns into removing the file.
func mergeCopilot(orig []byte, exe, goos string) ([]byte, error) {
	src := bytes.TrimPrefix(orig, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(src)) == 0 {
		src = []byte("{}")
	}
	top, err := parseObject(src)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSettings, err)
	}
	hraw, hidx := top.get("hooks")
	var hooks object
	if hidx >= 0 && string(bytes.TrimSpace(hraw)) != "null" {
		if hooks, err = parseObject(hraw); err != nil {
			return nil, fmt.Errorf("%w: \"hooks\" is not an object", ErrInvalidSettings)
		}
	}
	for i := 0; i < len(hooks); i++ {
		handlers, err := parseArray(hooks[i].Val)
		if err != nil {
			continue
		}
		kept := handlers[:0:0]
		for _, h := range handlers {
			if !isOurHook(h) {
				kept = append(kept, h)
			}
		}
		if len(kept) == len(handlers) {
			continue
		}
		if len(kept) == 0 {
			hooks = append(hooks[:i], hooks[i+1:]...)
			i--
			continue
		}
		hooks[i].Val = marshalArray(kept)
	}
	if exe != "" {
		for _, ev := range copilotEvents {
			h := copilotHook(exe, ev.Name, goos)
			if raw, i := hooks.get(ev.Name); i >= 0 {
				handlers, err := parseArray(raw)
				if err != nil {
					return nil, fmt.Errorf("%w: hooks.%s is not an array", ErrInvalidSettings, ev.Name)
				}
				hooks[i].Val = marshalArray(append(handlers, h))
			} else {
				hooks = append(hooks, kv{ev.Name, marshalArray([]json.RawMessage{h})})
			}
		}
	}
	if hidx >= 0 {
		top[hidx].Val = hooks.marshal()
	} else {
		top = append(top, kv{"hooks", hooks.marshal()})
	}
	if _, i := top.get("version"); i < 0 {
		top = append(object{{"version", json.RawMessage("1")}}, top...)
	}
	if len(hooks) == 0 && onlyKeys(top, "version", "hooks") {
		return nil, nil // nothing left: remove the file
	}
	return indentJSON(top.marshal())
}

func onlyKeys(o object, keys ...string) bool {
	for _, e := range o {
		ok := false
		for _, k := range keys {
			if e.Key == k {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// countFlat counts our handlers in a Copilot hooks document.
func countFlat(doc []byte) int {
	top, err := parseObject(bytes.TrimPrefix(doc, []byte("\xef\xbb\xbf")))
	if err != nil {
		return 0
	}
	hraw, i := top.get("hooks")
	if i < 0 {
		return 0
	}
	hooks, err := parseObject(hraw)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range hooks {
		handlers, err := parseArray(e.Val)
		if err != nil {
			continue
		}
		for _, h := range handlers {
			if isOurHook(h) {
				n++
			}
		}
	}
	return n
}

// mapCopilot maps Copilot CLI's hook events onto the protocol kinds.
func mapCopilot(event string, in *HookInput) (protocol.Kind, bool) {
	switch event {
	case "sessionStart":
		return protocol.KindSessionStart, true
	case "userPromptSubmitted":
		return protocol.KindPrompt, true
	case "preToolUse", "postToolUse", "postToolUseFailure":
		return protocol.KindTool, true
	case "permissionRequest":
		return protocol.KindPermission, true
	case "notification":
		switch in.NotificationType {
		case "permission_prompt", "elicitation_dialog":
			return protocol.KindPermission, true
		case "agent_idle":
			return protocol.KindStop, true
		}
		return "", false
	case "agentStop":
		return protocol.KindStop, true
	case "subagentStart":
		return protocol.KindSubagentStart, true
	case "subagentStop":
		return protocol.KindSubagentStop, true
	case "sessionEnd":
		return protocol.KindSessionEnd, true
	}
	return "", false
}
