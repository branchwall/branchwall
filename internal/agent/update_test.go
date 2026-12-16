package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/branchwall/branchwall/internal/releasetest"
	"github.com/branchwall/branchwall/pkg/buildinfo"
	"github.com/branchwall/branchwall/pkg/protocol"
)

// updateServer is a Branchwall server as far as updates go: it answers
// GET /api/v1/agent/update with reply and serves the release files.
type updateServer struct {
	*httptest.Server
	mu    sync.Mutex
	reply protocol.AgentUpdate
	files map[string][]byte // download path -> bytes
	asks  []string          // queries seen
	down  bool
}

func newUpdateServer(t *testing.T) *updateServer {
	u := &updateServer{files: map[string][]byte{}}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.down {
			http.Error(w, "down", 503)
			return
		}
		switch {
		case r.URL.Path == "/api/v1/agent/update":
			if r.Header.Get("Authorization") != "Bearer bw_t" {
				http.Error(w, "no", 401)
				return
			}
			u.asks = append(u.asks, r.URL.RawQuery)
			json.NewEncoder(w).Encode(u.reply)
		case u.files[r.URL.Path] != nil:
			if r.Header.Get("Authorization") != "" {
				http.Error(w, "download must not carry the token", 400)
				return
			}
			w.Write(u.files[r.URL.Path])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.Close)
	return u
}

// offer publishes a release: binary is what is served, signed checksums
// cover sumOf (the real binary unless a test tampers).
func (u *updateServer) offer(version string, binary, sumOf []byte, key releasetest.Key, mode, pin string) {
	asset := protocol.AgentAssetName(runtime.GOOS, runtime.GOARCH)
	sums := releasetest.ChecksumsFor(version, map[string][]byte{asset: sumOf, "branchwall-server_linux_amd64": []byte("s")})
	h := sha256.Sum256(sumOf)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.files["/api/v1/agent/download/"+version+"/"+asset] = binary
	u.reply = protocol.AgentUpdate{Mode: mode, Pinned: pin, Latest: version, Version: version, Update: true,
		Reason: version + " is available", Asset: asset, SHA256: hex.EncodeToString(h[:]),
		URL: "/api/v1/agent/download/" + version + "/" + asset, Checksums: string(sums), Signature: key.Sign(sums)}
}

type updateEnv struct {
	t   *testing.T
	dir string // config
	exe string
	old []byte
	srv *updateServer
	key releasetest.Key
}

// newUpdateEnv: a joined agent whose binary (a script saying v0.4.0) is in
// a temp folder, a test signing key, and official build info.
func newUpdateEnv(t *testing.T) *updateEnv {
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent binaries are shell scripts")
	}
	root := t.TempDir()
	e := &updateEnv{t: t, dir: filepath.Join(root, "cfg"), exe: filepath.Join(root, "bin", "branchwall-agent"), srv: newUpdateServer(t), key: releasetest.NewKey()}
	t.Setenv("BRANCHWALL_CONFIG_DIR", e.dir)
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("BRANCHWALL_AUTO_UPDATE", "")
	os.MkdirAll(filepath.Dir(e.exe), 0o755)
	os.MkdirAll(e.dir, 0o700)
	e.old = releasetest.FakeAgent("v0.4.0", runtime.GOOS, runtime.GOARCH)
	os.WriteFile(e.exe, e.old, 0o755)
	if err := SaveConfig(e.dir, &Config{Server: e.srv.URL, Token: "bw_t", Person: "alex", Salt: strings.Repeat("ab", 32)}); err != nil {
		t.Fatal(err)
	}
	oldExe, oldVerify := exePath, verifyChecksums
	oldVer, oldSrc := buildinfo.Version, buildinfo.Source
	exePath = func() (string, error) { return e.exe, nil }
	verifyChecksums = e.key.Verify
	buildinfo.Version, buildinfo.Source = "v0.4.0", buildinfo.SourceOfficial
	t.Cleanup(func() {
		exePath, verifyChecksums = oldExe, oldVerify
		buildinfo.Version, buildinfo.Source = oldVer, oldSrc
	})
	return e
}

func (e *updateEnv) run(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Main(args, strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func (e *updateEnv) installed() []byte {
	b, _ := os.ReadFile(e.exe)
	return b
}

func (e *updateEnv) previous() []byte {
	b, _ := os.ReadFile(e.exe + previousSuffix)
	return b
}

func (e *updateEnv) noLeftovers() {
	e.t.Helper()
	for _, p := range []string{newBinaryPath(e.exe, runtime.GOOS), e.exe + ".rollback"} {
		if _, err := os.Stat(p); err == nil {
			e.t.Fatalf("left behind %s", p)
		}
	}
}

func TestUpdateInstallsAndRollsBack(t *testing.T) {
	e := newUpdateEnv(t)
	newBin := releasetest.FakeAgent("v0.5.0", runtime.GOOS, runtime.GOARCH)
	e.srv.offer("v0.5.0", newBin, newBin, e.key, "notify", "")

	code, out, errs := e.run("update", "--check")
	if code != 0 || !bytes.Equal(e.installed(), e.old) || !strings.Contains(out, "Run branchwall-agent update to install v0.5.0") {
		t.Fatalf("--check: %d %s %s", code, out, errs)
	}
	q := e.srv.asks[0]
	for _, want := range []string{"os=" + runtime.GOOS, "arch=" + runtime.GOARCH, "version=v0.4.0", "source=official"} {
		if !strings.Contains(q, want) {
			t.Errorf("query %q lacks %s", q, want)
		}
	}
	// Not a terminal and no --yes: refuses rather than hanging.
	if code, _, errs = e.run("update"); code == 0 || !strings.Contains(errs, "--yes") || !bytes.Equal(e.installed(), e.old) {
		t.Fatalf("without --yes: %d %s", code, errs)
	}
	code, out, errs = e.run("update", "--yes")
	if code != 0 || !bytes.Equal(e.installed(), newBin) || !bytes.Equal(e.previous(), e.old) {
		t.Fatalf("update: %d %s %s", code, out, errs)
	}
	if fi, _ := os.Stat(e.exe); fi.Mode().Perm()&0o100 == 0 {
		t.Fatalf("new binary not executable: %v", fi.Mode())
	}
	e.noLeftovers()
	st := loadUpdateState(e.dir)
	if !strings.Contains(st.LastResult, "updated v0.4.0 -> v0.5.0") || st.NextCheck.Before(time.Now().Add(23*time.Hour)) {
		t.Fatalf("state: %+v", st)
	}

	// Rollback swaps them; a second rollback goes forward again.
	if code, out, errs = e.run("update", "--rollback"); code != 0 || !bytes.Equal(e.installed(), e.old) || !bytes.Equal(e.previous(), newBin) {
		t.Fatalf("rollback: %d %s %s", code, out, errs)
	}
	if code, _, _ = e.run("update", "--rollback"); code != 0 || !bytes.Equal(e.installed(), newBin) {
		t.Fatal("second rollback")
	}
	e.noLeftovers()
	os.Remove(e.exe + previousSuffix)
	if code, _, errs = e.run("update", "--rollback"); code == 0 || !strings.Contains(errs, "no previous binary") {
		t.Fatalf("rollback with nothing: %d %s", code, errs)
	}
}

func TestUpdateRefusesBadReleases(t *testing.T) {
	cases := []struct {
		name  string
		setup func(e *updateEnv)
		want  string
	}{
		{"tampered binary", func(e *updateEnv) {
			good := releasetest.FakeAgent("v0.5.0", runtime.GOOS, runtime.GOARCH)
			e.srv.offer("v0.5.0", append([]byte("#!/bin/sh\necho owned\n"), good...), good, e.key, "auto", "")
		}, "does not match the signed checksums.txt"},
		{"bad signature", func(e *updateEnv) {
			b := releasetest.FakeAgent("v0.5.0", runtime.GOOS, runtime.GOARCH)
			e.srv.offer("v0.5.0", b, b, releasetest.NewKey(), "auto", "")
		}, "not signed by the Branchwall release key"},
		{"server sha256 differs", func(e *updateEnv) {
			b := releasetest.FakeAgent("v0.5.0", runtime.GOOS, runtime.GOARCH)
			e.srv.offer("v0.5.0", b, b, e.key, "auto", "")
			e.srv.reply.SHA256 = strings.Repeat("0", 64)
		}, "differs from the signed checksums.txt"},
		{"wrong version inside", func(e *updateEnv) {
			b := releasetest.FakeAgent("v0.3.0", runtime.GOOS, runtime.GOARCH)
			e.srv.offer("v0.5.0", b, b, e.key, "auto", "")
		}, `says it is "v0.3.0"`},
		{"signed for another version", func(e *updateEnv) {
			// A genuinely signed older release, offered as a newer one.
			b := releasetest.FakeAgent("v0.5.0", runtime.GOOS, runtime.GOARCH)
			e.srv.offer("v0.5.0", b, b, e.key, "auto", "")
			sums := releasetest.ChecksumsFor("v0.3.0", map[string][]byte{protocol.AgentAssetName(runtime.GOOS, runtime.GOARCH): b})
			e.srv.reply.Checksums, e.srv.reply.Signature = string(sums), e.key.Sign(sums)
		}, "is release v0.3.0"},
		{"no signed version", func(e *updateEnv) {
			b := releasetest.FakeAgent("v0.5.0", runtime.GOOS, runtime.GOARCH)
			e.srv.offer("v0.5.0", b, b, e.key, "auto", "")
			sums := releasetest.Checksums(map[string][]byte{protocol.AgentAssetName(runtime.GOOS, runtime.GOARCH): b})
			e.srv.reply.Checksums, e.srv.reply.Signature = string(sums), e.key.Sign(sums)
		}, "names no release version"},
		{"does not run", func(e *updateEnv) {
			b := []byte("\x7fELF not really")
			e.srv.offer("v0.5.0", b, b, e.key, "auto", "")
		}, "does not run"},
		{"other platform", func(e *updateEnv) {
			b := releasetest.FakeAgent("v0.5.0", runtime.GOOS, runtime.GOARCH)
			e.srv.offer("v0.5.0", b, b, e.key, "auto", "")
			e.srv.reply.Asset = "branchwall-agent_plan9_mips"
		}, "this machine needs"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newUpdateEnv(t)
			c.setup(e)
			code, out, errs := e.run("update", "--yes")
			if code == 0 || !strings.Contains(errs, c.want) {
				t.Fatalf("code %d\nout %s\nerr %s", code, out, errs)
			}
			if !bytes.Equal(e.installed(), e.old) || e.previous() != nil {
				t.Fatal("the binary was changed")
			}
			e.noLeftovers()
		})
	}
}

func TestAutoUpdateRules(t *testing.T) {
	type tc struct {
		name, mode, pin, version string
		source                   string
		cfgOff, envOff           bool
		downgradeOK              bool // "auto_downgrade": true in config.json
		install                  bool
		result                   string
	}
	cases := []tc{
		{name: "auto, official", mode: "auto", version: "v0.5.0", source: "official", install: true, result: "updated v0.4.0 -> v0.5.0"},
		{name: "self-built never replaced", mode: "auto", version: "v0.5.0", source: "self-built", result: "self-built binary"},
		{name: "notify", mode: "notify", version: "v0.5.0", source: "official", result: "policy is notify"},
		{name: "off", mode: "off", version: "v0.5.0", source: "official", result: "updates are off"},
		{name: "config auto_update false", mode: "auto", version: "v0.5.0", source: "official", cfgOff: true, result: `"auto_update": false`},
		{name: "env off", mode: "auto", version: "v0.5.0", source: "official", envOff: true, result: "BRANCHWALL_AUTO_UPDATE"},
		{name: "no downgrade unpinned", mode: "auto", version: "v0.3.0", source: "official", result: "not downgrading"},
		{name: "pre-release of this version is older", mode: "auto", version: "v0.4.0-rc.1", source: "official", result: "not downgrading"},
		{name: "pinned pre-release of this version", mode: "auto", pin: "v0.4.0-rc.1", version: "v0.4.0-rc.1", source: "official", result: "pinned by the server, but older"},
		{name: "newer pre-release", mode: "auto", pin: "v0.4.1-rc.1", version: "v0.4.1-rc.1", source: "official", install: true, result: "updated v0.4.0 -> v0.4.1-rc.1"},
		{name: "pinned downgrade needs a local opt-in", mode: "auto", pin: "v0.3.0", version: "v0.3.0", source: "official", result: "pinned by the server, but older"},
		{name: "pinned downgrade, allowed here", mode: "auto", pin: "v0.3.0", version: "v0.3.0", source: "official", downgradeOK: true, install: true, result: "updated v0.4.0 -> v0.3.0"},
		{name: "unpinned downgrade, even when allowed", mode: "auto", version: "v0.3.0", source: "official", downgradeOK: true, result: "not downgrading"},
		{name: "same version", mode: "auto", version: "v0.4.0+build.2", source: "official", result: "up to date"},
		{name: "unordered version", mode: "auto", version: "nightly", source: "official", result: "cannot be ordered"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newUpdateEnv(t)
			buildinfo.Source = c.source
			if c.cfgOff || c.downgradeOK {
				cfg, _ := LoadConfig(e.dir)
				if c.cfgOff {
					off := false
					cfg.AutoUpdate = &off
				}
				cfg.AutoDowngrade = c.downgradeOK
				SaveConfig(e.dir, cfg)
			}
			if c.envOff {
				t.Setenv("BRANCHWALL_AUTO_UPDATE", "off")
			}
			b := releasetest.FakeAgent(c.version, runtime.GOOS, runtime.GOARCH)
			e.srv.offer(c.version, b, b, e.key, c.mode, c.pin)
			if code, out, errs := e.run("update", "--auto"); code != 0 || out != "" || errs != "" {
				t.Fatalf("--auto printed or failed: %d %q %q", code, out, errs)
			}
			if got := bytes.Equal(e.installed(), b); got != c.install {
				t.Fatalf("installed=%v, want %v", got, c.install)
			}
			st := loadUpdateState(e.dir)
			if !strings.Contains(st.LastResult, c.result) || st.Mode != c.mode {
				t.Fatalf("state %+v, want result with %q", st, c.result)
			}
			if !c.install && st.Available != c.version {
				t.Fatalf("available not noted: %+v", st)
			}
			log, _ := os.ReadFile(filepath.Join(e.dir, updateLogFile))
			if !strings.Contains(string(log), c.result) {
				t.Fatalf("log: %s", log)
			}
		})
	}
}

// A server pin to an older version is followed by a manual update (the
// person sees the version and says yes), never silently by --auto.
func TestManualUpdateFollowsOlderPin(t *testing.T) {
	e := newUpdateEnv(t)
	b := releasetest.FakeAgent("v0.3.0", runtime.GOOS, runtime.GOARCH)
	e.srv.offer("v0.3.0", b, b, e.key, "auto", "v0.3.0")
	e.run("update", "--auto")
	if !bytes.Equal(e.installed(), e.old) {
		t.Fatal("--auto followed a pin to an older version")
	}
	if code, out, errs := e.run("update", "--yes"); code != 0 || !bytes.Equal(e.installed(), b) {
		t.Fatalf("manual update to the pin: %d %s %s", code, out, errs)
	}
}

// lockProbe is stdin at the y/N prompt: when the agent reads the answer it
// notes whether update.lock was free, then answers.
type lockProbe struct {
	dir    string
	answer string
	free   *bool
	done   bool
}

func (p *lockProbe) Read(b []byte) (int, error) {
	if p.done {
		return 0, io.EOF
	}
	p.done = true
	if unlock, err := acquireLockStale(filepath.Join(p.dir, updateLockFile), 0, updateStaleLock); err == nil {
		*p.free = true
		unlock()
	}
	return copy(b, p.answer), nil
}

// The update lock is not held while the y/N prompt waits for an answer, so
// an unanswered prompt does not block the automatic check.
func TestUpdatePromptDoesNotHoldLock(t *testing.T) {
	e := newUpdateEnv(t)
	old := isTerminal
	isTerminal = func(io.Reader) bool { return true }
	t.Cleanup(func() { isTerminal = old })
	b := releasetest.FakeAgent("v0.5.0", runtime.GOOS, runtime.GOARCH)
	e.srv.offer("v0.5.0", b, b, e.key, "notify", "")
	for _, answer := range []string{"n\n", "y\n"} {
		free := false
		var out, errb bytes.Buffer
		code := Main([]string{"update"}, &lockProbe{dir: e.dir, answer: answer, free: &free}, &out, &errb)
		if !free {
			t.Fatalf("%q: the update lock was held at the prompt", answer)
		}
		if installed := bytes.Equal(e.installed(), b); installed != (answer == "y\n") || (code == 0) != installed {
			t.Fatalf("%q: code %d, installed %v\n%s%s", answer, code, installed, out.String(), errb.String())
		}
	}
	// Taken to install: a held lock stops the install after the yes.
	unlock, err := acquireLockStale(filepath.Join(e.dir, updateLockFile), 0, updateStaleLock)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if code, _, errs := e.run("update", "--yes", "--version", "v0.5.0"); code == 0 || !strings.Contains(errs, "another update is running") {
		t.Fatalf("installed while the lock was held: %d %s", code, errs)
	}
}

func TestAutoUpdateServerDownAndLock(t *testing.T) {
	e := newUpdateEnv(t)
	e.srv.down = true
	before := time.Now()
	runAutoUpdate(e.dir, before)
	st := loadUpdateState(e.dir)
	if !strings.HasPrefix(st.LastResult, "check failed") || st.NextCheck.Before(before.Add(updateRetry)) || st.NextCheck.After(before.Add(updateRetry+updateJitter)) {
		t.Fatalf("down: %+v", st)
	}
	// A held lock: the second run does nothing.
	unlock, err := acquireLockStale(filepath.Join(e.dir, updateLockFile), 0, updateStaleLock)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.down = false
	runAutoUpdate(e.dir, time.Now())
	unlock()
	if len(e.srv.asks) != 0 {
		t.Fatal("ran while another update held the lock")
	}
	if code, _, errs := e.run("update", "--check"); code != 0 {
		t.Fatalf("after unlock: %s", errs)
	}
}

func TestMaybeAutoUpdateSchedules(t *testing.T) {
	dir := t.TempDir()
	starts := 0
	old := startAutoUpdate
	startAutoUpdate = func() error { starts++; return nil }
	t.Cleanup(func() { startAutoUpdate = old })

	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	maybeAutoUpdate(dir, now) // first hook ever: schedules, no check
	st := loadUpdateState(dir)
	if starts != 0 || st.NextCheck.Before(now.Add(updateFirstMin)) || st.NextCheck.After(now.Add(updateFirstMin+updateJitter)) {
		t.Fatalf("first: starts=%d %+v", starts, st)
	}
	maybeAutoUpdate(dir, now.Add(time.Minute))
	if starts != 0 {
		t.Fatal("started before due")
	}
	due := st.NextCheck.Add(time.Second)
	maybeAutoUpdate(dir, due)
	maybeAutoUpdate(dir, due.Add(time.Minute)) // a second hook right after
	if starts != 1 {
		t.Fatalf("starts=%d, want 1", starts)
	}
	if st = loadUpdateState(dir); !st.NextCheck.Equal(due.UTC().Add(time.Hour)) {
		t.Fatalf("provisional next check %v", st.NextCheck)
	}
	// A failing start never fails the caller.
	startAutoUpdate = func() error { return errors.New("no fork for you") }
	maybeAutoUpdate(dir, due.Add(2*time.Hour))
	// Nor does a corrupt state file.
	os.WriteFile(filepath.Join(dir, updateStateFile), []byte("{nope"), 0o600)
	maybeAutoUpdate(dir, due.Add(3*time.Hour))
}

// installBinary and rollbackBinary, with both the Unix and the Windows
// sequence (the latter runs fine on any OS), and a failure half way.
func TestInstallBinarySequences(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			d := t.TempDir()
			exe := filepath.Join(d, "branchwall-agent")
			if goos == "windows" {
				exe += ".exe"
			}
			write := func(p, s string) { os.WriteFile(p, []byte(s), 0o755) }
			read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
			nb := newBinaryPath(exe, goos)
			if goos == "windows" && nb != filepath.Join(d, "branchwall-agent.new.exe") {
				t.Fatalf("windows new path %s", nb)
			}
			write(exe, "v1")
			write(exe+previousSuffix, "v0")
			write(nb, "v2")
			if err := installBinary(exe, nb, goos, osFileOps); err != nil {
				t.Fatal(err)
			}
			if read(exe) != "v2" || read(exe+previousSuffix) != "v1" {
				t.Fatalf("after install: %q %q", read(exe), read(exe+previousSuffix))
			}
			if _, err := os.Stat(nb); err == nil {
				t.Fatal("new file left")
			}
			if err := rollbackBinary(exe, goos, osFileOps); err != nil {
				t.Fatal(err)
			}
			if read(exe) != "v1" || read(exe+previousSuffix) != "v2" {
				t.Fatalf("after rollback: %q %q", read(exe), read(exe+previousSuffix))
			}

			// The final rename fails: the old binary must still be at exe.
			write(nb, "v3")
			failing := osFileOps
			failing.rename = func(from, to string) error {
				if from == nb {
					return errors.New("disk full")
				}
				return os.Rename(from, to)
			}
			if err := installBinary(exe, nb, goos, failing); err == nil {
				t.Fatal("no error")
			}
			if read(exe) != "v1" {
				t.Fatalf("failed install left %q at exe", read(exe))
			}
			// Windows cannot delete a .previous that still runs: stop early,
			// change nothing.
			write(exe+previousSuffix, "running")
			write(nb, "v4")
			locked := osFileOps
			locked.remove = func(p string) error {
				if p == exe+previousSuffix {
					return errors.New("in use")
				}
				return os.Remove(p)
			}
			if err := installBinary(exe, nb, goos, locked); err == nil || read(exe) != "v1" || read(exe+previousSuffix) != "running" {
				t.Fatalf("locked previous: %v %q", err, read(exe))
			}
		})
	}
}

func TestParseVersionLine(t *testing.T) {
	v, p := parseVersionLine("branchwall-agent v0.5.0 (linux/amd64)\n")
	if v != "v0.5.0" || p != "linux/amd64" {
		t.Fatalf("%q %q", v, p)
	}
	if v, _ = parseVersionLine("something-else v1"); v != "" {
		t.Fatal("accepted another program")
	}
	if !sameVersion("v1.2.3", "1.2.3") || sameVersion("", "") || sameVersion("v1.2.3", "v1.2.4") {
		t.Fatal("sameVersion")
	}
	if u, err := resolveDownload("https://branchwall.example/base", "/api/v1/agent/download/v1/x"); err != nil || u != "https://branchwall.example/api/v1/agent/download/v1/x" {
		t.Fatalf("%q %v", u, err)
	}
	if u, _ := resolveDownload("https://branchwall.example:8443", "http://10.0.0.5:8080/api/v1/agent/download/v1/x"); u != "https://branchwall.example:8443/api/v1/agent/download/v1/x" {
		t.Fatalf("server download not on the agent's address: %q", u)
	}
	if u, _ := resolveDownload("https://branchwall.example", "https://mirror.example/files/x"); u != "https://mirror.example/files/x" {
		t.Fatalf("mirror: %q", u)
	}
	if _, err := resolveDownload("https://branchwall.example", "file:///etc/passwd"); err == nil {
		t.Fatal("file URL accepted")
	}
}

func TestStatusShowsBuildAndUpdates(t *testing.T) {
	e := newUpdateEnv(t)
	buildinfo.Source = buildinfo.SourceSelfBuilt
	saveCheck(e.dir, time.Now(), "auto", "update available: v0.5.0 (this is a self-built binary, so it is never replaced automatically)", "v0.5.0")
	code, out, _ := e.run("status")
	h := sha256.Sum256(e.old)
	for _, want := range []string{"Build:      self-built", hex.EncodeToString(h[:]), "never installed automatically: this is a self-built binary (server policy: auto)", "Last check: ", "v0.5.0 is available"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
	if code != 0 {
		t.Fatalf("status %d", code)
	}
}
