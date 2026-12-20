package server

import (
	"slices"
	"sort"
	"strings"

	"github.com/branchwall/branchwall/pkg/protocol"
)

const tickerInState = 30

func repoName(id string) string {
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		return id[i+1:]
	}
	return id
}

// buildState assembles the TV's State from settings, the repo source (or a
// minimal picture from agent sessions) and the live sessions, with the
// privacy settings applied (privacy.go): nothing they hide is in it. It is
// the state of all repos; buildView builds a view's.
func (s *Server) buildState() protocol.State { return s.buildView("") }

// buildView builds the state of one view ("" for all repos): only that
// view's lanes, the sessions in its repos and the ticker lines about them,
// no odd jobs; State.People stays the whole workspace's (views.go). A view
// that does not exist gets unknownViewState.
func (s *Server) buildView(view string) protocol.State {
	now := s.now().UTC()
	sn := s.snap.Load()
	var inView map[string]bool // nil: all repos
	if view != "" {
		var ok bool
		if inView, ok = sn.views[view]; !ok {
			return s.unknownViewState(view)
		}
	}
	st := protocol.State{
		V:           protocol.Version,
		GeneratedAt: now,
		Display:     sn.tvDisplay(),
		People:      make(map[string]protocol.Person, len(sn.people)),
		Repos:       make([]protocol.RepoView, 0, len(sn.repos)),
		OddJobs:     []protocol.Session{},
		Events:      []protocol.TickerEvent{},
		Packs:       sn.packRefs,
		Health:      s.health(now),
		Notices:     s.activeNotices(now),
		View:        view,
	}
	var mv *markerView
	st.Display.Markers, mv = effectiveMarkers(st.Display.Markers, *s.markers.Load())
	pv := sn.privacy
	shown := make(map[string]shownPerson, len(sn.people))
	show := func(id string) shownPerson {
		sp, ok := shown[id]
		if !ok {
			sp = s.showPerson(sn, id)
			shown[id] = sp
		}
		return sp
	}
	for id := range sn.people {
		if sp := show(id); !sp.hidden {
			st.People[sp.key] = sp.person
		}
	}

	byRepo := map[string][]protocol.Session{}
	for _, live := range s.engine.Live() {
		sp := show(live.Person)
		if live.Hidden || sp.hidden || pv.hiddenRepos[live.Repo] || (live.Repo == "" && pv.folderHidden(live.Folder)) {
			continue
		}
		ses := live.Session
		ses.Worker = sn.workerFor(ses.Person, live.Token, ses.Agent)
		if sp.mode == ModeName {
			if ses.Name == "" {
				ses.Name = sn.tokenName[live.Token]
			}
		} else {
			// A worker name could name the person; the mode decides the tag.
			ses.Name = ""
		}
		if _, ok := st.People[sp.key]; !ok {
			st.People[sp.key] = sp.person // someone not in the settings (yet)
		}
		ses.Person = sp.key
		if inView != nil && !inView[ses.Repo] {
			continue // another view's repo, or an odd job: those show on all repos only
		}
		switch {
		case ses.Repo != "":
			if _, ok := sn.repoSet[ses.Repo]; ok {
				byRepo[ses.Repo] = append(byRepo[ses.Repo], ses)
			}
			// A repo dropped from the list since: the session is hidden.
		default:
			if ses.Branch != "" && pv.branchHidden(ses.Branch) {
				ses.Branch = s.privateBranch("", ses.Branch)
			}
			st.OddJobs = append(st.OddJobs, ses)
		}
	}

	trunks := map[string]string{}
	for _, rc := range sn.repos {
		if pv.hiddenRepos[rc.ID] || (inView != nil && !inView[rc.ID]) {
			continue
		}
		var g protocol.RepoGit
		ok := false
		if s.source != nil {
			g, ok = s.source.Snapshot(rc.ID)
		}
		if !ok {
			g = protocol.RepoGit{ID: rc.ID, Name: repoName(rc.ID), Trunk: "main", Updated: now}
		}
		if rc.Trunk != "" {
			g.Trunk = rc.Trunk
		}
		g = mv.apply(visibleNames(g))
		sessions := byRepo[rc.ID]
		g.Branches = withAgentBranches(g, sessions)
		if g.Commits == nil {
			g.Commits = []protocol.Commit{}
		}
		if g.Tags == nil {
			g.Tags = []protocol.Tag{}
		}
		if sessions == nil {
			sessions = []protocol.Session{}
		}
		nick := rc.Nick
		if nick == "" {
			nick = g.Name
		}
		rv := protocol.RepoView{RepoGit: g, Nick: nick, MaxBranches: rc.MaxBranches, Sessions: sessions}
		s.privateRepo(pv, &rv)
		trunks[rc.ID] = g.Trunk
		st.Repos = append(st.Repos, rv)
	}
	// Lines left out by the privacy settings make room for older ones.
	evs := s.recentTicker(s.limits.TickerKeep)
	if inView != nil {
		// Lines about the view's repos only: not other repos' and not
		// odd jobs' (which have no repo).
		kept := evs[:0]
		for _, ev := range evs {
			if inView[ev.Repo] {
				kept = append(kept, ev)
			}
		}
		evs = kept
	}
	st.Events = s.privateTicker(sn, evs, trunks)
	if len(st.Events) > tickerInState {
		st.Events = st.Events[:tickerInState]
	}
	return st
}

// tvDisplay is the display settings as the TV gets them: choices that
// name a pack no longer installed fall back (the TV then uses the agent's
// default worker and the built-in scene).
func (sn *snapshot) tvDisplay() protocol.Display {
	d := sn.display
	if d.Scene != "" && !sn.packs.validScene(d.Scene) {
		d.Scene = ""
	}
	if len(d.Workers) > 0 {
		w := make(map[protocol.Agent]string, len(d.Workers))
		for a, x := range d.Workers {
			if sn.packs.validWorker(x) {
				w[a] = x
			}
		}
		d.Workers = w
	}
	return d
}

// visibleNames returns g with bidi controls and zero-width characters
// taken out of its branch and tag names (git allows them; on the TV they
// could make one branch read as another). Slices are copied only when
// something changes: g may share them with the source.
func visibleNames(g protocol.RepoGit) protocol.RepoGit {
	clean := protocol.StripInvisible
	g.Name, g.Trunk = clean(g.Name), clean(g.Trunk)
	if g.Develop != nil && clean(g.Develop.Name) != g.Develop.Name {
		d := *g.Develop
		d.Name = clean(d.Name)
		g.Develop = &d
	}
	if slices.ContainsFunc(g.Branches, func(b protocol.Branch) bool { return clean(b.Name) != b.Name || clean(b.Base) != b.Base }) {
		bs := slices.Clone(g.Branches)
		for i := range bs {
			bs[i].Name, bs[i].Base = clean(bs[i].Name), clean(bs[i].Base)
		}
		g.Branches = bs
	}
	if slices.ContainsFunc(g.Commits, func(c protocol.Commit) bool { return clean(c.Branch) != c.Branch }) {
		cs := slices.Clone(g.Commits)
		for i := range cs {
			cs[i].Branch = clean(cs[i].Branch)
		}
		g.Commits = cs
	}
	if slices.ContainsFunc(g.Tags, func(t protocol.Tag) bool { return clean(t.Name) != t.Name }) {
		ts := slices.Clone(g.Tags)
		for i := range ts {
			ts[i].Name = clean(ts[i].Name)
		}
		g.Tags = ts
	}
	labelDirty := func(b protocol.Branch) bool {
		return b.PR != nil && slices.ContainsFunc(b.PR.Labels, func(l protocol.Label) bool { return clean(l.Name) != l.Name })
	}
	if slices.ContainsFunc(g.Branches, labelDirty) {
		bs := slices.Clone(g.Branches)
		for i := range bs {
			if labelDirty(bs[i]) {
				pr := *bs[i].PR
				pr.Labels = slices.Clone(pr.Labels)
				for k := range pr.Labels {
					pr.Labels[k].Name = clean(pr.Labels[k].Name)
				}
				bs[i].PR = &pr
			}
		}
		g.Branches = bs
	}
	if slices.ContainsFunc(g.Milestones, func(m protocol.Milestone) bool { return clean(m.Title) != m.Title }) {
		ms := slices.Clone(g.Milestones)
		for i := range ms {
			ms[i].Title = clean(ms[i].Title)
		}
		g.Milestones = ms
	}
	if g.Release != nil && clean(g.Release.Tag) != g.Release.Tag {
		r := *g.Release
		r.Tag = clean(r.Tag)
		g.Release = &r
	}
	return g
}

// withAgentBranches returns g's branches plus one unpushed branch for each
// branch a live session is on that the repo picture does not know about.
func withAgentBranches(g protocol.RepoGit, sessions []protocol.Session) []protocol.Branch {
	out := make([]protocol.Branch, 0, len(g.Branches)+len(sessions))
	out = append(out, g.Branches...)
	known := map[string]int{g.Trunk: -1}
	if g.Develop != nil {
		known[g.Develop.Name] = -1
	}
	for i, b := range out {
		known[b.Name] = i
	}
	added := map[string]int{}
	for _, ses := range sessions {
		if ses.Branch == "" {
			continue
		}
		if _, ok := known[ses.Branch]; ok {
			continue
		}
		if i, ok := added[ses.Branch]; ok {
			if ses.LastEvent.After(out[i].LastAt) {
				out[i].LastAt = ses.LastEvent
			}
			continue
		}
		added[ses.Branch] = len(out)
		out = append(out, protocol.Branch{
			Name: ses.Branch, Base: g.Trunk, Pushed: false, LastAt: ses.LastEvent,
		})
	}
	// Agent-only branches in a stable order after the known ones.
	tail := out[len(g.Branches):]
	sort.SliceStable(tail, func(i, j int) bool { return tail[i].Name < tail[j].Name })
	return out
}
