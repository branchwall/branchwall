package server

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// recordHandler keeps every record at Debug and above.
type recordHandler struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (h *recordHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *recordHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	h.recs = append(h.recs, r)
	h.mu.Unlock()
	return nil
}
func (h *recordHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordHandler) WithGroup(string) slog.Handler      { return h }

// levels returns path -> level of each "http" record.
func (h *recordHandler) levels() map[string]slog.Level {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]slog.Level{}
	for _, r := range h.recs {
		if r.Message != "http" {
			continue
		}
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "path" {
				out[a.Value.String()] = r.Level
			}
			return true
		})
	}
	return out
}

func TestRequestLogLevels(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/healthz", r.URL.Path == "/ok":
			w.Write([]byte("ok"))
		case r.URL.Path == "/empty": // writes nothing: an implicit 200
		case r.URL.Path == "/accepted":
			w.WriteHeader(http.StatusAccepted)
		case r.URL.Path == "/slow":
			time.Sleep(30 * time.Millisecond)
			w.Write([]byte("ok"))
		case r.URL.Path == "/notmod":
			w.WriteHeader(http.StatusNotModified)
		case strings.HasPrefix(r.URL.Path, "/err"):
			http.Error(w, "nope", http.StatusUnauthorized)
		default:
			http.NotFound(w, r)
		}
	})
	paths := []string{"/healthz", "/ok", "/empty", "/accepted", "/slow", "/notmod", "/err", "/missing"}
	for _, tc := range []struct {
		mode string
		want map[string]slog.Level
	}{
		{RequestLogAll, map[string]slog.Level{"/ok": slog.LevelInfo, "/empty": slog.LevelInfo, "/accepted": slog.LevelInfo,
			"/slow": slog.LevelInfo, "/notmod": slog.LevelInfo, "/err": slog.LevelInfo, "/missing": slog.LevelInfo}},
		{"", map[string]slog.Level{"/ok": slog.LevelInfo, "/empty": slog.LevelInfo, "/accepted": slog.LevelInfo,
			"/slow": slog.LevelInfo, "/notmod": slog.LevelInfo, "/err": slog.LevelInfo, "/missing": slog.LevelInfo}},
		{RequestLogQuiet, map[string]slog.Level{"/ok": slog.LevelDebug, "/empty": slog.LevelDebug, "/accepted": slog.LevelDebug,
			"/slow": slog.LevelInfo, "/notmod": slog.LevelInfo, "/err": slog.LevelInfo, "/missing": slog.LevelInfo}},
	} {
		rec := &recordHandler{}
		s := &Server{cfg: Config{RequestLog: tc.mode}, log: slog.New(rec), slowRequest: 20 * time.Millisecond}
		h := s.logRequests(handler)
		for _, p := range paths {
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, p, nil))
		}
		got := rec.levels()
		if len(got) != len(tc.want) {
			t.Errorf("mode %q: logged %v, want %v", tc.mode, got, tc.want)
		}
		for p, lv := range tc.want {
			if l, ok := got[p]; !ok || l != lv {
				t.Errorf("mode %q: %s logged at %v (logged: %v), want %v", tc.mode, p, l, ok, lv)
			}
		}
	}
}

// TestRequestLogQuietSkipsDisabledLevel: with quiet logging and a handler
// at Info, routine requests produce no record at all.
func TestRequestLogQuietSkipsDisabledLevel(t *testing.T) {
	var b strings.Builder
	s := &Server{cfg: Config{RequestLog: RequestLogQuiet}, log: slog.New(slog.NewTextHandler(&b, nil)), slowRequest: time.Second}
	h := s.logRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusAccepted) }))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/v1/events", nil))
	if b.Len() != 0 {
		t.Fatalf("routine request logged at Info: %s", b.String())
	}
}

func TestParseConfigRequestLog(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	c, err := ParseConfig(nil, env(nil), &strings.Builder{})
	if err != nil || c.RequestLog != RequestLogAll {
		t.Fatalf("default: %q, %v", c.RequestLog, err)
	}
	c, err = ParseConfig(nil, env(map[string]string{"BRANCHWALL_REQUEST_LOG": "quiet"}), &strings.Builder{})
	if err != nil || c.RequestLog != RequestLogQuiet {
		t.Fatalf("env: %q, %v", c.RequestLog, err)
	}
	if _, err := ParseConfig([]string{"--request-log", "loud"}, env(nil), &strings.Builder{}); err == nil {
		t.Fatal("bad mode accepted")
	}
}
