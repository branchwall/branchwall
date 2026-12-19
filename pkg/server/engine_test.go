package server

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

var t0 = time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)

const hashA = "aaaaaaaaaaaa0000000000000000000000000000000000000000000000000000"
const hashB = "bbbbbbbbbbbb0000000000000000000000000000000000000000000000000000"

func ev(kind protocol.Kind, at time.Time) protocol.Event {
	return protocol.Event{Session: hashA, Kind: kind, Repo: "github.com/acme/app", Branch: "feat/x", OS: protocol.OSLinux, At: at}
}

func only(t *testing.T, e *Engine) protocol.Session {
	t.Helper()
	ss := e.Sessions()
	if len(ss) != 1 {
		t.Fatalf("want 1 session, got %d", len(ss))
	}
	return ss[0]
}

func TestEngineStates(t *testing.T) {
	e := NewEngine(nil)
	steps := []struct {
		kind protocol.Kind
		want protocol.SessionState
	}{
		{protocol.KindSessionStart, protocol.StateYourTurn},
		{protocol.KindPrompt, protocol.StateThinking},
		{protocol.KindTool, protocol.StateWorking},
		{protocol.KindPermission, protocol.StateWaiting},
		{protocol.KindTool, protocol.StateWorking},
		{protocol.KindSubagentStart, protocol.StateWorking},
		{protocol.KindStop, protocol.StateYourTurn},
	}
	for i, st := range steps {
		at := t0.Add(time.Duration(i) * time.Second)
		e.Apply("alex", []protocol.Event{ev(st.kind, at)}, at)
		s := only(t, e)
		if s.State != st.want {
			t.Fatalf("step %d %s: state %s, want %s", i, st.kind, s.State, st.want)
		}
	}
	s := only(t, e)
	if s.ID != hashA[:12] || s.Person != "alex" || s.Subagents != 1 || s.Since != t0.Add(6*time.Second) {
		t.Fatalf("unexpected session %+v", s)
	}
	e.Apply("alex", []protocol.Event{ev(protocol.KindSessionEnd, t0.Add(time.Minute))}, t0.Add(time.Minute))
	if n := e.Len(); n != 0 {
		t.Fatalf("session_end left %d sessions", n)
	}
}

func TestEngineKeyedByPerson(t *testing.T) {
	e := NewEngine(nil)
	e.Apply("alex", []protocol.Event{ev(protocol.KindPrompt, t0)}, t0)
	e.Apply("sam", []protocol.Event{ev(protocol.KindTool, t0)}, t0)
	if e.Len() != 2 {
		t.Fatalf("same hash, different people: want 2 sessions, got %d", e.Len())
	}
}

func TestEngineSubagentsFloored(t *testing.T) {
	e := NewEngine(nil)
	e.Apply("alex", []protocol.Event{ev(protocol.KindSessionStart, t0)}, t0)
	e.Apply("alex", []protocol.Event{ev(protocol.KindSubagentStop, t0.Add(time.Second)), ev(protocol.KindSubagentStop, t0.Add(2*time.Second))}, t0)
	if s := only(t, e); s.Subagents != 0 {
		t.Fatalf("subagents %d, want 0", s.Subagents)
	}
	e.Apply("alex", []protocol.Event{ev(protocol.KindSubagentStart, t0.Add(3*time.Second)), ev(protocol.KindSubagentStart, t0.Add(4*time.Second))}, t0)
	if s := only(t, e); s.Subagents != 2 || s.State != protocol.StateYourTurn {
		t.Fatalf("got %+v", s)
	}
}

func TestEngineOutOfOrder(t *testing.T) {
	e := NewEngine(nil)
	newer := ev(protocol.KindPrompt, t0.Add(10*time.Second))
	newer.Branch = "feat/new"
	e.Apply("alex", []protocol.Event{newer}, t0.Add(10*time.Second))

	// A late queue flush with older events must not move the session back.
	older := ev(protocol.KindStop, t0)
	older.Branch = "feat/old"
	older2 := ev(protocol.KindSubagentStart, t0.Add(time.Second))
	changed, tk := e.Apply("alex", []protocol.Event{older, ev(protocol.KindPermission, t0.Add(500*time.Millisecond)), older2}, t0.Add(11*time.Second))
	s := only(t, e)
	if s.State != protocol.StateThinking || s.Branch != "feat/new" || !s.LastEvent.Equal(t0.Add(10*time.Second)) {
		t.Fatalf("older events moved the session: %+v", s)
	}
	if len(tk) != 0 {
		t.Fatalf("stale permission produced a ticker line: %+v", tk)
	}
	if s.Subagents != 1 || !changed {
		t.Fatalf("sub-agent delta should apply regardless of order: %+v", s)
	}

	// A stale session_end does not remove a session that is newer.
	e.Apply("alex", []protocol.Event{ev(protocol.KindSessionEnd, t0.Add(5*time.Second))}, t0.Add(12*time.Second))
	if e.Len() != 1 {
		t.Fatal("stale session_end removed a live session")
	}

	// After a real end, late events do not resurrect it...
	e.Apply("alex", []protocol.Event{ev(protocol.KindSessionEnd, t0.Add(20*time.Second))}, t0.Add(20*time.Second))
	e.Apply("alex", []protocol.Event{ev(protocol.KindTool, t0.Add(15*time.Second))}, t0.Add(21*time.Second))
	if e.Len() != 0 {
		t.Fatal("late event resurrected an ended session")
	}
	// ...but newer ones (a resumed session) do.
	e.Apply("alex", []protocol.Event{ev(protocol.KindPrompt, t0.Add(30*time.Second))}, t0.Add(30*time.Second))
	if e.Len() != 1 {
		t.Fatal("newer event after end should start the session again")
	}
}

// A session sent with no repo and no folder (work outside the board's
// repos) is still a session, and its ticker line names no place.
func TestEngineElsewhere(t *testing.T) {
	e := NewEngine(func(p, r, f string) (string, string) { return "Alex", f })
	x := protocol.Event{Session: strings.Repeat("c", 64), Kind: protocol.KindPermission, OS: protocol.OSLinux, At: t0}
	if err := x.Validate(); err != nil {
		t.Fatal(err)
	}
	_, tk := e.Apply("alex", []protocol.Event{x}, t0)
	if len(tk) != 1 || tk[0].Text != "Alex's session needs approval elsewhere" || tk[0].Repo != "" {
		t.Fatalf("ticker %+v", tk)
	}
	live := e.Live()
	if len(live) != 1 || live[0].Repo != "" || live[0].Folder != "" || live[0].Branch != "" || live[0].State != protocol.StateWaiting {
		t.Fatalf("live %+v", live)
	}
}

func TestEngineApprovalTickerDedup(t *testing.T) {
	e := NewEngine(func(p, r, f string) (string, string) { return "Alex", "Frontend" })
	at := t0
	_, tk := e.Apply("alex", []protocol.Event{ev(protocol.KindPermission, at)}, at)
	if len(tk) != 1 || tk[0].Text != "Alex's session needs approval in Frontend" || tk[0].Kind != "warn" || tk[0].Repo != "github.com/acme/app" {
		t.Fatalf("ticker %+v", tk)
	}
	// Approve, then another request within 5 min: no repeat.
	e.Apply("alex", []protocol.Event{ev(protocol.KindTool, at.Add(time.Minute))}, at)
	_, tk = e.Apply("alex", []protocol.Event{ev(protocol.KindPermission, at.Add(2*time.Minute))}, at)
	if len(tk) != 0 {
		t.Fatalf("repeat within 5 min: %+v", tk)
	}
	e.Apply("alex", []protocol.Event{ev(protocol.KindTool, at.Add(3*time.Minute))}, at)
	_, tk = e.Apply("alex", []protocol.Event{ev(protocol.KindPermission, at.Add(6*time.Minute))}, at)
	if len(tk) != 1 {
		t.Fatalf("after 5 min a new request should tick: %+v", tk)
	}
}

func TestEngineSleepAndRemove(t *testing.T) {
	e := NewEngine(func(p, r, f string) (string, string) { return "Alex", "x" })
	e.Apply("alex", []protocol.Event{ev(protocol.KindStop, t0)}, t0)
	other := ev(protocol.KindTool, t0.Add(20*time.Minute))
	other.Session = hashB
	e.Apply("alex", []protocol.Event{other}, t0.Add(20*time.Minute))

	if ch, _ := e.Sweep(t0.Add(29 * time.Minute)); ch {
		t.Fatal("nothing should change before 30 min")
	}
	ch, tk := e.Sweep(t0.Add(30 * time.Minute))
	if !ch || len(tk) != 1 || tk[0].Kind != "sleep" || !strings.Contains(tk[0].Text, "went to sleep") {
		t.Fatalf("sleep: changed=%v ticker=%+v", ch, tk)
	}
	for _, s := range e.Sessions() {
		want := protocol.StateWorking
		if s.ID == hashA[:12] {
			want = protocol.StateAsleep
			if !s.Since.Equal(t0.Add(30 * time.Minute)) {
				t.Fatalf("asleep since %v", s.Since)
			}
		}
		if s.State != want {
			t.Fatalf("session %s state %s want %s", s.ID, s.State, want)
		}
	}
	if _, tk := e.Sweep(t0.Add(40 * time.Minute)); len(tk) != 0 {
		t.Fatal("went-to-sleep ticker repeated")
	}
	// An event wakes it.
	e.Apply("alex", []protocol.Event{ev(protocol.KindPrompt, t0.Add(41*time.Minute))}, t0.Add(41*time.Minute))
	if s := e.Sessions()[0]; s.State != protocol.StateThinking {
		t.Fatalf("wake: %s", s.State)
	}
	e.Sweep(t0.Add(41*time.Minute + 8*time.Hour - time.Second))
	if e.Len() != 1 {
		t.Fatalf("only B should be removed by now, have %d", e.Len())
	}
	e.Sweep(t0.Add(41*time.Minute + 8*time.Hour))
	if e.Len() != 0 {
		t.Fatalf("removal after 8 h: have %d", e.Len())
	}
}

func TestNormaliseTimes(t *testing.T) {
	recv := t0
	// Clock 2 h behind: whole batch shifted, spacing kept.
	evs := []protocol.Event{{At: t0.Add(-2*time.Hour - time.Minute)}, {At: t0.Add(-2 * time.Hour)}}
	NormaliseTimes(evs, recv)
	if !evs[1].At.Equal(recv) || !evs[0].At.Equal(recv.Add(-time.Minute)) {
		t.Fatalf("behind: %v %v", evs[0].At, evs[1].At)
	}
	// Clock in the future.
	evs = []protocol.Event{{At: t0.Add(time.Hour)}}
	NormaliseTimes(evs, recv)
	if !evs[0].At.Equal(recv) {
		t.Fatalf("ahead: %v", evs[0].At)
	}
	// Within tolerance: untouched; an old queued event stays old.
	evs = []protocol.Event{{At: t0.Add(-3 * time.Hour)}, {At: t0.Add(-time.Minute)}}
	NormaliseTimes(evs, recv)
	if !evs[0].At.Equal(t0.Add(-3*time.Hour)) || !evs[1].At.Equal(t0.Add(-time.Minute)) {
		t.Fatalf("within tolerance changed: %v %v", evs[0].At, evs[1].At)
	}
}

// randHash returns a distinct 64-hex session hash for i.
func randHash(i int) string { return fmt.Sprintf("%064x", i+1) }

func TestEngineTombstonesBounded(t *testing.T) {
	e := NewEngine(nil)
	// The attack: a token sends batches of session_end events for sessions
	// that never existed, as fast as it is allowed to.
	n := 0
	for b := 0; b < 50; b++ {
		evs := make([]protocol.Event, protocol.MaxBatchEvents)
		for i := range evs {
			evs[i] = ev(protocol.KindSessionEnd, t0)
			evs[i].Session = randHash(n)
			n++
		}
		e.Apply("mallory", evs, t0)
	}
	if got := e.tombstones(); got != maxTombstonesPerPerson {
		t.Fatalf("one person's %d unknown ends left %d tombstones, want the cap %d", n, got, maxTombstonesPerPerson)
	}
	// Many people: the total stays under the global cap.
	for p := 0; p < 2*maxTombstones/maxTombstonesPerPerson; p++ {
		evs := make([]protocol.Event, maxTombstonesPerPerson)
		for i := range evs {
			evs[i] = ev(protocol.KindSessionEnd, t0)
			evs[i].Session = randHash(n)
			n++
		}
		e.Apply(fmt.Sprintf("p%d", p), evs, t0)
	}
	if got := e.tombstones(); got > maxTombstones {
		t.Fatalf("%d tombstones, want at most %d", got, maxTombstones)
	}
	// Deleting a person drops theirs.
	before := e.tombstones()
	e.RemovePerson("p0")
	if e.tombstones() >= before {
		t.Fatal("RemovePerson kept the person's tombstones")
	}
	// They expire tombstoneTTL after they were received.
	e.Sweep(t0.Add(tombstoneTTL - time.Second))
	if e.tombstones() == 0 {
		t.Fatal("tombstones dropped early")
	}
	e.Sweep(t0.Add(tombstoneTTL))
	if got := e.tombstones(); got != 0 {
		t.Fatalf("%d tombstones left after %v", got, tombstoneTTL)
	}
}

func TestEngineTombstoneTTLFromReceipt(t *testing.T) {
	e := NewEngine(nil)
	// A backlog flushed an hour late: the end is old, but the tombstone
	// still stops a racing older event received just after it.
	old := t0.Add(-time.Hour)
	e.Apply("alex", []protocol.Event{ev(protocol.KindTool, old)}, t0)
	e.Apply("alex", []protocol.Event{ev(protocol.KindSessionEnd, old.Add(time.Second))}, t0)
	e.Sweep(t0.Add(time.Second))
	e.Apply("alex", []protocol.Event{ev(protocol.KindTool, old.Add(500*time.Millisecond))}, t0.Add(2*time.Second))
	if e.Len() != 0 {
		t.Fatal("late event resurrected a session ended by a late backlog")
	}
	// An expired tombstone no longer blocks.
	e.Apply("alex", []protocol.Event{ev(protocol.KindTool, t0.Add(-time.Minute))}, t0.Add(tombstoneTTL))
	if e.Len() != 1 {
		t.Fatal("expired tombstone still blocked the session")
	}
}

func TestEngineRemoveToken(t *testing.T) {
	e := NewEngine(nil)
	a := ev(protocol.KindTool, t0)
	b := ev(protocol.KindTool, t0)
	b.Session = hashB
	e.ApplyFrom("alex", "t_laptop", []protocol.Event{a}, t0)
	e.ApplyFrom("alex", "t_desktop", []protocol.Event{b}, t0)
	if !e.RemoveToken("t_laptop") || e.Len() != 1 || e.Sessions()[0].ID != hashB[:12] {
		t.Fatalf("RemoveToken: %+v", e.Sessions())
	}
	if e.RemoveToken("t_laptop") || e.RemoveToken("") {
		t.Fatal("nothing left to remove")
	}
}

func TestEngineApprovalTickerBounded(t *testing.T) {
	e := NewEngine(nil)
	// The flood: every event a new session waiting for approval.
	n := 0
	lines := 0
	for b := 0; b < 3; b++ { // under maxPerPerson, so every session is new
		evs := make([]protocol.Event, 50)
		for i := range evs {
			evs[i] = ev(protocol.KindPermission, t0)
			evs[i].Session = randHash(n)
			n++
		}
		_, tk := e.Apply("mallory", evs, t0)
		lines += len(tk)
	}
	if lines != approvalsPerMinute {
		t.Fatalf("%d sessions asking for approval made %d ticker lines, want %d", n, lines, approvalsPerMinute)
	}
	// Another person is not held up by mallory.
	if _, tk := e.Apply("alex", []protocol.Event{ev(protocol.KindPermission, t0)}, t0); len(tk) != 1 {
		t.Fatalf("alex: %+v", tk)
	}
	// A minute on, a few more.
	_, tk := e.Apply("mallory", []protocol.Event{func() protocol.Event {
		x := ev(protocol.KindPermission, t0.Add(time.Minute))
		x.Session = randHash(n)
		return x
	}()}, t0.Add(time.Minute))
	if len(tk) != 1 {
		t.Fatalf("after a minute: %+v", tk)
	}
}

func TestEngineApprovalEndedInBatch(t *testing.T) {
	e := NewEngine(nil)
	_, tk := e.Apply("alex", []protocol.Event{
		ev(protocol.KindPermission, t0),
		ev(protocol.KindSessionEnd, t0.Add(time.Second)),
	}, t0.Add(time.Second))
	if len(tk) != 0 {
		t.Fatalf("approval line for a session that ended in the same batch: %+v", tk)
	}
}
