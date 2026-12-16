package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testExe = "/opt/ground works/branchwall-agent"

func mustMerge(t *testing.T, in, exe, goos string) []byte {
	t.Helper()
	out, err := MergeHooks([]byte(in), exe, goos)
	if err != nil {
		t.Fatalf("MergeHooks: %v", err)
	}
	if !json.Valid(out) {
		t.Fatalf("output is not valid JSON:\n%s", out)
	}
	return out
}

type hookDoc struct {
	Hooks map[string][]struct {
		Matcher *string           `json:"matcher"`
		Hooks   []json.RawMessage `json:"hooks"`
	} `json:"hooks"`
}

func decodeHooks(t *testing.T, b []byte) hookDoc {
	t.Helper()
	var d hookDoc
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestMergeEmptyAndMissing(t *testing.T) {
	for _, in := range []string{"", "  \n", "{}", "\xef\xbb\xbf{}"} {
		out := mustMerge(t, in, testExe, "linux")
		d := decodeHooks(t, out)
		if len(d.Hooks) != len(HookEvents) {
			t.Fatalf("%q: want %d events, got %d", in, len(HookEvents), len(d.Hooks))
		}
		if CountOurHooks(out) != len(HookEvents) {
			t.Fatalf("count = %d", CountOurHooks(out))
		}
	}
	// Missing file via PlanSettings.
	p := filepath.Join(t.TempDir(), "sub", "settings.json")
	ch, err := PlanSettings(p, testExe, "linux")
	if err != nil {
		t.Fatal(err)
	}
	if ch.Before != nil || !ch.Changed() {
		t.Fatal("expected a new file")
	}
	if err := ch.Apply(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p + backupSuffix); !os.IsNotExist(err) {
		t.Fatal("no backup expected for a new file")
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	// Leave on a missing file is a no-op.
	ch, err = PlanSettings(filepath.Join(t.TempDir(), "nope.json"), "", "linux")
	if err != nil || ch.Changed() {
		t.Fatalf("leave on missing: %v %v", err, ch.Changed())
	}
}

func TestMergeCommandShape(t *testing.T) {
	out := mustMerge(t, "{}", testExe, "linux")
	d := decodeHooks(t, out)
	var h map[string]any
	_ = json.Unmarshal(d.Hooks["Stop"][0].Hooks[0], &h)
	if h["command"] != `'/opt/ground works/branchwall-agent' hook Stop` || h["async"] != true || h["timeout"] != float64(5) || h["type"] != "command" {
		t.Fatalf("Stop hook: %v", h)
	}
	if d.Hooks["Stop"][0].Matcher != nil {
		t.Fatal("Stop must have no matcher")
	}
	if m := d.Hooks["Notification"][0].Matcher; m == nil || *m != "permission_prompt|idle_prompt" {
		t.Fatal("Notification matcher")
	}
	h = nil
	_ = json.Unmarshal(d.Hooks["SessionEnd"][0].Hooks[0], &h)
	if _, async := h["async"]; async {
		t.Fatal("SessionEnd must be synchronous")
	}
	// Windows: exec form.
	out = mustMerge(t, "{}", `C:\Program Files\Branchwall\branchwall-agent.exe`, "windows")
	d = decodeHooks(t, out)
	h = nil
	_ = json.Unmarshal(d.Hooks["PreToolUse"][0].Hooks[0], &h)
	if h["command"] != `C:\Program Files\Branchwall\branchwall-agent.exe` {
		t.Fatalf("windows command: %v", h["command"])
	}
	if a, _ := h["args"].([]any); len(a) != 2 || a[0] != "hook" || a[1] != "PreToolUse" {
		t.Fatalf("windows args: %v", h["args"])
	}
	if CountOurHooks(out) != len(HookEvents) {
		t.Fatal("windows hooks not recognised as ours")
	}
	// Plain path is not quoted.
	out = mustMerge(t, "{}", "/usr/local/bin/branchwall-agent", "darwin")
	if !bytes.Contains(out, []byte(`"command": "/usr/local/bin/branchwall-agent hook Stop"`)) {
		t.Fatalf("plain path:\n%s", out)
	}
}

const existing = `{
  "zeta": 1,
  "permissions": {"allow": ["Bash(ls)"], "deny": []},
  "hooks": {
    "Stop": [
      {"hooks": [{"type": "command", "command": "say done", "weird": "\u00e9\/x"}]}
    ],
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "~/guard.sh", "timeout": 3}]}
    ],
    "PostCompact": [{"hooks": [{"type": "command", "command": "echo hi"}]}]
  },
  "alpha": {"nested": [1, 2, {"x": null}]},
  "statusLine": {"type": "command", "command": "branchwall-agent-like-but-not hook X"}
}`

func TestMergeKeepsOtherHooksAndKeys(t *testing.T) {
	out := mustMerge(t, existing, testExe, "linux")
	s := string(out)
	// Key order preserved: zeta, permissions, hooks, alpha, statusLine.
	order := []string{`"zeta"`, `"permissions"`, `"hooks"`, `"alpha"`, `"statusLine"`}
	last := -1
	for _, k := range order {
		i := strings.Index(s, k)
		if i < last {
			t.Fatalf("key order changed:\n%s", s)
		}
		last = i
	}
	// Raw values kept byte for byte (escapes included).
	for _, want := range []string{`"weird": "\u00e9\/x"`, `"say done"`, `"~/guard.sh"`, `"echo hi"`, `"Bash(ls)"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in:\n%s", want, s)
		}
	}
	d := decodeHooks(t, out)
	if len(d.Hooks["Stop"]) != 2 || len(d.Hooks["PreToolUse"]) != 2 {
		t.Fatalf("expected user group + ours: %d %d", len(d.Hooks["Stop"]), len(d.Hooks["PreToolUse"]))
	}
	if string(d.Hooks["Stop"][0].Hooks[0]) == "" || !strings.Contains(string(d.Hooks["Stop"][0].Hooks[0]), "say done") {
		t.Fatal("user's Stop group must come first")
	}
	if CountOurHooks(out) != len(HookEvents) {
		t.Fatal("count")
	}

	// Re-join is idempotent.
	again := mustMerge(t, string(out), testExe, "linux")
	if !bytes.Equal(out, again) {
		t.Fatalf("re-join changed the file:\n%s\n---\n%s", out, again)
	}
	// Re-join from a different path replaces, never duplicates.
	moved := mustMerge(t, string(out), "/new/place/branchwall-agent", "linux")
	if CountOurHooks(moved) != len(HookEvents) || strings.Contains(string(moved), "ground works") {
		t.Fatalf("moved binary:\n%s", moved)
	}

	// Leave restores the original content (modulo whitespace).
	left := mustMerge(t, string(out), "", "linux")
	var a, b bytes.Buffer
	_ = json.Compact(&a, []byte(existing))
	_ = json.Compact(&b, left)
	if a.String() != b.String() {
		t.Fatalf("leave did not restore:\n%s\n---\n%s", a.String(), b.String())
	}
}

func TestLeaveRemovesOnlyOurs(t *testing.T) {
	// A group mixing a user hook and ours: only ours goes, group stays.
	in := `{"hooks":{"Stop":[{"hooks":[
	  {"type":"command","command":"say done"},
	  {"type":"command","command":"'/x y/branchwall-agent' hook Stop","async":true},
	  {"type":"command","command":"/usr/bin/branchwall-agent hook Stop"},
	  {"type":"command","command":"C:\\bw\\branchwall-agent.exe","args":["hook","Stop"]},
	  {"type":"command","command":"branchwall-agent status"},
	  {"type":"command","command":"/usr/bin/other","args":["hook","Stop"]},
	  {"type":"http","url":"http://x/branchwall-agent hook Stop"}
	]}],
	"SessionStart":[{"hooks":[{"type":"command","command":"/usr/bin/branchwall-agent hook SessionStart"}]}]},
	"model":"x"}`
	out := mustMerge(t, in, "", "linux")
	s := string(out)
	for _, gone := range []string{"x y/branchwall-agent", "/usr/bin/branchwall-agent hook", `C:\\bw`, "SessionStart"} {
		if strings.Contains(s, gone) {
			t.Fatalf("%q should be gone:\n%s", gone, s)
		}
	}
	for _, kept := range []string{"say done", "branchwall-agent status", "/usr/bin/other", `"type": "http"`, `"model": "x"`} {
		if !strings.Contains(s, kept) {
			t.Fatalf("%q should be kept:\n%s", kept, s)
		}
	}
	// hooks object we emptied is dropped; one the user had empty is kept.
	out = mustMerge(t, `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"branchwall-agent hook Stop"}]}]}}`, "", "linux")
	if strings.TrimSpace(string(out)) != "{}" {
		t.Fatalf("got %s", out)
	}
	out = mustMerge(t, `{"hooks":{}}`, "", "linux")
	if !strings.Contains(string(out), `"hooks": {}`) {
		t.Fatalf("got %s", out)
	}
}

func TestMergeRefusesInvalid(t *testing.T) {
	for _, in := range []string{`{`, `{"a":1,}`, `[]`, `{"a":1} {"b":2}`, `// comment
{}`, `{"hooks": []}`, `{"hooks": {"Stop": {}}}`} {
		if _, err := MergeHooks([]byte(in), testExe, "linux"); !errors.Is(err, ErrInvalidSettings) {
			t.Errorf("%q: want ErrInvalidSettings, got %v", in, err)
		}
	}
	// PlanSettings on a broken file writes nothing.
	p := filepath.Join(t.TempDir(), "settings.json")
	_ = os.WriteFile(p, []byte(`{"broken":`), 0o644)
	if _, err := PlanSettings(p, testExe, "linux"); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("got %v", err)
	}
	b, _ := os.ReadFile(p)
	if string(b) != `{"broken":` {
		t.Fatal("file was touched")
	}
}

func TestApplyBackupModeSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "dotfiles", "settings.json")
	_ = os.MkdirAll(filepath.Dir(real), 0o755)
	orig := []byte(`{"theme":"dark"}`)
	_ = os.WriteFile(real, orig, 0o640)
	link := filepath.Join(dir, "settings.json")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks")
	}
	ch, err := PlanSettings(link, testExe, "linux")
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.Apply(); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink replaced by a file")
	}
	if fi, _ := os.Stat(real); fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode changed: %v", fi.Mode().Perm())
	}
	bak, _ := os.ReadFile(real + backupSuffix)
	if !bytes.Equal(bak, orig) {
		t.Fatal("backup")
	}
	// Second apply (leave) keeps the first backup.
	ch, _ = PlanSettings(link, "", "linux")
	_ = ch.Apply()
	bak, _ = os.ReadFile(real + backupSuffix)
	if !bytes.Equal(bak, orig) {
		t.Fatal("backup overwritten")
	}
	got, _ := os.ReadFile(real)
	if !strings.Contains(string(got), `"theme": "dark"`) || strings.Contains(string(got), "hooks") {
		t.Fatalf("after leave: %s", got)
	}
	if d := ch.Diff(); d == "" {
		t.Fatal("empty diff")
	}
}

func TestLineDiff(t *testing.T) {
	d := lineDiff([]string{"a", "b", "c"}, []string{"a", "x", "c", "d"})
	want := "  a\n+ x\n- b\n  c\n+ d\n"
	if d != want {
		t.Fatalf("got\n%s", d)
	}
}
