package github

import (
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

const (
	seenTTL = 14 * 24 * time.Hour
	// mergeNewsWindow: merges older than this when first seen (for example
	// found by a resync after downtime) are not announced.
	mergeNewsWindow = time.Hour
)

type candidate struct {
	key string
	ev  protocol.TickerEvent
	ok  bool // announce if new (false: just remember the key)
}

// tickerEvents lists the conditions in a repo's new picture that deserve a
// ticker line, each under a stable key, and returns those whose key it has not
// seen before. The first sync of a repo only records keys, so starting the
// server, or a resync that finds nothing new, announces nothing. Callers hold
// the Source lock; st.seen is updated.
func tickerEvents(st *repoState, git protocol.RepoGit, heads map[string]string, now time.Time) []protocol.TickerEvent {
	name := git.Name
	var cands []candidate
	add := func(key, kind, text string, ok bool) {
		cands = append(cands, candidate{key, protocol.TickerEvent{At: now, Kind: kind, Repo: git.ID, Text: text}, ok})
	}
	for _, b := range git.Branches {
		if b.Merged != nil {
			add("merge:"+b.Name+":"+b.Merged.SHA, "ok", b.Name+" merged into "+name+" "+b.Base,
				now.Sub(b.Merged.At) <= mergeNewsWindow)
		}
	}
	failed := func(branch string, ci protocol.CI) {
		if ci == protocol.CIFail && heads[branch] != "" {
			add("fail:"+branch+":"+heads[branch], "fail", "CI failed on "+name+" "+branch, true)
		}
	}
	failed(git.Trunk, git.TrunkCI)
	if git.Develop != nil {
		failed(git.Develop.Name, git.Develop.CI)
	}
	for _, b := range git.Branches {
		if b.Merged == nil {
			failed(b.Name, b.CI)
		}
	}
	if git.TrunkCI == protocol.CIPending && heads[git.Trunk] != "" {
		add("start:"+heads[git.Trunk], "ci", "CI started on "+name+" "+git.Trunk, true)
	}
	for _, t := range git.Tags {
		add("tag:"+t.Name, "tag", name+" tagged "+t.Name, true)
	}
	if git.Release != nil {
		add("release:"+git.Release.Tag, "tag", name+" released "+git.Release.Tag, true)
	}

	first := !st.synced
	var out []protocol.TickerEvent
	for _, c := range cands {
		if _, seen := st.seen[c.key]; seen {
			st.seen[c.key] = now
			continue
		}
		st.seen[c.key] = now
		if !first && c.ok {
			out = append(out, c.ev)
		}
	}
	for k, at := range st.seen {
		if now.Sub(at) > seenTTL {
			delete(st.seen, k)
		}
	}
	return out
}
