package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestAllowlistIsExactly pins the list of GitHub calls. Adding one means
// changing this test and README.md#every-call-it-makes together.
func TestAllowlistIsExactly(t *testing.T) {
	want := []string{
		"POST /app/installations/{id}/access_tokens",
		"GET /repos/{o}/{r}/installation",
		"GET /repos/{o}/{r}",
		"GET /repos/{o}/{r}/branches",
		"GET /repos/{o}/{r}/pulls",
		"GET /repos/{o}/{r}/pulls/{n}/commits",
		"GET /repos/{o}/{r}/pulls/{n}/reviews",
		"GET /repos/{o}/{r}/pulls/{n}",
		"GET /repos/{o}/{r}/commits",
		"GET /repos/{o}/{r}/commits/{sha}/check-runs",
		"GET /repos/{o}/{r}/commits/{sha}/status",
		"GET /repos/{o}/{r}/tags",
		"GET /repos/{o}/{r}/releases",
		"POST /graphql (compareQuery only)",
	}
	var got []string
	for _, a := range allowlist {
		got = append(got, a.Method+" "+a.Pattern)
		if a.Why == "" {
			t.Errorf("%s %s: no reason given", a.Method, a.Pattern)
		}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("allowlist changed:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(graphqlQueries) != 1 || !graphqlQueries[compareQuery] {
		t.Fatal("GraphQL documents changed")
	}
	// The README lists every call (the website quotes it).
	rb, err := os.ReadFile("README.md")
	readme := string(rb)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range allowlist {
		if !strings.Contains(readme, "`"+a.Method+" "+a.Pattern+"`") {
			t.Errorf("README.md does not list `%s %s`", a.Method, a.Pattern)
		}
	}
}

func allowTestClient(base string) *client {
	return newClient(base, http.DefaultClient, nil, 1, time.Now, slog.New(slog.NewTextHandler(io.Discard, nil)), 1)
}

func gqlBody(query string) []byte {
	b, _ := json.Marshal(map[string]any{"query": query, "variables": map[string]any{}})
	return b
}

// TestAllowedCallsPass: one concrete request per allowlist entry.
func TestAllowedCallsPass(t *testing.T) {
	c := allowTestClient("https://api.github.com")
	sha := sha40("abc")
	for _, tc := range []struct {
		method, path string
		body         []byte
	}{
		{"POST", "/app/installations/4242/access_tokens", nil},
		{"GET", "/repos/acme/widgets/installation", nil},
		{"GET", "/repos/acme/widgets", nil},
		{"GET", "/repos/acme/widgets/branches?per_page=100", nil},
		{"GET", "/repositories/123456/branches?per_page=100&page=2", nil}, // GitHub's next links
		{"GET", "/repos/acme/widgets/pulls?state=open&per_page=100", nil},
		{"GET", "/repos/acme/widgets/pulls?state=closed&sort=updated&direction=desc&per_page=50", nil},
		{"GET", "/repos/acme/widgets/pulls/12/commits?per_page=100", nil},
		{"GET", "/repos/acme/widgets/commits?sha=main&per_page=65", nil},
		{"GET", "/repos/acme/widgets/commits?sha=" + sha + "&per_page=1", nil},
		{"GET", "/repos/acme/widgets/commits/" + sha + "/check-runs?per_page=100", nil},
		{"GET", "/repos/acme/widgets/commits/" + sha + "/status?per_page=100", nil},
		{"GET", "/repos/acme/widgets/tags?per_page=100", nil},
		{"GET", "/repos/acme/widgets/releases?per_page=10", nil},
		{"GET", "/repos/Acme-Co/my.repo_1", nil},
		{"POST", "/graphql", gqlBody(compareQuery)},
	} {
		if err := c.checkCall(tc.method, c.url(tc.path), tc.body); err != nil {
			t.Errorf("%s %s refused: %v", tc.method, tc.path, err)
		}
	}
}

// TestForbiddenCallsRefused: anything else is refused before it is sent,
// before a token is minted, and the refusal is errCallNotAllowed.
func TestForbiddenCallsRefused(t *testing.T) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	ctx := context.Background()
	sha := sha40("c000007")
	p := "/repos/acme/widgets"
	forbidden := []struct {
		method, path string
		body         []byte
	}{
		{"GET", p + "/contents/README.md", nil},
		{"GET", p + "/contents/", nil},
		{"GET", p + "/readme", nil},
		{"GET", p + "/git/trees/" + sha + "?recursive=1", nil},
		{"GET", p + "/git/blobs/" + sha, nil},
		{"GET", p + "/git/commits/" + sha, nil},
		{"GET", p + "/git/refs/heads/main", nil},
		{"GET", p + "/tarball/main", nil},
		{"GET", p + "/zipball/main", nil},
		{"GET", p + "/tarball", nil},
		{"GET", p + "/compare/" + sha + "..." + sha40("a140002"), nil},
		{"GET", p + "/commits/" + sha, nil}, // single commit: files and patches
		{"GET", p + "/pulls/12/files", nil},
		{"GET", p + "/issues", nil},
		{"GET", p + "/actions/runs/1/logs", nil},
		{"GET", p + "/releases/1/assets", nil},
		{"GET", p + "/branches/main/protection", nil},
		{"GET", "/user", nil},
		{"GET", "/user/repos", nil},
		{"GET", "/orgs/acme/members", nil},
		{"GET", "/installation/repositories", nil},
		{"GET", "/app/installations", nil},
		{"DELETE", p, nil},
		{"POST", p + "/branches", nil},
		{"PATCH", p + "/pulls", nil},
		{"GET", p + "/branches/../contents/x", nil},
		{"GET", p + "/%2E%2E/contents", nil},
		{"GET", "/repos/acme/widgets%2Fcontents", nil},
		{"GET", p + "//contents", nil},
		{"GET", "/graphql", nil},
		{"POST", "/graphql", gqlBody(`query{repository(owner:"acme",name:"widgets"){object(expression:"main:README.md"){...on Blob{text}}}}`)},
		{"POST", "/graphql", gqlBody(compareQuery + " ")},
		{"POST", "/graphql", []byte(`not json`)},
		{"POST", p + "/pulls", []byte(`{}`)},
		{"GET", "https://evil.example/repos/acme/widgets", nil},
		{"GET", f.srv.URL + "@evil.example/repos/acme/widgets", nil},
		{"GET", "http://" + strings.TrimPrefix(f.srv.URL, "http://127.0.0.1") + "/repos/acme/widgets", nil},
	}
	before := f.totalHits()
	for _, tc := range forbidden {
		var body []byte
		if tc.body != nil {
			body = tc.body
		}
		_, err := s.c.do(ctx, tc.method, tc.path, 4242, false, body)
		if !errors.Is(err, errCallNotAllowed) {
			t.Errorf("%s %s: err = %v, want refused", tc.method, tc.path, err)
		}
	}
	if n := f.totalHits() - before; n != 0 {
		t.Fatalf("%d refused calls reached GitHub", n)
	}
	if f.tokenPosts != 0 {
		t.Fatal("a refused call minted a token")
	}
	// The same through the public paths: getJSON, fetch and getPages.
	var v any
	if err := s.c.getJSON(ctx, 4242, p+"/contents/x", &v); !errors.Is(err, errCallNotAllowed) {
		t.Errorf("getJSON: %v", err)
	}
	if _, _, err := s.c.fetch(ctx, 4242, p+"/zipball/main", true, nil, decodeAs[any]); !errors.Is(err, errCallNotAllowed) {
		t.Errorf("fetch: %v", err)
	}
	if err := s.c.graphQL(ctx, 4242, "query{viewer{login}}", nil, &v); !errors.Is(err, errCallNotAllowed) {
		t.Errorf("graphQL: %v", err)
	}
}

// TestSyncUsesOnlyAllowedCalls: a full sync and a resync of the fixture
// repo pass the check (it would fail the sync otherwise), and every
// request GitHub saw is on the list.
func TestSyncUsesOnlyAllowedCalls(t *testing.T) {
	f := newFake(t)
	// The fake serves requests on their own goroutines, and a sync makes
	// some calls in parallel.
	var mu sync.Mutex
	var seen, accepts []string
	f.extra = func(w http.ResponseWriter, r *http.Request) bool {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		// JSON only: GET /pulls/{n} with a diff or patch media type
		// would return the PR's changes.
		if a := r.Header.Get("Accept"); a != "application/vnd.github+json" && !strings.HasPrefix(r.URL.Path, "/app/") {
			accepts = append(accepts, r.URL.Path+": "+a)
		}
		mu.Unlock()
		return false
	}
	s := newTestSource(t, f, &clock{t: testNow})
	s.SetRepos([]string{"github.com/acme/widgets"})
	for range 2 {
		if err := s.syncRepo(context.Background(), "github.com/acme/widgets"); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) == 0 {
		t.Fatal("no calls")
	}
	if len(accepts) > 0 {
		t.Errorf("requests not asking for JSON: %v", accepts)
	}
	for _, k := range seen {
		m, path, _ := strings.Cut(k, " ")
		var body []byte
		if path == "/graphql" {
			body = gqlBody(compareQuery)
		}
		if err := s.c.checkCall(m, f.srv.URL+path, body); err != nil {
			t.Errorf("%s: %v", k, err)
		}
		for _, bad := range []string{"/compare/", "/contents", "/git/", "ball"} {
			if strings.Contains(path, bad) {
				t.Errorf("sync called %s", k)
			}
		}
	}
	if f.hit(gqlCompareKey("acme", "widgets", "main", "a140002")) != 1 {
		t.Error("compare not made through GraphQL once")
	}
}

func TestGraphQLURL(t *testing.T) {
	for base, want := range map[string]string{
		"https://api.github.com":         "https://api.github.com/graphql",
		"https://api.github.com/":        "https://api.github.com/graphql",
		"https://ghe.example.com/api/v3": "https://ghe.example.com/api/graphql",
		"http://127.0.0.1:9999":          "http://127.0.0.1:9999/graphql",
	} {
		c := allowTestClient(base)
		if got := c.graphqlURL(); got != want {
			t.Errorf("%s: %s, want %s", base, got, want)
		}
		if err := c.checkCall("POST", c.graphqlURL(), gqlBody(compareQuery)); err != nil {
			t.Errorf("%s: %v", base, err)
		}
		if err := c.checkCall("GET", c.url("/repos/a/b/branches"), nil); err != nil {
			t.Errorf("%s: %v", base, err)
		}
	}
	// GHES: REST paths only under /api/v3.
	c := allowTestClient("https://ghe.example.com/api/v3")
	if err := c.checkCall("GET", "https://ghe.example.com/repos/a/b/branches", nil); !errors.Is(err, errCallNotAllowed) {
		t.Errorf("path outside the base: %v", err)
	}
}

// TestCompareForkPoint: the fork point is the newest parent outside the
// ahead set, across pages; and the shortcuts when not behind or ahead.
func TestCompareForkPoint(t *testing.T) {
	f := newFake(t)
	s := newTestSource(t, f, &clock{t: testNow})
	node := func(oid string, parents ...string) map[string]any {
		var ps []map[string]any
		for _, p := range parents {
			date, oid, _ := strings.Cut(p, "@")
			ps = append(ps, map[string]any{"oid": oid, "committedDate": date})
		}
		return map[string]any{"oid": oid, "parents": map[string]any{"nodes": ps}}
	}
	var pages [][]map[string]any
	ahead, behind := 0, 0
	calls := 0
	f.extra = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/graphql" {
			return false
		}
		var req struct {
			Variables struct{ After *string }
		}
		json.NewDecoder(r.Body).Decode(&req)
		calls++
		i := 0
		if req.Variables.After != nil {
			fmt.Sscan(*req.Variables.After, &i)
		}
		var nodes []map[string]any
		if i < len(pages) {
			nodes = pages[i]
		}
		cmp := map[string]any{
			"aheadBy": ahead, "behindBy": behind,
			"baseTarget": map[string]any{"oid": "base", "committedDate": "2026-12-01T00:00:00Z"},
			"headTarget": map[string]any{"oid": "head", "committedDate": "2026-12-09T00:00:00Z"},
			"commits":    map[string]any{"pageInfo": map[string]any{"hasNextPage": i+1 < len(pages), "endCursor": fmt.Sprint(i + 1)}, "nodes": nodes},
		}
		json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"repository": map[string]any{"ref": map[string]any{"compare": cmp}}}})
		return true
	}
	ctx := context.Background()
	run := func() (int, int, string) {
		a, b, _, fork, err := s.c.compareCounts(ctx, 4242, "acme", "widgets", "refs/heads/main", sha40("e1"))
		if err != nil {
			t.Fatal(err)
		}
		return a, b, fork.OID
	}
	// Not behind: the base. Not ahead: the head. One call each.
	ahead, behind = 3, 0
	if _, _, fork := run(); fork != "base" || calls != 1 {
		t.Fatalf("not behind: %s, %d calls", fork, calls)
	}
	ahead, behind, calls = 0, 2, 0
	if _, _, fork := run(); fork != "head" || calls != 1 {
		t.Fatalf("not ahead: %s, %d calls", fork, calls)
	}
	// Forked at f1, then merged the base (at f2, newer) in on a later page.
	ahead, behind, calls = 4, 3, 0
	pages = [][]map[string]any{
		{node("a1", "2026-12-02T00:00:00Z@f1"), node("a2", "2026-12-03T00:00:00Z@a1")},
		{node("a3", "2026-12-04T00:00:00Z@a2", "2026-12-05T00:00:00Z@f2"), node("a4", "2026-12-06T00:00:00Z@a3")},
	}
	if a, b, fork := run(); a != 4 || b != 3 || fork != "f2" || calls != 2 {
		t.Fatalf("got %d %d %s in %d calls", a, b, fork, calls)
	}
	// GraphQL errors are errors; NOT_FOUND is a 404.
	f.extra = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/graphql" {
			return false
		}
		io.WriteString(w, `{"data":{"repository":null},"errors":[{"type":"NOT_FOUND","message":"Could not resolve to a Repository"}]}`)
		return true
	}
	if _, _, _, _, err := s.c.compareCounts(ctx, 4242, "acme", "widgets", "refs/heads/main", sha40("e1")); !isStatus(err, http.StatusNotFound) {
		t.Fatalf("not found: %v", err)
	}
}
