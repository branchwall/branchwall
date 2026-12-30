# Embedding the server

`branchwall-server` is a thin `main` around `pkg/server`. Another Go module can import the same packages and run the server with its own storage, its own sign-in and many workspaces in one process. This page covers how to do that, the interfaces involved and what is stable.

## Packages

| Package | Importable | What |
|---|---|---|
| `pkg/protocol` | yes | wire types and validation, shared by agent, server and TV page |
| `pkg/server` | yes | the server: agent API, session engine, state stream, admin API, static pages |
| `pkg/server/sqlitestore` | yes | the default `Store`, one SQLite file per server, and the `token` subcommand |
| `pkg/github` | yes | GitHub source, implements `protocol.RepoSource` |
| `pkg/packs` | yes | art pack validation and the packs folder |
| `web` | yes | the TV and settings pages, embedded (`web.FS`) |
| `internal/agent` | no | the agent CLI. An embedder's users run the same agent binary, pointed at the embedder's URL, so there is no reason to import it. |

The default SQLite store is its own package, `pkg/server/sqlitestore`, so an embedder with another `Store` does not link SQLite: `pkg/server` has no SQLite dependency.

## Example

```go
package main

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/branchwall/branchwall/pkg/server"
	"github.com/branchwall/branchwall/pkg/server/sqlitestore"
	"github.com/branchwall/branchwall/web"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	store, err := sqlitestore.Open("./data") // or your own server.Store
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()

	srv, err := server.New(server.Options{
		Config:    server.Config{DataDir: "./data"}, // DataDir: default packs folder
		Store:     store,
		Auth:      server.NewPasswordAuth(os.Getenv("ADMIN_PASSWORD"), nil, nil), // or your own server.Auth
		Workspace: "acme",
		Static:    web.FS,
		Logger:    slog.Default(),
	})
	if err != nil {
		log.Fatal(err)
	}
	srv.Start(ctx) // broadcaster, sweeper, housekeeping; ending ctx stops them (like Close)
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Close(cctx) // ends open state streams too; waits for everything to return
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth/github/callback", func(w http.ResponseWriter, r *http.Request) { /* yours */ })
	mux.Handle("/", srv.Handler()) // Branchwall at the root of this host

	hs := &http.Server{Addr: "127.0.0.1:8080", Handler: mux}
	go func() { <-ctx.Done(); hs.Close() }()
	if err := hs.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
```

`pkg/server/seams_test.go` does the same with an in-memory `Store`, a header-based `Auth` and a fixed `PackStore`, using only the exported API.

### Mounting

- **Mount `Handler()` at `/` of a host, not under a path prefix.** The TV page fetches `/api/v1/stream` and `/api/v1/state`, the admin cookie has `Path=/admin/api/`, and pack files are at `/packs/`. For many workspaces, give each one a host (`acme.example.com`) and choose the `Server` by host.
- **Name your hosts.** `GET /`, the TV page, state, stream, pack files, settings page and admin API answer only to the `Host` names the server knows: `Config.PublicURL`'s host, `Config.Listen`'s host, `localhost`, IP addresses, single-label names, and `Config.AllowedHosts` (`"acme.example.com"`, `"*.example.com"`, or `"*"` to turn the check off when your own front end already checks `Host`). Other names get 403. This stops DNS rebinding on a LAN; see [`--allowed-hosts`](protocol.md#server-configuration). A hosted service with one host per workspace sets that workspace's host (or `"*.example.com"`) in its `Config`.
- Your own routes can sit beside it on the same mux. Go's `ServeMux` picks the most specific pattern, so `/auth/...` wins over `/`.
- `PublicHandler()` serves only `/healthz`, the agent API, `POST /api/v1/join`, the install scripts and the GitHub webhook, for a listener exposed to the internet ([routes](protocol.md#routes)).
- An embedder that receives one GitHub App's webhooks for every workspace mounts its own receiver instead of each `Server`'s `/github/webhook` (leave `Options.Webhook` nil; that route then answers 404). See [GitHub webhooks for many workspaces](#github-webhooks-for-many-workspaces).
- `ListenAndServe` is a convenience for the binary. If you run your own `http.Server`, note that state streams (SSE) stay open until the `Server` is stopped: call `srv.Close(ctx)` (or end `Start`'s context) before `http.Server.Shutdown`, or give requests a `BaseContext` that you cancel first, as `ListenAndServe` does. The stream handler clears read and write deadlines on its own.

### Lifecycle

```go
func (s *Server) Start(ctx context.Context)       // loops run until ctx ends or Close
func (s *Server) Close(ctx context.Context) error // stop and wait (or ctx.Err())
func (s *Server) Done() <-chan struct{}           // closed once stopped and everything returned
```

- Ending `Start`'s context and calling `Close` do the same: the background loops end (broadcaster, sweeper or state-file poller, status, retention, housekeeping and, when they are set, the update-feed check for `Config.UpdateFeed` and the loop for `Options.Recorder`, which gets one last state), every open state stream ends (the TV reconnects elsewhere, or retries), new streams get 503, and the server unsubscribes from `Options.Source`. `Done` closes when all of that has returned. `Close` waits for `Done` or its own `ctx`.
- `Close` is safe to call twice, concurrently, or without `Start`; `Start` after `Close` does nothing. A `Server` is not restartable: make a new one.
- `Close` does not close the `Store`, the `PackStore` or the `Source` (`github.Source.Run` is yours to stop), and `Handler` keeps answering: stop routing requests to the server first. Agent and admin requests that still arrive work, but nothing is pushed.
- A workspace manager can therefore drop a workspace with open TVs: remove it from routing, `Close` it, then close what it built.

## Options

| Field | Default | Notes |
|---|---|---|
| `Config` | | The server reads `StateFile`, `DataDir` (default packs folder), `TVKey`, `AdminPassword` (default `Auth` only), `PublicURL`, `MinAgentVersion` (default `protocol.MinAgentVersion`), `TrustedProxies` (default `ClientIP`, and whose `X-Forwarded-Proto: https` makes cookies `Secure`; with your own `ClientIP` set it too, or an `https://` `PublicURL`, which turns `Secure` on by itself), `AgentDist` (default `Options.AgentDist` only), `UpdateFeed` (`""`: the server never looks for a newer release of itself; `ParseConfig` fills in the GitHub feed), `Retention` (0: no time limit; change it later with `SetRetention`, see [Retention](#retention)), `AllowedHosts` (see [Mounting](#mounting)), and `Listen`, `PublicListen`, `TLSCert`, `TLSKey` (`ListenAndServe` only). The `GitHub*` fields are read by `cmd/branchwall-server`, not by the server. |
| `Store` | required | unless `Config.StateFile` is set. **Never pass a nil pointer of a concrete type:** the interface would not be nil. |
| `Auth` | `NewPasswordAuth(Config.AdminPassword, Now, Logger)` | |
| `Packs` | `DiskPacks` in `<DataDir>/packs` | none when there is no `DataDir`: the pack routes answer 503 |
| `Workspace` | `"default"` | put in every request context and every `Store` call |
| `Static` | none | `web.FS`, or your own copy with directories `tv/` and `settings/` |
| `Source`, `Webhook`, `SourceStatus` | none | a `protocol.RepoSource` (for example `*github.Source`), its webhook handler (`POST /github/webhook` answers 404 without one), and a status line for the settings page |
| `SourceHealth` | the source's own `Health() []protocol.HealthComponent` (`*github.Source` has one), else a "GitHub sync failing" component while `SourceStatus` reports an error | the State's `health` section, which the TVs show as amber or red chips. Fixed, safe phrases only; the server keeps statuses to `ok`, `degraded`, `down` and cuts messages to 80 characters on one line. See [Service status and notices](#service-status-and-notices). |
| `Version` | `""` | the server's version: shown on the settings page, and pinned as `--version` in its install commands when it is a plain `vX.Y.Z` |
| `InstallScripts` | none | an `fs.FS` with `install-agent.sh` and `install-agent.ps1`, served at `/install.sh` and `/install.ps1` with the server's address filled in (`deploy.InstallScripts`; see deploy/README.md, "The install scripts") |
| `ClientIP` | `TrustedProxyClientIP(Config.TrustedProxies)` | `func(*http.Request) string`: the client address for the join and sign-in rate limits and the request log. The default is the TCP peer, or behind a trusted proxy the right-most untrusted `X-Forwarded-For` entry. Behind your own load balancer pass `server.TrustedProxyClientIP(yourPrefixes)` or your own func. Handlers, and your `Auth`, read the result with `server.ClientIP(r)`. |
| `JoinCodePrefix` | `"BWJ-"` | `"BWJ-<ROUTE>-"` (ROUTE: 1 to 16 of A-Z, 0-9) puts a route in this server's join codes, e.g. a workspace key. A shared ingest host can then route `POST /api/v1/join` (no token, no host name to go by) by reading the body's code with `protocol.JoinCodeRoute`. The server refuses codes with another route. Needs agents new enough to accept routed codes. |
| `AgentDist` | `os.DirFS(Config.AgentDist)` when that is set, else none | an `fs.FS` of agent releases, one folder per version (`v0.5.0/branchwall-agent_linux_amd64`, `checksums.txt`, `checksums.txt.sig`; see [protocol.md](protocol.md#agent-updates)). Only folders whose `checksums.txt.sig` verifies with the release key, and whose signed `checksums.txt` names the folder's version, are offered. An embedder can share one `fs.FS` (a bucket, an `embed.FS`) between all its workspaces; each workspace's policy comes from its own `Store`. Without it, `GET /api/v1/agent/update` says there is nothing to offer and downloads are 404. |
| `Limits` | `DefaultLimits()` | per-server limits; a zero field keeps its default. See [Limits](#limits). |
| `Displays` | none: `Config.TVKey` guards the TV | one credential per TV, checked by the embedder, in place of the TV key. See [Displays](#displays). |
| `SettingsLinks` | none | `func(*http.Request) []SettingsLink`: extra links in the settings page's sidebar, such as your billing or displays pages. See [Settings page links](#settings-page-links). |
| `Recorder`, `RecordEvery` | none, 10 s | a `StateRecorder` that is given the wall's state as it changes, at most once every `RecordEvery`. Without one nothing is recorded. See [Recording the wall](#recording-the-wall). |
| `Now`, `Logger` | `time.Now`, `slog.Default()` | |

### Limits

```go
type Limits struct {
	MaxRepos            int     // 100: longest repo list PUT /admin/api/repos takes (400 beyond)
	MaxStreams          int     // 50: open state streams (TVs); more get 503
	MaxStreamsPerClient int     // 4: of those, per client address (IPv6 /64); a new one closes that client's oldest
	OneStreamPerDisplay bool    // false: with Displays, one stream per display; a newer one replaces the older (see Displays)
	TickerKeep          int     // 200: ticker events kept in memory and read from the Store at start
	AgentRate           float64 // 20 requests a second per agent token...
	AgentBurst          int     // ...with bursts of 100
	JoinPerMinute       int     // 10: POST /api/v1/join per client address
	JoinGlobalPerMinute int     // 60: failed POST /api/v1/join for everyone together
	MaxPacks            int     // 32 (packs.MaxPacks): only for the default DiskPacks
	WebhookFailuresPerMinute int // 10: bad signatures on POST /github/webhook per client address, then 429
	Markers             []protocol.MarkerKind // nil: every kind; the marker kinds this server offers (see below)
	MaxViews            int     // 20: views PUT /admin/api/views takes; NEGATIVE = views off (see Views)
}
```

`Markers` lets a plan offer only some of the TV's markers ([protocol](protocol.md#markers)): `nil` (the default) offers them all, an empty non-nil slice none, otherwise the kinds listed (`protocol.MarkerMilestone`, `MarkerRelease`, `MarkerLabels`, `MarkerReview`, `MarkerDraft`, `MarkerConflict`, `MarkerBlocked`, `MarkerStale`, `MarkerWIP`; `protocol.MarkerKinds` lists them all). For a kind not offered the server leaves its facts out of every state (labels, milestones, review state, release flags…) and adds it to `display.markers.off`, whatever the workspace saved, so a TV cannot draw it. The settings page greys it out (`GET /admin/api/me` lists the offered kinds as `markers`, only when some are missing). The workspace's own choices are kept, so offering a kind again brings them back. `Server.SetMarkerKinds(kinds)` changes the set on a running `Server` (a plan change) and pushes a new state; `Server.MarkerKinds()` returns it. The GitHub source fetches the same facts whatever is offered: limiting markers saves no API calls.

`MaxViews` is the one field where a value below zero means something: views are off. Zero still takes the default, because a self-hosted server passes `Limits{}`. A server whose store has no `ViewStore` has no views whatever this says.

To give workspaces different limits, build `Options.Limits` from the workspace's own settings when you create its `Server`; a change takes effect with a new `Server` (close the old one). A `Store` can still refuse writes over a limit of its own and say why with a `UserError` (people, for example, have no server-side limit). `sqlitestore.Store` keeps 200 ticker events whatever `TickerKeep` is. A stream cap across all workspaces is still the embedder's: count in your own handler before calling the `Server`'s.

## Interfaces

All are in `pkg/server/interfaces.go`, which has the full doc comments.

### Store

Everything kept between restarts. Live sessions are never stored. `sqlitestore.Store` (opened with `sqlitestore.Open(dir)`) is the default; `server.New` requires one to be passed.

```go
type Store interface {
	Display(ctx context.Context) (protocol.Display, error)
	SetDisplay(ctx context.Context, d protocol.Display) error

	People(ctx context.Context) ([]PersonInfo, error)
	PersonExists(ctx context.Context, id string) (bool, error)
	UpsertPerson(ctx context.Context, id, name, color string, now time.Time) error
	SetPersonWorker(ctx context.Context, id, worker string) error
	DeletePerson(ctx context.Context, id string) (bool, error)

	CreateToken(ctx context.Context, person, label string, now time.Time) (id, token string, err error)
	SetTokenWorker(ctx context.Context, id, worker string) (bool, error)
	SetTokenName(ctx context.Context, id, name string) (bool, error)
	DeleteToken(ctx context.Context, id string) (bool, error)
	TokenOwner(ctx context.Context, token string) (tokenID, person string, ok bool, err error)
	Touch(ctx context.Context, tokenID, person string, now time.Time) error
	Agents(ctx context.Context) ([]AgentSeen, error)

	Repos(ctx context.Context) ([]RepoConfig, error)
	SetRepos(ctx context.Context, repos []RepoConfig) error

	AddTicker(ctx context.Context, ev protocol.TickerEvent) error
	Ticker(ctx context.Context, n int) ([]protocol.TickerEvent, error)
}
```

- `server.WorkspaceFrom(ctx)` gives the workspace for every call, including calls made outside a request (start-up, ticker events from the sweeper or the GitHub source). A store shared by several workspaces must scope every query by it. `sqlitestore.Store` holds one workspace and ignores the ID. A shared store should refuse a call with an empty `WorkspaceFrom(ctx)`.
- The server never cancels these contexts. Request contexts are passed with `context.WithoutCancel`, so their values (yours included) arrive but a dropped connection does not abort a write half way.
- Tokens: the agent sends `bw_…`, at most 128 bytes, and the server rejects anything else before asking the store. Store only a hash. `TokenOwner` returns `ok=false` with a nil error for an unknown token.
- The server keeps a snapshot of display, people and repos in memory and reloads it after its own admin writes. If something else changes the store (another process, the `token` CLI, an onboarding flow, a changed limit), call `srv.Reload(ctx)`: it re-reads the settings, passes the repo list to the `Source` and pushes a new state. Without it the snapshot catches up on the next unknown person seen by the agent API, or on the next admin write.

#### Store errors

What the server answers when a `Store` call fails:

| The error (found with `errors.As` / `errors.Is`) | Admin API | Agent token lookup, `POST /api/v1/join` |
|---|---|---|
| `*server.UserError{Status, Msg}` with a 4xx `Status`, or any error with `HTTPStatus() int` returning 4xx | `Status`, `{"error": Msg}`; the settings page shows `Msg` | the same |
| wraps `server.ErrUnavailable`, or `context.DeadlineExceeded` | 503, `Retry-After: 10` | 503, `Retry-After: 10` |
| anything else | 500 `"<what> failed"`, logged | 503 (an agent keeps its queue on 503 but stops sending on 401) |

Use `UserError` for refusals the user can act on, such as a limit: `return &server.UserError{Status: http.StatusForbidden, Msg: "this workspace allows 3 repos"}`. A package that would rather not import `pkg/server` can give its own error type an `HTTPStatus() int` method instead. Keep `Msg` free of internals: it goes to the browser as it is.

### Optional Store extensions

The server looks for these on the `Store` with `server.StoreAs[T](store)`, so a store without them keeps working. `StoreAs` checks the store itself and then, while the store has an `Unwrap() Store` method (`server.Wrapper`), each store it wraps, like `errors.As`. A wrapping store (limits, caching, metrics) therefore adds one method and keeps every extension of the store it wraps, today's and future ones:

```go
type LimitStore struct{ server.Store /* ... */ }

func (s LimitStore) Unwrap() server.Store { return s.Store }
```

Calls found through `Unwrap` go straight to the inner store. A wrapper that must see them (to limit join codes, say) implements that extension itself; the outermost implementation wins. Without `Unwrap` a wrapper hides the extensions, and join codes turn off.

The extensions:

```go
// Records the agent version each token reports (X-Branchwall-Agent, and
// source and commit from X-Branchwall-Agent-Build) and fills TokenInfo.Agent
// in People. Called instead of Touch.
type AgentVersionStore interface {
	TouchAgent(ctx context.Context, tokenID, person string, a protocol.AgentInfo, now time.Time) error
}

// The workspace's agent update policy (auto/notify/off and a pin). Without it
// every agent gets auto with no pin, and PUT /admin/api/agent-update is 501.
type AgentUpdateStore interface {
	AgentUpdatePolicy(ctx context.Context) (protocol.AgentUpdatePolicy, error)
	SetAgentUpdatePolicy(ctx context.Context, p protocol.AgentUpdatePolicy) error
}

// One-use join codes (POST /api/v1/join). Without it there are no codes.
type JoinCodeStore interface {
	CreateJoinCode(ctx context.Context, tokenID string, codeHash []byte, expires, now time.Time) error
	PeekJoinCode(ctx context.Context, codeHash []byte, now time.Time) (tokenID, person, label string, ok bool, err error)
	RedeemJoinCode(ctx context.Context, codeHash []byte, now time.Time) (tokenID, person, label, token string, ok bool, err error)
}

// Privacy settings (display modes, hidden people, repos and branch patterns;
// docs/privacy.md). Without it GET/PUT /admin/api/privacy answer 404 and
// everyone is shown by name.
type PrivacyStore interface {
	Privacy(ctx context.Context) (server.Privacy, error) // zero value when none saved
	SetPrivacy(ctx context.Context, p server.Privacy) error
}
```

- `RedeemJoinCode` must be atomic: delete the code and give its token a new secret (a fresh `bw_…`, stored hashed) together, so a code can never be used twice. One code per token; a new one replaces the old. Revoking a token must delete its code.
- Codes arrive already hashed; expired ones must not match.
- `SetPrivacy` replaces the whole setting. The server has already validated it (`server.NormalizePrivacy`) and dropped people who do not exist; deleting a person should delete their entry, so a later person with the same id starts with the defaults.
- To keep privacy settings working on lines saved before a restart, a store should keep `TickerEvent.Person` with each ticker line. A store that drops it still works: the server then recognises lines by the person's name.

```go
// Notices an admin sets on the settings page (POST /admin/api/notices). Without it
// those writes answer 404; Server.SetNotices works either way.
type NoticeStore interface {
	Notices(ctx context.Context) ([]protocol.Notice, error) // all, expired ones too; never nil
	SetNotices(ctx context.Context, ns []protocol.Notice) error // replace the list
}
```

- The server keeps at most 20 admin notices, drops expired ones on each write, and reads the list again on `Reload`, so a notice set by another process shows after `Reload`.

```go
// Deletes history older than a cutoff, for the retention limit
// (Config.Retention, Server.SetRetention). Without it only the server's
// in-memory ticker is pruned, and the settings page says the store is not.
type RetentionStore interface {
	PruneBefore(ctx context.Context, cutoff time.Time, limit int) (int, error)
}
```

```go
// Views: named subsets of the repo list a display shows instead of all of
// them (protocol.md "Views"). Without it GET/PUT /admin/api/views answer 404
// and a TV that asks for a view gets the unknown-view notice.
type ViewStore interface {
	Views(ctx context.Context) ([]server.View, error) // any order; never nil
	// Replace every view. renamed maps old name -> new name for views renamed in
	// this change (never a name that is still in views).
	SetViews(ctx context.Context, views []server.View, renamed map[string]string) error
}
```

- The server has already validated and normalised `views` (`server.NormalizeViews`: valid names, each once, repos on the repo list, in its order, at most `Limits.MaxViews`). `sqlitestore.Store` keeps them as one JSON value and ignores `renamed`.
- If you assign views to displays (see [Views](#views)), follow `renamed` in the same transaction. A view that disappears is yours to unassign or keep: a display still assigned to it shows the unknown-view notice, never all repos.
- Deleting a repo from the repo list leaves it in the views that named it, harmlessly (no lane, since it is not on the list); the next `PUT views` from the settings page drops it.

- `PruneBefore` removes at most `limit` records dated before `cutoff` and returns how many: ticker events (by `At`), people's agent last-seen times, and tokens' last use, where the token stays but its last-use time and last reported `AgentInfo` are cleared. Never people, tokens, repos or settings. The server calls it again (after a 50 ms pause) while it returns `limit` (500), so make each call one short write, not a long transaction. Scope it to the context's workspace like every other call.
- The server prunes at `Start`, every hour, and within seconds of `SetRetention` lowering the limit, and only while a limit is set.

### Retention

`Config.Retention` (`--retention`) is how long a `Server` keeps per-person and per-event history; 0, the default, sets no time limit. To set it per workspace, and to change it without a new `Server`:

```go
ws.Server.SetRetention(ws.History) // e.g. 30 * 24 * time.Hour; 0 = no limit, else at least server.MinRetention (1h)
d := ws.Server.Retention()
```

`server.ParseRetention("30d")` and `server.FormatRetention` read and write the flag's format. The limit in force is shown, read-only, on the settings page (`GET /admin/api/status` `"retention"`).

### Service status and notices

The State carries `health` (how the server's parts are doing) and `notices` (messages from whoever runs it); see [protocol.md](protocol.md#server--tv). Both are left out when empty, and a TV that does not know them ignores them.

**Notices from the embedder.** This is the seam to call:

```go
// SetNotices replaces this workspace's embedder notices (the admins' own, from a
// NoticeStore, are kept separately and shown too). Validated as a whole: on error
// nothing changes. Open TV streams get the new state at once; a notice that starts
// later or expires is shown or dropped when its time comes, without another call.
func (s *Server) SetNotices(ns []protocol.Notice) error
func (s *Server) Notices() []protocol.Notice // what SetNotices last set, expired ones too

type Notice struct {
	ID       string     // 1-64 of A-Z a-z 0-9 . _ : -, unique in the list
	Severity string     // protocol.NoticeInfo, NoticeWarning or NoticeOutage
	Text     string     // 1-140 characters, one line
	Link     string     // optional: http(s) URL (no user info) or absolute path on this host, no backslashes (settings page only)
	Start    time.Time  // zero: now; in the future: held back until then
	Expires  *time.Time // nil: until removed
}
```

For example, a status-page webhook in the embedding service:

```go
end := time.Now().Add(2 * time.Hour)
err := ws.Server.SetNotices([]protocol.Notice{{
	ID: "incident-4821", Severity: protocol.NoticeOutage,
	Text: "GitHub is having an outage: repo updates are delayed",
	Link: "https://status.example.com/incidents/4821", Expires: &end,
}})
// and when it is resolved:
err = ws.Server.SetNotices(nil)
```

The list is per `Server`, in memory: set it again after starting a workspace's `Server` (for example from your own table of active incidents). For one notice on every workspace, call `SetNotices` on each. The order on the TV is the server's: outage, then warning, then info, newest first; the TV shows the most severe as a strip and info notices as a small chip.

**Health.** The server asks for health every 5 s and pushes a new state when it changed. `*github.Source.Health` reports `github` (degraded while any repo fails to sync, since the first failure, with a phrase for the kind of error; down when every repo fails and nothing synced for twice `ResyncEvery`, at least 15 min; "GitHub sync stalled" when nothing synced at all for that long) and, when webhooks are expected (a webhook secret, or any `Deliver` call), `webhooks` (degraded after two changes in a row that a poll found and no webhook announced). `Options.SourceHealth` replaces it, for example to add your own components.

### Auth

Who may use the admin API behind the settings page. `PasswordAuth` is the default: one shared password, 12-hour sessions in memory, at most 5 attempts a minute per IP.

```go
type Auth interface {
	Available() error                              // nil, or why admin is off (503 with that text)
	Check(r *http.Request) bool                    // a signed-in admin?
	Login(w http.ResponseWriter, r *http.Request)  // POST /admin/api/login, after Available
	Logout(w http.ResponseWriter, r *http.Request) // POST /admin/api/logout, after Check and CSRF
}

type Pruner interface{ Prune() } // optional; called once a minute
```

The server still requires the `X-Branchwall: 1` header on every admin write. An OAuth flow mounts its redirect and callback on your own mux, sets its own cookie, and answers `Check` from it. `Login` can then answer 404.

Two optional extensions let the stock `web/settings` page work with such a flow:

```go
// The admin API's 401s carry login_url and login_label, and the settings page
// shows a "Sign in with <label>" button linking to url instead of the password
// form. url: an absolute path or an http(s) URL; "" keeps the password form.
type LoginLinker interface {
	LoginURL(r *http.Request) (url, label string)
}

// GET /admin/api/me returns the Identity, and the page shows
// "Signed in as <Name or Login> (<Role>)" at the end of the sidebar.
type Identifier interface {
	Identity(r *http.Request) (id Identity, ok bool) // called after Check passed
}

type Identity struct {
	Login string `json:"login"`
	Name  string `json:"name,omitempty"`
	Role  string `json:"role,omitempty"`
}
```

Sign out still posts to `/admin/api/logout` (your `Logout`), then the page asks `me` again and shows whatever the 401 offers. `PasswordAuth` has neither, so the self-hosted page is unchanged.

**Per-route authorisation.** `Check` alone is all or nothing: whoever passes it may use every admin route. An Auth that admits more than admins (team members who may only manage their own machines, say) also implements `Authorizer`:

```go
type Authorizer interface {
	Authorize(r *http.Request, a AdminAction) bool // false: 403
}

type AdminAction struct {
	Route  string // the route's pattern, e.g. "POST /admin/api/people/{id}/tokens"
	Write  bool   // the route changes something
	Person string // the {id} of a people route, or the owner of a tokens/{id} route's token ("" if none)
}
```

The server calls it after `Check` and, on writes, the `X-Branchwall: 1` check, for every admin route except `GET /admin/api/me` and `POST /admin/api/logout`. For `/admin/api/tokens/{id}` routes it looks the token's person up in the `Store` first, so "only their own tokens" is one comparison; an unknown token has no person, so refuse it unless the caller may do anything (an admin then gets the route's own 404). Match on `Route`, not on the request path. The stock settings page doesn't hide what a role can't do: a refused action shows the 403's text. `PasswordAuth` has no `Authorizer`, so self-hosted servers are unchanged.

### Settings page links

The stock settings page can link to an embedder's own pages from its sidebar (a hosted service's billing and display pages, say), without changing `web.FS`:

```go
srv, err := server.New(server.Options{
	// ...
	SettingsLinks: func(r *http.Request) []server.SettingsLink {
		return []server.SettingsLink{
			{Label: "Billing and account", URL: "/account/"},
			{Label: "Displays", URL: "/displays/"},
		}
	},
})
```

- `GET /admin/api/me` returns them as `"links": [{"label":…,"url":…}]`, next to the `Identity` fields, and the page lists them in order as the sidebar's last group, **More** (on a narrow screen, in the menu the sidebar folds into). The func is called for that route only, after `Auth.Check`, so it can depend on who is signed in (your `Auth` reads its own session from `r`): return no links for a role that can't use a page. The pages behind the links still check access themselves; a link is not a permission.
- `Label`: 1 to 40 characters, no control characters (trimmed). `URL`: an absolute path on the same host (`/account/`) or an `http`/`https` URL. Anything else (a relative path, `//host/`, `javascript:`, `data:`, user info, spaces, backslashes) is dropped with a warning in the log; at most six are shown. The page checks them again before making links.
- Links open in the same tab. A path is taken from the host root, not from where the settings page is mounted: behind a sub-path, put the prefix in the path.
- Without `SettingsLinks` (the self-hosted server) the sidebar has no such group and `me` has no `links`.

### Displays

Who may open the TV page, `GET /api/v1/state` and `GET /api/v1/stream`. Without `Options.Displays` nothing changes: one TV key (`Config.TVKey`, `?key=` then the `bw_tv` cookie), or no guard when it is empty. With it, every TV has its own credential and the embedder says which display it belongs to:

```go
type Displays interface {
	// id: non-empty and stable; ok=false (nil error) for an unknown, revoked,
	// expired or other workspace's credential.
	Display(ctx context.Context, credential string) (id string, ok bool, err error)
}

// Optional: where a TV page opened without a valid credential goes (303),
// e.g. a page showing a pairing code. "" keeps the 401.
type DisplayPairer interface {
	PairURL(r *http.Request) string
}

func SetTVCookie(w http.ResponseWriter, credential string, secure bool) // Secure: yours to say behind a TLS proxy
func (s *Server) DisconnectDisplay(id string) int
```

- The credential arrives the same ways as the TV key: `?key=<credential>` (the server then sets the cookie) or the `bw_tv` cookie. `SetTVCookie` sets that cookie from your own routes, so a display link (`/d/<secret>` on your mux: set the cookie, redirect to `/tv/`) or a device-code pairing never leaves the secret in the address bar.
- `Display` is called on every TV page, state, stream and pack file request, and again every minute for each open stream: a good place to record "last seen". Scope it by `WorkspaceFrom(ctx)` like a `Store`, store only a hash of the credential, and compare in constant time or by hash lookup. Credentials over 256 bytes are refused without asking.
- Wrong credentials count against the same per-address limit as wrong TV keys (10 a minute, then 429), and a blocked address is not passed to `Display`. Errors are answered like `Store` errors (503 for `ErrUnavailable`, a `UserError`'s status and text); an error on a stream's re-check keeps the stream open.
- **Revoking:** after revoking a display in your store, call `srv.DisconnectDisplay(id)` to end its open streams at once. A revocation the server is not told about (another process) still ends the stream at the next re-check, within a minute. The TV's reconnects get 401 and its cookie is dropped.
- The settings page's previews (`POST /admin/api/tv-pass`) get a random 12-hour pass of the server's own (`bwpv_…`), kept in memory and never sent to `Display`; a preview is not a display.
- `Config.TVKey` is ignored while `Displays` is set, and the settings page no longer warns that it is unset.
- Limits on how many displays a workspace may have belong in your store, where you create them; `Limits.MaxStreams` still caps open streams.
- **One screen per display:** set `Limits.OneStreamPerDisplay` and each display holds at most one stream. A newer stream from the same display (the same ID from `Display`, whatever credential or address it came with) ends the older one, which first gets `event: replaced` ([protocol](protocol.md#server--tv)). A TV that reloads takes its own place; one display link open on two screens keeps one of them off: the TV page that was replaced says "This display is open on another screen", stops polling and tries again about a minute later, so the two take turns at most once a minute instead of fighting. Viewers that are not a display (settings previews) are not affected and count only against `MaxStreams`. Without it a display may hold several streams, up to `MaxStreamsPerClient` from one address. It caps streams only: `GET /api/v1/state` still answers a valid credential, and the TV page polls it only while its stream is down and not replaced. With one stream per display, `MaxStreams` can be the display allowance plus a little room for previews.

### Views

A display can show a **view**, a named subset of the workspace's repos, instead of all of them ([protocol.md](protocol.md#views)). The views themselves live in the `Store` (`ViewStore`, above) and are edited on the settings page. Which display shows which view is the embedder's, through an optional extension of `Displays`:

```go
// Optional: called in place of Display, at the same times and with the same
// rules for ok and err.
type DisplayLooker interface {
	LookupDisplay(ctx context.Context, credential string) (info server.DisplayInfo, ok bool, err error)
}

type DisplayInfo struct {
	ID   string // as Display returns it
	View string // the view's name; "" for all repos
}
```

- A display found by `LookupDisplay` shows `info.View` and **its `?view=` is ignored**, also when `info.View` is `""`: the person at the TV can't switch or widen what it shows. Without `DisplayLooker`, `Display` works as before and every TV may pick its view with `?view=`, as on a self-hosted server.
- A view that does not exist (deleted, renamed, or views off on this plan) gets the unknown-view state: no repos, a `view-unknown` notice. Never all repos.
- After changing a display's view, call `srv.DisconnectDisplay(id)`: its stream ends and the TV reconnects with the new view at once. Otherwise the stream ends at its next re-check (within a minute), when `LookupDisplay` reports another view.
- The one lookup returns both the display and its view, so a store reads its display row once per request, as before.
- Settings-page previews (`bwpv_…` passes) are not displays: their `?view=` counts, so a displays page can preview a view with `/tv/?view=<name>`.
- Plans: set `Limits.MaxViews` per plan (negative for none). The server builds one state per view in use, so the cost grows with the number of views a workspace's open TVs show, not the number of TVs.

The self-hosted server keeps the single TV key: named display links on its settings page would need a table in `sqlitestore`, admin routes and a settings page, and are not built.

### Recording the wall

An embedder can record the wall's state, for example to show it later as it was. Set `Options.Recorder`:

```go
type StateRecorder interface {
	RecordState(ctx context.Context, st protocol.State) error
}
```

```go
type stateLog struct{ out *json.Encoder } // one state per line

func (l stateLog) RecordState(_ context.Context, st protocol.State) error {
	return l.out.Encode(st)
}

srv, err := server.New(server.Options{
	// ...
	Recorder:    stateLog{json.NewEncoder(file)},
	RecordEvery: time.Minute, // default 10 s
})
```

- **What it gets:** the state of all repos, built the same way as the TV's `GET /api/v1/state`: after the [privacy settings](privacy.md#privacy-controls), each person's own `hide`, the team policy on what agents may send, and `Limits.Markers`. What they hide is not in it. It is always the whole team's state, also when TVs show [views](#views), and it does not depend on a TV being connected. To show one view later, keep that view's repos (`Repos`), the ticker lines about them (`Events`) and no odd jobs.
- **When:** once at `Start`, after a change, and once more when the server stops. After a call returns the server waits at least `RecordEvery` before the next one (except the last); changes in the meantime become one call, with the state as it is by then, so something that comes and goes in between can be missed. A state can equal the one before it except for `GeneratedAt`, and the order of sessions within a repo is not fixed: compare before storing if space matters. Right after `Start` the state is nearly empty: sessions come back with each agent's next event, repos when the source has read them.
- **How:** from one goroutine of the server's own, one call at a time, in order. A slow recorder delays only its own next call, never the TVs, the agents or the settings page. An error is logged and the state is not offered again; the next call has the whole state anyway. A panic is not caught.
- **Memory:** the recorder may keep `st` after it returns, but must not change it or anything it points to: it shares slices and maps with the server.
- **Stopping:** `Close` (and `Done`) wait for the last call, `Close` until its own `ctx` ends. The `ctx` given to `RecordState` carries the workspace (`WorkspaceFrom`) and is never cancelled, so put a time limit on anything that can hang. Changes made after the stop began may not be in the last state. Without `Start`, nothing is recorded.
- **Reading it back:** `st` is plain JSON and decodes into `protocol.State`. Keep its `v` (`State.V`, today `protocol.Version`) with whatever you store: it says which form the state has. New fields can be added under the same `v`, and are simply missing from older recordings; removing or renaming a field, or changing what it means, raises `v`. A state names art packs by id and hash but does not hold their files.
- **State-file mode** has no privacy settings, so the recorder is not called there.

The server keeps no recording itself, and has no route or page to show one. A recording is a history of who worked where and when, which Branchwall otherwise does not keep: later changes to the privacy settings, `Config.Retention` and deleting a person do not reach what you stored, so how long to keep it, deleting it, and telling the people on the wall are yours ([privacy.md](privacy.md#how-long-it-is-kept)).

### PackStore

The installed art packs. `DiskPacks` (`OpenDiskPacks(dir)`) is the default. Unlike `Store` it takes no context: a `PackStore` belongs to one `Server`, so one workspace.

```go
type PackStore interface {
	List() []packs.Info
	Valid() []packs.Info
	Install(zip []byte, replace bool) (packs.Info, error) // *packs.Error → 400, *packs.ExistsError → 409
	Delete(id string) (bool, error)
	Scan() error
	Open(id, name string) (f io.ReadSeekCloser, hash string, ok bool)
}
```

Validate uploads with `packs.ReadZip` and `packs.Check` whatever the storage is: pack files are served to TVs and must never be anything but PNG or JSON. The server serves them at `/packs/{id}/{file}` behind the same TV credential check as the state (`Config.TVKey`, or `Options.Displays`), so a `PackStore` of your own needs no access check of its own; `Open` is only called for a request that passed it.

### RepoSource

`protocol.RepoSource` (in `pkg/protocol`) is how repo, branch, PR and CI data gets in. `*github.Source` implements it. `Subscribe(fn)` returns an unsubscribe func; the server subscribes in `New` and unsubscribes in `Close` (or when `Start`'s context ends), so a source that outlives a `Server` stops calling into it. The source's own goroutines (`github.Source.Run`) are yours to start and stop. The server also calls `SetTrunks(map[string]string)` on a source that has it, and `Server.NotifyRepoChanged(id)` calls `NotifyRepoChanged(id string) bool` on a source that has it.

### GitHub webhooks for many workspaces

One GitHub App sends the webhooks of all its installations to one URL. To fan them out:

```go
mux.HandleFunc("POST /github/webhook", func(w http.ResponseWriter, r *http.Request) {
	ev, err := github.ParseWebhook(w, r, appWebhookSecret) // 404/405/415/413/401/400 as *github.WebhookError
	if err != nil {
		var we *github.WebhookError
		errors.As(err, &we)
		http.Error(w, we.Msg, we.Status)
		return
	}
	for _, ws := range workspacesFor(ev.Installation, ev.Repo) { // yours: by installation id or repo
		switch ev.Kind {
		case github.EventRepo:
			ws.Server.NotifyRepoChanged(ev.Repo) // false if this workspace does not list the repo
		case github.EventCI, github.EventInstallation, github.EventPing:
			ws.Source.Deliver(ev) // targeted CI refresh; installation changes; marks webhooks as arriving
		}
	}
	w.WriteHeader(http.StatusAccepted)
})
```

- `ParseWebhook` checks the method, `Content-Type: application/json`, that `X-Hub-Signature-256` is well formed (before reading the body), a 5 MiB cap and the signature (constant time) before parsing. The cap stays at 5 MiB because the signature covers the whole body: a smaller one would refuse large pushes outright. Since an unsigned sender can still make you read 5 MiB, limit failures (401) per client in a receiver open to the internet, as the server's own route does (`Limits.WebhookFailuresPerMinute`). `VerifySignature` and `ParseEvent` are there for receivers that read the body themselves.
- `Event.Repo` is `github.com/<owner>/<name>` in lower case; `Event.Installation` is the App installation id (0 for repo or org webhooks).
- `NotifyRepoChanged` and `Deliver` do no I/O and are debounced per repo (2 s), so calling them on every workspace that lists a repo is cheap. Repos a workspace does not follow are ignored.
- `Server.NotifyRepoChanged` is enough on its own: CI events become a full resync, which costs a few more (mostly 304) calls than `Deliver`'s per-commit refresh.
- Each call counts as a working webhook: the source then polls every `ResyncEvery` (10 min) instead of `PollEvery` (2 min) for the next hour. A workspace that gets no deliveries keeps polling at `PollEvery`.

### Installation scoping (REQUIRED for multi-tenant embedders)

In App mode a `github.Source` finds each repo's installation by asking GitHub (`GET /repos/{owner}/{repo}/installation`, as the App). GitHub answers for **any** installation of the App. If one App serves many customers, a workspace that lists another customer's private repo would therefore sync it: its branches, PRs and CI would show on that workspace's TV.

An embedder that serves more than one customer from one App **must** scope each source to the installations its workspace owns:

```go
src, err := github.New(github.Config{AppID: appID, PrivateKeyPEM: pem,
	Installations: func() []int64 { return ws.InstallationIDs() }, // yours; called on every lookup and token request
})
// or, with a list you keep up to date yourself:
src.SetInstallations([]int64{4242})
```

With a list set, a repo whose installation is not on it is treated as one the App is not installed on: it does not sync, its health shows "GitHub App not installed on a repo", and no installation token is ever requested for any other installation (the lookup itself is made as the App and reveals only the installation id). The list may change at runtime: `Config.Installations` is called each time (it must be safe for concurrent use), and `SetInstallations` replaces the list at once and resyncs every repo. A repo whose installation leaves the list loses its picture at its next sync. An empty list allows nothing; scoping cannot be switched off on a source once set. Fill the list from your own record of which installation belongs to which customer (the `installation` webhook's `installation.id` and `account`, checked when the customer installs the App), never from the repo names a workspace asks for. Token mode (`Config.Token`) has no installations and ignores the list.

## What is stable

Nothing is versioned yet: the module is pre-1.0 and these may change in any release. In practice:

- **Meant to stay:** the shape of `Options`, `New`, `Start`, `Close`, `Done`, `Reload`, `Handler`, `PublicHandler`, `SetNotices`, `Notices`, `SetRetention`, `Retention`, `NotifyRepoChanged`, `DisconnectDisplay`, `SetTVCookie`, the `Store`, `Auth`, `PackStore`, `Displays` and `StateRecorder` interfaces and their optional extensions (`DisplayLooker`, `ViewStore` included), `UserError` and `ErrUnavailable`, `StoreAs` and `Wrapper`, `ClientIP`, `WithWorkspace` and `WorkspaceFrom`, and the wire types in `pkg/protocol` (versioned by `protocol.Version`). Changes to these will be called out in commit messages.
- **Likely to grow:** `Store` gains a method whenever the settings page stores something new. Embed `server.Store` in your type only if you want compile errors to tell you; otherwise add the method when you update.
- **Not stable:** `Config` and `ParseConfig` (they follow the binary's flags), `sqlitestore.TokenCommand`, `Engine`, `PersonInfo` and friends' JSON tags (they follow the settings page), the SQLite schema, and everything in `pkg/github` beyond `New`, `Config` (with `Installations`), `SetInstallations`, `Run`, `WebhookHandler`, `Deliver`, `NotifyRepoChanged`, `ParseWebhook`, `VerifySignature`, `ParseEvent`, `Event`, `WebhookError` and `Health` (with `ErrorPhrase` and the `Phrase…` and `Health…` constants).

## Per-workspace checklist

The rule is **one `Server` per workspace**. Everything below is per instance (no package-level state), so several `Server`s in one process share nothing; `TestTwoWorkspacesInOneProcess` checks that.

| Part | Where | Per workspace? |
|---|---|---|
| Live sessions (`Engine`) | `Server.engine` | yes, per `Server` |
| Settings snapshot | `Server.snap` | yes |
| Ticker (recent events) | `Server.ticker`, `Store.AddTicker` | yes; a shared store scopes by workspace |
| SSE hub, stream cap (50) | `Server.hub`, `Limits.MaxStreams` | yes; a cap across workspaces is the embedder's |
| Agent rate limit | `Server.agentLimit`, keyed by token id | yes |
| Admin sessions, sign-in rate limit | `PasswordAuth` | yes, one per `Server` by default |
| Packs | `PackStore` | yes |
| GitHub source | `Options.Source` | yes, one `*github.Source` per `Server` |
| GitHub webhooks | `Options.Webhook`, `github.ParseWebhook`, `Server.NotifyRepoChanged`, `Source.Deliver` | per `Server` when each has its own secret; one receiver for many ([above](#github-webhooks-for-many-workspaces)) |
| Background goroutines | `Start`: broadcaster, sweeper, status (health and notice times, every 5 s), retention (hourly; idle without a limit), housekeeping, the update-feed check when `Config.UpdateFeed` is set, and the recorder's loop when `Options.Recorder` is set | 5 (one more each with an update feed and a recorder), plus 1 waiting on the context, per `Server` |
| Agent tokens | `Store.TokenOwner` | per store |
| TV key, displays | `Config.TVKey`, `Options.Displays` | yes |
| Views, their encoders | `ViewStore`, `DisplayLooker`, `Limits.MaxViews`; one state encoder per view in use | yes, per `Server` |
| Notices | `Server.SetNotices`, `NoticeStore` | yes, per `Server` |
| History retention | `Config.Retention`, `Server.SetRetention`, `RetentionStore` | yes, per `Server` |
| Recorder | `Options.Recorder` | yes, per `Server`; one shared by several tells them apart by `WorkspaceFrom(ctx)` and must be safe for concurrent use |
| Static pages | `Options.Static` | yes, usually the same `fs.FS` |
| Settings page links | `Options.SettingsLinks` | yes, per `Server` (and per request) |
| Logger | `Options.Logger`, `github.Config.Logger` | yes |

With several workspaces behind one host or one GitHub App:

- Give each workspace's `github.Source` only that workspace's installations ([Installation scoping](#installation-scoping-required-for-multi-tenant-embedders)).
- The agent sends only its token, so the workspace must come from the host name (`acme.example.com`), and the store must check that the token belongs to that workspace.
- An `Auth` shared across workspaces must confirm in `Check` that the user belongs to *this* workspace.
- Add the workspace to logs with `logger.With("workspace", id)`.

The one shared piece is `github.SharedHTTPClient`, the connection pool every `Source` without its own `HTTPClient` uses: shared on purpose, and safe for concurrent use. Package-level variables that remain are constants and compiled regexps (validation rules, the default limits, and limits not in `Limits` such as `maxSessions`), plus `emptyState`, the fixed JSON for an empty state-file. None hold mutable state. Per-workspace limits go in `Options.Limits`.

The module has no router that picks a `Server` per request and no store other than SQLite: those are the embedder's.

## Running many servers in one process

Hundreds of `Server`s and `github.Source`s in one process work with the defaults. Three settings are worth knowing.

**One HTTP client for all sources.** A `github.Source` without `Config.HTTPClient` uses `github.SharedHTTPClient()`: one client per process on `github.NewTransport(64)`, a clone of `http.DefaultTransport` that keeps 64 idle connections to each host instead of 2. With many sources calling `api.github.com`, the default 2 would make most calls open a new TLS connection. To set your own timeout, proxy or instrumentation, build one client and pass it to every source:

```go
gh := &http.Client{Transport: github.NewTransport(64), Timeout: 15 * time.Second}
for _, ws := range workspaces {
	src, err := github.New(github.Config{ /* App or token */ HTTPClient: gh, Logger: log.With("workspace", ws.ID)})
	// ...
}
```

64 idle connections is plenty: each source runs at most 4 requests and syncs 2 repos at a time, and the sources' polls are jittered so they do not run in step. Each source still has its own ETag cache, memo and installation tokens, and each installation (or token) its own API rate budget.

**Request log.** `server.Config.RequestLog` is `"all"` by default: every request is logged at Info, which suits one team's server. With many workspaces the agent posts dominate the log. Set `RequestLog: server.RequestLogQuiet` (or `--request-log quiet`, `BRANCHWALL_REQUEST_LOG=quiet`): successful (2xx) requests faster than a second then go to Debug, while errors, other statuses and slow requests (including every closed TV stream) stay at Info. If your handler's level is Info, the Debug lines are not even formatted.

**Memory: `GOMEMLIMIT`.** The Go runtime lets the heap grow to twice the live heap before collecting (`GOGC=100`), so RSS is about twice the live heap. On a machine with a known memory budget, set a soft limit and leave `GOGC` alone:

```sh
GOMEMLIMIT=3000MiB   # for a 4 GB machine: leave room for the OS, stacks and fragmentation
```

The runtime then collects more often only when the heap nears the limit. It is a soft limit: if the live heap itself passes it, the process keeps running and spends more CPU in GC, and that CPU is the signal to add a machine. Do not set `GOGC=off` with it on a shared machine.

Each source's memo of answers that never change (commits, compares of two SHAs, merged PRs' commits) is a bounded LRU: 20,000 commits and 20,000 compares by default. `github.Config.MemoEntries` (at least 1,000) lowers it to cap the heap per source when there are many small workspaces.
