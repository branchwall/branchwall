package server

import (
	"crypto/rand"
	"encoding/base64"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// The types the Store interface uses, and helpers shared with stores.

// FormatTime formats t as the admin API and the stores do: RFC 3339 in UTC
// with nanoseconds, "" for the zero time.
func FormatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// DefaultDisplay is used until the settings page saves one. Its style is
// Ledger; a saved display always names its style, so saved settings keep theirs.
func DefaultDisplay() protocol.Display {
	w := map[protocol.Agent]string{}
	for a, d := range protocol.DefaultWorkers {
		w[a] = d
	}
	return protocol.Display{Style: "ledger", OddJobs: true, Nicks: true, Workers: w}
}

type TokenInfo struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Created  string `json:"created"`
	LastUsed string `json:"last_used"`
	Worker   string `json:"worker"` // "" = use the person's or the agent's design
	Name     string `json:"name"`   // worker name when events carry none; "" = none
	// Agent is the agent version and platform the token last reported,
	// from an AgentVersionStore; nil when it never reported one.
	Agent *protocol.AgentInfo `json:"agent,omitempty"`
	// AgentOutdated is set by the server when Agent.Version is older than
	// its minimum agent version.
	AgentOutdated bool `json:"agent_outdated,omitempty"`
	// AgentUpdate is set by the server: "current", "available" (the
	// update policy gives another version for its platform) or "outdated"
	// (older than the minimum agent version); "" when it cannot tell (no
	// agent releases on the server, or no version reported).
	AgentUpdate string `json:"agent_update,omitempty"`
	// AgentTarget is the version the update policy gives this agent.
	AgentTarget string `json:"agent_target,omitempty"`
}

type PersonInfo struct {
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Color  string      `json:"color"`
	Worker string      `json:"worker"` // "" = use the agent's design
	Tokens []TokenInfo `json:"tokens"`
}

type AgentSeen struct {
	Person   string `json:"person"`
	LastSeen string `json:"last_seen"`
}

type RepoConfig struct {
	ID    string `json:"id"`
	Nick  string `json:"nick"`
	Trunk string `json:"trunk"`
	// MaxBranches: 0 = the TV's default, 1..7 = show up to that many branches.
	MaxBranches int `json:"max_branches,omitempty"`
	// Disabled keeps the repo and its settings in the list but leaves it out
	// everywhere else: not synced from GitHub, no lane on the TV, and not in
	// the agents' repo list (so their sessions there are odd jobs).
	Disabled bool `json:"disabled,omitempty"`
}

// RandomString returns n random bytes, base64url without padding: for
// session ids and token secrets.
func RandomString(n int) string {
	b := make([]byte, n)
	rand.Read(b) // never fails (crypto/rand panics on failure since Go 1.24)
	return base64.RawURLEncoding.EncodeToString(b)
}
