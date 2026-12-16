package server

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Retention: how long the server keeps per-person and per-event history
// (ticker lines, agents' last-seen times, tokens' last use and reported
// agent build). 0 keeps it until something else removes it, as before:
// the ticker's own cap of the newest 200 lines, or an admin deleting a
// person or token. docs/privacy.md "How long it is kept".

// RetentionStore is an optional Store extension that deletes history older
// than a cutoff. Without it a retention limit still applies to what the
// server holds in memory (the ticker the TVs see), but nothing is deleted
// from the store, and the settings page says so.
type RetentionStore interface {
	// PruneBefore removes at most limit records dated before cutoff and
	// reports how many it removed. A record is a ticker event (by its At),
	// a person's agent last-seen time (by that time), or a token's last
	// use: the token stays, but its last-use time and its last reported
	// agent version, platform and build are cleared. People, tokens,
	// repos and settings are configuration and are never removed.
	//
	// The server calls it again while it returns limit, pausing between
	// calls, so each call should be one short write (one statement or one
	// small transaction) rather than a long lock.
	PruneBefore(ctx context.Context, cutoff time.Time, limit int) (int, error)
}

// MinRetention is the shortest retention limit: below it the ticker would
// empty between two looks at the TV.
const MinRetention = time.Hour

// ParseRetention reads a retention limit: a number of days ("30d"), weeks
// ("2w") or a Go duration ("36h"); "", "0", "off" and "forever" mean no
// limit (0). Anything else must be at least MinRetention.
func ParseRetention(s string) (time.Duration, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "", "0", "off", "none", "forever", "unlimited":
		return 0, nil
	}
	bad := fmt.Errorf("bad value %q: want e.g. 30d, 2w or 36h (at least 1h), or 0 for no limit", s)
	var d time.Duration
	if unit := s[len(s)-1]; unit == 'd' || unit == 'w' {
		n, err := strconv.ParseInt(s[:len(s)-1], 10, 64)
		day := int64(24 * time.Hour)
		if unit == 'w' {
			day *= 7
		}
		// At most about 100 years, so the duration cannot overflow.
		if err != nil || n < 0 || n > 36600*int64(24*time.Hour)/day {
			return 0, bad
		}
		d = time.Duration(n * day)
	} else {
		var err error
		if d, err = time.ParseDuration(s); err != nil || d < 0 {
			return 0, bad
		}
	}
	if d == 0 {
		return 0, nil
	}
	if d < MinRetention {
		return 0, bad
	}
	return d, nil
}

// FormatRetention writes d the way ParseRetention reads it: "30d" for
// whole days, else a Go duration; "0" for no limit.
func FormatRetention(d time.Duration) string {
	switch {
	case d <= 0:
		return "0"
	case d%(24*time.Hour) == 0:
		return strconv.FormatInt(int64(d/(24*time.Hour)), 10) + "d"
	}
	return d.String()
}

// SetRetention changes how long this Server keeps history (see Retention in
// Config): 0 for no limit, else at least MinRetention (shorter values are
// raised to it). It can be called at any time, for example when a hosted
// workspace changes plan; a shorter limit is applied within a few seconds
// if the Server is started, and at Start otherwise.
func (s *Server) SetRetention(d time.Duration) {
	if d < 0 {
		d = 0
	}
	if d > 0 && d < MinRetention {
		d = MinRetention
	}
	if time.Duration(s.retention.Swap(int64(d))) == d {
		return
	}
	select {
	case s.pruneKick <- struct{}{}:
	default:
	}
}

// Retention returns the retention limit in force; 0 means none.
func (s *Server) Retention() time.Duration { return time.Duration(s.retention.Load()) }

// retentionCutoff is the time before which history goes, or zero with no
// limit.
func (s *Server) retentionCutoff(now time.Time) time.Time {
	d := s.Retention()
	if d <= 0 {
		return time.Time{}
	}
	return now.Add(-d)
}

// retentionLoop prunes at start, every pruneEvery, and soon after
// SetRetention.
func (s *Server) retentionLoop(ctx context.Context) {
	s.prune(ctx)
	t := time.NewTicker(s.pruneEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.pruneKick:
		}
		s.prune(ctx)
	}
}

// prune drops history older than the retention limit: first the ticker in
// memory (so TVs stop showing it at once), then the store's, in batches of
// pruneBatch with a pause between them so agents' writes get in.
func (s *Server) prune(ctx context.Context) {
	cutoff := s.retentionCutoff(s.now())
	if cutoff.IsZero() {
		return
	}
	if s.pruneTicker(cutoff) {
		s.changed()
	}
	rs, ok := StoreAs[RetentionStore](s.store)
	if !ok {
		return
	}
	total := 0
	for {
		n, err := rs.PruneBefore(s.ctx(), cutoff, s.pruneBatch)
		total += n
		if err != nil {
			s.log.Error("prune old history", "err", err)
			break
		}
		if n < s.pruneBatch {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.prunePause):
		}
	}
	if total > 0 {
		s.log.Info("pruned old history", "records", total, "retention", FormatRetention(s.Retention()))
	}
}

// pruneTicker drops in-memory ticker events dated before cutoff. Reports
// whether any went.
func (s *Server) pruneTicker(cutoff time.Time) bool {
	s.tickerMu.Lock()
	defer s.tickerMu.Unlock()
	kept := s.ticker[:0]
	for _, ev := range s.ticker {
		if !ev.At.Before(cutoff) {
			kept = append(kept, ev)
		}
	}
	if len(kept) == len(s.ticker) {
		return false
	}
	clear(s.ticker[len(kept):])
	s.ticker = kept
	return true
}

// keepTicker leaves out events already older than the retention limit, so
// an old event from GitHub is never stored.
func (s *Server) keepTicker(evs []protocol.TickerEvent) []protocol.TickerEvent {
	if s.Retention() <= 0 {
		return evs
	}
	cutoff := s.retentionCutoff(s.now())
	kept := evs[:0:0]
	for _, ev := range evs {
		if !ev.At.Before(cutoff) {
			kept = append(kept, ev)
		}
	}
	return kept
}

// retentionInfo is the "retention" object of GET /admin/api/status.
type retentionInfo struct {
	// Seconds is the limit in force; 0 = no limit.
	Seconds int64 `json:"seconds"`
	// Store is whether the data store deletes old history (it has a
	// RetentionStore). False means only the server's memory is pruned.
	Store bool `json:"store"`
}

func (s *Server) retentionInfo() retentionInfo {
	_, ok := StoreAs[RetentionStore](s.store)
	return retentionInfo{Seconds: int64(s.Retention() / time.Second), Store: ok}
}
