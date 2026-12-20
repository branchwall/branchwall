package protocol

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ============================================================ markers
//
// Markers are the project-management signs the TV draws on top of the git
// picture: milestone signposts and release stations on the trunk, label
// badges and review states on branches, and a work-in-progress sign per
// lane. The facts come from data the GitHub source already reads with its
// read-only permissions (RepoGit.Milestones, PR.Labels, PR.Review, ...);
// Display.Markers says which kinds the TV draws and how. A server can
// allow fewer kinds than these (server.Limits.Markers), for example to
// offer some on a higher plan; the kinds it does not allow are left out of
// the state and listed in Display.Markers.Off.

// MarkerKind is one kind of marker.
type MarkerKind string

const (
	// MarkerMilestone: a signpost at the end of the trunk with the
	// milestone's title, due date and progress (closed of all items).
	MarkerMilestone MarkerKind = "milestone"
	// MarkerRelease: tags with a published release are drawn as a station
	// (Branch Line) or a gauge (Pipeworks) instead of a plain flag.
	MarkerRelease MarkerKind = "release"
	// MarkerLabels: up to MaxLabels label badges after a branch's name,
	// in the label's GitHub colour matched to the scene's palette.
	MarkerLabels MarkerKind = "labels"
	// MarkerReview: needs review (with how long it has waited), approved,
	// changes requested.
	MarkerReview MarkerKind = "review"
	// MarkerDraft: the PR is a draft.
	MarkerDraft MarkerKind = "draft"
	// MarkerConflict: the PR has merge conflicts with its base.
	MarkerConflict MarkerKind = "conflict"
	// MarkerBlocked: the PR has a blocking label (MarkerDisplay.BlockedLabels).
	MarkerBlocked MarkerKind = "blocked"
	// MarkerStale: an open branch with no commit and no PR activity for
	// MarkerDisplay.StaleDays.
	MarkerStale MarkerKind = "stale"
	// MarkerWIP: a lane with more open PRs than MarkerDisplay.WIPLimit
	// shows "WIP 9/6" by its name. Off until a limit is set.
	MarkerWIP MarkerKind = "wip"
)

// MarkerKinds lists every kind, in the order the settings page shows them.
var MarkerKinds = []MarkerKind{
	MarkerMilestone, MarkerRelease, MarkerLabels, MarkerReview, MarkerDraft,
	MarkerConflict, MarkerBlocked, MarkerStale, MarkerWIP,
}

// ValidMarkerKind reports whether k is one of MarkerKinds.
func ValidMarkerKind(k MarkerKind) bool { return slices.Contains(MarkerKinds, k) }

// Review is where an open PR's review stands.
type Review string

const (
	// ReviewNone: nobody has reviewed it or been asked to.
	ReviewNone Review = "none"
	// ReviewRequested: reviewers are asked and have not answered yet (or
	// were asked again after they answered).
	ReviewRequested Review = "requested"
	// ReviewApproved: at least one approval and no outstanding request
	// for changes. Branch protection's required count is not known (that
	// needs the Administration permission), so "approved" is not "can merge".
	ReviewApproved Review = "approved"
	// ReviewChanges: a reviewer's latest review asks for changes.
	ReviewChanges Review = "changes"
)

// Label is one GitHub label on a PR.
type Label struct {
	Name  string `json:"name"`
	Color string `json:"color"` // "#rrggbb", GitHub's colour; the TV matches it to its palette
}

// Milestone is a GitHub milestone an open PR belongs to.
type Milestone struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	// Due is the milestone's due date; zero when it has none.
	Due time.Time `json:"due,omitzero"`
	// Open and Closed count its issues and PRs, as GitHub does.
	Open   int `json:"open"`
	Closed int `json:"closed"`
	// State is "open" or "closed".
	State string `json:"state"`
}

// MarkerDisplay is Display.Markers.
type MarkerDisplay struct {
	// Off lists the kinds the TV does not draw. Kinds added in later
	// releases are on until turned off. The server adds the kinds it does
	// not allow (server.Limits.Markers) when it builds the state.
	Off []MarkerKind `json:"off,omitempty"`
	// Labels, when set, are the only labels shown: patterns where * is
	// any run of characters and ? one character, case ignored, e.g.
	// "priority:*" or "release-blocker". HideLabels are never shown, and
	// win over Labels. Both at most MaxLabelPatterns.
	Labels     []string `json:"labels,omitempty"`
	HideLabels []string `json:"hide_labels,omitempty"`
	// MaxLabels is how many label badges a branch shows: 0 means
	// DefaultMaxLabels, else 1 to MaxMaxLabels.
	MaxLabels int `json:"max_labels,omitempty"`
	// BlockedLabels are the labels that mark a PR as blocked, patterns as
	// in Labels; empty means DefaultBlockedLabels.
	BlockedLabels []string `json:"blocked_labels,omitempty"`
	// Milestone picks the milestone on a lane's signpost: "" (current) the
	// open milestone due soonest, overdue ones included; "next" the open
	// milestone due soonest from today on. Milestones without a due date
	// come after dated ones, those with the most open PRs first.
	Milestone string `json:"milestone,omitempty"`
	// StaleDays is how long an open branch goes without a commit or PR
	// activity before it is marked stale: 0 means DefaultStaleDays, else
	// 1 to MaxStaleDays.
	StaleDays int `json:"stale_days,omitempty"`
	// WIPLimit is how many open PRs a lane may have before it shows a
	// WIP sign: 0 (the default) means no limit, else 1 to MaxWIPLimit.
	WIPLimit int `json:"wip_limit,omitempty"`
}

// Bounds and defaults of MarkerDisplay.
const (
	DefaultMaxLabels = 2
	MaxMaxLabels     = 4
	MaxLabelPatterns = 20
	MaxPatternLen    = 100
	DefaultStaleDays = 14
	MaxStaleDays     = 365
	MaxWIPLimit      = 99
	// Milestone choices.
	MilestoneCurrent = ""
	MilestoneNext    = "next"
)

// DefaultBlockedLabels are used when MarkerDisplay.BlockedLabels is empty.
var DefaultBlockedLabels = []string{"blocked", "on hold", "on-hold", "do not merge", "do-not-merge", "dnm"}

// MarkerOn reports whether the display draws kind k (m may be nil).
func (m *MarkerDisplay) MarkerOn(k MarkerKind) bool {
	return m == nil || !slices.Contains(m.Off, k)
}

// Validate checks the settings' bounds and patterns.
func (m *MarkerDisplay) Validate() error {
	if m == nil {
		return nil
	}
	for _, k := range m.Off {
		if !ValidMarkerKind(k) {
			return fmt.Errorf("markers.off: unknown kind %q", k)
		}
	}
	for _, f := range []struct {
		name string
		v    []string
	}{{"labels", m.Labels}, {"hide_labels", m.HideLabels}, {"blocked_labels", m.BlockedLabels}} {
		if len(f.v) > MaxLabelPatterns {
			return fmt.Errorf("markers.%s: at most %d patterns", f.name, MaxLabelPatterns)
		}
		for _, p := range f.v {
			if strings.TrimSpace(p) == "" || len(p) > MaxPatternLen || strings.ContainsAny(p, "\n\r\t") {
				return fmt.Errorf("markers.%s: each pattern is 1 to %d characters on one line", f.name, MaxPatternLen)
			}
		}
	}
	if m.MaxLabels < 0 || m.MaxLabels > MaxMaxLabels {
		return fmt.Errorf("markers.max_labels must be 0 (the default, %d) to %d", DefaultMaxLabels, MaxMaxLabels)
	}
	if m.Milestone != MilestoneCurrent && m.Milestone != MilestoneNext {
		return errors.New(`markers.milestone must be "" (current) or "next"`)
	}
	if m.StaleDays < 0 || m.StaleDays > MaxStaleDays {
		return fmt.Errorf("markers.stale_days must be 0 (the default, %d) to %d", DefaultStaleDays, MaxStaleDays)
	}
	if m.WIPLimit < 0 || m.WIPLimit > MaxWIPLimit {
		return fmt.Errorf("markers.wip_limit must be 0 (no limit) to %d", MaxWIPLimit)
	}
	return nil
}

// MatchLabel reports whether a label name matches a pattern: * is any run
// of characters, ? one character, case is ignored, the rest is literal.
func MatchLabel(pattern, name string) bool {
	re, err := labelPattern(pattern)
	return err == nil && re.MatchString(name)
}

func labelPattern(p string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("(?is)^")
	for _, r := range p {
		switch r {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// LabelMatcher matches label names against a list of patterns. Build it
// once per state with NewLabelMatcher.
type LabelMatcher []*regexp.Regexp

// NewLabelMatcher compiles patterns (bad ones are skipped).
func NewLabelMatcher(patterns []string) LabelMatcher {
	var out LabelMatcher
	for _, p := range patterns {
		if re, err := labelPattern(strings.TrimSpace(p)); err == nil {
			out = append(out, re)
		}
	}
	return out
}

// Match reports whether name matches any pattern.
func (m LabelMatcher) Match(name string) bool {
	for _, re := range m {
		if re.MatchString(name) {
			return true
		}
	}
	return false
}

// SamePR reports whether a and b are both nil or equal. PR holds a slice,
// so it is not comparable with ==.
func SamePR(a, b *PR) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := a, b
	return x.Number == y.Number && x.Draft == y.Draft && slices.Equal(x.Labels, y.Labels) &&
		x.Milestone == y.Milestone && x.Review == y.Review && x.Conflict == y.Conflict && x.Blocked == y.Blocked &&
		x.Opened.Equal(y.Opened) && x.Updated.Equal(y.Updated) && x.WaitingSince.Equal(y.WaitingSince) &&
		x.Opened.Location() == y.Opened.Location() && x.Updated.Location() == y.Updated.Location() && x.WaitingSince.Location() == y.WaitingSince.Location()
}
