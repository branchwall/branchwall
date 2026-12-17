package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/branchwall/branchwall/internal/releasetest"
	"github.com/branchwall/branchwall/pkg/buildinfo"
	"github.com/branchwall/branchwall/pkg/protocol"
)

const linuxAsset = "branchwall-agent_linux_amd64"

// distFixture is a server with a folder of test releases signed by key.
type distFixture struct {
	*fixture
	key  releasetest.Key
	dist string
	bins map[string][]byte // version -> linux/amd64 binary
}

func newDistFixture(t *testing.T, mod func(*Config)) *distFixture {
	t.Helper()
	dist := t.TempDir()
	key, other := releasetest.NewKey(), releasetest.NewKey()
	d := &distFixture{key: key, dist: dist, bins: map[string][]byte{}}
	mk := func(version string, signer *releasetest.Key, extra map[string][]byte) {
		bin := []byte("binary " + version)
		d.bins[version] = bin
		files := map[string][]byte{linuxAsset: bin, "branchwall-server_linux_amd64": []byte("server")}
		for k, v := range extra {
			files[k] = v
		}
		if _, err := releasetest.Write(dist, version, files, signer); err != nil {
			t.Fatal(err)
		}
	}
	mk("v0.4.0", &key, map[string][]byte{"branchwall-agent_windows_amd64.exe": []byte("win 0.4.0")})
	mk("v0.5.0", &key, nil)
	mk("v0.5.1-rc.1", &key, nil) // pre-release: only when pinned or asked for
	mk("v0.6.0", nil, nil)       // unsigned
	mk("v0.7.0", &other, nil)    // signed by someone else
	mk("v0.4.5", &key, nil)      // signed, but the binary is swapped below
	os.WriteFile(filepath.Join(dist, "v0.4.5", linuxAsset), []byte("tampered"), 0o755)
	os.MkdirAll(filepath.Join(dist, "notes"), 0o755) // not a version: skipped

	d.fixture = newFixture(t, func(c *Config) {
		c.AgentDist = dist
		if mod != nil {
			mod(c)
		}
	})
	d.srv.dist.setVerifier(key.Verify)
	return d
}

func (d *distFixture) update(query string, hdr map[string]string) (int, protocol.AgentUpdate, string) {
	d.t.Helper()
	resp, body := d.doH("GET", "/api/v1/agent/update?"+query, d.token, "", hdr)
	var u protocol.AgentUpdate
	if resp.StatusCode == 200 {
		if err := json.Unmarshal([]byte(body), &u); err != nil {
			d.t.Fatalf("decode %s: %v", body, err)
		}
	}
	return resp.StatusCode, u, body
}

func TestAgentUpdateEndpoint(t *testing.T) {
	d := newDistFixture(t, nil)

	if resp, _ := d.do("GET", "/api/v1/agent/update?os=linux&arch=amd64&version=v0.4.0", "", ""); resp.StatusCode != 401 {
		t.Fatalf("no token: %d", resp.StatusCode)
	}
	if code, _, _ := d.update("os=Linux&arch=amd64", nil); code != 400 {
		t.Fatalf("bad os: %d", code)
	}
	if code, _, _ := d.update("os=linux&arch=amd64&source=pirate", nil); code != 400 {
		t.Fatalf("bad source: %d", code)
	}

	// An old agent: the newest signed release, not the unsigned, foreign
	// or tampered ones, and not the pre-release.
	code, u, body := d.update("os=linux&arch=amd64&version=v0.4.0&source=official", nil)
	if code != 200 || !u.Update || u.Version != "v0.5.0" || u.Latest != "v0.5.0" || u.Mode != "auto" || u.Asset != linuxAsset {
		t.Fatalf("old agent: %d %s", code, body)
	}
	if u.SHA256 != protocol.ParseChecksums([]byte(u.Checksums))[linuxAsset] || !d.key.Verify([]byte(u.Checksums), u.Signature) {
		t.Fatalf("checksums or signature do not match: %s", body)
	}
	if !strings.HasPrefix(u.URL, d.ts.URL+"/api/v1/agent/download/v0.5.0/") {
		t.Fatalf("url %q", u.URL)
	}

	// Up to date; a newer self-built agent is not downgraded.
	if _, u, body = d.update("os=linux&arch=amd64&version=v0.5.0", nil); u.Update {
		t.Fatalf("current agent told to update: %s", body)
	}
	if _, u, body = d.update("os=linux&arch=amd64&version=v0.9.0&source=self-built", nil); u.Update || u.Version != "v0.5.0" {
		t.Fatalf("newer agent: %s", body)
	}
	// A dev build is offered the release.
	if _, u, _ = d.update("os=linux&arch=amd64&version=dev", nil); !u.Update {
		t.Fatal("dev build not offered the release")
	}
	// A pre-release or development build of a release is older than it
	// (issue #17); a build made after the tag is newer.
	for _, v := range []string{"v0.5.0-dev.775d43a", "v0.5.0-rc.1", "v0.4.0-3-gabc1234"} {
		if _, u, body = d.update("os=linux&arch=amd64&version="+v+"&source=self-built", nil); !u.Update || u.Version != "v0.5.0" {
			t.Fatalf("%s not offered v0.5.0: %s", v, body)
		}
	}
	for _, v := range []string{"v0.5.0-3-gabc1234", "v0.5.0-dirty", "v0.5.0-1-gabc1234-dirty"} {
		if _, u, body = d.update("os=linux&arch=amd64&version="+v+"&source=self-built", nil); u.Update {
			t.Fatalf("%s (after the tag) told to update: %s", v, body)
		}
	}
	// The same version: asking for it by name installs the official build
	// over a self-built one, but not over the official build itself.
	if _, u, body = d.update("os=linux&arch=amd64&version=v0.5.0&source=self-built&want=v0.5.0", nil); !u.Update || u.Version != "v0.5.0" {
		t.Fatalf("self-built v0.5.0 asking for the official v0.5.0: %s", body)
	}
	if _, u, body = d.update("os=linux&arch=amd64&version=v0.5.0&source=official&want=v0.5.0", nil); u.Update {
		t.Fatalf("official v0.5.0 asking for v0.5.0: %s", body)
	}
	if _, u, body = d.update("os=linux&arch=amd64&version=v0.5.0&source=self-built", nil); u.Update {
		t.Fatalf("self-built v0.5.0 offered v0.5.0 without asking: %s", body)
	}
	// Asking for a version, older or a pre-release, works; one that is
	// not loaded (unsigned, bad signature, tampered) does not exist.
	if _, u, body = d.update("os=linux&arch=amd64&version=v0.5.0&want=v0.4.0", nil); !u.Update || u.Version != "v0.4.0" {
		t.Fatalf("want older: %s", body)
	}
	if _, u, _ = d.update("os=linux&arch=amd64&version=v0.5.0&want=v0.5.1-rc.1", nil); !u.Update || u.Version != "v0.5.1-rc.1" {
		t.Fatalf("want pre-release: %+v", u)
	}
	for _, v := range []string{"v0.6.0", "v0.7.0", "v0.4.5"} {
		if _, u, body = d.update("os=linux&arch=amd64&version=v0.5.0&want="+v, nil); u.Update || u.Version != "" || !strings.Contains(u.Reason, "not on this server") {
			t.Fatalf("%s should be ignored: %s", v, body)
		}
	}
	// A platform with no binary in the newest release falls back to the
	// newest that has one.
	if _, u, body = d.update("os=windows&arch=amd64&version=v0.3.0", nil); u.Version != "v0.4.0" || u.Asset != "branchwall-agent_windows_amd64.exe" {
		t.Fatalf("windows: %s", body)
	}
	if _, u, body = d.update("os=darwin&arch=arm64&version=v0.3.0", nil); u.Update || u.Version != "" {
		t.Fatalf("no darwin build: %s", body)
	}
}

func TestAgentUpdatePolicy(t *testing.T) {
	d := newDistFixture(t, nil)
	a := newAdmin(d.fixture)
	if code, _ := a.do("GET", "agent-update", "", false); code != 401 {
		t.Fatalf("signed out: %d", code)
	}
	a.do("POST", "login", `{"password":"hunter2"}`, true)
	code, body := a.do("GET", "agent-update", "", false)
	var st agentUpdateSettings
	json.Unmarshal([]byte(body), &st)
	if code != 200 || st.Mode != "auto" || !st.Dist || !st.Editable || st.Latest != "v0.5.0" || len(st.Versions) != 3 || st.Versions[0].Version != "v0.5.1-rc.1" {
		t.Fatalf("get: %d %s", code, body)
	}

	for _, bad := range []string{`{"mode":"sometimes"}`, `{"mode":"auto","pin":"v0.6.0"}`, `{"mode":"auto","pin":"latest"}`, `{"mode":"auto","extra":1}`} {
		if code, body := a.do("PUT", "agent-update", bad, true); code != 400 {
			t.Errorf("%s: %d %s", bad, code, body)
		}
	}
	if code, _ := a.do("PUT", "agent-update", `{"mode":"notify"}`, false); code != 403 {
		t.Fatalf("no CSRF header: %d", code)
	}
	if code, body := a.do("PUT", "agent-update", `{"mode":"notify","pin":"0.4.0"}`, true); code != 200 || !strings.Contains(body, `"pin":"v0.4.0"`) {
		t.Fatalf("put: %d %s", code, body)
	}
	if p, _ := d.store.AgentUpdatePolicy(tctx); p.Mode != "notify" || p.Pin != "v0.4.0" {
		t.Fatalf("stored %+v", p)
	}
	// Pinned: a newer agent is moved back, and told the mode.
	_, u, body := d.update("os=linux&arch=amd64&version=v0.5.0", nil)
	if !u.Update || u.Version != "v0.4.0" || u.Pinned != "v0.4.0" || u.Mode != "notify" || u.Latest != "v0.5.0" {
		t.Fatalf("pinned: %s", body)
	}
	if _, u, _ = d.update("os=linux&arch=amd64&version=v0.4.0", nil); u.Update {
		t.Fatal("agent on the pin told to update")
	}
	// "latest" downloads follow the pin too (the install script).
	resp, got := d.do("GET", "/api/v1/agent/download/latest/"+linuxAsset, "", "")
	if resp.StatusCode != 200 || got != string(d.bins["v0.4.0"]) {
		t.Fatalf("latest with a pin: %d %q", resp.StatusCode, got)
	}

	// The people list shows the build and the update state.
	d.doH("GET", "/api/v1/whoami", d.token, "", map[string]string{
		protocol.AgentHeader: "v0.5.0 linux/amd64", protocol.AgentBuildHeader: "official 0123456789abcdef0123"})
	tk := tokenByLabel(t, a, "test")
	if tk.Agent == nil || tk.Agent.Source != "official" || tk.Agent.Commit != "0123456789ab" || tk.AgentUpdate != "available" || tk.AgentTarget != "v0.4.0" {
		t.Fatalf("token: %+v %+v", tk, tk.Agent)
	}
	a.do("PUT", "agent-update", `{"mode":"off"}`, true)
	if _, u, _ = d.update("os=linux&arch=amd64&version=v0.5.0", nil); u.Mode != "off" || u.Update || u.Pinned != "" {
		t.Fatalf("off, unpinned: %+v", u)
	}
	if tk = tokenByLabel(t, a, "test"); tk.AgentUpdate != "current" {
		t.Fatalf("unpinned, on latest: %+v", tk)
	}
}

func TestAgentBuildHeaderRecorded(t *testing.T) {
	f := newFixture(t, func(c *Config) { c.MinAgentVersion = "0.4.0" })
	a := newAdmin(f)
	a.do("POST", "login", `{"password":"hunter2"}`, true)
	// An old agent sends no build header: source stays empty.
	f.doH("GET", "/api/v1/whoami", f.token, "", map[string]string{protocol.AgentHeader: "v0.3.0 linux/amd64"})
	tk := tokenByLabel(t, a, "test")
	if tk.Agent == nil || tk.Agent.Source != "" || tk.AgentUpdate != "outdated" {
		t.Fatalf("old agent: %+v %+v", tk, tk.Agent)
	}
	// Changing only the build header is recorded at once.
	f.doH("GET", "/api/v1/whoami", f.token, "", map[string]string{protocol.AgentHeader: "v0.3.0 linux/amd64", protocol.AgentBuildHeader: "self-built"})
	if tk = tokenByLabel(t, a, "test"); tk.Agent.Source != "self-built" || tk.Agent.Commit != "" {
		t.Fatalf("self-built: %+v", tk.Agent)
	}
	f.doH("GET", "/api/v1/whoami", f.token, "", map[string]string{protocol.AgentHeader: "v0.3.0 linux/amd64", protocol.AgentBuildHeader: "official <script>"})
	if tk = tokenByLabel(t, a, "test"); tk.Agent.Source != "" {
		t.Fatalf("malformed build header kept: %+v", tk.Agent)
	}
}

func TestAgentDownload(t *testing.T) {
	d := newDistFixture(t, nil)
	resp, body := d.do("GET", "/api/v1/agent/download/v0.5.0/"+linuxAsset, "", "")
	if resp.StatusCode != 200 || body != string(d.bins["v0.5.0"]) || resp.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("binary: %d %q", resp.StatusCode, body)
	}
	resp, sums := d.do("GET", "/api/v1/agent/download/v0.5.0/checksums.txt", "", "")
	_, sig := d.do("GET", "/api/v1/agent/download/v0.5.0/checksums.txt.sig", "", "")
	if resp.StatusCode != 200 || !d.key.Verify([]byte(sums), sig) {
		t.Fatalf("checksums: %d %q %q", resp.StatusCode, sums, sig)
	}
	if _, latest := d.do("GET", "/api/v1/agent/download/latest/"+linuxAsset, "", ""); latest != string(d.bins["v0.5.0"]) {
		t.Fatalf("latest: %q", latest)
	}
	for _, p := range []string{
		"v0.6.0/" + linuxAsset,                  // unsigned
		"v0.7.0/checksums.txt",                  // foreign signature
		"v0.4.5/" + linuxAsset,                  // tampered
		"v0.5.0/branchwall-server_linux_amd64",  // not an agent binary
		"v0.5.0/branchwall-agent_darwin_arm64",  // not in the release
		"v0.5.0/..%2f..%2fetc%2fpasswd",         // traversal
		"v9.9.9/" + linuxAsset,                  // no such version
		"notes/x",                               // not a version
		"v0.4.0/branchwall-agent_windows_amd64", // without .exe
	} {
		if resp, body := d.do("GET", "/api/v1/agent/download/"+p, "", ""); resp.StatusCode != 404 {
			t.Errorf("%s: %d %q", p, resp.StatusCode, body)
		}
	}
	// Public listener too.
	rec := httptestRecorder(d.srv.PublicHandler(), "GET", "/api/v1/agent/download/v0.5.0/"+linuxAsset, "")
	if rec.Code != 200 {
		t.Fatalf("public listener: %d", rec.Code)
	}
}

// "latest" is a 302 to one concrete release, the same for every file:
// the newest valid release overall (or the pin), never an older release
// for a platform the newest lacks.
func TestAgentDownloadLatestRedirects(t *testing.T) {
	d := newDistFixture(t, nil)
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(p string) (*http.Response, string) {
		t.Helper()
		resp, err := noFollow.Get(d.ts.URL + "/api/v1/agent/download/" + p)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(b)
	}
	for _, a := range []string{linuxAsset, "checksums.txt", "checksums.txt.sig"} {
		resp, _ := get("latest/" + a)
		if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "../v0.5.0/"+a || resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("latest/%s: %d %q", a, resp.StatusCode, resp.Header.Get("Location"))
		}
		// The Location resolves to the concrete path.
		if u, _ := resp.Request.URL.Parse(resp.Header.Get("Location")); u.Path != "/api/v1/agent/download/v0.5.0/"+a {
			t.Fatalf("resolves to %s", u.Path)
		}
	}
	// The newest release has no Windows binary: 404 saying so, not v0.4.0's.
	resp, body := get("latest/branchwall-agent_windows_amd64.exe")
	if resp.StatusCode != 404 || !strings.Contains(body, "v0.5.0") || strings.Contains(body, "v0.4.0") {
		t.Fatalf("windows latest: %d %s", resp.StatusCode, body)
	}
	if resp, _ := get("v0.4.0/branchwall-agent_windows_amd64.exe"); resp.StatusCode != 200 {
		t.Fatalf("windows by version: %d", resp.StatusCode)
	}
	for _, p := range []string{"latest/branchwall-server_linux_amd64", "latest/notes.txt", "latest/..%2fv0.5.0%2fchecksums.txt"} {
		if resp, _ := get(p); resp.StatusCode != 404 {
			t.Errorf("%s: %d", p, resp.StatusCode)
		}
	}
	// Followed, the binary and the checksums match each other.
	_, bin := d.do("GET", "/api/v1/agent/download/latest/"+linuxAsset, "", "")
	_, sums := d.do("GET", "/api/v1/agent/download/latest/checksums.txt", "", "")
	sum := sha256.Sum256([]byte(bin))
	if bin != string(d.bins["v0.5.0"]) || !strings.Contains(sums, hex.EncodeToString(sum[:])+"  "+linuxAsset) {
		t.Fatalf("followed latest: %q / %q", bin, sums)
	}
	// Pinned to a version: latest redirects there, for every file.
	if err := d.store.SetAgentUpdatePolicy(tctx, protocol.AgentUpdatePolicy{Mode: "auto", Pin: "v0.4.0"}); err != nil {
		t.Fatal(err)
	}
	d.srv.settingsChanged()
	for _, a := range []string{linuxAsset, "branchwall-agent_windows_amd64.exe", "checksums.txt"} {
		if resp, _ := get("latest/" + a); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "../v0.4.0/"+a {
			t.Fatalf("pinned latest/%s: %d %q", a, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	// Mounted under a prefix, the relative Location still lands right.
	mux := http.NewServeMux()
	mux.Handle("/bw/", http.StripPrefix("/bw", d.srv.Handler()))
	ts := httptest.NewServer(mux)
	defer ts.Close()
	r2, err := http.Get(ts.URL + "/bw/api/v1/agent/download/latest/checksums.txt")
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if r2.StatusCode != 200 || r2.Request.URL.Path != "/bw/api/v1/agent/download/v0.4.0/checksums.txt" {
		t.Fatalf("behind a prefix: %d %s", r2.StatusCode, r2.Request.URL.Path)
	}
}

func TestAgentDownloadWithoutDist(t *testing.T) {
	f := newFixture(t, nil)
	if resp, _ := f.do("GET", "/api/v1/agent/download/latest/"+linuxAsset, "", ""); resp.StatusCode != 404 {
		t.Fatalf("download without dist: %d", resp.StatusCode)
	}
	resp, body := f.doH("GET", "/api/v1/agent/update?os=linux&arch=amd64&version=v0.4.0", f.token, "", nil)
	if resp.StatusCode != 200 || !strings.Contains(body, `"update":false`) || !strings.Contains(body, "does not serve") {
		t.Fatalf("update without dist: %d %s", resp.StatusCode, body)
	}
	a := newAdmin(f)
	a.do("POST", "login", `{"password":"hunter2"}`, true)
	if code, body := a.do("PUT", "agent-update", `{"mode":"auto","pin":"v0.4.0"}`, true); code != 400 {
		t.Fatalf("pin without dist: %d %s", code, body)
	}
	if code, _ := a.do("PUT", "agent-update", `{"mode":"off"}`, true); code != 200 {
		t.Fatalf("mode without dist: %d", code)
	}
}

// With the real release key, the test releases are all refused.
func TestAgentDistNeedsReleaseKey(t *testing.T) {
	dist := t.TempDir()
	key := releasetest.NewKey()
	releasetest.Write(dist, "v0.5.0", map[string][]byte{linuxAsset: []byte("x")}, &key)
	f := newFixture(t, func(c *Config) { c.AgentDist = dist })
	if resp, _ := f.do("GET", "/api/v1/agent/download/v0.5.0/"+linuxAsset, "", ""); resp.StatusCode != 404 {
		t.Fatalf("release signed with another key served: %d", resp.StatusCode)
	}
}

// Options.AgentDist takes any fs.FS (a hosted embedder's).
func TestAgentDistFS(t *testing.T) {
	dist := t.TempDir()
	key := releasetest.NewKey()
	releasetest.Write(dist, "v1.0.0", map[string][]byte{linuxAsset: []byte("fs")}, &key)
	srv, err := New(Options{Config: Config{}, Store: newTestStore(), AgentDist: os.DirFS(dist), Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	srv.dist.setVerifier(key.Verify)
	rec := httptestRecorder(srv.Handler(), "GET", "/api/v1/agent/download/v1.0.0/"+linuxAsset, "")
	if rec.Code != 200 || rec.Body.String() != "fs" {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
}

// deploy/install-agent.sh --from <server>/api/v1/agent/download/<version>.
func TestInstallScriptFromServer(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("sh script")
	}
	for _, tool := range []string{"sh", "curl"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	if _, err := exec.LookPath("sha256sum"); err != nil {
		if _, err := exec.LookPath("shasum"); err != nil {
			t.Skip("no sha256sum")
		}
	}
	arch := map[string]string{"amd64": "amd64", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		t.Skip("no build for this CPU")
	}
	dist := t.TempDir()
	key := releasetest.NewKey()
	asset := protocol.AgentAssetName(runtime.GOOS, arch)
	bin := releasetest.FakeAgent("v0.5.0", runtime.GOOS, arch)
	releasetest.Write(dist, "v0.5.0", map[string][]byte{asset: bin}, &key)
	f := newFixture(t, func(c *Config) { c.AgentDist = dist })
	f.srv.dist.setVerifier(key.Verify)

	// The script checks checksums.txt.sig (which the server serves) against
	// the release key built into it: test with a copy that has the test key.
	realScript, _ := filepath.Abs("../../deploy/install-agent.sh")
	real, err := os.ReadFile(realScript)
	if err != nil {
		t.Fatal(err)
	}
	keyLine := `RELEASE_KEY="` + buildinfo.ReleaseKey + `"`
	if !bytes.Contains(real, []byte(keyLine)) {
		t.Fatalf("install-agent.sh has no %s", keyLine)
	}
	script := filepath.Join(t.TempDir(), "install-agent.sh")
	os.WriteFile(script, bytes.Replace(real, []byte(keyLine), []byte(`RELEASE_KEY="`+base64.StdEncoding.EncodeToString(key.Pub)+`"`), 1), 0o755)
	home := t.TempDir()
	dir := filepath.Join(home, "bin")
	run := func(script, ver string, args ...string) (string, error) {
		os.RemoveAll(dir)
		cmd := exec.Command("sh", append([]string{script, "--from", f.ts.URL + "/api/v1/agent/download/" + ver, "--dir", dir}, args...)...)
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		return out.String(), err
	}
	// The signature is required with --from too. Without an OpenSSL that
	// can do Ed25519 the script stops and says so; --no-require-signature
	// then installs on sha256 alone.
	out, err := run(script, "v0.5.0")
	noOpenSSL := strings.Contains(out, "no OpenSSL with Ed25519 support")
	if noOpenSSL {
		if err == nil {
			t.Fatalf("installed without checking the required signature:\n%s", out)
		}
		t.Log("no Ed25519-capable OpenSSL: checking with --no-require-signature")
	}
	var extra []string
	if noOpenSSL {
		extra = []string{"--no-require-signature"}
	}
	for _, ver := range []string{"v0.5.0", "latest"} {
		out, err := run(script, ver, extra...)
		if err != nil {
			t.Fatalf("%s: install failed: %v\n%s", ver, err, out)
		}
		got, err := os.ReadFile(filepath.Join(dir, "branchwall-agent"))
		if err != nil || !bytes.Equal(got, bin) || !strings.Contains(out, "checksum ok") {
			t.Fatalf("%s: installed %q, %v\n%s", ver, got, err, out)
		}
		if !strings.Contains(out, "signature ok") && !(noOpenSSL && strings.Contains(out, "signature NOT checked")) {
			t.Fatalf("%s: signature not checked:\n%s", ver, out)
		}
		// The test server is plain http: allowed because the URL says so, with a warning.
		if !strings.Contains(out, "is plain http") || !strings.Contains(out, "release: v0.5.0") {
			t.Fatalf("%s: no http warning or signed version:\n%s", ver, out)
		}
	}
	// --version must match the version signed in checksums.txt.
	if out, err := run(script, "latest", append([]string{"--version", "v0.4.0"}, extra...)...); err == nil || !strings.Contains(out, "checksums.txt is for v0.5.0") {
		t.Fatalf("installed v0.5.0 when asked for v0.4.0: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "branchwall-agent")); err == nil {
		t.Fatal("binary installed despite the version mismatch")
	}
	// The real script refuses a release signed with another key.
	out, err = run(realScript, "latest")
	if strings.Contains(out, "signature ok (") {
		t.Fatalf("the release key accepted the test signature:\n%s", out)
	}
	if err == nil {
		t.Fatalf("installed despite a bad signature:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "branchwall-agent")); err == nil {
		t.Fatal("binary installed despite a bad signature")
	}
	if !strings.Contains(out, "SIGNATURE CHECK FAILED") && !noOpenSSL {
		t.Fatalf("bad signature not reported:\n%s", out)
	}
	// A mirror with no signature at all is refused, unless told otherwise.
	mirror := t.TempDir()
	releasetest.Write(mirror, "v0.5.0", map[string][]byte{asset: bin}, nil)
	ms := httptest.NewServer(http.FileServer(http.Dir(mirror)))
	defer ms.Close()
	runMirror := func(args ...string) (string, error) {
		os.RemoveAll(dir)
		cmd := exec.Command("sh", append([]string{script, "--from", ms.URL + "/v0.5.0", "--dir", dir}, args...)...)
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
		b, err := cmd.CombinedOutput()
		return string(b), err
	}
	if out, err := runMirror(); err == nil || !strings.Contains(out, "a signature is required") {
		t.Fatalf("installed an unsigned release: %v\n%s", err, out)
	}
	if out, err := runMirror("--no-require-signature"); err != nil || !strings.Contains(out, "no checksums.txt.sig to check") {
		t.Fatalf("--no-require-signature: %v\n%s", err, out)
	}
}

func TestServerUpdateFeed(t *testing.T) {
	var reply = `{"tag_name":"v9.1.0","html_url":"https://github.com/branchwall/branchwall/releases/tag/v9.1.0","draft":false,"prerelease":false}`
	status := 200
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "branchwall-server/") {
			w.WriteHeader(400)
			return
		}
		w.WriteHeader(status)
		w.Write([]byte(reply))
	}))
	defer feed.Close()

	uf := &updateFeed{url: feed.URL, version: "v1.0.0", log: quietLog(), client: feed.Client()}
	uf.check(context.Background())
	if r := uf.available(); r == nil || r.Version != "v9.1.0" || !strings.HasPrefix(r.URL, "https://github.com/") {
		t.Fatalf("newer release: %+v", r)
	}
	// A failed check keeps what is known; a private repo (404) on a fresh
	// server, a pre-release, an older tag or junk show nothing.
	status = 404
	uf.check(context.Background())
	if uf.available() == nil {
		t.Fatal("a failed check dropped the notice")
	}
	fresh := func() *updateFeed {
		return &updateFeed{url: feed.URL, version: "v1.0.0", log: quietLog(), client: feed.Client()}
	}
	f404 := fresh()
	f404.check(context.Background())
	if f404.available() != nil {
		t.Fatal("404 shows a notice")
	}
	status = 200
	for _, r := range []string{
		`{"tag_name":"v9.2.0-rc.1","html_url":"https://x"}`,
		`{"tag_name":"v0.9.0","html_url":"https://x"}`,
		`{"tag_name":"v1.0.0"}`,
		`not json`,
	} {
		reply = r
		f := fresh()
		f.check(context.Background())
		if got := f.available(); got != nil {
			t.Errorf("%s: %+v", r, got)
		}
	}
	// A reply saying this version is the newest clears it.
	reply = `{"tag_name":"v1.0.0"}`
	uf.check(context.Background())
	if uf.available() != nil {
		t.Fatal("not cleared when up to date")
	}
	reply = `{"tag_name":"v2.0.0","html_url":"javascript:alert(1)"}`
	uf.check(context.Background())
	if r := uf.available(); r == nil || r.URL != "" {
		t.Fatalf("bad link kept: %+v", r)
	}

	// Through the server: the loop runs on Start and status shows it.
	reply = `{"tag_name":"v9.1.0","html_url":"https://github.com/branchwall/branchwall/releases/tag/v9.1.0"}`
	st := newTestStore()
	srv, err := New(Options{Config: Config{AdminPassword: "pw", UpdateFeed: feed.URL}, Store: st, Version: "v1.0.0", Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	srv.feedFirst = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.Start(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for srv.feed.available() == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if r := srv.feed.available(); r == nil || r.Version != "v9.1.0" {
		t.Fatalf("server feed: %+v", r)
	}
}

func TestParseConfigUpdates(t *testing.T) {
	env := map[string]string{"BRANCHWALL_AGENT_DIST": "/srv/dist"}
	c, err := ParseConfig(nil, func(k string) string { return env[k] }, &bytes.Buffer{})
	if err != nil || c.AgentDist != "/srv/dist" || c.UpdateFeed != DefaultUpdateFeed {
		t.Fatalf("%+v %v", c, err)
	}
	env["BRANCHWALL_UPDATE_CHECK"] = "off"
	if c, _ = ParseConfig(nil, func(k string) string { return env[k] }, &bytes.Buffer{}); c.UpdateFeed != "" {
		t.Fatalf("update check not off: %q", c.UpdateFeed)
	}
	if c, _ = ParseConfig([]string{"--update-check=true", "--update-feed", "https://feed.example/latest"}, func(k string) string { return env[k] }, &bytes.Buffer{}); c.UpdateFeed != "https://feed.example/latest" {
		t.Fatalf("flag wins: %q", c.UpdateFeed)
	}
	if _, err = ParseConfig([]string{"--update-feed", "ftp://x"}, func(string) string { return "" }, &bytes.Buffer{}); err == nil {
		t.Fatal("bad feed accepted")
	}
}

// The one-line install: `curl <server>/install.sh | sh -s BWJ-…`. The
// served script knows the server (the SERVED_BY line), downloads the agent
// from it and runs join with the code.
func TestOneLineInstallFromServer(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("sh script")
	}
	for _, tool := range []string{"sh", "curl"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	if _, err := exec.LookPath("sha256sum"); err != nil {
		if _, err := exec.LookPath("shasum"); err != nil {
			t.Skip("no sha256sum")
		}
	}
	arch := map[string]string{"amd64": "amd64", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		t.Skip("no build for this CPU")
	}
	dist := t.TempDir()
	key := releasetest.NewKey()
	asset := protocol.AgentAssetName(runtime.GOOS, arch)
	// A stand-in agent that records how it was run.
	bin := []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$HOME/agent-args\"\n")
	releasetest.Write(dist, "v0.5.0", map[string][]byte{asset: bin}, &key)

	real, err := os.ReadFile("../../deploy/install-agent.sh")
	if err != nil {
		t.Fatal(err)
	}
	keyLine := `RELEASE_KEY="` + buildinfo.ReleaseKey + `"`
	testScript := bytes.Replace(real, []byte(keyLine), []byte(`RELEASE_KEY="`+base64.StdEncoding.EncodeToString(key.Pub)+`"`), 1)
	f := newFixtureWith(t, func(c *Config) { c.AgentDist = dist }, func(o *Options) {
		o.InstallScripts = fstest.MapFS{"install-agent.sh": {Data: testScript}, "install-agent.ps1": {Data: []byte("x")}}
	})
	f.srv.dist.setVerifier(key.Verify)

	home := t.TempDir()
	dir := filepath.Join(home, "bin")
	run := func(pipeline string) (string, error) {
		cmd := exec.Command("sh", "-c", pipeline)
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		return out.String(), err
	}
	extra := ""
	if out, _ := run("curl -fsSL " + f.ts.URL + "/install.sh | sh -s -- --dir " + dir + " BWJ-TEST-CODE-0000"); strings.Contains(out, "no OpenSSL with Ed25519 support") {
		t.Log("no Ed25519-capable OpenSSL: checking with --no-require-signature")
		extra = " --no-require-signature"
	}
	os.RemoveAll(dir)
	os.Remove(filepath.Join(home, "agent-args"))
	out, err := run("curl -fsSL " + f.ts.URL + "/install.sh | sh -s -- --dir " + dir + extra + " BWJ-TEST-CODE-0000")
	if err != nil {
		t.Fatalf("one-line install failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "downloading from "+f.ts.URL+"/api/v1/agent/download/latest") || !strings.Contains(out, "checksum ok") {
		t.Fatalf("not downloaded from the serving server:\n%s", out)
	}
	args, err := os.ReadFile(filepath.Join(home, "agent-args"))
	if want := "join\n" + f.ts.URL + "\n--code\nBWJ-TEST-CODE-0000\n"; err != nil || string(args) != want {
		t.Fatalf("agent run with %q (%v), want %q\n%s", args, err, want, out)
	}

	// --tool is checked and passed through to join --tool.
	os.RemoveAll(dir)
	os.Remove(filepath.Join(home, "agent-args"))
	out, err = run("curl -fsSL " + f.ts.URL + "/install.sh | sh -s -- --dir " + dir + extra + " --tool claude-code,copilot BWJ-TEST-CODE-0000")
	if err != nil {
		t.Fatalf("install with --tool failed: %v\n%s", err, out)
	}
	args, err = os.ReadFile(filepath.Join(home, "agent-args"))
	if want := "join\n" + f.ts.URL + "\n--code\nBWJ-TEST-CODE-0000\n--tool\nclaude-code,copilot\n"; err != nil || string(args) != want {
		t.Fatalf("agent run with %q (%v), want %q\n%s", args, err, want, out)
	}
	// An unknown tool stops the script before anything is downloaded.
	os.RemoveAll(dir)
	out, err = run("curl -fsSL " + f.ts.URL + "/install.sh | sh -s -- --dir " + dir + extra + " --tool claude-code,cursor BWJ-TEST-CODE-0000")
	if err == nil || !strings.Contains(out, "unknown tool: cursor") || strings.Contains(out, "downloading") {
		t.Fatalf("unknown tool accepted: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "branchwall-agent")); err == nil {
		t.Fatal("installed despite an unknown tool")
	}

	// The repo's copy, run from a file, does not know the server: a code
	// then needs --server, and nothing is installed without it.
	os.RemoveAll(dir)
	script := filepath.Join(t.TempDir(), "install-agent.sh")
	os.WriteFile(script, testScript, 0o755)
	if out, err := run("sh " + script + " --dir " + dir + extra + " BWJ-TEST-CODE-0000"); err == nil || !strings.Contains(out, "needs the server's address") {
		t.Fatalf("joined without a server: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "branchwall-agent")); err == nil {
		t.Fatal("installed although the join could not happen")
	}
}

func TestCompareAgent(t *testing.T) {
	for _, c := range []struct {
		cur, rel string
		want     int
		ok       bool
	}{
		{"v0.5.0", "v0.5.0", 0, true},
		{"0.5.0", "v0.5.0", 0, true},
		{"v0.4.9", "v0.5.0", -1, true},
		{"v0.5.1", "v0.5.0", 1, true},
		{"v0.5.0-dev.775d43a", "v0.5.0", -1, true},
		{"v0.5.0-rc.1", "v0.5.0", -1, true},
		{"v0.5.0-rc.1", "v0.5.0-rc.2", -1, true},
		{"v0.5.0-rc.2", "v0.5.0-rc.1", 1, true},
		{"v0.5.0-3-gabc1234", "v0.5.0", 1, true},
		{"v0.5.0-dirty", "v0.5.0", 1, true},
		{"v0.5.0-1-gabc1234-dirty", "v0.5.0", 1, true},
		{"v0.4.0-3-gabc1234", "v0.5.0", -1, true},
		{"v0.6.0-3-gabc1234", "v0.5.0", 1, true},
		{"dev", "v0.5.0", 0, false},
		{"abc1234", "v0.5.0", 0, false},
	} {
		got, ok := compareAgent(c.cur, c.rel)
		if got != c.want || ok != c.ok {
			t.Errorf("compareAgent(%q, %q) = %d, %v; want %d, %v", c.cur, c.rel, got, ok, c.want, c.ok)
		}
	}
}
