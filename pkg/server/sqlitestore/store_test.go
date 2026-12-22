package sqlitestore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
	"github.com/branchwall/branchwall/pkg/server"
)

var tctx = server.WithWorkspace(context.Background(), server.DefaultWorkspace)

// hashJoinCode stands in for the server's hash: the store only sees bytes.
func hashJoinCode(code string) []byte {
	h := sha256.Sum256([]byte(code))
	return h[:]
}

// A database written by the 72aaa0e server (schema v2) upgrades in place:
// people, tokens and repos survive, and the new columns and join codes work.
func TestStoreUpgradeFromV2(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "branchwall.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[:2] {
		if _, err := db.Exec(m); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, q := range []string{
		`PRAGMA user_version = 2`,
		`INSERT INTO people(id, name, color, created, worker) VALUES('alex', 'Alex', '#4fb3ff', '` + server.FormatTime(now) + `', 'peg')`,
		`INSERT INTO repos(id, nick, trunk, ord) VALUES('github.com/a/b', 'b', 'main', 0)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	const tok = "bw_old-token"
	if _, err := db.Exec(`INSERT INTO tokens(id, person, label, hash, created) VALUES('t_1', 'alex', 'laptop', ?, ?)`, hashToken(tok), server.FormatTime(now)); err != nil {
		t.Fatal(err)
	}
	db.Close()

	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var v int
	st.db.QueryRow(`PRAGMA user_version`).Scan(&v)
	if v != len(migrations) {
		t.Fatalf("user_version %d, want %d", v, len(migrations))
	}
	ctx := context.Background()
	if id, person, ok, err := st.TokenOwner(ctx, tok); !ok || err != nil || id != "t_1" || person != "alex" {
		t.Fatalf("old token: %v %v %v %v", id, person, ok, err)
	}
	people, _ := st.People(ctx)
	if len(people) != 1 || people[0].Worker != "peg" || len(people[0].Tokens) != 1 || people[0].Tokens[0].Name != "" || people[0].Tokens[0].Agent != nil {
		t.Fatalf("people: %+v", people)
	}
	repos, _ := st.Repos(ctx)
	if len(repos) != 1 || repos[0].MaxBranches != 0 {
		t.Fatalf("repos: %+v", repos)
	}
	if err := st.CreateJoinCode(ctx, "t_1", hashJoinCode("BWJ-AAAA-BBBB-CCCC"), now.Add(time.Minute), now); err != nil {
		t.Fatal(err)
	}
	if _, _, _, newTok, ok, err := st.RedeemJoinCode(ctx, hashJoinCode("BWJ-AAAA-BBBB-CCCC"), now); !ok || err != nil || newTok == tok {
		t.Fatalf("redeem after upgrade: %v %v", ok, err)
	}
}

// Many machines racing to redeem one code: exactly one gets a token.
func TestRedeemJoinCodeOnceUnderConcurrency(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	now := time.Now()
	st.UpsertPerson(ctx, "alex", "Alex", "#4fb3ff", now)
	id, _, err := st.CreateToken(ctx, "alex", "laptop", now)
	if err != nil {
		t.Fatal(err)
	}
	h := hashJoinCode("BWJ-AAAA-BBBB-CCCC")
	if err := st.CreateJoinCode(ctx, id, h, now.Add(time.Minute), now); err != nil {
		t.Fatal(err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, _, _, ok, err := st.RedeemJoinCode(ctx, h, now)
			if err != nil {
				t.Error(err)
			}
			if ok {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("%d redeems succeeded, want 1", wins.Load())
	}
}

func TestTokenCommand(t *testing.T) {
	dir := t.TempDir()
	env := func(k string) string {
		if k == "BRANCHWALL_DATA" {
			return dir
		}
		return ""
	}
	var out, errb strings.Builder
	if err := TokenCommand([]string{"--person", "alex"}, env, &out, &errb); err == nil {
		t.Fatal("new person without --name should fail")
	}
	if err := TokenCommand([]string{"--person", "alex", "--name", "Alex", "--color", "#4FB3FF", "--label", "laptop"}, env, &out, &errb); err != nil {
		t.Fatal(err)
	}
	tok := strings.TrimSpace(out.String())
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_, person, ok, _ := st.TokenOwner(tctx, tok)
	if !ok || person != "alex" {
		t.Fatalf("token %q not stored for alex", tok)
	}
	people, _ := st.People(tctx)
	if len(people) != 1 || people[0].Color != "#4fb3ff" || people[0].Tokens[0].Label != "laptop" {
		t.Fatalf("people: %+v", people)
	}
}

func TestStoreTickerKeepsLast200(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for i := 0; i < 250; i++ {
		st.AddTicker(tctx, protocol.TickerEvent{At: time.Now(), Kind: "info", Text: fmt.Sprint(i)})
	}
	tk, _ := st.Ticker(tctx, 1000)
	if len(tk) != 200 || tk[0].Text != "249" || tk[199].Text != "50" {
		t.Fatalf("ticker: len %d first %q last %q", len(tk), tk[0].Text, tk[len(tk)-1].Text)
	}
}

func TestReposDisabledRoundTrip(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	in := []server.RepoConfig{{ID: "github.com/acme/a"}, {ID: "github.com/acme/b", Nick: "B", MaxBranches: 4, Disabled: true}}
	if err := st.SetRepos(ctx, in); err != nil {
		t.Fatal(err)
	}
	out, err := st.Repos(ctx)
	if err != nil || len(out) != 2 || out[0] != in[0] || out[1] != in[1] {
		t.Fatalf("repos = %+v, %v", out, err)
	}
}

func TestStorePrivacy(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p, err := st.Privacy(tctx)
	if err != nil || p.DefaultMode != "" || len(p.HiddenRepos) != 0 || len(p.HiddenBranches) != 0 || len(p.People) != 0 || p.People == nil {
		t.Fatalf("empty: %+v %v", p, err)
	}
	now := time.Now()
	st.UpsertPerson(tctx, "ivy", "Ivy", "#ffffff", now)
	st.UpsertPerson(tctx, "kit", "Kit", "#ffffff", now)
	want := server.Privacy{
		DefaultMode:    server.ModeInitials,
		HiddenRepos:    []string{"github.com/a/secret"},
		HiddenBranches: []string{"security/*"},
		CollectOff:     []string{"os", "worker"},
		People: map[string]server.PersonPrivacy{
			"ivy":    {Mode: server.ModeAlias, Alias: "Comet"},
			"kit":    {Hidden: true},
			"nobody": {Hidden: true}, // no such person: skipped
		},
	}
	if err := st.SetPrivacy(tctx, want); err != nil {
		t.Fatal(err)
	}
	got, _ := st.Privacy(tctx)
	if strings.Join(got.CollectOff, ",") != "os,worker" {
		t.Fatalf("collect_off: %v", got.CollectOff)
	}
	if got.DefaultMode != server.ModeInitials || got.HiddenRepos[0] != "github.com/a/secret" || got.HiddenBranches[0] != "security/*" ||
		got.People["ivy"] != want.People["ivy"] || !got.People["kit"].Hidden || len(got.People) != 2 {
		t.Fatalf("round trip: %+v", got)
	}
	// Deleting a person deletes their setting.
	st.DeletePerson(tctx, "kit")
	if got, _ := st.Privacy(tctx); len(got.People) != 1 {
		t.Fatalf("after delete: %+v", got.People)
	}
	// Ticker lines keep their person.
	st.AddTicker(tctx, protocol.TickerEvent{At: now, Kind: "warn", Text: "Ivy's session needs approval in x", Person: "ivy"})
	if tk, _ := st.Ticker(tctx, 1); len(tk) != 1 || tk[0].Person != "ivy" {
		t.Fatalf("ticker person: %+v", tk)
	}
	var _ server.PrivacyStore = st
}

func TestAgentUpdatePolicyAndBuild(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := server.StoreAs[server.AgentUpdateStore](st); !ok {
		t.Fatal("not an AgentUpdateStore")
	}
	if p, err := st.AgentUpdatePolicy(tctx); err != nil || p != (protocol.AgentUpdatePolicy{}) {
		t.Fatalf("default policy %+v %v", p, err)
	}
	want := protocol.AgentUpdatePolicy{Mode: "notify", Pin: "v0.4.0"}
	if err := st.SetAgentUpdatePolicy(tctx, want); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	st.UpsertPerson(tctx, "alex", "Alex", "#4fb3ff", now)
	id, _, _ := st.CreateToken(tctx, "alex", "laptop", now)
	a := protocol.AgentInfo{Version: "v0.5.0", OS: "linux", Arch: "amd64", Source: "official", Commit: "0123456789ab"}
	if err := st.TouchAgent(tctx, id, "alex", a, now); err != nil {
		t.Fatal(err)
	}
	st.Close()

	st, err = Open(dir) // both survive a restart
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if p, _ := st.AgentUpdatePolicy(tctx); p != want {
		t.Fatalf("policy %+v", p)
	}
	people, _ := st.People(tctx)
	if got := people[0].Tokens[0].Agent; got == nil || *got != a {
		t.Fatalf("agent %+v", got)
	}
}

// A database written by a server with privacy controls but no agent updates
// (schema v7) upgrades in place: migration 8 adds the agent build columns and
// the privacy settings, ticker people and tokens survive.
func TestStoreUpgradeFromV7Privacy(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "branchwall.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[:7] {
		if _, err := db.Exec(m); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 11, 2, 3, 4, 5, 0, time.UTC)
	for _, q := range []string{
		`PRAGMA user_version = 7`,
		`INSERT INTO people(id, name, color, created) VALUES('ivy', 'Ivy', '#ffffff', '` + server.FormatTime(now) + `')`,
		`INSERT INTO person_privacy(person, mode, alias, hidden) VALUES('ivy', 'alias', 'Comet', 1)`,
		`INSERT INTO meta(key, value) VALUES('privacy', '{"default_mode":"initials","hidden_repos":["github.com/a/secret"]}')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	const tok = "bw_v7-token"
	if _, err := db.Exec(`INSERT INTO tokens(id, person, label, hash, created) VALUES('t_7', 'ivy', 'laptop', ?, ?)`, hashToken(tok), server.FormatTime(now)); err != nil {
		t.Fatal(err)
	}
	db.Close()

	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var v int
	st.db.QueryRow(`PRAGMA user_version`).Scan(&v)
	if v != 8 || len(migrations) != 8 {
		t.Fatalf("user_version %d (migrations %d), want 8", v, len(migrations))
	}
	p, err := st.Privacy(tctx)
	if err != nil || p.DefaultMode != server.ModeInitials || len(p.HiddenRepos) != 1 ||
		p.People["ivy"] != (server.PersonPrivacy{Mode: server.ModeAlias, Alias: "Comet", Hidden: true}) {
		t.Fatalf("privacy after upgrade: %+v %v", p, err)
	}
	if id, person, ok, err := st.TokenOwner(tctx, tok); !ok || err != nil || id != "t_7" || person != "ivy" {
		t.Fatalf("v7 token: %v %v %v %v", id, person, ok, err)
	}
	a := protocol.AgentInfo{Version: "v0.5.0", OS: "linux", Arch: "amd64", Source: "official", Commit: "0123456789ab"}
	if err := st.TouchAgent(tctx, "t_7", "ivy", a, now); err != nil {
		t.Fatal(err)
	}
	people, _ := st.People(tctx)
	if len(people) != 1 || len(people[0].Tokens) != 1 || people[0].Tokens[0].Agent == nil || *people[0].Tokens[0].Agent != a {
		t.Fatalf("agent build after upgrade: %+v", people)
	}
	st.AddTicker(tctx, protocol.TickerEvent{At: now, Kind: "warn", Text: "x", Person: "ivy"})
	if tk, _ := st.Ticker(tctx, 1); len(tk) != 1 || tk[0].Person != "ivy" {
		t.Fatalf("ticker person: %+v", tk)
	}
}

func TestNoticesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if ns, err := s.Notices(tctx); err != nil || ns == nil || len(ns) != 0 {
		t.Fatalf("empty: %v %v", ns, err)
	}
	exp := time.Date(2026, 12, 11, 17, 0, 0, 0, time.UTC)
	want := []protocol.Notice{
		{ID: "admin-a", Severity: protocol.NoticeWarning, Text: "Maintenance at 5pm", Start: exp.Add(-time.Hour), Expires: &exp},
		{ID: "admin-b", Severity: protocol.NoticeInfo, Text: "New lanes!", Link: "https://example.com/x", Start: exp},
	}
	if err := s.SetNotices(tctx, want); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(dir) // survives a restart
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Notices(tctx)
	if err != nil || len(got) != 2 || got[0].ID != "admin-a" || !got[0].Expires.Equal(exp) || got[1].Link != want[1].Link || got[1].Expires != nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	if err := s.SetNotices(tctx, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Notices(tctx); len(got) != 0 {
		t.Fatalf("after clearing: %+v", got)
	}
}

// PruneBefore removes ticker lines, agents' last-seen rows and tokens' last
// use older than the cutoff, in batches of at most limit, and nothing newer:
// people, tokens and their settings stay.
func TestPruneBefore(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cutoff := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	// Times either side of the cutoff, with and without fractions, so a
	// text comparison ("…00Z" > "…00.5Z") would get them wrong.
	old := []time.Time{cutoff.Add(-30 * 24 * time.Hour), cutoff.Add(-time.Second), cutoff.Add(-500 * time.Millisecond), cutoff.Add(-time.Millisecond)}
	recent := []time.Time{cutoff, cutoff.Add(500 * time.Millisecond), cutoff.Add(time.Hour)}
	for i, at := range append(append([]time.Time{}, old...), recent...) {
		if err := st.AddTicker(tctx, protocol.TickerEvent{At: at, Kind: "info", Text: fmt.Sprint(i), Person: "ada"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"ada", "bo", "cy"} {
		if err := st.UpsertPerson(tctx, p, p, "#4fb3ff", old[0]); err != nil {
			t.Fatal(err)
		}
	}
	adaTok, adaPlain, _ := st.CreateToken(tctx, "ada", "laptop", old[0])
	boTok, _, _ := st.CreateToken(tctx, "bo", "laptop", old[0])
	cyTok, _, _ := st.CreateToken(tctx, "cy", "laptop", old[0]) // never used
	agent := protocol.AgentInfo{Version: "v0.5.0", OS: "linux", Arch: "amd64", Source: "official", Commit: "abc"}
	st.TouchAgent(tctx, adaTok, "ada", agent, old[2])
	st.TouchAgent(tctx, boTok, "bo", agent, recent[1])
	st.SetTokenName(tctx, adaTok, "Bret")

	// 4 old ticker lines, 1 old last-seen row, 1 old token use: 6 records.
	n, err := st.PruneBefore(tctx, cutoff, 3)
	if err != nil || n != 3 {
		t.Fatalf("first batch = %d, %v; want 3", n, err)
	}
	n, err = st.PruneBefore(tctx, cutoff, 3)
	if err != nil || n != 3 {
		t.Fatalf("second batch = %d, %v; want 3", n, err)
	}
	if n, err = st.PruneBefore(tctx, cutoff, 3); err != nil || n != 0 {
		t.Fatalf("third batch = %d, %v; want 0", n, err)
	}

	tk, _ := st.Ticker(tctx, 100)
	if len(tk) != len(recent) {
		t.Fatalf("ticker kept %d lines, want %d: %+v", len(tk), len(recent), tk)
	}
	for _, ev := range tk {
		if ev.At.Before(cutoff) {
			t.Errorf("old line kept: %+v", ev)
		}
	}
	agents, _ := st.Agents(tctx)
	if len(agents) != 1 || agents[0].Person != "bo" {
		t.Fatalf("agents = %+v, want only bo", agents)
	}
	people, _ := st.People(tctx)
	if len(people) != 3 {
		t.Fatalf("people = %+v", people)
	}
	toks := map[string]server.TokenInfo{}
	for _, p := range people {
		for _, tk := range p.Tokens {
			toks[tk.ID] = tk
		}
	}
	if a := toks[adaTok]; a.LastUsed != "" || a.Agent != nil || a.Name != "Bret" || a.Label != "laptop" {
		t.Errorf("ada's token = %+v; want last use and agent cleared, name and label kept", a)
	}
	if b := toks[boTok]; b.LastUsed == "" || b.Agent == nil || b.Agent.Version != "v0.5.0" {
		t.Errorf("bo's token = %+v; want untouched", b)
	}
	if c, ok := toks[cyTok]; !ok || c.LastUsed != "" {
		t.Errorf("cy's token = %+v, %v", c, ok)
	}
	if id, _, ok, _ := st.TokenOwner(tctx, adaPlain); !ok || id != adaTok {
		t.Error("a pruned token must keep working")
	}
	if n, err := st.PruneBefore(tctx, cutoff, 0); n != 0 || err != nil {
		t.Errorf("limit 0 = %d, %v", n, err)
	}
}

func TestViewsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if vs, err := s.Views(tctx); err != nil || vs == nil || len(vs) != 0 {
		t.Fatalf("empty: %v %v", vs, err)
	}
	want := []server.View{
		{Name: "mobile", Repos: []string{"github.com/acme/mobile"}},
		{Name: "platform", Repos: []string{"github.com/acme/app", "github.com/acme/infra"}},
		{Name: "empty", Repos: []string{}},
	}
	if err := s.SetViews(tctx, want, map[string]string{"old": "mobile"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(dir) // survives a restart
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Views(tctx)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if err := s.SetViews(tctx, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Views(tctx); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("cleared: %+v %v", got, err)
	}
}

// Ledger is the default style for a store that never saved display settings;
// a saved display keeps its style, including one saved before Ledger was the
// default (the style was always written out).
func TestDisplayDefaultStyleAndSavedStyle(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if d, err := st.Display(ctx); err != nil || d.Style != "ledger" {
		t.Fatalf("never saved: style %q, %v", d.Style, err)
	}
	// As an older version wrote it (Pipeworks, no theme or direction).
	if err := st.setMeta(ctx, "display", `{"style":"pipes","oddjobs":true,"nicks":true}`); err != nil {
		t.Fatal(err)
	}
	if d, err := st.Display(ctx); err != nil || d.Style != "pipes" {
		t.Fatalf("saved pipes: style %q, %v", d.Style, err)
	}
	d, _ := st.Display(ctx)
	d.Style = "rail"
	if err := st.SetDisplay(ctx, d); err != nil {
		t.Fatal(err)
	}
	if d, err := st.Display(ctx); err != nil || d.Style != "rail" {
		t.Fatalf("saved rail: style %q, %v", d.Style, err)
	}
}
