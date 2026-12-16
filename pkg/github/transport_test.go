package github

import (
	"context"
	"net/http"
	"reflect"
	"sync"
	"testing"
)

func TestSharedHTTPClientDefault(t *testing.T) {
	a, err := New(Config{Token: "x"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := New(Config{Token: "y"})
	if err != nil {
		t.Fatal(err)
	}
	if a.cfg.HTTPClient != SharedHTTPClient() || b.cfg.HTTPClient != a.cfg.HTTPClient {
		t.Fatal("sources without an HTTPClient do not share the default client")
	}
	tr, ok := SharedHTTPClient().Transport.(*http.Transport)
	if !ok || tr.MaxIdleConnsPerHost != sharedIdleConns || SharedHTTPClient().Timeout != requestTimeout {
		t.Fatalf("shared client: %#v", SharedHTTPClient())
	}
	if http.DefaultTransport.(*http.Transport).MaxIdleConnsPerHost == sharedIdleConns {
		t.Fatal("NewTransport changed http.DefaultTransport")
	}
}

// TestManySourcesShareOneClient: sources sharing one http.Client and
// transport sync concurrently (run with -race), each with its own ETag
// cache, and every one gets the right picture, then all-304 resyncs.
func TestManySourcesShareOneClient(t *testing.T) {
	f := newFake(t)
	hc := &http.Client{Transport: NewTransport(8)}
	const n = 16
	srcs := make([]*Source, n)
	for i := range srcs {
		s := newTestSource(t, f, &clock{t: testNow})
		s.c.hc = hc
		s.SetRepos([]string{widgets})
		srcs[i] = s
	}
	want := expectedWidgets()
	for round := range 2 {
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i, s := range srcs {
			wg.Add(1)
			go func() { defer wg.Done(); errs[i] = s.syncRepo(context.Background(), widgets) }()
		}
		wg.Wait()
		for i, s := range srcs {
			if errs[i] != nil {
				t.Fatalf("round %d source %d: %v", round, i, errs[i])
			}
			got, _ := s.Snapshot(widgets)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("round %d source %d: wrong picture\n got: %s\nwant: %s", round, i, jsonOf(got), jsonOf(want))
			}
			if s.rebuildCount() != 1 {
				t.Errorf("round %d source %d: %d rebuilds, want 1", round, i, s.rebuildCount())
			}
		}
	}
}
