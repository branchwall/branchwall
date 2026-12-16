package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

func sessionName(t *testing.T, f *fixture) string {
	t.Helper()
	st := getState(t, f)
	if len(st.Repos) == 0 || len(st.Repos[0].Sessions) == 0 {
		t.Fatalf("no session in state: %+v", st.Repos)
	}
	return st.Repos[0].Sessions[0].Name
}

func postNamed(t *testing.T, f *fixture, kind, name string) {
	t.Helper()
	f.clk.Add(time.Second)
	extra := `,"repo":"github.com/acme/app"`
	if name != "" {
		extra += `,"name":"` + name + `"`
	}
	if resp, body := f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON(kind, f.clk.Now(), extra))); resp.StatusCode != 202 {
		t.Fatalf("events: %d %s", resp.StatusCode, body)
	}
}

// Session.Name: newest event name, else the token's name, else empty.
func TestSessionNamePrecedence(t *testing.T) {
	f := newFixture(t, nil)
	a := signedIn(t, f)
	people, _ := f.store.People(tctx)
	tokID := people[0].Tokens[0].ID

	postNamed(t, f, "session_start", "")
	if n := sessionName(t, f); n != "" {
		t.Fatalf("no name anywhere: %q", n)
	}
	if code, b := a.do("PUT", "tokens/"+tokID, `{"name":"  Laptop  Bot "}`, true); code != 200 || !strings.Contains(b, `"name":"Laptop Bot"`) {
		t.Fatalf("set token name: %d %s", code, b)
	}
	if n := sessionName(t, f); n != "Laptop Bot" {
		t.Fatalf("token name = %q", n)
	}
	// The worker override is untouched by a name-only PUT.
	if code, _ := a.do("PUT", "tokens/"+tokID, `{"worker":"peg"}`, true); code != 200 {
		t.Fatal("set worker")
	}
	people, _ = f.store.People(tctx)
	if tk := people[0].Tokens[0]; tk.Name != "Laptop Bot" || tk.Worker != "peg" {
		t.Fatalf("token after partial PUTs: %+v", tk)
	}

	postNamed(t, f, "prompt", "Bret")
	if n := sessionName(t, f); n != "Bret" {
		t.Fatalf("event name should win over token name: %q", n)
	}
	postNamed(t, f, "tool", "") // no name: keeps Bret
	if n := sessionName(t, f); n != "Bret" {
		t.Fatalf("event without name dropped it: %q", n)
	}
	postNamed(t, f, "tool", "Mary Jo")
	if n := sessionName(t, f); n != "Mary Jo" {
		t.Fatalf("newest name should win: %q", n)
	}
	// An older event does not overwrite the name.
	old := f.clk.Now().Add(-10 * time.Second)
	f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON("tool", old, `,"repo":"github.com/acme/app","name":"Stale"`)))
	if n := sessionName(t, f); n != "Mary Jo" {
		t.Fatalf("stale event changed the name: %q", n)
	}

	// Clearing the token name.
	if code, b := a.do("PUT", "tokens/"+tokID, `{"name":""}`, true); code != 200 || !strings.Contains(b, `"name":""`) {
		t.Fatalf("clear: %d %s", code, b)
	}
	people, _ = f.store.People(tctx)
	if people[0].Tokens[0].Name != "" {
		t.Fatal("token name not cleared")
	}

	// Bad names, bad bodies.
	for _, body := range []string{`{"name":"Bret!"}`, `{"name":"` + strings.Repeat("a", 25) + `"}`, `{"name":"a\tb"}`, `{}`, `{"nick":"x"}`} {
		if code, _ := a.do("PUT", "tokens/"+tokID, body, true); code != 400 {
			t.Errorf("PUT tokens %s: %d, want 400", body, code)
		}
	}
	if code, _ := a.do("PUT", "tokens/t_nope", `{"name":"Bret"}`, true); code != 404 {
		t.Errorf("unknown token: %d, want 404", code)
	}
	// Bad event names are rejected by the protocol.
	if resp, _ := f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON("tool", f.clk.Now(), `,"name":"Bret!"`))); resp.StatusCode != 400 {
		t.Errorf("event with a bad name: %d, want 400", resp.StatusCode)
	}
}

// The token name and display.chat_names survive a server restart.
func TestTokenNamePersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	f := newFixture(t, func(c *Config) { c.DataDir = dir })
	a := signedIn(t, f)
	people, _ := f.store.People(tctx)
	tokID := people[0].Tokens[0].ID
	if code, _ := a.do("PUT", "tokens/"+tokID, `{"name":"Bret"}`, true); code != 200 {
		t.Fatal("set name")
	}
	if code, b := a.do("PUT", "display", `{"style":"pipes","oddjobs":true,"nicks":true,"timezone":"","dim_from":"","dim_until":"","chat_names":true}`, true); code != 200 {
		t.Fatalf("display: %d %s", code, b)
	}
	f.store.Close()

	// A fresh store and server over the same data dir.
	st, err := openTestStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv, err := New(Options{Config: Config{AdminPassword: "hunter2", DataDir: dir}, Store: st, Static: testStatic, Now: f.clk.Now, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.Start(ctx)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	f2 := &fixture{t: t, srv: srv, ts: ts, store: st, clk: f.clk, token: f.token}

	people, _ = st.People(tctx)
	if people[0].Tokens[0].Name != "Bret" {
		t.Fatalf("token name after restart: %+v", people[0].Tokens[0])
	}
	if d, _ := st.Display(tctx); !d.ChatNames {
		t.Fatal("chat_names lost across restart")
	}
	postNamed(t, f2, "session_start", "")
	if n := sessionName(t, f2); n != "Bret" {
		t.Fatalf("session name after restart = %q", n)
	}
	// Sessions are in memory only: the agent resends its name on every
	// event, so the first event after a restart restores it.
	postNamed(t, f2, "tool", "Digby")
	if n := sessionName(t, f2); n != "Digby" {
		t.Fatalf("event name after restart = %q", n)
	}
}

// display.chat_names round-trips through the admin API, reaches the TV
// state and the agent's repo list.
func TestChatNamesDisplayToggle(t *testing.T) {
	f := newFixture(t, nil)
	a := signedIn(t, f)
	repos := func() protocol.RepoList {
		t.Helper()
		var rl protocol.RepoList
		resp, body := f.do("GET", "/api/v1/repos", f.token, "")
		if resp.StatusCode != 200 {
			t.Fatalf("repos: %d", resp.StatusCode)
		}
		if err := json.Unmarshal([]byte(body), &rl); err != nil {
			t.Fatal(err)
		}
		return rl
	}
	if code, b := a.do("GET", "display", "", false); code != 200 || strings.Contains(b, "chat_names") {
		t.Fatalf("default display: %d %s (chat_names should be off and omitted)", code, b)
	}
	if repos().ChatNames {
		t.Fatal("chat_names on by default")
	}
	if code, b := a.do("PUT", "display", `{"style":"pipes","oddjobs":true,"nicks":true,"timezone":"","dim_from":"","dim_until":"","chat_names":true}`, true); code != 200 || !strings.Contains(b, `"chat_names":true`) {
		t.Fatalf("put display: %d %s", code, b)
	}
	if code, b := a.do("GET", "display", "", false); code != 200 || !strings.Contains(b, `"chat_names":true`) {
		t.Fatalf("get display: %d %s", code, b)
	}
	if rl := repos(); !rl.ChatNames || len(rl.Repos) != 1 {
		t.Fatalf("repos after enabling: %+v", rl)
	}
	if !getState(t, f).Display.ChatNames {
		t.Fatal("state display.chat_names not set")
	}
	if code, _ := a.do("PUT", "display", `{"style":"pipes","oddjobs":true,"nicks":true,"timezone":"","dim_from":"","dim_until":"","chat_names":false}`, true); code != 200 {
		t.Fatal("turn off")
	}
	if repos().ChatNames {
		t.Fatal("chat_names still on")
	}
	if code, _ := a.do("PUT", "display", `{"style":"pipes","chat_names":"yes"}`, true); code != 400 {
		t.Errorf("non-bool chat_names: %d, want 400", code)
	}
}

func TestEngineNameRules(t *testing.T) {
	e := NewEngine(nil)
	now := time.Now()
	ev := func(kind protocol.Kind, at time.Time, name string) protocol.Event {
		return protocol.Event{Session: hashA, Kind: kind, OS: protocol.OSLinux, At: at, Name: name, Folder: "x"}
	}
	e.Apply("alex", []protocol.Event{ev(protocol.KindTool, now, "")}, now)
	// An older event fills an empty name.
	if ch, _ := e.Apply("alex", []protocol.Event{ev(protocol.KindTool, now.Add(-time.Second), "Bret")}, now); !ch {
		t.Error("filling an empty name should report a change")
	}
	if n := e.Sessions()[0].Name; n != "Bret" {
		t.Fatalf("name = %q", n)
	}
	e.Apply("alex", []protocol.Event{ev(protocol.KindTool, now.Add(time.Second), "")}, now)
	if n := e.Sessions()[0].Name; n != "Bret" {
		t.Fatalf("nameless event cleared the name: %q", n)
	}
}
