package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/branchwall/branchwall/deploy"
	"github.com/branchwall/branchwall/pkg/protocol"
)

func (f *fixture) doH(method, path, token, body string, hdr map[string]string) (*http.Response, string) {
	f.t.Helper()
	req, _ := http.NewRequest(method, f.ts.URL+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

func httptestRecorder(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

func tokenByLabel(t *testing.T, a *adminClient, label string) TokenInfo {
	t.Helper()
	_, body := a.do("GET", "people", "", false)
	var people []PersonInfo
	if err := json.Unmarshal([]byte(body), &people); err != nil {
		t.Fatalf("people: %v %s", err, body)
	}
	for _, p := range people {
		for _, tk := range p.Tokens {
			if tk.Label == label {
				return tk
			}
		}
	}
	t.Fatalf("no token %q in %s", label, body)
	return TokenInfo{}
}

func TestAgentVersionRecorded(t *testing.T) {
	f := newFixture(t, func(c *Config) { c.MinAgentVersion = "0.4.0" })
	a := newAdmin(f)
	a.do("POST", "login", `{"password":"hunter2"}`, true)

	// No header (an old agent): nothing recorded, the min still advertised.
	resp, body := f.doH("GET", "/api/v1/repos", f.token, "", nil)
	if resp.Header.Get(protocol.AgentMinHeader) != "0.4.0" || !strings.Contains(body, `"agent_min":"0.4.0"`) {
		t.Fatalf("min: %q %s", resp.Header.Get(protocol.AgentMinHeader), body)
	}
	if tk := tokenByLabel(t, a, "test"); tk.Agent != nil || tk.AgentOutdated {
		t.Fatalf("agent recorded without a header: %+v", tk)
	}

	// An old version is recorded and flagged.
	f.doH("GET", "/api/v1/repos", f.token, "", map[string]string{protocol.AgentHeader: "v0.3.2 linux/amd64"})
	tk := tokenByLabel(t, a, "test")
	if tk.Agent == nil || tk.Agent.Version != "v0.3.2" || tk.Agent.OS != "linux" || tk.Agent.Arch != "amd64" || !tk.AgentOutdated {
		t.Fatalf("old agent: %+v %+v", tk, tk.Agent)
	}

	// A new version shows at once, inside the once-a-minute touch window.
	f.doH("GET", "/api/v1/whoami", f.token, "", map[string]string{protocol.AgentHeader: "v0.4.1 darwin/arm64"})
	tk = tokenByLabel(t, a, "test")
	if tk.Agent.Version != "v0.4.1" || tk.AgentOutdated {
		t.Fatalf("upgraded agent: %+v %+v", tk, tk.Agent)
	}

	// dev builds are never flagged; a malformed header keeps what was saved.
	f.doH("GET", "/api/v1/whoami", f.token, "", map[string]string{protocol.AgentHeader: "dev windows/amd64"})
	if tk = tokenByLabel(t, a, "test"); tk.Agent.Version != "dev" || tk.AgentOutdated {
		t.Fatalf("dev agent: %+v", tk.Agent)
	}
	f.doH("GET", "/api/v1/whoami", f.token, "", map[string]string{protocol.AgentHeader: "<script> x"})
	if tk = tokenByLabel(t, a, "test"); tk.Agent.Version != "dev" {
		t.Fatalf("malformed header changed the record: %+v", tk.Agent)
	}

	// An agent with os turned off sends its version alone: the platform
	// recorded before is cleared.
	f.doH("GET", "/api/v1/whoami", f.token, "", map[string]string{protocol.AgentHeader: "v0.4.2"})
	if tk = tokenByLabel(t, a, "test"); tk.Agent.Version != "v0.4.2" || tk.Agent.OS != "" || tk.Agent.Arch != "" {
		t.Fatalf("version only: %+v", tk.Agent)
	}

	_, body = a.do("GET", "status", "", false)
	if !strings.Contains(body, `"agent_min":"0.4.0"`) || !strings.Contains(body, `"join_codes":true`) {
		t.Fatalf("status: %s", body)
	}
}

func TestJoinCodeFlow(t *testing.T) {
	f := newFixture(t, nil)
	a := newAdmin(f)
	a.do("POST", "login", `{"password":"hunter2"}`, true)

	code, body := a.do("POST", "people/alex/tokens", `{"label":"laptop"}`, true)
	var created map[string]string
	if err := json.Unmarshal([]byte(body), &created); code != 200 || err != nil {
		t.Fatalf("create token: %d %s", code, body)
	}
	tok, jc := created["token"], created["code"]
	if _, ok := protocol.NormalizeJoinCode(jc); !ok || !strings.HasPrefix(jc, "BWJ-") || created["code_expires"] == "" {
		t.Fatalf("code: %v", created)
	}
	// The code is stored only hashed.
	if f.store.hasPlain(jc) {
		t.Fatal("join code stored in plain text")
	}

	// Check leaves it unused and returns no token.
	resp, body := f.doH("POST", "/api/v1/join", "", `{"code":"`+strings.ToLower(jc)+`","check":true}`, nil)
	var jr protocol.JoinReply
	json.Unmarshal([]byte(body), &jr)
	if resp.StatusCode != 200 || jr.Person != "alex" || jr.Name != "Alex" || jr.Label != "laptop" || jr.Token != "" {
		t.Fatalf("check: %d %s", resp.StatusCode, body)
	}

	// Redeem: a new secret; the token shown at creation stops working.
	resp, body = f.doH("POST", "/api/v1/join", "", `{"code":"`+jc+`"}`, map[string]string{protocol.AgentHeader: "v0.5.0 linux/arm64"})
	jr = protocol.JoinReply{}
	json.Unmarshal([]byte(body), &jr)
	if resp.StatusCode != 200 || !strings.HasPrefix(jr.Token, "bw_") || jr.Token == tok {
		t.Fatalf("redeem: %d %s", resp.StatusCode, body)
	}
	if r, _ := f.do("GET", "/api/v1/whoami", jr.Token, ""); r.StatusCode != 200 {
		t.Fatalf("redeemed token: %d", r.StatusCode)
	}
	if r, _ := f.do("GET", "/api/v1/whoami", tok, ""); r.StatusCode != 401 {
		t.Fatalf("old secret still works: %d", r.StatusCode)
	}
	if tk := tokenByLabel(t, a, "laptop"); tk.Agent == nil || tk.Agent.Version != "v0.5.0" {
		t.Fatalf("join did not record the agent: %+v", tk)
	}

	// Single use.
	if r, _ := f.doH("POST", "/api/v1/join", "", `{"code":"`+jc+`"}`, nil); r.StatusCode != 404 {
		t.Fatalf("second redeem: %d", r.StatusCode)
	}

	// A new code for the existing token; it expires after 30 minutes.
	tk := tokenByLabel(t, a, "laptop")
	code, body = a.do("POST", "tokens/"+tk.ID+"/code", "", true)
	json.Unmarshal([]byte(body), &created)
	if code != 200 {
		t.Fatalf("new code: %d %s", code, body)
	}
	f.clk.Add(protocol.JoinCodeTTL*time.Minute + time.Second)
	if r, _ := f.doH("POST", "/api/v1/join", "", `{"code":"`+created["code"]+`","check":true}`, nil); r.StatusCode != 404 {
		t.Fatalf("expired code: %d", r.StatusCode)
	}

	// Revoking the token deletes its code.
	code, body = a.do("POST", "tokens/"+tk.ID+"/code", "", true)
	json.Unmarshal([]byte(body), &created)
	a.do("DELETE", "tokens/"+tk.ID, "", true)
	if r, _ := f.doH("POST", "/api/v1/join", "", `{"code":"`+created["code"]+`"}`, nil); r.StatusCode != 404 {
		t.Fatalf("code of a revoked token: %d", r.StatusCode)
	}
	if code, _ := a.do("POST", "tokens/t_nope/code", "", true); code != 404 {
		t.Fatalf("code for unknown token: %d", code)
	}
	if code, _ := a.do("POST", "tokens/"+tk.ID+"/code", "", false); code != 403 {
		t.Fatalf("code without CSRF header: %d", code)
	}

	// Malformed bodies.
	for _, b := range []string{`{}`, `{"code":"hello"}`, `not json`} {
		if r, _ := f.doH("POST", "/api/v1/join", "", b, nil); r.StatusCode != 400 {
			t.Fatalf("body %s: %d", b, r.StatusCode)
		}
	}
}

func TestJoinRateLimit(t *testing.T) {
	f := newFixture(t, nil)
	got429 := false
	for i := 0; i < 20; i++ {
		r, _ := f.doH("POST", "/api/v1/join", "", `{"code":"BWJ-0000-0000-0000"}`, nil)
		if r.StatusCode == 429 {
			got429 = true
			break
		}
		if r.StatusCode != 404 {
			t.Fatalf("try %d: %d", i, r.StatusCode)
		}
	}
	if !got429 {
		t.Fatal("no rate limit on join")
	}
}

func TestJoinOnPublicListenerAndScripts(t *testing.T) {
	st, err := openTestStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	scripts := fstest.MapFS{"install-agent.sh": {Data: []byte("#!/bin/sh\necho hi\n")}, "install-agent.ps1": {Data: []byte("Write-Host hi")}}
	srv, err := New(Options{Config: Config{DataDir: filepath.Join(t.TempDir(), "d")}, Store: st, Logger: quietLog(), InstallScripts: scripts, Version: "v1.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	if srv.agentRelease() != "v1.2.3" {
		t.Fatalf("release: %q", srv.agentRelease())
	}
	for _, v := range []string{"dev", "v1.2.3-4-gabc", "eb9d5bb", ""} {
		srv.version = v
		if r := srv.agentRelease(); r != "" {
			t.Fatalf("release for %q: %q", v, r)
		}
	}
	h := srv.PublicHandler()
	for path, want := range map[string]int{"/install.sh": 200, "/install.ps1": 200} {
		rec := httptestRecorder(h, "GET", path, "")
		if rec.Code != want || !strings.Contains(rec.Body.String(), "hi") {
			t.Fatalf("%s: %d", path, rec.Code)
		}
	}
	if rec := httptestRecorder(h, "POST", "/api/v1/join", `{"code":"BWJ-0000-0000-0000"}`); rec.Code != 404 {
		t.Fatalf("join on public listener: %d", rec.Code)
	}
}

func TestParseConfigOnboarding(t *testing.T) {
	none := func(string) string { return "" }
	c, err := ParseConfig([]string{"--public-url", "https://branchwall.example.ts.net:8443/"}, none, io.Discard)
	if err != nil || c.PublicURL != "https://branchwall.example.ts.net:8443" || c.MinAgentVersion != protocol.MinAgentVersion {
		t.Fatalf("%+v %v", c, err)
	}
	for _, bad := range [][]string{{"--public-url", "branchwall.example"}, {"--public-url", "https://u:p@bw"}, {"--min-agent-version", "latest"}} {
		if _, err := ParseConfig(bad, none, io.Discard); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	env := map[string]string{"BRANCHWALL_MIN_AGENT_VERSION": "0.5.0", "BRANCHWALL_PUBLIC_URL": "http://10.0.0.5:8080"}
	if c, err := ParseConfig(nil, func(k string) string { return env[k] }, io.Discard); err != nil || c.MinAgentVersion != "0.5.0" || c.PublicURL != "http://10.0.0.5:8080" {
		t.Fatalf("env: %+v %v", c, err)
	}
}

func TestRoutedJoinCodes(t *testing.T) {
	for _, bad := range []string{"BWJ", "BWJ-acme-", "BWJ-AC_ME-", "XYZ-", "BWJ-ACME", "BWJ-ABCDEFGHIJKLMNOPQ-"} {
		if _, err := New(Options{Config: Config{StateFile: "x"}, JoinCodePrefix: bad, Logger: quietLog()}); err == nil {
			t.Errorf("JoinCodePrefix %q accepted", bad)
		}
	}
	st, err := openTestStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv, err := New(Options{Store: st, JoinCodePrefix: "BWJ-K3P-", Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	st.UpsertPerson(tctx, "alex", "Alex", "#4fb3ff", time.Now())
	tid, _, _ := st.CreateToken(tctx, "alex", "laptop", time.Now())
	code, _, ok, err := srv.newJoinCode(tctx, tid)
	if err != nil || !ok || !strings.HasPrefix(code, "BWJ-K3P-") {
		t.Fatalf("code %q %v %v", code, ok, err)
	}
	if route, _ := protocol.JoinCodeRoute(code); route != "K3P" {
		t.Fatalf("route %q", route)
	}
	join := func(c string) int {
		return httptestRecorder(srv.PublicHandler(), "POST", "/api/v1/join", `{"code":"`+c+`","check":true}`).Code
	}
	// The same secret without the route, or with another, is not this server's code.
	secret := strings.TrimPrefix(code, "BWJ-K3P-")
	if c := join("BWJ-" + secret); c != 404 {
		t.Fatalf("unrouted: %d", c)
	}
	if c := join("BWJ-ACME-" + secret); c != 404 {
		t.Fatalf("other route: %d", c)
	}
	if c := join(strings.ToLower(strings.ReplaceAll(code, "-", " "))); c != 200 {
		t.Fatalf("routed code as typed: %d", c)
	}

	// The default server makes and takes codes without a route, as before.
	def, err := New(Options{Store: st, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	code, _, _, _ = def.newJoinCode(tctx, tid)
	if route, ok := protocol.JoinCodeRoute(code); !ok || route != "" || len(code) != len("BWJ-XXXX-XXXX-XXXX") {
		t.Fatalf("default code %q", code)
	}
}

// The served install scripts differ from the repo's only in the marker
// line, which carries the server's address and whether it serves agent
// releases.
func TestServedInstallScripts(t *testing.T) {
	for _, name := range []string{"install-agent.sh", "install-agent.ps1"} {
		b, err := deploy.InstallScripts.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		marker := map[string]string{"install-agent.sh": servedLineSh, "install-agent.ps1": servedLinePS1}[name]
		if strings.Count(string(b), marker) != 1 {
			t.Fatalf("%s: want the marker line once: %s", name, marker)
		}
		got := string(fillServedLine(name, b, "https://bw.example.com:8443", true))
		var want string
		if name == "install-agent.sh" {
			want = "SERVED_BY='https://bw.example.com:8443' SERVED_DIST='1'  # filled in"
		} else {
			want = "$ServedBy = 'https://bw.example.com:8443'; $ServedDist = '1'  # filled in"
		}
		if !strings.Contains(got, want) {
			t.Fatalf("%s: no filled line %q", name, want)
		}
		// Put the marker back: the rest is byte for byte the repo's file.
		lines := strings.Split(got, "\n")
		for i, l := range lines {
			if strings.HasPrefix(l, want[:12]) {
				lines[i] = marker
			}
		}
		if strings.Join(lines, "\n") != string(b) {
			t.Fatalf("%s: served script differs beyond the marker line", name)
		}
		if g := fillServedLine(name, b, "https://bw.example.com", false); !strings.Contains(string(g), "'https://bw.example.com'") || strings.Contains(string(g), "Dist = '1'") || strings.Contains(string(g), "DIST='1'") {
			t.Fatalf("%s: dist flag set without releases", name)
		}
		// Anything that is not a plain http(s) address is never written in.
		for _, bad := range []string{"", "ftp://x", "https://x'; rm -rf ~; '", "https://a b", "https://u:p@x", "https://x/?q=1", "https://x/$(id)", "https://x/`id`"} {
			if g := fillServedLine(name, b, bad, true); !bytes.Equal(g, b) {
				t.Fatalf("%s: filled in %q", name, bad)
			}
		}
	}
}

// The address in the script: --public-url, else where the request came to.
func TestServedScriptAddress(t *testing.T) {
	scripts := fstest.MapFS{"install-agent.sh": {Data: []byte("#!/bin/sh\n" + servedLineSh + "\n")}, "install-agent.ps1": {Data: []byte(servedLinePS1 + "\n")}}
	for _, c := range []struct{ public, host, fwd, want string }{
		{"https://board.example.com", "10.0.0.5:8080", "", "SERVED_BY='https://board.example.com' SERVED_DIST=''"},
		{"", "10.0.0.5:8080", "", "SERVED_BY='http://10.0.0.5:8080' SERVED_DIST=''"},
		{"", "board.local", "https", "SERVED_BY='https://board.local' SERVED_DIST=''"},
		{"", "x'y", "", servedLineSh},
	} {
		f := newFixtureWith(t, func(cfg *Config) { cfg.PublicURL = c.public }, func(o *Options) { o.InstallScripts = scripts })
		req := httptest.NewRequest("GET", "/install.sh", nil)
		req.Host = c.host
		if c.fwd != "" {
			req.Header.Set("X-Forwarded-Proto", c.fwd)
		}
		rec := httptest.NewRecorder()
		f.srv.Handler().ServeHTTP(rec, req)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), c.want) {
			t.Fatalf("public %q host %q: %d %q, want %q", c.public, c.host, rec.Code, rec.Body.String(), c.want)
		}
	}
}
