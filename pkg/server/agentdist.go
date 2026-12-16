package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/branchwall/branchwall/pkg/buildinfo"
	"github.com/branchwall/branchwall/pkg/protocol"
)

// Agent releases served by the server (--agent-dist, Options.AgentDist).
//
// Layout: one folder per release, named by its version, holding the release
// assets exactly as published:
//
//	<dist>/v0.5.0/branchwall-agent_linux_amd64
//	<dist>/v0.5.0/branchwall-agent_windows_amd64.exe
//	<dist>/v0.5.0/checksums.txt
//	<dist>/v0.5.0/checksums.txt.sig
//
// A folder is used only when checksums.txt.sig is a valid release signature
// over checksums.txt (buildinfo.VerifyChecksums) and the version signed in
// checksums.txt is the folder's name, and then only the agent binaries whose
// sha256 matches checksums.txt. (Without the version check, an old signed
// release copied into a newer version's folder would be served as that
// version.) Anything else is skipped
// with a warning. The folder is re-read at most once a minute, so new
// releases can be dropped in while the server runs.

const (
	distRescan      = time.Minute
	maxChecksums    = 64 << 10
	maxAgentBinary  = 256 << 20
	distLatestAlias = "latest"
)

type distVersion struct {
	version   string
	checksums []byte
	sig       string
	assets    map[string]string // asset name -> sha256 hex, verified
	sumsHash  [32]byte          // of checksums + sig, to skip re-verifying
}

// platforms returns the version's "os/arch" list, sorted.
func (v *distVersion) platforms() []string {
	var out []string
	for name := range v.assets {
		if goos, goarch, ok := protocol.ParseAgentAssetName(name); ok {
			out = append(out, goos+"/"+goarch)
		}
	}
	sort.Strings(out)
	return out
}

type agentDist struct {
	fsys fs.FS
	// verify checks checksums.txt's signature. buildinfo.VerifyChecksums
	// unless a test injects its own key (the only way to skip the release
	// key); see setDistVerifier.
	verify func(checksums []byte, sig string) bool
	log    *slog.Logger
	now    func() time.Time

	mu       sync.Mutex
	scanned  time.Time
	versions map[string]*distVersion
	warned   map[string][32]byte // folder -> content already warned about
}

func newAgentDist(fsys fs.FS, log *slog.Logger, now func() time.Time) *agentDist {
	return &agentDist{fsys: fsys, verify: buildinfo.VerifyChecksums, log: log, now: now,
		versions: map[string]*distVersion{}, warned: map[string][32]byte{}}
}

// snapshot returns the verified versions, re-reading the folder when due.
func (d *agentDist) snapshot() map[string]*distVersion {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.scanned.IsZero() || d.now().Sub(d.scanned) >= distRescan {
		d.scan()
		d.scanned = d.now()
	}
	return d.versions
}

// setVerifier replaces the signature check and forces a re-read. Only for
// tests, which sign their releases with their own key: there is no option
// or flag that skips the release key.
func (d *agentDist) setVerifier(fn func(checksums []byte, sig string) bool) {
	d.mu.Lock()
	d.verify = fn
	d.scanned = time.Time{}
	d.versions = map[string]*distVersion{}
	d.mu.Unlock()
}

// rescan forces the next snapshot to re-read the folder.
func (d *agentDist) rescan() {
	d.mu.Lock()
	d.scanned = time.Time{}
	d.mu.Unlock()
}

func (d *agentDist) warn(folder string, h [32]byte, msg string, args ...any) {
	if d.warned[folder] == h {
		return
	}
	d.warned[folder] = h
	d.log.Warn(msg, append([]any{"folder", folder}, args...)...)
}

func (d *agentDist) scan() {
	ents, err := fs.ReadDir(d.fsys, ".")
	if err != nil {
		d.warn(".", [32]byte{1}, "agent releases: cannot read the folder", "err", err)
		d.versions = map[string]*distVersion{}
		return
	}
	next := map[string]*distVersion{}
	for _, e := range ents {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		if _, ok := protocol.ParseVersion(name); !ok || !protocol.ValidAgentVersion(name) {
			d.warn(name, [32]byte{2}, "agent releases: folder name is not a version (want e.g. v0.5.0); skipped")
			continue
		}
		sums, err1 := readLimited(d.fsys, path.Join(name, protocol.ChecksumsFile), maxChecksums)
		sig, err2 := readLimited(d.fsys, path.Join(name, protocol.ChecksumsSigFile), 4<<10)
		if err1 != nil || err2 != nil {
			d.warn(name, [32]byte{3}, "agent releases: no checksums.txt and checksums.txt.sig (unsigned release); skipped")
			continue
		}
		h := sha256.Sum256(append(append([]byte{}, sums...), sig...))
		if old := d.versions[name]; old != nil && old.sumsHash == h {
			next[name] = old
			continue
		}
		if !d.verify(sums, string(sig)) {
			d.warn(name, h, "agent releases: checksums.txt.sig is not a valid release signature; skipped")
			continue
		}
		if signed, ok := buildinfo.ChecksumsVersion(sums); !ok || !buildinfo.SameVersion(signed, name) {
			d.warn(name, h, "agent releases: the signed checksums.txt is not for this folder's version; skipped", "signed_version", signed)
			continue
		}
		v := &distVersion{version: name, checksums: sums, sig: strings.TrimSpace(string(sig)), assets: map[string]string{}, sumsHash: h}
		for asset, want := range protocol.ParseChecksums(sums) {
			if _, _, ok := protocol.ParseAgentAssetName(asset); !ok {
				continue // server binaries and anything else
			}
			got, err := hashFile(d.fsys, path.Join(name, asset))
			switch {
			case errors.Is(err, fs.ErrNotExist):
				// Listed but not copied here: fine, that platform is not offered.
			case err != nil:
				d.log.Warn("agent releases: cannot read a binary; skipped", "folder", name, "asset", asset, "err", err)
			case got != want:
				d.log.Warn("agent releases: binary does not match checksums.txt; skipped", "folder", name, "asset", asset)
			default:
				v.assets[asset] = want
			}
		}
		if len(v.assets) == 0 {
			d.warn(name, h, "agent releases: no agent binaries matching checksums.txt; skipped")
			continue
		}
		d.log.Info("agent release loaded", "version", name, "platforms", strings.Join(v.platforms(), " "))
		next[name] = v
	}
	d.versions = next
}

func readLimited(fsys fs.FS, name string, max int64) ([]byte, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, errors.New("too large")
	}
	return b, nil
}

func hashFile(fsys fs.FS, name string) (string, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxAgentBinary+1))
	if err != nil {
		return "", err
	}
	if n > maxAgentBinary {
		return "", errors.New("too large")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// latest returns the newest release without a pre-release suffix that has
// a binary for asset ("" = any platform).
func latestVersion(vs map[string]*distVersion, asset string) *distVersion {
	var best *distVersion
	for _, v := range vs {
		if protocol.IsPrerelease(v.version) {
			continue
		}
		if asset != "" {
			if _, ok := v.assets[asset]; !ok {
				continue
			}
		}
		if best == nil {
			best = v
			continue
		}
		if c, _ := protocol.CompareVersions(v.version, best.version); c > 0 || (c == 0 && v.version > best.version) {
			best = v
		}
	}
	return best
}

// findVersion looks a version up with or without its "v".
func findVersion(vs map[string]*distVersion, want string) *distVersion {
	if v := vs[want]; v != nil {
		return v
	}
	if strings.HasPrefix(want, "v") {
		return vs[want[1:]]
	}
	return vs["v"+want]
}

// ------------------------------------------------------------------ routes

// handleAgentUpdate serves GET /api/v1/agent/update for an agent.
func (s *Server) handleAgentUpdate(w http.ResponseWriter, r *http.Request, person string) {
	q := r.URL.Query()
	goos, goarch := q.Get("os"), q.Get("arch")
	cur, src, want := q.Get("version"), q.Get("source"), q.Get("want")
	if !protocol.ValidGoName(goos) || !protocol.ValidGoName(goarch) {
		httpError(w, http.StatusBadRequest, "os and arch must be Go names, e.g. os=linux&arch=amd64")
		return
	}
	if (cur != "" && !protocol.ValidAgentVersion(cur)) || (want != "" && !protocol.ValidAgentVersion(want)) {
		httpError(w, http.StatusBadRequest, "bad version")
		return
	}
	if src != "" && src != protocol.AgentSourceOfficial && src != protocol.AgentSourceSelfBuilt {
		httpError(w, http.StatusBadRequest, `source must be "official" or "self-built"`)
		return
	}
	writeJSON(w, http.StatusOK, s.agentUpdateFor(r, goos, goarch, cur, src, want))
}

// agentUpdateFor works out the update reply for one agent. src is the
// agent's build source ("official", "self-built" or empty if unsaid).
func (s *Server) agentUpdateFor(r *http.Request, goos, goarch, cur, src, want string) protocol.AgentUpdate {
	pol := s.snap.Load().updatePolicy.Normalize()
	out := protocol.AgentUpdate{Mode: pol.Mode, Pinned: pol.Pin}
	if s.dist == nil {
		out.Reason = "this server does not serve agent releases"
		return out
	}
	vs := s.dist.snapshot()
	asset := protocol.AgentAssetName(goos, goarch)
	if l := latestVersion(vs, asset); l != nil {
		out.Latest = l.version
	}
	var target *distVersion
	var why string
	switch {
	case want != "":
		why = "asked for"
		if target = findVersion(vs, want); target == nil {
			out.Reason = "version " + want + " is not on this server"
			return out
		}
	case pol.Pin != "":
		why = "pinned"
		if target = findVersion(vs, pol.Pin); target == nil {
			out.Reason = "the pinned version " + pol.Pin + " is not on this server"
			return out
		}
	default:
		if target = latestVersion(vs, asset); target == nil {
			out.Reason = "this server has no agent release for " + goos + "/" + goarch
			return out
		}
	}
	sum, ok := target.assets[asset]
	if !ok {
		out.Reason = "version " + target.version + " has no binary for " + goos + "/" + goarch
		return out
	}
	out.Version, out.Asset, out.SHA256 = target.version, asset, sum
	out.Checksums, out.Signature = string(target.checksums), target.sig
	out.URL = s.downloadURL(r, target.version, asset)

	c, comparable := compareAgent(cur, target.version)
	switch {
	case cur == "":
		out.Update, out.Reason = true, "the agent did not say its version"
	case !comparable:
		out.Update, out.Reason = true, "this agent ("+cur+") is not a release build"
	case c == 0 && why == "asked for" && src != protocol.AgentSourceOfficial:
		// The same version, but not the official build of it: asked for
		// by name, so the official build replaces it.
		out.Update, out.Reason = true, "the official "+target.version+" is asked for (this agent is a "+orUnknown(src)+" build of it)"
	case c == 0:
		out.Reason = "up to date (" + target.version + ")"
	case c < 0:
		out.Update, out.Reason = true, target.version+" is available (this agent runs "+cur+")"
	case why != "":
		// Older than the agent: only when pinned or asked for.
		out.Update, out.Reason = true, target.version+" is "+why+" (this agent runs the newer "+cur+")"
	default:
		out.Reason = "this agent (" + cur + ") is newer than the newest release here (" + target.version + ")"
	}
	return out
}

// downloadURL is where agents fetch a release file: on --public-url when
// set, else on the address the request came to.
func (s *Server) downloadURL(r *http.Request, version, asset string) string {
	p := "/api/v1/agent/download/" + url.PathEscape(version) + "/" + url.PathEscape(asset)
	if s.cfg.PublicURL != "" {
		return s.cfg.PublicURL + p
	}
	if r == nil || r.Host == "" {
		return p
	}
	scheme := "http"
	if forwardedHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host + p
}

// handleAgentDownload serves GET /api/v1/agent/download/{version}/{asset}:
// the release files, without a token (they are not secret). "latest" as
// the version is answered with a redirect to the concrete version (see
// redirectLatest), so every file of one install comes from one release.
func (s *Server) handleAgentDownload(w http.ResponseWriter, r *http.Request) {
	if s.dist == nil {
		httpError(w, http.StatusNotFound, "this server does not serve agent releases")
		return
	}
	if r.PathValue("version") == distLatestAlias {
		s.redirectLatest(w, r)
		return
	}
	if !s.dlLimit.allow(rateKey(ClientIP(r))) {
		w.Header().Set("Retry-After", "10")
		httpError(w, http.StatusTooManyRequests, "too many downloads; wait a minute")
		return
	}
	version, asset := r.PathValue("version"), r.PathValue("asset")
	vs := s.dist.snapshot()
	v := findVersion(vs, version)
	if v == nil {
		httpError(w, http.StatusNotFound, "no such agent release on this server")
		return
	}
	var body []byte
	switch asset {
	case protocol.ChecksumsFile:
		body = v.checksums
	case protocol.ChecksumsSigFile:
		body = []byte(v.sig + "\n")
	default:
		sum, ok := v.assets[asset]
		if !ok {
			httpError(w, http.StatusNotFound, "no such file in release "+v.version)
			return
		}
		f, err := s.dist.fsys.Open(path.Join(v.version, asset))
		if err != nil {
			httpError(w, http.StatusNotFound, "no such file in release "+v.version)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+asset+`"`)
		w.Header().Set("ETag", `"`+sum[:32]+`"`)
		w.Header().Set("Cache-Control", "no-cache")
		modtime := time.Time{}
		if fi, err := f.Stat(); err == nil {
			modtime = fi.ModTime()
		}
		if rs, ok := f.(io.ReadSeeker); ok {
			http.ServeContent(w, r, asset, modtime, rs)
			return
		}
		b, err := io.ReadAll(io.LimitReader(f, maxAgentBinary))
		if err != nil {
			httpError(w, http.StatusInternalServerError, "read failed")
			return
		}
		http.ServeContent(w, r, asset, modtime, bytes.NewReader(b))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(body)
}

// redirectLatest answers GET /api/v1/agent/download/latest/{asset} with a
// 302 to the same file of one concrete release: what the update policy
// gives a new install, the pin when there is one, else the newest release
// overall (no pre-release). Every asset resolves the same way, so a binary
// and checksums.txt fetched through "latest" always belong together; when
// that release has no binary for the asked platform the answer is 404,
// never an older release's binary. The Location is relative, so it works
// wherever the handler is mounted.
func (s *Server) redirectLatest(w http.ResponseWriter, r *http.Request) {
	asset := r.PathValue("asset")
	_, _, isBinary := protocol.ParseAgentAssetName(asset)
	if !isBinary && asset != protocol.ChecksumsFile && asset != protocol.ChecksumsSigFile {
		httpError(w, http.StatusNotFound, "no such file in an agent release")
		return
	}
	vs := s.dist.snapshot()
	var v *distVersion
	if pin := s.snap.Load().updatePolicy.Pin; pin != "" {
		if v = findVersion(vs, pin); v == nil {
			httpError(w, http.StatusNotFound, "the pinned agent release "+pin+" is not on this server")
			return
		}
	} else if v = latestVersion(vs, ""); v == nil {
		httpError(w, http.StatusNotFound, "no agent release on this server")
		return
	}
	if _, ok := v.assets[asset]; isBinary && !ok {
		httpError(w, http.StatusNotFound, "the latest agent release on this server, "+v.version+", has no "+asset+
			"; download a release that has one by its version instead of latest")
		return
	}
	// Set by hand: http.Redirect would make the path absolute from
	// r.URL.Path, which is wrong behind http.StripPrefix.
	w.Header().Set("Location", "../"+v.version+"/"+asset)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusFound)
	fmt.Fprintf(w, "latest is %s\n", v.version)
}

// ------------------------------------------------------------------ settings page

// agentVersionsInfo is the release list for GET /admin/api/agent-update.
type agentVersionsInfo struct {
	Version   string   `json:"version"`
	Platforms []string `json:"platforms"`
}

func (s *Server) distVersions() []agentVersionsInfo {
	out := []agentVersionsInfo{}
	if s.dist == nil {
		return out
	}
	for _, v := range s.dist.snapshot() {
		out = append(out, agentVersionsInfo{Version: v.version, Platforms: v.platforms()})
	}
	sort.Slice(out, func(i, j int) bool {
		c, _ := protocol.CompareVersions(out[i].Version, out[j].Version)
		if c == 0 {
			return out[i].Version > out[j].Version
		}
		return c > 0
	})
	return out
}

// markUpdates fills each token's AgentUpdate state (settings page, people).
func (s *Server) markUpdates(people []PersonInfo) {
	var vs map[string]*distVersion
	if s.dist != nil {
		vs = s.dist.snapshot()
	}
	pol := s.snap.Load().updatePolicy
	for i := range people {
		for j := range people[i].Tokens {
			t := &people[i].Tokens[j]
			if t.Agent == nil {
				continue
			}
			if t.AgentOutdated {
				t.AgentUpdate = AgentUpdateOutdated
			}
			if vs == nil || t.Agent.OS == "" {
				continue
			}
			asset := protocol.AgentAssetName(t.Agent.OS, t.Agent.Arch)
			var target *distVersion
			if pol.Pin != "" {
				target = findVersion(vs, pol.Pin)
			} else {
				target = latestVersion(vs, asset)
			}
			if target == nil {
				continue
			}
			if _, ok := target.assets[asset]; !ok {
				continue
			}
			t.AgentTarget = target.version
			if t.AgentUpdate != "" {
				continue
			}
			c, ok := compareAgent(t.Agent.Version, target.version)
			switch {
			case ok && c == 0:
				t.AgentUpdate = AgentUpdateCurrent
			case !ok || c < 0 || pol.Pin != "":
				t.AgentUpdate = AgentUpdateAvailable
			default:
				t.AgentUpdate = AgentUpdateCurrent // newer than anything here
			}
		}
	}
}

// TokenInfo.AgentUpdate values.
const (
	AgentUpdateCurrent   = "current"
	AgentUpdateAvailable = "available"
	AgentUpdateOutdated  = "outdated"
)

// reAfterTag matches `git describe` versions of a build made from a tag's
// commit with local changes (v0.5.0-dirty) or after it (v0.5.0-3-gabc1234,
// with or without -dirty). Such a build is newer than the tag.
var reAfterTag = regexp.MustCompile(`^(v?[0-9]+\.[0-9]+\.[0-9]+)(?:-[0-9]+-g[0-9a-f]{4,40}(?:-dirty)?|-dirty)$`)

// compareAgent orders a running version against a release for updates:
// -1 when cur is older (the release is an update), 0 when it is that
// release, 1 when it is newer. Unlike protocol.CompareVersions, which
// compares cores only (for the "outdated" badge), this follows semver: a
// pre-release or development build ranks below the release it precedes
// (v0.5.0-dev.abc and v0.5.0-rc.1 are older than v0.5.0), while a
// `git describe` build after a tag ranks above that tag. ok is false when
// cur is not a version at all ("dev", a commit hash).
func compareAgent(cur, release string) (cmp int, ok bool) {
	if m := reAfterTag.FindStringSubmatch(cur); m != nil {
		c, ok := buildinfo.CompareSemver(m[1], release)
		if ok && c == 0 {
			return 1, true
		}
		return c, ok
	}
	return buildinfo.CompareSemver(cur, release)
}

func orUnknown(src string) string {
	if src == "" {
		return "possibly self-built"
	}
	return src
}
