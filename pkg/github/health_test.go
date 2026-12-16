package github

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

func TestErrorPhrase(t *testing.T) {
	const secret = "ghs_s3cretT0ken"
	cases := []struct {
		err  error
		want string
	}{
		{&rateLimitError{Until: testNow}, PhraseRateLimited},
		{fmt.Errorf("sync: %w", &rateLimitError{Until: testNow}), PhraseRateLimited},
		{errNotInstalled, PhraseNotInstalled},
		{&apiError{Status: 401, Method: "GET", Path: "/repos/acme/x?access_token=" + secret, Msg: "Bad credentials " + secret}, PhraseAuthRefused},
		{&apiError{Status: 403, Msg: "Resource not accessible by integration"}, PhraseNoAccess},
		{&apiError{Status: 404, Msg: "Not Found"}, PhraseNotFound},
		{&apiError{Status: 502, Msg: "<html>Bad gateway</html>"}, PhraseGitHubErrors},
		{&apiError{Status: 422, Msg: "Validation Failed"}, PhraseFailing},
		{fmt.Errorf("github: GET /x: %w", &url.Error{Op: "Get", URL: "https://api.github.com/x?token=" + secret, Err: &net.OpError{Op: "dial", Err: errors.New("connection refused")}}), PhraseUnreachable},
		{context.DeadlineExceeded, PhraseUnreachable},
		{errors.New("private key " + secret + " is bad"), PhraseFailing},
	}
	for _, c := range cases {
		got := ErrorPhrase(c.err)
		if got != c.want {
			t.Errorf("ErrorPhrase(%v) = %q, want %q", c.err, got, c.want)
		}
		if strings.Contains(got, secret) || strings.Contains(got, "/") {
			t.Errorf("phrase leaks detail: %q", got)
		}
	}
}

func component(t *testing.T, cs []protocol.HealthComponent, id string) protocol.HealthComponent {
	t.Helper()
	for _, c := range cs {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no %q component in %+v", id, cs)
	return protocol.HealthComponent{}
}

func TestHealthSync(t *testing.T) {
	f := newFake(t)
	clk := &clock{t: testNow}
	s := newTestSource(t, f, clk)
	s.started = clk.Now()
	ctx := context.Background()
	const widgets = "github.com/acme/widgets"

	// Nothing followed: ok.
	if c := component(t, s.Health(), HealthGitHub); c.Status != protocol.HealthOK || c.Since != nil || c.Message != "" {
		t.Fatalf("no repos: %+v", c)
	}

	s.SetRepos([]string{widgets})
	s.process(ctx, widgets, &work{full: true})
	if c := component(t, s.Health(), HealthGitHub); c.Status != protocol.HealthOK {
		t.Fatalf("after a good sync: %+v", c)
	}

	// GitHub answers 502 with an HTML body: degraded, a fixed phrase, since the first failure.
	f.extra = func(w http.ResponseWriter, r *http.Request) bool {
		w.WriteHeader(http.StatusBadGateway)
		w.Write([]byte(`{"message":"<html>upstream secret-host-17 failed</html>"}`))
		return true
	}
	clk.Add(time.Minute)
	failedAt := clk.Now()
	s.process(ctx, widgets, &work{full: true})
	clk.Add(time.Minute)
	s.process(ctx, widgets, &work{full: true})
	c := component(t, s.Health(), HealthGitHub)
	if c.Status != protocol.HealthDegraded || c.Message != PhraseGitHubErrors || c.Since == nil || !c.Since.Equal(failedAt) {
		t.Fatalf("failing: %+v (since %v, want %v)", c, c.Since, failedAt)
	}
	if strings.Contains(c.Message, "secret") {
		t.Fatalf("message leaks the error: %q", c.Message)
	}

	// Every repo failing and no good sync for staleAfter (2 h here): down.
	clk.Add(s.staleAfter())
	if c := component(t, s.Health(), HealthGitHub); c.Status != protocol.HealthDown || !c.Since.Equal(failedAt) {
		t.Fatalf("stale: %+v", c)
	}

	// Recovery clears it.
	f.extra = nil
	s.process(ctx, widgets, &work{full: true})
	if c := component(t, s.Health(), HealthGitHub); c.Status != protocol.HealthOK || c.Since != nil {
		t.Fatalf("recovered: %+v", c)
	}

	// No failures, but nothing synced for staleAfter (Run not running): stalled.
	clk.Add(s.staleAfter() + time.Second)
	if c := component(t, s.Health(), HealthGitHub); c.Status != protocol.HealthDegraded || c.Message != PhraseStalled {
		t.Fatalf("stalled: %+v", c)
	}
}

func TestHealthRateLimitedAndMixed(t *testing.T) {
	f := newFake(t)
	clk := &clock{t: testNow}
	s := newTestSource(t, f, clk)
	s.started = clk.Now()
	s.SetRepos([]string{"github.com/acme/a", "github.com/acme/b"})
	s.mu.Lock()
	s.errs["github.com/acme/a"] = errNotInstalled
	s.repos["github.com/acme/a"].failSince = testNow.Add(-time.Hour)
	s.errs["github.com/acme/b"] = &rateLimitError{Until: testNow.Add(time.Hour)}
	s.repos["github.com/acme/b"].failSince = testNow.Add(-time.Minute)
	s.mu.Unlock()
	c := component(t, s.Health(), HealthGitHub)
	// The rate limit is the more telling phrase; since is the earliest failure.
	if c.Status != protocol.HealthDegraded || c.Message != PhraseRateLimited || !c.Since.Equal(testNow.Add(-time.Hour)) {
		t.Fatalf("mixed: %+v", c)
	}
}

func TestHealthWebhooks(t *testing.T) {
	f := newFake(t)
	clk := &clock{t: testNow}
	s := newTestSource(t, f, clk) // has a webhook secret
	start := time.Now().Add(-time.Hour)
	s.started = start
	if c := component(t, s.Health(), HealthWebhooks); c.Status != protocol.HealthOK {
		t.Fatalf("at start: %+v", c)
	}
	// One change no webhook announced can be a dropped delivery; two in a row is a pattern.
	s.mu.Lock()
	s.noteUnannouncedLocked()
	s.mu.Unlock()
	if c := component(t, s.Health(), HealthWebhooks); c.Status != protocol.HealthOK {
		t.Fatalf("after one miss: %+v", c)
	}
	s.mu.Lock()
	s.noteUnannouncedLocked()
	s.mu.Unlock()
	c := component(t, s.Health(), HealthWebhooks)
	if c.Status != protocol.HealthDegraded || c.Message != PhraseHooksMissing || !c.Since.Equal(start) {
		t.Fatalf("after two misses: %+v", c)
	}
	// A delivery clears it, and changes found soon after one do not count.
	s.Deliver(Event{Kind: EventRepo, Repo: "github.com/acme/other"})
	s.mu.Lock()
	s.noteUnannouncedLocked()
	s.noteUnannouncedLocked()
	s.mu.Unlock()
	if c := component(t, s.Health(), HealthWebhooks); c.Status != protocol.HealthOK {
		t.Fatalf("after a delivery: %+v", c)
	}

	// Without a secret and no deliveries, webhooks are not expected: no component.
	s2, err := New(Config{Token: "x", APIBase: f.srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	s2.mu.Lock()
	s2.noteUnannouncedLocked()
	s2.noteUnannouncedLocked()
	s2.mu.Unlock()
	for _, c := range s2.Health() {
		if c.ID == HealthWebhooks {
			t.Fatalf("webhooks component without webhooks: %+v", c)
		}
	}
}

// A poll that finds a change counts as unannounced; the first sync does
// not, and neither does a resync whose answers are all 304s.
func TestHealthWebhooksFromSync(t *testing.T) {
	f := newFake(t)
	clk := &clock{t: testNow}
	s := newTestSource(t, f, clk)
	s.SetRepos([]string{widgets})
	s.process(context.Background(), widgets, &work{full: true})
	s.mu.Lock()
	first := s.hookMiss
	s.mu.Unlock()
	clk.Add(time.Minute)
	s.process(context.Background(), widgets, &work{full: true}) // all 304: nothing new
	s.mu.Lock()
	unchanged := s.hookMiss
	s.mu.Unlock()
	// CI on a branch head changed on GitHub: the next poll finds it.
	f.setRoute("GET /repos/acme/widgets/commits/"+sha40("e000001")+"/check-runs", "widgets/checks_e000001_failed.json")
	s.process(context.Background(), widgets, &work{full: true})
	s.mu.Lock()
	defer s.mu.Unlock()
	if first != 0 || unchanged != 0 || s.hookMiss != 1 {
		t.Fatalf("hookMiss after first sync %d, after an all-304 resync %d, after a changed resync %d; want 0, 0, 1", first, unchanged, s.hookMiss)
	}
}

// A resync whose answers are all 304s skips the rebuild but is a
// successful sync for health: it ends a run of failures and keeps the sync
// from counting as stalled.
func TestHealthAll304ResyncIsASync(t *testing.T) {
	f := newFake(t)
	clk := &clock{t: testNow}
	s := newTestSource(t, f, clk)
	s.started = clk.Now()
	ctx := context.Background()
	s.SetRepos([]string{widgets})
	s.process(ctx, widgets, &work{full: true})

	// One failed sync, then GitHub answers again with nothing new.
	f.extra = func(w http.ResponseWriter, r *http.Request) bool {
		w.WriteHeader(http.StatusBadGateway)
		return true
	}
	clk.Add(time.Minute)
	s.process(ctx, widgets, &work{full: true})
	if c := component(t, s.Health(), HealthGitHub); c.Status != protocol.HealthDegraded {
		t.Fatalf("failing: %+v", c)
	}
	f.extra = nil
	clk.Add(time.Minute)
	notMod := f.notMod
	s.process(ctx, widgets, &work{full: true})
	if f.notMod == notMod || s.rebuildCount() != 1 {
		t.Fatalf("resync was not the all-304 path: %d 304s, %d rebuilds", f.notMod-notMod, s.rebuildCount())
	}
	if c := component(t, s.Health(), HealthGitHub); c.Status != protocol.HealthOK || c.Since != nil {
		t.Fatalf("after an all-304 resync: %+v", c)
	}

	// All-304 resyncs every few minutes for longer than staleAfter: not stalled.
	for elapsed := time.Duration(0); elapsed <= s.staleAfter()+time.Minute; elapsed += 5 * time.Minute {
		clk.Add(5 * time.Minute)
		s.process(ctx, widgets, &work{full: true})
		if c := component(t, s.Health(), HealthGitHub); c.Status != protocol.HealthOK {
			t.Fatalf("after %v of unchanged resyncs: %+v", elapsed, c)
		}
	}
}
