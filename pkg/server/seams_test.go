package server_test

// These tests use only the exported API, as another module embedding the
// server would: a fake Store, Auth and PackStore, a workspace ID, and the
// handler mounted on the embedder's own mux.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/branchwall/branchwall/pkg/packs"
	"github.com/branchwall/branchwall/pkg/protocol"
	"github.com/branchwall/branchwall/pkg/server"
)

// memStore is an in-memory server.Store that records the workspace of
// every call.
type memStore struct {
	mu      sync.Mutex
	wss     map[string]int // workspace -> calls
	display *protocol.Display
	people  map[string]*server.PersonInfo
	tokens  map[string]string // plain token -> token id
	repos   []server.RepoConfig
	ticker  []protocol.TickerEvent
	seen    map[string]string
	n       int
}

func newMemStore() *memStore {
	return &memStore{wss: map[string]int{}, people: map[string]*server.PersonInfo{}, tokens: map[string]string{}, seen: map[string]string{}}
}

func (m *memStore) call(ctx context.Context) {
	m.wss[server.WorkspaceFrom(ctx)]++
}

func (m *memStore) Display(ctx context.Context) (protocol.Display, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	if m.display == nil {
		return server.DefaultDisplay(), nil
	}
	return *m.display, nil
}

func (m *memStore) SetDisplay(ctx context.Context, d protocol.Display) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	m.display = &d
	return nil
}

func (m *memStore) People(ctx context.Context) ([]server.PersonInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	out := []server.PersonInfo{}
	for _, p := range m.people {
		cp := *p
		cp.Tokens = append([]server.TokenInfo{}, p.Tokens...)
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memStore) PersonExists(ctx context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	return m.people[id] != nil, nil
}

func (m *memStore) UpsertPerson(ctx context.Context, id, name, color string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	if p := m.people[id]; p != nil {
		p.Name, p.Color = name, color
		return nil
	}
	m.people[id] = &server.PersonInfo{ID: id, Name: name, Color: color, Tokens: []server.TokenInfo{}}
	return nil
}

func (m *memStore) SetPersonWorker(ctx context.Context, id, worker string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	if p := m.people[id]; p != nil {
		p.Worker = worker
	}
	return nil
}

func (m *memStore) DeletePerson(ctx context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	_, ok := m.people[id]
	delete(m.people, id)
	return ok, nil
}

func (m *memStore) CreateToken(ctx context.Context, person, label string, now time.Time) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	m.n++
	id, tok := fmt.Sprintf("t_%d", m.n), fmt.Sprintf("bw_secret%d", m.n)
	m.tokens[tok] = id
	p := m.people[person]
	p.Tokens = append(p.Tokens, server.TokenInfo{ID: id, Label: label})
	return id, tok, nil
}

func (m *memStore) token(id string) *server.TokenInfo {
	for _, p := range m.people {
		for i := range p.Tokens {
			if p.Tokens[i].ID == id {
				return &p.Tokens[i]
			}
		}
	}
	return nil
}

func (m *memStore) SetTokenWorker(ctx context.Context, id, worker string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	t := m.token(id)
	if t != nil {
		t.Worker = worker
	}
	return t != nil, nil
}

func (m *memStore) SetTokenName(ctx context.Context, id, name string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	t := m.token(id)
	if t != nil {
		t.Name = name
	}
	return t != nil, nil
}

func (m *memStore) DeleteToken(ctx context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	for tok, tid := range m.tokens {
		if tid == id {
			delete(m.tokens, tok)
			return true, nil
		}
	}
	return false, nil
}

func (m *memStore) TokenOwner(ctx context.Context, token string) (string, string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	id, ok := m.tokens[token]
	if !ok {
		return "", "", false, nil
	}
	for _, p := range m.people {
		for _, t := range p.Tokens {
			if t.ID == id {
				return id, p.ID, true, nil
			}
		}
	}
	return "", "", false, nil
}

func (m *memStore) Touch(ctx context.Context, tokenID, person string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	m.seen[person] = now.UTC().Format(time.RFC3339)
	return nil
}

func (m *memStore) Agents(ctx context.Context) ([]server.AgentSeen, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	out := []server.AgentSeen{}
	for p, t := range m.seen {
		out = append(out, server.AgentSeen{Person: p, LastSeen: t})
	}
	return out, nil
}

func (m *memStore) Repos(ctx context.Context) ([]server.RepoConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	return append([]server.RepoConfig{}, m.repos...), nil
}

func (m *memStore) SetRepos(ctx context.Context, repos []server.RepoConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	m.repos = append([]server.RepoConfig{}, repos...)
	return nil
}

func (m *memStore) AddTicker(ctx context.Context, ev protocol.TickerEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	m.ticker = append([]protocol.TickerEvent{ev}, m.ticker...)
	return nil
}

func (m *memStore) Ticker(ctx context.Context, n int) ([]protocol.TickerEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.call(ctx)
	return append([]protocol.TickerEvent{}, m.ticker[:min(n, len(m.ticker))]...), nil
}

// headerAuth lets in requests with X-Test-Admin: yes; it stands in for an
// OAuth session.
type headerAuth struct{ logins int }

func (a *headerAuth) Available() error           { return nil }
func (a *headerAuth) Check(r *http.Request) bool { return r.Header.Get("X-Test-Admin") == "yes" }
func (a *headerAuth) Login(w http.ResponseWriter, r *http.Request) {
	a.logins++
	http.Error(w, "use /auth/start", http.StatusNotFound)
}
func (a *headerAuth) Logout(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

// memPacks is a PackStore with one fixed pack.
type memPacks struct{}

var packJSON = []byte(`{"id":"mempack"}`)

func (memPacks) List() []packs.Info  { return nil }
func (memPacks) Valid() []packs.Info { return nil }
func (memPacks) Install([]byte, bool) (packs.Info, error) {
	return packs.Info{}, &packs.Error{Msg: "read-only"}
}
func (memPacks) Delete(string) (bool, error) { return false, nil }
func (memPacks) Scan() error                 { return nil }
func (memPacks) Open(id, name string) (io.ReadSeekCloser, string, bool) {
	if id != "mempack" || name != "pack.json" {
		return nil, "", false
	}
	return nopCloser{bytes.NewReader(packJSON)}, "abc123", true
}

type nopCloser struct{ io.ReadSeeker }

func (nopCloser) Close() error { return nil }

func TestEmbeddedThroughInterfaces(t *testing.T) {
	ctx := server.WithWorkspace(context.Background(), "acme")
	st := newMemStore()
	st.UpsertPerson(ctx, "alex", "Alex", "#4fb3ff", time.Now())
	_, tok, _ := st.CreateToken(ctx, "alex", "laptop", time.Now())
	st.SetRepos(ctx, []server.RepoConfig{{ID: "github.com/acme/app", Nick: "Frontend"}})
	auth := &headerAuth{}

	srv, err := server.New(server.Options{
		Store:     st,
		Auth:      auth,
		Packs:     memPacks{},
		Workspace: "acme",
		Static:    fstest.MapFS{"tv/index.html": {Data: []byte("tv")}},
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.Start(runCtx)

	// The embedder's own mux: its routes plus Branchwall at the root.
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth/start", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "oauth") })
	mux.Handle("/", srv.Handler())
	ts := httptest.NewServer(mux)
	defer ts.Close()

	do := func(method, path, body string, hdr ...string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	if code, body := do("GET", "/auth/start", ""); code != 200 || body != "oauth" {
		t.Fatalf("embedder route: %d %q", code, body)
	}
	// A Store without the optional JoinCodeStore: no codes, and the agent
	// API still works with a version header (plain Touch).
	if code, _ := do("POST", "/api/v1/join", `{"code":"BWJ-0000-0000-0000"}`); code != 404 {
		t.Fatalf("join without JoinCodeStore: %d", code)
	}
	if code, _ := do("GET", "/api/v1/whoami", "", "Authorization", "Bearer "+tok, "X-Branchwall-Agent", "v0.4.1 linux/amd64"); code != 200 {
		t.Fatalf("whoami with agent header: %d", code)
	}

	// Agent API: the token is looked up in the fake store.
	ev := fmt.Sprintf(`{"v":1,"events":[{"session":"%s","kind":"tool","os":"linux","remote":false,"at":"%s","repo":"github.com/acme/app","branch":"feat/x"}]}`,
		strings.Repeat("a", 64), time.Now().UTC().Format(time.RFC3339Nano))
	if code, body := do("POST", "/api/v1/events", ev, "Authorization", "Bearer "+tok); code != 202 {
		t.Fatalf("events: %d %s", code, body)
	}
	if code, _ := do("POST", "/api/v1/events", ev, "Authorization", "Bearer bw_wrong"); code != 401 {
		t.Fatalf("bad token: %d", code)
	}
	_, body := do("GET", "/api/v1/state", "")
	var state protocol.State
	if err := json.Unmarshal([]byte(body), &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Repos) != 1 || state.Repos[0].Nick != "Frontend" || len(state.Repos[0].Sessions) != 1 || state.People["alex"].Name != "Alex" {
		t.Fatalf("state: %s", body)
	}

	// Admin API: the fake Auth decides.
	if code, _ := do("GET", "/admin/api/people", ""); code != 401 {
		t.Fatalf("admin without auth: %d", code)
	}
	if code, _ := do("POST", "/admin/api/login", `{"password":"x"}`, "X-Branchwall", "1"); code != 404 || auth.logins != 1 {
		t.Fatalf("login not delegated: %d, %d calls", code, auth.logins)
	}
	disp := `{"style":"rail","oddjobs":true,"nicks":true}`
	if code, body := do("PUT", "/admin/api/display", disp, "X-Test-Admin", "yes"); code != 403 {
		t.Fatalf("write without CSRF header: %d %s", code, body)
	}
	if code, body := do("PUT", "/admin/api/display", disp, "X-Test-Admin", "yes", "X-Branchwall", "1"); code != 200 {
		t.Fatalf("put display: %d %s", code, body)
	}
	if d, _ := st.Display(ctx); d.Style != "rail" {
		t.Fatalf("display not saved in the fake store: %+v", d)
	}

	// Packs come from the fake PackStore.
	if code, body := do("GET", "/packs/mempack/pack.json", ""); code != 200 || body != string(packJSON) {
		t.Fatalf("pack file: %d %q", code, body)
	}
	if code, _ := do("GET", "/packs/other/pack.json", ""); code != 404 {
		t.Fatalf("missing pack file: %d", code)
	}

	// Every Store call carried the server's workspace.
	st.mu.Lock()
	defer st.mu.Unlock()
	for ws, n := range st.wss {
		if ws != "acme" {
			t.Errorf("%d store calls with workspace %q", n, ws)
		}
	}
}

// Two servers in one process share nothing: sessions sent to one do not
// show on the other.
func TestTwoWorkspacesInOneProcess(t *testing.T) {
	mk := func(ws string) (*server.Server, string) {
		ctx := server.WithWorkspace(context.Background(), ws)
		st := newMemStore()
		st.UpsertPerson(ctx, "alex", "Alex", "#4fb3ff", time.Now())
		_, tok, _ := st.CreateToken(ctx, "alex", "laptop", time.Now())
		srv, err := server.New(server.Options{Store: st, Workspace: ws, Config: server.Config{AllowedHosts: []string{"example.com"}}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		if err != nil {
			t.Fatal(err)
		}
		return srv, tok
	}
	a, tokA := mk("a")
	b, _ := mk("b")
	ev := fmt.Sprintf(`{"v":1,"events":[{"session":"%s","kind":"tool","os":"linux","remote":false,"at":"%s","folder":"notes"}]}`,
		strings.Repeat("b", 64), time.Now().UTC().Format(time.RFC3339Nano))
	req := httptest.NewRequest("POST", "/api/v1/events", strings.NewReader(ev))
	req.Header.Set("Authorization", "Bearer "+tokA)
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != 202 {
		t.Fatalf("events: %d %s", rec.Code, rec.Body)
	}
	count := func(s *server.Server) int {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/state", nil))
		var st protocol.State
		json.Unmarshal(rec.Body.Bytes(), &st)
		return len(st.OddJobs)
	}
	if count(a) != 1 || count(b) != 0 {
		t.Fatalf("odd jobs: a=%d b=%d", count(a), count(b))
	}
}

// ssoAuth is headerAuth plus the optional Identifier and LoginLinker.
type ssoAuth struct{ headerAuth }

func (a *ssoAuth) Identity(r *http.Request) (server.Identity, bool) {
	if l := r.Header.Get("X-Test-Login"); l != "" {
		return server.Identity{Login: l, Name: "Alex Doe", Role: "owner"}, true
	}
	return server.Identity{}, false
}

func (a *ssoAuth) LoginURL(r *http.Request) (string, string) {
	return "/auth/github/start?next=/settings/", "GitHub"
}

func TestAuthIdentityAndLoginURL(t *testing.T) {
	get := func(auth server.Auth, hdr map[string]string) (int, map[string]any) {
		srv, err := server.New(server.Options{Store: newMemStore(), Auth: auth, Config: server.Config{AllowedHosts: []string{"example.com"}}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", "/admin/api/me", nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		var body map[string]any
		json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body
	}

	code, body := get(&ssoAuth{}, nil)
	if code != 401 || body["login_url"] != "/auth/github/start?next=/settings/" || body["login_label"] != "GitHub" {
		t.Fatalf("401 with login link: %d %v", code, body)
	}
	code, body = get(&ssoAuth{}, map[string]string{"X-Test-Admin": "yes", "X-Test-Login": "alexd"})
	if code != 200 || body["login"] != "alexd" || body["name"] != "Alex Doe" || body["role"] != "owner" {
		t.Fatalf("me with identity: %d %v", code, body)
	}
	code, body = get(&ssoAuth{}, map[string]string{"X-Test-Admin": "yes"})
	if code != 200 || len(body) != 0 {
		t.Fatalf("me, identity unknown: %d %v", code, body)
	}
	// An Auth without the extensions: as before.
	code, body = get(&headerAuth{}, nil)
	if code != 401 || body["login_url"] != nil {
		t.Fatalf("plain auth 401: %d %v", code, body)
	}
	code, body = get(&headerAuth{}, map[string]string{"X-Test-Admin": "yes"})
	if code != 200 || len(body) != 0 {
		t.Fatalf("plain auth me: %d %v", code, body)
	}
}
