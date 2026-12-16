package server

import (
	"context"
	"errors"
	"net/http"
)

// ErrUnavailable marks a Store error as a temporary outage (a database that
// is down or failing over), as opposed to a bug. Wrap it
// (fmt.Errorf("%w: ...", server.ErrUnavailable)) and the admin API answers
// 503 with Retry-After instead of 500. context.DeadlineExceeded is treated
// the same. Agent requests get 503 for any Store error in the token lookup,
// wrapped or not: an agent keeps its queue and retries on 503, but stops
// sending on 401.
var ErrUnavailable = errors.New("data store unavailable")

// UserError is an error a Store (or another seam) returns when the user
// should see why a request was refused: a plan limit, a quota, a suspended
// workspace. The server answers Status with Msg as the JSON "error", which
// the settings page shows as it is. Only 4xx statuses are honoured; any
// other Status is answered as 500. Return it as is or wrapped (errors.As
// finds it).
type UserError struct {
	Status int    // 4xx, e.g. http.StatusForbidden for a plan limit
	Msg    string // shown to the user; keep it short and free of secrets
}

func (e *UserError) Error() string { return e.Msg }

// httpStatuser is the duck-typed form of UserError: any error in the chain
// with an HTTPStatus() int method is honoured the same way, with Error() as
// the message, so an embedder's error type need not import this package.
type httpStatuser interface {
	error
	HTTPStatus() int
}

// userError returns the status and message of a UserError (or an error with
// HTTPStatus) in err's chain, when its status is 4xx.
func userError(err error) (status int, msg string, ok bool) {
	var ue *UserError
	if errors.As(err, &ue) {
		status, msg = ue.Status, ue.Msg
	} else {
		var hs httpStatuser
		if !errors.As(err, &hs) {
			return 0, "", false
		}
		status, msg = hs.HTTPStatus(), hs.Error()
	}
	if status < 400 || status > 499 {
		return 0, "", false
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	return status, msg, true
}

// unavailable reports whether err is a temporary store outage.
func unavailable(err error) bool {
	return errors.Is(err, ErrUnavailable) || errors.Is(err, context.DeadlineExceeded)
}

// storeUnavailable answers 503 with Retry-After.
func storeUnavailable(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "10")
	httpError(w, http.StatusServiceUnavailable, "the data store is unavailable; try again shortly")
}

// storeError answers a failed Store call: the UserError's status and text,
// 503 for an outage, else 500 "<what> failed". what is logged too.
func (s *Server) storeError(w http.ResponseWriter, what string, err error) {
	if status, msg, ok := userError(err); ok {
		s.log.Info(what+" refused", "status", status, "err", msg)
		httpError(w, status, msg)
		return
	}
	s.log.Error(what, "err", err)
	if unavailable(err) {
		storeUnavailable(w)
		return
	}
	httpError(w, http.StatusInternalServerError, what+" failed")
}
