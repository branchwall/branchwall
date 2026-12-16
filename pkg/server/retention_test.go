package server

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

func TestParseRetention(t *testing.T) {
	good := map[string]time.Duration{
		"": 0, "0": 0, "off": 0, "Forever": 0, "0d": 0,
		"30d": 30 * 24 * time.Hour, "2w": 14 * 24 * time.Hour, " 36h ": 36 * time.Hour,
		"1h": time.Hour, "90m": 90 * time.Minute, "36600d": 36600 * 24 * time.Hour,
	}
	for in, want := range good {
		if got, err := ParseRetention(in); err != nil || got != want {
			t.Errorf("ParseRetention(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"d", "-1d", "30", "59m", "1s", "x", "30days", "36601d", "99999999999w", "1.5d"} {
		if got, err := ParseRetention(in); err == nil {
			t.Errorf("ParseRetention(%q) = %v, want an error", in, got)
		}
	}
	for d, want := range map[time.Duration]string{0: "0", 30 * 24 * time.Hour: "30d", 36 * time.Hour: "36h0m0s"} {
		if got := FormatRetention(d); got != want {
			t.Errorf("FormatRetention(%v) = %q, want %q", d, got, want)
		}
		if back, err := ParseRetention(FormatRetention(d)); err != nil || back != d {
			t.Errorf("round trip %v: %v %v", d, back, err)
		}
	}
}

func TestParseConfigRetention(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	if c, err := ParseConfig(nil, get, io.Discard); err != nil || c.Retention != 0 {
		t.Fatalf("default: %v %v", c.Retention, err)
	}
	env["BRANCHWALL_RETENTION"] = "30d"
	if c, err := ParseConfig(nil, get, io.Discard); err != nil || c.Retention != 30*24*time.Hour {
		t.Fatalf("env: %v %v", c.Retention, err)
	}
	if c, err := ParseConfig([]string{"--retention", "0"}, get, io.Discard); err != nil || c.Retention != 0 {
		t.Fatalf("flag wins: %v %v", c.Retention, err)
	}
	if _, err := ParseConfig([]string{"--retention", "10m"}, get, io.Discard); err == nil {
		t.Fatal("10m accepted")
	}
}

// waitFor polls cond for up to 5 seconds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// seedHistory fills st with old and recent history, relative to now.
func seedHistory(t *testing.T, st *testStore, now time.Time, oldLines int) (oldTok, newTok string) {
	t.Helper()
	day := 24 * time.Hour
	for i := range oldLines {
		st.AddTicker(tctx, protocol.TickerEvent{At: now.Add(-40*day + time.Duration(i)*time.Second), Kind: "info", Text: "old"})
	}
	st.AddTicker(tctx, protocol.TickerEvent{At: now.Add(-time.Hour), Kind: "info", Text: "recent"})
	st.UpsertPerson(tctx, "ada", "Ada", "#4fb3ff", now.Add(-60*day))
	st.UpsertPerson(tctx, "bo", "Bo", "#ff8a4f", now.Add(-60*day))
	oldTok, _, _ = st.CreateToken(tctx, "ada", "laptop", now.Add(-60*day))
	newTok, _, _ = st.CreateToken(tctx, "bo", "laptop", now.Add(-60*day))
	st.TouchAgent(tctx, oldTok, "ada", protocol.AgentInfo{Version: "v0.5.0"}, now.Add(-35*day))
	st.TouchAgent(tctx, newTok, "bo", protocol.AgentInfo{Version: "v0.5.0"}, now.Add(-day))
	return oldTok, newTok
}

func tickerTexts(evs []protocol.TickerEvent) []string {
	out := make([]string, len(evs))
	for i, ev := range evs {
		out[i] = ev.Text
	}
	return out
}

// With --retention, the server prunes at start, in batches: the ticker in
// memory at once, and the store's ticker, last-seen times and tokens' last
// use. Configuration stays.
func TestRetentionPrunesAtStart(t *testing.T) {
	now := time.Now().UTC()
	st := newTestStore()
	oldTok, newTok := seedHistory(t, st, now, 7)
	srv, err := New(Options{Config: Config{Retention: 30 * 24 * time.Hour}, Store: st, Static: testStatic,
		Now: func() time.Time { return now }, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	// Before Start: the TV already sees only the recent line.
	if got := tickerTexts(srv.recentTicker(100)); len(got) != 1 || got[0] != "recent" {
		t.Fatalf("ticker in memory before start = %v", got)
	}
	srv.pruneBatch, srv.prunePause = 3, time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.Start(ctx)
	// 7 old lines, 1 old last-seen time, 1 old token use: 9 records, in
	// batches of 3 (3, 3, 3, then 0).
	waitFor(t, "pruning", func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.pruneCalls >= 4
	})
	tk, _ := st.Ticker(tctx, 100)
	if got := tickerTexts(tk); len(got) != 1 || got[0] != "recent" {
		t.Fatalf("store ticker = %v", got)
	}
	if ag, _ := st.Agents(tctx); len(ag) != 1 || ag[0].Person != "bo" {
		t.Fatalf("agents = %+v", ag)
	}
	people, _ := st.People(tctx)
	if len(people) != 2 {
		t.Fatalf("people = %+v", people)
	}
	for _, p := range people {
		for _, tk := range p.Tokens {
			switch tk.ID {
			case oldTok:
				if tk.LastUsed != "" || tk.Agent != nil {
					t.Errorf("old token use kept: %+v", tk)
				}
			case newTok:
				if tk.LastUsed == "" || tk.Agent == nil {
					t.Errorf("recent token use pruned: %+v", tk)
				}
			}
		}
	}
	// A line from GitHub already past the limit is not kept at all.
	srv.onSourceChange("github.com/acme/app", &protocol.TickerEvent{At: now.Add(-31 * 24 * time.Hour), Kind: "merge", Text: "ancient"})
	if got := tickerTexts(srv.recentTicker(100)); len(got) != 1 {
		t.Fatalf("old source line kept: %v", got)
	}
	srv.Close(context.Background())
}

// Without a limit nothing is pruned, as before.
func TestRetentionOffKeepsEverything(t *testing.T) {
	now := time.Now().UTC()
	st := newTestStore()
	seedHistory(t, st, now, 5)
	srv, err := New(Options{Store: st, Static: testStatic, Now: func() time.Time { return now }, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	srv.prune(context.Background())
	if len(srv.recentTicker(100)) != 6 || st.pruneCalls != 0 {
		t.Fatalf("pruned without a limit: %d lines, %d calls", len(srv.recentTicker(100)), st.pruneCalls)
	}
	if ag, _ := st.Agents(tctx); len(ag) != 2 {
		t.Fatalf("agents = %+v", ag)
	}
}

// SetRetention works at runtime, per Server, and GET /admin/api/status
// reports the limit in force.
func TestSetRetentionAtRuntime(t *testing.T) {
	f := newFixture(t, nil)
	now := f.clk.Now()
	for i, d := range []time.Duration{50 * time.Hour, 2 * time.Hour, time.Minute} {
		f.srv.addTicker(protocol.TickerEvent{At: now.Add(-d), Kind: "info", Text: string(rune('a' + i))})
	}
	a := newAdmin(f)
	if code, _ := a.do("POST", "login", `{"password":"hunter2"}`, true); code != 204 {
		t.Fatalf("login: %d", code)
	}
	status := func() retentionInfo {
		t.Helper()
		code, body := a.do("GET", "status", "", false)
		var st struct{ Retention retentionInfo }
		if code != 200 || json.Unmarshal([]byte(body), &st) != nil {
			t.Fatalf("status: %d %s", code, body)
		}
		return st.Retention
	}
	if r := status(); r.Seconds != 0 || !r.Store {
		t.Fatalf("default retention = %+v", r)
	}
	if n := len(f.srv.recentTicker(100)); n != 3 {
		t.Fatalf("ticker before = %d", n)
	}

	f.srv.SetRetention(24 * time.Hour)
	waitFor(t, "the 50h line to go", func() bool { return len(f.srv.recentTicker(100)) == 2 })
	if r := status(); r.Seconds != 86400 || !r.Store || f.srv.Retention() != 24*time.Hour {
		t.Fatalf("retention = %+v", r)
	}
	f.srv.SetRetention(time.Minute) // raised to MinRetention
	if f.srv.Retention() != MinRetention {
		t.Fatalf("retention = %v, want %v", f.srv.Retention(), MinRetention)
	}
	waitFor(t, "the 2h line to go", func() bool { return len(f.srv.recentTicker(100)) == 1 })
	f.store.mu.Lock()
	n := len(f.store.ticker)
	f.store.mu.Unlock()
	if n != 1 {
		t.Fatalf("store ticker = %d lines, want 1", n)
	}
	f.srv.SetRetention(0)
	if r := status(); r.Seconds != 0 {
		t.Fatalf("retention after 0 = %+v", r)
	}
}

// noRetentionStore hides the test store's PruneBefore.
type noRetentionStore struct{ Store }

// A store without RetentionStore: memory is still pruned and status says
// the store is not.
func TestRetentionWithoutStoreSupport(t *testing.T) {
	now := time.Now().UTC()
	st := newTestStore()
	seedHistory(t, st, now, 2)
	srv, err := New(Options{Config: Config{Retention: 7 * 24 * time.Hour}, Store: noRetentionStore{st}, Static: testStatic,
		Now: func() time.Time { return now }, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	srv.prune(context.Background())
	if got := tickerTexts(srv.recentTicker(100)); len(got) != 1 {
		t.Fatalf("memory ticker = %v", got)
	}
	if r := srv.retentionInfo(); r.Store || r.Seconds != 7*86400 {
		t.Fatalf("retention info = %+v", r)
	}
	if len(st.ticker) != 3 || st.pruneCalls != 0 {
		t.Fatalf("store touched: %d lines, %d calls", len(st.ticker), st.pruneCalls)
	}
}
