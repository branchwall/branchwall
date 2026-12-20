package github

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func postHook(h http.Handler, event, ctype, sig string, body []byte) int {
	req := httptest.NewRequest("POST", "/github/webhook", bytes.NewReader(body))
	if event != "" {
		req.Header.Set("X-GitHub-Event", event)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if sig != "" {
		req.Header.Set("X-Hub-Signature-256", sig)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestWebhookHandlerChecks(t *testing.T) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	h := s.WebhookHandler()
	body, _ := os.ReadFile("testdata/hooks/ping.json")
	const js = "application/json"
	good := signBody("s3cret", body)

	cases := []struct {
		name, event, ctype, sig string
		body                    []byte
		want                    int
	}{
		{"ping", "ping", js, good, body, http.StatusAccepted},
		{"json with charset", "ping", "application/json; charset=utf-8", good, body, http.StatusAccepted},
		{"missing signature", "ping", js, "", body, http.StatusUnauthorized},
		{"wrong secret", "ping", js, signBody("wrong", body), body, http.StatusUnauthorized},
		{"non-hex", "ping", js, "sha256=zz", body, http.StatusUnauthorized},
		{"sha1 only", "ping", js, "sha1=" + strings.Repeat("0", 40), body, http.StatusUnauthorized},
		{"body changed", "ping", js, good, append([]byte(" "), body...), http.StatusUnauthorized},
		{"form encoded", "ping", "application/x-www-form-urlencoded", good, body, http.StatusUnsupportedMediaType},
		{"no content type", "ping", "", good, body, http.StatusUnsupportedMediaType},
		{"unknown event", "star", js, good, body, http.StatusAccepted},
		{"not JSON", "push", js, signBody("s3cret", []byte("nope")), []byte("nope"), http.StatusBadRequest},
	}
	for _, c := range cases {
		if got := postHook(h, c.event, c.ctype, c.sig, c.body); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}

	big := bytes.Repeat([]byte("x"), MaxWebhookBytes+1)
	if got := postHook(h, "push", js, signBody("s3cret", big), big); got != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized: %d", got)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/github/webhook", nil))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST" {
		t.Errorf("GET: %d Allow=%q", rec.Code, rec.Header().Get("Allow"))
	}

	// No secret configured: 404 for everything, even a "valid" empty-key HMAC.
	s.cfg.WebhookSecret = ""
	if got := postHook(h, "ping", js, signBody("", body), body); got != http.StatusNotFound {
		t.Errorf("no secret: %d, want 404", got)
	}
	if VerifySignature("", body, signBody("", body)) {
		t.Error("empty secret verified")
	}
}

func TestParseEvent(t *testing.T) {
	sha := strings.Repeat("ab", 20)
	repo := `"repository":{"full_name":"Acme/Widgets"},"installation":{"id":42}`
	cases := []struct {
		event, body string
		kind        EventKind
		sha         string
	}{
		{"ping", `{"zen":"hi"}`, EventPing, ""},
		{"push", `{` + repo + `}`, EventRepo, ""},
		{"create", `{` + repo + `}`, EventRepo, ""},
		{"delete", `{` + repo + `}`, EventRepo, ""},
		{"release", `{"action":"published",` + repo + `}`, EventRepo, ""},
		{"pull_request", `{"action":"closed",` + repo + `}`, EventRepo, ""},
		{"pull_request", `{"action":"labeled",` + repo + `}`, EventRepo, ""},
		{"pull_request", `{"action":"review_requested",` + repo + `}`, EventRepo, ""},
		{"pull_request", `{"action":"assigned",` + repo + `}`, EventIgnore, ""},
		{"pull_request_review", `{"action":"submitted",` + repo + `}`, EventRepo, ""},
		{"milestone", `{"action":"edited",` + repo + `}`, EventRepo, ""},
		{"label", `{"action":"edited",` + repo + `}`, EventRepo, ""},
		{"check_run", `{"check_run":{"head_sha":"` + sha + `"},` + repo + `}`, EventCI, sha},
		{"check_suite", `{"check_suite":{"head_sha":"` + strings.ToUpper(sha) + `"},` + repo + `}`, EventCI, sha},
		{"status", `{"sha":"` + sha + `",` + repo + `}`, EventCI, sha},
		{"workflow_run", `{"workflow_run":{"head_sha":"` + sha + `"},` + repo + `}`, EventCI, sha},
		{"check_run", `{"check_run":{"head_sha":"short"},` + repo + `}`, EventIgnore, ""},
		{"installation_repositories", `{"action":"added","installation":{"id":42}}`, EventInstallation, ""},
		{"star", `{` + repo + `}`, EventIgnore, ""},
		{"push", `{"ref":"x"}`, EventIgnore, ""}, // no repository
	}
	for _, c := range cases {
		ev, err := ParseEvent(c.event, []byte(c.body))
		if err != nil {
			t.Errorf("%s %s: %v", c.event, c.body, err)
			continue
		}
		if ev.Kind != c.kind || ev.SHA != c.sha {
			t.Errorf("%s %s: kind %d sha %q, want %d %q", c.event, c.body, ev.Kind, ev.SHA, c.kind, c.sha)
		}
		if strings.Contains(c.body, "full_name") && ev.Repo != "github.com/acme/widgets" {
			t.Errorf("%s: repo %q", c.event, ev.Repo)
		}
		if strings.Contains(c.body, `"id":42`) && ev.Installation != 42 {
			t.Errorf("%s: installation %d", c.event, ev.Installation)
		}
	}
	if _, err := ParseEvent("push", []byte("{")); err == nil {
		t.Error("bad JSON parsed")
	}
}

// pendingFor returns a copy of the queued work for a repo.
func pendingFor(s *Source, id string) (work, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.pending[id]
	if !ok {
		return work{}, false
	}
	return *w, true
}

// TestDeliverDebounce checks queueing without Run: a burst for one repo is
// one work item, due one debounce after the first event; CI events fold into
// a pending full resync; unfollowed repos are ignored.
func TestDeliverDebounce(t *testing.T) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	s.debounce = time.Minute // nothing runs; only the queue is inspected
	const id = "github.com/acme/widgets"
	s.SetRepos([]string{id})
	s.mu.Lock()
	delete(s.pending, id) // drop SetRepos' initial sync
	s.mu.Unlock()

	sha1, sha2 := strings.Repeat("1", 40), strings.Repeat("2", 40)
	start := time.Now()
	for _, sha := range []string{sha1, sha2, sha1} {
		if !s.Deliver(Event{Kind: EventCI, Repo: id, SHA: sha}) {
			t.Fatal("CI event not queued")
		}
	}
	w, ok := pendingFor(s, id)
	if !ok || w.full || len(w.shas) != 2 {
		t.Fatalf("after 3 CI events: %+v, want 2 SHAs, not full", w)
	}
	due := w.notBefore
	if d := due.Sub(start); d < time.Minute-time.Second || d > time.Minute+time.Second {
		t.Errorf("due in %v, want the debounce", d)
	}
	for i := 0; i < 5; i++ {
		s.Deliver(Event{Kind: EventRepo, Repo: id})
	}
	s.Deliver(Event{Kind: EventCI, Repo: id, SHA: sha2})
	w, _ = pendingFor(s, id)
	if !w.full || w.shas != nil || !w.notBefore.Equal(due) {
		t.Errorf("after pushes: %+v, want one full resync still due at %v", w, due)
	}
	s.mu.Lock()
	n := len(s.pending)
	s.mu.Unlock()
	if n != 1 {
		t.Errorf("%d work items, want 1", n)
	}

	// Too many distinct SHAs fall back to a full resync.
	s.mu.Lock()
	delete(s.pending, id)
	s.mu.Unlock()
	for i := 0; i <= maxSHAsPerRepo; i++ {
		s.Deliver(Event{Kind: EventCI, Repo: id, SHA: strings.Repeat("0", 38) + string(rune('a'+i%26)) + string(rune('a'+i/26))})
	}
	if w, _ := pendingFor(s, id); !w.full {
		t.Errorf("after %d SHAs: not a full resync", maxSHAsPerRepo+1)
	}

	// Unfollowed repos and ignored events queue nothing.
	if s.Deliver(Event{Kind: EventRepo, Repo: "github.com/acme/other"}) {
		t.Error("unfollowed repo queued")
	}
	if _, ok := pendingFor(s, "github.com/acme/other"); ok {
		t.Error("unfollowed repo has work")
	}
	if s.Deliver(Event{Kind: EventIgnore, Repo: id}) || s.Deliver(Event{Kind: EventPing}) {
		t.Error("ignored event reported as queued")
	}
	if !s.NotifyRepoChanged("github.com/Acme/Widgets") || s.NotifyRepoChanged("github.com/acme/other") {
		t.Error("NotifyRepoChanged: wrong result")
	}
}

func TestPollInterval(t *testing.T) {
	f := newFake(t)
	s, err := New(Config{AppID: 77, PrivateKeyPEM: pkcs1PEM(rsaKey(t)), WebhookSecret: "s3cret", APIBase: f.srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if s.cfg.PollEvery != defaultPollEvery || s.cfg.ResyncEvery != defaultResyncEvery {
		t.Fatalf("defaults: poll %v resync %v", s.cfg.PollEvery, s.cfg.ResyncEvery)
	}
	now := time.Now()
	if got := s.pollInterval(now); got != defaultPollEvery {
		t.Errorf("no webhooks yet: %v", got)
	}
	// A ping proves GitHub can reach us.
	body, _ := os.ReadFile("testdata/hooks/ping.json")
	if c := postHook(s.WebhookHandler(), "ping", "application/json", signBody("s3cret", body), body); c != http.StatusAccepted {
		t.Fatalf("ping: %d", c)
	}
	if got := s.pollInterval(time.Now()); got != defaultResyncEvery {
		t.Errorf("after ping: %v", got)
	}
	if got := s.pollInterval(time.Now().Add(hookLiveFor + time.Second)); got != defaultPollEvery {
		t.Errorf("an hour after the last delivery: %v", got)
	}

	// PollEvery never exceeds ResyncEvery.
	s, err = New(Config{Token: "x", ResyncEvery: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if s.cfg.PollEvery != time.Minute {
		t.Errorf("PollEvery = %v, want capped at ResyncEvery", s.cfg.PollEvery)
	}
}

// TestRunPollsUntilWebhooksArrive: without webhooks Run resyncs every
// PollEvery; once a delivery arrives it waits for ResyncEvery.
func TestRunPollsUntilWebhooksArrive(t *testing.T) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	s.cfg.PollEvery = 20 * time.Millisecond // ResyncEvery is an hour
	s.SetRepos([]string{"github.com/acme/widgets"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	repo := "GET /repos/acme/widgets"
	waitFor(t, "two polls", func() bool { return f.hit(repo) >= 3 })

	s.Deliver(Event{Kind: EventPing})
	time.Sleep(60 * time.Millisecond) // let an in-flight poll finish
	n := f.hit(repo)
	time.Sleep(150 * time.Millisecond)
	if got := f.hit(repo); got != n {
		t.Errorf("polled %d more times while webhooks are live", got-n)
	}
}

type explodingBody struct{ t *testing.T }

func (b explodingBody) Read([]byte) (int, error) {
	b.t.Error("body read before the signature header was checked")
	return 0, io.EOF
}

func TestParseWebhookRejectsMalformedSignatureUnread(t *testing.T) {
	for _, sig := range []string{"", "sha1=abc", "sha256=zz", "sha256=" + strings.Repeat("a", 63)} {
		req := httptest.NewRequest("POST", "/github/webhook", explodingBody{t})
		req.Header.Set("Content-Type", "application/json")
		if sig != "" {
			req.Header.Set("X-Hub-Signature-256", sig)
		}
		_, err := ParseWebhook(httptest.NewRecorder(), req, "s3cret")
		var we *WebhookError
		if !errors.As(err, &we) || we.Status != 401 {
			t.Errorf("sig %q: %v", sig, err)
		}
	}
	req := httptest.NewRequest("POST", "/github/webhook", explodingBody{t})
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Hub-Signature-256", "sha256="+strings.Repeat("a", 64))
	req.ContentLength = MaxWebhookBytes + 1
	if _, err := ParseWebhook(httptest.NewRecorder(), req, "s3cret"); err == nil || err.(*WebhookError).Status != 413 {
		t.Errorf("declared oversize body: %v", err)
	}
}

// TestPollJitterBounds: the start delay, the first resync and every later
// interval stay in their ranges at both ends of the random source, and
// real randomness spreads them.
func TestPollJitterBounds(t *testing.T) {
	s, err := New(Config{Token: "x", PollEvery: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []float64{0, 0.5, 0.999999} {
		s.rand = func() float64 { return r }
		if d := s.startDelay(); d < 0 || d >= 6*time.Second {
			t.Errorf("rand %v: start delay %v outside [0, 6s)", r, d)
		}
		if f := s.firstPollScale(); f < 0.5 || f >= 1.5 {
			t.Errorf("rand %v: first poll scale %v outside [0.5, 1.5)", r, f)
		}
		if f := s.pollScale(); f < 1-pollJitter || f >= 1+pollJitter {
			t.Errorf("rand %v: poll scale %v outside 1 ± %v", r, f, pollJitter)
		}
	}
	s.rand = rand.Float64
	lo, hi := 2.0, 0.0
	for range 2000 {
		f := s.pollScale()
		if f < 1-pollJitter || f >= 1+pollJitter {
			t.Fatalf("poll scale %v out of bounds", f)
		}
		lo, hi = min(lo, f), max(hi, f)
	}
	if lo > 0.9 || hi < 1.1 {
		t.Errorf("poll scales not spread: %v..%v", lo, hi)
	}
}

// TestRunFirstPollOffset: with the random source at its top, the first
// resync waits about 1.5 PollEvery, not one, and the first sync waits about
// PollEvery/10. Timers never fire early, so the checks are lower bounds.
func TestRunFirstPollOffset(t *testing.T) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	s.cfg.PollEvery = 200 * time.Millisecond
	s.rand = func() float64 { return 0.999 }
	s.SetRepos([]string{"github.com/acme/widgets"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	start := time.Now()
	go func() { s.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	repo := "GET /repos/acme/widgets"
	waitFor(t, "first sync", func() bool { return f.hit(repo) >= 1 })
	if d := time.Since(start); d < 19*time.Millisecond {
		t.Errorf("first sync after %v, want a start delay near 20ms", d)
	}
	time.Sleep(time.Until(start.Add(250 * time.Millisecond)))
	if n := f.hit(repo); n != 1 {
		t.Errorf("%d requests for the repo within 250ms, want only the first sync's", n)
	}
	waitFor(t, "first resync", func() bool { return f.hit(repo) >= 2 })
	if d := time.Since(start); d < 290*time.Millisecond {
		t.Errorf("first resync after %v, want about 300ms", d)
	}
}

// TestPushPayloadNotKept: a push delivery lists commit messages, authors
// and changed file names. ParseEvent keeps none of it: the Event has only
// the event name, action, kind, repo, a CI SHA and the installation id,
// and the webhook handler logs nothing about the body.
func TestPushPayloadNotKept(t *testing.T) {
	if n := reflect.TypeFor[Event]().NumField(); n != 6 {
		t.Fatalf("Event has %d fields; check that a new one cannot carry payload content, then update this test", n)
	}
	body := []byte(`{"ref":"refs/heads/feat/x","after":"` + sha40("e1") + `",
	  "repository":{"full_name":"Acme/Widgets"},"installation":{"id":4242},
	  "head_commit":{"id":"` + sha40("e1") + `","message":"SECRET_SUBJECT\n\nSECRET_BODY","author":{"name":"SECRET_AUTHOR","email":"secret@example.com"},
	    "added":["SECRET_FILE_ADDED.go"],"removed":["SECRET_FILE_REMOVED.go"],"modified":["SECRET_FILE_MODIFIED.go"]},
	  "commits":[{"id":"` + sha40("e1") + `","message":"SECRET_SUBJECT\n\nSECRET_BODY","added":["SECRET_FILE_ADDED.go"]}],
	  "pusher":{"name":"SECRET_PUSHER"}}`)
	ev, err := ParseEvent("push", body)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Kind != EventRepo || ev.Repo != "github.com/acme/widgets" || ev.Installation != 4242 || ev.SHA != "" {
		t.Fatalf("event %+v", ev)
	}
	if s := fmt.Sprintf("%#v", ev); strings.Contains(s, "SECRET") {
		t.Fatalf("event keeps payload content: %s", s)
	}

	// Through the handler, with a logger that records everything.
	var logs bytes.Buffer
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	s.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s.c.log = s.log
	req := httptest.NewRequest("POST", "/github/webhook", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", "push")
	req.Header.Set("X-Hub-Signature-256", signBody("s3cret", body))
	rec := httptest.NewRecorder()
	s.WebhookHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status %d", rec.Code)
	}
	if strings.Contains(logs.String(), "SECRET") || strings.Contains(rec.Body.String(), "SECRET") {
		t.Fatalf("payload content logged or echoed:\n%s", logs.String())
	}
}
