package agent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/buildinfo"
	"github.com/branchwall/branchwall/pkg/protocol"
)

// Self-update: `branchwall-agent update`. See docs/protocol.md "Agent
// updates" for the server side.
//
// Steps, each of which stops the update when it fails:
//  1. ask the server (GET /api/v1/agent/update) which release to run;
//  2. check checksums.txt's Ed25519 signature with the release key
//     (buildinfo.VerifyChecksums): a server cannot hand out a binary the
//     release workflow did not sign; and check that the version signed in
//     it is the one the server named, so an old release cannot pass as
//     another;
//  3. download the binary next to this one and check its sha256 against
//     the signed checksums.txt;
//  4. run it with `version` and check it says the expected version;
//  5. swap it in (installBinary), keeping the old one as <binary>.previous.

const (
	updateLockFile  = "update.lock"
	updateStaleLock = 15 * time.Minute // longer than any download
	checkTimeout    = 15 * time.Second
	downloadTimeout = 10 * time.Minute
	maxDownload     = 256 << 20
	runCheckTimeout = 15 * time.Second
	previousSuffix  = ".previous"
)

// Seams for tests: where this binary is, and how signatures are checked.
// Tests inject their own key; production always uses the release key.
var (
	exePath         = selfPath
	verifyChecksums = buildinfo.VerifyChecksums
)

var errNoUpdates = errors.New("this server does not offer agent updates (it has no --agent-dist, or is older than this agent)")

// checkUpdate asks the server which release this agent should run. want is
// a version asked for with --version, or "".
func checkUpdate(ctx context.Context, cfg *Config, want string) (protocol.AgentUpdate, error) {
	q := url.Values{}
	q.Set("os", runtime.GOOS)
	q.Set("arch", runtime.GOARCH)
	q.Set("version", buildinfo.Version)
	q.Set("source", buildinfo.Source)
	if want != "" {
		q.Set("want", want)
	}
	var u protocol.AgentUpdate
	status, err := getJSON(ctx, cfg.Server, cfg.Token, "/api/v1/agent/update?"+q.Encode(), &u)
	switch {
	case status == http.StatusNotFound:
		return u, errNoUpdates
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return u, errors.New("the server rejected this machine's token")
	case err != nil:
		return u, err
	}
	return u, nil
}

// newBinaryPath is where the download goes: next to exe, so the final
// rename stays on one file system.
func newBinaryPath(exe, goos string) string {
	if goos == "windows" {
		return strings.TrimSuffix(exe, ".exe") + ".new.exe"
	}
	return exe + ".new"
}

// installUpdate downloads, verifies and installs u over exe.
func installUpdate(ctx context.Context, server, exe string, u protocol.AgentUpdate) error {
	if u.Version == "" || u.Asset == "" {
		return errors.New("the server named no release")
	}
	if want := protocol.AgentAssetName(runtime.GOOS, runtime.GOARCH); u.Asset != want {
		return fmt.Errorf("the server offered %s, but this machine needs %s", u.Asset, want)
	}
	if !verifyChecksums([]byte(u.Checksums), u.Signature) {
		return errors.New("checksums.txt is not signed by the Branchwall release key; not installing")
	}
	signed, signedOK := buildinfo.ChecksumsVersion([]byte(u.Checksums))
	if !signedOK {
		return errors.New("the signed checksums.txt names no release version; not installing")
	}
	if !buildinfo.SameVersion(signed, u.Version) {
		return fmt.Errorf("the server offered %s, but the signed checksums.txt is release %s; not installing", u.Version, signed)
	}
	sum := protocol.ParseChecksums([]byte(u.Checksums))[u.Asset]
	if sum == "" {
		return fmt.Errorf("the signed checksums.txt has no entry for %s", u.Asset)
	}
	if u.SHA256 != "" && !strings.EqualFold(u.SHA256, sum) {
		return errors.New("the server's sha256 differs from the signed checksums.txt; not installing")
	}
	src, err := resolveDownload(server, u.URL)
	if err != nil {
		return err
	}
	tmp := newBinaryPath(exe, runtime.GOOS)
	_ = os.Remove(tmp)
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	got, err := download(ctx, src, tmp)
	if err != nil {
		return err
	}
	if got != sum {
		return fmt.Errorf("the download's sha256 (%s) does not match the signed checksums.txt (%s); not installing", got, sum)
	}
	if err := os.Chmod(tmp, 0o755); err != nil && !isWindows {
		return err
	}
	if err := checkRuns(ctx, tmp, u.Version); err != nil {
		return err
	}
	if err := installBinary(exe, tmp, runtime.GOOS, osFileOps); err != nil {
		return err
	}
	ok = true
	return nil
}

// resolveDownload makes the reply's url absolute against the server. A
// download on the server itself always goes to the address this agent
// uses, whatever host the reply names: behind a proxy the server may only
// know an internal one.
func resolveDownload(server, ref string) (string, error) {
	base, err := url.Parse(strings.TrimRight(server, "/") + "/")
	if err != nil {
		return "", err
	}
	r, err := url.Parse(ref)
	if err != nil || ref == "" {
		return "", errors.New("the server gave no download address")
	}
	if strings.HasPrefix(r.Path, "/api/v1/agent/download/") {
		r = &url.URL{Path: r.Path, RawPath: r.RawPath}
	}
	u := base.ResolveReference(r)
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", errors.New("the download address is not http(s)")
	}
	return u.String(), nil
}

// download writes url to path (created new, 0600 until checked) and
// returns its sha256. No token is sent: release files are public.
func download(ctx context.Context, src, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	req, err := newRequest(ctx, http.MethodGet, src, "", nil)
	if err != nil {
		return "", err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxDownload+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", fmt.Errorf("download failed: %w", err)
	}
	if n > maxDownload {
		return "", errors.New("download too large")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// checkRuns runs `bin version` and checks it reports version: a binary
// that does not start, or is not the release it claims, is never installed.
func checkRuns(ctx context.Context, bin, version string) error {
	ctx, cancel := context.WithTimeout(ctx, runCheckTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "version")
	cmd.Env = append(os.Environ(), "BRANCHWALL_NO_DETACH=1")
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("the new binary does not run (%v); not installing", err)
	}
	got, plat := parseVersionLine(string(out))
	if !sameVersion(got, version) {
		return fmt.Errorf("the new binary says it is %q, not %s; not installing", got, version)
	}
	if plat != "" && plat != runtime.GOOS+"/"+runtime.GOARCH {
		return fmt.Errorf("the new binary is for %s, not %s/%s; not installing", plat, runtime.GOOS, runtime.GOARCH)
	}
	return nil
}

// parseVersionLine reads "branchwall-agent v0.5.0 (linux/amd64) …".
func parseVersionLine(s string) (version, platform string) {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	f := strings.Fields(line)
	if len(f) < 2 || f[0] != agentName {
		return "", ""
	}
	if len(f) >= 3 && strings.HasPrefix(f[2], "(") && strings.HasSuffix(f[2], ")") {
		platform = strings.Trim(f[2], "()")
	}
	return f[1], platform
}

func sameVersion(a, b string) bool {
	return a != "" && strings.TrimPrefix(a, "v") == strings.TrimPrefix(b, "v")
}

// ------------------------------------------------------------------ swapping binaries

// fileOps is what installBinary and rollbackBinary need from the OS, so the
// Windows sequence can be tested anywhere.
type fileOps struct {
	rename func(from, to string) error
	link   func(from, to string) error
	remove func(path string) error
}

var osFileOps = fileOps{rename: os.Rename, link: linkOrCopy, remove: os.Remove}

// linkOrCopy hard-links from to to, or copies it when links are not
// possible (some file systems).
func linkOrCopy(from, to string) error {
	if err := os.Link(from, to); err == nil {
		return nil
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fi.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(to)
		return err
	}
	return out.Close()
}

func removeIfExists(ops fileOps, p string) error {
	if err := ops.remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// installBinary puts newBin at exe and keeps the old exe as exe.previous.
//
// Unix: exe is hard-linked to exe.previous, then newBin is renamed over
// exe. rename is atomic, so a hook starting at that moment runs either the
// old or the new binary, never nothing. Running processes keep the old file.
//
// Windows: a running .exe cannot be replaced or deleted, but it can be
// renamed. So exe is renamed to exe.previous and newBin renamed to exe; if
// the second step fails the first is undone. Between the two renames (a
// moment) a hook that starts finds no binary and fails; the tools treat a
// failed hook as a no-op. A still running old process keeps working from
// exe.previous, which is why the old .previous is deleted first (it can
// only be deleted once nothing runs from it).
func installBinary(exe, newBin, goos string, ops fileOps) error {
	prev := exe + previousSuffix
	if err := removeIfExists(ops, prev); err != nil {
		return fmt.Errorf("cannot remove the old %s: %w", filepath.Base(prev), err)
	}
	if goos == "windows" {
		if err := ops.rename(exe, prev); err != nil {
			return fmt.Errorf("cannot move the running binary aside: %w", err)
		}
		if err := ops.rename(newBin, exe); err != nil {
			if rerr := ops.rename(prev, exe); rerr != nil {
				return fmt.Errorf("cannot put the new binary in place (%v), nor the old one back (%v): the old one is at %s", err, rerr, prev)
			}
			return fmt.Errorf("cannot put the new binary in place: %w", err)
		}
		return nil
	}
	if err := ops.link(exe, prev); err != nil {
		return fmt.Errorf("cannot keep the old binary as %s: %w", filepath.Base(prev), err)
	}
	if err := ops.rename(newBin, exe); err != nil {
		_ = ops.remove(prev)
		return fmt.Errorf("cannot put the new binary in place: %w", err)
	}
	return nil
}

// rollbackBinary swaps exe and exe.previous, so a second rollback goes
// forward again. Unix keeps exe present throughout (link, then rename over
// it); Windows renames, as in installBinary.
func rollbackBinary(exe, goos string, ops fileOps) error {
	prev := exe + previousSuffix
	tmp := exe + ".rollback"
	if err := removeIfExists(ops, tmp); err != nil {
		return err
	}
	if goos == "windows" {
		if err := ops.rename(exe, tmp); err != nil {
			return fmt.Errorf("cannot move the running binary aside: %w", err)
		}
	} else if err := ops.link(exe, tmp); err != nil {
		return fmt.Errorf("cannot keep the current binary: %w", err)
	}
	if err := ops.rename(prev, exe); err != nil {
		if goos == "windows" {
			_ = ops.rename(tmp, exe)
		} else {
			_ = ops.remove(tmp)
		}
		return fmt.Errorf("cannot put %s back: %w", filepath.Base(prev), err)
	}
	if err := ops.rename(tmp, prev); err != nil {
		return fmt.Errorf("rolled back, but could not keep the newer binary as %s: %w", filepath.Base(prev), err)
	}
	return nil
}

// ------------------------------------------------------------------ the command

func cmdUpdate(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	f, err := parseFlags(args, []string{"version"}, []string{"check", "yes", "y", "auto", "rollback"})
	if err != nil || len(f.positional) > 0 {
		fmt.Fprintln(stderr, "usage: branchwall-agent update [--check] [--version <vX.Y.Z>] [--yes] | update --rollback")
		return 2
	}
	dir, err := ConfigDir()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if f.bools["auto"] {
		runAutoUpdate(dir, time.Now())
		return 0
	}
	exe, err := exePath()
	if err != nil {
		fmt.Fprintln(stderr, "cannot find the agent's own path:", err)
		return 1
	}
	// The lock is taken only to change the binary: not while asking the
	// server, and never while waiting at the y/N prompt, where it would
	// stop the daily automatic check for as long as nobody answers.
	lock := func() (func(), bool) {
		unlock, err := acquireLockStale(filepath.Join(dir, updateLockFile), 0, updateStaleLock)
		if err != nil {
			if errors.Is(err, errLockTimeout) {
				fmt.Fprintln(stderr, "another update is running; try again in a minute.")
			} else {
				fmt.Fprintln(stderr, "cannot take the update lock:", err)
			}
			return nil, false
		}
		return unlock, true
	}
	if f.bools["rollback"] {
		unlock, ok := lock()
		if !ok {
			return 1
		}
		defer unlock()
		return cmdRollback(dir, exe, stdout, stderr)
	}
	cfg, err := LoadConfig(dir)
	if err != nil || cfg == nil {
		fmt.Fprintln(stderr, "Not joined: updates come from the Branchwall server. Run join first, or reinstall with the install script.")
		return 1
	}
	want := f.values["version"]
	if want != "" && !protocol.ValidAgentVersion(want) {
		fmt.Fprintln(stderr, "--version wants a release such as v0.5.0")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	u, err := checkUpdate(ctx, cfg, want)
	cancel()
	now := time.Now()
	if err != nil {
		fmt.Fprintln(stderr, "update check failed:", err)
		saveCheck(dir, now, "", "check failed: "+err.Error(), "")
		return 1
	}
	fmt.Fprintf(stdout, "This agent: %s (%s), %s\n", buildinfo.Version, buildinfo.Source, exe)
	fmt.Fprintf(stdout, "Server:     %s; policy %s%s\n", u.Reason, u.Mode, pinNote(u.Pinned))
	avail := ""
	if u.Update {
		avail = u.Version
	}
	if !u.Update {
		saveCheck(dir, now, u.Mode, u.Reason, "")
		fmt.Fprintln(stdout, "Nothing to do.")
		return 0
	}
	if f.bools["check"] {
		saveCheck(dir, now, u.Mode, u.Reason, avail)
		fmt.Fprintf(stdout, "Run branchwall-agent update to install %s.\n", u.Version)
		return 0
	}
	if !buildinfo.Official() {
		fmt.Fprintf(stdout, "Note: this is a self-built binary; it will be replaced by the official %s build.\n", u.Version)
	}
	if !f.bools["yes"] && !f.bools["y"] {
		if !isTerminal(stdin) {
			fmt.Fprintln(stderr, "not a terminal: add --yes to install without asking.")
			return 1
		}
		fmt.Fprintf(stdout, "Install %s over %s? [y/N] ", u.Version, exe)
		line, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(stdout, "Not installed.")
			return 1
		}
	}
	unlock, ok := lock()
	if !ok {
		return 1
	}
	defer unlock()
	ctx, cancel = context.WithTimeout(context.Background(), downloadTimeout)
	err = installUpdate(ctx, cfg.Server, exe, u)
	cancel()
	if err != nil {
		fmt.Fprintln(stderr, "update failed:", err)
		updateLogf(dir, "manual update to %s failed: %v", u.Version, err)
		saveCheck(dir, now, u.Mode, "update to "+u.Version+" failed: "+err.Error(), avail)
		return 1
	}
	updateLogf(dir, "manual update: %s -> %s", buildinfo.Version, u.Version)
	saveCheck(dir, now, u.Mode, "updated "+buildinfo.Version+" -> "+u.Version, "")
	fmt.Fprintf(stdout, "Updated to %s (signature, sha256 and a test run all checked).\n", u.Version)
	fmt.Fprintf(stdout, "The previous binary is kept as %s; branchwall-agent update --rollback puts it back.\n", exe+previousSuffix)
	if isWindows {
		fmt.Fprintln(stdout, "Hooks already running keep the old binary until they finish.")
	}
	return 0
}

func pinNote(pin string) string {
	if pin == "" {
		return ""
	}
	return ", pinned to " + pin
}

func cmdRollback(dir, exe string, stdout, stderr io.Writer) int {
	prev := exe + previousSuffix
	if _, err := os.Stat(prev); err != nil {
		fmt.Fprintf(stderr, "no previous binary at %s: nothing to roll back to.\n", prev)
		return 1
	}
	if !isWindows {
		// The previous binary was checked when it was installed; check it
		// still starts before putting it back.
		ctx, cancel := context.WithTimeout(context.Background(), runCheckTimeout)
		out, err := exec.CommandContext(ctx, prev, "version").Output()
		cancel()
		if v, _ := parseVersionLine(string(out)); err != nil || v == "" {
			fmt.Fprintf(stderr, "%s does not run (%v); not rolling back.\n", prev, err)
			return 1
		}
	}
	if err := rollbackBinary(exe, runtime.GOOS, osFileOps); err != nil {
		fmt.Fprintln(stderr, "rollback failed:", err)
		return 1
	}
	updateLogf(dir, "rolled back: %s is now the previous binary", buildinfo.Version)
	fmt.Fprintf(stdout, "Rolled back. %s is now the binary that was there before; the one you ran (%s) is kept as %s.\n", exe, buildinfo.Version, prev)
	fmt.Fprintln(stdout, "If the server's policy is auto, set \"auto_update\": false in config.json (or ask the admin to pin a version) so it is not updated again tomorrow.")
	return 0
}

// isTerminal says whether r is a terminal to ask y/N on; tests replace it.
var isTerminal = func(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
