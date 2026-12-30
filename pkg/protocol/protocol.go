// Package protocol holds the wire formats shared by the agent, the server,
// the GitHub source and the TV page. docs/protocol.md describes the same
// formats in prose. Change both together.
package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ============================================================ agent -> server
//
// POST /api/v1/events
//   Authorization: Bearer <token>
//   Content-Type: application/json
//   Body: EventBatch, at most MaxBatchBytes, at most MaxBatchEvents events.
// Replies 202 {"accepted":n} on success, 400 on any invalid or unknown field,
// 401 for a bad token, 413 when too large.

const (
	Version        = 1
	MaxBatchBytes  = 64 << 10
	MaxBatchEvents = 200
)

// Kind is the agent's normalised hook event. The agent maps each tool's hook
// names to these (comments: the Claude Code names), so tool names and notification text never leave the machine.
type Kind string

const (
	KindSessionStart  Kind = "session_start"  // SessionStart
	KindPrompt        Kind = "prompt"         // UserPromptSubmit
	KindTool          Kind = "tool"           // PreToolUse, PostToolUse, PostToolUseFailure
	KindPermission    Kind = "permission"     // PermissionRequest, or Notification for a permission prompt
	KindStop          Kind = "stop"           // Stop, StopFailure, or Notification for an idle prompt
	KindSubagentStart Kind = "subagent_start" // SubagentStart
	KindSubagentStop  Kind = "subagent_stop"  // SubagentStop
	KindSessionEnd    Kind = "session_end"    // SessionEnd
)

var validKinds = map[Kind]bool{
	KindSessionStart: true, KindPrompt: true, KindTool: true, KindPermission: true,
	KindStop: true, KindSubagentStart: true, KindSubagentStop: true, KindSessionEnd: true,
}

// Agent is the AI coding tool a session runs in. branchwall-agent reports
// claude-code, codex and copilot; other is reserved.
type Agent string

const (
	AgentClaudeCode Agent = "claude-code"
	AgentCodex      Agent = "codex"
	AgentCopilot    Agent = "copilot"
	AgentOther      Agent = "other"
)

// Agents lists every Agent, in the order the settings page shows them.
var Agents = []Agent{AgentClaudeCode, AgentCodex, AgentCopilot, AgentOther}

// ValidAgent reports whether a is a known Agent.
func ValidAgent(a Agent) bool {
	for _, x := range Agents {
		if a == x {
			return true
		}
	}
	return false
}

// Workers lists the worker designs the TV can draw (web/tv/workers-<name>.js).
var Workers = []string{"peg", "bolt", "digby"}

// DefaultWorkers is the design each agent gets unless settings say otherwise.
var DefaultWorkers = map[Agent]string{
	AgentClaudeCode: "peg",
	AgentCodex:      "bolt",
	AgentCopilot:    "digby",
	AgentOther:      "peg",
}

// DefaultWorkerFor returns the default design for an agent ("peg" if unknown).
func DefaultWorkerFor(a Agent) string {
	if w, ok := DefaultWorkers[a]; ok {
		return w
	}
	return "peg"
}

// ValidWorker reports whether w names a built-in worker design. Installed
// worker packs are also valid designs; the server checks those itself.
func ValidWorker(w string) bool {
	for _, x := range Workers {
		if w == x {
			return true
		}
	}
	return false
}

type OS string

const (
	OSLinux   OS = "linux"
	OSWindows OS = "windows"
	OSMacOS   OS = "macos"
)

// Event is one hook firing. The person is never sent: the server takes it from the token.
type Event struct {
	Session string    `json:"session"`          // hex sha256(session_id + machine salt), 64 chars
	Kind    Kind      `json:"kind"`             //
	Repo    string    `json:"repo,omitempty"`   // "github.com/<owner>/<name>", lowercase, only if on the server's list
	Folder  string    `json:"folder,omitempty"` // last path element of cwd, only when Repo is empty and the machine opted in (share_folders); empty = a session "elsewhere"
	Branch  string    `json:"branch,omitempty"` // current git branch, with Repo (or with Folder when opted in); empty if detached, not a repo, or turned off (privacy off branch)
	Agent   Agent     `json:"agent,omitempty"`  // empty means claude-code
	OS      OS        `json:"os,omitempty"`     // empty when turned off (privacy off os); only sent empty to servers listing AcceptNoOS
	Remote  bool      `json:"remote"`           // SSH_CONNECTION was set; false when turned off (privacy off remote)
	At      time.Time `json:"at"`               // when the hook fired (agent clock, RFC 3339)
	// Name is the worker's own name, e.g. "Bret": from the chat title's
	// "[...]" (when the admin enabled display.chat_names) or else the
	// machine's default from `branchwall-agent name`. Must already be in
	// NormalizeName's form. Empty = none; the server keeps the last one seen.
	Name string `json:"name,omitempty"`
	// Unpushed is how many commits on Branch are not on the origin remote
	// as the agent last fetched it (0: none, or not known). Read from the
	// files under .git, at most MaxUnpushed.
	Unpushed int `json:"unpushed,omitempty"`
	// Hidden asks the server to keep this session off the TV: it accepts
	// the event but shows neither the session nor ticker lines about it.
	// Set by `branchwall-agent hide`. Sent only when true, so older
	// servers, which reject unknown fields, refuse the batch (400) and
	// nothing is shown there either.
	Hidden bool `json:"hidden,omitempty"`
}

// MaxUnpushed is the largest Event.Unpushed: the agent stops counting there.
const MaxUnpushed = 99

type EventBatch struct {
	V      int     `json:"v"` // Version
	Events []Event `json:"events"`
}

var (
	reSession = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reRepo    = regexp.MustCompile(`^[a-z0-9.-]+/[a-z0-9._-]+/[a-z0-9._-]+$`)
	reFolder  = regexp.MustCompile(`^[^/\\\x00-\x1f]{1,64}$`)
	reBranch  = regexp.MustCompile(`^[^\x00-\x1f ~^:?*\[\\]{1,200}$`)
)

// MaxNameRunes is the longest worker name, in runes.
const MaxNameRunes = 24

// NormalizeName checks a worker name and returns it in canonical form:
// surrounding white space trimmed and runs of spaces collapsed to one. A
// name is 1 to MaxNameRunes runes of Unicode letters and digits, space,
// '.', '-', '_' and '\”. The agent, the server and the settings page use
// the same rules.
func NormalizeName(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", errors.New("name is not valid UTF-8")
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("name is empty")
	}
	var b strings.Builder
	n := 0
	prevSpace := false
	for _, r := range s {
		if r == ' ' {
			if prevSpace {
				continue
			}
			prevSpace = true
		} else {
			prevSpace = false
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.' && r != '-' && r != '_' && r != '\'' {
				return "", fmt.Errorf("name may only use letters, digits, spaces and . - _ ' (not %q)", r)
			}
		}
		n++
		if n > MaxNameRunes {
			return "", fmt.Errorf("name is longer than %d characters", MaxNameRunes)
		}
		b.WriteRune(r)
	}
	return b.String(), nil
}

// Invisible reports whether r is a bidirectional control (embeddings,
// overrides and isolates U+202A–U+202E and U+2066–U+2069, the marks
// U+200E, U+200F and U+061C) or a zero-width character (U+200B–U+200D,
// U+2060, U+FEFF). In a name or branch they can reorder or hide what a
// screen shows ("Trojan Source"), so the server strips them.
func Invisible(r rune) bool {
	switch {
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069,
		r >= 0x200b && r <= 0x200f, r == 0x061c, r == 0x2060, r == 0xfeff:
		return true
	}
	return false
}

// StripInvisible returns s without the characters Invisible reports. It
// returns s itself when there are none.
func StripInvisible(s string) string {
	if strings.IndexFunc(s, Invisible) < 0 {
		return s
	}
	return strings.Map(func(r rune) rune {
		if Invisible(r) {
			return -1
		}
		return r
	}, s)
}

// ValidName reports whether s is a worker name already in canonical form,
// as Event.Name must be.
func ValidName(s string) bool {
	n, err := NormalizeName(s)
	return err == nil && n == s
}

// ValidRepoID reports whether s is a repo id such as "github.com/acme/widgets".
func ValidRepoID(s string) bool { return len(s) <= 200 && reRepo.MatchString(s) }

// ValidFolder reports whether s may be sent as Event.Folder.
func ValidFolder(s string) bool { return reFolder.MatchString(s) }

// ValidBranch reports whether s may be sent as Event.Branch or used as a trunk name.
func ValidBranch(s string) bool { return reBranch.MatchString(s) }

// DecodeBatch parses a request body strictly: unknown fields, trailing data and
// out-of-range values are errors. The caller limits the body to MaxBatchBytes.
func DecodeBatch(body []byte) (*EventBatch, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	var b EventBatch
	if err := dec.Decode(&b); err != nil {
		return nil, fmt.Errorf("bad json: %w", err)
	}
	if dec.More() {
		return nil, errors.New("trailing data")
	}
	if err := b.Validate(); err != nil {
		return nil, err
	}
	return &b, nil
}

func (b *EventBatch) Validate() error {
	if b.V != Version {
		return fmt.Errorf("unsupported version %d", b.V)
	}
	if len(b.Events) == 0 || len(b.Events) > MaxBatchEvents {
		return fmt.Errorf("need 1..%d events", MaxBatchEvents)
	}
	for i := range b.Events {
		if err := b.Events[i].Validate(); err != nil {
			return fmt.Errorf("event %d: %w", i, err)
		}
	}
	return nil
}

func (e *Event) Validate() error {
	switch {
	case !reSession.MatchString(e.Session):
		return errors.New("bad session")
	case !validKinds[e.Kind]:
		return errors.New("bad kind")
	case e.Repo != "" && e.Folder != "":
		return errors.New("repo and folder are exclusive")
	case e.Repo != "" && !reRepo.MatchString(e.Repo):
		return errors.New("bad repo")
	case e.Folder != "" && !reFolder.MatchString(e.Folder):
		return errors.New("bad folder")
	case e.Branch != "" && !reBranch.MatchString(e.Branch):
		return errors.New("bad branch")
	case e.Agent != "" && !ValidAgent(e.Agent):
		return errors.New("bad agent")
	case e.OS != "" && e.OS != OSLinux && e.OS != OSWindows && e.OS != OSMacOS:
		return errors.New("bad os")
	case e.At.IsZero():
		return errors.New("missing at")
	case e.Name != "" && !ValidName(e.Name):
		return errors.New("bad name")
	case e.Unpushed < 0 || e.Unpushed > MaxUnpushed || (e.Unpushed > 0 && e.Branch == ""):
		return errors.New("bad unpushed")
	}
	return nil
}

// GET /api/v1/repos (Bearer token) -> RepoList. The agent caches it and only
// sends Repo for entries on this list.
// Older agents ignore fields they do not know, so fields can be added.
type RepoList struct {
	Repos []string `json:"repos"`
	// ChatNames mirrors Display.ChatNames: whether the agent may read the
	// chat title to find a "[Name]" for the worker.
	ChatNames bool `json:"chat_names"`
	// AgentMin is the oldest agent version the server accepts without a
	// warning (see MinAgentVersion). Left out by older servers.
	AgentMin string `json:"agent_min,omitempty"`
	// Accepts lists what this server's event decoder takes beyond the
	// original protocol, so a newer agent knows what it may leave out.
	// Left out by older servers. See AcceptNoOS.
	Accepts []string `json:"accepts,omitempty"`
	// CollectOff is the team policy: optional fields (OptionalFields) no
	// agent of this workspace may send. Agents add them to what their
	// person turned off; a policy can only turn fields off. Left out when
	// empty and by older servers.
	CollectOff []string `json:"collect_off,omitempty"`
}

// AcceptNoOS in RepoList.Accepts: events may leave Event.OS out. Older
// servers answer 400 to such an event, so the agent of a person who
// turned the OS off sends nothing to them instead.
const AcceptNoOS = "no_os"

// The optional event fields a person (`branchwall-agent privacy`) or a
// team policy (RepoList.CollectOff) can turn off.
const (
	FieldRemote   = "remote"   // Event.Remote is false
	FieldOS       = "os"       // Event.OS is left out (servers listing AcceptNoOS)
	FieldBranch   = "branch"   // no Event.Branch, and so no Event.Unpushed
	FieldUnpushed = "unpushed" // no Event.Unpushed
	FieldWorker   = "worker"   // no Event.Name
	FieldDetail   = "detail"   // BasicKind: prompt sent as tool, no helper kinds
	FieldFolder   = "folder"   // no Event.Folder (nor branch) for work outside the listed repos
)

// OptionalFields lists them in the order the agent and the settings page
// show them.
var OptionalFields = []string{FieldRemote, FieldOS, FieldBranch, FieldUnpushed, FieldWorker, FieldDetail, FieldFolder}

// ValidOptionalField reports whether s is one of OptionalFields.
func ValidOptionalField(s string) bool {
	for _, f := range OptionalFields {
		if f == s {
			return true
		}
	}
	return false
}

// BasicKind maps a kind for FieldDetail off: prompt and tool are both
// tool, helper kinds are dropped (ok false), the rest are kept (permission
// included: waiting for approval is the board's main signal).
func BasicKind(k Kind) (Kind, bool) {
	switch k {
	case KindPrompt:
		return KindTool, true
	case KindSubagentStart, KindSubagentStop:
		return "", false
	}
	return k, true
}

// StripFields clears from e every optional field for which off reports
// true. keep is false when the event must not be sent or applied at all
// (a helper event with FieldDetail off). The agent uses it for its
// person's settings and the team policy; the server uses it to apply the
// team policy to events from agents too old to know it.
func (e *Event) StripFields(off func(field string) bool) (keep bool) {
	if off(FieldRemote) {
		e.Remote = false
	}
	if off(FieldOS) {
		e.OS = ""
	}
	if off(FieldBranch) {
		e.Branch, e.Unpushed = "", 0
	}
	if off(FieldUnpushed) {
		e.Unpushed = 0
	}
	if off(FieldFolder) && e.Repo == "" {
		e.Folder, e.Branch, e.Unpushed = "", "", 0
	}
	if off(FieldWorker) {
		e.Name = ""
	}
	if off(FieldDetail) {
		k, ok := BasicKind(e.Kind)
		if !ok {
			return false
		}
		e.Kind = k
	}
	return true
}

// GET /api/v1/whoami (Bearer token) -> WhoAmI. Used by `join` to check the token.
type WhoAmI struct {
	Person string `json:"person"`
	Name   string `json:"name"`
}

// ============================================================ server -> TV
//
// GET /api/v1/state   -> State (one snapshot)
// GET /api/v1/stream  -> text/event-stream; "event: state" with a full State
//                        as data on every change; "event: ping" with data
//                        {"t":"<server time, RFC 3339>"} every 20 s.
// The TV page computes layout itself; State is semantic, not positional.

type SessionState string

const (
	StateYourTurn SessionState = "yourturn" // after SessionStart or Stop
	StateThinking SessionState = "thinking"
	StateWorking  SessionState = "working"
	StateWaiting  SessionState = "waiting" // needs approval
	StateAsleep   SessionState = "asleep"  // no events for 30 min, decided by the server
)

type CI string // "", "pending", "pass", "fail"

const (
	CINone    CI = ""
	CIPending CI = "pending"
	CIPass    CI = "pass"
	CIFail    CI = "fail"
)

type MergeMethod string

const (
	MergeCommit MergeMethod = "merge"
	MergeSquash MergeMethod = "squash"
	MergeRebase MergeMethod = "rebase"
)

type State struct {
	// V is Version. States may be kept and read back later (docs/embedding.md
	// "Recording the wall"): adding a field keeps V, but removing or renaming
	// one, or changing what it means, must raise it.
	V           int               `json:"v"`
	GeneratedAt time.Time         `json:"generated_at"`
	Display     Display           `json:"display"`
	People      map[string]Person `json:"people"` // key = person id
	Repos       []RepoView        `json:"repos"`
	OddJobs     []Session         `json:"oddjobs"` // sessions with Folder, not Repo
	Events      []TickerEvent     `json:"events"`  // newest first, at most 30
	// Packs lists the installed art packs that passed validation. The TV
	// fetches their files from /packs/<id>/<file> and reloads a pack when
	// its hash changes.
	Packs []PackRef `json:"packs,omitempty"`
	// Health is how the server's own parts are doing (status.go); left
	// out when there is nothing to report, which a TV takes as healthy.
	Health *Health `json:"health,omitempty"`
	// Notices are the active notices from the people who run the server,
	// most severe first; left out when there are none.
	Notices []Notice `json:"notices,omitempty"`
	// View is the name of the view this state shows (docs/protocol.md
	// "Views"): only that view's repos, the sessions in them and the
	// ticker lines about them, and no odd jobs. Left out for all repos.
	View string `json:"view,omitempty"`
}

// PackRef is one installed art pack (docs/packs.md).
type PackRef struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Hash    string   `json:"hash"`    // content hash, 16 hex chars
	Workers bool     `json:"workers"` // the pack has a worker design, usable as Session.Worker
	Scene   []string `json:"scene"`   // styles the pack has scenery for: "pipes", "rail", "lines" (its own lines)
	// Directions the pack's scene can be drawn in ("right", "up", "down",
	// "left"), the first being its default; empty means right only.
	Directions []string `json:"directions,omitempty"`
}

type Display struct {
	Style    string `json:"style"`     // "pipes" | "rail" | "ledger"
	OddJobs  bool   `json:"oddjobs"`   // show the odd-jobs corner
	Nicks    bool   `json:"nicks"`     // show nicknames instead of repo names
	Timezone string `json:"timezone"`  // IANA name for the header clock, e.g. "Europe/London"
	DimFrom  string `json:"dim_from"`  // "18:00", empty = never dim
	DimUntil string `json:"dim_until"` // "08:00"
	// Workers picks the worker design per agent, e.g. {"claude-code":"peg"}.
	// Agents not in the map use DefaultWorkers. A person or a token can
	// override it; the server resolves the result into Session.Worker.
	Workers map[Agent]string `json:"workers,omitempty"`
	// Scene is the id of an installed pack whose scenery replaces the
	// built-in drawing; empty means built-in.
	Scene string `json:"scene,omitempty"`
	// Direction is the way the lines run: "right", "up", "down" or "left".
	// The Ledger style runs any way (empty: right). Otherwise only a scene
	// pack with its own lines can turn; the TV draws a pack only in a
	// direction it declares and otherwise uses the pack's first. Empty
	// means the pack's first direction.
	Direction string `json:"direction,omitempty"`
	// ChatNames lets agents name a worker from its chat title: a chat
	// titled "Fix login [Bret]" sends Event.Name "Bret". Off by default.
	ChatNames bool `json:"chat_names,omitempty"`
	// Layout is how the TV shows more repos than fit on one screen:
	// "pages" (the default; empty means pages) shows one screen at a time
	// and rotates, "scroll" puts every repo in one column and scrolls it
	// slowly up and down.
	Layout string `json:"layout,omitempty"`
	// ShowCursor shows the mouse pointer over the TV page. Hidden by
	// default, for a wall screen.
	ShowCursor bool `json:"show_cursor,omitempty"`
	// Zoom forces the TV's scale: N device pixels per scene pixel, in steps
	// of ZoomStep (0.25) from 0.25 to MaxZoom. Below 1 the pixel art is
	// drawn smaller than a screen pixel and smoothed; between whole numbers
	// its pixels are not all the same width. 0 (the default) is automatic:
	// the largest whole-number scale at which every repo fits. A TV page's
	// ?zoom= overrides it.
	Zoom float64 `json:"zoom,omitempty"`
	// CobwebHours is how long a branch goes without a session before
	// Pipeworks draws a cobweb on it: 0 (the default) straight away, -1
	// never, else 1 to MaxCobwebHours.
	CobwebHours int `json:"cobweb_hours,omitempty"`
	// Snow is settling snow on the TV, with any scene: "on", "off", or
	// empty (automatic) to snow only when the scene pack asks for it
	// ("weather": "snow").
	Snow string `json:"snow,omitempty"`
	// SleepAt is what a worker does when its session falls asleep: empty
	// (the default) sleeps where it is, on its branch; "home" walks back to
	// the repo's station and waits there, unseen, until the session wakes.
	SleepAt string `json:"sleep_at,omitempty"`
	// BranchLabel is where an open branch's name goes: empty (the default)
	// above the pipe near its start, "end" right of its tip, before the idle
	// note or after the worker's name.
	BranchLabel string `json:"branch_label,omitempty"`
	// IdleText is the note beside a branch with no session: empty (the
	// default) "no session 2d", "time" just "2d", "none" nothing.
	IdleText string `json:"idle_text,omitempty"`
	// AheadText is the sign between develop and the trunk: empty (the
	// default) "develop: 5 commits ahead of main", "ahead" "5 commits
	// ahead", "count" "5 commits", "none" no sign.
	AheadText string `json:"ahead_text,omitempty"`
	// HistoryDays is how far back each lane goes, in days: 0 (the default)
	// as far as fits, else 1 to MaxHistoryDays. Older trunk commits, merges
	// and branches with no session and nothing newer are left off.
	HistoryDays int `json:"history_days,omitempty"`
	// MergeAnim is what the TV shows when a branch is merged: empty (the
	// default) water running into the pipe (Pipeworks) or a train onto the
	// line (Branch Line), then confetti; "confetti" the confetti only;
	// "none" neither (the label still says it was merged).
	MergeAnim string `json:"merge_anim,omitempty"`
	// DeleteAnim is what the TV shows when a pushed branch is deleted:
	// empty (the default) it falls apart; "fade" it fades away in place;
	// "none" it just goes.
	DeleteAnim string `json:"delete_anim,omitempty"`
	// RowGap adds space between a lane's rows of branches (and between
	// the trunk and the first row), 0 (the default) to MaxRowGap steps of
	// 3 px in Pipeworks, 5 px in Branch Line. Lanes grow to fit.
	RowGap int `json:"row_gap,omitempty"`
	// BranchGap is how many commits' width of extra space is kept between
	// branches side by side on a row, and between their risers, 0 (the
	// default) to MaxBranchGap. More space can mean fewer branches shown.
	BranchGap int `json:"branch_gap,omitempty"`
	// OfflineAfter is how many seconds the TV waits, while it cannot reach
	// the server, before it shows the "Board paused" banner and dims the
	// scene: 0 (the default) means DefaultOfflineAfter, else
	// MinOfflineAfter to MaxOfflineAfter. A small chip shows sooner.
	OfflineAfter int `json:"offline_after,omitempty"`
	// HeaderPeople is what the header shows of the live sessions: empty or
	// "people" (the default) each person's helmet and count ("Alex 1 ·
	// IL 1"); "totals" one total ("3 sessions"), so the header does not
	// read as a comparison between people; "none" neither. The state chips
	// (working, waiting, ...) show either way.
	HeaderPeople string `json:"header_people,omitempty"`
	// Theme is the Ledger style's colours: empty or "dark" (the default)
	// dark graphite, "light" warm stone for bright rooms. The pixel-art
	// styles ignore it. A TV page's ?theme= overrides it.
	Theme string `json:"theme,omitempty"`
	// OSMarks is how the TV shows the operating system a session runs on,
	// after its worker's name: empty or "icons" (the default) a small
	// picture, "text" a short word ("linux", "win", "mac"), "none" nothing.
	// The mark of a remote session shows either way.
	OSMarks string `json:"os_marks,omitempty"`
	// Markers is which project markers the TV draws (milestones, labels,
	// releases, review states and so on; markers.go) and how. nil means
	// every kind the server allows, with the defaults.
	Markers *MarkerDisplay `json:"markers,omitempty"`
}

// DefaultOfflineAfter, MinOfflineAfter and MaxOfflineAfter bound
// Display.OfflineAfter, in seconds.
const (
	DefaultOfflineAfter = 60
	MinOfflineAfter     = 10
	MaxOfflineAfter     = 3600
)

// MaxRowGap and MaxBranchGap are the largest Display.RowGap and BranchGap.
const (
	MaxRowGap    = 4
	MaxBranchGap = 8
)

// MaxHistoryDays is the largest Display.HistoryDays.
const MaxHistoryDays = 365

// MaxCobwebHours is the largest Display.CobwebHours: 90 days.
const MaxCobwebHours = 90 * 24

// MaxZoom is the largest Display.Zoom.
const MaxZoom = 8

// ZoomStep is the step of Display.Zoom.
const ZoomStep = 0.25

// Display layouts.
const (
	LayoutPages  = "pages"
	LayoutScroll = "scroll"
)

type Person struct {
	Name  string `json:"name"`
	Color string `json:"color"` // helmet colour, "#rrggbb"
	// Anon marks the shared stand-in for everyone shown anonymously (key
	// AnonPerson): the TV draws the worker without a name tag. Name is
	// still "a worker", for TVs that do not know Anon.
	Anon bool `json:"anon,omitempty"`
}

// AnonPerson is the State.People key every anonymous person's sessions use.
const AnonPerson = "anon"

type Session struct {
	ID        string       `json:"id"`     // the agent's session hash, shortened to 12 chars
	Person    string       `json:"person"` // key into State.People
	Repo      string       `json:"repo,omitempty"`
	Folder    string       `json:"folder,omitempty"`
	Branch    string       `json:"branch,omitempty"`
	State     SessionState `json:"state"`
	Since     time.Time    `json:"since"` // when State last changed
	LastEvent time.Time    `json:"last_event"`
	OS        OS           `json:"os"`
	Agent     Agent        `json:"agent"`
	Worker    string       `json:"worker"` // design to draw (built-in or worker pack id), resolved by the server: token, then person, then display.workers, then DefaultWorkers
	Remote    bool         `json:"remote"`
	Subagents int          `json:"subagents"`
	// Name is the worker's own name, resolved by the server: the newest
	// non-empty Event.Name, else the token's name from settings, else empty
	// (the TV then shows the person's name).
	Name string `json:"name,omitempty"`
	// Unpushed is how many commits on Branch the agent saw that are not on
	// the remote yet (Event.Unpushed of the newest event).
	Unpushed int `json:"unpushed,omitempty"`
}

// MaxBranchesLimit is the highest per-repo MaxBranches setting.
const MaxBranchesLimit = 7

// RepoView is one lane on the TV: the repo's git picture (from GitHub) plus
// the live sessions in it (from agents).
type RepoView struct {
	RepoGit
	Nick string `json:"nick"`
	// MaxBranches is how many branches the TV shows for this repo: 0 = the
	// default (two rows), 1..MaxBranchesLimit = up to that many. Not called
	// "branches": RepoGit.Branches already has that name.
	MaxBranches int       `json:"max_branches,omitempty"`
	Sessions    []Session `json:"sessions"`
}

type TickerEvent struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"` // "ok" | "fail" | "warn" | "ci" | "tag" | "sleep" | "info"
	Repo string    `json:"repo,omitempty"`
	Text string    `json:"text"`
	// Person is the id of the person a line is about ("<name>'s session
	// …"), kept by the server so it can apply that person's privacy
	// setting when it builds the state. The server never sends it to TVs.
	Person string `json:"person,omitempty"`
}

// ============================================================ GitHub -> server
//
// RepoGit is what the GitHub source knows about one repo. With no GitHub App
// configured the server fills it from the JSON state file, or makes a minimal
// one from agent updates (trunk "main", one branch per live session).

type RepoGit struct {
	ID       string   `json:"id"`    // "github.com/<owner>/<name>", lowercase
	Name     string   `json:"name"`  // "<name>"
	Trunk    string   `json:"trunk"` // default branch, e.g. "main"
	TrunkCI  CI       `json:"trunk_ci"`
	Develop  *Develop `json:"develop,omitempty"` // present if the repo has a develop branch
	Commits  []Commit `json:"commits"`           // recent trunk commits, oldest first, at most 60
	Branches []Branch `json:"branches"`          // open branches plus branches merged in the last 7 days
	Tags     []Tag    `json:"tags"`              // tags pointing at commits in Commits
	Release  *Release `json:"release,omitempty"` // most recent release, if in the last 24 h (the train)
	// Milestones are the milestones the open PRs in Branches belong to
	// (PR.Milestone), soonest due first; left out when none.
	Milestones []Milestone `json:"milestones,omitempty"`
	Updated    time.Time   `json:"updated"`
}

type Develop struct {
	Name  string `json:"name"`
	Ahead int    `json:"ahead"` // commits on develop not on the trunk
	CI    CI     `json:"ci"`
}

type Commit struct {
	SHA    string      `json:"sha"` // 7 chars
	At     time.Time   `json:"at"`
	Merge  MergeMethod `json:"merge,omitempty"`  // set when this trunk commit landed a PR
	Branch string      `json:"branch,omitempty"` // the merged branch, when Merge is set
}

type Branch struct {
	Name    string    `json:"name"`
	Base    string    `json:"base"`               // branch it forked from (trunk or develop)
	ForkSHA string    `json:"fork_sha,omitempty"` // merge-base with Base, 7 chars
	Ahead   int       `json:"ahead"`
	Behind  int       `json:"behind"`
	CI      CI        `json:"ci"`
	Pushed  bool      `json:"pushed"` // false for branches known only from agents
	LastAt  time.Time `json:"last_at"`
	PR      *PR       `json:"pr,omitempty"`
	Merged  *Merged   `json:"merged,omitempty"`
}

type PR struct {
	Number int  `json:"number"`
	Draft  bool `json:"draft"`
	// The fields below are for the TV's markers (markers.go); all are left
	// out when empty, and only open PRs carry them.
	//
	// Labels are the PR's labels, in GitHub's order; the server keeps the
	// ones Display.Markers lets through.
	Labels []Label `json:"labels,omitempty"`
	// Milestone is the number of the PR's milestone in
	// RepoGit.Milestones, 0 for none.
	Milestone int `json:"milestone,omitempty"`
	// Review is where the PR's review stands; "" when unknown.
	Review Review `json:"review,omitempty"`
	// Conflict: GitHub says the PR cannot be merged as it is (merge
	// conflicts with its base).
	Conflict bool `json:"conflict,omitempty"`
	// Blocked: the PR has a label the display calls blocking
	// (MarkerDisplay.BlockedLabels). Set by the server.
	Blocked bool `json:"blocked,omitempty"`
	// Opened is when the PR was opened; Updated when anything on it last
	// changed (a push, a comment, a label).
	Opened  time.Time `json:"opened,omitzero"`
	Updated time.Time `json:"updated,omitzero"`
	// WaitingSince is when the PR started waiting for its next review: the
	// newest of its opening, its last review and its head commit. Zero
	// when it is a draft or already approved.
	WaitingSince time.Time `json:"waiting_since,omitzero"`
}

type Merged struct {
	Method MergeMethod `json:"method"`
	At     time.Time   `json:"at"`
	SHA    string      `json:"sha"` // the trunk commit it produced (merge or squash) or the last copied commit (rebase)
}

type Tag struct {
	Name string    `json:"name"`
	SHA  string    `json:"sha"`
	At   time.Time `json:"at"`
	// Release: a published GitHub release is made from this tag;
	// Prerelease: that release is marked as a pre-release.
	Release    bool `json:"release,omitempty"`
	Prerelease bool `json:"prerelease,omitempty"`
}

type Release struct {
	Tag string    `json:"tag"`
	At  time.Time `json:"at"`
}

// RepoSource is implemented by the GitHub source (pkg/github) and used by
// the server. Implementations must be safe for concurrent use.
type RepoSource interface {
	// SetRepos replaces the list of repos to follow (ids as in RepoGit.ID).
	SetRepos(ids []string)
	// Snapshot returns the current picture of one repo.
	Snapshot(id string) (RepoGit, bool)
	// Subscribe registers fn, called after a repo changes. ev is non-nil when
	// the change deserves a ticker line (merge, CI failure, tag, release).
	// The returned func unsubscribes fn (the server calls it when it is
	// closed); it must be safe to call more than once.
	Subscribe(fn func(id string, ev *TickerEvent)) (unsubscribe func())
}
