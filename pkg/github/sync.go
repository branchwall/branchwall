package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

const (
	trunkCommits    = 60
	commitPages     = 3
	branchPages     = 10
	pullPages       = 3
	closedPullPages = 4
	tagPages        = 3
	staleAfter      = 30 * 24 * time.Hour
	mergedWindow    = 7 * 24 * time.Hour
	releaseWindow   = 24 * time.Hour
	maxMergedPRs    = 40
	// maxDetailPRs is how many open PRs (the most recently updated) get
	// their reviews and mergeability read for the TV's markers: 2 calls
	// each, both answered from the ETag cache (free) while nothing changed.
	maxDetailPRs = 30
	// maxMilestones bounds RepoGit.Milestones.
	maxMilestones = 10
	// maxMemoEntries bounds the memo's commits and compares (each); a
	// merged PR's commit lists get a tenth of it. Least recently used
	// entries go first, one at a time.
	maxMemoEntries = 20000
	// minMemoEntries: a first-parent walk reads up to commitPages pages
	// of 100 commits and then walks them in the memo, so the memo must
	// hold at least that many at once, with room to spare.
	minMemoEntries = 1000
	branchWorkers  = 4
	developName    = "develop"
)

// memo caches answers that never change: commits by SHA, compares of two
// SHAs and a merged PR's commits. Each is an LRU, so a busy source keeps
// what its repos still use (the trunk's recent commits, open branches'
// compares) and loses only the oldest entries, never everything at once.
type memo struct {
	mu        sync.Mutex
	commits   *lru[string, commitInfo]
	compares  *lru[string, compareResult]
	prCommits *lru[string, []commitInfo]
}

// newMemo makes a memo of at most n commits and n compares (and n/10
// merged PRs' commit lists); n <= 0 means maxMemoEntries, and anything
// else at least minMemoEntries.
func newMemo(n int) *memo {
	if n <= 0 {
		n = maxMemoEntries
	}
	n = max(n, minMemoEntries)
	return &memo{
		commits:   newLRU[string, commitInfo](n),
		compares:  newLRU[string, compareResult](n),
		prCommits: newLRU[string, []commitInfo](max(n/10, 1)),
	}
}

func (m *memo) commit(sha string) (commitInfo, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.commits.Get(sha)
}

func (m *memo) addCommits(cs ...commitInfo) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range cs {
		m.commits.Add(c.SHA, c)
	}
}

// ---- GitHub JSON shapes (only the fields used)

type ghSig struct {
	Name  string    `json:"name"`
	Email string    `json:"email"`
	Date  time.Time `json:"date"`
}

type ghCommit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message   string `json:"message"`
		Author    ghSig  `json:"author"`
		Committer ghSig  `json:"committer"`
	} `json:"commit"`
	Committer *struct {
		Login string `json:"login"`
	} `json:"committer"`
	Parents []struct {
		SHA string `json:"sha"`
	} `json:"parents"`
}

// decodeCommitPage decodes a page of GET /commits into the compact form
// kept in the ETag cache.
func decodeCommitPage(body []byte) (any, error) {
	var page []ghCommit
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, err
	}
	infos := make([]commitInfo, len(page))
	for i, c := range page {
		infos[i] = c.info()
	}
	return infos, nil
}

func (g ghCommit) info() commitInfo {
	c := commitInfo{
		SHA:        g.SHA,
		AuthorName: g.Commit.Author.Name, AuthorEmail: g.Commit.Author.Email, AuthorDate: g.Commit.Author.Date,
		CommitterName: g.Commit.Committer.Name, CommitterEmail: g.Commit.Committer.Email, CommitterDate: g.Commit.Committer.Date,
	}
	c.setMessage(g.Commit.Message)
	if g.Committer != nil {
		c.CommitterLogin = g.Committer.Login
	}
	for _, p := range g.Parents {
		c.Parents = append(c.Parents, p.SHA)
	}
	return c
}

type ghRepo struct {
	DefaultBranch string `json:"default_branch"`
}

type ghCheckRuns struct {
	CheckRuns []checkRun `json:"check_runs"`
}

type ghStatus struct {
	Statuses []commitStatus `json:"statuses"`
}

type ghBranch struct {
	Name   string `json:"name"`
	Commit struct {
		SHA string `json:"sha"`
	} `json:"commit"`
}

type ghRef struct {
	Ref  string `json:"ref"`
	SHA  string `json:"sha"`
	Repo *struct {
		FullName string `json:"full_name"`
	} `json:"repo"`
}

type ghPR struct {
	Number         int        `json:"number"`
	State          string     `json:"state"`
	Draft          bool       `json:"draft"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	MergedAt       *time.Time `json:"merged_at"`
	MergeCommitSHA string     `json:"merge_commit_sha"`
	Head           ghRef      `json:"head"`
	Base           ghRef      `json:"base"`
	// For the markers (open PRs only).
	Labels             []ghLabel    `json:"labels"`
	Milestone          *ghMilestone `json:"milestone"`
	RequestedReviewers []struct {
		Login string `json:"login"`
	} `json:"requested_reviewers"`
	RequestedTeams []struct {
		Slug string `json:"slug"`
	} `json:"requested_teams"`
}

type ghLabel struct {
	Name  string `json:"name"`
	Color string `json:"color"` // "rrggbb", no '#'
}

type ghMilestone struct {
	Number       int        `json:"number"`
	Title        string     `json:"title"`
	State        string     `json:"state"`
	DueOn        *time.Time `json:"due_on"`
	OpenIssues   int        `json:"open_issues"`
	ClosedIssues int        `json:"closed_issues"`
}

// ghReview is one entry of GET /pulls/{n}/reviews.
type ghReview struct {
	User *struct {
		Login string `json:"login"`
	} `json:"user"`
	State       string     `json:"state"` // APPROVED, CHANGES_REQUESTED, COMMENTED, DISMISSED, PENDING
	SubmittedAt *time.Time `json:"submitted_at"`
}

// ghPRDetail is the part of GET /pulls/{n} the list does not have.
type ghPRDetail struct {
	MergeableState string `json:"mergeable_state"` // "dirty" = merge conflicts
}

type compareResult struct {
	Ahead, Behind int
	MergeBase     commitInfo
}

type ghTag struct {
	Name   string `json:"name"`
	Commit struct {
		SHA string `json:"sha"`
	} `json:"commit"`
}

type ghRelease struct {
	TagName     string     `json:"tag_name"`
	Draft       bool       `json:"draft"`
	Prerelease  bool       `json:"prerelease"`
	PublishedAt *time.Time `json:"published_at"`
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// ---- sync

// syncRepo brings one repo's RepoGit up to date. If the repo was rebuilt
// recently with the same trunk override, it first revalidates the URLs that
// rebuild asked for; when every one is a 304 nothing has changed and the
// rebuild is skipped. Otherwise it rebuilds the picture from the API:
// unchanged answers come from the ETag cache (304s are free, and decoded
// already) and immutable ones from the memo.
func (s *Source) syncRepo(ctx context.Context, id string) error {
	s.mu.Lock()
	st, ok := s.repos[id]
	if !ok {
		s.mu.Unlock()
		return nil
	}
	owner, name := st.owner, st.name
	override := s.trunks[id]
	var urls []string
	if st.synced && st.builtTrunk == override && s.now().Sub(st.builtAt) < rebuildEvery {
		urls = st.urls
	}
	s.mu.Unlock()

	inst, err := s.c.installation(ctx, owner, name)
	if err != nil {
		return err
	}
	tr := newTracker()
	if len(urls) > 0 {
		same, err := s.c.revalidate(ctx, inst, urls, tr)
		if err != nil {
			return err
		}
		if same {
			s.unchanged(id)
			return nil
		}
	}
	r := &repoSync{s: s, ctx: ctx, inst: inst, owner: owner, name: name, prefix: "/repos/" + owner + "/" + name,
		now: s.now(), tr: tr, override: override}
	git, heads, err := r.run()
	if err != nil {
		return err
	}
	git.ID = id
	s.commit(id, git, heads)
	s.mu.Lock()
	if st, ok := s.repos[id]; ok {
		st.urls, st.builtAt, st.builtTrunk = tr.urls, r.now, override
		s.rebuilds++
	}
	s.mu.Unlock()
	return nil
}

// unchanged notes a resync that found nothing new.
func (s *Source) unchanged(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.repos[id]; ok {
		st.git.Updated = s.now()
	}
}

type repoSync struct {
	s           *Source
	ctx         context.Context
	inst        int64
	owner, name string
	prefix      string
	now         time.Time
	tr          *tracker // nil outside a full sync
	override    string   // trunk override from settings, "" for none
}

func (r *repoSync) run() (protocol.RepoGit, map[string]string, error) {
	repo, err := getCached[ghRepo](r.ctx, r.s.c, r.inst, r.prefix, r.tr)
	if err != nil {
		return protocol.RepoGit{}, nil, err
	}
	trunk := repo.DefaultBranch
	if r.override != "" {
		trunk = r.override
	}
	if trunk == "" {
		return protocol.RepoGit{}, nil, errors.New("repo has no default branch (empty repo?)")
	}

	chain, err := r.firstParentChain(trunk, trunkCommits)
	if err != nil {
		return protocol.RepoGit{}, nil, fmt.Errorf("trunk commits: %w", err)
	}
	if len(chain) == 0 {
		return protocol.RepoGit{}, nil, errors.New("trunk has no commits")
	}
	trunkHead := chain[0].SHA

	var branches []ghBranch
	if err := getList(r.ctx, r.s.c, r.inst, r.prefix+"/branches?per_page=100", branchPages, true, r.tr, &branches); err != nil {
		return protocol.RepoGit{}, nil, fmt.Errorf("branches: %w", err)
	}
	var openPRs []ghPR
	if err := getList(r.ctx, r.s.c, r.inst, r.prefix+"/pulls?state=open&per_page=100", pullPages, true, r.tr, &openPRs); err != nil {
		return protocol.RepoGit{}, nil, fmt.Errorf("open pulls: %w", err)
	}
	merged, err := r.recentlyMerged()
	if err != nil {
		return protocol.RepoGit{}, nil, fmt.Errorf("closed pulls: %w", err)
	}

	fullName := r.owner + "/" + r.name
	sameRepo := func(p ghPR) bool {
		return p.Head.Repo != nil && equalFold(p.Head.Repo.FullName, fullName)
	}
	openByBranch := map[string]*ghPR{}
	for i := range openPRs {
		p := &openPRs[i]
		if sameRepo(*p) {
			if cur, ok := openByBranch[p.Head.Ref]; !ok || p.Number > cur.Number {
				openByBranch[p.Head.Ref] = p
			}
		}
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].MergedAt.Before(*merged[j].MergedAt) })
	mergedByBranch := map[string]*ghPR{} // newest merge per head branch
	for i := range merged {
		p := &merged[i]
		if cur, ok := mergedByBranch[p.Head.Ref]; !ok || p.MergedAt.After(*cur.MergedAt) {
			if sameRepo(*p) {
				mergedByBranch[p.Head.Ref] = p
			}
		}
	}

	// The most recently updated open PRs get their reviews and
	// mergeability read (markers); the rest go without.
	detail := map[int]bool{}
	{
		byUpdate := make([]*ghPR, 0, len(openByBranch))
		for _, p := range openByBranch {
			byUpdate = append(byUpdate, p)
		}
		sort.Slice(byUpdate, func(i, j int) bool {
			if !byUpdate[i].UpdatedAt.Equal(byUpdate[j].UpdatedAt) {
				return byUpdate[i].UpdatedAt.After(byUpdate[j].UpdatedAt)
			}
			return byUpdate[i].Number > byUpdate[j].Number
		})
		for i, p := range byUpdate {
			if i >= maxDetailPRs {
				break
			}
			detail[p.Number] = true
		}
	}

	heads := map[string]string{trunk: trunkHead}
	developHead := ""
	for _, b := range branches {
		if b.Name == developName && b.Name != trunk {
			developHead = b.Commit.SHA
		}
	}

	git := protocol.RepoGit{Name: r.name, Trunk: trunk, Commits: []protocol.Commit{}, Branches: []protocol.Branch{}, Tags: []protocol.Tag{}}

	// Trunk commits, oldest first.
	inChain := map[string]int{}
	for i := len(chain) - 1; i >= 0; i-- {
		c := chain[i]
		inChain[c.SHA] = len(git.Commits)
		pc := protocol.Commit{SHA: short(c.SHA), At: c.CommitterDate}
		// A merge commit names the branch it merged in its message. Recent PRs refine
		// this below; older merges (git-flow release and hotfix merges, say) keep it.
		if len(c.Parents) > 1 {
			if ref := mergedRef(c.Title); ref != "" {
				pc.Merge, pc.Branch = protocol.MergeCommit, ref
			}
		}
		git.Commits = append(git.Commits, pc)
	}

	// Open branches, in parallel.
	type job struct {
		b  ghBranch
		pr *ghPR
	}
	var jobs []job
	present := map[string]bool{}
	for _, b := range branches {
		present[b.Name] = true
		if b.Name == trunk || b.Name == developName {
			continue
		}
		pr := openByBranch[b.Name]
		if m := mergedByBranch[b.Name]; pr == nil && m != nil && m.Head.SHA == b.Commit.SHA {
			continue // merged and untouched since: shown as a merged branch
		}
		jobs = append(jobs, job{b, pr})
	}
	results := make([]*protocol.Branch, len(jobs))
	errs := make([]error, len(jobs))
	var wg sync.WaitGroup
	sem := make(chan struct{}, branchWorkers)
	for i, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i], errs[i] = r.openBranch(j.b, j.pr, trunk, trunkHead, developHead, j.pr != nil && detail[j.pr.Number])
		}()
	}
	var dev *protocol.Develop
	var devErr error
	if developHead != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			cmp, err := r.compare(trunk, trunkHead, developHead)
			if err != nil {
				devErr = err
				return
			}
			ci, err := r.ci(developHead)
			if err != nil {
				devErr = err
				return
			}
			dev = &protocol.Develop{Name: developName, Ahead: cmp.Ahead, CI: ci}
		}()
	}
	var trunkCI protocol.CI
	var trunkErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		trunkCI, trunkErr = r.ci(trunkHead)
	}()
	wg.Wait()
	if err := errors.Join(append(errs, devErr, trunkErr)...); err != nil {
		return protocol.RepoGit{}, nil, err
	}
	git.TrunkCI = trunkCI
	git.Develop = dev
	if developHead != "" {
		heads[developName] = developHead
	}
	for i, b := range results {
		if b != nil {
			git.Branches = append(git.Branches, *b)
			heads[b.Name] = jobs[i].b.Commit.SHA
			if p := jobs[i].pr; p != nil && p.Milestone != nil {
				git.Milestones = addMilestone(git.Milestones, p.Milestone)
			}
		}
	}
	git.Milestones = sortMilestones(git.Milestones)

	// Recently merged PRs: infer the method, mark trunk commits, and list
	// the merged branch unless it is open again.
	for i := range merged {
		p := &merged[i]
		method, landed, err := r.mergeMethod(p)
		if err != nil {
			return protocol.RepoGit{}, nil, fmt.Errorf("PR #%d: %w", p.Number, err)
		}
		if p.Base.Ref == trunk {
			if idx, ok := inChain[p.MergeCommitSHA]; ok {
				for k := 0; k < landed && idx-k >= 0; k++ {
					git.Commits[idx-k].Merge = method
					git.Commits[idx-k].Branch = p.Head.Ref
				}
			}
		}
		if m := mergedByBranch[p.Head.Ref]; m == nil || m.Number != p.Number || p.Head.Ref == trunk || p.Head.Ref == developName {
			continue
		}
		if present[p.Head.Ref] && (openByBranch[p.Head.Ref] != nil || headOf(branches, p.Head.Ref) != p.Head.SHA) {
			continue // the branch has moved on: shown as open
		}
		prc, _ := r.prCommits(p)
		fork := ""
		if len(prc) > 0 && len(prc[0].Parents) > 0 {
			fork = short(prc[0].Parents[0])
		}
		git.Branches = append(git.Branches, protocol.Branch{
			Name: p.Head.Ref, Base: p.Base.Ref, ForkSHA: fork, Ahead: len(prc),
			Pushed: true, LastAt: *p.MergedAt,
			PR:     &protocol.PR{Number: p.Number},
			Merged: &protocol.Merged{Method: method, At: *p.MergedAt, SHA: short(p.MergeCommitSHA)},
		})
	}
	sort.Slice(git.Branches, func(i, j int) bool { return git.Branches[i].Name < git.Branches[j].Name })

	// Tags on commits in the window. GET /tags reports the commit each tag
	// points at, annotated tags already dereferenced.
	var tags []ghTag
	if err := getList(r.ctx, r.s.c, r.inst, r.prefix+"/tags?per_page=100", tagPages, true, r.tr, &tags); err != nil {
		return protocol.RepoGit{}, nil, fmt.Errorf("tags: %w", err)
	}
	for _, t := range tags {
		if idx, ok := inChain[t.Commit.SHA]; ok {
			git.Tags = append(git.Tags, protocol.Tag{Name: t.Name, SHA: git.Commits[idx].SHA, At: git.Commits[idx].At})
		}
	}
	// A tag with a published release is marked (the release marker).
	allRels, err := getCached[[]ghRelease](r.ctx, r.s.c, r.inst, r.prefix+"/releases?per_page=10", r.tr)
	if err != nil {
		return protocol.RepoGit{}, nil, fmt.Errorf("releases: %w", err)
	}
	for i := range git.Tags {
		for _, rel := range allRels {
			if !rel.Draft && rel.PublishedAt != nil && rel.TagName == git.Tags[i].Name {
				git.Tags[i].Release, git.Tags[i].Prerelease = true, rel.Prerelease
			}
		}
	}
	sort.Slice(git.Tags, func(i, j int) bool {
		if !git.Tags[i].At.Equal(git.Tags[j].At) {
			return git.Tags[i].At.Before(git.Tags[j].At)
		}
		return git.Tags[i].Name < git.Tags[j].Name
	})

	for _, rel := range allRels {
		if rel.Draft || rel.PublishedAt == nil || r.now.Sub(*rel.PublishedAt) > releaseWindow {
			continue
		}
		if git.Release == nil || rel.PublishedAt.After(git.Release.At) {
			git.Release = &protocol.Release{Tag: rel.TagName, At: *rel.PublishedAt}
		}
	}
	return git, heads, nil
}

func headOf(bs []ghBranch, name string) string {
	for _, b := range bs {
		if b.Name == name {
			return b.Commit.SHA
		}
	}
	return ""
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// openBranch builds one open branch, or nil if it is stale and skipped.
// detail: also read the PR's reviews and mergeability (markers).
func (r *repoSync) openBranch(b ghBranch, pr *ghPR, trunk, trunkHead, developHead string, detail bool) (*protocol.Branch, error) {
	head, err := r.commit(b.Commit.SHA)
	if err != nil {
		return nil, err
	}
	if pr == nil && r.now.Sub(head.CommitterDate) > staleAfter {
		return nil, nil
	}
	base := trunk
	var cmp compareResult
	switch {
	case developHead == "" || (pr != nil && pr.Base.Ref == trunk):
		cmp, err = r.compare(trunk, trunkHead, b.Commit.SHA)
	case pr != nil && pr.Base.Ref == developName:
		base = developName
		cmp, err = r.compare(developName, developHead, b.Commit.SHA)
	default:
		var dcmp compareResult
		if cmp, err = r.compare(trunk, trunkHead, b.Commit.SHA); err == nil {
			if dcmp, err = r.compare(developName, developHead, b.Commit.SHA); err == nil && forkedFromDevelop(cmp.MergeBase, dcmp.MergeBase) {
				base, cmp = developName, dcmp
			}
		}
	}
	if err != nil {
		return nil, err
	}
	ci, err := r.ci(b.Commit.SHA)
	if err != nil {
		return nil, err
	}
	out := &protocol.Branch{
		Name: b.Name, Base: base, ForkSHA: short(cmp.MergeBase.SHA),
		Ahead: cmp.Ahead, Behind: cmp.Behind, CI: ci, Pushed: true, LastAt: head.CommitterDate,
	}
	if pr != nil {
		out.PR, err = r.openPR(pr, head.CommitterDate, detail)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// forkedFromDevelop: the branch's merge-base with develop is a different,
// newer commit than its merge-base with the trunk.
func forkedFromDevelop(trunkBase, developBase commitInfo) bool {
	if developBase.SHA == "" || developBase.SHA == trunkBase.SHA {
		return false
	}
	return developBase.CommitterDate.After(trunkBase.CommitterDate)
}

// recentlyMerged lists PRs merged in the last 7 days, newest updates first.
func (r *repoSync) recentlyMerged() ([]ghPR, error) {
	cutoff := r.now.Add(-mergedWindow)
	var out []ghPR
	err := r.s.c.getPages(r.ctx, r.inst, r.prefix+"/pulls?state=closed&sort=updated&direction=desc&per_page=50", closedPullPages, true, r.tr, decodeAs[[]ghPR],
		func(v any) (bool, error) {
			page := v.([]ghPR)
			more := len(page) > 0
			for _, p := range page {
				if p.UpdatedAt.Before(cutoff) {
					more = false
				}
				if p.MergedAt != nil && !p.MergedAt.Before(cutoff) && p.MergeCommitSHA != "" && len(out) < maxMergedPRs {
					out = append(out, p)
				}
			}
			return more, nil
		})
	return out, err
}

func (r *repoSync) mergeMethod(p *ghPR) (protocol.MergeMethod, int, error) {
	mc, err := r.commit(p.MergeCommitSHA)
	if err != nil {
		return "", 0, err
	}
	if len(mc.Parents) >= 2 {
		return protocol.MergeCommit, 1, nil
	}
	prc, err := r.prCommits(p)
	if err != nil {
		return "", 0, err
	}
	chain, err := r.firstParentChain(p.MergeCommitSHA, max(len(prc), 1))
	if err != nil {
		return "", 0, err
	}
	m, n := inferMergeMethod(mc, chain, prc)
	return m, n, nil
}

func (r *repoSync) prCommits(p *ghPR) ([]commitInfo, error) {
	key := fmt.Sprintf("%s/%s#%d@%s", r.owner, r.name, p.Number, p.MergeCommitSHA)
	m := r.s.memo
	m.mu.Lock()
	cs, ok := m.prCommits.Get(key)
	m.mu.Unlock()
	if ok {
		return cs, nil
	}
	var raw []ghCommit
	if err := getList(r.ctx, r.s.c, r.inst, fmt.Sprintf("%s/pulls/%d/commits?per_page=100", r.prefix, p.Number), 3, false, nil, &raw); err != nil {
		return nil, err
	}
	cs = make([]commitInfo, len(raw))
	for i, c := range raw {
		cs[i] = c.info()
	}
	m.addCommits(cs...)
	m.mu.Lock()
	m.prCommits.Add(key, cs)
	m.mu.Unlock()
	return cs, nil
}

// firstParentChain returns up to n commits following first parents from
// ref (a branch or SHA), newest first. Fetched commits go into the memo.
func (r *repoSync) firstParentChain(ref string, n int) ([]commitInfo, error) {
	walk := func(start string) []commitInfo {
		var out []commitInfo
		sha := start
		for len(out) < n {
			c, ok := r.s.memo.commit(sha)
			if !ok {
				break
			}
			out = append(out, c)
			if len(c.Parents) == 0 {
				break
			}
			sha = c.Parents[0]
		}
		return out
	}
	if isSHA(ref) {
		if out := walk(ref); len(out) == n || (len(out) > 0 && len(out[len(out)-1].Parents) == 0) {
			return out, nil
		}
	}
	perPage := 100
	if n+5 < perPage {
		perPage = n + 5
	}
	head := ""
	var out []commitInfo
	err := r.s.c.getPages(r.ctx, r.inst, fmt.Sprintf("%s/commits?sha=%s&per_page=%d", r.prefix, url.QueryEscape(ref), perPage), commitPages, true, r.tr, decodeCommitPage,
		func(v any) (bool, error) {
			infos := v.([]commitInfo)
			r.s.memo.addCommits(infos...)
			if head == "" && len(infos) > 0 {
				head = infos[0].SHA
			}
			if head == "" {
				return false, nil
			}
			out = walk(head)
			complete := len(out) == n || (len(out) > 0 && len(out[len(out)-1].Parents) == 0)
			return !complete && len(infos) == perPage, nil
		})
	return out, err
}

func isSHA(s string) bool {
	if len(s) != 40 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// commit returns one commit's parents, dates and message summary. It asks
// for the list of commits starting at sha, one per page, rather than
// GET /commits/{sha}, whose answer also lists the changed files with
// their patches.
func (r *repoSync) commit(sha string) (commitInfo, error) {
	if c, ok := r.s.memo.commit(sha); ok {
		return c, nil
	}
	var page []ghCommit
	if err := r.s.c.getJSON(r.ctx, r.inst, r.prefix+"/commits?sha="+url.QueryEscape(sha)+"&per_page=1", &page); err != nil {
		return commitInfo{}, err
	}
	if len(page) == 0 || !strings.EqualFold(page[0].SHA, sha) {
		return commitInfo{}, &apiError{Status: http.StatusNotFound, Method: http.MethodGet, Path: r.prefix + "/commits", Msg: "commit " + short(sha) + " not found"}
	}
	c := page[0].info()
	r.s.memo.addCommits(c)
	return c, nil
}

// compare compares head (a SHA) with the branch baseRef, whose head was
// baseSHA when the sync read it, through GraphQL: counts and commit ids
// only (compareCounts). Two SHAs always compare the same, so the answer
// is memoised by the SHAs; if the branch moved in between, it is
// memoised under the SHA GitHub compared with.
func (r *repoSync) compare(baseRef, baseSHA, head string) (compareResult, error) {
	keyOf := func(b string) string { return r.owner + "/" + r.name + ":" + b + "..." + head }
	m := r.s.memo
	m.mu.Lock()
	res, ok := m.compares.Get(keyOf(baseSHA))
	m.mu.Unlock()
	if ok {
		return res, nil
	}
	ahead, behind, base, fork, err := r.s.c.compareCounts(r.ctx, r.inst, r.owner, r.name, "refs/heads/"+baseRef, head)
	if err != nil {
		return compareResult{}, err
	}
	res = compareResult{Ahead: ahead, Behind: behind, MergeBase: commitInfo{SHA: fork.OID, CommitterDate: fork.CommittedDate}}
	m.mu.Lock()
	m.compares.Add(keyOf(strings.ToLower(base.OID)), res)
	m.mu.Unlock()
	return res, nil
}

// ci combines the check runs and the commit statuses on sha.
func (r *repoSync) ci(sha string) (protocol.CI, error) {
	var runs []checkRun
	err := r.s.c.getPages(r.ctx, r.inst, r.prefix+"/commits/"+sha+"/check-runs?per_page=100", 3, true, r.tr, decodeAs[ghCheckRuns], func(v any) (bool, error) {
		page := v.(ghCheckRuns)
		runs = append(runs, page.CheckRuns...)
		return len(page.CheckRuns) > 0, nil
	})
	if err != nil {
		return "", err
	}
	st, err := getCached[ghStatus](r.ctx, r.s.c, r.inst, r.prefix+"/commits/"+sha+"/status?per_page=100", r.tr)
	if err != nil {
		return "", err
	}
	return combineCI(runs, st.Statuses), nil
}

// refreshCI recomputes CI for one SHA (after a check or status webhook) and
// updates whichever heads point at it. Unknown SHAs are ignored.
func (s *Source) refreshCI(ctx context.Context, id, sha string) error {
	s.mu.Lock()
	st, ok := s.repos[id]
	if !ok || !st.synced {
		s.mu.Unlock()
		return nil
	}
	var hit []string
	for b, h := range st.heads {
		if h == sha {
			hit = append(hit, b)
		}
	}
	owner, name := st.owner, st.name
	s.mu.Unlock()
	if len(hit) == 0 {
		return nil
	}
	inst, err := s.c.installation(ctx, owner, name)
	if err != nil {
		return err
	}
	r := &repoSync{s: s, ctx: ctx, inst: inst, owner: owner, name: name, prefix: "/repos/" + owner + "/" + name, now: s.now()}
	ci, err := r.ci(sha)
	if err != nil {
		return err
	}

	s.mu.Lock()
	st, ok = s.repos[id]
	if !ok {
		s.mu.Unlock()
		return nil
	}
	git := copyRepoGit(st.git)
	heads := make(map[string]string, len(st.heads))
	for k, v := range st.heads {
		heads[k] = v
	}
	s.mu.Unlock()

	if heads[git.Trunk] == sha {
		git.TrunkCI = ci
	}
	if git.Develop != nil && heads[git.Develop.Name] == sha {
		git.Develop.CI = ci
	}
	for i := range git.Branches {
		b := &git.Branches[i]
		if b.Merged == nil && heads[b.Name] == sha {
			b.CI = ci
		}
	}
	s.commit(id, git, heads)
	return nil
}

var (
	reMergePR     = regexp.MustCompile(`^Merge pull request #\d+ from [^/\s]+/(\S+)`)
	reMergeBranch = regexp.MustCompile(`^Merge (?:remote-tracking )?branch '([^']+)'`)
)

// mergedRef is the branch a merge commit's message says it merged: GitHub's
// "Merge pull request #N from owner/branch" or git's "Merge branch 'name'".
func mergedRef(msg string) string {
	line, _, _ := strings.Cut(msg, "\n")
	if m := reMergePR.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	if m := reMergeBranch.FindStringSubmatch(line); m != nil {
		return strings.TrimPrefix(m[1], "origin/")
	}
	return ""
}
