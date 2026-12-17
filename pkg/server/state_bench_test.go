package server

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// benchSource serves fixed, GitHub-sized repo pictures: 60 trunk commits,
// 10 branches (6 with PRs) and 5 tags each, as in the load test.
type benchSource struct{ repos map[string]protocol.RepoGit }

func (s *benchSource) SetRepos([]string)           {}
func (s *benchSource) SetTrunks(map[string]string) {}
func (s *benchSource) Snapshot(id string) (protocol.RepoGit, bool) {
	g, ok := s.repos[id]
	if !ok {
		return g, false
	}
	// A deep copy, as github.Source returns.
	g.Commits = append([]protocol.Commit{}, g.Commits...)
	g.Tags = append([]protocol.Tag{}, g.Tags...)
	g.Branches = append([]protocol.Branch{}, g.Branches...)
	for i := range g.Branches {
		if p := g.Branches[i].PR; p != nil {
			c := *p
			g.Branches[i].PR = &c
		}
	}
	return g, true
}
func (s *benchSource) Subscribe(func(string, *protocol.TickerEvent)) func() { return func() {} }

func benchRepo(id string, base time.Time) protocol.RepoGit {
	g := protocol.RepoGit{ID: id, Name: repoName(id), Trunk: "main", TrunkCI: protocol.CIPass, Updated: base}
	for i := range 60 {
		c := protocol.Commit{SHA: fmt.Sprintf("%07x", i*7919), At: base.Add(time.Duration(i-60) * time.Hour)}
		if i%12 == 0 {
			c.Merge, c.Branch = protocol.MergeSquash, fmt.Sprintf("feature/merged-%d", i)
		}
		g.Commits = append(g.Commits, c)
	}
	for i := range 10 {
		b := protocol.Branch{Name: fmt.Sprintf("feature/branch-%d", i), Base: "main", ForkSHA: g.Commits[40+i].SHA,
			Ahead: i + 1, Behind: i, CI: protocol.CIPending, Pushed: true, LastAt: base.Add(-time.Duration(i) * time.Minute)}
		if i < 6 {
			b.PR = &protocol.PR{Number: 100 + i}
		}
		g.Branches = append(g.Branches, b)
	}
	for i := range 5 {
		c := g.Commits[10*i+5]
		g.Tags = append(g.Tags, protocol.Tag{Name: fmt.Sprintf("v1.%d.0", i), SHA: c.SHA, At: c.At})
	}
	return g
}

// benchServer is a workspace as in the load test: 3 repos, 3 people with
// a token each, 4 live sessions (3 in repos, 1 in a folder) and a full
// ticker.
func benchServer(b testing.TB) (*Server, func(i int)) {
	st := newTestStore()
	ctx := WithWorkspace(context.Background(), DefaultWorkspace)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	src := &benchSource{repos: map[string]protocol.RepoGit{}}
	var repos []RepoConfig
	for i := range 3 {
		id := fmt.Sprintf("github.com/acme/service-%d", i)
		src.repos[id] = benchRepo(id, now)
		repos = append(repos, RepoConfig{ID: id, Nick: fmt.Sprintf("Service %d", i)})
	}
	if err := st.SetRepos(ctx, repos); err != nil {
		b.Fatal(err)
	}
	var tokens []string
	for p := range 3 {
		id := fmt.Sprintf("person%d", p)
		if err := st.UpsertPerson(ctx, id, fmt.Sprintf("Person %d", p), "#4a90d9", now); err != nil {
			b.Fatal(err)
		}
		tid, _, err := st.CreateToken(ctx, id, "machine", now)
		if err != nil {
			b.Fatal(err)
		}
		tokens = append(tokens, tid)
	}
	srv, err := New(Options{Store: st, Source: src, Now: func() time.Time { return now }, Logger: quietLog()})
	if err != nil {
		b.Fatal(err)
	}
	srv.settingsChanged()
	for i := range tickerInState + 10 {
		srv.addTicker(protocol.TickerEvent{At: now.Add(time.Duration(i) * time.Second), Kind: "ci", Repo: repos[i%3].ID, Text: "CI started on service main"})
	}
	ev := func(s int, at time.Time) protocol.Event {
		e := protocol.Event{Session: fmt.Sprintf("%064x", s+1), Kind: protocol.KindTool, OS: protocol.OS("linux"), At: at}
		if s < 3 {
			e.Repo, e.Branch = repos[s].ID, fmt.Sprintf("feature/branch-%d", s)
		} else {
			e.Folder = "scratch"
		}
		return e
	}
	for s := range 4 {
		srv.engine.ApplyFrom(fmt.Sprintf("person%d", s%3), tokens[s%3], []protocol.Event{ev(s, now)}, now)
	}
	// touch moves one session's last event, as one agent post does.
	touch := func(i int) {
		at := now.Add(time.Duration(i+1) * time.Millisecond)
		srv.engine.ApplyFrom(fmt.Sprintf("person%d", i%3), tokens[i%3], []protocol.Event{ev(i%4, at)}, at)
	}
	return srv, touch
}

// BenchmarkStateJSON is one broadcast after one agent post: one session's
// last event moved, everything else is as it was.
func BenchmarkStateJSON(b *testing.B) {
	srv, touch := benchServer(b)
	b.ReportAllocs()
	n := 0
	var size int
	for b.Loop() {
		touch(n)
		n++
		out, err := srv.stateJSON("")
		if err != nil {
			b.Fatal(err)
		}
		size = len(out)
	}
	b.ReportMetric(float64(size), "bytes/state")
}

// BenchmarkAddTicker is one ticker event added to a full ticker.
func BenchmarkAddTicker(b *testing.B) {
	srv, _ := benchServer(b)
	srv.store = nil // the event alone, not the store's write
	ev := protocol.TickerEvent{Kind: "ci", Repo: "github.com/acme/service-0", Text: "CI started on service main"}
	for range srv.limits.TickerKeep {
		srv.addTicker(ev)
	}
	b.ReportAllocs()
	for b.Loop() {
		srv.addTicker(ev)
	}
}
