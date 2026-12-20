// Package github is Branchwall' read-only GitHub App source. It keeps a
// protocol.RepoGit for each followed repo, from the REST API and webhooks.
// See README.md in this directory for setup and the API budget.
package github

import (
	"context"
	"crypto/rsa"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Config configures the GitHub source. See docs/protocol.md.
type Config struct {
	AppID         int64
	PrivateKeyPEM []byte
	// Token, when set, is used instead of a GitHub App: a read-only personal
	// access token (fine-grained, Contents/Metadata/Pull requests/Checks/
	// Commit statuses read). Meant for trying Branchwall before an App exists.
	Token         string
	WebhookSecret string
	APIBase       string // default "https://api.github.com"
	// HTTPClient makes the API calls. Default SharedHTTPClient(): one
	// client for every Source in the process, on a transport that keeps
	// 64 idle connections to GitHub. It may be shared by any number of
	// sources; see NewTransport to build your own.
	HTTPClient *http.Client
	// PollEvery is how often every repo resyncs while webhooks are not
	// arriving (none configured, or GitHub cannot reach the server).
	// Default 2 min, and never more than ResyncEvery.
	PollEvery time.Duration
	// ResyncEvery is how often every repo resyncs while webhooks are
	// arriving (a signed delivery in the last hour): a safety net for
	// missed deliveries. Default 10 min.
	ResyncEvery time.Duration
	Logger      *slog.Logger // default slog.Default(); "component=github" is added
	// Installations, when set, scopes an App-mode source to the App
	// installations it returns: a repo whose installation is not in the
	// list is treated as one the App is not installed on, and no token is
	// requested for any other installation. It is called on every
	// installation lookup and token request, so it may change at runtime;
	// it must be safe for concurrent use. An empty list allows none.
	//
	// REQUIRED for an embedder that serves several customers from one
	// GitHub App: GitHub's GET /repos/{o}/{r}/installation answers for ANY
	// installation of the App, so without it a workspace that names
	// another customer's private repo would sync it. See
	// Source.SetInstallations for a settable list, and docs/embedding.md.
	// Ignored in Token mode.
	Installations func() []int64
	// MemoEntries bounds the source's memo of answers that never change:
	// at most this many commits and this many compares, least recently
	// used first out. Default 20,000, at least 1,000 (docs/embedding.md).
	MemoEntries int
}

const (
	defaultAPIBase     = "https://api.github.com"
	defaultResyncEvery = 10 * time.Minute
	defaultPollEvery   = 2 * time.Minute
	apiConcurrency     = 4 // concurrent HTTP calls to GitHub
	repoConcurrency    = 2 // repos synced at once
	defaultDebounce    = 2 * time.Second
	maxSHAsPerRepo     = 32 // targeted CI refreshes queued per repo before falling back to a full sync
	// rebuildEvery: a resync whose answers are all 304s skips the rebuild,
	// but the picture also depends on the clock (stale branches, the 7-day
	// merged window, the 24-hour release), so a repo is rebuilt at least
	// this often.
	rebuildEvery = 10 * time.Minute
)

// Source implements protocol.RepoSource from a GitHub App.
type Source struct {
	cfg      Config
	c        *client
	log      *slog.Logger
	now      func() time.Time
	debounce time.Duration
	memo     *memo
	rand     func() float64 // in [0, 1): poll jitter; tests replace it

	mu      sync.Mutex
	repos   map[string]*repoState
	subs    []*subscriber
	pending map[string]*work
	busy    map[string]bool
	errs    map[string]error  // last sync error per repo
	trunks  map[string]string // repo id -> trunk override from settings
	wake    chan struct{}
	// lastHook is when Deliver last ran (real clock); zero if never.
	lastHook time.Time
	// started is when New ran; hookMiss counts changes a poll found that
	// no webhook announced since the last delivery (health.go).
	started  time.Time
	hookMiss int
	rebuilds int // full rebuilds (for tests)
}

var _ protocol.RepoSource = (*Source)(nil)

type repoState struct {
	id, owner, name string
	synced          bool
	git             protocol.RepoGit
	heads           map[string]string // branch -> full head SHA, including trunk and develop
	seen            map[string]time.Time
	loggedErr       string
	added           time.Time // when it was followed (health.go)
	failSince       time.Time // first failure of the current run of failures; zero while syncing fine
	// The last full rebuild: the cached URLs it asked for, in order, when
	// it ran (source clock) and the trunk override it used.
	urls       []string
	builtAt    time.Time
	builtTrunk string
}

type work struct {
	full      bool
	shas      map[string]bool
	notBefore time.Time
}

// New checks cfg and returns a Source. Nothing talks to GitHub until Run.
func New(cfg Config) (*Source, error) {
	var key *rsa.PrivateKey
	if cfg.Token == "" {
		if cfg.AppID <= 0 {
			return nil, errors.New("github: AppID or Token is required")
		}
		var err error
		if key, err = parsePrivateKey(cfg.PrivateKeyPEM); err != nil {
			return nil, err
		}
	}
	if cfg.APIBase == "" {
		cfg.APIBase = defaultAPIBase
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = SharedHTTPClient()
	}
	if cfg.ResyncEvery <= 0 {
		cfg.ResyncEvery = defaultResyncEvery
	}
	if cfg.PollEvery <= 0 {
		cfg.PollEvery = defaultPollEvery
	}
	cfg.PollEvery = min(cfg.PollEvery, cfg.ResyncEvery)
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	log = log.With("component", "github")
	s := &Source{
		cfg:      cfg,
		log:      log,
		now:      time.Now,
		debounce: defaultDebounce,
		memo:     newMemo(cfg.MemoEntries),
		rand:     rand.Float64,
		repos:    map[string]*repoState{},
		pending:  map[string]*work{},
		busy:     map[string]bool{},
		errs:     map[string]error{},
		wake:     make(chan struct{}, 1),
		started:  time.Now(),
	}
	s.c = newClient(cfg.APIBase, cfg.HTTPClient, key, cfg.AppID, func() time.Time { return s.now() }, log, apiConcurrency)
	s.c.static = cfg.Token
	if cfg.Installations != nil {
		f := func(id int64) bool { return slices.Contains(cfg.Installations(), id) }
		s.c.allow.Store(&f)
	}
	return s, nil
}

var reRepoID = regexp.MustCompile(`^github\.com/([a-z0-9._-]+)/([a-z0-9._-]+)$`)

// SetRepos replaces the followed repos. New repos are synced as soon as Run
// is going; dropped repos are forgotten.
func (s *Source) SetRepos(ids []string) {
	want := map[string]bool{}
	for _, id := range ids {
		id = strings.ToLower(strings.TrimSpace(id))
		if !reRepoID.MatchString(id) {
			s.log.Warn("ignoring repo id that is not github.com/<owner>/<name>", "id", id)
			continue
		}
		want[id] = true
	}
	s.mu.Lock()
	for id, st := range s.repos {
		if !want[id] {
			delete(s.repos, id)
			delete(s.pending, id)
			s.c.forgetRepo(st.owner, st.name)
		}
	}
	for id := range want {
		if _, ok := s.repos[id]; ok {
			continue
		}
		m := reRepoID.FindStringSubmatch(id)
		s.repos[id] = &repoState{id: id, owner: m[1], name: m[2], heads: map[string]string{}, seen: map[string]time.Time{}, added: s.now()}
		s.enqueueLocked(id, true, "", 0)
	}
	s.mu.Unlock()
}

// SetTrunks sets per-repo trunk overrides (repo id -> branch). Repos not in
// the map use GitHub's default branch. Repos whose override changed resync.
func (s *Source) SetTrunks(m map[string]string) {
	next := map[string]string{}
	for id, b := range m {
		if b = strings.TrimSpace(b); b != "" {
			next[strings.ToLower(id)] = b
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.repos {
		if s.trunks[id] != next[id] {
			s.enqueueLocked(id, true, "", 0)
		}
	}
	s.trunks = next
}

// SetInstallations scopes the source to these App installations, like
// Config.Installations, replacing it or an earlier list. Safe for
// concurrent use; it takes effect at once: repos under other installations
// fail as "not installed" from their next sync, and their pictures are
// dropped then. Every repo resyncs now. Scoping cannot be turned off again
// (an empty list allows no installation); make a new Source for that.
func (s *Source) SetInstallations(ids []int64) {
	set := make(map[int64]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	f := func(id int64) bool { return set[id] }
	s.c.allow.Store(&f)
	s.enqueueAll(true, 0)
}

// Snapshot returns a deep copy of the repo's current picture. ok is false
// until the repo has synced once.
func (s *Source) Snapshot(id string) (protocol.RepoGit, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.repos[strings.ToLower(id)]
	if !ok || !st.synced {
		return protocol.RepoGit{}, false
	}
	return copyRepoGit(st.git), true
}

type subscriber struct {
	fn func(string, *protocol.TickerEvent)
}

// Subscribe registers fn, called (outside the source's locks) after a repo
// changes; ev is non-nil for changes worth a ticker line. The returned func
// unsubscribes fn; it may be called more than once. A call to fn already
// under way when it returns may still finish.
func (s *Source) Subscribe(fn func(id string, ev *protocol.TickerEvent)) (unsubscribe func()) {
	sub := &subscriber{fn}
	s.mu.Lock()
	s.subs = append(s.subs, sub)
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for i, x := range s.subs {
			if x == sub {
				s.subs = append(s.subs[:i:i], s.subs[i+1:]...)
				return
			}
		}
	}
}

// Status is "ok" or "error: …" from the most recent sync, for the settings
// page's status route.
func (s *Source) Status() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.errs))
	for id := range s.errs {
		if _, ok := s.repos[id]; ok {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return "ok"
	}
	sort.Strings(ids)
	msg := ids[0] + ": " + s.errs[ids[0]].Error()
	if len(ids) > 1 {
		msg += fmt.Sprintf(" (and %d more repos)", len(ids)-1)
	}
	return "error: " + msg
}

// Run syncs every repo, then resyncs them all about every PollEvery (or
// every ResyncEvery while webhooks are arriving) and processes webhook
// work, until ctx ends. It returns nil once ctx is done and in-flight work
// has stopped.
//
// Timing is randomised so that many sources started together (every
// restart of a process that runs one per workspace) do not poll in step:
// the first sync waits up to a tenth of PollEvery, the first resync comes
// between half and one and a half PollEvery later, and each interval after
// that is stretched or shrunk by up to pollJitter.
func (s *Source) Run(ctx context.Context) error {
	s.enqueueAll(true, 0)
	s.delayPending(s.startDelay())
	last := time.Now()
	scale := s.firstPollScale()
	// Wake when the next resync is due, and at least every PollEvery, so a
	// change between the two intervals (webhooks starting or stopping)
	// takes effect soon.
	wait := func(now time.Time) time.Duration {
		due := last.Add(time.Duration(scale * float64(s.pollInterval(now))))
		return max(min(due.Sub(now), s.cfg.PollEvery), 0)
	}
	t := time.NewTimer(wait(last))
	defer t.Stop()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); s.dispatch(ctx, &wg) }()
	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			return nil
		case now := <-t.C:
			// The timer is armed for the due time; allow a hair of slack
			// (1 % of the interval, at most 1 s) for clock rounding.
			iv := time.Duration(scale * float64(s.pollInterval(now)))
			if now.Sub(last) >= iv-min(iv/100, time.Second) {
				s.enqueueAll(true, 0)
				last = now
				scale = s.pollScale()
			}
			t.Reset(wait(now))
		}
	}
}

// pollJitter is how much each resync interval varies, either way.
const pollJitter = 0.15

// startDelay is a random wait before the first sync, below PollEvery/10.
func (s *Source) startDelay() time.Duration {
	return time.Duration(s.rand() * float64(s.cfg.PollEvery) / 10)
}

// firstPollScale places the first resync between 0.5 and 1.5 intervals
// after the start: one interval wide, so sources started together spread
// over a whole interval.
func (s *Source) firstPollScale() float64 { return 0.5 + s.rand() }

// pollScale is the factor for each later interval: 1 ± pollJitter.
func (s *Source) pollScale() float64 { return 1 - pollJitter + 2*pollJitter*s.rand() }

// delayPending holds every queued item until at least d from now.
func (s *Source) delayPending(d time.Duration) {
	if d <= 0 {
		return
	}
	nb := time.Now().Add(d)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.pending {
		if w.notBefore.Before(nb) {
			w.notBefore = nb
		}
	}
}

// pollInterval is the time between full resyncs at now: ResyncEvery while
// webhooks are arriving, PollEvery otherwise.
func (s *Source) pollInterval(now time.Time) time.Duration {
	if s.hooksLive(now) {
		return s.cfg.ResyncEvery
	}
	return s.cfg.PollEvery
}

// hooksLive reports whether a webhook was delivered in the hour before
// now (real clock).
func (s *Source) hooksLive(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.lastHook.IsZero() && now.Sub(s.lastHook) < hookLiveFor
}

func (s *Source) enqueueAll(full bool, delay time.Duration) {
	s.mu.Lock()
	for id := range s.repos {
		s.enqueueLocked(id, full, "", delay)
	}
	s.mu.Unlock()
}

// enqueueLocked records work for a repo. Work for one repo coalesces: many
// pushes become one full sync, many check runs one CI refresh per SHA.
func (s *Source) enqueueLocked(id string, full bool, sha string, delay time.Duration) {
	w, ok := s.pending[id]
	if !ok {
		w = &work{notBefore: time.Now().Add(delay)} // queue timing uses the real clock
		s.pending[id] = w
	}
	if full {
		w.full, w.shas = true, nil
	} else if !w.full && sha != "" {
		if w.shas == nil {
			w.shas = map[string]bool{}
		}
		w.shas[sha] = true
		if len(w.shas) > maxSHAsPerRepo {
			w.full, w.shas = true, nil
		}
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// dispatch hands queued work to at most repoConcurrency goroutines, never
// two for the same repo.
func (s *Source) dispatch(ctx context.Context, wg *sync.WaitGroup) {
	slots := make(chan struct{}, repoConcurrency)
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		id, w, wait := s.popReady()
		if w != nil {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				s.process(ctx, id, w)
				<-slots
				s.mu.Lock()
				delete(s.busy, id)
				s.mu.Unlock()
				select {
				case s.wake <- struct{}{}:
				default:
				}
			}()
			continue
		}
		if wait <= 0 {
			wait = time.Hour
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-timer.C:
		}
	}
}

// popReady takes one due work item for a repo that is not being processed,
// or reports how long until the next one is due.
func (s *Source) popReady() (string, *work, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	var wait time.Duration
	ids := make([]string, 0, len(s.pending))
	for id := range s.pending {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		w := s.pending[id]
		if s.busy[id] {
			continue
		}
		if d := w.notBefore.Sub(now); d > 0 {
			if wait == 0 || d < wait {
				wait = d
			}
			continue
		}
		delete(s.pending, id)
		s.busy[id] = true
		return id, w, 0
	}
	return "", nil, wait
}

func (s *Source) process(ctx context.Context, id string, w *work) {
	var err error
	if w.full {
		err = s.syncRepo(ctx, id)
	} else {
		for sha := range w.shas {
			if err = s.refreshCI(ctx, id, sha); err != nil {
				break
			}
		}
	}
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	st := s.repos[id]
	var dropped []func(string, *protocol.TickerEvent)
	if err != nil {
		s.errs[id] = err
		if st != nil && errors.Is(err, errNotInstalled) && st.synced {
			// Uninstalled, or out of scope now (errInstallationNotAllowed
			// is errNotInstalled too): what was fetched through that
			// installation is no longer shown or cached.
			st.git, st.heads, st.synced, st.urls = protocol.RepoGit{}, map[string]string{}, false, nil
			s.c.forgetRepo(st.owner, st.name)
			for _, x := range s.subs {
				dropped = append(dropped, x.fn)
			}
		}
		if st != nil && st.failSince.IsZero() {
			st.failSince = s.now()
		}
		if st != nil && st.loggedErr != err.Error() {
			st.loggedErr = err.Error()
			if errors.Is(err, errInstallationNotAllowed) {
				s.log.Warn("GitHub App installation for repo is not allowed for this source; skipping", "repo", id)
			} else if errors.Is(err, errNotInstalled) {
				s.log.Warn("GitHub App is not installed on repo; skipping", "repo", id)
			} else {
				s.log.Warn("repo sync failed", "repo", id, "err", err)
			}
		}
	} else {
		if st != nil {
			st.loggedErr = ""
			st.failSince = time.Time{}
		}
		delete(s.errs, id)
	}
	s.mu.Unlock()
	for _, fn := range dropped {
		fn(id, nil)
	}
}

// commit stores a new picture of a repo, works out ticker events and tells
// subscribers (outside the lock).
func (s *Source) commit(id string, git protocol.RepoGit, heads map[string]string) {
	s.mu.Lock()
	st, ok := s.repos[id]
	if !ok {
		s.mu.Unlock()
		return
	}
	now := s.now()
	evs := tickerEvents(st, git, heads, now)
	changed := !st.synced || !sameRepoGit(st.git, git)
	if changed && st.synced {
		s.noteUnannouncedLocked()
	}
	git.Updated = now
	st.git, st.heads, st.synced = git, heads, true
	subs := make([]func(string, *protocol.TickerEvent), len(s.subs))
	for i, x := range s.subs {
		subs[i] = x.fn
	}
	s.mu.Unlock()

	if !changed && len(evs) == 0 {
		return
	}
	for _, fn := range subs {
		if len(evs) == 0 {
			fn(id, nil)
			continue
		}
		for i := range evs {
			ev := evs[i]
			fn(id, &ev)
		}
	}
}

// sameRepoGit reports whether a and b are the same picture, Updated aside.
// It stands in for reflect.DeepEqual on every rebuild.
// TestSameRepoGitCoversFields fails if protocol grows a field it misses.
func sameRepoGit(a, b protocol.RepoGit) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Trunk == b.Trunk && a.TrunkCI == b.TrunkCI &&
		samePtr(a.Develop, b.Develop) && samePtr(a.Release, b.Release) &&
		slices.Equal(a.Commits, b.Commits) && slices.Equal(a.Tags, b.Tags) && slices.Equal(a.Milestones, b.Milestones) &&
		slices.EqualFunc(a.Branches, b.Branches, sameBranch)
}

func sameBranch(a, b protocol.Branch) bool {
	if !protocol.SamePR(a.PR, b.PR) || !samePtr(a.Merged, b.Merged) {
		return false
	}
	a.PR, b.PR, a.Merged, b.Merged = nil, nil, nil, nil
	return a == b
}

// samePtr: both nil, or both set to equal values.
func samePtr[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func copyRepoGit(g protocol.RepoGit) protocol.RepoGit {
	out := g
	if g.Develop != nil {
		d := *g.Develop
		out.Develop = &d
	}
	if g.Release != nil {
		r := *g.Release
		out.Release = &r
	}
	out.Commits = append([]protocol.Commit{}, g.Commits...)
	out.Tags = append([]protocol.Tag{}, g.Tags...)
	if g.Milestones != nil {
		out.Milestones = append([]protocol.Milestone{}, g.Milestones...)
	}
	out.Branches = make([]protocol.Branch, len(g.Branches))
	for i, b := range g.Branches {
		if b.PR != nil {
			p := *b.PR
			if p.Labels != nil {
				p.Labels = append([]protocol.Label{}, p.Labels...)
			}
			b.PR = &p
		}
		if b.Merged != nil {
			m := *b.Merged
			b.Merged = &m
		}
		out.Branches[i] = b
	}
	return out
}
