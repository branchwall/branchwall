package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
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
