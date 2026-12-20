package server

import (
	"context"
	"crypto/sha256"
	"sort"
	"sync"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// testStore is an in-memory Store with both optional extensions, standing
// in for sqlitestore.Store (which this package's tests cannot import: it
// imports this package). It behaves like the SQLite store where the tests
// look: tokens and join codes kept only as hashes, people by id, tokens by
// creation, the newest 200 ticker events.
type testStore struct {
	mu      sync.Mutex
	display *protocol.Display
	people  map[string]*testPerson
	tokens  []*testToken // in creation order
	seen    map[string]string
	repos   []RepoConfig
	ticker  []protocol.TickerEvent // oldest first
	codes   map[string]testCode    // code hash -> code
	privacy *Privacy
	policy  protocol.AgentUpdatePolicy
	notices []protocol.Notice
	views   []View
	renamed []map[string]string // each SetViews call's renames
	// pruneCalls counts PruneBefore calls.
	pruneCalls int
}

// AgentUpdatePolicy and SetAgentUpdatePolicy: the in-memory AgentUpdateStore.
func (s *testStore) AgentUpdatePolicy(context.Context) (protocol.AgentUpdatePolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.policy, nil
}

func (s *testStore) SetAgentUpdatePolicy(_ context.Context, p protocol.AgentUpdatePolicy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.policy = p
	return nil
}

type testPerson struct{ id, name, color, worker string }

type testToken struct {
	info   TokenInfo
	person string
	hash   [32]byte
}

type testCode struct {
	token   string
	expires time.Time
}

// testStores makes openTestStore(dir) return the same store for the same
// dir, so a test can "restart" over its data.
var testStores sync.Map

// openTestStore returns the in-memory store for dir, making it on first use.
func openTestStore(dir string) (*testStore, error) {
	st, _ := testStores.LoadOrStore(dir, newTestStore())
	return st.(*testStore), nil
}

func newTestStore() *testStore {
	return &testStore{people: map[string]*testPerson{}, seen: map[string]string{}, repos: []RepoConfig{}, codes: map[string]testCode{}}
}

var (
	_ Store             = (*testStore)(nil)
	_ AgentVersionStore = (*testStore)(nil)
	_ JoinCodeStore     = (*testStore)(nil)
	_ PrivacyStore      = (*testStore)(nil)
	_ NoticeStore       = (*testStore)(nil)
	_ RetentionStore    = (*testStore)(nil)
)

// PruneBefore is the in-memory RetentionStore, like sqlitestore's: ticker
// lines, then last-seen times, then tokens' last use and agent build.
func (s *testStore) PruneBefore(_ context.Context, cutoff time.Time, limit int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneCalls++
	n := 0
	old := func(at string) bool {
		t, err := time.Parse(time.RFC3339Nano, at)
		return err == nil && t.Before(cutoff)
	}
	kept := s.ticker[:0]
	for _, ev := range s.ticker {
		if n < limit && ev.At.Before(cutoff) {
			n++
			continue
		}
		kept = append(kept, ev)
	}
	clear(s.ticker[len(kept):])
	s.ticker = kept
	for p, at := range s.seen {
		if n < limit && old(at) {
			delete(s.seen, p)
			n++
		}
	}
	for _, t := range s.tokens {
		if n < limit && t.info.LastUsed != "" && old(t.info.LastUsed) {
			t.info.LastUsed, t.info.Agent = "", nil
			n++
		}
	}
	return n, nil
}

func (s *testStore) Privacy(_ context.Context) (Privacy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := Privacy{HiddenRepos: []string{}, HiddenBranches: []string{}, People: map[string]PersonPrivacy{}}
	if s.privacy != nil {
		p.DefaultMode = s.privacy.DefaultMode
		p.HiddenRepos = append(p.HiddenRepos, s.privacy.HiddenRepos...)
		p.HiddenBranches = append(p.HiddenBranches, s.privacy.HiddenBranches...)
		p.CollectOff = append([]string{}, s.privacy.CollectOff...)
		for id, pp := range s.privacy.People {
			p.People[id] = pp
		}
	}
	return p, nil
}

func (s *testStore) SetPrivacy(_ context.Context, p Privacy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := Privacy{DefaultMode: p.DefaultMode, HiddenRepos: append([]string{}, p.HiddenRepos...),
		HiddenBranches: append([]string{}, p.HiddenBranches...), People: map[string]PersonPrivacy{}, CollectOff: append([]string{}, p.CollectOff...)}
	for id, pp := range p.People {
		if s.people[id] != nil {
			c.People[id] = pp
		}
	}
	s.privacy = &c
	return nil
}

func (s *testStore) Notices(context.Context) ([]protocol.Notice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]protocol.Notice{}, s.notices...), nil
}

func (s *testStore) SetNotices(_ context.Context, ns []protocol.Notice) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notices = append([]protocol.Notice{}, ns...)
	return nil
}

func (s *testStore) Views(context.Context) ([]View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]View, len(s.views))
	for i, v := range s.views {
		out[i] = View{Name: v.Name, Repos: append([]string{}, v.Repos...)}
	}
	return out, nil
}

func (s *testStore) SetViews(_ context.Context, vs []View, renamed map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.views = append([]View{}, vs...)
	s.renamed = append(s.renamed, renamed)
	return nil
}

func (s *testStore) Close() error { return nil }

func (s *testStore) Display(context.Context) (protocol.Display, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.display == nil {
		return DefaultDisplay(), nil
	}
	d := *s.display
	d.Workers = map[protocol.Agent]string{}
	for k, v := range s.display.Workers {
		d.Workers[k] = v
	}
	return d, nil
}

func (s *testStore) SetDisplay(_ context.Context, d protocol.Display) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.display = &d
	return nil
}

func (s *testStore) People(context.Context) ([]PersonInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []PersonInfo{}
	for _, p := range s.people {
		pi := PersonInfo{ID: p.id, Name: p.name, Color: p.color, Worker: p.worker, Tokens: []TokenInfo{}}
		for _, t := range s.tokens {
			if t.person == p.id {
				ti := t.info
				if ti.Agent != nil {
					a := *ti.Agent
					ti.Agent = &a
				}
				pi.Tokens = append(pi.Tokens, ti)
			}
		}
		out = append(out, pi)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *testStore) PersonExists(_ context.Context, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.people[id] != nil, nil
}

func (s *testStore) UpsertPerson(_ context.Context, id, name, color string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.people[id]; p != nil {
		p.name, p.color = name, color
		return nil
	}
	s.people[id] = &testPerson{id: id, name: name, color: color}
	return nil
}

func (s *testStore) SetPersonWorker(_ context.Context, id, worker string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.people[id]; p != nil {
		p.worker = worker
	}
	return nil
}

func (s *testStore) DeletePerson(_ context.Context, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.people[id] == nil {
		return false, nil
	}
	delete(s.people, id)
	delete(s.seen, id)
	if s.privacy != nil {
		delete(s.privacy.People, id)
	}
	kept := s.tokens[:0]
	for _, t := range s.tokens {
		if t.person == id {
			s.dropCodes(t.info.ID)
			continue
		}
		kept = append(kept, t)
	}
	s.tokens = kept
	return true, nil
}

func (s *testStore) dropCodes(tokenID string) {
	for h, c := range s.codes {
		if c.token == tokenID {
			delete(s.codes, h)
		}
	}
}

func (s *testStore) token(id string) *testToken {
	for _, t := range s.tokens {
		if t.info.ID == id {
			return t
		}
	}
	return nil
}

func (s *testStore) CreateToken(_ context.Context, person, label string, now time.Time) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, tok := "t_"+RandomString(12), "bw_"+RandomString(32)
	s.tokens = append(s.tokens, &testToken{info: TokenInfo{ID: id, Label: label, Created: FormatTime(now)}, person: person, hash: sha256.Sum256([]byte(tok))})
	return id, tok, nil
}

func (s *testStore) SetTokenWorker(_ context.Context, id, worker string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.token(id)
	if t != nil {
		t.info.Worker = worker
	}
	return t != nil, nil
}

func (s *testStore) SetTokenName(_ context.Context, id, name string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.token(id)
	if t != nil {
		t.info.Name = name
	}
	return t != nil, nil
}

func (s *testStore) DeleteToken(_ context.Context, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, t := range s.tokens {
		if t.info.ID == id {
			s.tokens = append(s.tokens[:i], s.tokens[i+1:]...)
			s.dropCodes(id)
			return true, nil
		}
	}
	return false, nil
}

func (s *testStore) TokenOwner(_ context.Context, tok string) (string, string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := sha256.Sum256([]byte(tok))
	for _, t := range s.tokens {
		if t.hash == h {
			return t.info.ID, t.person, true, nil
		}
	}
	return "", "", false, nil
}

func (s *testStore) Touch(ctx context.Context, tokenID, person string, now time.Time) error {
	return s.TouchAgent(ctx, tokenID, person, protocol.AgentInfo{}, now)
}

func (s *testStore) TouchAgent(_ context.Context, tokenID, person string, a protocol.AgentInfo, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.token(tokenID); t != nil {
		t.info.LastUsed = FormatTime(now)
		if a.Version != "" {
			t.info.Agent = &a
		}
	}
	s.seen[person] = FormatTime(now)
	return nil
}

func (s *testStore) Agents(context.Context) ([]AgentSeen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []AgentSeen{}
	for p, at := range s.seen {
		out = append(out, AgentSeen{Person: p, LastSeen: at})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen > out[j].LastSeen })
	return out, nil
}

func (s *testStore) Repos(context.Context) ([]RepoConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]RepoConfig{}, s.repos...), nil
}

func (s *testStore) SetRepos(_ context.Context, repos []RepoConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.repos = append([]RepoConfig{}, repos...)
	return nil
}

func (s *testStore) AddTicker(_ context.Context, ev protocol.TickerEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ticker = append(s.ticker, ev)
	if len(s.ticker) > 200 {
		s.ticker = s.ticker[len(s.ticker)-200:]
	}
	return nil
}

func (s *testStore) Ticker(_ context.Context, n int) ([]protocol.TickerEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []protocol.TickerEvent{}
	for i := len(s.ticker) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, s.ticker[i])
	}
	return out, nil
}

func (s *testStore) CreateJoinCode(_ context.Context, tokenID string, codeHash []byte, expires, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropCodes(tokenID)
	s.codes[string(codeHash)] = testCode{token: tokenID, expires: expires}
	return nil
}

func (s *testStore) PeekJoinCode(_ context.Context, codeHash []byte, now time.Time) (string, string, string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.codes[string(codeHash)]
	t := s.token(c.token)
	if !ok || t == nil || !c.expires.After(now) {
		return "", "", "", false, nil
	}
	return t.info.ID, t.person, t.info.Label, true, nil
}

func (s *testStore) RedeemJoinCode(_ context.Context, codeHash []byte, now time.Time) (string, string, string, string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.codes[string(codeHash)]
	t := s.token(c.token)
	if !ok || t == nil || !c.expires.After(now) {
		return "", "", "", "", false, nil
	}
	delete(s.codes, string(codeHash))
	tok := "bw_" + RandomString(32)
	t.hash = sha256.Sum256([]byte(tok))
	return t.info.ID, t.person, t.info.Label, tok, true, nil
}

// hasPlain reports whether any stored hash equals b, the way a store that
// kept codes in plain text would.
func (s *testStore) hasPlain(b string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.codes[b]
	return ok
}
