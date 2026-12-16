package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/github"
)

// TestGitHubWebhookRoute wires a real *github.Source (never Run, so it makes
// no API calls) the way cmd/branchwall-server does, and checks the route on
// both handlers plus NotifyRepoChanged.
func TestGitHubWebhookRoute(t *testing.T) {
	st, err := openTestStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetRepos(tctx, []RepoConfig{{ID: "github.com/acme/app"}}); err != nil {
		t.Fatal(err)
	}
	src, err := github.New(github.Config{Token: "x", WebhookSecret: "s3cret", APIBase: "http://127.0.0.1:1", Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Options{Store: st, Static: testStatic, Source: src, Webhook: src.WebhookHandler(), Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	body := `{"zen":"hi","hook_id":1}`
	mac := hmac.New(sha256.New, []byte("s3cret"))
	io.WriteString(mac, body)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	for name, h := range map[string]http.Handler{"main": srv.Handler(), "public": srv.PublicHandler()} {
		for _, c := range []struct {
			sig  string
			want int
		}{{sig, 202}, {"", 401}, {"sha256=00", 401}} {
			req := httptest.NewRequest("POST", "/github/webhook", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-GitHub-Event", "ping")
			if c.sig != "" {
				req.Header.Set("X-Hub-Signature-256", c.sig)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Errorf("%s handler, sig %q: %d, want %d", name, c.sig, rec.Code, c.want)
			}
		}
	}

	if !srv.NotifyRepoChanged("github.com/Acme/App") {
		t.Error("NotifyRepoChanged for a listed repo: false")
	}
	if srv.NotifyRepoChanged("github.com/acme/elsewhere") {
		t.Error("NotifyRepoChanged for an unlisted repo: true")
	}

	// Without a webhook handler (no secret configured) the route is 404.
	srv2, err := New(Options{Store: st, Static: testStatic, Source: src, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/github/webhook", strings.NewReader(body))
	rec := httptest.NewRecorder()
	srv2.Handler().ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Errorf("no webhook configured: %d", rec.Code)
	}
	// A source that cannot be notified, and no source at all.
	srv3, _ := New(Options{Store: st, Static: testStatic, Source: &fakeSource{}, Logger: quietLog()})
	if srv3.NotifyRepoChanged("github.com/acme/app") {
		t.Error("fakeSource notified")
	}
}

func TestParseConfigGitHubPolling(t *testing.T) {
	env := map[string]string{"BRANCHWALL_GITHUB_WEBHOOK_SECRET": "w", "BRANCHWALL_GITHUB_POLL": "1m"}
	getenv := func(k string) string { return env[k] }
	c, err := ParseConfig(nil, getenv, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.GitHubWebhookSecret != "w" || c.GitHubPoll != time.Minute || c.GitHubResync != 10*time.Minute {
		t.Fatalf("%+v", c)
	}
	c, err = ParseConfig([]string{"--github-poll", "90s", "--github-resync", "5m"}, getenv, io.Discard)
	if err != nil || c.GitHubPoll != 90*time.Second || c.GitHubResync != 5*time.Minute {
		t.Fatalf("%+v %v", c, err)
	}
	for _, args := range [][]string{{"--github-poll", "5s"}, {"--github-resync", "soon"}, {"--github-webhook-secret", "x"}} {
		if _, err := ParseConfig(args, getenv, io.Discard); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestWebhookFailureLimit(t *testing.T) {
	st, err := openTestStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src, err := github.New(github.Config{Token: "x", WebhookSecret: "s3cret", APIBase: "http://127.0.0.1:1", Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	clk := &clock{t: time.Now()}
	srv, err := New(Options{Store: st, Source: src, Webhook: src.WebhookHandler(), Logger: quietLog(), Now: clk.Now,
		Limits: Limits{WebhookFailuresPerMinute: 3}})
	if err != nil {
		t.Fatal(err)
	}
	body := `{"zen":"hi"}`
	mac := hmac.New(sha256.New, []byte("s3cret"))
	io.WriteString(mac, body)
	good := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	bad := "sha256=" + strings.Repeat("0", 64)
	send := func(remote, sig string) int {
		req := httptest.NewRequest("POST", "/github/webhook", strings.NewReader(body))
		req.RemoteAddr = remote
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-GitHub-Event", "ping")
		req.Header.Set("X-Hub-Signature-256", sig)
		rec := httptest.NewRecorder()
		srv.PublicHandler().ServeHTTP(rec, req)
		return rec.Code
	}
	for i := range 3 {
		if code := send("198.51.100.1:1", bad); code != 401 {
			t.Fatalf("bad signature %d: %d", i, code)
		}
	}
	if code := send("198.51.100.1:1", bad); code != 429 {
		t.Fatalf("4th bad signature: %d, want 429", code)
	}
	if code := send("198.51.100.1:1", good); code != 429 {
		t.Fatalf("good signature while blocked: %d, want 429", code)
	}
	if code := send("198.51.100.2:1", good); code != 202 {
		t.Fatalf("another address: %d, want 202", code)
	}
	for range 5 { // successes cost nothing
		if code := send("198.51.100.2:1", good); code != 202 {
			t.Fatalf("repeated good deliveries: %d", code)
		}
	}
	clk.Add(time.Minute)
	if code := send("198.51.100.1:1", good); code != 202 {
		t.Fatalf("after a minute: %d, want 202", code)
	}
}
