package github

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// The facts behind the TV's markers (protocol/markers.go): labels,
// milestones, draft, review state and merge conflicts of open PRs. All of
// it comes from the read-only Pull requests permission the App already
// has: the open PR list carries labels, the milestone and the requested
// reviewers; GET /pulls/{n}/reviews and GET /pulls/{n} (mergeable_state)
// are read for the maxDetailPRs most recently updated PRs.

// openPR builds an open PR's protocol.PR. headAt is the head commit's date.
func (r *repoSync) openPR(p *ghPR, headAt time.Time, detail bool) (*protocol.PR, error) {
	out := &protocol.PR{Number: p.Number, Draft: p.Draft, Opened: p.CreatedAt.UTC(), Updated: p.UpdatedAt.UTC()}
	for _, l := range p.Labels {
		if l.Name == "" {
			continue
		}
		out.Labels = append(out.Labels, protocol.Label{Name: l.Name, Color: labelColor(l.Color)})
	}
	if p.Milestone != nil && p.Milestone.Number > 0 {
		out.Milestone = p.Milestone.Number
	}
	if !detail {
		return out, nil
	}
	var reviews []ghReview
	if err := getList(r.ctx, r.s.c, r.inst, fmt.Sprintf("%s/pulls/%d/reviews?per_page=100", r.prefix, p.Number), 3, true, r.tr, &reviews); err != nil {
		return nil, fmt.Errorf("PR #%d reviews: %w", p.Number, err)
	}
	var requested []string
	for _, u := range p.RequestedReviewers {
		requested = append(requested, strings.ToLower(u.Login))
	}
	var last time.Time
	out.Review, last = reviewState(reviews, requested, len(p.RequestedTeams) > 0)
	if !p.Draft && out.Review != protocol.ReviewApproved {
		w := p.CreatedAt
		for _, t := range []time.Time{last, headAt} {
			if t.After(w) {
				w = t
			}
		}
		out.WaitingSince = w.UTC()
	}
	d, err := getCached[ghPRDetail](r.ctx, r.s.c, r.inst, fmt.Sprintf("%s/pulls/%d", r.prefix, p.Number), r.tr)
	if err != nil {
		return nil, fmt.Errorf("PR #%d: %w", p.Number, err)
	}
	out.Conflict = d.MergeableState == "dirty"
	return out, nil
}

// reviewState works out where a PR's review stands from its reviews
// (oldest first, as GitHub lists them) and the reviewers asked now (lower
// case logins; teams: whether any team is asked). Each reviewer's latest
// approval or request for changes counts; a dismissal clears it, comments
// do not change it, and a reviewer asked again has not answered yet.
// Changes requested wins over approved, approved over requested. last is
// when the newest review of any kind was submitted.
func reviewState(reviews []ghReview, requested []string, teams bool) (protocol.Review, time.Time) {
	latest := map[string]string{}
	var last time.Time
	for _, rv := range reviews {
		if rv.SubmittedAt != nil && rv.SubmittedAt.After(last) {
			last = *rv.SubmittedAt
		}
		if rv.User == nil || rv.User.Login == "" {
			continue
		}
		who := strings.ToLower(rv.User.Login)
		switch rv.State {
		case "APPROVED", "CHANGES_REQUESTED":
			latest[who] = rv.State
		case "DISMISSED":
			delete(latest, who)
		}
	}
	for _, who := range requested {
		delete(latest, who)
	}
	approved := false
	for _, st := range latest {
		if st == "CHANGES_REQUESTED" {
			return protocol.ReviewChanges, last
		}
		approved = true
	}
	switch {
	case approved:
		return protocol.ReviewApproved, last
	case len(requested) > 0 || teams:
		return protocol.ReviewRequested, last
	}
	return protocol.ReviewNone, last
}

// labelColor turns GitHub's "rrggbb" into "#rrggbb", or "" when it is not
// six hex digits.
func labelColor(c string) string {
	c = strings.ToLower(strings.TrimPrefix(c, "#"))
	if len(c) != 6 {
		return ""
	}
	for i := 0; i < 6; i++ {
		if !('0' <= c[i] && c[i] <= '9' || 'a' <= c[i] && c[i] <= 'f') {
			return ""
		}
	}
	return "#" + c
}

// addMilestone adds m to ms unless it is there; it keeps at most
// maxMilestones (sortMilestones decides which, later).
func addMilestone(ms []protocol.Milestone, m *ghMilestone) []protocol.Milestone {
	for _, x := range ms {
		if x.Number == m.Number {
			return ms
		}
	}
	pm := protocol.Milestone{Number: m.Number, Title: m.Title, Open: m.OpenIssues, Closed: m.ClosedIssues, State: m.State}
	if pm.State != "closed" {
		pm.State = "open"
	}
	if m.DueOn != nil {
		pm.Due = m.DueOn.UTC()
	}
	return append(ms, pm)
}

// sortMilestones orders milestones soonest due first (no due date last,
// then by number) and keeps maxMilestones.
func sortMilestones(ms []protocol.Milestone) []protocol.Milestone {
	sort.Slice(ms, func(i, j int) bool {
		a, b := ms[i], ms[j]
		if a.Due.IsZero() != b.Due.IsZero() {
			return !a.Due.IsZero()
		}
		if !a.Due.Equal(b.Due) {
			return a.Due.Before(b.Due)
		}
		return a.Number < b.Number
	})
	if len(ms) > maxMilestones {
		ms = ms[:maxMilestones]
	}
	return ms
}
