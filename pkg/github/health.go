package github

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Health for the TV's status chips and the settings page (server.Options:
// the server finds Health on its source with a type assertion).
//
// Messages are fixed phrases chosen from the kind of error: GitHub's own
// error text, URLs, repo names and anything credential-like never reach
// them.

const (
	// hookMissAfter: a change found by a poll counts as one no webhook
	// announced when no delivery came in this long before it.
	hookMissAfter = 15 * time.Minute
	// hookMissesDegraded unannounced changes in a row mark webhooks as not
	// arriving (one can be a delivery GitHub dropped).
	hookMissesDegraded = 2
	// minStaleAfter is the least time without a successful sync before the
	// sync counts as down (or stalled); see staleAfter.
	minStaleAfter = 15 * time.Minute
)

// Health component ids and names.
const (
	HealthGitHub   = "github"
	HealthWebhooks = "webhooks"
)

// The phrases Health uses, most telling first: when repos fail for
// different reasons, the first in this list that applies is shown.
const (
	PhraseRateLimited  = "GitHub rate limit reached"
	PhraseAuthRefused  = "GitHub sign-in refused"
	PhraseUnreachable  = "Can't reach GitHub"
	PhraseGitHubErrors = "GitHub is having problems"
	PhraseNoAccess     = "GitHub access denied"
	PhraseNotInstalled = "GitHub App not installed on a repo"
	PhraseNotFound     = "Repo not found on GitHub"
	PhraseFailing      = "GitHub sync failing"
	PhraseStalled      = "GitHub sync stalled"
	PhraseHooksMissing = "Webhooks not arriving"
)

var phraseOrder = []string{PhraseRateLimited, PhraseAuthRefused, PhraseUnreachable, PhraseGitHubErrors,
	PhraseNoAccess, PhraseNotInstalled, PhraseNotFound, PhraseFailing}

// ErrorPhrase maps a sync error to a short phrase that is safe to show on a
// wall screen.
func ErrorPhrase(err error) string {
	var rl *rateLimitError
	var ae *apiError
	var ne net.Error
	switch {
	case errors.As(err, &rl):
		return PhraseRateLimited
	case errors.Is(err, errNotInstalled):
		return PhraseNotInstalled
	case errors.As(err, &ae):
		switch {
		case ae.Status == http.StatusUnauthorized:
			return PhraseAuthRefused
		case ae.Status == http.StatusForbidden:
			return PhraseNoAccess
		case ae.Status == http.StatusNotFound:
			return PhraseNotFound
		case ae.Status >= 500:
			return PhraseGitHubErrors
		}
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne):
		return PhraseUnreachable
	}
	return PhraseFailing
}

// staleAfter is how long the source may go without a successful sync of
// any repo before it counts as down: twice the slowest resync interval,
// and at least minStaleAfter.
func (s *Source) staleAfter() time.Duration {
	return max(minStaleAfter, 2*s.cfg.ResyncEvery)
}

// Health reports the GitHub sync, and the webhooks when they are expected
// (a webhook secret is configured, or a delivery has come in), as
// protocol.HealthComponent values.
//
// The sync is degraded while any followed repo fails to sync (since the
// first failure), and down when every repo is failing and none has synced
// for staleAfter. With no failures but no successful sync for staleAfter
// (Run not running), it is degraded as stalled. Webhooks are degraded once
// polls have found two changes in a row that no webhook announced.
func (s *Source) Health() []protocol.HealthComponent {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	gh := protocol.HealthComponent{ID: HealthGitHub, Name: "GitHub sync", Status: protocol.HealthOK}
	stale := s.staleAfter()
	var failSince, lastOK time.Time
	failing := 0
	phrases := map[string]bool{}
	for id, st := range s.repos {
		if st.synced && st.git.Updated.After(lastOK) {
			lastOK = st.git.Updated
		}
		err := s.errs[id]
		if err == nil {
			continue
		}
		failing++
		phrases[ErrorPhrase(err)] = true
		if fs := st.failSince; !fs.IsZero() && (failSince.IsZero() || fs.Before(failSince)) {
			failSince = fs
		}
	}
	// "Never synced" counts from when the source started.
	ref := lastOK
	if ref.IsZero() {
		ref = s.started
	}
	switch {
	case failing > 0:
		gh.Status = protocol.HealthDegraded
		for _, p := range phraseOrder {
			if phrases[p] {
				gh.Message = p
				break
			}
		}
		if failSince.IsZero() {
			failSince = now
		}
		gh.Since = &failSince
		if failing == len(s.repos) && now.Sub(ref) >= stale {
			gh.Status = protocol.HealthDown
		}
	case len(s.repos) > 0 && now.Sub(ref) >= stale:
		gh.Status, gh.Message = protocol.HealthDegraded, PhraseStalled
		gh.Since = &ref
	}
	out := []protocol.HealthComponent{gh}
	if s.cfg.WebhookSecret != "" || !s.lastHook.IsZero() {
		wh := protocol.HealthComponent{ID: HealthWebhooks, Name: "GitHub webhooks", Status: protocol.HealthOK}
		if s.hookMiss >= hookMissesDegraded {
			since := s.lastHook
			if since.IsZero() {
				since = s.started
			}
			wh.Status, wh.Message, wh.Since = protocol.HealthDegraded, PhraseHooksMissing, &since
		}
		out = append(out, wh)
	}
	return out
}

// noteUnannouncedLocked records that a poll found a change; with s.mu held.
// It counts towards "webhooks not arriving" when webhooks are expected
// and none came in the hookMissAfter before.
func (s *Source) noteUnannouncedLocked() {
	if s.cfg.WebhookSecret == "" && s.lastHook.IsZero() {
		return
	}
	now := time.Now()
	if !s.lastHook.IsZero() && now.Sub(s.lastHook) < hookMissAfter {
		return
	}
	s.hookMiss++
}
