package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// stateFile serves a JSON file as the State (roadmap step 1). The file is
// served as is (compacted), so fields the TV page understands but this
// server's types lack still get through. A file that does not decode into
// protocol.State is logged and the last good copy is kept.
type stateFile struct {
	path string
	log  *slog.Logger

	mu      sync.Mutex
	good    []byte
	modTime time.Time
	size    int64
}

var emptyState = func() []byte {
	b, _ := json.Marshal(protocol.State{
		V: protocol.Version, Display: DefaultDisplay(), People: map[string]protocol.Person{},
		Repos: []protocol.RepoView{}, OddJobs: []protocol.Session{}, Events: []protocol.TickerEvent{},
	})
	return b
}()

func (f *stateFile) current() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.good == nil {
		return emptyState
	}
	return f.good
}

// load reads and validates the file unconditionally.
func (f *stateFile) load() error {
	fi, err := os.Stat(f.path)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(f.path)
	f.mu.Lock()
	f.modTime, f.size = fi.ModTime(), fi.Size()
	f.mu.Unlock()
	if err != nil {
		return err
	}
	b, err := validateStateJSON(raw, f.log)
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.good = b
	f.mu.Unlock()
	return nil
}

func validateStateJSON(raw []byte, log *slog.Logger) ([]byte, error) {
	var st protocol.State
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("not a State: %w", err)
	}
	if st.V != protocol.Version {
		return nil, fmt.Errorf("state v=%d, want %d", st.V, protocol.Version)
	}
	// Unknown fields are allowed through but worth a note.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&protocol.State{}); err != nil && log != nil {
		log.Warn("state file has fields the server does not know; serving them anyway", "err", err)
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// poll checks the file's mtime and size every interval and reloads on change.
func (f *stateFile) poll(ctx context.Context, every time.Duration, changed func()) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		fi, err := os.Stat(f.path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				f.log.Warn("state file", "err", err)
			}
			continue
		}
		f.mu.Lock()
		same := fi.ModTime().Equal(f.modTime) && fi.Size() == f.size
		f.mu.Unlock()
		if same {
			continue
		}
		if err := f.load(); err != nil {
			f.log.Warn("state file rejected; keeping the last good copy", "path", f.path, "err", err)
			continue
		}
		f.log.Info("state file reloaded", "path", f.path)
		changed()
	}
}
