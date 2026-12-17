package server_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/server"
)

// roleAuth admits X-Test-Admin: yes; X-Test-Person names a member who may
// only manage that person's tokens, while no X-Test-Person is an admin. It
// records what Authorize was asked.
type roleAuth struct {
	headerAuth
	mu   sync.Mutex
	seen []server.AdminAction
}

func (a *roleAuth) Authorize(r *http.Request, act server.AdminAction) bool {
	a.mu.Lock()
	a.seen = append(a.seen, act)
	a.mu.Unlock()
	me := r.Header.Get("X-Test-Person")
	if me == "" {
		return true // admin
	}
	if !act.Write {
		return true
	}
	switch act.Route {
	case "POST /admin/api/people/{id}/tokens", "PUT /admin/api/tokens/{id}",
		"DELETE /admin/api/tokens/{id}", "POST /admin/api/tokens/{id}/code":
		return act.Person == me
	}
	return false
}

func (a *roleAuth) last() server.AdminAction {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.seen) == 0 {
		return server.AdminAction{}
	}
	return a.seen[len(a.seen)-1]
}

func TestAuthorizer(t *testing.T) {
	ctx := server.WithWorkspace(context.Background(), server.DefaultWorkspace)
	st := newMemStore()
	st.UpsertPerson(ctx, "alex", "Alex", "#4fb3ff", time.Now())
	st.UpsertPerson(ctx, "sam", "Sam", "#ff8800", time.Now())
	alexTok, _, _ := st.CreateToken(ctx, "alex", "laptop", time.Now())
	samTok, _, _ := st.CreateToken(ctx, "sam", "desktop", time.Now())
	auth := &roleAuth{}
	srv, err := server.New(server.Options{Store: st, Auth: auth, Config: server.Config{AllowedHosts: []string{"example.com"}},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	do := func(method, path, body, person string) int {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-Test-Admin", "yes")
		req.Header.Set("X-Branchwall", "1")
		if person != "" {
			req.Header.Set("X-Test-Person", person)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	// A member manages their own machines.
	if c := do("POST", "/admin/api/people/alex/tokens", `{"label":"new"}`, "alex"); c != 200 {
		t.Fatalf("member creates own token: %d", c)
	}
	if a := auth.last(); a.Route != "POST /admin/api/people/{id}/tokens" || !a.Write || a.Person != "alex" {
		t.Fatalf("action: %+v", a)
	}
	if c := do("PUT", "/admin/api/tokens/"+alexTok, `{"name":"laptop-2"}`, "alex"); c != 200 {
		t.Fatalf("member renames own token: %d", c)
	}
	if c := do("POST", "/admin/api/tokens/"+alexTok+"/code", ``, "alex"); c != 200 && c != 501 {
		t.Fatalf("member join code for own token: %d", c)
	}
	if a := auth.last(); a.Person != "alex" {
		t.Fatalf("token route resolves its person: %+v", a)
	}

	// ...but not another person's.
	if c := do("POST", "/admin/api/people/sam/tokens", `{"label":"x"}`, "alex"); c != 403 {
		t.Fatalf("member creates another's token: %d", c)
	}
	if c := do("DELETE", "/admin/api/tokens/"+samTok, ``, "alex"); c != 403 {
		t.Fatalf("member revokes another's token: %d", c)
	}
	if c := do("PUT", "/admin/api/tokens/"+samTok, `{"name":"mine"}`, "alex"); c != 403 {
		t.Fatalf("member renames another's token: %d", c)
	}
	if c := do("POST", "/admin/api/tokens/"+samTok+"/code", ``, "alex"); c != 403 {
		t.Fatalf("member join code for another's token: %d", c)
	}
	// An unknown token has no person: a member gets 403, an admin 404.
	if c := do("DELETE", "/admin/api/tokens/nope", ``, "alex"); c != 403 {
		t.Fatalf("member, unknown token: %d", c)
	}
	if a := auth.last(); a.Person != "" {
		t.Fatalf("unknown token's person: %+v", a)
	}
	if c := do("DELETE", "/admin/api/tokens/nope", ``, ""); c != 404 {
		t.Fatalf("admin, unknown token: %d", c)
	}
	// Other writes are refused, reads follow the Authorizer.
	if c := do("PUT", "/admin/api/repos", `[]`, "alex"); c != 403 {
		t.Fatalf("member writes repos: %d", c)
	}
	if c := do("GET", "/admin/api/people", ``, "alex"); c != 200 {
		t.Fatalf("member reads people: %d", c)
	}
	if a := auth.last(); a.Write || a.Person != "" || a.Route != "GET /admin/api/people" {
		t.Fatalf("read action: %+v", a)
	}
	// The member's own revoke works, and sam's token is still there.
	if c := do("DELETE", "/admin/api/tokens/"+alexTok, ``, "alex"); c != 204 {
		t.Fatalf("member revokes own token: %d", c)
	}
	if c := do("DELETE", "/admin/api/tokens/"+samTok, ``, ""); c != 204 {
		t.Fatalf("admin revokes sam's token: %d", c)
	}

	// me and logout never ask the Authorizer.
	n := len(auth.seen)
	do("GET", "/admin/api/me", ``, "alex")
	do("POST", "/admin/api/logout", ``, "alex")
	if len(auth.seen) != n {
		t.Fatalf("me/logout asked the Authorizer: %+v", auth.seen[n:])
	}
	// Check still comes first: no session, no Authorize, 401.
	req := httptest.NewRequest("GET", "/admin/api/people", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 401 || len(auth.seen) != n {
		t.Fatalf("no session: %d, authorize calls %d", rec.Code, len(auth.seen)-n)
	}
	// CSRF comes before Authorize too.
	req = httptest.NewRequest("PUT", "/admin/api/repos", strings.NewReader(`[]`))
	req.Header.Set("X-Test-Admin", "yes")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var body map[string]string
	json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != 403 || !strings.Contains(body["error"], "X-Branchwall") || len(auth.seen) != n {
		t.Fatalf("csrf first: %d %v", rec.Code, body)
	}
}
