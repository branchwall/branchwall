package github

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// The GitHub API calls this package may make. Every request goes through
// client.doOnce, which refuses anything not on this list before it is
// sent, with errCallNotAllowed. The list is the whole of what a Source
// reads from GitHub; README.md#every-call-it-makes explains each one, and
// TestAllowlistIsExactly pins it, so a new call cannot slip in unnoticed.
//
// Paths are matched without the query string, on the escaped path below
// the configured API base. GitHub's pagination links may name a repo by
// id (/repositories/{id}/...) instead of /repos/{owner}/{name}/...; both
// forms are allowed for the same endpoints.
//
// Nothing here can read file contents, trees, blobs, archives, diffs or
// patches: no /contents, /git/*, /tarball, /zipball, /compare or single
// /commits/{sha} (whose answer lists the changed files with patches).
// Every request asks for application/vnd.github+json, so GET /pulls/{n}
// answers with the PR's metadata, never its diff or patch.
type allowedCall struct {
	Method  string
	Pattern string // documentation form, as in README.md
	Why     string
	re      *regexp.Regexp
}

const (
	reRepo  = `/(?:repos/[A-Za-z0-9._-]+/[A-Za-z0-9._-]+|repositories/[0-9]+)`
	reSHA   = `[0-9a-fA-F]{40}(?:[0-9a-fA-F]{24})?`
	reIntID = `[0-9]+`
)

var allowlist = []allowedCall{
	{"POST", "/app/installations/{id}/access_tokens", "mint a short-lived installation token (App mode)",
		regexp.MustCompile(`^/app/installations/` + reIntID + `/access_tokens$`)},
	{"GET", "/repos/{o}/{r}/installation", "find the App installation that covers a repo (App mode)",
		regexp.MustCompile(`^/repos/[A-Za-z0-9._-]+/[A-Za-z0-9._-]+/installation$`)},
	{"GET", "/repos/{o}/{r}", "the default branch (the trunk)",
		regexp.MustCompile(`^` + reRepo + `$`)},
	{"GET", "/repos/{o}/{r}/branches", "branch names and head SHAs",
		regexp.MustCompile(`^` + reRepo + `/branches$`)},
	{"GET", "/repos/{o}/{r}/pulls", "open PRs (number, draft, head and base branch, labels, milestone, requested reviewers) and PRs merged in the last 7 days",
		regexp.MustCompile(`^` + reRepo + `/pulls$`)},
	{"GET", "/repos/{o}/{r}/pulls/{n}/commits", "a merged PR's commits, to tell a squash from a rebase",
		regexp.MustCompile(`^` + reRepo + `/pulls/` + reIntID + `/commits$`)},
	{"GET", "/repos/{o}/{r}/pulls/{n}/reviews", "an open PR's reviews (reviewer, state, time), to work out its review state",
		regexp.MustCompile(`^` + reRepo + `/pulls/` + reIntID + `/reviews$`)},
	{"GET", "/repos/{o}/{r}/pulls/{n}", "an open PR's mergeable_state, to show a merge conflict",
		regexp.MustCompile(`^` + reRepo + `/pulls/` + reIntID + `$`)},
	{"GET", "/repos/{o}/{r}/commits", "the trunk's recent history (?sha=<branch>), and one commit's date and parents (?sha=<sha>&per_page=1)",
		regexp.MustCompile(`^` + reRepo + `/commits$`)},
	{"GET", "/repos/{o}/{r}/commits/{sha}/check-runs", "CI: check runs on a branch head",
		regexp.MustCompile(`^` + reRepo + `/commits/` + reSHA + `/check-runs$`)},
	{"GET", "/repos/{o}/{r}/commits/{sha}/status", "CI: commit statuses on a branch head",
		regexp.MustCompile(`^` + reRepo + `/commits/` + reSHA + `/status$`)},
	{"GET", "/repos/{o}/{r}/tags", "tag names and the commits they point at",
		regexp.MustCompile(`^` + reRepo + `/tags$`)},
	{"GET", "/repos/{o}/{r}/releases", "the newest release's tag, time and draft flag",
		regexp.MustCompile(`^` + reRepo + `/releases$`)},
	{"POST", "/graphql (compareQuery only)", "ahead/behind counts and the fork point of a branch: Ref.compare, counts and commit ids only",
		nil},
}

// graphqlQueries are the only GraphQL documents the client sends.
var graphqlQueries = map[string]bool{compareQuery: true}

var errCallNotAllowed = errors.New("github: call not on the allowlist")

// checkCall refuses any request that is not on the allowlist: another
// host, another path, another method, or a GraphQL document other than
// the ones in graphqlQueries.
func (c *client) checkCall(method, rawURL string, body []byte) error {
	refuse := func(why string) error {
		return fmt.Errorf("%w: %s %s (%s)", errCallNotAllowed, method, redactQuery(rawURL), why)
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.User != nil || u.Opaque != "" || u.Fragment != "" {
		return refuse("malformed URL")
	}
	b, err := url.Parse(c.base)
	if err != nil {
		return refuse("bad API base")
	}
	if !strings.EqualFold(u.Scheme, b.Scheme) || !strings.EqualFold(u.Host, b.Host) {
		return refuse("not the configured API host")
	}
	p := u.EscapedPath()
	// Percent-escapes, dot segments and doubled slashes could make a path
	// read one way here and another at GitHub.
	if p != u.Path || strings.Contains(p, "//") || strings.Contains(p, "/./") || strings.Contains(p, "/../") ||
		strings.HasSuffix(p, "/.") || strings.HasSuffix(p, "/..") {
		return refuse("path not in canonical form")
	}
	if g, err := url.Parse(c.graphqlURL()); err == nil && p == g.EscapedPath() {
		if method != "POST" || u.RawQuery != "" {
			return refuse("GraphQL is POST only")
		}
		var req struct {
			Query string `json:"query"`
		}
		dec := json.NewDecoder(bytes.NewReader(body))
		if dec.Decode(&req) != nil || !graphqlQueries[req.Query] {
			return refuse("GraphQL document not on the allowlist")
		}
		return nil
	}
	if len(body) > 0 {
		return refuse("only GraphQL calls carry a body")
	}
	base := strings.TrimRight(b.EscapedPath(), "/")
	rel, ok := strings.CutPrefix(p, base)
	if !ok || !strings.HasPrefix(rel, "/") {
		return refuse("not under the API base")
	}
	for _, a := range allowlist {
		if a.re != nil && a.Method == method && a.re.MatchString(rel) {
			return nil
		}
	}
	return refuse("path not allowed")
}

// graphqlURL is the GraphQL endpoint for the configured REST base:
// https://api.github.com/graphql, or https://<host>/api/graphql for a
// GitHub Enterprise Server base of https://<host>/api/v3.
func (c *client) graphqlURL() string {
	if b, ok := strings.CutSuffix(c.base, "/api/v3"); ok {
		return b + "/api/graphql"
	}
	return c.base + "/graphql"
}

// redactQuery drops the query string from a URL for error messages.
func redactQuery(u string) string {
	if i := strings.IndexByte(u, '?'); i >= 0 {
		return u[:i]
	}
	return u
}
