package protocol

import (
	"regexp"
	"strconv"
	"strings"
)

// ============================================================ agent version
//
// Every agent request (events, repos, whoami, join) carries
//
//	X-Branchwall-Agent: <version> <os>/<arch>     e.g. "v0.4.1 linux/amd64"
//
// and every reply to an authenticated agent request carries
//
//	X-Branchwall-Agent-Min: <version>             e.g. "0.4.0"
//
// RepoList.AgentMin repeats the minimum, so the agent can save it with the
// repo list. Both headers are additive: older servers and agents ignore them.
//
// Newer agents also send
//
//	X-Branchwall-Agent-Build: <source> [<commit>]  e.g. "official 3f9c2a1b7d0e"
//
// with source "official" (a release-workflow build) or "self-built", and
// the first 12 hex digits of the commit it was built from. It is a separate
// header so that older servers, which reject anything after the platform in
// AgentHeader, keep recording the version. The source is the agent's own
// claim: a badge on the settings page, not a proof.

const (
	AgentHeader      = "X-Branchwall-Agent"
	AgentMinHeader   = "X-Branchwall-Agent-Min"
	AgentBuildHeader = "X-Branchwall-Agent-Build"
)

// Agent build sources, as in AgentBuildHeader and AgentInfo.Source.
const (
	AgentSourceOfficial  = "official"
	AgentSourceSelfBuilt = "self-built"
)

// MinAgentVersion is the oldest agent release the server accepts without a
// warning. Agents older than this still work; the settings page flags them
// and `branchwall-agent status` prints a one-line warning. A server can
// raise it with --min-agent-version. Raise this constant when a release
// changes something older agents get wrong.
const MinAgentVersion = "0.1.0"

// AgentInfo is what an agent says about itself in AgentHeader.
type AgentInfo struct {
	Version string `json:"version"`
	OS      string `json:"os,omitempty"`   // GOOS, e.g. "linux"
	Arch    string `json:"arch,omitempty"` // GOARCH, e.g. "amd64"
	// Source and Commit come from AgentBuildHeader; "" when the agent is
	// too old to send it.
	Source string `json:"source,omitempty"` // AgentSourceOfficial or AgentSourceSelfBuilt
	Commit string `json:"commit,omitempty"` // up to 12 lowercase hex digits
}

var (
	reAgentVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,39}$`)
	reGoName       = regexp.MustCompile(`^[a-z0-9]{1,16}$`)
	reCommit       = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
)

// ValidAgentVersion reports whether v may be an agent version in the
// headers and the update API: 1 to 40 of A-Z a-z 0-9 . _ + -, starting
// with a letter or digit.
func ValidAgentVersion(v string) bool { return reAgentVersion.MatchString(v) }

// ValidGoName reports whether s looks like a GOOS or GOARCH value.
func ValidGoName(s string) bool { return reGoName.MatchString(s) }

// FormatAgentBuildHeader builds the AgentBuildHeader value. commit may be
// "" or a full hash; at most 12 digits are sent.
func FormatAgentBuildHeader(source, commit string) string {
	commit = strings.ToLower(commit)
	if !reCommit.MatchString(commit) {
		commit = ""
	}
	if len(commit) > 12 {
		commit = commit[:12]
	}
	if commit == "" {
		return source
	}
	return source + " " + commit
}

// ParseAgentBuildHeader reads an AgentBuildHeader value. ok is false for
// an empty or malformed value.
func ParseAgentBuildHeader(s string) (source, commit string, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 80 {
		return "", "", false
	}
	source, commit, _ = strings.Cut(s, " ")
	if source != AgentSourceOfficial && source != AgentSourceSelfBuilt {
		return "", "", false
	}
	commit = strings.TrimSpace(commit)
	if commit != "" {
		if !reCommit.MatchString(commit) {
			return "", "", false
		}
		if len(commit) > 12 {
			commit = commit[:12]
		}
	}
	return source, commit, true
}

// FormatAgentHeader builds the AgentHeader value.
func FormatAgentHeader(version, goos, goarch string) string {
	return version + " " + goos + "/" + goarch
}

// ParseAgentHeader reads an AgentHeader value. ok is false for an empty or
// malformed value; the server then records nothing.
func ParseAgentHeader(s string) (AgentInfo, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 80 {
		return AgentInfo{}, false
	}
	ver, plat, _ := strings.Cut(s, " ")
	if !reAgentVersion.MatchString(ver) {
		return AgentInfo{}, false
	}
	a := AgentInfo{Version: ver}
	if plat = strings.TrimSpace(plat); plat != "" {
		goos, goarch, ok := strings.Cut(plat, "/")
		if !ok || !reGoName.MatchString(goos) || !reGoName.MatchString(goarch) {
			return AgentInfo{}, false
		}
		a.OS, a.Arch = goos, goarch
	}
	return a, true
}

// ParseVersion reads the major.minor.patch core of a version such as
// "v0.4.1", "0.4.1-rc.1" or "v0.4.1-3-gabc1234-dirty". A missing minor or
// patch counts as 0. ok is false for anything else ("dev", a bare commit
// hash), which is never compared.
func ParseVersion(v string) (core [3]int, ok bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return core, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || p == "" || (len(p) > 1 && p[0] == '0') {
			return core, false
		}
		core[i] = n
	}
	return core, true
}

// CompareVersions compares the cores of a and b: -1, 0 or 1. ok is false
// when either does not parse. Suffixes are ignored, so "0.4.1-rc.1" and
// "0.4.1-3-gabc" both equal "0.4.1": a pre-release or a build just after a
// tag is never called outdated against that tag.
func CompareVersions(a, b string) (cmp int, ok bool) {
	ca, okA := ParseVersion(a)
	cb, okB := ParseVersion(b)
	if !okA || !okB {
		return 0, false
	}
	for i := range ca {
		switch {
		case ca[i] < cb[i]:
			return -1, true
		case ca[i] > cb[i]:
			return 1, true
		}
	}
	return 0, true
}

// AgentOutdated reports whether version is older than min. Development
// builds ("dev", a commit hash) and an empty or unparsable min are never
// outdated.
func AgentOutdated(version, min string) bool {
	c, ok := CompareVersions(version, min)
	return ok && c < 0
}
