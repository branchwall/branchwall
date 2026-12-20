package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"
)

// frame is one published state: its JSON and its sequence number, which
// counts publishes (the SSE event id; pings carry the latest, so a TV can
// tell when it missed one).
type frame struct {
	seq uint64
	b   []byte
}

// hub fans state snapshots out to SSE subscribers. Each subscriber holds at
// most one pending snapshot: a slow TV skips intermediate states rather than
// queueing them. close ends every subscription (their channels close) and
// refuses new ones; wait returns once every subscriber has unsubscribed.
//
// Subscriptions are counted per client (a rate key), so one client cannot
// take every slot: past its own limit, its oldest stream is closed to make
// room for the new one (a TV that reloads replaces its old stream). With
// onePerDisplay, a display's new stream also replaces its live one, from
// whatever address (Limits.OneStreamPerDisplay).
type hub struct {
	mu       sync.Mutex
	seq      uint64 // publishes so far
	subs     map[chan frame]*sub
	byClient map[string][]chan frame // live subscriptions per client, oldest first
	closed   bool
	open     sync.WaitGroup // one per subscription not yet unsubscribed
}

// sub is one subscription. Once ended (its client's newer streams took its
// place, or the hub closed) its channel is closed and it gets no more
// frames, but it stays in subs until its handler unsubscribes.
type sub struct {
	client   string
	display  string // the Displays ID, "" without Displays
	view     string // the view it shows (viewKey), "" for all repos
	ended    bool
	replaced bool // ended by a newer stream of the same display
}

func newHub() *hub { return &hub{subs: map[chan frame]*sub{}, byClient: map[string][]chan frame{}} }

var (
	errHubFull   = errors.New("too many streams")
	errHubClosed = errors.New("server is shutting down")
)

// subscribe returns a new subscription for client (from display, "" when
// none) to the states of view ("" for all repos), or errHubFull when max subscribers are already connected, or
// errHubClosed after close. When onePerDisplay is set and display is not
// "", that display's live streams are ended first, marked replaced. When
// client already has perClient (> 0) live streams, its oldest is ended
// first.
func (h *hub) subscribe(max int, client, display, view string, perClient int, onePerDisplay bool) (chan frame, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, errHubClosed
	}
	if onePerDisplay && display != "" {
		for ch, sb := range h.subs {
			if sb.display == display && !sb.ended {
				sb.replaced = true
				h.end(ch)
			}
		}
	}
	for perClient > 0 && len(h.byClient[client]) >= perClient {
		h.end(h.byClient[client][0])
	}
	if h.live() >= max {
		return nil, errHubFull
	}
	ch := make(chan frame, 1)
	h.subs[ch] = &sub{client: client, display: display, view: view}
	h.byClient[client] = append(h.byClient[client], ch)
	h.open.Add(1)
	return ch, nil
}

// end closes a live subscription's channel, which ends its stream, and
// takes it off its client's list. Must be called with h.mu held.
func (h *hub) end(ch chan frame) {
	sb := h.subs[ch]
	if sb == nil || sb.ended {
		return
	}
	sb.ended = true
	close(ch)
	h.forget(ch, sb.client)
}

// forget takes ch off its client's list. Must be called with h.mu held.
func (h *hub) forget(ch chan frame, client string) {
	list := h.byClient[client]
	for i, c := range list {
		if c == ch {
			list = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(h.byClient, client)
	} else {
		h.byClient[client] = list
	}
}

// live is the number of subscriptions not ended. Must be called with h.mu held.
func (h *hub) live() int {
	n := 0
	for _, l := range h.byClient {
		n += len(l)
	}
	return n
}

func (h *hub) unsubscribe(ch chan frame) {
	h.mu.Lock()
	if sb, ok := h.subs[ch]; ok {
		if !sb.ended {
			h.forget(ch, sb.client)
		}
		delete(h.subs, ch)
		h.open.Done()
	}
	h.mu.Unlock()
}

// wasReplaced reports whether ch was ended by a newer stream of its display.
func (h *hub) wasReplaced(ch chan frame) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	sb := h.subs[ch]
	return sb != nil && sb.replaced
}

// count is the number of live subscriptions.
func (h *hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.live()
}

// views returns the views the live subscriptions show, each once, in
// order ("" for all repos first).
func (h *hub) views() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, sb := range h.subs {
		if !sb.ended && !seen[sb.view] {
			seen[sb.view] = true
			out = append(out, sb.view)
		}
	}
	slices.Sort(out)
	return out
}

// publish sends each live subscription its view's state from frames,
// under one new sequence number. A subscription whose view is not in
// frames gets nothing; publish reports whether one of those has a view
// that is not in built either (it subscribed after the caller asked for
// views), so the caller can publish again with it.
func (h *hub) publish(frames map[string][]byte, built []string) (missed bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	h.seq++
	for ch, sb := range h.subs {
		if sb.ended {
			continue
		}
		b, ok := frames[sb.view]
		if !ok {
			if !slices.Contains(built, sb.view) {
				missed = true
			}
			continue
		}
		select { // drop the stale pending snapshot, if any
		case <-ch:
		default:
		}
		ch <- frame{h.seq, b}
	}
	return missed
}

// endDisplay ends the live subscriptions of one display and returns how
// many it ended.
func (h *hub) endDisplay(display string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for ch, sb := range h.subs {
		if sb.display == display && !sb.ended {
			h.end(ch)
			n++
		}
	}
	return n
}

// current is the number of publishes so far.
func (h *hub) current() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.seq
}

// close closes every subscriber's channel, which ends its stream.
func (h *hub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	for ch := range h.subs {
		h.end(ch)
	}
}

// wait blocks until every subscription has been unsubscribed. Call it only
// after close, so no new ones can start.
func (h *hub) wait() { h.open.Wait() }

// stateJSON is the current State of a view ("" for all repos; see
// viewKey) as compact single-line JSON. Each view in use keeps its own
// encoder, so its unchanged parts are reused; a view that does not exist
// has none.
func (s *Server) stateJSON(view string) ([]byte, error) {
	s.builds.Add(1)
	if s.stateFile != nil {
		if view == "" {
			return s.stateFile.current(), nil
		}
		return json.Marshal(s.unknownViewState(view)) // no views in state-file mode
	}
	st := s.buildView(view)
	if view == "" {
		return s.enc.encode(st)
	}
	if _, ok := s.snap.Load().views[view]; !ok {
		return json.Marshal(st)
	}
	s.encMu.Lock()
	if s.encs == nil {
		s.encs = map[string]*stateEncoder{}
	}
	e := s.encs[view]
	if e == nil {
		e = &stateEncoder{}
		s.encs[view] = e
	}
	s.encMu.Unlock()
	return e.encode(st)
}

// keepEncoders drops the encoders of views no stream shows any more.
func (s *Server) keepEncoders(views []string) {
	s.encMu.Lock()
	defer s.encMu.Unlock()
	for v := range s.encs {
		if !slices.Contains(views, v) {
			delete(s.encs, v)
		}
	}
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	b, err := s.stateJSON(requestView(tvAccessFrom(r.Context()), r.URL.Query().Get("view")))
	if err != nil {
		httpError(w, http.StatusInternalServerError, "could not build state")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	access := tvAccessFrom(r.Context())
	view := requestView(access, r.URL.Query().Get("view"))
	ch, err := s.hub.subscribe(s.maxStreams, rateKey(ClientIP(r)), access.display, view, s.limits.MaxStreamsPerClient, s.limits.OneStreamPerDisplay)
	if err != nil {
		w.Header().Set("Retry-After", "30")
		httpError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	defer s.hub.unsubscribe(ch)

	rc := http.NewResponseController(w)
	// Streams outlive the server's read timeout; clear it for this request.
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	send := func(seq uint64, b []byte) bool {
		var buf bytes.Buffer
		buf.Grow(len(b) + 48)
		fmt.Fprintf(&buf, "event: state\nid: %d\ndata: ", seq)
		buf.Write(b) // compact JSON: never contains a newline
		buf.WriteString("\n\n")
		if _, err := w.Write(buf.Bytes()); err != nil {
			return false
		}
		return rc.Flush() == nil
	}

	// Subscribed before building, so no change can slip between the two;
	// a publish after this read of the sequence is also queued in ch.
	seq := s.hub.current()
	b, err := s.stateJSON(view)
	if err != nil || !send(seq, b) {
		return
	}
	ping := time.NewTicker(s.pingEvery)
	defer ping.Stop()
	// With Displays, the credential is checked again now and then, so a
	// display revoked where DisconnectDisplay can't reach (another
	// process) loses its stream too. A failed lookup keeps it open.
	var recheck <-chan time.Time
	if s.displays != nil && access.credential != "" {
		t := time.NewTicker(s.recheck)
		defer t.Stop()
		recheck = t.C
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-recheck:
			now, ok, err := s.checkTV(r.Context(), access.credential)
			if err == nil && (!ok || now.assigned && now.view != access.view) {
				// Revoked, or the embedder gave the display another
				// view: the TV reconnects (and gets it) or gets 401.
				return
			}
		case fr, ok := <-ch:
			if !ok {
				// Closed: the server is shutting down, the display was
				// disconnected, or a newer stream took this one's place.
				// That last one is told, so the TV backs off instead of
				// reconnecting at once and knocking the other off in turn.
				if s.hub.wasReplaced(ch) {
					if _, err := io.WriteString(w, "event: replaced\ndata: {}\n\n"); err == nil {
						_ = rc.Flush()
					}
				}
				return
			}
			if !send(fr.seq, fr.b) {
				return
			}
		case <-ping.C:
			// A named event, so the TV can tell a quiet but live stream from
			// a stuck one (seq: the latest state's id; a TV that has an
			// older one missed it) and compare clocks. Pages that do not
			// listen for "ping" (older TVs) ignore it, as they ignored the
			// comment that was here before.
			if _, err := fmt.Fprintf(w, "event: ping\ndata: {\"t\":%q,\"seq\":%d}\n\n", s.now().UTC().Format(time.RFC3339Nano), s.hub.current()); err != nil {
				return
			}
			if rc.Flush() != nil {
				return
			}
		}
	}
}
