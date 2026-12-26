package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDisplays is a Displays over a map of credential -> display ID.
type fakeDisplays struct {
	mu    sync.Mutex
	creds map[string]string
	err   error
	seen  map[string]int // display ID -> lookups
	asked []string       // every credential asked about
	ws    []string       // WorkspaceFrom of every lookup
	pair  string         // PairURL; "" = none
}

func newFakeDisplays(creds map[string]string) *fakeDisplays {
	return &fakeDisplays{creds: creds, seen: map[string]int{}}
}

func (d *fakeDisplays) Display(ctx context.Context, cred string) (string, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked = append(d.asked, cred)
	d.ws = append(d.ws, WorkspaceFrom(ctx))
	if d.err != nil {
		return "", false, d.err
	}
	id, ok := d.creds[cred]
	if ok {
		d.seen[id]++
	}
	return id, ok, nil
}

func (d *fakeDisplays) revoke(cred string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.creds, cred)
}

func (d *fakeDisplays) setErr(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.err = err
}

func (d *fakeDisplays) lookups(id string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.seen[id]
}

func (d *fakeDisplays) wasAsked(cred string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range d.asked {
		if c == cred {
			return true
		}
	}
	return false
}

// pairingDisplays adds DisplayPairer.
type pairingDisplays struct{ *fakeDisplays }

func (d pairingDisplays) PairURL(r *http.Request) string { return d.pair }

func displayFixture(t *testing.T, d Displays, mod func(*Config)) *fixture {
	t.Helper()
	return newFixtureWith(t, mod, func(o *Options) { o.Displays = d })
}

func get(t *testing.T, c *http.Client, url string) (int, string, *http.Response) {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, string(b), resp
}

func TestDisplaysReplaceTheTVKey(t *testing.T) {
	d := newFakeDisplays(map[string]string{"kitchen-secret": "d1", "lobby-secret": "d2"})
	f := displayFixture(t, d, func(c *Config) { c.TVKey = "the-old-tv-key" })

	for _, p := range []string{"/api/v1/state", "/tv/", "/api/v1/state?key=nope", "/api/v1/state?key=the-old-tv-key"} {
		if r, _ := f.do("GET", p, "", ""); r.StatusCode != 401 {
			t.Errorf("%s: %d, want 401", p, r.StatusCode)
		}
	}
	// A credential that is too long is refused without asking.
	long := strings.Repeat("x", maxTVCredential+1)
	if r, _ := f.do("GET", "/api/v1/state?key="+long, "", ""); r.StatusCode != 401 || d.wasAsked(long) {
		t.Errorf("long credential: %d, asked %v", r.StatusCode, d.wasAsked(long))
	}

	// ?key= with a display credential opens the page and sets the cookie,
	// which then carries it.
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	code, body, _ := get(t, c, f.ts.URL+"/?key=kitchen-secret")
	if code != 200 || !strings.Contains(body, "<title>tv</title>") {
		t.Fatalf("tv with a display link: %d %s", code, body)
	}
	if code, _, _ := get(t, c, f.ts.URL+"/api/v1/state"); code != 200 {
		t.Fatalf("state with the cookie: %d", code)
	}
	if d.lookups("d1") < 2 {
		t.Errorf("lookups of d1: %d", d.lookups("d1"))
	}
	for _, ws := range d.ws {
		if ws != DefaultWorkspace {
			t.Fatalf("lookup without the workspace: %q", ws)
		}
	}
	// Revoked: the cookie stops working and is dropped.
	d.revoke("kitchen-secret")
	code, _, resp := get(t, c, f.ts.URL+"/api/v1/state")
	if code != 401 {
		t.Fatalf("revoked display: %d", code)
	}
	if ck := resp.Cookies(); len(ck) != 1 || ck[0].Name != "bw_tv" || ck[0].MaxAge >= 0 {
		t.Errorf("stale cookie not dropped: %v", ck)
	}
	// Scripts stay open (no names in them).
	if r, _ := f.do("GET", "/tv/app.js", "", ""); r.StatusCode == 401 {
		t.Error("scripts behind the display guard")
	}
	// So are the fonts (the Ledger style's), with their type; other files are not.
	if r, _ := f.do("GET", "/tv/fonts/f.woff2", "", ""); r.StatusCode != 200 || r.Header.Get("Content-Type") != "font/woff2" {
		t.Errorf("font: %d %q", r.StatusCode, r.Header.Get("Content-Type"))
	}
	if r, _ := f.do("GET", "/tv/secret.json", "", ""); r.StatusCode != 401 {
		t.Errorf("other files under /tv/ open without a key: %d", r.StatusCode)
	}
	if r, _ := f.do("GET", "/tv/fonts/../secret.json", "", ""); r.StatusCode == 200 {
		t.Errorf("a path out of fonts/ got through: %d", r.StatusCode)
	}
	// No TV key warning: displays have their own credentials.
	for _, w := range f.srv.securityWarnings() {
		if strings.HasPrefix(w.ID, "tv-key") {
			t.Errorf("warning with Displays set: %v", w)
		}
	}
}

func TestDisplayErrors(t *testing.T) {
	d := newFakeDisplays(map[string]string{"s": "d1"})
	f := displayFixture(t, d, nil)
	d.setErr(fmt.Errorf("%w: db down", ErrUnavailable))
	r, _ := f.do("GET", "/api/v1/state?key=s", "", "")
	if r.StatusCode != 503 || r.Header.Get("Retry-After") == "" {
		t.Fatalf("outage: %d", r.StatusCode)
	}
	d.setErr(&UserError{Status: http.StatusForbidden, Msg: "this workspace is suspended"})
	if r, body := f.do("GET", "/api/v1/state?key=s", "", ""); r.StatusCode != 403 || !strings.Contains(body, "suspended") {
		t.Fatalf("user error: %d %s", r.StatusCode, body)
	}
}

func TestDisplayGuessesLimited(t *testing.T) {
	d := newFakeDisplays(map[string]string{"right": "d1"})
	f := newFixtureWith(t, nil, func(o *Options) {
		o.Displays = d
		o.ClientIP = func(r *http.Request) string { return r.Header.Get("X-Test-IP") }
	})
	for i := 0; i < tvKeyFailuresPerMinute; i++ {
		if c := f.from("192.0.2.9", "GET", fmt.Sprintf("/api/v1/state?key=guess%d", i), "", nil); c != 401 {
			t.Fatalf("guess %d: %d", i, c)
		}
	}
	if c := f.from("192.0.2.9", "GET", "/api/v1/state?key=right", "", nil); c != 429 {
		t.Fatalf("after the guesses: %d", c)
	}
	if d.wasAsked("right") {
		t.Error("a blocked address still reached Displays")
	}
	if c := f.from("192.0.2.10", "GET", "/api/v1/state?key=right", "", nil); c != 200 {
		t.Fatalf("another address: %d", c)
	}
}

func TestDisconnectDisplay(t *testing.T) {
	d := newFakeDisplays(map[string]string{"a": "d1", "b": "d2"})
	f := displayFixture(t, d, nil)
	chA, _ := openStream(t, f.ts.URL+"/api/v1/stream?key=a")
	chA2, _ := openStream(t, f.ts.URL+"/api/v1/stream?key=a")
	chB, _ := openStream(t, f.ts.URL+"/api/v1/stream?key=b")
	next(t, chA)
	next(t, chA2)
	next(t, chB)
	if n := f.srv.DisconnectDisplay("d1"); n != 2 {
		t.Fatalf("ended %d streams, want 2", n)
	}
	for _, ch := range []chan string{chA, chA2} {
		waitClosed(t, ch)
	}
	if f.srv.DisconnectDisplay("") != 0 || f.srv.DisconnectDisplay("d1") != 0 {
		t.Error("ended streams twice, or for no display")
	}
	// d2's stream lives on.
	f.srv.settingsChanged()
	next(t, chB)
}

func waitClosed(t *testing.T, ch chan string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("stream still open")
		}
	}
}

// TestDisplayRecheck: an open stream whose display is revoked elsewhere
// (no DisconnectDisplay) ends at the next re-check; a failing lookup
// keeps it open.
func TestDisplayRecheck(t *testing.T) {
	st, err := openTestStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	d := newFakeDisplays(map[string]string{"a": "d1", "b": "d2"})
	srv, err := New(Options{Store: st, Displays: d, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	srv.recheck = 30 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	srv.Start(ctx)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { cancel(); ts.Close() }) // after the streams' own cleanups

	chA, _ := openStream(t, ts.URL+"/api/v1/stream?key=a")
	chB, _ := openStream(t, ts.URL+"/api/v1/stream?key=b")
	next(t, chA)
	next(t, chB)
	before := d.lookups("d2")
	d.setErr(fmt.Errorf("%w: blip", ErrUnavailable))
	time.Sleep(150 * time.Millisecond)
	d.setErr(nil)
	d.revoke("a")
	waitClosed(t, chA)
	// b is re-checked (last seen) and stays.
	deadline := time.Now().Add(5 * time.Second)
	for d.lookups("d2") <= before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if d.lookups("d2") <= before {
		t.Fatal("open stream never re-checked")
	}
	select {
	case _, ok := <-chB:
		if !ok {
			t.Fatal("b's stream ended")
		}
	case <-time.After(200 * time.Millisecond):
	}
}

func TestDisplayPairURL(t *testing.T) {
	d := pairingDisplays{newFakeDisplays(map[string]string{"s": "d1"})}
	d.pair = "/pair"
	f := displayFixture(t, d, nil)
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	code, _, resp := get(t, noFollow, f.ts.URL+"/tv/")
	if code != 303 || resp.Header.Get("Location") != "/pair" {
		t.Fatalf("unpaired TV page: %d %q", code, resp.Header.Get("Location"))
	}
	if code, _, _ := get(t, noFollow, f.ts.URL+"/tv/?key=wrong"); code != 303 {
		t.Fatalf("wrong credential on the TV page: %d", code)
	}
	for _, p := range []string{"/api/v1/state", "/api/v1/stream"} {
		if code, _, _ := get(t, noFollow, f.ts.URL+p); code != 401 {
			t.Errorf("%s: %d, want 401", p, code)
		}
	}
	if code, _, _ := get(t, noFollow, f.ts.URL+"/tv/?key=s"); code != 200 {
		t.Fatalf("paired: %d", code)
	}
}

func TestSetTVCookie(t *testing.T) {
	d := newFakeDisplays(map[string]string{"link-secret": "d1"})
	f := displayFixture(t, d, nil)
	// An embedder's display link route: set the cookie, then go to /tv/.
	mux := http.NewServeMux()
	mux.HandleFunc("GET /d/{secret}", func(w http.ResponseWriter, r *http.Request) {
		SetTVCookie(w, r.PathValue("secret"), r.TLS != nil)
		http.Redirect(w, r, "/tv/", http.StatusSeeOther)
	})
	mux.Handle("/", f.srv.Handler())
	ts := httptest.NewServer(mux)
	defer ts.Close()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	code, body, resp := get(t, c, ts.URL+"/d/link-secret")
	if code != 200 || !strings.Contains(body, "<title>tv</title>") || resp.Request.URL.RawQuery != "" {
		t.Fatalf("display link: %d %q", code, resp.Request.URL)
	}
}

func TestTVPassWithDisplays(t *testing.T) {
	d := newFakeDisplays(map[string]string{"s": "d1"})
	f := displayFixture(t, d, nil)
	a := newAdmin(f)
	if code, _ := a.do("POST", "login", `{"password":"hunter2"}`, true); code != 204 {
		t.Fatal("login")
	}
	if code, _ := a.do("POST", "tv-pass", "", true); code != 204 {
		t.Fatal("tv-pass")
	}
	if code, _, _ := get(t, a.c, f.ts.URL+"/tv/"); code != 200 {
		t.Fatalf("tv with a preview pass: %d", code)
	}
	for _, c := range d.asked {
		if strings.HasPrefix(c, previewPassPrefix) {
			t.Fatal("a preview pass was sent to Displays")
		}
	}
	// A made-up pass does not work, and an old one expires.
	if r, _ := f.do("GET", "/api/v1/state?key="+previewPassPrefix+"00", "", ""); r.StatusCode != 401 {
		t.Fatalf("forged pass: %d", r.StatusCode)
	}
	f.clk.Add(previewPassTTL + time.Second)
	if code, _, _ := get(t, a.c, f.ts.URL+"/api/v1/state"); code != 401 {
		t.Fatalf("expired pass: %d", code)
	}
}
