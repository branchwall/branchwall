package server

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// sseEvent is one event of a stream: its name ("message" when unnamed)
// and data.
type sseEvent struct{ name, data string }

// openSSE opens a stream with c and returns its events, pings left out;
// the channel closes when the stream ends.
func openSSE(t *testing.T, c *http.Client, url string) chan sseEvent {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		t.Fatalf("stream %s: %d", url, resp.StatusCode)
	}
	ch := make(chan sseEvent, 16)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		ev := sseEvent{name: "message"}
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				ev.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				ev.data = strings.TrimPrefix(line, "data: ")
			case line == "":
				if ev.name != "ping" {
					ch <- ev
				}
				ev = sseEvent{name: "message"}
			}
		}
	}()
	return ch
}

// nextEvent is the stream's next event; ok=false once it has ended.
func nextEvent(t *testing.T, ch chan sseEvent) (sseEvent, bool) {
	t.Helper()
	select {
	case ev, ok := <-ch:
		return ev, ok
	case <-time.After(5 * time.Second):
		t.Fatal("no stream event within 5 s")
	}
	panic("unreachable")
}

// wantState reads the stream's next event and wants a state.
func wantState(t *testing.T, ch chan sseEvent) {
	t.Helper()
	if ev, ok := nextEvent(t, ch); !ok || ev.name != "state" {
		t.Fatalf("got %q (open %v), want a state", ev.name, ok)
	}
}

// wantReplaced wants the stream to send "replaced" and then end.
func wantReplaced(t *testing.T, ch chan sseEvent) {
	t.Helper()
	for {
		ev, ok := nextEvent(t, ch)
		if !ok {
			t.Fatal("stream ended without a replaced event")
		}
		if ev.name == "replaced" {
			break
		}
		if ev.name != "state" { // a state published before the end may come first
			t.Fatalf("unexpected event %q", ev.name)
		}
	}
	if ev, ok := nextEvent(t, ch); ok {
		t.Fatalf("stream went on after replaced: %q", ev.name)
	}
}

// wantEndedQuietly wants the stream to end with no replaced event.
func wantEndedQuietly(t *testing.T, ch chan sseEvent) {
	t.Helper()
	for {
		ev, ok := nextEvent(t, ch)
		if !ok {
			return
		}
		if ev.name == "replaced" {
			t.Fatal("got replaced")
		}
	}
}

// wantOpen wants the stream to still deliver states.
func wantOpen(t *testing.T, f *fixture, chs ...chan sseEvent) {
	t.Helper()
	f.srv.settingsChanged()
	for _, ch := range chs {
		wantState(t, ch)
	}
}

func oneStreamFixture(t *testing.T, on bool, maxStreams int) (*fixture, *fakeDisplays) {
	t.Helper()
	d := newFakeDisplays(map[string]string{"a": "d1", "a2": "d1", "b": "d2"})
	f := newFixtureWith(t, nil, func(o *Options) {
		o.Displays = d
		o.Limits = Limits{OneStreamPerDisplay: on, MaxStreams: maxStreams}
	})
	return f, d
}

// TestOneStreamPerDisplay: a display's newer stream (the same credential
// or another of the same display, from the same address or not) ends its
// older one with "replaced"; other displays are left alone.
func TestOneStreamPerDisplay(t *testing.T) {
	f, _ := oneStreamFixture(t, true, 0)
	c := http.DefaultClient
	a1 := openSSE(t, c, f.ts.URL+"/api/v1/stream?key=a")
	wantState(t, a1)
	b := openSSE(t, c, f.ts.URL+"/api/v1/stream?key=b")
	wantState(t, b)

	a2 := openSSE(t, c, f.ts.URL+"/api/v1/stream?key=a")
	wantState(t, a2)
	wantReplaced(t, a1)

	// Another credential of the same display counts as the same display.
	a3 := openSSE(t, c, f.ts.URL+"/api/v1/stream?key=a2")
	wantState(t, a3)
	wantReplaced(t, a2)

	wantOpen(t, f, a3, b)
	if n := f.srv.hub.count(); n != 2 {
		t.Fatalf("live streams %d, want 2", n)
	}
	// DisconnectDisplay still ends a stream without "replaced".
	if n := f.srv.DisconnectDisplay("d2"); n != 1 {
		t.Fatalf("DisconnectDisplay ended %d", n)
	}
	wantEndedQuietly(t, b)
}

// TestOneStreamPerDisplayAtCap: at MaxStreams, a display that already
// holds a stream can still replace it; a new display gets 503.
func TestOneStreamPerDisplayAtCap(t *testing.T) {
	f, _ := oneStreamFixture(t, true, 1)
	a1 := openSSE(t, http.DefaultClient, f.ts.URL+"/api/v1/stream?key=a")
	wantState(t, a1)
	a2 := openSSE(t, http.DefaultClient, f.ts.URL+"/api/v1/stream?key=a")
	wantState(t, a2)
	wantReplaced(t, a1)
	if r, _ := f.do("GET", "/api/v1/stream?key=b", "", ""); r.StatusCode != 503 {
		t.Fatalf("another display past the cap: %d, want 503", r.StatusCode)
	}
	wantOpen(t, f, a2)
}

// TestOneStreamPerDisplayOff: without the limit a display may hold
// several streams (the old behaviour).
func TestOneStreamPerDisplayOff(t *testing.T) {
	f, _ := oneStreamFixture(t, false, 0)
	a1 := openSSE(t, http.DefaultClient, f.ts.URL+"/api/v1/stream?key=a")
	a2 := openSSE(t, http.DefaultClient, f.ts.URL+"/api/v1/stream?key=a")
	wantState(t, a1)
	wantState(t, a2)
	wantOpen(t, f, a1, a2)
	if n := f.srv.hub.count(); n != 2 {
		t.Fatalf("live streams %d, want 2", n)
	}
}

// TestOneStreamPerDisplayOthers: viewers that are not a display (a
// settings preview pass; a TV key without Displays) keep several streams.
func TestOneStreamPerDisplayOthers(t *testing.T) {
	f, _ := oneStreamFixture(t, true, 0)
	a := newAdmin(f)
	if code, _ := a.do("POST", "login", `{"password":"hunter2"}`, true); code != 204 {
		t.Fatal("login")
	}
	if code, _ := a.do("POST", "tv-pass", "", true); code != 204 {
		t.Fatal("tv-pass")
	}
	p1 := openSSE(t, a.c, f.ts.URL+"/api/v1/stream")
	p2 := openSSE(t, a.c, f.ts.URL+"/api/v1/stream")
	d1 := openSSE(t, http.DefaultClient, f.ts.URL+"/api/v1/stream?key=a")
	for _, ch := range []chan sseEvent{p1, p2, d1} {
		wantState(t, ch)
	}
	wantOpen(t, f, p1, p2, d1)

	// A TV key (no Displays): the limit has nothing to go by.
	k := newFixtureWith(t, func(c *Config) { c.TVKey = "secret-tv-key" }, func(o *Options) {
		o.Limits = Limits{OneStreamPerDisplay: true}
	})
	k1 := openSSE(t, http.DefaultClient, k.ts.URL+"/api/v1/stream?key=secret-tv-key")
	k2 := openSSE(t, http.DefaultClient, k.ts.URL+"/api/v1/stream?key=secret-tv-key")
	wantState(t, k1)
	wantState(t, k2)
	wantOpen(t, k, k1, k2)
}

// TestHubOnePerDisplayRace: many streams of one display subscribing at
// once leave exactly one live, and every other one ended as replaced.
func TestHubOnePerDisplayRace(t *testing.T) {
	h := newHub()
	const n = 50
	chs := make([]chan frame, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ch, err := h.subscribe(1000, fmt.Sprintf("client%d", i), "d1", "", 4, true)
			if err != nil {
				t.Error(err)
				return
			}
			chs[i] = ch
			h.publish(map[string][]byte{"": []byte("{}")}, []string{""})
		}()
		wg.Add(1)
		go func() { // another display alongside, left alone
			defer wg.Done()
			if i == 0 {
				if _, err := h.subscribe(1000, "other", "d2", "", 4, true); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	if c := h.count(); c != 2 {
		t.Fatalf("live %d, want 2 (one per display)", c)
	}
	live := 0
	for _, ch := range chs {
		if h.wasReplaced(ch) {
			continue
		}
		live++
	}
	if live != 1 {
		t.Fatalf("%d of d1's streams not replaced, want 1", live)
	}
	for _, ch := range chs {
		h.unsubscribe(ch)
	}
	if c := h.count(); c != 1 {
		t.Fatalf("live %d after unsubscribing d1, want 1", c)
	}
}
