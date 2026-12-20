package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Person ids here avoid the letters a-f, so they cannot turn up by chance
// inside the hex of an opaque id or a branch stand-in.
const (
	repoApp    = "github.com/acme/app"
	repoSecret = "github.com/acme/skunkworks"
)

type privacyFixture struct {
	*fixture
	admin  *adminClient
	tokens map[string]string // person id -> agent token
}

func newPrivacyFixture(t *testing.T) *privacyFixture {
	t.Helper()
	return newPrivacyFixtureWith(t, nil)
}

// newPrivacyFixtureWith is newPrivacyFixture with a hook to change the Options.
func newPrivacyFixtureWith(t *testing.T, modOpts func(*Options)) *privacyFixture {
	t.Helper()
	f := newFixtureWith(t, nil, modOpts)
	pf := &privacyFixture{fixture: f, admin: newAdmin(f), tokens: map[string]string{"alex": f.token}}
	for _, p := range []struct{ id, name, color string }{
		{"ivy", "Ivy Lovelace", "#ff7700"},
		{"gwyn", "Gwyn Hopper", "#00ff77"},
		{"linus", "Linus Torvo", "#7700ff"},
		{"zoltan", "Zoltan Quill", "#77ff00"},
	} {
		if err := f.store.UpsertPerson(tctx, p.id, p.name, p.color, f.clk.Now()); err != nil {
			t.Fatal(err)
		}
		_, tok, err := f.store.CreateToken(tctx, p.id, "laptop", f.clk.Now())
		if err != nil {
			t.Fatal(err)
		}
		pf.tokens[p.id] = tok
	}
	if err := f.store.SetRepos(tctx, []RepoConfig{{ID: repoApp, Nick: "Frontend"}, {ID: repoSecret, Nick: "Moonshot"}}); err != nil {
		t.Fatal(err)
	}
	f.srv.settingsChanged()
	if code, body := pf.admin.do("POST", "login", `{"password":"hunter2"}`, true); code != 204 && code != 200 {
		t.Fatalf("login: %d %s", code, body)
	}
	return pf
}

func (pf *privacyFixture) setPrivacy(p Privacy) {
	pf.t.Helper()
	b, _ := json.Marshal(p)
	if code, body := pf.admin.do("PUT", "privacy", string(b), true); code != 200 {
		pf.t.Fatalf("put privacy: %d %s", code, body)
	}
}

// send posts one event for person; n picks a distinct session hash.
func (pf *privacyFixture) send(person string, n int, kind, extra string) {
	pf.t.Helper()
	session := fmt.Sprintf("%012x%052x", 0xc0de00+n, 0)
	ev := fmt.Sprintf(`{"session":"%s","kind":"%s","os":"linux","remote":false,"at":"%s"%s}`,
		session, kind, pf.clk.Now().Format(time.RFC3339Nano), extra)
	if resp, body := pf.do("POST", "/api/v1/events", pf.tokens[person], batchJSON(ev)); resp.StatusCode != 202 {
		pf.t.Fatalf("events for %s: %d %s", person, resp.StatusCode, body)
	}
}

// leaks reports every forbidden word found in s, case ignored.
func leaks(s string, words []string) []string {
	var out []string
	ls := strings.ToLower(s)
	for _, w := range words {
		if strings.Contains(ls, strings.ToLower(w)) {
			out = append(out, w)
		}
	}
	return out
}

// views returns the three ways a TV sees the state: GET /api/v1/state, the
// first SSE payload, and the ticker lines joined.
func (pf *privacyFixture) views() (state, sse string, st protocol.State) {
	pf.t.Helper()
	_, state = pf.do("GET", "/api/v1/state", "", "")
	if err := json.Unmarshal([]byte(state), &st); err != nil {
		pf.t.Fatal(err)
	}
	ch, _ := openStream(pf.t, pf.ts.URL+"/api/v1/stream")
	select {
	case sse = <-ch:
	case <-time.After(5 * time.Second):
		pf.t.Fatal("no stream payload")
	}
	return state, sse, st
}

func tickerText(st protocol.State) string {
	var b strings.Builder
	for _, e := range st.Events {
		b.WriteString(e.Text)
		b.WriteString("\n")
	}
	return b.String()
}

func TestPrivacyNothingHiddenReachesTheTV(t *testing.T) {
	pf := newPrivacyFixture(t)
	pf.setPrivacy(Privacy{
		HiddenRepos:    []string{repoSecret},
		HiddenBranches: []string{"security/*", "*-embargo"},
		People: map[string]PersonPrivacy{
			"ivy":    {Mode: ModeInitials},
			"gwyn":   {Mode: ModeAlias, Alias: "Comet"},
			"linus":  {Mode: ModeAnonymous},
			"zoltan": {Hidden: true},
		},
	})
	app := `,"repo":"` + repoApp + `"`
	// Each person asks for approval (a ticker line) on a branch of the app.
	pf.send("alex", 1, "permission", app+`,"branch":"feat/login"`)
	pf.send("ivy", 2, "permission", app+`,"branch":"security/token-leak","name":"Bret"`)
	pf.send("gwyn", 3, "permission", app+`,"branch":"release-embargo"`)
	pf.send("linus", 4, "permission", app+`,"branch":"feat/kernel"`)
	pf.send("zoltan", 5, "permission", app+`,"branch":"feat/zoltan-work"`)
	// A session in the hidden repo, and an odd job in a folder of its name.
	pf.send("alex", 6, "permission", `,"repo":"`+repoSecret+`","branch":"feat/moon"`)
	pf.send("alex", 7, "permission", `,"folder":"skunkworks"`)
	// The agent's own "hide me".
	pf.send("alex", 8, "permission", app+`,"branch":"feat/alex-hidden","hidden":true`)
	// GitHub lines, and a line saved before ticker lines had a person.
	pf.srv.addTicker(
		protocol.TickerEvent{At: pf.clk.Now(), Kind: "ok", Repo: repoApp, Text: "security/token-leak merged into app main"},
		protocol.TickerEvent{At: pf.clk.Now(), Kind: "fail", Repo: repoApp, Text: "CI failed on app release-embargo"},
		protocol.TickerEvent{At: pf.clk.Now(), Kind: "fail", Repo: repoSecret, Text: "CI failed on skunkworks main"},
		protocol.TickerEvent{At: pf.clk.Now(), Kind: "sleep", Text: "Zoltan Quill's session went to sleep"},
		protocol.TickerEvent{At: pf.clk.Now(), Kind: "sleep", Text: "Ivy Lovelace's session went to sleep"},
	)

	forbidden := []string{
		"ivy", "Lovelace", "gwyn", "Hopper", "linus", "Torvo", "zoltan", "Quill",
		"skunkworks", "Moonshot", "feat/moon", "security/", "token-leak", "embargo", "alex-hidden", "Bret",
	}
	state, sse, st := pf.views()
	for name, body := range map[string]string{"state": state, "stream": sse, "ticker": tickerText(st)} {
		if l := leaks(body, forbidden); len(l) > 0 {
			t.Errorf("%s leaks %q:\n%s", name, l, body)
		}
	}

	// What the TV does get.
	names := map[string]protocol.Person{}
	for _, p := range st.People {
		names[p.Name] = p
	}
	if _, ok := names["Alex"]; !ok || st.People["alex"].Name != "Alex" {
		t.Errorf("name mode: %+v", st.People)
	}
	if _, ok := names["IL"]; !ok {
		t.Errorf("initials: %+v", st.People)
	}
	if _, ok := names["Comet"]; !ok {
		t.Errorf("alias: %+v", st.People)
	}
	if a := st.People[protocol.AnonPerson]; !a.Anon || a.Name != "a worker" || a.Color != anonColor {
		t.Errorf("anonymous: %+v", st.People)
	}
	if len(st.People) != 4 {
		t.Errorf("people: want alex, IL, Comet, anon: %+v", st.People)
	}
	if len(st.Repos) != 1 || st.Repos[0].ID != repoApp {
		t.Fatalf("hidden repo still a lane: %+v", st.Repos)
	}
	r := st.Repos[0]
	if len(r.Sessions) != 4 {
		t.Errorf("sessions: want alex, ivy, gwyn, linus: %+v", r.Sessions)
	}
	private := 0
	for _, b := range r.Branches {
		if strings.HasPrefix(b.Name, "private branch ") {
			private++
		}
	}
	if private != 2 {
		t.Errorf("want 2 private branches: %+v", r.Branches)
	}
	for _, s := range r.Sessions {
		if s.Name != "" && s.Person != "alex" {
			t.Errorf("worker name kept outside name mode: %+v", s)
		}
		if _, ok := st.People[s.Person]; !ok {
			t.Errorf("session person %q not in people", s.Person)
		}
	}
	if len(st.OddJobs) != 0 {
		t.Errorf("odd job in a hidden repo's folder: %+v", st.OddJobs)
	}
	tk := tickerText(st)
	for _, want := range []string{
		"Alex's session needs approval in Frontend",
		"IL's session needs approval in Frontend",
		"Comet's session needs approval in Frontend",
		"A worker's session needs approval in Frontend",
		"IL's session went to sleep",
		" merged into app main",
		"CI failed on app private branch ",
	} {
		if !strings.Contains(tk, want) {
			t.Errorf("ticker lacks %q:\n%s", want, tk)
		}
	}
	for _, e := range st.Events {
		if e.Person != "" {
			t.Errorf("ticker line carries a person id: %+v", e)
		}
	}
	// The hidden person's line is not even kept.
	for _, e := range pf.srv.recentTicker(200) {
		if e.Person == "zoltan" {
			t.Errorf("hidden person's line kept: %+v", e)
		}
	}
	// The server still accepted everything: 8 live sessions.
	if n := pf.srv.engine.Len(); n != 8 {
		t.Errorf("engine has %d sessions, want 8", n)
	}

	// The settings page still sees real names.
	if code, body := pf.admin.do("GET", "people", "", false); code != 200 || !strings.Contains(body, "Ivy Lovelace") {
		t.Errorf("admin people: %d %s", code, body)
	}
	if code, body := pf.admin.do("GET", "privacy", "", false); code != 200 || !strings.Contains(body, `"Comet"`) || !strings.Contains(body, repoSecret) {
		t.Errorf("admin privacy: %d %s", code, body)
	}
}

func TestPrivacyDefaultModes(t *testing.T) {
	for _, tc := range []struct {
		mode, want string
		anon       bool
	}{
		{"", "Alex", false},
		{ModeName, "Alex", false},
		{ModeInitials, "A", false},
		{ModeAlias, "a worker", true}, // no alias set: anonymous
		{ModeAnonymous, "a worker", true},
	} {
		t.Run("mode="+tc.mode, func(t *testing.T) {
			pf := newPrivacyFixture(t)
			pf.setPrivacy(Privacy{DefaultMode: tc.mode})
			pf.send("alex", 1, "permission", `,"repo":"`+repoApp+`","branch":"feat/x","name":"Bret"`)
			state, sse, st := pf.views()
			if len(st.Repos) != 2 || len(st.Repos[0].Sessions) != 1 {
				t.Fatalf("state: %+v", st)
			}
			ses := st.Repos[0].Sessions[0]
			p := st.People[ses.Person]
			if p.Name != tc.want || p.Anon != tc.anon {
				t.Fatalf("person %q: %+v", ses.Person, p)
			}
			if tc.want == "Alex" {
				if ses.Name != "Bret" || ses.Person != "alex" {
					t.Fatalf("name mode changed the session: %+v", ses)
				}
				return
			}
			for name, body := range map[string]string{"state": state, "stream": sse, "ticker": tickerText(st)} {
				if l := leaks(body, []string{"alex", "Bret", "Lovelace", "Hopper", "Torvo", "Quill"}); len(l) > 0 {
					t.Errorf("%s leaks %q:\n%s", name, l, body)
				}
			}
			wantLine := tc.want + "'s session needs approval in Frontend"
			if tc.anon {
				wantLine = "A worker's session needs approval in Frontend"
			}
			if len(st.Events) != 1 || st.Events[0].Text != wantLine {
				t.Fatalf("ticker: %+v", st.Events)
			}
		})
	}
}

func TestPrivacyAnonymousIgnoresPersonalWorker(t *testing.T) {
	pf := newPrivacyFixture(t)
	if err := pf.store.SetPersonWorker(tctx, "alex", "digby"); err != nil {
		t.Fatal(err)
	}
	pf.srv.settingsChanged()
	pf.send("alex", 1, "tool", `,"repo":"`+repoApp+`"`)
	if st := getState(t, pf.fixture); st.Repos[0].Sessions[0].Worker != "digby" {
		t.Fatalf("name mode: %+v", st.Repos[0].Sessions[0])
	}
	pf.setPrivacy(Privacy{People: map[string]PersonPrivacy{"alex": {Mode: ModeAnonymous}}})
	if st := getState(t, pf.fixture); st.Repos[0].Sessions[0].Worker != "peg" {
		t.Fatalf("anonymous kept the person's design: %+v", st.Repos[0].Sessions[0])
	}
}

func TestPrivacyAgentHideFlag(t *testing.T) {
	pf := newPrivacyFixture(t)
	app := `,"repo":"` + repoApp + `","branch":"feat/x"`
	pf.send("alex", 1, "permission", app+`,"hidden":true`)
	st := getState(t, pf.fixture)
	if len(st.Repos[0].Sessions) != 0 || len(st.Repos[0].Branches) != 0 || len(st.Events) != 0 {
		t.Fatalf("hidden session shown: %+v", st)
	}
	// Going to sleep while hidden says nothing either.
	pf.clk.Add(AsleepAfter + time.Minute)
	pf.srv.sweep()
	if st := getState(t, pf.fixture); len(st.Events) != 0 {
		t.Fatalf("sleep line for a hidden session: %+v", st.Events)
	}
	// The newest event decides: without the flag it shows again.
	pf.send("alex", 1, "tool", app)
	if st := getState(t, pf.fixture); len(st.Repos[0].Sessions) != 1 {
		t.Fatalf("unhidden session not shown: %+v", st.Repos[0])
	}
}

func TestPrivacyHiddenRepoNotFetched(t *testing.T) {
	st := newTestStore()
	st.UpsertPerson(tctx, "alex", "Alex", "#4fb3ff", time.Now())
	st.SetRepos(tctx, []RepoConfig{{ID: repoApp}, {ID: repoSecret, Trunk: "trunk"}})
	st.SetPrivacy(tctx, Privacy{HiddenRepos: []string{repoSecret}})
	src := &fakeSource{}
	srv, err := New(Options{Store: st, Source: src, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	src.mu.Lock()
	got, trunks := strings.Join(src.repos, ","), len(src.trunks)
	src.mu.Unlock()
	if got != repoApp || trunks != 0 {
		t.Fatalf("source follows %q, %d trunks", got, trunks)
	}
	// Agents still get it on their list, so they report it as a repo.
	if ids := strings.Join(srv.repoIDs(), ","); ids != repoApp+","+repoSecret {
		t.Fatalf("agent repo list: %s", ids)
	}
}

func TestPrivacyAdminAPI(t *testing.T) {
	pf := newPrivacyFixture(t)
	for _, bad := range []string{
		`{"default_mode":"nicknames"}`,
		`{"hidden_repos":["not a repo"]}`,
		`{"hidden_branches":["has space"]}`,
		`{"people":{"ivy":{"mode":"secret"}}}`,
		`{"people":{"ivy":{"mode":"alias","alias":"<script>"}}}`,
		`{"people":{"Not An Id":{"hidden":true}}}`,
		`{"unknown":1}`,
	} {
		if code, body := pf.admin.do("PUT", "privacy", bad, true); code != 400 {
			t.Errorf("%s: %d %s", bad, code, body)
		}
	}
	if code, _ := pf.admin.do("PUT", "privacy", `{}`, false); code != 403 {
		t.Errorf("no CSRF header: %d", code)
	}
	code, body := pf.admin.do("PUT", "privacy", `{"default_mode":"initials","hidden_repos":["GitHub.com/Acme/Skunkworks"],"hidden_branches":[" security/* ",""],"people":{"ivy":{"mode":"alias","alias":"  Comet   Tail "},"nobody":{"hidden":true},"gwyn":{}}}`, true)
	if code != 200 {
		t.Fatalf("put: %d %s", code, body)
	}
	var got Privacy
	json.Unmarshal([]byte(body), &got)
	if got.DefaultMode != ModeInitials || got.HiddenRepos[0] != repoSecret || len(got.HiddenBranches) != 1 || got.HiddenBranches[0] != "security/*" ||
		got.People["ivy"].Alias != "Comet Tail" || len(got.People) != 1 {
		t.Fatalf("normalised: %+v", got)
	}
	_, body = pf.admin.do("GET", "privacy", "", false)
	var again Privacy
	json.Unmarshal([]byte(body), &again)
	if again.People["ivy"].Alias != "Comet Tail" || again.DefaultMode != ModeInitials {
		t.Fatalf("get: %s", body)
	}
	// Deleting a person drops their setting.
	pf.admin.do("DELETE", "people/ivy", "", true)
	if _, body = pf.admin.do("GET", "privacy", "", false); strings.Contains(body, "ivy") {
		t.Fatalf("deleted person's setting kept: %s", body)
	}
}

// plainStore hides the optional extensions of the store it wraps.
type plainStore struct{ Store }

func TestPrivacyWithoutPrivacyStore(t *testing.T) {
	st := newTestStore()
	st.UpsertPerson(tctx, "alex", "Alex", "#4fb3ff", time.Now())
	srv, err := New(Options{Config: Config{AdminPassword: "hunter2"}, Store: plainStore{st}, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	if srv.privacyStore() != nil {
		t.Fatal("found a PrivacyStore")
	}
	if b, err := srv.stateJSON(""); err != nil || !strings.Contains(string(b), `"Alex"`) {
		t.Fatalf("state without privacy: %s %v", b, err)
	}
}

func TestMatchBranchPattern(t *testing.T) {
	for _, c := range []struct {
		pat, branch string
		want        bool
	}{
		{"security/*", "security/cve-1", true},
		{"security/*", "security/a/b", true},
		{"security/*", "Security/x", true},
		{"security/*", "feat/security", false},
		{"*-embargo", "release-embargo", true},
		{"hotfix-?", "hotfix-1", true},
		{"hotfix-?", "hotfix-12", false},
		{"a.b", "axb", false},
		{"(x)+", "(x)+", true},
	} {
		if got := MatchBranchPattern(c.pat, c.branch); got != c.want {
			t.Errorf("%q ~ %q = %v", c.pat, c.branch, got)
		}
	}
}

func TestInitials(t *testing.T) {
	for in, want := range map[string]string{
		"Ada Lovelace": "AL", "bret": "B", "Mary-Jane O'Neil Smith": "MJO", "  ": "", "Émile Zola": "ÉZ", "R2 D2": "RD",
	} {
		if got := Initials(in); got != want {
			t.Errorf("Initials(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPrivacyHiddenBranchDropsLookups(t *testing.T) {
	pf := newPrivacyFixture(t)
	pf.setPrivacy(Privacy{HiddenBranches: []string{"security/*"}})
	pr := &protocol.PR{Number: 1234, Draft: true}
	merged := &protocol.Merged{Method: protocol.MergeSquash, At: pf.clk.Now(), SHA: "abc1234"}
	rv := protocol.RepoView{RepoGit: protocol.RepoGit{ID: repoApp, Trunk: "main",
		Branches: []protocol.Branch{
			{Name: "security/cve", Base: "main", ForkSHA: "f00f00f", PR: pr, Merged: merged},
			{Name: "feat/ok", Base: "main", ForkSHA: "f00f00f", PR: pr, Merged: merged},
		},
		Commits: []protocol.Commit{{SHA: "abc1234", Merge: protocol.MergeSquash, Branch: "security/cve"}},
	}}
	pf.srv.privateRepo(pf.srv.snap.Load().privacy, &rv)
	h, ok := rv.Branches[0], rv.Branches[1]
	if !strings.HasPrefix(h.Name, "private branch ") || h.ForkSHA != "" || h.PR == nil || h.PR.Number != 0 || !h.PR.Draft ||
		h.Merged == nil || h.Merged.SHA != "" || h.Merged.Method != protocol.MergeSquash {
		t.Errorf("hidden branch: %+v pr %+v merged %+v", h, h.PR, h.Merged)
	}
	if rv.Commits[0].Branch != h.Name {
		t.Errorf("the merge commit should carry the same stand-in: %q vs %q", rv.Commits[0].Branch, h.Name)
	}
	if ok.Name != "feat/ok" || ok.ForkSHA != "f00f00f" || ok.PR.Number != 1234 || ok.Merged.SHA != "abc1234" {
		t.Errorf("shown branch changed: %+v", ok)
	}
	// The source's own values are untouched.
	if pr.Number != 1234 || merged.SHA != "abc1234" {
		t.Error("privateRepo changed the source's picture")
	}
}
