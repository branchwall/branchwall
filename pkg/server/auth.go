package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

const (
	adminCookie = "bw_admin"
	adminTTL    = 12 * time.Hour
	// signInFailuresPerMinute caps wrong passwords from all addresses
	// together, so many addresses cannot add up their per-address tries.
	signInFailuresPerMinute = 30
)

// PasswordAuth is the default Auth: one shared admin password, sessions in
// memory (12 hours, lost on restart) in an HttpOnly cookie, at most 5
// sign-in attempts a minute per client address (ClientIP; an IPv6 /64
// counts as one address), and at most 30 wrong passwords a minute from
// everyone together.
type PasswordAuth struct {
	password string
	now      func() time.Time
	log      *slog.Logger
	limit    *limiter // attempts per client address
	failures *limiter // wrong passwords, everyone together (key "")

	mu       sync.Mutex
	sessions map[string]time.Time // session id -> expiry
}

var _ Auth = (*PasswordAuth)(nil)

// NewPasswordAuth returns a PasswordAuth. An empty password turns the admin
// API off. now and log may be nil.
func NewPasswordAuth(password string, now func() time.Time, log *slog.Logger) *PasswordAuth {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	return &PasswordAuth{
		password: password, now: now, log: log,
		limit:    newLimiter(5.0/60, 5, now),
		failures: newLimiter(signInFailuresPerMinute/60.0, signInFailuresPerMinute, now),
		sessions: map[string]time.Time{},
	}
}

func (a *PasswordAuth) Available() error {
	if a.password == "" {
		return errors.New("the admin password is not set: start the server with --admin-password or BRANCHWALL_ADMIN_PASSWORD")
	}
	return nil
}

func (a *PasswordAuth) Check(r *http.Request) bool {
	c, err := r.Cookie(adminCookie)
	if err != nil || c.Value == "" {
		return false
	}
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	exp, ok := a.sessions[c.Value]
	if !ok {
		return false
	}
	if now.After(exp) {
		delete(a.sessions, c.Value)
		return false
	}
	return true
}

// Login takes {"password": "..."} and sets the session cookie.
func (a *PasswordAuth) Login(w http.ResponseWriter, r *http.Request) {
	if !csrfOK(w, r) {
		return
	}
	if a.failures.blocked("") || !a.limit.allow(rateKey(ClientIP(r))) {
		w.Header().Set("Retry-After", "60")
		httpError(w, http.StatusTooManyRequests, "too many sign-in attempts; wait a minute")
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	got := sha256.Sum256([]byte(body.Password))
	want := sha256.Sum256([]byte(a.password))
	if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		a.failures.allow("")
		a.log.Warn("admin sign-in failed", "remote", ClientIP(r))
		httpError(w, http.StatusUnauthorized, "wrong password")
		return
	}
	id := RandomString(32)
	a.mu.Lock()
	a.sessions[id] = a.now().Add(adminTTL)
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name: adminCookie, Value: id, Path: "/admin/api/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: isHTTPS(r), MaxAge: int(adminTTL / time.Second),
	})
	a.log.Info("admin signed in", "remote", ClientIP(r))
	w.WriteHeader(http.StatusNoContent)
}

func (a *PasswordAuth) Logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(adminCookie); err == nil {
		a.mu.Lock()
		delete(a.sessions, c.Value)
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name: adminCookie, Value: "", Path: "/admin/api/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: isHTTPS(r), MaxAge: -1,
	})
	w.WriteHeader(http.StatusNoContent)
}

// Prune forgets expired sessions and idle rate-limit buckets. The server
// calls it once a minute (see Pruner).
func (a *PasswordAuth) Prune() {
	a.limit.prune()
	a.failures.prune()
	now := a.now()
	a.mu.Lock()
	for id, exp := range a.sessions {
		if now.After(exp) {
			delete(a.sessions, id)
		}
	}
	a.mu.Unlock()
}
