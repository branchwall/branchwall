package server

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

func markersRepo() protocol.RepoGit {
	due := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	return protocol.RepoGit{
		ID: repoApp, Name: "app", Trunk: "main",
		Commits: []protocol.Commit{{SHA: "c000001", At: at}},
		Tags:    []protocol.Tag{{Name: "v1.0.0", SHA: "c000001", At: at, Release: true, Prerelease: true}},
		Branches: []protocol.Branch{
			{Name: "feat/pay", Base: "main", Pushed: true, LastAt: at, PR: &protocol.PR{Number: 7,
				Labels: []protocol.Label{
					{Name: "priority: high", Color: "#d93f0b"}, {Name: "Blocked", Color: "#000000"},
					{Name: "security", Color: "#ff0000"}, {Name: "priority:low", Color: "#00ff00"}, {Name: "ux", Color: "#0000ff"},
				},
				Milestone: 3, Review: protocol.ReviewRequested, Conflict: true, Opened: at, Updated: at, WaitingSince: at}},
			{Name: "fix/x", Base: "main", Pushed: true, LastAt: at},
		},
		Milestones: []protocol.Milestone{{Number: 3, Title: "v1.1", Due: due, Open: 2, Closed: 5, State: "open"}},
	}
}

func TestEffectiveMarkers(t *testing.T) {
	all := allowedMarkers(nil)
	if d, mv := effectiveMarkers(nil, all); d != nil || !mv.on[protocol.MarkerWIP] || mv.maxLabels != protocol.DefaultMaxLabels {
		t.Fatalf("defaults: %+v %+v", d, mv)
	}
	// The server allows two kinds: the rest are off, whatever the display says.
	some := allowedMarkers([]protocol.MarkerKind{protocol.MarkerLabels, protocol.MarkerReview})
	d, mv := effectiveMarkers(nil, some)
	if d == nil || len(d.Off) != len(protocol.MarkerKinds)-2 || slices.Contains(d.Off, protocol.MarkerLabels) || !mv.on[protocol.MarkerReview] || mv.on[protocol.MarkerMilestone] {
		t.Fatalf("limited: %+v", d)
	}
	// The display turns one more off; its own settings carry through and
	// the saved value is not changed.
	saved := &protocol.MarkerDisplay{Off: []protocol.MarkerKind{protocol.MarkerReview}, MaxLabels: 9, StaleDays: 3}
	d, mv = effectiveMarkers(saved, some)
	if mv.on[protocol.MarkerReview] || !mv.on[protocol.MarkerLabels] || d.StaleDays != 3 || mv.maxLabels != protocol.MaxMaxLabels {
		t.Fatalf("display: %+v %+v", d, mv)
	}
	if len(saved.Off) != 1 {
		t.Fatal("effectiveMarkers changed the saved settings")
	}
	// Nothing allowed.
	if d, _ := effectiveMarkers(nil, allowedMarkers([]protocol.MarkerKind{})); len(d.Off) != len(protocol.MarkerKinds) {
		t.Fatalf("none allowed: %+v", d)
	}
}

func TestMarkerLabelFilter(t *testing.T) {
	names := func(g protocol.RepoGit) []string {
		var out []string
		for _, l := range g.Branches[0].PR.Labels {
			out = append(out, l.Name)
		}
		return out
	}
	cases := []struct {
		name    string
		d       *protocol.MarkerDisplay
		want    []string
		blocked bool
	}{
		{"default: first two", nil, []string{"priority: high", "Blocked"}, true},
		{"max 4", &protocol.MarkerDisplay{MaxLabels: 4}, []string{"priority: high", "Blocked", "security", "priority:low"}, true},
		{"include pattern", &protocol.MarkerDisplay{Labels: []string{"PRIORITY:*"}, MaxLabels: 4}, []string{"priority: high", "priority:low"}, true},
		{"exclude wins", &protocol.MarkerDisplay{Labels: []string{"priority*", "security"}, HideLabels: []string{"*low"}, MaxLabels: 4}, []string{"priority: high", "security"}, true},
		{"single char", &protocol.MarkerDisplay{Labels: []string{"u?"}}, []string{"ux"}, true},
		{"hidden blocking label still blocks", &protocol.MarkerDisplay{HideLabels: []string{"blocked"}}, []string{"priority: high", "security"}, true},
		{"own blocking labels", &protocol.MarkerDisplay{BlockedLabels: []string{"needs-*"}}, []string{"priority: high", "Blocked"}, false},
		{"labels off", &protocol.MarkerDisplay{Off: []protocol.MarkerKind{protocol.MarkerLabels}}, nil, true},
		{"blocked off", &protocol.MarkerDisplay{Off: []protocol.MarkerKind{protocol.MarkerBlocked}}, []string{"priority: high", "Blocked"}, false},
	}
	for _, c := range cases {
		in := markersRepo()
		before := jsonString(in)
		_, mv := effectiveMarkers(c.d, allowedMarkers(nil))
		g := mv.apply(in)
		if got := names(g); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: labels %q, want %q", c.name, got, c.want)
		}
		if g.Branches[0].PR.Blocked != c.blocked {
			t.Errorf("%s: blocked %v", c.name, g.Branches[0].PR.Blocked)
		}
		if jsonString(in) != before {
			t.Errorf("%s: apply changed its input (the source's copy)", c.name)
		}
	}
}

func TestMarkerKindsOffStripFacts(t *testing.T) {
	_, mv := effectiveMarkers(&protocol.MarkerDisplay{Off: []protocol.MarkerKind{protocol.MarkerMilestone, protocol.MarkerRelease, protocol.MarkerReview, protocol.MarkerConflict}}, allowedMarkers(nil))
	g := mv.apply(markersRepo())
	pr := g.Branches[0].PR
	if g.Milestones != nil || pr.Milestone != 0 || pr.Review != "" || !pr.WaitingSince.IsZero() || pr.Conflict || g.Tags[0].Release || g.Tags[0].Prerelease {
		t.Fatalf("facts left in: %s", jsonString(g))
	}
	if pr.Number != 7 || pr.Opened.IsZero() || len(pr.Labels) != 2 {
		t.Fatalf("too much taken out: %s", jsonString(g))
	}
	// Everything on: nothing taken out but the labels past the cap.
	_, mv = effectiveMarkers(nil, allowedMarkers(nil))
	g = mv.apply(markersRepo())
	pr = g.Branches[0].PR
	if len(g.Milestones) != 1 || pr.Milestone != 3 || pr.Review != protocol.ReviewRequested || !pr.Conflict || !g.Tags[0].Release {
		t.Fatalf("facts missing: %s", jsonString(g))
	}
}

func TestMarkerDisplayValidate(t *testing.T) {
	ok := []*protocol.MarkerDisplay{nil, {}, {Off: []protocol.MarkerKind{"wip"}, Labels: []string{"priority:*"}, MaxLabels: 4, Milestone: "next", StaleDays: 365, WIPLimit: 99}}
	for _, d := range ok {
		if err := d.Validate(); err != nil {
			t.Errorf("%+v: %v", d, err)
		}
	}
	bad := []*protocol.MarkerDisplay{
		{Off: []protocol.MarkerKind{"nope"}}, {MaxLabels: 5}, {MaxLabels: -1}, {Milestone: "last"},
		{StaleDays: 366}, {WIPLimit: 100}, {Labels: []string{""}}, {HideLabels: []string{"a\nb"}},
		{BlockedLabels: []string{strings.Repeat("x", 101)}}, {Labels: make([]string, 21)},
	}
	for _, d := range bad {
		if err := d.Validate(); err == nil {
			t.Errorf("accepted %+v", d)
		}
	}
	if !protocol.MatchLabel("priority:*", "Priority: High") || protocol.MatchLabel("prio", "priority") || !protocol.MatchLabel("a.b", "a.b") || protocol.MatchLabel("a.b", "axb") {
		t.Error("MatchLabel")
	}
}

// TestStateMarkers: the state carries the filtered markers, the display
// lists what is off, and a server that allows fewer kinds says so in the
// state, the stream and the settings API.
func TestStateMarkers(t *testing.T) {
	src := &benchSource{repos: map[string]protocol.RepoGit{repoApp: markersRepo()}}
	f := newFixtureWith(t, nil, func(o *Options) {
		o.Source = src
		o.Limits.Markers = []protocol.MarkerKind{protocol.MarkerLabels, protocol.MarkerMilestone}
	})
	if err := f.store.SetRepos(tctx, []RepoConfig{{ID: repoApp}}); err != nil {
		t.Fatal(err)
	}
	f.srv.settingsChanged()
	admin := newAdmin(f)
	if code, body := admin.do("POST", "login", `{"password":"hunter2"}`, true); code != 204 && code != 200 {
		t.Fatalf("login: %d %s", code, body)
	}
	d := DefaultDisplay()
	d.Markers = &protocol.MarkerDisplay{Labels: []string{"priority*"}, Milestone: "next"}
	b, _ := json.Marshal(d)
	if code, body := admin.do("PUT", "display", string(b), true); code != 200 {
		t.Fatalf("put display: %d %s", code, body)
	}
	if code, body := admin.do("PUT", "display", `{"style":"pipes","markers":{"max_labels":7}}`, true); code != 400 || !strings.Contains(body, "max_labels") {
		t.Fatalf("bad markers accepted: %d %s", code, body)
	}

	_, body := f.do("GET", "/api/v1/state", "", "")
	var st protocol.State
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		t.Fatal(err)
	}
	m := st.Display.Markers
	if m == nil || m.Milestone != "next" || slices.Contains(m.Off, protocol.MarkerLabels) || !slices.Contains(m.Off, protocol.MarkerReview) || !slices.Contains(m.Off, protocol.MarkerWIP) {
		t.Fatalf("display.markers: %+v", m)
	}
	r := st.Repos[0]
	pr := r.Branches[0].PR
	if len(pr.Labels) != 2 || pr.Labels[1].Name != "priority:low" || pr.Review != "" || pr.Conflict || pr.Blocked || r.Tags[0].Release || len(r.Milestones) != 1 || pr.Milestone != 3 {
		t.Fatalf("repo: %s", jsonString(r))
	}

	// The settings page learns which kinds this server allows.
	code, body := admin.do("GET", "me", "", true)
	if code != 200 || !strings.Contains(body, `"markers":["milestone","labels"]`) {
		t.Fatalf("GET me: %d %s", code, body)
	}

	// A plan change: every kind allowed again.
	f.srv.SetMarkerKinds(nil)
	_, body = f.do("GET", "/api/v1/state", "", "")
	st = protocol.State{}
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		t.Fatal(err)
	}
	if pr := st.Repos[0].Branches[0].PR; pr.Review != protocol.ReviewRequested || !pr.Conflict || !pr.Blocked || len(st.Display.Markers.Off) != 0 {
		t.Fatalf("after SetMarkerKinds(nil): %s", jsonString(st.Repos[0]))
	}
}

// TestHiddenBranchLosesLabels: a hidden branch's labels and milestone
// could name its PR, so they go with its number.
func TestHiddenBranchLosesLabels(t *testing.T) {
	src := &benchSource{repos: map[string]protocol.RepoGit{repoApp: markersRepo()}}
	pf := newPrivacyFixtureWith(t, func(o *Options) { o.Source = src })
	pf.setPrivacy(Privacy{HiddenBranches: []string{"feat/*"}})
	_, body := pf.do("GET", "/api/v1/state", "", "")
	var st protocol.State
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		t.Fatal(err)
	}
	for _, r := range st.Repos {
		for _, b := range r.Branches {
			if b.PR != nil && (len(b.PR.Labels) > 0 || b.PR.Milestone != 0 || b.PR.Number != 0) {
				t.Fatalf("hidden branch keeps PR details: %s", jsonString(b))
			}
		}
	}
	if strings.Contains(body, "priority") {
		t.Fatal("a hidden branch's label reached the TV")
	}
}

func jsonString(v any) string { b, _ := json.Marshal(v); return string(b) }
