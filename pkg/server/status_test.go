package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// healthSource is a fakeSource that reports its health.
type healthSource struct {
	fakeSource
	hmu sync.Mutex
	cs  []protocol.HealthComponent
}

func (s *healthSource) Health() []protocol.HealthComponent {
	s.hmu.Lock()
	defer s.hmu.Unlock()
	return append([]protocol.HealthComponent(nil), s.cs...)
}

func (s *healthSource) set(cs ...protocol.HealthComponent) {
	s.hmu.Lock()
	s.cs = cs
	s.hmu.Unlock()
}

func TestNoHealthWithoutSource(t *testing.T) {
	f := newFixture(t, nil)
	_, body := f.do("GET", "/api/v1/state", "", "")
	if strings.Contains(body, `"health"`) || strings.Contains(body, `"notices"`) {
		t.Fatalf("state without a source or notices: %s", body)
	}
}

func TestHealthInState(t *testing.T) {
	src := &healthSource{}
	f := newFixtureWith(t, nil, func(o *Options) { o.Source = src })
	since := f.clk.Now().Add(-10 * time.Minute).Truncate(time.Second)
	src.set(
		protocol.HealthComponent{ID: "github", Name: "GitHub sync", Status: protocol.HealthDegraded, Since: &since, Message: "GitHub sync failing"},
		protocol.HealthComponent{ID: "x\nweird", Name: "Odd", Status: "exploded", Message: strings.Repeat("long ", 40) + "\x1b[31m"},
	)
	st := getState(t, f)
	h := st.Health
	if h == nil || h.Status != protocol.HealthDegraded || len(h.Components) != 2 {
		t.Fatalf("health: %+v", h)
	}
	if c := h.Components[0]; c.Message != "GitHub sync failing" || !c.Since.Equal(since) {
		t.Fatalf("github component: %+v", c)
	}
	// Unknown statuses count as degraded; ids and messages stay on one line and short.
	c := h.Components[1]
	if c.Status != protocol.HealthDegraded || c.ID != "x weird" || len([]rune(c.Message)) > protocol.MaxHealthMessage || strings.ContainsAny(c.Message, "\x1b\n") {
		t.Fatalf("odd component: %+v", c)
	}

	down := f.clk.Now()
	src.set(protocol.HealthComponent{ID: "github", Name: "GitHub sync", Status: protocol.HealthDown, Since: &down, Message: "Can't reach GitHub"})
	if st := getState(t, f); st.Health.Status != protocol.HealthDown {
		t.Fatalf("down: %+v", st.Health)
	}
}

// A source without Health: SourceStatus's error text never reaches the TV.
func TestHealthFromSourceStatus(t *testing.T) {
	var mu sync.Mutex
	status := "ok"
	f := newFixtureWith(t, nil, func(o *Options) {
		o.Source = &fakeSource{}
		o.SourceStatus = func() string { mu.Lock(); defer mu.Unlock(); return status }
	})
	if st := getState(t, f); st.Health == nil || st.Health.Status != protocol.HealthOK || st.Health.Components[0].ID != "github" {
		t.Fatalf("ok: %+v", st.Health)
	}
	mu.Lock()
	status = "error: github.com/acme/app: github: GET /repos/acme/app: 401 Bad credentials ghp_SECRET123"
	mu.Unlock()
	failedAt := f.clk.Now()
	_, body := f.do("GET", "/api/v1/state", "", "")
	if strings.Contains(body, "SECRET") || strings.Contains(body, "Bad credentials") {
		t.Fatalf("raw error on the TV: %s", body)
	}
	f.clk.Add(5 * time.Minute)
	c := getState(t, f).Health.Components[0]
	if c.Status != protocol.HealthDegraded || c.Message != "GitHub sync failing" || !c.Since.Equal(failedAt) {
		t.Fatalf("failing: %+v (want since %v)", c, failedAt)
	}
	mu.Lock()
	status = "ok"
	mu.Unlock()
	if c := getState(t, f).Health.Components[0]; c.Status != protocol.HealthOK || c.Since != nil {
		t.Fatalf("recovered: %+v", c)
	}
}

// waitState reads stream states until cond holds.
func waitState(t *testing.T, ch chan string, what string, cond func(protocol.State) bool) protocol.State {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case <-deadline:
			t.Fatalf("stream: %s never arrived", what)
		default:
		}
		if st := next(t, ch); cond(st) {
			return st
		}
	}
}

func TestHealthChangePushedToStream(t *testing.T) {
	src := &healthSource{}
	src.set(protocol.HealthComponent{ID: "github", Name: "GitHub sync", Status: protocol.HealthOK})
	f := newFixtureWith(t, nil, func(o *Options) { o.Source = src })
	ch, _ := openStream(t, f.ts.URL+"/api/v1/stream")
	if st := next(t, ch); st.Health == nil || st.Health.Status != protocol.HealthOK {
		t.Fatalf("first: %+v", st.Health)
	}
	since := f.clk.Now()
	src.set(protocol.HealthComponent{ID: "github", Name: "GitHub sync", Status: protocol.HealthDegraded, Since: &since, Message: "GitHub rate limit reached"})
	waitState(t, ch, "degraded health", func(st protocol.State) bool {
		return st.Health != nil && st.Health.Status == protocol.HealthDegraded && st.Health.Components[0].Message == "GitHub rate limit reached"
	})
	src.set(protocol.HealthComponent{ID: "github", Name: "GitHub sync", Status: protocol.HealthOK})
	waitState(t, ch, "recovered health", func(st protocol.State) bool { return st.Health.Status == protocol.HealthOK })
}

func TestSetNoticesValidation(t *testing.T) {
	f := newFixture(t, nil)
	now := f.clk.Now()
	past := now.Add(-time.Minute)
	bad := map[string][]protocol.Notice{
		"severity":  {{ID: "a", Severity: "panic", Text: "x"}},
		"empty":     {{ID: "a", Severity: "info", Text: "   "}},
		"long":      {{ID: "a", Severity: "info", Text: strings.Repeat("x", protocol.MaxNoticeText+1)}},
		"newline":   {{ID: "a", Severity: "info", Text: "one\ntwo"}},
		"id":        {{ID: "has space", Severity: "info", Text: "x"}},
		"link":      {{ID: "a", Severity: "info", Text: "x", Link: "javascript:alert(1)"}},
		"link2":     {{ID: "a", Severity: "info", Text: "x", Link: "//evil.example/x"}},
		"duplicate": {{ID: "a", Severity: "info", Text: "x"}, {ID: "a", Severity: "info", Text: "y"}},
		"expiry":    {{ID: "a", Severity: "info", Text: "x", Start: now, Expires: &past}},
	}
	if err := f.srv.SetNotices([]protocol.Notice{{ID: "keep", Severity: "info", Text: "kept"}}); err != nil {
		t.Fatal(err)
	}
	for name, ns := range bad {
		if err := f.srv.SetNotices(ns); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if got := f.srv.Notices(); len(got) != 1 || got[0].ID != "keep" || !got[0].Start.Equal(now) {
		t.Fatalf("a refused call changed the notices: %+v", got)
	}
	ok := []protocol.Notice{{ID: "a", Severity: "info", Text: " ok ", Link: "/status"}, {ID: "b", Severity: "outage", Text: "x", Link: "https://status.example.com/"}}
	if err := f.srv.SetNotices(ok); err != nil {
		t.Fatal(err)
	}
	if got := f.srv.Notices(); got[0].Text != "ok" {
		t.Fatalf("not trimmed: %+v", got)
	}
}

func TestNoticesInStateAndStream(t *testing.T) {
	f := newFixture(t, nil)
	ch, _ := openStream(t, f.ts.URL+"/api/v1/stream")
	if st := next(t, ch); st.Notices != nil {
		t.Fatalf("notices at start: %+v", st.Notices)
	}
	now := f.clk.Now()
	exp := now.Add(time.Minute)
	later := now.Add(time.Hour)
	err := f.srv.SetNotices([]protocol.Notice{
		{ID: "info-1", Severity: protocol.NoticeInfo, Text: "New: Branch Line style", Start: now.Add(-time.Hour)},
		{ID: "maint", Severity: protocol.NoticeWarning, Text: "Maintenance at 5pm", Start: now, Expires: &exp},
		{ID: "out", Severity: protocol.NoticeOutage, Text: "GitHub is down", Start: now.Add(-time.Minute)},
		{ID: "future", Severity: protocol.NoticeOutage, Text: "Planned outage", Start: later},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Pushed at once, most severe first; the future one held back.
	st := waitState(t, ch, "notices", func(st protocol.State) bool { return len(st.Notices) > 0 })
	var ids []string
	for _, n := range st.Notices {
		ids = append(ids, n.ID)
	}
	if strings.Join(ids, ",") != "out,maint,info-1" {
		t.Fatalf("order: %v", ids)
	}
	// Expiry is pushed without another call.
	f.clk.Add(2 * time.Minute)
	waitState(t, ch, "expiry", func(st protocol.State) bool { return len(st.Notices) == 2 })
	// And a start time.
	f.clk.Add(time.Hour)
	st = waitState(t, ch, "start", func(st protocol.State) bool { return len(st.Notices) == 3 })
	if st.Notices[0].ID != "future" && st.Notices[1].ID != "future" {
		t.Fatalf("future notice: %+v", st.Notices)
	}
	if err := f.srv.SetNotices(nil); err != nil {
		t.Fatal(err)
	}
	waitState(t, ch, "cleared", func(st protocol.State) bool { return st.Notices == nil })
}

func TestAdminNotices(t *testing.T) {
	f := newFixture(t, nil)
	a := newAdmin(f)
	if code, _ := a.do("GET", "notices", "", false); code != 401 {
		t.Fatalf("before login: %d", code)
	}
	if code, _ := a.do("POST", "notices", `{"severity":"warning","text":"x"}`, true); code != 401 {
		t.Fatalf("post before login: %d", code)
	}
	a.do("POST", "login", `{"password":"hunter2"}`, true)
	if code, _ := a.do("POST", "notices", `{"severity":"warning","text":"Maintenance at 5pm"}`, false); code != 403 {
		t.Fatalf("post without CSRF header: %d", code)
	}
	for _, body := range []string{
		`{"severity":"meh","text":"x"}`,
		`{"severity":"info","text":""}`,
		`{"severity":"info","text":"x","link":"javascript:alert(1)"}`,
		`{"severity":"info","text":"x","id":"mine"}`,
		`{"severity":"info","text":"x","expires":"2001-01-01T00:00:00Z"}`,
	} {
		if code, resp := a.do("POST", "notices", body, true); code != 400 {
			t.Fatalf("%s: %d %s", body, code, resp)
		}
	}
	ch, _ := openStream(t, f.ts.URL+"/api/v1/stream")
	next(t, ch)
	exp := f.clk.Now().Add(30 * time.Minute).UTC().Format(time.RFC3339)
	code, body := a.do("POST", "notices", `{"severity":"warning","text":"Maintenance at 5pm","expires":"`+exp+`"}`, true)
	if code != 201 {
		t.Fatalf("post: %d %s", code, body)
	}
	var n protocol.Notice
	json.Unmarshal([]byte(body), &n)
	if !strings.HasPrefix(n.ID, "admin-") || n.Severity != "warning" || n.Expires == nil {
		t.Fatalf("created: %+v", n)
	}
	waitState(t, ch, "admin notice", func(st protocol.State) bool { return len(st.Notices) == 1 && st.Notices[0].ID == n.ID })
	f.srv.SetNotices([]protocol.Notice{{ID: "svc", Severity: "info", Text: "From the service"}})

	code, body = a.do("GET", "notices", "", false)
	var list struct {
		Notices []adminNotice `json:"notices"`
		CanEdit bool          `json:"can_edit"`
	}
	json.Unmarshal([]byte(body), &list)
	if code != 200 || !list.CanEdit || len(list.Notices) != 2 || list.Notices[0].Editable || !list.Notices[1].Editable || !list.Notices[1].Active {
		t.Fatalf("list: %d %s", code, body)
	}
	// The status route shows what the TVs show.
	if code, body := a.do("GET", "status", "", false); code != 200 || !strings.Contains(body, "Maintenance at 5pm") || !strings.Contains(body, "From the service") {
		t.Fatalf("status: %d %s", code, body)
	}
	// Kept by the store: a reload (restart) still has it.
	if err := f.srv.Reload(tctx); err != nil {
		t.Fatal(err)
	}
	if st := getState(t, f); len(st.Notices) != 2 {
		t.Fatalf("after reload: %+v", st.Notices)
	}

	if code, _ := a.do("DELETE", "notices/svc", "", true); code != 404 {
		t.Fatalf("deleting the embedder's notice: %d", code)
	}
	if code, _ := a.do("DELETE", "notices/"+n.ID, "", false); code != 403 {
		t.Fatalf("delete without CSRF header: %d", code)
	}
	if code, _ := a.do("DELETE", "notices/"+n.ID, "", true); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	waitState(t, ch, "admin notice gone", func(st protocol.State) bool { return len(st.Notices) == 1 && st.Notices[0].ID == "svc" })
	if code, _ := a.do("DELETE", "notices/"+n.ID, "", true); code != 404 {
		t.Fatalf("delete again: %d", code)
	}

	// A store without NoticeStore: listing works (the embedder's), writes are 404.
	f.srv.store = plainWrapper{f.store}
	if code, body := a.do("GET", "notices", "", false); code != 200 || !strings.Contains(body, `"can_edit":false`) {
		t.Fatalf("plain store list: %d %s", code, body)
	}
	if code, _ := a.do("POST", "notices", `{"severity":"info","text":"x"}`, true); code != 404 {
		t.Fatalf("plain store post: %d", code)
	}
}

func TestAdminNoticesLimitAndExpiredPruned(t *testing.T) {
	f := newFixture(t, nil)
	a := newAdmin(f)
	a.do("POST", "login", `{"password":"hunter2"}`, true)
	exp := f.clk.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)
	for i := range maxAdminNotices {
		body := `{"severity":"info","text":"n"}`
		if i == 0 {
			body = `{"severity":"info","text":"short-lived","expires":"` + exp + `"}`
		}
		if code, resp := a.do("POST", "notices", body, true); code != 201 {
			t.Fatalf("notice %d: %d %s", i, code, resp)
		}
	}
	if code, _ := a.do("POST", "notices", `{"severity":"info","text":"one too many"}`, true); code != 400 {
		t.Fatalf("over the limit: %d", code)
	}
	f.clk.Add(2 * time.Minute) // the first expires and is pruned on the next write
	if code, resp := a.do("POST", "notices", `{"severity":"info","text":"fits now"}`, true); code != 201 {
		t.Fatalf("after expiry: %d %s", code, resp)
	}
	saved, _ := f.store.Notices(tctx)
	for _, n := range saved {
		if n.Text == "short-lived" {
			t.Fatal("expired notice kept")
		}
	}
}

func TestHeaderPeopleDisplay(t *testing.T) {
	f := newFixture(t, nil)
	a := newAdmin(f)
	a.do("POST", "login", `{"password":"hunter2"}`, true)
	for v, want := range map[string]int{`""`: 200, `"people"`: 200, `"totals"`: 200, `"none"`: 200, `"total"`: 400, `"People"`: 400} {
		if code, body := a.do("PUT", "display", `{"style":"pipes","header_people":`+v+`}`, true); code != want {
			t.Errorf("header_people %s: %d %s", v, code, body)
		}
	}
	a.do("PUT", "display", `{"style":"pipes","header_people":"totals"}`, true)
	if st := getState(t, f); st.Display.HeaderPeople != "totals" {
		t.Fatalf("state display: %+v", st.Display)
	}
	// The default is left out of the JSON: existing installs keep each person's count.
	a.do("PUT", "display", `{"style":"pipes"}`, true)
	if _, body := f.do("GET", "/api/v1/state", "", ""); strings.Contains(body, "header_people") {
		t.Fatalf("default written out: %s", body)
	}
}

// display.os_marks: how the TV shows a session's operating system.
func TestOSMarksDisplay(t *testing.T) {
	f := newFixture(t, nil)
	a := newAdmin(f)
	a.do("POST", "login", `{"password":"hunter2"}`, true)
	for v, want := range map[string]int{`""`: 200, `"icons"`: 200, `"text"`: 200, `"none"`: 200, `"icon"`: 400, `"Text"`: 400, `true`: 400} {
		if code, body := a.do("PUT", "display", `{"style":"pipes","os_marks":`+v+`}`, true); code != want {
			t.Errorf("os_marks %s: %d %s", v, code, body)
		}
	}
	for _, v := range []string{"text", "none"} {
		a.do("PUT", "display", `{"style":"pipes","os_marks":"`+v+`"}`, true)
		if st := getState(t, f); st.Display.OSMarks != v {
			t.Fatalf("state display: %+v", st.Display)
		}
		if code, body := a.do("GET", "display", "", true); code != 200 || !strings.Contains(body, `"os_marks":"`+v+`"`) {
			t.Fatalf("GET display: %d %s", code, body)
		}
	}
	// Ledger keeps it beside its own fields.
	a.do("PUT", "display", `{"style":"ledger","theme":"light","os_marks":"text"}`, true)
	if d := getState(t, f).Display; d.Style != "ledger" || d.Theme != "light" || d.OSMarks != "text" {
		t.Fatalf("ledger with os_marks: %+v", d)
	}
	// A display saved without the field (before it existed) means the icons:
	// the field is left out of what the TV gets, which it draws as icons.
	a.do("PUT", "display", `{"style":"pipes"}`, true)
	if _, body := f.do("GET", "/api/v1/state", "", ""); strings.Contains(body, "os_marks") {
		t.Fatalf("default written out: %s", body)
	}
}

func TestOfflineAfterDisplay(t *testing.T) {
	f := newFixture(t, nil)
	a := newAdmin(f)
	a.do("POST", "login", `{"password":"hunter2"}`, true)
	for v, want := range map[string]int{"0": 200, "60": 200, "10": 200, "3600": 200, "5": 400, "3601": 400, "-1": 400} {
		if code, body := a.do("PUT", "display", `{"style":"pipes","offline_after":`+v+`}`, true); code != want {
			t.Errorf("offline_after %s: %d %s", v, code, body)
		}
	}
}

// State events carry an id that counts publishes, and pings carry the
// latest, so a TV can tell a quiet stream from one that missed a state.
func TestStreamIDsAndPingSeq(t *testing.T) {
	f := newFixture(t, nil)
	f.srv.pingEvery = 30 * time.Millisecond
	resp, err := http.Get(f.ts.URL + "/api/v1/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	ids, pings := []uint64{}, []uint64{}
	ping := false
	changed := false
	for sc.Scan() && len(pings) < 6 {
		line := sc.Text()
		switch {
		case line == "event: ping":
			ping = true
		case strings.HasPrefix(line, "id: "):
			var id uint64
			fmt.Sscan(strings.TrimPrefix(line, "id: "), &id)
			ids = append(ids, id)
		case ping && strings.HasPrefix(line, "data: "):
			var d struct {
				T   time.Time
				Seq uint64
			}
			json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &d)
			pings = append(pings, d.Seq)
			ping = false
			if !changed {
				changed = true
				f.srv.SetNotices([]protocol.Notice{{ID: "a", Severity: "info", Text: "hello"}})
			}
		}
	}
	if len(ids) < 2 || ids[len(ids)-1] <= ids[0] {
		t.Fatalf("state ids %v", ids)
	}
	if last := pings[len(pings)-1]; last != ids[len(ids)-1] {
		t.Fatalf("ping seq %v, state ids %v", pings, ids)
	}
}

// An embedder's health message that names a hidden repo (by id, owner/name,
// name or nickname) or a hidden branch is replaced with a neutral one;
// pkg/github's fixed phrases pass through.
func TestHealthMessageRespectsPrivacy(t *testing.T) {
	var mu sync.Mutex
	msg := ""
	pf := newPrivacyFixtureWith(t, func(o *Options) {
		o.Source = &fakeSource{}
		o.SourceHealth = func() []protocol.HealthComponent {
			mu.Lock()
			defer mu.Unlock()
			return []protocol.HealthComponent{{ID: "github", Name: "GitHub sync", Status: protocol.HealthDegraded, Message: msg}}
		}
	})
	pf.setPrivacy(Privacy{HiddenRepos: []string{repoSecret}, HiddenBranches: []string{"security/*"}})
	for _, tc := range []struct {
		msg     string
		neutral bool
	}{
		{"GitHub sync failing", false},
		{"GitHub App not installed on a repo", false},
		{"Can't sync github.com/acme/skunkworks", true},
		{"acme/Skunkworks: 404", true},
		{"skunkworks failed", true},
		{"Moonshot is failing", true},
		{"Moonshots are failing", false}, // a nickname only counts as a whole word
		{"branch security/cve-42 unreadable", true},
		{"branch feature/x unreadable", false},
		{"acme/app: 502", false},
	} {
		mu.Lock()
		msg = tc.msg
		mu.Unlock()
		st := getState(t, pf.fixture)
		got := st.Health.Components[0].Message
		if tc.neutral && got != "GitHub sync failing" || !tc.neutral && got != tc.msg {
			t.Errorf("%q: shown as %q", tc.msg, got)
		}
		_, body := pf.do("GET", "/api/v1/state", "", "")
		if tc.neutral && (strings.Contains(strings.ToLower(body), "skunkworks") || strings.Contains(body, "security/cve") || strings.Contains(body, "Moonshot")) {
			t.Errorf("%q: state leaks it: %s", tc.msg, body)
		}
	}
}

// display.style "ledger" and display.theme (Ledger's colours) are saved and
// reach the TV; the default theme is left out of the JSON.
func TestLedgerStyleAndTheme(t *testing.T) {
	f := newFixture(t, nil)
	a := newAdmin(f)
	a.do("POST", "login", `{"password":"hunter2"}`, true)
	for body, want := range map[string]int{
		`{"style":"ledger"}`:                 200,
		`{"style":"ledger","theme":"light"}`: 200,
		`{"style":"ledger","theme":"dark"}`:  200,
		`{"style":"rail","theme":"light"}`:   200, // kept for when the style changes back
		`{"style":"ledger","theme":"sepia"}`: 400,
		`{"style":"ledger","theme":"Light"}`: 400,
		`{"style":"plain"}`:                  400,
		`{"style":"Ledger"}`:                 400,
	} {
		if code, out := a.do("PUT", "display", body, true); code != want {
			t.Errorf("%s: %d %s", body, code, out)
		}
	}
	a.do("PUT", "display", `{"style":"ledger","theme":"light"}`, true)
	if st := getState(t, f); st.Display.Style != "ledger" || st.Display.Theme != "light" {
		t.Fatalf("state display: %+v", st.Display)
	}
	if code, out := a.do("GET", "display", "", true); code != 200 || !strings.Contains(out, `"theme":"light"`) {
		t.Fatalf("GET display: %d %s", code, out)
	}
	a.do("PUT", "display", `{"style":"ledger"}`, true)
	if _, body := f.do("GET", "/api/v1/state", "", ""); strings.Contains(body, `"theme"`) {
		t.Fatalf("default theme written out: %s", body)
	}
}
