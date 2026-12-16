package agent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

func ev(i int) protocol.Event {
	return protocol.Event{
		Session: strings.Repeat("a", 64), Kind: protocol.KindTool, Folder: "f",
		OS: protocol.OSLinux, At: time.Unix(int64(1_700_000_000+i), 0).UTC(),
	}
}

func TestQueueCapDropsOldest(t *testing.T) {
	dir := t.TempDir()
	var qs0 []queued
	for i := 0; i < queueMaxEvents-5; i++ {
		qs0 = append(qs0, queued{ID: newID(), E: ev(i)})
	}
	if err := writeQueue(dir, qs0); err != nil {
		t.Fatal(err)
	}
	for i := queueMaxEvents - 5; i < queueMaxEvents+20; i++ {
		if err := QueueAppend(dir, ev(i)); err != nil {
			t.Fatal(err)
		}
	}
	qs := readQueue(dir)
	if len(qs) != queueMaxEvents {
		t.Fatalf("len %d", len(qs))
	}
	if !qs[0].E.At.Equal(ev(20).At) || !qs[len(qs)-1].E.At.Equal(ev(queueMaxEvents+19).At) {
		t.Fatal("oldest must be dropped first")
	}
	fi, _ := os.Stat(filepath.Join(dir, queueFile))
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
}

func TestQueueByteCap(t *testing.T) {
	dir := t.TempDir()
	big := ev(0)
	big.Branch = strings.Repeat("b", 200)
	big.Folder = strings.Repeat("f", 64)
	var qs []queued
	for i := 0; i < 5000; i++ {
		qs = append(qs, queued{ID: newID(), E: big})
	}
	if err := writeQueue(dir, qs); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(filepath.Join(dir, queueFile))
	if fi.Size() > queueMaxBytes {
		t.Fatalf("size %d", fi.Size())
	}
}

// Many hooks at once (several tools, several sessions) must not lose
// events, however slow the machine: an append that cannot get the lock in
// time spools its event, and the next locked access merges it.
func TestQueueConcurrentAppends(t *testing.T) {
	dir := t.TempDir()
	const n = 40
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := QueueAppend(dir, ev(i)); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if got := QueueLen(dir); got != n {
		t.Fatalf("lost events: %d of %d", got, n)
	}
	qs := readQueueLocked(dir)
	if len(qs) != n {
		t.Fatalf("after merging: %d of %d", len(qs), n)
	}
	seen := map[time.Time]bool{}
	for _, q := range qs {
		if seen[q.E.At] {
			t.Fatalf("event %v twice", q.E.At)
		}
		seen[q.E.At] = true
	}
	if ents, _ := os.ReadDir(filepath.Join(dir, queueSpoolDir)); len(ents) != 0 {
		t.Fatalf("%d files left in queue.d", len(ents))
	}
}

// A lock held by another process (here: forever, as far as the hook can
// tell) delays nothing past queueLockWait and loses nothing.
func TestQueueAppendSpoolsWhenLockBusy(t *testing.T) {
	dir := t.TempDir()
	if err := QueueAppend(dir, ev(0)); err != nil {
		t.Fatal(err)
	}
	unlock, err := acquireLock(filepath.Join(dir, queueLock), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{3, 1, 2} {
		start := time.Now()
		if err := QueueAppend(dir, ev(i)); err != nil {
			t.Fatal(err)
		}
		if d := time.Since(start); d > queueLockWait+time.Second {
			t.Fatalf("append waited %v", d)
		}
	}
	if n := QueueLen(dir); n != 4 {
		t.Fatalf("status counts %d, want 4", n)
	}
	// A spool file whose event is already in the queue (a merge that
	// stopped before removing it) is not added twice.
	first := readQueue(dir)[0]
	b, _ := json.Marshal(first)
	os.WriteFile(filepath.Join(dir, queueSpoolDir, first.ID+".json"), b, 0o600)
	os.WriteFile(filepath.Join(dir, queueSpoolDir, "junk.json"), []byte("{"), 0o600)
	unlock()

	if err := QueueAppend(dir, ev(4)); err != nil {
		t.Fatal(err)
	}
	qs := readQueue(dir)
	if len(qs) != 5 {
		t.Fatalf("queue has %d events, want 5", len(qs))
	}
	for i, q := range qs {
		if !q.E.At.Equal(ev(i).At) {
			t.Fatalf("event %d is %v, want time order", i, q.E.At)
		}
	}
	if ents, _ := os.ReadDir(filepath.Join(dir, queueSpoolDir)); len(ents) != 0 {
		t.Fatalf("%d files left in queue.d", len(ents))
	}
}

// queue.d is capped like the queue: a lock that never frees cannot fill
// the disk.
func TestQueueSpoolCap(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < queueMaxEvents; i++ {
		if err := spoolEvent(dir, queued{ID: newID(), E: ev(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := spoolEvent(dir, queued{ID: newID(), E: ev(0)}); !errors.Is(err, errSpoolFull) {
		t.Fatalf("got %v, want errSpoolFull", err)
	}
	queueClear(dir)
	if n := QueueLen(dir); n != 0 {
		t.Fatalf("after clear: %d", n)
	}
}

func TestQueueSkipsCorruptLines(t *testing.T) {
	dir := t.TempDir()
	_ = QueueAppend(dir, ev(1))
	f, _ := os.OpenFile(filepath.Join(dir, queueFile), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("{garbage\n{\"id\":\"x\",\"e\":{\"session\":\"bad\"}}\n")
	f.Close()
	_ = QueueAppend(dir, ev(2))
	if n := QueueLen(dir); n != 2 {
		t.Fatalf("got %d", n)
	}
}

func TestStaleLockIsBroken(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.lock")
	_ = os.WriteFile(p, []byte("1\n"), 0o600)
	old := time.Now().Add(-time.Minute)
	_ = os.Chtimes(p, old, old)
	unlock, err := acquireLock(p, 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	// A fresh lock is respected.
	unlock, _ = acquireLock(p, time.Second)
	if _, err := acquireLock(p, 50*time.Millisecond); err != errLockTimeout {
		t.Fatalf("want timeout, got %v", err)
	}
	unlock()
}

func TestChunkLimits(t *testing.T) {
	var qs []queued
	for i := 0; i < 450; i++ {
		qs = append(qs, queued{ID: newID(), E: ev(i)})
	}
	cs := chunk(qs)
	if len(cs) != 3 || len(cs[0]) != protocol.MaxBatchEvents || len(cs[2]) != 50 {
		t.Fatalf("chunks %d", len(cs))
	}
}
