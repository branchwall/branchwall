package agent

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/branchwall/branchwall/pkg/protocol"
)

func TestStatusWarnsWhenOutdated(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BRANCHWALL_CONFIG_DIR", dir)
	if err := SaveConfig(dir, &Config{Server: "https://branchwall.example", Token: "bw_x", Person: "alex", AgentMin: "0.4.0"}); err != nil {
		t.Fatal(err)
	}
	old := Version
	t.Cleanup(func() { Version = old })
	for v, outdated := range map[string]bool{"v0.3.9": true, "v0.4.0": false, "dev": false, "v0.4.0-2-gabc": false} {
		Version = v
		var out, errb bytes.Buffer
		cmdStatus(&out, &errb)
		if got := strings.Contains(out.String(), "OUTDATED"); got != outdated {
			t.Errorf("%s: outdated=%v\n%s", v, got, out.String())
		}
		if n := strings.Count(out.String(), "OUTDATED"); n > 1 {
			t.Errorf("%s: warning printed %d times", v, n)
		}
	}
}

func TestRequestsCarryAgentHeader(t *testing.T) {
	isolate(t) // no saved config: the platform is sent
	t.Setenv(PrivacyEnv, "")
	var got []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get(protocol.AgentHeader)+"|"+r.Header.Get("Authorization"))
		w.Write([]byte(`{"repos":[],"chat_names":false,"agent_min":"0.4.0"}`))
	}))
	defer ts.Close()
	var rl protocol.RepoList
	if _, err := getJSON(context.Background(), ts.URL, "bw_t", "/api/v1/repos", &rl); err != nil || rl.AgentMin != "0.4.0" {
		t.Fatalf("%v %+v", err, rl)
	}
	var jr protocol.JoinReply
	postJSON(context.Background(), ts.URL, "/api/v1/join", protocol.JoinRequest{Code: "x"}, &jr)
	want := protocol.FormatAgentHeader(Version, runtime.GOOS, runtime.GOARCH)
	if len(got) != 2 || got[0] != want+"|Bearer bw_t" || got[1] != want+"|" {
		t.Fatalf("headers: %q, want %q", got, want)
	}
}
