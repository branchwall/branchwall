package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// handlerTransport serves requests with the fake's handler in-process, so
// a benchmark measures the source rather than loopback sockets.
type handlerTransport struct{ f *fakeGitHub }

func (t handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	t.f.serve(rec, r)
	return rec.Result(), nil
}

// BenchmarkSyncUnchangedRepo is one resync of the widgets fixture repo when
// GitHub has nothing new: every answer is a 304.
func BenchmarkSyncUnchangedRepo(b *testing.B) {
	f := newFake(b)
	s := newTestSource(b, f, &clock{t: testNow})
	s.c.hc = &http.Client{Transport: handlerTransport{f}}
	s.SetRepos([]string{"github.com/acme/widgets"})
	ctx := context.Background()
	if err := s.syncRepo(ctx, "github.com/acme/widgets"); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := s.syncRepo(ctx, "github.com/acme/widgets"); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(f.totalHits())/float64(b.N+1), "requests/op")
}
