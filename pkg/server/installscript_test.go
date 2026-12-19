package server

import (
	"bytes"
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/branchwall/branchwall/internal/releasetest"
	"github.com/branchwall/branchwall/pkg/buildinfo"
	"github.com/branchwall/branchwall/pkg/protocol"
)

// installScriptFor returns deploy/install-agent.sh with the release key
// replaced by pub and, when github is not "", GitHub replaced by github (a
// fake), so tests never reach the real GitHub.
func installScriptFor(t *testing.T, pub []byte, github string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../deploy/install-agent.sh")
	if err != nil {
		t.Fatal(err)
	}
	for old, repl := range map[string]string{
		`RELEASE_KEY="` + buildinfo.ReleaseKey + `"`: `RELEASE_KEY="` + base64.StdEncoding.EncodeToString(pub) + `"`,
		`GITHUB="https://github.com"`:                `GITHUB="` + github + `"`,
	} {
		if github == "" && strings.HasPrefix(old, "GITHUB=") {
			continue
		}
		if bytes.Count(b, []byte(old)) != 1 {
			t.Fatalf("install-agent.sh has no single %s", old)
		}
		b = bytes.Replace(b, []byte(old), []byte(repl), 1)
	}
	return b
}

// fakeGitHub serves releases like github.com's download URLs
// (/branchwall/branchwall/releases/download/<version>/<file> and
// .../releases/latest/download/<file>) from root/<version>/<file>, over
// https with a certificate in the returned CA file (for CURL_CA_BUNDLE).
// mode: "ok", "down" (503 for everything) or "partial" (the binary, then
// 503 for checksums.txt).
func fakeGitHub(t *testing.T, root, latest string, mode *atomic.Value) (url, caFile string) {
	t.Helper()
	const prefix = "/branchwall/branchwall/releases/"
	gh := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m := mode.Load().(string)
		rest, ok := strings.CutPrefix(r.URL.Path, prefix)
		if !ok || m == "down" || (m == "partial" && strings.HasSuffix(rest, "/checksums.txt")) {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if f, ok := strings.CutPrefix(rest, "latest/download/"); ok {
			rest = latest + "/" + f
		} else if rest, ok = strings.CutPrefix(rest, "download/"); !ok {
			http.NotFound(w, r)
			return
		}
		if strings.Contains(rest, "..") {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(root, filepath.FromSlash(rest)))
	}))
	t.Cleanup(gh.Close)
	caFile = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: gh.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	return gh.URL, caFile
}

// installScriptTools skips the test when the script cannot run here, and
// returns the agent asset name for this machine.
func installScriptTools(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		// The fake GitHub needs curl to take its CA from CURL_CA_BUNDLE.
		t.Skip("sh script against a fake GitHub: linux only")
	}
	for _, tool := range []string{"sh", "curl", "sha256sum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	arch := map[string]string{"amd64": "amd64", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		t.Skip("no build for this CPU")
	}
	return protocol.AgentAssetName(runtime.GOOS, arch)
}

// A script served by a server with agent releases downloads from GitHub
// first and uses the server's copy only when GitHub fails, saying so. Both
// get the same checks; --from has no fallback.
func TestInstallScriptGitHubFirst(t *testing.T) {
	asset := installScriptTools(t)
	key, other := releasetest.NewKey(), releasetest.NewKey()
	binGH := releasetest.FakeAgent("v0.6.0", runtime.GOOS, "gh")
	binSrv := releasetest.FakeAgent("v0.5.0", runtime.GOOS, "server")

	// GitHub has v0.6.0 (the latest there); the server has v0.5.0.
	ghGood, ghBadSig := t.TempDir(), t.TempDir()
	releasetest.Write(ghGood, "v0.6.0", map[string][]byte{asset: binGH}, &key)
	releasetest.Write(ghBadSig, "v0.6.0", map[string][]byte{asset: binGH}, &other)
	mode, modeBad := &atomic.Value{}, &atomic.Value{}
	mode.Store("ok")
	modeBad.Store("ok")
	ghURL, ca := fakeGitHub(t, ghGood, "v0.6.0", mode)
	ghBadURL, caBad := fakeGitHub(t, ghBadSig, "v0.6.0", modeBad)

	dist := t.TempDir()
	releasetest.Write(dist, "v0.5.0", map[string][]byte{asset: binSrv}, &key)
	f := newFixture(t, func(c *Config) { c.AgentDist = dist })
	f.srv.dist.setVerifier(key.Verify)
	srvURL := f.ts.URL

	// Scripts as the server would serve them (SERVED_BY filled in, with
	// agent releases), each trusting a key and pointing at a fake GitHub.
	tmp := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(tmp, name)
		if err := os.WriteFile(p, fillServedLine("install-agent.sh", b, srvURL, true), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	served := write("served.sh", installScriptFor(t, key.Pub, ghURL))
	if b, _ := os.ReadFile(served); !bytes.Contains(b, []byte("SERVED_BY='"+srvURL+"' SERVED_DIST='1'")) {
		t.Fatal("served line not filled in")
	}
	servedBadGH := write("served-badgh.sh", installScriptFor(t, key.Pub, ghBadURL))
	// Trusts another key than the server's releases are signed with.
	servedOtherKey := write("served-otherkey.sh", installScriptFor(t, other.Pub, ghURL))

	home := t.TempDir()
	dir := filepath.Join(home, "bin")
	run := func(script, caFile string, args ...string) (string, error) {
		os.RemoveAll(dir)
		cmd := exec.Command("sh", append([]string{script, "--dir", dir}, args...)...)
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "CURL_CA_BUNDLE=" + caFile}
		b, err := cmd.CombinedOutput()
		return string(b), err
	}
	installed := func() []byte {
		b, _ := os.ReadFile(filepath.Join(dir, "branchwall-agent"))
		return b
	}
	const fellBack = "GitHub could not be reached"

	var extra []string
	if out, _ := run(served, ca); strings.Contains(out, "no OpenSSL with Ed25519 support") {
		t.Log("no Ed25519-capable OpenSSL: checking with --no-require-signature")
		extra = []string{"--no-require-signature"}
	}

	// GitHub reachable: GitHub's release, not the server's.
	out, err := run(served, ca, extra...)
	if err != nil || !bytes.Equal(installed(), binGH) {
		t.Fatalf("GitHub up: %v\n%s", err, out)
	}
	if !strings.Contains(out, "downloading from GitHub Releases") || !strings.Contains(out, "release: v0.6.0 (from GitHub Releases)") ||
		strings.Contains(out, fellBack) || strings.Contains(out, srvURL+"/api/") {
		t.Fatalf("GitHub up: not from GitHub alone:\n%s", out)
	}

	// GitHub down, or failing half way (the binary arrives, checksums.txt
	// does not): the server's copy, said on stderr, and nothing GitHub sent
	// is used.
	for _, m := range []string{"down", "partial"} {
		mode.Store(m)
		for _, c := range []struct {
			args    []string
			fromURL string
		}{
			{nil, srvURL + "/api/v1/agent/download/latest"},
			{[]string{"--version", "v0.5.0"}, srvURL + "/api/v1/agent/download/v0.5.0"},
		} {
			cmd := exec.Command("sh", append(append([]string{served, "--dir", dir}, c.args...), extra...)...)
			os.RemoveAll(dir)
			cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "CURL_CA_BUNDLE=" + ca}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			out := stderr.String()
			if err != nil || !bytes.Equal(installed(), binSrv) {
				t.Fatalf("GitHub %s %v: %v\n%s%s", m, c.args, err, stdout.String(), out)
			}
			if !strings.Contains(out, fellBack) || !strings.Contains(out, "downloading from "+c.fromURL) ||
				!strings.Contains(out, "release: v0.5.0 (from "+srvURL+")") || !strings.Contains(out, "checksum ok") {
				t.Fatalf("GitHub %s %v: fallback not reported on stderr:\n%s", m, c.args, out)
			}
		}
	}

	// A bad signature stops the install, from either source, with no
	// fallback after a download that fails a check.
	if extra == nil {
		out, err = run(servedBadGH, caBad)
		if err == nil || installed() != nil || !strings.Contains(out, "SIGNATURE CHECK FAILED") ||
			strings.Contains(out, fellBack) || strings.Contains(out, srvURL+"/api/") {
			t.Fatalf("bad signature on GitHub: %v\n%s", err, out)
		}
		mode.Store("down")
		out, err = run(servedOtherKey, ca)
		if err == nil || installed() != nil || !strings.Contains(out, fellBack) || !strings.Contains(out, "SIGNATURE CHECK FAILED") {
			t.Fatalf("bad signature on the server's copy: %v\n%s", err, out)
		}
	} else {
		t.Log("bad-signature cases need an Ed25519-capable OpenSSL; skipped")
	}

	// --from wins and has no fallback, to GitHub or the server: GitHub up
	// and the server has the release, yet a dead --from stops the install.
	mode.Store("ok")
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	out, err = run(served, ca, append([]string{"--from", dead.URL + "/v0.5.0"}, extra...)...)
	if err == nil || installed() != nil || !strings.Contains(out, "download from "+dead.URL+"/v0.5.0 failed") ||
		strings.Contains(out, "GitHub") || strings.Contains(out, srvURL+"/api/") {
		t.Fatalf("--from fell back: %v\n%s", err, out)
	}

	// Not served by a server (the repo's copy): GitHub only, no fallback.
	plain := filepath.Join(tmp, "plain.sh")
	os.WriteFile(plain, installScriptFor(t, key.Pub, ghURL), 0o755)
	mode.Store("down")
	out, err = run(plain, ca, extra...)
	if err == nil || installed() != nil || !strings.Contains(out, "download from GitHub failed") || strings.Contains(out, fellBack) {
		t.Fatalf("repo copy with GitHub down: %v\n%s", err, out)
	}
}
