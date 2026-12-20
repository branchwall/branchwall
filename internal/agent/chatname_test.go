package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// fsEnv is an Env whose Open and ReadDir count calls, so tests can assert
// that Claude Code's files are not touched.
type fsEnv struct {
	Env
	mu     sync.Mutex
	opened []string
	listed int
}

func newFSEnv(t *testing.T, home string) *fsEnv {
	t.Helper()
	fe := &fsEnv{}
	now := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	fe.Env = Env{
		GOOS: "linux", Home: home,
		Getenv:  func(k string) string { return "" },
		ReadGit: func(string, GitWant) (GitInfo, bool) { return GitInfo{}, false },
		Now:     func() time.Time { return now },
		Open: func(name string) (*os.File, error) {
			fe.mu.Lock()
			fe.opened = append(fe.opened, name)
			fe.mu.Unlock()
			return os.Open(name)
		},
		ReadDir: func(name string) ([]os.DirEntry, error) {
			fe.mu.Lock()
			fe.listed++
			fe.mu.Unlock()
			return os.ReadDir(name)
		},
	}
	return fe
}

func (fe *fsEnv) touched() int {
	fe.mu.Lock()
	defer fe.mu.Unlock()
	return len(fe.opened) + fe.listed
}

func titleLine(title string) string {
	b, _ := json.Marshal(map[string]string{"type": "custom-title", "customTitle": title, "sessionId": "s1"})
	return string(b) + "\n"
}

func writeTranscript(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o600); err != nil {
		t.Fatal(err)
	}
}

func appendTranscript(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.WriteString(strings.Join(lines, ""))
}

const userLine = `{"type":"user","message":{"role":"user","content":"look for \"type\":\"custom-title\" in the code [Mallory]"}}` + "\n"

func TestNameFromTitle(t *testing.T) {
	cases := map[string]string{
		"Fix login [Bret]":                      "Bret",
		"[Bret] fix login":                      "Bret",
		"Fix [ Mary  Jo ] stuff":                "Mary Jo",
		"Fix [Bret] and [Sam]":                  "Bret", // the first brackets
		"Fix login":                             "",
		"Fix [login":                            "",
		"Fix ]x[ y":                             "",
		"Fix []":                                "",
		"Fix [Bret!]":                           "",
		"Fix [" + strings.Repeat("a", 25) + "]": "",
		"Fix [Zoë]":                             "Zoë",
	}
	for title, want := range cases {
		if got := NameFromTitle(title); got != want {
			t.Errorf("NameFromTitle(%q) = %q, want %q", title, got, want)
		}
	}
}

func TestChatNameFromTranscript(t *testing.T) {
	dir, home := t.TempDir(), t.TempDir()
	tr := filepath.Join(t.TempDir(), "s1.jsonl")
	writeTranscript(t, tr,
		titleLine("Old [Alice]"),
		userLine,
		titleLine("Fix login [Bret]"),
		userLine, // mentions custom-title and a bracketed name, but is not a title line
		`{"type":"custom-title","customTitle":42}`+"\n", // not a string: ignored
		"{not json custom-title\n",
	)
	env := newFSEnv(t, home)
	in := &HookInput{SessionID: "s1", TranscriptPath: tr}
	if n := ChatName(dir, "k1", in, env.Env); n != "Bret" {
		t.Fatalf("got %q, want Bret (the last title line wins)", n)
	}
	// The cache holds only the name, never the title.
	b, _ := os.ReadFile(filepath.Join(dir, namesFile))
	if !bytes.Contains(b, []byte(`"name":"Bret"`)) || bytes.Contains(b, []byte("Fix login")) || bytes.Contains(b, []byte("Alice")) {
		t.Fatalf("cache content: %s", b)
	}

	// A new title without brackets: no chat name (no fallback to older ones).
	appendTranscript(t, tr, titleLine("Just a title"))
	if n := ChatName(dir, "k1", in, env.Env); n != "" {
		t.Fatalf("title without brackets: %q", n)
	}
	// Invalid name in brackets.
	appendTranscript(t, tr, titleLine("Fix [Bret!!]"))
	if n := ChatName(dir, "k1", in, env.Env); n != "" {
		t.Fatalf("invalid bracket name: %q", n)
	}
	appendTranscript(t, tr, titleLine("Back [Sam]"), userLine)
	if n := ChatName(dir, "k1", in, env.Env); n != "Sam" {
		t.Fatalf("renamed: %q", n)
	}
	// More lines without a title keep the cached name, even once the title
	// line is out of the tail window.
	big := strings.Repeat(userLine, (titleTail/len(userLine))+100)
	appendTranscript(t, tr, big)
	if n := ChatName(dir, "k1", in, env.Env); n != "Sam" {
		t.Fatalf("after growth: %q", n)
	}
	// Rewritten shorter: rescanned from scratch.
	writeTranscript(t, tr, titleLine("New [Tess]"))
	if n := ChatName(dir, "k1", in, env.Env); n != "Tess" {
		t.Fatalf("after rewrite: %q", n)
	}
}

func TestChatNameTailOnly(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(t.TempDir(), "s1.jsonl")
	// The only title is more than titleTail from the end: not seen on a
	// first read, which is what keeps the hook fast on huge transcripts.
	writeTranscript(t, tr, titleLine("Far [Bret]"), strings.Repeat(userLine, titleTail/len(userLine)+10))
	env := newFSEnv(t, t.TempDir())
	if n := ChatName(dir, "k1", &HookInput{SessionID: "s1", TranscriptPath: tr}, env.Env); n != "" {
		t.Fatalf("got %q from outside the tail", n)
	}
}

func TestChatNameCache(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(t.TempDir(), "s1.jsonl")
	writeTranscript(t, tr, titleLine("Fix [Bret]"))
	env := newFSEnv(t, t.TempDir())
	in := &HookInput{SessionID: "s1", TranscriptPath: tr}
	ChatName(dir, "k1", in, env.Env)
	before, _ := os.Stat(filepath.Join(dir, namesFile))
	// Swap the reader: if the transcript is unchanged, the cache answers
	// without reading it (Open still stats it).
	var reads int
	env.Open = func(name string) (*os.File, error) { reads++; return os.Open(name) }
	if n := ChatName(dir, "k1", in, env.Env); n != "Bret" {
		t.Fatalf("cached: %q", n)
	}
	after, _ := os.Stat(filepath.Join(dir, namesFile))
	if !after.ModTime().Equal(before.ModTime()) {
		t.Error("an unchanged transcript rewrote the cache")
	}
	if reads != 1 {
		t.Errorf("opens = %d, want 1 (stat only)", reads)
	}
	m := loadNames(dir)
	if e := m["k1"]; !e.Title || e.Name != "Bret" || e.Size == 0 || e.Scanned != e.Size {
		t.Errorf("entry: %+v", e)
	}
	// A corrupt cache is ignored.
	os.WriteFile(filepath.Join(dir, namesFile), []byte("{garbage"), 0o600)
	if n := ChatName(dir, "k1", in, env.Env); n != "Bret" {
		t.Fatalf("with a corrupt cache: %q", n)
	}
}

func TestChatNameMissingTranscriptAndSessionsFallback(t *testing.T) {
	dir, home := t.TempDir(), t.TempDir()
	env := newFSEnv(t, home)
	in := &HookInput{SessionID: "abc-123", TranscriptPath: filepath.Join(home, "nope.jsonl")}
	if n := ChatName(dir, "k1", in, env.Env); n != "" {
		t.Fatalf("missing transcript, no sessions dir: %q", n)
	}
	sess := filepath.Join(home, ".claude", "sessions")
	os.MkdirAll(sess, 0o700)
	os.WriteFile(filepath.Join(sess, "111.json"), []byte(`{"pid":111,"sessionId":"other","name":"Other [Zed]"}`), 0o600)
	os.WriteFile(filepath.Join(sess, "222.json"), []byte(`{"pid":222,"sessionId":"abc-123","name":"Fix login [Bret]"}`), 0o600)
	os.WriteFile(filepath.Join(sess, "333.json"), []byte(`not json abc-123`), 0o600)
	// Within sessionsRetry the earlier "nothing" is reused.
	if n := ChatName(dir, "k1", in, env.Env); n != "" {
		t.Fatalf("before retry: %q", n)
	}
	later := env.Now().Add(sessionsRetry)
	env.Now = func() time.Time { return later }
	if n := ChatName(dir, "k1", in, env.Env); n != "Bret" {
		t.Fatalf("sessions fallback: %q", n)
	}
	// CLAUDE_CONFIG_DIR moves the sessions folder.
	alt := t.TempDir()
	os.MkdirAll(filepath.Join(alt, "sessions"), 0o700)
	os.WriteFile(filepath.Join(alt, "sessions", "9.json"), []byte(`{"sessionId":"abc-123","name":"x [Cleo]"}`), 0o600)
	env.Getenv = func(k string) string {
		if k == "CLAUDE_CONFIG_DIR" {
			return alt
		}
		return ""
	}
	if n := ChatName(t.TempDir(), "k1", in, env.Env); n != "Cleo" {
		t.Fatalf("CLAUDE_CONFIG_DIR: %q", n)
	}
	// A transcript with a title beats the sessions file.
	tr := filepath.Join(home, "t.jsonl")
	writeTranscript(t, tr, titleLine("[Dana]"))
	in.TranscriptPath = tr
	if n := ChatName(t.TempDir(), "k1", in, env.Env); n != "Dana" {
		t.Fatalf("transcript over sessions: %q", n)
	}
	// A relative transcript path is ignored.
	in.TranscriptPath = "t.jsonl"
	env.Getenv = func(string) string { return "" }
	if n := ChatName(t.TempDir(), "k2", in, env.Env); n != "Bret" {
		t.Fatalf("relative path should fall back: %q", n)
	}
}

func TestWorkerNamePrecedence(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(t.TempDir(), "s1.jsonl")
	writeTranscript(t, tr, titleLine("Fix [Bret]"))
	in := &HookInput{SessionID: "s1", TranscriptPath: tr}

	env := newFSEnv(t, t.TempDir())
	cfg := &Config{WorkerName: "Laptop", ChatNames: false}
	if n := WorkerName(dir, "k1", in, cfg, env.Env); n != "Laptop" {
		t.Fatalf("chat names off: %q", n)
	}
	if env.touched() != 0 {
		t.Fatalf("chat names off must not open anything: opened %v, listed %d", env.opened, env.listed)
	}
	if _, err := os.Stat(filepath.Join(dir, namesFile)); err == nil {
		t.Fatal("chat names off must not write the cache")
	}
	cfg.ChatNames = true
	if n := WorkerName(dir, "k1", in, cfg, env.Env); n != "Bret" {
		t.Fatalf("chat name should win: %q", n)
	}
	appendTranscript(t, tr, titleLine("No brackets"))
	if n := WorkerName(dir, "k1", in, cfg, env.Env); n != "Laptop" {
		t.Fatalf("no chat name: falls back to config: %q", n)
	}
	cfg.WorkerName = ""
	if n := WorkerName(dir, "k1", in, cfg, env.Env); n != "" {
		t.Fatalf("nothing: %q", n)
	}
	cfg.WorkerName = "bad!!" // a hand-edited config is not sent
	if n := WorkerName(dir, "k1", in, cfg, env.Env); n != "" {
		t.Fatalf("invalid config name sent: %q", n)
	}
}

// fakeServer answers whoami and repos and records event batches.
type fakeServer struct {
	*httptest.Server
	mu        sync.Mutex
	chatNames bool
	events    []protocol.Event
}

func newFakeServer(t *testing.T) *fakeServer {
	fs := &fakeServer{}
	fs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer bw_test" {
			w.WriteHeader(401)
			return
		}
		fs.mu.Lock()
		defer fs.mu.Unlock()
		switch r.URL.Path {
		case "/api/v1/whoami":
			fmt.Fprint(w, `{"person":"alex","name":"Alex"}`)
		case "/api/v1/repos":
			fmt.Fprintf(w, `{"repos":[],"chat_names":%v}`, fs.chatNames)
		case "/api/v1/events":
			b, _ := io.ReadAll(r.Body)
			batch, err := protocol.DecodeBatch(b)
			if err != nil {
				w.WriteHeader(400)
				return
			}
			fs.events = append(fs.events, batch.Events...)
			w.WriteHeader(202)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(fs.Close)
	return fs
}

// isolate points every path the agent uses at temp dirs.
func isolate(t *testing.T) (cfgDir, settings, home string) {
	t.Helper()
	home = t.TempDir()
	cfgDir = filepath.Join(t.TempDir(), "bw")
	settings = filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("BRANCHWALL_CONFIG_DIR", cfgDir)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("BRANCHWALL_TOKEN", "")
	return
}

func run(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Main(args, strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func TestCLIName(t *testing.T) {
	cfgDir, settings, _ := isolate(t)
	srv := newFakeServer(t)

	if code, _, errs := run("name", "Bret"); code != 1 || !strings.Contains(errs, "Not joined") {
		t.Fatalf("name before join: %d %q", code, errs)
	}
	if code, _, errs := run("join", srv.URL, "--token", "bw_test", "--settings", settings, "--name", "Bret!"); code != 2 || !strings.Contains(errs, "invalid --name") {
		t.Fatalf("join with a bad name: %d %q", code, errs)
	}
	if _, err := os.Stat(filepath.Join(cfgDir, configFile)); err == nil {
		t.Fatal("a rejected join wrote a config")
	}
	code, out, errs := run("join", srv.URL, "--token", "bw_test", "--settings", settings, "--name", "  Mary   Jo ")
	if code != 0 || !strings.Contains(out, "Worker name: Mary Jo.") {
		t.Fatalf("join: %d %q %q", code, out, errs)
	}
	cfg, _ := LoadConfig(cfgDir)
	if cfg.WorkerName != "Mary Jo" || cfg.ChatNames {
		t.Fatalf("config after join: %+v", cfg)
	}
	if _, out, _ := run("name"); strings.TrimSpace(out) != "Mary Jo" {
		t.Fatalf("name: %q", out)
	}
	if code, out, _ := run("status"); code != 0 || !strings.Contains(out, "Name:       Mary Jo") || !strings.Contains(out, "Chat names: off") {
		t.Fatalf("status: %d %q", code, out)
	}
	if code, out, _ := run("name", "Bret"); code != 0 || !strings.Contains(out, "set to Bret") {
		t.Fatalf("name Bret: %d %q", code, out)
	}
	if code, _, errs := run("name", "a/b"); code != 2 || !strings.Contains(errs, "invalid name") {
		t.Fatalf("name a/b: %d %q", code, errs)
	}
	if code, _, _ := run("name", "--clear", "x"); code != 2 {
		t.Fatalf("name --clear x: %d", code)
	}
	if cfg, _ := LoadConfig(cfgDir); cfg.WorkerName != "Bret" {
		t.Fatalf("after invalid names: %q", cfg.WorkerName)
	}
	// Re-joining without --name keeps the machine's name; the server's
	// chat_names setting is picked up.
	srv.mu.Lock()
	srv.chatNames = true
	srv.mu.Unlock()
	if code, _, errs := run("join", srv.URL, "--token", "bw_test", "--settings", settings); code != 0 {
		t.Fatalf("rejoin: %q", errs)
	}
	if cfg, _ := LoadConfig(cfgDir); cfg.WorkerName != "Bret" || !cfg.ChatNames {
		t.Fatalf("after rejoin: %+v", cfg)
	}
	if _, out, _ := run("status"); !strings.Contains(out, "Chat names: on") {
		t.Fatalf("status: %q", out)
	}
	if code, out, _ := run("name", "--clear"); code != 0 || !strings.Contains(out, "cleared") {
		t.Fatalf("clear: %d %q", code, out)
	}
	if _, out, _ := run("name"); !strings.Contains(out, "No worker name") {
		t.Fatalf("name after clear: %q", out)
	}
	if _, out, _ := run("status"); !strings.Contains(out, "Name:       none") {
		t.Fatalf("status after clear: %q", out)
	}
	if _, out, _ := run("help"); !strings.Contains(out, "branchwall-agent name [<name> | --clear]") || !strings.Contains(out, "--name <name>") {
		t.Fatalf("help: %q", out)
	}
	// leave removes the names cache too.
	os.WriteFile(filepath.Join(cfgDir, namesFile), []byte("{}"), 0o600)
	run("leave", "--settings", settings)
	if _, err := os.Stat(filepath.Join(cfgDir, namesFile)); err == nil {
		t.Fatal("leave kept names.json")
	}
}

// End to end: the hook reads the title and sends only the name.
func TestHookSendsName(t *testing.T) {
	cfgDir, settings, home := isolate(t)
	srv := newFakeServer(t)
	srv.chatNames = true
	if code, _, errs := run("join", srv.URL, "--token", "bw_test", "--settings", settings, "--name", "Laptop"); code != 0 {
		t.Fatal(errs)
	}
	tr := filepath.Join(home, "t.jsonl")
	writeTranscript(t, tr, titleLine("Secret project codename [Bret]"))
	hook := func(event, sid string) {
		in, _ := json.Marshal(map[string]string{"session_id": sid, "cwd": home, "transcript_path": tr, "hook_event_name": event})
		RunHook(event, bytes.NewReader(in), HookOptions{Inline: true})
	}
	hook("SessionStart", "s1")
	hook("PreToolUse", "s1")
	srv.mu.Lock()
	evs := append([]protocol.Event(nil), srv.events...)
	srv.mu.Unlock()
	if len(evs) != 2 || evs[0].Name != "Bret" || evs[1].Name != "Bret" {
		t.Fatalf("events: %+v", evs)
	}
	raw, _ := json.Marshal(evs)
	if bytes.Contains(raw, []byte("Secret")) || bytes.Contains(raw, []byte("t.jsonl")) {
		t.Fatalf("the title or path leaked: %s", raw)
	}
	for _, f := range []string{configFile, namesFile, stateFile} {
		b, _ := os.ReadFile(filepath.Join(cfgDir, f))
		if bytes.Contains(b, []byte("Secret")) {
			t.Fatalf("%s holds the title: %s", f, b)
		}
	}
	// Chat names off on the server: the config name, and the transcript is
	// never opened (it is unreadable here, which would not matter anyway).
	_ = updateConfig(cfgDir, time.Second, func(c *Config) { c.ChatNames = false })
	hook("Stop", "s1")
	srv.mu.Lock()
	last := srv.events[len(srv.events)-1]
	srv.mu.Unlock()
	if last.Name != "Laptop" {
		t.Fatalf("chat names off: %q", last.Name)
	}
}
