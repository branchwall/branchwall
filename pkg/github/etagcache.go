package github

import (
	"container/list"
	"strings"
)

// etagPerRepo bounds the ETag cache of one repo. A resync of a busy repo
// makes about 30 cached GETs (repo, trunk commits, branches, pulls, tags,
// releases, and check runs and status per branch head), and every new head
// SHA brings new check-run and status URLs. 128 keeps a few generations of
// heads; the least recently used entries go first.
const etagPerRepo = 128

// decodeFunc turns a 200 body into the value kept in the ETag cache. It
// must be pure (the same body gives the same value), because a value it
// returned is reused for every later 304 of that URL, by any caller. Values
// are shared and must never be modified.
type decodeFunc func(body []byte) (any, error)

// etagEntry is one cached GET: the ETag GitHub sent, the Link header (for
// pagination) and the decoded value. The body itself is not kept.
type etagEntry struct {
	etag   string
	link   string
	val    any
	decode decodeFunc // how val was made, to refresh it on revalidation
}

type lruItem struct {
	url string
	e   etagEntry
}

// repoLRU holds the ETag entries of one repo, most recently used first.
type repoLRU struct {
	ll  *list.List // of *lruItem
	idx map[string]*list.Element
}

// etagCache keeps ETag entries per repo, each repo bounded on its own, so a
// busy repo cannot push out a quiet one and nothing is ever dropped
// wholesale. Not safe for concurrent use: client.mu guards it.
type etagCache struct {
	perRepo int
	repos   map[string]*repoLRU // key: "owner/name", "" for URLs outside /repos/
}

func newETagCache(perRepo int) *etagCache {
	return &etagCache{perRepo: perRepo, repos: map[string]*repoLRU{}}
}

// repoKey is the "owner/name" of a /repos/{owner}/{name}... path (after
// the API base is trimmed), or "".
func repoKey(path string) string {
	rest, ok := strings.CutPrefix(path, "/repos/")
	if !ok {
		return ""
	}
	owner, rest, ok := strings.Cut(rest, "/")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, "/")
	name, _, _ = strings.Cut(name, "?")
	return strings.ToLower(owner + "/" + name)
}

func (c *etagCache) get(repo, url string) (etagEntry, bool) {
	r := c.repos[repo]
	if r == nil {
		return etagEntry{}, false
	}
	el, ok := r.idx[url]
	if !ok {
		return etagEntry{}, false
	}
	r.ll.MoveToFront(el)
	return el.Value.(*lruItem).e, true
}

func (c *etagCache) put(repo, url string, e etagEntry) {
	r := c.repos[repo]
	if r == nil {
		r = &repoLRU{ll: list.New(), idx: map[string]*list.Element{}}
		c.repos[repo] = r
	}
	if el, ok := r.idx[url]; ok {
		el.Value.(*lruItem).e = e
		r.ll.MoveToFront(el)
		return
	}
	r.idx[url] = r.ll.PushFront(&lruItem{url, e})
	for r.ll.Len() > c.perRepo {
		old := r.ll.Back()
		r.ll.Remove(old)
		delete(r.idx, old.Value.(*lruItem).url)
	}
}

// forget drops every entry of one repo.
func (c *etagCache) forget(repo string) { delete(c.repos, repo) }

// len is the number of entries of one repo.
func (c *etagCache) len(repo string) int {
	if r := c.repos[repo]; r != nil {
		return r.ll.Len()
	}
	return 0
}
