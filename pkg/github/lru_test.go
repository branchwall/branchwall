package github

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestLRUEvictsLeastRecentlyUsed(t *testing.T) {
	l := newLRU[string, int](3)
	l.Add("a", 1)
	l.Add("b", 2)
	l.Add("c", 3)
	if v, ok := l.Get("a"); !ok || v != 1 { // a is now the newest
		t.Fatalf("a = %v %v", v, ok)
	}
	l.Add("d", 4) // evicts b, the least recently used
	if _, ok := l.Get("b"); ok {
		t.Error("b survived")
	}
	// In a fixed order: each Get changes the recency order the rest of the
	// test relies on (a range over a map would visit them in random order).
	for _, kv := range []struct {
		k    string
		want int
	}{{"a", 1}, {"c", 3}, {"d", 4}} {
		if v, ok := l.Get(kv.k); !ok || v != kv.want {
			t.Errorf("%s = %v %v", kv.k, v, ok)
		}
	}
	l.Add("c", 30) // an update: no eviction, c is newest
	if l.Len() != 3 {
		t.Fatalf("len %d", l.Len())
	}
	l.Add("e", 5) // order now (oldest first) a, d, c: evicts a
	if _, ok := l.Get("a"); ok {
		t.Error("a survived")
	}
	if v, _ := l.Get("c"); v != 30 {
		t.Errorf("c = %d", v)
	}
	one := newLRU[int, int](0) // at least 1
	one.Add(1, 1)
	one.Add(2, 2)
	if _, ok := one.Get(1); ok || one.Len() != 1 {
		t.Error("an lru of 1 kept 2 entries")
	}
}

// Filling the memo past its bound drops one entry per add, oldest unused
// first, never everything: commits still in use survive.
func TestMemoNoWholesaleDrop(t *testing.T) {
	const n = minMemoEntries
	m := newMemo(n)
	sha := func(i int) string { return fmt.Sprintf("%040x", i) }
	for i := range n {
		m.addCommits(commitInfo{SHA: sha(i)})
	}
	for i := n; i < 10*n; i++ {
		m.commit(sha(0)) // the trunk head, looked at every sync
		m.addCommits(commitInfo{SHA: sha(i)})
		if got := m.commits.Len(); got != n {
			t.Fatalf("after %d adds the memo holds %d commits", i+1, got)
		}
	}
	if _, ok := m.commit(sha(0)); !ok {
		t.Error("a commit in use was dropped")
	}
	if _, ok := m.commit(sha(10*n - 1)); !ok {
		t.Error("the newest commit is missing")
	}
	if _, ok := m.commit(sha(5 * n)); ok {
		t.Error("an old unused commit survived")
	}
	if m := newMemo(5); m.commits.max != minMemoEntries {
		t.Errorf("a memo of 5 holds %d", m.commits.max)
	}
	if m := newMemo(0); m.commits.max != maxMemoEntries || m.compares.max != maxMemoEntries || m.prCommits.max != maxMemoEntries/10 {
		t.Errorf("default bounds: %d %d %d", m.commits.max, m.compares.max, m.prCommits.max)
	}
}

// A memo that has lost everything costs requests, never correctness: after
// unrelated commits push the repo's out, a rebuild gives the same picture.
func TestEvictedMemoSameSnapshot(t *testing.T) {
	f := newFake(t)
	clk := &clock{t: testNow}
	s := newTestSourceWith(t, f, clk, func(c *Config) { c.MemoEntries = minMemoEntries })
	s.SetRepos([]string{"github.com/acme/widgets"})
	ctx := context.Background()
	if err := s.syncRepo(ctx, "github.com/acme/widgets"); err != nil {
		t.Fatal(err)
	}
	want, _ := s.Snapshot("github.com/acme/widgets")
	for i := range 2 * minMemoEntries {
		s.memo.addCommits(commitInfo{SHA: fmt.Sprintf("%040x", i)})
	}
	for i := range minMemoEntries {
		s.memo.compares.Add(fmt.Sprint(i), compareResult{})
		s.memo.prCommits.Add(fmt.Sprint(i), nil)
	}
	clk.Add(rebuildEvery + time.Minute) // rebuild even though GitHub answers 304
	before := f.totalHits()
	if err := s.syncRepo(ctx, "github.com/acme/widgets"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Snapshot("github.com/acme/widgets")
	if !got.Updated.After(want.Updated) {
		t.Fatal("the repo was not rebuilt")
	}
	got.Updated = want.Updated
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("snapshot after eviction differs:\n%+v\n%+v", got, want)
	}
	t.Logf("resync after eviction: %d requests", f.totalHits()-before)
}

func BenchmarkMemoCommitHit(b *testing.B) {
	m := newMemo(0)
	for i := range maxMemoEntries {
		m.addCommits(commitInfo{SHA: fmt.Sprintf("%040x", i)})
	}
	sha := fmt.Sprintf("%040x", 1234)
	b.ReportAllocs()
	for b.Loop() {
		m.commit(sha)
	}
}

func BenchmarkMemoAddFull(b *testing.B) {
	m := newMemo(0)
	shas := make([]string, 2*maxMemoEntries)
	for i := range shas {
		shas[i] = fmt.Sprintf("%040x", i)
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		m.addCommits(commitInfo{SHA: shas[i%len(shas)]})
		i++
	}
}
