package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

type fixture struct {
	t     *testing.T
	srv   *Server
	ts    *httptest.Server
	store *testStore
	clk   *clock
	token string
}

// tctx is the context tests use for direct Store calls.
var tctx = WithWorkspace(context.Background(), DefaultWorkspace)

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

var testStatic = fstest.MapFS{
	"tv/index.html":       {Data: []byte("<!doctype html><title>tv</title>")},
	"tv/app.js":           {Data: []byte("console.log(1)")},
	"tv/fonts/f.woff2":    {Data: []byte("wOF2")},
	"tv/secret.json":      {Data: []byte("{}")},
	"settings/index.html": {Data: []byte("<!doctype html><title>settings</title>")},
}

func newFixture(t *testing.T, mod func(*Config)) *fixture {
	t.Helper()
	return newFixtureWith(t, mod, nil)
}

// newFixtureWith is newFixture with a hook to change the Options too.
func newFixtureWith(t *testing.T, mod func(*Config), modOpts func(*Options)) *fixture {
	t.Helper()
	cfg := Config{AdminPassword: "hunter2"}
	if mod != nil {
		mod(&cfg)
	}
	var st *testStore
	if cfg.StateFile == "" {
		var err error
		if cfg.DataDir == "" {
			cfg.DataDir = t.TempDir()
		}
		st, err = openTestStore(cfg.DataDir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
	}
	clk := &clock{t: time.Now().UTC()}
	opts := Options{Config: cfg, Static: testStatic, Now: clk.Now, Logger: quietLog()}
	if st != nil { // a nil *testStore in the interface would not be nil
		opts.Store = st
	}
	if modOpts != nil {
		modOpts(&opts)
	}
	srv, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	srv.debounce = 20 * time.Millisecond
	srv.pollEvery = 20 * time.Millisecond
	srv.statusEvery = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	srv.Start(ctx)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { cancel(); ts.Close() })
	f := &fixture{t: t, srv: srv, ts: ts, store: st, clk: clk}
	if st != nil {
		if err := st.UpsertPerson(tctx, "alex", "Alex", "#4fb3ff", clk.Now()); err != nil {
			t.Fatal(err)
		}
		_, f.token, err = st.CreateToken(tctx, "alex", "test", clk.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetRepos(tctx, []RepoConfig{{ID: "github.com/acme/app", Nick: "Frontend"}}); err != nil {
			t.Fatal(err)
		}
		srv.settingsChanged()
	}
	return f
}

func (f *fixture) do(method, path, token, body string) (*http.Response, string) {
	f.t.Helper()
	req, _ := http.NewRequest(method, f.ts.URL+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

func batchJSON(evs ...string) string {
	return `{"v":1,"events":[` + strings.Join(evs, ",") + `]}`
}

func eventJSON(kind string, at time.Time, extra string) string {
	return fmt.Sprintf(`{"session":"%s","kind":"%s","os":"linux","remote":false,"at":"%s"%s}`,
		hashA, kind, at.Format(time.RFC3339Nano), extra)
}

func TestEventsValidation(t *testing.T) {
	f := newFixture(t, nil)
	now := f.clk.Now()
	good := eventJSON("tool", now, `,"repo":"github.com/acme/app","branch":"feat/x"`)

	cases := []struct {
		name, token, body string
		want              int
	}{
		{"ok", f.token, batchJSON(good), 202},
		{"no token", "", batchJSON(good), 401},
		{"bad token", "bw_nope", batchJSON(good), 401},
		{"not a bw token", "abc", batchJSON(good), 401},
		{"unknown field", f.token, batchJSON(eventJSON("tool", now, `,"prompt":"secret"`)), 400},
		{"unknown top field", f.token, `{"v":1,"x":1,"events":[` + good + `]}`, 400},
		{"unlisted repo", f.token, batchJSON(eventJSON("tool", now, `,"repo":"github.com/acme/other"`)), 202},
		{"repo and folder", f.token, batchJSON(eventJSON("tool", now, `,"repo":"github.com/acme/app","folder":"x"`)), 400},
		{"bad kind", f.token, batchJSON(eventJSON("hack", now, "")), 400},
		{"bad version", f.token, `{"v":2,"events":[` + good + `]}`, 400},
		{"empty", f.token, `{"v":1,"events":[]}`, 400},
		{"trailing", f.token, batchJSON(good) + `{}`, 400},
		{"not json", f.token, `hello`, 400},
		{"oversize", f.token, `{"v":1,"events":[` + strings.Repeat(good+",", 400) + good + `]}`, 413},
	}
	for _, c := range cases {
		resp, body := f.do("POST", "/api/v1/events", c.token, c.body)
		if resp.StatusCode != c.want {
			t.Errorf("%s: status %d, want %d (%s)", c.name, resp.StatusCode, c.want, body)
		}
		if c.want == 400 && (strings.Contains(body, "secret") || len(body) > 300) {
			t.Errorf("%s: error message echoes input or is long: %s", c.name, body)
		}
	}
	resp, body := f.do("POST", "/api/v1/events", f.token, batchJSON(good, good))
	if resp.StatusCode != 202 || strings.TrimSpace(body) != `{"accepted":2}` {
		t.Fatalf("accepted reply: %d %s", resp.StatusCode, body)
	}
}

// A repo that is not on the list becomes an odd job under its name, so an
// agent with an older list does not lose its queue.
func TestUnlistedRepoBecomesOddJob(t *testing.T) {
	f := newFixture(t, nil)
	resp, body := f.do("POST", "/api/v1/events", f.token,
		batchJSON(eventJSON("tool", f.clk.Now(), `,"repo":"github.com/acme/secret-thing","branch":"main"`)))
	if resp.StatusCode != 202 {
		t.Fatalf("status %d %s", resp.StatusCode, body)
	}
	st := getState(t, f)
	if len(st.OddJobs) != 1 || st.OddJobs[0].Folder != "secret-thing" || st.OddJobs[0].Repo != "" {
		t.Fatalf("oddjobs = %+v", st.OddJobs)
	}
	for _, r := range st.Repos {
		if len(r.Sessions) != 0 {
			t.Fatalf("session leaked into listed repo %s", r.ID)
		}
	}
}

type fakeSource struct {
	mu     sync.Mutex
	repos  []string
	trunks map[string]string
}

func (s *fakeSource) SetRepos(ids []string) { s.mu.Lock(); s.repos = ids; s.mu.Unlock() }
func (s *fakeSource) SetTrunks(m map[string]string) {
	s.mu.Lock()
	s.trunks = m
	s.mu.Unlock()
}
func (s *fakeSource) Snapshot(string) (protocol.RepoGit, bool)             { return protocol.RepoGit{}, false }
func (s *fakeSource) Subscribe(func(string, *protocol.TickerEvent)) func() { return func() {} }

func TestTrunkOverridesReachSource(t *testing.T) {
	st, err := openTestStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetRepos(tctx, []RepoConfig{{ID: "github.com/acme/app", Trunk: "trunk"}, {ID: "github.com/acme/lib"}}); err != nil {
		t.Fatal(err)
	}
	src := &fakeSource{}
	if _, err := New(Options{Config: Config{}, Store: st, Static: testStatic, Source: src, Logger: quietLog()}); err != nil {
		t.Fatal(err)
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if len(src.repos) != 2 || src.trunks["github.com/acme/app"] != "trunk" || len(src.trunks) != 1 {
		t.Fatalf("repos=%v trunks=%v", src.repos, src.trunks)
	}
}

func TestAgentReposAndWhoami(t *testing.T) {
	f := newFixture(t, nil)
	_, body := f.do("GET", "/api/v1/repos", f.token, "")
	if strings.TrimSpace(body) != `{"repos":["github.com/acme/app"],"chat_names":false,"agent_min":"0.1.0","accepts":["no_os"]}` {
		t.Fatalf("repos: %s", body)
	}
	_, body = f.do("GET", "/api/v1/whoami", f.token, "")
	if strings.TrimSpace(body) != `{"person":"alex","name":"Alex"}` {
		t.Fatalf("whoami: %s", body)
	}
	if resp, _ := f.do("GET", "/api/v1/whoami", "", ""); resp.StatusCode != 401 {
		t.Fatalf("whoami without token: %d", resp.StatusCode)
	}
	// last_seen recorded
	agents, _ := f.store.Agents(tctx)
	if len(agents) != 1 || agents[0].Person != "alex" {
		t.Fatalf("agents: %+v", agents)
	}
}

func TestRateLimit(t *testing.T) {
	f := newFixture(t, nil)
	got429 := false
	for i := 0; i < 150; i++ {
		resp, _ := f.do("GET", "/api/v1/repos", f.token, "")
		if resp.StatusCode == 429 {
			got429 = true
			break
		}
	}
	if !got429 {
		t.Fatal("no 429 after 150 requests at a frozen clock")
	}
}

func getState(t *testing.T, f *fixture) protocol.State {
	t.Helper()
	resp, body := f.do("GET", "/api/v1/state", "", "")
	if resp.StatusCode != 200 {
		t.Fatalf("state: %d %s", resp.StatusCode, body)
	}
	var st protocol.State
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestStateAssembly(t *testing.T) {
	f := newFixture(t, nil)
	now := f.clk.Now()
	odd := strings.Replace(eventJSON("prompt", now, `,"folder":"notes"`), hashA, hashB, 1)
	f.do("POST", "/api/v1/events", f.token, batchJSON(
		eventJSON("permission", now, `,"repo":"github.com/acme/app","branch":"feat/x"`), odd))

	st := getState(t, f)
	if st.V != 1 || st.People["alex"].Name != "Alex" || len(st.Repos) != 1 {
		t.Fatalf("state: %+v", st)
	}
	r := st.Repos[0]
	if r.Nick != "Frontend" || r.Name != "app" || r.Trunk != "main" || len(r.Sessions) != 1 {
		t.Fatalf("repo view: %+v", r)
	}
	if len(r.Branches) != 1 || r.Branches[0].Name != "feat/x" || r.Branches[0].Pushed || r.Branches[0].Base != "main" {
		t.Fatalf("agent branch: %+v", r.Branches)
	}
	if s := r.Sessions[0]; s.State != protocol.StateWaiting || s.ID != hashA[:12] {
		t.Fatalf("session: %+v", s)
	}
	if len(st.OddJobs) != 1 || st.OddJobs[0].Folder != "notes" {
		t.Fatalf("oddjobs: %+v", st.OddJobs)
	}
	if len(st.Events) != 1 || st.Events[0].Text != "Alex's session needs approval in Frontend" {
		t.Fatalf("ticker: %+v", st.Events)
	}
	if r.Commits == nil || r.Tags == nil {
		t.Fatal("commits/tags should be [] not null")
	}

	// Trunk override, and a repo removed from the list hides its sessions.
	f.store.SetRepos(tctx, []RepoConfig{{ID: "github.com/acme/app", Trunk: "master"}, {ID: "github.com/acme/b"}})
	f.srv.settingsChanged()
	st = getState(t, f)
	if st.Repos[0].Trunk != "master" || st.Repos[0].Nick != "app" || st.Repos[1].ID != "github.com/acme/b" {
		t.Fatalf("override/order: %+v", st.Repos)
	}
	f.store.SetRepos(tctx, nil)
	f.srv.settingsChanged()
	if st = getState(t, f); len(st.Repos) != 0 || len(st.OddJobs) != 1 {
		t.Fatalf("unlisted repo still shown: %+v", st)
	}
}

// An agent whose person turned fields off (branchwall-agent privacy)
// sends no os, no branch, no name, remote false, and basic kinds only. The
// server accepts it, says it can in the repo list, and the session shows on
// its repo's trunk with no OS.
func TestStateFieldsTurnedOff(t *testing.T) {
	f := newFixture(t, nil)
	_, body := f.do("GET", "/api/v1/repos", f.token, "")
	if !strings.Contains(body, `"accepts":["no_os"]`) {
		t.Fatalf("repos: %s", body)
	}
	ev := fmt.Sprintf(`{"session":"%s","kind":"tool","repo":"github.com/acme/app","remote":false,"at":"%s"}`, hashA, f.clk.Now().Format(time.RFC3339Nano))
	if resp, body := f.do("POST", "/api/v1/events", f.token, batchJSON(ev)); resp.StatusCode != 202 {
		t.Fatalf("events: %d %s", resp.StatusCode, body)
	}
	st := getState(t, f)
	var got []protocol.Session
	for _, r := range st.Repos {
		got = append(got, r.Sessions...)
	}
	if len(got) != 1 || got[0].OS != "" || got[0].Branch != "" || got[0].Name != "" || got[0].Remote || got[0].State != protocol.StateWorking {
		t.Fatalf("sessions: %+v", got)
	}
	// A bad OS is still refused.
	bad := fmt.Sprintf(`{"session":"%s","kind":"tool","os":"other","remote":false,"at":"%s"}`, hashA, f.clk.Now().Format(time.RFC3339Nano))
	if resp, _ := f.do("POST", "/api/v1/events", f.token, batchJSON(bad)); resp.StatusCode != 400 {
		t.Fatalf("os other: %d", resp.StatusCode)
	}
}

// An agent working outside the board's repos sends no repo, folder or
// branch: the server shows it as an odd job with no folder (the TV labels
// it "elsewhere") and its ticker line names no place.
func TestStateElsewhere(t *testing.T) {
	f := newFixture(t, nil)
	if resp, body := f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON("permission", f.clk.Now(), ""))); resp.StatusCode != 202 {
		t.Fatalf("events: %d %s", resp.StatusCode, body)
	}
	st := getState(t, f)
	if len(st.OddJobs) != 1 || st.OddJobs[0].Folder != "" || st.OddJobs[0].Branch != "" || st.OddJobs[0].State != protocol.StateWaiting {
		t.Fatalf("oddjobs: %+v", st.OddJobs)
	}
	if len(st.Repos[0].Sessions) != 0 {
		t.Fatalf("elsewhere session in a lane: %+v", st.Repos[0].Sessions)
	}
	if len(st.Events) != 1 || st.Events[0].Text != "Alex's session needs approval elsewhere" {
		t.Fatalf("ticker: %+v", st.Events)
	}
}

func TestSweepThroughServer(t *testing.T) {
	f := newFixture(t, nil)
	f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON("stop", f.clk.Now(), `,"folder":"notes"`)))
	f.clk.Add(31 * time.Minute)
	f.srv.sweep()
	st := getState(t, f)
	if st.OddJobs[0].State != protocol.StateAsleep || st.Events[0].Kind != "sleep" {
		t.Fatalf("asleep: %+v %+v", st.OddJobs, st.Events)
	}
	f.clk.Add(8 * time.Hour)
	f.srv.sweep()
	if st := getState(t, f); len(st.OddJobs) != 0 {
		t.Fatal("not removed after 8 h")
	}
}

// readEvents reads SSE "data:" payloads from r into ch.
func readEvents(r io.Reader, ch chan<- string) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	ping := false
	for sc.Scan() {
		switch d, ok := strings.CutPrefix(sc.Text(), "data: "); {
		case sc.Text() == "event: ping":
			ping = true
		case ok && !ping:
			ch <- d
		case sc.Text() == "":
			ping = false
		}
	}
	close(ch)
}

func openStream(t *testing.T, url string) (chan string, *http.Response) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("stream status %d", resp.StatusCode)
	}
	ch := make(chan string, 16)
	go readEvents(resp.Body, ch)
	return ch, resp
}

func next(t *testing.T, ch chan string) protocol.State {
	t.Helper()
	select {
	case d, ok := <-ch:
		if !ok {
			t.Fatal("stream closed")
		}
		var st protocol.State
		if err := json.Unmarshal([]byte(d), &st); err != nil {
			t.Fatal(err)
		}
		return st
	case <-time.After(5 * time.Second):
		t.Fatal("no stream event within 5 s")
	}
	panic("unreachable")
}

func TestStreamDeliversUpdate(t *testing.T) {
	f := newFixture(t, nil)
	ch, resp := openStream(t, f.ts.URL+"/api/v1/stream")
	if resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("headers: %v", resp.Header)
	}
	if st := next(t, ch); len(st.Repos[0].Sessions) != 0 {
		t.Fatal("initial state should have no sessions")
	}
	f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON("tool", f.clk.Now(), `,"repo":"github.com/acme/app"`)))
	deadline := time.After(5 * time.Second)
	for {
		st := next(t, ch)
		if len(st.Repos[0].Sessions) == 1 && st.Repos[0].Sessions[0].State == protocol.StateWorking {
			break
		}
		select {
		case <-deadline:
			t.Fatal("update never arrived")
		default:
		}
	}
	if n := f.srv.hub.count(); n != 1 {
		t.Fatalf("subscribers %d", n)
	}
	resp.Body.Close()
	for i := 0; i < 100 && f.srv.hub.count() != 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if f.srv.hub.count() != 0 {
		t.Fatal("subscriber not cleaned up after disconnect")
	}
}

func TestStreamPingAndCap(t *testing.T) {
	f := newFixture(t, nil)
	f.srv.pingEvery = 30 * time.Millisecond
	f.srv.maxStreams = 1
	resp, err := http.Get(f.ts.URL + "/api/v1/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if r2, _ := f.do("GET", "/api/v1/stream", "", ""); r2.StatusCode != 503 {
		t.Fatalf("second stream: %d, want 503", r2.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	ping := false
	for sc.Scan() {
		if sc.Text() == "event: ping" {
			ping = true
			continue
		}
		if ping {
			var d struct{ T time.Time }
			if err := json.Unmarshal([]byte(strings.TrimPrefix(sc.Text(), "data: ")), &d); err != nil || d.T.IsZero() {
				t.Fatalf("ping data %q: %v", sc.Text(), err)
			}
			return
		}
	}
	t.Fatal("no ping")
}

func TestStateFileMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	write := func(s string) {
		// Bump mtime explicitly: some filesystems have coarse timestamps.
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := time.Now().Add(time.Duration(len(s)) * time.Second)
		os.Chtimes(path, mt, mt)
	}
	write(`{"v":1,"display":{"style":"rail"},"people":{"a":{"name":"Ann","color":"#ffffff"}},"repos":[],"oddjobs":[],"events":[],"extra":"kept"}`)
	f := newFixture(t, func(c *Config) { c.StateFile = path })

	_, body := f.do("GET", "/api/v1/state", "", "")
	if !strings.Contains(body, `"Ann"`) || !strings.Contains(body, `"extra":"kept"`) {
		t.Fatalf("state-file body: %s", body)
	}
	if resp, _ := f.do("POST", "/api/v1/events", "bw_x", batchJSON(eventJSON("tool", time.Now(), ""))); resp.StatusCode != 503 {
		t.Fatalf("events in state-file mode: %d", resp.StatusCode)
	}
	if resp, _ := f.do("POST", "/github/webhook", "", "{}"); resp.StatusCode != 503 {
		t.Fatalf("webhook in state-file mode: %d", resp.StatusCode)
	}

	ch, _ := openStream(t, f.ts.URL+"/api/v1/stream")
	if st := next(t, ch); st.People["a"].Name != "Ann" {
		t.Fatalf("initial: %+v", st.People)
	}
	write(`{"v":1,"display":{"style":"pipes"},"people":{"a":{"name":"Bea","color":"#ffffff"}},"repos":[],"oddjobs":[],"events":[]}`)
	if st := next(t, ch); st.People["a"].Name != "Bea" {
		t.Fatalf("after reload: %+v", st.People)
	}
	// A broken file is rejected and the last good copy kept.
	write(`{"v":1,"people":`)
	time.Sleep(150 * time.Millisecond)
	if _, body := f.do("GET", "/api/v1/state", "", ""); !strings.Contains(body, `"Bea"`) {
		t.Fatalf("broken file replaced the good state: %s", body)
	}
	write(`{"v":1,"repos":"nope"}`) // valid JSON, not a State
	time.Sleep(150 * time.Millisecond)
	if _, body := f.do("GET", "/api/v1/state", "", ""); !strings.Contains(body, `"Bea"`) {
		t.Fatalf("non-State replaced the good state: %s", body)
	}
}

type adminClient struct {
	f *fixture
	c *http.Client
}

func newAdmin(f *fixture) *adminClient {
	jar, _ := cookiejar.New(nil)
	return &adminClient{f: f, c: &http.Client{Jar: jar}}
}

func (a *adminClient) do(method, path, body string, csrf bool) (int, string) {
	a.f.t.Helper()
	req, _ := http.NewRequest(method, a.f.ts.URL+"/admin/api/"+path, strings.NewReader(body))
	if csrf {
		req.Header.Set("X-Branchwall", "1")
	}
	resp, err := a.c.Do(req)
	if err != nil {
		a.f.t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, string(b)
}

func TestAdminFlow(t *testing.T) {
	f := newFixture(t, nil)
	a := newAdmin(f)

	if code, _ := a.do("GET", "me", "", false); code != 401 {
		t.Fatalf("me before login: %d", code)
	}
	if code, _ := a.do("POST", "login", `{"password":"wrong"}`, true); code != 401 {
		t.Fatalf("wrong password: %d", code)
	}
	if code, _ := a.do("POST", "login", `{"password":"hunter2"}`, false); code != 403 {
		t.Fatalf("login without CSRF header: %d", code)
	}
	if code, _ := a.do("POST", "login", `{"password":"hunter2"}`, true); code != 204 {
		t.Fatalf("login: %d", code)
	}
	if code, _ := a.do("GET", "me", "", false); code != 200 {
		t.Fatalf("me after login: %d", code)
	}

	// CSRF header required on writes.
	if code, _ := a.do("PUT", "people/sam", `{"name":"Sam","color":"#ff0000"}`, false); code != 403 {
		t.Fatalf("write without header: %d", code)
	}
	if code, body := a.do("PUT", "people/sam", `{"name":"Sam","color":"#FF0000"}`, true); code != 200 {
		t.Fatalf("put person: %d %s", code, body)
	}
	if code, _ := a.do("PUT", "people/Bad_Id", `{"name":"x","color":"#ff0000"}`, true); code != 400 {
		t.Fatalf("bad id: %d", code)
	}

	code, body := a.do("POST", "people/sam/tokens", `{"label":"laptop"}`, true)
	var tok struct{ ID, Token string }
	json.Unmarshal([]byte(body), &tok)
	if code != 200 || !strings.HasPrefix(tok.ID, "t_") || !strings.HasPrefix(tok.Token, "bw_") {
		t.Fatalf("create token: %d %s", code, body)
	}
	if r, b := f.do("GET", "/api/v1/whoami", tok.Token, ""); r.StatusCode != 200 || !strings.Contains(b, `"Sam"`) {
		t.Fatalf("new token: %d %s", r.StatusCode, b)
	}
	_, body = a.do("GET", "people", "", false)
	if !strings.Contains(body, tok.ID) || strings.Contains(body, tok.Token) || !strings.Contains(body, `"#ff0000"`) {
		t.Fatalf("people: %s", body)
	}

	if code, _ := a.do("DELETE", "tokens/"+tok.ID, "", true); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	if r, _ := f.do("GET", "/api/v1/whoami", tok.Token, ""); r.StatusCode != 401 {
		t.Fatalf("revoked token: %d", r.StatusCode)
	}

	// Repos: PUT replaces, then agents see the list.
	if code, body := a.do("PUT", "repos", `[{"id":"github.com/acme/b","nick":"B","trunk":""},{"id":"GitHub.com/acme/c","nick":"","trunk":"develop"}]`, true); code != 200 {
		t.Fatalf("put repos: %d %s", code, body)
	}
	if _, body := f.do("GET", "/api/v1/repos", f.token, ""); strings.TrimSpace(body) != `{"repos":["github.com/acme/b","github.com/acme/c"],"chat_names":false,"agent_min":"0.1.0","accepts":["no_os"]}` {
		t.Fatalf("agent repo list: %s", body)
	}
	if code, _ := a.do("PUT", "repos", `[{"id":"not a repo"}]`, true); code != 400 {
		t.Fatalf("bad repo: %d", code)
	}
	if code, _ := a.do("PUT", "repos", `[{"id":"github.com/a/b","extra":1}]`, true); code != 400 {
		t.Fatalf("unknown field: %d", code)
	}

	// Display.
	if code, _ := a.do("PUT", "display", `{"style":"rail","oddjobs":false,"nicks":true,"timezone":"Europe/London","dim_from":"18:00","dim_until":"08:00"}`, true); code != 200 {
		t.Fatalf("put display: %d", code)
	}
	if code, _ := a.do("PUT", "display", `{"style":"neon"}`, true); code != 400 {
		t.Fatalf("bad display: %d", code)
	}
	if st := getState(t, f); st.Display.Style != "rail" || st.Display.Timezone != "Europe/London" {
		t.Fatalf("display not in state: %+v", st.Display)
	}

	// Status.
	_, body = a.do("GET", "status", "", false)
	if !strings.Contains(body, `"github":"off"`) || !strings.Contains(body, `"sessions":0`) {
		t.Fatalf("status: %s", body)
	}

	// Deleting a person revokes their tokens.
	if code, _ := a.do("DELETE", "people/alex", "", true); code != 204 {
		t.Fatalf("delete person: %d", code)
	}
	if r, _ := f.do("GET", "/api/v1/whoami", f.token, ""); r.StatusCode != 401 {
		t.Fatalf("token of deleted person: %d", r.StatusCode)
	}

	if code, _ := a.do("POST", "logout", "", true); code != 204 {
		t.Fatalf("logout: %d", code)
	}
	if code, _ := a.do("GET", "me", "", false); code != 401 {
		t.Fatalf("me after logout: %d", code)
	}
}

func TestAdminLoginRateLimit(t *testing.T) {
	f := newFixture(t, nil)
	a := newAdmin(f)
	for i := 0; i < 5; i++ {
		a.do("POST", "login", `{"password":"nope"}`, true)
	}
	if code, _ := a.do("POST", "login", `{"password":"hunter2"}`, true); code != 429 {
		t.Fatalf("6th attempt in a minute: %d", code)
	}
	f.clk.Add(time.Minute)
	if code, _ := a.do("POST", "login", `{"password":"hunter2"}`, true); code != 204 {
		t.Fatalf("after a minute: %d", code)
	}
}

func TestAdminSessionExpiryAndNoPassword(t *testing.T) {
	f := newFixture(t, nil)
	a := newAdmin(f)
	a.do("POST", "login", `{"password":"hunter2"}`, true)
	f.clk.Add(12*time.Hour + time.Second)
	if code, _ := a.do("GET", "me", "", false); code != 401 {
		t.Fatalf("expired session: %d", code)
	}

	g := newFixture(t, func(c *Config) { c.AdminPassword = "" })
	code, body := newAdmin(g).do("POST", "login", `{"password":""}`, true)
	if code != 503 || !strings.Contains(body, "BRANCHWALL_ADMIN_PASSWORD") {
		t.Fatalf("no password: %d %s", code, body)
	}
}

func TestTVKeyAndStatic(t *testing.T) {
	f := newFixture(t, func(c *Config) { c.TVKey = "s3cret" })
	if r, _ := f.do("GET", "/api/v1/state", "", ""); r.StatusCode != 401 {
		t.Fatalf("state without key: %d", r.StatusCode)
	}
	if r, _ := f.do("GET", "/api/v1/state?key=wrong", "", ""); r.StatusCode != 401 {
		t.Fatalf("wrong key: %d", r.StatusCode)
	}
	if r, _ := f.do("GET", "/tv/", "", ""); r.StatusCode != 401 {
		t.Fatalf("tv without key: %d", r.StatusCode)
	}
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	resp, err := c.Get(f.ts.URL + "/?key=s3cret") // redirect keeps the key
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(b), "<title>tv</title>") {
		t.Fatalf("tv with key: %d %s", resp.StatusCode, b)
	}
	if resp.Header.Get("Cache-Control") != "no-cache" || resp.Header.Get("ETag") == "" {
		t.Fatalf("cache headers: %v", resp.Header)
	}
	// The cookie now carries the key for the page's own requests.
	resp, _ = c.Get(f.ts.URL + "/api/v1/state")
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("state with cookie: %d", resp.StatusCode)
	}
	// A signed-in settings page can get the TV cookie for its previews.
	a := newAdmin(f)
	tv := func() int {
		resp, err := a.c.Get(f.ts.URL + "/tv/")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code, _ := a.do("POST", "tv-pass", "", true); code != 401 {
		t.Fatalf("tv-pass before sign-in: %d", code)
	}
	if code, _ := a.do("POST", "login", `{"password":"hunter2"}`, true); code != 204 {
		t.Fatalf("login: %d", code)
	}
	if code := tv(); code != 401 {
		t.Fatalf("tv with only the session: %d", code)
	}
	if code, _ := a.do("POST", "tv-pass", "", false); code != 403 {
		t.Fatalf("tv-pass without CSRF header: %d", code)
	}
	if code, _ := a.do("POST", "tv-pass", "", true); code != 204 {
		t.Fatalf("tv-pass: %d", code)
	}
	if code := tv(); code != 200 {
		t.Fatalf("tv after tv-pass: %d", code)
	}
	// Settings page is not behind the TV key.
	if r, body := f.do("GET", "/settings/", "", ""); r.StatusCode != 200 || !strings.Contains(body, "settings") {
		t.Fatalf("settings: %d", r.StatusCode)
	}
	if r, body := f.do("GET", "/healthz", "", ""); r.StatusCode != 200 || body != "ok" {
		t.Fatalf("healthz: %d %q", r.StatusCode, body)
	}
}

func TestParseConfig(t *testing.T) {
	env := map[string]string{"BRANCHWALL_LISTEN": ":9000", "BRANCHWALL_TV_KEY": "k"}
	c, err := ParseConfig([]string{"--data", "/tmp/x"}, func(k string) string { return env[k] }, io.Discard)
	if err != nil || c.Listen != ":9000" || c.DataDir != "/tmp/x" || c.TVKey != "k" {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := ParseConfig([]string{"--tls-cert", "a"}, func(string) string { return "" }, io.Discard); err == nil {
		t.Fatal("cert without key accepted")
	}
	if _, err := ParseConfig([]string{"--github-app-id", "12"}, func(string) string { return "" }, io.Discard); err == nil {
		t.Fatal("app id without key accepted")
	}
}

func TestSessionAgentDefaultsToClaudeCode(t *testing.T) {
	f := newFixture(t, nil)
	resp, body := f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON("tool", f.clk.Now(), `,"repo":"github.com/acme/app"`)))
	if resp.StatusCode != 202 {
		t.Fatalf("status %d %s", resp.StatusCode, body)
	}
	st := getState(t, f)
	if got := st.Repos[0].Sessions[0].Agent; got != protocol.AgentClaudeCode {
		t.Fatalf("agent = %q", got)
	}
	resp, _ = f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON("tool", f.clk.Now(), `,"agent":"skynet"`)))
	if resp.StatusCode != 400 {
		t.Fatalf("unknown agent: status %d, want 400", resp.StatusCode)
	}
	if w := st.Display.Workers[protocol.AgentClaudeCode]; w != "peg" {
		t.Fatalf("default worker = %q", w)
	}
}

func TestValidateDisplayWorkers(t *testing.T) {
	base := DefaultDisplay()
	cases := []struct {
		w  map[protocol.Agent]string
		ok bool
	}{
		{map[protocol.Agent]string{"claude-code": "digby", "codex": "peg"}, true},
		{map[protocol.Agent]string{"claude-code": "retired"}, false}, // not built in any more: a pack with that id only
		{nil, true},
		{map[protocol.Agent]string{"skynet": "peg"}, false},
		{map[protocol.Agent]string{"claude-code": "mickey"}, false},
	}
	for _, c := range cases {
		d := base
		d.Workers = c.w
		if err := validateDisplay(d, nil); (err == nil) != c.ok {
			t.Errorf("workers %v: err = %v, want ok=%v", c.w, err, c.ok)
		}
	}
}

func TestValidateDisplayLayout(t *testing.T) {
	for _, c := range []struct {
		layout string
		ok     bool
	}{{"", true}, {"pages", true}, {"scroll", true}, {"Scroll", false}, {"grid", false}} {
		d := DefaultDisplay()
		d.Layout = c.layout
		d.ShowCursor = true
		if err := validateDisplay(d, nil); (err == nil) != c.ok {
			t.Errorf("layout %q: err = %v, want ok=%v", c.layout, err, c.ok)
		}
	}
}

func TestValidateDisplayCobweb(t *testing.T) {
	for _, c := range []struct {
		h  int
		ok bool
	}{{0, true}, {-1, true}, {72, true}, {2160, true}, {-2, false}, {2161, false}} {
		d := DefaultDisplay()
		d.CobwebHours = c.h
		if err := validateDisplay(d, nil); (err == nil) != c.ok {
			t.Errorf("cobweb_hours %d: err = %v, want ok=%v", c.h, err, c.ok)
		}
	}
}

func TestValidateDisplayLayoutText(t *testing.T) {
	ok := func(f func(*protocol.Display)) error { d := DefaultDisplay(); f(&d); return validateDisplay(d, nil) }
	for _, f := range []func(*protocol.Display){
		func(d *protocol.Display) { d.BranchLabel = "end" },
		func(d *protocol.Display) { d.IdleText = "time" },
		func(d *protocol.Display) { d.IdleText = "none" },
		func(d *protocol.Display) { d.AheadText = "ahead" },
		func(d *protocol.Display) { d.AheadText = "count" },
		func(d *protocol.Display) { d.AheadText = "none" },
		func(d *protocol.Display) { d.HistoryDays = 365 },
		func(d *protocol.Display) { d.MergeAnim = "confetti" },
		func(d *protocol.Display) { d.MergeAnim = "none" },
		func(d *protocol.Display) { d.DeleteAnim = "fade" },
		func(d *protocol.Display) { d.DeleteAnim = "none" },
		func(d *protocol.Display) { d.RowGap = 4 },
		func(d *protocol.Display) { d.BranchGap = 8 },
	} {
		if err := ok(f); err != nil {
			t.Errorf("want ok: %v", err)
		}
	}
	for i, f := range []func(*protocol.Display){
		func(d *protocol.Display) { d.BranchLabel = "start" },
		func(d *protocol.Display) { d.IdleText = "full" },
		func(d *protocol.Display) { d.AheadText = "short" },
		func(d *protocol.Display) { d.HistoryDays = -1 },
		func(d *protocol.Display) { d.HistoryDays = 366 },
		func(d *protocol.Display) { d.MergeAnim = "train" },
		func(d *protocol.Display) { d.DeleteAnim = "explode" },
		func(d *protocol.Display) { d.RowGap = 5 },
		func(d *protocol.Display) { d.RowGap = -1 },
		func(d *protocol.Display) { d.BranchGap = 9 },
	} {
		if err := ok(f); err == nil {
			t.Errorf("bad value %d: want an error", i)
		}
	}
}

func TestValidateDisplaySleepAt(t *testing.T) {
	for _, c := range []struct {
		v  string
		ok bool
	}{{"", true}, {"home", true}, {"branch", false}, {"Home", false}} {
		d := DefaultDisplay()
		d.SleepAt = c.v
		if err := validateDisplay(d, nil); (err == nil) != c.ok {
			t.Errorf("sleep_at %q: err = %v, want ok=%v", c.v, err, c.ok)
		}
	}
}

func TestValidateDisplaySnow(t *testing.T) {
	for _, c := range []struct {
		snow string
		ok   bool
	}{{"", true}, {"on", true}, {"off", true}, {"On", false}, {"rain", false}} {
		d := DefaultDisplay()
		d.Snow = c.snow
		if err := validateDisplay(d, nil); (err == nil) != c.ok {
			t.Errorf("snow %q: err = %v, want ok=%v", c.snow, err, c.ok)
		}
	}
}

func TestValidateDisplayZoom(t *testing.T) {
	for _, c := range []struct {
		zoom float64
		ok   bool
	}{{0, true}, {1, true}, {8, true}, {0.25, true}, {0.5, true}, {1.25, true}, {1.75, true}, {-1, false}, {9, false}, {0.1, false}, {1.73, false}, {-0.25, false}} {
		d := DefaultDisplay()
		d.Zoom = c.zoom
		if err := validateDisplay(d, nil); (err == nil) != c.ok {
			t.Errorf("zoom %g: err = %v, want ok=%v", c.zoom, err, c.ok)
		}
	}
}

// The public listener (--public-listen) must serve the agent API and the
// webhook, and nothing that shows names or settings.
func TestPublicHandlerServesOnlyAgentRoutes(t *testing.T) {
	f := newFixture(t, nil)
	pub := httptest.NewServer(f.srv.PublicHandler())
	defer pub.Close()
	call := func(method, path, token, body string) int {
		req, _ := http.NewRequest(method, pub.URL+path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	ok := []struct {
		method, path, token, body string
		want                      int
	}{
		{"GET", "/healthz", "", "", 200},
		{"GET", "/api/v1/whoami", f.token, "", 200},
		{"GET", "/api/v1/repos", f.token, "", 200},
		{"POST", "/api/v1/events", f.token, batchJSON(eventJSON("tool", f.clk.Now(), "")), 202},
		{"GET", "/api/v1/whoami", "", "", 401},
		{"POST", "/github/webhook", "", "{}", 404}, // reachable; 404 only because no GitHub source in this test
	}
	for _, c := range ok {
		if got := call(c.method, c.path, c.token, c.body); got != c.want {
			t.Errorf("%s %s: %d, want %d", c.method, c.path, got, c.want)
		}
	}
	for _, path := range []string{"/", "/tv/", "/tv/index.html", "/tv/common.js", "/settings/", "/api/v1/state", "/api/v1/stream", "/admin/api/me"} {
		if got := call("GET", path, f.token, ""); got != 404 && got != 405 {
			t.Errorf("GET %s on the public listener: %d, want 404", path, got)
		}
	}
	if got := call("POST", "/admin/api/login", "", `{"password":"hunter2"}`); got != 404 && got != 405 {
		t.Errorf("admin login on the public listener: %d, want 404", got)
	}
}

// A session's worker: token override, then person, then display, then the
// agent's default.
func TestWorkerResolution(t *testing.T) {
	f := newFixture(t, nil)
	a := newAdmin(f)
	if code, _ := a.do("POST", "login", `{"password":"hunter2"}`, true); code != 204 {
		t.Fatalf("login: %d", code)
	}
	worker := func() string {
		t.Helper()
		st := getState(t, f)
		return st.Repos[0].Sessions[0].Worker
	}
	resp, body := f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON("tool", f.clk.Now(), `,"repo":"github.com/acme/app"`)))
	if resp.StatusCode != 202 {
		t.Fatalf("events: %d %s", resp.StatusCode, body)
	}
	if w := worker(); w != "peg" {
		t.Fatalf("default for claude-code = %q, want peg", w)
	}
	if code, b := a.do("PUT", "display", `{"style":"pipes","oddjobs":true,"nicks":true,"timezone":"","dim_from":"","dim_until":"","workers":{"claude-code":"bolt"}}`, true); code != 200 {
		t.Fatalf("display: %d %s", code, b)
	}
	if w := worker(); w != "bolt" {
		t.Fatalf("display override = %q, want bolt", w)
	}
	if code, b := a.do("PUT", "people/alex", `{"name":"Alex","color":"#4fb3ff","worker":"digby"}`, true); code != 200 {
		t.Fatalf("person: %d %s", code, b)
	}
	if w := worker(); w != "digby" {
		t.Fatalf("person override = %q, want digby", w)
	}
	// Saving the person without "worker" keeps the override.
	if code, _ := a.do("PUT", "people/alex", `{"name":"Alex","color":"#4fb3ff"}`, true); code != 200 || worker() != "digby" {
		t.Fatalf("person save without worker dropped the override")
	}
	people, err := f.store.People(tctx)
	if err != nil {
		t.Fatal(err)
	}
	tokID := people[0].Tokens[0].ID
	if code, b := a.do("PUT", "tokens/"+tokID, `{"worker":"peg"}`, true); code != 200 {
		t.Fatalf("token: %d %s", code, b)
	}
	if w := worker(); w != "peg" {
		t.Fatalf("token override = %q, want peg", w)
	}
	if code, _ := a.do("PUT", "tokens/"+tokID, `{"worker":""}`, true); code != 200 || worker() != "digby" {
		t.Fatalf("clearing the token override should fall back to the person")
	}
	for _, c := range []struct{ path, body string }{
		{"tokens/" + tokID, `{"worker":"mickey"}`},
		{"people/alex", `{"name":"Alex","color":"#4fb3ff","worker":"mickey"}`},
	} {
		if code, _ := a.do("PUT", c.path, c.body, true); code != 400 {
			t.Errorf("PUT %s with an unknown worker: %d, want 400", c.path, code)
		}
	}
	if code, _ := a.do("PUT", "tokens/t_nope", `{"worker":"peg"}`, true); code != 404 {
		t.Errorf("unknown token: %d, want 404", code)
	}
}

// max_branches: validated 0..7, stored, and carried into the state next to
// (not instead of) the repo's branch list.
func TestRepoMaxBranches(t *testing.T) {
	f := newFixture(t, nil)
	a := signedIn(t, f)
	for _, n := range []string{"-1", "8"} {
		if code, _ := a.do("PUT", "repos", `[{"id":"github.com/acme/app","nick":"","trunk":"","max_branches":`+n+`}]`, true); code != 400 {
			t.Errorf("max_branches %s: %d, want 400", n, code)
		}
	}
	if code, b := a.do("PUT", "repos", `[{"id":"github.com/acme/app","nick":"","trunk":"","max_branches":5},{"id":"github.com/acme/b","nick":"","trunk":""}]`, true); code != 200 {
		t.Fatalf("put repos: %d %s", code, b)
	}
	repos, err := f.store.Repos(tctx)
	if err != nil || repos[0].MaxBranches != 5 || repos[1].MaxBranches != 0 {
		t.Fatalf("stored: %+v %v", repos, err)
	}
	if code, b := a.do("GET", "repos", "", false); code != 200 || !strings.Contains(b, `"max_branches":5`) {
		t.Fatalf("get repos: %d %s", code, b)
	}
	f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON("tool", f.clk.Now(), `,"repo":"github.com/acme/app","branch":"feat/x"`)))
	resp, body := f.do("GET", "/api/v1/state", "", "")
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	var raw struct {
		Repos []map[string]json.RawMessage `json:"repos"`
	}
	json.Unmarshal([]byte(body), &raw)
	if string(raw.Repos[0]["max_branches"]) != "5" {
		t.Errorf("state max_branches = %s", raw.Repos[0]["max_branches"])
	}
	if !strings.HasPrefix(string(raw.Repos[0]["branches"]), "[") || !strings.Contains(string(raw.Repos[0]["branches"]), "feat/x") {
		t.Errorf("state branches list = %s", raw.Repos[0]["branches"])
	}
	if _, ok := raw.Repos[1]["max_branches"]; ok {
		t.Error("max_branches 0 should be omitted")
	}
}

// A disabled repo stays in the settings list but is left out of the agents'
// repo list and the TV state; its sessions become odd jobs.
func TestRepoDisabled(t *testing.T) {
	f := newFixture(t, nil)
	a := signedIn(t, f)
	if code, b := a.do("PUT", "repos", `[{"id":"github.com/acme/app","nick":"","trunk":""},{"id":"github.com/acme/off","nick":"Off","trunk":"dev","max_branches":3,"disabled":true}]`, true); code != 200 {
		t.Fatalf("put repos: %d %s", code, b)
	}
	repos, err := f.store.Repos(tctx)
	if err != nil || len(repos) != 2 || repos[0].Disabled || !repos[1].Disabled || repos[1].Nick != "Off" || repos[1].MaxBranches != 3 {
		t.Fatalf("stored: %+v %v", repos, err)
	}
	if code, b := a.do("GET", "repos", "", false); code != 200 || !strings.Contains(b, `"disabled":true`) {
		t.Fatalf("get repos: %d %s", code, b)
	}
	if resp, b := f.do("GET", "/api/v1/repos", f.token, ""); resp.StatusCode != 200 || strings.Contains(b, "acme/off") || !strings.Contains(b, "acme/app") {
		t.Fatalf("agent repo list: %d %s", resp.StatusCode, b)
	}
	f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON("tool", f.clk.Now(), `,"folder":"off"`)))
	_, body := f.do("GET", "/api/v1/state", "", "")
	var st protocol.State
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Repos) != 1 || st.Repos[0].ID != "github.com/acme/app" {
		t.Fatalf("state repos = %+v", st.Repos)
	}
	if len(st.OddJobs) != 1 {
		t.Fatalf("odd jobs = %d, want 1", len(st.OddJobs))
	}
	// Enabling it again brings it back.
	if code, _ := a.do("PUT", "repos", `[{"id":"github.com/acme/app","nick":"","trunk":""},{"id":"github.com/acme/off","nick":"Off","trunk":"dev"}]`, true); code != 200 {
		t.Fatal("re-enable")
	}
	if _, b := f.do("GET", "/api/v1/repos", f.token, ""); !strings.Contains(b, "acme/off") {
		t.Fatalf("after enabling: %s", b)
	}
}
