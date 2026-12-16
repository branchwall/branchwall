package protocol

import "strings"

// ============================================================ join codes
//
// POST /api/v1/join (no Authorization)
//   Body: JoinRequest
// Replies 200 JoinReply, 400 for a malformed body, 404 for an unknown, used
// or expired code, 429 when rate-limited.
//
// A join code is a one-use, short-lived stand-in for an agent token, made
// for text that ends up in an AI chat transcript (the settings page's
// paste-into-chat prompt). `branchwall-agent join <url> --code <code>`
// redeems it: the server gives the token a new secret and returns it once.
// With Check set, the server only says whose code it is and leaves it
// unused, for `join --dry-run`.

// JoinCodeTTL is how long a join code lasts, in minutes.
const JoinCodeTTL = 30

// JoinCodePrefix starts every join code.
const JoinCodePrefix = "BWJ-"

// joinAlphabet is Crockford's base32: no I, L, O or U.
const joinAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// JoinCodeGroups and JoinCodeGroupLen shape a code: BWJ-XXXX-XXXX-XXXX,
// 12 characters of base32, 60 random bits.
const (
	JoinCodeGroups   = 3
	JoinCodeGroupLen = 4
)

type JoinRequest struct {
	Code  string `json:"code"`
	Check bool   `json:"check,omitempty"`
}

type JoinReply struct {
	Person string `json:"person"`
	Name   string `json:"name"`
	Label  string `json:"label,omitempty"` // the token's label (machine name)
	// Token is the agent token, set only when the code was redeemed (not
	// for Check).
	Token string `json:"token,omitempty"`
}

// A code may carry a route: BWJ-<ROUTE>-XXXX-XXXX-XXXX, where ROUTE is 1 to
// 16 of A-Z and 0-9 chosen by the server (a hosted service's workspace
// key), so a host serving many workspaces can tell from the code alone
// where POST /api/v1/join goes (JoinCodeRoute). Self-hosted servers use no
// route. Agents older than routes reject a routed code as malformed.

// MaxJoinRouteLen is the longest route in a join code.
const MaxJoinRouteLen = 16

// ValidJoinRoute reports whether r can be a join code route: 1 to
// MaxJoinRouteLen of A-Z and 0-9.
func ValidJoinRoute(r string) bool {
	if r == "" || len(r) > MaxJoinRouteLen {
		return false
	}
	for _, c := range r {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// FormatJoinCode turns len(JoinCodeGroups*JoinCodeGroupLen) random bytes
// into a code.
func FormatJoinCode(random []byte) string { return FormatRoutedJoinCode("", random) }

// FormatRoutedJoinCode is FormatJoinCode with a route ("" for none, else
// ValidJoinRoute).
func FormatRoutedJoinCode(route string, random []byte) string {
	var b strings.Builder
	b.WriteString(JoinCodePrefix)
	if route != "" {
		b.WriteString(route)
		b.WriteByte('-')
	}
	for i, r := range random {
		if i > 0 && i%JoinCodeGroupLen == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(joinAlphabet[int(r)%len(joinAlphabet)])
	}
	return b.String()
}

// NormalizeJoinCode returns the canonical form of a code as typed: upper
// case, dashes and spaces ignored, the BWJ prefix optional, and O, I and L
// read as 0, 1 and 1. A routed code needs its route as a separate part
// (BWJ-ACME-XXXX-XXXX-XXXX or ACME XXXXXXXXXXXX); the route is kept as it
// is. ok is false when it cannot be a code.
func NormalizeJoinCode(s string) (string, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	n := JoinCodeGroups * JoinCodeGroupLen
	// Without a route: everything but the prefix is the secret.
	flat := strings.NewReplacer("-", "", " ", "").Replace(s)
	flat = strings.TrimPrefix(flat, strings.TrimSuffix(JoinCodePrefix, "-"))
	if len(flat) == n {
		return canonicalJoinCode("", flat)
	}
	// With a route: [BWJ] ROUTE then the secret in any grouping.
	parts := strings.FieldsFunc(s, func(c rune) bool { return c == '-' || c == ' ' })
	if len(parts) > 0 && parts[0] == strings.TrimSuffix(JoinCodePrefix, "-") {
		parts = parts[1:]
	}
	if len(parts) < 2 || !ValidJoinRoute(parts[0]) {
		return "", false
	}
	secret := strings.Join(parts[1:], "")
	if len(secret) != n {
		return "", false
	}
	return canonicalJoinCode(parts[0], secret)
}

func canonicalJoinCode(route, secret string) (string, bool) {
	var b strings.Builder
	b.WriteString(JoinCodePrefix)
	if route != "" {
		b.WriteString(route)
		b.WriteByte('-')
	}
	for i, c := range secret {
		switch c {
		case 'O':
			c = '0'
		case 'I', 'L':
			c = '1'
		}
		if !strings.ContainsRune(joinAlphabet, c) {
			return "", false
		}
		if i > 0 && i%JoinCodeGroupLen == 0 {
			b.WriteByte('-')
		}
		b.WriteRune(c)
	}
	return b.String(), true
}

// JoinCodeRoute returns the route of a code (as typed or canonical), "" for
// a code without one. ok is false when s is not a code.
func JoinCodeRoute(s string) (route string, ok bool) {
	c, ok := NormalizeJoinCode(s)
	if !ok {
		return "", false
	}
	rest := strings.TrimPrefix(c, JoinCodePrefix)
	if len(rest) == JoinCodeGroups*(JoinCodeGroupLen+1)-1 {
		return "", true
	}
	return rest[:strings.IndexByte(rest, '-')], true
}
