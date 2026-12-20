package server

import (
	"sort"
	"sync"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

const (
	AsleepAfter    = 30 * time.Minute
	RemoveAfter    = 8 * time.Hour
	ClockSkewLimit = 5 * time.Minute
	approvalRepeat = 5 * time.Minute
	// approvalsPerMinute bounds the "needs approval" ticker lines of one
	// person, whatever their agents send: a burst of that many, then one
	// every 60/approvalsPerMinute seconds.
	approvalsPerMinute = 4
	maxSessions        = 5000 // across everyone; protects memory from a misbehaving agent
	maxPerPerson       = 200

	// Tombstones of ended sessions stop a late flush (an event sent before
	// the end but delivered after it) from bringing the session back. Such
	// events arrive within seconds, so a tombstone is kept for tombstoneTTL
	// after the end is received, and there are at most as many as there
	// can be sessions: the oldest go first.
	tombstoneTTL           = 10 * time.Minute
	maxTombstones          = maxSessions
	maxTombstonesPerPerson = maxPerPerson
)

// Engine turns agent events into live sessions. It is in memory only and
// safe for concurrent use; it runs no goroutines of its own (Sweep is called
// by the server's ticker).
type Engine struct {
	mu       sync.Mutex
	sessions map[string]*liveSession    // key: person + "/" + session hash
	ended    map[string]tombstone       // key -> the end, so late events don't resurrect the session
	endedBy  map[string]map[string]bool // person -> keys in ended
	label    func(person, repo, folder string) (name, where string)

	approvals *limiter // "needs approval" ticker lines, per person
}

// tombstone records a session_end.
type tombstone struct {
	at      time.Time // the end event's time
	expires time.Time // receipt time + tombstoneTTL
	person  string
}

type liveSession struct {
	protocol.Session
	hash         string
	token        string    // id of the token that sent the newest event
	lastApproval time.Time // last "needs approval" ticker for this session
	hidden       bool      // the newest event asked to keep it off the TV (Event.Hidden)
}

// NewEngine. label resolves a person's display name and a place ("Frontend",
// or the folder name) for ticker text; it is called without the engine lock.
func NewEngine(label func(person, repo, folder string) (name, where string)) *Engine {
	if label == nil {
		label = func(p, r, f string) (string, string) {
			if r != "" {
				return p, r
			}
			return p, f
		}
	}
	return &Engine{sessions: map[string]*liveSession{}, ended: map[string]tombstone{}, endedBy: map[string]map[string]bool{}, label: label,
		approvals: newLimiter(approvalsPerMinute/60.0, approvalsPerMinute, time.Now)}
}

// NormaliseTimes corrects a batch for agent clock skew. The newest event in a
// batch is the hook that triggered the send, so it should be close to the
// receipt time. If it is more than ClockSkewLimit away, every event in the
// batch is shifted by the same amount: order and spacing are kept (a queued
// backlog stays old), but a machine with a wrong clock can't make its sessions
// look stale or from the future.
func NormaliseTimes(evs []protocol.Event, recv time.Time) {
	if len(evs) == 0 {
		return
	}
	newest := evs[0].At
	for _, e := range evs[1:] {
		if e.At.After(newest) {
			newest = e.At
		}
	}
	skew := recv.Sub(newest)
	if skew > ClockSkewLimit || skew < -ClockSkewLimit {
		for i := range evs {
			evs[i].At = evs[i].At.Add(skew)
		}
	}
}

// Apply applies a batch from one person. Times must already be normalised.
// Returns whether anything visible changed and any ticker events to record.
func (e *Engine) Apply(person string, evs []protocol.Event, now time.Time) (changed bool, ticker []protocol.TickerEvent) {
	return e.ApplyFrom(person, "", evs, now)
}

// ApplyFrom is Apply for events sent with the given token, which the session
// remembers so a per-token worker design can be applied.
func (e *Engine) ApplyFrom(person, token string, evs []protocol.Event, now time.Time) (changed bool, ticker []protocol.TickerEvent) {
	type pending struct {
		key, repo, folder string
		at                time.Time
	}
	var approvals []pending

	e.mu.Lock()
	for i := range evs {
		ev := &evs[i]
		c, needsApproval := e.applyOne(person, token, ev, now)
		changed = changed || c
		if needsApproval && !ev.Hidden {
			approvals = append(approvals, pending{person + "/" + ev.Session, ev.Repo, ev.Folder, ev.At})
		}
	}
	// A session that ended later in the batch needs no one's approval now.
	kept := approvals[:0]
	for _, a := range approvals {
		if e.sessions[a.key] != nil {
			kept = append(kept, a)
		}
	}
	approvals = kept
	e.mu.Unlock()

	for _, a := range approvals {
		if !e.approvals.allowAt(person, now) {
			break // this person's lines for now are used up; the TV still shows the waiting worker
		}
		name, where := e.label(person, a.repo, a.folder)
		text := name + "'s session needs approval in " + where
		if where == "" {
			// Work outside the board's repos, sent without a folder.
			text = name + "'s session needs approval elsewhere"
		}
		ticker = append(ticker, protocol.TickerEvent{
			At: a.at, Kind: "warn", Repo: a.repo, Person: person, Text: text,
		})
	}
	return changed, ticker
}

func stateFor(k protocol.Kind) (protocol.SessionState, bool) {
	switch k {
	case protocol.KindSessionStart, protocol.KindStop:
		return protocol.StateYourTurn, true
	case protocol.KindPrompt:
		return protocol.StateThinking, true
	case protocol.KindTool:
		return protocol.StateWorking, true
	case protocol.KindPermission:
		return protocol.StateWaiting, true
	}
	return "", false
}

// applyOne must be called with e.mu held.
func (e *Engine) applyOne(person, token string, ev *protocol.Event, now time.Time) (changed, approval bool) {
	key := person + "/" + ev.Session
	at := ev.At
	if end, ok := e.ended[key]; ok {
		switch {
		case !now.Before(end.expires):
			e.dropTombstone(key) // expired; Sweep had not got to it yet
		case !at.After(end.at):
			return false, false // late flush of an ended session
		default:
			e.dropTombstone(key) // genuinely new activity under the same id (resume)
		}
	}
	s := e.sessions[key]

	if ev.Kind == protocol.KindSessionEnd {
		if s == nil {
			e.addTombstone(key, person, at, now)
			return false, false
		}
		if at.Before(s.LastEvent) {
			return false, false // stale end; newer events say it is alive
		}
		delete(e.sessions, key)
		e.addTombstone(key, person, at, now)
		return true, false
	}

	delta := 0
	switch ev.Kind {
	case protocol.KindSubagentStart:
		delta = 1
	case protocol.KindSubagentStop:
		delta = -1
	}

	if s == nil {
		if now.Sub(at) >= RemoveAfter {
			return false, false // would be removed straight away
		}
		if len(e.sessions) >= maxSessions || e.countFor(person) >= maxPerPerson {
			return false, false
		}
		st, ok := stateFor(ev.Kind)
		if !ok {
			st = protocol.StateWorking // first sight is a subagent event: a turn is running
		}
		s = &liveSession{hash: ev.Session, token: token, hidden: ev.Hidden, Session: protocol.Session{
			ID: ev.Session[:12], Person: person,
			Repo: ev.Repo, Folder: ev.Folder, Branch: ev.Branch,
			State: st, Since: at, LastEvent: at,
			Agent: ev.Agent, OS: ev.OS, Remote: ev.Remote, Subagents: max(delta, 0),
			Name: ev.Name, Unpushed: ev.Unpushed,
		}}
		e.sessions[key] = s
		if st == protocol.StateWaiting {
			s.lastApproval = at
			approval = true
		}
		return true, approval
	}

	// Sub-agent counts are deltas, so they apply whatever the order.
	if delta != 0 {
		n := max(s.Subagents+delta, 0)
		if n != s.Subagents {
			s.Subagents = n
			changed = true
		}
	}

	if at.Before(s.LastEvent) {
		// Older than what we have: never move the session backwards. A name
		// still fills a gap.
		if s.Name == "" && ev.Name != "" {
			s.Name = ev.Name
			changed = true
		}
		return changed, false
	}

	// The newest non-empty name wins; an event without one keeps it.
	if ev.Name != "" && ev.Name != s.Name {
		s.Name = ev.Name
		changed = true
	}

	// Newest event: it decides repo, folder, branch and state.
	if s.Repo != ev.Repo || s.Folder != ev.Folder || s.Branch != ev.Branch || s.OS != ev.OS || s.Remote != ev.Remote || s.Agent != ev.Agent || s.Unpushed != ev.Unpushed {
		s.Repo, s.Folder, s.Branch, s.OS, s.Remote, s.Agent, s.Unpushed = ev.Repo, ev.Folder, ev.Branch, ev.OS, ev.Remote, ev.Agent, ev.Unpushed
		changed = true
	}
	if s.hidden != ev.Hidden {
		s.hidden = ev.Hidden
		changed = true
	}
	if token != "" && s.token != token {
		s.token = token
		changed = true
	}
	st, ok := stateFor(ev.Kind)
	if !ok && s.State == protocol.StateAsleep {
		st, ok = protocol.StateWorking, true // sub-agent activity wakes it
	}
	if ok && st != s.State {
		if st == protocol.StateWaiting && (s.lastApproval.IsZero() || at.Sub(s.lastApproval) >= approvalRepeat) {
			s.lastApproval = at
			approval = true
		}
		s.State = st
		s.Since = at
		changed = true
	}
	if !at.Equal(s.LastEvent) {
		s.LastEvent = at
		changed = true
	}
	return changed, approval
}

// addTombstone records the end of a session, dropping the oldest tombstone
// of the person, or of everyone, when there are already as many as
// allowed. Must be called with e.mu held.
func (e *Engine) addTombstone(key, person string, at, now time.Time) {
	if old, ok := e.ended[key]; ok {
		if at.After(old.at) {
			old.at = at
		}
		old.expires = now.Add(tombstoneTTL)
		e.ended[key] = old
		return
	}
	if mine := e.endedBy[person]; len(mine) >= maxTombstonesPerPerson {
		var k0 string
		for k := range mine {
			if k0 == "" || e.ended[k].expires.Before(e.ended[k0].expires) {
				k0 = k
			}
		}
		e.dropTombstone(k0)
	}
	if len(e.ended) >= maxTombstones {
		var k0 string
		for k, t := range e.ended {
			if k0 == "" || t.expires.Before(e.ended[k0].expires) {
				k0 = k
			}
		}
		e.dropTombstone(k0)
	}
	if e.endedBy[person] == nil {
		e.endedBy[person] = map[string]bool{}
	}
	e.endedBy[person][key] = true
	e.ended[key] = tombstone{at: at, expires: now.Add(tombstoneTTL), person: person}
}

// dropTombstone must be called with e.mu held.
func (e *Engine) dropTombstone(key string) {
	t, ok := e.ended[key]
	if !ok {
		return
	}
	delete(e.ended, key)
	if m := e.endedBy[t.person]; m != nil {
		delete(m, key)
		if len(m) == 0 {
			delete(e.endedBy, t.person)
		}
	}
}

func (e *Engine) countFor(person string) int {
	n := 0
	for _, s := range e.sessions {
		if s.Person == person {
			n++
		}
	}
	return n
}

// Sweep marks sessions asleep after AsleepAfter without events and removes
// them after RemoveAfter. Returns whether anything changed and the ticker
// lines for sessions that just fell asleep.
func (e *Engine) Sweep(now time.Time) (changed bool, ticker []protocol.TickerEvent) {
	var slept []protocol.Session
	e.mu.Lock()
	for k, s := range e.sessions {
		idle := now.Sub(s.LastEvent)
		switch {
		case idle >= RemoveAfter:
			delete(e.sessions, k)
			changed = true
		case idle >= AsleepAfter && s.State != protocol.StateAsleep:
			s.State = protocol.StateAsleep
			s.Since = s.LastEvent.Add(AsleepAfter)
			changed = true
			if !s.hidden {
				slept = append(slept, s.Session)
			}
		}
	}
	for k, t := range e.ended {
		if !now.Before(t.expires) {
			e.dropTombstone(k)
		}
	}
	e.mu.Unlock()
	e.approvals.pruneAt(now)

	for _, s := range slept {
		name, _ := e.label(s.Person, s.Repo, s.Folder)
		ticker = append(ticker, protocol.TickerEvent{
			At: s.Since, Kind: "sleep", Repo: s.Repo, Person: s.Person, Text: name + "'s session went to sleep",
		})
	}
	return changed, ticker
}

// RemovePerson drops every session of a person, and the tombstones of
// their ended sessions (used when they are deleted).
func (e *Engine) RemovePerson(person string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	changed := false
	for k, s := range e.sessions {
		if s.Person == person {
			delete(e.sessions, k)
			changed = true
		}
	}
	for k := range e.endedBy[person] {
		delete(e.ended, k)
	}
	delete(e.endedBy, person)
	return changed
}

// RemoveToken drops every session last reported with a token (used when it
// is revoked): a revoked machine's workers leave the TV at once rather than
// after RemoveAfter.
func (e *Engine) RemoveToken(token string) bool {
	if token == "" {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	changed := false
	for k, s := range e.sessions {
		if s.token == token {
			delete(e.sessions, k)
			changed = true
		}
	}
	return changed
}

// StripFields clears the optional fields off reports from every live
// session, as protocol.Event.StripFields does for events: used when a team
// policy is saved, so what it turns off leaves the TV at once rather than
// with each session's next event.
func (e *Engine) StripFields(off func(field string) bool) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	changed := false
	for _, s := range e.sessions {
		before := s.Session
		if off(protocol.FieldRemote) {
			s.Remote = false
		}
		if off(protocol.FieldOS) {
			s.OS = ""
		}
		if off(protocol.FieldBranch) {
			s.Branch, s.Unpushed = "", 0
		}
		if off(protocol.FieldUnpushed) {
			s.Unpushed = 0
		}
		if off(protocol.FieldFolder) && s.Repo == "" {
			s.Folder, s.Branch, s.Unpushed = "", "", 0
		}
		if off(protocol.FieldWorker) {
			s.Name = ""
		}
		if off(protocol.FieldDetail) {
			s.Subagents = 0
			if s.State == protocol.StateThinking {
				s.State = protocol.StateWorking
			}
		}
		if s.Session != before {
			changed = true
		}
	}
	return changed
}

// tombstones is how many ended sessions the engine remembers (for tests).
func (e *Engine) tombstones() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.ended)
}

// Sessions returns a copy of all live sessions, sorted by person, then
// first-seen order is not tracked, so by session id.
// LiveSession is a session with the token that last reported it.
type LiveSession struct {
	protocol.Session
	Token  string
	Hidden bool // the agent asked to keep it off the TV
}

// Live returns every session with its token.
func (e *Engine) Live() []LiveSession {
	e.mu.Lock()
	out := make([]LiveSession, 0, len(e.sessions))
	for _, s := range e.sessions {
		out = append(out, LiveSession{s.Session, s.token, s.hidden})
	}
	e.mu.Unlock()
	return out
}

func (e *Engine) Sessions() []protocol.Session {
	e.mu.Lock()
	out := make([]protocol.Session, 0, len(e.sessions))
	for _, s := range e.sessions {
		out = append(out, s.Session)
	}
	e.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Person != out[j].Person {
			return out[i].Person < out[j].Person
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (e *Engine) Len() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.sessions)
}
