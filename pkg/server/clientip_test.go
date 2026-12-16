package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTrustedProxyClientIP(t *testing.T) {
	trusted, err := ParseTrustedProxies("127.0.0.1, 10.0.0.0/8 ,::1")
	if err != nil {
		t.Fatal(err)
	}
	f := TrustedProxyClientIP(trusted)
	for _, c := range []struct {
		remote string
		xff    []string
		want   string
	}{
		{"203.0.113.9:4000", nil, "203.0.113.9"},
		{"203.0.113.9:4000", []string{"1.1.1.1"}, "203.0.113.9"}, // untrusted peer: XFF ignored
		{"127.0.0.1:4000", nil, "127.0.0.1"},
		{"127.0.0.1:4000", []string{"198.51.100.7"}, "198.51.100.7"},
		{"[::1]:4000", []string{"198.51.100.7"}, "198.51.100.7"},
		{"127.0.0.1:4000", []string{"6.6.6.6, 198.51.100.7, 10.1.2.3"}, "198.51.100.7"}, // right-most untrusted
		{"127.0.0.1:4000", []string{"6.6.6.6", "198.51.100.7"}, "198.51.100.7"},         // several headers
		{"127.0.0.1:4000", []string{"10.0.0.5, 10.0.0.6"}, "10.0.0.5"},                  // all trusted: left-most
		{"127.0.0.1:4000", []string{"6.6.6.6, garbage, 10.0.0.6"}, "10.0.0.6"},          // stop at junk
		{"127.0.0.1:4000", []string{"198.51.100.7:1234"}, "198.51.100.7"},
		{"127.0.0.1:4000", []string{"[2001:db8::1]:443"}, "2001:db8::1"},
		{"[::ffff:127.0.0.1]:4000", []string{"198.51.100.7"}, "198.51.100.7"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		for _, v := range c.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := f(r); got != c.want {
			t.Errorf("%s %q: got %s, want %s", c.remote, c.xff, got, c.want)
		}
	}
	none := TrustedProxyClientIP(nil)
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:1"
	r.Header.Set("X-Forwarded-For", "1.2.3.4")
	if got := none(r); got != "127.0.0.1" {
		t.Errorf("no trusted proxies: %s", got)
	}
	for _, bad := range []string{"10.0.0.0/33", "example.com", "1.2.3"} {
		if _, err := ParseTrustedProxies(bad); err == nil {
			t.Errorf("ParseTrustedProxies(%q) accepted", bad)
		}
	}
}

// Behind a trusted proxy, clients get a sign-in limit each; without the
// setting they share the proxy's.
func TestSignInLimitPerClientBehindProxy(t *testing.T) {
	for _, trusted := range []bool{false, true} {
		f := newFixture(t, func(c *Config) {
			if trusted {
				c.TrustedProxies, _ = ParseTrustedProxies("127.0.0.1,::1")
			}
		})
		login := func(client string) int {
			req, _ := http.NewRequest("POST", f.ts.URL+"/admin/api/login", strings.NewReader(`{"password":"wrong"}`))
			req.Header.Set("X-Branchwall", "1")
			req.Header.Set("X-Forwarded-For", client)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			return resp.StatusCode
		}
		for range 5 {
			login("198.51.100.1")
		}
		if code := login("198.51.100.1"); code != 429 {
			t.Fatalf("trusted=%v: 6th attempt from one client: %d", trusted, code)
		}
		code := login("198.51.100.2")
		if trusted && code != 401 {
			t.Fatalf("another client behind a trusted proxy: %d, want 401", code)
		}
		if !trusted && code != 429 {
			t.Fatalf("without trusted proxies the proxy is one client: %d, want 429", code)
		}
	}
}

func TestOptionsClientIP(t *testing.T) {
	st, err := openTestStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var seen string
	srv, err := New(Options{Store: st, Logger: quietLog(), ClientIP: func(r *http.Request) string { return r.Header.Get("X-Real-IP") }})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.withClientIP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = ClientIP(r) }))
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Real-IP", "192.0.2.44")
	h.ServeHTTP(httptest.NewRecorder(), r)
	if seen != "192.0.2.44" {
		t.Fatalf("ClientIP = %q", seen)
	}
}

func TestParseConfigTrustedProxies(t *testing.T) {
	noEnv := func(string) string { return "" }
	c, err := ParseConfig(nil, noEnv, io.Discard)
	if err != nil || len(c.TrustedProxies) != 0 {
		t.Fatalf("default: %v %v", c.TrustedProxies, err)
	}
	env := map[string]string{"BRANCHWALL_TRUSTED_PROXIES": "127.0.0.1,::1"}
	c, err = ParseConfig(nil, func(k string) string { return env[k] }, io.Discard)
	if err != nil || len(c.TrustedProxies) != 2 || c.TrustedProxies[0].String() != "127.0.0.1/32" {
		t.Fatalf("env: %v %v", c.TrustedProxies, err)
	}
	if _, err := ParseConfig([]string{"--trusted-proxies", "nope"}, noEnv, io.Discard); err == nil {
		t.Fatal("bad --trusted-proxies accepted")
	}
}
