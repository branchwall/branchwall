package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Handler returns the server's HTTP routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.agentRoutes(mux)

	// TV, read-only. Guarded only when a TV key is configured.
	mux.Handle("GET /api/v1/state", s.tvGuard(http.HandlerFunc(s.handleState)))
	mux.Handle("GET /api/v1/stream", s.tvGuard(http.HandlerFunc(s.handleStream)))

	// Art pack files: the TV's, so behind the same TV credential check as
	// the state (not the TV page's, which may redirect to pairing).
	mux.Handle("GET /packs/{id}/{file}", s.tvGuard(http.HandlerFunc(s.servePackFile)))

	s.adminRoutes(mux)
	s.staticRoutes(mux)
	return s.withClientIP(s.logRequests(securityHeaders(s.hostGuard(s.withWorkspace(mux)))))
}

// PublicHandler serves only what machines outside the private network need:
// the agent API, join codes, the install scripts, the GitHub webhook and
// /healthz. Nothing that shows names
// (TV page, state, stream) and no settings. Used for --public-listen.
func (s *Server) PublicHandler() http.Handler {
	mux := http.NewServeMux()
	s.agentRoutes(mux)
	return s.withClientIP(s.logRequests(securityHeaders(s.withWorkspace(mux))))
}

// agentRoutes registers /healthz, the agent API, join and install-script
// routes, and the GitHub webhook.
func (s *Server) agentRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "ok")
	})

	// Agent API.
	mux.HandleFunc("POST /api/v1/events", s.agent(s.handleEvents))
	mux.HandleFunc("GET /api/v1/repos", s.agent(s.handleRepos))
	mux.HandleFunc("GET /api/v1/whoami", s.agent(s.handleWhoami))
	mux.HandleFunc("GET /api/v1/agent/update", s.agent(s.handleAgentUpdate))
	// Release files: public, the binaries are not secret (and signed).
	mux.HandleFunc("GET /api/v1/agent/download/{version}/{asset}", s.handleAgentDownload)
	s.onboardingRoutes(mux) // POST /api/v1/join, GET /install.sh, /install.ps1

	mux.HandleFunc("POST /github/webhook", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case s.stateFile != nil:
			httpError(w, http.StatusServiceUnavailable, "state-file mode: GitHub is off")
		case s.webhook == nil:
			httpError(w, http.StatusNotFound, "GitHub webhooks are not configured")
		case s.hookFails.blocked(rateKey(ClientIP(r))):
			// Too many bad signatures from here: refuse before reading the body.
			w.Header().Set("Retry-After", "60")
			httpError(w, http.StatusTooManyRequests, "too many failed webhook deliveries; wait a minute")
		default:
			sw := &statusWriter{ResponseWriter: w}
			s.webhook.ServeHTTP(sw, r)
			if sw.status == http.StatusUnauthorized {
				s.hookFails.allow(rateKey(ClientIP(r)))
			}
		}
	})
}

// staticRoutes registers the TV and settings pages, the shared /ui/ files
// and the / redirect.
func (s *Server) staticRoutes(mux *http.ServeMux) {
	if s.static != nil {
		st := newStatic(s.static, s.log)
		guarded := s.tvGuardPage(st, true)
		mux.Handle("GET /tv/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Scripts hold drawing code only, no names or state, and the
			// settings page loads the worker sprites from here for its previews.
			// The fonts (fonts/*.woff2, the Ledger style's) are public files too.
			if strings.HasSuffix(r.URL.Path, ".js") || (strings.HasPrefix(r.URL.Path, "/tv/fonts/") && strings.HasSuffix(r.URL.Path, ".woff2")) {
				st.ServeHTTP(w, r)
				return
			}
			guarded.ServeHTTP(w, r)
		}))
		mux.Handle("GET /settings/", st)
		// The shared style sheet and mark of every Branchwall page.
		mux.Handle("GET /ui/", st)
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		target := "/tv/"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery // keeps ?key=
		}
		http.Redirect(w, r, target, http.StatusFound)
	})
}

// withWorkspace puts the server's workspace in every request's context.
func (s *Server) withWorkspace(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(WithWorkspace(r.Context(), s.ws)))
	})
}

// settingsCSP is the settings page's content security policy: its own
// scripts, styles and frames only (it frames /tv/ for previews), pictures
// also from data: and blob: URLs (pack previews).
const settingsCSP = "default-src 'self'; img-src 'self' data: blob:; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'"

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "no-referrer") // ?key= must not leak
		// No framing by other sites (clickjacking); the settings page
		// frames the TV page, which is the same origin.
		hd.Set("X-Frame-Options", "SAMEORIGIN")
		if strings.HasPrefix(r.URL.Path, "/settings/") {
			hd.Set("Content-Security-Policy", settingsCSP)
		} else {
			hd.Set("Content-Security-Policy", "frame-ancestors 'self'")
		}
		h.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// logRequests logs method, path (never the query, which may hold the TV
// key), status and duration. Never headers or bodies. With
// Config.RequestLog "quiet", routine requests (2xx and faster than
// s.slowRequest, a second) are logged at Debug, the rest at Info.
func (s *Server) logRequests(h http.Handler) http.Handler {
	quiet := s.cfg.RequestLog == RequestLogQuiet
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			h.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		h.ServeHTTP(sw, r)
		d := time.Since(start)
		status := sw.status
		if status == 0 {
			status = http.StatusOK // nothing written: net/http sends 200
		}
		level := slog.LevelInfo
		if quiet && status >= 200 && status < 300 && d < s.slowRequest {
			level = slog.LevelDebug
		}
		ctx := r.Context()
		if !s.log.Enabled(ctx, level) {
			return
		}
		s.log.LogAttrs(ctx, level, "http", slog.String("method", r.Method), slog.String("path", r.URL.Path),
			slog.Int("status", status), slog.Int64("ms", d.Milliseconds()), slog.String("remote", ClientIP(r)))
	})
}

func httpError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// ------------------------------------------------------------------ TV key

const tvCookie = "bw_tv"

// tvKeyFailuresPerMinute is how many wrong TV keys (in ?key= or the
// cookie) one client address may send a minute; beyond it every TV key
// request from there gets 429 until the bucket refills.
const tvKeyFailuresPerMinute = 10

// tvGuard requires a TV credential when a TV key or Displays is
// configured: from ?key= or from the cookie set the first time the page is
// opened with it, so the page's own requests (scripts, the stream) need
// not carry it. Wrong credentials are rate-limited per client address,
// like sign-in. A request let through carries its tvAccess in the context.
// page is set for the TV page itself, which a DisplayPairer may redirect.
func (s *Server) tvGuard(h http.Handler) http.Handler { return s.tvGuardPage(h, false) }

func (s *Server) tvGuardPage(h http.Handler, page bool) http.Handler {
	if !s.tvGuarded() {
		return h
	}
	refuse := func(w http.ResponseWriter, r *http.Request) {
		if pr, ok := s.displays.(DisplayPairer); ok && page {
			if u := pr.PairURL(r); u != "" {
				http.Redirect(w, r, u, http.StatusSeeOther)
				return
			}
		}
		httpError(w, http.StatusUnauthorized, "TV key required: open the page with ?key=")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		qk := r.URL.Query().Get("key")
		ck, cerr := r.Cookie(tvCookie)
		if qk == "" && (cerr != nil || ck.Value == "") {
			refuse(w, r)
			return
		}
		ip := rateKey(ClientIP(r))
		if s.tvFails.blocked(ip) {
			w.Header().Set("Retry-After", "60")
			httpError(w, http.StatusTooManyRequests, "too many wrong TV keys; wait a minute")
			return
		}
		pass := func(a tvAccess) {
			ctx := context.WithValue(r.Context(), tvAccessKey{}, a)
			h.ServeHTTP(w, r.WithContext(ctx))
		}
		if qk != "" {
			a, ok, err := s.checkTV(r.Context(), qk)
			if err != nil {
				s.storeError(w, "display lookup", err)
				return
			}
			if ok {
				SetTVCookie(w, qk, isHTTPS(r))
				pass(a)
				return
			}
		}
		if cerr == nil && ck.Value != "" {
			a, ok, err := s.checkTV(r.Context(), ck.Value)
			if err != nil {
				s.storeError(w, "display lookup", err)
				return
			}
			if ok {
				pass(a)
				return
			}
		}
		s.tvFails.allow(ip)
		if cerr == nil {
			// A stale cookie (the key changed, the display was revoked):
			// drop it, so the page's own retries stop counting as wrong keys.
			http.SetCookie(w, &http.Cookie{Name: tvCookie, Value: "", Path: "/", HttpOnly: true,
				SameSite: http.SameSiteLaxMode, Secure: isHTTPS(r), MaxAge: -1})
		}
		refuse(w, r)
	})
}

// isHTTPS reports whether the cookies set on r's response should be
// Secure: as worked out by withClientIP (secureRequest), or without it
// whether r came over TLS.
func isHTTPS(r *http.Request) bool {
	if v, ok := r.Context().Value(secureKey{}).(bool); ok {
		return v
	}
	return r.TLS != nil
}

type secureKey struct{}

// secureRequest reports whether the browser reached the server over
// HTTPS: the request came over TLS, the server's --public-url is https
// (so it is meant to be used that way), or a trusted proxy
// (Config.TrustedProxies) says so in X-Forwarded-Proto. The header from
// anyone else is ignored: a client could otherwise turn Secure off.
func (s *Server) secureRequest(r *http.Request) bool {
	if r.TLS != nil || strings.HasPrefix(s.cfg.PublicURL, "https://") {
		return true
	}
	if !strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return false
	}
	peer, err := netip.ParseAddr(remoteHost(r))
	if err != nil {
		return false
	}
	peer = peer.Unmap()
	for _, p := range s.cfg.TrustedProxies {
		if p.Contains(peer) {
			return true
		}
	}
	return false
}

// forwardedHTTPS reports whether r came over HTTPS, by TLS or the
// X-Forwarded-Proto header, whoever sent it. Only for building links in
// a reply to r itself, never for a security decision.
func forwardedHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// ------------------------------------------------------------------ agent API

type agentHandler func(w http.ResponseWriter, r *http.Request, person string)

// agent wraps an agent endpoint with the state-file check, bearer auth and
// the per-token rate limit.
func (s *Server) agent(h agentHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.stateFile != nil {
			httpError(w, http.StatusServiceUnavailable, "state-file mode: the agent API is off")
			return
		}
		tokenID, person, ok, err := s.authenticate(r)
		if err != nil {
			// Not the agent's fault: 503 keeps its queue and its token.
			if status, msg, isUser := userError(err); isUser {
				httpError(w, status, msg)
			} else {
				storeUnavailable(w)
			}
			return
		}
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="branchwall"`)
			httpError(w, http.StatusUnauthorized, "bad or missing token")
			return
		}
		if !s.agentLimit.allow(tokenID) {
			w.Header().Set("Retry-After", "1")
			httpError(w, http.StatusTooManyRequests, "slow down")
			return
		}
		s.touch(s.storeCtx(r), tokenID, person, r.Header.Get(protocol.AgentHeader), r.Header.Get(protocol.AgentBuildHeader))
		w.Header().Set(protocol.AgentMinHeader, s.minAgent)
		h(w, r.WithContext(context.WithValue(r.Context(), tokenCtxKey{}, tokenID)), person)
	}
}

type tokenCtxKey struct{}

// tokenFrom returns the id of the token that authenticated an agent request.
func tokenFrom(r *http.Request) string {
	id, _ := r.Context().Value(tokenCtxKey{}).(string)
	return id
}

// authenticate checks the bearer token. ok is false for a missing, malformed
// or unknown token; err is the Store's error when it could not look the
// token up (the caller answers 503, or the UserError's status).
func (s *Server) authenticate(r *http.Request) (tokenID, person string, ok bool, err error) {
	auth := r.Header.Get("Authorization")
	const prefix = "bearer "
	if len(auth) < len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
		return "", "", false, nil
	}
	tok := strings.TrimSpace(auth[len(prefix):])
	if !strings.HasPrefix(tok, "bw_") || len(tok) > 128 {
		return "", "", false, nil
	}
	tokenID, person, ok, err = s.store.TokenOwner(s.storeCtx(r), tok)
	if err != nil {
		if _, _, isUser := userError(err); !isUser {
			s.log.Error("token lookup", "err", err)
		}
		return "", "", false, err
	}
	if !ok {
		return "", "", false, nil
	}
	// A person created outside this process (the CLI helper) is not in the
	// snapshot yet.
	if _, known := s.snap.Load().people[person]; !known {
		if err := s.reload(); err != nil {
			s.log.Error("reload settings", "err", err)
		}
		s.changed()
	}
	return tokenID, person, true, nil
}

// touch records last_used / last_seen, at most once a minute per token, and
// the agent's X-Branchwall-Agent report: at once when it changes.
func (s *Server) touch(ctx context.Context, tokenID, person, agentHeader, buildHeader string) {
	now := s.now()
	report := agentHeader + "\n" + buildHeader
	s.touchMu.Lock()
	last := s.lastTouch[tokenID]
	due := now.Sub(last) >= time.Minute || s.lastAgent[tokenID] != report
	if due {
		s.lastTouch[tokenID] = now
		s.lastAgent[tokenID] = report
	}
	s.touchMu.Unlock()
	if !due {
		return
	}
	var err error
	if vs, ok := StoreAs[AgentVersionStore](s.store); ok {
		a, ok := protocol.ParseAgentHeader(agentHeader) // zero (keep what was saved) when missing or malformed
		if ok {
			// Missing for agents from before the build header: "" then.
			a.Source, a.Commit, _ = protocol.ParseAgentBuildHeader(buildHeader)
		}
		err = vs.TouchAgent(ctx, tokenID, person, a, now)
	} else {
		err = s.store.Touch(ctx, tokenID, person, now)
	}
	if err != nil {
		s.log.Error("record last seen", "err", err)
	}
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, person string) {
	r.Body = http.MaxBytesReader(w, r.Body, protocol.MaxBatchBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			httpError(w, http.StatusRequestEntityTooLarge, "body too large")
			return
		}
		httpError(w, http.StatusBadRequest, "could not read body")
		return
	}
	batch, err := protocol.DecodeBatch(body)
	if err != nil {
		msg := err.Error()
		if len(msg) > 200 {
			msg = msg[:200]
		}
		httpError(w, http.StatusBadRequest, msg)
		return
	}
	sn := s.snap.Load()
	// A repo that is not (or no longer) on the list is shown as an odd job
	// under its name, as the agent would have sent it. Rejecting it would make
	// an agent with an older list drop its whole queue.
	for i := range batch.Events {
		ev := &batch.Events[i]
		// Bidi controls and zero-width characters could make a folder or
		// branch read as something else on the TV.
		if f := protocol.StripInvisible(ev.Folder); f != ev.Folder {
			ev.Folder = f
			if f == "" {
				ev.Folder = "?"
			}
		}
		if b := protocol.StripInvisible(ev.Branch); b != ev.Branch {
			ev.Branch = b
			if b == "" {
				ev.Unpushed = 0
			}
		}
		if ev.Agent == "" {
			ev.Agent = protocol.AgentClaudeCode
		}
		if ev.Repo == "" {
			continue
		}
		if _, ok := sn.repoSet[ev.Repo]; !ok {
			name := ev.Repo[strings.LastIndexByte(ev.Repo, '/')+1:]
			ev.Repo, ev.Folder = "", name
			if !protocol.ValidFolder(name) {
				ev.Folder = "?"
			}
		}
	}
	// The team policy, for agents too old to apply it themselves: what it
	// turns off is cleared before anything is kept or shown, and helper
	// events are dropped when detail is off.
	received := len(batch.Events) // the reply counts them all, dropped or not
	if pol := sn.privacy.collectOff; len(pol) > 0 {
		kept := batch.Events[:0]
		for _, ev := range batch.Events {
			if ev.StripFields(func(f string) bool { return pol[f] }) {
				kept = append(kept, ev)
			}
		}
		batch.Events = kept
	}
	now := s.now()
	NormaliseTimes(batch.Events, now)
	changed, tk := s.engine.ApplyFrom(person, tokenFrom(r), batch.Events, now)
	s.addTicker(tk...)
	if changed || len(tk) > 0 {
		s.changed()
	}
	writeJSON(w, http.StatusAccepted, map[string]int{"accepted": received})
}

func (s *Server) handleRepos(w http.ResponseWriter, r *http.Request, person string) {
	writeJSON(w, http.StatusOK, protocol.RepoList{Repos: s.repoIDs(), ChatNames: s.snap.Load().display.ChatNames, AgentMin: s.minAgent,
		Accepts: []string{protocol.AcceptNoOS}, CollectOff: s.snap.Load().privacy.collectList})
}

func (s *Server) handleWhoami(w http.ResponseWriter, r *http.Request, person string) {
	name := person
	if p, ok := s.snap.Load().people[person]; ok {
		name = p.Name
	}
	writeJSON(w, http.StatusOK, protocol.WhoAmI{Person: person, Name: name})
}

// ------------------------------------------------------------------ static

// static serves the embedded pages with an ETag per file and no-cache, so
// browsers revalidate cheaply and a deploy shows up on the next load.
type static struct {
	fs    http.Handler
	etags map[string]string // fs path -> quoted etag
}

func newStatic(fsys fs.FS, log interface{ Warn(string, ...any) }) *static {
	st := &static{fs: http.FileServerFS(fsys), etags: map[string]string{}}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		h := sha256.Sum256(b)
		st.etags[p] = `"` + hex.EncodeToString(h[:8]) + `"`
		return nil
	})
	if err != nil {
		log.Warn("static files", "err", err)
	}
	return st
}

func (st *static) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/")
	if p == "" || strings.HasSuffix(p, "/") {
		p += "index.html"
	}
	if tag, ok := st.etags[p]; ok {
		w.Header().Set("ETag", tag)
	}
	w.Header().Set("Cache-Control", "no-cache")
	if strings.HasSuffix(p, ".woff2") {
		// Not in Go's built-in table; without it the type depends on the
		// host's mime.types (none in the container image).
		w.Header().Set("Content-Type", "font/woff2")
	}
	st.fs.ServeHTTP(w, r)
}
