package github

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
)

// MaxWebhookBytes is the largest delivery accepted. GitHub sends up to
// 25 MB, but the events used here are far smaller; only pushes listing
// thousands of commits come near it. It is not smaller because the
// signature covers the whole body, so a capped push would be refused and
// its repo would wait for the next poll. Unsigned senders cannot use it to
// cost much: ParseWebhook refuses a missing or malformed signature header
// before reading anything, and the server limits failed signatures per
// client address (server.Limits.WebhookFailuresPerMinute).
const MaxWebhookBytes = 5 << 20

// hookLiveFor: after a signed delivery, webhooks count as working for this
// long, and the source polls at the slow ResyncEvery instead of PollEvery.
const hookLiveFor = time.Hour

// EventKind says what a delivery asks the source to do.
type EventKind int

const (
	// EventIgnore: nothing to do (an event or action that cannot change
	// the picture, or a payload without a repository).
	EventIgnore EventKind = iota
	// EventPing: GitHub's "ping", sent when a webhook is created.
	EventPing
	// EventInstallation: an App installation or its repo selection changed.
	// Cached installation lookups are dropped and every repo resyncs.
	EventInstallation
	// EventRepo: resync the whole repo (push, create, delete, release,
	// most pull_request actions).
	EventRepo
	// EventCI: recompute CI for one commit (check_run, check_suite,
	// status, workflow_run). 2 API calls instead of a resync.
	EventCI
)

// Event is a parsed, verified webhook delivery. Payloads are never applied
// directly: an Event only says which repo, or which commit's CI, to fetch
// again from the API.
type Event struct {
	Name         string    // X-GitHub-Event, e.g. "push"
	Action       string    // payload "action", when there is one
	Kind         EventKind //
	Repo         string    // "github.com/<owner>/<name>", lower case; "" when the payload has none
	SHA          string    // EventCI: the commit whose CI changed
	Installation int64     // App deliveries: installation.id, for routing to a workspace; 0 otherwise
}

// WebhookError is the error type of ParseWebhook. Status is the HTTP
// status to answer with.
type WebhookError struct {
	Status int
	Msg    string
}

func (e *WebhookError) Error() string { return e.Msg }

// VerifySignature checks GitHub's X-Hub-Signature-256 header ("sha256=<hex
// HMAC-SHA256 of the body>") in constant time. An empty secret never
// verifies.
func VerifySignature(secret string, body []byte, header string) bool {
	if secret == "" || !strings.HasPrefix(header, "sha256=") {
		return false
	}
	got, err := hex.DecodeString(strings.TrimPrefix(header, "sha256="))
	if err != nil {
		return false
	}
	return hmac.Equal(got, hmacSHA256(secret, body))
}

// wellFormedSignature reports whether h looks like "sha256=<64 hex>".
func wellFormedSignature(h string) bool {
	hexPart, ok := strings.CutPrefix(h, "sha256=")
	if !ok || len(hexPart) != 2*sha256.Size {
		return false
	}
	_, err := hex.DecodeString(hexPart)
	return err == nil
}

// ParseWebhook reads and checks one delivery: secret configured, POST,
// Content-Type application/json, a well-formed X-Hub-Signature-256 header
// (checked before the body is read), at most MaxWebhookBytes, signed with
// secret. A receiver open to the internet should also limit failures (401)
// per client, as the server's own route does. It does no I/O beyond reading the body; errors are
// *WebhookError. An embedder that receives one GitHub App's webhooks for
// many workspaces calls it, routes the Event by Repo or Installation, and
// hands it to that workspace's Source.Deliver (or calls
// server.Server.NotifyRepoChanged).
func ParseWebhook(w http.ResponseWriter, r *http.Request, secret string) (Event, error) {
	if secret == "" {
		return Event{}, &WebhookError{http.StatusNotFound, "GitHub webhooks are not configured"}
	}
	if r.Method != http.MethodPost {
		return Event{}, &WebhookError{http.StatusMethodNotAllowed, "method not allowed"}
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return Event{}, &WebhookError{http.StatusUnsupportedMediaType, "content type must be application/json"}
	}
	sig := r.Header.Get("X-Hub-Signature-256")
	if !wellFormedSignature(sig) { // before reading the body: costs nothing
		return Event{}, &WebhookError{http.StatusUnauthorized, "bad signature"}
	}
	if r.ContentLength > MaxWebhookBytes {
		return Event{}, &WebhookError{http.StatusRequestEntityTooLarge, "payload too large"}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxWebhookBytes))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return Event{}, &WebhookError{http.StatusRequestEntityTooLarge, "payload too large"}
		}
		return Event{}, &WebhookError{http.StatusBadRequest, "bad body"}
	}
	if !VerifySignature(secret, body, sig) {
		return Event{}, &WebhookError{http.StatusUnauthorized, "bad signature"}
	}
	ev, err := ParseEvent(r.Header.Get("X-GitHub-Event"), body)
	if err != nil {
		return Event{}, &WebhookError{http.StatusBadRequest, "bad payload"}
	}
	return ev, nil
}

type hookPayload struct {
	Action     string `json:"action"`
	SHA        string `json:"sha"` // status
	Repository *struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	Installation *struct {
		ID int64 `json:"id"`
	} `json:"installation"`
	CheckRun *struct {
		HeadSHA string `json:"head_sha"`
	} `json:"check_run"`
	CheckSuite *struct {
		HeadSHA string `json:"head_sha"`
	} `json:"check_suite"`
	WorkflowRun *struct {
		HeadSHA string `json:"head_sha"`
	} `json:"workflow_run"`
}

// pull_request actions that cannot change what the TV shows. Labels,
// milestones and review requests can (the markers).
var ignoredPRActions = map[string]bool{
	"assigned": true, "unassigned": true, "locked": true, "unlocked": true,
	"auto_merge_enabled": true, "auto_merge_disabled": true,
	"enqueued": true, "dequeued": true,
}

// ParseEvent turns an X-GitHub-Event name and a verified JSON body into an
// Event. Unknown events are EventIgnore, not errors; only a body that is
// not JSON is an error.
func ParseEvent(name string, body []byte) (Event, error) {
	ev := Event{Name: name}
	switch name {
	case "ping":
		ev.Kind = EventPing
		return ev, nil
	case "":
		return ev, nil
	}
	var p hookPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return ev, err
	}
	ev.Action = p.Action
	if p.Installation != nil {
		ev.Installation = p.Installation.ID
	}
	if p.Repository != nil && p.Repository.FullName != "" {
		ev.Repo = "github.com/" + strings.ToLower(p.Repository.FullName)
	}
	switch name {
	case "installation", "installation_repositories", "github_app_authorization":
		ev.Kind = EventInstallation
		return ev, nil
	}
	if ev.Repo == "" {
		return ev, nil
	}
	sha := ""
	switch name {
	case "push", "create", "delete", "release":
		ev.Kind = EventRepo
	case "pull_request_review", "milestone", "label":
		// Markers: a review submitted or dismissed, a milestone's due date
		// or counts, a label's name or colour. Delivered only to Apps
		// subscribed to these events; polling catches them otherwise.
		ev.Kind = EventRepo
	case "pull_request":
		if !ignoredPRActions[p.Action] {
			ev.Kind = EventRepo
		}
	case "check_run":
		if p.CheckRun != nil {
			sha = p.CheckRun.HeadSHA
		}
	case "check_suite":
		if p.CheckSuite != nil {
			sha = p.CheckSuite.HeadSHA
		}
	case "status":
		sha = p.SHA
	case "workflow_run":
		if p.WorkflowRun != nil {
			sha = p.WorkflowRun.HeadSHA
		}
	}
	if sha = strings.ToLower(sha); isSHA(sha) {
		ev.Kind, ev.SHA = EventCI, sha
	}
	return ev, nil
}

// WebhookHandler serves POST /github/webhook with Config.WebhookSecret. It
// answers 404 when no secret is configured. Otherwise it checks the
// delivery with ParseWebhook, passes it to Deliver and answers 202 at
// once, leaving the work to Run's queue.
func (s *Source) WebhookHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ev, err := ParseWebhook(w, r, s.cfg.WebhookSecret)
		if err != nil {
			var we *WebhookError
			if !errors.As(err, &we) {
				we = &WebhookError{http.StatusBadRequest, err.Error()}
			}
			if we.Status == http.StatusMethodNotAllowed {
				w.Header().Set("Allow", http.MethodPost)
			}
			http.Error(w, we.Msg, we.Status)
			return
		}
		s.Deliver(ev)
		w.WriteHeader(http.StatusAccepted)
	})
}

// Deliver queues the work an Event asks for and reports whether it queued
// any. Repos the source does not follow are ignored. It does no I/O. Every
// call counts as a working webhook, so polling slows to ResyncEvery for
// the next hour. Work for one repo is debounced (2 s): a burst becomes one
// resync, or one CI refresh per commit.
func (s *Source) Deliver(ev Event) bool {
	s.mu.Lock()
	s.lastHook = time.Now()
	s.hookMiss = 0
	s.mu.Unlock()
	switch ev.Kind {
	case EventInstallation:
		s.c.forgetInstallations()
		s.enqueueAll(true, s.debounce)
		return true
	case EventRepo, EventCI:
	default:
		return false
	}
	id := strings.ToLower(ev.Repo)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.repos[id]; !ok {
		return false // not followed
	}
	if ev.Kind == EventCI {
		s.enqueueLocked(id, false, ev.SHA, s.debounce)
	} else {
		s.enqueueLocked(id, true, "", s.debounce)
	}
	return true
}

// NotifyRepoChanged asks for a debounced full resync of a followed repo,
// as a push webhook would. id is "github.com/<owner>/<name>". It reports
// false if the source does not follow the repo.
func (s *Source) NotifyRepoChanged(id string) bool {
	return s.Deliver(Event{Name: "notify", Kind: EventRepo, Repo: id})
}

// handleEvent parses a body and delivers it, for tests.
func (s *Source) handleEvent(name string, body []byte) error {
	ev, err := ParseEvent(name, body)
	if err != nil {
		return err
	}
	s.Deliver(ev)
	return nil
}

func hmacSHA256(secret string, body []byte) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return mac.Sum(nil)
}
