package server

import (
	"context"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/branchwall/branchwall/pkg/packs"
	"github.com/branchwall/branchwall/pkg/protocol"
)

// This file holds the seams another module (the hosted service) can replace.
// docs/embedding.md describes them and what is stable.

// Store is everything the server keeps between restarts: display settings,
// people and their agent tokens, the repo list, agents' last-seen times and
// recent ticker events. Live sessions are never stored.
//
// Every call gets a context carrying the server's workspace ID
// (WorkspaceFrom); a store shared by several workspaces must scope every
// read and write to it. The server never cancels these contexts, so a
// request that goes away does not abort a write half way.
//
// sqlitestore.Store (package pkg/server/sqlitestore) is the default
// implementation; New does not pick one.
type Store interface {
	// Display returns the saved display settings, or DefaultDisplay() when
	// none were saved.
	Display(ctx context.Context) (protocol.Display, error)
	SetDisplay(ctx context.Context, d protocol.Display) error

	// People returns everyone, ordered by id, each with their tokens
	// (ordered by creation). Never nil.
	People(ctx context.Context) ([]PersonInfo, error)
	PersonExists(ctx context.Context, id string) (bool, error)
	// UpsertPerson creates the person or updates name and colour.
	UpsertPerson(ctx context.Context, id, name, color string, now time.Time) error
	// SetPersonWorker sets or clears ("") the person's worker design.
	SetPersonWorker(ctx context.Context, id, worker string) error
	// DeletePerson removes the person with their tokens and last-seen
	// record. Reports whether the person existed.
	DeletePerson(ctx context.Context, id string) (bool, error)

	// CreateToken makes a new agent token for an existing person and
	// returns its id and the plain token, which is shown once. The token
	// must start with "bw_" and be at most 128 bytes; store only a hash.
	CreateToken(ctx context.Context, person, label string, now time.Time) (id, token string, err error)
	// SetTokenWorker and SetTokenName set or clear ("") a token's worker
	// design and worker name. They report whether the token exists.
	SetTokenWorker(ctx context.Context, id, worker string) (bool, error)
	SetTokenName(ctx context.Context, id, name string) (bool, error)
	// DeleteToken revokes a token. Reports whether it existed.
	DeleteToken(ctx context.Context, id string) (bool, error)
	// TokenOwner looks up a presented plain token. ok is false (with a nil
	// error) for an unknown token.
	TokenOwner(ctx context.Context, token string) (tokenID, person string, ok bool, err error)
	// Touch records that a token was used and its person's agent was seen.
	// The server calls it at most once a minute per token.
	Touch(ctx context.Context, tokenID, person string, now time.Time) error
	// Agents returns each person's agent last-seen time, newest first.
	Agents(ctx context.Context) ([]AgentSeen, error)

	// Repos returns the repo list in its saved order. Never nil.
	Repos(ctx context.Context) ([]RepoConfig, error)
	// SetRepos replaces the whole list, keeping its order.
	SetRepos(ctx context.Context, repos []RepoConfig) error

	// AddTicker appends an event; the store may keep only the newest 200.
	AddTicker(ctx context.Context, ev protocol.TickerEvent) error
	// Ticker returns up to n events, newest first.
	Ticker(ctx context.Context, n int) ([]protocol.TickerEvent, error)
}

// AgentVersionStore is an optional Store extension: a store that has it
// records which agent version each token last reported, and fills
// TokenInfo.Agent in People. The server finds it with StoreAs and calls it
// instead of Touch, as often as Touch (and at once when the
// version changes).
type AgentVersionStore interface {
	// TouchAgent is Touch plus the agent's own report. a.Version is ""
	// for an agent too old to send one; the store then keeps what it had.
	TouchAgent(ctx context.Context, tokenID, person string, a protocol.AgentInfo, now time.Time) error
}

// AgentUpdateStore is an optional Store extension that keeps the
// workspace's agent update policy (auto, notify or off, and an optional
// pinned version). Without it every agent gets the default (auto, no pin)
// and PUT /admin/api/agent-update answers 501.
type AgentUpdateStore interface {
	// AgentUpdatePolicy returns the saved policy, or the zero value
	// (auto, no pin) when none was saved.
	AgentUpdatePolicy(ctx context.Context) (protocol.AgentUpdatePolicy, error)
	SetAgentUpdatePolicy(ctx context.Context, p protocol.AgentUpdatePolicy) error
}

// JoinCodeStore is an optional Store extension for one-use join codes
// (protocol.JoinRequest). Without it the server offers no codes and
// POST /api/v1/join answers 404. Codes reach the store only as hashes.
type JoinCodeStore interface {
	// CreateJoinCode saves a code for a token, replacing any earlier code
	// for that token. Revoking the token must delete its code.
	CreateJoinCode(ctx context.Context, tokenID string, codeHash []byte, expires, now time.Time) error
	// PeekJoinCode looks a code up without using it. ok is false for an
	// unknown or expired code.
	PeekJoinCode(ctx context.Context, codeHash []byte, now time.Time) (tokenID, person, label string, ok bool, err error)
	// RedeemJoinCode uses a code once, atomically: it deletes the code,
	// gives its token a new secret (the old one stops working) and returns
	// the new plain token. ok is false for an unknown or expired code.
	RedeemJoinCode(ctx context.Context, codeHash []byte, now time.Time) (tokenID, person, label, token string, ok bool, err error)
}

// Wrapper is implemented by a Store that wraps another one (to add plan
// limits, caching or metrics). The server looks for the optional
// extensions (AgentVersionStore, AgentUpdateStore, JoinCodeStore,
// PrivacyStore and any added later) on the Store first and then on each
// store Unwrap returns, in turn, like errors.As. So a wrapper need only add
//
//	func (s *LimitStore) Unwrap() server.Store { return s.Store }
//
// for the extensions of the store it wraps to keep working. Calls found
// this way bypass the wrapper; a wrapper that must see them implements the
// extension itself.
type Wrapper interface {
	Unwrap() Store
}

// StoreAs finds an optional extension T on st or on the stores it wraps
// (see Wrapper). It is what the server uses; it stops after 32 levels.
func StoreAs[T any](st Store) (T, bool) {
	for range 32 {
		if st == nil {
			break
		}
		if x, ok := st.(T); ok {
			return x, true
		}
		w, ok := st.(Wrapper)
		if !ok {
			break
		}
		st = w.Unwrap()
	}
	var zero T
	return zero, false
}

// PackStore holds the installed art packs. DiskPacks, a folder of pack
// folders, is the default. A PackStore belongs to one Server, so one
// workspace; it is not given a context.
type PackStore interface {
	// List returns every pack folder, broken ones with their Error set.
	List() []packs.Info
	// Valid returns the usable packs.
	Valid() []packs.Info
	// Install validates a zip (packs.ReadZip, packs.Check) and stores
	// it. Errors the uploader should see are *packs.Error (400) and
	// *packs.ExistsError (409, when replace is false).
	Install(zip []byte, replace bool) (packs.Info, error)
	// Delete removes a pack. Reports whether it existed.
	Delete(id string) (bool, error)
	// Scan re-reads the packs from wherever they live.
	Scan() error
	// Open returns a servable file (pack.json or a PNG) of a valid pack
	// and the pack's hash, used as the ETag. ok is false when there is no
	// such file.
	Open(id, name string) (f io.ReadSeekCloser, hash string, ok bool)
}

// DiskPacks is the default PackStore: a packs.Store folder on disk.
type DiskPacks struct{ *packs.Store }

var _ PackStore = DiskPacks{}

// OpenDiskPacks opens (creating if needed) the packs folder dir.
func OpenDiskPacks(dir string) (DiskPacks, error) {
	ps, err := packs.Open(dir)
	return DiskPacks{ps}, err
}

func (d DiskPacks) Open(id, name string) (io.ReadSeekCloser, string, bool) {
	p, hash, ok := d.File(id, name)
	if !ok {
		return nil, "", false
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, "", false
	}
	return f, hash, true
}

// Auth decides who may use the admin API behind the settings page. The
// server checks Available, then Check for every admin route, and requires
// the X-Branchwall: 1 header on writes. PasswordAuth is the default.
//
// A sign-in flow that needs more routes (an OAuth redirect and callback)
// mounts them on the embedding module's own mux; Login may then just
// answer 404.
type Auth interface {
	// Available returns nil when admins can sign in, else the reason,
	// which every admin route answers with 503.
	Available() error
	// Check reports whether r carries a signed-in admin session.
	Check(r *http.Request) bool
	// Login serves POST /admin/api/login. It runs after Available and
	// must do its own CSRF and rate-limit checks.
	Login(w http.ResponseWriter, r *http.Request)
	// Logout serves POST /admin/api/logout, after Check and the CSRF check.
	Logout(w http.ResponseWriter, r *http.Request)
}

// Identity is who is signed in to the settings page, as an Identifier
// reports it. GET /admin/api/me returns it and the page shows "Signed in
// as <Name or Login>".
type Identity struct {
	Login string `json:"login"`          // a stable handle: a GitHub login, an email
	Name  string `json:"name,omitempty"` // display name, when there is one
	Role  string `json:"role,omitempty"` // e.g. "owner", "admin"; shown next to the name
}

// Identifier is an optional Auth extension: Identity says who r is signed
// in as. It is called only after Check passed; ok false means unknown.
type Identifier interface {
	Identity(r *http.Request) (id Identity, ok bool)
}

// LoginLinker is an optional Auth extension for a sign-in flow that lives
// elsewhere (an OAuth redirect on the embedder's own mux). When LoginURL
// returns a url, the admin API's 401 replies carry it as "login_url" (and
// label as "login_label"), and the settings page shows a "Sign in with
// <label>" button that goes there instead of the password form. url must
// be an absolute path or an http(s) URL; "" keeps the password form.
type LoginLinker interface {
	LoginURL(r *http.Request) (url, label string)
}

// Authorizer is an optional Auth extension for per-route authorisation,
// for an Auth whose Check admits more than admins (for example team members
// who may only manage their own machines). After Check and the CSRF check
// passed, the server calls Authorize for every admin route except
// GET /admin/api/me and POST /admin/api/logout; false answers 403. Without
// an Authorizer, Check alone decides, as before.
type Authorizer interface {
	Authorize(r *http.Request, a AdminAction) bool
}

// AdminAction is the admin API request an Authorizer decides on.
type AdminAction struct {
	// Route is the route's pattern as the server registers it, for
	// example "POST /admin/api/people/{id}/tokens".
	Route string
	// Write reports whether the route changes anything.
	Write bool
	// Person is the person the request acts on: the {id} of a
	// /admin/api/people/{id} route, or the person owning the token of a
	// /admin/api/tokens/{id} route ("" when there is no such token).
	// "" for every other route.
	Person string
}

// Pruner is an optional interface for an Auth (or another seam) that keeps
// state needing cleanup: the server calls Prune once a minute.
type Pruner interface{ Prune() }

// DefaultWorkspace is the one workspace of a self-hosted server.
const DefaultWorkspace = "default"

type workspaceKey struct{}

// WithWorkspace returns ctx carrying a workspace ID.
func WithWorkspace(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, workspaceKey{}, id)
}

// WorkspaceFrom returns the workspace ID in ctx, or "" when there is none.
// Inside the server's handlers and in every Store call it is the server's
// own workspace (Options.Workspace).
func WorkspaceFrom(ctx context.Context) string {
	id, _ := ctx.Value(workspaceKey{}).(string)
	return id
}
