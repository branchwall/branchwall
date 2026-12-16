package agent

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// The queue is a JSONL file of events not yet accepted by the server, oldest
// first. Every hook run appends its event here, and the sender removes what
// the server accepted. Writers take queue.lock and replace the file by
// rename, so concurrent hook processes never interleave partial lines.
//
// Several tools (or several sessions of one) often fire hooks at the same
// moment, and each locked append reads and rewrites the whole file. A hook
// must stay fast, but must not drop its event either: when the lock stays
// busy for queueLockWait, the event goes into its own file in queue.d/
// (created by rename, no lock needed), and the next locked writer or
// reader moves those files into queue.jsonl, in time order.

const (
	queueMaxEvents = 500
	queueMaxBytes  = 1 << 20
	queueLockWait  = 250 * time.Millisecond
	queueSpoolDir  = "queue.d"
)

var errSpoolFull = errors.New("queue.d is full")

type queued struct {
	ID string         `json:"id"`
	E  protocol.Event `json:"e"`
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func readQueue(dir string) []queued {
	b, err := os.ReadFile(filepath.Join(dir, queueFile))
	if err != nil {
		return nil
	}
	var out []queued
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), queueMaxBytes)
	for sc.Scan() {
		var q queued
		if json.Unmarshal(sc.Bytes(), &q) == nil && q.ID != "" && q.E.Validate() == nil {
			out = append(out, q)
		}
	}
	return out
}

// writeQueue trims to the caps (dropping the oldest) and replaces the file.
func writeQueue(dir string, qs []queued) error {
	lines := make([][]byte, len(qs))
	total := 0
	for i, q := range qs {
		b, _ := json.Marshal(q)
		lines[i] = append(b, '\n')
		total += len(lines[i])
	}
	start := 0
	for len(lines)-start > queueMaxEvents || total > queueMaxBytes {
		total -= len(lines[start])
		start++
	}
	path := filepath.Join(dir, queueFile)
	if start == len(lines) {
		err := os.Remove(path)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return writeFileAtomicNoSync(path, bytes.Join(lines[start:], nil), 0o600)
}

// QueueAppend adds one event. It waits at most queueLockWait for the lock;
// after that the event is spooled to queue.d/ instead, so it is not lost.
func QueueAppend(dir string, e protocol.Event) error {
	q := queued{ID: newID(), E: e}
	unlock, err := acquireLock(filepath.Join(dir, queueLock), queueLockWait)
	if errors.Is(err, errLockTimeout) {
		return spoolEvent(dir, q)
	}
	if err != nil {
		return err
	}
	defer unlock()
	qs, spooled := readQueueAndSpool(dir)
	qs = append(qs, q)
	if len(spooled) > 0 {
		sortByTime(qs) // spooled events may be newer than this one
	}
	if err := writeQueue(dir, qs); err != nil {
		return err
	}
	removeSpooled(spooled)
	return nil
}

// queueRemove deletes the entries with the given ids (the ones just sent).
func queueRemove(dir string, ids map[string]bool) error {
	unlock, err := acquireLock(filepath.Join(dir, queueLock), 2*time.Second)
	if err != nil {
		return err
	}
	defer unlock()
	qs, spooled := readQueueAndSpool(dir)
	var keep []queued
	for _, q := range qs {
		if !ids[q.ID] {
			keep = append(keep, q)
		}
	}
	if err := writeQueue(dir, keep); err != nil {
		return err
	}
	removeSpooled(spooled)
	return nil
}

// readQueueMerged reads the queue with any spooled events moved into it.
// The caller holds the queue lock.
func readQueueMerged(dir string) []queued {
	qs, spooled := readQueueAndSpool(dir)
	if len(spooled) > 0 && writeQueue(dir, qs) == nil {
		removeSpooled(spooled)
	}
	return qs
}

func queueClear(dir string) {
	_ = os.Remove(filepath.Join(dir, queueFile))
	_ = os.RemoveAll(filepath.Join(dir, queueSpoolDir))
}

// QueueLen is for status: the queue and the spooled events.
func QueueLen(dir string) int {
	n := len(readQueue(dir))
	ents, _ := os.ReadDir(filepath.Join(dir, queueSpoolDir))
	for _, e := range ents {
		if isSpoolName(e.Name()) {
			n++
		}
	}
	return n
}

// ---------------------------------------------------------------- queue.d

func isSpoolName(name string) bool {
	return strings.HasSuffix(name, ".json") && !strings.HasPrefix(name, ".")
}

// spoolEvent writes one event to queue.d/<id>.json, without the lock: the
// file appears whole (temp file, then rename) and its name is unique.
func spoolEvent(dir string, q queued) error {
	sd := filepath.Join(dir, queueSpoolDir)
	if err := os.MkdirAll(sd, 0o700); err != nil {
		return err
	}
	if ents, err := os.ReadDir(sd); err == nil && len(ents) >= queueMaxEvents {
		return errSpoolFull // the queue's own cap; something holds the lock for good
	}
	b, err := json.Marshal(q)
	if err != nil {
		return err
	}
	return writeFileAtomicNoSync(filepath.Join(sd, q.ID+".json"), append(b, '\n'), 0o600)
}

// readQueueAndSpool returns the queue with the spooled events merged in
// (each once, in time order) and the spool files they came from, to remove
// once the merged queue is written. The caller holds the queue lock.
func readQueueAndSpool(dir string) ([]queued, []string) {
	qs := readQueue(dir)
	sd := filepath.Join(dir, queueSpoolDir)
	ents, err := os.ReadDir(sd)
	if err != nil || len(ents) == 0 {
		return qs, nil
	}
	have := make(map[string]bool, len(qs))
	for _, q := range qs {
		have[q.ID] = true
	}
	var files []string
	added := false
	for _, e := range ents {
		if !isSpoolName(e.Name()) {
			continue
		}
		p := filepath.Join(sd, e.Name())
		files = append(files, p) // unreadable or invalid ones are removed too
		b, err := readSmall(p)
		if err != nil {
			continue
		}
		var q queued
		if json.Unmarshal(b, &q) == nil && q.ID != "" && q.E.Validate() == nil && !have[q.ID] {
			have[q.ID] = true
			qs = append(qs, q)
			added = true
		}
	}
	if added {
		sortByTime(qs)
	}
	return qs, files
}

// sortByTime orders events by their time, keeping the order of equal ones.
func sortByTime(qs []queued) {
	sort.SliceStable(qs, func(i, j int) bool { return qs[i].E.At.Before(qs[j].E.At) })
}

func removeSpooled(files []string) {
	for _, p := range files {
		_ = os.Remove(p)
	}
}
