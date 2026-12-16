package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (s *sandbox) updateState() map[string]any {
	var m map[string]any
	b, _ := os.ReadFile(filepath.Join(s.cfgDir, "update.json"))
	json.Unmarshal(b, &m)
	return m
}

// waitNoFile waits for a lock file to go, so a detached process is done.
func (s *sandbox) waitNoFile(name string, d time.Duration) {
	s.t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(s.cfgDir, name)); os.IsNotExist(err) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.t.Fatalf("%s still there", name)
}

// A hook stays fast and silent when an update check is due and the server
// is down; the check runs detached and records the failure.
func TestHookWithUpdateCheckDueAndServerDown(t *testing.T) {
	f := newFake(t)
	s := newSandbox(t)
	s.join(f)

	// First hook: only schedules the first check, hours away.
	s.hook("PreToolUse", fixture("PreToolUse", s.repo, nil))
	f.waitBatches(t, 1)
	s.waitIdle()
	next, _ := time.Parse(time.RFC3339Nano, s.updateState()["next_check"].(string))
	if until := time.Until(next); until < 9*time.Minute || until > 4*time.Hour+11*time.Minute {
		t.Fatalf("first check in %v", until)
	}

	// Make it due, and take the server away.
	os.WriteFile(filepath.Join(s.cfgDir, "update.json"), []byte(`{"next_check":"2020-01-01T00:00:00Z"}`), 0o600)
	f.Close()
	for i := 0; i < 3; i++ {
		r := s.hook("Stop", fixture("Stop", s.repo, nil))
		if r.took > time.Second {
			t.Errorf("hook took %v with the server down and a check due", r.took)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if res, _ := s.updateState()["last_result"].(string); strings.HasPrefix(res, "check failed") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.waitNoFile("update.lock", 10*time.Second)
	st := s.updateState()
	if res, _ := st["last_result"].(string); !strings.HasPrefix(res, "check failed") {
		t.Fatalf("update state %v", st)
	}
	log, _ := os.ReadFile(filepath.Join(s.cfgDir, "update.log"))
	if n := bytes.Count(log, []byte("check failed")); n != 1 {
		t.Fatalf("want one check for three hooks, log:\n%s", log)
	}
	if r := s.run("", s.env(), "status"); !strings.Contains(r.stdout, "Last check: ") || !strings.Contains(r.stdout, "check failed") || !strings.Contains(r.stdout, "Build:      self-built") {
		t.Fatalf("status:\n%s", r.stdout)
	}
	s.waitIdle()
}

// `log` prints exactly what was sent; BRANCHWALL_AGENT_ECHO copies it to a file.
func TestLogShowsWhatWasSent(t *testing.T) {
	f := newFake(t)
	s := newSandbox(t)
	s.join(f)
	echo := filepath.Join(s.root, "echo.log")
	s.hook("PreToolUse", fixture("PreToolUse", s.repo, nil), "BRANCHWALL_AGENT_ECHO="+echo)
	f.waitBatches(t, 1)
	s.waitIdle()

	f.mu.Lock()
	sent := append([]byte{}, f.bodies[0]...)
	f.mu.Unlock()
	r := s.run("", s.env(), "log", "--json")
	var entry struct {
		Result string          `json:"result"`
		Events int             `json:"events"`
		Body   json.RawMessage `json:"body"`
	}
	if r.code != 0 || json.Unmarshal([]byte(strings.TrimSpace(r.stdout)), &entry) != nil {
		t.Fatalf("log --json: %+v", r)
	}
	if !bytes.Equal(entry.Body, sent) || entry.Result != "ok" || entry.Events != 1 {
		t.Fatalf("logged %s (%s), sent %s", entry.Body, entry.Result, sent)
	}
	r = s.run("", s.env(), "log")
	if r.code != 0 || !strings.Contains(r.stdout, `"kind": "tool"`) || !strings.Contains(r.stdout, "1 events  ok") {
		t.Fatalf("log:\n%s", r.stdout)
	}
	for _, bad := range []string{secretPrompt, secretTranscript, secretSession, "SECRET_COMMAND", "PRIVATE_DIR_MARKER"} {
		if strings.Contains(r.stdout, bad) {
			t.Errorf("log shows %q", bad)
		}
	}
	e, _ := os.ReadFile(echo)
	if !bytes.Contains(e, sent) {
		t.Fatalf("echo file %q lacks the body %s", e, sent)
	}
	// The queue view.
	f.setMode("503")
	s.hook("Stop", fixture("Stop", s.repo, nil))
	s.waitIdle()
	if r = s.run("", s.env(), "log", "--queue"); !strings.Contains(r.stdout, "1 events waiting") || !strings.Contains(r.stdout, `"kind":"stop"`) {
		t.Fatalf("log --queue:\n%s", r.stdout)
	}
	// leave removes the log with the rest.
	s.run("", s.env(), "leave")
	if _, err := os.Stat(filepath.Join(s.cfgDir, "sent.jsonl")); !os.IsNotExist(err) {
		t.Fatal("sent.jsonl survived leave")
	}
}

func TestRejoinKeepsAutoUpdateOff(t *testing.T) {
	f := newFake(t)
	s := newSandbox(t)
	s.join(f)
	p := filepath.Join(s.cfgDir, "config.json")
	var m map[string]any
	b, _ := os.ReadFile(p)
	json.Unmarshal(b, &m)
	m["auto_update"] = false
	b, _ = json.Marshal(m)
	os.WriteFile(p, b, 0o600)
	s.join(f)
	b, _ = os.ReadFile(p)
	if !bytes.Contains(b, []byte(`"auto_update": false`)) {
		t.Fatalf("re-join dropped auto_update:\n%s", b)
	}
	if r := s.run("", s.env(), "status"); !strings.Contains(r.stdout, "Updates:    checked daily") {
		t.Fatalf("status:\n%s", r.stdout)
	}
}

// hide survives a re-join, and the sent log and the echo show the hidden
// flag exactly as it went out.
func TestHiddenInSentLogAndKeptOnRejoin(t *testing.T) {
	f := newFake(t)
	s := newSandbox(t)
	s.join(f)
	if r := s.run("", s.env(), "hide"); r.code != 0 {
		t.Fatalf("hide: %+v", r)
	}
	s.join(f)
	echo := filepath.Join(s.root, "echo.log")
	s.hook("PreToolUse", fixture("PreToolUse", s.repo, nil), "BRANCHWALL_AGENT_ECHO="+echo)
	f.waitBatches(t, 1)
	s.waitIdle()
	f.mu.Lock()
	sent := append([]byte{}, f.bodies[0]...)
	f.mu.Unlock()
	if !bytes.Contains(sent, []byte(`"hidden":true`)) {
		t.Fatalf("sent without hidden after a re-join: %s", sent)
	}
	r := s.run("", s.env(), "log", "--json")
	if r.code != 0 || !strings.Contains(r.stdout, `"hidden":true`) {
		t.Fatalf("log --json lacks hidden:\n%s", r.stdout)
	}
	if e, _ := os.ReadFile(echo); !bytes.Contains(e, []byte(`"hidden":true`)) {
		t.Fatalf("echo lacks hidden: %s", e)
	}
	if r := s.run("", s.env(), "status"); !strings.Contains(r.stdout, "HIDDEN") {
		t.Fatalf("status:\n%s", r.stdout)
	}
}
