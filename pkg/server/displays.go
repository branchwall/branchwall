package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Displays decides which browsers may open the TV page, its state and its
// stream (Options.Displays). When set it replaces Config.TVKey: each TV
// has its own credential, so one can be told apart from another and
// revoked on its own.
//
// A TV presents its credential as ?key=<credential> (the first time; the
// server then sets the bw_tv cookie to it) or in the bw_tv cookie, which
// an embedder can also set itself with SetTVCookie, for example from a
// /d/<secret> link or a device-code pairing.
type Displays interface {
	// Display looks up a TV credential. It returns the display's ID
	// (non-empty, stable: what DisconnectDisplay takes) and ok=true, or
	// ok=false with a nil error for a credential that is unknown, revoked,
	// expired or another workspace's. A shared implementation must scope
	// the lookup by WorkspaceFrom(ctx), like a Store.
	//
	// It is called on every TV request (the TV page, state, stream) and
	// again every minute for each open stream, so it is also the place to
	// record when a display was last seen. Errors are answered like Store
	// errors: 503 for ErrUnavailable or context.DeadlineExceeded, else 500;
	// an error on a re-check keeps the stream open.
	Display(ctx context.Context, credential string) (id string, ok bool, err error)
}

// DisplayLooker is an optional extension of Displays for an embedder that
// assigns views (named subsets of the repos; see View) to displays. When
// the Displays implements it, the server calls LookupDisplay in place of
// Display, at the same times and with the same rules for ok and err.
//
// A display found this way shows info.View ("" for all repos), and the
// TV's own ?view= is ignored: a person at the TV cannot change or widen
// what it shows. A view that does not exist (deleted, renamed, or views
// are off) gets the unknown-view state, never all repos. When the view
// changes, call DisconnectDisplay so the TV reconnects with it at once;
// otherwise its stream ends at the next re-check (within a minute) and
// the TV reconnects then.
type DisplayLooker interface {
	LookupDisplay(ctx context.Context, credential string) (info DisplayInfo, ok bool, err error)
}

// DisplayInfo is what a DisplayLooker knows about a display.
type DisplayInfo struct {
	// ID is the display's ID, as Displays.Display returns it.
	ID string
	// View is the name of the view the display shows; "" for all repos.
	View string
}

// DisplayPairer is an optional extension of Displays: where to send a
// browser that opens the TV page (GET /tv/ or /) without a valid
// credential, for example a page that shows a pairing code. The server
// answers 303 to it instead of 401. "" keeps the 401. The API routes
// (state, stream) always answer 401.
type DisplayPairer interface {
	PairURL(r *http.Request) string
}

// maxTVCredential is the longest ?key= or cookie the server passes to
// Displays; longer ones are refused as wrong without asking.
const maxTVCredential = 256

// displayRecheck is how often an open stream's credential is checked
// again with Displays, so a display revoked elsewhere (another process,
// another machine) loses its stream within this time even without
// DisconnectDisplay.
const displayRecheck = time.Minute

// previewPassTTL is how long a settings-page preview pass lasts.
const previewPassTTL = 12 * time.Hour

// previewPassPrefix starts the passes POST /admin/api/tv-pass hands out
// when Displays is set, so they are never sent to Displays.
const previewPassPrefix = "bwpv_"

// SetTVCookie gives the browser behind w the TV credential (a TV key, or
// a Displays credential) in the bw_tv cookie the TV page's requests carry:
// HttpOnly, SameSite=Lax, path /, for 400 days, and Secure when secure is
// set (the browser reached you over HTTPS; behind a TLS-terminating proxy
// that is your call, not r.TLS). An embedder calls it from its own routes,
// such as a display link or a device-code pairing, before sending the
// browser to /tv/.
func SetTVCookie(w http.ResponseWriter, credential string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name: tvCookie, Value: credential, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: secure, MaxAge: 400 * 24 * 3600,
	})
}

// DisconnectDisplay ends the open streams of the display with this ID
// (as Displays returned it) and returns how many it ended. Call it after
// revoking the display, so its TV goes dark at once instead of at the next
// re-check. The TV's reconnects then fail Displays and get 401.
func (s *Server) DisconnectDisplay(id string) int {
	if id == "" {
		return 0
	}
	return s.hub.endDisplay(id)
}

// tvAccess is what the TV guard found out about a request: the display
// it comes from ("" with a TV key or a preview pass), the credential, for
// the stream's re-checks, and, from a DisplayLooker, the view the display
// is assigned (assigned is then set, even for "", all repos).
type tvAccess struct {
	display    string
	credential string
	view       string
	assigned   bool
}

type tvAccessKey struct{}

func tvAccessFrom(ctx context.Context) tvAccess {
	a, _ := ctx.Value(tvAccessKey{}).(tvAccess)
	return a
}

// checkTV checks a TV credential: the TV key, a preview pass, or with
// Displays the embedder's answer.
func (s *Server) checkTV(ctx context.Context, cred string) (a tvAccess, ok bool, err error) {
	a.credential = cred
	if s.displays == nil {
		want := sha256.Sum256([]byte(s.cfg.TVKey))
		got := sha256.Sum256([]byte(cred))
		return a, subtle.ConstantTimeCompare(got[:], want[:]) == 1, nil
	}
	if strings.HasPrefix(cred, previewPassPrefix) {
		return a, s.passes.valid(cred, s.now()), nil
	}
	if len(cred) > maxTVCredential {
		return a, false, nil
	}
	ctx = context.WithoutCancel(ctx)
	if dl, isLooker := s.displays.(DisplayLooker); isLooker {
		info, ok, err := dl.LookupDisplay(ctx, cred)
		if err != nil || !ok || info.ID == "" {
			return a, false, err
		}
		a.display, a.view, a.assigned = info.ID, info.View, true
		return a, true, nil
	}
	id, ok, err := s.displays.Display(ctx, cred)
	if err != nil || !ok || id == "" {
		return a, false, err
	}
	a.display = id
	return a, true, nil
}

// tvGuarded reports whether the TV routes need a credential.
func (s *Server) tvGuarded() bool { return s.displays != nil || s.cfg.TVKey != "" }

// previewPasses are the settings page's passes to the TV page when
// Displays is set: random, in memory, 12 hours.
type previewPasses struct {
	mu sync.Mutex
	m  map[string]time.Time // pass -> expiry
}

func (p *previewPasses) mint(now time.Time) string {
	b := make([]byte, 24)
	rand.Read(b)
	pass := previewPassPrefix + hex.EncodeToString(b)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[string]time.Time{}
	}
	for k, exp := range p.m {
		if !now.Before(exp) {
			delete(p.m, k)
		}
	}
	p.m[pass] = now.Add(previewPassTTL)
	return pass
}

func (p *previewPasses) valid(pass string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	exp, ok := p.m[pass]
	return ok && now.Before(exp)
}
