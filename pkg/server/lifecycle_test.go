package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// serverGoroutines lists the stacks of live goroutines running this
// package's code (loops, stream handlers), the test's own excluded.
func serverGoroutines() []string {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	var out []string
	for _, g := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(g, "branchwall/pkg/server.(*Server)") || strings.Contains(g, "branchwall/pkg/server.(*stateFile)") {
			if strings.Contains(g, "testing.tRunner") {
				continue
			}
			out = append(out, g)
		}
	}
	return out
}

// noLeaks waits up to 2 s for every server goroutine to end.
func noLeaks(t *testing.T) {
	t.Helper()
	var left []string
	for range 200 {
		if left = serverGoroutines(); len(left) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%d server goroutines still running:\n%s", len(left), strings.Join(left, "\n\n"))
}

// countingSource records whether the server is still subscribed.
type countingSource struct {
	fakeSource
	subscribed atomic.Int32
}

func (c *countingSource) Subscribe(func(string, *protocol.TickerEvent)) func() {
	c.subscribed.Add(1)
	var once atomic.Bool
	return func() {
		if once.CompareAndSwap(false, true) {
			c.subscribed.Add(-1)
		}
	}
}

func TestCloseEndsStreamsAndLoops(t *testing.T) {
	noLeaks(t) // nothing left over from earlier tests
	st, err := openTestStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src := &countingSource{}
	srv, err := New(Options{Store: st, Source: src, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	if src.subscribed.Load() != 1 {
		t.Fatal("not subscribed to the source")
	}
	srv.Start(context.Background())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ch1, _ := openStream(t, ts.URL+"/api/v1/stream")
	ch2, _ := openStream(t, ts.URL+"/api/v1/stream")
	next(t, ch1)
	next(t, ch2)
	if len(serverGoroutines()) == 0 {
		t.Fatal("the leak check sees no server goroutines while running")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Close(ctx); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []chan string{ch1, ch2} {
		select {
		case _, ok := <-ch:
			for ok {
				_, ok = <-ch
			}
		case <-time.After(5 * time.Second):
			t.Fatal("stream still open after Close")
		}
	}
	select {
	case <-srv.Done():
	default:
		t.Fatal("Done not closed after Close returned")
	}
	if src.subscribed.Load() != 0 {
		t.Fatal("still subscribed to the source after Close")
	}
	if resp, _ := httptestGet(ts.URL + "/api/v1/stream"); resp != 503 {
		t.Fatalf("new stream after Close: %d, want 503", resp)
	}
	if err := srv.Close(ctx); err != nil { // twice is fine
		t.Fatal(err)
	}
	noLeaks(t)
}

func TestStartContextEndStopsServer(t *testing.T) {
	f := newFixture(t, nil)
	ch, _ := openStream(t, f.ts.URL+"/api/v1/stream")
	next(t, ch)
	ctx, cancel := context.WithCancel(context.Background())
	srv, err := New(Options{Store: f.store, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	srv.Start(ctx)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	ch2, _ := openStream(t, ts.URL+"/api/v1/stream")
	next(t, ch2)
	cancel()
	select {
	case <-srv.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done not closed after Start's context ended")
	}
	for range ch2 {
	}
	// The fixture's own server is untouched.
	f.do("POST", "/api/v1/events", f.token, batchJSON(eventJSON("tool", f.clk.Now(), `,"repo":"github.com/acme/app"`)))
	next(t, ch) // the other server's stream still works
}

func TestCloseWithoutStart(t *testing.T) {
	srv, err := New(Options{Config: Config{StateFile: t.TempDir() + "/state.json"}, Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Close(ctx); err != nil {
		t.Fatal(err)
	}
	srv.Start(context.Background()) // after Close: nothing starts
	<-srv.Done()
	noLeaks(t)
}

func httptestGet(url string) (int, error) {
	resp, err := http.Get(url)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}
