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
	// Detect says why the tool looks installed on this machine (e.g.
	// "found ~/.claude"), or "" when it does not.
	Detect func() string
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
	Detect: func() string {
		return detect("CLAUDE_CONFIG_DIR", ".claude", "claude")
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
	out, _ := detectTools()
	return out
}

// detectTools is DetectTools with the reasons: why is the tool's reason
// for each tool picked and "" for each one left out.
func detectTools() (out []*Tool, why map[*Tool]string) {
	why = map[*Tool]string{}
	for _, t := range Tools {
		why[t] = t.Detect()
		if why[t] != "" {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		out = []*Tool{claudeTool}
		why[claudeTool] = "no supported tool found, so Claude Code by default"
	}
	return out, why
}

// detect is a tool's Detect: its config-folder variable set, its folder in
// the home directory, or its command on PATH, checked in that order.
// Copilot CLI is stricter (detectCopilot): a bare ~/.copilot is not enough.
func detect(envVar, homeDir, command string) string {
	if os.Getenv(envVar) != "" {
		return envVar + " is set"
	}
	if homeDirExists(homeDir) {
		return "found ~/" + homeDir
	}
	if p, err := exec.LookPath(command); err == nil {
		return "found " + p
	}
	return ""
}

// notFound says what detect looked for, for a tool it did not find.
func notFound(t *Tool) string {
	switch t {
	case claudeTool:
		return "no ~/.claude, no claude on PATH, CLAUDE_CONFIG_DIR not set"
	case codexTool:
		return "no ~/.codex, no codex on PATH, CODEX_HOME not set"
	case copilotTool:
		return "no ~/.copilot/config.json or ~/.copilot/session-state, no copilot on PATH, COPILOT_HOME not set"
	}
	return "not found"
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

// hookedTools finds the tools this machine already reports from: the ones
// an earlier join recorded in the config, and any whose hooks file holds
// Branchwall hooks now (whichever server they were joined to: the hooks do
// not name it). settings is join's --settings, Claude Code's file.
func hookedTools(old *Config, settings string) map[*Tool]string {
	out := map[*Tool]string{}
	var files map[protocol.Agent]string
	if old != nil {
		files = old.HookFiles()
	}
	for _, t := range Tools {
		if files[t.Agent] != "" {
			out[t] = "hooked by an earlier join"
			continue
		}
		var paths []string
		if t == claudeTool && settings != "" {
			paths = append(paths, settings)
		}
		if p, err := t.DefaultPath(); err == nil {
			paths = append(paths, p)
		}
		for _, p := range paths {
			if b, err := os.ReadFile(p); err == nil && t.Count(b) > 0 {
				out[t] = "already hooked in " + p
				break
			}
		}
	}
	return out
}

// toolPick is join's choice of tools when --tool is not given.
type toolPick struct {
	tools []*Tool          // to hook (or re-hook)
	why   map[*Tool]string // why each one is in tools
	// held are tools that look installed but are not hooked yet, left out
	// because this machine already reports from other tools: a re-join
	// (an update, a new server) keeps the tools it had.
	held    []*Tool
	heldWhy map[*Tool]string
	skipped []*Tool // not installed
}

// pickTools decides which tools a join without --tool hooks. A first
// join (no Branchwall hooks anywhere) takes every tool that looks
// installed. A re-join takes exactly the tools already hooked, so
// reinstalling never adds one the person did not choose; the others it
// finds are listed in held, with how to add them.
func pickTools(old *Config, settings string) toolPick {
	p := toolPick{heldWhy: map[*Tool]string{}}
	detected, detectWhy := detectTools()
	hooked := hookedTools(old, settings)
	if len(hooked) == 0 {
		p.tools, p.why = detected, detectWhy
	} else {
		p.why = map[*Tool]string{}
		for t, why := range hooked {
			p.tools = append(p.tools, t)
			p.why[t] = why
		}
		for _, t := range detected {
			// detectWhy is set for a real find, and for Claude Code as the
			// fallback when nothing is found; only a real find is held.
			if _, ok := hooked[t]; !ok && t.Detect() != "" {
				p.held = append(p.held, t)
				p.heldWhy[t] = detectWhy[t]
			}
		}
	}
	if settings != "" && !containsTool(p.tools, claudeTool) {
		p.tools = append(p.tools, claudeTool)
		p.why[claudeTool] = "--settings given"
		p.held = removeTool(p.held, claudeTool)
	}
	p.tools = sortTools(p.tools)
	p.held = sortTools(p.held)
	for _, t := range Tools {
		if !containsTool(p.tools, t) && !containsTool(p.held, t) {
			p.skipped = append(p.skipped, t)
		}
	}
	return p
}

func removeTool(ts []*Tool, t *Tool) []*Tool {
	out := ts[:0:0]
	for _, x := range ts {
		if x != t {
			out = append(out, x)
		}
	}
	return out
}

func toolLabels(ts []*Tool) string {
	var l []string
	for _, t := range ts {
		l = append(l, t.Label)
	}
	return strings.Join(l, ", ")
}
