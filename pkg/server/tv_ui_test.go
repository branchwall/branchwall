package server

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/branchwall/branchwall/web"
)

// TestTVReplacedUI drives the real TV page in a browser
// (tools/uitest/tv-replaced.js): with Limits.OneStreamPerDisplay, a second
// screen on the same display replaces the page's stream. Opt-in, as it
// needs Node, playwright-core and Chrome:
//
//	BW_UI_TEST=1 NODE_PATH=<dir with playwright-core> BW_CHROME=<chrome> \
//	  [BW_UI_TV_ADDR=127.0.0.1:18620] [BW_UI_SHOTS=<dir>] go test ./pkg/server -run TVReplacedUI
func TestTVReplacedUI(t *testing.T) {
	if os.Getenv("BW_UI_TEST") != "1" {
		t.Skip("set BW_UI_TEST=1 (with NODE_PATH and BW_CHROME) to run the browser check")
	}
	node, err := exec.LookPath("node")
	if err != nil || os.Getenv("BW_CHROME") == "" {
		t.Fatal("needs node and BW_CHROME")
	}
	addr := os.Getenv("BW_UI_TV_ADDR")
	if addr == "" {
		addr = "127.0.0.1:18620"
	}
	const cred = "tv-ui-display-credential"
	srv, err := New(Options{
		Store: newTestStore(), Static: web.FS, Logger: quietLog(),
		Displays: newFakeDisplays(map[string]string{cred: "d1"}),
		Limits:   Limits{OneStreamPerDisplay: true},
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

	script, _ := filepath.Abs("../../tools/uitest/tv-replaced.js")
	args := []string{script, "--base", "http://" + addr, "--chrome", os.Getenv("BW_CHROME"), "--key", cred}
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
