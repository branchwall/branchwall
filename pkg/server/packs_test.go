package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/branchwall/branchwall/pkg/protocol"
)

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// testPack returns the files of a pack with a worker and/or a rail scene.
func testPack(t *testing.T, id, name string, workers, scene bool) map[string][]byte {
	t.Helper()
	m := map[string]any{"format": 1, "id": id, "name": name}
	anim := map[string]any{"sheet": "s.png", "at": []int{0, 0}, "cell": []int{15, 12}, "frames": 2}
	if workers {
		m["workers"] = map[string]any{"pipes": map[string]any{"hammer": anim}}
	}
	if scene {
		m["scene"] = map[string]any{"rail": map[string]any{"station": anim}}
	}
	j, _ := json.Marshal(m)
	return map[string][]byte{"pack.json": j, "s.png": testPNG(t, 30, 12)}
}

func testZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for n, d := range files {
		w, _ := zw.Create(n)
		w.Write(d)
	}
	zw.Close()
	return b.Bytes()
}

// upload posts a zip to the admin API with the session cookie.
func (a *adminClient) upload(query string, zipData []byte) (int, string) {
	a.f.t.Helper()
	req, _ := http.NewRequest("POST", a.f.ts.URL+"/admin/api/packs"+query, bytes.NewReader(zipData))
	req.Header.Set("X-Branchwall", "1")
	req.Header.Set("Content-Type", "application/zip")
	resp, err := a.c.Do(req)
	if err != nil {
		a.f.t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, string(b)
}

func signedIn(t *testing.T, f *fixture) *adminClient {
	t.Helper()
	a := newAdmin(f)
	if code, _ := a.do("POST", "login", `{"password":"hunter2"}`, true); code != 204 {
		t.Fatalf("login: %d", code)
	}
	return a
}

func TestPacksAdminAPI(t *testing.T) {
	f := newFixture(t, nil)
	a := signedIn(t, f)

	if code, body := a.do("GET", "packs", "", false); code != 200 || strings.TrimSpace(body) != "[]" {
		t.Fatalf("empty list: %d %s", code, body)
	}
	z := testZip(t, testPack(t, "lumberjack", "Lumberjack", true, true))

	// CSRF header and content type are required.
	req, _ := http.NewRequest("POST", f.ts.URL+"/admin/api/packs", bytes.NewReader(z))
	req.Header.Set("Content-Type", "application/zip")
	if resp, _ := a.c.Do(req); resp.StatusCode != 403 {
		t.Fatalf("upload without CSRF header: %d", resp.StatusCode)
	}
	req, _ = http.NewRequest("POST", f.ts.URL+"/admin/api/packs", bytes.NewReader(z))
	req.Header.Set("X-Branchwall", "1")
	req.Header.Set("Content-Type", "text/plain")
	if resp, _ := a.c.Do(req); resp.StatusCode != 415 {
		t.Fatalf("upload as text/plain: %d", resp.StatusCode)
	}
	if code, _ := newAdmin(f).upload("", z); code != 401 {
		t.Fatalf("upload signed out: %d", code)
	}

	code, body := a.upload("", z)
	if code != 201 {
		t.Fatalf("upload: %d %s", code, body)
	}
	var in struct {
		ID, Name, Hash string
		Workers        bool
		Scene          []string
		Bytes          int64
		Files          []string
	}
	json.Unmarshal([]byte(body), &in)
	if in.ID != "lumberjack" || !in.Workers || len(in.Scene) != 1 || len(in.Hash) != 16 || in.Bytes == 0 || len(in.Files) != 2 {
		t.Fatalf("upload reply: %s", body)
	}

	// Same id again: 409 with the id, then replace.
	z2 := testZip(t, testPack(t, "lumberjack", "Lumberjack Two", true, false))
	code, body = a.upload("", z2)
	if code != 409 || !strings.Contains(body, `"id":"lumberjack"`) {
		t.Fatalf("conflict: %d %s", code, body)
	}
	code, body = a.upload("?replace=1", z2)
	if code != 201 || !strings.Contains(body, "Lumberjack Two") {
		t.Fatalf("replace: %d %s", code, body)
	}

	// A bad pack: 400 with a specific message.
	bad := testPack(t, "broken", "Broken", true, false)
	bad["pack.json"] = bytes.Replace(bad["pack.json"], []byte(`"frames":2`), []byte(`"frames":3`), 1)
	code, body = a.upload("", testZip(t, bad))
	if code != 400 || !strings.Contains(body, "workers.pipes.hammer: frame 3 runs past the right edge of s.png (30 px wide)") {
		t.Fatalf("bad pack: %d %s", code, body)
	}
	code, body = a.upload("", bytes.Repeat([]byte("x"), 9<<20))
	if code != 413 {
		t.Fatalf("oversize: %d %s", code, body)
	}

	// A broken folder copied in by hand shows up after a rescan, with its error.
	dir := filepath.Join(f.srv.cfg.DataDir, "packs", "handmade")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "pack.json"), []byte(`{"format":1,"id":"handmade","name":"H","colour":1}`), 0o644)
	code, body = a.do("POST", "packs/rescan", "", true)
	if code != 200 || !strings.Contains(body, `unknown key \"colour\"`) {
		t.Fatalf("rescan: %d %s", code, body)
	}
	code, body = a.do("GET", "packs", "", false)
	var list []map[string]any
	json.Unmarshal([]byte(body), &list)
	if code != 200 || len(list) != 2 || list[0]["id"] != "handmade" || list[0]["error"] == nil || list[1]["error"] != nil {
		t.Fatalf("list: %d %s", code, body)
	}
	// Only valid packs reach the state.
	st := getState(t, f)
	if len(st.Packs) != 1 || st.Packs[0].ID != "lumberjack" || st.Packs[0].Name != "Lumberjack Two" || !st.Packs[0].Workers {
		t.Fatalf("state packs: %+v", st.Packs)
	}

	if code, _ := a.do("DELETE", "packs/handmade", "", true); code != 204 {
		t.Fatalf("delete broken: %d", code)
	}
	if code, _ := a.do("DELETE", "packs/lumberjack", "", false); code != 403 {
		t.Fatalf("delete without CSRF: %d", code)
	}
	if code, _ := a.do("DELETE", "packs/lumberjack", "", true); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := a.do("DELETE", "packs/lumberjack", "", true); code != 404 {
		t.Fatalf("delete again: %d", code)
	}
	if code, _ := a.do("DELETE", "packs/..", "", true); code != 404 {
		t.Fatalf("delete ..: %d", code)
	}
	if st := getState(t, f); len(st.Packs) != 0 {
		t.Fatalf("state packs after delete: %+v", st.Packs)
	}
}

func TestPackFiles(t *testing.T) {
	f := newFixture(t, func(c *Config) { c.TVKey = "sekrit" })
	a := signedIn(t, f)
	files := testPack(t, "lumberjack", "Lumberjack", true, false)
	files["README.md"] = []byte("hello")
	code, body := a.upload("", testZip(t, files))
	if code != 201 {
		t.Fatalf("upload: %d %s", code, body)
	}
	var in struct{ Hash string }
	json.Unmarshal([]byte(body), &in)

	main := f.srv.Handler()
	get := func(h http.Handler, path, cookie, inm string) *http.Response {
		req := httptest.NewRequest("GET", path, nil)
		req.Host = "localhost"
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: tvCookie, Value: cookie})
		}
		if inm != "" {
			req.Header.Set("If-None-Match", inm)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Result()
	}
	resp := get(main, "/packs/lumberjack/s.png", "sekrit", "")
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !bytes.Equal(b, files["s.png"]) {
		t.Fatalf("png with the TV cookie: %d", resp.StatusCode)
	}
	for k, want := range map[string]string{
		"Content-Type":            "image/png",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox",
		"Cache-Control":           "private, no-cache",
		"ETag":                    `"` + in.Hash + `"`,
	} {
		if got := resp.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	resp = get(main, "/packs/lumberjack/pack.json", "sekrit", "")
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("pack.json: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if resp := get(main, "/packs/lumberjack/s.png", "sekrit", `"`+in.Hash+`"`); resp.StatusCode != 304 {
		t.Fatalf("If-None-Match: %d", resp.StatusCode)
	}
	// ?key= works too, as on the TV page's first load, and sets the cookie.
	if resp := get(main, "/packs/lumberjack/pack.json?key=sekrit", "", ""); resp.StatusCode != 200 || len(resp.Cookies()) != 1 {
		t.Fatalf("pack.json with ?key=: %d, %d cookies", resp.StatusCode, len(resp.Cookies()))
	}
	for _, p := range []string{"/packs/lumberjack/README.md", "/packs/lumberjack/nope.png", "/packs/other/s.png", "/packs/lumberjack/..%2fpack.json"} {
		if resp := get(main, p, "sekrit", ""); resp.StatusCode != 404 {
			t.Errorf("GET %s: %d, want 404", p, resp.StatusCode)
		}
	}

	// Without the key, or with a wrong one (another server's), every path
	// gets the same 401, whether the pack exists or not.
	for _, cookie := range []string{"", "another-servers-key"} {
		var first []byte
		for _, p := range []string{"/packs/lumberjack/pack.json", "/packs/lumberjack/s.png", "/packs/other/pack.json", "/packs/lumberjack/nope.png"} {
			resp := get(main, p, cookie, "")
			b, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != 401 || resp.Header.Get("ETag") != "" || bytes.Contains(b, []byte("Lumberjack")) {
				t.Errorf("GET %s with cookie %q: %d %s", p, cookie, resp.StatusCode, b)
			}
			if first == nil {
				first = b
			} else if !bytes.Equal(b, first) {
				t.Errorf("GET %s with cookie %q: body %q differs from %q", p, cookie, b, first)
			}
		}
	}
	if resp := get(main, "/packs/lumberjack/pack.json?key=another-servers-key", "", ""); resp.StatusCode != 401 {
		t.Errorf("pack.json with a wrong ?key=: %d", resp.StatusCode)
	}

	// A browser signed in to the settings page: the admin cookie is scoped
	// to /admin/api/, so it gets the TV cookie from tv-pass (as the page
	// does before loading worker pack previews), and then the files.
	a2 := signedIn(t, f)
	r2, err := a2.c.Get(f.ts.URL + "/packs/lumberjack/pack.json")
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if r2.StatusCode != 401 {
		t.Fatalf("pack.json with only the admin session: %d, want 401", r2.StatusCode)
	}
	if code, _ := a2.do("POST", "tv-pass", "", true); code != 204 {
		t.Fatalf("tv-pass: %d", code)
	}
	r2, err = a2.c.Get(f.ts.URL + "/packs/lumberjack/pack.json")
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if r2.StatusCode != 200 {
		t.Fatalf("pack.json after tv-pass: %d", r2.StatusCode)
	}
	// Not signed in: no tv-pass.
	if code, _ := newAdmin(f).do("POST", "tv-pass", "", true); code != 401 {
		t.Fatalf("tv-pass without a session: %d", code)
	}

	if resp := get(f.srv.PublicHandler(), "/packs/lumberjack/s.png", "sekrit", ""); resp.StatusCode != 404 {
		t.Errorf("pack file on the public listener: %d, want 404", resp.StatusCode)
	}
}

// A server's TV key opens only its own packs: the cookie of another
// server (another workspace in a hosted process) is refused.
func TestPackFilesOtherServersKey(t *testing.T) {
	fa := newFixture(t, func(c *Config) { c.TVKey = "key-of-server-a" })
	fb := newFixture(t, func(c *Config) { c.TVKey = "key-of-server-b" })
	for _, f := range []*fixture{fa, fb} {
		if code, body := signedIn(t, f).upload("", testZip(t, testPack(t, "lumberjack", "Lumberjack", true, false))); code != 201 {
			t.Fatalf("upload: %d %s", code, body)
		}
	}
	get := func(f *fixture, key string) int {
		req := httptest.NewRequest("GET", "/packs/lumberjack/pack.json", nil)
		req.Host = "localhost"
		req.AddCookie(&http.Cookie{Name: tvCookie, Value: key})
		rec := httptest.NewRecorder()
		f.srv.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	if code := get(fa, "key-of-server-a"); code != 200 {
		t.Fatalf("own key: %d", code)
	}
	if code := get(fb, "key-of-server-a"); code != 401 {
		t.Fatalf("server A's key on server B: %d, want 401", code)
	}
}

// Without a TV key the pack files are as open as the state (the server
// warns about that), but they still answer only to known host names.
func TestPackFilesNoTVKey(t *testing.T) {
	f := newFixture(t, func(c *Config) { c.AllowedHosts = []string{"tv.example.com"} })
	if code, body := signedIn(t, f).upload("", testZip(t, testPack(t, "lumberjack", "Lumberjack", true, false))); code != 201 {
		t.Fatalf("upload: %d %s", code, body)
	}
	for host, want := range map[string]int{"tv.example.com": 200, "evil.example": 403} {
		req := httptest.NewRequest("GET", "/packs/lumberjack/pack.json", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		f.srv.Handler().ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("pack.json under %s: %d, want %d", host, rec.Code, want)
		}
	}
}

// A worker or scene naming a pack that is later deleted falls back.
func TestPackWorkerAndSceneFallback(t *testing.T) {
	f := newFixture(t, nil)
	a := signedIn(t, f)
	if code, body := a.upload("", testZip(t, testPack(t, "lumberjack", "Lumberjack", true, false))); code != 201 {
		t.Fatalf("upload: %d %s", code, body)
	}
	if code, body := a.upload("", testZip(t, testPack(t, "seaside", "Seaside", false, true))); code != 201 {
		t.Fatalf("upload: %d %s", code, body)
	}
	resp, body := f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON("tool", f.clk.Now(), `,"repo":"github.com/acme/app"`)))
	if resp.StatusCode != 202 {
		t.Fatalf("events: %d %s", resp.StatusCode, body)
	}
	display := func(workers, scene string) (int, string) {
		return a.do("PUT", "display", `{"style":"rail","oddjobs":true,"nicks":true,"timezone":"","dim_from":"","dim_until":"","workers":{"claude-code":`+workers+`},"scene":`+scene+`}`, true)
	}
	// A scene-only pack is not a worker, a worker-only pack is not a scene.
	if code, _ := display(`"seaside"`, `""`); code != 400 {
		t.Errorf("scene pack as worker: %d, want 400", code)
	}
	if code, _ := display(`"bolt"`, `"lumberjack"`); code != 400 {
		t.Errorf("worker pack as scene: %d, want 400", code)
	}
	if code, _ := display(`"bolt"`, `"nope"`); code != 400 {
		t.Errorf("unknown scene: %d, want 400", code)
	}
	if code, b := display(`"lumberjack"`, `"seaside"`); code != 200 {
		t.Fatalf("display: %d %s", code, b)
	}
	st := getState(t, f)
	if w := st.Repos[0].Sessions[0].Worker; w != "lumberjack" {
		t.Fatalf("display pack worker = %q", w)
	}
	if st.Display.Scene != "seaside" {
		t.Fatalf("scene = %q", st.Display.Scene)
	}
	if code, b := a.do("PUT", "people/alex", `{"name":"Alex","color":"#4fb3ff","worker":"lumberjack"}`, true); code != 200 {
		t.Fatalf("person: %d %s", code, b)
	}
	people, _ := f.store.People(tctx)
	tok := people[0].Tokens[0].ID
	if code, b := a.do("PUT", "tokens/"+tok, `{"worker":"lumberjack"}`, true); code != 200 {
		t.Fatalf("token: %d %s", code, b)
	}
	if code, _ := a.do("PUT", "tokens/"+tok, `{"worker":"seaside"}`, true); code != 400 {
		t.Fatalf("token with a scene pack: %d, want 400", code)
	}
	// Person digby, token lumberjack: token wins; delete the pack and the
	// token's and display's choices fall through to the person.
	if code, _ := a.do("PUT", "people/alex", `{"name":"Alex","color":"#4fb3ff","worker":"digby"}`, true); code != 200 {
		t.Fatal("person")
	}
	if w := getState(t, f).Repos[0].Sessions[0].Worker; w != "lumberjack" {
		t.Fatalf("token pack worker = %q", w)
	}
	if code, _ := a.do("DELETE", "packs/lumberjack", "", true); code != 204 {
		t.Fatal("delete")
	}
	st = getState(t, f)
	if w := st.Repos[0].Sessions[0].Worker; w != "digby" {
		t.Fatalf("after delete, worker = %q, want the person's digby", w)
	}
	if st.Display.Workers[protocol.AgentClaudeCode] != "" {
		t.Fatalf("state display.workers still names the deleted pack: %v", st.Display.Workers)
	}
	// Clear the person: display named the deleted pack, so the agent default.
	if code, _ := a.do("PUT", "people/alex", `{"name":"Alex","color":"#4fb3ff","worker":""}`, true); code != 200 {
		t.Fatal("person")
	}
	if w := getState(t, f).Repos[0].Sessions[0].Worker; w != "peg" {
		t.Fatalf("fallback to default = %q, want peg", w)
	}
	if code, _ := a.do("DELETE", "packs/seaside", "", true); code != 204 {
		t.Fatal("delete")
	}
	if s := getState(t, f).Display.Scene; s != "" {
		t.Fatalf("scene after delete = %q, want built-in", s)
	}
}

func TestValidateDisplayScene(t *testing.T) {
	ps := packSet{
		"seaside": {ID: "seaside", Scene: []string{"rail"}},
		"lumber":  {ID: "lumber", Workers: true, Scene: []string{}},
	}
	for _, c := range []struct {
		scene string
		ok    bool
	}{{"", true}, {"seaside", true}, {"lumber", false}, {"nope", false}} {
		d := DefaultDisplay()
		d.Scene = c.scene
		if err := validateDisplay(d, ps); (err == nil) != c.ok {
			t.Errorf("scene %q: err = %v, want ok=%v", c.scene, err, c.ok)
		}
	}
	d := DefaultDisplay()
	d.Workers = map[protocol.Agent]string{"claude-code": "lumber"}
	if err := validateDisplay(d, ps); err != nil {
		t.Errorf("worker pack: %v", err)
	}
	d.Workers = map[protocol.Agent]string{"claude-code": "seaside"}
	if err := validateDisplay(d, ps); err == nil {
		t.Error("scene-only pack accepted as a worker")
	}
}

// With Options.Displays, pack files take a display's credential (or the
// settings page's preview pass), like the state; a revoked display's
// cookie and the old TV key are refused, and an unpaired request gets 401,
// never the pairing redirect.
func TestPackFilesWithDisplays(t *testing.T) {
	d := newFakeDisplays(map[string]string{"kitchen-secret": "d1"})
	d.pair = "https://example.com/pair"
	f := displayFixture(t, pairingDisplays{d}, func(c *Config) { c.TVKey = "the-old-tv-key" })
	a := signedIn(t, f)
	if code, body := a.upload("", testZip(t, testPack(t, "lumberjack", "Lumberjack", true, false))); code != 201 {
		t.Fatalf("upload: %d %s", code, body)
	}
	get := func(cookie string) int {
		req := httptest.NewRequest("GET", "/packs/lumberjack/pack.json", nil)
		req.Host = "localhost"
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: tvCookie, Value: cookie})
		}
		rec := httptest.NewRecorder()
		f.srv.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	for cookie, want := range map[string]int{"": 401, "kitchen-secret": 200, "the-old-tv-key": 401, "lobby-secret": 401} {
		if code := get(cookie); code != want {
			t.Errorf("cookie %q: %d, want %d", cookie, code, want)
		}
	}
	d.revoke("kitchen-secret")
	if code := get("kitchen-secret"); code != 401 {
		t.Errorf("revoked display: %d, want 401", code)
	}
	// The settings page's preview pass opens pack files too.
	if code, _ := a.do("POST", "tv-pass", "", true); code != 204 {
		t.Fatalf("tv-pass: %d", code)
	}
	r, err := a.c.Get(f.ts.URL + "/packs/lumberjack/pack.json")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatalf("pack.json with the preview pass: %d", r.StatusCode)
	}
}
