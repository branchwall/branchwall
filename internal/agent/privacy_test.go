package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// wireServer records every events request exactly as it arrived: the raw
// body and the agent header. accepts is what /api/v1/repos lists.
type wireServer struct {
	*httptest.Server
	mu      sync.Mutex
	accepts []string
	policy  []string // RepoList.CollectOff
	bodies  [][]byte
	headers []string
}

func newWireServer(t *testing.T, accepts []string) *wireServer {
	ws := &wireServer{accepts: accepts}
	ws.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws.mu.Lock()
		defer ws.mu.Unlock()
		switch r.URL.Path {
		case "/api/v1/whoami":
			ws.headers = append(ws.headers, r.Header.Get(protocol.AgentHeader))
			json.NewEncoder(w).Encode(protocol.WhoAmI{Person: "alex", Name: "Alex"})
		case "/api/v1/repos":
			ws.headers = append(ws.headers, r.Header.Get(protocol.AgentHeader))
			json.NewEncoder(w).Encode(protocol.RepoList{Repos: []string{"github.com/acme/storefront"}, ChatNames: true, Accepts: ws.accepts, CollectOff: ws.policy})
		case "/api/v1/events":
			b, _ := io.ReadAll(r.Body)
			ws.bodies = append(ws.bodies, b)
			ws.headers = append(ws.headers, r.Header.Get(protocol.AgentHeader))
			if _, err := protocol.DecodeBatch(b); err != nil {
				w.WriteHeader(400)
				return
			}
			w.WriteHeader(202)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(ws.Close)
	return ws
}

// events returns every event sent, as raw JSON objects (keys as on the wire).
func (ws *wireServer) events(t *testing.T) []map[string]any {
	t.Helper()
	ws.mu.Lock()
	defer ws.mu.Unlock()
	var out []map[string]any
	for _, b := range ws.bodies {
		var batch struct{ Events []map[string]any }
		if err := json.Unmarshal(b, &batch); err != nil {
			t.Fatal(err)
		}
		out = append(out, batch.Events...)
	}
	return out
}

// spyEnv is an Env that records what the agent looked at.
type spyEnv struct {
	Env
	mu       sync.Mutex
	envRead  []string
	gitWants []GitWant
	opened   int
}

func newSpyEnv(t *testing.T, home, origin string) *spyEnv {
	s := &spyEnv{}
	s.Env = Env{
		GOOS: "linux", Home: home,
		Getenv: func(k string) string {
			s.mu.Lock()
			s.envRead = append(s.envRead, k)
			s.mu.Unlock()
			if k == "SSH_CONNECTION" {
				return "1.2.3.4 5 6.7.8.9 22"
			}
			return os.Getenv(k) // BRANCHWALL_PRIVACY_OFF from t.Setenv
		},
		ReadGit: func(dir string, want GitWant) (GitInfo, bool) {
			s.mu.Lock()
			s.gitWants = append(s.gitWants, want)
			s.mu.Unlock()
			gi := GitInfo{Origin: origin}
			if want.Branch {
				gi.Branch = "feat/secret-branch"
				if want.Unpushed {
					gi.Unpushed = 3
				}
			}
			return gi, true
		},
		Now: func() time.Time { return time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC) },
		Open: func(name string) (*os.File, error) {
			s.mu.Lock()
			s.opened++
			s.mu.Unlock()
			return os.Open(name)
		},
		ReadDir: os.ReadDir,
	}
	return s
}

func (s *spyEnv) readEnv(k string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.envRead, k)
}

// privacyRig is a joined machine (config written directly) pointing at a
// wireServer, with a transcript whose title names the worker "Bret".
type privacyRig struct {
	t       *testing.T
	dir     string
	home    string
	tr      string
	srv     *wireServer
	session int
}

func newPrivacyRig(t *testing.T, accepts []string, edit func(*Config)) *privacyRig {
	cfgDir, _, home := isolate(t)
	t.Setenv(PrivacyEnv, "")
	srv := newWireServer(t, accepts)
	if err := ensureDir(cfgDir); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{
		Server: srv.URL, Token: "bw_test", Salt: strings.Repeat("ab", 32), Person: "alex",
		WorkerName: "Laptop", Repos: []string{"github.com/acme/storefront"}, ReposFetched: time.Now(),
		ChatNames: true, ServerAccepts: accepts,
	}
	if edit != nil {
		edit(cfg)
	}
	if err := SaveConfig(cfgDir, cfg); err != nil {
		t.Fatal(err)
	}
	tr := filepath.Join(home, "t.jsonl")
	writeTranscript(t, tr, titleLine("Secret codename [Bret]"))
	return &privacyRig{t: t, dir: cfgDir, home: home, tr: tr, srv: srv}
}

// hook fires one hook inline in a working folder whose origin is origin.
func (r *privacyRig) hook(event, origin string) *spyEnv {
	r.t.Helper()
	r.session++
	env := newSpyEnv(r.t, r.home, origin)
	in, _ := json.Marshal(map[string]string{
		"session_id": "s" + string(rune('0'+r.session)), "cwd": filepath.Join(r.home, "code", "side-project"),
		"transcript_path": r.tr, "hook_event_name": event, "agent_type": "Explore",
	})
	RunHook(event, bytes.NewReader(in), HookOptions{Inline: true, Env: &env.Env})
	return env
}

const (
	listedOrigin   = "git@github.com:acme/storefront.git"
	unlistedOrigin = "https://github.com/someone/side-project.git"
)

// TestPrivacyFieldsOnTheWire: for every field, the request body carries it
// when on, and neither carries it nor reads it when off.
func TestPrivacyFieldsOnTheWire(t *testing.T) {
	type check func(t *testing.T, ev map[string]any, env *spyEnv, on bool)
	cases := []struct {
		field  string
		event  string
		origin string
		check  check
	}{
		{FieldRemote, "PreToolUse", listedOrigin, func(t *testing.T, ev map[string]any, env *spyEnv, on bool) {
			if ev["remote"] != on {
				t.Errorf("remote = %v", ev["remote"])
			}
			if env.readEnv("SSH_CONNECTION") != on || (!on && env.readEnv("SSH_TTY")) {
				t.Errorf("SSH variables read = %v", env.envRead)
			}
		}},
		{FieldOS, "PreToolUse", listedOrigin, func(t *testing.T, ev map[string]any, env *spyEnv, on bool) {
			if _, has := ev["os"]; has != on {
				t.Errorf("os key present = %v (%v)", has, ev["os"])
			}
		}},
		{FieldBranch, "PreToolUse", listedOrigin, func(t *testing.T, ev map[string]any, env *spyEnv, on bool) {
			_, hasB := ev["branch"]
			_, hasU := ev["unpushed"]
			if hasB != on || hasU != on {
				t.Errorf("branch %v unpushed %v", ev["branch"], ev["unpushed"])
			}
			if w := env.gitWants[0]; w.Branch != on || w.Unpushed != on {
				t.Errorf("git read %+v", w)
			}
			if ev["repo"] != "github.com/acme/storefront" {
				t.Errorf("the repo must always be sent: %v", ev["repo"])
			}
		}},
		{FieldUnpushed, "PreToolUse", listedOrigin, func(t *testing.T, ev map[string]any, env *spyEnv, on bool) {
			if _, has := ev["unpushed"]; has != on {
				t.Errorf("unpushed %v", ev["unpushed"])
			}
			if ev["branch"] != "feat/secret-branch" {
				t.Errorf("branch must stay: %v", ev["branch"])
			}
			if w := env.gitWants[0]; !w.Branch || w.Unpushed != on {
				t.Errorf("git read %+v", w)
			}
		}},
		{FieldWorker, "PreToolUse", listedOrigin, func(t *testing.T, ev map[string]any, env *spyEnv, on bool) {
			want := any("Bret")
			if !on {
				want = nil
			}
			if ev["name"] != want {
				t.Errorf("name = %v", ev["name"])
			}
			if (env.opened > 0) != on {
				t.Errorf("transcript opened %d times", env.opened)
			}
		}},
		{FieldDetail, "UserPromptSubmit", listedOrigin, func(t *testing.T, ev map[string]any, env *spyEnv, on bool) {
			want := "prompt"
			if !on {
				want = "tool"
			}
			if ev["kind"] != want {
				t.Errorf("kind = %v", ev["kind"])
			}
		}},
		{FieldFolder, "PreToolUse", unlistedOrigin, func(t *testing.T, ev map[string]any, env *spyEnv, on bool) {
			_, hasF := ev["folder"]
			_, hasB := ev["branch"]
			if hasF != on || hasB != on {
				t.Errorf("folder %v branch %v", ev["folder"], ev["branch"])
			}
			if _, has := ev["repo"]; has {
				t.Errorf("unlisted repo sent: %v", ev["repo"])
			}
		}},
	}
	for _, c := range cases {
		for _, on := range []bool{true, false} {
			name := c.field + "/on"
			if !on {
				name = c.field + "/off"
			}
			t.Run(name, func(t *testing.T) {
				rig := newPrivacyRig(t, []string{protocol.AcceptNoOS}, func(cfg *Config) {
					cfg.ShareFolders = true // so "folder" starts on, like the rest
					if !on {
						if c.field == FieldFolder {
							cfg.ShareFolders = false
						} else {
							cfg.PrivacyOff = []string{c.field}
						}
					}
				})
				env := rig.hook(c.event, c.origin)
				evs := rig.srv.events(t)
				if len(evs) != 1 {
					t.Fatalf("sent %d events", len(evs))
				}
				c.check(t, evs[0], env, on)
				// Every other field is unaffected.
				if c.field != FieldOS {
					if evs[0]["os"] != "linux" {
						t.Errorf("os = %v", evs[0]["os"])
					}
				}
				if c.field != FieldRemote && evs[0]["remote"] != true {
					t.Errorf("remote = %v", evs[0]["remote"])
				}
				// The sent log, which `log` prints, holds the same reduced body.
				lines := readLines(filepath.Join(rig.dir, sentLogFile))
				var ent sentEntry
				if len(lines) == 1 {
					_ = json.Unmarshal(lines[0], &ent)
				}
				rig.srv.mu.Lock()
				body := rig.srv.bodies[0]
				rig.srv.mu.Unlock()
				if !bytes.Equal(ent.Body, body) {
					t.Errorf("sent log differs from the wire")
				}
			})
		}
	}
}

// TestPrivacyDetailDropsHelpers: with detail off, helper events are not
// sent at all, and permission is kept (the board's "needs you").
func TestPrivacyDetailDropsHelpers(t *testing.T) {
	rig := newPrivacyRig(t, nil, func(cfg *Config) { cfg.PrivacyOff = []string{FieldDetail} })
	rig.hook("SubagentStart", listedOrigin)
	rig.hook("SubagentStop", listedOrigin)
	rig.hook("PermissionRequest", listedOrigin)
	rig.hook("Stop", listedOrigin)
	evs := rig.srv.events(t)
	var kinds []string
	for _, e := range evs {
		kinds = append(kinds, e["kind"].(string))
	}
	if strings.Join(kinds, ",") != "permission,stop" {
		t.Fatalf("kinds %v", kinds)
	}
}

// TestPrivacyMinimal: every field off leaves only what the board needs.
func TestPrivacyMinimal(t *testing.T) {
	rig := newPrivacyRig(t, []string{protocol.AcceptNoOS}, nil)
	if code, out, errs := run("privacy", "minimal"); code != 0 || !strings.Contains(out, "off       os") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	rig.hook("UserPromptSubmit", listedOrigin)
	evs := rig.srv.events(t)
	if len(evs) != 1 {
		t.Fatalf("sent %d", len(evs))
	}
	var keys []string
	for k := range evs[0] {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if got := strings.Join(keys, ","); got != "agent,at,kind,remote,repo,session" {
		t.Fatalf("keys %s: %v", got, evs[0])
	}
	if evs[0]["remote"] != false || evs[0]["kind"] != "tool" {
		t.Fatalf("%v", evs[0])
	}
	// And the platform is not in the agent header.
	rig.srv.mu.Lock()
	h := rig.srv.headers[len(rig.srv.headers)-1]
	rig.srv.mu.Unlock()
	if h != Version {
		t.Fatalf("agent header %q", h)
	}
}

// TestPrivacyHeaderPlatform: the platform is in X-Branchwall-Agent unless
// os is off.
func TestPrivacyHeaderPlatform(t *testing.T) {
	rig := newPrivacyRig(t, []string{protocol.AcceptNoOS}, nil)
	rig.hook("Stop", listedOrigin)
	run("privacy", "off", "os")
	rig.hook("Stop", listedOrigin)
	rig.srv.mu.Lock()
	hs := append([]string(nil), rig.srv.headers...)
	rig.srv.mu.Unlock()
	if len(hs) < 2 || !strings.Contains(hs[0], "/") || hs[len(hs)-1] != Version {
		t.Fatalf("headers %q", hs)
	}
	if a, ok := protocol.ParseAgentHeader(hs[len(hs)-1]); !ok || a.Version != Version || a.OS != "" {
		t.Fatalf("a server cannot read %q: %+v %v", hs[len(hs)-1], a, ok)
	}
}

// TestPrivacyOSHeldForOldServers: with os off and a server that does not
// list no_os, the agent sends nothing (an old server would answer 400 and
// the batch would be lost), says so, and resumes once the server can.
func TestPrivacyOSHeldForOldServers(t *testing.T) {
	rig := newPrivacyRig(t, nil, nil)
	rig.hook("Stop", listedOrigin) // os on: sent as before
	code, out, _ := run("privacy", "off", "os")
	if code != 0 || !strings.Contains(out, "too old to accept events without the OS") {
		t.Fatalf("%d %q", code, out)
	}
	rig.hook("PreToolUse", listedOrigin)
	if n := len(rig.srv.events(t)); n != 1 {
		t.Fatalf("held events were sent: %d", n)
	}
	if QueueLen(rig.dir) != 0 {
		t.Fatal("held events were queued")
	}
	if _, out, _ := run("status"); !strings.Contains(out, "Held:") {
		t.Fatalf("status: %q", out)
	}
	// The server is updated: `privacy` asks it again and sending resumes.
	rig.srv.mu.Lock()
	rig.srv.accepts = []string{protocol.AcceptNoOS}
	rig.srv.mu.Unlock()
	if _, out, _ := run("privacy", "off", "os"); strings.Contains(out, "too old") {
		t.Fatalf("still held: %q", out)
	}
	rig.hook("PreToolUse", listedOrigin)
	evs := rig.srv.events(t)
	if len(evs) != 2 {
		t.Fatalf("sent %d", len(evs))
	}
	if _, has := evs[1]["os"]; has {
		t.Fatalf("os sent: %v", evs[1])
	}
}

// TestPrivacyAppliesToQueuedEvents: events queued before a field was
// turned off are sent without it.
func TestPrivacyAppliesToQueuedEvents(t *testing.T) {
	rig := newPrivacyRig(t, []string{protocol.AcceptNoOS}, nil)
	e := protocol.Event{Session: strings.Repeat("a", 64), Kind: protocol.KindSubagentStart, Repo: "github.com/acme/storefront",
		Branch: "feat/x", Unpushed: 2, OS: protocol.OSLinux, Remote: true, At: time.Now().UTC(), Name: "Bret"}
	if err := QueueAppend(rig.dir, e); err != nil {
		t.Fatal(err)
	}
	e.Kind = protocol.KindPrompt
	if err := QueueAppend(rig.dir, e); err != nil {
		t.Fatal(err)
	}
	run("privacy", "minimal")
	Flush(rig.dir)
	evs := rig.srv.events(t)
	if len(evs) != 1 {
		t.Fatalf("sent %d: %v", len(evs), evs) // the helper event is dropped
	}
	for _, k := range []string{"branch", "unpushed", "os", "name"} {
		if _, has := evs[0][k]; has {
			t.Errorf("%s sent: %v", k, evs[0])
		}
	}
	if evs[0]["remote"] != false || evs[0]["kind"] != "tool" {
		t.Errorf("%v", evs[0])
	}
	if QueueLen(rig.dir) != 0 {
		t.Error("queue not emptied")
	}
}

// TestPrivacyEnv: BRANCHWALL_PRIVACY_OFF replaces the saved list; "none"
// turns the saved fields back on but never folder names; unknown names
// are ignored and reported.
func TestPrivacyEnv(t *testing.T) {
	get := func(v string) func(string) string {
		return func(k string) string {
			if k == PrivacyEnv {
				return v
			}
			return ""
		}
	}
	saved := &Config{PrivacyOff: []string{FieldOS, FieldBranch}}
	cases := []struct {
		env, wantOff string
		fromEnv      bool
		unknown      string
	}{
		{"", "os,branch,folder", false, ""},
		{"remote, worker", "remote,worker,folder", true, ""},
		{"none", "folder", true, ""},
		{"minimal", "remote,os,branch,unpushed,worker,detail,folder", true, ""},
		{"os teleport", "os,folder", true, "teleport"},
	}
	for _, c := range cases {
		p := PrivacyFor(saved, get(c.env))
		if got := strings.Join(p.OffNames(), ","); got != c.wantOff || p.FromEnv != c.fromEnv || strings.Join(p.Unknown, ",") != c.unknown {
			t.Errorf("%q: off %s fromEnv %v unknown %v", c.env, got, p.FromEnv, p.Unknown)
		}
	}
	// With folders shared, the variable can turn folder names off, not on.
	shared := &Config{ShareFolders: true}
	if p := PrivacyFor(shared, get("none")); p.Off(FieldFolder) {
		t.Error("none turned folder off")
	}
	if p := PrivacyFor(shared, get("folder")); !p.Off(FieldFolder) || p.Why(FieldFolder) != PrivacyEnv {
		t.Error("env could not turn folder off")
	}
	if p := PrivacyFor(&Config{}, get("none")); !p.Off(FieldFolder) {
		t.Error("env turned folder names on")
	}
	// A newer agent's field in the saved list is ignored, not fatal.
	if p := PrivacyFor(&Config{PrivacyOff: []string{"os", "mood"}}, get("")); !p.Off(FieldOS) || strings.Join(p.Unknown, ",") != "mood" {
		t.Errorf("%+v", p)
	}
}

// TestPrivacyEnvAtHookTime: the variable in the hook's environment wins
// over the saved list.
func TestPrivacyEnvAtHookTime(t *testing.T) {
	rig := newPrivacyRig(t, []string{protocol.AcceptNoOS}, func(c *Config) { c.PrivacyOff = []string{FieldBranch} })
	t.Setenv(PrivacyEnv, "none")
	rig.hook("Stop", listedOrigin)
	t.Setenv(PrivacyEnv, "worker")
	rig.hook("Stop", listedOrigin)
	evs := rig.srv.events(t)
	if len(evs) != 2 || evs[0]["branch"] != "feat/secret-branch" || evs[0]["name"] != "Bret" {
		t.Fatalf("none: %v", evs)
	}
	if evs[1]["branch"] != "feat/secret-branch" || evs[1]["name"] != nil {
		t.Fatalf("worker: %v", evs[1])
	}
}

// TestPrivacyCLI: the command, its errors, its order on disk, the status
// line, and that the choice survives a re-join and `leave --tool`.
func TestPrivacyCLI(t *testing.T) {
	cfgDir, settings, _ := isolate(t)
	t.Setenv(PrivacyEnv, "")
	srv := newWireServer(t, []string{protocol.AcceptNoOS})
	if code, _, _ := run("privacy"); code != 1 {
		t.Fatal("privacy before join")
	}
	code, out, errs := run("join", srv.URL, "--token", "bw_test", "--settings", settings)
	if code != 0 || !strings.Contains(out, "To choose what this machine shares: branchwall-agent privacy") {
		t.Fatalf("join: %q %q", out, errs)
	}
	if _, out, _ := run("privacy"); !strings.Contains(out, "on        branch") || !strings.Contains(out, "off       folder") {
		t.Fatalf("privacy: %q", out)
	}
	if code, _, errs := run("privacy", "off", "teleport"); code != 2 || !strings.Contains(errs, "unknown field") {
		t.Fatalf("unknown: %d %q", code, errs)
	}
	if code, _, _ := run("privacy", "off"); code != 2 {
		t.Fatal("off with no field")
	}
	if code, _, _ := run("privacy", "sideways"); code != 2 {
		t.Fatal("bad verb")
	}
	if code, out, _ := run("privacy", "off", "worker,remote", "os"); code != 0 || !strings.Contains(out, "off       remote           you turned it off") {
		t.Fatalf("off: %q", out)
	}
	cfg, _ := LoadConfig(cfgDir)
	if strings.Join(cfg.PrivacyOff, ",") != "remote,os,worker" {
		t.Fatalf("saved %v", cfg.PrivacyOff)
	}
	if _, out, _ := run("status"); !strings.Contains(out, "Fields:     all but remote, os, worker (you)") {
		t.Fatalf("status: %q", out)
	}
	run("privacy", "on", "worker", "folder")
	cfg, _ = LoadConfig(cfgDir)
	if strings.Join(cfg.PrivacyOff, ",") != "remote,os" || !cfg.ShareFolders {
		t.Fatalf("after on: %+v", cfg)
	}
	// A re-join keeps the choice, and so does leave --tool.
	if code, out, _ := run("join", srv.URL, "--token", "bw_test", "--settings", settings); code != 0 || !strings.Contains(out, "Not sent from this machine: remote, os.") {
		t.Fatalf("rejoin: %q", out)
	}
	cfg, _ = LoadConfig(cfgDir)
	if strings.Join(cfg.PrivacyOff, ",") != "remote,os" || !cfg.ShareFolders || !slices.Contains(cfg.ServerAccepts, protocol.AcceptNoOS) {
		t.Fatalf("after rejoin: %+v", cfg)
	}
	// join's own requests already leave the platform out.
	srv.mu.Lock()
	last := srv.headers[len(srv.headers)-1]
	srv.mu.Unlock()
	if last != Version {
		t.Fatalf("join header %q", last)
	}
	// all: every field on but folder names, which stay as they were.
	run("privacy", "all")
	cfg, _ = LoadConfig(cfgDir)
	if len(cfg.PrivacyOff) != 0 || !cfg.ShareFolders {
		t.Fatalf("after all: %+v", cfg)
	}
	if _, out, _ := run("status"); !strings.Contains(out, "Fields:     every field") {
		t.Fatalf("status: %q", out)
	}
	// minimal: everything, folder names too.
	run("privacy", "minimal")
	cfg, _ = LoadConfig(cfgDir)
	if len(cfg.PrivacyOff) != 6 || cfg.ShareFolders {
		t.Fatalf("after minimal: %+v", cfg)
	}
	// Join flags replace the saved choice.
	if code, _, errs := run("join", srv.URL, "--token", "bw_test", "--settings", settings, "--privacy-off", "branch,teleport"); code != 2 || !strings.Contains(errs, "unknown privacy field") {
		t.Fatalf("bad flag: %d %q", code, errs)
	}
	if code, _, errs := run("join", srv.URL, "--token", "bw_test", "--settings", settings, "--privacy-off", "branch,detail"); code != 0 {
		t.Fatal(errs)
	}
	cfg, _ = LoadConfig(cfgDir)
	if strings.Join(cfg.PrivacyOff, ",") != "branch,detail" {
		t.Fatalf("--privacy-off: %v", cfg.PrivacyOff)
	}
	if code, _, _ := run("join", srv.URL, "--token", "bw_test", "--settings", settings, "--privacy", "minimal"); code != 0 {
		t.Fatal("--privacy minimal")
	}
	cfg, _ = LoadConfig(cfgDir)
	if len(cfg.PrivacyOff) != 6 {
		t.Fatalf("--privacy minimal: %v", cfg.PrivacyOff)
	}
	// An install script run with the variable set saves it.
	t.Setenv(PrivacyEnv, "os")
	if code, _, errs := run("join", srv.URL, "--token", "bw_test", "--settings", settings); code != 0 {
		t.Fatal(errs)
	}
	t.Setenv(PrivacyEnv, "")
	cfg, _ = LoadConfig(cfgDir)
	if strings.Join(cfg.PrivacyOff, ",") != "os" {
		t.Fatalf("env at join: %v", cfg.PrivacyOff)
	}
	if _, out, _ := run("help"); !strings.Contains(out, "branchwall-agent privacy [on <field>") || !strings.Contains(out, "--privacy-off <fields>") {
		t.Fatal("help")
	}
}

// TestPrivacyEventsOldServers: with any field but os turned off, the event
// uses only keys a v0.1.0 server decodes and keeps every key it requires,
// so an old server accepts it (checked by hand against a v0.1.0 build too;
// see changelog.d/agent-privacy-settings.md). With os off the "os" key is
// missing, which v0.1.0 rejects: that is why the agent holds events for
// servers that do not list no_os (TestPrivacyOSHeldForOldServers).
func TestPrivacyEventsOldServers(t *testing.T) {
	v010 := map[string]bool{"session": true, "kind": true, "repo": true, "folder": true, "branch": true, "agent": true,
		"os": true, "remote": true, "at": true, "name": true, "unpushed": true, "hidden": true}
	v010Kinds := map[string]bool{"session_start": true, "prompt": true, "tool": true, "permission": true, "stop": true,
		"subagent_start": true, "subagent_stop": true, "session_end": true}
	for _, f := range PrivacyFields {
		cfg := *testCfg
		cfg.WorkerName = "Laptop"
		cfg.ShareFolders = true
		if f.Name == FieldFolder {
			cfg.ShareFolders = false
		} else {
			cfg.PrivacyOff = []string{f.Name}
		}
		cfg.ServerAccepts = []string{protocol.AcceptNoOS}
		for _, origin := range []string{listedOrigin, unlistedOrigin} {
			e, ok := BuildEvent("UserPromptSubmit", &HookInput{SessionID: "s", Cwd: "/home/a/code/x"}, &cfg,
				testEnv("linux", "/home/a", GitInfo{Origin: origin, Branch: "fix/x", Unpushed: 2}, true, map[string]string{"SSH_TTY": "/dev/pts/1"}))
			if !ok {
				t.Fatalf("%s: dropped", f.Name)
			}
			b, _ := json.Marshal(protocol.EventBatch{V: 1, Events: []protocol.Event{e}})
			var raw struct{ Events []map[string]any }
			_ = json.Unmarshal(b, &raw)
			ev := raw.Events[0]
			for k := range ev {
				if !v010[k] {
					t.Errorf("%s: key %q unknown to v0.1.0 servers", f.Name, k)
				}
			}
			for _, k := range []string{"session", "kind", "os", "remote", "at"} {
				if _, has := ev[k]; !has && !(f.Name == FieldOS && k == "os") {
					t.Errorf("%s: required key %q missing", f.Name, k)
				}
			}
			if _, has := ev["os"]; f.Name == FieldOS && has {
				t.Errorf("os off but sent")
			}
			if !v010Kinds[ev["kind"].(string)] {
				t.Errorf("%s: kind %v", f.Name, ev["kind"])
			}
			if _, err := protocol.DecodeBatch(b); err != nil {
				t.Errorf("%s: current server rejects it: %v", f.Name, err)
			}
		}
	}
}

// TestPrivacyTeamPolicy: the server's policy arrives with the repo list,
// adds to what the person turned off, and neither the person, the
// environment variable nor folders share can turn its fields back on.
func TestPrivacyTeamPolicy(t *testing.T) {
	cfgDir, settings, _ := isolate(t)
	t.Setenv(PrivacyEnv, "")
	srv := newWireServer(t, []string{protocol.AcceptNoOS})
	srv.policy = []string{FieldBranch, FieldFolder, "teleport"} // a field from a newer server is ignored
	if code, _, errs := run("join", srv.URL, "--token", "bw_test", "--settings", settings); code != 0 {
		t.Fatal(errs)
	}
	cfg, _ := LoadConfig(cfgDir)
	if strings.Join(cfg.PolicyOff, ",") != "branch,folder,teleport" {
		t.Fatalf("policy %v", cfg.PolicyOff)
	}
	run("privacy", "off", "os")
	run("folders", "share")
	_, out, _ := run("privacy")
	if !strings.Contains(out, "off       branch           team policy") || !strings.Contains(out, "off       folder           team policy") ||
		!strings.Contains(out, "off       os               you turned it off") || strings.Contains(out, "teleport") {
		t.Fatalf("privacy: %q", out)
	}
	if _, out, _ := run("status"); !strings.Contains(out, "Fields:     all but os (you); branch, folder (team policy)") || strings.Contains(out, "Warning") ||
		!strings.Contains(out, "your team's policy keeps folder names off") || strings.Contains(out, "folder name and branch sent") {
		t.Fatalf("status: %q", out)
	}
	if _, out, _ := run("privacy", "on", "branch"); !strings.Contains(out, "Your team's policy keeps branch off") {
		t.Fatalf("on: %q", out)
	}
	t.Setenv(PrivacyEnv, "none")
	if p := PrivacyFor(cfg, nil); !p.Off(FieldBranch) || p.Why(FieldBranch) != whyPolicy || p.Off(FieldOS) {
		t.Fatalf("env: %v", p.OffNames())
	}
	t.Setenv(PrivacyEnv, "")

	// On the wire: no branch for a listed repo, no folder elsewhere.
	cfg, _ = LoadConfig(cfgDir)
	cfg.Repos = []string{"github.com/acme/storefront"}
	SaveConfig(cfgDir, cfg)
	rig := &privacyRig{t: t, dir: cfgDir, home: t.TempDir(), srv: srv}
	rig.tr = filepath.Join(rig.home, "t.jsonl")
	writeTranscript(t, rig.tr, titleLine("x [Bret]"))
	env := rig.hook("PreToolUse", listedOrigin)
	rig.hook("PreToolUse", unlistedOrigin)
	evs := srv.events(t)
	if len(evs) != 2 {
		t.Fatalf("sent %d", len(evs))
	}
	if _, has := evs[0]["branch"]; has || evs[0]["repo"] != "github.com/acme/storefront" || env.gitWants[0].Branch {
		t.Fatalf("listed: %v (git %+v)", evs[0], env.gitWants)
	}
	if _, has := evs[1]["folder"]; has {
		t.Fatalf("elsewhere: %v", evs[1])
	}
	// The policy is lifted: the person's own choice applies again.
	srv.mu.Lock()
	srv.policy = nil
	srv.mu.Unlock()
	refreshRepos(t.Context(), cfgDir, cfg)
	cfg, _ = LoadConfig(cfgDir)
	if p := PrivacyFor(cfg, nil); p.Off(FieldBranch) || !p.Off(FieldOS) || p.Off(FieldFolder) {
		t.Fatalf("after lifting: %v", p.OffNames())
	}
}
