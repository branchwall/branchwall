package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// The client address feeds the sign-in and join rate limits and the
// request log. By default it is the TCP peer (RemoteAddr). Behind a reverse
// proxy (tailscale serve or Funnel, nginx, a load balancer) every client
// would then be the proxy and share one limit, so the proxies can be named
// as trusted (Config.TrustedProxies, --trusted-proxies), or an embedder can
// supply its own Options.ClientIP.

type clientIPKey struct{}

// ClientIP returns the client address of a request the server is handling,
// as worked out by Options.ClientIP or Config.TrustedProxies (default: the
// host part of RemoteAddr). An Auth can use it for its own rate limits.
func ClientIP(r *http.Request) string {
	if ip, ok := r.Context().Value(clientIPKey{}).(string); ok {
		return ip
	}
	return remoteHost(r)
}

func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return strings.Trim(host, "[]")
}

// TrustedProxyClientIP returns a client address func for requests that come
// through the given proxies. When the TCP peer is in trusted, the client is
// the right-most address in X-Forwarded-For that is not in trusted (each
// proxy appends the address it got the request from, so the entries left of
// the last untrusted one could be made up by the client). An unparsable
// entry stops the walk at the last trusted hop. A peer outside trusted is
// the client and its X-Forwarded-For is ignored. With no prefixes the func
// returns the peer.
func TrustedProxyClientIP(trusted []netip.Prefix) func(*http.Request) string {
	isTrusted := func(a netip.Addr) bool {
		a = a.Unmap()
		for _, p := range trusted {
			if p.Contains(a) {
				return true
			}
		}
		return false
	}
	return func(r *http.Request) string {
		peer := remoteHost(r)
		addr, err := netip.ParseAddr(peer)
		if err != nil || len(trusted) == 0 || !isTrusted(addr) {
			return peer
		}
		var hops []string
		for _, v := range r.Header.Values("X-Forwarded-For") {
			hops = append(hops, strings.Split(v, ",")...)
		}
		client := addr.Unmap()
		for i := len(hops) - 1; i >= 0; i-- {
			a, ok := parseHop(hops[i])
			if !ok {
				break
			}
			client = a
			if !isTrusted(a) {
				break
			}
		}
		return client.String()
	}
}

// parseHop parses one X-Forwarded-For entry: an address, optionally with a
// port ("1.2.3.4:5", "[::1]:5").
func parseHop(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap(), true
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap(), true
	}
	return netip.Addr{}, false
}

// ParseTrustedProxies parses a comma-separated list of CIDR prefixes or
// single addresses ("127.0.0.1, 10.0.0.0/8, ::1"). Empty means none.
func ParseTrustedProxies(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if strings.Contains(f, "/") {
			p, err := netip.ParsePrefix(f)
			if err != nil {
				return nil, fmt.Errorf("bad trusted proxy %q: want an address or CIDR prefix", f)
			}
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(f)
		if err != nil {
			return nil, fmt.Errorf("bad trusted proxy %q: want an address or CIDR prefix", f)
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

// withClientIP works out the client address, and whether the browser used
// HTTPS (for Secure cookies), once and puts them in the request's context,
// for ClientIP and isHTTPS.
func (s *Server) withClientIP(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := s.clientIP(r)
		ctx := context.WithValue(r.Context(), clientIPKey{}, ip)
		ctx = context.WithValue(ctx, secureKey{}, s.secureRequest(r))
		h.ServeHTTP(w, r.WithContext(ctx))
	})
}
