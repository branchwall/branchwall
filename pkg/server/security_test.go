package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

func TestRevokedTokenSessionsLeave(t *testing.T) {
	f := newFixture(t, nil)
	if r, b := f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON("tool", f.clk.Now(), `,"repo":"github.com/acme/app"`))); r.StatusCode != 202 {
		t.Fatalf("events: %d %s", r.StatusCode, b)
	}
	if f.srv.engine.Len() != 1 {
		t.Fatal("no session")
	}
	people, err := f.store.People(tctx)
	if err != nil {
		t.Fatal(err)
	}
	a := signedIn(t, f)
	if code, _ := a.do("DELETE", "tokens/"+people[0].Tokens[0].ID, "", true); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	if n := f.srv.engine.Len(); n != 0 {
		t.Fatalf("revoked token's session still live (%d)", n)
	}
}

func TestFrameProtectionHeaders(t *testing.T) {
	f := newFixture(t, nil)
	for _, p := range []string{"/tv/", "/settings/", "/api/v1/state", "/healthz"} {
		r, _ := f.do("GET", p, "", "")
		if got := r.Header.Get("X-Frame-Options"); got != "SAMEORIGIN" {
			t.Errorf("%s: X-Frame-Options %q", p, got)
		}
		csp := r.Header.Get("Content-Security-Policy")
		if !strings.Contains(csp, "frame-ancestors 'self'") {
			t.Errorf("%s: CSP %q", p, csp)
		}
		if p == "/settings/" && !strings.Contains(csp, "default-src 'self'") {
			t.Errorf("settings CSP %q", csp)
		}
	}
}

// ipFixture is a fixture whose client address comes from X-Test-IP.
func ipFixture(t *testing.T, mod func(*Config)) *fixture {
	t.Helper()
	return newFixtureWith(t, mod, func(o *Options) {
		o.ClientIP = func(r *http.Request) string { return r.Header.Get("X-Test-IP") }
	})
}

func (f *fixture) from(ip, method, path, body string, hdr map[string]string) int {
	f.t.Helper()
	req, _ := http.NewRequest(method, f.ts.URL+path, strings.NewReader(body))
	req.Header.Set("X-Test-IP", ip)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	io.Copy(io.Discard, r.Body)
	r.Body.Close()
	return r.StatusCode
}

func TestRateKey(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.7":                 "192.0.2.7",
		"::ffff:192.0.2.7":          "192.0.2.7",
		"2001:db8:1:2:aaaa::1":      "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff:ffff::9": "2001:db8:1:2::/64",
		"2001:db8:1:3::1":           "2001:db8:1:3::/64",
		"fe80::1%eth0":              "fe80::/64",
		"not an address":            "not an address",
	} {
		if got := rateKey(in); got != want {
			t.Errorf("rateKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSignInLimitsIPv6AndGlobal(t *testing.T) {
	f := ipFixture(t, nil)
	csrf := map[string]string{"X-Branchwall": "1"}
	login := func(ip, pw string) int { return f.from(ip, "POST", "/admin/api/login", `{"password":"`+pw+`"}`, csrf) }
	// A new address in the same /64 for every try: still 5 a minute.
	codes := []int{}
	for i := 0; i < 7; i++ {
		codes = append(codes, login(fmt.Sprintf("2001:db8:0:1::%x", i+1), "wrong"))
	}
	if codes[4] != 401 || codes[5] != 429 || codes[6] != 429 {
		t.Fatalf("IPv6 rotation within a /64: %v", codes)
	}
	// Many addresses: at most 30 wrong passwords a minute overall, then
	// even the right one waits.
	n401 := 5
	for i := 0; i < 40; i++ {
		if login(fmt.Sprintf("198.51.100.%d", i), "wrong") == 401 {
			n401++
		}
	}
	if n401 != signInFailuresPerMinute {
		t.Fatalf("%d wrong passwords got through, want %d", n401, signInFailuresPerMinute)
	}
	if c := login("203.0.113.1", "hunter2"); c != 429 {
		t.Fatalf("right password during the global cap: %d", c)
	}
	f.clk.Add(time.Minute)
	if c := login("203.0.113.1", "hunter2"); c != 204 {
		t.Fatalf("right password a minute later: %d", c)
	}
}

func TestJoinGlobalCountsFailuresOnly(t *testing.T) {
	f := ipFixture(t, nil)
	join := func(ip, code string) int {
		return f.from(ip, "POST", "/api/v1/join", `{"code":"`+code+`","check":true}`, nil)
	}
	// Good codes from many addresses never fill the global bucket.
	people, _ := f.store.People(tctx)
	code, _, ok, err := f.srv.newJoinCode(tctx, people[0].Tokens[0].ID)
	if err != nil || !ok {
		t.Fatal(err)
	}
	for i := 0; i < 2*DefaultLimits().JoinGlobalPerMinute; i++ {
		if c := join(fmt.Sprintf("10.0.%d.%d", i/200, i%200), code); c != 200 {
			t.Fatalf("good code %d: %d", i, c)
		}
	}
	// Bad ones do, from any address, IPv6 /64s too.
	bad := "BWJ-AAAA-AAAA-AAAA"
	for i := 0; i < DefaultLimits().JoinGlobalPerMinute; i++ {
		if c := join(fmt.Sprintf("2001:db8:%x::1", i), bad); c != 404 && c != 400 {
			t.Fatalf("bad code %d: %d", i, c)
		}
	}
	if c := join("192.0.2.1", code); c != 429 {
		t.Fatalf("after the failure cap: %d", c)
	}
	// Per address, an IPv6 /64 is one address.
	f.clk.Add(time.Hour)
	for i := 0; i < DefaultLimits().JoinPerMinute; i++ {
		join(fmt.Sprintf("2001:db8:9:9::%x", i+1), code)
	}
	if c := join("2001:db8:9:9::ffff", code); c != 429 {
		t.Fatalf("per-/64 limit: %d", c)
	}
}

func TestTVKeyFailuresLimited(t *testing.T) {
	f := ipFixture(t, func(c *Config) { c.TVKey = "correct-horse-battery" })
	state := func(ip, key string) int { return f.from(ip, "GET", "/api/v1/state?key="+key, "", nil) }
	if c := f.from("192.0.2.1", "GET", "/api/v1/state", "", nil); c != 401 {
		t.Fatalf("no key: %d", c)
	}
	for i := 0; i < tvKeyFailuresPerMinute; i++ {
		if c := state(fmt.Sprintf("2001:db8::%x", i+1), fmt.Sprintf("guess%d", i)); c != 401 {
			t.Fatalf("guess %d: %d", i, c)
		}
	}
	// The /64 is used up, even for the right key; other addresses are not.
	if c := state("2001:db8::ffff", "correct-horse-battery"); c != 429 {
		t.Fatalf("after %d wrong keys: %d", tvKeyFailuresPerMinute, c)
	}
	if c := state("192.0.2.1", "correct-horse-battery"); c != 200 {
		t.Fatalf("another address: %d", c)
	}
	// Requests without a key do not count, and are not blocked as guesses.
	for i := 0; i < 2*tvKeyFailuresPerMinute; i++ {
		f.from("192.0.2.2", "GET", "/api/v1/state", "", nil)
	}
	if c := state("192.0.2.2", "correct-horse-battery"); c != 200 {
		t.Fatalf("keyless requests counted as wrong keys: %d", c)
	}
	f.clk.Add(time.Minute)
	if c := state("2001:db8::1", "correct-horse-battery"); c != 200 {
		t.Fatalf("a minute later: %d", c)
	}
}

func TestStreamsPerClient(t *testing.T) {
	f := ipFixture(t, nil)
	open := func(ip string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest("GET", f.ts.URL+"/api/v1/stream", nil)
		req.Header.Set("X-Test-IP", ip)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if r.StatusCode != 200 {
			t.Fatalf("stream from %s: %d", ip, r.StatusCode)
		}
		t.Cleanup(func() { r.Body.Close() })
		return r
	}
	per := DefaultLimits().MaxStreamsPerClient
	var mine []*http.Response
	for i := 0; i <= per; i++ { // one more than allowed, each from a new address in one /64
		mine = append(mine, open(fmt.Sprintf("2001:db8::%x", i+1)))
	}
	other := open("192.0.2.9")
	// The oldest stream of that client is ended; the rest stay.
	done := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, mine[0].Body); done <- err }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the client's oldest stream was not closed")
	}
	if n := f.srv.hub.count(); n != per+1 {
		t.Fatalf("live streams %d, want %d (%d of the client's and 1 other)", n, per+1, per)
	}
	_ = other
}

func TestSecureCookieTrust(t *testing.T) {
	login := func(f *fixture, xfp string) bool {
		t.Helper()
		req, _ := http.NewRequest("POST", f.ts.URL+"/admin/api/login", strings.NewReader(`{"password":"hunter2"}`))
		req.Header.Set("X-Branchwall", "1")
		if xfp != "" {
			req.Header.Set("X-Forwarded-Proto", xfp)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 204 {
			t.Fatalf("login: %d", r.StatusCode)
		}
		return strings.Contains(r.Header.Get("Set-Cookie"), "Secure")
	}
	// Anyone's X-Forwarded-Proto is ignored...
	plain := newFixture(t, nil)
	if login(plain, "") || login(plain, "https") {
		t.Error("Secure on plain HTTP, or set by an untrusted X-Forwarded-Proto")
	}
	// ...a trusted proxy's is believed...
	proxied := newFixture(t, func(c *Config) { c.TrustedProxies, _ = ParseTrustedProxies("127.0.0.1,::1") })
	if login(proxied, "") || !login(proxied, "https") {
		t.Error("trusted proxy's X-Forwarded-Proto not followed")
	}
	// ...and an https public URL turns it on.
	public := newFixture(t, func(c *Config) { c.PublicURL = "https://branchwall.example.com" })
	if !login(public, "") {
		t.Error("Secure off with an https --public-url")
	}
}

func TestInvisibleCharactersStripped(t *testing.T) {
	f := newFixture(t, nil)
	// From agents: branch and folder.
	evs := batchJSON(
		eventJSON("tool", f.clk.Now(), `,"repo":"github.com/acme/app","branch":"feat/\u202ecod.exe"`),
		strings.Replace(eventJSON("tool", f.clk.Now(), `,"folder":"no\u200btes"`), hashA, hashB, 1),
	)
	if r, b := f.do("POST", "/api/v1/events", f.token, evs); r.StatusCode != 202 {
		t.Fatalf("events: %d %s", r.StatusCode, b)
	}
	// From the settings page: a person's name and a repo nickname.
	a := signedIn(t, f)
	if code, b := a.do("PUT", "people/alex", `{"name":"Al\u2067ex","color":"#4fb3ff"}`, true); code != 200 {
		t.Fatalf("put person: %d %s", code, b)
	}
	if code, b := a.do("PUT", "repos", `[{"id":"github.com/acme/app","nick":"Front\u200dend","trunk":""}]`, true); code != 200 {
		t.Fatalf("put repos: %d %s", code, b)
	}
	_, body := f.do("GET", "/api/v1/state", "", "")
	var st protocol.State
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		t.Fatal(err)
	}
	for _, r := range body {
		if protocol.Invisible(r) {
			t.Fatalf("state has %U: %s", r, body)
		}
	}
	if st.People["alex"].Name != "Alex" || st.Repos[0].Nick != "Frontend" || st.Repos[0].Sessions[0].Branch != "feat/cod.exe" || st.OddJobs[0].Folder != "notes" {
		t.Fatalf("state: %s", body)
	}

	// From GitHub: branch, tag and trunk-commit names, without touching
	// the source's own picture.
	g := protocol.RepoGit{
		Trunk:    "main",
		Branches: []protocol.Branch{{Name: "feat/\u2066x\u2069", Base: "main"}},
		Commits:  []protocol.Commit{{SHA: "abc1234", Branch: "feat/\u2066x\u2069"}},
		Tags:     []protocol.Tag{{Name: "v1\u200b.0"}},
	}
	c := visibleNames(g)
	if c.Branches[0].Name != "feat/x" || c.Commits[0].Branch != "feat/x" || c.Tags[0].Name != "v1.0" {
		t.Fatalf("visibleNames: %+v", c)
	}
	if g.Branches[0].Name != "feat/\u2066x\u2069" {
		t.Fatal("visibleNames changed the source's slices")
	}
}
