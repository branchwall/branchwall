package server

import (
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SettingsLink is a link the stock settings page shows in its header, next
// to Sign out: an embedder's own pages, such as billing or a list of
// displays. Options.SettingsLinks returns them; GET /admin/api/me carries
// them as "links".
type SettingsLink struct {
	// Label is the link's text: 1 to 40 characters, no control characters.
	Label string `json:"label"`
	// URL is an absolute path on the same host ("/account/") or an http or
	// https URL. Anything else (a relative path, "//host", javascript:) is
	// dropped.
	URL string `json:"url"`
}

// maxSettingsLinks is how many links the header shows; more are dropped.
const maxSettingsLinks = 6

// settingsLinksFor returns Options.SettingsLinks for r, without the links
// that break the rules on SettingsLink (each logged once per call).
func (s *Server) settingsLinksFor(r *http.Request) []SettingsLink {
	if s.settingsLinks == nil {
		return nil
	}
	var out []SettingsLink
	for _, l := range s.settingsLinks(r) {
		l.Label = strings.TrimSpace(l.Label)
		if !validSettingsLink(l) {
			s.log.Warn("settings link dropped: needs a label of 1 to 40 characters and an absolute path or http(s) URL", "label", l.Label)
			continue
		}
		if len(out) == maxSettingsLinks {
			s.log.Warn("settings links: only the first few are shown", "max", maxSettingsLinks)
			break
		}
		out = append(out, l)
	}
	return out
}

func validSettingsLink(l SettingsLink) bool {
	if n := utf8.RuneCountInString(l.Label); n == 0 || n > 40 || !utf8.ValidString(l.Label) ||
		strings.ContainsFunc(l.Label, unicode.IsControl) {
		return false
	}
	if l.URL == "" || len(l.URL) > 2048 || strings.ContainsFunc(l.URL, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) || r == '\\' }) {
		return false
	}
	u, err := url.Parse(l.URL)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "":
		// A path on this host: "/account/", never "//other.host/".
		return u.Host == "" && u.User == nil && strings.HasPrefix(l.URL, "/") && !strings.HasPrefix(l.URL, "//")
	case "http", "https":
		return u.Host != "" && u.User == nil
	}
	return false
}
