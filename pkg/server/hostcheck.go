package server

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// The Host check stops DNS rebinding: a web page on another site, opened
// by someone on the server's network, points its own name at the server's
// address and then reads the TV state or drives the settings page as
// "itself". Browsers send the page's name in Host, so the pages and APIs a
// browser uses (TV, state, stream, pack files, settings, admin API) answer only to
// names the server knows: the --public-url host, the --listen host,
// localhost, IP addresses, single-label names (bare hostnames such as
// "branchwall", which an outside site cannot point anywhere) and the names
// in Config.AllowedHosts. The agent API (tokens), join codes, install
// scripts, downloads and webhooks are not browser-facing and are not checked.

// ParseAllowedHosts parses a comma-separated list of host names for
// Config.AllowedHosts: "tv.example.com, *.example.net". "*.example.net"
// allows every name under example.net (not example.net itself); "*" alone
// turns the Host check off. Ports are not part of a name.
func ParseAllowedHosts(s string) ([]string, error) {
	var out []string
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(f)), ".")
		if f == "" {
			continue
		}
		if f == "*" {
			out = append(out, f)
			continue
		}
		name := strings.TrimPrefix(f, "*.")
		if !validHostName(name) {
			return nil, fmt.Errorf("bad allowed host %q: want a host name such as tv.example.com or *.example.com, without a port", f)
		}
		out = append(out, f)
	}
	return out, nil
}

// validHostName reports whether s looks like a DNS name: labels of
// letters, digits, '-' and '_', separated by dots.
func validHostName(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for _, l := range strings.Split(s, ".") {
		if l == "" || len(l) > 63 {
			return false
		}
		for _, c := range l {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

// hostPolicy decides which Host values the browser-facing routes accept.
type hostPolicy struct {
	any      bool
	exact    map[string]bool
	suffixes []string // ".example.com" for "*.example.com"
}

func newHostPolicy(cfg Config) *hostPolicy {
	p := &hostPolicy{exact: map[string]bool{}}
	if cfg.PublicURL != "" {
		if u, err := url.Parse(cfg.PublicURL); err == nil && u.Hostname() != "" {
			p.exact[normalHost(u.Hostname())] = true
		}
	}
	if cfg.Listen != "" {
		if h, _, err := net.SplitHostPort(cfg.Listen); err == nil && h != "" {
			p.exact[normalHost(h)] = true
		}
	}
	for _, h := range cfg.AllowedHosts {
		h = normalHost(h)
		switch {
		case h == "*":
			p.any = true
		case strings.HasPrefix(h, "*."):
			p.suffixes = append(p.suffixes, h[1:])
		case h != "":
			p.exact[h] = true
		}
	}
	return p
}

func normalHost(h string) string {
	return strings.TrimSuffix(strings.ToLower(strings.Trim(h, "[]")), ".")
}

// hostOnly is the name part of a Host header, without a port.
func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return normalHost(h)
	}
	return normalHost(hostport)
}

// allowed reports whether a request with this Host header may be served.
func (p *hostPolicy) allowed(hostport string) bool {
	if p.any || hostport == "" {
		return true // HTTP/1.0 without Host is not a browser
	}
	h := hostOnly(hostport)
	if _, err := netip.ParseAddr(h); err == nil {
		return true
	}
	if !strings.Contains(h, ".") || h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true // single label, or loopback by definition (RFC 6761)
	}
	if p.exact[h] {
		return true
	}
	for _, s := range p.suffixes {
		if strings.HasSuffix(h, s) {
			return true
		}
	}
	return false
}

// hostChecked reports whether the Host check applies to a path: the pages
// and APIs a browser uses.
func hostChecked(path string) bool {
	switch {
	case path == "/", path == "/api/v1/state", path == "/api/v1/stream":
		return true
	case strings.HasPrefix(path, "/tv/"), strings.HasPrefix(path, "/settings/"), strings.HasPrefix(path, "/admin/"),
		strings.HasPrefix(path, "/packs/"):
		return true
	}
	return false
}

// hostGuard answers 403 for a browser-facing route asked for under a name
// the server does not know.
func (s *Server) hostGuard(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hostChecked(r.URL.Path) && !s.hosts.allowed(r.Host) {
			name := hostOnly(r.Host)
			s.log.Info("request for an unknown host name refused", "host", name, "path", r.URL.Path, "remote", ClientIP(r))
			httpError(w, http.StatusForbidden, fmt.Sprintf(
				"this server does not answer to the name %q: add it with --allowed-hosts (BRANCHWALL_ALLOWED_HOSTS), or set --public-url to an address with that name", name))
			return
		}
		h.ServeHTTP(w, r)
	})
}
