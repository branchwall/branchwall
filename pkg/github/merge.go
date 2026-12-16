package github

import (
	"crypto/sha256"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// commitInfo is the part of a GitHub commit the source uses. Commits are
// immutable, so these are cached by SHA forever (within a size bound).
// The message is kept as its first line (mergedRef reads it) and a hash
// of the whole (inferMergeMethod compares messages): a commit message can
// be megabytes, and the memo is bounded by count, not bytes.
type commitInfo struct {
	SHA            string
	Parents        []string
	Title          string            // the message's first line
	MessageSum     [sha256.Size]byte // of the message without trailing newlines
	AuthorName     string
	AuthorEmail    string
	AuthorDate     time.Time
	CommitterName  string
	CommitterEmail string
	CommitterLogin string // GitHub account of the committer, "web-flow" for commits GitHub made
	CommitterDate  time.Time
}

// inferMergeMethod works out how a merged PR landed on its base branch.
// GitHub does not record the merge method, so it is inferred:
//
//   - merge is the PR's merge_commit_sha on the base, chain[0];
//   - chain is the base branch's first-parent history starting at merge,
//     newest first (it may be shorter than len(pr) near the end of history);
//   - pr is the PR's commits, oldest first (GET /pulls/{n}/commits).
//
// Rules, in order:
//
//  1. merge has two or more parents: a merge commit.
//  2. merge is the PR's own last commit: the base was fast-forwarded to the
//     PR head, so the PR's commits sit on the base one by one: rebase.
//  3. The PR has N>1 commits and the N newest base commits ending at merge
//     are single-parent commits matching the PR's commits pairwise (same
//     message and same author name, email and author date): rebase.
//     Otherwise a multi-commit PR left one commit: squash.
//  4. A one-commit PR is ambiguous, since squash and rebase both leave one
//     single-parent commit. It is a rebase when the base commit's message
//     equals the PR commit's message exactly (trailing newlines aside), the
//     committer is GitHub (login "web-flow", or noreply@github.com) and the
//     author (name, email and author date) is preserved. GitHub's squash
//     appends " (#n)" to the title and stamps a new author date, so it fails
//     this test unless someone hand-edits the message back. Otherwise squash.
//
// It returns the method and how many base commits the PR produced (1 for
// merge and squash, N for rebase), newest being merge.
func inferMergeMethod(merge commitInfo, chain []commitInfo, pr []commitInfo) (protocol.MergeMethod, int) {
	if len(merge.Parents) >= 2 {
		return protocol.MergeCommit, 1
	}
	n := len(pr)
	if n > 0 && pr[n-1].SHA != "" && pr[n-1].SHA == merge.SHA {
		return protocol.MergeRebase, n
	}
	if n > 1 {
		if len(chain) < n || chain[0].SHA != merge.SHA {
			return protocol.MergeSquash, 1
		}
		for i := 0; i < n; i++ {
			b, p := chain[n-1-i], pr[i]
			if len(b.Parents) != 1 || b.MessageSum != p.MessageSum || !sameAuthor(b, p) {
				return protocol.MergeSquash, 1
			}
		}
		return protocol.MergeRebase, n
	}
	if n == 1 {
		p := pr[0]
		if merge.MessageSum == p.MessageSum && committedByGitHub(merge) && sameAuthor(merge, p) {
			return protocol.MergeRebase, 1
		}
	}
	return protocol.MergeSquash, 1
}

func trimNL(s string) string { return strings.TrimRight(s, "\r\n") }

// setMessage keeps what the source needs of a commit message.
func (c *commitInfo) setMessage(msg string) {
	c.Title, _, _ = strings.Cut(msg, "\n")
	c.Title = strings.TrimSuffix(c.Title, "\r")
	c.MessageSum = sha256.Sum256([]byte(trimNL(msg)))
}

func sameAuthor(a, b commitInfo) bool {
	if a.AuthorName != b.AuthorName || !strings.EqualFold(a.AuthorEmail, b.AuthorEmail) {
		return false
	}
	if !a.AuthorDate.IsZero() && !b.AuthorDate.IsZero() && !a.AuthorDate.Equal(b.AuthorDate) {
		return false
	}
	return true
}

func committedByGitHub(c commitInfo) bool {
	return c.CommitterLogin == "web-flow" || strings.EqualFold(c.CommitterEmail, "noreply@github.com")
}
