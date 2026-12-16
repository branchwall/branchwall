package agent

import (
	"bytes"
	"compress/zlib"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// deltaVarint is the size encoding at the start of a git delta.
func deltaVarint(v int) []byte {
	var b []byte
	for {
		c := byte(v & 0x7f)
		v >>= 7
		if v == 0 {
			return append(b, c)
		}
		b = append(b, c|0x80)
	}
}

// packObject is one pack entry: the type-and-size header, the OFS_DELTA
// back offset when back > 0, and the zlib data.
func packObject(typ byte, data []byte, back int64) []byte {
	size := len(data)
	c := typ<<4 | byte(size&15)
	size >>= 4
	var out []byte
	for size > 0 {
		out = append(out, c|0x80)
		c = byte(size & 0x7f)
		size >>= 7
	}
	out = append(out, c)
	if back > 0 {
		buf := []byte{byte(back & 0x7f)}
		for back >>= 7; back > 0; back >>= 7 {
			back--
			buf = append([]byte{0x80 | byte(back&0x7f)}, buf...)
		}
		out = append(out, buf...)
	}
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(data)
	w.Close()
	return append(out, z.Bytes()...)
}

// writePack writes a pack with a base object and one OFS_DELTA on it, and
// returns it opened with the delta's offset.
func writePack(t *testing.T, base, delta []byte, deadline time.Time) (*packFile, int64) {
	t.Helper()
	pack := []byte("PACK\x00\x00\x00\x02\x00\x00\x00\x02")
	baseOff := int64(len(pack))
	pack = append(pack, packObject(1, base, 0)...)
	deltaOff := int64(len(pack))
	pack = append(pack, packObject(6, delta, deltaOff-baseOff)...)
	path := filepath.Join(t.TempDir(), "p.pack")
	if err := os.WriteFile(path, pack, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return &packFile{pack: f, deadline: deadline}, deltaOff
}

// allocated runs fn and returns the bytes it allocated.
func allocated(fn func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	fn()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

func TestPackDelta(t *testing.T) {
	base := []byte("tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\ncommitter t <t@example.com> 1767225610 +0000\n\nc1\n")
	// The result: the base's first 46 bytes, then new text.
	tail := []byte("committer t <t@example.com> 1767225611 +0000\n\nc2\n")
	delta := append(deltaVarint(len(base)), deltaVarint(46+len(tail))...)
	delta = append(delta, 0x80|0x10, 46) // copy: offset 0, length 46
	delta = append(delta, byte(len(tail)))
	delta = append(delta, tail...)
	want := append(append([]byte{}, base[:46]...), tail...)

	p, off := writePack(t, base, delta, time.Now().Add(time.Minute))
	typ, got, ok := p.objectAt(off, 0)
	if !ok || typ != 1 || !bytes.Equal(got, want) {
		t.Fatalf("objectAt: %v %d %q", ok, typ, got)
	}
	// Past the deadline nothing is read.
	p.deadline = time.Now().Add(-time.Second)
	if _, _, ok := p.objectAt(off, 0); ok {
		t.Fatal("read past the deadline")
	}
}

// A crafted delta of a few KB used to make applyDelta allocate gigabytes:
// each 1-byte copy op appends 64 KiB, and the result size was only
// compared at the end. Now the first op past rsize fails.
func TestPackDeltaBomb(t *testing.T) {
	base := bytes.Repeat([]byte("a"), 0x10000)
	const ops = 4 << 10 // 4 KiB of delta: over 1 GiB allocated before the fix
	delta := append(deltaVarint(len(base)), deltaVarint(100)...)
	delta = append(delta, bytes.Repeat([]byte{0x80}, ops)...) // copy 0x10000 from 0

	var ok bool
	n := allocated(func() { _, ok = applyDelta(base, delta) })
	if ok {
		t.Fatal("accepted a delta longer than its result size")
	}
	if n > 4<<20 {
		t.Fatalf("applyDelta allocated %d bytes for a %d-byte delta", n, len(delta))
	}

	// Inserts are bounded the same way.
	ins := append(deltaVarint(len(base)), deltaVarint(10)...)
	for range 100 {
		ins = append(ins, 127)
		ins = append(ins, bytes.Repeat([]byte("x"), 127)...)
	}
	if _, ok := applyDelta(base, ins); ok {
		t.Fatal("accepted inserts longer than the result size")
	}

	// Through a pack, as countUnpushed reads it.
	p, off := writePack(t, base, delta, time.Now().Add(time.Minute))
	n = allocated(func() { _, _, ok = p.objectAt(off, 0) })
	if ok {
		t.Fatal("objectAt accepted the crafted delta")
	}
	if n > 8<<20 {
		t.Fatalf("objectAt allocated %d bytes", n)
	}
}
