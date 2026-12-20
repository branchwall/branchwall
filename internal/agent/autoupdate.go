package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/buildinfo"
	"github.com/branchwall/branchwall/pkg/protocol"
)

// Automatic update checks.
//
// A hook never talks to the server about updates and never waits for one.
// It only reads update.json (a few hundred bytes); about once a day, when
// the check is due, it moves the due time an hour on (so other hooks don't
// start a second check) and starts `branchwall-agent update --auto`
// detached, like the sender. That process takes update.lock, so one runs at
// a time, asks the server, and installs or only notes the update by the
// rules in decideAuto. It logs to update.log in the config folder (rotated
// at updateLogMax, one old file kept) and sets the next check 24 hours on
// plus up to updateJitter, so a team's machines do not all ask at once.

const (
	updateStateFile = "update.json"
	updateLogFile   = "update.log"
	updateLogMax    = 128 << 10
	updateEvery     = 24 * time.Hour
	updateJitter    = 4 * time.Hour
	updateRetry     = 6 * time.Hour // after a failed check
	updateFirstMin  = 10 * time.Minute
)

// UpdateState is update.json: when to check next, and how the last check went.
type UpdateState struct {
	NextCheck  time.Time `json:"next_check"`
	LastCheck  time.Time `json:"last_check,omitempty"`
	LastResult string    `json:"last_result,omitempty"`
	Mode       string    `json:"mode,omitempty"`      // the server's policy at the last check
	Available  string    `json:"available,omitempty"` // a version the server offers that is not installed
	// Agent is the version of the binary that made the last check. A check
	// by another binary (before a reinstall or a manual swap) says nothing
	// about this one: status shows it as such (current).
	Agent string `json:"agent,omitempty"`
}

// current says whether the last check describes the running binary: it was
// made by this version, or it was the check that installed this version
// ("updated X -> <this>"). Records from agents before the Agent field count
// as current unless they name this version as available or another
// version as the one running.
func (s UpdateState) current(version string) bool {
	if s.LastResult == "" {
		return true
	}
	if strings.HasPrefix(s.LastResult, "updated ") && strings.HasSuffix(s.LastResult, " -> "+version) {
		return true
	}
	if s.Agent != "" {
		return s.Agent == version
	}
	if s.Available == version {
		return false
	}
	if i := strings.Index(s.LastResult, "(this agent runs "); i >= 0 {
		return strings.HasPrefix(s.LastResult[i:], "(this agent runs "+version+")")
	}
	return true
}

func loadUpdateState(dir string) UpdateState {
	var s UpdateState
	if b, err := os.ReadFile(filepath.Join(dir, updateStateFile)); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

func saveUpdateState(dir string, s UpdateState) {
	if b, err := json.Marshal(s); err == nil {
		_ = writeFileAtomicNoSync(filepath.Join(dir, updateStateFile), b, 0o600)
	}
}

// saveCheck records a check's outcome and schedules the next one.
func saveCheck(dir string, now time.Time, mode, result, available string) {
	s := loadUpdateState(dir)
	s.LastCheck, s.LastResult, s.Mode, s.Available = now.UTC(), result, mode, available
	s.Agent = buildinfo.Version
	s.NextCheck = now.UTC().Add(updateEvery + jitter(updateJitter))
	saveUpdateState(dir, s)
}

func jitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return time.Duration(rand.Int64N(int64(d)))
}

// autoUpdateEnv reads BRANCHWALL_AUTO_UPDATE: off/0/false/no turns off
// installing on this machine.
func autoUpdateEnvOff() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("BRANCHWALL_AUTO_UPDATE"))) {
	case "0", "off", "false", "no":
		return true
	}
	return false
}

// localAutoUpdate says whether this machine lets the agent install updates
// on its own, and if not, why.
func localAutoUpdate(cfg *Config) (bool, string) {
	if autoUpdateEnvOff() {
		return false, "BRANCHWALL_AUTO_UPDATE is off"
	}
	if cfg != nil && cfg.AutoUpdate != nil && !*cfg.AutoUpdate {
		return false, `"auto_update": false in config.json`
	}
	return true, ""
}

// startAutoUpdate is how the hook starts the background check; tests
// replace it.
var startAutoUpdate = func() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return startDetached(exe, "update", "--auto")
}

// maybeAutoUpdate is called by every hook after it queued its event. It
// must stay cheap and must never fail the hook.
func maybeAutoUpdate(dir string, now time.Time) {
	defer func() { _ = recover() }()
	s := loadUpdateState(dir)
	if s.NextCheck.IsZero() {
		// First hook after join (or after an upgrade from an agent without
		// updates): schedule the first check a little later, spread out.
		s.NextCheck = now.UTC().Add(updateFirstMin + jitter(updateJitter))
		saveUpdateState(dir, s)
		return
	}
	if now.Before(s.NextCheck) {
		return
	}
	s.NextCheck = now.UTC().Add(time.Hour) // provisional; update --auto sets the real one
	saveUpdateState(dir, s)
	if err := startAutoUpdate(); err != nil {
		debugf("auto-update: %v", err)
	}
}

// autoDecision is what `update --auto` does with a server reply.
type autoDecision struct {
	install bool
	result  string // for update.json and the log
}

// decideAuto applies the rules: the server's mode, this machine's
// setting, the binary's source, and no downgrades. Versions are ordered by
// semver precedence, so v0.5.0-rc.1 is older than v0.5.0, and a version
// that cannot be ordered is never installed automatically. The server's
// pin moves an agent to an older version only when this machine allows it
// (cfg.AutoDowngrade); otherwise only `branchwall-agent update` by hand
// follows such a pin.
func decideAuto(u protocol.AgentUpdate, official bool, localOK bool, localWhy string, allowDowngrade bool) autoDecision {
	switch {
	case !u.Update:
		return autoDecision{result: u.Reason}
	case u.Mode == protocol.UpdateOff:
		return autoDecision{result: "update available: " + u.Version + " (updates are off on the server)"}
	case u.Mode == protocol.UpdateNotify:
		return autoDecision{result: "update available: " + u.Version + " (the server's policy is notify: run branchwall-agent update)"}
	case u.Mode != protocol.UpdateAuto:
		return autoDecision{result: "update available: " + u.Version + " (unknown policy " + u.Mode + ")"}
	case !localOK:
		return autoDecision{result: "update available: " + u.Version + " (not installed: " + localWhy + ")"}
	case !official:
		return autoDecision{result: "update available: " + u.Version + " (this is a self-built binary, so it is never replaced automatically)"}
	}
	c, ok := buildinfo.CompareSemver(u.Version, buildinfo.Version)
	pinned := u.Pinned != "" && sameVersion(u.Pinned, u.Version)
	switch {
	case !ok:
		return autoDecision{result: "update available: " + u.Version + " (not installed automatically: it cannot be ordered against " + buildinfo.Version + "; run branchwall-agent update)"}
	case c == 0:
		return autoDecision{result: "up to date (" + buildinfo.Version + ")"}
	case c < 0 && !pinned:
		return autoDecision{result: "not downgrading to " + u.Version + " (it is older than " + buildinfo.Version + " and not pinned)"}
	case c < 0 && !allowDowngrade:
		return autoDecision{result: "not downgrading to " + u.Version + " (pinned by the server, but older than " + buildinfo.Version +
			`: run branchwall-agent update to move to it, or set "auto_downgrade": true in config.json)`}
	}
	return autoDecision{install: true}
}

// runAutoUpdate is `update --auto`: one background check. It never prints;
// it logs to update.log.
func runAutoUpdate(dir string, now time.Time) {
	unlock, err := acquireLockStale(filepath.Join(dir, updateLockFile), 0, updateStaleLock)
	if err != nil {
		return // another check or update is running
	}
	defer unlock()
	cfg, err := LoadConfig(dir)
	if err != nil || cfg == nil || cfg.Token == "" || LoadState(dir).TokenRejected {
		saveCheck(dir, now, "", "not checked: not joined", "")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	u, err := checkUpdate(ctx, cfg, "")
	cancel()
	if err != nil {
		updateLogf(dir, "check failed: %v", err)
		saveCheck(dir, now, "", "check failed: "+err.Error(), "")
		s := loadUpdateState(dir)
		s.NextCheck = now.UTC().Add(updateRetry + jitter(updateJitter))
		saveUpdateState(dir, s)
		return
	}
	if strings.HasPrefix(strings.ToLower(cfg.Server), "http://") {
		// The release signature still protects what is installed, but the
		// token and the check itself travel in the clear.
		updateLogf(dir, "warning: the server address is plain http (%s); updates are still checked against the release signature, but use https", cfg.Server)
	}
	localOK, why := localAutoUpdate(cfg)
	d := decideAuto(u, buildinfo.Official(), localOK, why, cfg.AutoDowngrade)
	avail := ""
	if u.Update {
		avail = u.Version
	}
	if !d.install {
		updateLogf(dir, "checked: %s", d.result)
		saveCheck(dir, now, u.Mode, d.result, avail)
		return
	}
	exe, err := exePath()
	if err == nil {
		ctx, cancel = context.WithTimeout(context.Background(), downloadTimeout)
		err = installUpdate(ctx, cfg.Server, exe, u)
		cancel()
	}
	if err != nil {
		updateLogf(dir, "update to %s failed: %v", u.Version, err)
		saveCheck(dir, now, u.Mode, "update to "+u.Version+" failed: "+err.Error(), avail)
		return
	}
	updateLogf(dir, "updated %s -> %s (%s)", buildinfo.Version, u.Version, exe)
	saveCheck(dir, now, u.Mode, "updated "+buildinfo.Version+" -> "+u.Version, "")
}

// updateLogf appends a line to update.log, rotating it at updateLogMax.
func updateLogf(dir, format string, args ...any) {
	path := filepath.Join(dir, updateLogFile)
	if fi, err := os.Stat(path); err == nil && fi.Size() > updateLogMax {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s %s\n", time.Now().UTC().Format(time.RFC3339), buildinfo.Version, fmt.Sprintf(format, args...))
}

// autoUpdateLine is the "Updates:" line of status.
func autoUpdateLine(cfg *Config, s UpdateState) string {
	localOK, why := localAutoUpdate(cfg)
	server := "server policy not known yet"
	if s.Mode != "" {
		server = "server policy: " + s.Mode
	}
	switch {
	case !buildinfo.Official():
		return "checked daily, never installed automatically: this is a self-built binary (" + server + ")"
	case !localOK:
		return "checked daily, not installed automatically: " + why + " (" + server + ")"
	case s.Mode == protocol.UpdateNotify:
		return "checked daily; you install them (branchwall-agent update) (" + server + ")"
	case s.Mode == protocol.UpdateOff:
		return "off (" + server + ")"
	}
	return "installed automatically (" + server + ")"
}
