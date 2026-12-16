package protocol

import (
	"bufio"
	"bytes"
	"errors"
	"regexp"
	"strings"
)

// ============================================================ agent updates
//
// A server started with --agent-dist serves signed agent releases and tells
// agents which one to run (docs/protocol.md "Agent updates"):
//
//	GET /api/v1/agent/update?os=linux&arch=amd64&version=v0.4.1&source=official
//	GET /api/v1/agent/download/<version>/<asset>    (no token)
//
// The workspace's AgentUpdatePolicy decides what agents do with the answer.

// Agent update modes (AgentUpdatePolicy.Mode).
const (
	// UpdateAuto: official agents install the policy's version on their
	// own, within a day.
	UpdateAuto = "auto"
	// UpdateNotify: agents only report that an update is available
	// (status, the settings page); people run `branchwall-agent update`.
	UpdateNotify = "notify"
	// UpdateOff: agents do nothing on their own. `branchwall-agent
	// update` run by hand still works.
	UpdateOff = "off"
)

// AgentUpdatePolicy is the workspace-wide agent update setting.
type AgentUpdatePolicy struct {
	Mode string `json:"mode"` // UpdateAuto (also for ""), UpdateNotify or UpdateOff
	// Pin, when set, is the one version agents should run: they move to it
	// even when it is older than theirs. "" = the newest release.
	Pin string `json:"pin,omitempty"`
}

// Normalize fills the default mode.
func (p AgentUpdatePolicy) Normalize() AgentUpdatePolicy {
	if p.Mode == "" {
		p.Mode = UpdateAuto
	}
	return p
}

// Validate checks the mode and the pin's form (not whether the server has it).
func (p AgentUpdatePolicy) Validate() error {
	switch p.Mode {
	case "", UpdateAuto, UpdateNotify, UpdateOff:
	default:
		return errors.New(`mode must be "auto", "notify" or "off"`)
	}
	if p.Pin != "" {
		if _, ok := ParseVersion(p.Pin); !ok || !ValidAgentVersion(p.Pin) {
			return errors.New("pin must be a release version such as v0.4.1, or empty")
		}
	}
	return nil
}

// AgentUpdate is the reply to GET /api/v1/agent/update.
type AgentUpdate struct {
	Mode   string `json:"mode"`             // the workspace's policy mode
	Pinned string `json:"pinned,omitempty"` // the policy's pin, if any
	// Latest is the newest release (no pre-release suffix) the server has
	// for the agent's platform, regardless of the pin. "" = none.
	Latest string `json:"latest,omitempty"`
	// Version is the release the agent should run: the version asked
	// for, else the pin, else Latest. "" when there is none.
	Version string `json:"version,omitempty"`
	// Update says the agent is not on Version and moving there is allowed
	// by the rules: newer, or pinned or asked for. The agent still applies
	// Mode, its own settings and, for automatic updates, its source.
	Update bool   `json:"update"`
	Reason string `json:"reason"` // a sentence for people
	// The files, when Version is set.
	Asset     string `json:"asset,omitempty"`     // e.g. branchwall-agent_linux_amd64
	SHA256    string `json:"sha256,omitempty"`    // hex, from checksums.txt
	URL       string `json:"url,omitempty"`       // where to download Asset; may be relative to the server
	Checksums string `json:"checksums,omitempty"` // checksums.txt, exactly
	Signature string `json:"signature,omitempty"` // checksums.txt.sig: base64 Ed25519 over Checksums
}

// Release file names.
const (
	ChecksumsFile    = "checksums.txt"
	ChecksumsSigFile = "checksums.txt.sig"
)

// AgentAssetName is the release asset for a platform:
// branchwall-agent_<os>_<arch>, plus .exe on Windows.
func AgentAssetName(goos, goarch string) string {
	n := "branchwall-agent_" + goos + "_" + goarch
	if goos == "windows" {
		n += ".exe"
	}
	return n
}

var reAgentAsset = regexp.MustCompile(`^branchwall-agent_([a-z0-9]{1,16})_([a-z0-9]{1,16})(\.exe)?$`)

// ParseAgentAssetName is the inverse of AgentAssetName.
func ParseAgentAssetName(name string) (goos, goarch string, ok bool) {
	m := reAgentAsset.FindStringSubmatch(name)
	if m == nil || (m[1] == "windows") != (m[3] == ".exe") {
		return "", "", false
	}
	return m[1], m[2], true
}

var reSHA256 = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ParseChecksums reads a `sha256sum` style checksums.txt ("<64 hex>  name",
// or " *name" for binary mode) into name -> lowercase hex. Lines that do not
// fit are skipped.
func ParseChecksums(b []byte) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 2 {
			continue
		}
		sum, name := strings.ToLower(f[0]), strings.TrimPrefix(f[1], "*")
		if reSHA256.MatchString(sum) && name != "" {
			out[name] = sum
		}
	}
	return out
}

// IsPrerelease reports whether v has a suffix after major.minor.patch
// (v0.5.0-rc.1): such versions are never "latest", only pinned or asked for.
func IsPrerelease(v string) bool {
	return strings.ContainsAny(strings.TrimPrefix(v, "v"), "-+")
}
