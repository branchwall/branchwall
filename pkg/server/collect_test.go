package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// The team policy (Privacy.CollectOff): checked and kept in canonical
// order, sent to agents with the repo list, cleared from events from agents
// too old to apply it, and cleared from sessions already live when saved.

func TestCollectOffNormalize(t *testing.T) {
	p, err := NormalizePrivacy(Privacy{CollectOff: []string{"worker", "os", "worker", "remote"}})
	if err != nil || strings.Join(p.CollectOff, ",") != "remote,os,worker" {
		t.Fatalf("%v %v", p.CollectOff, err)
	}
	if p, _ := NormalizePrivacy(Privacy{}); p.CollectOff == nil {
		t.Fatal("nil collect_off: the settings page expects []")
	}
	if _, err := NormalizePrivacy(Privacy{CollectOff: []string{"mood"}}); err == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestCollectOffAPI(t *testing.T) {
	pf := newPrivacyFixture(t)
	if code, body := pf.admin.do("PUT", "privacy", `{"collect_off":["teleport"]}`, true); code != 400 || !strings.Contains(body, "unknown field") {
		t.Fatalf("unknown: %d %s", code, body)
	}
	code, body := pf.admin.do("PUT", "privacy", `{"collect_off":["worker","branch"]}`, true)
	if code != 200 || !strings.Contains(body, `"collect_off":["branch","worker"]`) {
		t.Fatalf("put: %d %s", code, body)
	}
	if _, body := pf.admin.do("GET", "privacy", "", false); !strings.Contains(body, `"collect_off":["branch","worker"]`) {
		t.Fatalf("get: %s", body)
	}
	_, body = pf.do("GET", "/api/v1/repos", pf.token, "")
	var rl protocol.RepoList
	if err := json.Unmarshal([]byte(body), &rl); err != nil || strings.Join(rl.CollectOff, ",") != "branch,worker" {
		t.Fatalf("repos: %s", body)
	}
	// Turned back on: left out of the repo list again.
	pf.setPrivacy(Privacy{})
	if _, body = pf.do("GET", "/api/v1/repos", pf.token, ""); strings.Contains(body, "collect_off") {
		t.Fatalf("repos after clearing: %s", body)
	}
}

// An old agent sends every field; with every field in the policy, nothing
// optional is kept, shown or put in the ticker.
func TestCollectOffStripsOldAgentEvents(t *testing.T) {
	pf := newPrivacyFixture(t)
	pf.setPrivacy(Privacy{CollectOff: protocol.OptionalFields})
	full := `,"repo":"github.com/acme/app","branch":"feat/secret-branch","unpushed":3,"name":"Bret"`
	sessA := fmt.Sprintf("%012x%052x", 0xc0de01, 0)
	at := pf.clk.Now().Format(time.RFC3339Nano)
	evs := []string{
		fmt.Sprintf(`{"session":"%s","kind":"prompt","os":"linux","remote":true,"at":"%s"%s}`, sessA, at, full),
		fmt.Sprintf(`{"session":"%s","kind":"subagent_start","os":"linux","remote":true,"at":"%s"%s}`, sessA, at, full),
		fmt.Sprintf(`{"session":"%s","kind":"tool","os":"macos","remote":true,"at":"%s","folder":"secret-notes","branch":"wip"}`,
			fmt.Sprintf("%012x%052x", 0xc0de02, 0), at),
	}
	resp, body := pf.do("POST", "/api/v1/events", pf.token, batchJSON(evs...))
	if resp.StatusCode != 202 || !strings.Contains(body, `"accepted":3`) {
		t.Fatalf("events: %d %s", resp.StatusCode, body)
	}
	live := pf.srv.engine.Live()
	if len(live) != 2 {
		t.Fatalf("live %+v", live)
	}
	for _, s := range live {
		if s.OS != "" || s.Remote || s.Branch != "" || s.Unpushed != 0 || s.Name != "" || s.Folder != "" || s.Subagents != 0 || s.State == protocol.StateThinking {
			t.Errorf("not stripped: %+v", s.Session)
		}
	}
	st := getState(t, pf.fixture)
	raw, _ := json.Marshal(st)
	for _, w := range []string{"secret-branch", "secret-notes", "Bret", "macos", `"wip"`} {
		if strings.Contains(string(raw), w) {
			t.Errorf("%s reached the TV state", w)
		}
	}
}

// Saving a policy clears the fields from sessions already on the TV.
func TestCollectOffAppliesToLiveSessions(t *testing.T) {
	pf := newPrivacyFixture(t)
	pf.send("alex", 1, "prompt", `,"repo":"github.com/acme/app","branch":"feat/x","name":"Bret"`)
	if l := pf.srv.engine.Live(); len(l) != 1 || l[0].Branch != "feat/x" || l[0].OS != "linux" {
		t.Fatalf("before: %+v", l)
	}
	pf.setPrivacy(Privacy{CollectOff: []string{"branch", "os", "detail"}})
	l := pf.srv.engine.Live()
	if len(l) != 1 || l[0].Branch != "" || l[0].OS != "" || l[0].Name != "Bret" || l[0].State != protocol.StateWorking {
		t.Fatalf("after: %+v", l[0].Session)
	}
}
