package github

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

func TestSignAppJWT(t *testing.T) {
	k := rsaKey(t)
	tok, exp, err := signAppJWT(k, 77, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyJWT(&k.PublicKey, tok); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !exp.Equal(testNow.Add(9 * time.Minute)) {
		t.Errorf("exp = %v", exp)
	}
	var claims struct{ IAT, EXP int64 }
	parts := strings.Split(tok, ".")
	b, _ := decodeSeg(parts[1])
	json.Unmarshal(b, &claims)
	if claims.IAT != testNow.Unix()-60 || claims.EXP != testNow.Unix()+540 {
		t.Errorf("claims = %+v", claims)
	}
	// A different key must not verify.
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	if verifyJWT(&other.PublicKey, tok) == nil {
		t.Error("JWT verified with the wrong key")
	}
}

func TestParsePrivateKey(t *testing.T) {
	k := rsaKey(t)
	p8, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	for name, pemBytes := range map[string][]byte{
		"pkcs1": pkcs1PEM(k),
		"pkcs8": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: p8}),
	} {
		got, err := parsePrivateKey(pemBytes)
		if err != nil || !got.Equal(k) {
			t.Errorf("%s: err=%v equal=%v", name, err, err == nil && got.Equal(k))
		}
	}
	if _, err := parsePrivateKey([]byte("not a key")); err == nil {
		t.Error("garbage accepted")
	}
	if _, err := New(Config{AppID: 1, PrivateKeyPEM: []byte("x")}); err == nil {
		t.Error("New accepted a bad key")
	}
}

func TestInstallationTokenCaching(t *testing.T) {
	f := newFake(t)
	clk := &clock{t: testNow}
	s := newTestSource(t, f, clk)
	ctx := context.Background()
	inst, err := s.c.installation(ctx, "acme", "widgets")
	if err != nil || inst != 4242 {
		t.Fatalf("installation = %d, %v", inst, err)
	}
	var repo map[string]any
	for i := 0; i < 3; i++ {
		if err := s.c.getJSON(ctx, inst, "/repos/acme/widgets", &repo); err != nil {
			t.Fatal(err)
		}
	}
	if f.tokenPosts != 1 {
		t.Fatalf("token minted %d times, want 1", f.tokenPosts)
	}
	// The fixture token expires at 13:00; it is refreshed from 12:55.
	clk.Add(54 * time.Minute)
	s.c.getJSON(ctx, inst, "/repos/acme/widgets", &repo)
	if f.tokenPosts != 1 {
		t.Fatalf("token refreshed too early (%d)", f.tokenPosts)
	}
	clk.Add(2 * time.Minute)
	s.c.getJSON(ctx, inst, "/repos/acme/widgets", &repo)
	if f.tokenPosts != 2 {
		t.Fatalf("token not refreshed 5 min before expiry (%d)", f.tokenPosts)
	}
	clk.Add(-56 * time.Minute) // the fixture token always expires at 13:00
	// A 401 drops the token, mints a new one and retries once.
	f.mu.Lock()
	f.fail401 = 1
	f.mu.Unlock()
	if err := s.c.getJSON(ctx, inst, "/repos/acme/widgets", &repo); err != nil {
		t.Fatalf("401 not retried: %v", err)
	}
	if f.tokenPosts != 3 {
		t.Fatalf("token not refreshed after 401 (%d)", f.tokenPosts)
	}
	// Two 401s in a row: give up after one retry.
	f.mu.Lock()
	f.fail401 = 2
	f.mu.Unlock()
	if err := s.c.getJSON(ctx, inst, "/repos/acme/widgets", &repo); !isStatus(err, 401) {
		t.Fatalf("want 401 error, got %v", err)
	}
	// The installation lookup is cached too.
	s.c.installation(ctx, "acme", "widgets")
	if n := f.hit("GET /repos/acme/widgets/installation"); n != 1 {
		t.Errorf("installation looked up %d times", n)
	}
}

func TestNotInstalled(t *testing.T) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	s.SetRepos([]string{"github.com/acme/missing"})
	err := s.syncRepo(context.Background(), "github.com/acme/missing")
	if !errors.Is(err, errNotInstalled) {
		t.Fatalf("err = %v", err)
	}
	if _, ok := s.Snapshot("github.com/acme/missing"); ok {
		t.Error("snapshot for a repo the App is not installed on")
	}
	s.process(context.Background(), "github.com/acme/missing", &work{full: true})
	if st := s.Status(); !strings.HasPrefix(st, "error: github.com/acme/missing: ") {
		t.Errorf("Status = %q", st)
	}
	if n := f.hit("GET /repos/acme/missing/installation"); n != 1 {
		t.Errorf("not-installed answer not cached: %d lookups", n)
	}
}

func TestETagNotModified(t *testing.T) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	ctx := context.Background()
	a, err := getCached[ghRepo](ctx, s.c, 4242, "/repos/acme/widgets", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := getCached[ghRepo](ctx, s.c, 4242, "/repos/acme/widgets", nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.DefaultBranch != "main" || b != a {
		t.Fatalf("got %+v then %+v", a, b)
	}
	if f.notMod != 1 || s.c.notModHits != 1 {
		t.Fatalf("server 304s = %d, client cache hits = %d; want 1, 1", f.notMod, s.c.notModHits)
	}
}

func TestPagination(t *testing.T) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	f.extra = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/repos/acme/widgets/items" {
			return false
		}
		var page int
		fmt.Sscan(r.URL.Query().Get("page"), &page)
		if page == 0 {
			page = 1
		}
		if page < 5 {
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/acme/widgets/items?per_page=2&page=%d>; rel="next", <%s/repos/acme/widgets/items?per_page=2&page=5>; rel="last"`, f.srv.URL, page+1, f.srv.URL))
		}
		fmt.Fprintf(w, `[{"n":%d},{"n":%d}]`, page*2-1, page*2)
		return true
	}
	type item struct{ N int }
	var all []item
	if err := getList(context.Background(), s.c, 4242, "/repos/acme/widgets/items?per_page=2", 10, true, nil, &all); err != nil {
		t.Fatal(err)
	}
	if len(all) != 10 || all[9].N != 10 {
		t.Fatalf("got %v", all)
	}
	var capped []item
	getList(context.Background(), s.c, 4242, "/repos/acme/widgets/items?per_page=2", 3, true, nil, &capped)
	if len(capped) != 6 {
		t.Fatalf("page cap ignored: %d items", len(capped))
	}
}

func TestRateLimitBackoff(t *testing.T) {
	f := newFake(t)
	clk := &clock{t: testNow}
	s := newTestSource(t, f, clk)
	f.extra = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/repos/acme/widgets/limited" {
			return false
		}
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"message":"You have exceeded a secondary rate limit."}`))
		return true
	}
	var v any
	err := s.c.getJSON(context.Background(), 4242, "/repos/acme/widgets/limited", &v)
	var rl *rateLimitError
	if !errors.As(err, &rl) || !rl.Until.Equal(testNow.Add(30*time.Second)) {
		t.Fatalf("err = %v", err)
	}
	before := f.hit("GET /repos/acme/widgets")
	if err := s.c.getJSON(context.Background(), 4242, "/repos/acme/widgets", &v); !errors.As(err, &rl) {
		t.Fatalf("request sent while backing off: %v", err)
	}
	if f.hit("GET /repos/acme/widgets") != before {
		t.Fatal("request reached the server while backing off")
	}
	clk.Add(31 * time.Second)
	if err := s.c.getJSON(context.Background(), 4242, "/repos/acme/widgets", &v); err != nil {
		t.Fatalf("after back-off: %v", err)
	}
}

func ts(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func expectedWidgets() protocol.RepoGit {
	return protocol.RepoGit{
		ID: "github.com/acme/widgets", Name: "widgets", Trunk: "main", TrunkCI: protocol.CIPass,
		Develop: &protocol.Develop{Name: "develop", Ahead: 2, CI: protocol.CIPass},
		Commits: []protocol.Commit{
			{SHA: "c000001", At: ts("2026-12-01T09:00:00Z")},
			{SHA: "c000002", At: ts("2026-12-02T09:00:00Z")},
			{SHA: "c000003", At: ts("2026-12-05T10:00:00Z"), Merge: protocol.MergeSquash, Branch: "feature/login"},
			{SHA: "c000004", At: ts("2026-12-06T12:00:00Z"), Merge: protocol.MergeCommit, Branch: "fix/typo"},
			{SHA: "c000005", At: ts("2026-12-08T15:00:00Z"), Merge: protocol.MergeRebase, Branch: "feature/api"},
			{SHA: "c000006", At: ts("2026-12-08T15:00:00Z"), Merge: protocol.MergeRebase, Branch: "feature/api"},
			{SHA: "c000007", At: ts("2026-12-09T10:00:00Z")},
		},
		Branches: []protocol.Branch{
			{Name: "feature/api", Base: "main", ForkSHA: "c000004", Ahead: 2, Pushed: true, LastAt: ts("2026-12-08T15:00:00Z"),
				PR: &protocol.PR{Number: 13}, Merged: &protocol.Merged{Method: protocol.MergeRebase, At: ts("2026-12-08T15:00:00Z"), SHA: "c000006"}},
			{Name: "feature/dev-thing", Base: "develop", ForkSHA: "d000002", Ahead: 1, Behind: 0, CI: protocol.CINone, Pushed: true, LastAt: ts("2026-12-09T14:00:00Z")},
			{Name: "feature/login", Base: "main", ForkSHA: "c000002", Ahead: 3, Pushed: true, LastAt: ts("2026-12-05T10:00:00Z"),
				PR: &protocol.PR{Number: 11}, Merged: &protocol.Merged{Method: protocol.MergeSquash, At: ts("2026-12-05T10:00:00Z"), SHA: "c000003"}},
			{Name: "feature/pay", Base: "main", ForkSHA: "c000006", Ahead: 2, Behind: 1, CI: protocol.CIFail, Pushed: true, LastAt: ts("2026-12-09T16:00:00Z"),
				PR: &protocol.PR{Number: 14,
					Labels:    []protocol.Label{{Name: "priority: high", Color: "#d93f0b"}, {Name: "payments", Color: "#0e8a16"}},
					Milestone: 3,
					// carol approved; bob asked for changes but is asked again, so his answer is pending.
					Review:   protocol.ReviewApproved,
					Conflict: true,
					Opened:   ts("2026-12-09T13:05:00Z"), Updated: ts("2026-12-09T16:05:00Z"),
				}},
			{Name: "fix/typo", Base: "main", ForkSHA: "c000002", Ahead: 2, Pushed: true, LastAt: ts("2026-12-06T12:00:00Z"),
				PR: &protocol.PR{Number: 12}, Merged: &protocol.Merged{Method: protocol.MergeCommit, At: ts("2026-12-06T12:00:00Z"), SHA: "c000004"}},
		},
		Tags: []protocol.Tag{
			{Name: "v1.1.0", SHA: "c000002", At: ts("2026-12-02T09:00:00Z"), Release: true},
			{Name: "v1.2.0", SHA: "c000007", At: ts("2026-12-09T10:00:00Z"), Release: true},
		},
		Release:    &protocol.Release{Tag: "v1.2.0", At: ts("2026-12-10T09:00:00Z")},
		Milestones: []protocol.Milestone{{Number: 3, Title: "v1.3", Due: ts("2026-12-14T08:00:00Z"), Open: 4, Closed: 6, State: "open"}},
		Updated:    testNow,
	}
}

func jsonOf(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

func TestFullSync(t *testing.T) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	s.SetRepos([]string{"github.com/Acme/Widgets"})
	if err := s.syncRepo(context.Background(), "github.com/acme/widgets"); err != nil {
		t.Fatal(err)
	}
	if u := f.unknownRoutes(); len(u) > 0 {
		t.Errorf("unexpected requests: %v", u)
	}
	t.Logf("first sync: %d requests", f.totalHits())
	got, ok := s.Snapshot("github.com/acme/widgets")
	if !ok {
		t.Fatal("no snapshot")
	}
	if want := expectedWidgets(); !reflect.DeepEqual(got, want) {
		t.Fatalf("RepoGit mismatch\n got: %s\nwant: %s", jsonOf(got), jsonOf(want))
	}
	if n := f.hit("GET /repos/acme/widgets/commits/" + sha40("57a1e01") + "/check-runs"); n != 0 {
		t.Error("stale branch was not skipped")
	}

	// Snapshot is a deep copy.
	got.Branches[0].Merged.Method = "x"
	got.Develop.Ahead = 99
	again, _ := s.Snapshot("github.com/acme/widgets")
	if again.Branches[0].Merged.Method != protocol.MergeRebase || again.Develop.Ahead != 2 {
		t.Fatal("Snapshot shares memory with the source")
	}

	// A second sync is served from 304s and the memo: no new fetches of
	// immutable things, and nothing new for subscribers.
	calls := 0
	s.Subscribe(func(string, *protocol.TickerEvent) { calls++ })
	before := f.hit("GET /repos/acme/widgets/compare/" + cmpPath("c000007", "a140002"))
	notModBefore := f.notMod
	if err := s.syncRepo(context.Background(), "github.com/acme/widgets"); err != nil {
		t.Fatal(err)
	}
	if f.hit("GET /repos/acme/widgets/compare/"+cmpPath("c000007", "a140002")) != before {
		t.Error("compare of two SHAs fetched twice")
	}
	if f.notMod-notModBefore < 10 {
		t.Errorf("only %d 304s on resync", f.notMod-notModBefore)
	}
	t.Logf("after resync: %d requests in total, %d of them 304", f.totalHits(), f.notMod)
	if calls != 0 {
		t.Errorf("unchanged resync notified subscribers %d times", calls)
	}
}

type recorder struct {
	mu      sync.Mutex
	events  []protocol.TickerEvent
	changes int
}

func (r *recorder) fn(id string, ev *protocol.TickerEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.changes++
	if ev != nil {
		r.events = append(r.events, *ev)
	}
}

func (r *recorder) snapshot() (int, []protocol.TickerEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.changes, append([]protocol.TickerEvent{}, r.events...)
}

func deliver(t *testing.T, h http.Handler, event, file string) {
	t.Helper()
	body, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/github/webhook", bytes.NewReader(body))
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-Hub-Signature-256", signBody("s3cret", body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("%s webhook: %d %s", event, rec.Code, rec.Body)
	}
}

func startSource(t *testing.T) (*fakeGitHub, *Source, *recorder) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	rec := &recorder{}
	s.Subscribe(rec.fn)
	s.SetRepos([]string{"github.com/acme/widgets"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- s.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("Run did not return after cancel")
		}
	})
	waitFor(t, "initial sync", func() bool { _, ok := s.Snapshot("github.com/acme/widgets"); return ok })
	return f, s, rec
}

func TestCheckRunWebhookFlipsCI(t *testing.T) {
	f, s, rec := startSource(t)
	if _, evs := rec.snapshot(); len(evs) != 0 {
		t.Fatalf("initial sync produced ticker events: %v", evs)
	}
	checks := "GET /repos/acme/widgets/commits/" + sha40("e000001") + "/check-runs"
	f.setRoute(checks, "widgets/checks_e000001_failed.json")
	repoHits := f.hit("GET /repos/acme/widgets")
	h := s.WebhookHandler()

	deliver(t, h, "check_run", "testdata/hooks/check_run_completed.json")
	waitFor(t, "CI to flip", func() bool {
		g, _ := s.Snapshot("github.com/acme/widgets")
		for _, b := range g.Branches {
			if b.Name == "feature/dev-thing" {
				return b.CI == protocol.CIFail
			}
		}
		return false
	})
	// The same delivery again: CI is recomputed but nothing new to announce.
	n := f.hit(checks)
	deliver(t, h, "check_run", "testdata/hooks/check_run_completed.json")
	waitFor(t, "second CI refresh", func() bool { return f.hit(checks) > n })
	time.Sleep(50 * time.Millisecond)

	_, evs := rec.snapshot()
	want := []protocol.TickerEvent{{At: testNow, Kind: "fail", Repo: "github.com/acme/widgets", Text: "CI failed on widgets feature/dev-thing"}}
	if !reflect.DeepEqual(evs, want) {
		t.Fatalf("events = %+v, want %+v", evs, want)
	}
	if f.hit("GET /repos/acme/widgets") != repoHits {
		t.Error("check_run caused a full resync; want a targeted CI refresh")
	}
}

func TestWebhookBurstCoalesces(t *testing.T) {
	f, s, _ := startSource(t)
	h := s.WebhookHandler()
	before := f.hit("GET /repos/acme/widgets")
	for i := 0; i < 5; i++ {
		deliver(t, h, "push", "testdata/hooks/push.json")
	}
	waitFor(t, "resync", func() bool { return f.hit("GET /repos/acme/widgets") > before })
	time.Sleep(100 * time.Millisecond)
	if n := f.hit("GET /repos/acme/widgets") - before; n != 1 {
		t.Errorf("5 pushes caused %d resyncs, want 1", n)
	}
	// Events for repos we do not follow are ignored.
	body := []byte(`{"ref":"refs/heads/main","repository":{"full_name":"acme/other"}}`)
	if err := s.handleEvent("push", body); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	_, queued := s.pending["github.com/acme/other"]
	s.mu.Unlock()
	if queued {
		t.Error("unfollowed repo queued")
	}
}

func TestTickerTransitions(t *testing.T) {
	st := &repoState{seen: map[string]time.Time{}}
	base := expectedWidgets()
	heads := map[string]string{"main": "h-main", "feature/pay": "h-pay", "develop": "h-dev"}
	if evs := tickerEvents(st, base, heads, testNow); len(evs) != 0 {
		t.Fatalf("first sync announced %v", evs)
	}
	st.synced = true
	next := copyRepoGit(base)
	next.TrunkCI = protocol.CIPending
	heads2 := map[string]string{"main": "h-main2", "feature/pay": "h-pay", "develop": "h-dev"}
	next.Tags = append(next.Tags, protocol.Tag{Name: "v1.3.0", SHA: "c000007"})
	next.Release = &protocol.Release{Tag: "v1.3.0", At: testNow}
	next.Branches = append(next.Branches, protocol.Branch{Name: "feature/new", Base: "main",
		Merged: &protocol.Merged{Method: protocol.MergeSquash, At: testNow.Add(-time.Minute), SHA: "c000008"}})
	evs := tickerEvents(st, next, heads2, testNow)
	var texts []string
	for _, e := range evs {
		texts = append(texts, e.Kind+": "+e.Text)
	}
	want := []string{
		"ok: feature/new merged into widgets main",
		"ci: CI started on widgets main",
		"tag: widgets tagged v1.3.0",
		"tag: widgets released v1.3.0",
	}
	if !reflect.DeepEqual(texts, want) {
		t.Fatalf("got %q\nwant %q", texts, want)
	}
	if evs := tickerEvents(st, next, heads2, testNow); len(evs) != 0 {
		t.Fatalf("repeat announced %v", evs)
	}
}

func decodeSeg(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }

// Token mode: a personal access token instead of an App. No installation
// lookups or token minting, and the same picture of the repo.
func TestTokenModeSync(t *testing.T) {
	f := newFake(t)
	s, err := New(Config{Token: testToken, APIBase: f.srv.URL, HTTPClient: f.srv.Client(), ResyncEvery: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	s.now = (&clock{t: testNow}).Now
	s.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	s.c.log = s.log
	s.SetRepos([]string{"github.com/acme/widgets"})
	if err := s.syncRepo(context.Background(), "github.com/acme/widgets"); err != nil {
		t.Fatal(err)
	}
	if n := f.hit("GET /repos/acme/widgets/installation"); n != 0 {
		t.Errorf("token mode looked up the installation %d times", n)
	}
	if f.tokenPosts != 0 {
		t.Errorf("token mode minted %d installation tokens", f.tokenPosts)
	}
	got, ok := s.Snapshot("github.com/acme/widgets")
	if !ok {
		t.Fatal("no snapshot")
	}
	if want := expectedWidgets(); !reflect.DeepEqual(got, want) {
		t.Fatalf("RepoGit mismatch\n got: %s\nwant: %s", jsonOf(got), jsonOf(want))
	}
	if _, err := New(Config{}); err == nil {
		t.Error("New with neither App nor token should fail")
	}
}

func TestMergedRef(t *testing.T) {
	for msg, want := range map[string]string{
		"Merge pull request #217 from acme/release_1.10.0\n\nRelease": "release_1.10.0",
		"Merge pull request #3 from someone/feature/x-y":              "feature/x-y",
		"Merge branch 'release/2.0' into master":                      "release/2.0",
		"Merge remote-tracking branch 'origin/hotfix-1' into main":    "hotfix-1",
		"Fix the thing": "",
	} {
		if got := mergedRef(msg); got != want {
			t.Errorf("mergedRef(%q) = %q, want %q", msg, got, want)
		}
	}
}

func TestUnsubscribe(t *testing.T) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	var a, b int
	unA := s.Subscribe(func(string, *protocol.TickerEvent) { a++ })
	s.Subscribe(func(string, *protocol.TickerEvent) { b++ })
	unA()
	unA() // twice is harmless
	s.SetRepos([]string{"github.com/acme/widgets"})
	if err := s.syncRepo(context.Background(), "github.com/acme/widgets"); err != nil {
		t.Fatal(err)
	}
	if a != 0 || b == 0 {
		t.Fatalf("after unsubscribe: a=%d b=%d", a, b)
	}
}

func TestPaginationStaysOnAPIHost(t *testing.T) {
	c := &client{base: "https://api.github.com"}
	ghe := &client{base: "https://ghe.example.com/api/v3"}
	for _, tc := range []struct {
		c    *client
		link string
		ok   bool
	}{
		{c, "https://api.github.com/repos/a/b/commits?page=2", true},
		{c, "HTTPS://API.GITHUB.COM/repos/a/b/commits?page=2", true},
		{c, "https://api.github.com.evil.test/repos/a/b", false},
		{c, "https://api.github.com@evil.test/repos/a/b", false},
		{c, "https://user:pw@api.github.com/repos/a/b", false},
		{c, "https://api.github.com:8443/repos/a/b", false},
		{c, "http://api.github.com/repos/a/b", false},
		{c, "//api.github.com/repos/a/b", false},
		{c, "/repos/a/b", false},
		{c, "https://evil.test/https://api.github.com/", false},
		{ghe, "https://ghe.example.com/api/v3/repos/a/b?page=2", true},
		{ghe, "https://ghe.example.com/api/v3evil/repos", false},
		{ghe, "https://ghe.example.com/other/repos", false},
	} {
		if got := tc.c.sameAPI(tc.link); got != tc.ok {
			t.Errorf("base %s, link %s: %v, want %v", tc.c.base, tc.link, got, tc.ok)
		}
	}
}
