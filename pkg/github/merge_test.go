package github

import (
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/branchwall/branchwall/pkg/protocol"
)

func TestInferMergeMethod(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	t1 := t0.Add(2 * time.Hour)
	landed := t0.Add(30 * time.Hour)
	alice := func(sha, msg string, at time.Time, parents ...string) commitInfo {
		c := commitInfo{SHA: sha, Parents: parents, AuthorName: "Alice Ng", AuthorEmail: "alice@example.com", AuthorDate: at,
			CommitterName: "Alice Ng", CommitterEmail: "alice@example.com", CommitterLogin: "alice", CommitterDate: at}
		c.setMessage(msg)
		return c
	}
	// byGitHub re-commits c on the base as GitHub's web-flow user does.
	byGitHub := func(c commitInfo, sha string, parents ...string) commitInfo {
		c.SHA, c.Parents = sha, parents
		c.CommitterName, c.CommitterEmail, c.CommitterLogin, c.CommitterDate = "GitHub", "noreply@github.com", "web-flow", landed
		return c
	}
	p1 := alice("p1", "Add API client", t0, "base0")
	p2 := alice("p2", "Wire API client", t1, "p1")
	p3 := alice("p3", "Fix tests\n", t1.Add(time.Hour), "p2")
	base0 := alice("base0", "Earlier work", t0.Add(-24*time.Hour), "base-1")

	// Rebased copies of p1, p2 on the base.
	r1 := byGitHub(p1, "r1", "base0")
	r2 := byGitHub(p2, "r2", "r1")
	// A squash of p1..p3.
	sq := byGitHub(alice("sq", "API client (#13)\n\n* Add API client\n* Wire API client\n* Fix tests", landed), "sq", "base0")
	// A merge commit.
	mc := byGitHub(alice("mc", "Merge pull request #13 from acme/feature/api", landed), "mc", "base0", "p2")
	octo := mc
	octo.Parents = []string{"base0", "p2", "other"}

	// One-commit PR cases.
	single := alice("s1", "Fix typo", t0, "base0")
	singleRebased := byGitHub(single, "s1r", "base0")
	singleSquashed := byGitHub(alice("s1q", "Fix typo (#21)", landed), "s1q", "base0")
	editedBack := singleSquashed // squash whose message was edited back to the original, but author date is new
	editedBack.setMessage("Fix typo")
	cherry := single // copied onto the base by a person, not GitHub
	cherry.SHA, cherry.CommitterLogin, cherry.CommitterEmail = "s1c", "bob", "bob@example.com"
	otherAuthor := singleRebased
	otherAuthor.AuthorName, otherAuthor.AuthorEmail = "Bob Ruiz", "bob@example.com"
	trailingNL := singleRebased
	trailingNL.setMessage("Fix typo\n")
	emailCase := singleRebased
	emailCase.AuthorEmail = "Alice@Example.com"

	mismatch := r1
	mismatch.setMessage("Add API client v2")
	r2MergeParent := r2
	r2MergeParent.Parents = []string{"r1", "x"}
	r1OtherAuthor := r1
	r1OtherAuthor.AuthorEmail = "mallory@example.com"

	tests := []struct {
		name   string
		merge  commitInfo
		chain  []commitInfo
		pr     []commitInfo
		method protocol.MergeMethod
		n      int
	}{
		{"merge commit", mc, []commitInfo{mc, base0}, []commitInfo{p1, p2}, protocol.MergeCommit, 1},
		{"octopus merge", octo, []commitInfo{octo, base0}, []commitInfo{p1, p2}, protocol.MergeCommit, 1},
		{"merge commit, PR commits unknown", mc, nil, nil, protocol.MergeCommit, 1},
		{"rebase of 2", r2, []commitInfo{r2, r1}, []commitInfo{p1, p2}, protocol.MergeRebase, 2},
		{"rebase of 2, longer chain", r2, []commitInfo{r2, r1, base0}, []commitInfo{p1, p2}, protocol.MergeRebase, 2},
		{"squash of 3", sq, []commitInfo{sq, base0}, []commitInfo{p1, p2, p3}, protocol.MergeSquash, 1},
		{"squash of 3, long chain", sq, []commitInfo{sq, base0, alice("x", "x", t0), alice("y", "y", t0)}, []commitInfo{p1, p2, p3}, protocol.MergeSquash, 1},
		{"2 commits, message differs", r2, []commitInfo{r2, mismatch}, []commitInfo{p1, p2}, protocol.MergeSquash, 1},
		{"2 commits, author differs", r2, []commitInfo{r2, r1OtherAuthor}, []commitInfo{p1, p2}, protocol.MergeSquash, 1},
		{"2 commits, chain too short", r2, []commitInfo{r2}, []commitInfo{p1, p2}, protocol.MergeSquash, 1},
		{"2 commits, chain not starting at merge", r2, []commitInfo{r1, base0}, []commitInfo{p1, p2}, protocol.MergeSquash, 1},
		{"2 commits, a merge commit in the run", r2MergeParent, []commitInfo{r2MergeParent, r1}, []commitInfo{p1, p2}, protocol.MergeCommit, 1},
		{"fast-forward to PR head", p2, []commitInfo{p2, p1, base0}, []commitInfo{p1, p2}, protocol.MergeRebase, 2},
		{"fast-forward, 1 commit", single, []commitInfo{single}, []commitInfo{single}, protocol.MergeRebase, 1},
		{"1 commit rebased by GitHub", singleRebased, []commitInfo{singleRebased}, []commitInfo{single}, protocol.MergeRebase, 1},
		{"1 commit, trailing newline ignored", trailingNL, []commitInfo{trailingNL}, []commitInfo{single}, protocol.MergeRebase, 1},
		{"1 commit, author email case ignored", emailCase, []commitInfo{emailCase}, []commitInfo{single}, protocol.MergeRebase, 1},
		{"1 commit squashed (#n suffix)", singleSquashed, []commitInfo{singleSquashed}, []commitInfo{single}, protocol.MergeSquash, 1},
		{"1 commit squashed, message edited back, new author date", editedBack, []commitInfo{editedBack}, []commitInfo{single}, protocol.MergeSquash, 1},
		{"1 commit copied by a person", cherry, []commitInfo{cherry}, []commitInfo{single}, protocol.MergeSquash, 1},
		{"1 commit, author not preserved", otherAuthor, []commitInfo{otherAuthor}, []commitInfo{single}, protocol.MergeSquash, 1},
		{"no PR commits known", sq, []commitInfo{sq}, nil, protocol.MergeSquash, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, n := inferMergeMethod(tc.merge, tc.chain, tc.pr)
			if m != tc.method || n != tc.n {
				t.Errorf("got %s/%d, want %s/%d", m, n, tc.method, tc.n)
			}
		})
	}
}

func TestCombineCI(t *testing.T) {
	ok := checkRun{Status: "completed", Conclusion: "success"}
	tests := []struct {
		name     string
		runs     []checkRun
		statuses []commitStatus
		want     protocol.CI
	}{
		{"nothing", nil, nil, protocol.CINone},
		{"only neutral and skipped", []checkRun{{Status: "completed", Conclusion: "neutral"}, {Status: "completed", Conclusion: "skipped"}}, nil, protocol.CINone},
		{"check success", []checkRun{ok}, nil, protocol.CIPass},
		{"status success", nil, []commitStatus{{State: "success"}}, protocol.CIPass},
		{"success plus skipped", []checkRun{ok, {Status: "completed", Conclusion: "skipped"}}, nil, protocol.CIPass},
		{"check queued", []checkRun{ok, {Status: "queued"}}, nil, protocol.CIPending},
		{"check in progress", []checkRun{{Status: "in_progress"}}, nil, protocol.CIPending},
		{"status pending", []checkRun{ok}, []commitStatus{{State: "pending"}}, protocol.CIPending},
		{"failure beats pending", []checkRun{{Status: "in_progress"}, {Status: "completed", Conclusion: "failure"}}, nil, protocol.CIFail},
		{"cancelled", []checkRun{ok, {Status: "completed", Conclusion: "cancelled"}}, nil, protocol.CIFail},
		{"timed out", []checkRun{{Status: "completed", Conclusion: "timed_out"}}, nil, protocol.CIFail},
		{"action required", []checkRun{{Status: "completed", Conclusion: "action_required"}}, nil, protocol.CIFail},
		{"status failure", []checkRun{ok}, []commitStatus{{State: "failure"}}, protocol.CIFail},
		{"status error", nil, []commitStatus{{State: "success"}, {State: "error"}}, protocol.CIFail},
		{"status failure with check pending", []checkRun{{Status: "queued"}}, []commitStatus{{State: "failure"}}, protocol.CIFail},
	}
	for _, tc := range tests {
		if got := combineCI(tc.runs, tc.statuses); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The memo keeps a commit's first line and a hash, not its whole message.
func TestCommitInfoKeepsTitleAndHash(t *testing.T) {
	big := "Merge pull request #7 from acme/feature/x\r\n\n" + strings.Repeat("padding ", 1<<17)
	var g ghCommit
	g.SHA, g.Commit.Message = "abc", big
	c := g.info()
	if c.Title != "Merge pull request #7 from acme/feature/x" || mergedRef(c.Title) != "feature/x" {
		t.Fatalf("title %q", c.Title)
	}
	if size := unsafe.Sizeof(c) + uintptr(len(c.Title)); size > 1024 {
		t.Fatalf("commitInfo holds %d bytes for a %d-byte message", size, len(big))
	}
	var same, other commitInfo
	same.setMessage(big + "\n\n")
	other.setMessage(big + "!")
	if c.MessageSum != same.MessageSum || c.MessageSum == other.MessageSum {
		t.Fatal("message hashes should match up to trailing newlines only")
	}
}
