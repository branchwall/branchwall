package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/branchwall/branchwall/pkg/server"
	"github.com/branchwall/branchwall/pkg/server/sqlitestore"
)

// realServer runs pkg/server with a SQLite store and returns it with an
// admin client that is signed in.
func realServer(t *testing.T) (*httptest.Server, func(method, path, body string) map[string]any) {
	t.Helper()
	dir := t.TempDir()
	st, err := sqlitestore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv, err := server.New(server.Options{
		Config: server.Config{DataDir: dir, AdminPassword: "pw", MinAgentVersion: "0.4.0"}, Store: st,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	admin := func(method, path, body string) map[string]any {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+"/admin/api/"+path, strings.NewReader(body))
		req.Header.Set("X-Branchwall", "1")
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 300 {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, b)
		}
		var out map[string]any
		if len(b) > 0 && b[0] == '{' {
			json.Unmarshal(b, &out)
		} else {
			out = map[string]any{"raw": string(b)}
		}
		return out
	}
	admin("POST", "login", `{"password":"pw"}`)
	admin("PUT", "people/alex", `{"name":"Alex","color":"#4fb3ff"}`)
	return ts, admin
}

func TestJoinWithCodeAgainstRealServer(t *testing.T) {
	ts, admin := realServer(t)
	s := newSandbox(t)
	created := admin("POST", "people/alex/tokens", `{"label":"laptop"}`)
	code, _ := created["code"].(string)
	if !strings.HasPrefix(code, "BWJ-") {
		t.Fatalf("no code: %v", created)
	}

	// --token and --code together is an error.
	if r := s.run("", s.env(), "join", ts.URL, "--code", code, "--token", "bw_x"); r.code != 2 {
		t.Fatalf("both: %+v", r)
	}
	// Dry run: checks the code, writes nothing, leaves the code unused.
	r := s.run("", s.env(), "join", ts.URL, "--code", strings.ToLower(code), "--dry-run", "--tool", "claude-code")
	if r.code != 0 || !strings.Contains(r.stdout, "Join code OK: Alex (alex)") || !strings.Contains(r.stdout, "still unused") {
		t.Fatalf("dry run: %+v", r)
	}
	if sb, _ := os.ReadFile(s.settings); strings.Contains(string(sb), "branchwall-agent") {
		t.Fatal("dry run wrote the settings")
	}
	// Join for real: the token is saved, the hooks installed.
	r = s.run("", s.env(), "join", ts.URL, "--code", code, "--tool", "claude-code")
	if r.code != 0 || !strings.Contains(r.stdout, "Joined") {
		t.Fatalf("join: %+v", r)
	}
	cfgB, _ := os.ReadFile(s.cfgDir + "/config.json")
	var cfg struct {
		Token    string `json:"token"`
		AgentMin string `json:"agent_min"`
	}
	json.Unmarshal(cfgB, &cfg)
	if !strings.HasPrefix(cfg.Token, "bw_") || cfg.Token == created["token"] || cfg.AgentMin != "0.4.0" {
		t.Fatalf("config: %s", cfgB)
	}
	if strings.Contains(r.stdout+r.stderr, cfg.Token) {
		t.Fatal("join printed the token")
	}
	// The code is used up.
	if r := s.run("", s.env(), "join", ts.URL, "--code", code, "--dry-run"); r.code != 1 || !strings.Contains(r.stderr, "already used") {
		t.Fatalf("reuse: %+v", r)
	}
	// status shows this build's version; a dev build is never outdated.
	if r := s.run("", s.env(), "status"); !strings.Contains(r.stdout, "Version:    dev (") || strings.Contains(r.stdout, "OUTDATED") {
		t.Fatalf("status: %+v", r)
	}
	// The server recorded the agent's version for the token.
	people := admin("GET", "people", "")["raw"].(string)
	if !strings.Contains(people, `"agent":{"version":"dev","os":"`) {
		t.Fatalf("agent version not recorded: %s", people)
	}
}
