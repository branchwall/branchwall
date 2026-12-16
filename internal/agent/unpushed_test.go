package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// TestCountUnpushed builds real repositories with git (skipped without it)
// and checks the count from the files alone, loose and packed.
func TestCountUnpushed(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	remote, work := filepath.Join(dir, "remote.git"), filepath.Join(dir, "work")
	n := 0
	git := func(at string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = at
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
			"GIT_AUTHOR_DATE=2026-01-01T00:00:"+strconv.Itoa(10+n)+"Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:"+strconv.Itoa(10+n)+"Z")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	commit := func(k int) {
		for range k {
			n++
			git(work, "commit", "-q", "--allow-empty", "-m", "c"+strconv.Itoa(n))
		}
	}
	git(dir, "init", "-q", "--bare", "-b", "main", remote)
	git(dir, "init", "-q", "-b", "main", work)
	git(work, "remote", "add", "origin", remote)
	count := func(branch string) int {
		info, ok := ReadGit(work)
		if !ok {
			t.Fatal("not a repo")
		}
		if info.Branch != branch {
			t.Fatalf("branch %q, want %q", info.Branch, branch)
		}
		return info.Unpushed
	}

	commit(2)
	if got := count("main"); got != 2 {
		t.Errorf("never fetched, 2 commits: %d", got)
	}
	git(work, "push", "-q", "-u", "origin", "main")
	if got := count("main"); got != 0 {
		t.Errorf("after push: %d", got)
	}
	commit(3)
	if got := count("main"); got != 3 {
		t.Errorf("3 new commits: %d", got)
	}
	git(work, "switch", "-q", "-c", "feat")
	commit(2)
	if got := count("feat"); got != 5 {
		t.Errorf("local branch on 3 unpushed: %d, want 5", got)
	}
	git(work, "push", "-q", "origin", "main")
	if got := count("feat"); got != 2 {
		t.Errorf("after pushing main: %d, want 2", got)
	}
	git(work, "gc", "-q")
	if got := count("feat"); got != 2 {
		t.Errorf("packed: %d, want 2", got)
	}
	git(work, "push", "-q", "origin", "feat")
	if got := count("feat"); got != 0 {
		t.Errorf("after pushing feat: %d", got)
	}
	// A merge of a pushed branch brings nothing new to count but the merge.
	git(work, "switch", "-q", "main")
	commit(1)
	git(work, "merge", "-q", "--no-ff", "-m", "merge feat", "feat")
	if got := count("main"); got != 2 {
		t.Errorf("a commit and a merge: %d, want 2", got)
	}
}
