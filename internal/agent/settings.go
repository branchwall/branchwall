package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Claude Code's settings.json is edited as an ordered list of raw JSON
// values: keys keep their order, and every value we do not touch is copied
// byte for byte (only whitespace is re-indented). Claude Code's settings
// schema forbids extra keys in hook objects, so our entries are recognised by
// their command: the agent binary followed by `hook <Event>`.

const (
	agentName      = "branchwall-agent"
	hookTimeout    = 5 // seconds; not enforced by Claude Code on async hooks
	sessionEndTime = 2 // SessionEnd hooks run synchronously within a small budget
	backupSuffix   = ".branchwall-bak"
)

type kv struct {
	Key string
	Val json.RawMessage
}

type object []kv

func (o object) get(key string) (json.RawMessage, int) {
	for i, e := range o {
		if e.Key == key {
			return e.Val, i
		}
	}
	return nil, -1
}

func parseObject(b []byte) (object, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if t != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	o := object{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := t.(string)
		if !ok {
			return nil, errors.New("bad key")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		o = append(o, kv{key, raw})
	}
	if _, err := dec.Token(); err != nil { // closing }
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data after JSON object")
	}
	return o, nil
}

func (o object) marshal() []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, e := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(e.Key)
		b.Write(k)
		b.WriteByte(':')
		b.Write(e.Val)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func parseArray(b []byte) ([]json.RawMessage, error) {
	var a []json.RawMessage
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, err
	}
	return a, nil
}

func marshalArray(a []json.RawMessage) []byte {
	var b bytes.Buffer
	b.WriteByte('[')
	for i, e := range a {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(e)
	}
	b.WriteByte(']')
	return b.Bytes()
}

// ---------------------------------------------------------------- ours

var reShellOurs = regexp.MustCompile(`(?i)(?:^|[/\\'"\s])branchwall-agent[A-Za-z0-9._-]*['"]?\s+hook\s+(?:--tool\s+[a-z-]+\s+)?[A-Za-z]+\s*$`)

// isOurHook reports whether a hook handler object was written by join:
// the agent binary followed by `hook [--tool <id>] <Event>`, in any of the
// command fields the supported tools use.
func isOurHook(raw json.RawMessage) bool {
	var h struct {
		Type           string   `json:"type"`
		Command        string   `json:"command"`
		Args           []string `json:"args"`
		CommandWindows string   `json:"commandWindows"`
		Bash           string   `json:"bash"`
		PowerShell     string   `json:"powershell"`
	}
	if json.Unmarshal(raw, &h) != nil || h.Type != "command" {
		return false
	}
	if h.Args != nil {
		return isOurArgs(h.Args) && isAgentBinary(h.Command)
	}
	for _, c := range []string{h.Command, h.CommandWindows, h.Bash, h.PowerShell} {
		if c != "" && reShellOurs.MatchString(c) {
			return true
		}
	}
	return false
}

func isOurArgs(a []string) bool {
	switch len(a) {
	case 2:
		return a[0] == "hook"
	case 4:
		return a[0] == "hook" && a[1] == "--tool"
	}
	return false
}

// powershellCommand is a command line for PowerShell: a path that needs
// quoting is single-quoted and run with the call operator.
func powershellCommand(exe string, args []string) string {
	tail := strings.Join(args, " ")
	if regexp.MustCompile(`^[A-Za-z0-9_.:\\/+@%-]+$`).MatchString(exe) {
		return exe + " " + tail
	}
	return "& '" + strings.ReplaceAll(exe, "'", "''") + "' " + tail
}

func isAgentBinary(cmd string) bool {
	cmd = strings.Trim(strings.TrimSpace(cmd), `"'`)
	if i := strings.LastIndexAny(cmd, `/\`); i >= 0 {
		cmd = cmd[i+1:]
	}
	return isAgentName(cmd)
}

// agentNameOK is isAgentName; the package's tests run join from a test
// binary with another name.
var agentNameOK = isAgentName

// isAgentName reports whether a binary's file name marks it as the agent:
// branchwall-agent, or a name that starts with it, such as the release
// asset branchwall-agent_linux_amd64. Hooks are recognised as ours by this
// name, so join refuses to install hooks for a binary named otherwise.
func isAgentName(base string) bool {
	base = strings.ToLower(base)
	if !strings.HasPrefix(base, agentName) {
		return false
	}
	for _, c := range base[len(agentName):] {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// shellQuote quotes a path for sh -c.
func shellQuote(s string) string {
	if s != "" && regexp.MustCompile(`^[A-Za-z0-9_./+:@%-]+$`).MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ourHook builds the handler object for one event. On Windows it uses exec
// form (command + args, no shell): Claude Code runs shell-form hooks in Git
// Bash or PowerShell there, which quote differently. On macOS and Linux it
// uses shell form with a quoted path, which works in every Claude Code
// version (exec form needs v2.1.139+).
func ourHook(exe, event, goos string) json.RawMessage {
	var b bytes.Buffer
	b.WriteString(`{"type":"command","command":`)
	if goos == "windows" {
		c, _ := json.Marshal(exe)
		b.Write(c)
		a, _ := json.Marshal([]string{"hook", event})
		b.WriteString(`,"args":`)
		b.Write(a)
	} else {
		c, _ := json.Marshal(shellQuote(exe) + " hook " + event)
		b.Write(c)
	}
	if event == "SessionEnd" {
		fmt.Fprintf(&b, `,"timeout":%d}`, sessionEndTime)
	} else {
		fmt.Fprintf(&b, `,"timeout":%d,"async":true}`, hookTimeout)
	}
	return b.Bytes()
}

func ourGroup(handler json.RawMessage, matcher string) json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	if matcher != "" {
		m, _ := json.Marshal(matcher)
		b.WriteString(`"matcher":`)
		b.Write(m)
		b.WriteByte(',')
	}
	b.WriteString(`"hooks":[`)
	b.Write(handler)
	b.WriteString(`]}`)
	return b.Bytes()
}

// removeOurs drops our handlers from one event's matcher groups. A group
// left empty by the removal is dropped; other groups are kept verbatim.
func removeOurs(groups []json.RawMessage) ([]json.RawMessage, int) {
	out := make([]json.RawMessage, 0, len(groups))
	removed := 0
	for _, g := range groups {
		obj, err := parseObject(g)
		if err != nil {
			out = append(out, g)
			continue
		}
		hraw, idx := obj.get("hooks")
		if idx < 0 {
			out = append(out, g)
			continue
		}
		handlers, err := parseArray(hraw)
		if err != nil {
			out = append(out, g)
			continue
		}
		kept := handlers[:0:0]
		for _, h := range handlers {
			if isOurHook(h) {
				removed++
			} else {
				kept = append(kept, h)
			}
		}
		switch {
		case len(kept) == len(handlers):
			out = append(out, g)
		case len(kept) == 0:
			// whole group was ours
		default:
			obj[idx].Val = marshalArray(kept)
			out = append(out, obj.marshal())
		}
	}
	return out, removed
}

// ---------------------------------------------------------------- merge

// ErrInvalidSettings means settings.json could not be parsed; nothing is
// written in that case.
var ErrInvalidSettings = errors.New("settings file is not valid JSON")

// MergeHooks returns the settings document with our hooks removed and, when
// exe is not empty, added back for every event in HookEvents.
func MergeHooks(orig []byte, exe, goos string) ([]byte, error) {
	return mergeGrouped(orig, exe, goos, claudeGrouped)
}

// groupedFormat describes a hooks file shaped like Claude Code's:
// {"hooks": {"<Event>": [{"matcher": "...", "hooks": [<handler>, ...]}]}}.
// Codex's hooks.json and Gemini CLI's settings.json share the shape.
type groupedFormat struct {
	events  []HookEvent
	handler func(exe, event, goos string) json.RawMessage
}

var claudeGrouped = groupedFormat{events: HookEvents, handler: ourHook}

func mergeGrouped(orig []byte, exe, goos string, f groupedFormat) ([]byte, error) {
	src := bytes.TrimPrefix(orig, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(src)) == 0 {
		src = []byte("{}")
	}
	top, err := parseObject(src)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSettings, err)
	}
	hraw, hidx := top.get("hooks")
	var hooks object
	if hidx >= 0 && string(bytes.TrimSpace(hraw)) != "null" {
		hooks, err = parseObject(hraw)
		if err != nil {
			return nil, fmt.Errorf("%w: \"hooks\" is not an object", ErrInvalidSettings)
		}
	}
	removedAny := false
	for i := 0; i < len(hooks); i++ {
		groups, err := parseArray(hooks[i].Val)
		if err != nil {
			continue // not an array: leave it alone
		}
		kept, n := removeOurs(groups)
		if n == 0 {
			continue
		}
		removedAny = true
		if len(kept) == 0 {
			hooks = append(hooks[:i], hooks[i+1:]...)
			i--
			continue
		}
		hooks[i].Val = marshalArray(kept)
	}
	if exe != "" {
		for _, ev := range f.events {
			g := ourGroup(f.handler(exe, ev.Name, goos), ev.Matcher)
			if raw, i := hooks.get(ev.Name); i >= 0 {
				groups, err := parseArray(raw)
				if err != nil {
					return nil, fmt.Errorf("%w: hooks.%s is not an array", ErrInvalidSettings, ev.Name)
				}
				hooks[i].Val = marshalArray(append(groups, g))
			} else {
				hooks = append(hooks, kv{ev.Name, marshalArray([]json.RawMessage{g})})
			}
		}
	}
	switch {
	case hidx >= 0 && len(hooks) == 0 && removedAny && exe == "":
		top = append(top[:hidx], top[hidx+1:]...) // we emptied it: drop it
	case hidx >= 0 && (removedAny || exe != ""):
		top[hidx].Val = hooks.marshal()
	case hidx < 0 && exe != "":
		top = append(top, kv{"hooks", hooks.marshal()})
	}
	return indentJSON(top.marshal())
}

func indentJSON(b []byte) ([]byte, error) {
	var out bytes.Buffer
	if err := json.Indent(&out, b, "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// CountOurHooks returns how many of our handlers a settings document holds.
func CountOurHooks(doc []byte) int {
	top, err := parseObject(bytes.TrimPrefix(doc, []byte("\xef\xbb\xbf")))
	if err != nil {
		return 0
	}
	hraw, i := top.get("hooks")
	if i < 0 {
		return 0
	}
	hooks, err := parseObject(hraw)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range hooks {
		groups, err := parseArray(e.Val)
		if err != nil {
			continue
		}
		_, c := removeOurs(groups)
		n += c
	}
	return n
}

// ---------------------------------------------------------------- files

// DefaultSettingsPath is $CLAUDE_CONFIG_DIR/settings.json when that is set
// (Claude Code keeps its user settings there then), else ~/.claude/settings.json.
func DefaultSettingsPath() (string, error) {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, "settings.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "settings.json"), nil
}

// SettingsChange is a computed edit of one settings file.
type SettingsChange struct {
	Path   string // the real file (symlinks resolved)
	Before []byte // nil when the file does not exist
	After  []byte
	Mode   fs.FileMode
	// Remove means the file is the agent's own and should be deleted.
	Remove bool
	// NewDirs are the folders Apply creates for the file, deepest first.
	NewDirs []string
}

// PlanSettings reads path and computes the new content. exe == "" removes
// our hooks; otherwise they are (re)installed pointing at exe.
func PlanSettings(path, exe, goos string) (*SettingsChange, error) {
	return planFile(path, exe, goos, MergeHooks)
}

// planFile reads path and computes its new content with merge.
func planFile(path, exe, goos string, merge func(orig []byte, exe, goos string) ([]byte, error)) (*SettingsChange, error) {
	real := path
	if r, err := filepath.EvalSymlinks(path); err == nil {
		real = r
	}
	ch := &SettingsChange{Path: real, Mode: 0o600}
	b, err := os.ReadFile(real)
	switch {
	case err == nil:
		ch.Before = b
		if fi, err := os.Stat(real); err == nil {
			ch.Mode = fi.Mode().Perm()
		}
	case errors.Is(err, fs.ErrNotExist):
		if exe == "" {
			return ch, nil // nothing to remove
		}
	default:
		return nil, err
	}
	after, err := merge(ch.Before, exe, goos)
	if err != nil {
		return nil, err
	}
	if after == nil {
		// The merge left nothing worth keeping. Only a file the agent owns
		// outright is removed; any other file keeps an empty skeleton.
		if filepath.Base(real) == copilotFile {
			ch.Remove = ch.Before != nil
			return ch, nil
		}
		after = []byte("{\n  \"version\": 1,\n  \"hooks\": {}\n}\n")
	}
	ch.After = after
	if ch.Before == nil {
		ch.NewDirs = missingDirs(real)
	}
	return ch, nil
}

// missingDirs lists the folders above file that do not exist yet, deepest
// first, with symlinks in the part that exists resolved, so they compare
// equal to a path read back later through EvalSymlinks.
func missingDirs(file string) []string {
	var missing []string
	d := filepath.Dir(file)
	for {
		if _, err := os.Lstat(d); err == nil || d == filepath.Dir(d) {
			break
		}
		missing = append(missing, d)
		d = filepath.Dir(d)
	}
	if r, err := filepath.EvalSymlinks(d); err == nil && r != d {
		for i, m := range missing {
			if rel, err := filepath.Rel(d, m); err == nil {
				missing[i] = filepath.Join(r, rel)
			}
		}
	}
	return missing
}

// Changed reports whether applying would alter the file's meaning.
func (c *SettingsChange) Changed() bool {
	if c.Remove {
		return true
	}
	if c.After == nil {
		return false
	}
	if c.Before == nil {
		return true
	}
	var a, b bytes.Buffer
	if json.Compact(&a, bytes.TrimPrefix(c.Before, []byte("\xef\xbb\xbf"))) != nil || json.Compact(&b, c.After) != nil {
		return true
	}
	return !bytes.Equal(a.Bytes(), b.Bytes())
}

// Apply backs up the original once (settings.json.branchwall-bak) and
// writes the new content atomically, keeping the file's permissions.
func (c *SettingsChange) Apply() error {
	if !c.Changed() {
		return nil
	}
	ownFile := filepath.Base(c.Path) == copilotFile
	if c.Remove {
		// The file is ours outright, so is its backup (older agents made one).
		_ = os.Remove(c.Path + backupSuffix)
		return os.Remove(c.Path)
	}
	if err := os.MkdirAll(filepath.Dir(c.Path), 0o700); err != nil {
		return err
	}
	if c.Before != nil && !ownFile { // no backup of our own file
		bak := c.Path + backupSuffix
		if _, err := os.Stat(bak); errors.Is(err, fs.ErrNotExist) {
			if err := writeFileAtomic(bak, c.Before, c.Mode); err != nil {
				return fmt.Errorf("backup: %w", err)
			}
		}
	}
	return writeFileAtomic(c.Path, c.After, c.Mode)
}

// Diff is a small line diff of the change, for --dry-run.
func (c *SettingsChange) Diff() string {
	var before []byte
	if c.Before != nil {
		var ind bytes.Buffer
		if json.Indent(&ind, bytes.TrimPrefix(c.Before, []byte("\xef\xbb\xbf")), "", "  ") == nil {
			before = ind.Bytes()
		} else {
			before = c.Before
		}
	}
	return lineDiff(splitLines(before), splitLines(c.After))
}

func splitLines(b []byte) []string {
	s := strings.TrimRight(string(b), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// lineDiff prints a unified-style diff (without hunks) from an LCS table.
// Settings files are small, so O(n·m) is fine.
func lineDiff(a, b []string) string {
	n, m := len(a), len(b)
	l := make([][]int, n+1)
	for i := range l {
		l[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				l[i][j] = l[i+1][j+1] + 1
			} else {
				l[i][j] = max(l[i+1][j], l[i][j+1])
			}
		}
	}
	var out strings.Builder
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			out.WriteString("  " + a[i] + "\n")
			i++
			j++
		case j < m && (i == n || l[i][j+1] >= l[i+1][j]):
			out.WriteString("+ " + b[j] + "\n")
			j++
		default:
			out.WriteString("- " + a[i] + "\n")
			i++
		}
	}
	return out.String()
}

// addDirs adds dirs to list, skipping ones already there.
func addDirs(list []string, dirs ...string) []string {
	for _, d := range dirs {
		found := false
		for _, x := range list {
			if x == d {
				found = true
				break
			}
		}
		if !found {
			list = append(list, d)
		}
	}
	return list
}

// removeEmptyDirs removes the folders in created that hold file (directly
// or further up), deepest first, while they are empty. os.Remove refuses a
// folder that holds anything, so nothing but an empty folder goes. It
// returns the folders removed and created without them.
func removeEmptyDirs(created []string, file string) (removed, rest []string) {
	var mine []string
	for _, d := range created {
		if strings.HasPrefix(file, d+string(filepath.Separator)) {
			mine = append(mine, d)
		} else {
			rest = append(rest, d)
		}
	}
	sort.Slice(mine, func(i, j int) bool { return len(mine[i]) > len(mine[j]) })
	for _, d := range mine {
		if err := os.Remove(d); err == nil || errors.Is(err, fs.ErrNotExist) {
			if err == nil {
				removed = append(removed, d)
			}
			continue
		}
		rest = append(rest, d) // not empty: keep it on the list
	}
	return removed, rest
}
