package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

const (
	repoInfra  = "github.com/acme/infra"
	repoMobile = "github.com/acme/mobile"
)

// newViewsFixture is the privacy fixture with four repos (app, skunkworks,
// infra, mobile) and the views platform (app, infra, skunkworks) and
// mobile (mobile).
func newViewsFixture(t *testing.T, modOpts func(*Options)) *privacyFixture {
	t.Helper()
	pf := newPrivacyFixtureWith(t, modOpts)
	if err := pf.store.SetRepos(tctx, []RepoConfig{{ID: repoApp, Nick: "Frontend"}, {ID: repoSecret, Nick: "Moonshot"}, {ID: repoInfra}, {ID: repoMobile, Nick: "Phone"}}); err != nil {
		t.Fatal(err)
	}
	pf.srv.settingsChanged()
	pf.putViews(`{"views":[{"name":"platform","repos":["` + repoInfra + `","` + repoApp + `","` + repoSecret + `"]},{"name":"mobile","repos":["` + repoMobile + `"]}]}`)
	return pf
}

func (pf *privacyFixture) putViews(body string) string {
	pf.t.Helper()
	code, out := pf.admin.do("PUT", "views", body, true)
	if code != 200 {
		pf.t.Fatalf("put views: %d %s", code, out)
	}
	return out
}

func (pf *privacyFixture) state(query string) protocol.State {
	pf.t.Helper()
	resp, body := pf.do("GET", "/api/v1/state"+query, "", "")
	if resp.StatusCode != 200 {
		pf.t.Fatalf("state%s: %d %s", query, resp.StatusCode, body)
	}
	var st protocol.State
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		pf.t.Fatal(err)
	}
	return st
}

func laneIDs(st protocol.State) []string {
	var out []string
	for _, r := range st.Repos {
		out = append(out, r.ID)
	}
	return out
}

func sessionPeople(st protocol.State) []string {
	var out []string
	for _, r := range st.Repos {
		for _, s := range r.Sessions {
			out = append(out, s.Person)
		}
	}
	sort.Strings(out)
	return out
}

// feed sends sessions in every repo and an odd job, and adds ticker lines
// about each repo and a folder.
func (pf *privacyFixture) feed() {
	pf.t.Helper()
	pf.send("alex", 1, "permission", `,"repo":"`+repoApp+`","branch":"feat/login"`)
	pf.send("ivy", 2, "permission", `,"repo":"`+repoMobile+`","branch":"feat/phone"`)
	pf.send("gwyn", 3, "permission", `,"repo":"`+repoInfra+`","branch":"feat/terraform"`)
	pf.send("linus", 4, "permission", `,"folder":"scratch"`)
	pf.send("zoltan", 5, "permission", `,"repo":"`+repoSecret+`","branch":"feat/moon"`)
	pf.srv.addTicker(
		protocol.TickerEvent{At: pf.clk.Now(), Kind: "ok", Repo: repoApp, Text: "feat/x merged into app main"},
		protocol.TickerEvent{At: pf.clk.Now(), Kind: "fail", Repo: repoMobile, Text: "CI failed on mobile main"},
		protocol.TickerEvent{At: pf.clk.Now(), Kind: "tag", Repo: repoSecret, Text: "skunkworks tagged v2"},
	)
}

func TestViewFiltersTheState(t *testing.T) {
	pf := newViewsFixture(t, nil)
	pf.feed()

	all := pf.state("")
	if all.View != "" || len(all.Repos) != 4 || len(all.OddJobs) != 1 {
		t.Fatalf("all repos: view %q, lanes %v, odd jobs %d", all.View, laneIDs(all), len(all.OddJobs))
	}

	st := pf.state("?view=platform")
	if st.View != "platform" {
		t.Errorf("view %q", st.View)
	}
	// Lanes: the view's repos, in the repo list's order.
	if got, want := laneIDs(st), []string{repoApp, repoSecret, repoInfra}; !slices.Equal(got, want) {
		t.Errorf("lanes %v, want %v", got, want)
	}
	if got := sessionPeople(st); !slices.Equal(got, []string{"gwyn", "zoltan", "alex"}) && !slices.Equal(got, []string{"alex", "gwyn", "zoltan"}) {
		t.Errorf("sessions of %v", got)
	}
	if len(st.OddJobs) != 0 {
		t.Errorf("odd jobs in a view: %+v", st.OddJobs)
	}
	text := tickerText(st)
	if strings.Contains(text, "mobile") || strings.Contains(text, "scratch") || !strings.Contains(text, "app main") || !strings.Contains(text, "skunkworks tagged") {
		t.Errorf("ticker:\n%s", text)
	}
	for _, e := range st.Events {
		if e.Repo != repoApp && e.Repo != repoSecret && e.Repo != repoInfra {
			t.Errorf("ticker line outside the view: %+v", e)
		}
	}
	// People stay the whole workspace's: ivy (only in mobile) and linus
	// (an odd job) are still listed, so the header keeps their colours;
	// it counts only the sessions it gets.
	for _, id := range []string{"alex", "ivy", "gwyn", "linus", "zoltan"} {
		if _, ok := st.People[id]; !ok {
			t.Errorf("person %s missing from the view's people: %v", id, st.People)
		}
	}

	m := pf.state("?view=mobile")
	if got := laneIDs(m); !slices.Equal(got, []string{repoMobile}) || !slices.Equal(sessionPeople(m), []string{"ivy"}) || len(m.OddJobs) != 0 {
		t.Errorf("mobile: lanes %v sessions %v odd %d", got, sessionPeople(m), len(m.OddJobs))
	}
	if text := tickerText(m); !strings.Contains(text, "mobile main") || strings.Contains(text, "app main") {
		t.Errorf("mobile ticker:\n%s", text)
	}

	// The stream gives the same.
	ch, _ := openStream(t, pf.ts.URL+"/api/v1/stream?view=mobile")
	if s := next(t, ch); s.View != "mobile" || !slices.Equal(laneIDs(s), []string{repoMobile}) {
		t.Errorf("stream: view %q lanes %v", s.View, laneIDs(s))
	}
}

func TestViewKeepsPrivacy(t *testing.T) {
	pf := newViewsFixture(t, nil)
	pf.setPrivacy(Privacy{HiddenRepos: []string{repoSecret}, People: map[string]PersonPrivacy{"gwyn": {Hidden: true}, "alex": {Mode: ModeAnonymous}}})
	pf.feed()
	st := pf.state("?view=platform")
	if got := laneIDs(st); !slices.Equal(got, []string{repoApp, repoInfra}) {
		t.Errorf("hidden repo in a view: %v", got)
	}
	body, _ := json.Marshal(st)
	if l := leaks(string(body), []string{"skunkworks", "Moonshot", "feat/moon", "gwyn", "Hopper", "terraform", `"alex"`}); len(l) > 0 {
		t.Errorf("view leaks %q:\n%s", l, body)
	}
	if got := sessionPeople(st); !slices.Equal(got, []string{protocol.AnonPerson}) {
		t.Errorf("sessions %v, want the anonymous alex only", got)
	}
}

func TestUnknownViewShowsANotice(t *testing.T) {
	pf := newViewsFixture(t, nil)
	pf.feed()
	for _, q := range []string{"?view=nope", "?view=Platform", "?view=" + strings.Repeat("x", 200), "?view=%3Cb%3E"} {
		st := pf.state(q)
		if len(st.Repos) != 0 || len(st.OddJobs) != 0 || len(st.Events) != 0 || len(st.People) != 0 {
			t.Errorf("%s: shows something: %+v", q, st)
		}
		if len(st.Notices) == 0 || st.Notices[0].ID != unknownViewNotice || st.Notices[0].Validate() != nil {
			t.Errorf("%s: notices %+v", q, st.Notices)
		}
		if q == "?view=nope" {
			if st.View != "nope" || !strings.Contains(st.Notices[0].Text, "'nope'") {
				t.Errorf("named unknown view: %q %q", st.View, st.Notices[0].Text)
			}
		} else if q != "?view=Platform" && (st.View != "" || strings.Contains(st.Notices[0].Text, "xxxx") || strings.Contains(st.Notices[0].Text, "<b>")) {
			t.Errorf("%s: echoes the bad name: %q %q", q, st.View, st.Notices[0].Text)
		}
	}
	// A view deleted while a TV shows it: the TV gets the notice, not all repos.
	ch, _ := openStream(t, pf.ts.URL+"/api/v1/stream?view=mobile")
	if s := next(t, ch); len(s.Repos) != 1 {
		t.Fatalf("mobile: %v", laneIDs(s))
	}
	pf.putViews(`{"views":[{"name":"platform","repos":["` + repoApp + `"]}]}`)
	deadline := time.After(5 * time.Second)
	for {
		select {
		case d := <-ch:
			var s protocol.State
			json.Unmarshal([]byte(d), &s)
			if len(s.Notices) > 0 && s.Notices[0].ID == unknownViewNotice {
				if len(s.Repos) != 0 {
					t.Fatalf("deleted view still shows lanes: %v", laneIDs(s))
				}
				return
			}
		case <-deadline:
			t.Fatal("no notice after the view was deleted")
		}
	}
}

func TestViewsAdminValidation(t *testing.T) {
	pf := newViewsFixture(t, nil)
	var got viewsBody
	code, body := pf.admin.do("GET", "views", "", false)
	if code != 200 || json.Unmarshal([]byte(body), &got) != nil {
		t.Fatalf("get views: %d %s", code, body)
	}
	if got.Max != DefaultLimits().MaxViews || len(got.Views) != 2 || got.Views[0].Name != "mobile" ||
		!slices.Equal(got.Views[1].Repos, []string{repoApp, repoSecret, repoInfra}) {
		t.Fatalf("views not normalised: %+v", got)
	}
	for _, c := range []struct{ body, want string }{
		{`{"views":[{"name":"all","repos":[]}]}`, "must be"},
		{`{"views":[{"name":"guide","repos":[]}]}`, "must be"},
		{`{"views":[{"name":"-x","repos":[]}]}`, "must be"},
		{`{"views":[{"name":"a--b","repos":[]}]}`, "must be"},
		{`{"views":[{"name":"a b","repos":[]}]}`, "must be"},
		{`{"views":[{"name":"","repos":[]}]}`, "must be"},
		{`{"views":[{"name":"` + strings.Repeat("a", MaxViewName+1) + `","repos":[]}]}`, "must be"},
		{`{"views":[{"name":"x","repos":[]},{"name":"X","repos":[]}]}`, "twice"},
		{`{"views":[{"name":"x","repos":["github.com/acme/elsewhere"]}]}`, "not on the repo list"},
		{`{"views":[{"name":"x","repos":["nonsense"]}]}`, "not on the repo list"},
		{`{"views":[],"extra":1}`, "bad json"},
	} {
		if code, body := pf.admin.do("PUT", "views", c.body, true); code != 400 || !strings.Contains(body, c.want) {
			t.Errorf("%s: %d %s", c.body, code, body)
		}
	}
	if code, _ := pf.admin.do("PUT", "views", `{"views":[]}`, false); code != 403 {
		t.Errorf("no CSRF header: %d", code)
	}
	// Names are trimmed and lower-cased, repos deduplicated, a rename is
	// passed to the store.
	pf.putViews(`{"views":[{"name":" Web-Team ","repos":["GITHUB.COM/acme/app","github.com/acme/app"]},{"name":"mobile","repos":[]}],"renamed":{"platform":"web-team","ghost":"nowhere"}}`)
	vs, _ := pf.store.Views(tctx)
	if len(vs) != 2 || vs[1].Name != "web-team" || !slices.Equal(vs[1].Repos, []string{repoApp}) || len(vs[0].Repos) != 0 {
		t.Errorf("saved %+v", vs)
	}
	if r := pf.store.renamed[len(pf.store.renamed)-1]; len(r) != 1 || r["platform"] != "web-team" {
		t.Errorf("renamed %v", r)
	}
	// An empty view shows no lanes, and is not unknown.
	if st := pf.state("?view=mobile"); len(st.Repos) != 0 || len(st.Notices) != 0 || st.View != "mobile" {
		t.Errorf("empty view: %+v", st)
	}
}

func TestViewLimits(t *testing.T) {
	pf := newViewsFixture(t, func(o *Options) { o.Limits.MaxViews = 2 })
	if code, body := pf.admin.do("PUT", "views", `{"views":[{"name":"a","repos":[]},{"name":"b","repos":[]},{"name":"c","repos":[]}]}`, true); code != 400 || !strings.Contains(body, "at most 2") {
		t.Errorf("third view: %d %s", code, body)
	}

	// Views off: saved views are not loaded, the API says so, and a TV
	// that asks for one gets the notice.
	off := newPrivacyFixtureWith(t, func(o *Options) { o.Limits.MaxViews = -1 })
	off.store.SetViews(tctx, []View{{Name: "platform", Repos: []string{repoApp}}}, nil)
	off.srv.settingsChanged()
	code, body := off.admin.do("GET", "views", "", false)
	if code != 200 || !strings.Contains(body, `"max":0`) || strings.Contains(body, "platform") {
		t.Errorf("get views when off: %d %s", code, body)
	}
	if code, _ := off.admin.do("PUT", "views", `{"views":[]}`, true); code != 403 {
		t.Errorf("put views when off: %d", code)
	}
	if st := off.state("?view=platform"); len(st.Repos) != 0 || len(st.Notices) == 0 || st.Notices[0].ID != unknownViewNotice {
		t.Errorf("view when off: %+v", st)
	}
	if st := off.state(""); len(st.Repos) != 2 {
		t.Errorf("all repos when off: %v", laneIDs(st))
	}
}

// noViewStore hides the testStore's ViewStore.
type noViewStore struct{ Store }

func TestViewsWithoutAViewStore(t *testing.T) {
	pf := newPrivacyFixtureWith(t, func(o *Options) { o.Store = noViewStore{o.Store} })
	if code, _ := pf.admin.do("GET", "views", "", false); code != 404 {
		t.Errorf("get views: %d", code)
	}
	if code, _ := pf.admin.do("PUT", "views", `{"views":[]}`, true); code != 404 {
		t.Errorf("put views: %d", code)
	}
	if st := pf.state("?view=x"); len(st.Repos) != 0 || st.Notices[0].ID != unknownViewNotice {
		t.Errorf("view without a store: %+v", st)
	}
}

// lookingDisplays is a fakeDisplays that assigns views (DisplayLooker).
type lookingDisplays struct {
	*fakeDisplays
	vmu   sync.Mutex
	views map[string]string // display ID -> view
}

func (d *lookingDisplays) LookupDisplay(ctx context.Context, cred string) (DisplayInfo, bool, error) {
	id, ok, err := d.Display(ctx, cred)
	if !ok || err != nil {
		return DisplayInfo{}, ok, err
	}
	d.vmu.Lock()
	defer d.vmu.Unlock()
	return DisplayInfo{ID: id, View: d.views[id]}, true, nil
}

func (d *lookingDisplays) assign(id, view string) {
	d.vmu.Lock()
	defer d.vmu.Unlock()
	d.views[id] = view
}

func TestEmbedderViewBeatsTheQuery(t *testing.T) {
	d := &lookingDisplays{fakeDisplays: newFakeDisplays(map[string]string{"lobby": "d1", "hall": "d2"}), views: map[string]string{"d1": "mobile", "d2": ""}}
	pf := newViewsFixture(t, func(o *Options) { o.Displays = d })
	pf.srv.recheck = 50 * time.Millisecond
	pf.feed()
	tv := func(cred, query string) protocol.State {
		t.Helper()
		code, body, _ := get(t, http.DefaultClient, pf.ts.URL+"/api/v1/state?key="+cred+query)
		if code != 200 {
			t.Fatalf("%s%s: %d %s", cred, query, code, body)
		}
		var st protocol.State
		json.Unmarshal([]byte(body), &st)
		return st
	}
	for _, q := range []string{"", "&view=platform", "&view=nope", "&view="} {
		if st := tv("lobby", q); st.View != "mobile" || !slices.Equal(laneIDs(st), []string{repoMobile}) {
			t.Errorf("lobby%s: view %q lanes %v", q, st.View, laneIDs(st))
		}
		// Assigned "all repos": the TV cannot narrow or switch it either.
		if st := tv("hall", q); st.View != "" || len(st.Repos) != 4 {
			t.Errorf("hall%s: view %q lanes %v", q, st.View, laneIDs(st))
		}
	}
	// A settings preview pass is not a display: its ?view= counts.
	pass := pf.srv.passes.mint(pf.clk.Now())
	if st := tv(pass, "&view=platform"); st.View != "platform" {
		t.Errorf("preview pass: view %q", st.View)
	}

	// The stream follows the assignment: a new view ends the stream (at the
	// next re-check), and the reconnect gets it.
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	get(t, c, pf.ts.URL+"/tv/?key=lobby")
	req, _ := http.NewRequest("GET", pf.ts.URL+"/api/v1/stream?view=platform", nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resp, err := c.Do(req.WithContext(ctx))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("stream: %v %v", err, resp)
	}
	ch := make(chan string, 16)
	go readEvents(resp.Body, ch)
	if s := next(t, ch); s.View != "mobile" {
		t.Fatalf("stream view %q", s.View)
	}
	d.assign("d1", "platform")
	deadline := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				if st := tv("lobby", ""); st.View != "platform" {
					t.Errorf("after reassignment: %q", st.View)
				}
				return
			}
		case <-deadline:
			t.Fatal("stream not ended after the view changed")
		}
	}
}

// TestOneEncodePerView: a publish builds and encodes each view in use
// once, however many streams show it, and each stream gets its own view.
func TestOneEncodePerView(t *testing.T) {
	st := newTestStore()
	st.SetRepos(tctx, []RepoConfig{{ID: repoApp}, {ID: repoMobile}})
	st.SetViews(tctx, []View{{Name: "mobile", Repos: []string{repoMobile}}}, nil)
	srv, err := New(Options{Store: st, Logger: quietLog(), Static: testStatic, Limits: Limits{MaxStreamsPerClient: 10}})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler()) // no Start: this test publishes by hand
	// Cleanups run after the streams' own (which end them).
	t.Cleanup(func() { srv.Close(context.Background()); ts.Close() })

	queries := []string{"", "", "?view=mobile", "?view=mobile", "?view=mobile", "?view=gone"}
	chans := make([]chan string, len(queries))
	for i, q := range queries {
		chans[i], _ = openStream(t, ts.URL+"/api/v1/stream"+q)
		next(t, chans[i]) // the first state, built for each stream
	}
	before := srv.builds.Load()
	srv.broadcast()
	if n := srv.builds.Load() - before; n != 3 {
		t.Errorf("%d states built for 6 streams of 3 views, want 3", n)
	}
	for i, q := range queries {
		s := next(t, chans[i])
		switch q {
		case "":
			if s.View != "" || len(s.Repos) != 2 {
				t.Errorf("stream %d: %q %v", i, s.View, laneIDs(s))
			}
		case "?view=mobile":
			if s.View != "mobile" || !slices.Equal(laneIDs(s), []string{repoMobile}) {
				t.Errorf("stream %d: %q %v", i, s.View, laneIDs(s))
			}
		default:
			if len(s.Repos) != 0 || s.Notices[0].ID != unknownViewNotice {
				t.Errorf("stream %d: %+v", i, s)
			}
		}
	}
	srv.encMu.Lock()
	if len(srv.encs) != 1 || srv.encs["mobile"] == nil {
		t.Errorf("encoders %v, want mobile's only", srv.encs)
	}
	srv.encMu.Unlock()
}

func TestNormalizeViewsRenames(t *testing.T) {
	repos := []RepoConfig{{ID: repoApp}, {ID: repoMobile}}
	_, ren, err := NormalizeViews([]View{{Name: "b", Repos: []string{}}, {Name: "c"}},
		map[string]string{"a": "b", "c": "b", "x": "y", "B": "B", "-": "b"}, repos, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(ren) != 1 || ren["a"] != "b" {
		t.Errorf("renames %v: only a -> b names a new view from one that is gone", ren)
	}
	if _, _, err := NormalizeViews(make([]View, 6), nil, repos, 5); err == nil {
		t.Error("6 views of 5")
	}
	if _, _, err := NormalizeViews([]View{{Name: "x"}}, nil, repos, 0); err == nil {
		t.Error("a view with views off")
	}
}

// TestViewKeepsMarkers: display settings (markers among them) are the
// workspace's, not a view's. A view's lanes carry the same marker facts as
// on all repos, cut to the kinds the server offers, and every state, an
// unknown view's too, turns off the kinds not offered.
func TestViewKeepsMarkers(t *testing.T) {
	src := &benchSource{repos: map[string]protocol.RepoGit{repoApp: markersRepo()}}
	pf := newViewsFixture(t, func(o *Options) {
		o.Source = src
		o.Limits.Markers = []protocol.MarkerKind{protocol.MarkerLabels, protocol.MarkerMilestone}
	})
	all, view := pf.state(""), pf.state("?view=platform")
	find := func(st protocol.State) *protocol.RepoView {
		for i := range st.Repos {
			if st.Repos[i].ID == repoApp {
				return &st.Repos[i]
			}
		}
		t.Fatalf("no app lane in %v", laneIDs(st))
		return nil
	}
	a, v := find(all), find(view)
	if jsonString(a.Milestones) != jsonString(v.Milestones) || jsonString(a.Branches) != jsonString(v.Branches) {
		t.Fatalf("a view's lane differs:\n%s\n%s", jsonString(a), jsonString(v))
	}
	if pr := v.Branches[0].PR; len(pr.Labels) == 0 || len(v.Milestones) != 1 || pr.Review != "" || pr.Conflict {
		t.Fatalf("view's markers: %s", jsonString(v))
	}
	for _, st := range []protocol.State{view, pf.state("?view=mobile"), pf.state("?view=gone")} {
		if m := st.Display.Markers; m == nil || !slices.Contains(m.Off, protocol.MarkerReview) || slices.Contains(m.Off, protocol.MarkerLabels) {
			t.Fatalf("view %q display.markers: %+v", st.View, m)
		}
	}
}
