package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// flakyStore wraps a Store and fails the calls it is told to.
type flakyStore struct {
	Store
	tokenErr atomic.Pointer[error]
	reposErr atomic.Pointer[error]
	joinErr  atomic.Pointer[error]
}

func (s *flakyStore) TokenOwner(ctx context.Context, tok string) (string, string, bool, error) {
	if e := s.tokenErr.Load(); e != nil {
		return "", "", false, *e
	}
	return s.Store.TokenOwner(ctx, tok)
}

func (s *flakyStore) SetRepos(ctx context.Context, repos []RepoConfig) error {
	if e := s.reposErr.Load(); e != nil {
		return *e
	}
	return s.Store.SetRepos(ctx, repos)
}

func (s *flakyStore) Unwrap() Store { return s.Store }

func (s *flakyStore) PeekJoinCode(ctx context.Context, h []byte, now time.Time) (string, string, string, bool, error) {
	if e := s.joinErr.Load(); e != nil {
		return "", "", "", false, *e
	}
	return s.Store.(JoinCodeStore).PeekJoinCode(ctx, h, now)
}

func (s *flakyStore) CreateJoinCode(ctx context.Context, id string, h []byte, exp, now time.Time) error {
	return s.Store.(JoinCodeStore).CreateJoinCode(ctx, id, h, exp, now)
}

func (s *flakyStore) RedeemJoinCode(ctx context.Context, h []byte, now time.Time) (string, string, string, string, bool, error) {
	if e := s.joinErr.Load(); e != nil {
		return "", "", "", "", false, *e
	}
	return s.Store.(JoinCodeStore).RedeemJoinCode(ctx, h, now)
}

// planLimit is an embedder's error type with HTTPStatus, as billing code
// would write it without a UserError.
type planLimit struct{ n int }

func (e planLimit) Error() string   { return fmt.Sprintf("the free plan allows %d repos", e.n) }
func (e planLimit) HTTPStatus() int { return http.StatusForbidden }

func setErr(p *atomic.Pointer[error], err error) {
	if err == nil {
		p.Store(nil)
		return
	}
	p.Store(&err)
}

func TestStoreErrorsReachTheClient(t *testing.T) {
	f := newFixture(t, nil)
	fs := &flakyStore{Store: f.store}
	f.srv.store = fs
	a := newAdmin(f)
	if code, _ := a.do("POST", "login", `{"password":"hunter2"}`, true); code != 204 {
		t.Fatalf("login: %d", code)
	}

	// Token lookup: an outage is 503 with Retry-After, never 401.
	setErr(&fs.tokenErr, fmt.Errorf("dial tcp: connection refused"))
	resp, body := f.do("GET", "/api/v1/repos", f.token, "")
	if resp.StatusCode != 503 || resp.Header.Get("Retry-After") == "" || resp.Header.Get("WWW-Authenticate") != "" {
		t.Fatalf("token lookup outage: %d %q %v", resp.StatusCode, body, resp.Header)
	}
	// A UserError from the lookup keeps its status and text.
	setErr(&fs.tokenErr, fmt.Errorf("wrapped: %w", &UserError{Status: 403, Msg: "workspace suspended"}))
	if resp, body := f.do("GET", "/api/v1/repos", f.token, ""); resp.StatusCode != 403 || !strings.Contains(body, "workspace suspended") {
		t.Fatalf("token lookup user error: %d %q", resp.StatusCode, body)
	}
	setErr(&fs.tokenErr, nil)
	if resp, _ := f.do("GET", "/api/v1/repos", f.token, ""); resp.StatusCode != 200 {
		t.Fatalf("after recovery: %d", resp.StatusCode)
	}
	if resp, _ := f.do("GET", "/api/v1/repos", "bw_unknown", ""); resp.StatusCode != 401 {
		t.Fatalf("unknown token: %d", resp.StatusCode)
	}

	repos := `[{"id":"github.com/acme/app"},{"id":"github.com/acme/api"}]`
	for _, c := range []struct {
		err  error
		code int
		msg  string
	}{
		{&UserError{Status: 403, Msg: "the free plan allows 1 repo"}, 403, "the free plan allows 1 repo"},
		{fmt.Errorf("limit: %w", planLimit{1}), 403, "the free plan allows 1 repos"},
		{&UserError{Status: 200, Msg: "not a 4xx"}, 500, "save repos failed"},
		{fmt.Errorf("%w: failing over", ErrUnavailable), 503, "unavailable"},
		{context.DeadlineExceeded, 503, "unavailable"},
		{fmt.Errorf("syntax error at or near"), 500, "save repos failed"},
	} {
		setErr(&fs.reposErr, c.err)
		code, body := a.do("PUT", "repos", repos, true)
		if code != c.code || !strings.Contains(body, c.msg) {
			t.Errorf("SetRepos error %v: %d %q, want %d %q", c.err, code, body, c.code, c.msg)
		}
	}
	setErr(&fs.reposErr, nil)

	// Join: an outage is 503, not "unknown code".
	setErr(&fs.joinErr, fmt.Errorf("connection reset"))
	resp, body = f.do("POST", "/api/v1/join", "", `{"code":"BWJ-AAAA-BBBB-CCCC"}`)
	if resp.StatusCode != 503 {
		t.Fatalf("join outage: %d %q", resp.StatusCode, body)
	}
}
