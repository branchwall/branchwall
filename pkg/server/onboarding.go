package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// This file holds what adding a machine needs: one-use join codes
// (POST /api/v1/join and the admin route that makes them) and the install
// scripts at /install.sh and /install.ps1.

// onboardingRoutes registers the join endpoint and the install scripts. They
// are agent-facing, so they are on the public listener too.
func (s *Server) onboardingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/join", s.handleJoin)
	if s.installScripts != nil {
		mux.HandleFunc("GET /install.sh", s.serveScript("install-agent.sh", "text/x-shellscript; charset=utf-8"))
		mux.HandleFunc("GET /install.ps1", s.serveScript("install-agent.ps1", "text/plain; charset=utf-8"))
	}
}

// serveScript serves one install script. The scripts hold one marker
// line (servedLine), which the server fills in with its own address and
// whether it serves agent releases, so `curl …/install.sh | sh -s BWJ-…`
// can join without the address being typed again. The script still
// downloads the agent from GitHub first; this server's releases are its
// fallback when that fails. Everything else is
// byte for byte the file in the repo: the docs show how to compare.
func (s *Server) serveScript(name, ctype string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := fs.ReadFile(s.installScripts, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		b = fillServedLine(name, b, s.scriptBase(r), s.dist != nil && len(s.dist.snapshot()) > 0)
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(b)
	}
}

// The marker lines in deploy/install-agent.sh and .ps1, exactly once each.
const (
	servedLineSh  = "SERVED_BY='' SERVED_DIST=''  # filled in by the server that serves this script"
	servedLinePS1 = "$ServedBy = ''; $ServedDist = ''  # filled in by the server that serves this script"
)

// fillServedLine writes base and dist into the script's marker line. A
// script without exactly one marker, or a base that is not a plain
// http(s) URL, is served unchanged.
func fillServedLine(name string, b []byte, base string, dist bool) []byte {
	if !safeScriptURL(base) {
		return b
	}
	d := ""
	if dist {
		d = "1"
	}
	var marker, filled string
	switch name {
	case "install-agent.sh":
		marker = servedLineSh
		filled = "SERVED_BY='" + base + "' SERVED_DIST='" + d + "'  # filled in by the server that serves this script"
	case "install-agent.ps1":
		marker = servedLinePS1
		filled = "$ServedBy = '" + base + "'; $ServedDist = '" + d + "'  # filled in by the server that serves this script"
	default:
		return b
	}
	if strings.Count(string(b), marker) != 1 {
		return b
	}
	return []byte(strings.Replace(string(b), marker, filled, 1))
}

// safeScriptURL reports whether u can go between single quotes in sh and
// PowerShell as it is: http(s), a host, and only URL characters that
// neither shell treats specially inside single quotes.
func safeScriptURL(u string) bool {
	if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		return false
	}
	pu, err := url.Parse(u)
	if err != nil || pu.Host == "" || pu.User != nil || pu.RawQuery != "" || pu.Fragment != "" {
		return false
	}
	for _, c := range u {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune(":/.-_[]~%", c)
		if !ok {
			return false
		}
	}
	return true
}

// scriptBase is the server address written into a served install script:
// --public-url when set, else the address the request came to (as for
// agent download links).
func (s *Server) scriptBase(r *http.Request) string {
	if s.cfg.PublicURL != "" {
		return s.cfg.PublicURL
	}
	if r.Host == "" {
		return ""
	}
	scheme := "http"
	if forwardedHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// joinCodes returns the store's join code support, or nil.
func (s *Server) joinCodes() JoinCodeStore {
	if s.store == nil || s.stateFile != nil {
		return nil
	}
	js, _ := StoreAs[JoinCodeStore](s.store)
	return js
}

// parseJoinCodePrefix checks Options.JoinCodePrefix and returns its route.
func parseJoinCodePrefix(p string) (string, error) {
	if p == "" || p == protocol.JoinCodePrefix {
		return "", nil
	}
	route, ok := strings.CutPrefix(p, protocol.JoinCodePrefix)
	if route, ok2 := strings.CutSuffix(route, "-"); ok && ok2 && protocol.ValidJoinRoute(route) {
		return route, nil
	}
	return "", fmt.Errorf("server: bad JoinCodePrefix %q: want %q or %q followed by 1 to %d of A-Z and 0-9 and \"-\"",
		p, protocol.JoinCodePrefix, protocol.JoinCodePrefix, protocol.MaxJoinRouteLen)
}

func hashJoinCode(code string) []byte {
	h := sha256.Sum256([]byte("branchwall-join-code\x00" + code))
	return h[:]
}

// newJoinCode makes and saves a code for a token. ok is false when the
// store has no join codes.
func (s *Server) newJoinCode(ctx context.Context, tokenID string) (code string, expires time.Time, ok bool, err error) {
	js := s.joinCodes()
	if js == nil {
		return "", time.Time{}, false, nil
	}
	b := make([]byte, protocol.JoinCodeGroups*protocol.JoinCodeGroupLen)
	rand.Read(b)
	code = protocol.FormatRoutedJoinCode(s.joinRoute, b)
	now := s.now()
	expires = now.Add(protocol.JoinCodeTTL * time.Minute).Truncate(time.Second)
	if err := js.CreateJoinCode(ctx, tokenID, hashJoinCode(code), expires, now); err != nil {
		return "", time.Time{}, false, err
	}
	return code, expires, true, nil
}

// handleJoin serves POST /api/v1/join: no token, rate-limited per address
// and overall. An unknown, used and expired code all get the same 404.
func (s *Server) handleJoin(w http.ResponseWriter, r *http.Request) {
	js := s.joinCodes()
	if js == nil {
		httpError(w, http.StatusNotFound, "join codes are not available on this server")
		return
	}
	// Per address every attempt counts; overall only failures, so a
	// flood of bad codes cannot lock out everyone's good ones for long.
	if s.joinGlobal.blocked("") || !s.joinLimit.allow(rateKey(ClientIP(r))) {
		w.Header().Set("Retry-After", "60")
		httpError(w, http.StatusTooManyRequests, "too many join attempts; wait a minute")
		return
	}
	failed := func() { s.joinGlobal.allow("") }
	var req protocol.JoinRequest
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil || json.Unmarshal(body, &req) != nil {
		failed()
		httpError(w, http.StatusBadRequest, "body must be {\"code\":\"BWJ-…\"}")
		return
	}
	code, ok := protocol.NormalizeJoinCode(req.Code)
	if !ok {
		failed()
		httpError(w, http.StatusBadRequest, "malformed join code")
		return
	}
	if route, _ := protocol.JoinCodeRoute(code); route != s.joinRoute {
		failed()
		s.log.Info("join code for another route refused", "remote", ClientIP(r))
		httpError(w, http.StatusNotFound, "unknown, used or expired join code")
		return
	}
	ctx, now := s.storeCtx(r), s.now()
	var tokenID, person, label, token string
	if req.Check {
		tokenID, person, label, ok, err = js.PeekJoinCode(ctx, hashJoinCode(code), now)
	} else {
		tokenID, person, label, token, ok, err = js.RedeemJoinCode(ctx, hashJoinCode(code), now)
	}
	if err != nil {
		// An outage is 503, not 404: the code may well be good.
		if _, _, isUser := userError(err); isUser {
			s.storeError(w, "join", err)
		} else {
			s.log.Error("join", "err", err)
			storeUnavailable(w)
		}
		return
	}
	if !ok {
		failed()
		s.log.Info("join code refused", "remote", ClientIP(r))
		httpError(w, http.StatusNotFound, "unknown, used or expired join code")
		return
	}
	name := person
	if p, ok := s.snap.Load().people[person]; ok && p.Name != "" {
		name = p.Name
	}
	if !req.Check {
		s.log.Info("join code redeemed", "person", person, "token_id", tokenID)
		s.touch(ctx, tokenID, person, r.Header.Get(protocol.AgentHeader), r.Header.Get(protocol.AgentBuildHeader))
	}
	writeJSON(w, http.StatusOK, protocol.JoinReply{Person: person, Name: name, Label: label, Token: token})
}

// createJoinCode serves POST /admin/api/tokens/{id}/code: a new code for an
// existing token. Redeeming it replaces the token's secret, so a machine
// already using the token stops until it joins again.
func (s *Server) createJoinCode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	exists := false
	people, err := s.store.People(s.storeCtx(r))
	if err != nil {
		s.storeError(w, "create join code", err)
		return
	}
	for _, p := range people {
		for _, t := range p.Tokens {
			exists = exists || t.ID == id
		}
	}
	if !exists {
		httpError(w, http.StatusNotFound, "no such token")
		return
	}
	code, expires, ok, err := s.newJoinCode(s.storeCtx(r), id)
	if err != nil {
		s.storeError(w, "create join code", err)
		return
	}
	if !ok {
		httpError(w, http.StatusNotImplemented, "this server's store has no join codes")
		return
	}
	s.log.Info("join code created", "token_id", id)
	writeJSON(w, http.StatusOK, map[string]string{"id": id, "code": code, "code_expires": FormatTime(expires)})
}

// agentRelease is the release tag install commands pin: the server's own
// version when it is a plain release tag (v1.2.3), else "" (the latest).
func (s *Server) agentRelease() string {
	v := s.version
	if v == "" || v[0] != 'v' {
		return ""
	}
	if _, ok := protocol.ParseVersion(v); !ok {
		return ""
	}
	for _, c := range v[1:] {
		if c != '.' && (c < '0' || c > '9') {
			return "" // v1.2.3-4-gabc: a build between releases
		}
	}
	return v
}

// markOutdated sets AgentOutdated on tokens whose agent is older than the
// server's minimum.
func (s *Server) markOutdated(people []PersonInfo) {
	for i := range people {
		for j := range people[i].Tokens {
			t := &people[i].Tokens[j]
			t.AgentOutdated = t.Agent != nil && protocol.AgentOutdated(t.Agent.Version, s.minAgent)
		}
	}
}
