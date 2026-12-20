package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Views: a view is a named subset of the workspace's repos that a display
// can show instead of all of them, for example "platform" on the
// engineering TV and "mobile" by the mobile desks. A view keeps its repos'
// lanes, the sessions in those repos and the ticker lines about them.
// People in State.People stay workspace-wide (the TV's header counts only
// what the view shows); odd jobs (sessions outside the listed repos) show
// only on "all repos". The privacy settings apply in every view: a hidden
// repo or person stays hidden whatever a view lists.
//
// A TV asks for a view with ?view=<name> on its state and stream requests
// (the TV page passes its own ?view= on). A display whose Displays
// implementation is a DisplayLooker gets the view the embedder assigned
// instead, whatever the TV asks for. docs/protocol.md "Views" describes
// the API, docs/embedding.md the seams.

// View is one named subset of the repo list.
type View struct {
	// Name is 1 to MaxViewName of a-z, 0-9 and "-", starting and ending
	// with a letter or digit; see ValidViewName. It is what ?view= and an
	// embedder's assignment name.
	Name string `json:"name"`
	// Repos are repo ids (as in RepoConfig.ID), in the repo list's order
	// once saved. A repo may be in several views.
	Repos []string `json:"repos"`
}

// ViewStore is an optional Store extension that keeps the views. Without
// it the server has no views: GET and PUT /admin/api/views answer 404 and
// a TV that asks for a view gets the unknown-view state. The server finds
// it with StoreAs and reads the views on every reload.
type ViewStore interface {
	// Views returns the saved views, in any order. Never nil.
	Views(ctx context.Context) ([]View, error)
	// SetViews replaces every view. renamed maps an old name to its new
	// one for views the admin renamed in this change (never a name in
	// views that is also a key), so a store that assigns views to
	// displays by name can follow the rename in the same transaction; a
	// store without assignments ignores it. Assignments to a name that
	// is gone are the embedder's to keep or clear: the TV shows the
	// unknown-view notice for them.
	SetViews(ctx context.Context, views []View, renamed map[string]string) error
}

// MaxViewName is the longest view name.
const MaxViewName = 32

var reViewName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// reservedViews are names a view cannot have: "all" is what the settings
// page calls no view, and "tv", "guide" and "states" are the TV page's own
// ?view= modes (web/tv/README.md).
var reservedViews = map[string]bool{"all": true, "tv": true, "guide": true, "states": true}

// ValidViewName reports whether name can name a view.
func ValidViewName(name string) bool {
	return len(name) <= MaxViewName && reViewName.MatchString(name) && !reservedViews[name] && !strings.Contains(name, "--")
}

// NormalizeViews checks views and renamed as PUT /admin/api/views does
// and returns them in canonical form: names trimmed and lower case, each
// view's repos lower case, without duplicates and in the order of repos
// (the repo list; a repo not in it is an error), views sorted by name,
// renames whose new name is not among views dropped. max is the most
// views allowed (Limits.MaxViews).
func NormalizeViews(views []View, renamed map[string]string, repos []RepoConfig, max int) ([]View, map[string]string, error) {
	if len(views) > max {
		return nil, nil, fmt.Errorf("at most %d views", max)
	}
	order := make(map[string]int, len(repos))
	for i, r := range repos {
		order[r.ID] = i
	}
	out := make([]View, 0, len(views))
	names := map[string]bool{}
	for i, v := range views {
		name := strings.ToLower(strings.TrimSpace(v.Name))
		if !ValidViewName(name) {
			return nil, nil, fmt.Errorf("view %d: name %q must be 1 to %d of a-z, 0-9 and single dashes, not starting or ending with a dash, and not %q", i+1, v.Name, MaxViewName, slices.Sorted(maps.Keys(reservedViews)))
		}
		if names[name] {
			return nil, nil, fmt.Errorf("view %q is listed twice", name)
		}
		names[name] = true
		if len(v.Repos) > len(repos) {
			return nil, nil, fmt.Errorf("view %q lists more repos than the repo list has", name)
		}
		seen := map[string]bool{}
		rs := make([]string, 0, len(v.Repos))
		for _, id := range v.Repos {
			id = strings.ToLower(strings.TrimSpace(id))
			if _, ok := order[id]; !ok {
				return nil, nil, fmt.Errorf("view %q: repo %q is not on the repo list", name, id)
			}
			if !seen[id] {
				seen[id] = true
				rs = append(rs, id)
			}
		}
		sort.Slice(rs, func(a, b int) bool { return order[rs[a]] < order[rs[b]] })
		out = append(out, View{Name: name, Repos: rs})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	ren := map[string]string{}
	for from, to := range renamed {
		from, to = strings.ToLower(strings.TrimSpace(from)), strings.ToLower(strings.TrimSpace(to))
		if from == to || !names[to] || names[from] || !ValidViewName(from) {
			continue
		}
		ren[from] = to
	}
	return out, ren, nil
}

func (s *Server) viewStore() ViewStore {
	if s.limits.MaxViews < 0 {
		return nil
	}
	vs, _ := StoreAs[ViewStore](s.store)
	return vs
}

// errNoViews is returned by the admin routes when the Store has no
// ViewStore.
var errNoViews = errors.New("this server's store does not keep views")

// unknownViewNotice is the notice a TV that asked for a view that does not
// exist gets, in place of any repos.
const unknownViewNotice = "view-unknown"

// viewKey is what a request's view becomes as a hub and encoder key: the
// name, "" for all repos, or "!" for a name that could never be a view
// (it is never echoed back).
func viewKey(v string) string {
	if v == "" || ValidViewName(v) {
		return v
	}
	return "!"
}

// requestView is the view a TV request shows: the embedder's assignment
// for its display when there is one (a TV cannot widen or change what it
// shows), else its ?view=.
func requestView(a tvAccess, q string) string {
	if a.assigned {
		return viewKey(a.view)
	}
	return viewKey(q)
}

// unknownViewState is the state of a view that does not exist: the
// display settings and status, no repos, people, sessions or ticker
// lines, and a notice that says why.
func (s *Server) unknownViewState(view string) protocol.State {
	now := s.now().UTC()
	sn := s.snap.Load()
	text := "This screen asks for a view that does not exist. Check its link or its display in Settings."
	if view != "!" {
		text = "This screen asks for view '" + view + "', which does not exist. Check its link or its display in Settings."
	}
	n := protocol.Notice{ID: unknownViewNotice, Severity: protocol.NoticeWarning, Text: text, Start: now.Add(-time.Second)}
	st := protocol.State{
		V: protocol.Version, GeneratedAt: now, Display: sn.tvDisplay(),
		People: map[string]protocol.Person{}, Repos: []protocol.RepoView{}, OddJobs: []protocol.Session{}, Events: []protocol.TickerEvent{},
		Packs: sn.packRefs, Health: s.health(now),
		Notices: append([]protocol.Notice{n}, s.activeNotices(now)...),
	}
	// Kinds the server does not offer are off in every state (markers.go).
	st.Display.Markers, _ = effectiveMarkers(st.Display.Markers, *s.markers.Load())
	if view != "!" {
		st.View = view
	}
	return st
}

// viewsBody is GET /admin/api/views's answer and PUT's body and answer.
type viewsBody struct {
	Views []View `json:"views"`
	// Renamed maps old names to new ones (PUT only; see ViewStore).
	Renamed map[string]string `json:"renamed,omitempty"`
	// Max is Limits.MaxViews, 0 when views are off (answers only).
	Max int `json:"max"`
}

// viewsMaxBody is the largest PUT /admin/api/views body: every view may
// list every repo.
const viewsMaxBody = 1 << 20

// getViews serves GET /admin/api/views: the saved views, sorted by name,
// and how many are allowed (max 0: views are off here).
func (s *Server) getViews(w http.ResponseWriter, r *http.Request) {
	vs, _ := StoreAs[ViewStore](s.store)
	if vs == nil {
		httpError(w, http.StatusNotFound, errNoViews.Error())
		return
	}
	if s.limits.MaxViews < 0 {
		writeJSON(w, http.StatusOK, viewsBody{Views: []View{}})
		return
	}
	views, err := vs.Views(s.storeCtx(r))
	if err != nil {
		s.storeError(w, "read views", err)
		return
	}
	if views == nil {
		views = []View{}
	}
	sort.Slice(views, func(a, b int) bool { return views[a].Name < views[b].Name })
	writeJSON(w, http.StatusOK, viewsBody{Views: views, Max: s.limits.MaxViews})
}

// putViews serves PUT /admin/api/views: replaces every view. Each view's
// repos must be on the repo list.
func (s *Server) putViews(w http.ResponseWriter, r *http.Request) {
	vs, _ := StoreAs[ViewStore](s.store)
	if vs == nil {
		httpError(w, http.StatusNotFound, errNoViews.Error())
		return
	}
	if s.limits.MaxViews < 0 {
		httpError(w, http.StatusForbidden, "views are not available on this server")
		return
	}
	var body viewsBody
	if !decodeStrictMax(w, r, &body, viewsMaxBody) {
		return
	}
	repos, err := s.store.Repos(s.storeCtx(r))
	if err != nil {
		s.storeError(w, "save views", err)
		return
	}
	views, renamed, err := NormalizeViews(body.Views, body.Renamed, repos, s.limits.MaxViews)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := vs.SetViews(s.storeCtx(r), views, renamed); err != nil {
		s.storeError(w, "save views", err)
		return
	}
	s.settingsChanged()
	writeJSON(w, http.StatusOK, viewsBody{Views: views, Max: s.limits.MaxViews})
}
