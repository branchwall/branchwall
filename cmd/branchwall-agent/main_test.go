package main

// End-to-end tests: build the real binary, join a fake server (httptest),
// and run hooks as Claude Code would, as subprocesses with JSON on stdin.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

var binPath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "bw-agent-bin")
	if err != nil {
		panic(err)
	}
	name := "branchwall-agent"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binPath = filepath.Join(dir, name)
	goBin := filepath.Join(runtime.GOROOT(), "bin", "go")
	if p, err := exec.LookPath("go"); err == nil {
		goBin = p
	}
	build := exec.Command(goBin, "build", "-o", binPath, ".")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build failed:", err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// ---------------------------------------------------------------- fake server

type fakeServer struct {
	*httptest.Server
	token string
	repos []string

	mu      sync.Mutex
	mode    string // "ok", "503", "401", "drop", "hang", "400"
	bodies  [][]byte
	batches []*protocol.EventBatch
}

func newFake(t *testing.T) *fakeServer {
	f := &fakeServer{token: "bw_testtoken", mode: "ok", repos: []string{"github.com/acme/storefront", "github.com/acme/other"}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeServer) setMode(m string) { f.mu.Lock(); f.mode = m; f.mu.Unlock() }

func (f *fakeServer) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/api/v1/whoami":
		json.NewEncoder(w).Encode(protocol.WhoAmI{Person: "alex", Name: "Alex"})
		return
	case "/api/v1/repos":
		json.NewEncoder(w).Encode(protocol.RepoList{Repos: f.repos})
		return
	case "/api/v1/events":
	default:
		http.NotFound(w, r)
		return
	}
	f.mu.Lock()
	mode := f.mode
	f.mu.Unlock()
	switch mode {
	case "503":
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	case "401":
		http.Error(w, "revoked", http.StatusUnauthorized)
		return
	case "400":
		http.Error(w, "bad", http.StatusBadRequest)
		return
	case "hang":
		time.Sleep(4 * time.Second)
		return
	case "drop":
		if hj, ok := w.(http.Hijacker); ok {
			c, _, _ := hj.Hijack()
			c.Close()
		}
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, protocol.MaxBatchBytes+1))
	b, err := protocol.DecodeBatch(body)
	if err != nil || len(body) > protocol.MaxBatchBytes {
		http.Error(w, "bad batch", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.bodies = append(f.bodies, body)
	f.batches = append(f.batches, b)
	f.mu.Unlock()
	w.WriteHeader(http.StatusAccepted)
	fmt.Fprintf(w, `{"accepted":%d}`, len(b.Events))
}

func (f *fakeServer) waitBatches(t *testing.T, n int) []*protocol.EventBatch {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		got := len(f.batches)
		bs := append([]*protocol.EventBatch(nil), f.batches...)
		f.mu.Unlock()
		if got >= n {
			return bs
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d batches", n)
	return nil
}

func (f *fakeServer) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.batches) }

// ---------------------------------------------------------------- sandbox

type sandbox struct {
	t        *testing.T
	root     string
	home     string
	cfgDir   string
	settings string
	repo     string // a git working folder whose origin is on the list
	other    string // a git working folder whose origin is not
}

func newSandbox(t *testing.T) *sandbox {
	root := t.TempDir()
	s := &sandbox{t: t, root: root, home: filepath.Join(root, "home"), cfgDir: filepath.Join(root, "cfg")}
	s.settings = filepath.Join(s.home, ".claude", "settings.json")
	s.repo = filepath.Join(s.home, "code", "PRIVATE_DIR_MARKER", "frontend")
	s.other = filepath.Join(s.home, "code", "side-project")
	mk := func(dir, origin, head string) {
		os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
		os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte(head), 0o644)
		os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[remote \"origin\"]\n\turl = "+origin+"\n"), 0o644)
	}
	mk(s.repo, "git@github.com:Acme/Storefront.git", "ref: refs/heads/feat/product-list\n")
	mk(s.other, "https://github.com/someone/side-project.git", "ref: refs/heads/main\n")
	os.MkdirAll(filepath.Dir(s.settings), 0o700)
	os.WriteFile(s.settings, []byte(`{"theme":"dark","hooks":{"Stop":[{"hooks":[{"type":"command","command":"say done"}]}]}}`), 0o644)
	t.Cleanup(s.waitIdle)
	return s
}

func (s *sandbox) env(extra ...string) []string {
	env := []string{
		"HOME=" + s.home,
		"USERPROFILE=" + s.home,
		"XDG_CONFIG_HOME=" + filepath.Join(s.home, ".config"),
		"APPDATA=" + filepath.Join(s.home, "AppData"),
		"CLAUDE_CONFIG_DIR=" + filepath.Join(s.home, ".claude"),
		"BRANCHWALL_CONFIG_DIR=" + s.cfgDir,
		"PATH=" + os.Getenv("PATH"),
		"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"),
	}
	return append(env, extra...)
}

type result struct {
	code           int
	stdout, stderr string
	took           time.Duration
}

func (s *sandbox) run(stdin string, env []string, args ...string) result {
	s.t.Helper()
	cmd := exec.Command(binPath, args...)
	cmd.Env = env
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	start := time.Now()
	err := cmd.Run()
	r := result{stdout: out.String(), stderr: errb.String(), took: time.Since(start)}
	if ee, ok := err.(*exec.ExitError); ok {
		r.code = ee.ExitCode()
	} else if err != nil {
		s.t.Fatalf("run %v: %v", args, err)
	}
	return r
}

func (s *sandbox) join(f *fakeServer) {
	s.t.Helper()
	r := s.run("", s.env(), "join", f.URL, "--token", f.token)
	if r.code != 0 {
		s.t.Fatalf("join failed: %+v", r)
	}
}

// hook runs a hook and checks the invariants: exit 0, nothing on stdout,
// nothing on stderr (debug is off).
func (s *sandbox) hook(event, stdin string, env ...string) result {
	s.t.Helper()
	r := s.run(stdin, s.env(env...), "hook", event)
	if r.code != 0 || r.stdout != "" || r.stderr != "" {
		s.t.Fatalf("hook %s: code=%d stdout=%q stderr=%q", event, r.code, r.stdout, r.stderr)
	}
	return r
}

func (s *sandbox) state() map[string]any {
	var m map[string]any
	b, _ := os.ReadFile(filepath.Join(s.cfgDir, "state.json"))
	json.Unmarshal(b, &m)
	return m
}

func (s *sandbox) waitState(key string, pred func(any) bool) {
	s.t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if v, ok := s.state()[key]; ok && pred(v) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.t.Fatalf("state %s never matched; state=%v", key, s.state())
}

// waitIdle lets detached senders finish before the temp dir is removed.
func (s *sandbox) waitIdle() {
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(s.cfgDir, "flush.lock")); os.IsNotExist(err) {
			time.Sleep(50 * time.Millisecond)
			if _, err := os.Stat(filepath.Join(s.cfgDir, "flush.lock")); os.IsNotExist(err) {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *sandbox) queueLen() int {
	b, err := os.ReadFile(filepath.Join(s.cfgDir, "queue.jsonl"))
	if err != nil {
		return 0
	}
	return bytes.Count(b, []byte("\n"))
}

const (
	secretPrompt     = "PROMPT_SECRET_TEXT please refactor"
	secretTranscript = "TRANSCRIPT_MARKER"
	secretSession    = "sess-RAW-ID-4242"
)

func fixture(event, cwd string, extra map[string]any) string {
	m := map[string]any{
		"session_id":      secretSession,
		"transcript_path": "/home/alex/.claude/projects/x/" + secretTranscript + ".jsonl",
		"cwd":             cwd,
		"permission_mode": "default",
		"hook_event_name": event,
		"prompt":          secretPrompt,
		"tool_name":       "Bash",
		"tool_input":      map[string]any{"command": "cat SECRET_COMMAND_MARKER"},
		"message":         "Claude needs your permission to use Bash",
	}
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// ---------------------------------------------------------------- tests

func TestJoinHookPrivacyAndLeave(t *testing.T) {
	f := newFake(t)
	s := newSandbox(t)
	s.join(f)

	// Config is private.
	fi, err := os.Stat(filepath.Join(s.cfgDir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("config mode %v", fi.Mode().Perm())
	}
	if di, _ := os.Stat(s.cfgDir); runtime.GOOS != "windows" && di.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", di.Mode().Perm())
	}
	settings, _ := os.ReadFile(s.settings)
	ourCmd := binPath + " hook PreToolUse"
	if runtime.GOOS == "windows" {
		ourCmd = `"args": [`
	}
	if !bytes.Contains(settings, []byte("say done")) || !bytes.Contains(settings, []byte(ourCmd)) {
		t.Fatalf("settings:\n%s", settings)
	}
	if _, err := os.Stat(s.settings + ".branchwall-bak"); err != nil {
		t.Fatal("no backup")
	}

	// Hooks as Claude Code runs them (detached sender).
	r := s.hook("PreToolUse", fixture("PreToolUse", s.repo, nil))
	if r.took > time.Second {
		t.Errorf("hook took %v", r.took)
	}
	bs := f.waitBatches(t, 1)
	e := bs[0].Events[0]
	if e.Kind != protocol.KindTool || e.Repo != "github.com/acme/storefront" || e.Folder != "" ||
		e.Branch != "feat/product-list" || e.Remote || len(e.Session) != 64 {
		t.Fatalf("event %+v", e)
	}
	s.waitIdle()
	s.hook("UserPromptSubmit", fixture("UserPromptSubmit", s.other, nil))
	bs = f.waitBatches(t, 2)
	e2 := bs[1].Events[0]
	// Outside the repo list: no repo, folder or branch by default.
	if e2.Kind != protocol.KindPrompt || e2.Repo != "" || e2.Folder != "" || e2.Branch != "" || e2.Session != e.Session {
		t.Fatalf("event 2 %+v", e2)
	}
	s.waitIdle()
	s.hook("Notification", fixture("Notification", s.repo, map[string]any{"notification_type": "permission_prompt"}))
	bs = f.waitBatches(t, 3)
	if bs[2].Events[0].Kind != protocol.KindPermission {
		t.Fatal("notification permission_prompt -> permission")
	}
	s.waitIdle()
	// A notification type we don't map is dropped; nothing is queued.
	s.hook("Notification", fixture("Notification", s.repo, map[string]any{"notification_type": "auth_success"}))
	s.hook("SSH", fixture("PreToolUse", s.repo, nil), "SSH_CONNECTION=1 2 3 4")
	time.Sleep(300 * time.Millisecond)
	if f.count() != 3 || s.queueLen() != 0 {
		t.Fatalf("unexpected sends: %d queue %d", f.count(), s.queueLen())
	}
	s.hook("Stop", fixture("Stop", s.repo, nil), "SSH_CONNECTION=1 2 3 4")
	bs = f.waitBatches(t, 4)
	if !bs[3].Events[0].Remote {
		t.Fatal("SSH_CONNECTION -> remote")
	}
	// The server has the batch, but the sender may not have removed the
	// event from the queue yet: status below counts the queue.
	s.waitIdle()

	// Privacy: nothing from stdin except what the protocol allows.
	f.mu.Lock()
	all := bytes.Join(f.bodies, []byte("\n"))
	f.mu.Unlock()
	for _, bad := range []string{secretPrompt, "PROMPT_SECRET", secretTranscript, secretSession, "Bash", "SECRET_COMMAND",
		s.repo, s.other, "PRIVATE_DIR_MARKER", s.home, "permission to use", "permission_prompt", "PreToolUse", "transcript", "cwd"} {
		if bytes.Contains(all, []byte(bad)) {
			t.Errorf("request body leaks %q:\n%s", bad, all)
		}
	}

	// status
	r = s.run("", s.env(), "status")
	if r.code != 0 || !strings.Contains(r.stdout, "Alex (alex)") || !strings.Contains(r.stdout, "Hooks:      installed") ||
		!strings.Contains(r.stdout, "Queue:      0") || !strings.Contains(r.stdout, "ok (1 events)") {
		t.Fatalf("status:\n%s", r.stdout)
	}

	// Pause: hooks send nothing.
	if r := s.run("", s.env(), "pause"); r.code != 0 {
		t.Fatal(r)
	}
	s.hook("Stop", fixture("Stop", s.repo, nil))
	time.Sleep(300 * time.Millisecond)
	if f.count() != 4 || s.queueLen() != 0 {
		t.Fatal("paused agent sent or queued")
	}
	if r := s.run("", s.env(), "status"); !strings.Contains(r.stdout, "paused") {
		t.Fatal(r.stdout)
	}
	s.run("", s.env(), "resume")

	// Hide: events still go, flagged hidden; show clears the flag.
	if r := s.run("", s.env(), "hide"); r.code != 0 || !strings.Contains(r.stdout, "Hidden") {
		t.Fatal(r)
	}
	if r := s.run("", s.env(), "status"); !strings.Contains(r.stdout, "HIDDEN") {
		t.Fatal(r.stdout)
	}
	s.waitIdle()
	s.hook("Stop", fixture("Stop", s.repo, nil))
	bs = f.waitBatches(t, 5)
	if !bs[4].Events[0].Hidden {
		t.Fatalf("hidden agent sent %+v", bs[4].Events[0])
	}
	s.run("", s.env(), "show")
	s.waitIdle()
	s.hook("Stop", fixture("Stop", s.repo, nil))
	bs = f.waitBatches(t, 6)
	if bs[5].Events[0].Hidden {
		t.Fatalf("shown agent sent %+v", bs[5].Events[0])
	}

	// Folders: private by default (above); share opts in to the folder
	// name and branch for work outside the repo list.
	if r := s.run("", s.env(), "folders"); r.code != 0 || !strings.Contains(r.stdout, "Private") {
		t.Fatal(r)
	}
	if r := s.run("", s.env(), "folders", "everything"); r.code != 2 {
		t.Fatal(r)
	}
	if r := s.run("", s.env(), "folders", "share"); r.code != 0 || !strings.Contains(r.stdout, "Shared") {
		t.Fatal(r)
	}
	if r := s.run("", s.env(), "status"); !strings.Contains(r.stdout, "folder name and branch sent") {
		t.Fatal(r.stdout)
	}
	s.waitIdle()
	s.hook("Stop", fixture("Stop", s.other, nil))
	bs = f.waitBatches(t, 7)
	if e := bs[6].Events[0]; e.Repo != "" || e.Folder != "side-project" || e.Branch != "main" {
		t.Fatalf("shared folder sent %+v", e)
	}

	// Re-join is idempotent on settings, and keeps the folders choice.
	before, _ := os.ReadFile(s.settings)
	s.join(f)
	after, _ := os.ReadFile(s.settings)
	if !bytes.Equal(before, after) {
		t.Fatalf("re-join changed settings:\n%s\n---\n%s", before, after)
	}
	if r := s.run("", s.env(), "folders"); !strings.Contains(r.stdout, "Shared") {
		t.Fatal("re-join reset folders:", r.stdout)
	}
	if r := s.run("", s.env(), "folders", "private"); r.code != 0 || !strings.Contains(r.stdout, "Private") {
		t.Fatal(r)
	}

	// Leave: only our hooks go; token, queue and state go.
	s.waitIdle()
	if r := s.run("", s.env(), "leave"); r.code != 0 {
		t.Fatalf("leave: %+v", r)
	}
	left, _ := os.ReadFile(s.settings)
	if bytes.Contains(left, []byte("branchwall-agent")) || !bytes.Contains(left, []byte("say done")) || !bytes.Contains(left, []byte(`"theme": "dark"`)) {
		t.Fatalf("after leave:\n%s", left)
	}
	if _, err := os.Stat(filepath.Join(s.cfgDir, "config.json")); !os.IsNotExist(err) {
		t.Fatal("config not removed")
	}
	// Hooks after leave are silent no-ops.
	s.hook("Stop", fixture("Stop", s.repo, nil))
}

func TestQueueWhileServerDownThenFlush(t *testing.T) {
	f := newFake(t)
	s := newSandbox(t)
	s.join(f)

	for i, mode := range []string{"503", "drop"} {
		f.setMode(mode)
		s.hook("UserPromptSubmit", fixture("UserPromptSubmit", s.repo, nil))
		s.waitState("last_result", func(v any) bool { return strings.HasPrefix(v.(string), "offline") })
		s.waitIdle()
		if n := s.queueLen(); n != i+1 {
			t.Fatalf("%s: queue %d", mode, n)
		}
		os.Remove(filepath.Join(s.cfgDir, "state.json"))
	}
	if f.count() != 0 {
		t.Fatal("nothing should be accepted while down")
	}
	r := s.run("", s.env(), "status")
	if !strings.Contains(r.stdout, "Queue:      2") {
		t.Fatalf("status:\n%s", r.stdout)
	}

	f.setMode("ok")
	s.hook("Stop", fixture("Stop", s.repo, nil))
	bs := f.waitBatches(t, 1)
	if len(bs[0].Events) != 3 {
		t.Fatalf("want queued+new in one batch, got %d", len(bs[0].Events))
	}
	if bs[0].Events[0].Kind != protocol.KindPrompt || bs[0].Events[2].Kind != protocol.KindStop ||
		bs[0].Events[0].At.After(bs[0].Events[2].At) {
		t.Fatal("queue must be sent oldest first")
	}
	s.waitIdle()
	if s.queueLen() != 0 {
		t.Fatal("queue not cleared")
	}
}

func TestBadBatchDropsQueue(t *testing.T) {
	f := newFake(t)
	s := newSandbox(t)
	s.join(f)
	f.setMode("400")
	s.hook("Stop", fixture("Stop", s.repo, nil))
	s.waitState("last_result", func(v any) bool { return strings.HasPrefix(v.(string), "rejected") })
	s.waitIdle()
	if s.queueLen() != 0 {
		t.Fatal("rejected events must be dropped")
	}
	f.setMode("ok")
	s.hook("Stop", fixture("Stop", s.repo, nil))
	if bs := f.waitBatches(t, 1); len(bs[0].Events) != 1 {
		t.Fatal("agent must keep sending after a 400")
	}
}

func TestTokenRejected(t *testing.T) {
	f := newFake(t)
	s := newSandbox(t)
	s.join(f)
	f.setMode("401")
	s.hook("Stop", fixture("Stop", s.repo, nil))
	s.waitState("token_rejected", func(v any) bool { return v == true })
	s.waitIdle()

	f.setMode("ok")
	s.hook("Stop", fixture("Stop", s.repo, nil))
	time.Sleep(400 * time.Millisecond)
	if f.count() != 0 || s.queueLen() != 0 {
		t.Fatal("must stop sending (and queueing) after 401 until re-join")
	}
	r := s.run("", s.env(), "status")
	if !strings.Contains(r.stdout, "rejected the token") {
		t.Fatalf("status:\n%s", r.stdout)
	}
	s.join(f)
	s.hook("Stop", fixture("Stop", s.repo, nil))
	f.waitBatches(t, 1)
}

func TestHookAlwaysExitsZeroSilently(t *testing.T) {
	f := newFake(t)
	s := newSandbox(t)

	// Not joined.
	s.hook("PreToolUse", fixture("PreToolUse", s.repo, nil))
	s.run("", s.env(), "hook") // no event name
	s.join(f)

	huge := `{"session_id":"x","cwd":"` + strings.ReplaceAll(s.repo, `\`, `\\`) + `","tool_response":"` + strings.Repeat("y", 3<<20) + `"}`
	inputs := map[string]string{
		"empty":     "",
		"garbage":   "\x00\x01not json at all",
		"array":     "[1,2,3]",
		"no-sess":   `{"cwd":"/tmp"}`,
		"huge":      huge,
		"bad-types": `{"session_id":{"a":1},"cwd":5}`,
	}
	for name, in := range inputs {
		r := s.run(in, s.env(), "hook", "PostToolUse")
		if r.code != 0 || r.stdout != "" || r.stderr != "" {
			t.Errorf("%s: %+v", name, r)
		}
	}
	for _, ev := range []string{"", "Bogus", "PreCompact", "Notification"} {
		r := s.run(fixture(ev, s.repo, nil), s.env(), "hook", ev)
		if r.code != 0 || r.stdout != "" || r.stderr != "" {
			t.Errorf("event %q: %+v", ev, r)
		}
	}
	// The huge input still yields an event (fields before the cap are read).
	s.waitIdle()
	got := f.count()
	if got == 0 {
		t.Error("huge stdin event was not sent")
	}

	// A hanging server never slows the hook (sending is detached)...
	f.setMode("hang")
	r := s.hook("PreToolUse", fixture("PreToolUse", s.repo, nil))
	if r.took > time.Second {
		t.Errorf("hook with hanging server took %v", r.took)
	}
	// ...and even inline sending is bounded.
	r = s.hook("PreToolUse", fixture("PreToolUse", s.repo, nil), "BRANCHWALL_NO_DETACH=1")
	if r.took > 3500*time.Millisecond {
		t.Errorf("inline hook took %v", r.took)
	}

	// Corrupt config: still silent.
	os.WriteFile(filepath.Join(s.cfgDir, "config.json"), []byte("{nope"), 0o600)
	s.hook("Stop", fixture("Stop", s.repo, nil))

	// Debug output goes to stderr only.
	r = s.run("garbage", s.env("BRANCHWALL_DEBUG=1"), "hook", "Stop")
	if r.code != 0 || r.stdout != "" {
		t.Errorf("debug: %+v", r)
	}
}

func TestJoinRefusesInvalidSettingsAndBadToken(t *testing.T) {
	f := newFake(t)
	s := newSandbox(t)
	os.WriteFile(s.settings, []byte(`{"theme": "dark",`), 0o644)
	r := s.run("", s.env(), "join", f.URL, "--token", f.token)
	if r.code == 0 || !strings.Contains(r.stderr, "not valid JSON") {
		t.Fatalf("%+v", r)
	}
	if b, _ := os.ReadFile(s.settings); string(b) != `{"theme": "dark",` {
		t.Fatal("broken settings were modified")
	}
	if _, err := os.Stat(filepath.Join(s.cfgDir, "config.json")); !os.IsNotExist(err) {
		t.Fatal("config written despite failure")
	}

	os.WriteFile(s.settings, []byte(`{}`), 0o644)
	r = s.run("", s.env(), "join", f.URL, "--token", "wrong")
	if r.code == 0 || !strings.Contains(r.stderr, "rejected this token") {
		t.Fatalf("%+v", r)
	}

	// Dry run prints a diff and writes nothing.
	alt := filepath.Join(s.root, "alt-settings.json")
	r = s.run("", s.env(), "join", f.URL, "--token", f.token, "--settings", alt, "--dry-run")
	if r.code != 0 || !strings.Contains(r.stdout, "+ ") || !strings.Contains(r.stdout, "hook SessionStart") {
		t.Fatalf("dry run: %+v", r)
	}
	if _, err := os.Stat(alt); !os.IsNotExist(err) {
		t.Fatal("dry run wrote settings")
	}
	if _, err := os.Stat(filepath.Join(s.cfgDir, "config.json")); !os.IsNotExist(err) {
		t.Fatal("dry run wrote config")
	}
}

// Codex and Copilot CLI: join detects them, their hooks report with the
// right agent, status lists each tool, and leave --tool removes one tool's
// hooks only.
func TestOtherToolsJoinHookLeave(t *testing.T) {
	f := newFake(t)
	s := newSandbox(t)
	codexHome := filepath.Join(s.home, ".codex")
	copilotHome := filepath.Join(s.home, ".copilot")
	os.MkdirAll(codexHome, 0o700)
	os.MkdirAll(filepath.Join(copilotHome, "hooks"), 0o700)
	codexHooks := filepath.Join(codexHome, "hooks.json")
	userCodex := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"notify-send done"}]}]}}`
	os.WriteFile(codexHooks, []byte(userCodex), 0o600)
	userCopilot := filepath.Join(copilotHome, "hooks", "hooks.json")
	os.WriteFile(userCopilot, []byte(`{"version":1,"hooks":{"agentStop":[{"type":"command","bash":"say done"}]}}`), 0o644)
	ourCopilot := filepath.Join(copilotHome, "hooks", "branchwall.json")

	// Detection: all three folders exist in the sandbox home.
	s.join(f)
	cb, _ := os.ReadFile(codexHooks)
	if !bytes.Contains(cb, []byte("notify-send done")) || !bytes.Contains(cb, []byte("hook --tool codex Stop")) {
		t.Fatalf("codex hooks.json:\n%s", cb)
	}
	if _, err := os.Stat(codexHooks + ".branchwall-bak"); err != nil {
		t.Fatal("no codex backup")
	}
	if b, _ := os.ReadFile(ourCopilot); !bytes.Contains(b, []byte("hook --tool copilot agentStop")) {
		t.Fatalf("copilot file:\n%s", b)
	}
	if b, _ := os.ReadFile(userCopilot); string(b) != `{"version":1,"hooks":{"agentStop":[{"type":"command","bash":"say done"}]}}` {
		t.Fatal("user's copilot file was touched")
	}
	r := s.run("", s.env(), "status")
	for _, want := range []string{"(Claude Code)", "(Codex)", "(GitHub Copilot CLI)"} {
		if !strings.Contains(r.stdout, want) || strings.Contains(r.stdout, "MISSING") {
			t.Fatalf("status:\n%s", r.stdout)
		}
	}

	// Codex: snake_case payload, PascalCase events.
	codexIn := `{"session_id":"019a-thread","turn_id":"t1","transcript_path":"/x/rollout.jsonl","cwd":"` + jsonPath(s.repo) +
		`","hook_event_name":"PermissionRequest","model":"gpt-5","tool_name":"shell","tool_input":{"command":"SECRET_COMMAND"}}`
	r = s.run(codexIn, s.env(), "hook", "--tool", "codex", "PermissionRequest")
	if r.code != 0 || r.stdout != "" || r.stderr != "" {
		t.Fatalf("codex hook: %+v", r)
	}
	bs := f.waitBatches(t, 1)
	e := bs[0].Events[0]
	if e.Agent != protocol.AgentCodex || e.Kind != protocol.KindPermission || e.Repo != "github.com/acme/storefront" {
		t.Fatalf("codex event %+v", e)
	}
	s.waitIdle()
	// Copilot: camelCase payload and events.
	copilotIn := `{"timestamp":1765370000000,"sessionId":"cop-1","cwd":"` + jsonPath(s.other) + `","toolName":"bash","toolArgs":"{\"command\":\"SECRET_COMMAND\"}"}`
	r = s.run(copilotIn, s.env(), "hook", "--tool", "copilot", "agentStop")
	if r.code != 0 || r.stdout != "" || r.stderr != "" {
		t.Fatalf("copilot hook: %+v", r)
	}
	bs = f.waitBatches(t, 2)
	e2 := bs[1].Events[0]
	if e2.Agent != protocol.AgentCopilot || e2.Kind != protocol.KindStop || e2.Folder != "" || e2.Branch != "" || e2.Session == e.Session {
		t.Fatalf("copilot event %+v", e2)
	}
	s.waitIdle()
	// Unknown tool or event: silent no-op.
	for _, args := range [][]string{{"hook", "--tool", "nope", "Stop"}, {"hook", "--tool", "codex", "Bogus"}, {"hook", "--tool"}} {
		r = s.run(codexIn, s.env(), args...)
		if r.code != 0 || r.stdout != "" || r.stderr != "" {
			t.Fatalf("%v: %+v", args, r)
		}
	}
	time.Sleep(200 * time.Millisecond)
	if f.count() != 2 {
		t.Fatalf("unexpected sends: %d", f.count())
	}
	f.mu.Lock()
	all := bytes.Join(f.bodies, []byte("\n"))
	f.mu.Unlock()
	for _, bad := range []string{"SECRET_COMMAND", "019a-thread", "cop-1", "rollout", "shell", "bash", s.repo, s.other} {
		if bytes.Contains(all, []byte(bad)) {
			t.Errorf("request body leaks %q", bad)
		}
	}

	// Re-join is idempotent for every file.
	before, _ := os.ReadFile(codexHooks)
	s.join(f)
	if after, _ := os.ReadFile(codexHooks); !bytes.Equal(before, after) {
		t.Fatal("re-join changed codex hooks")
	}

	// leave --tool codex: only Codex's hooks go; the join stays.
	r = s.run("", s.env(), "leave", "--tool", "codex")
	if r.code != 0 {
		t.Fatalf("leave codex: %+v", r)
	}
	var a, b bytes.Buffer
	cb, _ = os.ReadFile(codexHooks)
	json.Compact(&a, []byte(userCodex))
	json.Compact(&b, cb)
	if a.String() != b.String() {
		t.Fatalf("codex hooks after leave:\n%s", cb)
	}
	r = s.run("", s.env(), "status")
	if r.code != 0 || strings.Contains(r.stdout, "(Codex)") || !strings.Contains(r.stdout, "(GitHub Copilot CLI)") {
		t.Fatalf("status after leave codex:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "Codex: found (found ~/.codex), not hooked; to add it: branchwall-agent join "+f.URL+" --tool codex") {
		t.Fatalf("status does not list Codex as found but not hooked:\n%s", r.stdout)
	}
	// A plain re-join keeps the tools still hooked and does not bring
	// Codex back; it says how to add it.
	r = s.run("", s.env(), "join", f.URL, "--token", f.token)
	if cb, _ = os.ReadFile(codexHooks); r.code != 0 || bytes.Contains(cb, []byte("--tool codex")) {
		t.Fatalf("re-join added codex back: %+v\n%s", r, cb)
	}
	if !strings.Contains(r.stdout, "Codex: found (found ~/.codex) but not added") || !strings.Contains(r.stdout, "--tool codex") {
		t.Fatalf("re-join does not say how to add codex:\n%s", r.stdout)
	}
	// Explicitly asked for, it comes back.
	if r = s.run("", s.env(), "join", f.URL, "--tool", "codex"); r.code != 0 {
		t.Fatalf("join --tool codex: %+v", r)
	}
	if cb, _ = os.ReadFile(codexHooks); !bytes.Contains(cb, []byte("--tool codex")) {
		t.Fatal("join --tool codex did not reinstall codex")
	}

	// join --tool claude-code only touches Claude Code but keeps the others tracked.
	r = s.run("", s.env(), "join", f.URL, "--token", f.token, "--tool", "claude-code")
	if r.code != 0 || strings.Contains(r.stdout, "Codex:") {
		t.Fatalf("join --tool: %+v", r)
	}

	// Full leave: every tool's hooks go, our copilot file is deleted.
	s.waitIdle()
	r = s.run("", s.env(), "leave")
	if r.code != 0 {
		t.Fatalf("leave: %+v", r)
	}
	if cb, _ = os.ReadFile(codexHooks); bytes.Contains(cb, []byte("branchwall-agent")) {
		t.Fatalf("codex after leave:\n%s", cb)
	}
	if _, err := os.Stat(ourCopilot); !os.IsNotExist(err) {
		t.Fatal("copilot file not removed")
	}
	if _, err := os.Stat(userCopilot); err != nil {
		t.Fatal("user's copilot file removed")
	}
	if sb, _ := os.ReadFile(s.settings); bytes.Contains(sb, []byte("branchwall-agent")) {
		t.Fatal("claude hooks left")
	}
}

func TestJoinToolFlagOnly(t *testing.T) {
	f := newFake(t)
	s := newSandbox(t)
	codexHome := filepath.Join(s.root, "elsewhere-codex")
	env := s.env("CODEX_HOME=" + codexHome)
	r := s.run("", env, "join", f.URL, "--token", f.token, "--tool", "codex")
	if r.code != 0 {
		t.Fatalf("%+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(codexHome, "hooks.json")); !bytes.Contains(b, []byte("--tool codex")) {
		t.Fatalf("codex hooks not in CODEX_HOME:\n%s", b)
	}
	if sb, _ := os.ReadFile(s.settings); bytes.Contains(sb, []byte("branchwall-agent")) {
		t.Fatal("--tool codex touched Claude Code")
	}
	if r := s.run("", env, "join", f.URL, "--token", f.token, "--tool", "cursor-ish"); r.code != 2 || !strings.Contains(r.stderr, "unknown tool") {
		t.Fatalf("%+v", r)
	}
}

// join hooks only the tools it finds, says why for each, and lists the
// ones it skipped; a later join with --tool and no token adds one using
// the saved token, keeping the queue (issue #12).
func TestJoinSkipsMissingToolsAndAddsOneLater(t *testing.T) {
	f := newFake(t)
	s := newSandbox(t)
	noTools := s.env("PATH=" + t.TempDir()) // no codex or copilot command
	r := s.run("", noTools, "join", f.URL, "--token", f.token)
	if r.code != 0 {
		t.Fatalf("join: %+v", r)
	}
	for _, want := range []string{
		"Claude Code (CLAUDE_CONFIG_DIR is set): hooks installed",
		"Codex: skipped, not installed (no ~/.codex, no codex on PATH, CODEX_HOME not set)",
		"GitHub Copilot CLI: skipped, not installed",
		"--tool codex",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Fatalf("join output lacks %q:\n%s", want, r.stdout)
		}
	}
	for _, d := range []string{".codex", ".copilot"} {
		if _, err := os.Stat(filepath.Join(s.home, d)); err == nil {
			t.Fatalf("join created ~/%s for a tool that is not installed", d)
		}
	}

	// Something queued must survive adding a tool with the same token.
	queued := filepath.Join(s.cfgDir, "queue.jsonl")
	os.WriteFile(queued, []byte("{}\n"), 0o600)

	codexHome := filepath.Join(s.home, ".codex")
	os.MkdirAll(codexHome, 0o700)
	r = s.run("", noTools, "join", f.URL, "--tool", "codex")
	if r.code != 0 || !strings.Contains(r.stdout, "Codex (--tool): hooks installed") {
		t.Fatalf("join --tool codex without a token: %+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(codexHome, "hooks.json")); !bytes.Contains(b, []byte("--tool codex")) {
		t.Fatalf("codex hooks.json:\n%s", b)
	}
	if sb, _ := os.ReadFile(s.settings); !bytes.Contains(sb, []byte("branchwall-agent")) {
		t.Fatal("adding codex removed the Claude Code hooks")
	}
	if _, err := os.Stat(queued); err != nil {
		t.Fatal("adding a tool with the same token cleared the queue")
	}
	// Without a saved token for that server, a token is still needed.
	if r = s.run("", noTools, "join", "http://127.0.0.1:1", "--tool", "codex"); r.code != 2 || !strings.Contains(r.stderr, "a token is needed") {
		t.Fatalf("join to another server without a token: %+v", r)
	}
}

// The field report: a machine hooked into Claude Code only was updated with
// the installer, and the re-join added Copilot CLI hooks because an empty
// ~/.copilot (logs/ only) counted as Copilot. Now a bare folder does not
// count, and a re-join keeps exactly the tools already hooked.
func TestRejoinKeepsHookedTools(t *testing.T) {
	f := newFake(t)
	s := newSandbox(t)
	env := s.env("PATH=" + t.TempDir()) // no codex or copilot command
	copilotHome := filepath.Join(s.home, ".copilot")
	ourCopilot := filepath.Join(copilotHome, "hooks", "branchwall.json")
	os.MkdirAll(filepath.Join(copilotHome, "logs"), 0o700)
	os.WriteFile(filepath.Join(copilotHome, "logs", "a.log"), []byte("x"), 0o600)

	// First join: only Claude Code is installed; logs/ is not Copilot.
	r := s.run("", env, "join", f.URL, "--token", f.token)
	if r.code != 0 || !strings.Contains(r.stdout, "GitHub Copilot CLI: skipped, not installed") {
		t.Fatalf("first join: %+v", r)
	}
	if _, err := os.Stat(ourCopilot); err == nil {
		t.Fatal("first join hooked Copilot from a logs folder")
	}
	r = s.run("", env, "status")
	if !strings.Contains(r.stdout, "GitHub Copilot CLI: not found (no ~/.copilot/config.json") || !strings.Contains(r.stdout, "Claude Code: hooked") {
		t.Fatalf("status:\n%s", r.stdout)
	}

	// Copilot CLI gets installed later. A re-join (the installer again,
	// with the saved token) keeps Claude Code only and says how to add it.
	os.WriteFile(filepath.Join(copilotHome, "config.json"), []byte("{}"), 0o600)
	r = s.run("", env, "status")
	if !strings.Contains(r.stdout, "GitHub Copilot CLI: found (found ~/.copilot/config.json), not hooked; to add it: branchwall-agent join "+f.URL+" --tool copilot") {
		t.Fatalf("status:\n%s", r.stdout)
	}
	r = s.run("", env, "join", f.URL, "--dry-run")
	if r.code != 0 || !strings.Contains(r.stdout, "GitHub Copilot CLI: found (found ~/.copilot/config.json) but would not be added: this machine already reports from Claude Code") ||
		!strings.Contains(r.stdout, "Claude Code (hooked by an earlier join)") {
		t.Fatalf("dry run: %+v", r)
	}
	wantHint := "To add it: branchwall-agent join " + f.URL + " --tool copilot\n"
	r = s.run("", env, "join", f.URL)
	if r.code != 0 || !strings.Contains(r.stdout, "GitHub Copilot CLI: found (found ~/.copilot/config.json) but not added") || !strings.Contains(r.stdout, wantHint) {
		t.Fatalf("re-join: %+v", r)
	}
	if strings.Count(r.stdout, "GitHub Copilot CLI:") != 1 {
		t.Fatalf("want one line for Copilot:\n%s", r.stdout)
	}
	if _, err := os.Stat(ourCopilot); err == nil {
		t.Fatal("re-join added Copilot")
	}

	// Joining another server keeps the same tools too (the hooks do not
	// name a server).
	f2 := newFake(t)
	r = s.run("", env, "join", f2.URL, "--token", f2.token)
	if r.code != 0 || !strings.Contains(r.stdout, "but not added") || !strings.Contains(r.stdout, "join "+f2.URL+" --tool copilot") {
		t.Fatalf("join another server: %+v", r)
	}
	if _, err := os.Stat(ourCopilot); err == nil {
		t.Fatal("join to another server added Copilot")
	}

	// Explicit --tool wins: Copilot is added (join makes hooks/), Claude
	// Code keeps its hooks.
	r = s.run("", env, "join", f2.URL, "--tool", "copilot")
	if r.code != 0 || !strings.Contains(r.stdout, "GitHub Copilot CLI (--tool): hooks installed") {
		t.Fatalf("join --tool copilot: %+v", r)
	}
	if _, err := os.Stat(ourCopilot); err != nil {
		t.Fatal("no copilot hooks")
	}
	if sb, _ := os.ReadFile(s.settings); !bytes.Contains(sb, []byte("branchwall-agent")) {
		t.Fatal("Claude Code hooks gone")
	}
	// From now on a plain re-join keeps both, with no hint.
	r = s.run("", env, "join", f2.URL)
	if r.code != 0 || strings.Contains(r.stdout, "not added") || !strings.Contains(r.stdout, "GitHub Copilot CLI (hooked by an earlier join): hooks installed") {
		t.Fatalf("re-join with both: %+v", r)
	}

	// leave --tool copilot removes our file and the hooks/ folder join
	// made, and nothing of Copilot's own.
	r = s.run("", env, "leave", "--tool", "copilot")
	if r.code != 0 || !strings.Contains(r.stdout, "removed the empty folder") {
		t.Fatalf("leave --tool copilot: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(copilotHome, "hooks")); !os.IsNotExist(err) {
		t.Fatal("hooks/ folder left")
	}
	for _, keep := range []string{"config.json", "logs/a.log"} {
		if _, err := os.Stat(filepath.Join(copilotHome, keep)); err != nil {
			t.Fatalf("%s removed", keep)
		}
	}

	// A hooks/ folder that holds the user's own file is kept.
	r = s.run("", env, "join", f2.URL, "--tool", "copilot")
	if r.code != 0 {
		t.Fatalf("join --tool copilot again: %+v", r)
	}
	mine := filepath.Join(copilotHome, "hooks", "mine.json")
	os.WriteFile(mine, []byte(`{"version":1,"hooks":{}}`), 0o600)
	r = s.run("", env, "leave", "--tool", "copilot")
	if r.code != 0 || strings.Contains(r.stdout, "removed the empty folder") {
		t.Fatalf("leave with a user file: %+v", r)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Fatal("user's hook file removed")
	}
	os.Remove(mine)

	// leave, then join: a first join again, so every tool found is hooked.
	if r = s.run("", env, "leave"); r.code != 0 {
		t.Fatalf("leave: %+v", r)
	}
	r = s.run("", env, "join", f.URL, "--token", f.token)
	if r.code != 0 || strings.Contains(r.stdout, "not added") || !strings.Contains(r.stdout, "GitHub Copilot CLI (found ~/.copilot/config.json): hooks installed") {
		t.Fatalf("join after leave: %+v", r)
	}
}

func jsonPath(p string) string { return strings.ReplaceAll(p, `\`, `\\`) }

// Hooks are recognised by the binary's name, so join refuses a binary that
// is not named branchwall-agent*: leave could not find its hooks again.
func TestJoinRefusesRenamedBinary(t *testing.T) {
	s := newSandbox(t)
	f := newFake(t)
	b, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(s.root, "bwa")
	if runtime.GOOS == "windows" {
		other += ".exe"
	}
	if err := os.WriteFile(other, b, 0o755); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(s.settings)
	cmd := exec.Command(other, "join", f.URL, "--token", f.token)
	cmd.Env = s.env()
	out, err := cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 2 || !strings.Contains(string(out), "rename it") {
		t.Fatalf("want exit 2 with a rename hint, got %v: %s", err, out)
	}
	after, _ := os.ReadFile(s.settings)
	if !bytes.Equal(before, after) {
		t.Fatalf("settings changed:\n%s", after)
	}
}
