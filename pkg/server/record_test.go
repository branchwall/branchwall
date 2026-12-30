package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// fakeRecorder keeps every state it is given. With gate set, each call
// waits for a value from it (or for it to be closed).
type fakeRecorder struct {
	gate chan struct{}
	err  error

	mu     sync.Mutex
	states []protocol.State
	raw    [][]byte // each state's JSON at the time of the call
	starts []time.Time
	ends   []time.Time
	ws     []string
	active int
	most   int // calls running at the same time
}

func (r *fakeRecorder) RecordState(ctx context.Context, st protocol.State) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.states, r.raw = append(r.states, st), append(r.raw, b)
	r.starts, r.ws = append(r.starts, time.Now()), append(r.ws, WorkspaceFrom(ctx))
	r.active++
	r.most = max(r.most, r.active)
	r.mu.Unlock()
	if r.gate != nil {
		<-r.gate
	}
	r.mu.Lock()
	r.active--
	r.ends = append(r.ends, time.Now())
	r.mu.Unlock()
	return r.err
}

func (r *fakeRecorder) calls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.states)
}

func (r *fakeRecorder) last() protocol.State {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.states) == 0 {
		return protocol.State{}
	}
	return r.states[len(r.states)-1]
}

func closeServer(t *testing.T, s *Server) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func withRecorder(r StateRecorder, every time.Duration) func(*Options) {
	return func(o *Options) { o.Recorder, o.RecordEvery = r, every }
}

// normal is st's JSON with each lane's sessions in a fixed order (the
// server gives them in none).
func normal(t *testing.T, st protocol.State) string {
	t.Helper()
	byID := func(a, b protocol.Session) int { return strings.Compare(a.ID, b.ID) }
	st.OddJobs = slices.Clone(st.OddJobs)
	slices.SortFunc(st.OddJobs, byID)
	st.Repos = slices.Clone(st.Repos)
	for i := range st.Repos {
		st.Repos[i].Sessions = slices.Clone(st.Repos[i].Sessions)
		slices.SortFunc(st.Repos[i].Sessions, byID)
	}
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The recorder gets what the TV gets, with no TV connected, and what the
// privacy settings, a person's own hide and the team policy keep off the
// wall is in none of the states.
func TestRecorderGetsTheTVsState(t *testing.T) {
	rec := &fakeRecorder{}
	pf := newPrivacyFixtureWith(t, withRecorder(rec, 10*time.Millisecond))
	pf.setPrivacy(Privacy{
		HiddenRepos:    []string{repoSecret},
		HiddenBranches: []string{"security/*"},
		CollectOff:     []string{"worker", "os"},
		People: map[string]PersonPrivacy{
			"ivy":    {Mode: ModeInitials},
			"gwyn":   {Mode: ModeAlias, Alias: "Comet"},
			"linus":  {Mode: ModeAnonymous},
			"zoltan": {Hidden: true},
		},
	})
	// Until here the settings showed everyone; no session was live yet.
	before := normal(t, getState(t, pf.fixture))
	waitFor(t, "state with the privacy settings", func() bool { return normal(t, rec.last()) == before })
	first := rec.calls()

	app := `,"repo":"` + repoApp + `"`
	pf.send("alex", 1, "permission", app+`,"branch":"feat/login","name":"Bret"`)
	pf.send("ivy", 2, "permission", app+`,"branch":"security/token-leak"`)
	pf.send("gwyn", 3, "permission", app+`,"branch":"feat/gears"`)
	pf.send("linus", 4, "permission", app+`,"branch":"feat/kernel"`)
	pf.send("zoltan", 5, "permission", app+`,"branch":"feat/zoltan-work"`)
	pf.send("alex", 6, "permission", `,"repo":"`+repoSecret+`","branch":"feat/moon"`)
	pf.send("alex", 7, "permission", app+`,"branch":"feat/alex-hidden","hidden":true`)
	pf.send("alex", 8, "permission", `,"folder":"notes"`)

	want := getState(t, pf.fixture)
	if len(want.Repos) != 1 || len(want.Repos[0].Sessions) != 4 || len(want.OddJobs) != 1 {
		t.Fatalf("unexpected wall: %+v", want)
	}
	waitFor(t, "the TV's state", func() bool { return normal(t, rec.last()) == normal(t, want) })
	closeServer(t, pf.srv)
	if got := normal(t, rec.last()); got != normal(t, want) {
		t.Errorf("last state:\n got %s\nwant %s", got, normal(t, want))
	}

	forbidden := []string{"ivy", "Lovelace", "gwyn", "Hopper", "linus", "Torvo", "zoltan", "Quill",
		"skunkworks", "Moonshot", "feat/moon", "security/", "token-leak", "alex-hidden", "Bret"}
	for i, b := range rec.raw[first-1:] {
		if l := leaks(string(b), forbidden); len(l) > 0 {
			t.Errorf("state %d leaks %q:\n%s", i, l, b)
		}
	}
	for i, st := range rec.states {
		// Kept states are not changed afterwards.
		if b, _ := json.Marshal(st); !bytes.Equal(b, rec.raw[i]) {
			t.Errorf("state %d changed after the call", i)
		}
		// Stored as JSON, a state reads back as it was.
		var back protocol.State
		if err := json.Unmarshal(rec.raw[i], &back); err != nil {
			t.Fatal(err)
		}
		if b, _ := json.Marshal(back); !bytes.Equal(b, rec.raw[i]) {
			t.Errorf("state %d does not survive JSON:\n got %s\nwant %s", i, b, rec.raw[i])
		}
		if back.V != protocol.Version || back.View != "" || rec.ws[i] != DefaultWorkspace {
			t.Errorf("state %d: v %d, view %q, workspace %q", i, back.V, back.View, rec.ws[i])
		}
	}
}

// One call at the start, at most one per RecordEvery whatever changes, and
// one on Close with the changes since.
func TestRecorderPace(t *testing.T) {
	rec := &fakeRecorder{}
	f := newFixtureWith(t, nil, withRecorder(rec, time.Hour))
	waitFor(t, "state at the start", func() bool { return rec.calls() == 1 })
	f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON("tool", f.clk.Now(), `,"repo":"`+repoApp+`"`)))
	time.Sleep(50 * time.Millisecond)
	if n := rec.calls(); n != 1 {
		t.Fatalf("%d calls within RecordEvery, want 1", n)
	}
	closeServer(t, f.srv)
	if n := rec.calls(); n != 2 {
		t.Fatalf("%d calls after Close, want 2", n)
	}
	if st := rec.last(); len(st.Repos) != 1 || len(st.Repos[0].Sessions) != 1 {
		t.Fatalf("last state lacks the newest change: %+v", st)
	}

	const every = 40 * time.Millisecond
	rec = &fakeRecorder{}
	f = newFixtureWith(t, nil, withRecorder(rec, every))
	for range 60 {
		f.srv.changed()
		time.Sleep(5 * time.Millisecond)
	}
	closeServer(t, f.srv)
	if n := len(rec.starts); n < 3 {
		t.Fatalf("only %d calls", n)
	}
	for i := 1; i < len(rec.starts)-1; i++ { // the last one, on Close, does not wait
		if d := rec.starts[i].Sub(rec.ends[i-1]); d < every {
			t.Errorf("call %d came %v after the one before, want at least %v", i, d, every)
		}
	}
	if rec.most != 1 {
		t.Errorf("%d calls at the same time", rec.most)
	}
}

func TestRecorderUnset(t *testing.T) {
	f := newFixture(t, nil)
	if f.srv.recordDue != nil {
		t.Error("a server without a recorder keeps track of changes to record")
	}
	for _, g := range serverGoroutines() {
		if strings.Contains(g, "recordLoop") {
			t.Error("the recorder's loop runs without a recorder")
		}
	}

	// State-file mode has no privacy settings to apply: never called.
	rec := &fakeRecorder{}
	f = newFixtureWith(t, func(c *Config) { c.StateFile = t.TempDir() + "/state.json" }, withRecorder(rec, time.Millisecond))
	f.srv.changed()
	time.Sleep(20 * time.Millisecond)
	closeServer(t, f.srv)
	if n := rec.calls(); n != 0 {
		t.Errorf("%d calls in state-file mode", n)
	}

	for _, every := range []time.Duration{0, -1} {
		f = newFixtureWith(t, nil, withRecorder(rec, every))
		if f.srv.recordEvery != defaultRecordEvery {
			t.Errorf("RecordEvery %v: %v", every, f.srv.recordEvery)
		}
	}
}

// A recorder that never returns holds up neither the state, the stream, the
// agents nor the admin API; only Close waits, as long as its ctx says.
func TestBlockedRecorderDelaysNothing(t *testing.T) {
	rec := &fakeRecorder{gate: make(chan struct{})}
	pf := newPrivacyFixtureWith(t, withRecorder(rec, time.Millisecond))
	waitFor(t, "first call", func() bool { return rec.calls() == 1 })

	ch, _ := openStream(t, pf.ts.URL+"/api/v1/stream")
	next(t, ch)
	pf.send("alex", 1, "tool", `,"repo":"`+repoApp+`"`)
	if st := getState(t, pf.fixture); len(st.Repos[0].Sessions) != 1 {
		t.Fatalf("state: %+v", st.Repos[0])
	}
	for len(next(t, ch).Repos[0].Sessions) != 1 {
	}
	pf.setPrivacy(Privacy{HiddenRepos: []string{repoApp}})
	for len(next(t, ch).Repos) != 1 {
	}
	if n := rec.calls(); n != 1 {
		t.Fatalf("%d calls while the first is still running", n)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := pf.srv.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close with a blocked recorder: %v", err)
	}
	for range ch { // the stream ends all the same
	}
	close(rec.gate)
	closeServer(t, pf.srv)
	if st := rec.last(); rec.calls() != 2 || len(st.Repos) != 1 || st.Repos[0].ID != repoSecret {
		t.Fatalf("%d calls, last %+v", rec.calls(), st.Repos)
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuffer) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

// A failing recorder is logged and called again; the wall carries on.
func TestFailingRecorder(t *testing.T) {
	rec := &fakeRecorder{err: errors.New("disk full")}
	var logs lockedBuffer
	f := newFixtureWith(t, nil, func(o *Options) {
		withRecorder(rec, time.Millisecond)(o)
		o.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	})
	ch, _ := openStream(t, f.ts.URL+"/api/v1/stream")
	next(t, ch)
	f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON("tool", f.clk.Now(), `,"repo":"`+repoApp+`"`)))
	for len(next(t, ch).Repos[0].Sessions) != 1 {
	}
	want := getState(t, f)
	waitFor(t, "a call after the failed one", func() bool { return normal(t, rec.last()) == normal(t, want) })
	closeServer(t, f.srv)
	if l := logs.String(); !strings.Contains(l, "record state") || !strings.Contains(l, "disk full") {
		t.Errorf("error not logged:\n%s", l)
	}
}
