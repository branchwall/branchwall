package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

func testEnv(goos, home string, gi GitInfo, isRepo bool, env map[string]string) Env {
	return Env{
		GOOS:    goos,
		Home:    home,
		Getenv:  func(k string) string { return env[k] },
		ReadGit: func(string, GitWant) (GitInfo, bool) { return gi, isRepo },
		Now:     func() time.Time { return time.Date(2026, 12, 10, 14, 32, 5, 0, time.UTC) },
	}
}

var testCfg = &Config{Salt: strings.Repeat("ab", 32), Repos: []string{"github.com/acme/storefront"}}

func TestMapKind(t *testing.T) {
	cases := []struct {
		event, ntype, agent string
		want                protocol.Kind
		ok                  bool
	}{
		{"SessionStart", "", "", protocol.KindSessionStart, true},
		{"UserPromptSubmit", "", "", protocol.KindPrompt, true},
		{"PreToolUse", "", "", protocol.KindTool, true},
		{"PostToolUse", "", "", protocol.KindTool, true},
		{"PostToolUseFailure", "", "", protocol.KindTool, true},
		{"PermissionRequest", "", "", protocol.KindPermission, true},
		{"Notification", "permission_prompt", "", protocol.KindPermission, true},
		{"Notification", "idle_prompt", "", protocol.KindStop, true},
		{"Notification", "auth_success", "", "", false},
		{"Notification", "", "", "", false},
		{"Stop", "", "", protocol.KindStop, true},
		{"StopFailure", "", "", protocol.KindStop, true},
		{"SubagentStart", "", "Explore", protocol.KindSubagentStart, true},
		{"SubagentStop", "", "Explore", protocol.KindSubagentStop, true},
		{"SubagentStop", "", "", "", false},
		{"SessionEnd", "", "", protocol.KindSessionEnd, true},
		{"PreCompact", "", "", "", false},
		{"", "", "", "", false},
	}
	for _, c := range cases {
		k, ok := MapKind(c.event, &HookInput{NotificationType: c.ntype, AgentType: c.agent})
		if k != c.want || ok != c.ok {
			t.Errorf("%s/%s: got %q %v", c.event, c.ntype, k, ok)
		}
	}
}

func TestBuildEventRepoOnList(t *testing.T) {
	in := &HookInput{SessionID: "abc123", Cwd: "/home/alex/code/frontend"}
	env := testEnv("linux", "/home/alex", GitInfo{Origin: "git@github.com:Acme/Storefront.git", Branch: "feat/product-list"}, true,
		map[string]string{"SSH_CONNECTION": "1.2.3.4 5 6.7.8.9 22"})
	e, ok := BuildEvent("PreToolUse", in, testCfg, env)
	if !ok {
		t.Fatal("dropped")
	}
	want := protocol.Event{
		Session: SessionHash(testCfg.Salt, "abc123"), Kind: protocol.KindTool,
		Repo: "github.com/acme/storefront", Branch: "feat/product-list",
		Agent: protocol.AgentClaudeCode, OS: protocol.OSLinux, Remote: true, At: env.Now(),
	}
	if e != want {
		t.Fatalf("got %+v\nwant %+v", e, want)
	}
	if len(e.Session) != 64 || e.Session == SessionHash("other", "abc123") {
		t.Fatal("session hash must depend on the salt")
	}
}

// TestBuildEventElsewhere: by default, work outside the server's repo list
// is sent with no repo, folder, branch or unpushed count: only that a
// session is active somewhere else.
func TestBuildEventElsewhere(t *testing.T) {
	cases := []struct {
		name, cwd string
		gi        GitInfo
		isRepo    bool
	}{
		{"repo not on list", "/home/a/work/secret-project", GitInfo{Origin: "https://github.com/acme/secret.git", Branch: "fix/cve-2027-1", Unpushed: 3}, true},
		{"repo without origin", "/home/a/work/local", GitInfo{Branch: "wip"}, true},
		{"not a repo", "/home/a/notes", GitInfo{}, false},
		{"home dir", "/home/a", GitInfo{}, false},
	}
	for _, c := range cases {
		e, ok := BuildEvent("Stop", &HookInput{SessionID: "s", Cwd: c.cwd}, testCfg, testEnv("linux", "/home/a", c.gi, c.isRepo, nil))
		if !ok {
			t.Errorf("%s: dropped", c.name)
			continue
		}
		if e.Repo != "" || e.Folder != "" || e.Branch != "" || e.Unpushed != 0 {
			t.Errorf("%s: got %+v", c.name, e)
		}
		if err := e.Validate(); err != nil {
			t.Errorf("%s: invalid: %v", c.name, err)
		}
		b, _ := json.Marshal(e)
		for _, key := range []string{`"repo"`, `"folder"`, `"branch"`, `"unpushed"`} {
			if strings.Contains(string(b), key) {
				t.Errorf("%s: %s on the wire: %s", c.name, key, b)
			}
		}
	}
	// A repo on the list still carries its branch and unpushed count.
	e, _ := BuildEvent("Stop", &HookInput{SessionID: "s", Cwd: "/w"}, testCfg,
		testEnv("linux", "/h", GitInfo{Origin: "https://github.com/acme/storefront", Branch: "feat/x", Unpushed: 2}, true, nil))
	if e.Repo != "github.com/acme/storefront" || e.Branch != "feat/x" || e.Unpushed != 2 || e.Folder != "" {
		t.Fatalf("on list: %+v", e)
	}
}

// TestBuildEventFolderFallbacks covers the opt-in (share_folders): the
// folder name and branch for work outside the repo list.
func TestBuildEventFolderFallbacks(t *testing.T) {
	cfg := *testCfg
	cfg.ShareFolders = true
	cases := []struct {
		name, goos, home, cwd string
		gi                    GitInfo
		isRepo                bool
		wantFolder, wantBr    string
		wantOS                protocol.OS
	}{
		{"repo not on list", "linux", "/home/a", "/home/a/work/secret-project", GitInfo{Origin: "https://github.com/acme/secret.git", Branch: "main"}, true, "secret-project", "main", protocol.OSLinux},
		{"not a repo", "darwin", "/Users/a", "/Users/a/notes", GitInfo{}, false, "notes", "", protocol.OSMacOS},
		{"home dir", "linux", "/home/a", "/home/a/", GitInfo{}, false, "~", "", protocol.OSLinux},
		{"windows path", "windows", `C:\Users\a`, `C:\Users\a\Projects\Thing`, GitInfo{}, false, "Thing", "", protocol.OSWindows},
		{"windows home", "windows", `C:\Users\a`, `c:\users\A\`, GitInfo{}, false, "~", "", protocol.OSWindows},
		{"control chars", "linux", "/h", "/tmp/bad\x01name", GitInfo{}, false, "bad_name", "", protocol.OSLinux},
		{"long name", "linux", "/h", "/tmp/" + strings.Repeat("é", 100), GitInfo{}, false, strings.Repeat("é", 64), "", protocol.OSLinux},
		{"root", "linux", "/h", "/", GitInfo{}, false, "", "", protocol.OSLinux},
		{"bad branch dropped", "linux", "/h", "/x/y", GitInfo{Branch: "has space"}, true, "y", "", protocol.OSLinux},
	}
	for _, c := range cases {
		e, ok := BuildEvent("Stop", &HookInput{SessionID: "s", Cwd: c.cwd}, &cfg, testEnv(c.goos, c.home, c.gi, c.isRepo, nil))
		if !ok {
			t.Errorf("%s: dropped", c.name)
			continue
		}
		if e.Repo != "" || e.Folder != c.wantFolder || e.Branch != c.wantBr || e.OS != c.wantOS || e.Remote {
			t.Errorf("%s: got %+v", c.name, e)
		}
		if err := e.Validate(); err != nil {
			t.Errorf("%s: invalid: %v", c.name, err)
		}
	}
	// SSH_TTY alone also means remote.
	e, _ := BuildEvent("Stop", &HookInput{SessionID: "s"}, testCfg, testEnv("linux", "", GitInfo{}, false, map[string]string{"SSH_TTY": "/dev/pts/1"}))
	if !e.Remote {
		t.Fatal("SSH_TTY")
	}
	// No session id: dropped.
	if _, ok := BuildEvent("Stop", &HookInput{}, testCfg, testEnv("linux", "", GitInfo{}, false, nil)); ok {
		t.Fatal("no session id must drop")
	}
}

func TestDecodeHookInput(t *testing.T) {
	full := `{"session_id":"s1","transcript_path":"/x/t.jsonl","cwd":"/w","hook_event_name":"Notification",
	  "tool_input":{"a":[1,{"b":"c"}]},"message":"Claude needs your permission","notification_type":"permission_prompt","agent_type":"Explore"}`
	in, err := decodeHookInput([]byte(full))
	if err != nil || *in != (HookInput{"s1", "/w", "Notification", "permission_prompt", "Explore", "/x/t.jsonl", ""}) {
		t.Fatalf("%+v %v", in, err)
	}
	// Truncated input: fields before the cut survive.
	trunc := `{"session_id":"s2","cwd":"/w","hook_event_name":"PostToolUse","tool_response":{"output":"` + strings.Repeat("x", 100)
	in, err = decodeHookInput([]byte(trunc))
	if err != nil || in.SessionID != "s2" || in.Cwd != "/w" {
		t.Fatalf("truncated: %+v %v", in, err)
	}
	for _, bad := range []string{"", "[]", "nonsense", `{"cwd":"/w"}`, `{"session_id":5}`} {
		if _, err := decodeHookInput([]byte(bad)); err == nil {
			t.Errorf("%q: want error", bad)
		}
	}
}

// TestElsewhereEventOldServers: the "elsewhere" event needs no new server
// support. Its keys are a subset of those every released server (v0.1.0
// on) decodes, and it passes their validation: repo, folder and branch
// have always been optional (agents already sent this shape for a hook
// with no cwd). So an old server accepts it with 202 and shows an odd job
// with no folder, rather than answering 400 (which drops the batch).
func TestElsewhereEventOldServers(t *testing.T) {
	e, ok := BuildEvent("PermissionRequest", &HookInput{SessionID: "s", Cwd: "/home/a/secret"}, testCfg,
		testEnv("linux", "/home/a", GitInfo{Origin: "https://github.com/acme/secret", Branch: "fix/x", Unpushed: 2}, true, nil))
	if !ok {
		t.Fatal("dropped")
	}
	b, _ := json.Marshal(protocol.EventBatch{V: 1, Events: []protocol.Event{e}})
	var raw struct{ Events []map[string]any }
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	// The fields of protocol.Event in v0.1.0, and the ones it required.
	v010 := map[string]bool{"session": true, "kind": true, "repo": true, "folder": true, "branch": true, "agent": true,
		"os": true, "remote": true, "at": true, "name": true, "unpushed": true, "hidden": true}
	for k := range raw.Events[0] {
		if !v010[k] {
			t.Errorf("key %q unknown to v0.1.0 servers", k)
		}
	}
	for _, k := range []string{"session", "kind", "os", "remote", "at"} {
		if _, ok := raw.Events[0][k]; !ok {
			t.Errorf("required key %q missing", k)
		}
	}
	if _, err := protocol.DecodeBatch(b); err != nil {
		t.Fatalf("current server rejects it: %v", err)
	}
}
