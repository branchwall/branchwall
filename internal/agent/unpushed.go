package agent

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"container/heap"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// countUnpushed returns how many commits on branch are not on the origin
// remote as last fetched: commits reachable from refs/heads/<branch> and
// from none of refs/remotes/origin/*. Like the rest of the agent it reads
// the files under .git and never runs git: loose objects, and commits stored
// in pack files (whole, or as deltas within the same pack). common is the repository's common git directory.
//
// The walk is git's own: from the branch tip and every origin tip at once,
// newest commit first, until only commits the remote has are left to look
// at. It stops at protocol.MaxUnpushed, after maxUnpushedNodes commits or
// after unpushedBudget, so a hook never waits on it; 0 means none or not
// known.
func countUnpushed(common, branch string) int {
	head := readRef(common, "refs/heads/"+branch)
	if head == "" {
		return 0
	}
	remotes := map[string]bool{}
	for _, sha := range remoteTips(common, "origin") {
		remotes[sha] = true
	}
	if remotes[head] {
		return 0
	}
	st := &objStore{dir: filepath.Join(common, "objects"), deadline: time.Now().Add(unpushedBudget)}
	defer st.close()
	return paint(st, head, remotes)
}

const (
	maxUnpushedNodes = 4000
	unpushedBudget   = 60 * time.Millisecond
)

const (
	fromLocal  = 1
	fromRemote = 2
)

type walkItem struct {
	sha  string
	when int64
}
type walkQueue []walkItem

func (q walkQueue) Len() int           { return len(q) }
func (q walkQueue) Less(i, j int) bool { return q[i].when > q[j].when }
func (q walkQueue) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *walkQueue) Push(x any)        { *q = append(*q, x.(walkItem)) }
func (q *walkQueue) Pop() any          { o := *q; n := o[len(o)-1]; *q = o[:len(o)-1]; return n }
func (q walkQueue) allRemote(f map[string]uint8) bool {
	for _, it := range q {
		if f[it.sha]&fromRemote == 0 {
			return false
		}
	}
	return true
}

// paint marks commits reachable from head (fromLocal) and from the remote
// tips (fromRemote), newest first, and counts those only head reaches.
func paint(st *objStore, head string, remotes map[string]bool) int {
	flags := map[string]uint8{}
	parents := map[string][]string{}
	q := &walkQueue{}
	add := func(sha string, f uint8) {
		old, seen := flags[sha]
		if seen && old|f == old {
			return
		}
		flags[sha] = old | f
		if seen {
			if _, read := parents[sha]; read {
				heap.Push(q, walkItem{sha: sha, when: st.when[sha]}) // new flags to pass on
			}
			return
		}
		ps, when, ok := st.commit(sha)
		if !ok {
			return // not readable here: the walk ends on this path
		}
		parents[sha] = ps
		heap.Push(q, walkItem{sha: sha, when: when})
	}
	add(head, fromLocal)
	for sha := range remotes {
		add(sha, fromRemote)
	}
	popped := 0
	for q.Len() > 0 && !q.allRemote(flags) && popped < maxUnpushedNodes && !st.late() {
		it := heap.Pop(q).(walkItem)
		popped++
		f := flags[it.sha]
		for _, p := range parents[it.sha] {
			add(p, f)
		}
	}
	n := 0
	for sha, f := range flags {
		if _, read := parents[sha]; read && f == fromLocal {
			n++
		}
	}
	return min(n, protocol.MaxUnpushed)
}

// ---------------------------------------------------------------- refs

// readRef resolves a full ref name from its loose file or packed-refs.
func readRef(common, name string) string {
	if b, err := readSmall(filepath.Join(common, filepath.FromSlash(name))); err == nil {
		if s := strings.TrimSpace(firstLine(b)); isHex(s) {
			return s
		}
		return "" // a symbolic ref, or damaged
	}
	for _, r := range packedRefs(common) {
		if r[1] == name {
			return r[0]
		}
	}
	return ""
}

// remoteTips lists the commits refs/remotes/<remote>/* point at (not HEAD).
func remoteTips(common, remote string) []string {
	prefix := "refs/remotes/" + remote + "/"
	seen := map[string]bool{}
	var out []string
	addTip := func(name, sha string) {
		if strings.HasSuffix(name, "/HEAD") || !isHex(sha) || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, sha)
	}
	root := filepath.Join(common, "refs", "remotes", remote)
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || len(seen) >= 500 {
			return nil
		}
		rel, _ := filepath.Rel(common, p)
		if b, err := readSmall(p); err == nil {
			addTip(filepath.ToSlash(rel), strings.TrimSpace(firstLine(b)))
		}
		return nil
	})
	for _, r := range packedRefs(common) { // loose refs win: they were seen first
		if strings.HasPrefix(r[1], prefix) {
			addTip(r[1], r[0])
		}
	}
	return out
}

// packedRefs returns [sha, name] pairs from packed-refs.
func packedRefs(common string) [][2]string {
	f, err := openRegular(filepath.Join(common, "packed-refs"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out [][2]string
	sc := bufio.NewScanner(io.LimitReader(f, 32<<20))
	for sc.Scan() {
		line := sc.Text()
		if line == "" || line[0] == '#' || line[0] == '^' {
			continue
		}
		if sha, name, ok := strings.Cut(line, " "); ok && isHex(sha) {
			out = append(out, [2]string{sha, name})
		}
	}
	return out
}

func isHex(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// ---------------------------------------------------------------- objects

// objStore reads commits: loose objects, else from the packs.
type objStore struct {
	dir      string
	deadline time.Time
	packs    []*packFile
	opened   bool
	when     map[string]int64
}

type packFile struct {
	idx, pack *os.File
	n         uint32
	fanout    [256]uint32
	deadline  time.Time // the store's: a long delta chain stops there too
}

func (s *objStore) late() bool { return time.Now().After(s.deadline) }

func (s *objStore) close() {
	for _, p := range s.packs {
		p.idx.Close()
		p.pack.Close()
	}
}

// commit returns a commit's parents and committer time.
func (s *objStore) commit(sha string) (parents []string, when int64, ok bool) {
	if s.late() {
		return nil, 0, false
	}
	body, ok := s.loose(sha)
	if !ok {
		body, ok = s.packed(sha)
	}
	if !ok {
		return nil, 0, false
	}
	parents, when, ok = parseCommit(body)
	if ok {
		if s.when == nil {
			s.when = map[string]int64{}
		}
		s.when[sha] = when
	}
	return parents, when, ok
}

const maxCommitBytes = 1 << 20

func (s *objStore) loose(sha string) ([]byte, bool) {
	f, err := openRegular(filepath.Join(s.dir, sha[:2], sha[2:]))
	if err != nil {
		return nil, false
	}
	defer f.Close()
	z, err := zlib.NewReader(f)
	if err != nil {
		return nil, false
	}
	defer z.Close()
	b, err := io.ReadAll(io.LimitReader(z, maxCommitBytes))
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, false
	}
	hdr, body, found := bytes.Cut(b, []byte{0})
	if !found || !bytes.HasPrefix(hdr, []byte("commit ")) {
		return nil, false
	}
	return body, true
}

func (s *objStore) openPacks() {
	s.opened = true
	idxs, _ := filepath.Glob(filepath.Join(s.dir, "pack", "*.idx"))
	for _, ip := range idxs {
		if len(s.packs) >= 64 {
			break
		}
		idx, err := openRegular(ip)
		if err != nil {
			continue
		}
		pack, err := openRegular(strings.TrimSuffix(ip, ".idx") + ".pack")
		if err != nil {
			idx.Close()
			continue
		}
		p := &packFile{idx: idx, pack: pack, deadline: s.deadline}
		var head [8 + 256*4]byte
		if _, err := idx.ReadAt(head[:], 0); err != nil || !bytes.Equal(head[:4], []byte{0xff, 't', 'O', 'c'}) || binary.BigEndian.Uint32(head[4:8]) != 2 {
			idx.Close()
			pack.Close()
			continue
		}
		for i := range p.fanout {
			p.fanout[i] = binary.BigEndian.Uint32(head[8+4*i:])
		}
		p.n = p.fanout[255]
		s.packs = append(s.packs, p)
	}
}

// packed finds sha in a pack index (version 2) and reads it when it is a commit.
func (s *objStore) packed(sha string) ([]byte, bool) {
	if !s.opened {
		s.openPacks()
	}
	id, err := hex.DecodeString(sha)
	if err != nil {
		return nil, false
	}
	hl := int64(len(id))
	for _, p := range s.packs {
		lo := uint32(0)
		if id[0] > 0 {
			lo = p.fanout[id[0]-1]
		}
		hi := p.fanout[id[0]]
		buf := make([]byte, hl)
		for lo < hi {
			mid := (lo + hi) / 2
			if _, err := p.idx.ReadAt(buf, 1032+int64(mid)*hl); err != nil {
				return nil, false
			}
			switch c := bytes.Compare(buf, id); {
			case c == 0:
				return p.read(mid, hl)
			case c < 0:
				lo = mid + 1
			default:
				hi = mid
			}
		}
	}
	return nil, false
}

func (p *packFile) read(i uint32, hl int64) ([]byte, bool) {
	offs := 1032 + int64(p.n)*(hl+4)
	var b4 [4]byte
	if _, err := p.idx.ReadAt(b4[:], offs+int64(i)*4); err != nil {
		return nil, false
	}
	off := int64(binary.BigEndian.Uint32(b4[:]))
	if off&0x80000000 != 0 {
		var b8 [8]byte
		if _, err := p.idx.ReadAt(b8[:], offs+int64(p.n)*4+(off&0x7fffffff)*8); err != nil {
			return nil, false
		}
		off = int64(binary.BigEndian.Uint64(b8[:]))
	}
	typ, body, ok := p.objectAt(off, 0)
	if !ok || typ != 1 { // 1: a commit
		return nil, false
	}
	return body, true
}

// objectAt reads the object at off in the pack, applying deltas whose base is
// in the same pack (by offset; git's usual) up to maxDeltaDepth deep. The
// pack comes from whoever made the repository, so every size is checked
// before it is allocated: no object, base or result over maxCommitBytes,
// and the walk's deadline is checked at every step of a chain.
func (p *packFile) objectAt(off int64, depth int) (typ byte, body []byte, ok bool) {
	if depth > maxDeltaDepth || off < 0 || (!p.deadline.IsZero() && time.Now().After(p.deadline)) {
		return 0, nil, false
	}
	r := bufio.NewReader(io.NewSectionReader(p.pack, off, 1<<62))
	c, err := r.ReadByte()
	if err != nil {
		return 0, nil, false
	}
	typ, size := (c>>4)&7, int64(c&15)
	for shift := 4; c&0x80 != 0; shift += 7 {
		if c, err = r.ReadByte(); err != nil || shift > 56 {
			return 0, nil, false
		}
		size |= int64(c&0x7f) << shift
	}
	if size > maxCommitBytes {
		return 0, nil, false
	}
	var baseOff int64 = -1
	switch typ {
	case 1, 2, 3, 4:
	case 6: // OFS_DELTA: the base is this many bytes back
		c, err := r.ReadByte()
		if err != nil {
			return 0, nil, false
		}
		back := int64(c & 0x7f)
		for c&0x80 != 0 {
			if c, err = r.ReadByte(); err != nil || back > 1<<50 {
				return 0, nil, false
			}
			back = (back+1)<<7 | int64(c&0x7f)
		}
		baseOff = off - back
	default: // REF_DELTA (7) and anything else: not followed
		return 0, nil, false
	}
	z, err := zlib.NewReader(r)
	if err != nil {
		return 0, nil, false
	}
	defer z.Close()
	data := make([]byte, size)
	if _, err := io.ReadFull(z, data); err != nil {
		return 0, nil, false
	}
	if baseOff < 0 {
		return typ, data, true
	}
	btyp, base, ok := p.objectAt(baseOff, depth+1)
	if !ok {
		return 0, nil, false
	}
	out, ok := applyDelta(base, data)
	return btyp, out, ok
}

const maxDeltaDepth = 60

// applyDelta builds an object from its base and a git delta. The delta says
// how long the result is (rsize, at most maxCommitBytes); an op that would
// go past it fails at once, so a few bytes of crafted copy ops (each may
// copy 64 KiB) cannot grow the result without bound.
func applyDelta(base, d []byte) ([]byte, bool) {
	varint := func() (int64, bool) {
		var v int64
		for shift := 0; ; shift += 7 {
			if len(d) == 0 || shift > 56 {
				return 0, false
			}
			c := d[0]
			d = d[1:]
			v |= int64(c&0x7f) << shift
			if c&0x80 == 0 {
				return v, true
			}
		}
	}
	bsize, ok1 := varint()
	rsize, ok2 := varint()
	if !ok1 || !ok2 || bsize != int64(len(base)) || rsize < 0 || rsize > maxCommitBytes {
		return nil, false
	}
	out := make([]byte, 0, rsize)
	for len(d) > 0 {
		op := d[0]
		d = d[1:]
		if op&0x80 != 0 { // copy from the base
			var cpOff, cpLen int64
			for k := 0; k < 4; k++ {
				if op&(1<<k) != 0 {
					if len(d) == 0 {
						return nil, false
					}
					cpOff |= int64(d[0]) << (8 * k)
					d = d[1:]
				}
			}
			for k := 0; k < 3; k++ {
				if op&(0x10<<k) != 0 {
					if len(d) == 0 {
						return nil, false
					}
					cpLen |= int64(d[0]) << (8 * k)
					d = d[1:]
				}
			}
			if cpLen == 0 {
				cpLen = 0x10000
			}
			if cpOff+cpLen > int64(len(base)) || int64(len(out))+cpLen > rsize {
				return nil, false
			}
			out = append(out, base[cpOff:cpOff+cpLen]...)
		} else if op != 0 { // insert the next op bytes
			if int(op) > len(d) || int64(len(out))+int64(op) > rsize {
				return nil, false
			}
			out = append(out, d[:op]...)
			d = d[op:]
		} else {
			return nil, false
		}
	}
	if int64(len(out)) != rsize {
		return nil, false
	}
	return out, true
}

// parseCommit reads the parent lines and the committer time of a commit.
func parseCommit(body []byte) (parents []string, when int64, ok bool) {
	for len(body) > 0 {
		line, rest, _ := bytes.Cut(body, []byte{'\n'})
		body = rest
		if len(line) == 0 {
			break // end of the headers
		}
		switch {
		case bytes.HasPrefix(line, []byte("parent ")):
			if p := string(line[7:]); isHex(p) {
				parents = append(parents, p)
			}
		case bytes.HasPrefix(line, []byte("committer ")):
			f := strings.Fields(string(line))
			if len(f) >= 2 {
				when, _ = strconv.ParseInt(f[len(f)-2], 10, 64)
			}
			ok = true
		}
	}
	return parents, when, ok
}
