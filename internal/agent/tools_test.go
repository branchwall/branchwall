package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/branchwall/branchwall/pkg/protocol"
)

func TestToolByIDAndParse(t *testing.T) {
	for id, want := range map[string]*Tool{"claude-code": claudeTool, "claude": claudeTool, "codex": codexTool, " Copilot ": copilotTool, "nope": nil} {
		if got := ToolByID(id); got != want {
			t.Errorf("%q: got %v", id, got)
		}
	}
	ts, err := parseTools("copilot,claude-code,codex,codex")
	if err != nil || len(ts) != 3 || ts[0] != claudeTool || ts[1] != codexTool || ts[2] != copilotTool {
		t.Fatalf("parseTools: %v %v", ts, err)
	}
	if _, err := parseTools("cursor"); err == nil {
		t.Fatal("unknown tool accepted")
	}
	if _, err := parseTools(" , "); err == nil {
		t.Fatal("empty list accepted")
	}
}

func TestHookArgs(t *testing.T) {
	if got := hookCommandLine("/usr/bin/branchwall-agent", protocol.AgentClaudeCode, "Stop"); got != "/usr/bin/branchwall-agent hook Stop" {
		t.Fatal(got)
	}
	if got := hookCommandLine("/a b/branchwall-agent", protocol.AgentCodex, "Stop"); got != "'/a b/branchwall-agent' hook --tool codex Stop" {
		t.Fatal(got)
	}
	if got := powershellCommand(`C:\Program Files\bw\branchwall-agent.exe`, []string{"hook", "--tool", "copilot", "agentStop"}); got != `& 'C:\Program Files\bw\branchwall-agent.exe' hook --tool copilot agentStop` {
		t.Fatal(got)
	}
	if got := powershellCommand(`C:\bw\branchwall-agent.exe`, []string{"hook"}); got != `C:\bw\branchwall-agent.exe hook` {
		t.Fatal(got)
	}
}

func TestIsOurHookForms(t *testing.T) {
	ours := []string{
		`{"type":"command","command":"/x/branchwall-agent hook --tool codex Stop","timeout":5}`,
		`{"type":"command","command":"& 'C:\\a b\\branchwall-agent.exe' hook --tool codex Stop"}`,
		`{"type":"command","bash":"/x/branchwall-agent hook --tool copilot agentStop","powershell":"x"}`,
		`{"type":"command","powershell":"C:\\bw\\branchwall-agent.exe hook --tool copilot sessionEnd"}`,
		`{"type":"command","command":"C:\\bw\\branchwall-agent.exe","args":["hook","--tool","codex","Stop"]}`,
	}
	for _, h := range ours {
		if !isOurHook(json.RawMessage(h)) {
			t.Errorf("not recognised: %s", h)
		}
	}
	notOurs := []string{
		`{"type":"command","bash":"node /root/.claude/hooks/copilot-hook.js agentStop"}`,
		`{"type":"command","command":"branchwall-agent hook --tool codex Stop && rm -rf x"}`,
		`{"type":"command","command":"/usr/bin/other","args":["hook","--tool","codex","Stop"]}`,
		`{"type":"prompt","command":"/x/branchwall-agent hook Stop"}`,
	}
	for _, h := range notOurs {
		if isOurHook(json.RawMessage(h)) {
			t.Errorf("wrongly ours: %s", h)
		}
	}
}

// Every tool: install into a file with the user's own content, re-install is
// byte-identical, a moved binary replaces rather than duplicates, and
// removal gives back the user's content.
func TestToolInstallIdempotentAndReversible(t *testing.T) {
	user := map[*Tool]string{
		claudeTool: `{"model":"x","hooks":{"Stop":[{"hooks":[{"type":"command","command":"say done"}]}]}}`,
		codexTool:  `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"notify-send done","timeout":3}]}],"PreToolUse":[{"matcher":"shell","hooks":[{"type":"command","command":"~/guard.sh"}]}]}}`,
		// Copilot: a user's own file in the same folder is never ours to
		// edit, but the merge must still be safe on one.
		copilotTool: `{"version":1,"hooks":{"agentStop":[{"type":"command","bash":"say done","timeoutSec":3}]},"extra":true}`,
	}
	for _, tool := range Tools {
		for _, goos := range []string{"linux", "windows"} {
			exe := testExe
			if goos == "windows" {
				exe = `C:\Program Files\Branchwall\branchwall-agent.exe`
			}
			in := user[tool]
			out, err := tool.Merge([]byte(in), exe, goos)
			if err != nil || !json.Valid(out) {
				t.Fatalf("%s/%s: %v\n%s", tool.Agent, goos, err, out)
			}
			if n := tool.Count(out); n != len(tool.Events) {
				t.Fatalf("%s/%s: count %d, want %d\n%s", tool.Agent, goos, n, len(tool.Events), out)
			}
			again, _ := tool.Merge(out, exe, goos)
			if !bytes.Equal(out, again) {
				t.Fatalf("%s/%s: re-install changed the file:\n%s\n---\n%s", tool.Agent, goos, out, again)
			}
			moved, _ := tool.Merge(out, "/new/branchwall-agent", goos)
			if tool.Count(moved) != len(tool.Events) || strings.Contains(string(moved), "Branchwall\\") || strings.Contains(string(moved), "ground works") {
				t.Fatalf("%s/%s: moved binary duplicated:\n%s", tool.Agent, goos, moved)
			}
			left, err := tool.Merge(out, "", goos)
			if err != nil {
				t.Fatal(err)
			}
			var a, b bytes.Buffer
			_ = json.Compact(&a, []byte(in))
			_ = json.Compact(&b, left)
			if a.String() != b.String() {
				t.Fatalf("%s/%s: removal did not restore:\n%s\n---\n%s", tool.Agent, goos, a.String(), b.String())
			}
		}
	}
}

func TestToolRefusesInvalid(t *testing.T) {
	for _, tool := range Tools {
		for _, in := range []string{`{`, `[]`, `{"hooks": []}`, `{"hooks": {"x": 1}} trailing`} {
			if _, err := tool.Merge([]byte(in), testExe, "linux"); !errors.Is(err, ErrInvalidSettings) {
				t.Errorf("%s %q: want ErrInvalidSettings, got %v", tool.Agent, in, err)
			}
		}
	}
}

func TestCodexHookShape(t *testing.T) {
	out, _ := codexTool.Merge(nil, testExe, "linux")
	d := decodeHooks(t, out)
	if len(d.Hooks) != len(codexEvents) {
		t.Fatalf("events: %d", len(d.Hooks))
	}
	var h map[string]any
	_ = json.Unmarshal(d.Hooks["Stop"][0].Hooks[0], &h)
	if h["command"] != `'/opt/ground works/branchwall-agent' hook --tool codex Stop` || h["type"] != "command" || h["timeout"] != float64(5) {
		t.Fatalf("Stop: %v", h)
	}
	if _, ok := h["async"]; ok {
		t.Fatal("codex hooks have no async field")
	}
	h = nil
	_ = json.Unmarshal(d.Hooks["SessionEnd"][0].Hooks[0], &h)
	if h["timeout"] != float64(2) {
		t.Fatalf("SessionEnd timeout: %v", h["timeout"])
	}
	out, _ = codexTool.Merge(nil, `C:\Program Files\bw\branchwall-agent.exe`, "windows")
	d = decodeHooks(t, out)
	h = nil
	_ = json.Unmarshal(d.Hooks["Stop"][0].Hooks[0], &h)
	if h["command"] != `& 'C:\Program Files\bw\branchwall-agent.exe' hook --tool codex Stop` {
		t.Fatalf("windows: %v", h["command"])
	}
}

func TestCopilotOwnFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "hooks", copilotFile)
	ch, err := copilotTool.Plan(p, testExe, "linux")
	if err != nil || !ch.Changed() {
		t.Fatalf("plan: %v", err)
	}
	if err := ch.Apply(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	var doc struct {
		Version int                          `json:"version"`
		Hooks   map[string][]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(b, &doc); err != nil || doc.Version != 1 || len(doc.Hooks) != len(copilotEvents) {
		t.Fatalf("file: %v\n%s", err, b)
	}
	var h map[string]any
	_ = json.Unmarshal(doc.Hooks["agentStop"][0], &h)
	if h["bash"] != `'/opt/ground works/branchwall-agent' hook --tool copilot agentStop` ||
		h["powershell"] != `& '/opt/ground works/branchwall-agent' hook --tool copilot agentStop` || h["timeoutSec"] != float64(5) {
		t.Fatalf("handler: %v", h)
	}
	// Re-install: no change.
	ch, _ = copilotTool.Plan(p, testExe, "linux")
	if ch.Changed() {
		t.Fatal("re-install changed the file")
	}
	// Leave removes the file we own, and leaves the folder's other files.
	other := filepath.Join(dir, "hooks", "hooks.json")
	_ = os.WriteFile(other, []byte(`{"version":1,"hooks":{}}`), 0o644)
	ch, _ = copilotTool.Plan(p, "", "linux")
	if !ch.Changed() || !ch.Remove {
		t.Fatal("leave should remove our file")
	}
	if err := ch.Apply(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("our file still there")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("user's file removed")
	}
	// Leave again: nothing to do.
	ch, _ = copilotTool.Plan(p, "", "linux")
	if ch.Changed() {
		t.Fatal("second leave changed something")
	}
	// A file that is not ours, emptied by leave, keeps a skeleton.
	ch, _ = copilotTool.Plan(other, testExe, "linux")
	_ = ch.Apply()
	ch, _ = copilotTool.Plan(other, "", "linux")
	if ch.Remove {
		t.Fatal("must not remove a file that is not ours")
	}
	_ = ch.Apply()
	if b, _ := os.ReadFile(other); !strings.Contains(string(b), `"hooks": {}`) {
		t.Fatalf("skeleton: %s", b)
	}
}

func TestToolMapping(t *testing.T) {
	cases := []struct {
		tool  *Tool
		event string
		in    HookInput
		want  protocol.Kind
		ok    bool
	}{
		{codexTool, "SessionStart", HookInput{}, protocol.KindSessionStart, true},
		{codexTool, "UserPromptSubmit", HookInput{}, protocol.KindPrompt, true},
		{codexTool, "PreToolUse", HookInput{}, protocol.KindTool, true},
		{codexTool, "PostToolUse", HookInput{}, protocol.KindTool, true},
		{codexTool, "PermissionRequest", HookInput{}, protocol.KindPermission, true},
		{codexTool, "Stop", HookInput{}, protocol.KindStop, true},
		{codexTool, "Interrupt", HookInput{}, protocol.KindStop, true},
		{codexTool, "SubagentStart", HookInput{ParentThreadID: "p"}, protocol.KindSubagentStart, true},
		{codexTool, "SubagentStop", HookInput{}, protocol.KindSubagentStop, true},
		{codexTool, "SessionEnd", HookInput{}, protocol.KindSessionEnd, true},
		{codexTool, "PreToolUse", HookInput{ParentThreadID: "p"}, "", false},
		{codexTool, "PreCompact", HookInput{}, "", false},
		{codexTool, "stop", HookInput{}, "", false},
		{copilotTool, "sessionStart", HookInput{}, protocol.KindSessionStart, true},
		{copilotTool, "userPromptSubmitted", HookInput{}, protocol.KindPrompt, true},
		{copilotTool, "postToolUse", HookInput{}, protocol.KindTool, true},
		{copilotTool, "notification", HookInput{NotificationType: "agent_idle"}, protocol.KindStop, true},
		{copilotTool, "postToolUseFailure", HookInput{}, protocol.KindTool, true},
		{copilotTool, "permissionRequest", HookInput{}, protocol.KindPermission, true},
		{copilotTool, "notification", HookInput{NotificationType: "permission_prompt"}, protocol.KindPermission, true},
		{copilotTool, "notification", HookInput{NotificationType: "elicitation_dialog"}, protocol.KindPermission, true},
		{copilotTool, "notification", HookInput{NotificationType: "shell_completed"}, "", false},
		{copilotTool, "agentStop", HookInput{}, protocol.KindStop, true},
		{copilotTool, "subagentStart", HookInput{}, protocol.KindSubagentStart, true},
		{copilotTool, "subagentStop", HookInput{}, protocol.KindSubagentStop, true},
		{copilotTool, "sessionEnd", HookInput{}, protocol.KindSessionEnd, true},
		{copilotTool, "errorOccurred", HookInput{}, "", false},
		{copilotTool, "Stop", HookInput{}, "", false},
	}
	for _, c := range cases {
		in := c.in
		k, ok := c.tool.Map(c.event, &in)
		if k != c.want || ok != c.ok {
			t.Errorf("%s %s: got %q %v", c.tool.Agent, c.event, k, ok)
		}
	}
	// Every registered event maps to something (notification needs a type).
	for _, tool := range Tools {
		for _, ev := range tool.Events {
			in := HookInput{NotificationType: "permission_prompt", AgentType: "x"}
			if _, ok := tool.Map(ev.Name, &in); !ok {
				t.Errorf("%s: registered event %s maps to nothing", tool.Agent, ev.Name)
			}
		}
	}
}

func TestBuildToolEventAgentAndSession(t *testing.T) {
	env := testEnv("linux", "/home/alex", GitInfo{}, false, nil)
	in := &HookInput{SessionID: "same-id", Cwd: "/home/alex/notes"}
	c, ok1 := BuildToolEvent(claudeTool, "Stop", in, testCfg, env)
	x, ok2 := BuildToolEvent(codexTool, "Stop", in, testCfg, env)
	g, ok3 := BuildToolEvent(copilotTool, "agentStop", in, testCfg, env)
	if !ok1 || !ok2 || !ok3 {
		t.Fatal("dropped")
	}
	if c.Agent != protocol.AgentClaudeCode || x.Agent != protocol.AgentCodex || g.Agent != protocol.AgentCopilot {
		t.Fatalf("agents %s %s %s", c.Agent, x.Agent, g.Agent)
	}
	if c.Session != SessionHash(testCfg.Salt, "same-id") {
		t.Fatal("claude session hash must not change")
	}
	if c.Session == x.Session || x.Session == g.Session || c.Session == g.Session {
		t.Fatal("tools must not share a session")
	}
	if x.Folder != "" || x.Validate() != nil { // outside the repo list: no folder by default
		t.Fatalf("codex event %+v", x)
	}
}

func TestDecodeCamelCase(t *testing.T) {
	in, err := decodeHookInput([]byte(`{"timestamp":1,"sessionId":"s-1","cwd":"/w","toolName":"bash","notificationType":"permission_prompt","hookEventName":"notification"}`))
	if err != nil || in.SessionID != "s-1" || in.Cwd != "/w" || in.NotificationType != "permission_prompt" || in.HookEventName != "notification" {
		t.Fatalf("%+v %v", in, err)
	}
	in, _ = decodeHookInput([]byte(`{"session_id":"snake","sessionId":"camel"}`))
	if in.SessionID != "snake" {
		t.Fatalf("snake_case wins: %q", in.SessionID)
	}
}

func TestHookFilesFromOldConfig(t *testing.T) {
	old := &Config{Settings: "/h/.claude/settings.json"}
	if m := old.HookFiles(); len(m) != 1 || m[protocol.AgentClaudeCode] != "/h/.claude/settings.json" {
		t.Fatalf("%v", m)
	}
	nw := &Config{Settings: "", Tools: map[string]string{"codex": "/h/.codex/hooks.json", "bogus": "/x"}}
	if m := nw.HookFiles(); len(m) != 1 || m[protocol.AgentCodex] == "" {
		t.Fatalf("%v", m)
	}
}

// A binary run under its release asset name (branchwall-agent_linux_amd64)
// or another branchwall-agent* name must still find its own hooks, or
// leave leaves them behind and a re-join duplicates them.
func TestRenamedBinaryHooksAreOurs(t *testing.T) {
	cases := map[string]string{
		"linux":   "/home/u/Downloads/branchwall-agent_linux_amd64",
		"windows": `C:\Users\u\Downloads\branchwall-agent_windows_amd64.exe`,
	}
	for _, tool := range Tools {
		for goos, exe := range cases {
			out, err := tool.Merge([]byte(`{}`), exe, goos)
			if err != nil {
				t.Fatal(err)
			}
			if n := tool.Count(out); n != len(tool.Events) {
				t.Errorf("%s/%s: count %d, want %d", tool.Agent, goos, n, len(tool.Events))
			}
			again, _ := tool.Merge(out, exe, goos)
			if tool.Count(again) != len(tool.Events) {
				t.Errorf("%s/%s: re-join duplicated hooks", tool.Agent, goos)
			}
			left, _ := tool.Merge(out, "", goos)
			if left != nil && tool.Count(left) != 0 {
				t.Errorf("%s/%s: leave kept hooks:\n%s", tool.Agent, goos, left)
			}
		}
	}
}
