package server

import (
	"slices"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Markers (protocol/markers.go): the server applies the display's marker
// settings and its own Limits.Markers while it builds the state, so a TV
// gets only the labels it shows and nothing for a kind it may not draw.

// markerView is the display's marker settings, ready to apply to repos.
type markerView struct {
	on                   map[protocol.MarkerKind]bool
	show, hide, blocking protocol.LabelMatcher
	maxLabels            int
}

// allowedMarkers turns Limits.Markers into a set: nil allows every kind.
func allowedMarkers(l []protocol.MarkerKind) map[protocol.MarkerKind]bool {
	out := make(map[protocol.MarkerKind]bool, len(protocol.MarkerKinds))
	for _, k := range protocol.MarkerKinds {
		out[k] = l == nil || slices.Contains(l, k)
	}
	return out
}

// SetMarkerKinds changes which marker kinds the TV may draw, as
// Limits.Markers does at start (nil: every kind; empty: none), for example
// when a workspace changes plan. TVs get a new state straight away.
func (s *Server) SetMarkerKinds(kinds []protocol.MarkerKind) {
	m := allowedMarkers(kinds)
	s.markers.Store(&m)
	s.changed()
}

// MarkerKinds returns the marker kinds the TV may draw now.
func (s *Server) MarkerKinds() []protocol.MarkerKind {
	m := *s.markers.Load()
	var out []protocol.MarkerKind
	for _, k := range protocol.MarkerKinds {
		if m[k] {
			out = append(out, k)
		}
	}
	return out
}

// effectiveMarkers returns the display's marker settings as the TV gets
// them, with the kinds the server does not allow added to Off (in
// protocol.MarkerKinds order), and the view that applies them. d may be
// nil; the result is nil when it is and everything is allowed.
func effectiveMarkers(d *protocol.MarkerDisplay, allowed map[protocol.MarkerKind]bool) (*protocol.MarkerDisplay, *markerView) {
	var out *protocol.MarkerDisplay
	if d != nil {
		c := *d
		out = &c
	}
	var off []protocol.MarkerKind
	for _, k := range protocol.MarkerKinds {
		if !allowed[k] || !out.MarkerOn(k) {
			off = append(off, k)
		}
	}
	if out == nil && len(off) > 0 {
		out = &protocol.MarkerDisplay{}
	}
	if out != nil {
		out.Off = off
	}
	mv := &markerView{on: map[protocol.MarkerKind]bool{}, maxLabels: protocol.DefaultMaxLabels}
	for _, k := range protocol.MarkerKinds {
		mv.on[k] = !slices.Contains(off, k)
	}
	blocked := protocol.DefaultBlockedLabels
	if out != nil {
		mv.show = protocol.NewLabelMatcher(out.Labels)
		mv.hide = protocol.NewLabelMatcher(out.HideLabels)
		if len(out.BlockedLabels) > 0 {
			blocked = out.BlockedLabels
		}
		if out.MaxLabels > 0 {
			mv.maxLabels = min(out.MaxLabels, protocol.MaxMaxLabels)
		}
	}
	mv.blocking = protocol.NewLabelMatcher(blocked)
	return out, mv
}

// labelShown: the label passes the display's include and exclude lists.
func (mv *markerView) labelShown(name string) bool {
	if mv.hide.Match(name) {
		return false
	}
	return len(mv.show) == 0 || mv.show.Match(name)
}

// apply returns g with the markers applied: labels filtered and capped,
// Blocked worked out from every label, and the facts of kinds that are off
// left out. Slices are copied before they change: g may share them with
// the source.
func (mv *markerView) apply(g protocol.RepoGit) protocol.RepoGit {
	if !mv.on[protocol.MarkerMilestone] {
		g.Milestones = nil
	}
	if !mv.on[protocol.MarkerRelease] && slices.ContainsFunc(g.Tags, func(t protocol.Tag) bool { return t.Release || t.Prerelease }) {
		ts := slices.Clone(g.Tags)
		for i := range ts {
			ts[i].Release, ts[i].Prerelease = false, false
		}
		g.Tags = ts
	}
	if !slices.ContainsFunc(g.Branches, func(b protocol.Branch) bool { return b.PR != nil }) {
		return g
	}
	bs := slices.Clone(g.Branches)
	for i := range bs {
		if bs[i].PR == nil {
			continue
		}
		pr := *bs[i].PR
		if mv.on[protocol.MarkerBlocked] {
			pr.Blocked = slices.ContainsFunc(pr.Labels, func(l protocol.Label) bool { return mv.blocking.Match(l.Name) })
		} else {
			pr.Blocked = false
		}
		var labels []protocol.Label
		if mv.on[protocol.MarkerLabels] {
			for _, l := range pr.Labels {
				if len(labels) < mv.maxLabels && mv.labelShown(l.Name) {
					labels = append(labels, l)
				}
			}
		}
		pr.Labels = labels
		if !mv.on[protocol.MarkerMilestone] {
			pr.Milestone = 0
		}
		if !mv.on[protocol.MarkerReview] {
			pr.Review = ""
			pr.WaitingSince = time.Time{}
		}
		if !mv.on[protocol.MarkerConflict] {
			pr.Conflict = false
		}
		bs[i].PR = &pr
	}
	g.Branches = bs
	return g
}
