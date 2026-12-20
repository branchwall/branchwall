package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/buildinfo"
	"github.com/branchwall/branchwall/pkg/protocol"
)

const usage = `branchwall-agent: shows your AI coding sessions (Claude Code, Codex,
GitHub Copilot CLI) on the Branchwall TV.

Usage:
  branchwall-agent join <server-url> (--token <token> | --code <join-code>) [--tool <tools>] [--name <name>] [--privacy minimal | --privacy-off <fields>] [--settings <path>] [--dry-run]
  branchwall-agent leave [--tool <tools>] [--settings <path>]
  branchwall-agent status
  branchwall-agent name [<name> | --clear]
  branchwall-agent pause
  branchwall-agent resume
  branchwall-agent hide
  branchwall-agent show
  branchwall-agent folders [share | private]
  branchwall-agent privacy [on <field>… | off <field>… | minimal | all]
  branchwall-agent update [--check] [--version <vX.Y.Z>] [--yes]
  branchwall-agent update --rollback
  branchwall-agent log [-n <batches>] [--json] [--queue]
  branchwall-agent version
  branchwall-agent help

  branchwall-agent hook [--tool <tool>] <EventName>   (run by the tool; prints nothing)

join checks the token, saves it in a file only you can read and adds hooks
to every supported tool it finds installed (or only those named by --tool,
a comma list of claude-code, codex, copilot). When the machine already has
Branchwall hooks in some tools (from any server), join without --tool
updates exactly those and adds no others; it names each tool it found but
left out, with the join --tool command that adds it. It says why it picked
each tool and which it skipped. A tool counts as installed when its folder
variable is set, its folder is in your home directory, or its command is
on PATH; for Copilot CLI the folder must hold config.json or
session-state, which the CLI writes, or a hook file of your own:
  claude-code  $CLAUDE_CONFIG_DIR/settings.json or ~/.claude/settings.json
               (--settings picks another file)
  codex        $CODEX_HOME/hooks.json or ~/.codex/hooks.json
  copilot      $COPILOT_HOME/hooks/branchwall.json or ~/.copilot/hooks/branchwall.json
The token can also be given in BRANCHWALL_TOKEN; a machine already joined
to that server reuses its saved token, so join <server> --tool codex adds a
tool later. Instead of a token,
--code takes a one-use join code from the settings page (it expires after
30 minutes); join swaps it for the token. --dry-run with --code checks the
code without using it. leave removes exactly
those hooks, the token and the offline queue; leave --tool removes one
tool's hooks and keeps the rest. A folder join made for a hooks file
(such as ~/.copilot/hooks) goes too, once nothing else is in it. status
lists each tool as hooked, found but not hooked, or not found.

name sets this machine's worker name for the TV (e.g. "Bret"): up to 24
letters, digits, spaces and . - _ '. With no argument it prints the name;
--clear removes it. If the server's admin turned on chat names, a Claude
Code chat titled "Fix login [Bret]" names its worker Bret instead; only the
name in the brackets leaves the machine, never the title.

pause stops sending anything. hide keeps sending but asks the server to
keep this machine's sessions off the TV and out of its ticker (the server
still counts them as live for its admin's status page); show undoes it.
A server too old to know about hiding rejects the hidden events, so they
do not appear there either.

folders says what is sent for work outside the server's repo list. By
default (private) such a session is sent with no repo, folder or branch:
the TV shows only that you are busy elsewhere. folders share opts in to
sending the folder's name (the last part of its path, e.g. "notes"), its
branch and how many of its commits are not pushed; folders private undoes it.

privacy lists the optional fields this machine sends and turns them off or
on, for this machine only (kept across joins; the server never sees the
choice, only smaller events). Fields:
  remote    whether a session runs over SSH (off: always sent as local)
  os        your operating system (off: left out of events, and the agent
            header carries the version only)
  branch    the branch name, and with it the unpushed count
  unpushed  how many commits are not pushed
  worker    the worker name from name or a chat title (off: the TV shows
            the machine's name from the settings page, or yours)
  detail    thinking vs. working and helper sub-agents (off: only start,
            busy, needs approval, done and end)
  folder    for work outside the board's repos, the folder name and branch:
            off by default, the same switch as folders share | private
minimal turns every field off; all turns every field on but folder.
BRANCHWALL_PRIVACY_OFF=<fields> (or none, or minimal) replaces the saved
list in one environment; it can turn folder off but never on. join takes
--privacy minimal or --privacy-off <fields>, and saves
BRANCHWALL_PRIVACY_OFF when set. A server older than this feature cannot
take events without the OS: with os off, the agent then sends nothing to it.

update asks the server for the agent release its admin chose, checks the
download against the release's signed checksums, checks the new binary runs,
and swaps it in, keeping the old one as <binary>.previous (--rollback puts it
back). --check only says what it would do. Official builds also update on
their own about once a day when the server's policy is "auto"; set
"auto_update": false in config.json, or BRANCHWALL_AUTO_UPDATE=off, to stop
that on this machine. Self-built binaries are never replaced automatically.

Only these leave your machine, per session: a salted hash of the session id,
the tool, the hook kind, the time, the repo, its branch and how many of its
commits are not pushed (only for repos on the server's list; for other work,
only with folders share, the folder name and branch instead), your OS,
whether you are on SSH, the worker name, if one is set, and whether you ran
hide; privacy turns any of the optional ones off. Never
prompts, chat titles, code, paths, commands, tool names or output. "log"
prints exactly what was sent (the last batches, kept on this machine).
`

// Main runs the CLI and returns the exit code. The hook command always
// returns 0 and writes nothing to stdout.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "hook":
		// hook <Event> (Claude Code) or hook --tool <id> <Event>.
		t, name := claudeTool, ""
		rest := args[1:]
		if len(rest) >= 2 && rest[0] == "--tool" {
			if t = ToolByID(rest[1]); t == nil {
				return 0
			}
			rest = rest[2:]
		}
		if len(rest) > 0 {
			name = rest[0]
		}
		RunToolHook(t, name, stdin, HookOptions{})
		return 0
	case "flush": // internal: the detached sender
		func() {
			defer func() { _ = recover() }()
			if dir, err := ConfigDir(); err == nil {
				Flush(dir)
			}
		}()
		return 0
	case "join":
		return cmdJoin(args[1:], stdout, stderr)
	case "leave":
		return cmdLeave(args[1:], stdout, stderr)
	case "status":
		return cmdStatus(stdout, stderr)
	case "name":
		return cmdName(args[1:], stdout, stderr)
	case "pause", "resume":
		return cmdPause(args[0] == "pause", stdout, stderr)
	case "hide", "show":
		return cmdHide(args[0] == "hide", stdout, stderr)
	case "folders":
		return cmdFolders(args[1:], stdout, stderr)
	case "privacy":
		return cmdPrivacy(args[1:], stdout, stderr)
	case "update":
		return cmdUpdate(args[1:], stdin, stdout, stderr)
	case "log":
		return cmdLog(args[1:], stdout, stderr)
	case "version", "--version", "-v":
		// The update check parses this line's first two fields
		// (parseVersionLine): keep "branchwall-agent <version> (<os>/<arch>)" first.
		fmt.Fprintf(stdout, "branchwall-agent %s (%s/%s) %s\n", Version, runtime.GOOS, runtime.GOARCH, buildString())
		return 0
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
	return 2
}

type flags struct {
	positional []string
	values     map[string]string
	bools      map[string]bool
}

// parseFlags accepts --name value, --name=value and boolean --name, in any
// position.
func parseFlags(args []string, valued, boolean []string) (*flags, error) {
	f := &flags{values: map[string]string{}, bools: map[string]bool{}}
	isIn := func(s string, list []string) bool {
		for _, x := range list {
			if x == s {
				return true
			}
		}
		return false
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			f.positional = append(f.positional, a)
			continue
		}
		name, val, hasVal := strings.Cut(strings.TrimLeft(a, "-"), "=")
		switch {
		case isIn(name, valued):
			if !hasVal {
				if i+1 >= len(args) {
					return nil, fmt.Errorf("--%s needs a value", name)
				}
				i++
				val = args[i]
			}
			f.values[name] = val
		case isIn(name, boolean) && !hasVal:
			f.bools[name] = true
		default:
			return nil, fmt.Errorf("unknown option %s", a)
		}
	}
	return f, nil
}

func selfPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return filepath.Abs(exe)
}

func normalizeServer(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", errors.New("server URL must look like https://branchwall.example.com")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("server URL must not contain credentials, a query or a fragment")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func cmdJoin(args []string, stdout, stderr io.Writer) int {
	f, err := parseFlags(args, []string{"token", "code", "settings", "name", "tool", "privacy", "privacy-off"}, []string{"dry-run"})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if len(f.positional) != 1 {
		fmt.Fprint(stderr, "usage: branchwall-agent join <server-url> [--token <token> | --code <join-code>] [--tool <tools>] [--name <name>] [--privacy minimal | --privacy-off <fields>] [--settings <path>] [--dry-run]\n")
		return 2
	}
	privacyOff, privacyGiven, err := joinPrivacy(f)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if privacyGiven && slices.Contains(privacyOff, FieldOS) {
		hidePlatform.Store(true) // not even join's own requests carry it
		defer hidePlatform.Store(false)
	}
	dryRun := f.bools["dry-run"]
	var tools []*Tool
	if v, ok := f.values["tool"]; ok {
		if tools, err = parseTools(v); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	}
	workerName, nameGiven := f.values["name"]
	if nameGiven && strings.TrimSpace(workerName) != "" {
		if workerName, err = protocol.NormalizeName(workerName); err != nil {
			fmt.Fprintf(stderr, "invalid --name: %v\n", err)
			return 2
		}
	} else {
		workerName = ""
	}
	server, err := normalizeServer(f.positional[0])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	token := f.values["token"]
	joinCode, codeGiven := f.values["code"]
	switch {
	case codeGiven && token != "":
		fmt.Fprintln(stderr, "give either --token or --code, not both")
		return 2
	case codeGiven:
		var ok bool
		if joinCode, ok = protocol.NormalizeJoinCode(joinCode); !ok {
			fmt.Fprintln(stderr, "that does not look like a join code (BWJ-XXXX-XXXX-XXXX)")
			return 2
		}
	case token == "":
		token = os.Getenv("BRANCHWALL_TOKEN")
		// Still empty: a machine already joined to this server reuses its
		// saved token (checked below), so `join <server> --tool codex`
		// adds a tool without a new token or code.
	}
	if strings.HasPrefix(server, "http://") {
		fmt.Fprintln(stderr, "warning: plain http sends your token unencrypted; use https unless this is a private network or tunnel.")
	}
	exe, err := selfPath()
	if err != nil {
		fmt.Fprintln(stderr, "cannot find the agent's own path:", err)
		return 1
	}
	if !agentNameOK(filepath.Base(exe)) {
		// leave and a later join find their hooks by the binary's name.
		fmt.Fprintf(stderr, "the agent binary is named %s; rename it to %s (keeping .exe on Windows) and run join again. Nothing was changed.\n", filepath.Base(exe), agentName)
		return 2
	}
	dir, err := ConfigDir()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	old, _ := LoadConfig(dir)
	if token == "" && !codeGiven {
		if old == nil || old.Token == "" || old.Server != server {
			fmt.Fprintln(stderr, "a token is needed: --token <token> (or BRANCHWALL_TOKEN), or a join code: --code <code>")
			return 2
		}
		token = old.Token
	}
	// why says, per tool, why join hooks it; skipped lists the tools it
	// leaves out, and held the installed ones a re-join does not add. All
	// are printed, so nobody has to guess.
	why := map[*Tool]string{}
	var skipped, held []*Tool
	var heldWhy map[*Tool]string
	if tools == nil {
		p := pickTools(old, f.values["settings"])
		tools, why, held, heldWhy, skipped = p.tools, p.why, p.held, p.heldWhy, p.skipped
	} else {
		for _, t := range tools {
			why[t] = "--tool"
		}
	}

	// Check every hooks file first, so a broken file fails before anything
	// is saved.
	var changes []toolChange
	for _, t := range tools {
		path := ""
		if t == claudeTool {
			path = f.values["settings"]
		}
		if path == "" {
			if path, err = t.DefaultPath(); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
		}
		if path, err = filepath.Abs(path); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		change, err := t.Plan(path, exe, runtime.GOOS)
		if err != nil {
			if errors.Is(err, ErrInvalidSettings) {
				fmt.Fprintf(stderr, "%s (%s): %v\nFix the file (or move it aside) and run join again. Nothing was changed.\n", path, t.Label, err)
			} else {
				fmt.Fprintf(stderr, "cannot read %s: %v\n", path, err)
			}
			return 1
		}
		changes = append(changes, toolChange{t, change})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var who protocol.WhoAmI
	if codeGiven {
		// A code is used up when redeemed, so make sure the config can be
		// saved before redeeming it.
		if !dryRun {
			if err := ensureDir(dir); err != nil {
				fmt.Fprintln(stderr, "cannot create the config folder:", err)
				return 1
			}
		}
		var jr protocol.JoinReply
		status, err := postJSON(ctx, server, "/api/v1/join", protocol.JoinRequest{Code: joinCode, Check: dryRun}, &jr)
		switch {
		case status == http.StatusNotFound:
			fmt.Fprintln(stderr, "the server does not know this join code: it was already used, it expired (codes last 30 minutes), or it was mistyped. Make a new one on the settings page (People, the machine's token, Join code).")
			return 1
		case status == http.StatusTooManyRequests:
			fmt.Fprintln(stderr, "too many join attempts; wait a minute and try again.")
			return 1
		case err != nil:
			fmt.Fprintf(stderr, "cannot reach %s: %v\n", server, err)
			return 1
		case jr.Person == "" || (!dryRun && !strings.HasPrefix(jr.Token, "bw_")):
			fmt.Fprintln(stderr, "unexpected reply from the server; is this a Branchwall server new enough for join codes?")
			return 1
		}
		who = protocol.WhoAmI{Person: jr.Person, Name: jr.Name}
		token = jr.Token
	} else {
		status, err := getJSON(ctx, server, token, "/api/v1/whoami", &who)
		switch {
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			fmt.Fprintln(stderr, "the server rejected this token. Ask for a new one on the settings page.")
			return 1
		case err != nil:
			fmt.Fprintf(stderr, "cannot reach %s: %v\n", server, err)
			return 1
		case who.Person == "":
			fmt.Fprintln(stderr, "unexpected reply from the server (no person); is this a Branchwall server?")
			return 1
		}
	}
	var rl protocol.RepoList
	if token != "" { // a dry run with a code has no token yet
		if _, err := getJSON(ctx, server, token, "/api/v1/repos", &rl); err != nil {
			fmt.Fprintf(stderr, "warning: could not fetch the repo list (%v); sessions show as odd jobs until it loads.\n", err)
		}
	}
	name := who.Name
	if name == "" {
		name = who.Person
	}

	if dryRun {
		if codeGiven {
			fmt.Fprintf(stdout, "Join code OK: %s (%s). Dry run: nothing written, and the code is still unused.\n\n", name, who.Person)
		} else {
			fmt.Fprintf(stdout, "Token OK: %s (%s). Dry run: nothing written.\n\n", name, who.Person)
		}
		if workerName != "" {
			fmt.Fprintf(stdout, "Worker name would be: %s\n\n", workerName)
		}
		for _, c := range changes {
			if c.change.Changed() {
				fmt.Fprintf(stdout, "%s (%s): changes to %s:\n%s\n", c.tool.Label, why[c.tool], c.change.Path, c.change.Diff())
			} else {
				fmt.Fprintf(stdout, "%s (%s): %s already has the hooks; no change.\n", c.tool.Label, why[c.tool], c.change.Path)
			}
		}
		printHeld(stdout, server, tools, held, heldWhy, true)
		printSkipped(stdout, skipped)
		return 0
	}

	if err := ensureDir(dir); err != nil {
		fmt.Fprintln(stderr, "cannot create the config folder:", err)
		return 1
	}
	salt := ""
	if old != nil && len(old.Salt) == 64 {
		salt = old.Salt // keep session hashes stable across re-joins
	} else if salt, err = newSalt(); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	// The worker name is the machine's: a re-join without --name keeps it.
	if !nameGiven && old != nil && protocol.ValidName(old.WorkerName) {
		workerName = old.WorkerName
	}
	files := map[string]string{}
	if old != nil {
		for id, p := range old.HookFiles() {
			files[string(id)] = p
		}
	}
	for _, c := range changes {
		files[string(c.tool.Agent)] = c.change.Path
	}
	cfg := &Config{
		Server: server, Token: token, Salt: salt,
		Person: who.Person, Name: who.Name, WorkerName: workerName,
		Repos: cleanRepoList(rl.Repos), ChatNames: rl.ChatNames, AgentMin: rl.AgentMin, ServerAccepts: rl.Accepts, PolicyOff: rl.CollectOff,
		Settings: files[string(protocol.AgentClaudeCode)], Tools: files,
		JoinedAt: time.Now().UTC(),
	}
	// Folders join creates for a hooks file (Copilot CLI's hooks/, say) are
	// remembered, so leave can take them away again once they are empty.
	if old != nil {
		cfg.CreatedDirs = append(cfg.CreatedDirs, old.CreatedDirs...)
	}
	for _, c := range changes {
		if c.change.Changed() {
			cfg.CreatedDirs = addDirs(cfg.CreatedDirs, c.change.NewDirs...)
		}
	}
	if old != nil {
		cfg.AutoUpdate = old.AutoUpdate       // the machine's choice, like the worker name
		cfg.AutoDowngrade = old.AutoDowngrade // and whether a pin may move it back
		cfg.Hidden = old.Hidden               // so is hiding: a re-join never puts it back on the TV
		cfg.ShareFolders = old.ShareFolders   // and the opt-in to share folder names
		cfg.PrivacyOff = old.PrivacyOff       // and which fields it sends
	}
	if privacyGiven {
		cfg.PrivacyOff = nil
		for _, n := range privacyOff {
			if n == FieldFolder {
				cfg.ShareFolders = false
			} else {
				cfg.PrivacyOff = append(cfg.PrivacyOff, n)
			}
		}
	}
	if rl.Repos != nil {
		cfg.ReposFetched = time.Now().UTC()
	}
	if err := SaveConfig(dir, cfg); err != nil {
		fmt.Fprintln(stderr, "cannot save the config:", err)
		if codeGiven {
			fmt.Fprintln(stderr, "The join code is now used up. Fix the problem, then make a new code on the settings page.")
		}
		return 1
	}
	// A new token starts clean: queued events may belong to another person.
	// The same token (adding a tool) keeps the queue. The state always
	// resets, which also clears a "token rejected" mark.
	if old == nil || old.Token != token || old.Server != server {
		clearQueueLocked(dir)
	}
	_ = os.Remove(filepath.Join(dir, stateFile))
	_ = os.Remove(filepath.Join(dir, namesFile))
	// Another server: the last update check (its policy, its offer) was
	// that server's. The first hook schedules this one's.
	if old == nil || old.Server != server {
		_ = os.Remove(filepath.Join(dir, updateStateFile))
	}

	fmt.Fprintf(stdout, "Joined %s as %s (%d repos on the server's list).\n", server, name, len(cfg.Repos))
	if workerName != "" {
		fmt.Fprintf(stdout, "Worker name: %s.\n", workerName)
	}
	code := 0
	for _, c := range changes {
		if err := c.change.Apply(); err != nil {
			fmt.Fprintf(stderr, "cannot write %s: %v\n", c.change.Path, err)
			code = 1
			continue
		}
		fmt.Fprintf(stdout, "%s (%s): hooks installed in %s. New sessions appear on the TV. %s\n", c.tool.Label, why[c.tool], c.change.Path, c.tool.Reload)
		if old != nil {
			if was := old.HookFiles()[c.tool.Agent]; was != "" && was != c.change.Path {
				fmt.Fprintf(stdout, "Note: hooks from an earlier join may still be in %s; run leave --tool %s --settings %s to remove them.\n", was, c.tool.Agent, was)
			}
		}
	}
	printHeld(stdout, server, tools, held, heldWhy, false)
	printSkipped(stdout, skipped)
	p := PrivacyFor(cfg, nil)
	if off := p.OffNames(); len(off) > 1 || (len(off) == 1 && off[0] != FieldFolder) {
		fmt.Fprintf(stdout, "Not sent from this machine: %s. To change it: branchwall-agent privacy\n", strings.Join(off, ", "))
	} else {
		fmt.Fprintln(stdout, "To choose what this machine shares: branchwall-agent privacy")
	}
	if osHeld(p, cfg) {
		fmt.Fprintln(stdout, heldText+".")
	}
	return code
}

// joinPrivacy reads join's --privacy minimal and --privacy-off <fields>,
// or else BRANCHWALL_PRIVACY_OFF (so an install script run with it set
// saves it). given is false when none is set: a re-join keeps the saved
// choice.
func joinPrivacy(f *flags) (off []string, given bool, err error) {
	v, ok := f.values["privacy-off"]
	if p, pok := f.values["privacy"]; pok {
		if p != "minimal" && p != "all" {
			return nil, false, errors.New("--privacy takes minimal or all")
		}
		if ok {
			return nil, false, errors.New("give either --privacy or --privacy-off, not both")
		}
		v, ok = p, true
	}
	if !ok {
		if v = strings.TrimSpace(os.Getenv(PrivacyEnv)); v == "" {
			return nil, false, nil
		}
	}
	names, minimal, _, unknown := parsePrivacyList(v)
	if len(unknown) > 0 && ok {
		return nil, false, fmt.Errorf("unknown privacy field %q (fields: remote, os, branch, unpushed, worker, detail, folder)", unknown[0])
	}
	for _, fd := range PrivacyFields {
		if minimal || slices.Contains(names, fd.Name) {
			off = append(off, fd.Name)
		}
	}
	return off, true, nil
}

// printHeld lists the tools a re-join found installed but did not add,
// one line each, with the command that adds it.
func printHeld(w io.Writer, server string, hooked, held []*Tool, why map[*Tool]string, dryRun bool) {
	verb := "not added"
	if dryRun {
		verb = "would not be added"
	}
	for _, t := range held {
		fmt.Fprintf(w, "%s: found (%s) but %s: this machine already reports from %s, and joining again keeps the same tools. To add it: branchwall-agent join %s --tool %s\n",
			t.Label, why[t], verb, toolLabels(hooked), server, t.Agent)
	}
}

// printSkipped lists the supported tools join left alone, and how to hook
// one anyway.
func printSkipped(w io.Writer, skipped []*Tool) {
	for _, t := range skipped {
		fmt.Fprintf(w, "%s: skipped, not installed (%s). To hook it later: branchwall-agent join <server> --tool %s.\n", t.Label, notFound(t), t.Agent)
	}
}

type toolChange struct {
	tool   *Tool
	change *SettingsChange
}

func containsTool(ts []*Tool, t *Tool) bool {
	for _, x := range ts {
		if x == t {
			return true
		}
	}
	return false
}

func cmdLeave(args []string, stdout, stderr io.Writer) int {
	f, err := parseFlags(args, []string{"settings", "tool"}, nil)
	if err != nil || len(f.positional) != 0 {
		fmt.Fprintln(stderr, "usage: branchwall-agent leave [--tool <tools>] [--settings <path>]")
		return 2
	}
	var only []*Tool
	if v, ok := f.values["tool"]; ok {
		if only, err = parseTools(v); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	}
	dir, err := ConfigDir()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	cfg, _ := LoadConfig(dir)
	files := map[protocol.Agent]string{}
	if cfg != nil {
		files = cfg.HookFiles()
	}
	tools := only
	if tools == nil {
		// Every tool we know about: the ones in the config, and Claude Code
		// at its default place, as leave always did.
		tools = []*Tool{claudeTool}
		for id := range files {
			if t := ToolByID(string(id)); t != nil && !containsTool(tools, t) {
				tools = append(tools, t)
			}
		}
		tools = sortTools(tools)
	}
	var created []string
	if cfg != nil {
		created = cfg.CreatedDirs
	}
	settings := f.values["settings"]
	if settings != "" && len(tools) != 1 && only != nil {
		fmt.Fprintln(stderr, "--settings needs exactly one --tool")
		return 2
	}
	code := 0
	for _, t := range tools {
		path := files[t.Agent]
		if settings != "" && (t == claudeTool || only != nil) {
			path = settings
		}
		if path == "" {
			if path, err = t.DefaultPath(); err != nil {
				fmt.Fprintln(stderr, err)
				code = 1
				continue
			}
		}
		change, err := t.Plan(path, "", runtime.GOOS)
		switch {
		case err != nil:
			fmt.Fprintf(stderr, "could not remove hooks from %s: %v\n", path, err)
			code = 1
			continue
		case change.Changed():
			if err := change.Apply(); err != nil {
				fmt.Fprintf(stderr, "could not write %s: %v\n", change.Path, err)
				code = 1
				continue
			}
			fmt.Fprintf(stdout, "%s: removed the hooks from %s.\n", t.Label, change.Path)
		default:
			fmt.Fprintf(stdout, "%s: no branchwall hooks in %s.\n", t.Label, path)
		}
		delete(files, t.Agent)
		var removed []string
		removed, created = removeEmptyDirs(created, change.Path)
		for _, d := range removed {
			fmt.Fprintf(stdout, "%s: removed the empty folder %s (join had made it).\n", t.Label, d)
		}
	}
	if only != nil && cfg != nil {
		// Leaving some tools keeps the join for the others.
		err := updateConfig(dir, 2*time.Second, func(c *Config) {
			c.Tools = map[string]string{}
			for id, p := range files {
				c.Tools[string(id)] = p
			}
			c.Settings = files[protocol.AgentClaudeCode]
			c.CreatedDirs = created
		})
		if err != nil {
			fmt.Fprintln(stderr, "cannot save the config:", err)
			return 1
		}
		return code
	}
	for _, name := range []string{configFile, stateFile, queueFile, queueLock, flushLock, configLock, namesFile,
		updateStateFile, updateLockFile, updateLogFile, updateLogFile + ".1", sentLogFile} {
		_ = os.Remove(filepath.Join(dir, name))
	}
	_ = os.RemoveAll(filepath.Join(dir, queueSpoolDir))
	_ = os.Remove(dir) // only if empty
	if cfg != nil {
		fmt.Fprintln(stdout, "Removed the saved token and queue.")
	}
	return code
}

func cmdStatus(stdout, stderr io.Writer) int {
	dir, err := ConfigDir()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	cfg, err := LoadConfig(dir)
	if err != nil {
		fmt.Fprintf(stderr, "cannot read %s: %v\n", filepath.Join(dir, configFile), err)
		return 1
	}
	if cfg == nil {
		fmt.Fprintln(stdout, "Not joined. Run: branchwall-agent join <server-url> --token <token>")
		printToolStatus(stdout, nil)
		return 1
	}
	st := LoadState(dir)
	who := cfg.Person
	if cfg.Name != "" {
		who = fmt.Sprintf("%s (%s)", cfg.Name, cfg.Person)
	}
	fmt.Fprintf(stdout, "Server:     %s\n", cfg.Server)
	fmt.Fprintf(stdout, "Person:     %s\n", who)
	if protocol.AgentOutdated(Version, cfg.AgentMin) {
		fmt.Fprintf(stdout, "Version:    %s is OUTDATED: the server wants %s or newer. Run the install script again, or replace this binary in place.\n", Version, cfg.AgentMin)
	} else {
		fmt.Fprintf(stdout, "Version:    %s (%s/%s, %s)\n", Version, runtime.GOOS, runtime.GOARCH, buildString())
	}
	printBuildStatus(stdout, dir, cfg)
	if cfg.WorkerName != "" {
		fmt.Fprintf(stdout, "Name:       %s\n", cfg.WorkerName)
	} else {
		fmt.Fprintln(stdout, "Name:       none (branchwall-agent name <name> to set one)")
	}
	if cfg.ChatNames {
		fmt.Fprintln(stdout, "Chat names: on (set by the server): a chat titled \"… [Name]\" uses that name")
	} else {
		fmt.Fprintln(stdout, "Chat names: off (set by the server)")
	}
	switch {
	case st.TokenRejected:
		fmt.Fprintln(stdout, "Sharing:    STOPPED, the server rejected the token. Run join again with a new token.")
	case cfg.Paused:
		fmt.Fprintln(stdout, "Sharing:    paused (branchwall-agent resume to restart)")
	case cfg.Hidden:
		fmt.Fprintln(stdout, "Sharing:    on, but HIDDEN from the TV (branchwall-agent show to appear again)")
	default:
		fmt.Fprintln(stdout, "Sharing:    on")
	}
	switch {
	case cfg.ShareFolders && PrivacyFor(cfg, nil).Why(FieldFolder) == whyPolicy:
		fmt.Fprintln(stdout, "Elsewhere:  nothing but \"busy elsewhere\" for work outside the board's repos (your team's policy keeps folder names off, though folders share is on)")
	case cfg.ShareFolders:
		fmt.Fprintln(stdout, "Elsewhere:  folder name and branch sent for work outside the board's repos (branchwall-agent folders private to stop)")
	default:
		fmt.Fprintln(stdout, "Elsewhere:  nothing but \"busy elsewhere\" for work outside the board's repos (branchwall-agent folders share to send folder names)")
	}
	priv := PrivacyFor(cfg, nil)
	fmt.Fprintf(stdout, "Fields:     %s\n", privacySummary(priv))
	if len(priv.Unknown) > 0 {
		fmt.Fprintf(stdout, "Warning:    privacy field names this agent does not know, ignored: %s\n", strings.Join(priv.Unknown, ", "))
	}
	if osHeld(priv, cfg) {
		fmt.Fprintf(stdout, "Held:       %s\n", heldText)
	}
	fmt.Fprintf(stdout, "Queue:      %d events waiting\n", QueueLen(dir))
	if st.LastSendAt.IsZero() {
		fmt.Fprintln(stdout, "Last send:  none yet")
	} else {
		fmt.Fprintf(stdout, "Last send:  %s, %s\n", ago(st.LastSendAt), st.LastResult)
	}
	if !st.LastOKAt.IsZero() && st.LastOKAt != st.LastSendAt {
		fmt.Fprintf(stdout, "Last OK:    %s\n", ago(st.LastOKAt))
	}
	repos := "never fetched"
	if !cfg.ReposFetched.IsZero() {
		repos = fmt.Sprintf("%d, fetched %s", len(cfg.Repos), ago(cfg.ReposFetched))
	}
	fmt.Fprintf(stdout, "Repos:      %s\n", repos)

	files := cfg.HookFiles()
	label := "Hooks:     "
	if len(files) == 0 {
		fmt.Fprintf(stdout, "%s none installed (run join again)\n", label)
	}
	exe, exeErr := selfPath()
	for _, t := range Tools {
		path, ok := files[t.Agent]
		if !ok {
			continue
		}
		b, err := os.ReadFile(path)
		n := 0
		if err == nil {
			n = t.Count(b)
		}
		switch {
		case n == len(t.Events):
			fmt.Fprintf(stdout, "%s installed in %s (%s)\n", label, path, t.Label)
		case n == 0:
			fmt.Fprintf(stdout, "%s MISSING from %s (%s; run join again)\n", label, path, t.Label)
		default:
			fmt.Fprintf(stdout, "%s %d of %d in %s (%s; run join again)\n", label, n, len(t.Events), path, t.Label)
		}
		if exeErr == nil && n > 0 && !hooksPointAt(b, exe) {
			fmt.Fprintln(stdout, "            the hooks run a different copy of the agent; run join again from this one")
		}
		label = "           "
	}
	printToolStatus(stdout, cfg)
	return 0
}

// printToolStatus lists every supported tool: hooked (per the config or
// its hooks file, as join decides), found but not hooked (with why it
// looks installed and how to add it), or not found.
func printToolStatus(w io.Writer, cfg *Config) {
	server := "<server>"
	if cfg != nil && cfg.Server != "" {
		server = cfg.Server
	}
	hooked := hookedTools(cfg, "")
	label := "Tools:     "
	for _, t := range Tools {
		var line string
		_, isHooked := hooked[t]
		switch why := t.Detect(); {
		case isHooked:
			line = "hooked"
			if cfg == nil {
				line = "Branchwall hooks still " + strings.TrimPrefix(hooked[t], "already hooked ") + " (leave removes them)"
			}
		case why != "":
			line = fmt.Sprintf("found (%s), not hooked; to add it: branchwall-agent join %s --tool %s", why, server, t.Agent)
		default:
			line = fmt.Sprintf("not found (%s)", notFound(t))
		}
		fmt.Fprintf(w, "%s %s: %s\n", label, t.Label, line)
		label = "           "
	}
}

// hooksPointAt reports whether our hook commands use exe.
func hooksPointAt(doc []byte, exe string) bool {
	return strings.Contains(string(doc), strings.Trim(mustJSON(shellQuote(exe)), `"`)) ||
		strings.Contains(string(doc), strings.Trim(mustJSON(exe), `"`))
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func ago(t time.Time) string {
	d := time.Since(t).Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return t.Local().Format("2006-01-02 15:04")
}

func cmdHide(hide bool, stdout, stderr io.Writer) int {
	dir, err := ConfigDir()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := updateConfig(dir, 2*time.Second, func(c *Config) { c.Hidden = hide }); err != nil {
		fmt.Fprintln(stderr, "cannot change hiding:", err)
		return 1
	}
	if hide {
		fmt.Fprintln(stdout, "Hidden. Your sessions from this machine leave the TV with your next hook event, and the ticker says nothing about them.")
	} else {
		fmt.Fprintln(stdout, "Shown. Your sessions from this machine appear on the TV again with your next hook event.")
	}
	return 0
}

// cmdFolders shows or changes whether work outside the server's repo list
// is sent with its folder name and branch (share) or as "elsewhere" only
// (private, the default).
func cmdFolders(args []string, stdout, stderr io.Writer) int {
	if len(args) > 1 || (len(args) == 1 && args[0] != "share" && args[0] != "private") {
		fmt.Fprintln(stderr, "usage: branchwall-agent folders [share | private]")
		return 2
	}
	dir, err := ConfigDir()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if len(args) == 0 {
		cfg, err := LoadConfig(dir)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if cfg == nil {
			fmt.Fprintln(stdout, "Not joined.")
			return 1
		}
		fmt.Fprintln(stdout, foldersLine(cfg.ShareFolders))
		return 0
	}
	share := args[0] == "share"
	if err := updateConfig(dir, 2*time.Second, func(c *Config) { c.ShareFolders = share }); err != nil {
		fmt.Fprintln(stderr, "cannot change folder sharing:", err)
		return 1
	}
	fmt.Fprintln(stdout, foldersLine(share))
	return 0
}

func foldersLine(share bool) string {
	if share {
		return "Shared: work outside the board's repos is sent with its folder name and branch (branchwall-agent folders private to stop)."
	}
	return "Private: work outside the board's repos is sent with no repo, folder or branch; the TV shows only that you are busy elsewhere."
}

func cmdPause(pause bool, stdout, stderr io.Writer) int {
	dir, err := ConfigDir()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := updateConfig(dir, 2*time.Second, func(c *Config) { c.Paused = pause }); err != nil {
		fmt.Fprintln(stderr, "cannot change sharing:", err)
		return 1
	}
	if pause {
		fmt.Fprintln(stdout, "Paused. Hooks stay installed but send nothing. Your sessions leave the TV after 30 minutes asleep.")
	} else {
		fmt.Fprintln(stdout, "Sharing resumed.")
	}
	return 0
}

// cmdName shows, sets or clears this machine's default worker name.
func cmdName(args []string, stdout, stderr io.Writer) int {
	f, err := parseFlags(args, nil, []string{"clear"})
	if err != nil || (f.bools["clear"] && len(f.positional) > 0) {
		fmt.Fprintln(stderr, "usage: branchwall-agent name [<name> | --clear]")
		return 2
	}
	dir, err := ConfigDir()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	cfg, err := LoadConfig(dir)
	if err != nil {
		fmt.Fprintf(stderr, "cannot read %s: %v\n", filepath.Join(dir, configFile), err)
		return 1
	}
	if cfg == nil {
		fmt.Fprintln(stderr, "Not joined. Run: branchwall-agent join <server-url> --token <token> [--name <name>]")
		return 1
	}
	if !f.bools["clear"] && len(f.positional) == 0 {
		if cfg.WorkerName == "" {
			fmt.Fprintln(stdout, "No worker name set; the TV shows your name.")
		} else {
			fmt.Fprintln(stdout, cfg.WorkerName)
		}
		return 0
	}
	name := ""
	if !f.bools["clear"] {
		// Several words without quotes are one name: name Mary Jo.
		if name, err = protocol.NormalizeName(strings.Join(f.positional, " ")); err != nil {
			fmt.Fprintf(stderr, "invalid name: %v\n", err)
			return 2
		}
	}
	if err := updateConfig(dir, 2*time.Second, func(c *Config) { c.WorkerName = name }); err != nil {
		fmt.Fprintln(stderr, "cannot save the name:", err)
		return 1
	}
	if name == "" {
		fmt.Fprintln(stdout, "Worker name cleared.")
	} else {
		fmt.Fprintf(stdout, "Worker name set to %s. New events from this machine carry it.\n", name)
	}
	if cfg.ChatNames {
		fmt.Fprintln(stdout, "A chat titled \"… [Name]\" still takes precedence.")
	}
	return 0
}

// buildString is "official" or "self-built", then ", commit <12 hex>" when
// the commit is known (buildinfo.CommitHash).
func buildString() string {
	build := buildinfo.Source
	if c := buildinfo.CommitHash(); c != "" {
		if len(c) > 12 {
			c = c[:12]
		}
		build += ", commit " + c
	}
	return build
}

// printBuildStatus prints the build, the binary's checksum and the update
// state for status.
func printBuildStatus(stdout io.Writer, dir string, cfg *Config) {
	fmt.Fprintf(stdout, "Build:      %s\n", buildString())
	if exe, err := exePath(); err == nil {
		if sum, err := fileSHA256(exe); err == nil {
			fmt.Fprintf(stdout, "Binary:     %s\n            sha256 %s\n", exe, sum)
		}
	}
	us := loadUpdateState(dir)
	fmt.Fprintf(stdout, "Updates:    %s\n", autoUpdateLine(cfg, us))
	switch {
	case us.LastCheck.IsZero():
		fmt.Fprintln(stdout, "Last check: none yet")
	case !us.current(buildinfo.Version):
		// Made by the binary this one replaced: its result and offer are
		// about that binary. The next check (us.NextCheck) is this one's.
		fmt.Fprintf(stdout, "Last check: none by this binary (%s) yet; the one %s was by the binary it replaced\n",
			buildinfo.Version, ago(us.LastCheck))
	default:
		fmt.Fprintf(stdout, "Last check: %s, %s\n", ago(us.LastCheck), us.LastResult)
	}
	if us.Available != "" && us.Available != buildinfo.Version && us.current(buildinfo.Version) {
		fmt.Fprintf(stdout, "            %s is available: branchwall-agent update\n", us.Available)
	}
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
