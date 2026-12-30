package server

import (
	"context"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// defaultRecordEvery is Options.RecordEvery when it is not set.
const defaultRecordEvery = 10 * time.Second

// StateRecorder is given the wall's state as it changes, so that an
// embedder can keep it, for example to show the wall later as it was
// (Options.Recorder). docs/embedding.md "Recording the wall" has the
// details.
type StateRecorder interface {
	// RecordState gets the state of all repos (never one view's), as a TV
	// would get it at this moment: the privacy settings and the team
	// policy are applied, and nothing they hide is in it.
	//
	// The server calls it from one goroutine of its own, one call at a
	// time, in the order the states were built: once when the server
	// starts, then after changes, waiting at least Options.RecordEvery
	// after one call returns before the next, and once more when the
	// server stops. Changes in between are collapsed into one call, with
	// the state as it is by then. A state may equal the one before it
	// except for GeneratedAt.
	//
	// A slow call never holds up the TVs, the agents or the admin API; it
	// only delays the next call. Close, however, waits for the last call
	// (until Close's own ctx ends), so put a time limit on slow work: ctx
	// carries the server's workspace (WorkspaceFrom) and, like a Store
	// call's, is never cancelled.
	//
	// st may be kept after the call returns, but it shares memory with the
	// server: neither it nor anything it points to may be changed.
	//
	// An error is logged and otherwise ignored: that state is not offered
	// again, and the next call has the whole state as usual.
	RecordState(ctx context.Context, st protocol.State) error
}

// recordLoop passes states to the recorder until ctx ends, then the last
// one. It has its own loop because broadcast builds only the states open
// streams show, and must not wait for a recorder.
func (s *Server) recordLoop(ctx context.Context) {
	defer s.record()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.recordDue:
		}
		s.record()
		t := time.NewTimer(s.recordEvery)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

func (s *Server) record() {
	if err := s.recorder.RecordState(s.ctx(), s.buildState()); err != nil {
		s.log.Error("record state", "err", err)
	}
}
