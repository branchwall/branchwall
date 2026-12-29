package server

import "unicode/utf8"

// minSecretLen is the shortest TV key or admin password the server does
// not warn about.
const minSecretLen = 12

// securityWarning is a setting that leaves the server more open than it
// may look: logged at start and listed on the Status page of the settings
// (GET /admin/api/status "security"). Not shown on the TVs.
type securityWarning struct {
	ID      string `json:"id"`
	Message string `json:"message"`
}

// securityWarnings lists what the configuration leaves open.
func (s *Server) securityWarnings() []securityWarning {
	out := []securityWarning{}
	switch n := utf8.RuneCountInString(s.cfg.TVKey); {
	case s.displays != nil:
		// Each display has its own credential; the TV key is not used.
	case n == 0:
		out = append(out, securityWarning{"tv-key-unset",
			"The TV page is open to anyone who can reach this server: set a TV key (--tv-key or BRANCHWALL_TV_KEY) unless the network itself is the access control."})
	case n < minSecretLen:
		out = append(out, securityWarning{"tv-key-short",
			"The TV key is short: use at least 12 random characters, e.g. from openssl rand -hex 16."})
	}
	if _, ok := s.auth.(*PasswordAuth); ok && s.cfg.AdminPassword != "" && utf8.RuneCountInString(s.cfg.AdminPassword) < minSecretLen {
		out = append(out, securityWarning{"admin-password-short",
			"The admin password is short: use at least 12 random characters, e.g. from openssl rand -base64 24."})
	}
	return out
}
