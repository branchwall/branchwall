package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Service status in the State (protocol.Health, protocol.Notice): how the
// GitHub sync is doing, and notices from whoever runs the server. A
// background loop (statusLoop) pushes a new state when either changes,
// including when a notice starts or expires.

// healthReporter is implemented by sources that can describe their health
// (pkg/github's *Source does).
type healthReporter interface {
	Health() []protocol.HealthComponent
}

// NoticeStore is an optional Store extension: a store that has it keeps the
// notices an admin sets on the settings page (POST /admin/api/notices).
// Without it those routes answer 404; notices set with Server.SetNotices
// work either way. The server reads the list on Reload and after its own
// writes, so it keeps no copy outside the snapshot.
type NoticeStore interface {
	// Notices returns the saved notices, expired ones included, in any
	// order. Never nil.
	Notices(ctx context.Context) ([]protocol.Notice, error)
	// SetNotices replaces the whole list.
	SetNotices(ctx context.Context, ns []protocol.Notice) error
}

// maxAdminNotices and maxEmbedNotices limit the notices of each kind.
const (
	maxAdminNotices = 20
	maxEmbedNotices = 50
)

// SetNotices replaces the notices the embedder (the hosted service) shows
// on this workspace's TVs, alongside any an admin set on the settings
// page. Each must pass protocol.Notice.Validate after
// protocol.NormalizeNotice, except that a zero Start means now; ids must be
// unique within the list. On error nothing changes. Open TV streams get
// the new state at once (within the push debounce); a notice that starts
// later or expires is shown or dropped when its time comes (within a few
// seconds), without another call. SetNotices(nil) clears them.
func (s *Server) SetNotices(ns []protocol.Notice) error {
	if len(ns) > maxEmbedNotices {
		return fmt.Errorf("at most %d notices", maxEmbedNotices)
	}
	now := s.now().UTC()
	out := make([]protocol.Notice, 0, len(ns))
	seen := map[string]bool{}
	for _, n := range ns {
		if n.Start.IsZero() {
			n.Start = now
		}
		n = protocol.NormalizeNotice(n)
		if err := n.Validate(); err != nil {
			return fmt.Errorf("notice %q: %w", n.ID, err)
		}
		if seen[n.ID] {
			return fmt.Errorf("notice %q: duplicate id", n.ID)
		}
		seen[n.ID] = true
		out = append(out, n)
	}
	s.statusMu.Lock()
	s.embedNotices = out
	s.statusMu.Unlock()
	s.changed()
	return nil
}

// Notices returns the notices set with SetNotices, expired ones included.
func (s *Server) Notices() []protocol.Notice {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	return slices.Clone(s.embedNotices)
}

// activeNotices is every notice showing at now, most severe first, then
// the newest first.
func (s *Server) activeNotices(now time.Time) []protocol.Notice {
	s.statusMu.Lock()
	all := slices.Clone(s.embedNotices)
	s.statusMu.Unlock()
	all = append(all, s.snap.Load().notices...)
	out := all[:0]
	for _, n := range all {
		if n.Active(now) {
			out = append(out, n)
		}
	}
	slices.SortStableFunc(out, func(a, b protocol.Notice) int {
		if d := protocol.NoticeRank(b.Severity) - protocol.NoticeRank(a.Severity); d != 0 {
			return d
		}
		return b.Start.Compare(a.Start)
	})
	if len(out) == 0 {
		return nil
	}
	return out
}

// health is the State's health section, nil when there is no source (or
// in state-file mode).
func (s *Server) health(now time.Time) *protocol.Health {
	if s.source == nil || s.stateFile != nil {
		return nil
	}
	var cs []protocol.HealthComponent
	switch hr, ok := s.source.(healthReporter); {
	case s.srcHeal != nil:
		cs = s.srcHeal()
	case ok:
		cs = hr.Health()
	default:
		cs = []protocol.HealthComponent{s.healthFromStatus(now)}
	}
	sn := s.snap.Load()
	pv := sn.privacy
	hiddenNick := func(text string) bool { // a hidden repo's nickname, as a word
		if text == "" || len(pv.hiddenRepos) == 0 {
			return false
		}
		lower := strings.ToLower(text)
		for id := range pv.hiddenRepos {
			if nick := strings.ToLower(sn.repoSet[id].Nick); nick != "" && containsWord(lower, nick) {
				return true
			}
		}
		return false
	}
	h := &protocol.Health{Status: protocol.HealthOK, Components: make([]protocol.HealthComponent, 0, len(cs))}
	for _, c := range cs {
		c = safeComponent(c)
		// pkg/github's messages are fixed phrases, but an embedder's
		// SourceHealth may write anything: a message that names a hidden
		// repo or branch is replaced with a neutral one.
		if pv.mentionsHidden(c.Message) || pv.mentionsHidden(c.Name) || hiddenNick(c.Message) || hiddenNick(c.Name) {
			c.Name, c.Message = neutralHealthName, neutralHealthMessage(c.Status)
		}
		if protocol.HealthRank(c.Status) > protocol.HealthRank(h.Status) {
			h.Status = c.Status
		}
		h.Components = append(h.Components, c)
	}
	return h
}

// neutralHealthName names a component whose own name mentioned something
// the privacy settings hide.
const neutralHealthName = "GitHub sync"

// neutralHealthMessage stands in for a message that mentioned something
// the privacy settings hide.
func neutralHealthMessage(status string) string {
	if status == protocol.HealthOK {
		return ""
	}
	return "GitHub sync failing"
}

// containsWord reports whether word occurs in text not inside a longer
// run of letters and digits.
func containsWord(text, word string) bool {
	isWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for i := 0; ; {
		j := strings.Index(text[i:], word)
		if j < 0 {
			return false
		}
		j += i
		before, _ := utf8.DecodeLastRuneInString(text[:j])
		after, _ := utf8.DecodeRuneInString(text[j+len(word):])
		if (j == 0 || !isWord(before)) && (j+len(word) == len(text) || !isWord(after)) {
			return true
		}
		i = j + 1
	}
}

// healthFromStatus maps Options.SourceStatus ("ok" or "error: …") for a
// source without Health. The error text is not shown, only that the sync
// fails, since when the server first saw it fail.
func (s *Server) healthFromStatus(now time.Time) protocol.HealthComponent {
	c := protocol.HealthComponent{ID: "github", Name: "GitHub sync", Status: protocol.HealthOK}
	st := "ok"
	if s.srcStat != nil {
		st = s.srcStat()
	}
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	if st == "ok" || st == "" {
		s.srcFailSince = time.Time{}
		return c
	}
	if s.srcFailSince.IsZero() {
		s.srcFailSince = now
	}
	since := s.srcFailSince
	c.Status, c.Message, c.Since = protocol.HealthDegraded, "GitHub sync failing", &since
	return c
}

// safeComponent keeps a component's fields to what the TV may show: a
// known status, and id, name and message cut to length on one line.
func safeComponent(c protocol.HealthComponent) protocol.HealthComponent {
	switch c.Status {
	case protocol.HealthOK, protocol.HealthDegraded, protocol.HealthDown:
	default:
		c.Status = protocol.HealthDegraded
	}
	c.ID = oneLine(c.ID, 32)
	c.Name = oneLine(c.Name, 40)
	c.Message = oneLine(c.Message, protocol.MaxHealthMessage)
	if c.Since != nil {
		t := c.Since.UTC()
		c.Since = &t
	}
	return c
}

// oneLine replaces control characters with spaces, trims, and cuts s to at
// most n characters.
func oneLine(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n])
	}
	return s
}

// statusKey is what the TV's status display depends on besides the rest of
// the state: when it changes, statusLoop pushes a new state.
func (s *Server) statusKey(now time.Time) string {
	b, _ := json.Marshal(struct {
		H *protocol.Health
		N []protocol.Notice
	}{s.health(now), s.activeNotices(now)})
	return string(b)
}

// statusLoop checks the health and the notices' start and expiry times
// every statusEvery and pushes a new state when they changed.
func (s *Server) statusLoop(ctx context.Context) {
	t := time.NewTicker(s.statusEvery)
	defer t.Stop()
	last := s.statusKey(s.now())
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if k := s.statusKey(s.now()); k != last {
				last = k
				s.changed()
			}
		}
	}
}

// ------------------------------------------------------------------ admin API

// adminNotice is a notice as GET /admin/api/notices lists it: Editable
// says whether an admin set it here (and can remove it) or it came from the
// embedder (the hosted service).
type adminNotice struct {
	protocol.Notice
	Editable bool `json:"editable"`
	Active   bool `json:"active"`
}

func (s *Server) noticeStore() NoticeStore {
	ns, _ := StoreAs[NoticeStore](s.store)
	return ns
}

// getNotices serves GET /admin/api/notices: every notice, the embedder's
// and the admins', expired ones included, and whether this server's store
// keeps admin notices.
func (s *Server) getNotices(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	list := []adminNotice{}
	for _, n := range s.Notices() {
		list = append(list, adminNotice{n, false, n.Active(now)})
	}
	if ns := s.noticeStore(); ns != nil {
		saved, err := ns.Notices(s.storeCtx(r))
		if err != nil {
			s.storeError(w, "read notices", err)
			return
		}
		for _, n := range saved {
			list = append(list, adminNotice{n, true, n.Active(now)})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"notices": list, "can_edit": s.noticeStore() != nil})
}

// postNotice serves POST /admin/api/notices: a new admin notice, with an
// id the server picks. 201 with the notice.
func (s *Server) postNotice(w http.ResponseWriter, r *http.Request) {
	ns := s.noticeStore()
	if ns == nil {
		httpError(w, http.StatusNotFound, "this server's data store does not keep notices")
		return
	}
	var body struct {
		Severity string     `json:"severity"`
		Text     string     `json:"text"`
		Link     string     `json:"link"`
		Start    *time.Time `json:"start"`
		Expires  *time.Time `json:"expires"`
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	now := s.now().UTC()
	n := protocol.Notice{ID: "admin-" + RandomString(6), Severity: body.Severity, Text: body.Text, Link: body.Link, Start: now, Expires: body.Expires}
	if body.Start != nil {
		n.Start = *body.Start
	}
	n = protocol.NormalizeNotice(n)
	if err := n.Validate(); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if n.Expires != nil && !n.Expires.After(now) {
		httpError(w, http.StatusBadRequest, "notice expires must be in the future")
		return
	}
	s.noticeMu.Lock()
	defer s.noticeMu.Unlock()
	ctx := s.storeCtx(r)
	saved, err := ns.Notices(ctx)
	if err != nil {
		s.storeError(w, "read notices", err)
		return
	}
	keep := saved[:0:0]
	for _, x := range saved { // drop the expired ones while here
		if x.Expires == nil || x.Expires.After(now) {
			keep = append(keep, x)
		}
	}
	if len(keep) >= maxAdminNotices {
		httpError(w, http.StatusBadRequest, fmt.Sprintf("at most %d notices; remove one first", maxAdminNotices))
		return
	}
	if err := ns.SetNotices(ctx, append(keep, n)); err != nil {
		s.storeError(w, "save notice", err)
		return
	}
	s.log.Info("notice set", "id", n.ID, "severity", n.Severity)
	s.settingsChanged()
	writeJSON(w, http.StatusCreated, n)
}

// deleteNotice serves DELETE /admin/api/notices/{id}: 204, or 404.
func (s *Server) deleteNotice(w http.ResponseWriter, r *http.Request) {
	ns := s.noticeStore()
	if ns == nil {
		httpError(w, http.StatusNotFound, "this server's data store does not keep notices")
		return
	}
	id := r.PathValue("id")
	s.noticeMu.Lock()
	defer s.noticeMu.Unlock()
	ctx := s.storeCtx(r)
	saved, err := ns.Notices(ctx)
	if err != nil {
		s.storeError(w, "read notices", err)
		return
	}
	keep := slices.DeleteFunc(slices.Clone(saved), func(n protocol.Notice) bool { return n.ID == id })
	if len(keep) == len(saved) {
		httpError(w, http.StatusNotFound, "no such notice")
		return
	}
	if err := ns.SetNotices(ctx, keep); err != nil {
		s.storeError(w, "delete notice", err)
		return
	}
	s.log.Info("notice removed", "id", id)
	s.settingsChanged()
	w.WriteHeader(http.StatusNoContent)
}

// loadNotices reads the admin notices for the snapshot.
func (s *Server) loadNotices(ctx context.Context) ([]protocol.Notice, error) {
	ns, ok := StoreAs[NoticeStore](s.store)
	if !ok {
		return nil, nil
	}
	list, err := ns.Notices(ctx)
	if err != nil {
		return nil, fmt.Errorf("read notices: %w", err)
	}
	return list, nil
}
