package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/buildinfo"
)

func TestUpdateStateCurrent(t *testing.T) {
	for _, c := range []struct {
		name string
		s    UpdateState
		want bool
	}{
		{"no check yet", UpdateState{}, true},
		{"by this binary", UpdateState{Agent: "v0.5.0", LastResult: "up to date (v0.5.0)"}, true},
		{"by the replaced binary", UpdateState{Agent: "v0.4.0", LastResult: "v0.5.0 is available (this agent runs v0.4.0)", Available: "v0.5.0"}, false},
		{"the check that installed this one", UpdateState{Agent: "v0.4.0", LastResult: "updated v0.4.0 -> v0.5.0"}, true},
		{"an update to another version", UpdateState{Agent: "v0.4.0", LastResult: "updated v0.4.0 -> v0.4.1"}, false},
		{"old record offering this version", UpdateState{LastResult: "update available: v0.5.0", Available: "v0.5.0"}, false},
		{"old record naming another running version", UpdateState{LastResult: "v0.5.0 is available (this agent runs v0.4.0)"}, false},
		{"old record naming this version", UpdateState{LastResult: "v0.6.0 is available (this agent runs v0.5.0)", Available: "v0.6.0"}, true},
		{"old record without versions", UpdateState{LastResult: "check failed: offline"}, true},
	} {
		if got := c.s.current("v0.5.0"); got != c.want {
			t.Errorf("%s: current = %v, want %v", c.name, got, c.want)
		}
	}
}

// A reinstall or a manual swap leaves the last check of the binary it
// replaced: status must not offer the version now running.
func TestStatusAfterReplacedBinary(t *testing.T) {
	e := newUpdateEnv(t)
	saveCheck(e.dir, time.Now().Add(-time.Hour), "auto", "v0.5.0 is available (this agent runs v0.4.0)", "v0.5.0")
	if s := loadUpdateState(e.dir); s.Agent != "v0.4.0" {
		t.Fatalf("saveCheck did not record the checking binary: %+v", s)
	}
	_, out, _ := e.run("status")
	if !strings.Contains(out, "v0.5.0 is available: branchwall-agent update") {
		t.Fatalf("before the swap the offer is shown:\n%s", out)
	}

	buildinfo.Version = "v0.5.0" // the new binary
	_, out, _ = e.run("status")
	if strings.Contains(out, "is available") || strings.Contains(out, "this agent runs v0.4.0") {
		t.Errorf("status shows the replaced binary's check:\n%s", out)
	}
	if !strings.Contains(out, "Last check: none by this binary (v0.5.0) yet") {
		t.Errorf("status lacks the note:\n%s", out)
	}

	// The check that installed this binary is about it, and is shown.
	buildinfo.Version = "v0.4.0"
	saveCheck(e.dir, time.Now(), "auto", "updated v0.4.0 -> v0.5.0", "")
	buildinfo.Version = "v0.5.0"
	if _, out, _ = e.run("status"); !strings.Contains(out, "updated v0.4.0 -> v0.5.0") {
		t.Errorf("status hides the update that installed this binary:\n%s", out)
	}
}

// Joining another server drops the last server's update check (its policy
// and its offer); re-joining the same server keeps it.
func TestJoinAnotherServerResetsUpdateCheck(t *testing.T) {
	cfgDir, settings, _ := isolate(t)
	a, b := newFakeServer(t), newFakeServer(t)
	if code, _, errs := run("join", a.URL, "--token", "bw_test", "--settings", settings); code != 0 {
		t.Fatalf("join a: %d %s", code, errs)
	}
	saveCheck(cfgDir, time.Now(), "auto", "v9.9.9 is available (this agent runs v0.1.0)", "v9.9.9")
	if code, _, errs := run("join", a.URL, "--token", "bw_test", "--settings", settings); code != 0 {
		t.Fatalf("re-join a: %d %s", code, errs)
	}
	if s := loadUpdateState(cfgDir); s.Available != "v9.9.9" {
		t.Fatalf("re-joining the same server dropped its check: %+v", s)
	}
	if code, _, errs := run("join", b.URL, "--token", "bw_test", "--settings", settings); code != 0 {
		t.Fatalf("join b: %d %s", code, errs)
	}
	if _, err := os.Stat(filepath.Join(cfgDir, updateStateFile)); !os.IsNotExist(err) {
		t.Fatalf("joining another server kept the old server's update check: %v", err)
	}
	if _, out, _ := run("status"); !strings.Contains(out, "Last check: none yet") || strings.Contains(out, "v9.9.9") {
		t.Errorf("status after joining another server:\n%s", out)
	}
}
