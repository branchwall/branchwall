package github

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	requestTimeout   = 15 * time.Second
	maxResponseBytes = 32 << 20
	defaultPageCap   = 10
	tokenRefreshSlop = 5 * time.Minute
	// notInstalledRetry is how long a "not installed" answer is trusted
	// before asking again (installation webhooks clear it sooner).
	notInstalledRetry = 10 * time.Minute
)

// apiError is a non-2xx answer from GitHub.
type apiError struct {
	Status int
	Method string
	Path   string
	Msg    string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("github: %s %s: %d %s", e.Method, e.Path, e.Status, e.Msg)
}

func isStatus(err error, code int) bool {
	var ae *apiError
	return errors.As(err, &ae) && ae.Status == code
}

// rateLimitError means GitHub asked us to stop until Until.
type rateLimitError struct{ Until time.Time }

func (e *rateLimitError) Error() string {
	return "github: rate limited until " + e.Until.UTC().Format(time.RFC3339)
}

var errNotInstalled = errors.New("github: app is not installed on this repo")

// errInstallationNotAllowed: the App is installed on the repo, but through
// an installation outside the source's allow-list (Config.Installations,
// Source.SetInstallations). It counts as not installed.
var errInstallationNotAllowed = fmt.Errorf("%w (its installation is not on this source's allow-list)", errNotInstalled)

type instToken struct {
	token string
	exp   time.Time
}

type ownerEntry struct {
	id      int64 // 0 = not installed
	checked time.Time
}

// client is a small GitHub REST client authenticating as a GitHub App.
// Installation 0 means "authenticate as the App itself" (JWT).
type client struct {
	base  string
	hc    *http.Client
	key   *rsa.PrivateKey
	appID int64
	now   func() time.Time
	log   *slog.Logger
	sem   chan struct{}

	tokenMu sync.Mutex // serialises token minting
	static  string     // personal access token mode: used for every call, no App

	// allow, when set, says which installations the source may use
	// (installation scoping); nil allows every installation. Read on each
	// lookup and token request, so a change takes effect at once.
	allow atomic.Pointer[func(int64) bool]

	mu         sync.Mutex
	etags      *etagCache
	blocked    map[int64]time.Time
	blockLog   map[int64]time.Time // the block we last logged, to log once
	jwt        string
	jwtExp     time.Time
	tokens     map[int64]instToken
	owners     map[string]ownerEntry // key "owner/repo"
	remaining  int                   // last X-RateLimit-Remaining seen, -1 unknown
	notModHits int                   // 304s served from cache (for tests/metrics)
}

// staticInstallation stands in for an installation id in token mode.
const staticInstallation int64 = 1

func newClient(base string, hc *http.Client, key *rsa.PrivateKey, appID int64, now func() time.Time, log *slog.Logger, concurrency int) *client {
	return &client{
		base: strings.TrimRight(base, "/"), hc: hc, key: key, appID: appID, now: now, log: log,
		sem:       make(chan struct{}, concurrency),
		etags:     newETagCache(etagPerRepo),
		blocked:   map[int64]time.Time{},
		blockLog:  map[int64]time.Time{},
		tokens:    map[int64]instToken{},
		owners:    map[string]ownerEntry{},
		remaining: -1,
	}
}

// appJWT returns a cached App JWT, re-signing a minute before it expires.
func (c *client) appJWT() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if c.jwt != "" && now.Before(c.jwtExp.Add(-time.Minute)) {
		return c.jwt, nil
	}
	tok, exp, err := signAppJWT(c.key, c.appID, now)
	if err != nil {
		return "", err
	}
	c.jwt, c.jwtExp = tok, exp
	return tok, nil
}

func (c *client) dropAuth(inst int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if inst == 0 {
		c.jwt = ""
	} else {
		delete(c.tokens, inst)
	}
}

// allowed reports whether installation inst may be used.
func (c *client) allowed(inst int64) bool {
	f := c.allow.Load()
	return f == nil || (*f)(inst)
}

// token returns an installation access token, cached until 5 minutes before
// it expires. It refuses installations outside the allow-list, cached
// token or not.
func (c *client) token(ctx context.Context, inst int64) (string, error) {
	if c.static != "" {
		return c.static, nil
	}
	if !c.allowed(inst) {
		return "", errInstallationNotAllowed
	}
	c.mu.Lock()
	t, ok := c.tokens[inst]
	c.mu.Unlock()
	if ok && c.now().Before(t.exp.Add(-tokenRefreshSlop)) {
		return t.token, nil
	}
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()
	c.mu.Lock()
	t, ok = c.tokens[inst]
	c.mu.Unlock()
	if ok && c.now().Before(t.exp.Add(-tokenRefreshSlop)) {
		return t.token, nil
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	resp, err := c.do(ctx, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", inst), 0, false, nil)
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(resp.body, &out); err != nil || out.Token == "" {
		return "", fmt.Errorf("github: bad access token reply: %v", err)
	}
	c.mu.Lock()
	c.tokens[inst] = instToken{out.Token, out.ExpiresAt}
	c.mu.Unlock()
	return out.Token, nil
}

// installation finds the App installation covering owner/repo.
// It returns errNotInstalled when the App is not installed there, and
// errInstallationNotAllowed (which is errNotInstalled too) when it is
// installed through an installation outside the allow-list. The lookup
// itself is made as the App (JWT), never with an installation token.
func (c *client) installation(ctx context.Context, owner, repo string) (int64, error) {
	if c.static != "" {
		return staticInstallation, nil // token mode: one pseudo-installation
	}
	key := owner + "/" + repo
	c.mu.Lock()
	e, ok := c.owners[key]
	c.mu.Unlock()
	if ok && e.id != 0 {
		if !c.allowed(e.id) {
			return 0, errInstallationNotAllowed
		}
		return e.id, nil
	}
	if ok && c.now().Sub(e.checked) < notInstalledRetry {
		return 0, errNotInstalled
	}
	var out struct {
		ID int64 `json:"id"`
	}
	err := c.getJSON(ctx, 0, "/repos/"+key+"/installation", &out)
	if isStatus(err, http.StatusNotFound) {
		c.mu.Lock()
		c.owners[key] = ownerEntry{0, c.now()}
		c.mu.Unlock()
		return 0, errNotInstalled
	}
	if err != nil {
		return 0, err
	}
	c.mu.Lock()
	c.owners[key] = ownerEntry{out.ID, c.now()}
	c.mu.Unlock()
	if !c.allowed(out.ID) {
		return 0, errInstallationNotAllowed
	}
	return out.ID, nil
}

// forgetInstallations drops cached installation lookups and tokens, after an
// installation webhook.
func (c *client) forgetInstallations() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.owners = map[string]ownerEntry{}
	c.tokens = map[int64]instToken{}
}

type response struct {
	status int
	header http.Header
	body   []byte     // nil after a 304
	cached *etagEntry // after a 304: the entry whose ETag was sent
}

func (c *client) url(path string) string {
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return path
	}
	return c.base + path
}

// do performs one request with auth, ETag caching (GET), rate-limit
// bookkeeping and one retry on 401 with fresh credentials. body, when not
// nil, is sent as JSON (GraphQL only).
func (c *client) do(ctx context.Context, method, path string, inst int64, useETag bool, body []byte) (*response, error) {
	resp, err := c.doOnce(ctx, method, path, inst, useETag, body)
	if isStatus(err, http.StatusUnauthorized) {
		c.dropAuth(inst)
		resp, err = c.doOnce(ctx, method, path, inst, useETag, body)
	}
	return resp, err
}

func (c *client) doOnce(ctx context.Context, method, path string, inst int64, useETag bool, reqBody []byte) (*response, error) {
	u := c.url(path)
	shortPath := strings.TrimPrefix(u, c.base)
	// The allowlist (allowlist.go) is checked first, before any
	// credentials are fetched or anything is sent.
	if err := c.checkCall(method, u, reqBody); err != nil {
		c.log.Error("github call refused", "method", method, "path", redactQuery(shortPath))
		return nil, err
	}

	c.mu.Lock()
	if until, ok := c.blocked[inst]; ok {
		if c.now().Before(until) {
			c.mu.Unlock()
			return nil, &rateLimitError{until}
		}
		delete(c.blocked, inst)
	}
	c.mu.Unlock()

	var auth string
	if c.static != "" {
		auth = "token " + c.static
	} else if inst == 0 {
		j, err := c.appJWT()
		if err != nil {
			return nil, err
		}
		auth = "Bearer " + j
	} else {
		t, err := c.token(ctx, inst)
		if err != nil {
			return nil, err
		}
		auth = "token " + t
	}

	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-c.sem }()

	rctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var rb io.Reader
	if reqBody != nil {
		rb = bytes.NewReader(reqBody)
	}
	req, err := http.NewRequestWithContext(rctx, method, u, rb)
	if err != nil {
		return nil, err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "branchwall")
	var cached etagEntry
	haveCache := false
	if useETag && method == http.MethodGet {
		c.mu.Lock()
		cached, haveCache = c.etags.get(repoKey(shortPath), u)
		c.mu.Unlock()
		if haveCache {
			req.Header.Set("If-None-Match", cached.etag)
		}
	}
	hr, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github: %s %s: %w", method, shortPath, err)
	}
	defer hr.Body.Close()
	body, err := io.ReadAll(io.LimitReader(hr.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("github: %s %s: read: %w", method, shortPath, err)
	}
	c.noteRateLimit(inst, hr)

	switch {
	case hr.StatusCode == http.StatusNotModified && haveCache:
		c.mu.Lock()
		c.notModHits++
		c.mu.Unlock()
		return &response{status: http.StatusNotModified, header: hr.Header, cached: &cached}, nil
	case hr.StatusCode >= 200 && hr.StatusCode < 300:
		return &response{status: hr.StatusCode, header: hr.Header, body: body}, nil
	}

	if hr.StatusCode == http.StatusForbidden || hr.StatusCode == http.StatusTooManyRequests {
		if until, ok := c.rateLimitUntil(hr); ok {
			c.block(inst, until)
			return nil, &rateLimitError{until}
		}
	}
	var msg struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &msg)
	return nil, &apiError{Status: hr.StatusCode, Method: method, Path: shortPath, Msg: msg.Message}
}

func (c *client) noteRateLimit(inst int64, hr *http.Response) {
	rem := hr.Header.Get("X-RateLimit-Remaining")
	if rem == "" {
		return
	}
	n, err := strconv.Atoi(rem)
	if err != nil {
		return
	}
	c.mu.Lock()
	c.remaining = n
	c.mu.Unlock()
	if n == 0 && hr.StatusCode < 300 {
		if reset, ok := parseUnix(hr.Header.Get("X-RateLimit-Reset")); ok {
			c.block(inst, reset)
		}
	}
}

// rateLimitUntil reads a primary (Remaining 0 + Reset) or secondary
// (Retry-After) rate-limit answer.
func (c *client) rateLimitUntil(hr *http.Response) (time.Time, bool) {
	if ra := hr.Header.Get("Retry-After"); ra != "" {
		if s, err := strconv.Atoi(ra); err == nil {
			return c.now().Add(time.Duration(s) * time.Second), true
		}
	}
	if hr.Header.Get("X-RateLimit-Remaining") == "0" {
		if reset, ok := parseUnix(hr.Header.Get("X-RateLimit-Reset")); ok {
			return reset, true
		}
	}
	return time.Time{}, false
}

func (c *client) block(inst int64, until time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cur, ok := c.blocked[inst]; !ok || until.After(cur) {
		c.blocked[inst] = until
	}
	if last, ok := c.blockLog[inst]; !ok || c.now().After(last) {
		c.blockLog[inst] = until
		c.log.Warn("github rate limit hit, backing off", "installation", inst, "until", until.UTC().Format(time.RFC3339))
	}
}

func parseUnix(s string) (time.Time, bool) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(n, 0), true
}

// getJSON GETs path without the ETag cache and decodes the body into out.
// For answers that are cached elsewhere (installations, and the memo's
// commits and compares, which never change).
func (c *client) getJSON(ctx context.Context, inst int64, path string, out any) error {
	resp, err := c.do(ctx, http.MethodGet, path, inst, false, nil)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(resp.body, out); err != nil {
		return fmt.Errorf("github: GET %s: decode: %w", path, err)
	}
	return nil
}

// decodeAs is a decodeFunc that unmarshals into a T.
func decodeAs[T any](body []byte) (any, error) {
	var v T
	err := json.Unmarshal(body, &v)
	return v, err
}

// fetch GETs path. With cache it sends If-None-Match from the ETag cache;
// a 304 returns the cached value as it is, without decoding anything. A 200
// is decoded with decode and, with cache and an ETag, kept in place of the
// body. tr (optional) records the URL and whether the answer was new, and
// serves URLs it already revalidated from the cache without asking again.
// The returned value is shared: never modify it.
func (c *client) fetch(ctx context.Context, inst int64, path string, cache bool, tr *tracker, decode decodeFunc) (val any, link string, err error) {
	u := c.url(path)
	shortPath := strings.TrimPrefix(u, c.base)
	repo := repoKey(shortPath)
	if cache && tr.isValid(u) {
		c.mu.Lock()
		e, ok := c.etags.get(repo, u)
		c.mu.Unlock()
		if ok {
			tr.record(u, false)
			return e.val, e.link, nil
		}
	}
	resp, err := c.do(ctx, http.MethodGet, path, inst, cache, nil)
	if err != nil {
		return nil, "", err
	}
	if resp.cached != nil {
		if cache {
			tr.record(u, false)
		}
		return resp.cached.val, resp.cached.link, nil
	}
	val, err = decode(bytes.TrimSpace(resp.body))
	if err != nil {
		return nil, "", fmt.Errorf("github: GET %s: decode: %w", shortPath, err)
	}
	link = resp.header.Get("Link")
	if cache {
		if et := resp.header.Get("ETag"); et != "" {
			c.mu.Lock()
			c.etags.put(repo, u, etagEntry{etag: et, link: link, val: val, decode: decode})
			c.mu.Unlock()
		}
		tr.record(u, true)
	}
	return val, link, nil
}

// getCached GETs path through the ETag cache and returns the decoded T.
func getCached[T any](ctx context.Context, c *client, inst int64, path string, tr *tracker) (T, error) {
	v, _, err := c.fetch(ctx, inst, path, true, tr, decodeAs[T])
	if err != nil {
		var zero T
		return zero, err
	}
	return v.(T), nil
}

var reNextLink = regexp.MustCompile(`<([^>]+)>\s*;\s*rel="next"`)

// getPages follows Link rel="next" from path, calling fn with each page's
// decoded value, for at most maxPages pages. fn returns false to stop
// early. Pages go through the ETag cache when cache is set.
func (c *client) getPages(ctx context.Context, inst int64, path string, maxPages int, cache bool, tr *tracker, decode decodeFunc, fn func(val any) (more bool, err error)) error {
	if maxPages <= 0 {
		maxPages = defaultPageCap
	}
	next := path
	for page := 0; page < maxPages && next != ""; page++ {
		val, link, err := c.fetch(ctx, inst, next, cache, tr, decode)
		if err != nil {
			return err
		}
		more, err := fn(val)
		if err != nil {
			return err
		}
		if !more {
			return nil
		}
		next = ""
		if m := reNextLink.FindStringSubmatch(link); m != nil {
			next = m[1]
			// Only follow links to the configured API host: they are sent
			// with the installation token.
			if !c.sameAPI(next) {
				next = ""
			}
		}
	}
	return nil
}

// sameAPI reports whether link is on the configured API: the same scheme
// and host (port included), no user info, and a path under the base's.
// A string prefix is not enough: "https://api.github.com.evil.test" and
// "https://api.github.com@evil.test" both start with the base.
func (c *client) sameAPI(link string) bool {
	b, err1 := url.Parse(c.base)
	u, err2 := url.Parse(link)
	if err1 != nil || err2 != nil || u.User != nil || u.Host == "" || u.Opaque != "" {
		return false
	}
	if !strings.EqualFold(u.Scheme, b.Scheme) || !strings.EqualFold(u.Host, b.Host) {
		return false
	}
	base := strings.TrimRight(b.EscapedPath(), "/") + "/"
	return strings.HasPrefix(u.EscapedPath(), base)
}

// getList collects every page of a JSON array endpoint into *[]T. The
// pages are decoded once and kept in the ETag cache when cache is set.
func getList[T any](ctx context.Context, c *client, inst int64, path string, maxPages int, cache bool, tr *tracker, out *[]T) error {
	return c.getPages(ctx, inst, path, maxPages, cache, tr, decodeAs[[]T], func(v any) (bool, error) {
		items := v.([]T)
		*out = append(*out, items...)
		return len(items) > 0, nil
	})
}

// tracker follows the cached GETs of one repo sync: which URLs it asked
// for, in order, and whether any answer was new. A nil *tracker records
// nothing.
type tracker struct {
	mu    sync.Mutex
	urls  []string
	seen  map[string]bool
	fresh int             // answers that were not 304s
	valid map[string]bool // revalidated in this sync: reuse from the cache
}

func newTracker() *tracker { return &tracker{seen: map[string]bool{}, valid: map[string]bool{}} }

func (t *tracker) record(u string, fresh bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.seen[u] {
		t.seen[u] = true
		t.urls = append(t.urls, u)
	}
	if fresh {
		t.fresh++
	}
}

func (t *tracker) markValid(u string, fresh bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.valid[u] = true
	if fresh {
		t.fresh++
	}
}

func (t *tracker) isValid(u string) bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.valid[u]
}

// revalidate sends a conditional GET for each of urls (the cached GETs of
// the repo's last full sync), up to the client's concurrency at once, and
// reports whether every one was a 304. It stops starting requests once one
// has changed. Every URL answered (a 304, or a 200 decoded and cached anew)
// is marked valid in tr, so the rebuild that follows a change does not ask
// for it again. An API error (a 404, say) counts as a change: the rebuild
// decides what it means. Rate limits and transport errors are returned.
func (c *client) revalidate(ctx context.Context, inst int64, urls []string, tr *tracker) (bool, error) {
	var (
		mu      sync.Mutex
		changed bool
		firstEr error
		wg      sync.WaitGroup
	)
	stop := func() bool { mu.Lock(); defer mu.Unlock(); return changed }
	work := make(chan string)
	for range min(cap(c.sem), len(urls)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for u := range work {
				if stop() {
					continue
				}
				same, err := c.revalidateOne(ctx, inst, u, tr)
				if err != nil || !same {
					mu.Lock()
					changed = true
					if firstEr == nil {
						firstEr = err
					}
					mu.Unlock()
				}
			}
		}()
	}
	for _, u := range urls {
		if stop() {
			break
		}
		work <- u
	}
	close(work)
	wg.Wait()
	if firstEr != nil {
		return false, firstEr
	}
	return !changed, nil
}

func (c *client) revalidateOne(ctx context.Context, inst int64, u string, tr *tracker) (same bool, err error) {
	repo := repoKey(strings.TrimPrefix(u, c.base))
	c.mu.Lock()
	e, ok := c.etags.get(repo, u)
	c.mu.Unlock()
	if !ok {
		return false, nil // evicted: the rebuild fetches it
	}
	resp, err := c.do(ctx, http.MethodGet, u, inst, true, nil)
	var ae *apiError
	if errors.As(err, &ae) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if resp.cached != nil {
		tr.markValid(u, false)
		return true, nil
	}
	val, err := e.decode(bytes.TrimSpace(resp.body))
	if err != nil {
		return false, nil // the rebuild reports it
	}
	if et := resp.header.Get("ETag"); et != "" {
		c.mu.Lock()
		c.etags.put(repo, u, etagEntry{etag: et, link: resp.header.Get("Link"), val: val, decode: e.decode})
		c.mu.Unlock()
		tr.markValid(u, true)
	}
	return false, nil
}

// forgetRepo drops the ETag entries of a repo no longer followed.
func (c *client) forgetRepo(owner, name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.etags.forget(strings.ToLower(owner + "/" + name))
}
