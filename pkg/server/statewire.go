package server

import (
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// The TV gets the whole State on every push, but between two pushes
// usually only a session or two moved. The repo pictures (trunk commits,
// branches, tags) and the ticker are most of the bytes and most of the
// encoding time (every commit has a timestamp to format), and they change
// only when GitHub or the ticker does. stateEncoder keeps their encoded
// JSON and reuses it while the values are equal, so a push encodes the
// sessions and little else. The output is byte for byte what json.Marshal
// of the State gives (TestStateEncoderMatchesMarshal); json.Marshal has
// already escaped and compacted the cached parts, so they are spliced in
// as they are.

// The State is written as its parts in protocol.State's field order: the
// head and tail of each object come from json.Marshal of small structs
// that mirror the protocol types (stateHead, repoHead, repoTail; their
// fields are checked against protocol by TestStateWireMirrorsProtocol),
// with the cached arrays spliced in between.

type stateHead struct {
	V           int                        `json:"v"`
	GeneratedAt time.Time                  `json:"generated_at"`
	Display     protocol.Display           `json:"display"`
	People      map[string]protocol.Person `json:"people"`
	// then "repos", "oddjobs", "events", and "packs", "health",
	// "notices" and "view" (each omitempty)
}

type repoHead struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Trunk   string            `json:"trunk"`
	TrunkCI protocol.CI       `json:"trunk_ci"`
	Develop *protocol.Develop `json:"develop,omitempty"`
	// then "commits", "branches", "tags" (cached)
}

type repoTail struct {
	Release     *protocol.Release    `json:"release,omitempty"`
	Milestones  []protocol.Milestone `json:"milestones,omitempty"`
	Updated     time.Time            `json:"updated"`
	Nick        string               `json:"nick"`
	MaxBranches int                  `json:"max_branches,omitempty"`
	Sessions    []protocol.Session   `json:"sessions"`
}

// fragment is one slice and its JSON.
type fragment[T any] struct {
	val  []T
	json json.RawMessage
}

// encode returns v's JSON, reusing the last result when v is equal to the
// slice it was made from (and both are nil or both are not: nil encodes as
// null).
func (f *fragment[T]) encode(v []T, eq func(a, b T) bool) (json.RawMessage, error) {
	if f.json != nil && (f.val == nil) == (v == nil) && slices.EqualFunc(f.val, v, eq) {
		return f.json, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	f.val, f.json = slices.Clone(v), b
	return b, nil
}

type repoFragments struct {
	commits  fragment[protocol.Commit]
	branches fragment[protocol.Branch]
	tags     fragment[protocol.Tag]
}

// stateEncoder encodes States, keeping the encoded repo parts and ticker
// between calls. Safe for concurrent use (calls are serialised).
type stateEncoder struct {
	mu     sync.Mutex
	repos  map[string]*repoFragments
	events fragment[protocol.TickerEvent]
	size   int // of the last state, to size the next buffer
}

func eqComparable[T comparable](a, b T) bool { return a == b }

func eqBranch(a, b protocol.Branch) bool {
	if !protocol.SamePR(a.PR, b.PR) || !eqPtr(a.Merged, b.Merged) {
		return false
	}
	a.PR, b.PR, a.Merged, b.Merged = nil, nil, nil, nil
	return a == b
}

func eqPtr[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// appendObject appends v's JSON object without its closing brace (open)
// or without its opening brace (!open).
func appendObject(buf []byte, v any, open bool) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if open {
		return append(buf, b[:len(b)-1]...), nil
	}
	return append(buf, b[1:]...), nil
}

func appendField(buf []byte, name string, v any) ([]byte, error) {
	buf = append(buf, ',', '"')
	buf = append(buf, name...)
	buf = append(buf, '"', ':')
	b, err := json.Marshal(v)
	return append(buf, b...), err
}

func appendRaw(buf []byte, name string, raw []byte) []byte {
	buf = append(buf, ',', '"')
	buf = append(buf, name...)
	buf = append(buf, '"', ':')
	return append(buf, raw...)
}

func (e *stateEncoder) encode(st protocol.State) ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	buf := make([]byte, 0, e.size+e.size/8)
	buf, err := appendObject(buf, stateHead{V: st.V, GeneratedAt: st.GeneratedAt, Display: st.Display, People: st.People}, true)
	if err != nil {
		return nil, err
	}
	buf = append(buf, `,"repos":`...)
	repos := make(map[string]*repoFragments, len(st.Repos))
	if st.Repos == nil {
		buf = append(buf, "null"...)
	} else {
		buf = append(buf, '[')
		for i, r := range st.Repos {
			if i > 0 {
				buf = append(buf, ',')
			}
			f := e.repos[r.ID]
			if f == nil {
				f = &repoFragments{}
			}
			repos[r.ID] = f // repos no longer shown are dropped
			if buf, err = appendObject(buf, repoHead{ID: r.ID, Name: r.Name, Trunk: r.Trunk, TrunkCI: r.TrunkCI, Develop: r.Develop}, true); err != nil {
				return nil, err
			}
			for _, part := range []struct {
				name string
				enc  func() (json.RawMessage, error)
			}{
				{"commits", func() (json.RawMessage, error) { return f.commits.encode(r.Commits, eqComparable) }},
				{"branches", func() (json.RawMessage, error) { return f.branches.encode(r.Branches, eqBranch) }},
				{"tags", func() (json.RawMessage, error) { return f.tags.encode(r.Tags, eqComparable) }},
			} {
				raw, err := part.enc()
				if err != nil {
					return nil, err
				}
				buf = appendRaw(buf, part.name, raw)
			}
			buf = append(buf, ',')
			if buf, err = appendObject(buf, repoTail{Release: r.Release, Milestones: r.Milestones, Updated: r.Updated, Nick: r.Nick, MaxBranches: r.MaxBranches, Sessions: r.Sessions}, false); err != nil {
				return nil, err
			}
		}
		buf = append(buf, ']')
	}
	e.repos = repos
	if buf, err = appendField(buf, "oddjobs", st.OddJobs); err != nil {
		return nil, err
	}
	events, err := e.events.encode(st.Events, eqComparable)
	if err != nil {
		return nil, err
	}
	buf = appendRaw(buf, "events", events)
	// The rest is small and encoded on every push: the packs, and the
	// service status (health and notices change on their own clock, with
	// no repo or ticker change).
	if len(st.Packs) > 0 {
		if buf, err = appendField(buf, "packs", st.Packs); err != nil {
			return nil, err
		}
	}
	if st.Health != nil {
		if buf, err = appendField(buf, "health", st.Health); err != nil {
			return nil, err
		}
	}
	if len(st.Notices) > 0 {
		if buf, err = appendField(buf, "notices", st.Notices); err != nil {
			return nil, err
		}
	}
	if st.View != "" {
		if buf, err = appendField(buf, "view", st.View); err != nil {
			return nil, err
		}
	}
	buf = append(buf, '}')
	e.size = len(buf)
	return buf, nil
}
