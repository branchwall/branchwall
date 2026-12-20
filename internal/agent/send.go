package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/buildinfo"
	"github.com/branchwall/branchwall/pkg/protocol"
)

func userHome() (string, error) { return os.UserHomeDir() }
func getenv(k string) string    { return os.Getenv(k) }

const (
	sendTimeout     = 2 * time.Second
	repoRefreshAge  = time.Hour
	repoTimeout     = 2 * time.Second
	flushLockWait   = 3 * time.Second
	userAgentPrefix = "branchwall-agent/"
)

// Version is buildinfo.Version, which the Makefile and the release workflow
// set with -ldflags -X (see pkg/buildinfo). A variable, so tests can change it.
var Version = buildinfo.Version

var httpClient = &http.Client{
	// No redirects: a redirect would resend the bearer token somewhere else.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func apiURL(server, path string) string { return strings.TrimRight(server, "/") + path }

func newRequest(ctx context.Context, method, url, token string, body []byte) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, r)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("User-Agent", userAgentPrefix+Version)
	// Old servers ignore it; new ones record it per token (settings page).
	// With os turned off, the version alone (servers record no platform).
	if headerPlatformHidden() {
		req.Header.Set(protocol.AgentHeader, Version)
	} else {
		req.Header.Set(protocol.AgentHeader, protocol.FormatAgentHeader(Version, runtime.GOOS, runtime.GOARCH))
	}
	req.Header.Set(protocol.AgentBuildHeader, protocol.FormatAgentBuildHeader(buildinfo.Source, buildinfo.CommitHash()))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

// getJSON GETs path and decodes the reply into v. It returns the HTTP status
// (0 when there was no reply).
func getJSON(ctx context.Context, server, token, path string, v any) (int, error) {
	req, err := newRequest(ctx, http.MethodGet, apiURL(server, path), token, nil)
	if err != nil {
		return 0, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return resp.StatusCode, json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(v)
}

// postJSON POSTs v as JSON without a token and decodes a 200 reply into
// out. It returns the HTTP status (0 when there was no reply).
func postJSON(ctx context.Context, server, path string, v, out any) (int, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return 0, err
	}
	req, err := newRequest(ctx, http.MethodPost, apiURL(server, path), "", body)
	if err != nil {
		return 0, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return resp.StatusCode, json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(out)
}

// chunk splits events into batches within the protocol's count and size
// limits, oldest first.
func chunk(qs []queued) [][]queued {
	var out [][]queued
	var cur []queued
	size := 32 // envelope
	for _, q := range qs {
		b, _ := json.Marshal(q.E)
		if len(cur) > 0 && (len(cur) == protocol.MaxBatchEvents || size+len(b)+1 > protocol.MaxBatchBytes) {
			out = append(out, cur)
			cur, size = nil, 32
		}
		cur = append(cur, q)
		size += len(b) + 1
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

type postResult int

const (
	postOK postResult = iota
	postOffline
	postBadData // 400/413: never resend
	postUnauthorized
)

func postBatch(ctx context.Context, dir string, cfg *Config, qs []queued) (res postResult, msg string) {
	b := protocol.EventBatch{V: protocol.Version, Events: make([]protocol.Event, len(qs))}
	for i, q := range qs {
		b.Events[i] = q.E
	}
	if err := b.Validate(); err != nil {
		return postBadData, "invalid batch"
	}
	body, err := json.Marshal(b)
	if err != nil {
		return postBadData, "encode failed"
	}
	// Transparency: the exact bytes, in the local sent log and, with
	// BRANCHWALL_AGENT_ECHO, on stderr or in a file.
	echoBatch(body)
	defer func() { recordSent(dir, cfg.Server, body, len(qs), res, msg) }()
	req, err := newRequest(ctx, http.MethodPost, apiURL(cfg.Server, "/api/v1/events"), cfg.Token, body)
	if err != nil {
		return postOffline, "bad server URL"
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return postOffline, "timeout"
		}
		return postOffline, "unreachable"
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return postOK, ""
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return postUnauthorized, fmt.Sprintf("HTTP %d", resp.StatusCode)
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusRequestEntityTooLarge:
		return postBadData, fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	return postOffline, fmt.Sprintf("HTTP %d", resp.StatusCode)
}

// Flush sends the queue to the server. Only one sender runs at a time
// (flush.lock); a sender that cannot get the lock leaves the work to the one
// that holds it, which re-reads the queue before it finishes. The whole run
// is bounded: at most sendTimeout for the events plus repoTimeout for a repo
// list refresh.
func Flush(dir string) { flush(dir, flushLockWait, true, sendTimeout) }

// flushInline is the fallback when no detached sender could be started: it
// does not wait for another sender and skips the repo refresh, so the hook's
// whole run stays under ~2.2 s.
func flushInline(dir string, budget time.Duration) {
	budget = min(budget, sendTimeout)
	if budget > 100*time.Millisecond {
		flush(dir, 50*time.Millisecond, false, budget-50*time.Millisecond)
	}
}

func flush(dir string, lockWait time.Duration, refresh bool, sendBudget time.Duration) {
	unlock, err := acquireLock(filepath.Join(dir, flushLock), lockWait)
	if err != nil {
		debugf("flush: %v", err)
		return
	}
	defer unlock()

	cfg, err := LoadConfig(dir)
	if err != nil || cfg == nil || LoadState(dir).TokenRejected {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), sendBudget)
	sendQueue(ctx, dir, cfg)
	cancel()

	if refresh && time.Since(cfg.ReposFetched) > repoRefreshAge && !LoadState(dir).TokenRejected {
		ctx, cancel := context.WithTimeout(context.Background(), repoTimeout)
		refreshRepos(ctx, dir, cfg)
		cancel()
	}
}

func sendQueue(ctx context.Context, dir string, cfg *Config) {
	sentIDs := map[string]bool{}
	// The privacy settings apply again here, so events queued before a
	// field was turned off do not carry it either.
	priv := PrivacyFor(cfg, nil)
	held := osHeld(priv, cfg)
	for round := 0; round < 4 && ctx.Err() == nil; round++ {
		var pending []queued
		drop := map[string]bool{}
		for _, q := range readQueueLocked(dir) {
			if sentIDs[q.ID] {
				continue
			}
			if held || !priv.apply(&q.E) {
				drop[q.ID] = true
				continue
			}
			pending = append(pending, q)
		}
		if len(drop) > 0 {
			_ = queueRemove(dir, drop)
			for id := range drop {
				sentIDs[id] = true
			}
		}
		if len(pending) == 0 {
			return
		}
		for _, batch := range chunk(pending) {
			res, msg := postBatch(ctx, dir, cfg, batch)
			ids := map[string]bool{}
			for _, q := range batch {
				ids[q.ID] = true
			}
			now := time.Now().UTC()
			switch res {
			case postOK:
				_ = queueRemove(dir, ids)
				for id := range ids {
					sentIDs[id] = true
				}
				updateState(dir, func(s *State) {
					s.LastSendAt, s.LastOKAt = now, now
					s.LastResult = fmt.Sprintf("ok (%d events)", len(batch))
				})
			case postBadData:
				_ = queueRemove(dir, ids)
				for id := range ids {
					sentIDs[id] = true
				}
				updateState(dir, func(s *State) {
					s.LastSendAt = now
					s.LastResult = fmt.Sprintf("rejected (%s), %d events dropped", msg, len(batch))
				})
			case postUnauthorized:
				clearQueueLocked(dir)
				updateState(dir, func(s *State) {
					s.LastSendAt = now
					s.LastResult = "token rejected (" + msg + ")"
					s.TokenRejected = true
				})
				return
			default:
				updateState(dir, func(s *State) {
					s.LastSendAt = now
					s.LastResult = "offline: " + msg + " (events kept in queue)"
				})
				return
			}
		}
	}
}

// readQueueLocked reads under the queue lock (on Windows a file that is open
// cannot be replaced by rename, so readers and writers must not overlap).
func readQueueLocked(dir string) []queued {
	unlock, err := acquireLock(filepath.Join(dir, queueLock), time.Second)
	if err != nil {
		return nil
	}
	defer unlock()
	return readQueueMerged(dir)
}

func clearQueueLocked(dir string) {
	if unlock, err := acquireLock(filepath.Join(dir, queueLock), time.Second); err == nil {
		defer unlock()
	}
	queueClear(dir)
}

func refreshRepos(ctx context.Context, dir string, cfg *Config) {
	var rl protocol.RepoList
	status, err := getJSON(ctx, cfg.Server, cfg.Token, "/api/v1/repos", &rl)
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		updateState(dir, func(s *State) { s.TokenRejected = true; s.LastResult = "token rejected (repo list)" })
		return
	}
	if err != nil {
		debugf("repos: %v", err)
		return
	}
	repos := cleanRepoList(rl.Repos)
	_ = updateConfig(dir, time.Second, func(c *Config) {
		c.Repos = repos
		c.ChatNames = rl.ChatNames
		c.AgentMin = rl.AgentMin
		c.ServerAccepts = rl.Accepts
		c.PolicyOff = rl.CollectOff
		c.ReposFetched = time.Now().UTC()
	})
}

func cleanRepoList(in []string) []string {
	out := []string{}
	for _, r := range in {
		r = strings.ToLower(strings.TrimSpace(r))
		if protocol.ValidRepoID(r) {
			out = append(out, r)
		}
	}
	return out
}

func debugf(format string, args ...any) {
	if os.Getenv("BRANCHWALL_DEBUG") == "1" {
		fmt.Fprintf(os.Stderr, "branchwall-agent: "+format+"\n", args...)
	}
}
