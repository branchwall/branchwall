package server

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestHostPolicy(t *testing.T) {
	p := newHostPolicy(Config{
		PublicURL:    "https://branchwall.example.ts.net:8443",
		Listen:       "board.office.lan:8080",
		AllowedHosts: []string{"tv.example.com", "*.corp.example"},
	})
	for host, want := range map[string]bool{
		"":                            true,
		"localhost":                   true,
		"localhost:8080":              true,
		"app.localhost":               true,
		"127.0.0.1:8080":              true,
		"10.1.2.3":                    true,
		"[::1]:8080":                  true,
		"[fd7a:115c:a1e0::1]":         true,
		"branchwall":                  true, // bare hostname (Docker, mDNS-less LAN)
		"branchwall:8080":             true,
		"branchwall.example.ts.net":   true, // --public-url, any port
		"BRANCHWALL.example.ts.net.":  true,
		"board.office.lan:8080":       true, // --listen
		"tv.example.com":              true,
		"a.corp.example":              true,
		"b.a.corp.example:443":        true,
		"corp.example":                false, // *.corp.example is the names under it
		"evil.example":                false,
		"evil.example:8080":           false,
		"tv.example.com.evil.example": false,
		"branchwall.example.ts.net.x": false,
	} {
		if got := p.allowed(host); got != want {
			t.Errorf("allowed(%q) = %v, want %v", host, got, want)
		}
	}
	if !newHostPolicy(Config{AllowedHosts: []string{"*"}}).allowed("anything.example") {
		t.Error(`"*" should allow any name`)
	}
}

func TestHostCheckRoutes(t *testing.T) {
	f := newFixture(t, func(c *Config) { c.AllowedHosts = []string{"tv.example.com"} })
	get := func(method, path, host, token string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(method, f.ts.URL+path, nil)
		req.Host = host
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, r.Body)
		r.Body.Close()
		return r
	}
	// A rebound name gets nothing a browser could read.
	for _, p := range []string{"/", "/api/v1/state", "/tv/", "/settings/", "/admin/api/me", "/admin/api/status", "/packs/any/pack.json"} {
		if r := get("GET", p, "evil.example", ""); r.StatusCode != http.StatusForbidden {
			t.Errorf("%s under evil.example: %d", p, r.StatusCode)
		}
	}
	// Known names, addresses and bare hostnames are served.
	for _, h := range []string{"tv.example.com", "127.0.0.1", "branchwall:8080", "localhost"} {
		if r := get("GET", "/api/v1/state", h, ""); r.StatusCode != 200 {
			t.Errorf("state under %s: %d", h, r.StatusCode)
		}
	}
	// The agent API, joins and health checks are not browser-facing.
	if r := get("GET", "/api/v1/whoami", "evil.example", f.token); r.StatusCode != 200 {
		t.Errorf("agent API under another name: %d", r.StatusCode)
	}
	if r := get("GET", "/healthz", "evil.example", ""); r.StatusCode != 200 {
		t.Errorf("healthz under another name: %d", r.StatusCode)
	}
	// The refusal names the flag.
	req, _ := http.NewRequest("GET", f.ts.URL+"/api/v1/state", nil)
	req.Host = "evil.example"
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if !strings.Contains(string(b), "--allowed-hosts") {
		t.Errorf("refusal does not name the flag: %s", b)
	}
}

func TestParseAllowedHosts(t *testing.T) {
	noEnv := func(string) string { return "" }
	c, err := ParseConfig([]string{"--allowed-hosts", " TV.example.com., *.ts.net "}, noEnv, io.Discard)
	if err != nil || !reflect.DeepEqual(c.AllowedHosts, []string{"tv.example.com", "*.ts.net"}) {
		t.Fatalf("flag: %v %v", c.AllowedHosts, err)
	}
	c, err = ParseConfig(nil, func(k string) string {
		if k == "BRANCHWALL_ALLOWED_HOSTS" {
			return "*"
		}
		return ""
	}, io.Discard)
	if err != nil || !reflect.DeepEqual(c.AllowedHosts, []string{"*"}) {
		t.Fatalf("env: %v %v", c.AllowedHosts, err)
	}
	for _, bad := range []string{"tv.example.com:8080", "https://tv.example.com", "a..b", "tv example", "*.example.*"} {
		if _, err := ParseConfig([]string{"--allowed-hosts", bad}, noEnv, io.Discard); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestSecurityWarnings(t *testing.T) {
	ids := func(f *fixture) []string {
		t.Helper()
		a := signedIn(t, f)
		code, body := a.do("GET", "status", "", false)
		if code != 200 {
			t.Fatalf("status: %d", code)
		}
		var st struct{ Security []securityWarning }
		if err := json.Unmarshal([]byte(body), &st); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, w := range st.Security {
			out = append(out, w.ID)
		}
		return out
	}
	// The fixture's password, hunter2, is short; there is no TV key.
	if got := ids(newFixture(t, nil)); !reflect.DeepEqual(got, []string{"tv-key-unset", "admin-password-short"}) {
		t.Errorf("warnings: %v", got)
	}
	short := newFixture(t, func(c *Config) { c.TVKey = "abc" })
	if got := ids(short); !reflect.DeepEqual(got, []string{"tv-key-short", "admin-password-short"}) {
		t.Errorf("warnings: %v", got)
	}
	f := newFixture(t, func(c *Config) { c.TVKey = "0123456789abcdef"; c.AdminPassword = "hunter2hunter2" })
	a := newAdmin(f)
	if code, _ := a.do("POST", "login", `{"password":"hunter2hunter2"}`, true); code != 204 {
		t.Fatal("login")
	}
	_, body := a.do("GET", "status", "", false)
	if !strings.Contains(body, `"security":[]`) {
		t.Errorf("no warnings expected: %s", body)
	}
}
