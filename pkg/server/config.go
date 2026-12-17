package server

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Config is the server's configuration. Every flag can also be set by an
// environment variable (docs/protocol.md "Server configuration"); a flag on
// the command line wins over the environment.
type Config struct {
	Listen              string
	DataDir             string
	StateFile           string
	TLSCert, TLSKey     string
	AdminPassword       string
	GitHubAppID         int64
	GitHubToken         string // personal access token instead of an App; environment only, never a flag
	GitHubKeyFile       string
	GitHubWebhookSecret string        // environment only, never a flag
	GitHubPoll          time.Duration // full resync interval while no webhooks arrive
	GitHubResync        time.Duration // full resync interval while webhooks arrive
	TVKey               string
	PublicListen        string // optional second listener with only the agent API, join codes, install scripts and the GitHub webhook
	// PublicURL is the address agents use to reach the server, shown in the
	// settings page's "Add a machine" commands. "" = the page's own address.
	PublicURL string
	// MinAgentVersion is the oldest agent version not flagged as outdated.
	// "" = protocol.MinAgentVersion.
	MinAgentVersion string
	// TrustedProxies are the reverse proxies (tailscale serve, nginx) whose
	// X-Forwarded-For the server believes for the client address. None by
	// default: the TCP peer is the client.
	TrustedProxies []netip.Prefix
	// AllowedHosts are extra host names the TV page, state, stream,
	// settings page and admin API answer to (hostcheck.go), besides the
	// PublicURL and Listen hosts, localhost, IP addresses and single-label
	// names. "*.example.com" allows every name under example.com; "*"
	// turns the check off. See ParseAllowedHosts.
	AllowedHosts []string
	// AgentDist is a folder of agent releases to offer agents, one
	// sub-folder per version (Options.AgentDist). "" = none.
	AgentDist string
	// UpdateFeed is where the server looks for a newer release of itself,
	// at most every 12 hours, to show on the settings page. "" = never
	// (the default for embedders; branchwall-server uses
	// DefaultUpdateFeed unless --update-check=false).
	UpdateFeed string
	// RequestLog is how requests are logged: RequestLogAll ("all", also
	// "") logs every request at Info; RequestLogQuiet ("quiet") logs
	// routine ones (2xx, faster than a second) at Debug and the rest
	// (errors, other statuses, slow requests) at Info.
	RequestLog string
	// Retention is how long ticker lines, agents' last-seen times and
	// tokens' last use are kept (retention.go, docs/privacy.md). 0 (the
	// default) sets no time limit: the ticker keeps its newest 200 lines
	// and the rest stays until an admin deletes it. An embedder can change
	// it per Server at runtime with Server.SetRetention.
	Retention time.Duration
}

// Request log modes (Config.RequestLog).
const (
	RequestLogAll   = "all"
	RequestLogQuiet = "quiet"
)

// ParseConfig parses args (without the program name). getenv is os.Getenv in
// production.
func ParseConfig(args []string, getenv func(string) string, errOut io.Writer) (Config, error) {
	var c Config
	fs := flag.NewFlagSet("branchwall-server", flag.ContinueOnError)
	fs.SetOutput(errOut)
	env := func(name, def string) string {
		if v := getenv(name); v != "" {
			return v
		}
		return def
	}
	var appID string
	fs.StringVar(&c.Listen, "listen", env("BRANCHWALL_LISTEN", ":8080"), "address to listen on (BRANCHWALL_LISTEN)")
	fs.StringVar(&c.DataDir, "data", env("BRANCHWALL_DATA", "./data"), "directory for the SQLite database (BRANCHWALL_DATA)")
	fs.StringVar(&c.StateFile, "state-file", env("BRANCHWALL_STATE_FILE", ""), "serve this JSON file as the state; agents and GitHub are off (BRANCHWALL_STATE_FILE)")
	fs.StringVar(&c.TLSCert, "tls-cert", env("BRANCHWALL_TLS_CERT", ""), "TLS certificate file; plain HTTP when unset (BRANCHWALL_TLS_CERT)")
	fs.StringVar(&c.TLSKey, "tls-key", env("BRANCHWALL_TLS_KEY", ""), "TLS key file (BRANCHWALL_TLS_KEY)")
	fs.StringVar(&c.AdminPassword, "admin-password", env("BRANCHWALL_ADMIN_PASSWORD", ""), "password for the settings page; admin API is off when unset (BRANCHWALL_ADMIN_PASSWORD)")
	fs.StringVar(&appID, "github-app-id", env("BRANCHWALL_GITHUB_APP_ID", ""), "GitHub App id; GitHub source is off when unset (BRANCHWALL_GITHUB_APP_ID)")
	fs.StringVar(&c.GitHubKeyFile, "github-key", env("BRANCHWALL_GITHUB_KEY_FILE", ""), "path to the GitHub App private key PEM (BRANCHWALL_GITHUB_KEY_FILE)")
	var poll, resync string
	fs.StringVar(&poll, "github-poll", env("BRANCHWALL_GITHUB_POLL", "2m"), "resync every repo this often while no GitHub webhooks arrive (BRANCHWALL_GITHUB_POLL)")
	fs.StringVar(&resync, "github-resync", env("BRANCHWALL_GITHUB_RESYNC", "10m"), "resync every repo this often while GitHub webhooks arrive, as a safety net (BRANCHWALL_GITHUB_RESYNC)")
	fs.StringVar(&c.PublicListen, "public-listen", env("BRANCHWALL_PUBLIC_LISTEN", ""), "optional second address that serves only the agent API, join codes, the install scripts, the GitHub webhook and /healthz, for exposing to the internet, e.g. 127.0.0.1:8081 behind Tailscale Funnel (BRANCHWALL_PUBLIC_LISTEN)")
	fs.StringVar(&c.TVKey, "tv-key", env("BRANCHWALL_TV_KEY", ""), "when set, the TV page, state, stream and art pack files need ?key=<this> (BRANCHWALL_TV_KEY)")
	fs.StringVar(&c.PublicURL, "public-url", env("BRANCHWALL_PUBLIC_URL", ""), "the address agents use to reach this server, e.g. https://branchwall.example.ts.net:8443; used in the settings page's install commands (default: the settings page's own address) (BRANCHWALL_PUBLIC_URL)")
	fs.StringVar(&c.MinAgentVersion, "min-agent-version", env("BRANCHWALL_MIN_AGENT_VERSION", protocol.MinAgentVersion), "agents older than this are flagged in settings and warned by branchwall-agent status (BRANCHWALL_MIN_AGENT_VERSION)")
	fs.StringVar(&c.AgentDist, "agent-dist", env("BRANCHWALL_AGENT_DIST", ""), "folder of signed agent releases to offer agents as updates, one sub-folder per version (v0.5.0/) holding the release's branchwall-agent_* files, checksums.txt and checksums.txt.sig (BRANCHWALL_AGENT_DIST)")
	var updateCheck bool
	fs.StringVar(&c.UpdateFeed, "update-feed", env("BRANCHWALL_UPDATE_FEED", DefaultUpdateFeed), "where to look for a newer Branchwall server release (GitHub releases API JSON) to mention on the settings page (BRANCHWALL_UPDATE_FEED)")
	fs.BoolVar(&updateCheck, "update-check", envBool(getenv("BRANCHWALL_UPDATE_CHECK"), true), "look for a newer server release every 12 hours; it is only shown, never installed (BRANCHWALL_UPDATE_CHECK=off to disable)")
	fs.StringVar(&c.RequestLog, "request-log", env("BRANCHWALL_REQUEST_LOG", RequestLogAll), "all: log every request at Info; quiet: log successful requests faster than a second at Debug, and errors, other statuses and slow requests at Info (BRANCHWALL_REQUEST_LOG)")
	var retention string
	fs.StringVar(&retention, "retention", env("BRANCHWALL_RETENTION", "0"), "how long to keep ticker lines, agents' last-seen times and tokens' last use, e.g. 30d, 2w or 36h (at least 1h); 0 keeps them with no time limit (BRANCHWALL_RETENTION)")
	var trusted string
	fs.StringVar(&trusted, "trusted-proxies", env("BRANCHWALL_TRUSTED_PROXIES", ""), "comma-separated addresses or CIDR prefixes of reverse proxies whose X-Forwarded-For gives the client address for rate limits and logs, e.g. 127.0.0.1,::1 behind tailscale serve; none by default (BRANCHWALL_TRUSTED_PROXIES)")
	var allowedHosts string
	fs.StringVar(&allowedHosts, "allowed-hosts", env("BRANCHWALL_ALLOWED_HOSTS", ""), "comma-separated host names the TV and settings pages answer to besides the --public-url and --listen hosts, localhost, IP addresses and bare hostnames, e.g. branchwall.example.ts.net or *.office.example; * allows any (BRANCHWALL_ALLOWED_HOSTS)")
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	if fs.NArg() > 0 {
		return c, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if appID != "" {
		id, err := strconv.ParseInt(appID, 10, 64)
		if err != nil || id <= 0 {
			return c, fmt.Errorf("bad --github-app-id %q", appID)
		}
		c.GitHubAppID = id
		if c.GitHubKeyFile == "" {
			return c, errors.New("--github-app-id needs --github-key")
		}
	}
	for _, d := range []struct {
		flag, v string
		dst     *time.Duration
	}{{"--github-poll", poll, &c.GitHubPoll}, {"--github-resync", resync, &c.GitHubResync}} {
		v, err := time.ParseDuration(d.v)
		if err != nil || v < 30*time.Second {
			return c, fmt.Errorf("bad %s %q: want a duration of at least 30s, e.g. 2m", d.flag, d.v)
		}
		*d.dst = v
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return c, errors.New("--tls-cert and --tls-key go together")
	}
	if c.PublicURL != "" {
		u, err := url.Parse(c.PublicURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return c, fmt.Errorf("bad --public-url %q: want e.g. https://branchwall.example.com", c.PublicURL)
		}
		c.PublicURL = strings.TrimRight(u.String(), "/")
	}
	if _, ok := protocol.ParseVersion(c.MinAgentVersion); !ok {
		return c, fmt.Errorf("bad --min-agent-version %q: want e.g. 0.4.0", c.MinAgentVersion)
	}
	if c.RequestLog != RequestLogAll && c.RequestLog != RequestLogQuiet {
		return c, fmt.Errorf("bad --request-log %q: want all or quiet", c.RequestLog)
	}
	ret, err := ParseRetention(retention)
	if err != nil {
		return c, fmt.Errorf("--retention: %w", err)
	}
	c.Retention = ret
	tp, err := ParseTrustedProxies(trusted)
	if err != nil {
		return c, fmt.Errorf("--trusted-proxies: %w", err)
	}
	c.TrustedProxies = tp
	ah, err := ParseAllowedHosts(allowedHosts)
	if err != nil {
		return c, fmt.Errorf("--allowed-hosts: %w", err)
	}
	c.AllowedHosts = ah
	if !updateCheck {
		c.UpdateFeed = ""
	}
	if c.UpdateFeed != "" {
		u, err := url.Parse(c.UpdateFeed)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return c, fmt.Errorf("bad --update-feed %q: want an http(s) URL", c.UpdateFeed)
		}
	}
	c.GitHubToken = getenv("BRANCHWALL_GITHUB_TOKEN")
	c.GitHubWebhookSecret = getenv("BRANCHWALL_GITHUB_WEBHOOK_SECRET")
	return c, nil
}

// envBool reads an on/off environment value; def when empty or unknown.
func envBool(v string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "on", "true", "yes":
		return true
	case "0", "off", "false", "no":
		return false
	}
	return def
}
