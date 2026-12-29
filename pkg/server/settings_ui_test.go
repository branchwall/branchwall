package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/branchwall/branchwall/internal/releasetest"
	"github.com/branchwall/branchwall/pkg/protocol"
	"github.com/branchwall/branchwall/web"
)

// TestSettingsUpdatesUI drives the real settings page in a browser
// (tools/uitest/updates.js). Opt-in, as it needs Node, playwright-core and
// Chrome:
//
//	BW_UI_TEST=1 NODE_PATH=<dir with playwright-core> BW_CHROME=<chrome> \
//	  [BW_UI_ADDR=127.0.0.1:18610] [BW_UI_SHOTS=<dir>] go test ./pkg/server -run SettingsUpdatesUI
func TestSettingsUpdatesUI(t *testing.T) {
	if os.Getenv("BW_UI_TEST") != "1" {
		t.Skip("set BW_UI_TEST=1 (with NODE_PATH and BW_CHROME) to run the browser check")
	}
	node, err := exec.LookPath("node")
	if err != nil || os.Getenv("BW_CHROME") == "" {
		t.Fatal("needs node and BW_CHROME")
	}
	addr := os.Getenv("BW_UI_ADDR")
	if addr == "" {
		addr = "127.0.0.1:18610"
	}

	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v9.1.0","html_url":"https://github.com/branchwall/branchwall/releases/tag/v9.1.0"}`))
	}))
	defer feed.Close()

	dist := t.TempDir()
	key := releasetest.NewKey()
	for _, v := range []string{"v0.4.0", "v0.5.0"} {
		releasetest.Write(dist, v, map[string][]byte{
			"branchwall-agent_linux_amd64": []byte("l" + v), "branchwall-agent_darwin_arm64": []byte("d" + v),
			"branchwall-agent_windows_amd64.exe": []byte("w" + v)}, &key)
	}
	st := newTestStore()
	now := time.Now()
	st.UpsertPerson(tctx, "alex", "Alex", "#4fb3ff", now)
	st.UpsertPerson(tctx, "sam", "Sam", "#ff8a4f", now)
	laptop, _, _ := st.CreateToken(tctx, "alex", "laptop", now)
	desk, _, _ := st.CreateToken(tctx, "sam", "desktop", now)
	st.TouchAgent(tctx, laptop, "alex", protocol.AgentInfo{Version: "v0.5.0", OS: "linux", Arch: "amd64", Source: "official", Commit: "3f9c2a1b7d0e"}, now)
	st.TouchAgent(tctx, desk, "sam", protocol.AgentInfo{Version: "v0.4.0", OS: "darwin", Arch: "arm64", Source: "self-built"}, now)

	srv, err := New(Options{
		Config: Config{AdminPassword: "ui-test-pw", UpdateFeed: feed.URL, AgentDist: dist},
		Store:  st, Static: web.FS, Version: "v1.0.0", Logger: quietLog(),
		SettingsLinks: func(*http.Request) []SettingsLink {
			return []SettingsLink{{Label: "Billing and account", URL: "/account/"}, {Label: "Script", URL: "javascript:alert(1)"}}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv.dist.setVerifier(key.Verify)
	srv.feedFirst = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.Start(ctx)
	for deadline := time.Now().Add(5 * time.Second); srv.feed.available() == nil && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: srv.Handler()}
	go hs.Serve(ln)
	defer hs.Close()

	script, _ := filepath.Abs("../../tools/uitest/updates.js")
	args := []string{script, "--base", "http://" + addr, "--chrome", os.Getenv("BW_CHROME"), "--password", "ui-test-pw"}
	if d := os.Getenv("BW_UI_SHOTS"); d != "" {
		args = append(args, "--shots", d)
	}
	cmd := exec.Command(node, args...)
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("browser check failed: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}

// TestSettingsMarkersUI drives Display → Markers in a browser (tools/uitest/markers.js),
// on a server that offers only some marker kinds. Opt-in like TestSettingsUpdatesUI:
//
//	BW_UI_TEST=1 NODE_PATH=<dir with playwright-core> BW_CHROME=<chrome> \
//	  [BW_UI_ADDR2=127.0.0.1:18611] [BW_UI_SHOTS=<dir>] go test ./pkg/server -run SettingsMarkersUI
func TestSettingsMarkersUI(t *testing.T) {
	if os.Getenv("BW_UI_TEST") != "1" {
		t.Skip("set BW_UI_TEST=1 (with NODE_PATH and BW_CHROME) to run the browser check")
	}
	node, err := exec.LookPath("node")
	if err != nil || os.Getenv("BW_CHROME") == "" {
		t.Fatal("needs node and BW_CHROME")
	}
	addr := os.Getenv("BW_UI_ADDR2")
	if addr == "" {
		addr = "127.0.0.1:18611"
	}
	all := protocol.MarkerKinds
	var some []protocol.MarkerKind
	for _, k := range all {
		if k != protocol.MarkerWIP && k != protocol.MarkerConflict {
			some = append(some, k)
		}
	}
	srv, err := New(Options{
		Config: Config{AdminPassword: "ui-test-pw"},
		Store:  newTestStore(), Static: web.FS, Version: "v1.0.0", Logger: quietLog(),
		Limits: Limits{Markers: some},
	})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: srv.Handler()}
	go hs.Serve(ln)
	defer hs.Close()

	script, _ := filepath.Abs("../../tools/uitest/markers.js")
	args := []string{script, "--base", "http://" + addr, "--chrome", os.Getenv("BW_CHROME"), "--password", "ui-test-pw"}
	if d := os.Getenv("BW_UI_SHOTS"); d != "" {
		args = append(args, "--shots", d)
	}
	cmd := exec.Command(node, args...)
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("browser check failed: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}

// TestOSMarksUI drives Display → Workers → the operating system after a worker's name in a
// browser (tools/uitest/os-marks.js), and the TV page drawing each choice. Opt-in like
// TestSettingsUpdatesUI:
//
//	BW_UI_TEST=1 NODE_PATH=<dir with playwright-core> BW_CHROME=<chrome> \
//	  [BW_UI_OS_ADDR=127.0.0.1:18613] [BW_UI_SHOTS=<dir>] go test ./pkg/server -run OSMarksUI
func TestOSMarksUI(t *testing.T) {
	if os.Getenv("BW_UI_TEST") != "1" {
		t.Skip("set BW_UI_TEST=1 (with NODE_PATH and BW_CHROME) to run the browser check")
	}
	node, err := exec.LookPath("node")
	if err != nil || os.Getenv("BW_CHROME") == "" {
		t.Fatal("needs node and BW_CHROME")
	}
	addr := os.Getenv("BW_UI_OS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:18613"
	}
	srv, err := New(Options{
		Config: Config{AdminPassword: "ui-test-pw"},
		Store:  newTestStore(), Static: web.FS, Version: "v1.0.0", Logger: quietLog(),
	})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: srv.Handler()}
	go hs.Serve(ln)
	defer hs.Close()

	script, _ := filepath.Abs("../../tools/uitest/os-marks.js")
	args := []string{script, "--base", "http://" + addr, "--chrome", os.Getenv("BW_CHROME"), "--password", "ui-test-pw"}
	if d := os.Getenv("BW_UI_SHOTS"); d != "" {
		args = append(args, "--shots", d)
	}
	cmd := exec.Command(node, args...)
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("browser check failed: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}

// TestSettingsLedgerUI drives Display → Scene with the Ledger style in a browser
// (tools/uitest/ledger-settings.js): its theme and directions. Opt-in like the ones above:
//
//	BW_UI_TEST=1 NODE_PATH=<dir with playwright-core> BW_CHROME=<chrome> \
//	  [BW_UI_LEDGER_ADDR=127.0.0.1:18612] [BW_UI_SHOTS=<dir>] go test ./pkg/server -run SettingsLedgerUI
func TestSettingsLedgerUI(t *testing.T) {
	if os.Getenv("BW_UI_TEST") != "1" {
		t.Skip("set BW_UI_TEST=1 (with NODE_PATH and BW_CHROME) to run the browser check")
	}
	node, err := exec.LookPath("node")
	if err != nil || os.Getenv("BW_CHROME") == "" {
		t.Fatal("needs node and BW_CHROME")
	}
	addr := os.Getenv("BW_UI_LEDGER_ADDR")
	if addr == "" {
		addr = "127.0.0.1:18612"
	}
	srv, err := New(Options{
		Config: Config{AdminPassword: "ui-test-pw"},
		Store:  newTestStore(), Static: web.FS, Version: "v1.0.0", Logger: quietLog(),
	})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: srv.Handler()}
	go hs.Serve(ln)
	defer hs.Close()

	script, _ := filepath.Abs("../../tools/uitest/ledger-settings.js")
	args := []string{script, "--base", "http://" + addr, "--chrome", os.Getenv("BW_CHROME"), "--password", "ui-test-pw"}
	if d := os.Getenv("BW_UI_SHOTS"); d != "" {
		args = append(args, "--shots", d)
	}
	cmd := exec.Command(node, args...)
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("browser check failed: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}

// TestSettingsViewsUI drives the settings page's views and the TV page with
// ?view= in a browser (tools/uitest/views.js). Opt-in like the one above:
//
//	BW_UI_TEST=1 NODE_PATH=<dir with playwright-core> BW_CHROME=<chrome> \
//	  [BW_UI_VIEWS_ADDR=127.0.0.1:18390] [BW_UI_SHOTS=<dir>] go test ./pkg/server -run SettingsViewsUI
func TestSettingsViewsUI(t *testing.T) {
	if os.Getenv("BW_UI_TEST") != "1" {
		t.Skip("set BW_UI_TEST=1 (with NODE_PATH and BW_CHROME) to run the browser check")
	}
	node, err := exec.LookPath("node")
	if err != nil || os.Getenv("BW_CHROME") == "" {
		t.Fatal("needs node and BW_CHROME")
	}
	addr := os.Getenv("BW_UI_VIEWS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:18390"
	}
	st := newTestStore()
	now := time.Now()
	st.UpsertPerson(tctx, "alex", "Alex", "#4fb3ff", now)
	st.UpsertPerson(tctx, "sam", "Sam", "#ff8a4f", now)
	_, alex, _ := st.CreateToken(tctx, "alex", "laptop", now)
	_, sam, _ := st.CreateToken(tctx, "sam", "desktop", now)
	st.SetRepos(tctx, []RepoConfig{{ID: "github.com/acme/app", Nick: "Frontend"}, {ID: "github.com/acme/infra", Nick: "Infra"}, {ID: "github.com/acme/mobile", Nick: "Phone app"}})
	st.SetViews(tctx, []View{
		{Name: "platform", Repos: []string{"github.com/acme/app", "github.com/acme/infra"}},
		{Name: "mobile", Repos: []string{"github.com/acme/mobile"}},
	}, nil)
	srv, err := New(Options{Config: Config{AdminPassword: "ui-test-pw", DataDir: t.TempDir()}, Store: st, Static: web.FS, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.Start(ctx)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: srv.Handler()}
	go hs.Serve(ln)
	defer hs.Close()

	// Sessions in each repo and an odd job.
	for i, ev := range []struct{ token, where string }{
		{alex, `"repo":"github.com/acme/app","branch":"feat/login"`},
		{sam, `"repo":"github.com/acme/mobile","branch":"fix/push"`},
		{alex, `"repo":"github.com/acme/infra","branch":"feat/terraform"`},
		{sam, `"folder":"notes"`},
	} {
		body := fmt.Sprintf(`{"v":1,"events":[{"session":"%012x%052x","kind":"prompt","os":"linux","remote":false,"at":"%s",%s}]}`,
			0xbeef00+i, 0, time.Now().UTC().Format(time.RFC3339Nano), ev.where)
		req, _ := http.NewRequest("POST", "http://"+addr+"/api/v1/events", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+ev.token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 202 {
			t.Fatalf("event %d: %v %v", i, err, resp)
		}
		resp.Body.Close()
	}

	script, _ := filepath.Abs("../../tools/uitest/views.js")
	args := []string{script, "--base", "http://" + addr, "--chrome", os.Getenv("BW_CHROME"), "--password", "ui-test-pw"}
	if d := os.Getenv("BW_UI_SHOTS"); d != "" {
		args = append(args, "--shots", d)
	}
	cmd := exec.Command(node, args...)
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("browser check failed: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}

// TestThemeSwitchUI drives the theme switch (web/ui/theme.js: Device, Light,
// Dark) on the settings page and its sign-in view in a browser
// (tools/uitest/theme.js), with the device in light and in dark, and checks
// the TV page ignores a stored choice. Opt-in like the ones above:
//
//	BW_UI_TEST=1 NODE_PATH=<dir with playwright-core> BW_CHROME=<chrome> \
//	  [BW_UI_THEME_ADDR=127.0.0.1:18393] [BW_UI_SHOTS=<dir>] go test ./pkg/server -run ThemeSwitchUI
func TestThemeSwitchUI(t *testing.T) {
	if os.Getenv("BW_UI_TEST") != "1" {
		t.Skip("set BW_UI_TEST=1 (with NODE_PATH and BW_CHROME) to run the browser check")
	}
	node, err := exec.LookPath("node")
	if err != nil || os.Getenv("BW_CHROME") == "" {
		t.Fatal("needs node and BW_CHROME")
	}
	addr := os.Getenv("BW_UI_THEME_ADDR")
	if addr == "" {
		addr = "127.0.0.1:18393"
	}
	srv, err := New(Options{Config: Config{AdminPassword: "ui-test-pw", DataDir: t.TempDir()}, Store: newTestStore(), Static: web.FS, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.Start(ctx)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: srv.Handler()}
	go hs.Serve(ln)
	defer hs.Close()

	script, _ := filepath.Abs("../../tools/uitest/theme.js")
	args := []string{script, "--base", "http://" + addr, "--chrome", os.Getenv("BW_CHROME"), "--password", "ui-test-pw"}
	if d := os.Getenv("BW_UI_SHOTS"); d != "" {
		args = append(args, "--shots", d)
	}
	cmd := exec.Command(node, args...)
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("browser check failed: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}

// TestSettingsNavUI drives the settings page's sidebar, breadcrumbs, links to a
// page or section and narrow layout in a browser (tools/uitest/nav.js), with as
// many links from the embedder as fit. Opt-in like the ones above:
//
//	BW_UI_TEST=1 NODE_PATH=<dir with playwright-core> BW_CHROME=<chrome> \
//	  [BW_UI_NAV_ADDR=127.0.0.1:18394] [BW_UI_SHOTS=<dir>] go test ./pkg/server -run SettingsNavUI
func TestSettingsNavUI(t *testing.T) {
	if os.Getenv("BW_UI_TEST") != "1" {
		t.Skip("set BW_UI_TEST=1 (with NODE_PATH and BW_CHROME) to run the browser check")
	}
	node, err := exec.LookPath("node")
	if err != nil || os.Getenv("BW_CHROME") == "" {
		t.Fatal("needs node and BW_CHROME")
	}
	addr := os.Getenv("BW_UI_NAV_ADDR")
	if addr == "" {
		addr = "127.0.0.1:18394"
	}
	st := newTestStore()
	now := time.Now()
	st.UpsertPerson(tctx, "alex", "Alex", "#4fb3ff", now)
	st.CreateToken(tctx, "alex", "laptop", now)
	st.SetRepos(tctx, []RepoConfig{{ID: "github.com/acme/app", Nick: "Frontend"}, {ID: "github.com/acme/infra", Nick: "Infra"}})
	srv, err := New(Options{
		Config: Config{AdminPassword: "ui-test-pw", DataDir: t.TempDir()}, Store: st, Static: web.FS, Logger: quietLog(),
		SettingsLinks: func(*http.Request) []SettingsLink {
			return []SettingsLink{{Label: "Displays", URL: "/displays/"}, {Label: "Insights", URL: "/insights/"}, {Label: "GitHub access", URL: "/github/"},
				{Label: "Billing and account", URL: "/account/"}, {Label: "A label of exactly forty characters, yes", URL: "/long/"}, {Label: "Help", URL: "https://example.com/help"}}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.Start(ctx)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: srv.Handler()}
	go hs.Serve(ln)
	defer hs.Close()

	script, _ := filepath.Abs("../../tools/uitest/nav.js")
	args := []string{script, "--base", "http://" + addr, "--chrome", os.Getenv("BW_CHROME"), "--password", "ui-test-pw"}
	if d := os.Getenv("BW_UI_SHOTS"); d != "" {
		args = append(args, "--shots", d)
	}
	cmd := exec.Command(node, args...)
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("browser check failed: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}
