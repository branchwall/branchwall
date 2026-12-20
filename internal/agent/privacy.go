package agent

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Per-field privacy settings: which optional fields this machine sends.
//
// The person turns fields off with `branchwall-agent privacy off <field>…`
// (saved as Config.PrivacyOff, kept across joins), or for one environment
// with BRANCHWALL_PRIVACY_OFF, which replaces the saved list. A field that
// is off is not read where that can be avoided (no .git HEAD read for
// branch, no unpushed walk, no SSH variables, no chat title), is never put
// in the queue, and is stripped again from anything already queued before
// it is sent. The server never learns the settings: it only sees the
// smaller events.
//
// "folder" is the one field that is off by default: it is the
// `folders share | private` choice (Config.ShareFolders), and the
// environment variable can turn it off but never on, so a shared dotfile
// or container image cannot start sending folder names for someone.

// The privacy field names, as typed on the command line and saved in
// config.json: protocol.OptionalFields.
const (
	FieldRemote   = protocol.FieldRemote
	FieldOS       = protocol.FieldOS
	FieldBranch   = protocol.FieldBranch
	FieldUnpushed = protocol.FieldUnpushed
	FieldWorker   = protocol.FieldWorker
	FieldDetail   = protocol.FieldDetail
	FieldFolder   = protocol.FieldFolder
)

// PrivacyField describes one setting.
type PrivacyField struct {
	Name  string
	Label string // what the person sees in `privacy` and `status`
	Off   string // what the agent does instead when it is off
}

// PrivacyFields lists every setting, in the order `privacy` prints them.
var PrivacyFields = []PrivacyField{
	{FieldRemote, "remote (SSH)", "sends every session as local and does not look at SSH_CONNECTION or SSH_TTY"},
	{FieldOS, "os", "leaves the operating system out of events and the platform out of the X-Branchwall-Agent header"},
	{FieldBranch, "branch", "does not read the branch; sends no branch (and so no unpushed count)"},
	{FieldUnpushed, "unpushed count", "does not count commits that are not pushed"},
	{FieldWorker, "worker name", "sends no worker name and never reads chat titles; the TV shows the machine's name from the settings page, or yours"},
	{FieldDetail, "event detail", "sends only start, busy, needs approval, done and end: no thinking vs. working, no helper sub-agents"},
	{FieldFolder, "folder name", "for work outside the board's repos, sends no folder name or branch, only \"busy elsewhere\""},
}

// PrivacyEnv replaces the saved list of fields that are off: a comma or
// space separated list of field names, or "none" (every default-on field
// on) or "minimal" (every field off).
const PrivacyEnv = "BRANCHWALL_PRIVACY_OFF"

// AcceptNoOS is the RepoList.Accepts capability that lets the agent leave
// out Event.OS. Servers without it answer 400 to such events.
const AcceptNoOS = protocol.AcceptNoOS

func privacyField(name string) *PrivacyField {
	for i := range PrivacyFields {
		if PrivacyFields[i].Name == name {
			return &PrivacyFields[i]
		}
	}
	return nil
}

// Privacy is the effective setting for one machine and environment.
type Privacy struct {
	off map[string]string // field -> why: "you", PrivacyEnv, "default" or whyPolicy
	// FromEnv: PrivacyEnv was set and replaced the saved list.
	FromEnv bool
	// Unknown names in the saved list or the environment, ignored (a newer
	// agent's field in a shared dotfile must not break an older one).
	Unknown []string
}

// Off reports whether field is off.
func (p Privacy) Off(field string) bool { _, ok := p.off[field]; return ok }

// whyPolicy is Why for a field the team policy turned off.
const whyPolicy = "team policy"

// Why says who turned field off: "you", PrivacyEnv, "default" or
// whyPolicy; "" if on.
func (p Privacy) Why(field string) string { return p.off[field] }

// OffNames lists the fields that are off, in PrivacyFields order.
func (p Privacy) OffNames() []string {
	var out []string
	for _, f := range PrivacyFields {
		if p.Off(f.Name) {
			out = append(out, f.Name)
		}
	}
	return out
}

// parsePrivacyList reads a list of field names, separated by commas or
// spaces. Keywords: "none" or "all" (nothing off), "minimal" (everything
// off). Unknown names are returned separately.
func parsePrivacyList(s string) (off []string, minimal, none bool, unknown []string) {
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		switch {
		case w == "none" || w == "all":
			none = true
		case w == "minimal":
			minimal = true
		case privacyField(w) != nil:
			if !slices.Contains(off, w) {
				off = append(off, w)
			}
		default:
			unknown = append(unknown, w)
		}
	}
	return off, minimal, none, unknown
}

// PrivacyFor works out the effective settings from the saved config and
// the environment (getenv may be nil for the process environment).
func PrivacyFor(cfg *Config, getenv func(string) string) Privacy {
	if getenv == nil {
		getenv = os.Getenv
	}
	p := Privacy{off: map[string]string{}}
	for _, name := range cfg.PrivacyOff {
		switch {
		case name == FieldFolder:
			// Saved as ShareFolders; ignore a stray copy here.
		case privacyField(name) != nil:
			p.off[name] = "you"
		default:
			p.Unknown = append(p.Unknown, name)
		}
	}
	if !cfg.ShareFolders {
		p.off[FieldFolder] = "default"
	}
	if v := strings.TrimSpace(getenv(PrivacyEnv)); v != "" {
		off, minimal, _, unknown := parsePrivacyList(v)
		p.FromEnv = true
		p.Unknown = append(p.Unknown, unknown...)
		folder, hadFolder := p.off[FieldFolder]
		p.off = map[string]string{}
		if hadFolder {
			p.off[FieldFolder] = folder // the variable never turns folder names on
		}
		for _, f := range PrivacyFields {
			if minimal || slices.Contains(off, f.Name) {
				if _, ok := p.off[f.Name]; !ok {
					p.off[f.Name] = PrivacyEnv
				}
			}
		}
	}
	// The team policy comes last: neither the person nor the variable can
	// turn its fields on. Names this agent does not know are fields it
	// never sends anyway.
	for _, name := range cfg.PolicyOff {
		if privacyField(name) != nil {
			p.off[name] = whyPolicy
		}
	}
	return p
}

// osHeld reports whether this machine must send nothing: os is off but
// the server has not said it accepts events without one (an older server
// answers 400, and the agent would drop every batch).
func osHeld(p Privacy, cfg *Config) bool {
	return p.Off(FieldOS) && !slices.Contains(cfg.ServerAccepts, AcceptNoOS)
}

// basicKind maps a kind for detail off (protocol.BasicKind).
func basicKind(k protocol.Kind) (protocol.Kind, bool) { return protocol.BasicKind(k) }

// apply strips every field that is off from e. ok is false when the event
// must not be sent at all (a helper event with detail off). It is applied
// when the event is built and again just before it is sent, so events
// queued before a setting changed obey it too.
func (p Privacy) apply(e *protocol.Event) bool { return e.StripFields(p.Off) }

// hidePlatform, when set, keeps the platform out of the agent header for
// this process even before a config is saved (join --privacy-off os).
var hidePlatform atomic.Bool

// headerPlatformHidden reports whether requests should leave the platform
// out of X-Branchwall-Agent: os is off on this machine.
func headerPlatformHidden() bool {
	if hidePlatform.Load() {
		return true
	}
	dir, err := ConfigDir()
	if err != nil {
		return false
	}
	cfg, err := LoadConfig(dir)
	if err != nil || cfg == nil {
		cfg = &Config{}
	}
	return PrivacyFor(cfg, nil).Off(FieldOS)
}

// privacySummary is the one-line `status` form: which fields are off, and
// who turned them off. Folder names are left to the Elsewhere line.
func privacySummary(p Privacy) string {
	var you, env, team []string
	for _, f := range PrivacyFields {
		if f.Name == FieldFolder && p.Why(f.Name) != whyPolicy {
			continue
		}
		switch p.Why(f.Name) {
		case "you":
			you = append(you, f.Name)
		case PrivacyEnv:
			env = append(env, f.Name)
		case whyPolicy:
			team = append(team, f.Name)
		}
	}
	if len(you)+len(env)+len(team) == 0 {
		return "every field (branchwall-agent privacy to choose)"
	}
	var parts []string
	if len(you) > 0 {
		parts = append(parts, strings.Join(you, ", ")+" (you)")
	}
	if len(env) > 0 {
		parts = append(parts, strings.Join(env, ", ")+" ("+PrivacyEnv+")")
	}
	if len(team) > 0 {
		parts = append(parts, strings.Join(team, ", ")+" (team policy)")
	}
	return "all but " + strings.Join(parts, "; ")
}

// heldText explains why nothing is sent while os is off on an old server.
const heldText = "This server is too old to accept events without the OS, so this machine sends nothing to it until the server is updated, or until you run: branchwall-agent privacy on os"

// printPrivacy writes the `privacy` listing.
func printPrivacy(w io.Writer, cfg *Config, p Privacy) {
	fmt.Fprintf(w, "What this machine sends to %s:\n", cfg.Server)
	fmt.Fprintln(w, "  always    session id (hashed), AI tool, time, repo and its branch status only for repos on the board's list")
	for _, f := range PrivacyFields {
		state, why := "on", ""
		if p.Off(f.Name) {
			state = "off"
			switch p.Why(f.Name) {
			case "you":
				why = "you turned it off"
			case PrivacyEnv:
				why = "set by " + PrivacyEnv
			case "default":
				why = "off by default (branchwall-agent folders share to send)"
			case whyPolicy:
				why = "team policy (set by your admin)"
			}
		}
		fmt.Fprintf(w, "  %-8s  %-16s %s\n", state, f.Name, why)
	}
	if len(p.Unknown) > 0 {
		fmt.Fprintf(w, "Ignored, not known to this agent version: %s\n", strings.Join(p.Unknown, ", "))
	}
	if p.FromEnv {
		fmt.Fprintf(w, "%s is set, so it replaces your saved choice in this environment.\n", PrivacyEnv)
	}
	if osHeld(p, cfg) {
		fmt.Fprintln(w, heldText+".")
	}
	fmt.Fprintln(w, "Change with: branchwall-agent privacy on|off <field>…   (or: minimal, all)")
}

// cmdPrivacy shows or changes which optional fields this machine sends:
//
//	privacy                      list each field, on or off and why
//	privacy off <field>…         turn fields off
//	privacy on <field>…          turn fields back on
//	privacy minimal              every field off
//	privacy all                  every field on except folder names
//
// "folder" is the same setting as `folders share | private`.
func cmdPrivacy(args []string, stdout, stderr io.Writer) int {
	const use = "usage: branchwall-agent privacy [on <field>… | off <field>… | minimal | all]\nfields: remote, os, branch, unpushed, worker, detail, folder"
	dir, err := ConfigDir()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	cfg, err := LoadConfig(dir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if cfg == nil {
		fmt.Fprintln(stdout, "Not joined.")
		return 1
	}
	if len(args) == 0 {
		printPrivacy(stdout, cfg, PrivacyFor(cfg, nil))
		return 0
	}
	var change func(*Config)
	switch verb := args[0]; verb {
	case "minimal", "all":
		if len(args) != 1 {
			fmt.Fprintln(stderr, use)
			return 2
		}
		change = func(c *Config) {
			c.PrivacyOff = nil
			if verb == "minimal" {
				for _, f := range PrivacyFields {
					if f.Name != FieldFolder {
						c.PrivacyOff = append(c.PrivacyOff, f.Name)
					}
				}
				c.ShareFolders = false
			}
		}
	case "on", "off":
		if len(args) < 2 {
			fmt.Fprintln(stderr, use)
			return 2
		}
		var names []string
		for _, a := range args[1:] {
			for _, n := range strings.FieldsFunc(strings.ToLower(a), func(r rune) bool { return r == ',' }) {
				if privacyField(n) == nil {
					fmt.Fprintf(stderr, "unknown field %q\n%s\n", n, use)
					return 2
				}
				names = append(names, n)
			}
		}
		change = func(c *Config) {
			for _, n := range names {
				if n == FieldFolder {
					c.ShareFolders = verb == "on"
					continue
				}
				c.PrivacyOff = slices.DeleteFunc(c.PrivacyOff, func(x string) bool { return x == n })
				if verb == "off" {
					c.PrivacyOff = append(c.PrivacyOff, n)
				}
			}
			// Keep the saved list in PrivacyFields order, plus any names
			// a newer agent saved.
			var sorted []string
			for _, f := range PrivacyFields {
				if slices.Contains(c.PrivacyOff, f.Name) {
					sorted = append(sorted, f.Name)
				}
			}
			for _, x := range c.PrivacyOff {
				if privacyField(x) == nil {
					sorted = append(sorted, x)
				}
			}
			c.PrivacyOff = sorted
		}
	default:
		fmt.Fprintln(stderr, use)
		return 2
	}
	if err := updateConfig(dir, 2*time.Second, change); err != nil {
		fmt.Fprintln(stderr, "cannot change the privacy settings:", err)
		return 1
	}
	if cfg, err = LoadConfig(dir); err != nil || cfg == nil {
		fmt.Fprintln(stderr, "cannot read the config:", err)
		return 1
	}
	p := PrivacyFor(cfg, nil)
	if osHeld(p, cfg) {
		// The saved answer may be an hour old: ask the server now.
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		refreshRepos(ctx, dir, cfg)
		cancel()
		if c, err := LoadConfig(dir); err == nil && c != nil {
			cfg = c
		}
	}
	printPrivacy(stdout, cfg, p)
	if args[0] == "on" || args[0] == "all" {
		for _, f := range PrivacyFields {
			if p.Why(f.Name) == whyPolicy && (args[0] == "all" || slices.Contains(names(args[1:]), f.Name)) {
				fmt.Fprintf(stdout, "Your team's policy keeps %s off; your setting is saved and applies if the policy changes.\n", f.Name)
			}
		}
	}
	if args[0] == "all" && p.Off(FieldFolder) && p.Why(FieldFolder) != whyPolicy {
		fmt.Fprintln(stdout, "Folder names stay private; branchwall-agent privacy on folder (or folders share) sends them.")
	}
	return 0
}

// names splits privacy on|off arguments into field names.
func names(args []string) []string {
	var out []string
	for _, a := range args {
		out = append(out, strings.FieldsFunc(strings.ToLower(a), func(r rune) bool { return r == ',' })...)
	}
	return out
}
