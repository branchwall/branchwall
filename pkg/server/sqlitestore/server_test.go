package sqlitestore

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/branchwall/branchwall/pkg/protocol"
	"github.com/branchwall/branchwall/pkg/server"
)

// TestThroughTheServer drives the SQLite store through a real server: the
// admin API, agent tokens, agent versions and join codes, then a restart
// over the same data.
func TestThroughTheServer(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	newServer := func(st *Store) *httptest.Server {
		srv, err := server.New(server.Options{Store: st, Config: server.Config{AdminPassword: "pw"},
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		if err != nil {
			t.Fatal(err)
		}
		ts := httptest.NewServer(srv.Handler())
		t.Cleanup(ts.Close)
		return ts
	}
	ts := newServer(st)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	do := func(method, path, body, token string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		req.Header.Set("X-Branchwall", "1")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set(protocol.AgentHeader, "v0.9.0 linux/amd64")
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp.StatusCode, string(b)
	}
	must := func(want int, method, path, body, token string) string {
		t.Helper()
		code, b := do(method, path, body, token)
		if code != want {
			t.Fatalf("%s %s: %d %s", method, path, code, b)
		}
		return b
	}
	must(204, "POST", "/admin/api/login", `{"password":"pw"}`, "")
	must(200, "PUT", "/admin/api/people/alex", `{"name":"Alex","color":"#4fb3ff"}`, "")
	must(200, "PUT", "/admin/api/repos", `[{"id":"github.com/acme/app","nick":"App"}]`, "")
	var tok map[string]string
	json.Unmarshal([]byte(must(200, "POST", "/admin/api/people/alex/tokens", `{"label":"laptop"}`, "")), &tok)
	if !strings.HasPrefix(tok["token"], "bw_") || tok["code"] == "" {
		t.Fatalf("token: %v", tok)
	}
	must(200, "GET", "/api/v1/whoami", "", tok["token"])
	var jr protocol.JoinReply
	json.Unmarshal([]byte(must(200, "POST", "/api/v1/join", `{"code":"`+tok["code"]+`"}`, "")), &jr)
	must(401, "GET", "/api/v1/whoami", "", tok["token"])
	must(200, "GET", "/api/v1/whoami", "", jr.Token)
	var people []server.PersonInfo
	json.Unmarshal([]byte(must(200, "GET", "/admin/api/people", "", "")), &people)
	if len(people) != 1 || len(people[0].Tokens) != 1 || people[0].Tokens[0].Agent == nil || people[0].Tokens[0].Agent.Version != "v0.9.0" {
		t.Fatalf("people: %+v", people)
	}
	st.Close()

	st2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	ts = newServer(st2)
	c.Jar, _ = cookiejar.New(nil)
	must(200, "GET", "/api/v1/whoami", "", jr.Token)
	if b := must(200, "GET", "/api/v1/repos", "", jr.Token); !strings.Contains(b, "github.com/acme/app") {
		t.Fatalf("repos after restart: %s", b)
	}
}
