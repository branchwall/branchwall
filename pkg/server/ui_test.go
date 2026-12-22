package server

import (
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/branchwall/branchwall/web"
)

// TestSharedLook: the shared style sheet, theme script and mark are served at /ui/
// (outside the TV key, like the settings page), and the settings page
// links them relative to itself, so it works behind a sub-path proxy.
func TestSharedLook(t *testing.T) {
	srv, err := New(Options{Config: Config{AdminPassword: "pw", TVKey: "k"}, Store: newTestStore(), Static: web.FS, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	for path, ctype := range map[string]string{"/ui/branchwall.css": "text/css; charset=utf-8", "/ui/mark.svg": "image/svg+xml", "/ui/theme.js": "text/javascript; charset=utf-8"} {
		r, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(r.Body)
		r.Body.Close()
		want, _ := fs.ReadFile(web.FS, strings.TrimPrefix(path, "/"))
		if r.StatusCode != 200 || r.Header.Get("Content-Type") != ctype || string(body) != string(want) || r.Header.Get("ETag") == "" {
			t.Errorf("%s: %d %q etag %q, %d bytes", path, r.StatusCode, r.Header.Get("Content-Type"), r.Header.Get("ETag"), len(body))
		}
	}
	page, err := fs.ReadFile(web.FS, "settings/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<link rel="stylesheet" href="../ui/branchwall.css">`, `href="../ui/mark.svg"`, `<header class="top">`, `<footer class="site-foot">`,
		// The theme switch: its script in <head> (before the first paint), its control in the bar.
		`<script src="../ui/theme.js"></script>` + "\n</head>", `<div class="theme-switch" data-theme-switch hidden></div>`} {
		if !strings.Contains(string(page), want) {
			t.Errorf("settings page lacks %s", want)
		}
	}
	// Its CSP allows no inline style: nothing may rely on one.
	if strings.Contains(string(page), " style=") || strings.Contains(string(page), "<style") {
		t.Error("settings page has an inline style")
	}
}
