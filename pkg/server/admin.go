package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/branchwall/branchwall/pkg/protocol"
)

const adminMaxBody = 64 << 10

var (
	rePersonID = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
	reColor    = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	reClock    = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
)

func (s *Server) adminRoutes(mux *http.ServeMux) {
	const p = "/admin/api/"
	mux.HandleFunc("POST "+p+"login", s.handleLogin)
	s.adminRoute(mux, "POST "+p+"logout", true, s.auth.Logout)
	s.adminRoute(mux, "GET "+p+"me", false, s.getMe)
	s.adminRoute(mux, "GET "+p+"display", false, s.getDisplay)
	s.adminRoute(mux, "PUT "+p+"display", true, s.putDisplay)
	s.adminRoute(mux, "GET "+p+"repos", false, s.getRepos)
	s.adminRoute(mux, "PUT "+p+"repos", true, s.putRepos)
	s.adminRoute(mux, "GET "+p+"people", false, s.getPeople)
	s.adminRoute(mux, "PUT "+p+"people/{id}", true, s.putPerson)
	s.adminRoute(mux, "DELETE "+p+"people/{id}", true, s.deletePerson)
	s.adminRoute(mux, "POST "+p+"people/{id}/tokens", true, s.createToken)
	s.adminRoute(mux, "PUT "+p+"tokens/{id}", true, s.putToken)
	s.adminRoute(mux, "DELETE "+p+"tokens/{id}", true, s.deleteToken)
	s.adminRoute(mux, "POST "+p+"tokens/{id}/code", true, s.createJoinCode)
	s.adminRoute(mux, "GET "+p+"views", false, s.getViews)
	s.adminRoute(mux, "PUT "+p+"views", true, s.putViews)
	s.adminRoute(mux, "GET "+p+"privacy", false, s.getPrivacy)
	s.adminRoute(mux, "PUT "+p+"privacy", true, s.putPrivacy)
	s.adminRoute(mux, "GET "+p+"status", false, s.getStatus)
	s.adminRoute(mux, "GET "+p+"agent-update", false, s.getAgentUpdate)
	s.adminRoute(mux, "PUT "+p+"agent-update", true, s.putAgentUpdate)
	s.adminRoute(mux, "GET "+p+"notices", false, s.getNotices)
	s.adminRoute(mux, "POST "+p+"notices", true, s.postNotice)
	s.adminRoute(mux, "DELETE "+p+"notices/{id}", true, s.deleteNotice)
	s.adminRoute(mux, "POST "+p+"tv-pass", true, s.postTVPass)
	s.adminRoute(mux, "GET "+p+"packs", false, s.withPacks(s.getPacks))
	s.adminRoute(mux, "POST "+p+"packs", true, s.withPacks(s.postPack))
	s.adminRoute(mux, "POST "+p+"packs/rescan", true, s.withPacks(s.rescanPacks))
	s.adminRoute(mux, "DELETE "+p+"packs/{id}", true, s.withPacks(s.deletePack))
	mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
		httpError(w, http.StatusNotFound, "no such admin route")
	})
}

// adminAvailable writes 503 and returns false when the admin API is off.
func (s *Server) adminAvailable(w http.ResponseWriter) bool {
	if err := s.auth.Available(); err != nil {
		httpError(w, http.StatusServiceUnavailable, err.Error())
		return false
	}
	if s.store == nil {
		httpError(w, http.StatusServiceUnavailable, "no data store")
		return false
	}
	return true
}

func csrfOK(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("X-Branchwall") != "1" {
		httpError(w, http.StatusForbidden, "missing X-Branchwall: 1 header")
		return false
	}
	return true
}

// adminRoute registers an admin route behind s.admin.
func (s *Server) adminRoute(mux *http.ServeMux, pattern string, write bool, h http.HandlerFunc) {
	mux.HandleFunc(pattern, s.admin(pattern, write, h))
}

// admin wraps a route with the availability, session, (for writes) CSRF
// and, when the Auth is an Authorizer, per-route checks.
func (s *Server) admin(pattern string, write bool, h http.HandlerFunc) http.HandlerFunc {
	_, route, _ := strings.Cut(pattern, " ")
	// Who is signed in, and signing out, are open to every session.
	everyone := route == "/admin/api/me" || route == "/admin/api/logout"
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.adminAvailable(w) {
			return
		}
		if !s.auth.Check(r) {
			s.signInFirst(w, r)
			return
		}
		if write && !csrfOK(w, r) {
			return
		}
		if az, ok := s.auth.(Authorizer); ok && !everyone {
			a := AdminAction{Route: pattern, Write: write}
			if strings.Contains(route, "/tokens/{id}") {
				person, err := s.tokenPerson(r, r.PathValue("id"))
				if err != nil {
					s.storeError(w, "read people", err)
					return
				}
				a.Person = person
			} else if strings.Contains(route, "/people/{id}") {
				a.Person = r.PathValue("id")
			}
			if !az.Authorize(r, a) {
				httpError(w, http.StatusForbidden, "your role in this workspace does not allow this")
				return
			}
		}
		h(w, r)
	}
}

// tokenPerson returns the person a token belongs to, or "" when there is
// no such token.
func (s *Server) tokenPerson(r *http.Request, tokenID string) (string, error) {
	people, err := s.store.People(s.storeCtx(r))
	if err != nil {
		return "", err
	}
	for _, p := range people {
		for _, t := range p.Tokens {
			if t.ID == tokenID {
				return p.ID, nil
			}
		}
	}
	return "", nil
}

// postTVPass serves POST /admin/api/tv-pass: it gives a signed-in browser a
// pass to the TV page in the TV cookie for 12 hours, so the settings page
// can show the TV page in its previews: the TV key, or with Displays a
// random pass of its own (a preview is not a display). The session cookie
// itself stays scoped to /admin/api/. 204 either way; without a TV key or
// Displays there is nothing to pass.
func (s *Server) postTVPass(w http.ResponseWriter, r *http.Request) {
	pass := s.cfg.TVKey
	if s.displays != nil {
		pass = s.passes.mint(s.now())
	}
	if pass != "" {
		http.SetCookie(w, &http.Cookie{
			Name: tvCookie, Value: pass, Path: "/", HttpOnly: true,
			SameSite: http.SameSiteLaxMode, Secure: isHTTPS(r), MaxAge: int(previewPassTTL / time.Second),
		})
	}
	w.WriteHeader(http.StatusNoContent)
}

// signInFirst answers 401, with the Auth's login link when it has one.
func (s *Server) signInFirst(w http.ResponseWriter, r *http.Request) {
	body := map[string]string{"error": "sign in first"}
	if ll, ok := s.auth.(LoginLinker); ok {
		if u, label := ll.LoginURL(r); u != "" {
			body["login_url"], body["login_label"] = u, label
		}
	}
	writeJSON(w, http.StatusUnauthorized, body)
}

// getMe serves GET /admin/api/me: the signed-in Identity, or {} when the
// Auth does not say.
func (s *Server) getMe(w http.ResponseWriter, r *http.Request) {
	// Identity's fields at the top level (none when it is unknown), and the
	// embedder's header links.
	var reply struct {
		*Identity
		Links []SettingsLink `json:"links,omitempty"`
		// Markers, only when the server allows fewer than every kind
		// (Limits.Markers), are the marker kinds the TV may draw: the
		// settings page shows the rest as not included.
		Markers *[]protocol.MarkerKind `json:"markers,omitempty"`
	}
	if mk := s.MarkerKinds(); len(mk) < len(protocol.MarkerKinds) {
		if mk == nil {
			mk = []protocol.MarkerKind{}
		}
		reply.Markers = &mk
	}
	if idf, ok := s.auth.(Identifier); ok {
		if id, ok := idf.Identity(r); ok {
			reply.Identity = &id
		}
	}
	reply.Links = s.settingsLinksFor(r)
	writeJSON(w, http.StatusOK, reply)
}

// decodeStrict reads a JSON body of at most adminMaxBody bytes into v,
// rejecting unknown fields and trailing data.
func decodeStrict(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeStrictMax(w, r, v, adminMaxBody)
}

// decodeStrictMax is decodeStrict with a body limit of its own.
func decodeStrictMax(w http.ResponseWriter, r *http.Request, v any, maxBody int64) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			httpError(w, http.StatusRequestEntityTooLarge, "body too large")
		} else {
			httpError(w, http.StatusBadRequest, "could not read body")
		}
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		httpError(w, http.StatusBadRequest, "bad json: "+err.Error())
		return false
	}
	if dec.More() {
		httpError(w, http.StatusBadRequest, "trailing data")
		return false
	}
	return true
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.adminAvailable(w) {
		return
	}
	s.auth.Login(w, r)
}

// settingsChanged reloads the snapshot and pushes a new state.
func (s *Server) settingsChanged() {
	if err := s.reload(); err != nil {
		s.log.Error("reload settings", "err", err)
	}
	s.changed()
}

// ------------------------------------------------------------------ display

func (s *Server) getDisplay(w http.ResponseWriter, r *http.Request) {
	d, err := s.store.Display(s.storeCtx(r))
	if err != nil {
		s.storeError(w, "read display", err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// validateDisplay checks a display setting; ps is the installed packs, for
// worker and scene choices.
func validateDisplay(d protocol.Display, ps packSet) error {
	if d.Style != "pipes" && d.Style != "rail" && d.Style != "ledger" {
		return errors.New(`style must be "pipes", "rail" or "ledger"`)
	}
	if d.Timezone != "" {
		if len(d.Timezone) > 64 {
			return errors.New("timezone too long")
		}
		if _, err := time.LoadLocation(d.Timezone); err != nil {
			return fmt.Errorf("unknown timezone %q", d.Timezone)
		}
	}
	if d.DimFrom != "" && !reClock.MatchString(d.DimFrom) {
		return errors.New(`dim_from must be "HH:MM" or empty`)
	}
	if d.DimUntil != "" && !reClock.MatchString(d.DimUntil) {
		return errors.New(`dim_until must be "HH:MM" or empty`)
	}
	if (d.DimFrom == "") != (d.DimUntil == "") {
		return errors.New("dim_from and dim_until go together")
	}
	for agent, w := range d.Workers {
		if !protocol.ValidAgent(agent) {
			return fmt.Errorf("unknown agent %q in workers", agent)
		}
		if !ps.validWorker(w) {
			return fmt.Errorf("unknown worker %q for %s", w, agent)
		}
	}
	if d.CobwebHours < -1 || d.CobwebHours > protocol.MaxCobwebHours {
		return fmt.Errorf("cobweb_hours must be -1 (never), 0 (straight away) or up to %d", protocol.MaxCobwebHours)
	}
	for _, f := range []struct {
		name, v string
		ok      []string
	}{
		{"branch_label", d.BranchLabel, []string{"", "end"}},
		{"idle_text", d.IdleText, []string{"", "time", "none"}},
		{"ahead_text", d.AheadText, []string{"", "ahead", "count", "none"}},
		{"merge_anim", d.MergeAnim, []string{"", "confetti", "none"}},
		{"delete_anim", d.DeleteAnim, []string{"", "fade", "none"}},
		{"header_people", d.HeaderPeople, []string{"", "people", "totals", "none"}},
		{"theme", d.Theme, []string{"", "dark", "light"}},
		{"os_marks", d.OSMarks, []string{"", "icons", "text", "none"}},
	} {
		if !slices.Contains(f.ok, f.v) {
			return fmt.Errorf("%s must be one of %q", f.name, f.ok)
		}
	}
	if d.HistoryDays < 0 || d.HistoryDays > protocol.MaxHistoryDays {
		return fmt.Errorf("history_days must be 0 (as far as fits) to %d", protocol.MaxHistoryDays)
	}
	if d.RowGap < 0 || d.RowGap > protocol.MaxRowGap {
		return fmt.Errorf("row_gap must be 0 to %d", protocol.MaxRowGap)
	}
	if d.BranchGap < 0 || d.BranchGap > protocol.MaxBranchGap {
		return fmt.Errorf("branch_gap must be 0 to %d", protocol.MaxBranchGap)
	}
	if d.OfflineAfter != 0 && (d.OfflineAfter < protocol.MinOfflineAfter || d.OfflineAfter > protocol.MaxOfflineAfter) {
		return fmt.Errorf("offline_after must be 0 (the default, %d s) or %d to %d seconds", protocol.DefaultOfflineAfter, protocol.MinOfflineAfter, protocol.MaxOfflineAfter)
	}
	if d.SleepAt != "" && d.SleepAt != "home" {
		return errors.New(`sleep_at must be "home" or empty (sleep in place)`)
	}
	if d.Snow != "" && d.Snow != "on" && d.Snow != "off" {
		return errors.New(`snow must be "on", "off" or empty (the scene pack decides)`)
	}
	if q := d.Zoom / protocol.ZoomStep; d.Zoom < 0 || d.Zoom > protocol.MaxZoom || q != math.Trunc(q) {
		return fmt.Errorf("zoom must be 0 (automatic) or %g to %d in steps of %g", protocol.ZoomStep, protocol.MaxZoom, protocol.ZoomStep)
	}
	if d.Layout != "" && d.Layout != protocol.LayoutPages && d.Layout != protocol.LayoutScroll {
		return errors.New(`layout must be "pages", "scroll" or empty`)
	}
	if err := d.Markers.Validate(); err != nil {
		return err
	}
	if d.Scene != "" && !ps.validScene(d.Scene) {
		return fmt.Errorf("scene %q is not an installed pack with scenery", d.Scene)
	}
	switch d.Direction {
	case "", "right", "up", "down", "left":
	default:
		return errors.New(`direction must be "right", "up", "down", "left" or empty (the scene pack's first)`)
	}
	return nil
}

func (s *Server) putDisplay(w http.ResponseWriter, r *http.Request) {
	var d protocol.Display
	if !decodeStrict(w, r, &d) {
		return
	}
	if err := validateDisplay(d, s.snap.Load().packs); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.SetDisplay(s.storeCtx(r), d); err != nil {
		s.storeError(w, "save display", err)
		return
	}
	s.settingsChanged()
	writeJSON(w, http.StatusOK, d)
}

// ------------------------------------------------------------------ repos

func (s *Server) getRepos(w http.ResponseWriter, r *http.Request) {
	repos, err := s.store.Repos(s.storeCtx(r))
	if err != nil {
		s.storeError(w, "read repos", err)
		return
	}
	writeJSON(w, http.StatusOK, repos)
}

func validateRepos(repos []RepoConfig, maxRepos int) error {
	if len(repos) > maxRepos {
		return fmt.Errorf("at most %d repos", maxRepos)
	}
	seen := map[string]bool{}
	for i := range repos {
		r := &repos[i]
		r.ID = strings.ToLower(strings.TrimSpace(r.ID))
		r.Nick = strings.TrimSpace(protocol.StripInvisible(r.Nick))
		r.Trunk = strings.TrimSpace(r.Trunk)
		if !protocol.ValidRepoID(r.ID) {
			return fmt.Errorf("repo %d: id must look like github.com/<owner>/<name>", i)
		}
		if seen[r.ID] {
			return fmt.Errorf("repo %s is listed twice", r.ID)
		}
		seen[r.ID] = true
		if utf8.RuneCountInString(r.Nick) > 40 || !utf8.ValidString(r.Nick) || hasControl(r.Nick) {
			return fmt.Errorf("repo %s: nick must be at most 40 printable characters", r.ID)
		}
		if r.Trunk != "" && !protocol.ValidBranch(r.Trunk) {
			return fmt.Errorf("repo %s: bad trunk branch name", r.ID)
		}
		if r.MaxBranches < 0 || r.MaxBranches > protocol.MaxBranchesLimit {
			return fmt.Errorf("repo %s: max_branches must be 0 (default) to %d", r.ID, protocol.MaxBranchesLimit)
		}
	}
	return nil
}

func hasControl(s string) bool {
	for _, c := range s {
		if c < 0x20 || c == 0x7f {
			return true
		}
	}
	return false
}

func (s *Server) putRepos(w http.ResponseWriter, r *http.Request) {
	var repos []RepoConfig
	if !decodeStrict(w, r, &repos) {
		return
	}
	if repos == nil {
		repos = []RepoConfig{}
	}
	if err := validateRepos(repos, s.limits.MaxRepos); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.SetRepos(s.storeCtx(r), repos); err != nil {
		s.storeError(w, "save repos", err)
		return
	}
	if err := s.reload(); err != nil {
		s.log.Error("reload settings", "err", err)
	}
	if s.source != nil && s.stateFile == nil {
		s.syncSourceRepos()
	}
	s.changed()
	writeJSON(w, http.StatusOK, repos)
}

// ------------------------------------------------------------------ people and tokens

func (s *Server) getPeople(w http.ResponseWriter, r *http.Request) {
	people, err := s.store.People(s.storeCtx(r))
	if err != nil {
		s.storeError(w, "read people", err)
		return
	}
	s.markOutdated(people)
	s.markUpdates(people)
	writeJSON(w, http.StatusOK, people)
}

// ValidPersonID reports whether id can be a person's id: 1 to 32 of a-z,
// 0-9 and -.
func ValidPersonID(id string) bool { return rePersonID.MatchString(id) }

// ValidatePerson checks a person's name and colour as the admin API does.
func ValidatePerson(name, color string) error {
	if name == "" || utf8.RuneCountInString(name) > 40 || hasControl(name) || !utf8.ValidString(name) {
		return errors.New("name must be 1 to 40 printable characters")
	}
	if !reColor.MatchString(color) {
		return errors.New(`color must look like "#4fb3ff"`)
	}
	return nil
}

func (s *Server) putPerson(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !rePersonID.MatchString(id) {
		httpError(w, http.StatusBadRequest, "person id must be 1 to 32 of a-z, 0-9 and -")
		return
	}
	var body struct {
		Name   string  `json:"name"`
		Color  string  `json:"color"`
		Worker *string `json:"worker"` // omitted = unchanged, "" = use the agent's design
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	body.Name = strings.TrimSpace(protocol.StripInvisible(body.Name))
	body.Color = strings.ToLower(body.Color)
	if err := ValidatePerson(body.Name, body.Color); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Worker != nil && *body.Worker != "" && !s.snap.Load().packs.validWorker(*body.Worker) {
		httpError(w, http.StatusBadRequest, fmt.Sprintf("unknown worker %q", *body.Worker))
		return
	}
	if err := s.store.UpsertPerson(s.storeCtx(r), id, body.Name, body.Color, s.now()); err != nil {
		s.storeError(w, "save person", err)
		return
	}
	if body.Worker != nil {
		if err := s.store.SetPersonWorker(s.storeCtx(r), id, *body.Worker); err != nil {
			s.storeError(w, "save person", err)
			return
		}
	}
	s.settingsChanged()
	out := map[string]any{"id": id, "name": body.Name, "color": body.Color}
	if body.Worker != nil {
		out["worker"] = *body.Worker
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deletePerson(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ok, err := s.store.DeletePerson(s.storeCtx(r), id)
	if err != nil {
		s.storeError(w, "delete person", err)
		return
	}
	if !ok {
		httpError(w, http.StatusNotFound, "no such person")
		return
	}
	s.engine.RemovePerson(id)
	s.settingsChanged()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Label string `json:"label"`
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	body.Label = strings.TrimSpace(protocol.StripInvisible(body.Label))
	if utf8.RuneCountInString(body.Label) > 40 || hasControl(body.Label) || !utf8.ValidString(body.Label) {
		httpError(w, http.StatusBadRequest, "label must be at most 40 printable characters")
		return
	}
	exists, err := s.store.PersonExists(s.storeCtx(r), id)
	if err != nil {
		s.storeError(w, "create token", err)
		return
	}
	if !exists {
		httpError(w, http.StatusNotFound, "no such person")
		return
	}
	tid, tok, err := s.store.CreateToken(s.storeCtx(r), id, body.Label, s.now())
	if err != nil {
		s.storeError(w, "create token", err)
		return
	}
	s.log.Info("token created", "person", id, "token_id", tid)
	out := map[string]string{"id": tid, "token": tok}
	// A join code for the paste-into-chat prompt, which must not hold the token.
	if code, expires, ok, err := s.newJoinCode(s.storeCtx(r), tid); err != nil {
		s.log.Error("create join code", "err", err)
	} else if ok {
		out["code"], out["code_expires"] = code, FormatTime(expires)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) putToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Worker *string `json:"worker"` // omitted = unchanged, "" = use the person's or the agent's design
		Name   *string `json:"name"`   // omitted = unchanged, "" = no name
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	if body.Worker == nil && body.Name == nil {
		httpError(w, http.StatusBadRequest, "nothing to change: send worker and/or name")
		return
	}
	if body.Worker != nil && *body.Worker != "" && !s.snap.Load().packs.validWorker(*body.Worker) {
		httpError(w, http.StatusBadRequest, fmt.Sprintf("unknown worker %q", *body.Worker))
		return
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
		n, err := protocol.NormalizeName(*body.Name)
		if err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
		*body.Name = n
	} else if body.Name != nil {
		*body.Name = ""
	}
	out := map[string]string{"id": id}
	if body.Worker != nil {
		ok, err := s.store.SetTokenWorker(s.storeCtx(r), id, *body.Worker)
		if err != nil {
			s.storeError(w, "save token", err)
			return
		}
		if !ok {
			httpError(w, http.StatusNotFound, "no such token")
			return
		}
		out["worker"] = *body.Worker
	}
	if body.Name != nil {
		ok, err := s.store.SetTokenName(s.storeCtx(r), id, *body.Name)
		if err != nil {
			s.storeError(w, "save token", err)
			return
		}
		if !ok {
			httpError(w, http.StatusNotFound, "no such token")
			return
		}
		out["name"] = *body.Name
	}
	s.settingsChanged()
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ok, err := s.store.DeleteToken(s.storeCtx(r), id)
	if err != nil {
		s.storeError(w, "revoke token", err)
		return
	}
	if !ok {
		httpError(w, http.StatusNotFound, "no such token")
		return
	}
	s.log.Info("token revoked", "token_id", id)
	if s.engine.RemoveToken(id) {
		s.changed()
	}
	w.WriteHeader(http.StatusNoContent)
}

// ------------------------------------------------------------------ status

func (s *Server) getStatus(w http.ResponseWriter, r *http.Request) {
	gh := "off"
	if s.source != nil && s.stateFile == nil {
		gh = "ok"
		if s.srcStat != nil {
			gh = s.srcStat()
		}
	}
	agents, err := s.store.Agents(s.storeCtx(r))
	if err != nil {
		s.storeError(w, "read status", err)
		return
	}
	now := s.now()
	st := map[string]any{
		"github": gh,
		// What the TVs show: the health section (null without a source)
		// and the notices showing now.
		"health":   s.health(now),
		"notices":  s.activeNotices(now),
		"agents":   agents,
		"sessions": s.engine.Len(),
		// For the settings page's "Add a machine" panel.
		"version":       s.version,
		"agent_release": s.agentRelease(),
		"agent_min":     s.minAgent,
		"public_url":    s.cfg.PublicURL,
		"install":       s.installScripts != nil,
		"join_codes":    s.joinCodes() != nil,
		// How long history is kept (read-only here: --retention, or the
		// hosted plan via SetRetention).
		"retention": s.retentionInfo(),
		// Settings that leave the server more open than it may look.
		"security": s.securityWarnings(),
	}
	if rel := s.feed.available(); rel != nil {
		st["server_update"] = rel
	}
	writeJSON(w, http.StatusOK, st)
}

// ------------------------------------------------------------------ agent updates

type agentUpdateSettings struct {
	protocol.AgentUpdatePolicy
	// Read-only, ignored on PUT:
	Versions []agentVersionsInfo `json:"versions"` // releases on the server, newest first
	Latest   string              `json:"latest"`   // newest release without a suffix
	Dist     bool                `json:"dist"`     // the server serves agent releases
	Editable bool                `json:"editable"` // the store can save the policy
}

func (s *Server) agentUpdateSettings() agentUpdateSettings {
	out := agentUpdateSettings{AgentUpdatePolicy: s.snap.Load().updatePolicy, Versions: s.distVersions(), Dist: s.dist != nil}
	_, out.Editable = StoreAs[AgentUpdateStore](s.store)
	if s.dist != nil {
		if l := latestVersion(s.dist.snapshot(), ""); l != nil {
			out.Latest = l.version
		}
	}
	return out
}

// getAgentUpdate serves GET /admin/api/agent-update.
func (s *Server) getAgentUpdate(w http.ResponseWriter, r *http.Request) {
	if s.dist != nil && r.URL.Query().Get("rescan") == "1" {
		s.dist.rescan()
	}
	writeJSON(w, http.StatusOK, s.agentUpdateSettings())
}

// putAgentUpdate serves PUT /admin/api/agent-update: {"mode":"notify","pin":""}.
func (s *Server) putAgentUpdate(w http.ResponseWriter, r *http.Request) {
	us, ok := StoreAs[AgentUpdateStore](s.store)
	if !ok {
		httpError(w, http.StatusNotImplemented, "this server's data store cannot save an agent update policy")
		return
	}
	var body protocol.AgentUpdatePolicy
	if !decodeStrict(w, r, &body) {
		return
	}
	if err := body.Validate(); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	body = body.Normalize()
	if body.Pin != "" {
		var v *distVersion
		if s.dist != nil {
			v = findVersion(s.dist.snapshot(), body.Pin)
		}
		if v == nil {
			httpError(w, http.StatusBadRequest, "version "+body.Pin+" is not among this server's agent releases")
			return
		}
		body.Pin = v.version
	}
	if err := us.SetAgentUpdatePolicy(s.storeCtx(r), body); err != nil {
		s.storeError(w, "save agent update policy", err)
		return
	}
	s.log.Info("agent update policy changed", "mode", body.Mode, "pin", body.Pin)
	s.settingsChanged()
	writeJSON(w, http.StatusOK, s.agentUpdateSettings())
}

// ------------------------------------------------------------------ privacy

// getPrivacy serves GET /admin/api/privacy: the workspace's privacy
// settings, with everyone's real name (the settings page is for admins).
func (s *Server) getPrivacy(w http.ResponseWriter, r *http.Request) {
	ps := s.privacyStore()
	if ps == nil {
		httpError(w, http.StatusNotFound, errNoPrivacy.Error())
		return
	}
	p, err := ps.Privacy(s.storeCtx(r))
	if err != nil {
		s.storeError(w, "read privacy", err)
		return
	}
	if np, err := NormalizePrivacy(p); err == nil {
		p = np
	} else {
		// Show what is saved (and applied) rather than nothing.
		s.log.Warn("saved privacy settings are not valid", "err", err)
	}
	writeJSON(w, http.StatusOK, p)
}

// putPrivacy serves PUT /admin/api/privacy: replaces the settings. People
// who do not exist are dropped.
func (s *Server) putPrivacy(w http.ResponseWriter, r *http.Request) {
	ps := s.privacyStore()
	if ps == nil {
		httpError(w, http.StatusNotFound, errNoPrivacy.Error())
		return
	}
	var body Privacy
	if !decodeStrict(w, r, &body) {
		return
	}
	p, err := NormalizePrivacy(body)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.privMu.Lock()
	defer s.privMu.Unlock()
	people, err := s.store.People(s.storeCtx(r))
	if err != nil {
		s.storeError(w, "save privacy", err)
		return
	}
	known := make(map[string]bool, len(people))
	for _, pi := range people {
		known[pi.ID] = true
	}
	for id := range p.People {
		if !known[id] {
			delete(p.People, id)
		}
	}
	if err := ps.SetPrivacy(s.storeCtx(r), p); err != nil {
		s.storeError(w, "save privacy", err)
		return
	}
	if err := s.reload(); err != nil {
		s.log.Error("reload settings", "err", err)
	}
	if pol := s.snap.Load().privacy.collectOff; len(pol) > 0 {
		// The team policy applies to sessions already on the TV too.
		s.engine.StripFields(func(f string) bool { return pol[f] })
	}
	if s.source != nil && s.stateFile == nil {
		s.syncSourceRepos() // hidden repos are not fetched
	}
	s.changed()
	writeJSON(w, http.StatusOK, p)
}
