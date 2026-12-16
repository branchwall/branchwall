package agent

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Tool is one AI coding tool the agent can hook into. Each tool keeps its
// hooks in its own file; the agent only ever adds and removes its own
// entries there, recognised by the command (the agent binary followed by
// `hook`). See TOOLS.md for what each tool offers.
type Tool struct {
	Agent protocol.Agent
	Label string
	// Events are the tool's hook events the agent registers.
	Events []HookEvent
	// DefaultPath is the user-level hooks file.
	DefaultPath func() (string, error)
	// Detect reports whether the tool looks installed on this machine.
	Detect func() bool
	// Merge returns the file with our hooks removed and, when exe is not
	// empty, added back. It never changes anything else in the file.
	Merge func(orig []byte, exe, goos string) ([]byte, error)
	// Count returns how many of our handlers a file holds.
	Count func(doc []byte) int
	// Map turns one of the tool's events into a protocol kind; ok=false drops it.
	Map func(event string, in *HookInput) (protocol.Kind, bool)
	// Reload says when running sessions see the hooks.
	Reload string
}

// Tools lists every supported tool, in the order join and status show them.
var Tools = []*Tool{claudeTool, codexTool, copilotTool}

var claudeTool = &Tool{
	Agent:       protocol.AgentClaudeCode,
	Label:       "Claude Code",
	Events:      HookEvents,
	DefaultPath: DefaultSettingsPath,
	Detect: func() bool {
		if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
			return true
		}
		return homeDirExists(".claude") || onPath("claude")
	},
	Merge:  MergeHooks,
	Count:  CountOurHooks,
	Map:    MapKind,
	Reload: "Running sessions pick the hooks up when Claude Code reloads its settings.",
}

// ToolByID finds a tool by its protocol agent value ("claude-code", "codex", …).
func ToolByID(id string) *Tool {
	id = strings.ToLower(strings.TrimSpace(id))
	switch id {
	case "claude":
		id = string(protocol.AgentClaudeCode)
	case "copilot-cli", "github-copilot":
		id = string(protocol.AgentCopilot)
	}
	for _, t := range Tools {
		if string(t.Agent) == id {
			return t
		}
	}
	return nil
}

// toolIDs is the list of valid --tool values, for messages.
func toolIDs() string {
	var ids []string
	for _, t := range Tools {
		ids = append(ids, string(t.Agent))
	}
	return strings.Join(ids, ", ")
}

// parseTools reads a --tool value: one or more ids separated by commas.
func parseTools(v string) ([]*Tool, error) {
	var out []*Tool
	seen := map[*Tool]bool{}
	for _, part := range strings.Split(v, ",") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		t := ToolByID(part)
		if t == nil {
			return nil, fmt.Errorf("unknown tool %q (known: %s)", strings.TrimSpace(part), toolIDs())
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("--tool needs a value")
	}
	return sortTools(out), nil
}

// DetectTools lists the tools that look installed. When none does, Claude
// Code is assumed, as before multi-tool support.
func DetectTools() []*Tool {
	var out []*Tool
	for _, t := range Tools {
		if t.Detect() {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		out = []*Tool{claudeTool}
	}
	return out
}

func sortTools(ts []*Tool) []*Tool {
	idx := func(t *Tool) int {
		for i, x := range Tools {
			if x == t {
				return i
			}
		}
		return len(Tools)
	}
	sort.SliceStable(ts, func(i, j int) bool { return idx(ts[i]) < idx(ts[j]) })
	return ts
}

// Plan reads the tool's hooks file at path and computes the new content.
// exe == "" removes our hooks; otherwise they are (re)installed.
func (t *Tool) Plan(path, exe, goos string) (*SettingsChange, error) {
	return planFile(path, exe, goos, t.Merge)
}

// hookArgs is what follows the binary in a hook command. Claude Code keeps
// the original short form, so hooks installed by older agents stay ours.
func hookArgs(agent protocol.Agent, event string) []string {
	if agent == protocol.AgentClaudeCode || agent == "" {
		return []string{"hook", event}
	}
	return []string{"hook", "--tool", string(agent), event}
}

// hookCommandLine is the shell form: the quoted binary, then hookArgs.
func hookCommandLine(exe string, agent protocol.Agent, event string) string {
	return shellQuote(exe) + " " + strings.Join(hookArgs(agent, event), " ")
}

func homeDirExists(name string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	fi, err := os.Stat(filepath.Join(home, name))
	return err == nil && fi.IsDir()
}

func onPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// HookFiles returns the hooks file per tool from the saved config. Configs
// written before multi-tool support only have Settings (Claude Code).
func (c *Config) HookFiles() map[protocol.Agent]string {
	m := map[protocol.Agent]string{}
	for k, v := range c.Tools {
		if v != "" && ToolByID(k) != nil {
			m[ToolByID(k).Agent] = v
		}
	}
	if _, ok := m[protocol.AgentClaudeCode]; !ok && c.Settings != "" && c.Tools == nil {
		m[protocol.AgentClaudeCode] = c.Settings
	}
	return m
}
