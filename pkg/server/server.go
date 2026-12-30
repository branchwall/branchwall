// Package server is the Branchwall server: the agent API, the session
// engine, the state stream for the TV, the admin API for the settings page
// and the static pages.
package server

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/branchwall/branchwall/pkg/packs"
	"github.com/branchwall/branchwall/pkg/protocol"
)

// Options wires a Server. Only Config and Store are required (Store may be
// nil in state-file mode, which disables the admin API too).
type Options struct {
	Config Config
	Store  Store
	// Workspace is put in the context of every request and every Store
	// call (see WorkspaceFrom). Defaults to DefaultWorkspace.
	Workspace string
	// Static holds the web pages: directories "tv" and "settings".
	Static fs.FS
	// Source is the GitHub source, nil when not configured.
	Source protocol.RepoSource
	// Webhook is mounted at POST /github/webhook; without it the route
	// answers 404. cmd/branchwall-server sets it only when a webhook
	// secret is configured.
	Webhook http.Handler
	// SourceStatus reports "ok" or "error: ..." for GET /admin/api/status.
	// Optional; defaults to "ok" when Source is set.
	SourceStatus func() string
	// SourceHealth reports the source's health for the State's health
	// section and GET /admin/api/status: fixed, safe phrases only, never
	// raw errors (the server also cuts messages to length). Optional;
	// defaults to Source's own Health() []protocol.HealthComponent when it
	// has one (*github.Source does), else to a "GitHub sync failing"
	// component while SourceStatus reports an error.
	SourceHealth func() []protocol.HealthComponent
	// Packs holds the art packs. Defaults to DiskPacks in
	// <Config.DataDir>/packs; without either, packs are off.
	Packs PackStore
	// Auth guards the admin API. Defaults to NewPasswordAuth with
	// Config.AdminPassword.
	Auth Auth
	// Version is the server's own version, shown on the settings page and
	// used to pin --version in its install commands. Optional.
	Version string
	// InstallScripts, when set, holds install-agent.sh and
	// install-agent.ps1, served at GET /install.sh and /install.ps1
	// (deploy.InstallScripts). Optional.
	InstallScripts fs.FS
	// ClientIP works out a request's client address for the rate limits and
	// the request log (ClientIP). Defaults to TrustedProxyClientIP with
	// Config.TrustedProxies: the TCP peer unless it is a trusted proxy.
	ClientIP func(*http.Request) string
	// JoinCodePrefix starts the server's join codes: "BWJ-" (the default),
	// or "BWJ-<ROUTE>-" with ROUTE 1 to 16 of A-Z and 0-9, e.g. a hosted
	// workspace's key, so a shared host can route POST /api/v1/join by the
	// code (protocol.JoinCodeRoute). The server refuses codes with another
	// route. Agents need a version that knows routed codes.
	JoinCodePrefix string
	// AgentDist holds the agent releases the server offers agents, one
	// folder per version (see agentdist.go and docs/protocol.md "Agent
	// updates"). Defaults to os.DirFS(Config.AgentDist) when that is set;
	// nil without either: no agent updates.
	AgentDist fs.FS
	// Limits overrides the server's limits; zero fields keep the
	// defaults (DefaultLimits).
	Limits Limits
	// Displays, when set, decides which TVs may open the TV page, state
	// and stream, one credential per display, in place of Config.TVKey
	// (see Displays). Optional; without it the TV key works as before.
	Displays Displays
	// SettingsLinks, when set, lists extra links for the settings page's
	// sidebar, after its own pages (an embedder's billing or displays pages).
	// It is called for GET /admin/api/me, after Auth.Check, so it may
	// depend on who is signed in. See SettingsLink. Optional.
	SettingsLinks func(r *http.Request) []SettingsLink
	// Recorder, when set, is given the state of the wall as it changes,
	// with the privacy settings applied (see StateRecorder). Optional;
	// without it nothing is recorded. Not used in state-file mode, where
	// there are no privacy settings to apply.
	Recorder StateRecorder
	// RecordEvery is the shortest time between two calls to Recorder.
	// Defaults to 10 seconds (also when negative).
	RecordEvery time.Duration
	Now         func() time.Time
	Logger      *slog.Logger
}

type Server struct {
	cfg     Config
	store   Store
	ws      string
	static  fs.FS
	source  protocol.RepoSource
	webhook http.Handler
	srcStat func() string
	srcHeal func() []protocol.HealthComponent
	now     func() time.Time
	log     *slog.Logger

	engine *Engine
	snap   atomic.Pointer[snapshot]

	tickerMu sync.Mutex
	// ticker is oldest first, so adding an event is an append; it is cut
	// back to the newest limits.TickerKeep once it reaches twice that.
	ticker []protocol.TickerEvent

	hub    *hub
	notify chan struct{}
	enc    stateEncoder // encodes all repos' states, reusing unchanged parts
	encMu  sync.Mutex
	encs   map[string]*stateEncoder // the same for each view in use, by name
	builds atomic.Int64             // states built and encoded (tests)

	recorder    StateRecorder // nil: nothing is recorded (record.go)
	recordEvery time.Duration
	recordDue   chan struct{} // the recorder's notify; nil without a recorder

	// Lifecycle: Start, Close, Done.
	lifeMu      sync.Mutex
	started     bool
	closing     bool
	cancel      context.CancelFunc // ends the loops; set by Start
	loops       sync.WaitGroup     // the goroutines Start runs
	stopOnce    sync.Once
	done        chan struct{} // closed by stop
	unsubscribe func()        // from Source.Subscribe

	agentLimit *limiter
	auth       Auth

	touchMu   sync.Mutex
	lastTouch map[string]time.Time // token id -> last write of last_used
	lastAgent map[string]string    // token id -> last recorded X-Branchwall-Agent

	version        string
	minAgent       string // agents older than this are flagged
	installScripts fs.FS
	joinLimit      *limiter // POST /api/v1/join, per client address
	joinGlobal     *limiter // POST /api/v1/join, all addresses together
	hookFails      *limiter // POST /github/webhook failures (401), per client address
	dlLimit        *limiter // GET /api/v1/agent/download, per client address
	tvFails        *limiter // wrong TV keys, per client address
	displays       Displays // nil: Config.TVKey guards the TV
	settingsLinks  func(*http.Request) []SettingsLink
	passes         previewPasses

	dist *agentDist // agent releases; nil = none

	// Server update notice (--update-feed): the newest release, when newer
	// than version.
	feed      *updateFeed
	feedFirst time.Duration
	feedEvery time.Duration

	stateFile *stateFile

	// Service status (status.go).
	statusMu     sync.Mutex
	embedNotices []protocol.Notice // from SetNotices
	srcFailSince time.Time         // healthFromStatus: when SourceStatus first reported an error
	noticeMu     sync.Mutex        // serialises the admin notice writes

	// packs holds the art packs, by default in <data>/packs; nil without
	// a data dir.
	packs PackStore

	// Tunables, shortened in tests.
	debounce    time.Duration
	pingEvery   time.Duration
	recheck     time.Duration // re-checks of an open stream's display
	sweepEvery  time.Duration
	statusEvery time.Duration
	pollEvery   time.Duration
	maxStreams  int
	// slowRequest: with quiet request logging, successful requests at
	// least this slow are still logged at Info.
	slowRequest time.Duration

	// Retention (retention.go): the limit in force (a time.Duration; 0 =
	// none), a nudge for the prune loop, and its tunables.
	retention atomic.Int64
	// markers is the set of marker kinds the TV may draw (Limits.Markers,
	// SetMarkerKinds).
	markers    atomic.Pointer[map[protocol.MarkerKind]bool]
	pruneKick  chan struct{}
	pruneEvery time.Duration
	pruneBatch int
	prunePause time.Duration

	limits    Limits
	clientIP  func(*http.Request) string
	hosts     *hostPolicy // the Host names the browser-facing routes answer to
	joinRoute string      // "" or the route in this server's join codes

	privKey []byte     // keys the opaque ids of privacy modes (mac); random per process
	privMu  sync.Mutex // serialises read-modify-write of the privacy settings
}

// snapshot is the configuration the hot paths read without touching SQLite.
type snapshot struct {
	display protocol.Display
	people  map[string]protocol.Person
	repos   []RepoConfig
	repoSet map[string]RepoConfig

	personWorker map[string]string // person id -> design override
	tokenWorker  map[string]string // token id -> design override
	tokenName    map[string]string // token id -> worker name

	packs    packSet            // valid installed packs by id
	packRefs []protocol.PackRef // the same, sorted by id, for the state

	privacy      *privacyView               // never nil
	updatePolicy protocol.AgentUpdatePolicy // normalized
	notices      []protocol.Notice          // admin notices from a NoticeStore, expired ones included
	views        map[string]map[string]bool // view name -> its repo ids; empty when views are off
}

// packSet is the valid installed packs, by id.
type packSet map[string]protocol.PackRef

// validWorker reports whether w is a built-in design or an installed worker pack.
func (ps packSet) validWorker(w string) bool {
	return protocol.ValidWorker(w) || ps[w].Workers
}

// validScene reports whether id is an installed pack with scenery.
func (ps packSet) validScene(id string) bool {
	return len(ps[id].Scene) > 0
}

// workerFor resolves a session's design: the token's choice, then the
// person's, then the display setting for the agent, then the agent's
// default. A choice naming a pack that is no longer installed is skipped.
//
// An anonymous person's own choices are skipped too: a design picked for
// one person would tell them apart.
func (sn *snapshot) workerFor(person, token string, agent protocol.Agent) string {
	choices := []string{sn.tokenWorker[token], sn.personWorker[person], sn.display.Workers[agent]}
	if sn.privacy != nil && sn.privacy.mode(person) == ModeAnonymous {
		choices = choices[2:]
	}
	for _, w := range choices {
		if w != "" && sn.packs.validWorker(w) {
			return w
		}
	}
	return protocol.DefaultWorkerFor(agent)
}

func New(o Options) (*Server, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Workspace == "" {
		o.Workspace = DefaultWorkspace
	}
	if o.Store == nil && o.Config.StateFile == "" {
		return nil, errors.New("server: a store is required outside state-file mode")
	}
	if o.Auth == nil {
		o.Auth = NewPasswordAuth(o.Config.AdminPassword, o.Now, o.Logger)
	}
	lim := o.Limits.withDefaults()
	joinRoute, err := parseJoinCodePrefix(o.JoinCodePrefix)
	if err != nil {
		return nil, err
	}
	if o.ClientIP == nil {
		o.ClientIP = TrustedProxyClientIP(o.Config.TrustedProxies)
	}
	s := &Server{
		cfg: o.Config, store: o.Store, ws: o.Workspace, static: o.Static, source: o.Source,
		webhook: o.Webhook, srcStat: o.SourceStatus, srcHeal: o.SourceHealth, now: o.Now, log: o.Logger,
		hub:            newHub(),
		notify:         make(chan struct{}, 1),
		done:           make(chan struct{}),
		agentLimit:     newLimiter(lim.AgentRate, float64(lim.AgentBurst), o.Now),
		auth:           o.Auth,
		displays:       o.Displays,
		settingsLinks:  o.SettingsLinks,
		lastTouch:      map[string]time.Time{},
		lastAgent:      map[string]string{},
		version:        o.Version,
		minAgent:       o.Config.MinAgentVersion,
		installScripts: o.InstallScripts,
		// Join codes have 60 random bits; these limits only stop a flood.
		joinLimit:   newLimiter(float64(lim.JoinPerMinute)/60, float64(lim.JoinPerMinute), o.Now),
		joinGlobal:  newLimiter(float64(lim.JoinGlobalPerMinute)/60, float64(lim.JoinGlobalPerMinute), o.Now),
		hookFails:   newLimiter(float64(lim.WebhookFailuresPerMinute)/60, float64(lim.WebhookFailuresPerMinute), o.Now),
		dlLimit:     newLimiter(0.5, 30, o.Now),
		tvFails:     newLimiter(tvKeyFailuresPerMinute/60.0, tvKeyFailuresPerMinute, o.Now),
		feedFirst:   time.Minute,
		feedEvery:   12 * time.Hour,
		debounce:    500 * time.Millisecond,
		pingEvery:   20 * time.Second,
		recheck:     displayRecheck,
		sweepEvery:  15 * time.Second,
		statusEvery: 5 * time.Second,
		pollEvery:   time.Second,
		slowRequest: time.Second,
		pruneKick:   make(chan struct{}, 1),
		pruneEvery:  time.Hour,
		pruneBatch:  500,
		prunePause:  50 * time.Millisecond,
		maxStreams:  lim.MaxStreams,
		limits:      lim,
		clientIP:    o.ClientIP,
		hosts:       newHostPolicy(o.Config),
		joinRoute:   joinRoute,
		privKey:     make([]byte, 32),
	}
	rand.Read(s.privKey)
	if o.Recorder != nil && s.cfg.StateFile == "" {
		s.recorder, s.recordEvery = o.Recorder, o.RecordEvery
		if s.recordEvery <= 0 {
			s.recordEvery = defaultRecordEvery
		}
		s.recordDue = make(chan struct{}, 1)
		s.recordDue <- struct{}{} // the state at the start
	}
	{
		m := allowedMarkers(lim.Markers)
		s.markers.Store(&m)
	}
	for _, w := range s.securityWarnings() {
		s.log.Warn(w.Message)
	}
	s.SetRetention(o.Config.Retention)
	if s.minAgent == "" {
		s.minAgent = protocol.MinAgentVersion
	}
	s.engine = NewEngine(s.label)
	if o.AgentDist == nil && s.cfg.AgentDist != "" {
		o.AgentDist = os.DirFS(s.cfg.AgentDist)
	}
	if o.AgentDist != nil {
		s.dist = newAgentDist(o.AgentDist, s.log, s.now)
	}
	if s.cfg.UpdateFeed != "" {
		s.feed = &updateFeed{url: s.cfg.UpdateFeed, version: s.version, log: s.log,
			client: &http.Client{Timeout: 15 * time.Second}}
	}
	if o.Packs == nil && s.cfg.DataDir != "" {
		ps, err := packs.OpenLimit(filepath.Join(s.cfg.DataDir, "packs"), lim.MaxPacks)
		if err != nil {
			return nil, err
		}
		o.Packs = DiskPacks{ps}
	}
	if o.Packs != nil {
		s.packs = o.Packs
		for _, in := range s.packs.List() {
			if !in.Valid() {
				s.log.Warn("art pack not usable", "folder", in.ID, "err", in.Error)
			}
		}
	}
	if s.cfg.StateFile != "" {
		s.stateFile = &stateFile{path: s.cfg.StateFile, log: s.log}
		if err := s.stateFile.load(); err != nil {
			// Start anyway with an empty state; the poller keeps trying.
			s.log.Warn("state file not usable yet", "path", s.cfg.StateFile, "err", err)
		}
	}
	if s.store != nil {
		if err := s.reload(); err != nil {
			return nil, err
		}
		tk, err := s.store.Ticker(s.ctx(), s.limits.TickerKeep)
		if err != nil {
			return nil, err
		}
		// The store answers newest first; s.ticker is oldest first.
		s.ticker = make([]protocol.TickerEvent, len(tk))
		for i, ev := range tk {
			s.ticker[len(tk)-1-i] = ev
		}
		// Past the retention limit: gone from the TV at once; the store's
		// copy goes when Start prunes.
		if cutoff := s.retentionCutoff(s.now()); !cutoff.IsZero() {
			s.pruneTicker(cutoff)
		}
	} else {
		s.snap.Store(&snapshot{display: DefaultDisplay(), people: map[string]protocol.Person{}, repoSet: map[string]RepoConfig{}, packs: packSet{},
			privacy: newPrivacyView(Privacy{}), updatePolicy: protocol.AgentUpdatePolicy{}.Normalize(), views: map[string]map[string]bool{}})
	}
	if s.source != nil && s.stateFile == nil {
		s.unsubscribe = s.source.Subscribe(s.onSourceChange)
		s.syncSourceRepos()
	}
	return s, nil
}

// ctx is the context for Store calls made outside a request: it carries the
// server's workspace and is never cancelled.
func (s *Server) ctx() context.Context {
	return WithWorkspace(context.Background(), s.ws)
}

// storeCtx is the context for Store calls made for request r: r's values
// (the workspace included), but not its cancellation.
func (s *Server) storeCtx(r *http.Request) context.Context {
	return context.WithoutCancel(r.Context())
}

// Reload re-reads the settings (display, people, tokens' worker choices and
// names, repos) from the Store, passes the repo list to the Source, and
// pushes a new state to TVs. Call it after changing the Store from outside
// the server (another process, a CLI, an onboarding flow, a plan change).
// The server's own admin writes reload by themselves. Store calls get ctx
// with the server's workspace added; on error the old settings stay.
func (s *Server) Reload(ctx context.Context) error {
	if s.store == nil {
		return errors.New("server: no store to reload from (state-file mode)")
	}
	if err := s.reloadCtx(WithWorkspace(ctx, s.ws)); err != nil {
		return err
	}
	if s.source != nil && s.stateFile == nil {
		s.syncSourceRepos()
	}
	s.changed()
	return nil
}

// reload refreshes the in-memory snapshot from the store.
func (s *Server) reload() error { return s.reloadCtx(s.ctx()) }

func (s *Server) reloadCtx(ctx context.Context) error {
	d, err := s.store.Display(ctx)
	if err != nil {
		return err
	}
	people, err := s.store.People(ctx)
	if err != nil {
		return err
	}
	repos, err := s.store.Repos(ctx)
	if err != nil {
		return err
	}
	var priv Privacy
	if ps, ok := StoreAs[PrivacyStore](s.store); ok {
		if priv, err = ps.Privacy(ctx); err != nil {
			return err
		}
	}
	notices, err := s.loadNotices(ctx)
	if err != nil {
		return err
	}
	enabled := make([]RepoConfig, 0, len(repos))
	for _, r := range repos {
		r.Nick = protocol.StripInvisible(r.Nick)
		if !r.Disabled {
			enabled = append(enabled, r)
		}
	}
	views := map[string]map[string]bool{}
	if vs := s.viewStore(); vs != nil {
		saved, err := vs.Views(ctx)
		if err != nil {
			return err
		}
		for _, v := range saved {
			set := make(map[string]bool, len(v.Repos))
			for _, id := range v.Repos {
				set[id] = true
			}
			views[v.Name] = set
		}
	}
	pol := protocol.AgentUpdatePolicy{}
	if us, ok := StoreAs[AgentUpdateStore](s.store); ok {
		if pol, err = us.AgentUpdatePolicy(ctx); err != nil {
			return err
		}
	}
	sn := &snapshot{display: d, people: map[string]protocol.Person{}, repos: enabled, repoSet: map[string]RepoConfig{},
		personWorker: map[string]string{}, tokenWorker: map[string]string{}, tokenName: map[string]string{}, packs: packSet{},
		privacy: newPrivacyView(priv), updatePolicy: pol.Normalize(), notices: notices, views: views}
	if s.packs != nil {
		for _, in := range s.packs.Valid() {
			ref := in.Ref()
			sn.packs[ref.ID] = ref
			sn.packRefs = append(sn.packRefs, ref)
		}
	}
	for _, p := range people {
		// Names saved before the server stripped bidi controls and
		// zero-width characters on input lose them here.
		sn.people[p.ID] = protocol.Person{Name: protocol.StripInvisible(p.Name), Color: p.Color}
		if p.Worker != "" {
			sn.personWorker[p.ID] = p.Worker
		}
		for _, t := range p.Tokens {
			if t.Worker != "" {
				sn.tokenWorker[t.ID] = t.Worker
			}
			if t.Name != "" {
				sn.tokenName[t.ID] = t.Name
			}
		}
	}
	for _, r := range enabled {
		sn.repoSet[r.ID] = r
	}
	s.snap.Store(sn)
	return nil
}

// repoIDs is the agents' repo list: every enabled repo, hidden ones too, so
// agents report sessions there as repos (which the TV then leaves out)
// rather than as folders.
func (s *Server) repoIDs() []string {
	sn := s.snap.Load()
	ids := make([]string, len(sn.repos))
	for i, r := range sn.repos {
		ids[i] = r.ID
	}
	return ids
}

// sourceRepos is the repos the GitHub source follows: hidden ones are not
// fetched at all.
func (s *Server) sourceRepos() []RepoConfig {
	sn := s.snap.Load()
	out := make([]RepoConfig, 0, len(sn.repos))
	for _, r := range sn.repos {
		if !sn.privacy.hiddenRepos[r.ID] {
			out = append(out, r)
		}
	}
	return out
}

// trunkSetter is implemented by sources that accept per-repo trunk overrides
// (pkg/github does).
type trunkSetter interface{ SetTrunks(map[string]string) }

// syncSourceRepos passes the repo list and trunk overrides to the source.
func (s *Server) syncSourceRepos() {
	repos := s.sourceRepos()
	ids := make([]string, len(repos))
	for i, r := range repos {
		ids[i] = r.ID
	}
	s.source.SetRepos(ids)
	if ts, ok := s.source.(trunkSetter); ok {
		m := map[string]string{}
		for _, r := range repos {
			if r.Trunk != "" {
				m[r.ID] = r.Trunk
			}
		}
		ts.SetTrunks(m)
	}
}

// label gives the engine a person's name and the place for ticker text.
func (s *Server) label(person, repo, folder string) (string, string) {
	sn := s.snap.Load()
	name := person
	if p, ok := sn.people[person]; ok && p.Name != "" {
		name = p.Name
	}
	where := folder
	if repo != "" {
		where = repoName(repo)
		if r, ok := sn.repoSet[repo]; ok && r.Nick != "" {
			where = r.Nick
		}
	}
	return name, where
}

func (s *Server) onSourceChange(id string, ev *protocol.TickerEvent) {
	if ev != nil {
		e := *ev
		if e.At.IsZero() {
			e.At = s.now()
		}
		if e.Repo == "" {
			e.Repo = id
		}
		e.Text = protocol.StripInvisible(e.Text) // names branches and tags from GitHub
		s.addTicker(e)
	}
	s.changed()
}

func (s *Server) addTicker(evs ...protocol.TickerEvent) {
	// Lines about a person hidden from the TV are not kept at all.
	if pv := s.snap.Load().privacy; len(pv.people) > 0 {
		kept := evs[:0:0]
		for _, ev := range evs {
			if ev.Person == "" || !pv.hidden(ev.Person) {
				kept = append(kept, ev)
			}
		}
		evs = kept
	}
	evs = s.keepTicker(evs)
	if len(evs) == 0 {
		return
	}
	s.tickerMu.Lock()
	s.ticker = append(s.ticker, evs...)
	if keep := s.limits.TickerKeep; len(s.ticker) >= 2*keep {
		// Amortised O(1): one copy of keep events per keep events added.
		n := copy(s.ticker, s.ticker[len(s.ticker)-keep:])
		clear(s.ticker[n:])
		s.ticker = s.ticker[:n]
	}
	s.tickerMu.Unlock()
	if s.store != nil {
		for _, ev := range evs {
			if err := s.store.AddTicker(s.ctx(), ev); err != nil {
				s.log.Error("store ticker event", "err", err)
			}
		}
	}
}

func (s *Server) recentTicker(n int) []protocol.TickerEvent {
	s.tickerMu.Lock()
	defer s.tickerMu.Unlock()
	n = min(n, len(s.ticker), s.limits.TickerKeep)
	out := make([]protocol.TickerEvent, n)
	for i := range out {
		out[i] = s.ticker[len(s.ticker)-1-i]
	}
	return out
}

// changed asks the broadcaster to push a new state, and the recorder's loop
// to record one. Never blocks.
func (s *Server) changed() {
	select {
	case s.notify <- struct{}{}:
	default:
	}
	select {
	case s.recordDue <- struct{}{}: // nil without a recorder: never ready
	default:
	}
}

// Start runs the background loops (broadcaster, sweeper or state-file
// poller, housekeeping) until ctx ends or Close is called. Handler works
// without it, but nothing is pushed to TVs. When ctx ends the server stops
// as if Close had been called: open state streams end and Done closes once
// everything has returned. Start does nothing after the first call, or
// after Close.
func (s *Server) Start(ctx context.Context) {
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	if s.started || s.closing {
		return
	}
	s.started = true
	ctx, s.cancel = context.WithCancel(ctx)
	run := func(f func(context.Context)) {
		s.loops.Add(1)
		go func() {
			defer s.loops.Done()
			f(ctx)
		}()
	}
	run(s.broadcastLoop)
	if s.stateFile != nil {
		run(func(ctx context.Context) { s.stateFile.poll(ctx, s.pollEvery, s.changed) })
	} else {
		run(s.sweepLoop)
		run(s.statusLoop)
		run(s.retentionLoop)
	}
	run(s.housekeeping)
	if s.recorder != nil {
		run(s.recordLoop)
	}
	if s.feed != nil {
		run(func(ctx context.Context) { s.feed.loop(ctx, s.feedFirst, s.feedEvery) })
	}
	go func() {
		<-ctx.Done()
		s.stop()
	}()
}

// Close stops the server: it ends the background loops, ends every open
// state stream (SSE) with the end of its response, refuses new streams
// (503), unsubscribes from Options.Source and gives Options.Recorder the
// last state. It then waits for all of that to finish, or for ctx to end
// (returning ctx.Err(); the stop goes on in the background). Close may be
// called more than once, and without Start. It does not close the Store,
// the PackStore or the Source, and it does not stop Handler from serving:
// stop routing requests to the server first. The agent and admin routes
// still work after Close but nothing is pushed.
func (s *Server) Close(ctx context.Context) error {
	s.lifeMu.Lock()
	s.closing = true
	cancel := s.cancel
	s.lifeMu.Unlock()
	if cancel != nil {
		cancel() // the goroutine started by Start calls stop
	} else {
		go s.stop()
	}
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Done is closed once the server has stopped (Close, or the end of Start's
// context) and its loops and open streams have all returned.
func (s *Server) Done() <-chan struct{} { return s.done }

// stop ends streams, unsubscribes, waits for loops and streams, and closes
// done. Runs once.
func (s *Server) stop() {
	s.stopOnce.Do(func() {
		s.hub.close()
		if s.unsubscribe != nil {
			s.unsubscribe()
		}
		s.loops.Wait()
		s.hub.wait()
		close(s.done)
	})
}

func (s *Server) broadcastLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.notify:
		}
		s.broadcast()
		// Debounce: at most one push per interval; changes in the meantime
		// collapse into the pending notify.
		t := time.NewTimer(s.debounce)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// broadcast builds and encodes one state per view the open streams show
// (not one per stream) and sends each stream its view's.
func (s *Server) broadcast() {
	views := s.hub.views()
	frames := make(map[string][]byte, len(views))
	for _, v := range views {
		b, err := s.stateJSON(v)
		if err != nil {
			s.log.Error("build state", "view", v, "err", err)
			continue
		}
		frames[v] = b
	}
	if s.hub.publish(frames, views) {
		s.changed() // a stream of another view opened meanwhile: build it too
	}
	s.keepEncoders(views)
}

func (s *Server) sweepLoop(ctx context.Context) {
	t := time.NewTicker(s.sweepEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sweep()
		}
	}
}

func (s *Server) sweep() {
	changed, tk := s.engine.Sweep(s.now())
	s.addTicker(tk...)
	if changed {
		s.changed()
	}
}

func (s *Server) housekeeping(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.agentLimit.prune()
			s.joinLimit.prune()
			s.hookFails.prune()
			s.dlLimit.prune()
			s.tvFails.prune()
			if p, ok := s.auth.(Pruner); ok {
				p.Prune()
			}
		}
	}
}

// ListenAndServe starts the background loops and serves HTTP (or HTTPS when
// a certificate is configured) until ctx ends, then shuts down gracefully.
func (s *Server) ListenAndServe(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.Start(ctx)

	// Requests (notably SSE streams) get a context that ends at shutdown,
	// so Shutdown does not wait on open streams.
	reqCtx, cancelReqs := context.WithCancel(context.Background())
	defer cancelReqs()
	newServer := func(h http.Handler) *http.Server {
		return &http.Server{
			Handler:           h,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			IdleTimeout:       120 * time.Second,
			MaxHeaderBytes:    32 << 10,
			BaseContext:       func(net.Listener) context.Context { return reqCtx },
			ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
		}
	}
	type listener struct {
		name string
		hs   *http.Server
		ln   net.Listener
	}
	var lns []listener
	add := func(name, addr string, h http.Handler) error {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			for _, l := range lns {
				l.ln.Close()
			}
			return err
		}
		lns = append(lns, listener{name, newServer(h), ln})
		return nil
	}
	if err := add("main", s.cfg.Listen, s.Handler()); err != nil {
		return err
	}
	if s.cfg.PublicListen != "" {
		if err := add("public", s.cfg.PublicListen, s.PublicHandler()); err != nil {
			return fmt.Errorf("public listener: %w", err)
		}
	}
	errc := make(chan error, len(lns))
	for _, l := range lns {
		go func() {
			if s.cfg.TLSCert != "" {
				l.hs.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
				s.log.Info("listening", "which", l.name, "addr", l.ln.Addr().String(), "tls", true)
				errc <- l.hs.ServeTLS(l.ln, s.cfg.TLSCert, s.cfg.TLSKey)
			} else {
				s.log.Info("listening", "which", l.name, "addr", l.ln.Addr().String(), "tls", false)
				errc <- l.hs.Serve(l.ln)
			}
		}()
	}
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	s.log.Info("shutting down")
	cancelReqs()
	sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer scancel()
	for _, l := range lns {
		if err := l.hs.Shutdown(sctx); err != nil {
			return fmt.Errorf("shutdown %s: %w", l.name, err)
		}
	}
	return s.Close(sctx)
}
