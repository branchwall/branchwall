package github

import (
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

func TestReviewState(t *testing.T) {
	at := func(h int) *time.Time { v := testNow.Add(time.Duration(h) * time.Hour); return &v }
	rv := func(who, st string, h int) ghReview {
		r := ghReview{State: st, SubmittedAt: at(h)}
		r.User = &struct {
			Login string `json:"login"`
		}{who}
		return r
	}
	cases := []struct {
		name      string
		reviews   []ghReview
		requested []string
		teams     bool
		want      protocol.Review
	}{
		{"nothing", nil, nil, false, protocol.ReviewNone},
		{"asked", nil, []string{"bob"}, false, protocol.ReviewRequested},
		{"team asked", nil, nil, true, protocol.ReviewRequested},
		{"comment only", []ghReview{rv("bob", "COMMENTED", 1)}, nil, false, protocol.ReviewNone},
		{"approved", []ghReview{rv("bob", "APPROVED", 1)}, nil, false, protocol.ReviewApproved},
		{"approved, other asked", []ghReview{rv("bob", "APPROVED", 1)}, []string{"carol"}, false, protocol.ReviewApproved},
		{"changes", []ghReview{rv("bob", "APPROVED", 1), rv("carol", "CHANGES_REQUESTED", 2)}, nil, false, protocol.ReviewChanges},
		{"changes then approved", []ghReview{rv("bob", "CHANGES_REQUESTED", 1), rv("bob", "APPROVED", 2)}, nil, false, protocol.ReviewApproved},
		{"approved then changes", []ghReview{rv("bob", "APPROVED", 1), rv("bob", "CHANGES_REQUESTED", 2)}, nil, false, protocol.ReviewChanges},
		{"changes, comment after", []ghReview{rv("bob", "CHANGES_REQUESTED", 1), rv("bob", "COMMENTED", 2)}, nil, false, protocol.ReviewChanges},
		{"changes dismissed", []ghReview{rv("bob", "CHANGES_REQUESTED", 1), rv("bob", "DISMISSED", 2)}, nil, false, protocol.ReviewNone},
		{"changes, asked again", []ghReview{rv("Bob", "CHANGES_REQUESTED", 1)}, []string{"bob"}, false, protocol.ReviewRequested},
		{"pending ignored", []ghReview{rv("bob", "PENDING", 1)}, nil, false, protocol.ReviewNone},
		{"ghost user", []ghReview{{State: "APPROVED", SubmittedAt: at(1)}}, nil, false, protocol.ReviewNone},
	}
	for _, c := range cases {
		got, last := reviewState(c.reviews, c.requested, c.teams)
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if len(c.reviews) > 0 && !last.Equal(*c.reviews[len(c.reviews)-1].SubmittedAt) {
			t.Errorf("%s: last review %v", c.name, last)
		}
	}
}

func TestLabelColor(t *testing.T) {
	for in, want := range map[string]string{"D93F0B": "#d93f0b", "#0e8a16": "#0e8a16", "fff": "", "": "", "zzzzzz": ""} {
		if got := labelColor(in); got != want {
			t.Errorf("labelColor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMilestones(t *testing.T) {
	due := func(d int) *time.Time { v := testNow.AddDate(0, 0, d); return &v }
	var ms []protocol.Milestone
	ms = addMilestone(ms, &ghMilestone{Number: 5, Title: "later", DueOn: due(20)})
	ms = addMilestone(ms, &ghMilestone{Number: 2, Title: "undated"})
	ms = addMilestone(ms, &ghMilestone{Number: 7, Title: "soon", DueOn: due(2), State: "closed"})
	ms = addMilestone(ms, &ghMilestone{Number: 5, Title: "dup"})
	ms = sortMilestones(ms)
	if len(ms) != 3 || ms[0].Number != 7 || ms[1].Number != 5 || ms[2].Number != 2 || ms[0].State != "closed" || ms[2].State != "open" {
		t.Fatalf("%+v", ms)
	}
	for i := 0; i < maxMilestones+5; i++ {
		ms = addMilestone(ms, &ghMilestone{Number: 100 + i, DueOn: due(i)})
	}
	if ms = sortMilestones(ms); len(ms) != maxMilestones {
		t.Fatalf("kept %d", len(ms))
	}
}

// TestOpenPRWithoutDetail: a PR past maxDetailPRs keeps its labels and
// milestone but has no review state or conflict.
func TestOpenPRWithoutDetail(t *testing.T) {
	r := &repoSync{}
	p := &ghPR{Number: 9, Draft: true, CreatedAt: testNow, UpdatedAt: testNow,
		Labels: []ghLabel{{Name: "x", Color: "bad"}, {Name: ""}}, Milestone: &ghMilestone{Number: 4}}
	got, err := r.openPR(p, testNow, false)
	if err != nil || got.Review != "" || got.Conflict || got.Milestone != 4 || len(got.Labels) != 1 || got.Labels[0].Color != "" || !got.WaitingSince.IsZero() {
		t.Fatalf("%+v %v", got, err)
	}
}
