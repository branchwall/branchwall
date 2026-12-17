package github

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

func TestRepoKey(t *testing.T) {
	for in, want := range map[string]string{
		"/repos/Acme/Widgets":                             "acme/widgets",
		"/repos/acme/widgets/commits?sha=main&per_page=5": "acme/widgets",
		"/repos/acme/widgets?x=1":                         "acme/widgets",
		"/repos/acme":                                     "",
		"/app/installations/1/access_tokens":              "",
	} {
		if got := repoKey(in); got != want {
			t.Errorf("repoKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestETagCacheLRUPerRepo: each repo is bounded on its own, least recently
// used first, and one repo filling up never touches another.
func TestETagCacheLRUPerRepo(t *testing.T) {
	c := newETagCache(3)
	for i := range 3 {
		c.put("a/a", fmt.Sprint("u", i), etagEntry{etag: fmt.Sprint(i)})
	}
	c.put("b/b", "x", etagEntry{etag: "x"})
	c.get("a/a", "u0") // u0 is now the most recent; u1 the least
	c.put("a/a", "u3", etagEntry{etag: "3"})
	if _, ok := c.get("a/a", "u1"); ok {
		t.Error("least recently used entry kept")
	}
	for _, u := range []string{"u0", "u2", "u3"} {
		if _, ok := c.get("a/a", u); !ok {
			t.Errorf("%s evicted", u)
		}
	}
	if c.len("a/a") != 3 {
		t.Errorf("repo a has %d entries, want 3", c.len("a/a"))
	}
	if _, ok := c.get("b/b", "x"); !ok {
		t.Error("another repo's entry was dropped")
	}
	// Replacing an entry keeps the count.
	c.put("a/a", "u3", etagEntry{etag: "3b"})
	if e, _ := c.get("a/a", "u3"); e.etag != "3b" || c.len("a/a") != 3 {
		t.Errorf("replace: etag %q, %d entries", e.etag, c.len("a/a"))
	}
	c.forget("a/a")
	if c.len("a/a") != 0 || c.len("b/b") != 1 {
		t.Error("forget dropped the wrong repo")
	}
}

// TestETagCacheKeepsDecodedValues: a 200 is decoded once and only the
// value is kept; a 304 returns that value without decoding; a changed
// answer is decoded again.
func TestETagCacheKeepsDecodedValues(t *testing.T) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	ctx := context.Background()
	decodes := 0
	dec := func(b []byte) (any, error) {
		decodes++
		var v ghRepo
		err := json.Unmarshal(b, &v)
		return v, err
	}
	get := func() ghRepo {
		t.Helper()
		v, _, err := s.c.fetch(ctx, 4242, "/repos/acme/widgets", true, nil, dec)
		if err != nil {
			t.Fatal(err)
		}
		return v.(ghRepo)
	}
	if v := get(); v.DefaultBranch != "main" || decodes != 1 {
		t.Fatalf("first GET: %+v, %d decodes", v, decodes)
	}
	if v := get(); v.DefaultBranch != "main" || decodes != 1 || f.notMod != 1 {
		t.Fatalf("304: %+v, %d decodes, %d 304s", v, decodes, f.notMod)
	}
	e, ok := s.c.etags.get("acme/widgets", f.srv.URL+"/repos/acme/widgets")
	if !ok {
		t.Fatal("no cache entry")
	}
	if _, isBytes := e.val.([]byte); isBytes || e.etag == "" {
		t.Fatalf("cache entry keeps %T, etag %q", e.val, e.etag)
	}
	// The repo changes: a 200 with a new ETag, decoded again.
	f.setRoute("GET /repos/acme/widgets", "widgets/repo_develop.json")
	if v := get(); v.DefaultBranch != "develop" || decodes != 2 {
		t.Fatalf("changed: %+v, %d decodes", v, decodes)
	}
	if v := get(); v.DefaultBranch != "develop" || decodes != 2 || f.notMod != 2 {
		t.Fatalf("304 after change: %+v, %d decodes, %d 304s", v, decodes, f.notMod)
	}
}

// TestETagCacheBoundedAfterManySyncs: syncs that see new head SHAs every
// time grow the cache only up to the per-repo bound, and the newest entries
// survive (no global wipe).
func TestETagCacheBoundedAfterManySyncs(t *testing.T) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	ctx := context.Background()
	for i := range etagPerRepo + 50 {
		p := fmt.Sprintf("/repos/acme/widgets/commits/%040d/status?per_page=100", i)
		f.setRoute("GET "+p[:len(p)-len("?per_page=100")], "widgets/status_empty_c000007.json")
		if _, err := getCached[ghStatus](ctx, s.c, 4242, p, nil); err != nil {
			t.Fatal(err)
		}
	}
	if n := s.c.etags.len("acme/widgets"); n != etagPerRepo {
		t.Fatalf("%d entries, want the bound %d", n, etagPerRepo)
	}
	last := fmt.Sprintf("%s/repos/acme/widgets/commits/%040d/status?per_page=100", f.srv.URL, etagPerRepo+49)
	if _, ok := s.c.etags.get("acme/widgets", last); !ok {
		t.Fatal("newest entry evicted")
	}
}

// hitsCopy is a snapshot of the fake's per-route request counts.
func (f *fakeGitHub) hitsCopy() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]int, len(f.hits))
	for k, v := range f.hits {
		out[k] = v
	}
	return out
}

func (s *Source) rebuildCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rebuilds
}

const widgets = "github.com/acme/widgets"

func syncedWidgets(t *testing.T) (*fakeGitHub, *Source, *clock, *recorder) {
	t.Helper()
	f := newFake(t)
	clk := &clock{t: testNow}
	s := newTestSource(t, f, clk)
	s.SetRepos([]string{widgets})
	if err := s.syncRepo(context.Background(), widgets); err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	s.Subscribe(rec.fn)
	return f, s, clk, rec
}

// TestUnchangedResyncSkipsRebuild: when every answer is a 304 the repo is
// not rebuilt, subscribers hear nothing, only the cached URLs are asked
// for (each once), and Updated still moves.
func TestUnchangedResyncSkipsRebuild(t *testing.T) {
	f, s, clk, rec := syncedWidgets(t)
	first, _ := s.Snapshot(widgets)
	s.mu.Lock()
	urls := len(s.repos[widgets].urls)
	s.mu.Unlock()
	if urls < 10 || s.rebuildCount() != 1 {
		t.Fatalf("after the first sync: %d cached URLs, %d rebuilds", urls, s.rebuildCount())
	}
	clk.Add(time.Minute)
	before, notMod := f.totalHits(), f.notMod
	if err := s.syncRepo(context.Background(), widgets); err != nil {
		t.Fatal(err)
	}
	if s.rebuildCount() != 1 {
		t.Error("unchanged repo was rebuilt")
	}
	if got := f.totalHits() - before; got != urls || f.notMod-notMod != urls {
		t.Errorf("resync made %d requests (%d of them 304), want %d, all 304", got, f.notMod-notMod, urls)
	}
	if n, _ := rec.snapshot(); n != 0 {
		t.Errorf("subscribers told %d times", n)
	}
	again, _ := s.Snapshot(widgets)
	if !again.Updated.Equal(testNow.Add(time.Minute)) || !sameRepoGit(first, again) {
		t.Errorf("snapshot after skip: updated %v, same %v", again.Updated, sameRepoGit(first, again))
	}
}

// TestChangedResyncRebuildsOnce: a changed answer (CI on a branch head)
// rebuilds the repo, and no URL is requested twice in that sync: the ones
// revalidated before the change are reused.
func TestChangedResyncRebuildsOnce(t *testing.T) {
	f, s, _, rec := syncedWidgets(t)
	f.setRoute("GET /repos/acme/widgets/commits/"+sha40("e000001")+"/check-runs", "widgets/checks_e000001_failed.json")
	before := f.hitsCopy()
	if err := s.syncRepo(context.Background(), widgets); err != nil {
		t.Fatal(err)
	}
	if s.rebuildCount() != 2 {
		t.Fatalf("%d rebuilds, want 2", s.rebuildCount())
	}
	for k, n := range f.hitsCopy() {
		if d := n - before[k]; d > 1 {
			t.Errorf("%s requested %d times in one sync", k, d)
		}
	}
	got, _ := s.Snapshot(widgets)
	var ci protocol.CI
	for _, b := range got.Branches {
		if b.Name == "feature/dev-thing" {
			ci = b.CI
		}
	}
	if ci != protocol.CIFail {
		t.Errorf("devthing CI = %q, want fail", ci)
	}
	if n, _ := rec.snapshot(); n == 0 {
		t.Error("subscribers not told of the change")
	}
	// And the next resync is unchanged again.
	if err := s.syncRepo(context.Background(), widgets); err != nil {
		t.Fatal(err)
	}
	if s.rebuildCount() != 2 {
		t.Error("rebuilt again with nothing new")
	}
}

// TestResyncRebuildsAfterRebuildEveryAndTrunkChange: the clock-dependent
// parts and a new trunk override force a rebuild even when GitHub has
// nothing new.
func TestResyncRebuildsAfterRebuildEveryAndTrunkChange(t *testing.T) {
	_, s, clk, _ := syncedWidgets(t)
	ctx := context.Background()
	clk.Add(rebuildEvery)
	if err := s.syncRepo(ctx, widgets); err != nil {
		t.Fatal(err)
	}
	if s.rebuildCount() != 2 {
		t.Errorf("not rebuilt after rebuildEvery: %d", s.rebuildCount())
	}
	// An override naming the default branch: same answers, but a rebuild.
	s.SetTrunks(map[string]string{widgets: "main"})
	if err := s.syncRepo(ctx, widgets); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.Snapshot(widgets); s.rebuildCount() != 3 || g.Trunk != "main" {
		t.Errorf("trunk override: %d rebuilds, trunk %q", s.rebuildCount(), g.Trunk)
	}
}

// TestSameRepoGitCoversFields guards sameRepoGit: if protocol adds a field
// to these types, compare it there and update the counts here.
func TestSameRepoGitCoversFields(t *testing.T) {
	for typ, n := range map[reflect.Type]int{
		reflect.TypeFor[protocol.RepoGit]():   11,
		reflect.TypeFor[protocol.Branch]():    10,
		reflect.TypeFor[protocol.Commit]():    4,
		reflect.TypeFor[protocol.Tag]():       5,
		reflect.TypeFor[protocol.Develop]():   3,
		reflect.TypeFor[protocol.Release]():   2,
		reflect.TypeFor[protocol.PR]():        10, // protocol.SamePR
		reflect.TypeFor[protocol.Milestone](): 6,
		reflect.TypeFor[protocol.Merged]():    3,
	} {
		if typ.NumField() != n {
			t.Errorf("%s has %d fields, sameRepoGit knows %d", typ, typ.NumField(), n)
		}
	}
	base := expectedWidgets()
	if !sameRepoGit(base, copyRepoGit(base)) {
		t.Fatal("a copy differs")
	}
	muts := map[string]func(g *protocol.RepoGit){
		"trunk ci":     func(g *protocol.RepoGit) { g.TrunkCI = protocol.CIFail },
		"develop":      func(g *protocol.RepoGit) { g.Develop.Ahead++ },
		"no develop":   func(g *protocol.RepoGit) { g.Develop = nil },
		"commit merge": func(g *protocol.RepoGit) { g.Commits[0].Merge = protocol.MergeSquash },
		"tag":          func(g *protocol.RepoGit) { g.Tags = g.Tags[:0] },
		"branch ci":    func(g *protocol.RepoGit) { g.Branches[1].CI = protocol.CIFail },
		"pr draft": func(g *protocol.RepoGit) {
			for i := range g.Branches {
				if g.Branches[i].PR != nil {
					g.Branches[i].PR.Draft = !g.Branches[i].PR.Draft
					return
				}
			}
			t.Fatal("no PR in fixture")
		},
		"merged sha":    func(g *protocol.RepoGit) { g.Branches[0].Merged.SHA = "fffffff" },
		"release":       func(g *protocol.RepoGit) { g.Release = &protocol.Release{Tag: "v9"} },
		"tag release":   func(g *protocol.RepoGit) { g.Tags[0].Prerelease = true },
		"milestone":     func(g *protocol.RepoGit) { g.Milestones[0].Closed++ },
		"no milestones": func(g *protocol.RepoGit) { g.Milestones = nil },
		"pr label": func(g *protocol.RepoGit) {
			for i := range g.Branches {
				if p := g.Branches[i].PR; p != nil && len(p.Labels) > 0 {
					p.Labels[0].Color = "#000000"
					return
				}
			}
			t.Fatal("no labelled PR in fixture")
		},
		"pr review": func(g *protocol.RepoGit) {
			for i := range g.Branches {
				if p := g.Branches[i].PR; p != nil && p.Review != "" {
					p.Review = protocol.ReviewChanges
					return
				}
			}
			t.Fatal("no reviewed PR in fixture")
		},
	}
	for name, m := range muts {
		g := copyRepoGit(base)
		m(&g)
		if sameRepoGit(base, g) {
			t.Errorf("%s: change not seen", name)
		}
	}
	g := copyRepoGit(base)
	g.Updated = g.Updated.Add(time.Hour)
	if !sameRepoGit(base, g) {
		t.Error("Updated alone counts as a change")
	}
}
