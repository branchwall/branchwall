package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// TestStateWireMirrorsProtocol: stateHead, repoHead and repoTail, with
// the fields encode writes itself, must list the protocol types' JSON
// fields in order; update them together.
func TestStateWireMirrorsProtocol(t *testing.T) {
	names := func(typ reflect.Type) []string {
		var out []string
		for i := range typ.NumField() {
			f := typ.Field(i)
			if f.Anonymous {
				for j := range f.Type.NumField() {
					out = append(out, f.Type.Field(j).Tag.Get("json"))
				}
				continue
			}
			out = append(out, f.Tag.Get("json"))
		}
		return out
	}
	cat := func(parts ...[]string) []string {
		var out []string
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	gotState := cat(names(reflect.TypeFor[stateHead]()), []string{"repos", "oddjobs", "events", "packs,omitempty", "health,omitempty", "notices,omitempty", "view,omitempty"})
	if want := names(reflect.TypeFor[protocol.State]()); !reflect.DeepEqual(gotState, want) {
		t.Errorf("state fields %v, protocol.State %v", gotState, want)
	}
	gotRepo := cat(names(reflect.TypeFor[repoHead]()), []string{"commits", "branches", "tags"}, names(reflect.TypeFor[repoTail]()))
	if want := names(reflect.TypeFor[protocol.RepoView]()); !reflect.DeepEqual(gotRepo, want) {
		t.Errorf("repo fields %v, protocol.RepoView %v", gotRepo, want)
	}
}

func checkSame(t *testing.T, e *stateEncoder, st protocol.State, what string) {
	t.Helper()
	want, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.encode(st)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s: encoder output differs from json.Marshal\n got: %s\nwant: %s", what, got, want)
	}
}

// TestStateEncoderMatchesMarshal: the encoder's output is json.Marshal's,
// byte for byte, the first time and after every kind of change, so a
// reused fragment is never stale.
func TestStateEncoderMatchesMarshal(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	g := benchRepo("github.com/acme/<svc>&co", now)
	g.Develop = &protocol.Develop{Name: "develop", Ahead: 2, CI: protocol.CIPass}
	g.Release = &protocol.Release{Tag: "v1.2.0", At: now}
	g.Branches[0].Merged = &protocol.Merged{Method: protocol.MergeRebase, At: now, SHA: "abcdef0"}
	st := protocol.State{
		V: protocol.Version, GeneratedAt: now,
		People:  map[string]protocol.Person{"alex": {Name: "Alex <a&b>"}},
		Repos:   []protocol.RepoView{{RepoGit: g, Nick: "Svc", MaxBranches: 7, Sessions: []protocol.Session{{ID: "s1", Branch: "feature/x", LastEvent: now}}}},
		OddJobs: []protocol.Session{},
		Events:  []protocol.TickerEvent{{At: now, Kind: "ok", Text: "x merged into <svc>"}},
		Packs:   []protocol.PackRef{{ID: "p", Name: "P", Hash: "0123456789abcdef", Scene: []string{"rail"}}},
	}
	var e stateEncoder
	checkSame(t, &e, st, "first")
	checkSame(t, &e, st, "again")

	steps := []struct {
		name string
		mod  func(st *protocol.State)
	}{
		{"generated_at", func(st *protocol.State) { st.GeneratedAt = st.GeneratedAt.Add(time.Second) }},
		{"session moved", func(st *protocol.State) {
			st.Repos[0].Sessions = []protocol.Session{{ID: "s1", Branch: "feature/x", LastEvent: now.Add(time.Second)}}
		}},
		{"commit merge", func(st *protocol.State) {
			st.Repos[0].Commits = append([]protocol.Commit{}, st.Repos[0].Commits...)
			st.Repos[0].Commits[3].Merge = protocol.MergeCommit
		}},
		{"new commit", func(st *protocol.State) {
			st.Repos[0].Commits = append(st.Repos[0].Commits[1:len(st.Repos[0].Commits):len(st.Repos[0].Commits)], protocol.Commit{SHA: "fffffff", At: now})
		}},
		{"branch ci", func(st *protocol.State) {
			st.Repos[0].Branches = append([]protocol.Branch{}, st.Repos[0].Branches...)
			st.Repos[0].Branches[2].CI = protocol.CIFail
		}},
		{"pr draft", func(st *protocol.State) {
			bs := append([]protocol.Branch{}, st.Repos[0].Branches...)
			pr := *bs[1].PR
			pr.Draft = true
			bs[1].PR = &pr
			st.Repos[0].Branches = bs
		}},
		{"merged sha", func(st *protocol.State) {
			bs := append([]protocol.Branch{}, st.Repos[0].Branches...)
			m := *bs[0].Merged
			m.SHA = "1234567"
			bs[0].Merged = &m
			st.Repos[0].Branches = bs
		}},
		{"agent branch", func(st *protocol.State) {
			st.Repos[0].Branches = append(append([]protocol.Branch{}, st.Repos[0].Branches...), protocol.Branch{Name: "local", LastAt: now})
		}},
		{"tags", func(st *protocol.State) { st.Repos[0].Tags = []protocol.Tag{} }},
		{"nil tags", func(st *protocol.State) { st.Repos[0].Tags = nil }},
		{"ticker", func(st *protocol.State) {
			st.Events = append([]protocol.TickerEvent{{At: now, Kind: "fail", Text: "CI failed"}}, st.Events...)
		}},
		{"nil ticker", func(st *protocol.State) { st.Events = nil }},
		{"second repo", func(st *protocol.State) {
			st.Repos = append(st.Repos, protocol.RepoView{RepoGit: benchRepo("github.com/acme/two", now), Nick: "Two", Sessions: []protocol.Session{}})
		}},
		{"repos swapped", func(st *protocol.State) { st.Repos[0], st.Repos[1] = st.Repos[1], st.Repos[0] }},
		{"one repo gone", func(st *protocol.State) { st.Repos = st.Repos[1:] }},
		{"no repos", func(st *protocol.State) { st.Repos = nil }},
	}
	for _, s := range steps {
		s.mod(&st)
		checkSame(t, &e, st, s.name)
	}
	if len(e.repos) != 0 {
		t.Errorf("cache keeps %d repos no longer shown", len(e.repos))
	}
}

// TestStateJSONThroughServer: the server's own states (built once each:
// live sessions come in map order) encode the same way as with
// json.Marshal, across posts.
func TestStateJSONThroughServer(t *testing.T) {
	srv, touch := benchServer(t)
	for i := range 8 {
		touch(i)
		checkSame(t, &srv.enc, srv.buildState(), "post")
	}
}

// TestTickerKeepsNewest: the ticker keeps the newest TickerKeep events,
// newest first, while its backing array stays bounded.
func TestTickerKeepsNewest(t *testing.T) {
	s := &Server{limits: Limits{TickerKeep: 5}}
	s.snap.Store(&snapshot{privacy: newPrivacyView(Privacy{})})
	for i := range 23 {
		s.addTicker(protocol.TickerEvent{Text: string(rune('a' + i))})
		if cap(s.ticker) > 4*5 {
			t.Fatalf("ticker array grew to %d", cap(s.ticker))
		}
	}
	got := s.recentTicker(30)
	var txt string
	for _, ev := range got {
		txt += ev.Text
	}
	if txt != "wvuts" {
		t.Fatalf("recent ticker %q, want wvuts", txt)
	}
	if got := s.recentTicker(2); len(got) != 2 || got[0].Text != "w" {
		t.Fatalf("recentTicker(2) = %v", got)
	}
	s.addTicker(protocol.TickerEvent{Text: "x"}, protocol.TickerEvent{Text: "y"})
	if got := s.recentTicker(2); got[0].Text != "y" || got[1].Text != "x" {
		t.Fatalf("batch: %v", got)
	}
}

// TestStateEncoderMatchesMarshalStatus: the service status and the
// privacy-filtered people encode as json.Marshal does, and changing them
// (with no repo or ticker change) is never answered from a stale piece.
func TestStateEncoderMatchesMarshalStatus(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	since := now.Add(-time.Minute)
	exp := now.Add(time.Hour)
	st := protocol.State{
		V: protocol.Version, GeneratedAt: now,
		People:  map[string]protocol.Person{"alex": {Name: "Alex"}},
		Repos:   []protocol.RepoView{{RepoGit: benchRepo("github.com/acme/svc", now), Nick: "Svc", Sessions: []protocol.Session{}}},
		OddJobs: []protocol.Session{},
		Events:  []protocol.TickerEvent{{At: now, Kind: "ok", Text: "x", Person: "alex"}},
	}
	var e stateEncoder
	checkSame(t, &e, st, "no status")
	for _, s := range []struct {
		name string
		mod  func(st *protocol.State)
	}{
		{"health ok", func(st *protocol.State) {
			st.Health = &protocol.Health{Status: protocol.HealthOK, Components: []protocol.HealthComponent{{ID: "github", Name: "GitHub sync", Status: protocol.HealthOK}}}
		}},
		{"health degraded", func(st *protocol.State) {
			st.Health = &protocol.Health{Status: protocol.HealthDegraded, Components: []protocol.HealthComponent{{ID: "github", Name: "GitHub sync", Status: protocol.HealthDegraded, Since: &since, Message: "GitHub rate limit reached <&>"}}}
		}},
		{"notice", func(st *protocol.State) {
			st.Notices = []protocol.Notice{{ID: "a", Severity: protocol.NoticeOutage, Text: "Outage <b>", Start: now, Expires: &exp}}
		}},
		{"two notices", func(st *protocol.State) {
			st.Notices = append(st.Notices, protocol.Notice{ID: "b", Severity: protocol.NoticeInfo, Text: "Hi", Link: "https://example.com/?a=1&b=2", Start: now})
		}},
		{"empty notices", func(st *protocol.State) { st.Notices = []protocol.Notice{} }},
		{"no health", func(st *protocol.State) { st.Health = nil }},
		{"view", func(st *protocol.State) { st.View = "platform" }},
		{"anonymous person", func(st *protocol.State) {
			st.People = map[string]protocol.Person{protocol.AnonPerson: {Name: "a worker", Color: "#9aa3b8", Anon: true}}
			st.Events = []protocol.TickerEvent{{At: now, Kind: "ok", Text: "A worker's session x"}}
		}},
		{"private branch", func(st *protocol.State) {
			r := st.Repos[0]
			r.Branches = append([]protocol.Branch{}, r.Branches...)
			r.Branches[1].Name = "private branch 1a2b"
			st.Repos = []protocol.RepoView{r}
		}},
	} {
		s.mod(&st)
		checkSame(t, &e, st, s.name)
	}
}

// statusSource is a benchSource whose health can be changed.
type statusSource struct {
	*benchSource
	mu sync.Mutex
	cs []protocol.HealthComponent
}

func (s *statusSource) Health() []protocol.HealthComponent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]protocol.HealthComponent(nil), s.cs...)
}

// TestStateJSONInvalidation: through the server, a change of privacy
// settings, health or notices alone (repos, sessions and ticker as they
// were) shows in the next state, and the cached repo and ticker pieces
// never carry what the privacy settings now hide.
func TestStateJSONInvalidation(t *testing.T) {
	base, _ := benchServer(t)
	store := base.store.(*testStore)
	src := &statusSource{benchSource: base.source.(*benchSource)}
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	srv, err := New(Options{Store: store, Source: src, Now: func() time.Time { return now }, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	srv.settingsChanged()
	srv.addTicker(protocol.TickerEvent{At: now, Kind: "ci", Repo: "github.com/acme/service-2", Text: "CI failed on feature/branch-3 in service-2"},
		protocol.TickerEvent{At: now, Kind: "ok", Person: "person1", Text: "Person 1's session finished in service-0"})
	for i := range 3 {
		srv.engine.ApplyFrom(fmt.Sprintf("person%d", i), "", []protocol.Event{{Session: fmt.Sprintf("%064x", i+1), Kind: protocol.KindTool,
			OS: "linux", At: now, Repo: fmt.Sprintf("github.com/acme/service-%d", i), Branch: fmt.Sprintf("feature/branch-%d", i+2)}}, now)
	}
	state := func(what string) string {
		t.Helper()
		got, err := srv.stateJSON("")
		if err != nil {
			t.Fatal(err)
		}
		want, _ := json.Marshal(srv.buildState())
		if !bytes.Equal(got, want) {
			t.Fatalf("%s: encoder output differs from json.Marshal\n got: %s\nwant: %s", what, got, want)
		}
		return string(got)
	}
	has := func(what, body string, yes bool, subs ...string) {
		t.Helper()
		for _, sub := range subs {
			if strings.Contains(body, sub) != yes {
				t.Errorf("%s: contains %q = %v, want %v", what, sub, !yes, yes)
			}
		}
	}
	setPrivacy := func(p Privacy) {
		t.Helper()
		if err := store.SetPrivacy(tctx, p); err != nil {
			t.Fatal(err)
		}
		srv.settingsChanged()
	}

	body := state("start")
	has("start", body, true, "feature/branch-3", "service-2", `"Person 1"`)
	has("start", body, false, `"notices"`, "degraded")
	has("start", body, true, `"health":{"status":"ok"`)

	setPrivacy(Privacy{HiddenBranches: []string{"feature/branch-3"}})
	body = state("hidden branch")
	has("hidden branch", body, false, "feature/branch-3")
	has("hidden branch", body, true, "private branch ", "feature/branch-2")

	setPrivacy(Privacy{HiddenRepos: []string{"github.com/acme/service-2"}})
	body = state("hidden repo")
	has("hidden repo", body, false, "service-2", "Service 2")
	has("hidden repo", body, true, "feature/branch-3") // visible again: the pattern is gone

	setPrivacy(Privacy{DefaultMode: ModeAnonymous})
	body = state("anonymous")
	has("anonymous", body, false, "Person 0", "Person 1", "person1")
	has("anonymous", body, true, "service-2", `"anon":true`)

	setPrivacy(Privacy{})
	body = state("privacy off")
	has("privacy off", body, true, `"Person 1"`, "service-2", "feature/branch-3")

	since := now.Add(-time.Minute)
	src.mu.Lock()
	src.cs = []protocol.HealthComponent{{ID: "github", Name: "GitHub sync", Status: protocol.HealthDegraded, Since: &since, Message: "GitHub rate limit reached"}}
	src.mu.Unlock()
	body = state("degraded")
	has("degraded", body, true, `"health":{"status":"degraded"`, "GitHub rate limit reached")
	src.mu.Lock()
	src.cs = []protocol.HealthComponent{{ID: "github", Name: "GitHub sync", Status: protocol.HealthOK}}
	src.mu.Unlock()
	body = state("healthy")
	has("healthy", body, false, "GitHub rate limit reached")
	has("healthy", body, true, `"health":{"status":"ok"`)

	if err := srv.SetNotices([]protocol.Notice{{ID: "m", Severity: protocol.NoticeWarning, Text: "Maintenance at 5pm"}}); err != nil {
		t.Fatal(err)
	}
	body = state("notice")
	has("notice", body, true, `"notices":[`, "Maintenance at 5pm")
	srv.SetNotices(nil)
	body = state("notice gone")
	has("notice gone", body, false, `"notices"`, "Maintenance")
}
