package github

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Installation scoping (Config.Installations, Source.SetInstallations):
// acme/widgets is on installation 4242; rival/secret, another customer's
// repo, is on installation 999 of the same App.

const rival = "github.com/rival/secret"

// withRival makes the fake answer rival/secret's installation lookup with
// installation 999, and anything else about it with private data.
func withRival(f *fakeGitHub) {
	f.extra = func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.URL.Path == "/repos/rival/secret/installation":
			w.Write([]byte(`{"id":999}`))
			return true
		case strings.Contains(r.URL.Path, "rival") || strings.Contains(r.URL.Path, "/999/"):
			w.Write([]byte(`{"token":"ghs_rival","expires_at":"2099-01-01T00:00:00Z","default_branch":"main"}`))
			return true
		}
		return false
	}
}

// hitsWith counts requests whose route key contains sub.
func (f *fakeGitHub) hitsWith(sub string) int {
	n := 0
	for k, v := range f.hitsCopy() {
		if strings.Contains(k, sub) {
			n += v
		}
	}
	return n
}

func scopedSource(t *testing.T, f *fakeGitHub, installations func() []int64) *Source {
	t.Helper()
	return newTestSourceWith(t, f, &clock{t: testNow}, func(c *Config) { c.Installations = installations })
}

// In Token mode there are no installations: the list is ignored.
func TestInstallationsTokenMode(t *testing.T) {
	f := newFake(t)
	s := newTestSourceWith(t, f, &clock{t: testNow}, func(c *Config) {
		c.AppID, c.PrivateKeyPEM, c.Token = 0, nil, testToken
		c.Installations = func() []int64 { return nil }
	})
	if inst, err := s.c.installation(context.Background(), "acme", "widgets"); err != nil || inst != staticInstallation {
		t.Fatalf("token mode: %d %v", inst, err)
	}
}

func TestInstallationsAllowedSyncs(t *testing.T) {
	f := newFake(t)
	s := scopedSource(t, f, func() []int64 { return []int64{7, 4242} })
	s.SetRepos([]string{widgets})
	s.process(context.Background(), widgets, &work{full: true})
	if _, ok := s.Snapshot(widgets); !ok {
		t.Fatalf("allowed installation did not sync: %v", s.errs[widgets])
	}
	if n := f.hit("POST /app/installations/4242/access_tokens"); n != 1 {
		t.Fatalf("%d token requests for 4242, want 1", n)
	}
}

// A repo on an installation outside the list fails as "not installed",
// and the source never asks for a token for that installation, nor for
// anything about the repo beyond the installation lookup (made as the App).
func TestInstallationsDisallowedNeverGetsAToken(t *testing.T) {
	f := newFake(t)
	withRival(f)
	s := scopedSource(t, f, func() []int64 { return []int64{4242} })
	s.SetRepos([]string{widgets, rival})
	ctx := context.Background()
	for range 2 {
		s.process(ctx, widgets, &work{full: true})
		s.process(ctx, rival, &work{full: true})
		s.refreshCI(ctx, rival, sha40("c000007"))
	}
	if _, ok := s.Snapshot(widgets); !ok {
		t.Fatal("widgets did not sync")
	}
	if _, ok := s.Snapshot(rival); ok {
		t.Fatal("rival/secret synced")
	}
	if n := f.hitsWith("/app/installations/999/"); n != 0 {
		t.Fatalf("%d token requests for installation 999", n)
	}
	if n, lookups := f.hitsWith("rival/secret"), f.hit("GET /repos/rival/secret/installation"); n != lookups {
		t.Fatalf("%d requests about rival/secret, %d of them installation lookups", n, lookups)
	}
	s.mu.Lock()
	err := s.errs[rival]
	s.mu.Unlock()
	if !errors.Is(err, errNotInstalled) || ErrorPhrase(err) != PhraseNotInstalled {
		t.Fatalf("rival error %v (phrase %q)", err, ErrorPhrase(err))
	}
	if c := component(t, s.Health(), HealthGitHub); c.Message != PhraseNotInstalled {
		t.Fatalf("health: %+v", c)
	}
	// Even asked directly, the client refuses a token for it.
	if _, err := s.c.token(ctx, 999); !errors.Is(err, errInstallationNotAllowed) {
		t.Fatalf("token(999): %v", err)
	}
	if n := f.hitsWith("/app/installations/999/"); n != 0 {
		t.Fatalf("%d token requests for installation 999", n)
	}
}

// The list may change at runtime, through SetInstallations or a
// Config.Installations function: a repo whose installation leaves the list
// stops syncing at once (its cached token is not used, its picture goes),
// and syncs again when it comes back.
func TestInstallationsRuntimeChange(t *testing.T) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	var mu sync.Mutex
	notes := 0
	s.Subscribe(func(id string, _ *protocol.TickerEvent) { mu.Lock(); notes++; mu.Unlock() })
	ctx := context.Background()
	s.SetRepos([]string{widgets})
	s.SetInstallations([]int64{4242})
	s.process(ctx, widgets, &work{full: true})
	if _, ok := s.Snapshot(widgets); !ok {
		t.Fatal("did not sync while allowed")
	}
	tokens := f.hit("POST /app/installations/4242/access_tokens")

	s.SetInstallations([]int64{5})
	before := f.hitsWith("acme/widgets")
	mu.Lock()
	n0 := notes
	mu.Unlock()
	s.process(ctx, widgets, &work{full: true})
	if _, ok := s.Snapshot(widgets); ok {
		t.Fatal("picture kept after the installation left the list")
	}
	if got := f.hitsWith("acme/widgets") - before; got != 0 {
		t.Fatalf("%d requests about widgets while not allowed", got)
	}
	if c := component(t, s.Health(), HealthGitHub); c.Message != PhraseNotInstalled {
		t.Fatalf("health: %+v", c)
	}
	mu.Lock()
	if notes == n0 {
		t.Error("subscribers not told the picture went")
	}
	mu.Unlock()

	s.SetInstallations([]int64{4242})
	s.process(ctx, widgets, &work{full: true})
	if _, ok := s.Snapshot(widgets); !ok {
		t.Fatal("did not sync again once allowed")
	}
	if got := f.hit("POST /app/installations/4242/access_tokens"); got != tokens {
		t.Fatalf("token requests %d, want %d (the cached token is reused)", got, tokens)
	}

	// A Config.Installations function is asked every time.
	var allow []int64
	f2 := newFake(t)
	s2 := scopedSource(t, f2, func() []int64 { mu.Lock(); defer mu.Unlock(); return allow })
	s2.SetRepos([]string{widgets})
	s2.process(ctx, widgets, &work{full: true})
	if _, ok := s2.Snapshot(widgets); ok || f2.hitsWith("/access_tokens") != 0 {
		t.Fatal("synced with an empty list")
	}
	mu.Lock()
	allow = []int64{4242}
	mu.Unlock()
	s2.process(ctx, widgets, &work{full: true})
	if _, ok := s2.Snapshot(widgets); !ok {
		t.Fatalf("runtime change not picked up: %v", s2.errs[widgets])
	}
}

// Uninstalling the App from a repo clears its picture, as leaving the
// allow-list does.
func TestUninstalledRepoIsCleared(t *testing.T) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	notes := 0
	var mu sync.Mutex
	s.Subscribe(func(string, *protocol.TickerEvent) { mu.Lock(); notes++; mu.Unlock() })
	ctx := context.Background()
	s.SetRepos([]string{widgets})
	s.process(ctx, widgets, &work{full: true})
	if _, ok := s.Snapshot(widgets); !ok {
		t.Fatal("did not sync")
	}
	// The App is uninstalled: GitHub's installation webhook makes the
	// source forget its lookups, and the repo's lookup is now 404.
	f.extra = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/repos/acme/widgets/installation" {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"message":"Not Found"}`))
			return true
		}
		return false
	}
	s.c.forgetInstallations()
	mu.Lock()
	n0 := notes
	mu.Unlock()
	s.process(ctx, widgets, &work{full: true})
	s.mu.Lock()
	err := s.errs[widgets]
	s.mu.Unlock()
	if !errors.Is(err, errNotInstalled) || errors.Is(err, errInstallationNotAllowed) {
		t.Fatalf("error %v, want not installed", err)
	}
	if _, ok := s.Snapshot(widgets); ok {
		t.Fatal("picture kept after the App was uninstalled")
	}
	mu.Lock()
	defer mu.Unlock()
	if notes == n0 {
		t.Error("subscribers not told the picture went")
	}
}
